package mcp

// Coverage-oriented tests for server.go: construction/registration, logging
// lifecycle, HTTP routing (JSON-RPC message endpoint + SSE), permission /
// rate-limit / audit paths of tools/call, and the provider bridge.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ─── NewServer / ListTools / registerAllTools ───────────────────────

func TestMcNewServer_RegistersAllTools(t *testing.T) {
	env := mcNewEnv(t)

	names := map[string]bool{}
	for _, schema := range env.server.ListTools() {
		names[schema.Name] = true
	}
	for _, want := range mcAllToolNames {
		assert.True(t, names[want], "tool %q must be registered", want)
	}
	assert.Len(t, names, len(mcAllToolNames), "no unexpected extra tools")
}

func TestMcListTools_MirrorsRegistry(t *testing.T) {
	env := mcNewEnv(t)
	got := env.server.ListTools()
	want := env.server.tools.List()
	require.Len(t, got, len(want))
	names := map[string]int{}
	for _, s := range got {
		names[s.Name]++
	}
	for _, s := range want {
		assert.Equal(t, 1, names[s.Name], "tool %q must appear exactly once", s.Name)
	}
}

func TestMcCreateInternalSession(t *testing.T) {
	env := mcNewEnv(t)

	sess := env.server.CreateInternalSession("agent-x", "X", env.corp.ID)
	require.NotNil(t, sess)
	assert.Equal(t, "agent-x", sess.AgentID)
	assert.Equal(t, "X", sess.AgentName)
	assert.Equal(t, env.corp.ID, sess.CorpID)
	assert.Same(t, sess, env.server.sessions.Get(sess.SessionID))
	assert.Same(t, sess, env.server.sessions.GetByAgent("agent-x"))
}

// ─── InitLogging / Close ────────────────────────────────────────────

func TestMcInitLogging(t *testing.T) {
	t.Run("empty corp name is a no-op", func(t *testing.T) {
		s := mcBareServer()
		s.InitLogging("")
		assert.Nil(t, s.mcpLog)
		s.Close() // logFile nil must not panic
	})

	t.Run("log dir creation failure is tolerated", func(t *testing.T) {
		// Point CORPIT_HOME at a regular file: MkdirAll under it must fail.
		f := filepath.Join(t.TempDir(), "not-a-dir")
		require.NoError(t, os.WriteFile(f, []byte("x"), 0o644))
		t.Setenv("CORPIT_HOME", f)

		s := mcBareServer()
		s.InitLogging("SomeCorp")
		assert.Nil(t, s.mcpLog, "failed dir creation must leave mcpLog nil")
	})

	t.Run("unopenable log file is tolerated", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("CORPIT_HOME", home)
		// Pre-create a *directory* where mcp.log would go.
		require.NoError(t, os.MkdirAll(filepath.Join(config.CorpLogDir("DirCorp"), "mcp.log"), 0o755))

		s := mcBareServer()
		s.InitLogging("DirCorp")
		assert.Nil(t, s.mcpLog, "failed open must leave mcpLog nil")
	})

	t.Run("success writes requests and closes cleanly", func(t *testing.T) {
		env := mcNewEnv(t)
		s := env.server
		s.InitLogging(env.corp.Name)
		require.NotNil(t, s.mcpLog)

		logPath := filepath.Join(config.CorpLogDir(env.corp.Name), "mcp.log")

		// Drive a real HTTP request so handleMessage's logRequest runs with
		// the file logger attached; one success (session resolved) and one
		// error response (unknown session) so both log branches execute.
		app := fiber.New()
		s.RegisterRoutes(app)
		req := httptest.NewRequest(fiber.MethodPost, "/mcp/v1/message",
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)

		sess := env.mcSession("CEO")
		toolHTTP := httptest.NewRequest(fiber.MethodPost, "/mcp/v1/message",
			strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"corpit_whoami"}}`))
		toolHTTP.Header.Set("X-MCP-Session", sess.SessionID)
		resp, err = app.Test(toolHTTP, fiber.TestConfig{Timeout: 5 * time.Second})
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)

		badHTTP := httptest.NewRequest(fiber.MethodPost, "/mcp/v1/message?session_id=bogus",
			strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`))
		_, err = app.Test(badHTTP, fiber.TestConfig{Timeout: 5 * time.Second})
		require.NoError(t, err)

		s.Close()
		assert.Nil(t, s.logFile, "Close must clear logFile")
		s.Close() // second Close is a no-op

		data, err := os.ReadFile(logPath)
		require.NoError(t, err)
		rendered := string(data)
		assert.Contains(t, rendered, "mcp_request", "request log line missing")
		assert.Contains(t, rendered, `"method":"initialize"`)
		assert.Contains(t, rendered, "mcp_tool_call", "tool event log line missing")
		assert.Contains(t, rendered, `"tool":"corpit_whoami"`)
		assert.Contains(t, rendered, `"status":"ok"`)
	})
}

