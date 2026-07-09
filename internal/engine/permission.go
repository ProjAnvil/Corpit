package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ResourceType represents a type of resource that can be controlled.
type ResourceType string

const (
	ResourceTask       ResourceType = "task"
	ResourceRoom       ResourceType = "room"
	ResourceAgent      ResourceType = "agent"
	ResourceMemory     ResourceType = "memory"
	ResourceArtifact   ResourceType = "artifact"
	ResourcePermission ResourceType = "permission"
	ResourceFile       ResourceType = "file"
	// ResourceSkill controls skill grant (assign) and promote (update)
	// operations (DSN_33 §7.2). Scope refinement (VP: same dept, Manager:
	// direct subordinates only) is enforced by SkillRegistry, not by the
	// default matrix — the matrix only gates whether the level may perform
	// the action at all.
	ResourceSkill ResourceType = "skill"
)

// ActionType represents an action on a resource.
type ActionType string

const (
	ActionCreate  ActionType = "create"
	ActionRead    ActionType = "read"
	ActionUpdate  ActionType = "update"
	ActionDelete  ActionType = "delete"
	ActionAssign  ActionType = "assign"
	ActionExecute ActionType = "execute"
)

// PermissionResult represents the outcome of a permission check.
type PermissionResult struct {
	Allowed bool
	Reason  string
}

// defaultPermissions maps level to allowed resource-action pairs.
var defaultPermissions = map[agent.OrgLevel]map[ResourceType]map[ActionType]bool{
	agent.LevelCEO: {
		ResourceTask:       {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionDelete: true, ActionAssign: true, ActionExecute: true},
		ResourceRoom:       {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionDelete: true, ActionAssign: true, ActionExecute: true},
		ResourceAgent:      {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionDelete: true, ActionAssign: true, ActionExecute: true},
		ResourceMemory:     {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionDelete: true, ActionAssign: true, ActionExecute: true},
		ResourceArtifact:   {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionDelete: true, ActionAssign: true, ActionExecute: true},
		ResourcePermission: {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionDelete: true, ActionAssign: true, ActionExecute: true},
		ResourceFile:       {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionDelete: true, ActionAssign: true, ActionExecute: true},
		ResourceSkill:      {ActionAssign: true, ActionUpdate: true}, // CEO: assign to anyone, promote to any level (DSN_33 §7.2)
	},
	agent.LevelVP: {
		ResourceTask:     {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionAssign: true},
		ResourceRoom:     {ActionCreate: true, ActionRead: true, ActionUpdate: true},
		ResourceAgent:    {ActionRead: true},
		ResourceMemory:   {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionDelete: true},
		ResourceArtifact: {ActionCreate: true, ActionRead: true, ActionUpdate: true},
		ResourceFile:     {ActionCreate: true, ActionRead: true, ActionUpdate: true},
		ResourceSkill:    {ActionAssign: true, ActionUpdate: true}, // VP: assign within dept, promote to Manager/IC only (DSN_33 §7.2)
	},
	agent.LevelManager: {
		ResourceTask:     {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionAssign: true},
		ResourceRoom:     {ActionCreate: true, ActionRead: true},
		ResourceAgent:    {ActionRead: true},
		ResourceMemory:   {ActionCreate: true, ActionRead: true, ActionUpdate: true},
		ResourceArtifact: {ActionCreate: true, ActionRead: true},
		ResourceFile:     {ActionCreate: true, ActionRead: true, ActionUpdate: true},
		ResourceSkill:    {ActionAssign: true}, // Manager: assign to direct subordinates only, promote denied (DSN_33 §7.2)
	},
	agent.LevelIC: {
		ResourceTask:     {ActionCreate: true, ActionRead: true, ActionUpdate: true},
		ResourceRoom:     {ActionRead: true},
		ResourceAgent:    {ActionRead: true},
		ResourceMemory:   {ActionCreate: true, ActionRead: true},
		ResourceArtifact: {ActionCreate: true, ActionRead: true},
		ResourceFile:     {ActionCreate: true, ActionRead: true},
	},
}

// PermissionManager evaluates agent permissions based on role defaults, custom policies, and deny-first rules.
type PermissionManager struct {
	policyRepo *repository.PermissionPolicyRepo
	agentRepo  *repository.AgentRepo
	eventBus   *EventBus
	logger     *slog.Logger
}

// NewPermissionManager creates a new PermissionManager.
func NewPermissionManager(
	policyRepo *repository.PermissionPolicyRepo,
	agentRepo *repository.AgentRepo,
	eventBus *EventBus,
) *PermissionManager {
	return &PermissionManager{
		policyRepo: policyRepo,
		agentRepo:  agentRepo,
		eventBus:   eventBus,
		logger:     slog.With("component", "permission_manager"),
	}
}

