package api

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/mcp"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/web"
)

// svOpenDB opens an in-memory, migrated storage.DB and registers cleanup.
func svOpenDB(t *testing.T) *storage.DB {
	t.Helper()
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	sdb.DB.SetMaxOpenConns(1)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })
	return sdb
}

// svNewStartedEngine returns a fully booted engine (Init + Start), so that
// MetricsCollector and TaskOrchestrator are populated like in production.
func svNewStartedEngine(t *testing.T) *engine.Engine {
	t.Helper()
	sdb := svOpenDB(t)
	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{
		Storage: config.StorageConfig{
			DBPath:       ":memory:",
			WorkspaceDir: config.CorpsDir(),
		},
	}
	eng := engine.NewEngine(cfg, sdb.DB, sdb.DB)
	ctx := context.Background()
	require.NoError(t, eng.Init(ctx))
	require.NoError(t, eng.Start(ctx))
	t.Cleanup(func() { eng.Stop() })
	return eng
}

// svNewBareEngine returns an engine that was constructed but never started,
// i.e. MetricsCollector and TaskOrchestrator are nil.
func svNewBareEngine(t *testing.T) *engine.Engine {
	t.Helper()
	sdb := svOpenDB(t)
	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{
		Storage: config.StorageConfig{
			DBPath:       ":memory:",
			WorkspaceDir: config.CorpsDir(),
		},
	}
	return engine.NewEngine(cfg, sdb.DB, sdb.DB)
}

// svDoGet issues a GET request through the fiber test adapter.
func svDoGet(t *testing.T, app *fiber.App, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, path, nil)
	require.NoError(t, err)
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 10 * time.Second})
	require.NoError(t, err)
	return resp
}

// svDoRequest issues an arbitrary-method request with the given body.
func svDoRequest(t *testing.T, app *fiber.App, method, path, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, path, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 10 * time.Second})
	require.NoError(t, err)
	return resp
}

// svReadJSON decodes a JSON object response body into a map.
func svReadJSON(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m), "body: %s", string(b))
	return m
}

// svReadString reads the whole response body as a string.
func svReadString(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(b)
}

// --- NewServer ---

func TestSvNewServer_CreatesMCPServerWhenNilPassed(t *testing.T) {
	eng := svNewStartedEngine(t)
	srv := NewServer(eng, "127.0.0.1:0", nil)
	require.NotNil(t, srv)
	t.Cleanup(func() { _ = srv.Stop() })

	assert.NotNil(t, srv.App(), "App() must expose the fiber app for testing")
	assert.NotNil(t, srv.MCPServer(), "nil mcpSrv must lead to an auto-created MCP server")

	// The inline /api/v1/tools route serializes MCP tool schemas.
	resp := svDoGet(t, srv.App(), "/api/v1/tools")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := svReadJSON(t, resp)
	tools, ok := body["tools"].([]any)
	require.True(t, ok, "tools key must be a JSON array, body=%v", body)
	assert.NotEmpty(t, tools, "engine-backed MCP server registers tools")
	first := tools[0].(map[string]any)
	assert.Contains(t, first, "name")
	assert.Contains(t, first, "description")

	// Handlers are wired to the engine: /corp answers 200 for the seeded corp.
	respCorp := svDoGet(t, srv.App(), "/api/v1/corp")
	assert.Equal(t, http.StatusOK, respCorp.StatusCode)
	_ = respCorp.Body.Close()
}

func TestSvNewServer_UsesProvidedMCPServer(t *testing.T) {
	eng := svNewStartedEngine(t)
	provided := mcp.NewServer(eng)
	srv := NewServer(eng, "127.0.0.1:0", provided)
	require.NotNil(t, srv)
	t.Cleanup(func() { _ = srv.Stop() })

	assert.Same(t, provided, srv.MCPServer(),
		"a pre-created MCP server must be reused, not replaced")
}

// --- Route registration semantics: 200 vs 405 vs 404 ---

