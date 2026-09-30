//go:build eval

package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/uvbridge"
)

// FakeUv is a CI-safe engine.UvBridge test double for the Agent execution
// surface (TC-S1). Production UvManager.RunScript bootstraps uv on first use
// (a ~30MB network download) and resolves the script directory via the
// CWD-relative config.PyscriptsDir() — both unusable in a keyless, hermetic
// CI run. FakeUv keeps the real execution semantics and removes exactly those
// two hazards:
//
//   - RunScript executes the REAL whitelisted script file with the system
//     python3 (same argv shape: <script> --json-args <json>), so the greeting
//     in TC-S1 is produced by actual Python, never canned Go output.
//   - The script path is resolved from runtime.Caller (repository-absolute),
//     NOT from the process CWD — go test runs with CWD set to the package
//     directory (tests/eval), which previously caused shared-path conflicts
//     (see the uv_cov1_test.go t.Chdir fix). Nothing is written into any
//     package directory.
//
// Every other UvBridge method returns a zero value: the scenario never
// touches the management surface (venv/pip/three-tier resolution).
type FakeUv struct {
	pythonBin string // absolute path to python3, resolved once at construction
}

// compile-time interface guard: FakeUv must be injectable into Engine.UvManager.
var _ engine.UvBridge = (*FakeUv)(nil)

// NewFakeUv constructs the double. It resolves python3 up front — in the
// test goroutine — and skips the test when no interpreter exists (the only
// permitted skip: without python3 there is no real execution to assert).
func NewFakeUv(t *testing.T) *FakeUv {
	t.Helper()
	bin, err := exec.LookPath("python3")
	if err != nil {
		t.Skipf("python3 not available on PATH (%v); TC-S1 requires a real Python interpreter to execute hello_world.py", err)
	}
	return &FakeUv{pythonBin: bin}
}

// repoPyscriptsDir resolves <repo>/internal/mcp/pyscripts from this file's
// location. runtime.Caller gives a repository-absolute path independent of
// the process working directory, so the fake never depends on go test's CWD.
func repoPyscriptsDir() (string, error) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		return "", fmt.Errorf("runtime.Caller failed")
	}
	// thisFile = <repo>/tests/eval/fakeuv.go → repo root is two levels up.
	return filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))), "internal", "mcp", "pyscripts"), nil
}

// RunScript mirrors uvbridge.UvManager.RunScript semantics with python3 in
// place of `uv run`: existence pre-check on the script file, args delivered
// as a single argv element after --json-args (never near a shell), exit code
// captured into ScriptResult, stdout JSON parsed into Result on exit 0.
func (f *FakeUv) RunScript(ctx context.Context, scriptName, argsJSON string) (*uvbridge.ScriptResult, error) {
	scriptsDir, err := repoPyscriptsDir()
	if err != nil {
		return nil, err
	}
	scriptPath := filepath.Join(scriptsDir, scriptName+".py")
	if _, err := os.Stat(scriptPath); err != nil {
		return nil, fmt.Errorf("script not found: %s: %w", scriptName, err)
	}

	cmd := exec.CommandContext(ctx, f.pythonBin, scriptPath, "--json-args", argsJSON)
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

	result := &uvbridge.ScriptResult{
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

// --- management surface: zero values, never reached by the scenario ---

func (f *FakeUv) GetOrInstallUv(_ context.Context) (string, error) {
	return "", fmt.Errorf("FakeUv: GetOrInstallUv not supported (would download)")
}

func (f *FakeUv) ResolveUvBinary(_ context.Context, _ string, _ bool) (*uvbridge.UvBinaryResolution, error) {
	return &uvbridge.UvBinaryResolution{Source: "not-found"}, nil
}

func (f *FakeUv) DetectSystemUv(_ context.Context) *uvbridge.SystemUvDetection {
	return &uvbridge.SystemUvDetection{Found: false}
}

func (f *FakeUv) CreatePersistentEnv(_ context.Context, _, _ string) error {
	return fmt.Errorf("FakeUv: CreatePersistentEnv not supported")
}

func (f *FakeUv) PersistentEnvExists(_ string) bool { return false }

func (f *FakeUv) PipList(_ context.Context, _, _ string) ([]uvbridge.PipPackage, error) {
	return nil, fmt.Errorf("FakeUv: PipList not supported")
}

func (f *FakeUv) PipInstall(_ context.Context, _, _ string, _ []string) error {
	return fmt.Errorf("FakeUv: PipInstall not supported")
}

func (f *FakeUv) PipUninstall(_ context.Context, _, _, _ string) error {
	return fmt.Errorf("FakeUv: PipUninstall not supported")
}

func (f *FakeUv) CorpLock(_ string) func() { return func() {} }
