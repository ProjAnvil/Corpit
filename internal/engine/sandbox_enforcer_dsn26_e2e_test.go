package engine_test

// sandbox_enforcer_dsn26_e2e_test.go — DSN_26 I9 end-to-end integration test.
//
// This test exercises the FULL memory-persistence chain across the three layers
// (§9) and proves the "restart" contract (§9.3): after a user picks "allow and
// remember", the same session never asks again (L2 fast path) AND a fresh
// SandboxEnforcer built against the same persistent DB (simulating an agent
// reboot, where the L2 in-memory cache is gone but the L3 TrustedZone row is
// still in sandbox_zones) silently allows the previously-approved path via the
// boot-time AddDirs injection (engine.go:541-548 — ListTrustedZones → AddDirs).
//
// Layer-by-layer what we verify:
//  1. Out-of-bounds write → Ask (RequestApproval blocks).
//  2. User resolves always_allow → double-write: L2 SessionRule + L3 TrustedZone.
//  3. Same session, same boundary → no new Ask (L2 fast path, sub-100ms).
//  4. NEW SandboxManager + NEW ToolApprovalManager (L2 wiped) sharing the SAME
//     underlying SQLite DB → sm.Evaluate returns SandboxAllow for /outside/A
//     (the AddDirs boot path would feed this into the CLI), so the new enforcer
//     does not Ask on the first call to /outside/A.
//
// We deliberately use a real in-memory SQLite + the real SandboxManager /
// SandboxEnforcer / ToolApprovalManager (no mocks of the sandbox stack). The
// only "fake" thing is that we don't boot a real Claude CLI — the enforcer is
// driven directly via EvaluateTool, which is the same call the PreToolUse hook
// makes in production.

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// newE2EEnforcer wires a SandboxEnforcer against the supplied *storage.DB with
// a fresh (or shared) approval manager. The sandbox manager is brand-new each
// call, which is exactly the "agent rebooted, L2 cache cleared, L3 row still in
// the DB" scenario the restart half of this test needs to exercise.
func newE2EEnforcer(t *testing.T, db *storage.DB, corpID, agentID, agentName, wsDir, tier string, approvalMgr *engine.ToolApprovalManager) (*engine.SandboxManager, *engine.SandboxEnforcer) {
	t.Helper()
	sandboxRepo := repository.NewSandboxPolicyRepo(db.DB)
	auditRepo := repository.NewAuditLogRepo(db.DB)
	eventBus := engine.NewEventBus()
	auditLogger := engine.NewAuditLogger(auditRepo, corpID, eventBus)
	t.Cleanup(auditLogger.Stop)

	mgr := engine.NewSandboxManager(sandboxRepo, eventBus)
	enforcer := engine.NewSandboxEnforcer(
		mgr, agentID, wsDir, auditLogger, engine.ReadDeny,
		approvalMgr, agentName, tier,
	)
	return mgr, enforcer
}

