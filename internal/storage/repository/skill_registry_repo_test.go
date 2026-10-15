package repository_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupSkillRepoTest creates a test DB with a corp and an agent, returning
// the repo, corp, and agent for use in skill registry tests.
func setupSkillRepoTest(t *testing.T) (*repository.SkillRegistryRepo, *repository.Corp, *repository.Agent) {
	t.Helper()
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "SkillCorp", Mission: "Testing skills", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	agentRepo := repository.NewAgentRepo(db.DB)
	agent := &repository.Agent{
		CorpID:   corp.ID,
		Name:     "Alice",
		Role:     "Engineer",
		Level:    "IC",
		Provider: "langchain",
		Model:    "sonnet",
		Config:   "{}",
	}
	require.NoError(t, agentRepo.Create(ctx, agent))

	repo := repository.NewSkillRegistryRepo(db.DB)
	return repo, corp, agent
}

func TestSkillRegistryRepo_UpsertSkill_Insert(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := &repository.Skill{
		CorpID:      corp.ID,
		Name:        "golang",
		Source:      "workspace",
		Description: "Go best practices",
		FilePath:    "/tmp/skills/golang.md",
		Enabled:     true,
		ContentHash: "abc123",
	}
	require.NoError(t, repo.UpsertSkill(ctx, skill))
	assert.NotEmpty(t, skill.ID)

	got, err := repo.GetSkillByName(ctx, "golang")
	require.NoError(t, err)
	assert.Equal(t, "golang", got.Name)
	assert.Equal(t, "workspace", got.Source)
	assert.Equal(t, "Go best practices", got.Description)
	assert.True(t, got.Enabled)
	assert.Equal(t, "abc123", got.ContentHash)
}

func TestSkillRegistryRepo_UpsertSkill_UpdateOnConflict(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	// First insert.
	s1 := &repository.Skill{
		CorpID:      corp.ID,
		Name:        "testing",
		Source:      "workspace",
		Description: "v1",
		ContentHash: "hash1",
		Enabled:     true,
	}
	require.NoError(t, repo.UpsertSkill(ctx, s1))

	// Upsert with same (corp_id, name, source) but updated fields.
	s2 := &repository.Skill{
		CorpID:      corp.ID,
		Name:        "testing",
		Source:      "workspace",
		Description: "v2 updated",
		ContentHash: "hash2",
		Enabled:     true,
	}
	require.NoError(t, repo.UpsertSkill(ctx, s2))

	got, err := repo.GetSkillByName(ctx, "testing")
	require.NoError(t, err)
	assert.Equal(t, "v2 updated", got.Description)
	assert.Equal(t, "hash2", got.ContentHash)
	// ID should remain the same (conflict on corp_id+name+source preserves row).
	assert.Equal(t, s1.ID, got.ID)
}

func TestSkillRegistryRepo_UpsertSkill_DifferentSourceNotConflict(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	ws := &repository.Skill{CorpID: corp.ID, Name: "design", Source: "workspace", Enabled: true}
	cl := &repository.Skill{CorpID: corp.ID, Name: "design", Source: "claude", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, ws))
	require.NoError(t, repo.UpsertSkill(ctx, cl))

	// Both should exist (UNIQUE is on corp_id+name+source).
	all, err := repo.ListAll(ctx)
	require.NoError(t, err)
	count := 0
	for _, s := range all {
		if s.Name == "design" {
			count++
		}
	}
	assert.Equal(t, 2, count)
}

func TestSkillRegistryRepo_GetSkillByName_NotFound(t *testing.T) {
	repo, _, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	_, err := repo.GetSkillByName(ctx, "nonexistent")
	assert.Error(t, err)
}

func TestSkillRegistryRepo_GetSkillByID(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := &repository.Skill{
		CorpID: corp.ID, Name: "byid", Source: "workspace",
		Enabled: true, Description: "test",
	}
	require.NoError(t, repo.UpsertSkill(ctx, skill))

	got, err := repo.GetSkillByID(ctx, skill.ID)
	require.NoError(t, err)
	assert.Equal(t, "byid", got.Name)
}

