package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/internal/uvbridge"
)

// stubUv is a configurable stand-in for *uvbridge.UvManager. Tests set the
// fields to drive specific resolutions / env states and capture which
// methods were called with which arguments.
type stubUv struct {
	mu sync.Mutex

	// Resolution to return from ResolveUvBinary. resolveCalls records args
	// of every call so tests can assert on allowDownload routing.
	resolveRes   *uvbridge.UvBinaryResolution
	resolveErr   error
	resolveCalls []resolveCall

	detectRes *uvbridge.SystemUvDetection

	persistentExists map[string]bool
	createErr        error
	createCalls      []createCall

	pipListPkgs     []uvbridge.PipPackage
	pipListErr      error
	pipInstallErr   error
	pipUninstErr    error
	pipInstallCalls []pipInstallCall

	// corpLockCalls records each corpName passed to CorpLock;
	// corpLockUnlock counts how many times the returned unlock ran.
	corpLockCalls  []string
	corpLockUnlock atomic.Int32
}

type (
	resolveCall struct {
		explicit      string
		allowDownload bool
	}
	createCall     struct{ uvPath, corpName string }
	pipInstallCall struct {
		uvPath, corpName string
		packages         []string
	}
)

func (s *stubUv) GetOrInstallUv(_ context.Context) (string, error) {
	return "/fake/uv", nil
}

func (s *stubUv) RunScript(_ context.Context, _, _ string) (*uvbridge.ScriptResult, error) {
	return nil, nil
}

func (s *stubUv) ResolveUvBinary(_ context.Context, explicit string, allowDownload bool) (*uvbridge.UvBinaryResolution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolveCalls = append(s.resolveCalls, resolveCall{explicit: explicit, allowDownload: allowDownload})
	if s.resolveRes == nil {
		return &uvbridge.UvBinaryResolution{Source: "not-found"}, s.resolveErr
	}
	return s.resolveRes, s.resolveErr
}

func (s *stubUv) DetectSystemUv(_ context.Context) *uvbridge.SystemUvDetection {
	if s.detectRes == nil {
		return &uvbridge.SystemUvDetection{Found: false}
	}
	return s.detectRes
}

func (s *stubUv) CreatePersistentEnv(_ context.Context, uvPath, corpName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createCalls = append(s.createCalls, createCall{uvPath: uvPath, corpName: corpName})
	if s.createErr != nil {
		return s.createErr
	}
	if s.persistentExists == nil {
		s.persistentExists = map[string]bool{}
	}
	s.persistentExists[corpName] = true
	return nil
}

func (s *stubUv) PersistentEnvExists(corpName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.persistentExists == nil {
		return false
	}
	return s.persistentExists[corpName]
}

func (s *stubUv) PipList(_ context.Context, _, _ string) ([]uvbridge.PipPackage, error) {
	return s.pipListPkgs, s.pipListErr
}

func (s *stubUv) PipInstall(_ context.Context, uvPath, corpName string, packages []string) error {
	s.mu.Lock()
	s.pipInstallCalls = append(s.pipInstallCalls, pipInstallCall{
		uvPath:   uvPath,
		corpName: corpName,
		packages: append([]string(nil), packages...),
	})
	s.mu.Unlock()
	return s.pipInstallErr
}

func (s *stubUv) PipUninstall(_ context.Context, _, _, _ string) error {
	return s.pipUninstErr
}

func (s *stubUv) CorpLock(corpName string) func() {
	s.mu.Lock()
	s.corpLockCalls = append(s.corpLockCalls, corpName)
	s.mu.Unlock()
	return func() { s.corpLockUnlock.Add(1) }
}

// setupPythonEnv spins up a fresh in-memory engine and registers only the
// python-env routes. The returned stubUv is already wired into eng.UvManager.
func setupPythonEnv(t *testing.T) (*testEnv, *stubUv) {
	t.Helper()
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	sdb.DB.SetMaxOpenConns(1)
	require.NoError(t, storage.Migrate(sdb.DB))

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{Storage: config.StorageConfig{DBPath: ":memory:", WorkspaceDir: config.CorpsDir()}}

	eng := engine.NewEngine(cfg, sdb.DB, sdb.DB)
	ctx := context.Background()
	require.NoError(t, eng.Init(ctx))
	require.NoError(t, eng.Start(ctx))

	stub := &stubUv{}
	eng.UvManager = stub // swap the concrete singleton for the stub

	h := handlers.New(eng)
	app := fiber.New(fiber.Config{})
	api := app.Group("/api/v1")
	api.Get("/settings/uv", h.GetUvStatus)
	api.Put("/settings/uv", h.SetUvPath)
	api.Post("/settings/uv/detect", h.DetectSystemUv)
	api.Post("/corps/:id/python-env", h.CreatePythonEnv)
	api.Get("/corps/:id/python-env", h.GetPythonEnvStatus)
	api.Get("/corps/:id/python-env/packages", h.ListPythonPackages)
	api.Post("/corps/:id/python-env/packages", h.InstallPythonPackage)
	api.Delete("/corps/:id/python-env/packages/:pkg", h.UninstallPythonPackage)

	t.Cleanup(func() {
		eng.Stop()
		sdb.Close()
	})
	return &testEnv{app: app, eng: eng, db: sdb.DB, sdb: sdb}, stub
}

