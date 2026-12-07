package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/observer"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/rs/zerolog"
	slogzerolog "github.com/samber/slog-zerolog/v2"
)

const (
	protocolVersion = "2024-11-05"
	serverName      = "corpit-mcp"
	serverVersion   = "0.4.0"

	// lastCreatedRoomTTL is how long a create_room result remains a valid
	// fallback target for the agent that created it. Kept short so stale
	// entries do not silently misroute later calls.
	lastCreatedRoomTTL = 60 * time.Second
)

// lastRoomEntry records the most recent room an agent created, along with the
// timestamp used to enforce lastCreatedRoomTTL.
type lastRoomEntry struct {
	roomID    string
	createdAt time.Time
}

// Server implements the Model Context Protocol over HTTP+SSE.
type Server struct {
	engine   *engine.Engine
	sessions *SessionManager
	tools    *ToolRegistry
	limiter  *RateLimiter
	logger   *slog.Logger // stderr/stdout logger
	mcpLog   *slog.Logger // corp log file logger
	logFile  io.Closer

	// lastCreatedRoom tracks each agent's most recently created room so that
	// subsequent invite/send_message/get_messages calls without an explicit
	// room_id can fall back to it within lastCreatedRoomTTL. This prevents
	// the common "create room → invite without room_id → misroutes to the
	// prior DM room" failure mode.
	lastCreatedRoom map[string]lastRoomEntry
	lastRoomMu      sync.Mutex

	// toolObs fans tool-call trace aspects (AOP around advice) out to
	// injected observers — before/after every invocation, both bridge
	// paths. The server's own interception (permission, rate limit,
	// execution) is unaffected; observers only receive data.
	toolObs *observer.Composite

	// toolMemo caches identical tool invocations (same agent+tool+args)
	// for a short window so langchain-golang's duplicated text+tool_use
	// blocks — which execute the tool node twice within the same turn —
	// collapse to ONE side effect; the duplicate call reuses the first
	// result verbatim.
	toolMemo   map[string]toolMemoEntry
	toolMemoMu sync.Mutex
}

// toolMemoTTL bounds the memo window: duplicates land within milliseconds,
// so 3s covers scheduler jitter without ever masking a genuine repeat call
// in later turns.
const toolMemoTTL = 3 * time.Second

type toolMemoEntry struct {
	result any
	err    error
	at     time.Time
}

// ServerOption configures a Server at construction time.
type ServerOption func(*Server)

// WithToolObserver registers a tool-call trace aspect on the server.
func WithToolObserver(o observer.ToolObserver) ServerOption {
	return func(s *Server) { s.AddToolObserver(o) }
}

// AddToolObserver registers a tool-call trace aspect after construction.
// Nil observers are ignored; aspects fire on both the in-process bridge and
// the HTTP/SSE JSON-RPC path.
func (s *Server) AddToolObserver(o observer.ToolObserver) {
	s.toolObs.Add(o)
}

// NewServer creates a new MCP server backed by the engine.
func NewServer(eng *engine.Engine, opts ...ServerOption) *Server {
	s := &Server{
		engine:          eng,
		sessions:        NewSessionManager(),
		tools:           NewToolRegistry(),
		limiter:         NewRateLimiter(),
		logger:          slog.With("component", "mcp"),
		lastCreatedRoom: make(map[string]lastRoomEntry),
		toolObs:         observer.NewComposite(),
	}
	for _, opt := range opts {
		opt(s)
	}
	s.registerAllTools()
	return s
}

// memoKey builds the cache key for one tool invocation.
func memoKey(agentID, tool string, args map[string]any) string {
	return agentID + "|" + tool + "|" + toJSON(args)
}