func TestSkillRegistryRepo_SetEnabled(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := &repository.Skill{CorpID: corp.ID, Name: "toggle", Source: "workspace", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, skill))

	// Disable.
	require.NoError(t, repo.SetEnabled(ctx, skill.ID, false))
	got, err := repo.GetSkillByID(ctx, skill.ID)
	require.NoError(t, err)
	assert.False(t, got.Enabled)

	// GetSkillByName only returns enabled skills → should not find it.
	_, err = repo.GetSkillByName(ctx, "toggle")
	assert.Error(t, err)

	// Re-enable.
	require.NoError(t, repo.SetEnabled(ctx, skill.ID, true))
	got, err = repo.GetSkillByName(ctx, "toggle")
	require.NoError(t, err)
	assert.True(t, got.Enabled)
}

func TestSkillRegistryRepo_GrantAgentSkill_Idempotent(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := &repository.Skill{CorpID: corp.ID, Name: "granted", Source: "workspace", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, skill))

	// First grant.
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, skill.ID, "system"))
	// Second grant (same agent+skill) should be a no-op.
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, skill.ID, "system"))

	// IsGranted should return true.
	granted, err := repo.IsGranted(ctx, agent.ID, "granted")
	require.NoError(t, err)
	assert.True(t, granted)
}

func TestSkillRegistryRepo_RevokeAgentSkill(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := &repository.Skill{CorpID: corp.ID, Name: "revokable", Source: "workspace", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, skill))
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, skill.ID, "system"))

	granted, err := repo.IsGranted(ctx, agent.ID, "revokable")
	require.NoError(t, err)
	assert.True(t, granted)

	require.NoError(t, repo.RevokeAgentSkill(ctx, agent.ID, skill.ID))

	granted, err = repo.IsGranted(ctx, agent.ID, "revokable")
	require.NoError(t, err)
	assert.False(t, granted)
}

func TestSkillRegistryRepo_SetRoleDefault(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := &repository.Skill{CorpID: corp.ID, Name: "role-default", Source: "workspace", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, skill))

	// Set role default for IC level.
	require.NoError(t, repo.SetRoleDefault(ctx, skill.ID, "IC"))
	// Idempotent (UNIQUE constraint on skill_id+org_level).
	require.NoError(t, repo.SetRoleDefault(ctx, skill.ID, "IC"))
}

func TestSkillRegistryRepo_IsGranted_ExplicitGrant(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := &repository.Skill{CorpID: corp.ID, Name: "explicit", Source: "workspace", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, skill))

	// Before grant: not granted.
	granted, err := repo.IsGranted(ctx, agent.ID, "explicit")
	require.NoError(t, err)
	assert.False(t, granted)

	// After grant: granted.
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, skill.ID, "migration"))
	granted, err = repo.IsGranted(ctx, agent.ID, "explicit")
	require.NoError(t, err)
	assert.True(t, granted)
}

func TestSkillRegistryRepo_IsGranted_RoleDefault(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "RoleCorp", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	agentRepo := repository.NewAgentRepo(db.DB)
	// IC agent.
	icAgent := &repository.Agent{
		CorpID: corp.ID, Name: "IC-Alice", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
	}
	require.NoError(t, agentRepo.Create(ctx, icAgent))

	repo := repository.NewSkillRegistryRepo(db.DB)
	skill := &repository.Skill{CorpID: corp.ID, Name: "role-test", Source: "workspace", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, skill))

	// Before role default: not granted.
	granted, err := repo.IsGranted(ctx, icAgent.ID, "role-test")
	require.NoError(t, err)
	assert.False(t, granted)

	// Set role default for IC.
	require.NoError(t, repo.SetRoleDefault(ctx, skill.ID, "IC"))

	// Now IC agent is granted via role default.
	granted, err = repo.IsGranted(ctx, icAgent.ID, "role-test")
	require.NoError(t, err)
	assert.True(t, granted)

	// VP agent is NOT granted (only IC role default set).
	vpAgent := &repository.Agent{
		CorpID: corp.ID, Name: "VP-Bob", Role: "VP", Level: "VP",
		Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
	}
	require.NoError(t, agentRepo.Create(ctx, vpAgent))
	granted, err = repo.IsGranted(ctx, vpAgent.ID, "role-test")
	require.NoError(t, err)
	assert.False(t, granted)
}

