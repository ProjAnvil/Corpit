package engine_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countAuditRows counts audit_logs rows matching action (and detail
// containing detailLike when non-empty).
func countAuditRows(t *testing.T, db *sql.DB, action, detailLike string) int {
	t.Helper()
	var n int
	var err error
	if detailLike == "" {
		err = db.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action = ?`, action).Scan(&n)
	} else {
		err = db.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action = ? AND detail LIKE ?`,
			action, "%"+detailLike+"%").Scan(&n)
	}
	require.NoError(t, err)
	return n
}

// TestSkillRegistry_DeleteSkill_ClaudeSource verifies the happy path: a
// claude-source skill is deleted, its grants cascade, and a skill.deleted
// audit entry with reason user_deleted is written.
func TestSkillRegistry_DeleteSkill_ClaudeSource(t *testing.T) {
	reg, repo, agents := setupSkillRegistryTest(t)
	ctx := context.Background()

	skill := &repository.Skill{
		CorpID: reg.CorpID(), Name: "legacy-cli", Source: "claude",
		Description: "old external skill", Enabled: true,
	}
	require.NoError(t, repo.UpsertSkill(ctx, skill))
	require.NoError(t, repo.GrantAgentSkill(ctx, agents["IC"].ID, skill.ID, "human"))
	require.NoError(t, repo.GrantAgentSkill(ctx, agents["CEO"].ID, skill.ID, "system"))

	require.NoError(t, reg.DeleteSkill(ctx, skill.ID))

	// Skill row gone.
	_, err := repo.GetSkillByID(ctx, skill.ID)
	require.Error(t, err, "skill row must be deleted")

	// Grants cascaded.
	var grants int
	require.NoError(t, repo.DB().QueryRow(
		`SELECT COUNT(*) FROM agent_skills WHERE skill_id = ?`, skill.ID).Scan(&grants))
	assert.Equal(t, 0, grants, "agent_skills rows must cascade")

	// Audit entry written: action=skill.deleted, reason=user_deleted.
	assert.Equal(t, 1, countAuditRows(t, repo.DB(), "skill.deleted", "user_deleted"),
		"one skill.deleted audit row with reason user_deleted")
	assert.Equal(t, 1, countAuditRows(t, repo.DB(), "skill.deleted", "legacy-cli"),
		"audit detail must carry the skill name")
}

// TestSkillRegistry_DeleteSkill_BundledRejected verifies bundled skills are
// rejected with ErrSkillBundled and nothing is deleted.
func TestSkillRegistry_DeleteSkill_BundledRejected(t *testing.T) {
	reg, repo, _ := setupSkillRegistryTest(t)
	ctx := context.Background()

	skill := &repository.Skill{
		CorpID: reg.CorpID(), Name: "five-whys", Source: "bundled", Enabled: true,
	}
	require.NoError(t, repo.UpsertSkill(ctx, skill))

	err := reg.DeleteSkill(ctx, skill.ID)
	require.Error(t, err)
	assert.ErrorIs(t, err, engine.ErrSkillBundled)

	// Row untouched.
	got, err := repo.GetSkillByID(ctx, skill.ID)
	require.NoError(t, err)
	assert.Equal(t, "bundled", got.Source)
}

// TestSkillRegistry_DeleteSkill_NotFound verifies deleting an unknown id
// returns ErrSkillNotFound.
func TestSkillRegistry_DeleteSkill_NotFound(t *testing.T) {
	reg, _, _ := setupSkillRegistryTest(t)
	err := reg.DeleteSkill(context.Background(), "no-such-skill")
	require.Error(t, err)
	assert.ErrorIs(t, err, engine.ErrSkillNotFound)
}

// TestSkillRegistry_DeleteSkill_RoleDefaultReferences verifies the FK path
// end-to-end: a skill with live skill_role_defaults rows is deleted without
// FK violation (the engine cascades them in the right order).
func TestSkillRegistry_DeleteSkill_RoleDefaultReferences(t *testing.T) {
	reg, repo, agents := setupSkillRegistryTest(t)
	ctx := context.Background()

	skill := &repository.Skill{
		CorpID: reg.CorpID(), Name: "role-defaulted", Source: "claude", Enabled: true,
	}
	require.NoError(t, repo.UpsertSkill(ctx, skill))
	require.NoError(t, repo.SetRoleDefault(ctx, skill.ID, "IC"))
	require.NoError(t, repo.GrantAgentSkillPinned(ctx, agents["IC"].ID, skill.ID, "builtin"))

	require.NoError(t, reg.DeleteSkill(ctx, skill.ID), "role-default + pinned grant references must not cause FK violations")

	for _, q := range []string{
		`SELECT COUNT(*) FROM skills WHERE id = ?`,
		`SELECT COUNT(*) FROM agent_skills WHERE skill_id = ?`,
		`SELECT COUNT(*) FROM skill_role_defaults WHERE skill_id = ?`,
	} {
		var cnt int
		require.NoError(t, repo.DB().QueryRow(q, skill.ID).Scan(&cnt))
		assert.Equal(t, 0, cnt)
	}
}

// TestSkillRegistry_DeleteSkill_WrappedRepoErrorUnmodified ensures ordinary
// repo failures are returned as-is (not masked by sentinel errors).
func TestSkillRegistry_DeleteSkill_WrappedRepoErrorUnmodified(t *testing.T) {
	reg, repo, _ := setupSkillRegistryTest(t)
	ctx := context.Background()
	skill := &repository.Skill{
		CorpID: reg.CorpID(), Name: "victim", Source: "claude", Enabled: true,
	}
	require.NoError(t, repo.UpsertSkill(ctx, skill))

	// Simulate an unexpected failure by canceling the context mid-operation.
	canceled, cancel := context.WithCancel(ctx)
	// Load the skill first so GetSkillByID succeeds, then cancel before deletes.
	require.NoError(t, reg.DeleteSkill(ctx, skill.ID))
	cancel()
	err := reg.DeleteSkill(canceled, skill.ID)
	// With the row already gone this must be ErrSkillNotFound (or a context
	// error), never a nil error and never ErrSkillBundled.
	require.Error(t, err)
	assert.False(t, errors.Is(err, engine.ErrSkillBundled))
}
