package mcp

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// ─── SessionManager tests ──────────────────────────────────────────

func TestSessionManager_CreateAndGet(t *testing.T) {
	sm := NewSessionManager()

	s := sm.CreateSession("agent-1", "Alice", "corp-1")
	if s == nil {
		t.Fatal("expected session, got nil")
	}
	if s.AgentID != "agent-1" {
		t.Errorf("agent ID = %q, want %q", s.AgentID, "agent-1")
	}
	if s.AgentName != "Alice" {
		t.Errorf("agent name = %q, want %q", s.AgentName, "Alice")
	}
	if s.CorpID != "corp-1" {
		t.Errorf("corp ID = %q, want %q", s.CorpID, "corp-1")
	}
	if s.SessionID == "" {
		t.Error("session ID should not be empty")
	}

	got := sm.Get(s.SessionID)
	if got != s {
		t.Error("Get should return the same session")
	}

	if sm.Get("nonexistent") != nil {
		t.Error("Get non-existent should return nil")
	}
}

func TestSessionManager_Touch(t *testing.T) {
	sm := NewSessionManager()
	s := sm.CreateSession("agent-1", "Alice", "corp-1")

	before := s.LastActive
	time.Sleep(time.Millisecond)
	sm.Touch(s.SessionID)

	if !s.LastActive.After(before) {
		t.Error("Touch should update LastActive")
	}
}

func TestSessionManager_Remove(t *testing.T) {
	sm := NewSessionManager()
	s := sm.CreateSession("agent-1", "Alice", "corp-1")

	sm.Remove(s.SessionID)
	if sm.Get(s.SessionID) != nil {
		t.Error("session should be removed")
	}
	if sm.GetByAgent("agent-1") != nil {
		t.Error("agent mapping should be removed")
	}
	if sm.Count() != 0 {
		t.Errorf("count = %d, want 0", sm.Count())
	}
}

func TestSessionManager_GetByAgent(t *testing.T) {
	sm := NewSessionManager()
	s := sm.CreateSession("agent-1", "Alice", "corp-1")

	got := sm.GetByAgent("agent-1")
	if got != s {
		t.Error("GetByAgent should return the session")
	}
	if sm.GetByAgent("agent-999") != nil {
		t.Error("GetByAgent for unknown agent should return nil")
	}
}

func TestSessionManager_ReplaceSession(t *testing.T) {
	sm := NewSessionManager()
	s1 := sm.CreateSession("agent-1", "Alice", "corp-1")
	s2 := sm.CreateSession("agent-1", "Alice", "corp-1")

	got := sm.GetByAgent("agent-1")
	if got != s2 {
		t.Error("GetByAgent should return the latest session")
	}
	if sm.Get(s1.SessionID) == nil {
		t.Error("old session should still be accessible by ID")
	}
}

// ─── ToolRegistry tests ────────────────────────────────────────────

func TestToolRegistry_RegisterAndList(t *testing.T) {
	tr := NewToolRegistry()

	tr.Register(ToolSchema{
		Name:        "test_tool",
		Description: "A test tool",
		InputSchema: map[string]any{"type": "object"},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		return "ok", nil
	})

	schemas := tr.List()
	if len(schemas) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(schemas))
	}
	if schemas[0].Name != "test_tool" {
		t.Errorf("tool name = %q, want %q", schemas[0].Name, "test_tool")
	}

	if !tr.Has("test_tool") {
		t.Error("Has should return true for registered tool")
	}
	if tr.Has("unknown") {
		t.Error("Has should return false for unknown tool")
	}
}

func TestToolRegistry_Call(t *testing.T) {
	tr := NewToolRegistry()

	tr.Register(ToolSchema{
		Name: "echo",
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		return map[string]any{"echo": args["msg"]}, nil
	})

	sess := &Session{AgentID: "a1", AgentName: "Test"}
	result, err := tr.Call(context.Background(), sess, "echo", map[string]any{"msg": "hello"})
	if err != nil {
		t.Fatal(err)
	}
	m := result.(map[string]any)
	if m["echo"] != "hello" {
		t.Errorf("echo = %v, want hello", m["echo"])
	}
}

func TestToolRegistry_CallUnknown(t *testing.T) {
	tr := NewToolRegistry()
	sess := &Session{AgentID: "a1"}

	_, err := tr.Call(context.Background(), sess, "nonexistent", nil)
	if err == nil {
		t.Error("expected error for unknown tool")
	}
}

// ─── RateLimiter tests ─────────────────────────────────────────────

func TestRateLimiter_AllowDefault(t *testing.T) {
	rl := NewRateLimiter()

	if !rl.Allow("agent-1", "default") {
		t.Error("first call should be allowed")
	}
}

func TestRateLimiter_Exhaustion(t *testing.T) {
	rl := NewRateLimiter()

	for i := range 10 {
		if !rl.Allow("agent-1", "dm") {
			t.Fatalf("call %d should be allowed", i+1)
		}
	}
	if rl.Allow("agent-1", "dm") {
		t.Error("11th dm call should be rate-limited")
	}
}

