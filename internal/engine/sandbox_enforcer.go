package engine

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/provider"
)

// Compile-time assertion: SandboxEnforcer satisfies the provider-layer
// contract so the engine owns the implementation while the provider depends
// only on the minimal interface (dependency inversion, DSN_9).
var _ provider.ToolSandboxEnforcer = (*SandboxEnforcer)(nil)

// SandboxReadMode controls how Read tool calls are handled by the enforcer.
//
// Read defaults to enforce (ReadDeny) so that reads outside any trusted zone
// are blocked — this is the security value of the Read path (preventing
// exfiltration of credentials or other agents' data). Operators may switch to
// ReadAuditOnly to observe zone coverage in logs before tightening, without
// blocking the agent. Write/Edit/Bash are unaffected by this setting.
type SandboxReadMode int

const (
	// ReadDeny blocks Read calls that fall outside trusted zones (default).
	ReadDeny SandboxReadMode = iota
	// ReadAuditOnly allows out-of-zone Read calls but records them as audit.
	ReadAuditOnly
)

// SandboxEnforcer adapts SandboxManager to the provider's
// ToolSandboxEnforcer contract and translates decisions into hook-friendly
// results. One enforcer instance is bound to exactly one agent (the agentID
// is captured at bootAgent time via closure, per DSN_23 §7 — we do not rely
// on HookInput.AgentID which is unreliable in the public SDK layer).
//
// DSN_26 rewrites the decision loop from "deny is final" to a tier-aware
// state machine (§6.2): absolute blacklist → SandboxManager.Evaluate →
// classify the deny reason → either hard Deny, Audit, or Ask via the
// ToolApprovalManager. The "Ask" path may block on a human decision and
// persists the result via the L2 (SessionRule) + L3 (TrustedZone) double
// write (§9.2).
type SandboxEnforcer struct {
	sm         *SandboxManager
	agentID    string // captured per-agent at construction
	workingDir string
	audit      *AuditLogger
	readMode   SandboxReadMode
	logger     *slog.Logger

	// DSN_26 fields (set at construction):
	// approvalMgr drives the Ask loop (RequestApproval + matchBoundaryRule).
	// When nil the enforcer degrades to the pre-DSN_26 "deny is final"
	// behavior (no Ask path), which keeps restricted-tier-without-approval
	// callers working.
	approvalMgr    *ToolApprovalManager
	agentName      string // shown on the approval card
	permissionTier string // "restricted" / "open" / "supervised" (DSN_26 §3.1)
}

// NewSandboxEnforcer builds an enforcer bound to a single agent.
//
// workingDir is the agent's CWD (corp workspace); it is used to evaluate
// whether moderate commands run inside a trusted zone. audit may be nil (audit
// logging is skipped when nil). readMode governs only the Read path.
//
// DSN_26 additions: approvalMgr wires the Ask loop (nil disables Ask, falling
// back to hard Deny); agentName is shown on the approval card; permissionTier
// ("restricted" / "open" / "supervised") selects tier-specific branches
// (notably: open-tier out-of-bounds read downgrades to Audit per §3.2 Q2).
func NewSandboxEnforcer(
	sm *SandboxManager,
	agentID, workingDir string,
	audit *AuditLogger,
	readMode SandboxReadMode,
	approvalMgr *ToolApprovalManager,
	agentName, permissionTier string,
) *SandboxEnforcer {
	return &SandboxEnforcer{
		sm:             sm,
		agentID:        agentID,
		workingDir:     workingDir,
		audit:          audit,
		readMode:       readMode,
		logger:         slog.With("component", "sandbox_enforcer", "agent", agentID),
		approvalMgr:    approvalMgr,
		agentName:      agentName,
		permissionTier: permissionTier,
	}
}

