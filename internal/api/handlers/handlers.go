package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/internal/templates"
)

// Handler groups all HTTP handler methods.
type Handler struct {
	eng    *engine.Engine
	logger *slog.Logger
}

// New creates a Handler backed by the given engine.
func New(eng *engine.Engine) *Handler {
	return &Handler{eng: eng, logger: slog.With("component", "handler")}
}

// ---------------------------------------------------------------------------
// DTOs — thin wrappers so the repo structs get proper JSON tags
// ---------------------------------------------------------------------------

type corpDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Mission   string `json:"mission"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

type agentDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Level     string `json:"level"`
	DeptID    string `json:"dept_id"`
	ReportsTo string `json:"reports_to,omitempty"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Status    string `json:"status"`
	// ProviderProfile is the credential-profile (model service) name from
	// the agent's config JSON; empty = unassigned (legacy partner fallback).
	// Powers service usage counts and the team-page model overview.
	ProviderProfile string `json:"provider_profile,omitempty"`
	// SkillsCount is the number of explicit skill attachments (pinned
	// defaults included) — powers the assembly bench roster badges (DSN_39 §6).
	SkillsCount int    `json:"skills_count"`
	CreatedAt   string `json:"created_at"`
}

type deptDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	HeadAgentID string `json:"head_agent_id,omitempty"`
	CreatedAt   string `json:"created_at"`
}

type roleTemplateDTO struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	DisplayName     string `json:"display_name"`
	Level           string `json:"level"`
	Category        string `json:"category"`
	MaxCount        int    `json:"max_count"`
	CurrentCount    int    `json:"current_count"` // how many agents of this role already exist
	DefaultProvider string `json:"default_provider"`
	DefaultModel    string `json:"default_model"`
	Personality     string `json:"personality"` // JSON string
}

type roomDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Purpose   string `json:"purpose,omitempty"`
	TaskID    string `json:"task_id,omitempty"`
	RoomType  string `json:"room_type"`
	Status    string `json:"status"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`

	// Orchestration (DSN_27): default "freeform"; empty config = no overrides.
	OrchestrationMode   string `json:"orchestration_mode"`
	OrchestrationConfig any    `json:"orchestration_config,omitempty"`

	// AdminAgentID is the agent that decides invite requests. Empty means the
	// human operator is the admin.
	AdminAgentID string `json:"admin_agent_id"`

	// LastMessage is the newest message preview for the room, fetched in one
	// batched query so clients can seed their preview state from a single
	// room-listing request instead of one per-room messages call (anti-N+1).
	// Nil (omitted) for rooms without messages.
	LastMessage *lastMessageDTO `json:"last_message,omitempty"`
}

// lastMessageDTO is the per-room preview embedded in room listings.
type lastMessageDTO struct {
	Content   string `json:"content"`
	SenderID  string `json:"sender_id"`
	CreatedAt string `json:"created_at"`
}

type messageDTO struct {
	ID        string `json:"id"`
	RoomID    string `json:"room_id"`
	SenderID  string `json:"sender_id"`
	Type      string `json:"type"`
	Content   string `json:"content"`
	Metadata  string `json:"metadata,omitempty"`
	ReplyTo   string `json:"reply_to,omitempty"`
	CreatedAt string `json:"created_at"`
}

type taskDTO struct {
	ID          string  `json:"id"`
	ParentID    string  `json:"parent_id,omitempty"`
	Title       string  `json:"title"`
	Description string  `json:"description,omitempty"`
	AssignedTo  string  `json:"assigned_to,omitempty"`
	CreatedBy   string  `json:"created_by"`
	Status      string  `json:"status"`
	Priority    int     `json:"priority"`
	RoomID      string  `json:"room_id,omitempty"`
	RoomName    string  `json:"room_name,omitempty"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
	CompletedAt *string `json:"completed_at,omitempty"`
	// LatestRun is the task's newest background work attempt (GET /tasks and
	// GET /tasks/:id only); omitted when the task never ran.
	LatestRun *taskRunDTO `json:"latest_run,omitempty"`
	// Steps is the assignee's published plan; omitted when none.
	Steps []taskStepDTO `json:"steps,omitempty"`
	// ArchivedAt is set for archived tasks (the archived view).
	ArchivedAt *string `json:"archived_at,omitempty"`
}

// taskStepDTO is one step of a task's published plan.
type taskStepDTO struct {
	Title   string `json:"title"`
	Status  string `json:"status"`
	Updated string `json:"updated_at"`
	RunID   string `json:"run_id,omitempty"`
}

// taskRunDTO is one background work attempt of a task.
type taskRunDTO struct {
	ID         string  `json:"id"`
	TaskID     string  `json:"task_id"`
	AgentID    string  `json:"agent_id"`
	Status     string  `json:"status"`
	Report     string  `json:"report"`
	Error      string  `json:"error"`
	StartedAt  string  `json:"started_at"`
	FinishedAt *string `json:"finished_at,omitempty"`
}

type artifactDTO struct {
	ID        string `json:"id"`
	TaskID    string `json:"task_id"`
	Type      string `json:"type"`
	Name      string `json:"name"`
	Content   string `json:"content"`
	Version   int    `json:"version"`
	AgentID   string `json:"agent_id"`
	CreatedAt string `json:"created_at"`
}

type auditLogDTO struct {
	ID        string          `json:"id"`
	AgentID   string          `json:"agent_id"`
	Action    string          `json:"action"`
	Detail    json.RawMessage `json:"detail"`
	CreatedAt string          `json:"created_at"`
}

type memoryDTO struct {
	ID        string `json:"id"`
	AgentID   string `json:"agent_id,omitempty"`
	Type      string `json:"type"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
}

type memberDTO struct {
	AgentID  string `json:"agent_id"`
	JoinedAt string `json:"joined_at"`
}

// ---------------------------------------------------------------------------
// Converter helpers
// ---------------------------------------------------------------------------

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// agentProviderProfile reads the model service binding from an agent's config
// JSON. An empty result means the agent has no bound service. Every frontend
// readiness indicator derives its state from this value.
func agentProviderProfile(configJSON string) string {
	if configJSON == "" {
		return ""
	}
	var cfg struct {
		ProviderProfile string `json:"provider_profile"`
	}
	if json.Unmarshal([]byte(configJSON), &cfg) != nil {
		return ""
	}
	return cfg.ProviderProfile
}

func toAgentDTO(a *repository.Agent) agentDTO {
	dto := agentDTO{
		ID: a.ID, Name: a.Name, Role: a.Role, Level: a.Level,
		DeptID: a.DeptID, ReportsTo: a.ReportsTo,
		Provider: a.Provider, Model: a.Model, Status: a.Status,
		CreatedAt: fmtTime(a.CreatedAt),
	}
	// Surface the credential profile name so the frontend can group agents
	// by model service (provider config) without per-agent settings calls.
	dto.ProviderProfile = agentProviderProfile(a.Config)
	return dto
}

func toTaskDTO(t *repository.Task, roomName string) taskDTO {
	dto := taskDTO{
		ID: t.ID, ParentID: t.ParentID, Title: t.Title,
		Description: t.Description, AssignedTo: t.AssignedTo,
		CreatedBy: t.CreatedBy, Status: string(t.Status),
		Priority: t.Priority, RoomID: t.RoomID, RoomName: roomName,
		CreatedAt: fmtTime(t.CreatedAt), UpdatedAt: fmtTime(t.UpdatedAt),
	}
	if t.CompletedAt != nil {
		s := fmtTime(*t.CompletedAt)
		dto.CompletedAt = &s
	}
	if t.ArchivedAt != nil {
		s := fmtTime(*t.ArchivedAt)
		dto.ArchivedAt = &s
	}
	return dto
}

// toTaskStepDTOs converts a step list (nil-safe on error).
func toTaskStepDTOs(steps []*repository.TaskStep, err error) []taskStepDTO {
	if err != nil || len(steps) == 0 {
		return nil
	}
	out := make([]taskStepDTO, 0, len(steps))
	for _, s := range steps {
		out = append(out, taskStepDTO{
			Title: s.Title, Status: string(s.Status),
			Updated: fmtTime(s.UpdatedAt), RunID: s.RunID,
		})
	}
	return out
}

func toTaskRunDTO(r *repository.TaskRun) *taskRunDTO {
	dto := &taskRunDTO{
		ID: r.ID, TaskID: r.TaskID, AgentID: r.AgentID, Status: string(r.Status),
		Report: r.Report, Error: r.Error, StartedAt: fmtTime(r.StartedAt),
	}
	if r.FinishedAt != nil {
		dto.FinishedAt = new(fmtTime(*r.FinishedAt))
	}
	return dto
}

func toRoomDTO(r *repository.ChatRoom) roomDTO {
	roomType := string(r.RoomType)
	if roomType == "" {
		roomType = "group"
	}
	mode := r.OrchestrationMode
	if mode == "" {
		mode = "freeform"
	}
	dto := roomDTO{
		ID: r.ID, Name: r.Name, Purpose: r.Purpose,
		TaskID: r.TaskID, RoomType: roomType, Status: r.Status,
		CreatedBy: r.CreatedBy, CreatedAt: fmtTime(r.CreatedAt),
		OrchestrationMode: mode,
		AdminAgentID:      r.AdminAgentID,
	}
	// Parse orchestration_config JSON into a generic object so the client gets
	// structured data; empty config is omitted.
	if r.OrchestrationConfig != "" {
		var raw map[string]any
		if err := json.Unmarshal([]byte(r.OrchestrationConfig), &raw); err == nil {
			dto.OrchestrationConfig = raw
		} else {
			// Fall back to raw string on parse failure.
			dto.OrchestrationConfig = r.OrchestrationConfig
		}
	}
	return dto
}

func toMessageDTO(m *repository.Message) messageDTO {
	return messageDTO{
		ID: m.ID, RoomID: m.RoomID, SenderID: m.SenderID,
		Type: string(m.Type), Content: m.Content,
		Metadata: m.Metadata, ReplyTo: m.ReplyTo,
		CreatedAt: fmtTime(m.CreatedAt),
	}
}

// ---------------------------------------------------------------------------
// Corp
// ---------------------------------------------------------------------------

// GetCorp returns the current corp info + engine status.
func (h *Handler) GetCorp(c fiber.Ctx) error {
	ctx := c.Context()
	corps, err := h.eng.CorpManager.ListCorps(ctx)
	if err != nil || len(corps) == 0 {
		return fiber.NewError(fiber.StatusNotFound, "no corp found")
	}
	// Report the corp the engine is actually running, not the first row — after
	// a switch the two differ. Falls back to the first row when the active id
	// is not in the list (engine not started yet).
	corp := corps[0]
	if active := h.eng.CorpID(); active != "" {
		for _, item := range corps {
			if item.ID == active {
				corp = item
				break
			}
		}
	}
	return c.JSON(corpDTO{
		ID: corp.ID, Name: corp.Name, Mission: corp.Mission,
		Status: string(h.eng.Status()), CreatedAt: fmtTime(corp.CreatedAt),
	})
}