func TestSkillRegistryRepo_IsGranted_DisabledSkillNotGranted(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := &repository.Skill{CorpID: corp.ID, Name: "disabled", Source: "workspace", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, skill))
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, skill.ID, "system"))

	// Granted while enabled.
	granted, _ := repo.IsGranted(ctx, agent.ID, "disabled")
	assert.True(t, granted)

	// Disable: no longer granted.
	require.NoError(t, repo.SetEnabled(ctx, skill.ID, false))
	granted, _ = repo.IsGranted(ctx, agent.ID, "disabled")
	assert.False(t, granted)
}

func TestSkillRegistryRepo_ListGranted(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "ListCorp", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	agentRepo := repository.NewAgentRepo(db.DB)
	ag := &repository.Agent{
		CorpID: corp.ID, Name: "ListAgent", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
	}
	require.NoError(t, agentRepo.Create(ctx, ag))

	repo := repository.NewSkillRegistryRepo(db.DB)

	// Create three skills.
	s1 := &repository.Skill{CorpID: corp.ID, Name: "alpha", Source: "workspace", Enabled: true, Description: "A"}
	s2 := &repository.Skill{CorpID: corp.ID, Name: "beta", Source: "workspace", Enabled: true, Description: "B"}
	s3 := &repository.Skill{CorpID: corp.ID, Name: "gamma", Source: "workspace", Enabled: true, Description: "G"}
	require.NoError(t, repo.UpsertSkill(ctx, s1))
	require.NoError(t, repo.UpsertSkill(ctx, s2))
	require.NoError(t, repo.UpsertSkill(ctx, s3))

	// Explicitly grant alpha; role-default beta for IC.
	require.NoError(t, repo.GrantAgentSkill(ctx, ag.ID, s1.ID, "system"))
	require.NoError(t, repo.SetRoleDefault(ctx, s2.ID, "IC"))

	// gamma is neither explicitly granted nor role-defaulted.
	granted, err := repo.ListGranted(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, granted, 2)

	names := make(map[string]bool)
	for _, s := range granted {
		names[s.Name] = true
	}
	assert.True(t, names["alpha"])
	assert.True(t, names["beta"])
	assert.False(t, names["gamma"])
}

func TestSkillRegistryRepo_GetContentHash(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := &repository.Skill{
		CorpID: corp.ID, Name: "hashed", Source: "workspace", Enabled: true,
		ContentHash: "deadbeef",
	}
	require.NoError(t, repo.UpsertSkill(ctx, skill))

	hash, err := repo.GetContentHash(ctx, "hashed")
	require.NoError(t, err)
	assert.Equal(t, "deadbeef", hash)

	// Non-existent skill returns empty hash, no error.
	hash, err = repo.GetContentHash(ctx, "nope")
	require.NoError(t, err)
	assert.Empty(t, hash)
}

func TestSkillRegistryRepo_ListAll(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	require.NoError(t, repo.UpsertSkill(ctx, &repository.Skill{CorpID: corp.ID, Name: "x", Source: "workspace", Enabled: true}))
	require.NoError(t, repo.UpsertSkill(ctx, &repository.Skill{CorpID: corp.ID, Name: "y", Source: "claude", Enabled: false}))

	all, err := repo.ListAll(ctx)
	require.NoError(t, err)
	// At least 2 (might have more from other tests in same DB, but we use a fresh DB per test).
	assert.GreaterOrEqual(t, len(all), 2)
}