// EvaluateTool implements provider.ToolSandboxEnforcer.
//
// It returns a non-empty denyReason to block the tool call, or "" to allow it.
// The audited flag is true when the call is allowed but recorded (dangerous
// commands that policy permits under audit, or Read under ReadAuditOnly).
//
// DSN_26 §6.2 state machine:
//  1. Step 0 — absolute blacklist (sudo / rm -rf / / curl|sh / credential
//     writes): hard Deny in every tier, not subject to SessionRule override.
//  2. Step 1 — SandboxManager.Evaluate (reused, no new path resolution).
//  3. Step 2 — classify the Decision:
//     - SandboxAllow → allow.
//     - SandboxAudit → audit + allow.
//     - SandboxDeny → split:
//     - Work-product-dangerous (Zone non-empty + dangerous command denial)
//     → Ask (handleAsk).
//     - Out-of-bounds (path not in any trusted zone): open-tier read → Audit;
//     everything else → Ask (handleAsk).
//     - Other (deny list / unknown / network) → hard Deny (DSN_23 behavior).
//
// When approvalMgr is nil (legacy / restricted-without-approval), the Ask path
// degrades to a hard Deny so callers never accidentally bypass the sandbox.
//
// This method never panics: type assertions on toolInput use comma-ok defaults,
// and a deferred recover converts any unexpected panic into an allow + warning
// log (fail-open keeps the CLI responsive; the sandbox is defense-in-depth,
// not the only safety layer).
func (e *SandboxEnforcer) EvaluateTool(ctx context.Context, toolName string, toolInput map[string]any) (denyReason string, audited bool) {
	defer func() {
		if r := recover(); r != nil {
			e.logger.Error("sandbox enforcer panic, failing open", "tool", toolName, "panic", r)
			denyReason, audited = "", false
		}
	}()

	req, ok := e.toSandboxRequest(toolName, toolInput)
	if !ok {
		// Tool not covered by sandbox policy (e.g. MCP tools) → allow.
		return "", false
	}

	// ── Step 0: absolute blacklist (DSN_26 §6.2). Highest priority, applies
	// identically across all three tiers and cannot be overridden by any
	// SessionRule / TrustedZone.
	if reason, hit := IsAbsoluteCommandBlacklist(req.Command); hit && req.Operation == OpCommand {
		e.recordAbsoluteBlacklistDeny(ctx, toolName, req, reason)
		return "absolute blacklist: " + reason, false
	}
	if reason, hit := IsAbsolutePathBlacklist(req.Path, req.Operation); hit {
		e.recordAbsoluteBlacklistDeny(ctx, toolName, req, reason)
		return "absolute blacklist: " + reason, false
	}

	// ── Step 1: SandboxManager.Evaluate (reused — DSN_26 Lead audit point #4).
	result := e.sm.Evaluate(ctx, req)

	// ── Step 2: classify the Decision.
	switch result.Decision {
	case SandboxAllow:
		return "", false
	case SandboxAudit:
		e.recordAudit(ctx, toolName, req, result, "")
		return "", true
	case SandboxDeny:
		return e.handleDeny(ctx, toolName, req, result)
	default:
		return "", false
	}
}

// handleDeny implements the deny-classification branches of the §6.2 state
// machine. It returns the same (denyReason, audited) pair as EvaluateTool.
func (e *SandboxEnforcer) handleDeny(ctx context.Context, toolName string, req SandboxRequest, result SandboxResult) (denyReason string, audited bool) {
	reason := result.Reason

	// Operator ReadAuditOnly switch (DSN_23, retained): when set, every Read
	// denial is downgraded to audit regardless of tier or boundary status.
	// This must come before the tier routing below so the operator's explicit
	// "observe, don't block reads" intent wins (AC12).
	if req.Operation == OpFileRead && e.readMode == ReadAuditOnly {
		e.recordAudit(ctx, toolName, req, result, "read audit-only")
		return "", true
	}

	// Work-product-dangerous (DSN_26 §6.2 branch 2a): the command ran inside a
	// trusted zone (Zone non-empty) but was rejected because the command itself
	// is RiskDangerous (e.g. in-zone `rm -rf`). All three tiers Ask (Q1).
	if result.Zone != "" && isDangerousCommandDenial(reason, result.Risk) {
		return e.handleAsk(ctx, toolName, req, result, ScopeZone, result.Zone)
	}

	// Out-of-bounds (§6.2 branch 2b): path not in any trusted zone.
	if isOutOfBoundsDenial(reason) {
		// Q2 resolution: open-tier out-of-bounds read downgrades to Audit
		// (no prompt, leaves an audit trail).
		if e.permissionTier == config.PermissionModeOpen && req.Operation == OpFileRead {
			e.recordAudit(ctx, toolName, req, result, "open-tier out-of-bounds read (audit-only)")
			return "", true
		}
		return e.handleAsk(ctx, toolName, req, result, ScopeOutOfBounds, "")
	}

	// Other deny reasons (deny list, unknown command, network): hard Deny,
	// preserving DSN_23 behavior.
	e.publishDenied(toolName, req, result)
	if reason == "" {
		return "blocked by sandbox policy", false
	}
	return reason, false
}