func TestSvRoutes_MethodMismatchReturns405(t *testing.T) {
	eng := svNewStartedEngine(t)
	srv := NewServer(eng, "127.0.0.1:0", nil)
	t.Cleanup(func() { _ = srv.Stop() })

	// /api/v1/corp exists as GET; DELETE must yield 405, not 404.
	resp := svDoRequest(t, srv.App(), http.MethodDelete, "/api/v1/corp", "")
	require.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
	body := svReadJSON(t, resp)
	errObj, ok := body["error"].(map[string]any)
	require.True(t, ok, "errorHandler must emit the standard envelope, body=%v", body)
	assert.Equal(t, float64(http.StatusMethodNotAllowed), errObj["code"])
}

func TestSvRoutes_UnknownAPIPathReturnsJSON404(t *testing.T) {
	eng := svNewStartedEngine(t)
	srv := NewServer(eng, "127.0.0.1:0", nil)
	t.Cleanup(func() { _ = srv.Stop() })

	resp := svDoGet(t, srv.App(), "/api/v1/sv-no-such-endpoint")
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	body := svReadJSON(t, resp)
	errObj, ok := body["error"].(map[string]any)
	require.True(t, ok, "unknown API path must use the JSON error envelope, body=%v", body)
	assert.Equal(t, float64(http.StatusNotFound), errObj["code"])
	assert.NotEmpty(t, errObj["message"])
}

// --- Optional route groups keyed on engine state ---

func TestSvRoutes_MetricsAndOrchestrationRegisteredWhenEngineStarted(t *testing.T) {
	eng := svNewStartedEngine(t)
	require.NotNil(t, eng.MetricsCollector)
	require.NotNil(t, eng.TaskOrchestrator)

	srv := NewServer(eng, "127.0.0.1:0", nil)
	t.Cleanup(func() { _ = srv.Stop() })

	for _, path := range []string{
		"/api/v1/metrics",
		"/api/v1/metrics/providers",
		"/api/v1/metrics/agents",
	} {
		resp := svDoGet(t, srv.App(), path)
		assert.Equal(t, http.StatusOK, resp.StatusCode, "path=%s", path)
		_ = resp.Body.Close()
	}

	// Orchestration route is mounted: an unknown task yields the handler's 404,
	// which is distinguishable from an unmounted route only by payload shape.
	resp := svDoGet(t, srv.App(), "/api/v1/tasks/sv-no-such-task/orchestration")
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	body := svReadJSON(t, resp)
	assert.Contains(t, body, "error")
}

func TestSvSetupRoutes_SkipsOptionalRoutesWhenEngineNotStarted(t *testing.T) {
	eng := svNewBareEngine(t)
	require.Nil(t, eng.MetricsCollector, "precondition: bare engine has no metrics collector")
	require.Nil(t, eng.TaskOrchestrator, "precondition: bare engine has no orchestrator")

	srv := NewServer(eng, "127.0.0.1:0", nil)
	require.NotNil(t, srv)
	t.Cleanup(func() { _ = srv.Stop() })

	// Optional routes must NOT be mounted; the static catch-all turns /api/*
	// paths into 404 via the JSON error handler.
	for _, path := range []string{
		"/api/v1/metrics",
		"/api/v1/metrics/providers",
		"/api/v1/tasks/sv-x/orchestration",
	} {
		resp := svDoGet(t, srv.App(), path)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "path=%s", path)
		_ = resp.Body.Close()
	}
}

// --- MCP routes mounted by RegisterRoutes ---

func TestSvMCPRoutesMounted(t *testing.T) {
	eng := svNewStartedEngine(t)
	srv := NewServer(eng, "127.0.0.1:0", nil)
	t.Cleanup(func() { _ = srv.Stop() })

	// Malformed JSON-RPC body must produce a 400 JSON-RPC parse error,
	// proving /mcp/v1/message is live on the API server's app.
	resp := svDoRequest(t, srv.App(), http.MethodPost, "/mcp/v1/message", "not-json")
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	body := svReadJSON(t, resp)
	assert.Equal(t, "2.0", body["jsonrpc"])
	rpcErr, ok := body["error"].(map[string]any)
	require.True(t, ok, "expected JSON-RPC error object, body=%v", body)
	assert.Equal(t, float64(-32700), rpcErr["code"])
}

