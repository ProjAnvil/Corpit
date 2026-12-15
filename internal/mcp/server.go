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
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/rs/zerolog"
	slogzerolog "github.com/samber/slog-zerolog/v2"
)

const (
	protocolVersion = "2026-07-28"
	// legacyProtocolVersion is what the deprecated HTTP+SSE endpoint must
	// answer to the WoCA client, which still negotiates 2024-11-05.
	legacyProtocolVersion = "2024-11-05"
	serverName            = "corpit-mcp"
	serverVersion         = "0.4.0"

	// toolStatusIdempotentReplay labels a settled call served from the
	// idempotency cache rather than a fresh tool execution. Keep it tied to
	// the observer constant so the two sides cannot drift.
	toolStatusIdempotentReplay = observer.ToolStatusIdempotentReplay

	metaProtocolVersionKey    = "io.modelcontextprotocol/protocolVersion"
	metaClientCapabilitiesKey = "clientCapabilities"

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
	// idempotency is the corp-DB claim store shared by bridgeHandler and
	// handleToolsCall. Nil when no corp DB is available (bare test servers).
	idempotency IdempotencyStore
	logger      *slog.Logger // stderr/stdout logger
	mcpLog      *slog.Logger // corp log file logger
	logFile     io.Closer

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
		idempotency:     idempotencyStoreFor(eng),
		lastCreatedRoom: make(map[string]lastRoomEntry),
		toolObs:         observer.NewComposite(),
	}
	for _, opt := range opts {
		opt(s)
	}
	s.registerAllTools()
	return s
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
	// POST /mcp is the stateless Streamable HTTP endpoint for 2026-07-28.
	app.Post("/mcp", s.handleStateless)

	// Deprecated: /mcp/v1/message and /mcp/v1/sse are the 2024-11-05 HTTP+SSE
	// transport kept only for the WoCA MCP client, which still handshakes with
	// Mcp-Session-Id. Remove this group once ProjAnvil/WoCA#5 (upgrade the
	// client to 2026-07-28) lands; until then POST /mcp and the legacy group
	// run side by side.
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
	// Meta carries the MCP `_meta` fields: protocolVersion,
	// clientCapabilities and the SEP-414 trace propagation values.
	Meta map[string]any `json:"_meta,omitempty"`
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

// handleMessage serves the deprecated legacy JSON-RPC endpoint.
//
// Deprecated: kept for the WoCA 2024-11-05 client until ProjAnvil/WoCA#5 is
// resolved; new clients use the stateless POST /mcp endpoint.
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

// handleStateless serves POST /mcp (Streamable HTTP, stateless). Stateless
// refers to the protocol layer: there is no initialize/Mcp-Session-Id
// handshake. The transport still authenticates with the same 128-bit random
// X-MCP-Session token used by the legacy endpoint, resolved through
// SessionManager as an identity cache. Enumerable agent IDs are deliberately
// NOT accepted as credentials — that would allow impersonating a privileged
// agent (e.g. one holding exec.shell) to call corpit_run_shell.
func (s *Server) handleStateless(c fiber.Ctx) error {
	var req jsonrpcRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(400).JSON(jsonrpcResponse{
			JSONRPC: "2.0",
			Error:   &jsonrpcError{Code: -32700, Message: "parse error"},
		})
	}

	session := s.sessions.Get(c.Get("X-MCP-Session"))
	if session == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32000, Message: "invalid session"},
		})
	}

	// Mcp-Method / Mcp-Name are optional routing hints (SEP-414); they travel
	// in the same trace context as the _meta propagation values.
	ctx := context.WithValue(c.Context(), traceContextKey{}, TraceContext{
		Method: c.Get("Mcp-Method"),
		Name:   c.Get("Mcp-Name"),
	})

	start := time.Now()
	resp := s.dispatchStateless(ctx, session.SessionID, &req)
	s.logRequest(session.SessionID, &req, resp, time.Since(start))
	return c.JSON(resp)
}

// dispatch is the legacy /mcp/v1/message dispatcher.
func (s *Server) dispatch(ctx context.Context, sessionID string, req *jsonrpcRequest) jsonrpcResponse {
	return s.dispatchRequest(ctx, sessionID, req, false)
}

// dispatchStateless dispatches a POST /mcp request and stamps resultType on
// every successful result.
func (s *Server) dispatchStateless(ctx context.Context, sessionID string, req *jsonrpcRequest) jsonrpcResponse {
	resp := s.dispatchRequest(ctx, sessionID, req, true)
	if resp.Error == nil {
		resp.Result = withResultType(resp.Result)
	}
	return resp
}

// withResultType adds the default resultType to a successful JSON-RPC result.
// All current results are JSON objects, so the content shape stays intact.
func withResultType(result any) any {
	m, ok := result.(map[string]any)
	if !ok {
		return result
	}
	if _, exists := m["resultType"]; !exists {
		m["resultType"] = "complete"
	}
	return m
}

// metaString reads a string-valued `_meta` field, ignoring anything else.
func metaString(meta map[string]any, key string) string {
	v, _ := meta[key].(string)
	return v
}

type traceContextKey struct{}

