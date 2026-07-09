package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// --- Migration test helpers ---

// migrationTestEnv bundles the engine, repo, and filesystem paths needed to
// test the DSN_33 skill migration cleanup.
type migrationTestEnv struct {
	engine    *Engine
	repo      *repository.SkillRegistryRepo
	homeDir   string // CORPIT_HOME redirect
	corpName  string
	corpID    string
	agentRepo *repository.AgentRepo
}

// setupMigrationEngine creates a fully wired Engine in a temp CORPIT_HOME.
// The caller creates workspace dirs and skill files, then calls the migration
// methods on env.engine.
func setupMigrationEngine(t *testing.T) *migrationTestEnv {
	t.Helper()
	ctx := context.Background()

	// Redirect CORPIT_HOME so config.CorpDir resolves under a temp dir.
	homeDir := t.TempDir()
	t.Setenv("CORPIT_HOME", homeDir)

	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "MigrateCorp", Mission: "Test", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))
	eng.SetCorpInfo(corp.Name, corp.Mission)
	eng.SetCorpID(corp.ID)

	// Department
	deptRepo := repository.NewDeptRepo(db.DB)
	dept := &repository.Department{CorpID: corp.ID, Name: "Engineering"}
	require.NoError(t, deptRepo.Create(ctx, dept))

	// Wire managers (normally done in StartWithCorpID).
	eng.OrgManager.SetCorpID(corp.ID)
	eventBus := NewEventBus()
	agentRepo := repository.NewAgentRepo(db.DB)
	eng.PermissionManager = NewPermissionManager(
		repository.NewPermissionPolicyRepo(db.DB), agentRepo, eventBus)
	eng.AuditLogger = NewAuditLogger(
		repository.NewAuditLogRepo(db.DB), corp.ID, eventBus)

	// Wire SkillRegistry.
	eng.SkillRegistry.SetDeps(
		eng.PermissionManager, eng.OrgManager, eng.AuditLogger,
		eng.WorkspaceManager, nil)
	eng.SkillRegistry.SetCorpID(corp.ID)

	return &migrationTestEnv{
		engine:    eng,
		repo:      repository.NewSkillRegistryRepo(db.DB),
		homeDir:   homeDir,
		corpName:  corp.Name,
		corpID:    corp.ID,
		agentRepo: agentRepo,
	}
}

// createAgentWithSkillFile creates an agent and a workspace skills/*.md file
// with the given frontmatter name and body content. Returns the agent and the
// absolute path of the skill file.
func (env *migrationTestEnv) createAgentWithSkillFile(
	t *testing.T, agentName, skillName, bodyContent string,
) (*repository.Agent, string) {
	t.Helper()
	ctx := context.Background()

	wsDir := filepath.Join(env.homeDir, "workspaces", agentName)
	skillsDir := filepath.Join(wsDir, "skills")
	require.NoError(t, os.MkdirAll(skillsDir, 0o755))

	fileContent := "---\nname: " + skillName + "\ndescription: \"test\"\n---\n" + bodyContent
	skillFile := filepath.Join(skillsDir, skillName+".md")
	require.NoError(t, os.WriteFile(skillFile, []byte(fileContent), 0o644))

	ag := &repository.Agent{
		CorpID:       env.corpID,
		Name:         agentName,
		Level:        "IC",
		Provider:     "claude",
		Model:        "sonnet",
		Config:       "{}",
		WorkspaceDir: wsDir,
	}
	require.NoError(t, env.agentRepo.Create(ctx, ag))
	return ag, skillFile
}

// --- HashMatch_BackupAndDelete ---