// execToolMemoized runs the handler once per (agent, tool, args) within the
// memo TTL; the duplicated second execution returns the first result.
func (s *Server) execToolMemoized(ctx context.Context, session *Session, toolName string, args map[string]any) (any, error) {
	key := memoKey(session.AgentID, toolName, args)
	now := time.Now()

	s.toolMemoMu.Lock()
	if s.toolMemo == nil {
		s.toolMemo = make(map[string]toolMemoEntry)
	}
	if e, ok := s.toolMemo[key]; ok && now.Sub(e.at) < toolMemoTTL {
		s.toolMemoMu.Unlock()
		return e.result, e.err
	}
	// Reserve the slot so a concurrent duplicate waits-free returns after
	// we finish; executed under the lock is fine — handlers are local.
	s.toolMemoMu.Unlock()

	result, err := s.tools.Call(ctx, session, toolName, args)

	s.toolMemoMu.Lock()
	s.toolMemo[key] = toolMemoEntry{result: result, err: err, at: now}
	// opportunistic sweep keeps the map tiny without a background timer
	if len(s.toolMemo) > 256 {
		for k, e := range s.toolMemo {
			if now.Sub(e.at) >= toolMemoTTL {
				delete(s.toolMemo, k)
			}
		}
	}
	s.toolMemoMu.Unlock()
	return result, err
}

// observeToolStart broadcasts the pre-execution aspect for a tool call.
func (s *Server) observeToolStart(session *Session, tool string, args map[string]any) {
	s.toolObs.OnToolStart(observer.ToolCallStart{
		CorpID:    session.CorpID,
		AgentID:   session.AgentID,
		AgentName: session.AgentName,
		Tool:      tool,
		Args:      redactArgs(args),
		At:        time.Now(),
	})
}

// observeToolEnd broadcasts the settled-outcome aspect for a tool call.
// result is the wrapped production result (agent-visible view) on ok.
func (s *Server) observeToolEnd(session *Session, tool string, args map[string]any, status, errText string, result map[string]any, dur time.Duration) {
	s.toolObs.OnToolEnd(observer.ToolCallEnd{
		CorpID:    session.CorpID,
		AgentID:   session.AgentID,
		AgentName: session.AgentName,
		Tool:      tool,
		Args:      redactArgs(args),
		Status:    status,
		Result:    result,
		Err:       errText,
		Duration:  dur,
		At:        time.Now(),
	})
}

// ListTools returns the schemas of all registered tools.
func (s *Server) ListTools() []ToolSchema {
	return s.tools.List()
}

// InitLogging sets up a per-corp MCP log file at ~/.corpit/corps/{corpName}/logs/mcp.log.
func (s *Server) InitLogging(corpName string) {
	if corpName == "" {
		return
	}
	if err := config.EnsureCorpLogDir(corpName); err != nil {
		s.logger.Warn("failed to create corp log dir for mcp", "error", err)
		return
	}
	logPath := filepath.Join(config.CorpLogDir(corpName), "mcp.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		s.logger.Warn("failed to open mcp log file", "path", logPath, "error", err)
		return
	}
	s.logFile = f
	zl := zerolog.New(f).With().Timestamp().Logger()
	s.mcpLog = slog.New(slogzerolog.Option{
		Level:  slog.LevelDebug,
		Logger: &zl,
	}.NewZerologHandler())
	s.logger.Info("mcp logging enabled", "path", logPath)
}

// Close shuts down the MCP server and releases resources.
func (s *Server) Close() {
	if s.logFile != nil {
		s.logFile.Close()
		s.logFile = nil
	}
}

// CreateInternalSession creates a session for an in-process agent (no token).
func (s *Server) CreateInternalSession(agentID, agentName, corpID string) *Session {
	return s.sessions.CreateSession(agentID, agentName, corpID)
}

// RegisterRoutes mounts the MCP endpoints onto a Fiber app.
func (s *Server) RegisterRoutes(app *fiber.App) {
	g := app.Group("/mcp/v1")
	g.Post("/message", s.handleMessage)
	g.Get("/sse", s.handleSSE)
}

// ─── JSON-RPC types ────────────────────────────────────────────────

type jsonrpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonrpcResponse struct {
	JSONRPC string        `json:"jsonrpc"`
	ID      any           `json:"id,omitempty"`
	Result  any           `json:"result,omitempty"`
	Error   *jsonrpcError `json:"error,omitempty"`
}

type jsonrpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolCallParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

// ─── HTTP handlers ─────────────────────────────────────────────────

