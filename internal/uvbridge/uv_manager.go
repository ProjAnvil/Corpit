// Package uvbridge wraps the uv Python package manager as a shared
// infrastructure abstraction used by BOTH the Agent execution surface
// (the corpit_run_python_script MCP tool, DSN_32 §4.2) and the
// management-plane REST API (uv path configuration, per-corp persistent
// Python environments, package install/uninstall, DSN_32 §4.4-4.5).
//
// UvManager lives in its own package (rather than internal/mcp as the DSN
// originally sketched) to avoid an import cycle: internal/mcp already
// imports internal/engine (mcp.Server holds *engine.Engine), so engine
// cannot import mcp back. Both engine and mcp can depend on uvbridge
// unidirectionally. This is a documented deviation from DSN_32 §4.4.5 —
// see the implementation report for the Lead.
//
// Design source: docs/design/DSN_32_uv_python_bridge.md (§4.2.1, §4.4, §4.5).
package uvbridge

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
)

// uvVersion is the pinned uv release tag. The URL uses the bare version
// (no "v" prefix) — confirmed against https://github.com/astral-sh/uv/releases.
// Bumping this value requires re-verifying that the release tag still resolves.
const uvVersion = "0.11.28"

// uvBaseURL is the canonical GitHub release download root for uv.
const uvBaseURL = "https://github.com/astral-sh/uv/releases/download"

// uvBinaryName is the on-disk binary file name (without directory).
func uvBinaryName() string {
	if runtime.GOOS == "windows" {
		return "uv.exe"
	}
	return "uv"
}

// ErrEnvNotInitialized is returned by pip operations when the corp's
// persistent environment has not been created yet (POST /python-env first).
// Callers should map this to HTTP 412 Precondition Failed.
var ErrEnvNotInitialized = errors.New("persistent Python environment not initialized; POST /python-env first")

// UvManager owns all uv-driven operations: runtime lazy download (execution
// surface), three-tier binary path resolution (management surface), per-corp
// persistent virtual-env lifecycle, and pip install/uninstall with per-corp
// serialization.
//
// UvManager MUST be constructed once at Engine startup and shared across all
// HTTP handlers (Engine.UvManager). The per-corp mutex (pipOpsMu) is an
// instance field — instantiating UvManager per-request would give each
// request its own sync.Map and break the serialization guarantee
// (DSN_32 §4.4.4).
type UvManager struct {
	binDir     string // ~/.corpit/bin (matches config.BinDir)
	uvPath     string // ~/.corpit/bin/uv (or uv.exe)
	httpClient *http.Client

	// baseURL overrides uvBaseURL when non-empty. Production callers leave
	// it empty (NewUvManager does not set it); tests inject an httptest
	// server URL to avoid hitting github.com.
	baseURL string

	// pipOpsMu holds one *sync.Mutex per corpName to serialize pip
	// install/uninstall operations on the same venv. PipList (read-only) is
	// safe to run concurrently and does NOT take this lock.
	pipOpsMu sync.Map // corpName (string) -> *sync.Mutex
}

// NewUvManager creates a UvManager. The returned value is intended to be
// stored on the Engine and reused for the lifetime of the process
// (DSN_32 §4.4.5).
func NewUvManager() *UvManager {
	return &UvManager{
		binDir:     config.BinDir(),
		uvPath:     config.UvPath(),
		httpClient: &http.Client{Timeout: 5 * time.Minute},
	}
}

// ---------------------------------------------------------------------------
// Execution surface — uv runtime lazy download + script execution (§4.2.1)
// ---------------------------------------------------------------------------

// GetOrInstallUv ensures the Corpit-managed uv binary is available on disk,
// downloading it on first use. It is idempotent: subsequent calls return the
// cached path without re-downloading.
//
// This is the third-tier fallback used by ResolveUvBinary (when neither an
// explicit user path nor a PATH-discovered uv is available). The Agent
// execution surface (RunScript) calls this directly so Agent-driven script
// execution retains the ability to bootstrap uv even on a fresh install.
func (um *UvManager) GetOrInstallUv(ctx context.Context) (string, error) {
	if info, err := os.Stat(um.uvPath); err == nil && !info.IsDir() {
		return um.uvPath, nil
	}
	return um.installUv(ctx)
}