// --- Static file serving ---

func TestSvSetupStaticFiles(t *testing.T) {
	eng := svNewStartedEngine(t)
	srv := NewServer(eng, "127.0.0.1:0", nil)
	t.Cleanup(func() { _ = srv.Stop() })
	app := srv.App()

	t.Run("root serves index.html with no-cache", func(t *testing.T) {
		resp := svDoGet(t, app, "/")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
		assert.Equal(t, "no-cache", resp.Header.Get("Cache-Control"))
		body := svReadString(t, resp)
		assert.NotEmpty(t, body)
	})

	t.Run("favicon served as icon with immutable cache", func(t *testing.T) {
		resp := svDoGet(t, app, "/favicon.ico")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "image/x-icon", resp.Header.Get("Content-Type"))
		assert.Equal(t, "public, max-age=31536000, immutable", resp.Header.Get("Cache-Control"))
		_ = resp.Body.Close()
	})

	t.Run("hashed asset served with immutable cache", func(t *testing.T) {
		entries, err := fs.ReadDir(web.Dist, "dist/assets")
		require.NoError(t, err)
		var jsName string
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".js") {
				jsName = e.Name()
				break
			}
		}
		require.NotEmpty(t, jsName, "dist/assets must contain a .js bundle")

		resp := svDoGet(t, app, "/assets/"+jsName)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "application/javascript; charset=utf-8", resp.Header.Get("Content-Type"))
		assert.Equal(t, "public, max-age=31536000, immutable", resp.Header.Get("Cache-Control"))
		_ = resp.Body.Close()
	})

	t.Run("unknown SPA route falls back to index.html", func(t *testing.T) {
		resp := svDoGet(t, app, "/sv-spa/deep/link")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
		assert.Equal(t, "no-cache", resp.Header.Get("Cache-Control"))
		body := svReadString(t, resp)
		assert.NotEmpty(t, body, "SPA fallback must serve index.html content")
	})

	t.Run("api path never falls back to SPA", func(t *testing.T) {
		resp := svDoGet(t, app, "/api/v2/sv-missing")
		require.Equal(t, http.StatusNotFound, resp.StatusCode)
		body := svReadJSON(t, resp)
		assert.Contains(t, body, "error", "API 404 must be JSON, not index.html")
	})
}

// When the embedded dist is unusable (e.g. built without `npm run build`),
// NewServer must still succeed and simply skip static file serving: no
// catch-all route is mounted, API routes keep working.
func TestSvSetupStaticFiles_SkippedWhenDistMissingIndex(t *testing.T) {
	eng := svNewStartedEngine(t)

	orig := web.Dist
	web.Dist = embed.FS{} // zero FS: fs.Sub succeeds, index.html read fails
	t.Cleanup(func() { web.Dist = orig })

	srv := NewServer(eng, "127.0.0.1:0", nil)
	require.NotNil(t, srv)
	t.Cleanup(func() { _ = srv.Stop() })

	// No catch-all: a non-API path now falls through to 404 instead of the SPA.
	resp := svDoGet(t, srv.App(), "/sv-spa-route")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	_ = resp.Body.Close()

	// API routes are unaffected.
	respAPI := svDoGet(t, srv.App(), "/api/v1/corp")
	assert.Equal(t, http.StatusOK, respAPI.StatusCode)
	_ = respAPI.Body.Close()
}

// --- detectContentType ---

