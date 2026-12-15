package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/fiber/v3/middleware/recover"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/mcp"
	"github.com/ProjAnvil/Corpit/web"
)

// Server wraps a Fiber app and exposes the Corpit REST + WebSocket API.
type Server struct {
	app       *fiber.App
	engine    *engine.Engine
	mcpServer *mcp.Server
	addr      string
	logger    *slog.Logger
}

// NewServer creates a Server bound to the given engine and listen address.
// If an MCP server has already been created (e.g. for early bridge wiring), pass it
// via mcpSrv; otherwise pass nil and one will be created automatically.
func NewServer(eng *engine.Engine, addr string, mcpSrv *mcp.Server) *Server {
	app := fiber.New(fiber.Config{
		AppName:      "Corpit API",
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 0, // SSE requires long-lived connections; 0 disables timeout
		IdleTimeout:  60 * time.Second,
		ErrorHandler: errorHandler,
	})

	s := &Server{
		app:    app,
		engine: eng,
		addr:   addr,
		logger: slog.With("component", "api"),
	}

	// Use provided MCP server, or create a new one
	if mcpSrv != nil {
		s.mcpServer = mcpSrv
	} else {
		s.mcpServer = mcp.NewServer(eng)
	}
	// Tool-call trace aspects fan out onto the EventBus (both bridge paths),
	// so any subscriber sees every invocation with status and handler
	// latency. AddToolObserver also covers a provided server.
	s.mcpServer.AddToolObserver(engine.NewEventBusToolObserver(eng.EventBus))

	s.setupMiddleware()
	s.setupRoutes()
	return s
}

func (s *Server) setupMiddleware() {
	s.app.Use(recover.New())
	s.app.Use(cors.New())
}