// ─── RegisterRoutes + handleMessage (JSON-RPC over HTTP) ────────────

func TestMcRegisterRoutes_MessageEndpoint(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)

	t.Run("malformed JSON is a 400 parse error", func(t *testing.T) {
		req := httptest.NewRequest(fiber.MethodPost, "/mcp/v1/message", strings.NewReader(`{nope`))
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
		require.NoError(t, err)
		assert.Equal(t, 400, resp.StatusCode)

		var body jsonrpcResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		require.NotNil(t, body.Error)
		assert.Equal(t, -32700, body.Error.Code)
	})

	t.Run("initialize works without a session", func(t *testing.T) {
		req := httptest.NewRequest(fiber.MethodPost, "/mcp/v1/message",
			strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"initialize"}`))
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
		require.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		var body jsonrpcResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		assert.Nil(t, body.Error)
		assert.Equal(t, float64(7), body.ID)
	})

	t.Run("session via query param", func(t *testing.T) {
		sess := env.mcSession("CEO")
		req := httptest.NewRequest(fiber.MethodPost,
			"/mcp/v1/message?session_id="+sess.SessionID,
			strings.NewReader(`{"jsonrpc":"2.0","id":8,"method":"tools/list"}`))
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
		require.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)
	})

	t.Run("session via header beats absent query", func(t *testing.T) {
		sess := env.mcSession("CEO")
		req := httptest.NewRequest(fiber.MethodPost, "/mcp/v1/message",
			strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/list"}`))
		req.Header.Set("X-MCP-Session", sess.SessionID)
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
		require.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)
	})

	t.Run("unknown session rejected", func(t *testing.T) {
		req := httptest.NewRequest(fiber.MethodPost, "/mcp/v1/message?session_id=bogus",
			strings.NewReader(`{"jsonrpc":"2.0","id":10,"method":"tools/list"}`))
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
		require.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		var body jsonrpcResponse
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		require.NotNil(t, body.Error)
		assert.Equal(t, -32000, body.Error.Code)
		assert.Contains(t, body.Error.Message, "invalid session")
	})
}

func TestMcDispatch_InitializedNotification(t *testing.T) {
	s := mcBareServer()
	req := &jsonrpcRequest{JSONRPC: "2.0", ID: float64(11), Method: "initialized"}
	resp := s.dispatch(context.Background(), "", req)
	assert.Nil(t, resp.Error)
	assert.Equal(t, float64(11), resp.ID)
}

// ─── handleToolsCall branch matrix ──────────────────────────────────

