package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/uvbridge"
)

// fakeUvBridge is a stand-in for engine.UvBridge used to test
// handleRunPythonScript without invoking the real uv binary. We define it
// here (in the mcp package) because engine.UvBridge is an interface —
// any concrete type satisfying it works as a drop-in.
type fakeUvBridge struct {
	mu            sync.Mutex
	runScriptName string
	runScriptArgs string
	runScriptRes  *uvbridge.ScriptResult
	runScriptErr  error
}

func (f *fakeUvBridge) GetOrInstallUv(_ context.Context) (string, error) {
	return "/fake/uv", nil
}

func (f *fakeUvBridge) RunScript(_ context.Context, name, argsJSON string) (*uvbridge.ScriptResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runScriptName = name
	f.runScriptArgs = argsJSON
	return f.runScriptRes, f.runScriptErr
}

func (f *fakeUvBridge) ResolveUvBinary(_ context.Context, _ string, _ bool) (*uvbridge.UvBinaryResolution, error) {
	return nil, nil
}

func (f *fakeUvBridge) DetectSystemUv(_ context.Context) *uvbridge.SystemUvDetection {
	return nil
}

func (f *fakeUvBridge) CreatePersistentEnv(_ context.Context, _, _ string) error {
	return nil
}

func (f *fakeUvBridge) PersistentEnvExists(_ string) bool { return false }

func (f *fakeUvBridge) PipList(_ context.Context, _, _ string) ([]uvbridge.PipPackage, error) {
	return nil, nil
}

func (f *fakeUvBridge) PipInstall(_ context.Context, _, _ string, _ []string) error {
	return nil
}

func (f *fakeUvBridge) PipUninstall(_ context.Context, _, _, _ string) error { return nil }

func (f *fakeUvBridge) CorpLock(_ string) func() {
	return func() {}
}

// --- scriptWhitelist ---

func TestScriptWhitelist_OnlyFetchUrlText(t *testing.T) {
	// Lock the current contents of the whitelist. New entries are fine;
	// silently removing fetch_url_text is the failure mode this guards.
	assert.True(t, scriptWhitelist["fetch_url_text"],
		"fetch_url_text MUST remain whitelisted (DSN_32 §4.2.3)")
}

// TestScriptWhitelist_HelloWorldRegistered pins the second pre-registered
// script, hello_world (the TC-S1 scenario smoke target). Adding it to the
// whitelist is a Go-source change per DSN_32 §6.1 — this test fails until the
// map entry lands.
func TestScriptWhitelist_HelloWorldRegistered(t *testing.T) {
	assert.True(t, scriptWhitelist["hello_world"],
		"hello_world MUST be whitelisted (TC-S1 scenario script)")
}

func TestGetScriptWhitelistEnum_ReturnsSortedWhitelist(t *testing.T) {
	got := getScriptWhitelistEnum()
	// Result MUST contain every whitelist key.
	require.Equal(t, len(scriptWhitelist), len(got),
		"enum slice must mirror the whitelist exactly")
	for _, name := range got {
		assert.True(t, scriptWhitelist[name],
			"enum must only contain whitelisted names; got %q", name)
	}
	// Sorted for deterministic schema output.
	for i := 1; i < len(got); i++ {
		assert.LessOrEqual(t, got[i-1], got[i],
			"enum output MUST be lexicographically sorted")
	}
}

// --- handleRunPythonScript ---

// newEngineWithUv constructs a minimal *engine.Engine backed by an in-memory
// SQLite DB, then swaps UvManager for the supplied fake so tests avoid the
// real uv binary. We go through the real constructor (rather than a bare
// &engine.Engine{...}) so the atomic.Value used for engine status is properly
// initialised — accessing a zero-value engine in any incidental path panics.
func newEngineWithUv(uv engine.UvBridge) *engine.Engine {
	sdb, err := storage.OpenMemory()
	if err != nil {
		panic("open memory db: " + err.Error())
	}
	if err := storage.Migrate(sdb.DB); err != nil {
		panic("migrate: " + err.Error())
	}
	cfg := &config.Config{Storage: config.StorageConfig{DBPath: ":memory:"}}
	eng := engine.NewEngine(cfg, sdb.DB, sdb.DB)
	eng.UvManager = uv
	return eng
}