func TestCleanupLegacySkillFiles_HashMatch_BackupAndDelete(t *testing.T) {
	env := setupMigrationEngine(t)
	ctx := context.Background()

	body := "# Golang\nYou know Go."
	ag, skillFile := env.createAgentWithSkillFile(t, "Alice", "golang", body)

	// Run the full migration pipeline (Sync + grant + cleanup + marker).
	env.engine.runSkillMigration(ctx, env.corpID)

	// Original file must be deleted.
	_, err := os.Stat(skillFile)
	assert.True(t, os.IsNotExist(err), "original skill file must be deleted after successful migration")

	// Backup must exist with the exact original content.
	backupPath := filepath.Join(
		config.CorpDir(env.corpName), skillMigrationBackupDir,
		filepath.Base(ag.Name), "golang.md",
	)
	backupData, err := os.ReadFile(backupPath)
	require.NoError(t, err, "backup file must exist at %s", backupPath)

	// The backup must contain the FULL original file (frontmatter + body),
	// not just the parsed body.
	assert.Contains(t, string(backupData), "# Golang")
	assert.Contains(t, string(backupData), "name: golang")

	// Marker must exist.
	assert.True(t, env.engine.skillCleanupMarkerExists(), "marker file must be written after cleanup")

	// file_path in DB must be repointed to the backup.
	skill, err := env.repo.GetSkillByName(ctx, "golang")
	require.NoError(t, err)
	assert.Equal(t, backupPath, skill.FilePath, "file_path must be repointed to backup location")
}

// --- HashConflict_KeepsOriginal ---

func TestCleanupLegacySkillFiles_HashConflict_KeepsOriginal(t *testing.T) {
	env := setupMigrationEngine(t)
	ctx := context.Background()

	// Alice and Bob both have "golang.md" but with DIFFERENT content.
	// Sync's upsert means the LAST agent processed wins as authoritative.
	_, aliceFile := env.createAgentWithSkillFile(t, "Alice", "golang", "# Alice's Go tips")
	_, bobFile := env.createAgentWithSkillFile(t, "Bob", "golang", "# Bob's different Go content")

	// Run migration — Sync processes agents in list order; whoever is last
	// becomes authoritative. The other agent's file hash won't match.
	env.engine.runSkillMigration(ctx, env.corpID)

	// At least one file must survive (the conflict one).
	// The authoritative one (matching hash) is deleted; the conflicting one stays.
	aliceExists := fileExists(aliceFile)
	bobExists := fileExists(bobFile)

	// Exactly one should be deleted (the hash match) and one kept (the conflict).
	assert.True(t, aliceExists || bobExists,
		"at least one conflicting file must survive (not both deleted)")

	// Both should NOT be deleted — if both hashes match the same DB value
	// (which can't happen since content differs), that would be a bug.
	// Since content differs, one matches and one doesn't.
	dbHash, err := env.repo.GetContentHash(ctx, "golang")
	require.NoError(t, err)

	// The surviving file is the one whose hash doesn't match the DB.
	if aliceExists {
		aliceSF, _ := parseSkillFile(aliceFile)
		assert.NotEqual(t, computeContentHash(aliceSF.Content), dbHash,
			"Alice's surviving file must be a hash conflict")
	}
	if bobExists {
		bobSF, _ := parseSkillFile(bobFile)
		assert.NotEqual(t, computeContentHash(bobSF.Content), dbHash,
			"Bob's surviving file must be a hash conflict")
	}
}

// --- Idempotent_MarkerSkips ---

func TestCleanupLegacySkillFiles_Idempotent_MarkerSkips(t *testing.T) {
	env := setupMigrationEngine(t)
	ctx := context.Background()

	body := "# Golang\nTips."
	_, skillFile := env.createAgentWithSkillFile(t, "Alice", "golang", body)

	// Write the marker FIRST so cleanup is skipped.
	require.NoError(t, env.engine.writeSkillCleanupMarker())
	assert.True(t, env.engine.skillCleanupMarkerExists())

	// Run migration — Sync still runs (idempotent), but cleanup is skipped.
	env.engine.runSkillMigration(ctx, env.corpID)

	// The original file must still exist because cleanup was skipped.
	assert.True(t, fileExists(skillFile),
		"skill file must survive when marker prevents cleanup")
}

// --- IOError_KeepsOriginal ---