// TestSkillRegistryRepo_DeleteGrantsByGrantedBy verifies that
// DeleteGrantsByGrantedBy removes only the agent_skills rows matching the
// given granted_by, leaving grants with other granted_by values intact. This
// is the DSN_33 §8 simplified sync contract: system/migration grants are
// cleared and rebuilt while runtime manual grants (granted_by=<agentID>) are
// preserved.
func TestSkillRegistryRepo_DeleteGrantsByGrantedBy(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()

	// Two skills: one with a system grant (to be cleared), one with a runtime
	// manual grant (granted_by=<agentID>, to be preserved).
	sysSkill := &repository.Skill{CorpID: corp.ID, Name: "sys-granted", Source: "workspace", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, sysSkill))
	manualSkill := &repository.Skill{CorpID: corp.ID, Name: "manual-granted", Source: "claude", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, manualSkill))

	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, sysSkill.ID, "system"))
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, manualSkill.ID, agent.ID))

	// Sanity: both granted before deletion.
	sysGranted, err := repo.IsGranted(ctx, agent.ID, "sys-granted")
	require.NoError(t, err)
	require.True(t, sysGranted)
	manualGranted, err := repo.IsGranted(ctx, agent.ID, "manual-granted")
	require.NoError(t, err)
	require.True(t, manualGranted)

	// Delete all system grants.
	require.NoError(t, repo.DeleteGrantsByGrantedBy(ctx, "system"))

	// system grant removed, manual grant preserved.
	sysGranted, err = repo.IsGranted(ctx, agent.ID, "sys-granted")
	require.NoError(t, err)
	assert.False(t, sysGranted, "system grant must be removed by DeleteGrantsByGrantedBy('system')")
	manualGranted, err = repo.IsGranted(ctx, agent.ID, "manual-granted")
	require.NoError(t, err)
	assert.True(t, manualGranted, "runtime manual grant (granted_by=agentID) must survive")

	// Idempotent: deleting again is a no-op (no error, manual still there).
	require.NoError(t, repo.DeleteGrantsByGrantedBy(ctx, "system"))
	manualGranted, err = repo.IsGranted(ctx, agent.ID, "manual-granted")
	require.NoError(t, err)
	assert.True(t, manualGranted, "idempotent delete must not affect manual grants")

	// Legacy migration value also clearable without touching manual grant.
	require.NoError(t, repo.DeleteGrantsByGrantedBy(ctx, "migration"))
	manualGranted, err = repo.IsGranted(ctx, agent.ID, "manual-granted")
	require.NoError(t, err)
	assert.True(t, manualGranted, "deleting migration grants must not affect manual grants")
}