func newPythonToolServer(uv *fakeUvBridge) *Server {
	s := &Server{
		sessions: NewSessionManager(),
		tools:    NewToolRegistry(),
		limiter:  NewRateLimiter(),
	}
	if uv != nil {
		// Inject the fake via a minimal engine stub. handleRunPythonScript
		// only touches s.engine.UvManager, so we swap just that field.
		s.engine = newEngineWithUv(uv)
	}
	s.registerPythonTools()
	return s
}

// --- happy path ---

func TestHandleRunPythonScript_HappyPath(t *testing.T) {
	uv := &fakeUvBridge{
		runScriptRes: &uvbridge.ScriptResult{
			ExitCode: 0,
			Stdout:   `{"content":"hi","status_code":200,"error":null}`,
		},
	}
	s := newPythonToolServer(uv)

	res, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{
		"script_name": "fetch_url_text",
		"args":        map[string]any{"url": "https://example.com"},
	})
	require.NoError(t, err)
	scriptRes, ok := res.(*uvbridge.ScriptResult)
	require.True(t, ok)
	assert.Equal(t, 0, scriptRes.ExitCode)

	// Args must be forwarded as a JSON string (single argv element, not
	// merged into the command line).
	assert.Equal(t, "fetch_url_text", uv.runScriptName)
	assert.JSONEq(t, `{"url":"https://example.com"}`, uv.runScriptArgs)
}

func TestHandleRunPythonScript_MissingArgsDefaultsToEmptyObject(t *testing.T) {
	uv := &fakeUvBridge{runScriptRes: &uvbridge.ScriptResult{ExitCode: 0}}
	s := newPythonToolServer(uv)

	_, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{
		"script_name": "fetch_url_text",
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, uv.runScriptArgs,
		"missing args must default to an empty JSON object so scripts always receive valid JSON")
}

// TestHandleRunPythonScript_AcceptsHelloWorld verifies hello_world passes the
// whitelist and reaches RunScript with its args marshalled verbatim (TC-S1).
func TestHandleRunPythonScript_AcceptsHelloWorld(t *testing.T) {
	uv := &fakeUvBridge{
		runScriptRes: &uvbridge.ScriptResult{ExitCode: 0},
	}
	s := newPythonToolServer(uv)

	_, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{
		"script_name": "hello_world",
		"args":        map[string]any{"name": "World"},
	})
	require.NoError(t, err, "hello_world is whitelisted; the call must be forwarded")
	assert.Equal(t, "hello_world", uv.runScriptName)
	assert.JSONEq(t, `{"name":"World"}`, uv.runScriptArgs)
}

// --- security: whitelist rejection ---

func TestHandleRunPythonScript_RejectsNonWhitelistedScript(t *testing.T) {
	uv := &fakeUvBridge{}
	s := newPythonToolServer(uv)

	_, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{
		"script_name": "rm_rf_root",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not whitelisted")
	// Critical: the rejected name MUST NOT have been forwarded to RunScript
	// (that would let a path-traversal payload slip past the whitelist).
	assert.Empty(t, uv.runScriptName,
		"non-whitelisted script_name MUST NOT be forwarded to RunScript")
}

func TestHandleRunPythonScript_RejectsPathTraversal(t *testing.T) {
	// Common path-traversal / substitution payloads — all MUST be rejected.
	// The whitelist does an exact map lookup so none of these can match
	// "fetch_url_text", but the test pins the behaviour.
	uv := &fakeUvBridge{}
	s := newPythonToolServer(uv)

	for _, evil := range []string{
		"../pyscripts/fetch_url_text",
		"fetch_url_text/../../etc/passwd",
		"fetch_url_text\x00",
		"FETCH_URL_TEXT",
		" fetch_url_text",
		"fetch_url_text ",
		// hello_world variants: the whitelist key is the bare name only —
		// suffixed / path-joined / spaced forms must all stay rejected so
		// registering hello_world does not widen the surface.
		"hello_world.py",
		"hello_world/../../etc/passwd",
		"./hello_world",
		"hello_world ",
	} {
		_, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{
			"script_name": evil,
		})
		assert.Error(t, err, "evil name %q must be rejected", evil)
	}
	assert.Empty(t, uv.runScriptName)
}

func TestHandleRunPythonScript_MissingScriptName(t *testing.T) {
	s := newPythonToolServer(&fakeUvBridge{})

	_, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "script_name is required")
}