func (s *Server) setupRoutes() {
	// Register probes before setupStaticFiles adds the SPA catch-all route.
	s.setupHealthRoutes()

	h := handlers.New(s.engine)

	api := s.app.Group("/api/v1")

	// A2A Agent Card: read-only discovery (DSN_55 §4.4), no delegation.
	agentCard := handlers.NewAgentCardHandler(s.engine, s.mcpServer)
	s.app.Get("/.well-known/agent-card.json", agentCard)
	api.Get("/agent-card", agentCard)

	// Corp
	api.Get("/corp", h.GetCorp)
	api.Get("/corps", h.ListCorps)
	api.Post("/corps", h.CreateCorp)
	api.Get("/corp/org-chart", h.GetOrgChart)
	api.Post("/corp/switch", h.SwitchCorp)

	// Departments
	api.Get("/departments", h.ListDepartments)
	// Deprecated (DSN_47 §3.7 B5): backend-only endpoint, no UI caller. Retained for API compatibility; do not build new features on it.
	api.Post("/departments", h.CreateDepartment)

	// Agents
	api.Get("/boot/status", h.GetBootStatus)
	api.Get("/agents", h.ListAgents)
	api.Get("/agents/:id", h.GetAgent)
	api.Get("/agents/:id/status", h.GetAgentStatus)
	api.Get("/agents/:id/settings", h.GetAgentSettings)
	api.Put("/agents/:id/settings", h.UpdateAgentSettings)
	api.Post("/agents", h.CreateAgent)
	api.Patch("/agents/:id", h.UpdateAgent)
	api.Delete("/agents/:id", h.DeleteAgent)
	api.Post("/agents/batch-delete", h.BatchDeleteAgents)

	// Corp templates (company blueprints)
	api.Get("/corp-templates", h.ListCorpTemplates)

	// Role templates
	api.Get("/role-templates", h.ListRoleTemplates)

	// Skill assembly (DSN_39)
	api.Get("/skills", h.GetSkillLibrary)
	api.Delete("/skills/:id", h.DeleteSkillLibrary)
	api.Get("/agents/:id/skills", h.GetAgentSkills)
	api.Post("/agents/:id/skills/:skill", h.AttachAgentSkill)
	api.Delete("/agents/:id/skills/:skill", h.DetachAgentSkill)

	// MCP services (DSN_40)
	api.Get("/mcp/services", h.ListMcpServices)
	api.Post("/mcp/services", h.CreateMcpService)
	api.Patch("/mcp/services/:id", h.UpdateMcpService)
	api.Delete("/mcp/services/:id", h.DeleteMcpService)
	api.Post("/mcp/services/:id/test", h.TestMcpService)

	// Rooms
	api.Get("/rooms", h.ListRoomsWithUnread)
	api.Get("/rooms/:id", h.GetRoom)
	api.Get("/rooms/:id/messages", h.ListMessages)
	api.Get("/rooms/:id/messages/search", h.SearchMessages)
	api.Get("/rooms/:id/members", h.ListRoomMembers)
	api.Post("/rooms", h.CreateRoom)
	api.Post("/rooms/:id/members", h.AddRoomMember)
	api.Post("/rooms/:id/messages", h.SendMessage)
	api.Post("/rooms/:id/read", h.MarkRoomRead)
	api.Post("/rooms/:id/cancel", h.CancelRoom)
	api.Post("/rooms/:id/agents/:agent_id/cancel", h.CancelAgent)
	api.Post("/rooms/:id/agents/:agent_id/retry", h.RetryAgent)
	api.Post("/rooms/:id/context", h.ApplyRoomContext)
	api.Put("/rooms/:id/admin", h.UpdateRoomAdmin)
	api.Delete("/rooms/:id", h.ArchiveRoom)

	// Global message search
	api.Get("/messages/search", h.SearchAllMessages)

	// Tasks
	// Deprecated (DSN_47 §3.7 B6): backend-only endpoint, no UI caller. Retained for API compatibility; do not build new features on it.
	api.Post("/tasks", h.CreateTask)
	api.Get("/tasks", h.ListTasks)
	api.Get("/tasks/:id", h.GetTask)
	// Background work attempts (the poll surface for task results).
	api.Get("/tasks/:id/runs", h.ListTaskRuns)
	// The assignee's recent tool activity (audit log since the latest run).
	api.Get("/tasks/:id/activity", h.ListTaskActivity)
	// Human supervision surface (kanban board actions). Status writes carry
	// an actor (defaults to "human") so audit rows answer "who moved this".
	// Assigning a blocked or in_review task requeues it for another attempt.
	api.Patch("/tasks/:id/status", h.UpdateTaskStatus)
	// Review chain: approve completes, reject requeues (chain of command);
	// reopen undoes a mistaken approval.
	api.Post("/tasks/:id/review", h.ReviewTaskHandler)
	// Human-owner lifecycle: resume/restart a blocked task, archive/unarchive.
	api.Post("/tasks/:id/resume", h.ResumeTask)
	api.Post("/tasks/:id/restart", h.RestartTask)
	api.Post("/tasks/:id/archive", h.ArchiveTask)
	api.Post("/tasks/:id/unarchive", h.UnarchiveTask)
	api.Post("/tasks/:id/assign", h.AssignTask)
	api.Delete("/tasks/:id", h.DeleteTask)

	// Decision records
	api.Get("/decisions", h.ListDecisions)
	api.Get("/decisions/:id", h.GetDecision)

	// Social graph
	api.Get("/social-graph", h.GetGraph)
	api.Get("/social-graph/stats", h.GetStats)
	api.Get("/social-graph/agents/:id/edges", h.GetAgentEdges)

	// Artifacts
	api.Get("/tasks/:id/artifacts", h.ListArtifacts)

	// Memory
	api.Get("/agents/:id/memories", h.ListAgentMemories)
	api.Get("/corp/memories", h.ListCorpMemories)

	// Memory engine configuration & reindex
	api.Patch("/corps/:id/memory-engine", h.UpdateCorpMemoryEngine)
	api.Get("/corps/:id/memory-engine", h.GetCorpMemoryEngine)
	api.Post("/corps/:id/memory/reindex", h.ReindexCorpMemory)
	api.Get("/corps/:id/memory/reindex", h.GetReindexStatus)
	api.Post("/memory/probe-embedding-models", h.ProbeEmbeddingModels)

	// Decision engine configuration (DSN_44)
	api.Get("/corps/:id/decision-engine", h.GetCorpDecisionEngine)
	api.Patch("/corps/:id/decision-engine", h.UpdateCorpDecisionEngine)
	api.Post("/corps/:id/decision-engine/test", h.TestCorpDecisionEngine)

	// Audit
	api.Get("/logs", h.ListLogs)

	// Control
	api.Post("/corp/pause", h.PauseCorp)
	api.Post("/corp/resume", h.ResumeCorp)

	// External skill scanning
	api.Get("/settings/skills", h.ListExternalSkills)
	api.Post("/settings/skills/scan", h.ScanExternalSkills)

	// AI settings
	api.Get("/settings/ai", h.GetAISettings)
	api.Put("/settings/ai", h.UpdateAISettings)

	// Provider management
	api.Get("/providers", h.ListProviders)
	api.Get("/providers/:id", h.GetProvider)
	api.Post("/providers", h.CreateProvider)
	api.Put("/providers/:id", h.UpdateProvider)
	api.Delete("/providers/:id", h.DeleteProvider)
	api.Get("/providers/:id/api-key", h.GetProviderAPIKey)
	api.Post("/providers/:id/ping", h.PingProvider)
	api.Post("/providers/ping-test", h.PingTestProvider)

	// Security / encryption key management
	api.Get("/security/encryption-status", h.GetEncryptionStatus)
	api.Post("/security/encryption-key", h.GenerateEncryptionKey)

	// DSN_32: uv Python bridge — management surface.
	// uv binary path management (global).
	api.Get("/settings/uv", h.GetUvStatus)
	api.Put("/settings/uv", h.SetUvPath)
	api.Post("/settings/uv/detect", h.DetectSystemUv)
	// Persistent Python environment (per-corp).
	api.Post("/corps/:id/python-env", h.CreatePythonEnv)
	api.Get("/corps/:id/python-env", h.GetPythonEnvStatus)
	api.Get("/corps/:id/python-env/packages", h.ListPythonPackages)
	api.Post("/corps/:id/python-env/packages", h.InstallPythonPackage)
	api.Delete("/corps/:id/python-env/packages/:pkg", h.UninstallPythonPackage)

	// Performance metrics
	if s.engine.MetricsCollector != nil {
		mh := handlers.NewMetricsHandler(s.engine.MetricsCollector)
		api.Get("/metrics", mh.GetMetrics)
		api.Get("/metrics/providers", mh.GetProviderMetrics)
		api.Get("/metrics/agents", mh.GetAgentMetrics)
	}

	// Task orchestration (read-only: decomposition has no approval gate).
	if s.engine.TaskOrchestrator != nil {
		oh := handlers.NewOrchestrationHandler(s.engine.TaskOrchestrator)
		api.Get("/tasks/:id/orchestration", oh.GetOrchestrationState)
	}

	// Available MCP tools
	api.Get("/tools", func(c fiber.Ctx) error {
		schemas := s.mcpServer.ListTools()
		type toolDTO struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		tools := make([]toolDTO, 0, len(schemas))
		for _, sc := range schemas {
			tools = append(tools, toolDTO{Name: sc.Name, Description: sc.Description})
		}
		return c.JSON(fiber.Map{"tools": tools})
	})

	// WebSocket / SSE event stream
	api.Get("/ws", h.EventStream)

	// Tool approvals (supervised permission mode)
	api.Get("/tool-approvals", h.ListPendingApprovals)
	api.Post("/tool-approvals/:id", h.ResolveToolApproval)
	api.Get("/tool-approvals/rules", h.ListApprovalRules)
	api.Delete("/tool-approvals/rules/:id", h.RemoveApprovalRule)

	// TrustedZone (DSN_26 L3 boundary directories) — agent-scoped.
	// GET lists all zones for an agent; DELETE removes one by ID.
	api.Get("/agents/:id/trusted-zones", h.ListTrustedZones)
	api.Delete("/agents/:id/trusted-zones/:zid", h.RemoveTrustedZone)

	// MCP server routes
	s.mcpServer.RegisterRoutes(s.app)

	// --- Static file serving for embedded frontend ---
	s.setupStaticFiles()
}