// GetOrgChart returns a tree view of the org.
func (h *Handler) GetOrgChart(c fiber.Ctx) error {
	ctx := c.Context()
	if h.eng.OrgManager == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "org manager not ready")
	}
	tree, err := h.eng.OrgManager.BuildOrgTree(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"tree": tree})
}

// ListCorps returns all corps from the global database.
func (h *Handler) ListCorps(c fiber.Ctx) error {
	ctx := c.Context()
	corps, err := h.eng.CorpManager.ListCorps(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]corpDTO, 0, len(corps))
	for _, corp := range corps {
		out = append(out, corpDTO{
			ID: corp.ID, Name: corp.Name, Mission: corp.Mission,
			Status: "active", CreatedAt: fmtTime(corp.CreatedAt),
		})
	}
	return c.JSON(fiber.Map{"corps": out})
}

// ---------------------------------------------------------------------------
// Departments
// ---------------------------------------------------------------------------

// ListDepartments returns all departments.
func (h *Handler) ListDepartments(c fiber.Ctx) error {
	ctx := c.Context()
	depts, err := h.eng.OrgManager.ListDepts(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]deptDTO, 0, len(depts))
	for _, d := range depts {
		out = append(out, deptDTO{
			ID: d.ID, Name: d.Name, Description: d.Description,
			HeadAgentID: d.HeadAgentID, CreatedAt: fmtTime(d.CreatedAt),
		})
	}
	return c.JSON(fiber.Map{"departments": out})
}

// ---------------------------------------------------------------------------
// Agents
// ---------------------------------------------------------------------------

// GetBootStatus reports asynchronous agent boot progress and event history.
// The frontend reads it once on mount, then follows agent.boot_state SSE.
func (h *Handler) GetBootStatus(c fiber.Ctx) error {
	return c.JSON(h.eng.BootStatus())
}