// TraceContext holds the SEP-414 propagation values carried by `_meta`, plus
// the optional Mcp-Method / Mcp-Name headers. Corpit only passes these into
// the context; a full OTel exporter is out of scope for this round.
type TraceContext struct {
	TraceParent        string
	TraceState         string
	Baggage            string
	ClientCapabilities any
	Method             string
	Name               string
}

// traceContextFromMeta puts the `_meta` trace/negotiation values into ctx so
// downstream tool handlers (and future telemetry sinks) can read them without
// changing the observed call shapes. Existing header-derived fields survive.
func traceContextFromMeta(ctx context.Context, meta map[string]any) context.Context {
	tc, _ := ctx.Value(traceContextKey{}).(TraceContext)
	tc.TraceParent = metaString(meta, "traceparent")
	tc.TraceState = metaString(meta, "tracestate")
	tc.Baggage = metaString(meta, "baggage")
	tc.ClientCapabilities = meta[metaClientCapabilitiesKey]
	return context.WithValue(ctx, traceContextKey{}, tc)
}

// TraceContextFromContext returns the trace values attached to ctx.
func TraceContextFromContext(ctx context.Context) (TraceContext, bool) {
	tc, ok := ctx.Value(traceContextKey{}).(TraceContext)
	return tc, ok
}

// requestMeta reads `_meta` from the request envelope, falling back to the
// `params._meta` placement used by some MCP transports.
func requestMeta(req *jsonrpcRequest) map[string]any {
	if len(req.Meta) > 0 {
		return req.Meta
	}
	if len(req.Params) > 0 {
		var envelope struct {
			Meta map[string]any `json:"_meta"`
		}
		if err := json.Unmarshal(req.Params, &envelope); err == nil {
			return envelope.Meta
		}
	}
	return nil
}

// requestTurnID gives every HTTP request a stable turn identity derived from
// its session token and JSON-RPC id. Retries of the same request share a key
// (idempotency), while distinct requests never collide on a time-window key —
// no silent replay of a write or stale read result. Notifications without an
// id get a fresh random identity.
func requestTurnID(sessionID string, req *jsonrpcRequest) string {
	id := fmt.Sprint(req.ID)
	if req.ID == nil {
		id = generateSessionID()
	}
	return "http:" + sessionID + ":" + id
}

func (s *Server) dispatchRequest(ctx context.Context, sessionID string, req *jsonrpcRequest, stateless bool) jsonrpcResponse {
	// HTTP paths have no woca run scope; inject the per-request identity
	// unless a caller already supplied an explicit turn id.
	if contextString(ctx, turnIDContextKey) == "" {
		ctx = WithTurnID(ctx, requestTurnID(sessionID, req))
	}
	if stateless {
		meta := requestMeta(req)
		// 2026-07-28 negotiates the version per request in _meta rather than
		// through an initialize handshake; a missing or different version is
		// an explicit protocol error.
		if v := metaString(meta, metaProtocolVersionKey); v != protocolVersion {
			return jsonrpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error: &jsonrpcError{Code: -32000, Message: fmt.Sprintf(
					"UnsupportedProtocolVersionError: client requested %q, server supports %q", v, protocolVersion)},
			}
		}
		ctx = traceContextFromMeta(ctx, meta)
	}

	switch req.Method {
	case "initialize":
		if !stateless {
			return s.handleInitialize(req)
		}
		// initialize belongs to the legacy handshake only; stateless requests
		// negotiate the version per request via _meta.
		return jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32601, Message: "method not found: initialize"},
		}
	case "initialized":
		// The legacy notification has no result; the stateless route stamps
		// resultType on its empty result below.
		if !stateless {
			return jsonrpcResponse{JSONRPC: "2.0", ID: req.ID}
		}
		return jsonrpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "server/discover":
		if !stateless {
			return jsonrpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &jsonrpcError{Code: -32601, Message: "method not found: server/discover"},
			}
		}
		return s.handleServerDiscover(req)
	case "tools/list":
		return s.handleToolsList(sessionID, req)
	case "tools/call":
		return s.handleToolsCall(ctx, sessionID, req)
	case "ping":
		return jsonrpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	default:
		return jsonrpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &jsonrpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
	}
}

// handleInitialize is the legacy handshake only; the stateless endpoint
// negotiates the version per request via _meta and never calls this.
//
// Deprecated: remove together with the legacy group once ProjAnvil/WoCA#5
// upgrades the WoCA MCP client to 2026-07-28.
func (s *Server) handleInitialize(req *jsonrpcRequest) jsonrpcResponse {
	return jsonrpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  serverDescription(legacyProtocolVersion),
	}
}

// serverDescription is the identity/capability view shared by the legacy
// initialize handshake and the stateless server/discover method, with the
// protocol version supplied by the caller so the two tracks never drift.
func serverDescription(version string) map[string]any {
	return map[string]any{
		"protocolVersion": version,
		"serverInfo": map[string]any{
			"name":    serverName,
			"version": serverVersion,
		},
		"capabilities": map[string]any{
			"tools": map[string]any{},
		},
	}
}

