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
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/rs/zerolog"
	slogzerolog "github.com/samber/slog-zerolog/v2"
)

const (
	protocolVersion = "2024-11-05"
	serverName      = "corpit-mcp"
	serverVersion   = "0.4.0"
)

// Server implements the Model Context Protocol over HTTP+SSE.
type Server struct {
	engine   *engine.Engine
	sessions *SessionManager
	tools    *ToolRegistry
	limiter  *RateLimiter
	logger   *slog.Logger // stderr/stdout logger
	mcpLog   *slog.Logger // corp log file logger
	logFile  io.Closer
}

// NewServer creates a new MCP server backed by the engine.
func NewServer(eng *engine.Engine) *Server {
	s := &Server{
		engine:   eng,
		sessions: NewSessionManager(),
		tools:    NewToolRegistry(),
		limiter:  NewRateLimiter(),
		logger:   slog.With("component", "mcp"),
	}
	s.registerAllTools()
	return s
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

	// Permission check (RBAC)
	if s.engine != nil && s.engine.PermissionManager != nil {
		if err := checkToolPermission(ctx, s.engine.PermissionManager, session.AgentID, params.Name); err != nil {
			s.logToolEvent(session, params.Name, "permission_denied", map[string]any{"error": err.Error()})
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
		s.logToolEvent(session, params.Name, "rate_limited", nil)
		return jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32000, Message: "rate limit exceeded"},
		}
	}

	s.auditToolCall(ctx, session, params.Name, params.Arguments)

	result, err := s.tools.Call(ctx, session, params.Name, params.Arguments)
	if err != nil {
		s.logToolEvent(session, params.Name, "error", map[string]any{"error": err.Error()})
		return jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32000, Message: err.Error()},
		}
	}

	s.logToolEvent(session, params.Name, "ok", nil)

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
// applying permission checks, rate limiting, auditing, and logging.
func (s *Server) bridgeHandler(session *Session, toolName string) provider.ToolHandler {
	return func(ctx context.Context, args map[string]any) (map[string]any, error) {
		slog.Info("mcp bridge: tool called", "tool", toolName, "agent", session.AgentID, "args", args)

		// Permission check (RBAC)
		if s.engine != nil && s.engine.PermissionManager != nil {
			if err := checkToolPermission(ctx, s.engine.PermissionManager, session.AgentID, toolName); err != nil {
				slog.Warn("mcp bridge: permission denied", "tool", toolName, "agent", session.AgentID, "error", err)
				s.logToolEvent(session, toolName, "permission_denied", map[string]any{"error": err.Error()})
				return nil, err
			}
		}

		// Rate limiting
		category := toolRateCategory(toolName)
		if !s.limiter.Allow(session.AgentID, category) {
			return nil, fmt.Errorf("rate limit exceeded for tool %s", toolName)
		}

		// Audit
		s.auditToolCall(ctx, session, toolName, args)

		// Execute
		result, err := s.tools.Call(ctx, session, toolName, args)
		if err != nil {
			slog.Error("mcp bridge: tool error", "tool", toolName, "error", err)
			s.logToolEvent(session, toolName, "error", map[string]any{"error": err.Error()})
			return nil, err
		}

		wrapped := wrapToolResult(result)
		slog.Info("mcp bridge: tool ok", "tool", toolName, "result_preview", toJSON(wrapped)[:min(200, len(toJSON(wrapped)))])
		s.logToolEvent(session, toolName, "ok", nil)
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