// TestSkillRegistryRepo_DeleteGrantsByAgentAndGrantedBy verifies that
// DeleteGrantsByAgentAndGrantedBy removes only the system grants for a single
// agent, preserving that agent's manual grants and leaving every other agent's
// grants untouched. This is the per-agent re-authorize contract: a settings
// update on one agent must not disturb another agent's grants (unlike the
// global DeleteGrantsByGrantedBy used at startup).
func TestSkillRegistryRepo_DeleteGrantsByAgentAndGrantedBy(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "PerAgentGrantCorp", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	agentRepo := repository.NewAgentRepo(db.DB)
	alice := &repository.Agent{
		CorpID: corp.ID, Name: "Alice", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
	}
	require.NoError(t, agentRepo.Create(ctx, alice))
	bob := &repository.Agent{
		CorpID: corp.ID, Name: "Bob", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
	}
	require.NoError(t, agentRepo.Create(ctx, bob))

	repo := repository.NewSkillRegistryRepo(db.DB)

	// Skills: alice-only system, alice-only manual, bob-only system, shared
	// (system grant on BOTH agents — deleting Alice's must spare Bob's).
	aliceSys := &repository.Skill{CorpID: corp.ID, Name: "alice-sys", Source: "workspace", Enabled: true}
	aliceManual := &repository.Skill{CorpID: corp.ID, Name: "alice-manual", Source: "claude", Enabled: true}
	bobSys := &repository.Skill{CorpID: corp.ID, Name: "bob-sys", Source: "workspace", Enabled: true}
	shared := &repository.Skill{CorpID: corp.ID, Name: "shared", Source: "workspace", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, aliceSys))
	require.NoError(t, repo.UpsertSkill(ctx, aliceManual))
	require.NoError(t, repo.UpsertSkill(ctx, bobSys))
	require.NoError(t, repo.UpsertSkill(ctx, shared))

	// Alice: system (clear), manual (keep), shared system (clear).
	require.NoError(t, repo.GrantAgentSkill(ctx, alice.ID, aliceSys.ID, "system"))
	require.NoError(t, repo.GrantAgentSkill(ctx, alice.ID, aliceManual.ID, alice.ID))
	require.NoError(t, repo.GrantAgentSkill(ctx, alice.ID, shared.ID, "system"))
	// Bob: system (keep), shared system (keep).
	require.NoError(t, repo.GrantAgentSkill(ctx, bob.ID, bobSys.ID, "system"))
	require.NoError(t, repo.GrantAgentSkill(ctx, bob.ID, shared.ID, "system"))

	// Sanity: all granted before deletion.
	assertGranted := func(t *testing.T, agentID, skill string, want bool) {
		t.Helper()
		got, err := repo.IsGranted(ctx, agentID, skill)
		require.NoError(t, err)
		assert.Equalf(t, want, got, "agent %s skill %q: want granted=%v", agentID, skill, want)
	}
	assertGranted(t, alice.ID, "alice-sys", true)
	assertGranted(t, alice.ID, "alice-manual", true)
	assertGranted(t, alice.ID, "shared", true)
	assertGranted(t, bob.ID, "bob-sys", true)
	assertGranted(t, bob.ID, "shared", true)

	// Delete only Alice's system grants.
	require.NoError(t, repo.DeleteGrantsByAgentAndGrantedBy(ctx, alice.ID, "system"))

	// Alice: system grants gone, manual grant preserved.
	assertGranted(t, alice.ID, "alice-sys", false)
	assertGranted(t, alice.ID, "alice-manual", true)
	assertGranted(t, alice.ID, "shared", false)

	// Bob: completely unaffected — the per-agent delete must NOT act globally.
	assertGranted(t, bob.ID, "bob-sys", true)
	assertGranted(t, bob.ID, "shared", true)

	// Idempotent: deleting again is a no-op (no error, nothing changes).
	require.NoError(t, repo.DeleteGrantsByAgentAndGrantedBy(ctx, alice.ID, "system"))
	assertGranted(t, alice.ID, "alice-manual", true)
	assertGranted(t, bob.ID, "bob-sys", true)

	// Deleting Alice's manual grants (granted_by=agentID) clears them while
	// still sparing Bob.
	require.NoError(t, repo.DeleteGrantsByAgentAndGrantedBy(ctx, alice.ID, alice.ID))
	assertGranted(t, alice.ID, "alice-manual", false)
	assertGranted(t, bob.ID, "bob-sys", true)
}

// --- DSN_39: pinned grants, attachments, counts, source priority ---

// insertSkillForTest upserts a skill and returns it.
func insertSkillForTest(t *testing.T, repo *repository.SkillRegistryRepo, corpID, name, source string) *repository.Skill {
	t.Helper()
	s := &repository.Skill{CorpID: corpID, Name: name, Source: source, Description: "d-" + name, Enabled: true}
	require.NoError(t, repo.UpsertSkill(context.Background(), s))
	return s
}

