package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/internal/uvbridge"
)

// ---------------------------------------------------------------------------
// DSN_32 §12 — Management-plane REST API for the uv Python bridge.
//
// Routes:
//
//	GET    /settings/uv                       GetUvStatus
//	PUT    /settings/uv                       SetUvPath
//	POST   /settings/uv/detect                DetectSystemUv
//	POST   /corps/:id/python-env              CreatePythonEnv
//	GET    /corps/:id/python-env              GetPythonEnvStatus
//	GET    /corps/:id/python-env/packages     ListPythonPackages
//	POST   /corps/:id/python-env/packages     InstallPythonPackage
//	DELETE /corps/:id/python-env/packages/:pkg UninstallPythonPackage
//
// All handlers access the shared UvManager singleton via h.eng.UvManager
// (DSN_32 §4.4.5). The per-corp mutex is an instance field on UvManager, so
// instantiating it per-request would break serialization (DSN_32 §4.4.4).
//
// Read-only handlers (GetUvStatus/DetectSystemUv/GetPythonEnvStatus/
// ListPythonPackages) pass allowDownload=false so a status check NEVER
// triggers a ~30MB download. Write handlers (CreatePythonEnv/
// InstallPythonPackage/UninstallPythonPackage) pass allowDownload=true so
// uv is bootstrapped on demand (DSN_32 §4.4.1).
// ---------------------------------------------------------------------------

// --- uv binary DTOs (DSN_32 §12.2.1) ---

type uvBinaryStatusDTO struct {
	Source       string                      `json:"source"`
	Path         string                      `json:"path"`
	Version      string                      `json:"version"`
	ExplicitPath string                      `json:"explicit_path"`
	SystemUv     *uvbridge.SystemUvDetection `json:"system_uv"`
}

type setUvPathReq struct {
	BinaryPath string `json:"binary_path"`
}