func TestRateLimiter_DifferentAgents(t *testing.T) {
	rl := NewRateLimiter()

	for range 10 {
		rl.Allow("agent-1", "dm")
	}
	if !rl.Allow("agent-2", "dm") {
		t.Error("different agent should not be rate-limited")
	}
}

// ─── JSON-RPC dispatch tests ───────────────────────────────────────

func TestDispatch_InitializeRejected(t *testing.T) {
	s := &Server{
		sessions: NewSessionManager(),
		tools:    NewToolRegistry(),
		limiter:  NewRateLimiter(),
	}

	req := &jsonrpcRequest{
		JSONRPC: "2.0",
		ID:      float64(1),
		Method:  "initialize",
	}
	resp := s.dispatch(context.Background(), "", req)
	if resp.Error == nil {
		t.Fatal("initialize is not a method under the stateless 2026-07-28 revision")
	}
	if resp.Error.Code != -32601 {
		t.Errorf("error code = %d, want -32601", resp.Error.Code)
	}
}

func TestDispatch_ServerDiscover(t *testing.T) {
	s := &Server{
		sessions: NewSessionManager(),
		tools:    NewToolRegistry(),
		limiter:  NewRateLimiter(),
	}

	req := &jsonrpcRequest{JSONRPC: "2.0", ID: float64(1), Method: "server/discover"}
	resp := s.dispatch(context.Background(), "", req)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %v", resp.Error)
	}
	result, ok := resp.Result.(map[string]any)
	if !ok {
		t.Fatal("expected map result")
	}
	if result["protocolVersion"] != protocolVersion {
		t.Errorf("protocol version = %v, want %v", result["protocolVersion"], protocolVersion)
	}
}

func TestDispatch_Ping(t *testing.T) {
	s := &Server{
		sessions: NewSessionManager(),
		tools:    NewToolRegistry(),
		limiter:  NewRateLimiter(),
	}

	req := &jsonrpcRequest{JSONRPC: "2.0", ID: float64(2), Method: "ping"}
	resp := s.dispatch(context.Background(), "", req)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %v", resp.Error)
	}
}

func TestDispatch_UnknownMethod(t *testing.T) {
	s := &Server{
		sessions: NewSessionManager(),
		tools:    NewToolRegistry(),
		limiter:  NewRateLimiter(),
	}

	req := &jsonrpcRequest{JSONRPC: "2.0", ID: float64(3), Method: "bogus/method"}
	resp := s.dispatch(context.Background(), "", req)
	if resp.Error == nil {
		t.Fatal("expected error for unknown method")
	}
	if resp.Error.Code != -32601 {
		t.Errorf("error code = %d, want -32601", resp.Error.Code)
	}
}

func TestDispatch_ToolsList_InvalidSession(t *testing.T) {
	s := &Server{
		sessions: NewSessionManager(),
		tools:    NewToolRegistry(),
		limiter:  NewRateLimiter(),
	}

	req := &jsonrpcRequest{JSONRPC: "2.0", ID: float64(4), Method: "tools/list"}
	resp := s.dispatch(context.Background(), "invalid-session", req)
	if resp.Error == nil {
		t.Fatal("expected error for invalid session")
	}
}

func TestDispatch_ToolsCall(t *testing.T) {
	s := &Server{
		sessions: NewSessionManager(),
		tools:    NewToolRegistry(),
		limiter:  NewRateLimiter(),
	}

	s.tools.Register(ToolSchema{Name: "test_echo"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		return map[string]any{"result": "ok"}, nil
	})

	sess := s.sessions.CreateSession("agent-1", "Alice", "corp-1")

	params, _ := json.Marshal(toolCallParams{Name: "test_echo", Arguments: map[string]any{"x": 1}})
	req := &jsonrpcRequest{JSONRPC: "2.0", ID: float64(5), Method: "tools/call", Params: params}
	resp := s.dispatch(context.Background(), sess.SessionID, req)
	if resp.Error != nil {
		t.Fatalf("unexpected error: %+v", resp.Error)
	}
}

// ─── toolRateCategory tests ────────────────────────────────────────

func TestToolRateCategory(t *testing.T) {
	tests := []struct {
		tool     string
		expected string
	}{
		{"corpit_send_message", "message"},
		{"corpit_create_room", "room_create"},
		{"corpit_direct_message", "dm"},
		{"corpit_store_memory", "memory"},
		{"corpit_search_memory", "memory"},
		{"corpit_whoami", "default"},
		{"corpit_list_rooms", "default"},
	}
	for _, tt := range tests {
		if got := toolRateCategory(tt.tool); got != tt.expected {
			t.Errorf("toolRateCategory(%q) = %q, want %q", tt.tool, got, tt.expected)
		}
	}
}