// installUv downloads, checksum-verifies, extracts and chmod's the pinned uv
// binary into BinDir. On any failure the partially downloaded archive is
// removed before returning the wrapped error.
func (um *UvManager) installUv(ctx context.Context) (string, error) {
	assetName, err := um.detectPlatformAsset()
	if err != nil {
		return "", fmt.Errorf("unsupported platform: %w", err)
	}

	// uv release tags do NOT carry a "v" prefix (verified for 0.11.28).
	base := um.baseURL
	if base == "" {
		base = uvBaseURL
	}
	downloadURL := fmt.Sprintf("%s/%s/%s", base, uvVersion, assetName)
	checksumURL := downloadURL + ".sha256"

	if err := os.MkdirAll(um.binDir, 0o755); err != nil {
		return "", fmt.Errorf("create bin dir: %w", err)
	}

	assetPath := filepath.Join(um.binDir, assetName)
	if err := um.downloadFile(ctx, downloadURL, assetPath); err != nil {
		return "", fmt.Errorf("download uv failed (hint: check network or configure proxy): %w", err)
	}

	expectedChecksum, err := um.downloadChecksum(ctx, checksumURL)
	if err != nil {
		_ = os.Remove(assetPath)
		return "", fmt.Errorf("download checksum failed: %w", err)
	}
	if err := um.verifyChecksum(assetPath, expectedChecksum); err != nil {
		_ = os.Remove(assetPath)
		return "", fmt.Errorf("checksum verification failed: %w", err)
	}

	if err := um.extractArchive(assetPath, um.binDir); err != nil {
		_ = os.Remove(assetPath)
		return "", fmt.Errorf("extract failed: %w", err)
	}

	// Best-effort cleanup of the downloaded archive; failure here is harmless.
	_ = os.Remove(assetPath)

	if runtime.GOOS != "windows" {
		if err := os.Chmod(um.uvPath, 0o755); err != nil {
			return "", fmt.Errorf("chmod uv: %w", err)
		}
	}
	return um.uvPath, nil
}

// detectPlatformAsset maps GOOS/GOARCH to the uv release asset file name
// (tar.gz on Unix, zip on Windows).
func (um *UvManager) detectPlatformAsset() (string, error) {
	var target string
	switch runtime.GOOS {
	case "darwin":
		if runtime.GOARCH == "arm64" {
			target = "aarch64-apple-darwin"
		} else {
			target = "x86_64-apple-darwin"
		}
	case "linux":
		if runtime.GOARCH == "arm64" {
			target = "aarch64-unknown-linux-gnu"
		} else {
			target = "x86_64-unknown-linux-gnu"
		}
	case "windows":
		if runtime.GOARCH == "arm64" {
			target = "aarch64-pc-windows-msvc"
		} else {
			target = "x86_64-pc-windows-msvc"
		}
		return fmt.Sprintf("uv-%s.zip", target), nil
	default:
		return "", fmt.Errorf("unsupported OS: %s", runtime.GOOS)
	}
	return fmt.Sprintf("uv-%s.tar.gz", target), nil
}

// downloadFile streams url to destPath, honouring ctx cancellation.
func (um *UvManager) downloadFile(ctx context.Context, url, destPath string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := um.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d for %s", resp.StatusCode, url)
	}
	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, resp.Body)
	return err
}

// downloadChecksum fetches the .sha256 sidecar file published alongside the
// uv release asset. The file format is "<hex>  <filename>" — only the first
// whitespace-separated token is the hex digest.
func (um *UvManager) downloadChecksum(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := um.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected status %d for %s", resp.StatusCode, url)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	// checksum file format: "<hex>  <filename>"
	fields := strings.Fields(string(body))
	if len(fields) < 1 {
		return "", fmt.Errorf("empty checksum file")
	}
	return fields[0], nil
}