// handleAsk implements the Ask loop (DSN_26 §6.3). It first consults the L2
// SessionRule fast path; on a miss it blocks on ToolApprovalManager.
// RequestApproval until the human decides (or the timeout fires). The decision
// is then translated to (allow/deny) and, for "always" decisions, persisted via
// writeMemory (L2 + L3).
//
// When approvalMgr is nil the Ask path is unavailable and the call degrades to
// a hard Deny (with the original reason) — restricted-tier callers that opted
// out of the approval manager never silently bypass the sandbox.
func (e *SandboxEnforcer) handleAsk(ctx context.Context, toolName string, req SandboxRequest, result SandboxResult, scope BoundaryScope, zoneOverride string) (denyReason string, audited bool) {
	if e.approvalMgr == nil {
		// No approval manager configured → preserve DSN_23 "deny is final".
		e.publishDenied(toolName, req, result)
		if result.Reason == "" {
			return "blocked by sandbox policy (no approval manager)", false
		}
		return result.Reason, false
	}

	// 1. L2 fast path (no blocking). matchBoundaryRule returns the first
	// matching rule; with an empty boundary key it degrades to ToolName match.
	boundaryKey := DeriveBoundaryKey(req, scope, zoneOverride)
	if rule := e.approvalMgr.matchBoundaryRule(e.agentID, toolName, boundaryKey); rule != nil {
		switch rule.Decision {
		case DecisionAlwaysAllow:
			e.logger.Info("sandbox ask resolved by L2 allow rule",
				"tool", toolName, "scope", scope, "boundary_key", boundaryKey)
			return "", false
		case DecisionAlwaysDeny:
			return "denied by session rule (always_deny)", false
		}
	}

	// 2. L2 miss → RequestApproval blocks (default 5min, test-overridable).
	// Use the boundary-aware variant so a rule recorded for one boundary does
	// not leak into another (DSN_26 §8.2.1). The enforcer has no room context
	// (it is baked into the provider at boot), so roomID stays empty.
	resp := e.approvalMgr.RequestApprovalBoundary(
		"", e.agentID, e.agentName, toolName, boundaryKey,
		approvalInput(req, result, scope, boundaryKey),
	)

	// 3. Translate the human's decision.
	switch resp.Decision {
	case DecisionAllow:
		// L1 only; do not persist.
		return "", false
	case DecisionAlwaysAllow:
		// Double-write L3 first (may fail), then L2 (§9.2). On L3 failure we
		// still allow this call but the rule is not persisted.
		if err := e.writeMemory(ctx, req, scope, zoneOverride, boundaryKey, true); err != nil {
			e.logger.Error("writeMemory failed for always_allow; allowing this call without persisting",
				"agent", e.agentID, "tool", toolName, "error", err)
		}
		return "", false
	case DecisionDeny:
		return "denied by user: " + resp.Message, false
	case DecisionAlwaysDeny:
		// Q3 resolution: always_deny writes L2 only (no L3) so a mistaken
		// denial does not get permanently locked in.
		e.approvalMgr.addSessionRuleBoundary(e.agentID, toolName, boundaryKey, DecisionAlwaysDeny)
		return "denied by user (always): " + resp.Message, false
	default:
		return "denied by user: " + resp.Message, false
	}
}

// writeMemory performs the L2 + L3 double-write (DSN_26 §9.2). L3 is written
// first (it is the one likely to fail — DB I/O); only on L3 success is L2
// updated. When allow is false no L3 is written (Q3: always_deny does not
// persist a TrustedZone).
//
// Returns the L3 error (if any) so handleAsk can decide whether to surface it
// to the user. The L2 write is in-memory and is assumed not to fail.
func (e *SandboxEnforcer) writeMemory(ctx context.Context, req SandboxRequest, scope BoundaryScope, zoneOverride, boundaryKey string, allow bool) error {
	if !allow {
		// Only the L2 rule is written (handled by the caller for always_deny).
		return nil
	}
	if e.sm == nil {
		return nil
	}
	zonePath := deriveZonePath(req, scope, zoneOverride, e.workingDir)
	if zonePath == "" {
		// Nothing to persist as a TrustedZone (e.g. command op). The L2 rule
		// is still useful, so we proceed without L3.
	} else {
		perms := derivePerms(req.Operation)
		desc := fmt.Sprintf("user-approved boundary (agent=%s scope=%s)", e.agentID, scope)
		if err := e.sm.AddTrustedZone(ctx, e.agentID, zonePath, perms, true, desc); err != nil {
			// L3 failed → do NOT write L2 (§9.2 atomicity). Caller still
			// allows this single call.
			return fmt.Errorf("add trusted zone %q: %w", zonePath, err)
		}
	}
	// L3 succeeded (or was skipped) → write L2.
	e.approvalMgr.addSessionRuleBoundary(e.agentID, toolForRule(req), boundaryKey, DecisionAlwaysAllow)
	return nil
}