func TestHandleRunPythonScript_EmptyScriptName(t *testing.T) {
	s := newPythonToolServer(&fakeUvBridge{})

	_, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{
		"script_name": "",
	})
	require.Error(t, err)
}

func TestHandleRunPythonScript_WrongTypeScriptName(t *testing.T) {
	s := newPythonToolServer(&fakeUvBridge{})

	_, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{
		"script_name": 42,
	})
	require.Error(t, err)
}

// --- surface RunScript errors ---

func TestHandleRunPythonScript_RunScriptErrorWrapped(t *testing.T) {
	uv := &fakeUvBridge{runScriptErr: errors.New("uv crashed")}
	s := newPythonToolServer(uv)

	_, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{
		"script_name": "fetch_url_text",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "execution failed")
	assert.Contains(t, err.Error(), "uv crashed", "underlying error must be wrapped, not swallowed")
}

// --- schema ---

func TestRegisterPythonTools_SchemaHasEnum(t *testing.T) {
	s := newPythonToolServer(&fakeUvBridge{})

	schemas := s.tools.List()
	var pySchema *ToolSchema
	for i := range schemas {
		if schemas[i].Name == "corpit_run_python_script" {
			pySchema = &schemas[i]
			break
		}
	}
	require.NotNil(t, pySchema, "corpit_run_python_script must be registered")

	props, ok := pySchema.InputSchema["properties"].(map[string]any)
	require.True(t, ok)
	sn, ok := props["script_name"].(map[string]any)
	require.True(t, ok)
	enum, ok := sn["enum"].([]string)
	require.True(t, ok, "script_name MUST declare an enum so the LLM sees the whitelist")
	assert.Contains(t, enum, "fetch_url_text")
	assert.Contains(t, enum, "hello_world",
		"hello_world must be surfaced in the schema enum once whitelisted")
}

// --- args non-JSON-serializable ---

func TestHandleRunPythonScript_RejectsNonSerializableArgs(t *testing.T) {
	s := newPythonToolServer(&fakeUvBridge{})

	// Channels cannot be JSON-marshalled.
	_, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{
		"script_name": "fetch_url_text",
		"args":        map[string]any{"chan": make(chan int)},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid args")
}

// --- hello_world script I/O contract ---

// repoPyscriptsDir resolves the absolute path of internal/mcp/pyscripts from
// this test file's location (runtime.Caller), NOT from the process CWD — go
// test runs with CWD set to the package directory, and PyscriptsDir() is
// CWD-relative by design. This mirrors the uvbridge test fix for shared-path
// conflicts.
func repoPyscriptsDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "runtime.Caller failed")
	// thisFile = <repo>/internal/mcp/tools_python_test.go
	return filepath.Join(filepath.Dir(filepath.Dir(thisFile)), "mcp", "pyscripts")
}

// TestHelloWorldScript_Contract executes the real hello_world.py with the
// system python3 and pins the fetch_url_text I/O contract:
//   - args arrive via a single --json-args argv element;
//   - stdout is a single JSON object;
//   - the greeting "Hello, World!" is present (default and explicit name).
//
// Skipped when python3 is unavailable — the only permitted skip in this task.
func TestHelloWorldScript_Contract(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available on PATH; hello_world contract requires a real interpreter")
	}

	scriptPath := filepath.Join(repoPyscriptsDir(t), "hello_world.py")
	_, statErr := os.Stat(scriptPath)
	require.NoError(t, statErr, "hello_world.py must ship in internal/mcp/pyscripts")

	run := func(argsJSON string) map[string]any {
		t.Helper()
		cmd := exec.Command(py, scriptPath, "--json-args", argsJSON)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		require.NoError(t, err, "hello_world.py stderr: %s", stderr.String())

		var parsed map[string]any
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &parsed),
			"stdout must be a single JSON object, got: %q", stdout.String())
		return parsed
	}

	// Default (empty args) → "Hello, World!".
	got := run(`{}`)
	assert.Contains(t, got["message"], "Hello, World!",
		"default invocation must greet the world: %v", got)

	// Explicit name passthrough (args plumbing end-to-end).
	got = run(`{"name":"Corpit"}`)
	assert.Equal(t, "Hello, Corpit!", got["message"])
	assert.Nil(t, got["error"])
}