// firstCorpID returns the seeded corp's ID for route construction.
func firstCorpID(t *testing.T, env *testEnv) string {
	t.Helper()
	corps, err := env.eng.CorpManager.ListCorps(context.Background())
	require.NoError(t, err)
	require.Greater(t, len(corps), 0)
	return corps[0].ID
}

// firstCorpName returns the seeded corp's Name (the value handlers derive
// from corpID via GetCorp(...).Name — used to key stubUv.persistentExists).
func firstCorpName(t *testing.T, env *testEnv) string {
	t.Helper()
	corps, err := env.eng.CorpManager.ListCorps(context.Background())
	require.NoError(t, err)
	require.Greater(t, len(corps), 0)
	return corps[0].Name
}

func readJSONBody(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		// Body might be empty (e.g. 204); return nil rather than fail.
		return nil
	}
	return m
}

// --- GET /settings/uv ---

func TestGetUvStatus_ReadOnlyNeverDownloads(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.resolveRes = &uvbridge.UvBinaryResolution{
		Source:   "not-found",
		SystemUv: &uvbridge.SystemUvDetection{Found: false},
	}

	resp := doGet(t, env.app, "/api/v1/settings/uv")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readJSONBody(t, resp)
	assert.Equal(t, "not-found", body["source"])

	// Critical regression guard: a status GET must pass allowDownload=false.
	require.Len(t, stub.resolveCalls, 1)
	assert.False(t, stub.resolveCalls[0].allowDownload,
		"GetUvStatus MUST pass allowDownload=false — viewing status must NEVER trigger a 30MB download")
}

func TestGetUvStatus_SurfacesAllResolutionFields(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.resolveRes = &uvbridge.UvBinaryResolution{
		Source:       "explicit",
		Path:         "/usr/local/bin/uv",
		Version:      "uv 0.11.28",
		ExplicitPath: "/usr/local/bin/uv",
		SystemUv:     &uvbridge.SystemUvDetection{Found: true, Path: "/opt/uv", Version: "uv 0.11.20"},
	}

	resp := doGet(t, env.app, "/api/v1/settings/uv")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readJSONBody(t, resp)
	assert.Equal(t, "explicit", body["source"])
	assert.Equal(t, "/usr/local/bin/uv", body["path"])
	sysUv, _ := body["system_uv"].(map[string]any)
	require.NotNil(t, sysUv)
	assert.Equal(t, true, sysUv["found"])
}

// --- PUT /settings/uv ---

func TestSetUvPath_PersistsAndEchoes(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "explicit", Path: "/x/uv"}

	// A real file must exist for the validation to pass.
	tmpFile, err := os.CreateTemp("", "fakeuv-*")
	require.NoError(t, err)
	require.NoError(t, tmpFile.Close())
	defer os.Remove(tmpFile.Name())

	body := `{"binary_path": "` + tmpFile.Name() + `"}`
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/settings/uv", body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()

	// The DB must now carry the value.
	v, err := env.eng.AppSettingsRepo.Get(context.Background(),
		repository.AppSettingsKeyUvBinaryPath)
	require.NoError(t, err)
	assert.Equal(t, tmpFile.Name(), v)

	// SetUvPath should have delegated to GetUvStatus and used
	// allowDownload=false on that follow-up resolve.
	require.NotEmpty(t, stub.resolveCalls)
	for _, c := range stub.resolveCalls {
		assert.False(t, c.allowDownload,
			"SetUvPath's GetUvStatus follow-up must stay read-only")
	}
}

func TestSetUvPath_RejectsMissingFile(t *testing.T) {
	env, _ := setupPythonEnv(t)
	body := `{"binary_path": "/this/path/does/not/exist"}`
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/settings/uv", body)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	resp.Body.Close()
}