// toSandboxRequest maps a Claude built-in tool invocation to a SandboxRequest.
// Returns ok=false when the tool is not covered by sandbox policy (MCP tools
// are governed by the MCP bridge, not here).
func (e *SandboxEnforcer) toSandboxRequest(toolName string, in map[string]any) (SandboxRequest, bool) {
	req := SandboxRequest{AgentID: e.agentID}
	switch toolName {
	case "Bash":
		cmd, _ := in["command"].(string) // comma-ok: missing/non-string → ""
		if cmd == "" {
			return req, false
		}
		req.Operation = OpCommand
		req.Command = cmd
		// workingDir lets evaluateCommand check whether moderate commands
		// run inside a trusted zone.
		req.Path = e.workingDir
	case "Write", "Edit":
		p, _ := in["file_path"].(string)
		if p == "" {
			return req, false
		}
		req.Operation = OpFileWrite
		req.Path = p
	case "Read":
		p, _ := in["file_path"].(string)
		if p == "" {
			return req, false
		}
		req.Operation = OpFileRead
		req.Path = p
	default:
		// MCP tools (mcp__corp__*) bypass the sandbox; managed by the bridge.
		return req, false
	}
	return req, true
}

// --- classification helpers (DSN_26 §5.1) ---

// isDangerousCommandDenial reports whether a SandboxDeny reason corresponds to
// a "dangerous command blocked" policy refusal (as opposed to "path not in any
// trusted zone" or "command in deny list"). Used to route work-product-dangerous
// commands through the Ask loop instead of hard Deny.
//
// The check is intentionally permissive: a RiskDangerous result combined with a
// denial is sufficient — the precise reason text from SandboxManager is treated
// as an implementation detail. This avoids brittle string matching.
func isDangerousCommandDenial(reason string, risk CommandRisk) bool {
	if risk != RiskDangerous {
		return false
	}
	// Exclude deny-list hits: those are explicit user bans, not "dangerous by
	// classification", and should hard-Deny rather than Ask.
	if reason == "" {
		return true
	}
	lower := reason
	switch {
	case containsFold(lower, "deny list"):
		return false
	case containsFold(lower, "host denied"):
		return false
	}
	return true
}

// isOutOfBoundsDenial reports whether a SandboxDeny reason corresponds to a
// path-not-in-zone refusal (the out-of-bounds case routed to Ask).
func isOutOfBoundsDenial(reason string) bool {
	return containsFold(reason, "path not in any trusted zone") ||
		containsFold(reason, "moderate command outside trusted zone")
}

// containsFold is a case-insensitive substring test.
func containsFold(s, substr string) bool {
	if substr == "" {
		return true
	}
	return strings.Contains(strings.ToLower(s), strings.ToLower(substr))
}

// approvalInput builds the display payload for the approval card. It carries
// enough context for the human to decide: the tool name, the operation, the
// target path/command, the sandbox's verdict, and the boundary classification.
func approvalInput(req SandboxRequest, result SandboxResult, scope BoundaryScope, boundaryKey string) map[string]any {
	return map[string]any{
		"operation":    string(req.Operation),
		"path":         req.Path,
		"command":      req.Command,
		"sandbox":      result.Reason,
		"zone":         result.Zone,
		"risk":         riskName(result.Risk),
		"scope":        string(scope),
		"boundary_key": boundaryKey,
	}
}