// verifyChecksum computes the SHA-256 of the downloaded asset and compares it
// (case-insensitively) to the expected hex digest.
func (um *UvManager) verifyChecksum(path, expectedHex string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actual, expectedHex) {
		return fmt.Errorf("checksum mismatch: expected %s, got %s", expectedHex, actual)
	}
	return nil
}

// extractArchive extracts the uv binary from a tar.gz (Unix) or zip (Windows)
// archive into destDir. Only the uv / uv.exe entry is extracted; the rest of
// the archive (man pages, shell completion) is discarded to keep the bin dir
// minimal.
func (um *UvManager) extractArchive(archivePath, destDir string) error {
	target := uvBinaryName()
	if strings.HasSuffix(archivePath, ".zip") {
		return extractUvFromZip(archivePath, destDir, target)
	}
	return extractUvFromTarGz(archivePath, destDir, target)
}

// extractUvFromTarGz walks a gzip'd tar archive and writes the uv entry to
// destDir/target.
func extractUvFromTarGz(archivePath, destDir, target string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if filepath.Base(hdr.Name) != target {
			continue
		}
		outPath := filepath.Join(destDir, target)
		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, tr); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
	return fmt.Errorf("uv binary %q not found in archive", target)
}

// extractUvFromZip walks a zip archive and writes the uv.exe entry to
// destDir/target.
func extractUvFromZip(archivePath, destDir, target string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, zf := range zr.File {
		if filepath.Base(zf.Name) != target {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		outPath := filepath.Join(destDir, target)
		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			rc.Close()
			return err
		}
		if _, err := io.Copy(out, rc); err != nil {
			rc.Close()
			out.Close()
			return err
		}
		rc.Close()
		return out.Close()
	}
	return fmt.Errorf("uv binary %q not found in archive", target)
}

// ScriptResult is the structured return value of RunScript. When the script
// emits a single JSON object on stdout with exit code 0, Result holds the
// parsed object.
type ScriptResult struct {
	Stdout   string         `json:"stdout"`
	Stderr   string         `json:"stderr"`
	ExitCode int            `json:"exit_code"`
	Result   map[string]any `json:"result,omitempty"`
}

// RunScript executes a pre-registered Python script via `uv run --script`,
// letting uv honour the script's PEP 723 metadata to auto-install
// dependencies in an isolated ephemeral environment.
//
// Per DSN_32 §4.2.1 (second-round revision note), RunScript intentionally
// keeps calling GetOrInstallUv directly: the execution surface must retain
// its ability to bootstrap uv from a cold install, independent of the
// management-plane three-tier resolver.
//
// argsJSON is passed verbatim as a single argv element after --json-args —
// the script is responsible for json.loads-ing it. Never concatenate args
// into the command line; this keeps the surface shell-injection-free.
func (um *UvManager) RunScript(ctx context.Context, scriptName, argsJSON string) (*ScriptResult, error) {
	uvPath, err := um.GetOrInstallUv(ctx)
	if err != nil {
		return nil, err
	}
	scriptPath := filepath.Join(config.PyscriptsDir(), scriptName+".py")
	if _, err := os.Stat(scriptPath); err != nil {
		return nil, fmt.Errorf("script not found: %s: %w", scriptName, err)
	}

	// uv run --script <path> -- --json-args '<json>'
	// The argsJSON is a single argv element; it never reaches a shell.
	cmd := exec.CommandContext(ctx, uvPath, "run", scriptPath, "--json-args", argsJSON)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
			err = nil // exit code captured; surface as part of ScriptResult
		} else {
			return nil, fmt.Errorf("run script %s: %w", scriptName, err)
		}
	}

	result := &ScriptResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode,
	}
	if exitCode == 0 && stdout.Len() > 0 {
		var parsed map[string]any
		if json.Unmarshal(stdout.Bytes(), &parsed) == nil {
			result.Result = parsed
		}
	}
	return result, nil
}