// setupStaticFiles serves the embedded Vue SPA from web.Dist.
// For any path that doesn't match an API route or a real file, it falls back
// to index.html so that Vue Router handles client-side routing.
func (s *Server) setupStaticFiles() {
	distFS, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		s.logger.Warn("embedded dist not available, skipping static file serving", "error", err)
		return
	}

	// Read index.html once for SPA fallback
	indexHTML, err := fs.ReadFile(distFS, "index.html")
	if err != nil {
		s.logger.Warn("index.html not found in dist, skipping static file serving", "error", err)
		return
	}

	s.app.Get("/*", func(c fiber.Ctx) error {
		path := c.Path()

		// Skip API paths (already handled by earlier routes)
		if strings.HasPrefix(path, "/api/") {
			return fiber.NewError(fiber.StatusNotFound, "not found")
		}

		// Try to serve the exact file
		trimmed := strings.TrimPrefix(path, "/")
		if trimmed == "" {
			trimmed = "index.html"
		}

		data, err := fs.ReadFile(distFS, trimmed)
		if err == nil {
			c.Set("Cache-Control", "public, max-age=31536000, immutable")
			contentType := detectContentType(trimmed)
			if strings.HasSuffix(trimmed, ".html") {
				c.Set("Cache-Control", "no-cache")
			}
			c.Set("Content-Type", contentType)
			return c.Send(data)
		}

		// SPA fallback: serve index.html for client-side routing
		c.Set("Content-Type", "text/html; charset=utf-8")
		c.Set("Cache-Control", "no-cache")
		return c.Send(indexHTML)
	})
}