func TestMcHandleToolsCall_Branches(t *testing.T) {
	t.Run("invalid session", func(t *testing.T) {
		s := mcBareServer()
		resp := s.dispatch(context.Background(), "nope",
			&jsonrpcRequest{Method: "tools/call"})
		require.NotNil(t, resp.Error)
		assert.Equal(t, -32000, resp.Error.Code)
	})

	t.Run("invalid params", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("CEO")
		resp := env.server.dispatch(context.Background(), sess.SessionID, &jsonrpcRequest{
			Method: "tools/call", Params: json.RawMessage(`{bad`),
		})
		require.NotNil(t, resp.Error)
		assert.Equal(t, -32602, resp.Error.Code)
		assert.Contains(t, resp.Error.Message, "invalid params")
	})

	t.Run("unknown tool", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("CEO")
		resp := env.server.dispatch(context.Background(), sess.SessionID, &jsonrpcRequest{
			Method: "tools/call",
			Params: mcMustJSON(t, toolCallParams{Name: "corpit_nope"}),
		})
		require.NotNil(t, resp.Error)
		assert.Contains(t, resp.Error.Message, "unknown tool")
	})

	t.Run("permission denied for IC on room update", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("IC1") // IC level lacks room:update
		resp := env.server.dispatch(context.Background(), sess.SessionID, &jsonrpcRequest{
			Method: "tools/call",
			Params: mcMustJSON(t, toolCallParams{
				Name:      "corpit_send_message",
				Arguments: map[string]any{"room_id": "r1", "content": "hi"},
			}),
		})
		require.NotNil(t, resp.Error)
		assert.Contains(t, resp.Error.Message, "permission denied")
	})

	t.Run("rate limited", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("CEO")
		// Exhaust the "message" bucket (30/min) before the call.
		for range 30 {
			require.True(t, env.server.limiter.Allow(env.agents["CEO"].ID, "message"))
		}
		resp := env.server.dispatch(context.Background(), sess.SessionID, &jsonrpcRequest{
			Method: "tools/call",
			Params: mcMustJSON(t, toolCallParams{
				Name:      "corpit_send_message",
				Arguments: map[string]any{"room_id": "r1", "content": "hi"},
			}),
		})
		require.NotNil(t, resp.Error)
		assert.Contains(t, resp.Error.Message, "rate limit exceeded")
	})

	t.Run("tool error surfaces and success wraps content", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("CEO")

		// Error path: CEO is not a member of the room, send fails.
		resp := env.server.dispatch(context.Background(), sess.SessionID, &jsonrpcRequest{
			Method: "tools/call",
			Params: mcMustJSON(t, toolCallParams{
				Name:      "corpit_send_message",
				Arguments: map[string]any{"room_id": "ghost-room", "content": "hi"},
			}),
		})
		require.NotNil(t, resp.Error)
		assert.Contains(t, resp.Error.Message, "not a member")

		// Success path: whoami returns wrapped text content.
		resp = env.server.dispatch(context.Background(), sess.SessionID, &jsonrpcRequest{
			Method: "tools/call",
			Params: mcMustJSON(t, toolCallParams{Name: "corpit_whoami"}),
		})
		require.Nil(t, resp.Error)
		result, ok := resp.Result.(map[string]any)
		require.True(t, ok)
		content, ok := result["content"].([]map[string]any)
		require.True(t, ok)
		require.Len(t, content, 1)
		assert.Equal(t, "text", content[0]["type"])
		assert.Contains(t, content[0]["text"], `"agent_id":"`+env.agents["CEO"].ID+`"`)
	})
}

func mcMustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

// ─── SSE endpoint ───────────────────────────────────────────────────

func TestMcHandleSSE_InvalidSession(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)

	req := httptest.NewRequest(fiber.MethodGet, "/mcp/v1/sse?session_id=bogus", nil)
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	require.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestMcHandleSSE_StreamConnectsAndForwardsEvents(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)

	ctx := context.Background()
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "sse-room", "", env.agents["CEO"].ID)
	require.NoError(t, err)

	sess := env.mcSession("CEO")

	// Publish a relevant room message shortly after the stream is up.
	go func() {
		time.Sleep(300 * time.Millisecond)
		env.eng.EventBus.Publish(engine.Event{
			Type:    engine.EventRoomMessage,
			RoomID:  room.ID,
			AgentID: env.agents["CEO"].ID,
			Data:    map[string]any{"content": "hello sse"},
		})
	}()

	req := httptest.NewRequest(fiber.MethodGet, "/mcp/v1/sse?session_id="+sess.SessionID, nil)
	resp, err := app.Test(req, fiber.TestConfig{
		Timeout:       1200 * time.Millisecond,
		FailOnTimeout: false, // the stream never ends by design
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, 200, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Logf("partial SSE body read: %v", err)
	}
	rendered := string(body)
	assert.Contains(t, rendered, ": connected session="+sess.SessionID)
	assert.Contains(t, rendered, `"type":"`+string(engine.EventRoomMessage)+`"`)
	assert.Contains(t, rendered, room.ID)
}