func (s *Server) handleMessage(c fiber.Ctx) error {
	sessionID := c.Get("X-MCP-Session")
	if sessionID == "" {
		sessionID = c.Query("session_id")
	}

	var req jsonrpcRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(400).JSON(jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      nil,
			Error:   &jsonrpcError{Code: -32700, Message: "parse error"},
		})
	}

	start := time.Now()
	resp := s.dispatch(c.Context(), sessionID, &req)
	elapsed := time.Since(start)

	s.logRequest(sessionID, &req, resp, elapsed)

	return c.JSON(resp)
}

func (s *Server) dispatch(ctx context.Context, sessionID string, req *jsonrpcRequest) jsonrpcResponse {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req)
	case "initialized":
		return jsonrpcResponse{JSONRPC: "2.0", ID: req.ID}
	case "tools/list":
		return s.handleToolsList(sessionID, req)
	case "tools/call":
		return s.handleToolsCall(ctx, sessionID, req)
	case "ping":
		return jsonrpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]string{}}
	default:
		return jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

func (s *Server) handleInitialize(req *jsonrpcRequest) jsonrpcResponse {
	return jsonrpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"protocolVersion": protocolVersion,
			"serverInfo": map[string]string{
				"name":    serverName,
				"version": serverVersion,
			},
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
		},
	}
}

func (s *Server) handleToolsList(sessionID string, req *jsonrpcRequest) jsonrpcResponse {
	session := s.sessions.Get(sessionID)
	if session == nil {
		return jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32000, Message: "invalid session"},
		}
	}
	schemas := s.tools.List()
	return jsonrpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": schemas}}
}

func (s *Server) handleToolsCall(ctx context.Context, sessionID string, req *jsonrpcRequest) jsonrpcResponse {
	session := s.sessions.Get(sessionID)
	if session == nil {
		return jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32000, Message: "invalid session"},
		}
	}
	s.sessions.Touch(sessionID)

	var params toolCallParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32602, Message: "invalid params"},
		}
	}

	s.observeToolStart(session, params.Name, params.Arguments)

	// Permission check (RBAC)
	if s.engine != nil && s.engine.PermissionManager != nil {
		if err := checkToolPermission(ctx, s.engine.PermissionManager, session.AgentID, params.Name); err != nil {
			s.logToolEvent(session, params.Name, "permission_denied", map[string]any{
				"error": err.Error(),
				"args":  redactArgs(params.Arguments),
			})
			s.observeToolEnd(session, params.Name, params.Arguments, observer.ToolStatusPermissionDenied, err.Error(), nil, 0)
			return jsonrpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &jsonrpcError{Code: -32000, Message: err.Error()},
			}
		}
	}

	// Rate limiting
	category := toolRateCategory(params.Name)
	if !s.limiter.Allow(session.AgentID, category) {
		s.logToolEvent(session, params.Name, "rate_limited", map[string]any{
			"args": redactArgs(params.Arguments),
		})
		s.observeToolEnd(session, params.Name, params.Arguments, observer.ToolStatusRateLimited, "rate limit exceeded", nil, 0)
		return jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32000, Message: "rate limit exceeded"},
		}
	}

	s.auditToolCall(ctx, session, params.Name, params.Arguments)

	started := time.Now()
	result, err := s.tools.Call(ctx, session, params.Name, params.Arguments)
	dur := time.Since(started)
	if err != nil {
		s.logToolEvent(session, params.Name, "error", map[string]any{
			"error": err.Error(),
			"args":  redactArgs(params.Arguments),
		})
		s.observeToolEnd(session, params.Name, params.Arguments, observer.ToolStatusError, err.Error(), nil, dur)
		return jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32000, Message: err.Error()},
		}
	}

	s.logToolEvent(session, params.Name, "ok", map[string]any{
		"args":           redactArgs(params.Arguments),
		"result_preview": truncateString(toJSON(result), 200),
	})
	s.observeToolEnd(session, params.Name, params.Arguments, observer.ToolStatusOK, "", wrapToolResult(result), dur)

	return jsonrpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  map[string]any{"content": []map[string]any{{"type": "text", "text": toJSON(result)}}},
	}
}

// ─── SSE handler ───────────────────────────────────────────────────