func detectContentType(path string) string {
	switch {
	case strings.HasSuffix(path, ".html"):
		return "text/html; charset=utf-8"
	case strings.HasSuffix(path, ".css"):
		return "text/css; charset=utf-8"
	case strings.HasSuffix(path, ".js"):
		return "application/javascript; charset=utf-8"
	case strings.HasSuffix(path, ".json"):
		return "application/json; charset=utf-8"
	case strings.HasSuffix(path, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(path, ".png"):
		return "image/png"
	case strings.HasSuffix(path, ".ico"):
		return "image/x-icon"
	case strings.HasSuffix(path, ".woff2"):
		return "font/woff2"
	case strings.HasSuffix(path, ".woff"):
		return "font/woff"
	default:
		return http.DetectContentType(nil)
	}
}

// Start begins listening. Blocks until the server is shut down.
func (s *Server) Start() error {
	s.logger.Info("starting API server", "addr", s.addr)
	return s.app.Listen(s.addr)
}

// Stop gracefully shuts down the server.
func (s *Server) Stop() error {
	s.logger.Info("stopping API server")
	s.mcpServer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.app.ShutdownWithContext(ctx)
}

// MCPServer returns the underlying MCP server for session creation, logging init, etc.
func (s *Server) MCPServer() *mcp.Server {
	return s.mcpServer
}

// App exposes the underlying Fiber app (useful for testing).
func (s *Server) App() *fiber.App {
	return s.app
}

// ErrorResponse is the standard JSON error envelope.
type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail carries the error payload.
type ErrorDetail struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func errorHandler(c fiber.Ctx, err error) error {
	code := fiber.StatusInternalServerError
	if fe, ok := errors.AsType[*fiber.Error](err); ok {
		code = fe.Code
	}
	return c.Status(code).JSON(ErrorResponse{
		Error: ErrorDetail{Code: code, Message: err.Error()},
	})
}