type systemUvDTO struct {
	Found   bool   `json:"found"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
}

// --- python env DTOs ---

type pythonEnvStatusDTO struct {
	Exists        bool   `json:"exists"`
	Path          string `json:"path,omitempty"`
	PythonVersion string `json:"python_version,omitempty"`
}

type pipPackageDTO struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type installPackageReq struct {
	Packages []string `json:"packages"`
}

// packageNameRe is the primary defence against flag injection through the
// packages array (DSN_32 QA P1). A package specifier accepted by this regex
// is structurally incapable of being parsed as a uv/pip flag: it must start
// with an alphanumeric character, so `--index-url`, `-e`, `--pre`, etc. are
// rejected before reaching uv.
//
// The grammar (PEP 508 subset) accepted:
//
//	<name>[<extras>][<version-specifier>]
//
// where:
//   - name:     [A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?  (canonical PyPI name)
//   - extras:   [e1,e2,...]  each ei is a bare name token (no version spec)
//   - version:  one of == != >= <= ~= < > === followed by a PEP 440-ish token
//
// Compound specifiers with commas (e.g. "requests>=2.20,<3.0") and
// environment markers ("; python_version<'3.9'") are intentionally out of
// scope: the management-plane install endpoint accepts one specifier per
// array element, and operators needing compound constraints can use a
// requirements file via the uv CLI directly.
var packageNameRe = regexp.MustCompile(
	`^` +
		// core name: start alphanumeric, optionally more [A-Za-z0-9._-] ending alphanumeric.
		`[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?` +
		// optional extras: [extra1,extra2,...]
		`(?:\[[A-Za-z0-9._-]+(?:,[A-Za-z0-9._-]+)*\])?` +
		// optional single version specifier
		`(?:(?:==|!=|>=|<=|~=|===|<|>)[A-Za-z0-9_!.*+]+)?` +
		`$`,
)

// ValidatePackageName checks a single package specifier against packageNameRe.
// Any value starting with "-" (a flag-shaped token) is rejected explicitly so
// the error message makes the injection attempt obvious; other mismatches get
// a generic invalid-name error.
//
// Returned errors are user-facing (HTTP 400 bodies) and must not leak
// internals. Exported so handler-layer tests (in the handlers_test package)
// and future callers can exercise the rule directly.
func ValidatePackageName(pkg string) error {
	if pkg == "" {
		return fmt.Errorf("invalid package name: (empty)")
	}
	// Explicit flag rejection — makes the threat obvious in logs/error bodies.
	// (The regex would also reject these, but with a less actionable message.)
	if pkg[0] == '-' {
		return fmt.Errorf("invalid package name: %s (must not start with '-')", pkg)
	}
	if !packageNameRe.MatchString(pkg) {
		return fmt.Errorf("invalid package name: %s", pkg)
	}
	return nil
}

// resolveCorpName converts the :id route param into a corp name. Returns
// fiber.NewError(404) when the corp lookup fails so callers can `return ..., err`.
//
// NOTE on DSN deviation (DSN_32 §12.2 note 5): the design assumed
// `h.eng.CorpManager.GetCorpName(ctx, corpID)` existed. It does not — only
// GetCorp(ctx, id) is available, returning *repository.Corp. We read .Name
// from it, which is the same data the DSN intended to surface. Behaviour
// matches the DSN; only the spelling differs.
func (h *Handler) resolveCorpName(ctx context.Context, corpID string) (string, error) {
	corp, err := h.eng.CorpManager.GetCorp(ctx, corpID)
	if err != nil || corp == nil {
		return "", fiber.NewError(fiber.StatusNotFound, "corp not found")
	}
	return corp.Name, nil
}

// readExplicitUvPath fetches the user-configured uv binary path from the
// global app_settings table. A missing key is NOT an error (returns "").
// If the repo is unset (defensive — tests with bare engines), returns "".
func (h *Handler) readExplicitUvPath(ctx context.Context) string {
	if h.eng.AppSettingsRepo == nil {
		return ""
	}
	v, err := h.eng.AppSettingsRepo.Get(ctx, repository.AppSettingsKeyUvBinaryPath)
	if err != nil {
		h.logger.Warn("app_settings read uv.binary_path failed", "error", err)
		return ""
	}
	return v
}

// ---------------------------------------------------------------------------
// uv binary path handlers (DSN_32 §12.2.2)
// ---------------------------------------------------------------------------

// GetUvStatus returns the current uv binary resolution status.
// GET /api/v1/settings/uv
//
// Read-only: uses allowDownload=false so viewing status NEVER triggers a
// download (DSN_32 §4.4.1 critical regression guard).
func (h *Handler) GetUvStatus(c fiber.Ctx) error {
	ctx := c.Context()

	explicitPath := h.readExplicitUvPath(ctx)
	resolution, err := h.eng.UvManager.ResolveUvBinary(ctx, explicitPath, false)
	if err != nil && resolution == nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	// not-found is NOT an error: the frontend renders an "install uv" prompt.
	return c.JSON(uvBinaryStatusDTO{
		Source:       resolution.Source,
		Path:         resolution.Path,
		Version:      resolution.Version,
		ExplicitPath: resolution.ExplicitPath,
		SystemUv:     resolution.SystemUv,
	})
}

// SetUvPath sets the explicit uv binary path in global app_settings.
// PUT /api/v1/settings/uv  body: {"binary_path": "/usr/local/bin/uv"}
//
// Empty string clears the explicit path (revert to auto-detection).
// Delegates to GetUvStatus for the response so callers see the new state.
func (h *Handler) SetUvPath(c fiber.Ctx) error {
	var req setUvPathReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	// Validate path exists (if non-empty). An empty path is a legitimate
	// "clear the override" signal and must NOT be rejected.
	if req.BinaryPath != "" {
		info, err := os.Stat(req.BinaryPath)
		if err != nil || info.IsDir() {
			return fiber.NewError(fiber.StatusBadRequest,
				fmt.Sprintf("uv binary not found at path: %s", req.BinaryPath))
		}
	}

	ctx := c.Context()
	if err := h.eng.AppSettingsRepo.Set(ctx,
		repository.AppSettingsKeyUvBinaryPath, req.BinaryPath); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	// Return updated status so the UI reflects the new resolution.
	return h.GetUvStatus(c)
}

// DetectSystemUv triggers OS-level uv detection (exec.LookPath).
// POST /api/v1/settings/uv/detect
//
// Read-only: DetectSystemUv only runs exec.LookPath, never downloads.
func (h *Handler) DetectSystemUv(c fiber.Ctx) error {
	detection := h.eng.UvManager.DetectSystemUv(c.Context())
	return c.JSON(systemUvDTO{
		Found:   detection.Found,
		Path:    detection.Path,
		Version: detection.Version,
	})
}

// ---------------------------------------------------------------------------
// Persistent per-corp Python environment handlers (DSN_32 §12.2.3)
// ---------------------------------------------------------------------------

// CreatePythonEnv creates/initializes the corp's persistent Python environment.
// POST /api/v1/corps/:id/python-env
//
// Idempotent: if the env already exists, returns current status without error.
// Write op: passes allowDownload=true so uv is bootstrapped on demand.
func (h *Handler) CreatePythonEnv(c fiber.Ctx) error {
	corpID := c.Params("id")
	if corpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
	}

	ctx, cancel := context.WithTimeout(c.Context(), 120*time.Second)
	defer cancel()

	corpName, err := h.resolveCorpName(ctx, corpID)
	if err != nil {
		return err
	}

	explicitPath := h.readExplicitUvPath(ctx)
	resolution, err := h.eng.UvManager.ResolveUvBinary(ctx, explicitPath, true)
	if err != nil {
		return fiber.NewError(fiber.StatusServiceUnavailable,
			"uv binary not available: "+err.Error())
	}

	if !h.eng.UvManager.PersistentEnvExists(corpName) {
		if err := h.eng.UvManager.CreatePersistentEnv(ctx, resolution.Path, corpName); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
	}

	return c.JSON(pythonEnvStatusDTO{
		Exists: true,
		Path:   config.CorpUvEnvDir(corpName),
	})
}

// GetPythonEnvStatus returns the corp's persistent environment status.
// GET /api/v1/corps/:id/python-env
//
// Read-only: only runs PersistentEnvExists (os.Stat on the python binary),
// does NOT invoke ResolveUvBinary, so neither network nor uv binary are
// involved.
func (h *Handler) GetPythonEnvStatus(c fiber.Ctx) error {
	corpID := c.Params("id")
	if corpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
	}
	ctx := c.Context()

	corpName, err := h.resolveCorpName(ctx, corpID)
	if err != nil {
		return err
	}

	exists := h.eng.UvManager.PersistentEnvExists(corpName)
	dto := pythonEnvStatusDTO{Exists: exists}
	if exists {
		dto.Path = config.CorpUvEnvDir(corpName)
	}
	return c.JSON(dto)
}

// ListPythonPackages lists installed packages in the corp's persistent env.
// GET /api/v1/corps/:id/python-env/packages
//
// Read-only: passes allowDownload=false so viewing the package list never
// triggers a uv download.
func (h *Handler) ListPythonPackages(c fiber.Ctx) error {
	corpID := c.Params("id")
	if corpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
	}

	ctx, cancel := context.WithTimeout(c.Context(), 30*time.Second)
	defer cancel()

	corpName, err := h.resolveCorpName(ctx, corpID)
	if err != nil {
		return err
	}

	if !h.eng.UvManager.PersistentEnvExists(corpName) {
		return fiber.NewError(fiber.StatusPreconditionFailed,
			"persistent environment not initialized; POST /python-env first")
	}

	explicitPath := h.readExplicitUvPath(ctx)
	resolution, err := h.eng.UvManager.ResolveUvBinary(ctx, explicitPath, false)
	if err != nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, err.Error())
	}

	packages, err := h.eng.UvManager.PipList(ctx, resolution.Path, corpName)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	dtos := make([]pipPackageDTO, len(packages))
	for i, p := range packages {
		dtos[i] = pipPackageDTO{Name: p.Name, Version: p.Version}
	}
	return c.JSON(fiber.Map{"packages": dtos})
}

// InstallPythonPackage installs one or more packages into the corp's env.
// POST /api/v1/corps/:id/python-env/packages  body: {"packages": ["httpx"]}
//
// Synchronous: blocks until install completes or times out (300s). Write op
// (allowDownload=true). Acquires the per-corp lock to serialize concurrent
// writes to the same venv.
func (h *Handler) InstallPythonPackage(c fiber.Ctx) error {
	corpID := c.Params("id")
	if corpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
	}

	var req installPackageReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if len(req.Packages) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "packages array is required")
	}
	// Defence against flag injection (DSN_32 QA P1): every entry must be a
	// structurally-valid package specifier. This blocks `--index-url`,
	// `--extra-index-url`, `--pre`, `-e .`, `--token` and any other token uv
	// would otherwise interpret as a flag. The `--` separator added by
	// PipInstall is the secondary defence; this validation is primary because
	// it yields a clean 400 instead of a uv stderr dump.
	for _, pkg := range req.Packages {
		if err := ValidatePackageName(pkg); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
	}

	ctx, cancel := context.WithTimeout(c.Context(), 300*time.Second)
	defer cancel()

	corpName, err := h.resolveCorpName(ctx, corpID)
	if err != nil {
		return err
	}

	if !h.eng.UvManager.PersistentEnvExists(corpName) {
		return fiber.NewError(fiber.StatusPreconditionFailed,
			"persistent environment not initialized; POST /python-env first")
	}

	explicitPath := h.readExplicitUvPath(ctx)
	resolution, err := h.eng.UvManager.ResolveUvBinary(ctx, explicitPath, true)
	if err != nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, err.Error())
	}

	// Serialize concurrent writes to this corp's venv (must use shared
	// singleton — see DSN_32 §4.4.4).
	unlock := h.eng.UvManager.CorpLock(corpName)
	defer unlock()

	installErr := h.eng.UvManager.PipInstall(ctx, resolution.Path, corpName, req.Packages)
	if installErr != nil {
		h.logPipEvent(ctx, "python_package.install_failed", corpName, req.Packages, installErr)
		// Sentinel env-not-initialized should surface as 412, not 500.
		if errors.Is(installErr, uvbridge.ErrEnvNotInitialized) {
			return fiber.NewError(fiber.StatusPreconditionFailed, installErr.Error())
		}
		return fiber.NewError(fiber.StatusInternalServerError, installErr.Error())
	}

	h.logPipEvent(ctx, "python_package.installed", corpName, req.Packages, nil)
	return c.JSON(fiber.Map{"installed": req.Packages})
}

// UninstallPythonPackage removes a package from the corp's env.
// DELETE /api/v1/corps/:id/python-env/packages/:pkg
//
// Write op (allowDownload=true). Acquires the per-corp lock.
func (h *Handler) UninstallPythonPackage(c fiber.Ctx) error {
	corpID := c.Params("id")
	if corpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
	}
	pkg := c.Params("pkg")
	if pkg == "" {
		return fiber.NewError(fiber.StatusBadRequest, "package name is required")
	}

	ctx, cancel := context.WithTimeout(c.Context(), 60*time.Second)
	defer cancel()

	corpName, err := h.resolveCorpName(ctx, corpID)
	if err != nil {
		return err
	}

	if !h.eng.UvManager.PersistentEnvExists(corpName) {
		return fiber.NewError(fiber.StatusPreconditionFailed,
			"persistent environment not initialized; POST /python-env first")
	}

	explicitPath := h.readExplicitUvPath(ctx)
	resolution, err := h.eng.UvManager.ResolveUvBinary(ctx, explicitPath, true)
	if err != nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, err.Error())
	}

	unlock := h.eng.UvManager.CorpLock(corpName)
	defer unlock()

	uninstallErr := h.eng.UvManager.PipUninstall(ctx, resolution.Path, corpName, pkg)
	if uninstallErr != nil {
		h.logPipEvent(ctx, "python_package.uninstall_failed", corpName, []string{pkg}, uninstallErr)
		if errors.Is(uninstallErr, uvbridge.ErrEnvNotInitialized) {
			return fiber.NewError(fiber.StatusPreconditionFailed, uninstallErr.Error())
		}
		return fiber.NewError(fiber.StatusInternalServerError, uninstallErr.Error())
	}

	h.logPipEvent(ctx, "python_package.uninstalled", corpName, []string{pkg}, nil)
	return c.JSON(fiber.Map{"ok": true})
}

// logPipEvent writes a pip-operation audit entry to TWO sinks (DSN_32 §4.5,
// §6.5 and QA verification criterion):
//
//  1. The slog component logger (serve.log) — for operators tailing the log
//     file. Preserved from the MVP implementation.
//  2. The audit_logs DB table via h.eng.AuditLogger — so the event shows up
//     in `GET /api/v1/logs` (the original DSN_32 §4.5 expectation that the
//     MVP implementation missed; this is the P2 fix).
//
// The action argument is a canonical "<entity>.<verb>" string
// (e.g. "python_package.installed") that becomes the audit_logs.action
// column, so the action query filter on /logs works. The detail JSON carries
// corp name, package list, and (for failures) the error message — packages
// are serialised as a JSON array because the audit_logs schema has a single
// free-form Detail text column (no dedicated packages column).
//
// agentID is "" because these are operator-driven management-plane actions,
// not agent activity — same convention AuditLogger uses for room.* events.
func (h *Handler) logPipEvent(ctx context.Context, action, corpName string, packages []string, err error) {
	// Sink 1: slog (serve.log). Always best-effort.
	if h.logger != nil {
		attrs := []any{
			slog.String("event", action),
			slog.String("corp", corpName),
			slog.Any("packages", packages),
		}
		if err != nil {
			attrs = append(attrs, slog.String("error", err.Error()))
		}
		h.logger.Info("python package "+action, attrs...)
	}

	// Sink 2: audit_logs DB row, read back by GET /api/v1/logs.
	// Guard against a bare engine (defensive — matches mcp.auditToolCall).
	if h.eng == nil || h.eng.AuditLogger == nil {
		return
	}
	detail := map[string]any{
		"corp":     corpName,
		"packages": packages,
	}
	if err != nil {
		detail["error"] = err.Error()
	}
	h.eng.AuditLogger.Log(ctx, "", action, detail)
}