// ---------------------------------------------------------------------------
// Management surface — three-tier binary resolution (§4.4.1)
// ---------------------------------------------------------------------------

// UvBinaryResolution holds the result of uv binary path resolution. Returned
// by ResolveUvBinary for both management-API display and internal pip/venv
// operations.
type UvBinaryResolution struct {
	Source       string              `json:"source"`        // "explicit" | "system" | "corpit-managed" | "not-found"
	Path         string              `json:"path"`          // resolved binary path (empty if not-found)
	Version      string              `json:"version"`       // `uv --version` output (empty if not-found)
	ExplicitPath string              `json:"explicit_path"` // user-configured path from app_settings (may be empty)
	SystemUv     *SystemUvDetection  `json:"system_uv"`     // OS detection result (always populated for display)
}

// SystemUvDetection is the result of searching for uv on the system PATH.
type SystemUvDetection struct {
	Found   bool   `json:"found"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
}

// ResolveUvBinary resolves the uv binary path using three-tier priority
// (DSN_32 §4.4.1):
//
//  1. User-configured explicit path (from app_settings DB key "uv.binary_path")
//  2. OS-detected uv on PATH (exec.LookPath("uv"))
//  3. Corpit-managed (~/.corpit/bin/uv):
//     - allowDownload=true  → download via GetOrInstallUv if missing
//     - allowDownload=false → os.Stat only; return Source="not-found" if missing
//
// allowDownload=false MUST be used by read-only operations (GetUvStatus,
// DetectSystemUv, GetPythonEnvStatus, ListPythonPackages) so that merely
// viewing the settings page never triggers a ~30MB download. Write operations
// (CreatePersistentEnv, PipInstall, PipUninstall) pass allowDownload=true.
//
// This split only affects the MANAGEMENT API path. The Agent execution
// surface (RunScript) still calls GetOrInstallUv directly — do NOT change
// RunScript's behaviour based on this parameter.
//
// explicitPath is read by the caller from app_settings and passed in,
// keeping UvManager decoupled from the settings repository.
func (um *UvManager) ResolveUvBinary(ctx context.Context, explicitPath string, allowDownload bool) (*UvBinaryResolution, error) {
	// Always detect system uv for display purposes (even if explicit wins).
	sysUv := um.DetectSystemUv(ctx)

	// Tier 1: explicit user configuration.
	if explicitPath != "" {
		if info, err := os.Stat(explicitPath); err == nil && !info.IsDir() {
			return &UvBinaryResolution{
				Source:       "explicit",
				Path:         explicitPath,
				Version:      um.getUvVersion(ctx, explicitPath),
				ExplicitPath: explicitPath,
				SystemUv:     sysUv,
			}, nil
		}
		// Invalid explicit path → fall through to other tiers. The status
		// endpoint still surfaces ExplicitPath so the UI can prompt the user
		// to fix it.
	}

	// Tier 2: system uv on PATH.
	if sysUv.Found {
		return &UvBinaryResolution{
			Source:       "system",
			Path:         sysUv.Path,
			Version:      sysUv.Version,
			ExplicitPath: explicitPath,
			SystemUv:     sysUv,
		}, nil
	}

	// Tier 3: Corpit-managed (~/.corpit/bin/uv).
	if !allowDownload {
		if info, err := os.Stat(um.uvPath); err == nil && !info.IsDir() {
			return &UvBinaryResolution{
				Source:       "corpit-managed",
				Path:         um.uvPath,
				Version:      um.getUvVersion(ctx, um.uvPath),
				ExplicitPath: explicitPath,
				SystemUv:     sysUv,
			}, nil
		}
		// not-found is NOT an error for read-only resolution — callers use
		// the Source field to render an "install uv" prompt instead.
		return &UvBinaryResolution{
			Source:       "not-found",
			ExplicitPath: explicitPath,
			SystemUv:     sysUv,
		}, nil
	}

	// Write path: download if missing.
	corpitPath, err := um.GetOrInstallUv(ctx)
	if err != nil {
		return &UvBinaryResolution{
			Source:       "not-found",
			ExplicitPath: explicitPath,
			SystemUv:     sysUv,
		}, fmt.Errorf("uv binary not available: %w", err)
	}
	return &UvBinaryResolution{
		Source:       "corpit-managed",
		Path:         corpitPath,
		Version:      um.getUvVersion(ctx, corpitPath),
		ExplicitPath: explicitPath,
		SystemUv:     sysUv,
	}, nil
}

// DetectSystemUv searches for uv on PATH using exec.LookPath. Does NOT
// trigger any download. Safe to call repeatedly.
//
// The ctx parameter drives the best-effort `uv --version` invocation so the
// caller's request cancellation is honoured; it MUST NOT be context.Background
// in a request path (DSN_32 follow-up: previously this spawned its own
// context.Background(), ignoring client cancellation). A defensive upper
// bound is still applied so a hung uv cannot stall the read path even when
// the caller's ctx has no deadline.
func (um *UvManager) DetectSystemUv(ctx context.Context) *SystemUvDetection {
	path, err := exec.LookPath("uv")
	if err != nil {
		return &SystemUvDetection{Found: false}
	}
	// Best-effort version; if it fails, still report found. Bound the
	// version probe at 5s so a hung uv does not stall the read path even
	// when the caller's ctx has no deadline.
	versionCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return &SystemUvDetection{
		Found:   true,
		Path:    path,
		Version: um.getUvVersion(versionCtx, path),
	}
}

// getUvVersion runs `uv --version` and returns the trimmed output. Returns
// empty string on any error (non-fatal — the binary may still be usable).
func (um *UvManager) getUvVersion(ctx context.Context, uvPath string) string {
	cmd := exec.CommandContext(ctx, uvPath, "--version")
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// ---------------------------------------------------------------------------
// Management surface — persistent per-corp environment lifecycle (§4.4.2)
// ---------------------------------------------------------------------------

// CreatePersistentEnv creates a uv virtual environment at the corp's uv-env
// path. Equivalent to: `uv venv ~/.corpit/corps/{corp}/uv-env/`.
//
// uv automatically downloads a compatible Python runtime if none is available
// locally (uv manages its own Python downloads in its cache).
func (um *UvManager) CreatePersistentEnv(ctx context.Context, uvPath, corpName string) error {
	envDir := config.CorpUvEnvDir(corpName)
	if err := os.MkdirAll(filepath.Dir(envDir), 0o755); err != nil {
		return fmt.Errorf("create env parent dir: %w", err)
	}
	cmd := exec.CommandContext(ctx, uvPath, "venv", envDir)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("uv venv failed: %w\n%s", err, string(output))
	}
	return nil
}

// PersistentEnvExists reports whether the corp's persistent environment has
// been created (by checking for the Python interpreter inside the venv).
func (um *UvManager) PersistentEnvExists(corpName string) bool {
	pythonPath := config.CorpUvEnvPython(corpName)
	info, err := os.Stat(pythonPath)
	return err == nil && !info.IsDir()
}

// ---------------------------------------------------------------------------
// Management surface — uv pip subcommand wrappers (§4.4.3)
// ---------------------------------------------------------------------------

// PipPackage represents an installed Python package in the persistent env.
type PipPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// PipList lists installed packages in the corp's persistent environment via
// `uv pip list --python {env_python}` and parses the two-column
// (Package, Version) table output.
func (um *UvManager) PipList(ctx context.Context, uvPath, corpName string) ([]PipPackage, error) {
	if !um.PersistentEnvExists(corpName) {
		return nil, ErrEnvNotInitialized
	}
	pythonPath := config.CorpUvEnvPython(corpName)
	cmd := exec.CommandContext(ctx, uvPath, "pip", "list", "--python", pythonPath)
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("uv pip list failed: %w", err)
	}
	return parsePipList(string(output)), nil
}

// parsePipList parses `uv pip list` table output into a PipPackage slice.
//
// Input format (uv 0.11.28 emits both header AND a dashed separator):
//
//	Package         Version
//	--------------- -------
//	httpx           0.27.0
//	...
//
// The function skips:
//   - the "Package Version" header (EqualFold on the first field),
//   - the dashed separator (first field starts with "-").
func parsePipList(stdout string) []PipPackage {
	stdout = strings.TrimSpace(stdout)
	if stdout == "" {
		return nil
	}
	lines := strings.Split(stdout, "\n")
	var packages []PipPackage
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if strings.EqualFold(fields[0], "Package") {
			continue
		}
		if strings.HasPrefix(fields[0], "-") {
			continue
		}
		packages = append(packages, PipPackage{
			Name:    fields[0],
			Version: fields[1],
		})
	}
	return packages
}

// PipInstall installs one or more packages into the corp's persistent
// environment via `uv pip install --python {env_python} -- {packages...}`.
//
// The `--` separator is a defence-in-depth measure: it forces everything after
// it to be parsed as positional package specifiers, never as uv flags. So even
// if a malicious package specifier shaped like `--index-url http://evil` were
// to slip past the handler-level validatePackageName check, uv itself would
// reject it as an invalid package name rather than honouring it as a flag
// (verified against uv 0.11.x: "Expected package name starting with an
// alphanumeric character, found `-`"). The handler-level check remains the
// primary defence because it gives the operator a clean 400 instead of a
// stderr dump.
//
// Uses exit code for success/failure determination; stderr is captured for
// error messages. The caller MUST acquire the per-corp lock (CorpLock) before
// calling to serialize concurrent writes to the same venv.
func (um *UvManager) PipInstall(ctx context.Context, uvPath, corpName string, packages []string) error {
	if !um.PersistentEnvExists(corpName) {
		return ErrEnvNotInitialized
	}
	if len(packages) == 0 {
		return fmt.Errorf("no packages specified")
	}
	pythonPath := config.CorpUvEnvPython(corpName)
	args := make([]string, 0, len(packages)+5)
	args = append(args, "pip", "install")
	args = append(args, "--python", pythonPath)
	args = append(args, "--")
	args = append(args, packages...)

	cmd := exec.CommandContext(ctx, uvPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("uv pip install failed: %w\n%s", err, stderr.String())
	}
	return nil
}

// PipUninstall removes a single package from the corp's persistent
// environment via `uv pip uninstall {package} --python {env_python}`. The
// caller MUST acquire the per-corp lock (CorpLock) before calling.
func (um *UvManager) PipUninstall(ctx context.Context, uvPath, corpName, packageName string) error {
	if !um.PersistentEnvExists(corpName) {
		return ErrEnvNotInitialized
	}
	pythonPath := config.CorpUvEnvPython(corpName)
	cmd := exec.CommandContext(ctx, uvPath, "pip", "uninstall", packageName, "--python", pythonPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("uv pip uninstall failed: %w\n%s", err, stderr.String())
	}
	return nil
}

// ---------------------------------------------------------------------------
// Management surface — per-corp serialization (§4.4.4)
// ---------------------------------------------------------------------------

// CorpLock acquires the per-corp mutex and returns an unlock function. The
// caller MUST defer the returned function. Exported because handlers live in
// a different package (internal/api).
//
// MUST be called on the shared UvManager singleton (Engine.UvManager), never
// on a per-request NewUvManager() instance — the sync.Map is an instance
// field and per-request instances would each get their own map, defeating the
// serialization guarantee.
func (um *UvManager) CorpLock(corpName string) func() {
	actual, _ := um.pipOpsMu.LoadOrStore(corpName, &sync.Mutex{})
	mu := actual.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