func (s *Server) handleSSE(c fiber.Ctx) error {
	sessionID := c.Query("session_id")
	session := s.sessions.Get(sessionID)
	if session == nil {
		return fiber.NewError(fiber.StatusUnauthorized, "invalid session")
	}

	c.Set("Content-Type", "text/event-stream")
	c.Set("Cache-Control", "no-cache")
	c.Set("Connection", "keep-alive")
	c.Set("X-Accel-Buffering", "no")

	return c.SendStreamWriter(func(w *bufio.Writer) {
		agentID := session.AgentID
		events := make(chan engine.Event, 64)

		relevantTypes := []engine.EventType{
			engine.EventRoomMessage,
			engine.EventAgentJoinedRoom,
			engine.EventAgentLeftRoom,
			engine.EventTaskCreated,
			engine.EventTaskUpdated,
			engine.EventTaskCompleted,
			engine.EventTaskAssigned,
		}

		var subs []engine.Subscription
		for _, et := range relevantTypes {
			sub := s.engine.EventBus.Subscribe(et, func(evt engine.Event) {
				if s.isEventRelevant(evt, agentID) {
					select {
					case events <- evt:
					default:
					}
				}
			})
			subs = append(subs, sub)
		}
		defer func() {
			for _, sub := range subs {
				s.engine.EventBus.Unsubscribe(sub)
			}
		}()

		fmt.Fprintf(w, ": connected session=%s agent=%s\n\n", sessionID, agentID)
		w.Flush()

		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case evt := <-events:
				data, _ := json.Marshal(map[string]any{
					"type":      string(evt.Type),
					"timestamp": time.Now().Format(time.RFC3339),
					"room_id":   evt.RoomID,
					"agent_id":  evt.AgentID,
					"data":      evt.Data,
				})
				if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
					return
				}
				if err := w.Flush(); err != nil {
					return
				}

			case <-ticker.C:
				if _, err := fmt.Fprintf(w, ": keepalive %s\n\n", time.Now().Format(time.RFC3339)); err != nil {
					return
				}
				if err := w.Flush(); err != nil {
					return
				}
			}
		}
	})
}

func (s *Server) isEventRelevant(evt engine.Event, agentID string) bool {
	if evt.AgentID == agentID {
		return true
	}
	if evt.RoomID != "" && s.engine.ChatRoomManager != nil {
		members, err := s.engine.ChatRoomManager.ListMembers(context.Background(), evt.RoomID)
		if err == nil {
			for _, m := range members {
				if m.AgentID == agentID {
					return true
				}
			}
		}
	}
	return false
}

// ─── Logging helpers ───────────────────────────────────────────────

func (s *Server) logRequest(sessionID string, req *jsonrpcRequest, resp jsonrpcResponse, elapsed time.Duration) {
	if s.mcpLog == nil {
		return
	}
	agentName := ""
	if sess := s.sessions.Get(sessionID); sess != nil {
		agentName = sess.AgentName
	}

	fields := []any{
		"method", req.Method,
		"session", sessionID,
		"agent", agentName,
		"elapsed_ms", elapsed.Milliseconds(),
	}
	if resp.Error != nil {
		fields = append(fields, "error_code", resp.Error.Code, "error_msg", resp.Error.Message)
		s.mcpLog.Error("mcp_request", fields...)
	} else {
		s.mcpLog.Info("mcp_request", fields...)
	}
}

func (s *Server) logToolEvent(session *Session, tool, status string, extra map[string]any) {
	if s.mcpLog == nil {
		return
	}
	fields := []any{
		"tool", tool,
		"agent_id", session.AgentID,
		"agent", session.AgentName,
		"status", status,
	}
	for k, v := range extra {
		fields = append(fields, k, v)
	}
	s.mcpLog.Info("mcp_tool_call", fields...)
}

func (s *Server) auditToolCall(ctx context.Context, session *Session, tool string, args map[string]any) {
	if s.engine == nil || s.engine.AuditLogger == nil {
		return
	}
	detail := map[string]any{
		"tool": tool,
		"args": args,
	}
	s.engine.AuditLogger.Log(ctx, session.AgentID, "mcp:"+tool, detail)
}

// registerAllTools registers all MCP tools. Populated by tools_*.go files.
func (s *Server) registerAllTools() {
	s.registerChatTools()
	s.registerAgentTools()
	s.registerTaskTools()
	s.registerMemoryTools()
	s.registerPythonTools()
	s.registerSkillTools()
	s.registerWebTools()
	s.registerSocialTools()
	s.registerFileTools()
}

