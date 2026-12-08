package engine_test

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createTestAgentWithConfig creates an agent whose Config JSON carries a
// permission_mode field (used to exercise the open-tier RBAC bypass).
func createTestAgentWithConfig(t *testing.T, db *storage.DB, corpID, name, role, level, permissionMode string) *repository.Agent {
	t.Helper()
	agentRepo := repository.NewAgentRepo(db.DB)
	cfg := map[string]any{"permission_mode": permissionMode}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	ag := &repository.Agent{
		CorpID:   corpID,
		Name:     name,
		Role:     role,
		Level:    level,
		Provider: "langchain",
		Model:    "sonnet",
		Config:   string(raw),
	}
	require.NoError(t, agentRepo.Create(context.Background(), ag))
	return ag
}

// newPermMgrWithBus returns a PermissionManager backed by a fresh EventBus
// the test can subscribe to, plus that bus.
func newPermMgrWithBus(t *testing.T, db *storage.DB, corpID string) (*engine.PermissionManager, *engine.EventBus) {
	t.Helper()
	permRepo := repository.NewPermissionPolicyRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	bus := engine.NewEventBus()
	return engine.NewPermissionManager(permRepo, agentRepo, bus), bus
}

// TestOpenBypass_AllowsFileExecuteForLowerLevels verifies that when an agent
// is in the "open" tier, lower org levels (VP/Manager/IC) can perform
// file/execute — a pair that role-defaults would otherwise deny.
func TestOpenBypass_AllowsFileExecuteForLowerLevels(t *testing.T) {
	t.Parallel()
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	levels := []string{"VP", "Manager", "IC"}
	for _, lvl := range levels {
		ag := createTestAgentWithConfig(t, db, corp.ID, "Agent-"+lvl, "Role", lvl, "open")

		result := permMgr.Check(ctx, ag.ID, engine.ResourceFile, engine.ActionExecute)
		assert.True(t, result.Allowed, "%s in open tier should bypass role-default deny on file/execute", lvl)
		assert.Contains(t, result.Reason, "open-tier bypasses")
	}
}

// TestOpenBypass_CustomDenyPolicyStillWins ensures an explicit deny policy in
// permission_policies is enforced BEFORE the open-tier bypass. This is the
// "targeted prohibition" escape hatch for users who open the tier but still
// want to forbid specific resource/action pairs.
func TestOpenBypass_CustomDenyPolicyStillWins(t *testing.T) {
	t.Parallel()
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	ic := createTestAgentWithConfig(t, db, corp.ID, "Dev", "SWE", "IC", "open")

	// Without a deny policy: open bypass lets file/execute through.
	pre := permMgr.Check(ctx, ic.ID, engine.ResourceFile, engine.ActionExecute)
	require.True(t, pre.Allowed, "open should allow file/execute before deny policy")

	// Add explicit deny — this MUST take precedence over the open bypass.
	require.NoError(t, permMgr.GrantPolicy(ctx, ic.ID, "file", "execute", repository.PermEffectDeny))

	post := permMgr.Check(ctx, ic.ID, engine.ResourceFile, engine.ActionExecute)
	assert.False(t, post.Allowed, "custom deny must win over open bypass")
	assert.Contains(t, post.Reason, "denied by policy")
}

// TestOpenBypass_RestrictedDoesNotBypass guards against regression: agents on
// the restricted tier must still be subject to role-defaults.
func TestOpenBypass_RestrictedDoesNotBypass(t *testing.T) {
	t.Parallel()
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	for _, lvl := range []string{"VP", "Manager", "IC"} {
		ag := createTestAgentWithConfig(t, db, corp.ID, "Agent-"+lvl, "Role", lvl, "restricted")

		// file/delete is denied at every level; it is the pair that proves
		// the restricted tier is still subject to the role matrix.
		result := permMgr.Check(ctx, ag.ID, engine.ResourceFile, engine.ActionDelete)
		assert.False(t, result.Allowed, "%s on restricted tier must NOT bypass role-default deny", lvl)
	}
}

// TestOpenBypass_SupervisedDoesNotBypass guards against regression for the
// supervised tier (also not "open").
func TestOpenBypass_SupervisedDoesNotBypass(t *testing.T) {
	t.Parallel()
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	ic := createTestAgentWithConfig(t, db, corp.ID, "Dev", "SWE", "IC", "supervised")

	result := permMgr.Check(ctx, ic.ID, engine.ResourceFile, engine.ActionDelete)
	assert.False(t, result.Allowed, "supervised tier must NOT bypass role-default deny")
}

// TestOpenBypass_CEOStillAllowed confirms the CEO is unaffected (already
// allowed by role-default; open bypass is a no-op for them).
func TestOpenBypass_CEOStillAllowed(t *testing.T) {
	t.Parallel()
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	ceo := createTestAgentWithConfig(t, db, corp.ID, "CEO", "CEO", "CEO", "open")

	result := permMgr.Check(ctx, ceo.ID, engine.ResourceFile, engine.ActionExecute)
	assert.True(t, result.Allowed)
}

// TestOpenBypass_MissingPermissionModeDefaultsToRestricted ensures a missing
// permission_mode field (or any non-open value) does NOT trigger the bypass —
// defending against accidentally treating an absent config as "open".
func TestOpenBypass_MissingPermissionModeDefaultsToRestricted(t *testing.T) {
	t.Parallel()
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	ic := createTestAgentWithConfig(t, db, corp.ID, "Dev", "SWE", "IC", "")

	result := permMgr.Check(ctx, ic.ID, engine.ResourceFile, engine.ActionDelete)
	assert.False(t, result.Allowed, "empty permission_mode must resolve to restricted (no bypass)")
}

// TestOpenBypass_EmitsAudit confirms an allow audit event is published when
// the open bypass fires, so the bypass is traceable.
func TestOpenBypass_EmitsAudit(t *testing.T) {
	t.Parallel()
	db, corp, _ := setupPermTest(t)
	ctx := context.Background()

	// Build a manager backed by a fresh EventBus we can subscribe to.
	permMgrWithBus, eventBus := newPermMgrWithBus(t, db, corp.ID)

	ic := createTestAgentWithConfig(t, db, corp.ID, "Dev", "SWE", "IC", "open")

	var hits atomic.Int32
	eventBus.Subscribe(engine.EventPermissionAllowed, func(e engine.Event) {
		if e.AgentID == ic.ID {
			hits.Add(1)
		}
	})

	permMgrWithBus.Check(ctx, ic.ID, engine.ResourceFile, engine.ActionExecute)
	assert.Equal(t, int32(1), hits.Load(), "open bypass must emit an allow audit event")
}
