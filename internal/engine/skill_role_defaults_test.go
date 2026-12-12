package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- DSN_39 §5.2/§5.3: role-template default skills, pinned & non-detachable ---

// startSeededEngine seeds the default corp and boots it, returning the engine.
func startSeededEngine(t *testing.T) *engine.Engine {
	t.Helper()
	eng, _ := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, eng.Init(ctx))
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	t.Cleanup(func() { eng.Stop() })
	return eng
}

func agentByName(t *testing.T, eng *engine.Engine, name string) *repository.Agent {
	t.Helper()
	agents, err := eng.OrgManager.ListAgents(context.Background())
	require.NoError(t, err)
	for _, a := range agents {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("agent %q not found", name)
	return nil
}

func attachmentByName(t *testing.T, eng *engine.Engine, agentID, skill string) *repository.AgentSkillAttachment {
	t.Helper()
	atts, err := eng.SkillRegistry.ListAttachments(context.Background(), agentID)
	require.NoError(t, err)
	for i := range atts {
		if atts[i].Name == skill {
			return &atts[i]
		}
	}
	return nil
}

func TestRoleDefaultSkillsPinnedAfterStart(t *testing.T) {
	eng := startSeededEngine(t)
	ctx := context.Background()

	diana := agentByName(t, eng, "Diana Zhang")  // product manager
	charlie := agentByName(t, eng, "Charlie Li") // backend engineer
	alice := agentByName(t, eng, "Alice Chen")   // CEO
	bob := agentByName(t, eng, "Bob Wu")         // chief architect

	// Diana: divergent-thinking, pinned, builtin — and NOT five-whys.
	dt := attachmentByName(t, eng, diana.ID, "divergent-thinking")
	require.NotNil(t, dt, "the product manager must receive divergent-thinking by default")
	assert.True(t, dt.Pinned, "role default must be pinned (non-detachable)")
	assert.Equal(t, "builtin", dt.GrantedBy)
	assert.Nil(t, attachmentByName(t, eng, diana.ID, "five-whys"),
		"role defaults must be differentiated: the product manager should not carry the engineers' five-whys")

	// Charlie: five-whys pinned; no divergent-thinking.
	fw := attachmentByName(t, eng, charlie.ID, "five-whys")
	require.NotNil(t, fw)
	assert.True(t, fw.Pinned)
	assert.Nil(t, attachmentByName(t, eng, charlie.ID, "divergent-thinking"))

	// Alice & Bob: structured-breakdown pinned.
	for _, ag := range []*repository.Agent{alice, bob} {
		sb := attachmentByName(t, eng, ag.ID, "structured-breakdown")
		require.NotNil(t, sb, "%s must receive structured-breakdown by default", ag.Name)
		assert.True(t, sb.Pinned)
	}

	// Pinned defaults survive a restart unchanged (idempotent, never wiped).
	eng.Stop()
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	dt2 := attachmentByName(t, eng, diana.ID, "divergent-thinking")
	require.NotNil(t, dt2)
	assert.True(t, dt2.Pinned)

	atts, err := eng.SkillRegistry.ListAttachments(ctx, diana.ID)
	require.NoError(t, err)
	seen := map[string]int{}
	for _, a := range atts {
		seen[a.Name]++
	}
	assert.Equal(t, 1, seen["divergent-thinking"], "restart must not duplicate pinned grants")
}

func TestApplyRoleDefaultKeepsManualGrantUnpinned(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, eng.Init(ctx))

	// Wire the registry manually (StartWithCorpID normally does this) so we
	// can register bundled skills WITHOUT applying role defaults yet.
	eng.SkillRegistry.SetDeps(
		eng.PermissionManager, eng.OrgManager, eng.AuditLogger,
		eng.WorkspaceManager, eng.ExternalSkillScanner,
	)
	require.NoError(t, eng.SkillRegistry.Sync(ctx, eng.CorpID()))
	charlie := agentByName(t, eng, "Charlie Li")
	require.NoError(t, eng.SkillRegistry.AttachSkill(ctx, charlie.ID, "five-whys"))

	// Boot: role defaults apply, but the manual grant must NOT be upgraded.
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	t.Cleanup(func() { eng.Stop() })

	fw := attachmentByName(t, eng, charlie.ID, "five-whys")
	require.NotNil(t, fw)
	assert.False(t, fw.Pinned, "manual attach must stay detachable even when the role default would pin it")
	assert.Equal(t, "human", fw.GrantedBy)
}

func TestDetachPinnedDefaultRejectedViaEngine(t *testing.T) {
	eng := startSeededEngine(t)
	diana := agentByName(t, eng, "Diana Zhang")

	err := eng.SkillRegistry.DetachSkill(context.Background(), diana.ID, "divergent-thinking")
	require.ErrorIs(t, err, engine.ErrSkillPinned)
}

// --- WorkspaceDir persistence regression (flagged in commit bdfb2b0) ---

func TestSeedAgentsPersistWorkspaceDir(t *testing.T) {
	eng, _ := newTestEngine(t)
	require.NoError(t, eng.SeedDefaultCorp(context.Background()))

	agents, err := eng.OrgManager.ListAgents(context.Background())
	require.NoError(t, err)
	require.Len(t, agents, 4)
	for _, a := range agents {
		assert.NotEmpty(t, a.WorkspaceDir, "seeded agent %s must persist WorkspaceDir", a.Name)
	}
}

func TestHireAndBootPersistsWorkspaceDir(t *testing.T) {
	eng := startSeededEngine(t)
	ctx := context.Background()

	hired, err := eng.HireAndBoot(ctx, engine.HireRequest{
		Name: "Eve New", Role: "前端工程师", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-5",
	})
	require.NoError(t, err)
	require.NotEmpty(t, hired.WorkspaceDir)

	// Re-read from the repo: the workspace dir must be persisted, otherwise
	// the boot-time skill sync skips this agent on the next restart.
	got, err := eng.OrgManager.GetAgent(ctx, hired.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, got.WorkspaceDir, "HireAndBoot must persist WorkspaceDir")
	assert.Equal(t, hired.WorkspaceDir, got.WorkspaceDir)
}
