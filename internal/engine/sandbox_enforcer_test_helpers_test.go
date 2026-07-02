package engine

import "context"

// sandbox_enforcer_test_helpers_test.go — exported test helpers for the
// black-box engine_test package. These live in the engine (white-box) package
// so they can reach unexported state; they are only compiled during `go test`.

// ManagerForTest returns the underlying SandboxManager, giving black-box tests
// read access to TrustedZones for assertions (DSN_26 I4 verification).
func (e *SandboxEnforcer) ManagerForTest() *SandboxManager {
	return e.sm
}

// SetManagerForTest replaces the SandboxManager, used to inject a failing
// manager for L3 double-write tests (DSN_26 §9.2).
func (e *SandboxEnforcer) SetManagerForTest(sm *SandboxManager) {
	e.sm = sm
}

// AddTestSessionRuleForBash seeds an always-allow/deny SessionRule for the
// Bash tool without going through RequestApproval (black-box tests need this
// to exercise the L2 fast path).
func (m *ToolApprovalManager) AddTestSessionRuleForBash(agentID string, decision ApprovalDecision) {
	m.addSessionRule(agentID, "Bash", decision)
}

// AddTestSessionRuleBoundary seeds a boundary-scoped SessionRule directly,
// without going through RequestApproval (black-box tests need this to exercise
// the L2 fast path with a BoundaryKey).
func (m *ToolApprovalManager) AddTestSessionRuleBoundary(agentID, toolName, boundaryKey string, decision ApprovalDecision) {
	m.addSessionRuleBoundary(agentID, toolName, boundaryKey, decision)
}

// WriteMemoryForTest exposes the unexported writeMemory so black-box tests in
// package engine_test can drive the L2+L3 double-write directly (DSN_26 §9.2).
func (e *SandboxEnforcer) WriteMemoryForTest(ctx context.Context, req SandboxRequest, scope BoundaryScope, zoneOverride, boundaryKey string, allow bool) error {
	return e.writeMemory(ctx, req, scope, zoneOverride, boundaryKey, allow)
}

// EnforcerFieldsForTest exposes the agentID for test assertions.
func (e *SandboxEnforcer) EnforcerAgentIDForTest() string { return e.agentID }

// NewSandboxEnforcerForTest constructs a SandboxEnforcer with full control over
// internal fields, for white-box-style tests run from the black-box package.
// Most tests should use the public NewSandboxEnforcer; this is for tests that
// need to inject a failing SandboxManager (L3 failure simulation).
func NewSandboxEnforcerForTest(sm *SandboxManager, agentID, workingDir string, approvalMgr *ToolApprovalManager, agentName, tier string) *SandboxEnforcer {
	return &SandboxEnforcer{
		sm:             sm,
		agentID:        agentID,
		workingDir:     workingDir,
		readMode:       ReadDeny,
		approvalMgr:    approvalMgr,
		agentName:      agentName,
		permissionTier: tier,
	}
}