// TestMcHandleSSE_Keepalive lets the 15s keepalive ticker fire once so the
// ticker branch of the stream loop is exercised. Slow by necessity: the tick
// interval is a hardcoded constant.
func TestMcHandleSSE_Keepalive(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)

	sess := env.mcSession("VP")
	req := httptest.NewRequest(fiber.MethodGet, "/mcp/v1/sse?session_id="+sess.SessionID, nil)
	resp, err := app.Test(req, fiber.TestConfig{
		Timeout:       16200 * time.Millisecond, // > one 15s tick
		FailOnTimeout: false,
	})
	require.NoError(t, err)
	require.NotNil(t, resp)

	body, err := io.ReadAll(resp.Body)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Logf("partial SSE body read: %v", err)
	}
	assert.Contains(t, string(body), ": keepalive")
}

// ─── isEventRelevant ────────────────────────────────────────────────

func TestMcIsEventRelevant(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()
	ceo := env.agents["CEO"]

	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "rel-room", "", ceo.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.ChatRoomManager.JoinRoom(ctx, room.ID, ceo.ID))

	t.Run("own agent id matches", func(t *testing.T) {
		assert.True(t, env.server.isEventRelevant(
			engine.Event{AgentID: ceo.ID}, ceo.ID))
		assert.False(t, env.server.isEventRelevant(
			engine.Event{AgentID: "someone-else"}, ceo.ID),
			"event without room must only match the agent itself")
	})

	t.Run("membership in event room matches", func(t *testing.T) {
		assert.True(t, env.server.isEventRelevant(
			engine.Event{RoomID: room.ID, AgentID: "someone-else"}, ceo.ID))
	})

	t.Run("non-member room is irrelevant", func(t *testing.T) {
		assert.False(t, env.server.isEventRelevant(
			engine.Event{RoomID: "ghost-room", AgentID: "someone-else"}, ceo.ID))
	})

	t.Run("no room manager falls back to false", func(t *testing.T) {
		s := mcBareServer()
		assert.False(t, s.isEventRelevant(
			engine.Event{RoomID: "r", AgentID: "someone-else"}, "agent"))
	})
}

// ─── auditToolCall ──────────────────────────────────────────────────

func TestMcAuditToolCall(t *testing.T) {
	t.Run("nil engine and nil logger are no-ops", func(t *testing.T) {
		s := mcBareServer()
		s.auditToolCall(context.Background(), &Session{AgentID: "a"}, "t", nil)
	})

	t.Run("writes an audit entry", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("CEO")
		env.server.auditToolCall(context.Background(), sess, "corpit_whoami",
			map[string]any{"x": 1})

		logs, err := repository.NewAuditLogRepo(env.db.DB).
			ListByAgentID(context.Background(), env.agents["CEO"].ID, 10)
		require.NoError(t, err)
		require.Len(t, logs, 1)
		assert.Equal(t, "mcp:corpit_whoami", logs[0].Action)
		assert.Contains(t, logs[0].Detail, `"tool":"corpit_whoami"`)
	})
}

// ─── provider bridge ────────────────────────────────────────────────

// TestMcAsProviderTools_CapabilityFilter pins the tool-surface gate: a
// non-nil allow list hides every tool outside it, an empty list hides all, and
// nil keeps the legacy expose-everything behaviour. Without this gate an
// executive agent could see (and emit) corpit_run_shell.
func TestMcAsProviderTools_CapabilityFilter(t *testing.T) {
	env := mcNewEnv(t)

	none := env.server.AsProviderTools(env.agents["CEO"].ID, "Alice", env.corp.ID, []string{})
	assert.Empty(t, none, "empty allow list must expose nothing")

	onlyCore := env.server.AsProviderTools(env.agents["CEO"].ID, "Alice", env.corp.ID,
		[]string{"corpit_whoami", "corpit_read_file"})
	require.Len(t, onlyCore, 2)
	names := []string{onlyCore[0].Name, onlyCore[1].Name}
	assert.ElementsMatch(t, []string{"corpit_whoami", "corpit_read_file"}, names)
}