func TestSetUvPath_EmptyClearsExplicitPath(t *testing.T) {
	env, _ := setupPythonEnv(t)
	// Pre-set a value.
	require.NoError(t, env.eng.AppSettingsRepo.Set(context.Background(),
		repository.AppSettingsKeyUvBinaryPath, "/old/uv"))

	resp := doPost(t, env.app, http.MethodPut, "/api/v1/settings/uv", `{"binary_path": ""}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()

	v, err := env.eng.AppSettingsRepo.Get(context.Background(),
		repository.AppSettingsKeyUvBinaryPath)
	require.NoError(t, err)
	assert.Empty(t, v, "empty body should clear the explicit path")
}

// --- POST /settings/uv/detect ---

func TestDetectSystemUv_NotFound(t *testing.T) {
	env, _ := setupPythonEnv(t)
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/settings/uv/detect", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readJSONBody(t, resp)
	assert.Equal(t, false, body["found"])
}

// --- POST /corps/:id/python-env ---

func TestCreatePythonEnv_WriteAllowsDownload(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}

	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()

	// Critical: write op must allow download (uv bootstrap on demand).
	require.NotEmpty(t, stub.resolveCalls)
	assert.True(t, stub.resolveCalls[0].allowDownload,
		"CreatePythonEnv MUST call ResolveUvBinary with allowDownload=true")
}

func TestCreatePythonEnv_IdempotentWhenAlreadyExists(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}

	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()
	// Must not have invoked CreatePersistentEnv since the env already exists.
	require.Empty(t, stub.createCalls)
}

func TestCreatePythonEnv_UnknownCorpReturns404(t *testing.T) {
	env, _ := setupPythonEnv(t)
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/nonexistent/python-env", "")
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	resp.Body.Close()
}

func TestCreatePythonEnv_UvUnavailableReturns503(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.resolveRes = nil // ResolveUvBinary returns not-found with err
	stub.resolveErr = errNetworkUnreachable

	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env", "")
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	resp.Body.Close()
}

// errNetworkUnreachable is an arbitrary sentinel error for stub injection.
var errNetworkUnreachable = errStr("network unreachable")

type errStr string

func (e errStr) Error() string { return string(e) }

// --- GET /corps/:id/python-env ---

func TestGetPythonEnvStatus_NotCreated(t *testing.T) {
	env, _ := setupPythonEnv(t)
	resp := doGet(t, env.app, "/api/v1/corps/"+firstCorpID(t, env)+"/python-env")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readJSONBody(t, resp)
	assert.Equal(t, false, body["exists"])
}

// --- GET /corps/:id/python-env/packages ---

func TestListPythonPackages_ReadOnlyNeverDownloads(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}
	stub.pipListPkgs = []uvbridge.PipPackage{
		{Name: "httpx", Version: "0.27.0"},
		{Name: "numpy", Version: "1.26.4"},
	}

	resp := doGet(t, env.app, "/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readJSONBody(t, resp)
	pkgs, _ := body["packages"].([]any)
	assert.Len(t, pkgs, 2)

	// Critical: listing packages is read-only and MUST NOT allow download.
	for _, c := range stub.resolveCalls {
		assert.False(t, c.allowDownload,
			"ListPythonPackages MUST pass allowDownload=false")
	}
}

func TestListPythonPackages_EnvNotInitializedReturns412(t *testing.T) {
	env, _ := setupPythonEnv(t)
	resp := doGet(t, env.app, "/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages")
	require.Equal(t, http.StatusPreconditionFailed, resp.StatusCode)
	resp.Body.Close()
}

// --- POST /corps/:id/python-env/packages ---

func TestInstallPythonPackage_WriteAllowsDownloadAndLocks(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}

	body := `{"packages": ["httpx", "requests"]}`
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()

	// Write op must pass allowDownload=true.
	var sawWrite bool
	for _, c := range stub.resolveCalls {
		if c.allowDownload {
			sawWrite = true
		}
	}
	assert.True(t, sawWrite, "InstallPythonPackage MUST call ResolveUvBinary with allowDownload=true")

	// Per-corp lock MUST be acquired (and released).
	require.NotEmpty(t, stub.corpLockCalls, "InstallPythonPackage MUST acquire CorpLock before write")
	assert.Equal(t, int32(1), stub.corpLockUnlock.Load(),
		"unlock function MUST be called exactly once via defer")

	// PipInstall was actually called with the requested packages.
	require.Len(t, stub.pipInstallCalls, 1)
	assert.Equal(t, []string{"httpx", "requests"}, stub.pipInstallCalls[0].packages)
}

func TestInstallPythonPackage_EnvNotInitializedReturns412(t *testing.T) {
	env, _ := setupPythonEnv(t)
	body := `{"packages": ["httpx"]}`
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", body)
	require.Equal(t, http.StatusPreconditionFailed, resp.StatusCode)
	resp.Body.Close()
}

func TestInstallPythonPackage_EmptyPackagesArrayReturns400(t *testing.T) {
	env, _ := setupPythonEnv(t)
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", `{"packages": []}`)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	resp.Body.Close()
}

func TestInstallPythonPackage_PipFailureMapsSentinelTo412(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}
	stub.pipInstallErr = uvbridge.ErrEnvNotInitialized

	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", `{"packages": ["httpx"]}`)
	require.Equal(t, http.StatusPreconditionFailed, resp.StatusCode)
	resp.Body.Close()
}

// --- DELETE /corps/:id/python-env/packages/:pkg ---

func TestUninstallPythonPackage_LocksAndAllowsDownload(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}

	req, _ := http.NewRequest(http.MethodDelete,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages/httpx", nil)
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()

	// Write op: allowDownload=true, per-corp lock acquired.
	var sawWrite bool
	for _, c := range stub.resolveCalls {
		if c.allowDownload {
			sawWrite = true
		}
	}
	assert.True(t, sawWrite)
	require.NotEmpty(t, stub.corpLockCalls)
	assert.Equal(t, int32(1), stub.corpLockUnlock.Load())
}

func TestUninstallPythonPackage_EnvNotInitializedReturns412(t *testing.T) {
	env, _ := setupPythonEnv(t)
	req, _ := http.NewRequest(http.MethodDelete,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages/httpx", nil)
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusPreconditionFailed, resp.StatusCode)
	resp.Body.Close()
}

// --- P1: validatePackageName (flag injection defence) ---

func TestValidatePackageName(t *testing.T) {
	t.Parallel()
	// Each case: input, wantErr (true = must reject).
	cases := []struct {
		name    string
		pkg     string
		wantErr bool
	}{
		// Accepted specifiers (canonical PyPI names + extras + version).
		{"simple lowercase", "httpx", false},
		{"single char", "a", false},
		{"mixed case", "Flask", false},
		{"dots dashes underscores", "zope.interface", false},
		{"underscore package", "python_dateutil", false},
		{"dash package", "python-dateutil", false},
		{"version >= spec", "numpy>=1.0", false},
		{"version == spec", "numpy==1.26.4", false},
		{"version != spec", "numpy!=1.25.0", false},
		{"version ~= compatible", "numpy~=1.26.0", false},
		{"version === arbitrary", "numpy===1.26.4", false},
		{"version < spec", "numpy<2.0", false},
		{"version > spec", "numpy>0.9", false},
		{"extras single", "package[extra]", false},
		{"extras multi", "package[extra1,extra2]", false},
		{"extras with version", "package[extra]>=1.0", false},

		// Rejected: flag-shaped tokens (the primary threat model).
		{"long flag index-url", "--index-url", true},
		{"long flag extra-index-url", "--extra-index-url", true},
		{"long flag pre", "--pre", true},
		{"long flag token", "--token", true},
		{"short flag e", "-e", true},
		{"editable dot", "-e .", true},
		{"single dash", "-", true},
		{"triple dash", "---", true},

		// Rejected: malformed specifiers.
		{"empty", "", true},
		{"url", "http://evil.example.com", true},
		{"whitespace", "httpx requests", true},
		{"leading dot", ".httpx", true},
		{"leading dash in name", "-httpx", true},
		{"trailing dash", "httpx-", true},
		{"version no operator", "numpy1.0", false}, // valid name actually, not a version — accepted as a name
		{"bare operator", "==1.0", true},
		{"r shard", "git+https://github.com/x/y.git", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := handlers.ValidatePackageName(tc.pkg)
			if tc.wantErr {
				assert.Error(t, err, "package %q must be rejected", tc.pkg)
			} else {
				assert.NoError(t, err, "package %q must be accepted", tc.pkg)
			}
		})
	}
}

// TestInstallPythonPackage_RejectsFlagInjection covers the QA-reported P1
// threat: an operator POSTing ["--index-url","http://evil.example.com"] must
// get a 400 before any uv subprocess is spawned.
func TestInstallPythonPackage_RejectsFlagInjection(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}

	// The exact payload QA used during live verification.
	body := `{"packages":["--index-url","http://evil.example.com"]}`
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", body)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode,
		"flag injection MUST be rejected with 400, not forwarded to uv")
	resp.Body.Close()

	// Critical: PipInstall MUST NOT have been called (validation runs first).
	assert.Empty(t, stub.pipInstallCalls,
		"validatePackageName must run before PipInstall, blocking flag injection")
}

// TestInstallPythonPackage_RejectsEditableFlag covers the editable-install
// flag shape ("-e ." and "--pre") that a sophisticated caller might try.
func TestInstallPythonPackage_RejectsEditableFlag(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}

	for _, body := range []string{
		`{"packages":["-e","."]}`,
		`{"packages":["--pre","httpx"]}`,
	} {
		resp := doPost(t, env.app, http.MethodPost,
			"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", body)
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
		resp.Body.Close()
	}
	assert.Empty(t, stub.pipInstallCalls)
}

// TestInstallPythonPackage_AcceptsCanonicalSpecifiers ensures legitimate
// specifiers (with extras and version constraints) are NOT false-positively
// rejected by the flag-injection guard.
func TestInstallPythonPackage_AcceptsCanonicalSpecifiers(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}

	body := `{"packages":["numpy>=1.0","package[extra1,extra2]==1.0","httpx"]}`
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()

	require.Len(t, stub.pipInstallCalls, 1)
	assert.Equal(t, []string{"numpy>=1.0", "package[extra1,extra2]==1.0", "httpx"},
		stub.pipInstallCalls[0].packages)
}

// --- P2: audit log DB row (GET /api/v1/logs visibility) ---

// TestInstallPythonPackage_WritesAuditLog verifies the P2 fix: a successful
// install MUST land an audit_logs row that GET /api/v1/logs can read back.
// Pre-fix, only slog (serve.log) was written and /logs showed nothing.
func TestInstallPythonPackage_WritesAuditLog(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}

	body := `{"packages":["httpx","numpy>=1.0"]}`
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()

	// Read audit log back via the same path ListLogs API uses.
	logs, err := env.eng.AuditLogger.ListLogs(context.Background(), nil, nil, nil, 50)
	require.NoError(t, err)

	var sawInstall bool
	for _, l := range logs {
		if l.Action != "python_package.installed" {
			continue
		}
		sawInstall = true
		assert.Equal(t, "", l.AgentID, "operator action; agentID must be empty")
		// Detail JSON must carry corp + packages for forensics.
		var detail map[string]any
		require.NoError(t, json.Unmarshal([]byte(l.Detail), &detail))
		assert.Equal(t, firstCorpName(t, env), detail["corp"])
		pkgs, _ := detail["packages"].([]any)
		assert.Len(t, pkgs, 2)
		_, hasErr := detail["error"]
		assert.False(t, hasErr, "success entry must not carry an error field")
	}
	assert.True(t, sawInstall,
		"audit_logs MUST contain a python_package.installed row — GET /api/v1/logs depends on it")
}

// TestInstallPythonPackage_FailureWritesAuditLog verifies the failure path
// also writes an audit row carrying the error text.
func TestInstallPythonPackage_FailureWritesAuditLog(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}
	stub.pipInstallErr = errStr("simulated network failure")

	body := `{"packages":["httpx"]}`
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", body)
	require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	resp.Body.Close()

	logs, err := env.eng.AuditLogger.ListLogs(context.Background(), nil, nil, nil, 50)
	require.NoError(t, err)

	var sawFail bool
	for _, l := range logs {
		if l.Action != "python_package.install_failed" {
			continue
		}
		sawFail = true
		var detail map[string]any
		require.NoError(t, json.Unmarshal([]byte(l.Detail), &detail))
		assert.NotEmpty(t, detail["error"], "failure entry must carry the error text")
	}
	assert.True(t, sawFail, "audit_logs MUST contain a python_package.install_failed row")
}

// TestUninstallPythonPackage_WritesAuditLog is the uninstall-path mirror.
func TestUninstallPythonPackage_WritesAuditLog(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.resolveRes = &uvbridge.UvBinaryResolution{Source: "corpit-managed", Path: "/fake/uv"}

	req, _ := http.NewRequest(http.MethodDelete,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages/httpx", nil)
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	resp.Body.Close()

	logs, err := env.eng.AuditLogger.ListLogs(context.Background(), nil, nil, nil, 50)
	require.NoError(t, err)

	var sawUninstall bool
	for _, l := range logs {
		if l.Action == "python_package.uninstalled" {
			sawUninstall = true
			var detail map[string]any
			require.NoError(t, json.Unmarshal([]byte(l.Detail), &detail))
			pkgs, _ := detail["packages"].([]any)
			assert.Len(t, pkgs, 1)
		}
	}
	assert.True(t, sawUninstall, "audit_logs MUST contain a python_package.uninstalled row")
}
