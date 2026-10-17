package engine_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// --- Sync external-scan tests (DSN_47 T31, §9.3 hard-delete + audit) ---
//
// These are the first engine tests to wire a REAL ExternalSkillScanner into
// SkillRegistry.Sync (audit m-2): every prior test ran with scanner=nil.

// setupSkillSyncTest builds a SkillRegistry wired like setupSkillRegistryTest,
// but with a real scanner whose claude source points at scanDir.
func setupSkillSyncTest(t *testing.T, scanDir string) (
	*engine.SkillRegistry,
	*repository.SkillRegistryRepo,
	*repository.Agent,
	*repository.AuditLogRepo,
	string,
) {
	t.Helper()
	db, corp := setupChatTestDB(t)
	ctx := context.Background()

	deptRepo := repository.NewDeptRepo(db.DB)
	dept := &repository.Department{CorpID: corp.ID, Name: "Engineering"}
	require.NoError(t, deptRepo.Create(ctx, dept))
	agentRepo := repository.NewAgentRepo(db.DB)
	ag := &repository.Agent{
		CorpID: corp.ID, DeptID: dept.ID, Name: "Sync-IC", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "sonnet", Config: "{}",
	}
	require.NoError(t, agentRepo.Create(ctx, ag))

	orgMgr := engine.NewOrgManager(agentRepo, deptRepo, corp.ID, engine.NewEventBus())
	permMgr := engine.NewPermissionManager(
		repository.NewPermissionPolicyRepo(db.DB), agentRepo, engine.NewEventBus())
	auditLogRepo := repository.NewAuditLogRepo(db.DB)
	audit := engine.NewAuditLogger(auditLogRepo, corp.ID, engine.NewEventBus())

	scanner := config.NewExternalSkillScanner(scanDir)
	skillRepo := repository.NewSkillRegistryRepo(db.DB)
	reg := engine.NewSkillRegistry(skillRepo)
	reg.SetDeps(permMgr, orgMgr, audit, engine.NewWorkspaceManager(t.TempDir()), scanner)
	reg.SetCorpID(corp.ID)
	return reg, skillRepo, ag, auditLogRepo, corp.ID
}

// writeClaudeSkill creates <dir>/<name>/SKILL.md with the YAML frontmatter
// the scanner expects (config/skill_scanner.go parseExternalSkillFile).
func writeClaudeSkill(t *testing.T, dir, name string) {
	t.Helper()
	skillDir := filepath.Join(dir, name)
	require.NoError(t, os.MkdirAll(skillDir, 0o755))
	md := "---\nname: " + name + "\ndescription: test skill " + name + "\n---\n\nBody of " + name + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(md), 0o644))
}

// TestSync_PrunesStaleClaudeSkills verifies the §9.3 diff cleanup: after a
// successful external scan, source='claude' rows whose names are absent from
// the scan result are hard-deleted with cascading grants + role defaults, and
// each deletion is audited as skill.pruned/file_missing. Other sources are
// untouched.
func TestSync_PrunesStaleClaudeSkills(t *testing.T) {
	scanDir := t.TempDir()
	writeClaudeSkill(t, scanDir, "present-skill")
	reg, repo, ag, auditRepo, corpID := setupSkillSyncTest(t, scanDir)
	ctx := context.Background()

	present := &repository.Skill{CorpID: corpID, Name: "present-skill", Source: "claude", Enabled: true}
	stale := &repository.Skill{CorpID: corpID, Name: "gone-skill", Source: "claude", Enabled: true}
	wsSkill := &repository.Skill{CorpID: corpID, Name: "ws-skill", Source: "workspace", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, present))
	require.NoError(t, repo.UpsertSkill(ctx, stale))
	require.NoError(t, repo.UpsertSkill(ctx, wsSkill))

	// Cascading artifacts on the stale skill: an explicit grant and a role default.
	require.NoError(t, repo.GrantAgentSkill(ctx, ag.ID, stale.ID, "system"))
	require.NoError(t, repo.SetRoleDefault(ctx, stale.ID, "IC"))

	require.NoError(t, reg.Sync(ctx, corpID))

	// Present skill survived (and was refreshed by the scan upsert).
	_, err := repo.GetSkillByName(ctx, "present-skill")
	require.NoError(t, err, "scanned claude skill must survive Sync")

	// Stale claude skill is gone.
	_, err = repo.GetSkillByName(ctx, "gone-skill")
	require.Error(t, err, "claude skill missing from the scan result must be pruned")

	// Its grant row cascaded.
	_, err = repo.GetAgentSkillRow(ctx, ag.ID, stale.ID)
	require.ErrorIs(t, err, sql.ErrNoRows, "stale skill's agent grant must cascade on prune")

	// Its role-default row cascaded.
	var roleDefaults int
	require.NoError(t, repo.DB().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM skill_role_defaults WHERE skill_id = ?`, stale.ID).Scan(&roleDefaults))
	assert.Zero(t, roleDefaults, "stale skill's role default must cascade on prune")

	// Other sources are untouched.
	_, err = repo.GetSkillByName(ctx, "ws-skill")
	require.NoError(t, err, "workspace skill must never be pruned by the external diff")

	// Audit: exactly one skill.pruned entry naming the stale skill.
	action := "skill.pruned"
	logs, err := auditRepo.ListByCorpID(ctx, corpID, nil, nil, &action, 10)
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Contains(t, logs[0].Detail, "gone-skill")
	assert.Contains(t, logs[0].Detail, "file_missing")
}

// TestSync_PruneSkippedWhenSourceDirMissing is the C-1 guard test: when the
// configured claude scan directory does not exist, ScanAll reports success
// with an empty set — the prune must NOT run, or a transient path problem
// (unmounted disk, typo) would silently wipe the whole external library.
func TestSync_PruneSkippedWhenSourceDirMissing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	reg, repo, ag, _, corpID := setupSkillSyncTest(t, missing)
	ctx := context.Background()

	kept := &repository.Skill{CorpID: corpID, Name: "keep-me", Source: "claude", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, kept))
	require.NoError(t, repo.GrantAgentSkill(ctx, ag.ID, kept.ID, "system"))

	require.NoError(t, reg.Sync(ctx, corpID))

	skill, err := repo.GetSkillByName(ctx, "keep-me")
	require.NoError(t, err, "claude rows must survive when the scan source dir is missing")
	_, err = repo.GetAgentSkillRow(ctx, ag.ID, skill.ID)
	require.NoError(t, err, "grants must survive when the scan source dir is missing")
}

// TestSync_PruneSkippedWhenScanFails verifies guard 1: a scanner error (here:
// source path points at a regular file, so ReadDir fails with ENOTDIR) skips
// the prune entirely.
func TestSync_PruneSkippedWhenScanFails(t *testing.T) {
	srcFile := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(srcFile, []byte("plain file"), 0o644))
	reg, repo, _, _, corpID := setupSkillSyncTest(t, srcFile)
	ctx := context.Background()

	kept := &repository.Skill{CorpID: corpID, Name: "keep-me-too", Source: "claude", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, kept))

	require.NoError(t, reg.Sync(ctx, corpID))

	_, err := repo.GetSkillByName(ctx, "keep-me-too")
	require.NoError(t, err, "claude rows must survive when the scanner errors")
}