// deriveZonePath picks the TrustedZone path to persist for an always_allow
// decision (DSN_26 §9.2). For out-of-bounds file operations the target's
// parent directory becomes a new trusted zone; for commands the agent's
// working directory is used (commands don't have a per-path zone). Returns
// "" when no meaningful zone can be derived.
func deriveZonePath(req SandboxRequest, scope BoundaryScope, zoneOverride, workingDir string) string {
	switch scope {
	case ScopeZone:
		return zoneOverride
	case ScopeOutOfBounds:
		switch req.Operation {
		case OpFileRead, OpFileWrite, OpFileDelete:
			if req.Path == "" {
				return ""
			}
			return filepath.Dir(filepath.Clean(req.Path))
		case OpCommand:
			return workingDir
		}
	}
	return ""
}

// derivePerms maps a SandboxRequest operation to the ZonePermission bits the
// new TrustedZone should grant.
func derivePerms(op OperationType) ZonePermission {
	switch op {
	case OpFileRead:
		return ZoneRead
	case OpFileWrite:
		return ZoneWrite
	case OpFileDelete:
		return ZoneDelete
	case OpCommand:
		return ZoneExecute
	default:
		return ZoneAll
	}
}

// toolForRule returns the ToolName to record in a SessionRule. For sandbox
// requests this is the Claude built-in tool name (Bash/Write/Edit/Read); the
// caller passes that name in directly.
func toolForRule(req SandboxRequest) string {
	switch req.Operation {
	case OpCommand:
		return "Bash"
	case OpFileWrite:
		return "Write"
	case OpFileRead:
		return "Read"
	default:
		return "Bash"
	}
}

// recordAbsoluteBlacklistDeny emits an audit entry + warning log for an
// absolute-blacklist Deny. Absolute denials are always recorded so operators
// can see attempted escapes regardless of tier.
func (e *SandboxEnforcer) recordAbsoluteBlacklistDeny(ctx context.Context, toolName string, req SandboxRequest, reason string) {
	e.logger.Warn("sandbox absolute blacklist denied tool",
		"tool", toolName, "op", req.Operation, "reason", reason)
	detail := map[string]any{
		"tool":      toolName,
		"operation": string(req.Operation),
		"reason":    reason,
		"source":    "absolute_blacklist",
	}
	if req.Command != "" {
		detail["command"] = req.Command
	}
	if req.Path != "" {
		detail["path"] = req.Path
	}
	if e.audit != nil {
		e.audit.Log(ctx, e.agentID, "permission.denied", detail)
	}
}

// publishDenied emits an EventPermissionDenied event (subscribed by
// AuditLogger → permission.denied audit entry) and logs a warning.
func (e *SandboxEnforcer) publishDenied(toolName string, req SandboxRequest, result SandboxResult) {
	e.logger.Warn("sandbox denied tool",
		"tool", toolName,
		"op", req.Operation,
		"reason", result.Reason,
		"risk", riskName(result.Risk),
	)
	if e.sm != nil && e.sm.eventBus != nil {
		e.sm.eventBus.Publish(Event{
			Type:    EventPermissionDenied,
			AgentID: e.agentID,
			Data: map[string]any{
				"tool":      toolName,
				"operation": string(req.Operation),
				"reason":    result.Reason,
				"risk":      riskName(result.Risk),
				"source":    "sandbox_enforcer",
			},
		})
	}
}

// recordAudit writes a direct sandbox.audit audit entry for calls that are
// allowed but noteworthy (dangerous commands permitted under audit, or Read
// under ReadAuditOnly).
func (e *SandboxEnforcer) recordAudit(ctx context.Context, toolName string, req SandboxRequest, result SandboxResult, note string) {
	detail := map[string]any{
		"tool":      toolName,
		"operation": string(req.Operation),
		"reason":    result.Reason,
		"risk":      riskName(result.Risk),
	}
	if note != "" {
		detail["note"] = note
	}
	e.logger.Warn("sandbox audited tool",
		"tool", toolName, "op", req.Operation, "risk", riskName(result.Risk))
	if e.audit != nil {
		e.audit.Log(ctx, e.agentID, "sandbox.audit", detail)
	}
}

// riskName returns a human-readable label for a CommandRisk, used in logs and
// audit entries.
func riskName(r CommandRisk) string {
	switch r {
	case RiskSafe:
		return "safe"
	case RiskModerate:
		return "moderate"
	case RiskDangerous:
		return "dangerous"
	case RiskUnknown:
		return "unknown"
	default:
		return fmt.Sprintf("risk(%d)", int(r))
	}
}