// Check evaluates whether an agent has permission to perform the given action on the resource.
// Evaluation order:
//  1. Custom deny policies (explicit prohibitions always win, even on the open tier).
//  2. Custom allow policies (explicit grants).
//  3. Open-tier bypass: an agent configured with permission_mode="open" skips the
//     role-default matrix — every resource/action pair is allowed for every level.
//     This is what makes "open" actually reach the RBAC layer (not only the sandbox).
//  4. Role defaults (the level-based matrix below).
func (pm *PermissionManager) Check(ctx context.Context, agentID string, resource ResourceType, action ActionType) PermissionResult {
	ag, err := pm.agentRepo.GetByID(ctx, agentID)
	if err != nil {
		return PermissionResult{Allowed: false, Reason: "agent not found"}
	}

	level := agent.OrgLevel(ag.Level)

	// Load custom policies for this agent
	policies, err := pm.policyRepo.ListByAgentID(ctx, agentID)
	if err != nil {
		pm.logger.Error("failed to load policies", "agent", agentID, "error", err)
	}

	// Step 1: Check for explicit deny
	for _, p := range policies {
		if p.Resource == string(resource) && p.Action == string(action) && p.Effect == repository.PermEffectDeny {
			result := PermissionResult{Allowed: false, Reason: fmt.Sprintf("denied by policy %s", p.ID)}
			pm.emitDenied(agentID, resource, action, result.Reason)
			return result
		}
	}

	// Step 2: Check for explicit allow
	for _, p := range policies {
		if p.Resource == string(resource) && p.Action == string(action) && p.Effect == repository.PermEffectAllow {
			return PermissionResult{Allowed: true, Reason: "allowed by custom policy"}
		}
	}

	// Step 3: Open-tier bypass. When the agent's resolved permission_mode is
	// "open", the role-default matrix is skipped entirely — every level gets
	// every resource/action. This runs AFTER custom deny (Step 1), so an
	// explicit deny policy still wins even under open (targeted-prohibition
	// escape hatch). Absolute-blacklist/sandbox enforcement is a separate
	// layer (DSN_23/26) and is unaffected here.
	if resolveAgentPermissionMode(ag.Config) == config.PermissionModeOpen {
		reason := "allowed: open-tier bypasses role default"
		pm.emitAllowed(ag.ID, resource, action, reason)
		return PermissionResult{Allowed: true, Reason: reason}
	}

	// Step 4: Check role defaults
	if levelPerms, ok := defaultPermissions[level]; ok {
		if resourcePerms, ok := levelPerms[resource]; ok {
			if allowed, ok := resourcePerms[action]; ok && allowed {
				return PermissionResult{Allowed: true, Reason: "allowed by role default"}
			}
		}
	}

	result := PermissionResult{Allowed: false, Reason: fmt.Sprintf("no permission: %s/%s for level %s", resource, action, level)}
	pm.emitDenied(agentID, resource, action, result.Reason)
	return result
}

func (pm *PermissionManager) emitDenied(agentID string, resource ResourceType, action ActionType, reason string) {
	pm.eventBus.Publish(Event{
		Type:    EventPermissionDenied,
		AgentID: agentID,
		Data: map[string]string{
			"resource": string(resource),
			"action":   string(action),
			"reason":   reason,
		},
	})
}

// emitAllowed publishes a permission.allowed audit event. Used when the
// open-tier bypass fires so the decision is traceable.
func (pm *PermissionManager) emitAllowed(agentID string, resource ResourceType, action ActionType, reason string) {
	pm.eventBus.Publish(Event{
		Type:    EventPermissionAllowed,
		AgentID: agentID,
		Data: map[string]string{
			"resource": string(resource),
			"action":   string(action),
			"reason":   reason,
		},
	})
}

// resolveAgentPermissionMode parses the agent's Config JSON (a
// config.AgentConfig blob) and returns the resolved permission tier via
// config.ResolvePermissionMode. A missing/unparseable config resolves to
// "restricted" (the safe default), so an absent permission_mode never
// accidentally triggers the open bypass.
func resolveAgentPermissionMode(agentConfigJSON string) string {
	if agentConfigJSON == "" {
		return config.PermissionModeRestricted
	}
	var cfg config.AgentConfig
	if err := json.Unmarshal([]byte(agentConfigJSON), &cfg); err != nil {
		// Malformed config: never treat as open. Fall back to the safe tier.
		return config.PermissionModeRestricted
	}
	return config.ResolvePermissionMode(cfg.PermissionMode)
}

// WithPermission wraps a tool handler with permission checking.
func WithPermission(pm *PermissionManager, agentID string, resource ResourceType, action ActionType,
	handler func(ctx context.Context, args map[string]any) (map[string]any, error),
) func(ctx context.Context, args map[string]any) (map[string]any, error) {
	return func(ctx context.Context, args map[string]any) (map[string]any, error) {
		result := pm.Check(ctx, agentID, resource, action)
		if !result.Allowed {
			return nil, fmt.Errorf("permission denied: %s", result.Reason)
		}
		return handler(ctx, args)
	}
}

// GrantPolicy adds a custom allow/deny policy for an agent.
func (pm *PermissionManager) GrantPolicy(ctx context.Context, agentID, resource, action string, effect repository.PermissionEffect) error {
	policy := &repository.PermissionPolicy{
		AgentID:  agentID,
		Resource: resource,
		Action:   action,
		Effect:   effect,
	}
	return pm.policyRepo.Create(ctx, policy)
}

// RevokeAllPolicies removes all custom policies for an agent.
func (pm *PermissionManager) RevokeAllPolicies(ctx context.Context, agentID string) error {
	return pm.policyRepo.DeleteByAgentID(ctx, agentID)
}

// ListPolicies returns all custom policies for an agent.
func (pm *PermissionManager) ListPolicies(ctx context.Context, agentID string) ([]*repository.PermissionPolicy, error) {
	return pm.policyRepo.ListByAgentID(ctx, agentID)
}

// CheckDetail is like Check but returns a JSON-serializable detail map (for audit).
func (pm *PermissionManager) CheckDetail(ctx context.Context, agentID string, resource ResourceType, action ActionType) (bool, string) {
	result := pm.Check(ctx, agentID, resource, action)
	detail, _ := json.Marshal(map[string]any{
		"agent_id": agentID,
		"resource": resource,
		"action":   action,
		"allowed":  result.Allowed,
		"reason":   result.Reason,
	})
	return result.Allowed, string(detail)
}