func TestMcAsProviderTools(t *testing.T) {
	env := mcNewEnv(t)

	defs := env.server.AsProviderTools(env.agents["CEO"].ID, "Alice", env.corp.ID, nil)
	require.Len(t, defs, len(mcAllToolNames))

	byName := map[string]int{}
	for i, def := range defs {
		byName[def.Name] = i
		assert.NotEmpty(t, def.Description, "%s needs a description", def.Name)
		assert.NotNil(t, def.InputSchema, "%s needs a schema", def.Name)
		assert.NotNil(t, def.Handler, "%s needs a handler", def.Name)
	}
	require.Contains(t, byName, "corpit_whoami")

	res, err := defs[byName["corpit_whoami"]].Handler(context.Background(), nil)
	require.NoError(t, err)
	content, ok := res["content"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, content, 1)
	assert.Contains(t, content[0]["text"], env.agents["CEO"].ID)
}

func TestMcBridgeHandler_Branches(t *testing.T) {
	t.Run("success wraps map result", func(t *testing.T) {
		env := mcNewEnv(t)
		env.server.tools.Register(ToolSchema{Name: "mc_echo"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
			return map[string]any{"echo": args["msg"]}, nil
		})
		h := env.server.bridgeHandler(env.mcSession("CEO"), "mc_echo")
		res, err := h(context.Background(), map[string]any{"msg": "hi"})
		require.NoError(t, err)
		content := res["content"].([]map[string]any)
		text, _ := content[0]["text"].(string)
		assert.JSONEq(t, `{"echo":"hi"}`, text)
	})

	t.Run("success wraps string result", func(t *testing.T) {
		env := mcNewEnv(t)
		env.server.tools.Register(ToolSchema{Name: "mc_str"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
			return "plain text", nil
		})
		h := env.server.bridgeHandler(env.mcSession("CEO"), "mc_str")
		res, err := h(context.Background(), nil)
		require.NoError(t, err)
		content := res["content"].([]map[string]any)
		assert.Equal(t, "plain text", content[0]["text"])
	})

	t.Run("tool error propagates", func(t *testing.T) {
		env := mcNewEnv(t)
		env.server.tools.Register(ToolSchema{Name: "mc_fail"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
			return nil, errors.New("boom")
		})
		h := env.server.bridgeHandler(env.mcSession("CEO"), "mc_fail")
		_, err := h(context.Background(), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "boom")
	})

	t.Run("permission denied", func(t *testing.T) {
		env := mcNewEnv(t)
		h := env.server.bridgeHandler(env.mcSession("IC1"), "corpit_remove_member")
		_, err := h(context.Background(), map[string]any{"agent_id": "x", "room_id": "r"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "permission denied")
	})

	t.Run("rate limited", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("CEO")
		for range 60 { // default bucket: 60/min
			require.True(t, env.server.limiter.Allow(env.agents["CEO"].ID, "default"))
		}
		h := env.server.bridgeHandler(sess, "corpit_whoami")
		_, err := h(context.Background(), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "rate limit exceeded")
	})
}

func TestMcWrapToolResult(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{"string passes through", "raw text", "raw text"},
		{"map is marshalled", map[string]any{"a": 1}, `{"a":1}`},
		{"nil marshals to null", nil, "null"},
		{"int marshals", 42, "42"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := wrapToolResult(tt.in)
			content, ok := got["content"].([]map[string]any)
			require.True(t, ok)
			require.Len(t, content, 1)
			assert.Equal(t, "text", content[0]["type"])
			assert.Equal(t, tt.want, content[0]["text"])
		})
	}
}

// ─── logRequest / logToolEvent no-op branches ───────────────────────

func TestMcLogHelpers_NilLoggerNoOp(t *testing.T) {
	s := mcBareServer()
	// mcpLog nil: both helpers must return without panicking.
	s.logRequest("sess", &jsonrpcRequest{Method: "ping"}, jsonrpcResponse{}, time.Millisecond)
	s.logRequest("sess", &jsonrpcRequest{Method: "ping"},
		jsonrpcResponse{Error: &jsonrpcError{Code: 1, Message: "x"}}, time.Millisecond)
	s.logToolEvent(&Session{AgentID: "a", AgentName: "A"}, "tool", "ok", map[string]any{"k": "v"})
}
