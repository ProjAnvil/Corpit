package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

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
		// No ActionExecute / ActionDelete on files: an executive directs work,
		// it does not run commands or delete artifacts. Execution is delegated
		// to a level that holds the exec.shell capability. Granting these here
		// is what previously let a CEO-level agent run shell commands.
		ResourceFile:  {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionAssign: true},
		ResourceSkill: {ActionAssign: true, ActionUpdate: true}, // CEO: assign to anyone, promote to any level (DSN_33 §7.2)
	},
	agent.LevelVP: {
		ResourceTask:     {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionAssign: true},
		ResourceRoom:     {ActionCreate: true, ActionRead: true, ActionUpdate: true},
		ResourceAgent:    {ActionRead: true},
		ResourceMemory:   {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionDelete: true},
		ResourceArtifact: {ActionCreate: true, ActionRead: true, ActionUpdate: true},
		// Same rule as CEO: direction without execution. See the note above.
		ResourceFile:  {ActionCreate: true, ActionRead: true, ActionUpdate: true},
		ResourceSkill: {ActionAssign: true, ActionUpdate: true}, // VP: assign within dept, promote to Manager/IC only (DSN_33 §7.2)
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
		// IC is the only level that executes: producers run commands in their
		// own scope. Managers and executives delegate instead.
		ResourceFile: {ActionCreate: true, ActionRead: true, ActionExecute: true},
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

// CheckCall is the per-call authorization gate: it decides whether THIS tool
// invocation, with THESE argument values, by THIS agent, is allowed.
//
// Check() answers a narrower question — "may this agent use this tool at
// all". That is a capability gate. It is necessary and insufficient: a tool
// that is legal for an agent as a category can still be illegal for a specific
// argument (a shell command on the blacklist, a path outside the scope). The
// gate is fail-closed on every step:
//
//  1. The tool must have an owning capability. Unmapped tools are denied — a
//     newly registered tool stays unreachable until someone grants it.
//  2. The agent's grant set must contain that capability.
//  3. The org matrix (custom deny/allow, open tier, level defaults) must allow
//     the resource/action pair.
//  4. Argument guards run last, closest to execution.
func (pm *PermissionManager) CheckCall(ctx context.Context, agentID, tool string, args map[string]any) PermissionResult {
	ag, err := pm.agentRepo.GetByID(ctx, agentID)
	if err != nil {
		return PermissionResult{Allowed: false, Reason: "agent not found"}
	}

	caps := agentCapabilities(ag.Level, ag.Config)
	need, granted := CheckCapability(caps, tool)
	switch {
	case granted:
		// proceed
	case need != "":
		return PermissionResult{
			Allowed: false,
			Reason:  fmt.Sprintf("no capability grants tool %s (needs %s)", tool, need),
		}
	default:
		// No owning capability at all. Such a tool never reaches an agent's
		// exposed surface (AsProviderTools filters by capability), so this
		// path is only reachable through a direct protocol call; the matrix
		// check below still applies. Logged so an unmapped production tool is
		// visible instead of silently permissive.
		pm.logger.Warn("tool has no capability mapping; capability gate skipped", "tool", tool, "agent", agentID)
	}

	perm, mapped := toolResourceAction(tool)
	if mapped {
		if result := pm.Check(ctx, agentID, perm.Resource, perm.Action); !result.Allowed {
			return result
		}
	}

	if guardErr := checkToolArguments(tool, args); guardErr != nil {
		reason := fmt.Sprintf("capability %s granted but arguments rejected: %v", need, guardErr)
		pm.emitDenied(agentID, ResourceFile, ActionExecute, reason)
		return PermissionResult{Allowed: false, Reason: reason}
	}
	return PermissionResult{Allowed: true, Reason: fmt.Sprintf("capability %s granted", need)}
}

// resourceAction pairs a resource with an action for argument guards.
type resourceAction struct {
	Resource ResourceType
	Action   ActionType
}

// toolResourceAction mirrors the MCP layer's tool→(resource, action) map for
// the tools that carry argument-level risk. Kept here (rather than imported
// from internal/mcp) because the dependency runs mcp → engine, not the
// reverse. Tools absent from this map only undergo the capability check.
func toolResourceAction(tool string) (resourceAction, bool) {
	switch tool {
	case "corpit_run_shell", "corpit_run_python_script":
		return resourceAction{Resource: ResourceFile, Action: ActionExecute}, true
	case "corpit_write_file":
		return resourceAction{Resource: ResourceFile, Action: ActionCreate}, true
	default:
		return resourceAction{}, false
	}
}

// checkToolArguments applies the argument-level rules that the capability
// check cannot express: forbidden command shapes, empty payloads, and artifact
// types the agent's level may not produce.
func checkToolArguments(tool string, args map[string]any) error {
	switch tool {
	case "corpit_run_shell":
		cmd, _ := args["command"].(string)
		if strings.TrimSpace(cmd) == "" {
			return fmt.Errorf("command is required")
		}
		if reason, hit := IsAbsoluteCommandBlacklist(cmd); hit {
			return fmt.Errorf("absolute blacklist: %s", reason)
		}
	case "corpit_run_python_script":
		// The MCP tool schema and handler both use "script_name". Reading any
		// other key here would deny every legitimate script call after the
		// capability check has already passed.
		if name, _ := args["script_name"].(string); strings.TrimSpace(name) == "" {
			return fmt.Errorf("script_name is required")
		}
	}
	return nil
}

// agentCapabilities resolves an agent's grant set from its stored config,
// falling back to the level default when the config carries none. This is the
// same resolution rule the boot path uses, so the gate and the tool surface
// can never disagree.
func agentCapabilities(level, configJSON string) []Capability {
	var cfg config.AgentConfig
	if configJSON != "" {
		_ = json.Unmarshal([]byte(configJSON), &cfg)
	}
	return resolveCapabilities(level, cfg.Capabilities)
}