func TestCleanupLegacySkillFiles_IOError_KeepsOriginal(t *testing.T) {
	env := setupMigrationEngine(t)
	ctx := context.Background()

	body := "# Golang\nTips."
	ag, skillFile := env.createAgentWithSkillFile(t, "Alice", "golang", body)

	// Pre-create a FILE at the backup directory path so MkdirAll fails.
	agentBackupDir := filepath.Join(
		config.CorpDir(env.corpName), skillMigrationBackupDir,
		filepath.Base(ag.Name),
	)
	require.NoError(t, os.MkdirAll(filepath.Dir(agentBackupDir), 0o755))
	// Write a regular file where the backup directory should be.
	require.NoError(t, os.WriteFile(agentBackupDir, []byte("blocker"), 0o644))

	// Run migration — Sync succeeds, grant succeeds, but cleanup hits the
	// MkdirAll error on the backup dir.
	env.engine.runSkillMigration(ctx, env.corpID)

	// The original file must survive the I/O error.
	assert.True(t, fileExists(skillFile),
		"skill file must survive when backup I/O fails")
}

// --- BackupContentExact ---

func TestCleanupLegacySkillFiles_BackupContentExact(t *testing.T) {
	env := setupMigrationEngine(t)
	ctx := context.Background()

	originalContent := "---\nname: exact\ndescription: \"exact test\"\nversion: \"1.0\"\n---\n# Exact\nLine 1\nLine 2\n"
	ag, _ := env.createAgentWithSkillFile(t, "Alice", "exact", "# Exact\nLine 1\nLine 2")

	// Write exact content (override the helper's format to get a precise match).
	skillFile := filepath.Join(ag.WorkspaceDir, "skills", "exact.md")
	require.NoError(t, os.WriteFile(skillFile, []byte(originalContent), 0o644))

	env.engine.runSkillMigration(ctx, env.corpID)

	backupPath := filepath.Join(
		config.CorpDir(env.corpName), skillMigrationBackupDir,
		filepath.Base(ag.Name), "exact.md",
	)
	backupData, err := os.ReadFile(backupPath)
	require.NoError(t, err)
	assert.Equal(t, originalContent, string(backupData),
		"backup must be a byte-exact copy of the original file")
}

// --- SyncIdempotent ---

func TestMigrateSkillRegistry_Idempotent(t *testing.T) {
	env := setupMigrationEngine(t)
	ctx := context.Background()

	_, _ = env.createAgentWithSkillFile(t, "Alice", "golang", "# Go tips")

	// Run migrateSkillRegistry twice — should not error or duplicate.
	require.NoError(t, env.engine.migrateSkillRegistry(ctx, env.corpID))
	require.NoError(t, env.engine.migrateSkillRegistry(ctx, env.corpID))

	// Skill should exist exactly once.
	skills, err := env.repo.ListAll(ctx)
	require.NoError(t, err)
	foundCount := 0
	for _, s := range skills {
		if s.Name == "golang" {
			foundCount++
		}
	}
	assert.Equal(t, 1, foundCount, "idempotent migration must not duplicate skills")

	// Agent should be granted (via ListGranted check below).
	agents, err := env.engine.OrgManager.ListAgents(ctx)
	require.NoError(t, err)
	for _, ag := range agents {
		if ag.Name == "Alice" {
			grantedList, err := env.repo.ListGranted(ctx, ag.ID)
			require.NoError(t, err)
			hasGolang := false
			for _, s := range grantedList {
				if s.Name == "golang" {
					hasGolang = true
				}
			}
			assert.True(t, hasGolang, "Alice must have golang granted after migration")
		}
	}
}

// --- parseExternalSkillNames ---

func TestParseExternalSkillNames(t *testing.T) {
	// Valid config with external_skills.
	cfg := `{"external_skills":["foo","bar"]}`
	result := parseExternalSkillNames(cfg)
	assert.Equal(t, []string{"foo", "bar"}, result)

	// Empty config.
	assert.Nil(t, parseExternalSkillNames(""))

	// Invalid JSON.
	assert.Nil(t, parseExternalSkillNames("{invalid"))

	// No external_skills key.
	assert.Nil(t, parseExternalSkillNames(`{"name":"Alice"}`))
}

// --- helpers ---

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
