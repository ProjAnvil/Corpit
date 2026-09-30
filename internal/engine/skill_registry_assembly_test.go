package engine

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/skills"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- DSN_39 §5: bundled sync, ReadContent branch, Attach/Detach ---

func TestSyncUpsertsBundledSkills(t *testing.T) {
	_, sr := ccSkillEnv(t)
	ctx := context.Background()

	require.NoError(t, sr.Sync(ctx, sr.CorpID()))

	got, err := sr.repo.GetSkillByName(ctx, "divergent-thinking")
	require.NoError(t, err, "bundled skill must be registered by Sync")
	assert.Equal(t, "bundled", got.Source)
	assert.Equal(t, skills.VirtualPath("divergent-thinking"), got.FilePath)
	assert.NotEmpty(t, got.Description)
	assert.True(t, got.Enabled)
}

func TestSyncBundledIdempotent(t *testing.T) {
	_, sr := ccSkillEnv(t)
	ctx := context.Background()

	require.NoError(t, sr.Sync(ctx, sr.CorpID()))
	require.NoError(t, sr.Sync(ctx, sr.CorpID()))

	var cnt int
	require.NoError(t, sr.repo.DB().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM skills WHERE source='bundled'`).Scan(&cnt))
	assert.Equal(t, 4, cnt, "repeated Sync must not duplicate bundled rows")
}

func TestReadContentBundled(t *testing.T) {
	_, sr := ccSkillEnv(t)
	ctx := context.Background()
	require.NoError(t, sr.Sync(ctx, sr.CorpID()))

	content, err := sr.ReadContent(ctx, "five-whys", "")
	require.NoError(t, err)
	assert.Contains(t, content, "name: five-whys", "Level-1 content is the full SKILL.md")

	_, err = sr.ReadContent(ctx, "five-whys", "references/x.md")
	require.Error(t, err, "bundled skills have no Level-2 resources")
}

func TestGetSkillByNameBundledShadowed(t *testing.T) {
	_, sr := ccSkillEnv(t)
	ctx := context.Background()
	require.NoError(t, sr.Sync(ctx, sr.CorpID()))

	// A same-named workspace skill must shadow the bundled one.
	ws := &repository.Skill{
		CorpID: sr.CorpID(), Name: "five-whys", Source: "workspace",
		Description: "local variant", FilePath: "/tmp/five-whys.md", Enabled: true,
	}
	require.NoError(t, sr.repo.UpsertSkill(ctx, ws))

	got, err := sr.repo.GetSkillByName(ctx, "five-whys")
	require.NoError(t, err)
	assert.Equal(t, "workspace", got.Source)
}

func TestAttachDetachFlow(t *testing.T) {
	eng, sr := ccSkillEnv(t)
	ctx := context.Background()
	require.NoError(t, sr.Sync(ctx, sr.CorpID()))
	target := ccCreateAgent(t, eng.DB, sr.CorpID(), "ASM-Target", "R", "IC")

	// Attach.
	require.NoError(t, sr.AttachSkill(ctx, target.ID, "five-whys"))
	atts, err := sr.ListAttachments(ctx, target.ID)
	require.NoError(t, err)
	require.Len(t, atts, 1)
	assert.Equal(t, "five-whys", atts[0].Name)
	assert.False(t, atts[0].Pinned)
	assert.Equal(t, "human", atts[0].GrantedBy)
	assert.Equal(t, "bundled", atts[0].Source)

	// Attach is idempotent.
	require.NoError(t, sr.AttachSkill(ctx, target.ID, "five-whys"))
	atts, err = sr.ListAttachments(ctx, target.ID)
	require.NoError(t, err)
	assert.Len(t, atts, 1)

	// Detach.
	require.NoError(t, sr.DetachSkill(ctx, target.ID, "five-whys"))
	atts, err = sr.ListAttachments(ctx, target.ID)
	require.NoError(t, err)
	assert.Empty(t, atts)

	// Detach again → explicit not-attached error.
	err = sr.DetachSkill(ctx, target.ID, "five-whys")
	require.ErrorIs(t, err, ErrSkillNotAttached)

	// Attach unknown skill.
	err = sr.AttachSkill(ctx, target.ID, "no-such-skill")
	require.Error(t, err)
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestDetachPinnedRejected(t *testing.T) {
	eng, sr := ccSkillEnv(t)
	ctx := context.Background()
	require.NoError(t, sr.Sync(ctx, sr.CorpID()))
	target := ccCreateAgent(t, eng.DB, sr.CorpID(), "ASM-Pin", "R", "IC")

	skill, err := sr.repo.GetSkillByName(ctx, "divergent-thinking")
	require.NoError(t, err)
	require.NoError(t, sr.repo.GrantAgentSkillPinned(ctx, target.ID, skill.ID, "builtin"))

	err = sr.DetachSkill(ctx, target.ID, "divergent-thinking")
	require.ErrorIs(t, err, ErrSkillPinned, "pinned grant must be rejected")

	atts, err := sr.ListAttachments(ctx, target.ID)
	require.NoError(t, err)
	require.Len(t, atts, 1, "pinned row must survive the rejected detach")
	assert.True(t, atts[0].Pinned)
}

func TestDetachSkillUnknownSkillName(t *testing.T) {
	eng, sr := ccSkillEnv(t)
	ctx := context.Background()
	target := ccCreateAgent(t, eng.DB, sr.CorpID(), "ASM-Unk", "R", "IC")
	err := sr.DetachSkill(ctx, target.ID, "ghost")
	require.Error(t, err)
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestRegistryFacadeHelpers(t *testing.T) {
	_, sr := ccSkillEnv(t)
	ctx := context.Background()
	require.NoError(t, sr.Sync(ctx, sr.CorpID()))

	lib, err := sr.Library(ctx)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(lib), 4, "library includes bundled skills")

	sk, err := sr.LookupSkill(ctx, "five-whys")
	require.NoError(t, err)
	assert.Equal(t, "bundled", sk.Source)

	counts, err := sr.CountGrants(ctx, []string{"ghost-agent"})
	require.NoError(t, err)
	assert.Empty(t, counts)
}

var _ = errors.New // keep errors import if assertions change