func TestSkillRegistryRepo_GrantPinnedFreshRow(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()
	skill := insertSkillForTest(t, repo, corp.ID, "divergent-thinking", "bundled")

	require.NoError(t, repo.GrantAgentSkillPinned(ctx, agent.ID, skill.ID, "builtin"))

	row, err := repo.GetAgentSkillRow(ctx, agent.ID, skill.ID)
	require.NoError(t, err)
	assert.True(t, row.Pinned)
	assert.Equal(t, "builtin", row.GrantedBy)

	// Idempotent: a second pinned grant must not duplicate the row.
	require.NoError(t, repo.GrantAgentSkillPinned(ctx, agent.ID, skill.ID, "builtin"))
	var cnt int
	require.NoError(t, repo.DB().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agent_skills WHERE agent_id = ? AND skill_id = ?`, agent.ID, skill.ID).Scan(&cnt))
	assert.Equal(t, 1, cnt)
}

func TestSkillRegistryRepo_GrantPinnedConflictKeepsExistingRow(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()
	skill := insertSkillForTest(t, repo, corp.ID, "five-whys", "bundled")

	// Existing manual attach must never be upgraded into a locked default.
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, skill.ID, "human"))
	require.NoError(t, repo.GrantAgentSkillPinned(ctx, agent.ID, skill.ID, "builtin"))

	row, err := repo.GetAgentSkillRow(ctx, agent.ID, skill.ID)
	require.NoError(t, err)
	assert.False(t, row.Pinned, "manual grant must not be upgraded to pinned")
	assert.Equal(t, "human", row.GrantedBy)
}

func TestSkillRegistryRepo_GetAgentSkillRowNotFound(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	skill := insertSkillForTest(t, repo, corp.ID, "x", "workspace")
	_, err := repo.GetAgentSkillRow(context.Background(), agent.ID, skill.ID)
	require.Error(t, err)
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestSkillRegistryRepo_GetSkillByNamePriority(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()
	insertSkillForTest(t, repo, corp.ID, "plan", "bundled")
	insertSkillForTest(t, repo, corp.ID, "plan", "claude")
	insertSkillForTest(t, repo, corp.ID, "plan", "workspace")

	got, err := repo.GetSkillByName(ctx, "plan")
	require.NoError(t, err)
	assert.Equal(t, "workspace", got.Source, "workspace must shadow claude and bundled")

	// Drop the workspace row → claude wins next.
	_, err = repo.DB().ExecContext(ctx, `DELETE FROM skills WHERE source = 'workspace' AND name = 'plan'`)
	require.NoError(t, err)
	got, err = repo.GetSkillByName(ctx, "plan")
	require.NoError(t, err)
	assert.Equal(t, "claude", got.Source, "claude must shadow bundled")
}

func TestSkillRegistryRepo_ListAgentSkillAttachments(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()
	pinned := insertSkillForTest(t, repo, corp.ID, "structured-breakdown", "bundled")
	manual := insertSkillForTest(t, repo, corp.ID, "code-review", "claude")
	insertSkillForTest(t, repo, corp.ID, "orphan", "workspace") // not attached

	require.NoError(t, repo.GrantAgentSkillPinned(ctx, agent.ID, pinned.ID, "builtin"))
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, manual.ID, "human"))

	atts, err := repo.ListAgentSkillAttachments(ctx, agent.ID)
	require.NoError(t, err)
	require.Len(t, atts, 2)
	// Ordered by name.
	assert.Equal(t, "code-review", atts[0].Name)
	assert.False(t, atts[0].Pinned)
	assert.Equal(t, "human", atts[0].GrantedBy)
	assert.Equal(t, "claude", atts[0].Source)
	assert.Equal(t, "structured-breakdown", atts[1].Name)
	assert.True(t, atts[1].Pinned)
	assert.Equal(t, "builtin", atts[1].GrantedBy)
}

func TestSkillRegistryRepo_CountGrantsByAgentIDs(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()

	agentRepo := repository.NewAgentRepo(repo.DB())
	other := &repository.Agent{CorpID: corp.ID, Name: "Bob", Role: "Engineer", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, other))

	s1 := insertSkillForTest(t, repo, corp.ID, "s1", "bundled")
	s2 := insertSkillForTest(t, repo, corp.ID, "s2", "bundled")
	require.NoError(t, repo.GrantAgentSkillPinned(ctx, agent.ID, s1.ID, "builtin"))
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, s2.ID, "human"))

	counts, err := repo.CountGrantsByAgentIDs(ctx, []string{agent.ID, other.ID, "ghost"})
	require.NoError(t, err)
	assert.Equal(t, 2, counts[agent.ID])
	assert.Equal(t, 0, counts[other.ID], "missing ids default to 0 via map access")
	assert.Equal(t, 0, counts["ghost"])

	empty, err := repo.CountGrantsByAgentIDs(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, empty)
}