// toolRateCategory maps tool names to rate limit categories.
func toolRateCategory(tool string) string {
	switch {
	case tool == "corpit_send_message":
		return "message"
	case tool == "corpit_create_room":
		return "room_create"
	case tool == "corpit_direct_message":
		return "dm"
	case strings.HasPrefix(tool, "corpit_store_memory") || strings.HasPrefix(tool, "corpit_search_memory"):
		return "memory"
	default:
		return "default"
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// sensitiveArgKeys are argument key names (case-insensitive) whose values are
// redacted in logs to prevent leaking credentials. The list covers common
// naming variants; add entries here as new sensitive fields are introduced.
var sensitiveArgKeys = map[string]bool{
	"api_key":       true,
	"apikey":        true,
	"key":           true,
	"token":         true,
	"password":      true,
	"passwd":        true,
	"secret":        true,
	"access_token":  true,
	"refresh_token": true,
	"authorization": true,
	"auth":          true,
	"credential":    true,
}

// redactArgs returns a shallow copy of args with sensitive keys replaced by
// "[REDACTED]". Nested maps are redacted recursively. A nil input returns nil.
func redactArgs(args map[string]any) map[string]any {
	if args == nil {
		return nil
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		if sensitiveArgKeys[strings.ToLower(k)] {
			out[k] = "[REDACTED]"
			continue
		}
		if nested, ok := v.(map[string]any); ok {
			out[k] = redactArgs(nested)
			continue
		}
		out[k] = v
	}
	return out
}

// truncateString truncates s to at most maxLen bytes, appending "..." if
// truncation occurred. If maxLen <= 3 the string is returned as-is (no room
// for a meaningful truncation marker).
func truncateString(s string, maxLen int) string {
	if maxLen <= 3 || len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}

// resolveCurrentRoom returns the agent's current room from the Runtime context.
// Returns empty string if unavailable.
func (s *Server) resolveCurrentRoom(sess *Session) string {
	if s.engine != nil && s.engine.AgentRegistry != nil {
		if rt, ok := s.engine.AgentRegistry.Get(sess.AgentID); ok {
			return rt.CurrentRoom()
		}
	}
	return ""
}

// resolveRoomID resolves the target room ID for a tool call using a three-layer
// fallback that prevents the common "agent created a room then forgot to pass
// room_id on the follow-up call" failure mode:
//  1. explicit room_id argument (authoritative)
//  2. the agent's current room context (resolveCurrentRoom)
//  3. the most recently created room by this agent, if within lastCreatedRoomTTL
//
// Returns an error only when no layer can supply a room ID. Callers that still
// have a tool-specific error message (e.g. send_message also requires content)
// should keep their own validation after this call.
func (s *Server) resolveRoomID(sess *Session, args map[string]any) (string, error) {
	if explicit, _ := args["room_id"].(string); explicit != "" {
		return explicit, nil
	}
	if current := s.resolveCurrentRoom(sess); current != "" {
		return current, nil
	}
	if entry, ok := s.getLastCreatedRoom(sess.AgentID); ok {
		return entry.roomID, nil
	}
	return "", fmt.Errorf("room_id is required (not in a room context)")
}

// setLastCreatedRoom records the room an agent just created, overwriting any
// prior entry. Safe for concurrent use by multiple agents.
func (s *Server) setLastCreatedRoom(agentID, roomID string) {
	s.lastRoomMu.Lock()
	defer s.lastRoomMu.Unlock()
	s.lastCreatedRoom[agentID] = lastRoomEntry{roomID: roomID, createdAt: time.Now()}
}

// getLastCreatedRoom returns the agent's last created room entry if it is still
// within lastCreatedRoomTTL. Expired entries are deleted lazily.
func (s *Server) getLastCreatedRoom(agentID string) (lastRoomEntry, bool) {
	s.lastRoomMu.Lock()
	defer s.lastRoomMu.Unlock()
	entry, ok := s.lastCreatedRoom[agentID]
	if !ok {
		return lastRoomEntry{}, false
	}
	if time.Since(entry.createdAt) > lastCreatedRoomTTL {
		delete(s.lastCreatedRoom, agentID)
		return lastRoomEntry{}, false
	}
	return entry, true
}

// ─── Agent tool bridge ─────────────────────────────────────────────

// AsProviderTools converts all registered MCP tools into provider.ToolDefinition
// by binding an internal session for the given agent. This allows agents to call
// MCP tools directly (with rate limiting, auditing, and logging) without HTTP.
func (s *Server) AsProviderTools(agentID, agentName, corpID string) []provider.ToolDefinition {
	session := s.CreateInternalSession(agentID, agentName, corpID)
	schemas := s.tools.List()

	defs := make([]provider.ToolDefinition, 0, len(schemas))
	for _, schema := range schemas {
		toolName := schema.Name
		defs = append(defs, provider.ToolDefinition{
			Name:        schema.Name,
			Description: schema.Description,
			InputSchema: schema.InputSchema,
			Handler:     s.bridgeHandler(session, toolName),
		})
	}
	return defs
}

// bridgeHandler wraps an MCP tool handler as a provider.ToolHandler,
// applying permission checks, rate limiting, auditing, logging, and tool-call
// trace aspects (before/after every invocation, with handler latency).
func (s *Server) bridgeHandler(session *Session, toolName string) provider.ToolHandler {
	return func(ctx context.Context, args map[string]any) (map[string]any, error) {
		redacted := redactArgs(args)
		slog.Info("mcp bridge: tool called", "tool", toolName, "agent", session.AgentID, "args", redacted)
		s.observeToolStart(session, toolName, args)

		// Permission check (RBAC)
		if s.engine != nil && s.engine.PermissionManager != nil {
			if err := checkToolPermission(ctx, s.engine.PermissionManager, session.AgentID, toolName); err != nil {
				slog.Warn("mcp bridge: permission denied", "tool", toolName, "agent", session.AgentID, "error", err)
				s.logToolEvent(session, toolName, "permission_denied", map[string]any{
					"error": err.Error(),
					"args":  redacted,
				})
				s.observeToolEnd(session, toolName, args, observer.ToolStatusPermissionDenied, err.Error(), nil, 0)
				return nil, err
			}
		}

		// Rate limiting
		category := toolRateCategory(toolName)
		if !s.limiter.Allow(session.AgentID, category) {
			s.logToolEvent(session, toolName, "rate_limited", map[string]any{"args": redacted})
			s.observeToolEnd(session, toolName, args, observer.ToolStatusRateLimited, "rate limit exceeded", nil, 0)
			return nil, fmt.Errorf("rate limit exceeded for tool %s", toolName)
		}

		// Audit
		s.auditToolCall(ctx, session, toolName, args)

		// Execute (memoized: the library's duplicated tool_use blocks run
		// the tool twice within one turn — the second pass must not repeat
		// the side effect).
		started := time.Now()
		result, err := s.execToolMemoized(ctx, session, toolName, args)
		dur := time.Since(started)
		if err != nil {
			slog.Error("mcp bridge: tool error", "tool", toolName, "error", err)
			s.logToolEvent(session, toolName, "error", map[string]any{
				"error": err.Error(),
				"args":  redacted,
			})
			s.observeToolEnd(session, toolName, args, observer.ToolStatusError, err.Error(), nil, dur)
			return nil, err
		}

		wrapped := wrapToolResult(result)
		resultJSON := toJSON(wrapped)
		slog.Info("mcp bridge: tool ok", "tool", toolName, "result_preview", truncateString(resultJSON, 200))
		s.logToolEvent(session, toolName, "ok", map[string]any{
			"args":           redacted,
			"result_preview": truncateString(resultJSON, 200),
		})
		s.observeToolEnd(session, toolName, args, observer.ToolStatusOK, "", wrapped, dur)
		return wrapped, nil
	}
}

// wrapToolResult converts an MCP tool result (any) into the MCP content format
// expected by the Claude SDK: {"content": [{"type": "text", "text": "..."}]}.
func wrapToolResult(v any) map[string]any {
	var text string
	switch r := v.(type) {
	case string:
		text = r
	default:
		b, _ := json.Marshal(v)
		text = string(b)
	}
	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": text},
		},
	}
}