// TestDSN26_I9_MemoryPersistenceAndRestart is the headline end-to-end test
// described in DSN_26 §12.2. It is intentionally written as one sequential
// scenario (not split into t.Run subtests) because the whole point is the
// causal chain across layers; splitting would hide the cross-layer invariants.
func TestDSN26_I9_MemoryPersistenceAndRestart(t *testing.T) {
	ctx := context.Background()
	db, corp := setupChatTestDB(t)

	wsDir := t.TempDir()
	ag := createTestAgent(t, db, corp.ID, "I9-Agent", "SWE", "Manager")

	// session 1 approval manager — fresh L2.
	approvalMgr1 := engine.NewToolApprovalManager(engine.NewEventBus())
	approvalMgr1.SetTimeout(2 * time.Second)

	// session 1 sandbox manager + enforcer (tier=open per DSN_26 §12.2).
	mgr1, enforcer1 := newE2EEnforcer(t, db, corp.ID, ag.ID, ag.Name, wsDir, "open", approvalMgr1)
	require.NoError(t, mgr1.InitAgentPolicy(ctx, ag.ID, agent.LevelManager, wsDir, ""))

	// -----------------------------------------------------------------------
	// Step 1: out-of-bounds write to /outside/A must Ask (block on approval).
	// -----------------------------------------------------------------------
	outsideA := "/outside/A/file.txt"
	done := make(chan struct{})
	var reason1 string
	go func() {
		defer close(done)
		reason1, _ = enforcer1.EvaluateTool(ctx, "Write", map[string]any{"file_path": outsideA})
	}()

	// Wait for the pending approval to appear, then resolve always_allow.
	require.Eventually(t, func() bool {
		return len(approvalMgr1.ListPending()) == 1
	}, time.Second, 5*time.Millisecond, "step 1: expected a pending approval for /outside/A")

	pending := approvalMgr1.ListPending()[0]
	assert.Equal(t, "/outside/A", pending.BoundaryKey, "approval must carry the boundary key")
	require.NoError(t, approvalMgr1.Resolve(pending.ID, engine.ApprovalResponse{
		Decision: engine.DecisionAlwaysAllow, Message: "trusted",
	}))
	<-done

	assert.Empty(t, reason1, "step 1: always_allow must let the write through")

	// -----------------------------------------------------------------------
	// Step 2: double-write — L2 SessionRule AND L3 TrustedZone persisted.
	// -----------------------------------------------------------------------
	// L2: one always_allow rule for this agent.
	rules := approvalMgr1.ListSessionRules()
	var l2Found bool
	for _, r := range rules {
		if r.AgentID == ag.ID && r.ToolName == "Write" && r.Decision == engine.DecisionAlwaysAllow &&
			r.BoundaryKey == "/outside/A" {
			l2Found = true
		}
	}
	assert.True(t, l2Found, "step 2: L2 SessionRule for /outside/A must be written")

	// L3: a TrustedZone row under /outside/A in sandbox_zones.
	zonesS1, err := mgr1.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	var l3Found bool
	for _, z := range zonesS1 {
		if z.ZonePath == "/outside/A" {
			l3Found = true
			assert.Equal(t, int(engine.ZoneWrite), z.Permissions, "L3 zone perms must match the op (write)")
			assert.True(t, z.Recursive, "L3 zone must be recursive (AddDirs semantics)")
		}
	}
	assert.True(t, l3Found, "step 2: L3 TrustedZone under /outside/A must be persisted")

	// -----------------------------------------------------------------------
	// Step 3: same session, same boundary → L2 fast path, NO new Ask.
	// -----------------------------------------------------------------------
	start := time.Now()
	reason3, _ := enforcer1.EvaluateTool(ctx, "Write", map[string]any{"file_path": "/outside/A/file2.txt"})
	elapsed := time.Since(start)
	assert.Empty(t, reason3, "step 3: second write to /outside/A must be allowed (L2 hit)")
	assert.Less(t, elapsed, 100*time.Millisecond, "step 3: L2 fast path must not block")
	assert.Empty(t, approvalMgr1.ListPending(), "step 3: no new approval should be created")

	// A DIFFERENT boundary must still Ask (proves the rule is boundary-scoped).
	doneDiff := make(chan struct{})
	go func() {
		defer close(doneDiff)
		_, _ = enforcer1.EvaluateTool(ctx, "Write", map[string]any{"file_path": "/outside/B/x"})
	}()
	require.Eventually(t, func() bool {
		return len(approvalMgr1.ListPending()) == 1
	}, time.Second, 5*time.Millisecond, "step 3b: a different boundary must still Ask")
	pendingDiff := approvalMgr1.ListPending()[0]
	require.NoError(t, approvalMgr1.Resolve(pendingDiff.ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-doneDiff

	// -----------------------------------------------------------------------
	// Step 4: RESTART — brand-new SandboxManager + brand-new L2 approval
	// manager (the in-memory SessionRule is gone), sharing the SAME DB. The
	// L3 TrustedZone row is still in sandbox_zones. This mirrors what
	// engine.go:541-548 does at bootAgent: ListTrustedZones → AddDirs, after
	// which sm.Evaluate must classify /outside/A as in-bounds.
	// -----------------------------------------------------------------------
	approvalMgr2 := engine.NewToolApprovalManager(engine.NewEventBus()) // L2 wiped
	approvalMgr2.SetTimeout(500 * time.Millisecond)                     // short — we expect NO Ask

	mgr2, enforcer2 := newE2EEnforcer(t, db, corp.ID, ag.ID, ag.Name, wsDir, "open", approvalMgr2)

	// L3 row survived the "restart".
	zonesS2, err := mgr2.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	var l3StillThere bool
	for _, z := range zonesS2 {
		if z.ZonePath == "/outside/A" {
			l3StillThere = true
		}
	}
	require.True(t, l3StillThere, "step 4: L3 TrustedZone must survive restart (DB persistence)")

	// Simulate the boot-time injection: in production engine.go reads
	// ListTrustedZones and feeds each ZonePath into opts.AddDirs. The enforcer
	// itself does not need that step — what matters is that sm.Evaluate now
	// classifies /outside/A as in-bounds. Verify directly via the manager.
	evalResult := mgr2.Evaluate(ctx, engine.SandboxRequest{
		AgentID: ag.ID, Operation: engine.OpFileWrite, Path: "/outside/A/file3.txt",
	})
	assert.Equal(t, engine.SandboxAllow, evalResult.Decision,
		"step 4: post-restart Evaluate must Allow /outside/A (L3 injected via AddDirs path)")
	assert.Equal(t, "/outside/A", evalResult.Zone, "step 4: matched zone must be /outside/A")

	// And driving the FULL enforcer (not just the manager) must not Ask: the
	// enforcer's step-1 (sm.Evaluate) returns Allow, so step-2 never enters the
	// Ask branch. We assert this by verifying no pending approval is created and
	// the call returns immediately.
	start4 := time.Now()
	reason4, _ := enforcer2.EvaluateTool(ctx, "Write", map[string]any{"file_path": "/outside/A/file4.txt"})
	elapsed4 := time.Since(start4)
	assert.Empty(t, reason4, "step 4: post-restart write to /outside/A must be allowed (L3, no L2 needed)")
	assert.Less(t, elapsed4, 100*time.Millisecond, "step 4: must not block on Ask")
	assert.Empty(t, approvalMgr2.ListPending(), "step 4: no pending approval should be created post-restart")

	// Sanity: the new enforcer must still Ask on a boundary it has NOT been
	// told about (e.g. /outside/C) — the restart didn't accidentally whitelist
	// everything.
	doneC := make(chan struct{})
	go func() {
		defer close(doneC)
		_, _ = enforcer2.EvaluateTool(ctx, "Write", map[string]any{"file_path": "/outside/C/x"})
	}()
	require.Eventually(t, func() bool {
		return len(approvalMgr2.ListPending()) == 1
	}, time.Second, 5*time.Millisecond, "step 4b: unknown boundary must still Ask post-restart")
	pendingC := approvalMgr2.ListPending()[0]
	require.NoError(t, approvalMgr2.Resolve(pendingC.ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-doneC
}