// ListAgents lists all agents in the corp, with optional cursor pagination.
func (h *Handler) ListAgents(c fiber.Ctx) error {
	ctx := c.Context()
	agents, err := h.eng.OrgManager.ListAgents(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	page := ParsePage(c)
	dtos := make([]agentDTO, 0, len(agents))
	for _, a := range agents {
		dto := toAgentDTO(a)
		// Enrich with runtime status if available. A runtime still assembling
		// reports booting instead of the stale idle row from the database.
		if rt, ok := h.eng.AgentRegistry.Get(a.ID); ok {
			dto.Status = string(rt.GetStatus())
		} else if h.eng.AgentBooting(a.ID) {
			dto.Status = string(agent.StatusBooting)
		}
		dtos = append(dtos, dto)
	}
	// Batch-enrich attachment counts for the assembly bench roster badges.
	if h.eng.SkillRegistry != nil {
		ids := make([]string, 0, len(agents))
		for _, a := range agents {
			ids = append(ids, a.ID)
		}
		if counts, err := h.eng.SkillRegistry.CountGrants(ctx, ids); err == nil {
			for i := range dtos {
				dtos[i].SkillsCount = counts[dtos[i].ID]
			}
		}
	}
	result := Paginate(dtos, page.Cursor, page.Limit, func(d agentDTO) string { return d.ID })
	return c.JSON(result)
}

// GetAgent returns a single agent.
func (h *Handler) GetAgent(c fiber.Ctx) error {
	ctx := c.Context()
	a, err := h.eng.OrgManager.GetAgent(ctx, c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}
	dto := toAgentDTO(a)
	if rt, ok := h.eng.AgentRegistry.Get(a.ID); ok {
		dto.Status = string(rt.GetStatus())
	} else if h.eng.AgentBooting(a.ID) {
		dto.Status = string(agent.StatusBooting)
	}
	if h.eng.SkillRegistry != nil {
		if counts, err := h.eng.SkillRegistry.CountGrants(ctx, []string{a.ID}); err == nil {
			dto.SkillsCount = counts[a.ID]
		}
	}
	return c.JSON(dto)
}

// GetAgentStatus returns runtime status for the agent (idle / busy / offline).
func (h *Handler) GetAgentStatus(c fiber.Ctx) error {
	rt, ok := h.eng.AgentRegistry.Get(c.Params("id"))
	if !ok {
		return fiber.NewError(fiber.StatusNotFound, "agent runtime not found")
	}
	return c.JSON(fiber.Map{
		"id":     rt.Profile.ID,
		"name":   rt.Profile.Name,
		"status": rt.GetStatus(),
	})
}

type createAgentReq struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Level    string `json:"level"`
	DeptID   string `json:"dept_id"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// Partner is only meaningful for langchain agents; it is stored in the
	// agent's config JSON under the "partner" key so that bootAgent can select
	// the matching partner config. Aligned with agentSettingsDTO.
	Partner *string `json:"partner,omitempty"`
	// ProviderProfile (DSN_47 §9.2): langchain credential profile, stored in
	// the agent's config JSON under "provider_profile" and resolved by exact
	// provider-config name at boot. Existence is not validated on create —
	// boot fails fast on a missing/disabled profile.
	ProviderProfile *string `json:"provider_profile,omitempty"`
	Persona         string  `json:"persona"`
	Temperament     string  `json:"temperament"`
	ToolMode        string  `json:"tool_mode"`
}

// CreateAgent hires a new agent and boots its runtime.
func (h *Handler) CreateAgent(c fiber.Ctx) error {
	var req createAgentReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	ctx := c.Context()
	// Hiring boots a runtime into AgentRegistry, which a corp switch clears.
	// Returning 201 for an agent that is about to be dropped is a hard bug to
	// trace, so refuse up front.
	if err := h.requireRunning(); err != nil {
		return err
	}

	// Enforce max_count: check if a template with max_count > 0 matches this role
	templates, _ := h.eng.CorpManager.ListRoleTemplates(ctx, h.eng.CorpID())
	for _, tmpl := range templates {
		if tmpl.DisplayName == req.Role && tmpl.MaxCount > 0 {
			agents, _ := h.eng.OrgManager.ListAgents(ctx)
			count := 0
			for _, a := range agents {
				if a.Role == req.Role {
					count++
				}
			}
			if count >= tmpl.MaxCount {
				return fiber.NewError(fiber.StatusConflict,
					fmt.Sprintf("角色「%s」最多允许 %d 人，当前已有 %d 人", req.Role, tmpl.MaxCount, count))
			}
			break
		}
	}

	agentRec, err := h.eng.HireAndBoot(ctx, engine.HireRequest{
		Name:            req.Name,
		Role:            req.Role,
		Level:           req.Level,
		DeptID:          req.DeptID,
		Provider:        req.Provider,
		Model:           req.Model,
		Partner:         req.Partner,
		ProviderProfile: req.ProviderProfile,
		Persona:         req.Persona,
		Temperament:     req.Temperament,
		ToolMode:        req.ToolMode,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.Status(fiber.StatusCreated).JSON(toAgentDTO(agentRec))
}

// DeleteAgent fires an agent and removes its runtime.
func (h *Handler) DeleteAgent(c fiber.Ctx) error {
	ctx := c.Context()
	agentID := c.Params("id")
	if err := h.eng.FireAndShutdown(ctx, agentID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"ok": true})
}

// BatchDeleteAgents deletes multiple agents in one request.
func (h *Handler) BatchDeleteAgents(c fiber.Ctx) error {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if len(req.IDs) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "ids is required")
	}

	ctx := c.Context()
	var errors []string
	deleted := 0
	for _, id := range req.IDs {
		if err := h.eng.FireAndShutdown(ctx, id); err != nil {
			errors = append(errors, fmt.Sprintf("%s: %v", id, err))
		} else {
			deleted++
		}
	}
	return c.JSON(fiber.Map{"ok": len(errors) == 0, "deleted": deleted, "errors": errors})
}

// ListRoleTemplates returns available agent templates for the current corp.
func (h *Handler) ListRoleTemplates(c fiber.Ctx) error {
	ctx := c.Context()
	templates, err := h.eng.CorpManager.ListRoleTemplates(ctx, h.eng.CorpID())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	// Count existing agents by role for max_count enforcement
	agents, _ := h.eng.OrgManager.ListAgents(ctx)
	roleCounts := make(map[string]int)
	for _, a := range agents {
		roleCounts[a.Role]++
	}

	out := make([]roleTemplateDTO, 0, len(templates))
	for _, t := range templates {
		out = append(out, roleTemplateDTO{
			ID:              t.ID,
			Name:            t.Name,
			DisplayName:     t.DisplayName,
			Level:           t.Level,
			Category:        t.Category,
			MaxCount:        t.MaxCount,
			CurrentCount:    roleCounts[t.DisplayName],
			DefaultProvider: t.DefaultProvider,
			DefaultModel:    t.DefaultModel,
			Personality:     t.Personality,
		})
	}
	return c.JSON(fiber.Map{"templates": out})
}

// updateAgentReq patches mutable agent fields. Pointer semantics (DSN_47
// T20, audit fix M-3): nil = leave unchanged; "" = explicit clear (dept
// unbind; a cleared role/level is not meaningful and is treated as absent);
// non-empty = update.
type updateAgentReq struct {
	Role   *string `json:"role,omitempty"`
	Level  *string `json:"level,omitempty"`
	DeptID *string `json:"dept_id,omitempty"`
}

// UpdateAgent patches mutable agent fields (role, level, dept reassignment).
func (h *Handler) UpdateAgent(c fiber.Ctx) error {
	var req updateAgentReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	ctx := c.Context()
	id := c.Params("id")

	// Role/level funnel through PromoteAgent (keeps its event semantics). A
	// role-only change back-fills the agent's current level so it is no
	// longer a silent no-op; an empty role string is ignored by PromoteAgent
	// itself (role cannot be cleared).
	if req.Role != nil || req.Level != nil {
		if h.eng.OrgManager != nil {
			level := ""
			if req.Level != nil {
				level = strings.TrimSpace(*req.Level)
			} else {
				cur, err := h.eng.OrgManager.GetAgent(ctx, id)
				if err != nil {
					return fiber.NewError(fiber.StatusNotFound, "agent not found")
				}
				level = cur.Level
			}
			role := ""
			if req.Role != nil {
				role = strings.TrimSpace(*req.Role)
			}
			if err := h.eng.OrgManager.PromoteAgent(ctx, id, agent.OrgLevel(level), role); err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, err.Error())
			}
		}
	}
	// Dept: non-empty reassigns; an explicit "" unbinds. ReassignAgent has
	// no unbind path (it skips empty dept IDs), so the clear is done here
	// via a direct read-modify-write of the agent row.
	if req.DeptID != nil && h.eng.OrgManager != nil {
		deptID := strings.TrimSpace(*req.DeptID)
		if deptID != "" {
			if err := h.eng.OrgManager.ReassignAgent(ctx, id, deptID, ""); err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, err.Error())
			}
		} else {
			a, err := h.eng.OrgManager.GetAgent(ctx, id)
			if err != nil {
				return fiber.NewError(fiber.StatusNotFound, "agent not found")
			}
			a.DeptID = ""
			if err := h.eng.OrgManager.UpdateAgent(ctx, a); err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, err.Error())
			}
		}
	}

	a, err := h.eng.OrgManager.GetAgent(ctx, id)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}
	return c.JSON(toAgentDTO(a))
}

// ---------------------------------------------------------------------------
// Rooms
// ---------------------------------------------------------------------------

func toLastMessageDTO(m *repository.Message) *lastMessageDTO {
	if m == nil {
		return nil
	}
	return &lastMessageDTO{
		Content:   m.Content,
		SenderID:  m.SenderID,
		CreatedAt: fmtTime(m.CreatedAt),
	}
}

// roomDTOsWithLastMessage converts rooms to DTOs and attaches each room's
// newest-message preview, fetched with ONE batched query (ListLastMessages)
// rather than a per-room messages call.
func (h *Handler) roomDTOsWithLastMessage(ctx context.Context, rooms []*repository.ChatRoom) ([]roomDTO, error) {
	out := make([]roomDTO, 0, len(rooms))
	ids := make([]string, 0, len(rooms))
	for _, r := range rooms {
		out = append(out, toRoomDTO(r))
		ids = append(ids, r.ID)
	}
	if len(ids) == 0 {
		return out, nil
	}
	last, err := h.eng.ChatRoomManager.LastMessages(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].LastMessage = toLastMessageDTO(last[out[i].ID])
	}
	return out, nil
}

// ListRooms lists active rooms.
func (h *Handler) ListRooms(c fiber.Ctx) error {
	ctx := c.Context()
	if h.eng.ChatRoomManager == nil {
		return c.JSON(fiber.Map{"rooms": []any{}})
	}
	rooms, err := h.eng.ChatRoomManager.ListActiveRooms(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out, err := h.roomDTOsWithLastMessage(ctx, rooms)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"rooms": out})
}

// GetRoom returns a single room.
func (h *Handler) GetRoom(c fiber.Ctx) error {
	ctx := c.Context()
	r, err := h.eng.ChatRoomManager.GetRoom(ctx, c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "room not found")
	}
	return c.JSON(toRoomDTO(r))
}

// ListMessages returns messages in a room with cursor pagination.
//
// Two modes (mutually exclusive):
//   - default: the most recent window, paged toward NEWER messages via
//     Paginate + `cursor` (an item ID from a previous page).
//   - `before=<msg_id>`: the page of messages strictly OLDER than the
//     anchor — the "load earlier history" path that can reach past the
//     recent window. items are ascending (oldest-first), next_cursor is
//     items[0].id (use it as the next `before` value; omitted when
//     exhausted) and has_more reports whether older messages remain.
func (h *Handler) ListMessages(c fiber.Ctx) error {
	ctx := c.Context()
	page := ParsePage(c)

	before := c.Query("before")
	if before != "" {
		if page.Cursor != "" {
			return fiber.NewError(fiber.StatusBadRequest, "before and cursor are mutually exclusive")
		}
		// Fetch limit+1 so the extra (oldest) row tells us whether older
		// history exists without a separate count query. The page served is
		// the limit rows CLOSEST to the anchor, so the lookahead row is
		// dropped from the front (oldest side) when present.
		msgs, err := h.eng.ChatRoomManager.GetMessagesBefore(ctx, c.Params("id"), before, page.Limit+1)
		if err != nil {
			if errors.Is(err, repository.ErrMessageNotFound) {
				return fiber.NewError(fiber.StatusBadRequest, "unknown before message id")
			}
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		hasMore := len(msgs) > page.Limit
		if hasMore {
			msgs = msgs[1:] // drop the lookahead row; keep the page adjacent to the anchor
		}
		dtos := make([]messageDTO, 0, len(msgs))
		for _, m := range msgs {
			dtos = append(dtos, toMessageDTO(m))
		}
		nextCursor := ""
		if hasMore && len(dtos) > 0 {
			nextCursor = dtos[0].ID // oldest item of this page = next before anchor
		}
		return c.JSON(PageResponse{Items: dtos, NextCursor: nextCursor, HasMore: hasMore})
	}

	// Raw history: a /clear boundary trims agent context, not the human's
	// chat log. The bounded GetMessages is reserved for context assembly.
	msgs, err := h.eng.ChatRoomManager.GetMessagesUnbounded(ctx, c.Params("id"), page.Limit+1)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	dtos := make([]messageDTO, 0, len(msgs))
	for _, m := range msgs {
		dtos = append(dtos, toMessageDTO(m))
	}
	result := Paginate(dtos, page.Cursor, page.Limit, func(d messageDTO) string { return d.ID })
	return c.JSON(result)
}

// ListRoomMembers returns current room membership.
func (h *Handler) ListRoomMembers(c fiber.Ctx) error {
	ctx := c.Context()
	members, err := h.eng.ChatRoomManager.ListMembers(ctx, c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]memberDTO, 0, len(members))
	for _, m := range members {
		out = append(out, memberDTO{AgentID: m.AgentID, JoinedAt: fmtTime(m.JoinedAt)})
	}
	return c.JSON(fiber.Map{"members": out})
}

// UpdateRoomAdmin assigns or clears the agent that decides invite requests.
// An empty admin_agent_id restores the human operator as admin.
func (h *Handler) UpdateRoomAdmin(c fiber.Ctx) error {
	var req struct {
		AdminAgentID string `json:"admin_agent_id"`
	}
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := h.eng.ChatRoomManager.SetAdminAgent(c.Context(), c.Params("id"), req.AdminAgentID); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return c.JSON(fiber.Map{"ok": true, "admin_agent_id": req.AdminAgentID})
}

type createRoomReq struct {
	Name                string   `json:"name"`
	Purpose             string   `json:"purpose"`
	AgentIDs            []string `json:"agent_ids"`
	SchedulerType       string   `json:"scheduler_type"`       // "event_driven" (default) or "auto" — freeform internal subdivision
	OrchestrationMode   string   `json:"orchestration_mode"`   // DSN_27: default "freeform"
	OrchestrationConfig any      `json:"orchestration_config"` // DSN_27: optional JSON
}

// CreateRoom creates a new chatroom and optionally adds members.
func (h *Handler) CreateRoom(c fiber.Ctx) error {
	var req createRoomReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	// Direct-message rooms (purpose starts with "direct:") may omit name.
	if req.Name == "" && !strings.HasPrefix(req.Purpose, "direct:") {
		return fiber.NewError(fiber.StatusBadRequest, "name is required")
	}

	ctx := c.Context()
	if err := h.requireRunning(); err != nil {
		return err
	}
	if h.eng.ChatRoomManager == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "chatroom manager not ready")
	}

	// Validate orchestration mode (DSN_27). Default to freeform when omitted.
	modeStr := req.OrchestrationMode
	if modeStr == "" {
		modeStr = string(engine.ModeFreeform)
	}
	mode, err := engine.ParseMode(modeStr)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	// DM rooms are force-exempted: mode is always freeform regardless of request.
	isDM := strings.HasPrefix(req.Purpose, "direct:")
	if isDM && mode != engine.ModeFreeform {
		slog.Warn("forcing DM room to freeform orchestration", "requested_mode", mode)
		mode = engine.ModeFreeform
	}

	// Serialize orchestration_config to a JSON string for persistence.
	configStr, err := serializeOrchestrationConfig(req.OrchestrationConfig)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("invalid orchestration_config: %v", err))
	}

	room, err := h.eng.ChatRoomManager.CreateRoom(ctx, req.Name, req.Purpose, "user")
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	// Persist orchestration mode + config on the room row.
	room.OrchestrationMode = string(mode)
	room.OrchestrationConfig = configStr
	if err := h.eng.PersistRoomOrchestration(ctx, room); err != nil {
		slog.Error("persist orchestration mode failed", "room", room.ID, "error", err)
	}
	// Mark as direct room if purpose indicates a 1-on-1 chat.
	if isDM {
		_ = h.eng.ChatRoomManager.SetRoomType(ctx, room.ID, repository.RoomTypeDirect)
		room.RoomType = repository.RoomTypeDirect
	}

	// Add requested agents as members
	for _, agentID := range req.AgentIDs {
		_ = h.eng.ChatRoomManager.JoinRoom(ctx, room.ID, agentID)
	}

	// Audit: record mode selection (DSN_27 §4.10).
	h.recordOrchestrationAudit(ctx, room.ID, mode, configStr)

	// Start the appropriate scheduler via the single factory entry point
	// (DSN_27 §4.7 / R5). CreateRoom passes the request's SchedulerType as the
	// freeform hint so the factory can split auto vs event_driven; orchestration
	// mode and DM are decided by the room's persisted state inside the helper.
	if !h.eng.IsSchedulerRunning(room.ID) {
		if err := h.eng.EnsureSchedulerForRoom(ctx, room.ID, req.SchedulerType); err != nil {
			slog.Error("start scheduler failed", "room", room.ID, "error", err)
		}
	}

	return c.Status(fiber.StatusCreated).JSON(toRoomDTO(room))
}

// serializeOrchestrationConfig marshals the request-side config payload (any JSON value)
// into a string. nil / empty inputs yield "".
func serializeOrchestrationConfig(cfg any) (string, error) {
	if cfg == nil {
		return "", nil
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("marshal config: %w", err)
	}
	return string(b), nil
}

// recordOrchestrationAudit writes an audit_log entry for orchestration mode selection.
func (h *Handler) recordOrchestrationAudit(ctx context.Context, roomID string, mode engine.ChatOrchestrationMode, configStr string) {
	detail := map[string]any{
		"room_id": roomID,
		"mode":    string(mode),
	}
	if configStr != "" {
		var raw map[string]any
		if err := json.Unmarshal([]byte(configStr), &raw); err == nil {
			detail["config"] = raw
		} else {
			detail["config"] = configStr
		}
	}
	detailJSON, _ := json.Marshal(detail)
	if err := h.eng.RecordAudit(ctx, "user", "orchestration_mode_set", string(detailJSON)); err != nil {
		slog.Warn("audit log write failed", "room", roomID, "error", err)
	}
}

type addRoomMemberReq struct {
	AgentID string `json:"agent_id"`
}

// AddRoomMember adds an agent to an existing room.
func (h *Handler) AddRoomMember(c fiber.Ctx) error {
	var req addRoomMemberReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.AgentID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "agent_id is required")
	}
	ctx := c.Context()
	if h.eng.ChatRoomManager == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "chatroom manager not ready")
	}
	if err := h.eng.ChatRoomManager.JoinRoom(ctx, c.Params("id"), req.AgentID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"ok": true})
}

type sendMessageReq struct {
	SenderID string `json:"sender_id"`
	Content  string `json:"content"`
	Type     string `json:"type"`
}

// SendMessage posts a message to a room.
func (h *Handler) SendMessage(c fiber.Ctx) error {
	var req sendMessageReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.Type == "" {
		req.Type = "text"
	}
	ctx := c.Context()
	if err := h.requireRunning(); err != nil {
		return err
	}
	roomID := c.Params("id")

	// Ensure a scheduler is running so agents can respond.
	// The CreateRoom handler starts the correct scheduler type; this is a
	// fallback for rooms that lost their scheduler (e.g. after restart).
	// R5 invariant: orchestration-mode rooms (sequential / concurrent / handoff
	// / groupchat) must be restored through the factory — falling back to
	// EventDriven would silently break the orchestration chain (DSN_27 §4.7).
	if !h.eng.IsSchedulerRunning(roomID) {
		if err := h.eng.EnsureSchedulerForRoom(ctx, roomID, engine.LegacyFreeformHint); err != nil {
			slog.Error("fallback scheduler start failed", "room", roomID, "error", err)
		}
	}

	// Only humans and the system may post without a membership check. Any
	// agent sender must be an active member of this room; taking sender_id
	// from the request body otherwise lets a caller impersonate an outsider.
	if !engine.IsHumanSender(req.SenderID) && req.SenderID != "system" {
		isMember, err := h.eng.ChatRoomManager.IsMember(ctx, roomID, req.SenderID)
		if err != nil || !isMember {
			return fiber.NewError(fiber.StatusForbidden, "sender is not an active member of the room")
		}
	}

	msg, err := h.eng.ChatRoomManager.SendMessage(ctx, roomID, req.SenderID, req.Content, repository.MessageType(req.Type))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.Status(fiber.StatusCreated).JSON(toMessageDTO(msg))
}

// ---------------------------------------------------------------------------
// Tasks
// ---------------------------------------------------------------------------

type createTaskReq struct {
	Title             string   `json:"title"`
	Description       string   `json:"description"`
	CreatedBy         string   `json:"created_by"`
	Priority          int      `json:"priority"`
	RoomID            string   `json:"room_id"`
	ExpectedArtifacts []string `json:"expected_artifacts"`
}

// CreateTask creates a new task bound to a room context.
func (h *Handler) CreateTask(c fiber.Ctx) error {
	var req createTaskReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.RoomID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "task requires a room context (room_id)")
	}
	ctx := c.Context()
	t, err := h.eng.TaskManager.CreateTaskWithArtifacts(ctx, req.Title, req.Description, req.CreatedBy, req.Priority, req.RoomID, req.ExpectedArtifacts)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.Status(fiber.StatusCreated).JSON(toTaskDTO(t, h.roomName(ctx, t.RoomID)))
}

// ListTasks lists tasks with optional status filter and pagination.
func (h *Handler) ListTasks(c fiber.Ctx) error {
	ctx := c.Context()
	page := ParsePage(c)

	var statusPtr *repository.TaskStatus
	if s := c.Query("status"); s != "" {
		ts := repository.TaskStatus(s)
		statusPtr = &ts
	}

	var tasks []*repository.Task
	var err error
	if c.Query("archived") == "true" || c.Query("archived") == "1" {
		tasks, err = h.eng.TaskManager.ListArchivedTasks(ctx, statusPtr)
	} else {
		tasks, err = h.eng.TaskManager.ListTasks(ctx, statusPtr)
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	roomNames := h.roomNameMap(ctx)
	ids := make([]string, 0, len(tasks))
	for _, t := range tasks {
		ids = append(ids, t.ID)
	}
	latest, err := h.eng.TaskManager.LatestRuns(ctx, ids)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	dtos := make([]taskDTO, 0, len(tasks))
	for _, t := range tasks {
		dto := toTaskDTO(t, roomNames[t.RoomID])
		if run, ok := latest[t.ID]; ok {
			dto.LatestRun = toTaskRunDTO(run)
		}
		dto.Steps = toTaskStepDTOs(h.eng.TaskManager.ListSteps(ctx, t.ID))
		dtos = append(dtos, dto)
	}
	result := Paginate(dtos, page.Cursor, page.Limit, func(d taskDTO) string { return d.ID })
	return c.JSON(result)
}

// GetTask returns a single task with its latest background work attempt.
func (h *Handler) GetTask(c fiber.Ctx) error {
	ctx := c.Context()
	t, err := h.eng.TaskManager.GetTask(ctx, c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	dto := toTaskDTO(t, h.roomName(ctx, t.RoomID))
	runs, err := h.eng.TaskManager.ListRuns(ctx, t.ID, 1)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if len(runs) > 0 {
		dto.LatestRun = toTaskRunDTO(runs[0])
	}
	dto.Steps = toTaskStepDTOs(h.eng.TaskManager.ListSteps(ctx, t.ID))
	return c.JSON(dto)
}

// maxTaskRunsLimit caps one GET /tasks/:id/runs page.
const maxTaskRunsLimit = 100

// reviewTaskReq settles a task awaiting verification (POST /tasks/:id/review).
type reviewTaskReq struct {
	Decision string `json:"decision"` // approve | reject
	Note     string `json:"note"`
	Actor    string `json:"actor"` // defaults to the human owner
}

// ReviewTaskHandler is the human surface of the review chain: approve
// completes the task, reject requeues it to the assignee. The backend also
// enforces the agent-side rule (only the assignee's superior may review).
func (h *Handler) ReviewTaskHandler(c fiber.Ctx) error {
	var req reviewTaskReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.Decision != "approve" && req.Decision != "reject" && req.Decision != "reopen" {
		return fiber.NewError(fiber.StatusBadRequest, "decision must be approve, reject or reopen")
	}
	actor := req.Actor
	if actor == "" {
		actor = "human"
	}
	ctx := c.Context()
	id := c.Params("id")
	if _, err := h.eng.TaskManager.GetTask(ctx, id); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	if req.Decision == "reopen" {
		// Reopen (undo a mistaken approval) is a human-owner action.
		if err := h.eng.TaskManager.ReopenTask(ctx, id, actor); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
		return h.taskByID(c, id)
	}
	if err := h.eng.TaskManager.ReviewTask(ctx, id, req.Decision, actor, req.Note); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return h.taskByID(c, id)
}

// archiveReq soft-archives a task (POST /tasks/:id/archive).
type archiveReq struct {
	Abandon bool `json:"abandon"` // cancel a non-settled task first (放弃并归档)
}

// ArchiveTask soft-archives a task off the board; non-settled tasks require
// abandon=true (cancelled first). Human owner only.
func (h *Handler) ArchiveTask(c fiber.Ctx) error {
	var req archiveReq
	if err := c.Bind().JSON(&req); err != nil {
		// An empty body is fine (JSON null / no content).
		req = archiveReq{}
	}
	ctx := c.Context()
	id := c.Params("id")
	if _, err := h.eng.TaskManager.GetTask(ctx, id); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	if err := h.eng.TaskManager.ArchiveTask(ctx, id, "human", req.Abandon); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return h.taskByID(c, id)
}

// taskByID is the shared "return the fresh task DTO" tail.
func (h *Handler) taskByID(c fiber.Ctx, id string) error {
	ctx := c.Context()
	t, err := h.eng.TaskManager.GetTask(ctx, id)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(toTaskDTO(t, h.roomName(ctx, t.RoomID)))
}

// UnarchiveTask restores an archived task to the board. Human owner only.
func (h *Handler) UnarchiveTask(c fiber.Ctx) error {
	ctx := c.Context()
	id := c.Params("id")
	if _, err := h.eng.TaskManager.GetTask(ctx, id); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	if err := h.eng.TaskManager.UnarchiveTask(ctx, id, "human"); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return h.taskByID(c, id)
}

// ResumeTask continues a blocked task from its unfinished steps (step
// progress and done-step results are replayed into the next attempt).
// Human owner only.
func (h *Handler) ResumeTask(c fiber.Ctx) error {
	ctx := c.Context()
	id := c.Params("id")
	if _, err := h.eng.TaskManager.GetTask(ctx, id); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	if _, err := h.eng.TaskManager.ResumeTask(ctx, id, "human"); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return h.taskByID(c, id)
}

// RestartTask requeues a blocked task from scratch (step progress reset).
// Human owner only.
func (h *Handler) RestartTask(c fiber.Ctx) error {
	ctx := c.Context()
	id := c.Params("id")
	if _, err := h.eng.TaskManager.GetTask(ctx, id); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	if _, err := h.eng.TaskManager.RestartTask(ctx, id, "human"); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return h.taskByID(c, id)
}

// ListTaskActivity returns the assignee's recent tool activity for a task,
// taken from the audit log since the latest work attempt started — the
// "what are they doing right now" feed for the board and the room.
func (h *Handler) ListTaskActivity(c fiber.Ctx) error {
	ctx := c.Context()
	id := c.Params("id")
	task, err := h.eng.TaskManager.GetTask(ctx, id)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	if task.AssignedTo == "" {
		return c.JSON(fiber.Map{"activity": []any{}})
	}
	runs, err := h.eng.TaskManager.ListRuns(ctx, id, 1)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	if len(runs) == 0 {
		return c.JSON(fiber.Map{"activity": []any{}})
	}
	agentID := task.AssignedTo
	// audit_logs.created_at is SQLite CURRENT_TIMESTAMP (UTC, second
	// granularity) — comparing in SQL across drivers/timezones mis-slices
	// the window, so filter in Go with a margin (memory: eval harness hit
	// the same trap).
	entries, err := h.eng.AuditLogger.ListLogs(ctx, &agentID, nil, nil, 100)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	windowStart := runs[0].StartedAt.Add(-2 * time.Second)
	out := make([]fiber.Map, 0, len(entries))
	for _, e := range entries {
		if !strings.HasPrefix(e.Action, "mcp:") || e.CreatedAt.Before(windowStart) || len(out) >= 20 {
			continue
		}
		out = append(out, fiber.Map{
			"tool":       strings.TrimPrefix(e.Action, "mcp:"),
			"detail":     e.Detail,
			"created_at": fmtTime(e.CreatedAt),
		})
	}
	return c.JSON(fiber.Map{"activity": out})
}

// ListTaskRuns returns a task's background work attempts, newest first.
// Query: limit — positive page size (default 20, capped at 100).
func (h *Handler) ListTaskRuns(c fiber.Ctx) error {
	ctx := c.Context()
	limit := 20
	if v := c.Query("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return fiber.NewError(fiber.StatusBadRequest, "limit must be a positive integer")
		}
		limit = min(n, maxTaskRunsLimit)
	}
	taskID := c.Params("id")
	if _, err := h.eng.TaskManager.GetTask(ctx, taskID); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	runs, err := h.eng.TaskManager.ListRuns(ctx, taskID, limit)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]*taskRunDTO, 0, len(runs))
	for _, r := range runs {
		out = append(out, toTaskRunDTO(r))
	}
	return c.JSON(fiber.Map{"runs": out})
}

type updateTaskStatusReq struct {
	Status string `json:"status"`
	Actor  string `json:"actor"`
}

// UpdateTaskStatus transitions a task's status on behalf of a human
// supervisor — the backend surface behind the kanban board. The TaskManager
// FSM rejects illegal jumps (400) and concurrent moves surface as 409 so the
// client can re-read the card.
func (h *Handler) UpdateTaskStatus(c fiber.Ctx) error {
	var req updateTaskStatusReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	status := repository.TaskStatus(req.Status)
	if !isKnownTaskStatus(status) {
		return fiber.NewError(fiber.StatusBadRequest, "unknown status: "+req.Status)
	}
	// Starting work is system-managed: a manually claimed in_progress task
	// has no work cycle, no ledger and no recovery. Assign the task instead.
	if status == repository.TaskStatusInProgress {
		return fiber.NewError(fiber.StatusBadRequest,
			"in_progress is set by the system when the work cycle starts; assign the task (POST /tasks/:id/assign) to have it executed")
	}
	actor := req.Actor
	if actor == "" {
		actor = "human"
	}

	ctx := c.Context()
	id := c.Params("id")
	if _, err := h.eng.TaskManager.GetTask(ctx, id); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	if err := h.eng.TaskManager.UpdateTaskStatusBy(ctx, id, status, actor); err != nil {
		if errors.Is(err, engine.ErrTaskStatusConflict) {
			return fiber.NewError(fiber.StatusConflict, err.Error())
		}
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return h.taskDTOByID(c, id)
}

type assignTaskReq struct {
	AgentID string `json:"agent_id"`
}

// AssignTask assigns a task to an agent (human delegation from the board).
func (h *Handler) AssignTask(c fiber.Ctx) error {
	var req assignTaskReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.AgentID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "agent_id is required")
	}

	ctx := c.Context()
	id := c.Params("id")
	if _, err := h.eng.TaskManager.GetTask(ctx, id); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	if err := h.eng.TaskManager.AssignTask(ctx, id, req.AgentID); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return h.taskDTOByID(c, id)
}

// DeleteTask cancels a task (and its open subtasks) — "remove card".
func (h *Handler) DeleteTask(c fiber.Ctx) error {
	ctx := c.Context()
	id := c.Params("id")
	if _, err := h.eng.TaskManager.GetTask(ctx, id); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "task not found")
	}
	if err := h.eng.TaskManager.CancelTaskBy(ctx, id, "human"); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return h.taskDTOByID(c, id)
}

// taskDTOByID re-reads a task and renders its DTO.
func (h *Handler) taskDTOByID(c fiber.Ctx, id string) error {
	t, err := h.eng.TaskManager.GetTask(c.Context(), id)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(toTaskDTO(t, h.roomName(c.Context(), t.RoomID)))
}

func isKnownTaskStatus(s repository.TaskStatus) bool {
	switch s {
	case repository.TaskStatusCreated, repository.TaskStatusAssigned,
		repository.TaskStatusInProgress, repository.TaskStatusInReview,
		repository.TaskStatusCompleted, repository.TaskStatusBlocked,
		repository.TaskStatusCancelled:
		return true
	}
	return false
}

// roomName returns the name of the given room, or "" when it cannot be
// resolved. It never errors so callers can use it inline while building DTOs.
func (h *Handler) roomName(ctx context.Context, roomID string) string {
	if roomID == "" || h.eng.ChatRoomManager == nil {
		return ""
	}
	room, err := h.eng.ChatRoomManager.GetRoom(ctx, roomID)
	if err != nil {
		return ""
	}
	return room.Name
}

// roomNameMap returns a roomID → name lookup table covering all active rooms.
// Used to enrich a list of task DTOs without an N+1 query. Unresolvable rooms
// are simply absent from the map; callers should treat missing keys as "".
func (h *Handler) roomNameMap(ctx context.Context) map[string]string {
	out := make(map[string]string)
	if h.eng.ChatRoomManager == nil {
		return out
	}
	rooms, err := h.eng.ChatRoomManager.ListActiveRooms(ctx)
	if err != nil {
		return out
	}
	for _, r := range rooms {
		out[r.ID] = r.Name
	}
	return out
}

// ---------------------------------------------------------------------------
// Artifacts
// ---------------------------------------------------------------------------

// ListArtifacts returns artifacts for a given task.
func (h *Handler) ListArtifacts(c fiber.Ctx) error {
	ctx := c.Context()
	arts, err := h.eng.TaskManager.ListArtifacts(ctx, c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]artifactDTO, 0, len(arts))
	for _, a := range arts {
		out = append(out, artifactDTO{
			ID: a.ID, TaskID: a.TaskID, Type: a.Type, Name: a.Name,
			Content: a.Content, Version: a.Version, AgentID: a.AgentID,
			CreatedAt: fmtTime(a.CreatedAt),
		})
	}
	return c.JSON(fiber.Map{"artifacts": out})
}

// ---------------------------------------------------------------------------
// Memory
// ---------------------------------------------------------------------------

// ListAgentMemories returns memories belonging to the specified agent.
func (h *Handler) ListAgentMemories(c fiber.Ctx) error {
	ctx := c.Context()
	agentID := c.Params("id")
	limit := 50
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	mems, err := h.eng.MemoryManager.ListByOwner(ctx, agentID, "agent", limit)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]memoryDTO, 0, len(mems))
	for _, m := range mems {
		out = append(out, memoryDTO{
			ID: m.ID, AgentID: m.OwnerID, Type: m.Category,
			Content: m.Content, CreatedAt: fmtTime(m.CreatedAt),
		})
	}
	return c.JSON(fiber.Map{"memories": out})
}

// ListCorpMemories returns corp-level shared memories.
func (h *Handler) ListCorpMemories(c fiber.Ctx) error {
	ctx := c.Context()
	limit := 50
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	mems, err := h.eng.MemoryManager.ListByOwner(ctx, h.eng.CorpID(), "corp", limit)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]memoryDTO, 0, len(mems))
	for _, m := range mems {
		out = append(out, memoryDTO{
			ID: m.ID, Type: m.Category, Content: m.Content,
			CreatedAt: fmtTime(m.CreatedAt),
		})
	}
	return c.JSON(fiber.Map{"memories": out})
}

// ---------------------------------------------------------------------------
// Audit Logs
// ---------------------------------------------------------------------------

// ListLogs returns audit log entries with optional filters.
func (h *Handler) ListLogs(c fiber.Ctx) error {
	ctx := c.Context()
	limit := 50
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}

	var agentPtr *string
	if a := c.Query("agent_id"); a != "" {
		agentPtr = &a
	}
	var actionPtr *string
	if a := c.Query("action"); a != "" {
		actionPtr = &a
	}
	var sincePtr *time.Time
	if s := c.Query("since"); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			sincePtr = &t
		}
	}

	logs, err := h.eng.AuditLogger.ListLogs(ctx, agentPtr, sincePtr, actionPtr, limit)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]auditLogDTO, 0, len(logs))
	for _, l := range logs {
		out = append(out, auditLogDTO{
			ID: l.ID, AgentID: l.AgentID, Action: l.Action,
			Detail: json.RawMessage(l.Detail), CreatedAt: fmtTime(l.CreatedAt),
		})
	}
	return c.JSON(fiber.Map{"logs": out})
}

// ---------------------------------------------------------------------------
// Corp & Department creation
// ---------------------------------------------------------------------------

type createCorpReq struct {
	Name         string               `json:"name"`
	Mission      string               `json:"mission"`
	TemplateID   string               `json:"template_id,omitempty"`
	MemoryEngine *memory.EngineConfig `json:"memory_engine,omitempty"`
}

// CreateCorp creates a new corp.
func (h *Handler) CreateCorp(c fiber.Ctx) error {
	var req createCorpReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.Name == "" {
		return fiber.NewError(fiber.StatusBadRequest, "name is required")
	}
	// Reject an unknown template up front. Left unchecked, the corp would be
	// stored and SyncRoleTemplates would fail to resolve it on the next boot.
	if req.TemplateID != "" {
		// A broken template registry is our fault, not the caller's, so it is
		// a 500 — only an id that genuinely does not exist is a 400.
		if _, err := templates.All(); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		if _, err := templates.Get(req.TemplateID); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
	}
	ctx := c.Context()
	corp, err := h.eng.CorpManager.CreateCorpWithTemplate(ctx, req.TemplateID, req.Name, req.Mission, req.MemoryEngine)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.Status(fiber.StatusCreated).JSON(corpDTO{
		ID: corp.ID, Name: corp.Name, Mission: corp.Mission,
		CreatedAt: fmtTime(corp.CreatedAt),
	})
}

type corpTemplateDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Mission     string `json:"mission"`
	Summary     string `json:"summary"`
	Departments int    `json:"departments"`
	Roles       int    `json:"roles"`
	Team        int    `json:"team"`
	Default     bool   `json:"default"`
}

// ListCorpTemplates returns the company templates shipped with this binary,
// for the corp-creation picker.
func (h *Handler) ListCorpTemplates(c fiber.Ctx) error {
	all, err := templates.All()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]corpTemplateDTO, 0, len(all))
	for _, t := range all {
		out = append(out, corpTemplateDTO{
			ID:          t.ID,
			Name:        t.Name,
			Mission:     t.Mission,
			Summary:     t.Summary,
			Departments: len(t.Departments),
			Roles:       len(t.Roles),
			Team:        len(t.Team),
			Default:     t.ID == templates.DefaultID,
		})
	}
	return c.JSON(fiber.Map{"templates": out})
}

type switchCorpReq struct {
	CorpID string `json:"corp_id"`
}

// SwitchCorp activates a different corp: the engine restarts against it and
// boots that corp's agents in place of the previous corp's.
func (h *Handler) SwitchCorp(c fiber.Ctx) error {
	var req switchCorpReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.CorpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp_id is required")
	}
	ctx := c.Context()

	// Resolve the corp before touching the running engine, so an unknown id is
	// a 404 rather than a half-finished switch.
	corp, err := h.eng.CorpManager.GetCorp(ctx, req.CorpID)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "corp not found")
	}
	if err := h.eng.SwitchCorp(ctx, req.CorpID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(corpDTO{
		ID: corp.ID, Name: corp.Name, Mission: corp.Mission,
		Status: string(h.eng.Status()), CreatedAt: fmtTime(corp.CreatedAt),
	})
}

type createDeptReq struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// CreateDepartment creates a new department in the current corp.
func (h *Handler) CreateDepartment(c fiber.Ctx) error {
	var req createDeptReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.Name == "" {
		return fiber.NewError(fiber.StatusBadRequest, "name is required")
	}
	ctx := c.Context()
	dept := &repository.Department{
		CorpID:      h.eng.CorpID(),
		Name:        req.Name,
		Description: req.Description,
	}
	if err := h.eng.OrgManager.CreateDept(ctx, dept); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.Status(fiber.StatusCreated).JSON(deptDTO{
		ID: dept.ID, Name: dept.Name, Description: dept.Description,
		CreatedAt: fmtTime(dept.CreatedAt),
	})
}

// ---------------------------------------------------------------------------
// Control
// ---------------------------------------------------------------------------

// PauseCorp stops the engine.
func (h *Handler) PauseCorp(c fiber.Ctx) error {
	if err := h.eng.Stop(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"status": "stopped"})
}

// CancelRoom cancels all ongoing agent work in a room (thinking, streaming, etc.)
// and restarts the scheduler so the room remains interactive.
func (h *Handler) CancelRoom(c fiber.Ctx) error {
	// CancelRoom restarts the room's scheduler, so it needs a live engine
	// just as much as SendMessage does.
	if err := h.requireRunning(); err != nil {
		return err
	}
	roomID := c.Params("id")
	ctx := c.Context()
	h.eng.CancelRoom(ctx, roomID)
	return c.JSON(fiber.Map{"ok": true})
}

// roomContextReq is the body of POST /rooms/:id/context.
type roomContextReq struct {
	Action string `json:"action"` // clear | compact
}

// ApplyRoomContext runs the /clear or /compact command for every agent in a
// room. Persisted chat messages are never deleted — only the context
// boundary read by context assembly changes.
func (h *Handler) ApplyRoomContext(c fiber.Ctx) error {
	var req roomContextReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.Action != "clear" && req.Action != "compact" {
		return fiber.NewError(fiber.StatusBadRequest, "action must be clear or compact")
	}
	if err := h.requireRunning(); err != nil {
		return err
	}
	res, err := h.eng.ApplyRoomContext(c.Context(), c.Params("id"), req.Action)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	return c.JSON(fiber.Map{
		"ok":                  true,
		"action":              res.Action,
		"boundary_message_id": res.BoundaryMessageID,
		"messages_compacted":  res.MessagesCompacted,
		"summary_present":     res.SummaryPresent,
	})
}

// CancelAgent stops one agent's thinking / streaming generation. The room
// scheduler is left running; the chat-box cancel button still uses CancelRoom
// to stop every agent at once.
func (h *Handler) CancelAgent(c fiber.Ctx) error {
	if err := h.requireRunning(); err != nil {
		return err
	}
	roomID := c.Params("id")
	agentID := c.Params("agent_id")
	cancelled := h.eng.CancelAgent(c.Context(), roomID, agentID)
	return c.JSON(fiber.Map{"ok": true, "agent_id": agentID, "cancelled": cancelled})
}

// retryAgentReq is the optional request body for RetryAgent (DSN_30 §5.6.4).
// An empty body defaults trigger_message_id to "" so the engine picks the
// room's last non-self message.
type retryAgentReq struct {
	TriggerMessageID string `json:"trigger_message_id"`
}

// RetryAgent re-triggers a single agent's reply for a trigger message
// (DSN_30 §5.6). Manual-retry entry point for failed bubbles.
func (h *Handler) RetryAgent(c fiber.Ctx) error {
	roomID := c.Params("id")
	agentID := c.Params("agent_id")
	var req retryAgentReq
	// Body is optional — tolerate empty/invalid body by ignoring the error.
	_ = c.Bind().JSON(&req)
	ctx := c.Context()
	if err := h.requireRunning(); err != nil {
		return err
	}
	newMsgID, usedTrigger, err := h.eng.RetryAgent(ctx, roomID, agentID, req.TriggerMessageID)
	if err != nil {
		switch {
		case errors.Is(err, engine.ErrAgentBusy):
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": err.Error()})
		case errors.Is(err, engine.ErrNoTriggerMessage):
			return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": err.Error()})
		default:
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
		}
	}
	return c.JSON(fiber.Map{
		"ok":                 true,
		"message_id":         newMsgID,
		"trigger_message_id": usedTrigger,
	})
}

// ResumeCorp restarts the engine.
//
// It restarts the corp the engine was actually running, not the first row of
// the corps table. After a switch the two differ, and resuming the first row
// would silently move the user back to the other company.
func (h *Handler) ResumeCorp(c fiber.Ctx) error {
	ctx := c.Context()
	var err error
	if id := h.eng.CorpID(); id != "" {
		err = h.eng.StartWithCorpID(ctx, id)
	} else {
		err = h.eng.Start(ctx)
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"status": "running"})
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// requireRunning rejects write operations that need a live engine.
//
// The engine is stopped both while the corp is paused and while a corp switch
// is in flight. Neither should accept a message: the chatroom manager is about
// to be replaced and the scheduler registry has already been cleared, so the
// message would be persisted and then sit there with nothing to consume it.
// Callers get a 503 so the UI can say the corp is busy instead of silently
// swallowing the message.
func (h *Handler) requireRunning() error {
	if h.eng.Status() != engine.EngineStatusRunning {
		return fiber.NewError(fiber.StatusServiceUnavailable, "engine is not running")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Archive (soft-delete) a room
// ---------------------------------------------------------------------------

// ArchiveRoom soft-deletes a room (sets status to archived).
func (h *Handler) ArchiveRoom(c fiber.Ctx) error {
	ctx := c.Context()
	if h.eng.ChatRoomManager == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "chatroom manager not ready")
	}
	if err := h.eng.ChatRoomManager.ArchiveRoom(ctx, c.Params("id")); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"ok": true})
}

// ---------------------------------------------------------------------------
// Mark-read / unread counts
// ---------------------------------------------------------------------------

// MarkRoomRead marks all messages in a room as read for the current user.
func (h *Handler) MarkRoomRead(c fiber.Ctx) error {
	ctx := c.Context()
	if h.eng.ChatRoomManager == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "chatroom manager not ready")
	}
	if err := h.eng.ChatRoomManager.MarkRead(ctx, c.Params("id"), "user"); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"ok": true})
}

// ListRoomsWithUnread returns active rooms plus unread counts.
func (h *Handler) ListRoomsWithUnread(c fiber.Ctx) error {
	ctx := c.Context()
	if h.eng.ChatRoomManager == nil {
		return c.JSON(fiber.Map{"rooms": []any{}})
	}
	rooms, err := h.eng.ChatRoomManager.ListActiveRooms(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	roomIDs := make([]string, 0, len(rooms))
	for _, r := range rooms {
		roomIDs = append(roomIDs, r.ID)
	}
	unread, err := h.eng.ChatRoomManager.UnreadCounts(ctx, roomIDs, "user")
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	dtos, err := h.roomDTOsWithLastMessage(ctx, rooms)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	type roomWithUnread struct {
		roomDTO
		UnreadCount int `json:"unread_count"`
	}

	out := make([]roomWithUnread, 0, len(dtos))
	for _, dto := range dtos {
		out = append(out, roomWithUnread{
			roomDTO:     dto,
			UnreadCount: unread[dto.ID],
		})
	}
	return c.JSON(fiber.Map{"rooms": out})
}

// ---------------------------------------------------------------------------
// Message search
// ---------------------------------------------------------------------------

// SearchMessages searches messages within a room by keyword.
func (h *Handler) SearchMessages(c fiber.Ctx) error {
	ctx := c.Context()
	roomID := c.Params("id")
	q := c.Query("q")
	if q == "" {
		return fiber.NewError(fiber.StatusBadRequest, "query parameter 'q' is required")
	}
	limit := 50
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	if h.eng.ChatRoomManager == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "chatroom manager not ready")
	}
	msgs, err := h.eng.ChatRoomManager.SearchMessages(ctx, roomID, q, limit)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	dtos := make([]messageDTO, 0, len(msgs))
	for _, m := range msgs {
		dtos = append(dtos, toMessageDTO(m))
	}
	return c.JSON(fiber.Map{"messages": dtos})
}

// SearchAllMessages searches messages across all rooms by keyword.
func (h *Handler) SearchAllMessages(c fiber.Ctx) error {
	ctx := c.Context()
	q := c.Query("q")
	if q == "" {
		return fiber.NewError(fiber.StatusBadRequest, "query parameter 'q' is required")
	}
	limit := 50
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	if h.eng.ChatRoomManager == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "chatroom manager not ready")
	}
	msgs, err := h.eng.ChatRoomManager.SearchAllMessages(ctx, q, limit)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	dtos := make([]messageDTO, 0, len(msgs))
	for _, m := range msgs {
		dtos = append(dtos, toMessageDTO(m))
	}
	return c.JSON(fiber.Map{"messages": dtos})
}

// ---------------------------------------------------------------------------
// Agent settings (prompt & skills)
// ---------------------------------------------------------------------------

type agentSettingsDTO struct {
	Personality personalityDTO `json:"personality"`
	// Capabilities is the authoritative grant set. AllowedTools is the derived
	// tool surface and is read-only: it is recomputed from capabilities on
	// every save and boot.
	Capabilities    []string `json:"capabilities"`
	AllowedTools    []string `json:"allowed_tools"`
	MaxTurns        int      `json:"max_turns"`
	Provider        string   `json:"provider"`
	Model           string   `json:"model"`
	Partner         string   `json:"partner,omitempty"`
	ProviderProfile string   `json:"provider_profile,omitempty"`
	ExternalSkills  []string `json:"external_skills"`
	ToolMode        string   `json:"tool_mode"`
	// DisabledBuiltinTools round-trips the per-agent builtin-tool denylist.
	// The handler previously dropped it on every save, so the form always
	// reloaded as empty.
	DisabledBuiltinTools []string `json:"disabled_builtin_tools"`
	PermissionMode       string   `json:"permission_mode"`
	// MCP assembly (DSN_40): allow_all_mcp omitted = true (default).
	MCPServices []string `json:"mcp_services,omitempty"`
	AllowAllMCP *bool    `json:"allow_all_mcp,omitempty"`
	// Model sampling overrides (DSN_47 §3.2): explicit values win over the
	// temperament-derived default; EffectiveTemperature reports which value
	// the engine would resolve at boot.
	ModelParams          *modelParamsJSON `json:"model_params,omitempty"`
	EffectiveTemperature float64          `json:"effective_temperature"`
}

// effectiveTemperature resolves the agent's effective temperature: an
// explicit model_params.temperature wins; otherwise the temperament-derived
// default. Reuses agent.Temperament(...).Temperature() so the mapping cannot
// drift from the engine's boot-time resolution (DSN_47 §3.2 MINOR-10).
func effectiveTemperature(cfg agentConfigJSON) float64 {
	if cfg.ModelParams != nil && cfg.ModelParams.Temperature != nil {
		return *cfg.ModelParams.Temperature
	}
	return agent.Temperament(cfg.Personality.Temperament).Temperature()
}

type personalityDTO struct {
	Persona     string `json:"persona"`
	Temperament string `json:"temperament"`
}

// GetAgentSettings returns the agent's prompt-related settings (parsed from config JSON).
func (h *Handler) GetAgentSettings(c fiber.Ctx) error {
	ctx := c.Context()
	a, err := h.eng.OrgManager.GetAgent(ctx, c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}

	var cfg agentConfigJSON
	if a.Config != "" {
		_ = json.Unmarshal([]byte(a.Config), &cfg)
	}

	return c.JSON(agentSettingsDTO{
		Personality: personalityDTO{
			Persona:     cfg.Personality.Persona,
			Temperament: cfg.Personality.Temperament,
		},
		Capabilities:         cfg.Capabilities,
		AllowedTools:         cfg.AllowedTools,
		MaxTurns:             cfg.MaxTurns,
		Provider:             a.Provider,
		Model:                a.Model,
		Partner:              cfg.Partner,
		ProviderProfile:      cfg.ProviderProfile,
		ExternalSkills:       cfg.ExternalSkills,
		ToolMode:             cfg.ToolMode,
		DisabledBuiltinTools: cfg.DisabledBuiltinTools,
		PermissionMode:       cfg.PermissionMode,
		MCPServices:          cfg.MCPServices,
		AllowAllMCP:          cfg.AllowAllMCP,
		ModelParams:          cfg.ModelParams,
		EffectiveTemperature: effectiveTemperature(cfg),
	})
}

// agentConfigJSON mirrors the JSON shape stored in agents.config.
type agentConfigJSON struct {
	Personality struct {
		Persona     string `json:"persona"`
		Temperament string `json:"temperament"`
	} `json:"personality"`
	// Capabilities must round-trip: UpdateAgentSettings rebuilds the config
	// from this struct, so an absent field is silently erased on save.
	Capabilities         []string `json:"capabilities"`
	AllowedTools         []string `json:"allowed_tools"`
	MaxTurns             int      `json:"max_turns"`
	ExternalSkills       []string `json:"external_skills"`
	ToolMode             string   `json:"tool_mode"`
	DisabledBuiltinTools []string `json:"disabled_builtin_tools,omitempty"`
	PermissionMode       string   `json:"permission_mode"`
	MCPServices          []string `json:"mcp_services,omitempty"`
	AllowAllMCP          *bool    `json:"allow_all_mcp,omitempty"`
	Partner              string   `json:"partner,omitempty"`
	ProviderProfile      string   `json:"provider_profile,omitempty"`
	// Round-trip preservation (DSN_47 §3.2 MAJOR-2): these keys already live
	// in agents.config but were previously absent here, so UpdateAgentSettings
	// silently dropped them on save.
	WorkspaceScope string   `json:"workspace_scope,omitempty"`
	Aliases        []string `json:"aliases,omitempty"`
	// Model sampling overrides (DSN_47 §3.2).
	ModelParams *modelParamsJSON `json:"model_params,omitempty"`
}

// modelParamsJSON mirrors the per-agent model sampling overrides stored in
// agents.config (DSN_47 §3.2). Pointer fields distinguish "explicitly set"
// from "absent"; on update a non-nil object with no values (e.g. `{}`) clears
// all overrides.
type modelParamsJSON struct {
	Temperature *float64 `json:"temperature,omitempty"`
}

type updateAgentSettingsReq struct {
	Personality *personalityDTO `json:"personality,omitempty"`
	// Capabilities replaces the agent's grant set. When set, the tool surface
	// is recomputed from it and any allowed_tools in the same request is
	// ignored — capabilities are the source of truth.
	Capabilities *[]string `json:"capabilities,omitempty"`
	AllowedTools *[]string `json:"allowed_tools,omitempty"`
	MaxTurns     *int      `json:"max_turns,omitempty"`
	Provider     string    `json:"provider,omitempty"`
	// Model (DSN_47 T17): nil = leave unchanged; "" clears the stored model
	// so the agent falls back to the provider default; non-empty updates it.
	Model   *string `json:"model,omitempty"`
	Partner *string `json:"partner,omitempty"`
	// ProviderProfile (DSN_47 §9.2): nil = leave unchanged; "" clears it so
	// boot falls back to legacy type+partner credential resolution; a
	// non-empty value must reference an existing *enabled* provider config
	// and is resolved by exact name at boot.
	ProviderProfile      *string   `json:"provider_profile,omitempty"`
	ExternalSkills       *[]string `json:"external_skills,omitempty"`
	ToolMode             *string   `json:"tool_mode,omitempty"`
	DisabledBuiltinTools *[]string `json:"disabled_builtin_tools,omitempty"`
	PermissionMode       *string   `json:"permission_mode,omitempty"`
	MCPServices          *[]string `json:"mcp_services,omitempty"`
	AllowAllMCP          *bool     `json:"allow_all_mcp,omitempty"`
	// ModelParams (DSN_47 §3.2): nil = leave unchanged; a non-nil object
	// replaces the stored overrides (an empty `{}` clears them so boot falls
	// back to the temperament-derived default).
	ModelParams *modelParamsJSON `json:"model_params,omitempty"`
}

// UpdateAgentSettings updates an agent's prompt/skill configuration.
func (h *Handler) UpdateAgentSettings(c fiber.Ctx) error {
	var req updateAgentSettingsReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	ctx := c.Context()
	a, err := h.eng.OrgManager.GetAgent(ctx, c.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}

	// Parse existing config
	var cfg agentConfigJSON
	if a.Config != "" {
		_ = json.Unmarshal([]byte(a.Config), &cfg)
	}

	// Apply changes
	if req.Personality != nil {
		cfg.Personality.Persona = req.Personality.Persona
		cfg.Personality.Temperament = req.Personality.Temperament
	}
	if req.AllowedTools != nil {
		cfg.AllowedTools = *req.AllowedTools
	}
	if req.Capabilities != nil {
		caps := engine.NormalizeCapabilities(*req.Capabilities)
		cfg.Capabilities = engine.CapabilityStrings(caps)
		cfg.AllowedTools = engine.ToolsForCapabilities(caps)
	}
	if req.MaxTurns != nil {
		cfg.MaxTurns = *req.MaxTurns
	}
	if req.ExternalSkills != nil {
		// DSN_47 §5.3.4 (AC-6): the field is deprecated; binding now goes
		// exclusively through the assembly center. Stored values are still
		// echoed back by GET/PUT responses for legacy display.
		return fiber.NewError(fiber.StatusBadRequest,
			"external_skills is deprecated; use POST /agents/:id/skills/:skill (assembly center)")
	}
	if req.MCPServices != nil {
		cfg.MCPServices = *req.MCPServices
	}
	if req.AllowAllMCP != nil {
		cfg.AllowAllMCP = req.AllowAllMCP
	}
	if req.ToolMode != nil {
		mode := *req.ToolMode
		if mode != "restricted" && mode != "open" {
			return fiber.NewError(fiber.StatusBadRequest, "tool_mode must be 'restricted' or 'open'")
		}
		cfg.ToolMode = mode
	}
	if req.DisabledBuiltinTools != nil {
		cfg.DisabledBuiltinTools = *req.DisabledBuiltinTools
	}
	if req.PermissionMode != nil {
		mode := *req.PermissionMode
		// Accept the three DSN_26 tiers plus the legacy "default" alias (which
		// config.ResolvePermissionMode maps to "restricted"). Reject anything
		// else so typos cannot silently produce an unexpected runtime mode.
		switch mode {
		case config.PermissionModeRestricted, config.PermissionModeOpen,
			config.PermissionModeSupervised, config.PermissionModeDefault:
		default:
			return fiber.NewError(fiber.StatusBadRequest,
				"permission_mode must be one of: restricted, open, supervised")
		}
		cfg.PermissionMode = mode
	}
	if req.Partner != nil {
		// Partner is only meaningful for langchain agents; for other providers
		// the value is cleared. Validate against the known partner set so a
		// typo cannot silently produce a runtime construction error.
		partner := strings.TrimSpace(*req.Partner)
		if partner != "" {
			switch partner {
			case "anthropic", "openai", "ollama", "gemini":
			default:
				return fiber.NewError(fiber.StatusBadRequest, "partner must be one of: anthropic, openai, ollama, gemini")
			}
		}
		cfg.Partner = partner
	}
	if req.ProviderProfile != nil {
		// DSN_47 §9.2: profiles resolve by exact provider-config name and
		// must be enabled. No silent fallback — a typo is a 400 here and a
		// boot error for pre-existing rows (AC-11).
		profile := strings.TrimSpace(*req.ProviderProfile)
		if profile != "" {
			configs, err := h.eng.ProviderRegistry.ListConfigs(ctx)
			if err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "list provider configs: "+err.Error())
			}
			found := false
			for _, pc := range configs {
				if pc.Name == profile && pc.Enabled {
					found = true
					break
				}
			}
			if !found {
				return fiber.NewError(fiber.StatusBadRequest, "provider_profile not found or disabled: "+profile)
			}
		}
		cfg.ProviderProfile = profile
	}
	if req.ModelParams != nil {
		if req.ModelParams.Temperature != nil {
			t := *req.ModelParams.Temperature
			if t < 0 || t > 2 {
				return fiber.NewError(fiber.StatusBadRequest, "model_params.temperature must be within [0, 2]")
			}
			if cfg.ModelParams == nil {
				cfg.ModelParams = &modelParamsJSON{}
			}
			cfg.ModelParams.Temperature = req.ModelParams.Temperature
		} else {
			// Non-nil but no explicit value (e.g. `{}`) clears all overrides;
			// omitempty drops the key so boot falls back to the temperament.
			cfg.ModelParams = nil
		}
	}

	// Serialize back
	newConfig, err := json.Marshal(cfg)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to serialize config")
	}
	a.Config = string(newConfig)

	// Update provider/model if changed
	if req.Provider != "" {
		a.Provider = req.Provider
	}
	if req.Model != nil {
		a.Model = strings.TrimSpace(*req.Model)
	}

	if err := h.eng.OrgManager.UpdateAgent(ctx, a); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	// DSN_47 §5.3.4 (T30): ReauthorizeAgentSkills is no longer called here.
	// external_skills is frozen (read-only echo above), so a save must not
	// rebuild system grants — pre-existing grants are preserved untouched.
	// Re-authorization still happens on corp restart via syncSkillRegistry.

	// Reboot agent runtime so that all config changes (skills, personality,
	// tools, model, etc.) take effect for subsequent conversations.
	h.rebootAgentQuiet(a.ID)

	return c.JSON(agentSettingsDTO{
		Personality: personalityDTO{
			Persona:     cfg.Personality.Persona,
			Temperament: cfg.Personality.Temperament,
		},
		Capabilities:         cfg.Capabilities,
		AllowedTools:         cfg.AllowedTools,
		MaxTurns:             cfg.MaxTurns,
		Provider:             a.Provider,
		Model:                a.Model,
		Partner:              cfg.Partner,
		ProviderProfile:      cfg.ProviderProfile,
		ExternalSkills:       cfg.ExternalSkills,
		ToolMode:             cfg.ToolMode,
		DisabledBuiltinTools: cfg.DisabledBuiltinTools,
		PermissionMode:       cfg.PermissionMode,
		MCPServices:          cfg.MCPServices,
		AllowAllMCP:          cfg.AllowAllMCP,
		ModelParams:          cfg.ModelParams,
		EffectiveTemperature: effectiveTemperature(cfg),
	})
}

// ---------------------------------------------------------------------------
// External Skill Scanning
// ---------------------------------------------------------------------------

type externalSkillDTO struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
}

type scanSkillsReq struct {
	Path string `json:"path,omitempty"` // optional override for skill directory
}

// ScanExternalSkills triggers a scan of external skill directories (e.g. ~/.claude/skills).
func (h *Handler) ScanExternalSkills(c fiber.Ctx) error {
	var req scanSkillsReq
	_ = c.Bind().JSON(&req) // body is optional

	scanner := h.eng.ExternalSkillScanner
	if scanner == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "skill scanner not initialized")
	}

	// If a custom path is provided, update the claude source and persist it
	// (DSN_47 §9.4, T32) so it survives restarts — StartWithCorpID re-injects
	// it into the scanner on boot. corpID comes from the engine, not the
	// request.
	if req.Path != "" {
		scanner.SetSource(config.SourceClaude, req.Path)
		if err := h.eng.PersistSkillScanSource(c.Context(), req.Path); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "persist skill scan source: "+err.Error())
		}
	}

	skills, err := scanner.ScanAll()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	dtos := make([]externalSkillDTO, 0, len(skills))
	for _, sk := range skills {
		dtos = append(dtos, externalSkillDTO{
			Name:        sk.Name,
			Description: sk.Description,
			Source:      string(sk.Source),
		})
	}
	return c.JSON(fiber.Map{"skills": dtos})
}

// ListExternalSkills returns previously scanned external skills.
func (h *Handler) ListExternalSkills(c fiber.Ctx) error {
	scanner := h.eng.ExternalSkillScanner
	if scanner == nil {
		return c.JSON(fiber.Map{"skills": []externalSkillDTO{}})
	}

	skills, err := scanner.ScanAll()
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	dtos := make([]externalSkillDTO, 0, len(skills))
	for _, sk := range skills {
		dtos = append(dtos, externalSkillDTO{
			Name:        sk.Name,
			Description: sk.Description,
			Source:      string(sk.Source),
		})
	}
	return c.JSON(fiber.Map{"skills": dtos})
}

// ---------------------------------------------------------------------------
// Skill assembly (DSN_39 §6)
// ---------------------------------------------------------------------------

type skillLibraryItemDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Enabled     bool   `json:"enabled"`
}

type agentSkillDTO struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Pinned      bool   `json:"pinned"`
	Origin      string `json:"origin"`
}

func toAgentSkillDTOs(atts []repository.AgentSkillAttachment) []agentSkillDTO {
	out := make([]agentSkillDTO, 0, len(atts))
	for _, a := range atts {
		out = append(out, agentSkillDTO{
			Name:        a.Name,
			Description: a.Description,
			Source:      a.Source,
			Pinned:      a.Pinned,
			Origin:      a.GrantedBy,
		})
	}
	return out
}

// GetSkillLibrary returns the full corp skill library across all sources
// (bundled / claude / workspace).
func (h *Handler) GetSkillLibrary(c fiber.Ctx) error {
	if h.eng.SkillRegistry == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "skill registry not initialized")
	}
	list, err := h.eng.SkillRegistry.Library(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	out := make([]skillLibraryItemDTO, 0, len(list))
	for _, s := range list {
		out = append(out, skillLibraryItemDTO{
			ID:          s.ID,
			Name:        s.Name,
			Description: s.Description,
			Source:      s.Source,
			Enabled:     s.Enabled,
		})
	}
	return c.JSON(fiber.Map{"skills": out})
}

// DeleteSkillLibrary deletes a skill from the library (DSN_47: user request
// via the skills page). Unknown ids yield 404; bundled skills yield 400 —
// they ship with the binary and the next Sync would re-upsert them.
func (h *Handler) DeleteSkillLibrary(c fiber.Ctx) error {
	if h.eng.SkillRegistry == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "skill registry not initialized")
	}
	id := c.Params("id")
	switch err := h.eng.SkillRegistry.DeleteSkill(c.Context(), id); {
	case err == nil:
	case errors.Is(err, engine.ErrSkillNotFound):
		return fiber.NewError(fiber.StatusNotFound, "skill not found")
	case errors.Is(err, engine.ErrSkillBundled):
		return fiber.NewError(fiber.StatusBadRequest, "bundled skills are managed by the binary")
	default:
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"ok": true})
}

// GetAgentSkills returns the agent's attached skills with pinned/origin.
func (h *Handler) GetAgentSkills(c fiber.Ctx) error {
	ctx := c.Context()
	if h.eng.SkillRegistry == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "skill registry not initialized")
	}
	agentID := c.Params("id")
	if _, err := h.eng.OrgManager.GetAgent(ctx, agentID); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}
	atts, err := h.eng.SkillRegistry.ListAttachments(ctx, agentID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"skills": toAgentSkillDTOs(atts)})
}

// AttachAgentSkill attaches a library skill to the agent as a human grant and
// reboots the runtime so the next conversation sees it.
func (h *Handler) AttachAgentSkill(c fiber.Ctx) error {
	ctx := c.Context()
	if h.eng.SkillRegistry == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "skill registry not initialized")
	}
	agentID, skillName := c.Params("id"), c.Params("skill")
	if _, err := h.eng.OrgManager.GetAgent(ctx, agentID); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}
	if _, err := h.eng.SkillRegistry.LookupSkill(ctx, skillName); err != nil {
		return fiber.NewError(fiber.StatusNotFound, fmt.Sprintf("skill %q not found", skillName))
	}
	if err := h.eng.SkillRegistry.AttachSkill(ctx, agentID, skillName); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	h.rebootAgentQuiet(agentID)
	atts, err := h.eng.SkillRegistry.ListAttachments(ctx, agentID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"skills": toAgentSkillDTOs(atts)})
}

// DetachAgentSkill detaches a skill from the agent. Pinned role defaults are
// rejected with 409; a skill that was never attached yields 404.
func (h *Handler) DetachAgentSkill(c fiber.Ctx) error {
	ctx := c.Context()
	if h.eng.SkillRegistry == nil {
		return fiber.NewError(fiber.StatusInternalServerError, "skill registry not initialized")
	}
	agentID, skillName := c.Params("id"), c.Params("skill")
	if _, err := h.eng.OrgManager.GetAgent(ctx, agentID); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}
	if _, err := h.eng.SkillRegistry.LookupSkill(ctx, skillName); err != nil {
		return fiber.NewError(fiber.StatusNotFound, fmt.Sprintf("skill %q not found", skillName))
	}
	switch err := h.eng.SkillRegistry.DetachSkill(ctx, agentID, skillName); {
	case err == nil:
	case errors.Is(err, engine.ErrSkillPinned):
		return fiber.NewError(fiber.StatusConflict, "角色默认技能不可拆卸")
	case errors.Is(err, engine.ErrSkillNotAttached):
		return fiber.NewError(fiber.StatusNotFound, "该技能未装配到此 agent")
	default:
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	h.rebootAgentQuiet(agentID)
	atts, err := h.eng.SkillRegistry.ListAttachments(ctx, agentID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"skills": toAgentSkillDTOs(atts)})
}

// rebootAgentQuiet re-boots an agent runtime off the request context (Fiber
// may recycle it after the response, cancelling in-flight DB queries); a
// failure only logs — the persisted state change still stands.
func (h *Handler) rebootAgentQuiet(agentID string) {
	if err := h.eng.RebootAgent(context.Background(), agentID); err != nil {
		h.logger.Warn("reboot agent after skill change failed", "agent", agentID, "error", err)
	}
}

// ---------------------------------------------------------------------------
// AI Settings (corp-level)
// ---------------------------------------------------------------------------

// GetAISettings returns the current AI settings for the corp.
func (h *Handler) GetAISettings(c fiber.Ctx) error {
	s := h.eng.GetAISettings(c.Context())
	return c.JSON(s)
}

// UpdateAISettings updates the AI settings for the corp. Empty/absent
// agent_backend and langchain_partner keep their current values; unknown
// values are rejected with 400 before touching the DB.
func (h *Handler) UpdateAISettings(c fiber.Ctx) error {
	var req engine.AISettings
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.AgentBackend != "" && !provider.IsValidBackend(req.AgentBackend) {
		// Derived from ListBackends so the message cannot drift from the enum.
		ids := make([]string, 0, 2)
		for _, b := range provider.ListBackends() {
			ids = append(ids, string(b.ID))
		}
		return fiber.NewError(fiber.StatusBadRequest,
			fmt.Sprintf("agent_backend must be one of: %s", strings.Join(ids, ", ")))
	}
	if req.LangChainPartner != "" && !provider.IsValidPartner(req.LangChainPartner) {
		// Derived from ListBackends so the message cannot drift from the enum.
		var partners []string
		for _, b := range provider.ListBackends() {
			partners = append(partners, b.Partners...)
		}
		return fiber.NewError(fiber.StatusBadRequest,
			fmt.Sprintf("langchain_partner must be one of: %s", strings.Join(partners, ", ")))
	}
	if err := h.eng.UpdateAISettings(c.Context(), req); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	// Respond with the effective settings (empty fields above resolve to the
	// previously stored values, so echoing req back would misreport them).
	return c.JSON(h.eng.GetAISettings(c.Context()))
}