// handleServerDiscover answers server/discover for the stateless endpoint:
// the server's identity, negotiated version and capability set in one result.
func (s *Server) handleServerDiscover(req *jsonrpcRequest) jsonrpcResponse {
	return jsonrpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  serverDescription(protocolVersion),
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
		if err := checkToolPermission(ctx, s.engine.PermissionManager, session.AgentID, params.Name, params.Arguments); err != nil {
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
	key := s.callKey(ctx, session, params.Name, params.Arguments)
	result, replayed, err := IdempotentCallWithStatus(ctx, s.idempotency, key, func(ctx context.Context) (any, error) {
		return s.tools.Call(ctx, session, params.Name, params.Arguments)
	})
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

	settleStatus := observer.ToolStatusOK
	if replayed {
		settleStatus = toolStatusIdempotentReplay
	}
	s.logToolEvent(session, params.Name, settleStatus, map[string]any{
		"args":           redactArgs(params.Arguments),
		"result_preview": truncateString(toJSON(result), 200),
	})
	s.observeToolEnd(session, params.Name, params.Arguments, settleStatus, "", wrapToolResult(result), dur)

	return jsonrpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  map[string]any{"content": []map[string]any{{"type": "text", "text": toJSON(result)}}},
	}
}

// ─── SSE handler ───────────────────────────────────────────────────

// handleSSE serves the deprecated legacy event stream.
//
// Deprecated: remove together with /mcp/v1/message once ProjAnvil/WoCA#5 is
// resolved; the stateless endpoint does not use an SSE handshake.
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

// idempotencyStoreFor binds the wrapper to the corp DB when one is available.
func idempotencyStoreFor(eng *engine.Engine) IdempotencyStore {
	if eng == nil || eng.DB == nil {
		return nil
	}
	return repository.NewIdempotencyRepo(eng.DB)
}

// callKey derives the claim key for one tool call. The turn identity comes
// from ctx (woca tracing run scope in the normal bridge path); only the
// degraded run_id / time_window sources are audited.
func (s *Server) callKey(ctx context.Context, session *Session, tool string, args map[string]any) string {
	turnID, source := callTurnID(ctx)
	if source != "" && s.engine != nil && s.engine.AuditLogger != nil {
		s.engine.AuditLogger.Log(ctx, session.AgentID, "mcp:idempotency_turn_id_degraded",
			map[string]any{"tool": tool, "turn_id_source": source})
	}
	return IdempotencyKey(session.AgentID, tool, args, turnID)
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
	s.registerShellTools()
	s.registerOrgTools()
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
	case tool == "corpit_run_shell":
		return "shell"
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

// AsProviderTools converts registered MCP tools into provider.ToolDefinition
// by binding an internal session for the given agent. This allows agents to call
// MCP tools directly (with rate limiting, auditing, and logging) without HTTP.
//
// allowed is the agent's capability-derived tool surface. A non-nil slice is
// enforced: tools outside it are never converted, so the model cannot see —
// let alone emit — a call it has no capability for. nil keeps the legacy
// "expose everything" behaviour, used by tests and by callers that have not
// resolved a grant set.
func (s *Server) AsProviderTools(agentID, agentName, corpID string, allowed []string) []provider.ToolDefinition {
	session := s.CreateInternalSession(agentID, agentName, corpID)
	schemas := s.tools.List()

	var allow map[string]bool
	if allowed != nil {
		allow = make(map[string]bool, len(allowed))
		for _, name := range allowed {
			allow[name] = true
		}
	}

	defs := make([]provider.ToolDefinition, 0, len(schemas))
	for _, schema := range schemas {
		toolName := schema.Name
		if allow != nil && !allow[toolName] {
			continue
		}
		// Sensitive tools are derived from the same permission map used by the
		// RBAC gate: anything mapped to a non-read action needs an approval
		// decision upstream. Tools absent from the map stay unrestricted.
		approvalRequired := false
		if perm, ok := toolPermissionMap[toolName]; ok {
			approvalRequired = perm.Action != engine.ActionRead
		}
		defs = append(defs, provider.ToolDefinition{
			Name:             schema.Name,
			Description:      schema.Description,
			InputSchema:      schema.InputSchema,
			Handler:          s.bridgeHandler(session, toolName),
			ApprovalRequired: approvalRequired,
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
			if err := checkToolPermission(ctx, s.engine.PermissionManager, session.AgentID, toolName, args); err != nil {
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

		// Execute through the same claim wrapper as the HTTP tools/call path.
		started := time.Now()
		key := s.callKey(ctx, session, toolName, args)
		result, replayed, err := IdempotentCallWithStatus(ctx, s.idempotency, key, func(ctx context.Context) (any, error) {
			return s.tools.Call(ctx, session, toolName, args)
		})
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
		settleStatus := observer.ToolStatusOK
		if replayed {
			settleStatus = toolStatusIdempotentReplay
		}
		s.logToolEvent(session, toolName, settleStatus, map[string]any{
			"args":           redacted,
			"result_preview": truncateString(resultJSON, 200),
		})
		s.observeToolEnd(session, toolName, args, settleStatus, "", wrapped, dur)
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
