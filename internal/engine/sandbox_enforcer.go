package engine

import (
	"context"
	"fmt"
	"log/slog"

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
type SandboxEnforcer struct {
	sm         *SandboxManager
	agentID    string // captured per-agent at construction
	workingDir string
	audit      *AuditLogger
	readMode   SandboxReadMode
	logger     *slog.Logger
}

// NewSandboxEnforcer builds an enforcer bound to a single agent.
//
// workingDir is the agent's CWD (corp workspace); it is used to evaluate
// whether moderate commands run inside a trusted zone. audit may be nil (audit
// logging is skipped when nil). readMode governs only the Read path.
func NewSandboxEnforcer(sm *SandboxManager, agentID, workingDir string, audit *AuditLogger, readMode SandboxReadMode) *SandboxEnforcer {
	return &SandboxEnforcer{
		sm:         sm,
		agentID:    agentID,
		workingDir: workingDir,
		audit:      audit,
		readMode:   readMode,
		logger:     slog.With("component", "sandbox_enforcer", "agent", agentID),
	}
}

// EvaluateTool implements provider.ToolSandboxEnforcer.
//
// It returns a non-empty denyReason to block the tool call, or "" to allow it.
// The audited flag is true when the call is allowed but recorded (dangerous
// commands that policy permits under audit, or Read under ReadAuditOnly).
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

	result := e.sm.Evaluate(ctx, req) // production call site — satisfies AC1

	switch result.Decision {
	case SandboxDeny:
		// Read may be downgraded to audit-only per the enforcer's readMode.
		if req.Operation == OpFileRead && e.readMode == ReadAuditOnly {
			e.recordAudit(ctx, toolName, req, result, "read audit-only")
			return "", true
		}
		e.publishDenied(toolName, req, result)
		if result.Reason == "" {
			return "blocked by sandbox policy", false
		}
		return result.Reason, false
	case SandboxAudit:
		e.recordAudit(ctx, toolName, req, result, "")
		return "", true
	default: // SandboxAllow
		return "", false
	}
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