func TestSvDetectContentType(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"index.html", "text/html; charset=utf-8"},
		{"styles/main.css", "text/css; charset=utf-8"},
		{"assets/app.js", "application/javascript; charset=utf-8"},
		{"manifest.json", "application/json; charset=utf-8"},
		{"logo.svg", "image/svg+xml"},
		{"logo.png", "image/png"},
		{"favicon.ico", "image/x-icon"},
		{"fonts/inter.woff2", "font/woff2"},
		{"fonts/inter.woff", "font/woff"},
		{"noext", "text/plain; charset=utf-8"}, // http.DetectContentType(nil)
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, detectContentType(tc.path), "path=%s", tc.path)
	}
}

// --- errorHandler ---

func TestSvErrorHandler(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	app.Get("/sv-plain", func(c fiber.Ctx) error {
		return errors.New("sv plain failure")
	})
	app.Get("/sv-fiber", func(c fiber.Ctx) error {
		return fiber.NewError(fiber.StatusTeapot, "sv teapot")
	})

	t.Run("non-fiber error maps to 500 with envelope", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, "/sv-plain", nil)
		require.NoError(t, err)
		resp, err := app.Test(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
		body := svReadJSON(t, resp)
		errObj := body["error"].(map[string]any)
		assert.Equal(t, float64(http.StatusInternalServerError), errObj["code"])
		assert.Equal(t, "sv plain failure", errObj["message"])
	})

	t.Run("fiber error keeps its status code", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, "/sv-fiber", nil)
		require.NoError(t, err)
		resp, err := app.Test(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusTeapot, resp.StatusCode)
		body := svReadJSON(t, resp)
		errObj := body["error"].(map[string]any)
		assert.Equal(t, float64(fiber.StatusTeapot), errObj["code"])
		assert.Equal(t, "sv teapot", errObj["message"])
	})
}

// --- Start / Stop lifecycle over a real listener ---

// svFreeAddr reserves an ephemeral TCP port and releases it for Listen.
func svFreeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return addr
}

func TestSvStartStopLifecycle(t *testing.T) {
	eng := svNewStartedEngine(t)
	addr := svFreeAddr(t)
	srv := NewServer(eng, addr, nil)

	listenErr := make(chan error, 1)
	go func() { listenErr <- srv.Start() }()

	// Poll until the server answers over real HTTP.
	base := "http://" + addr
	var toolsResp map[string]any
	var ok bool
	for i := 0; i < 100; i++ {
		resp, err := http.Get(base + "/api/v1/tools")
		if err == nil {
			toolsResp, ok = svLifecycleBody(t, resp)
			if ok {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.True(t, ok, "server never became ready on %s", addr)
	tools, ok := toolsResp["tools"].([]any)
	require.True(t, ok)
	assert.NotEmpty(t, tools)

	// Graceful Stop must return nil and unblock Listen.
	require.NoError(t, srv.Stop())
	select {
	case err := <-listenErr:
		assert.NoError(t, err, "Listen must return cleanly after Stop")
	case <-time.After(10 * time.Second):
		t.Fatal("Start did not return after Stop")
	}

	// After Stop the port must refuse connections.
	var refused bool
	for i := 0; i < 20; i++ {
		resp, err := http.Get(base + "/api/v1/tools")
		if err != nil {
			refused = true
			break
		}
		_ = resp.Body.Close()
		time.Sleep(50 * time.Millisecond)
	}
	assert.True(t, refused, "server still answering after Stop")
}

// svLifecycleBody decodes a tools response; ok=false means not ready yet.
func svLifecycleBody(t *testing.T, resp *http.Response) (map[string]any, bool) {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, false
	}
	if _, ok := m["tools"]; !ok {
		return nil, false
	}
	return m, true
}

// Stop on a server that never started must be a graceful no-op (fiber
// pre-creates its fasthttp server in New, so shutdown succeeds vacuously)
// rather than panicking.
func TestSvStopBeforeStartIsGracefulNoop(t *testing.T) {
	eng := svNewBareEngine(t)
	srv := NewServer(eng, "127.0.0.1:0", nil)
	err := srv.Stop()
	require.NoError(t, err)
}
