package repository_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- DSN_47 T26: skill deletion repo methods ---

// TestSkillRegistryRepo_DeleteGrantsBySkillID verifies that
// DeleteGrantsBySkillID removes every agent_skills row referencing the skill
// (including pinned rows — a deleted skill cannot stay pinned) and returns
// the number of removed rows. Other skills' grants are untouched.
func TestSkillRegistryRepo_DeleteGrantsBySkillID(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()

	agentRepo := repository.NewAgentRepo(repo.DB())
	bob := &repository.Agent{CorpID: corp.ID, Name: "Bob", Role: "Dev", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, bob))

	target := insertSkillForTest(t, repo, corp.ID, "target", "claude")
	other := insertSkillForTest(t, repo, corp.ID, "other", "workspace")
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, target.ID, "system"))
	require.NoError(t, repo.GrantAgentSkillPinned(ctx, bob.ID, target.ID, "builtin"))
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, other.ID, "system"))

	n, err := repo.DeleteGrantsBySkillID(ctx, target.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), n, "both grants (plain + pinned) must be counted and removed")

	var cnt int
	require.NoError(t, repo.DB().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agent_skills WHERE skill_id = ?`, target.ID).Scan(&cnt))
	assert.Equal(t, 0, cnt, "no agent_skills rows may reference the deleted skill")

	// Other skills' grants survive.
	otherGranted, err := repo.IsGranted(ctx, agent.ID, "other")
	require.NoError(t, err)
	assert.True(t, otherGranted, "grants of other skills must be untouched")

	// Idempotent: deleting again returns 0, no error.
	n, err = repo.DeleteGrantsBySkillID(ctx, target.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), n)
}

// TestSkillRegistryRepo_DeleteSkill verifies DeleteSkill removes the skills
// row itself, is idempotent for unknown ids, and that deleting without
// cascading grants first would hit the FK (agent_skills references skills).
func TestSkillRegistryRepo_DeleteSkill(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := insertSkillForTest(t, repo, corp.ID, "deleteme", "claude")
	require.NoError(t, repo.DeleteSkill(ctx, skill.ID))

	_, err := repo.GetSkillByID(ctx, skill.ID)
	require.Error(t, err)

	// Idempotent: unknown id, no error.
	require.NoError(t, repo.DeleteSkill(ctx, "no-such-id"))

	// FK path: deleting a skill that still has an agent_skills row fails
	// with a FOREIGN KEY constraint error (foreign_keys=ON).
	agentRepo := repository.NewAgentRepo(repo.DB())
	agent := &repository.Agent{CorpID: corp.ID, Name: "FKAgent", Role: "Dev", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, agent))
	guarded := insertSkillForTest(t, repo, corp.ID, "guarded", "claude")
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, guarded.ID, "system"))
	err = repo.DeleteSkill(ctx, guarded.ID)
	require.Error(t, err, "direct delete with live agent_skills rows must hit the FK constraint")
}

// TestSkillRegistryRepo_DeleteRoleDefaultsBySkillID verifies that
// DeleteRoleDefaultsBySkillID removes skill_role_defaults rows referencing
// the skill (the FK to skills(id) has no cascade, so this must run before
// DeleteSkill) and that a skill with a live role-default row cannot be
// deleted until the defaults are cleared.
func TestSkillRegistryRepo_DeleteRoleDefaultsBySkillID(t *testing.T) {
	repo, corp, _ := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := insertSkillForTest(t, repo, corp.ID, "role-defaulted", "claude")
	require.NoError(t, repo.SetRoleDefault(ctx, skill.ID, "IC"))
	require.NoError(t, repo.SetRoleDefault(ctx, skill.ID, "VP"))

	// FK path: deleting the skill while role defaults reference it fails.
	err := repo.DeleteSkill(ctx, skill.ID)
	require.Error(t, err, "delete with live skill_role_defaults rows must hit the FK constraint")

	// Clear the defaults, then the delete succeeds.
	require.NoError(t, repo.DeleteRoleDefaultsBySkillID(ctx, skill.ID))

	var cnt int
	require.NoError(t, repo.DB().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM skill_role_defaults WHERE skill_id = ?`, skill.ID).Scan(&cnt))
	assert.Equal(t, 0, cnt, "role-default rows must be gone")

	require.NoError(t, repo.DeleteSkill(ctx, skill.ID))
	_, err = repo.GetSkillByID(ctx, skill.ID)
	require.Error(t, err)

	// Idempotent: unknown id, no error.
	require.NoError(t, repo.DeleteRoleDefaultsBySkillID(ctx, "no-such-id"))
}

// TestSkillRegistryRepo_DeleteSkill_FullCascade verifies the full deletion
// order contract from the engine layer: grants → role defaults → skill row.
func TestSkillRegistryRepo_DeleteSkill_FullCascade(t *testing.T) {
	repo, corp, agent := setupSkillRepoTest(t)
	ctx := context.Background()

	skill := insertSkillForTest(t, repo, corp.ID, "cascade-me", "claude")
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, skill.ID, "human"))
	require.NoError(t, repo.SetRoleDefault(ctx, skill.ID, "IC"))

	_, err := repo.DeleteGrantsBySkillID(ctx, skill.ID)
	require.NoError(t, err)
	require.NoError(t, repo.DeleteRoleDefaultsBySkillID(ctx, skill.ID))
	require.NoError(t, repo.DeleteSkill(ctx, skill.ID))

	// Nothing references the skill anymore.
	for _, q := range []string{
		`SELECT COUNT(*) FROM skills WHERE id = ?`,
		`SELECT COUNT(*) FROM agent_skills WHERE skill_id = ?`,
		`SELECT COUNT(*) FROM skill_role_defaults WHERE skill_id = ?`,
	} {
		var cnt int
		require.NoError(t, repo.DB().QueryRowContext(ctx, q, skill.ID).Scan(&cnt))
		assert.Equal(t, 0, cnt)
	}
}
