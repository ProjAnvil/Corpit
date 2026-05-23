package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupPermTest(t *testing.T) (*storage.DB, *repository.Corp, *engine.PermissionManager) {
	t.Helper()
	db, corp := setupChatTestDB(t)
	permRepo := repository.NewPermissionPolicyRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	eventBus := engine.NewEventBus()
	permMgr := engine.NewPermissionManager(permRepo, agentRepo, eventBus)
	return db, corp, permMgr
}

func TestPermissionManager_CEOHasFullAccess(t *testing.T) {
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	ceo := createTestAgent(t, db, corp.ID, "CEO", "CEO", "CEO")

	resources := []engine.ResourceType{
		engine.ResourceTask, engine.ResourceRoom, engine.ResourceAgent,
		engine.ResourceMemory, engine.ResourceArtifact, engine.ResourcePermission,
	}
	actions := []engine.ActionType{
		engine.ActionCreate, engine.ActionRead, engine.ActionUpdate,
		engine.ActionDelete, engine.ActionAssign, engine.ActionExecute,
	}

	for _, r := range resources {
		for _, a := range actions {
			result := permMgr.Check(ctx, ceo.ID, r, a)
			assert.True(t, result.Allowed, "CEO should have %s/%s access", r, a)
		}
	}
}

func TestPermissionManager_ICHasLimitedAccess(t *testing.T) {
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	ic := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")

	// IC can create tasks
	result := permMgr.Check(ctx, ic.ID, engine.ResourceTask, engine.ActionCreate)
	assert.True(t, result.Allowed)

	// IC cannot delete agents
	result = permMgr.Check(ctx, ic.ID, engine.ResourceAgent, engine.ActionDelete)
	assert.False(t, result.Allowed)

	// IC cannot manage permissions
	result = permMgr.Check(ctx, ic.ID, engine.ResourcePermission, engine.ActionCreate)
	assert.False(t, result.Allowed)
}

func TestPermissionManager_CustomDenyOverridesDefault(t *testing.T) {
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	vp := createTestAgent(t, db, corp.ID, "VP", "VP", "VP")

	// VP normally can create tasks
	result := permMgr.Check(ctx, vp.ID, engine.ResourceTask, engine.ActionCreate)
	assert.True(t, result.Allowed)

	// Add deny policy
	require.NoError(t, permMgr.GrantPolicy(ctx, vp.ID, "task", "create", repository.PermEffectDeny))

	// Now denied
	result = permMgr.Check(ctx, vp.ID, engine.ResourceTask, engine.ActionCreate)
	assert.False(t, result.Allowed)
	assert.Contains(t, result.Reason, "denied by policy")
}

func TestPermissionManager_CustomAllowOverridesDefault(t *testing.T) {
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	ic := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")

	// IC cannot normally delete agents
	result := permMgr.Check(ctx, ic.ID, engine.ResourceAgent, engine.ActionDelete)
	assert.False(t, result.Allowed)

	// Grant custom allow
	require.NoError(t, permMgr.GrantPolicy(ctx, ic.ID, "agent", "delete", repository.PermEffectAllow))

	// Now allowed
	result = permMgr.Check(ctx, ic.ID, engine.ResourceAgent, engine.ActionDelete)
	assert.True(t, result.Allowed)
}

func TestPermissionManager_RevokeAllPolicies(t *testing.T) {
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	ic := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	require.NoError(t, permMgr.GrantPolicy(ctx, ic.ID, "agent", "delete", repository.PermEffectAllow))

	policies, err := permMgr.ListPolicies(ctx, ic.ID)
	require.NoError(t, err)
	assert.Len(t, policies, 1)

	require.NoError(t, permMgr.RevokeAllPolicies(ctx, ic.ID))

	policies, err = permMgr.ListPolicies(ctx, ic.ID)
	require.NoError(t, err)
	assert.Len(t, policies, 0)
}

func TestPermissionManager_WithPermission_Allowed(t *testing.T) {
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	ceo := createTestAgent(t, db, corp.ID, "CEO", "CEO", "CEO")

	called := false
	handler := engine.WithPermission(permMgr, ceo.ID, engine.ResourceTask, engine.ActionCreate,
		func(ctx context.Context, args map[string]any) (map[string]any, error) {
			called = true
			return map[string]any{"ok": true}, nil
		})

	result, err := handler(ctx, map[string]any{})
	require.NoError(t, err)
	assert.True(t, called)
	assert.NotNil(t, result)
}

func TestPermissionManager_WithPermission_Denied(t *testing.T) {
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	ic := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")

	called := false
	handler := engine.WithPermission(permMgr, ic.ID, engine.ResourcePermission, engine.ActionCreate,
		func(ctx context.Context, args map[string]any) (map[string]any, error) {
			called = true
			return nil, nil
		})

	_, err := handler(ctx, map[string]any{})
	assert.Error(t, err)
	assert.False(t, called)
	assert.Contains(t, err.Error(), "permission denied")
}

func TestPermissionManager_ManagerPermissions(t *testing.T) {
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	mgr := createTestAgent(t, db, corp.ID, "Manager", "PM", "Manager")

	// Manager can assign tasks
	result := permMgr.Check(ctx, mgr.ID, engine.ResourceTask, engine.ActionAssign)
	assert.True(t, result.Allowed)

	// Manager can create rooms
	result = permMgr.Check(ctx, mgr.ID, engine.ResourceRoom, engine.ActionCreate)
	assert.True(t, result.Allowed)

	// Manager cannot manage permissions
	result = permMgr.Check(ctx, mgr.ID, engine.ResourcePermission, engine.ActionCreate)
	assert.False(t, result.Allowed)
}

func TestPermissionManager_CheckDetail(t *testing.T) {
	db, corp, permMgr := setupPermTest(t)
	ctx := context.Background()

	_ = agent.LevelCEO // just to import agent package
	ceo := createTestAgent(t, db, corp.ID, "CEO", "CEO", "CEO")

	allowed, detail := permMgr.CheckDetail(ctx, ceo.ID, "task", "create")
	assert.True(t, allowed)
	assert.NotEmpty(t, detail)
}
