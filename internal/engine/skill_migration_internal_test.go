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

// --- Sync test helpers ---

// syncTestEnv bundles the engine, repo, and filesystem paths needed to test
// the DSN_33 §8 dev-phase simplified skill sync.
type syncTestEnv struct {
	engine    *Engine
	repo      *repository.SkillRegistryRepo
	homeDir   string // CORPIT_HOME redirect
	corpName  string
	corpID    string
	agentRepo *repository.AgentRepo
}

// setupSyncEngine creates a fully wired Engine in a temp CORPIT_HOME.
// The caller creates workspace dirs and skill files, then calls
// syncSkillRegistry on env.engine.
func setupSyncEngine(t *testing.T) *syncTestEnv {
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
	corp := &repository.Corp{Name: "SyncCorp", Mission: "Test", Config: "{}"}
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

	return &syncTestEnv{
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
func (env *syncTestEnv) createAgentWithSkillFile(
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

// grantsForAgent returns the skills the agent is granted via agent_skills or
// role defaults (any granted_by).
func (env *syncTestEnv) grantsForAgent(t *testing.T, ctx context.Context, agentID string) []*repository.Skill {
	t.Helper()
	granted, err := env.repo.ListGranted(ctx, agentID)
	require.NoError(t, err)
	return granted
}

// grantNames builds a set of granted skill names for an agent.
func grantNames(t *testing.T, ctx context.Context, env *syncTestEnv, agentID string) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	for _, s := range env.grantsForAgent(t, ctx, agentID) {
		names[s.Name] = true
	}
	return names
}

// --- Sync_RegistersAndAuthorizesWorkspace ---

func TestSyncSkillRegistry_RegistersAndAuthorizesWorkspace(t *testing.T) {
	env := setupSyncEngine(t)
	ctx := context.Background()

	ag, _ := env.createAgentWithSkillFile(t, "Alice", "golang", "# Golang\nYou know Go.")

	// Run the sync.
	env.engine.syncSkillRegistry(ctx, env.corpID)

	// Skill must be registered in the skills table.
	skill, err := env.repo.GetSkillByName(ctx, "golang")
	require.NoError(t, err)
	assert.Equal(t, "golang", skill.Name)
	assert.True(t, skill.Enabled)

	// Alice must be granted the skill.
	assert.True(t, grantNames(t, ctx, env, ag.ID)["golang"],
		"Alice must be granted her workspace skill 'golang' after sync")
}

// --- Sync_KeepsWorkspaceFilesAsSource ---

func TestSyncSkillRegistry_KeepsWorkspaceFilesAsSource(t *testing.T) {
	env := setupSyncEngine(t)
	ctx := context.Background()

	_, skillFile := env.createAgentWithSkillFile(t, "Alice", "golang", "# Golang\nTips.")

	// Run the sync.
	env.engine.syncSkillRegistry(ctx, env.corpID)

	// The workspace file MUST still exist (DSN_33 §8 simplified: files are the
	// content source, never deleted or moved).
	assert.True(t, fileExists(skillFile),
		"workspace skill file must survive sync — it is the content source for corpit_skill_view")

	// file_path in DB must point at the original workspace file, not a backup.
	skill, err := env.repo.GetSkillByName(ctx, "golang")
	require.NoError(t, err)
	assert.Equal(t, skillFile, skill.FilePath,
		"file_path must point at the original workspace source file")
}

// --- Sync_ClearsSystemGrantsButPreservesManual ---

func TestSyncSkillRegistry_ClearsSystemGrantsButPreservesManual(t *testing.T) {
	env := setupSyncEngine(t)
	ctx := context.Background()

	ag, _ := env.createAgentWithSkillFile(t, "Alice", "golang", "# Go tips")

	// Seed a runtime manual grant (granted_by=<agentID>) for a skill that is
	// NOT one of Alice's source skills — simulates a promote/grant produced at
	// runtime via corpit_grant_skill.
	manualSkill := &repository.Skill{
		CorpID: env.corpID, Name: "manual-only", Source: "claude",
		Description: "runtime granted", Enabled: true,
	}
	require.NoError(t, env.repo.UpsertSkill(ctx, manualSkill))
	require.NoError(t, env.repo.GrantAgentSkill(ctx, ag.ID, manualSkill.ID, ag.ID))

	// Seed a stale system grant that should be cleared and NOT rebuilt (the
	// skill is no longer one of Alice's source skills).
	staleSkill := &repository.Skill{
		CorpID: env.corpID, Name: "stale-system", Source: "claude",
		Description: "will be cleared", Enabled: true,
	}
	require.NoError(t, env.repo.UpsertSkill(ctx, staleSkill))
	require.NoError(t, env.repo.GrantAgentSkill(ctx, ag.ID, staleSkill.ID, "system"))

	// Run the sync.
	env.engine.syncSkillRegistry(ctx, env.corpID)

	names := grantNames(t, ctx, env, ag.ID)
	assert.True(t, names["manual-only"],
		"runtime manual grant (granted_by=agentID) must be preserved across sync")
	assert.False(t, names["stale-system"],
		"stale system grant must be cleared (it is not one of Alice's current source skills)")
	assert.True(t, names["golang"],
		"Alice's current workspace source skill must be (re-)granted")
}

// --- Sync_Idempotent ---

func TestSyncSkillRegistry_Idempotent(t *testing.T) {
	env := setupSyncEngine(t)
	ctx := context.Background()

	ag, _ := env.createAgentWithSkillFile(t, "Alice", "golang", "# Go tips")

	// Run sync twice — must not error, duplicate grants, or lose the skill.
	env.engine.syncSkillRegistry(ctx, env.corpID)
	env.engine.syncSkillRegistry(ctx, env.corpID)

	// Skill should exist exactly once.
	skills, err := env.repo.ListAll(ctx)
	require.NoError(t, err)
	count := 0
	for _, s := range skills {
		if s.Name == "golang" {
			count++
		}
	}
	assert.Equal(t, 1, count, "idempotent sync must not duplicate skills")

	// Alice should still be granted golang.
	assert.True(t, grantNames(t, ctx, env, ag.ID)["golang"],
		"Alice must remain granted after repeated sync")
}

// --- Sync_ConflictLastWriteWins ---

func TestSyncSkillRegistry_ConflictLastWriteWins(t *testing.T) {
	env := setupSyncEngine(t)
	ctx := context.Background()

	// Alice and Bob both have "golang.md" but with DIFFERENT content.
	_, aliceFile := env.createAgentWithSkillFile(t, "Alice", "golang", "# Alice's Go tips")
	_, bobFile := env.createAgentWithSkillFile(t, "Bob", "golang", "# Bob's different Go content")

	// Run sync.
	env.engine.syncSkillRegistry(ctx, env.corpID)

	// Both files must still exist (no deletion in the simplified model).
	assert.True(t, fileExists(aliceFile), "Alice's source file must survive")
	assert.True(t, fileExists(bobFile), "Bob's source file must survive")

	// The registry has exactly one "golang" row (UNIQUE constraint).
	skill, err := env.repo.GetSkillByName(ctx, "golang")
	require.NoError(t, err)
	assert.Equal(t, "golang", skill.Name)

	// Both agents are granted golang (full authorization, no hash gate).
	agents, err := env.engine.OrgManager.ListAgents(ctx)
	require.NoError(t, err)
	for _, ag := range agents {
		assert.True(t, grantNames(t, ctx, env, ag.ID)["golang"],
			"agent %s must be granted golang despite content conflict", ag.Name)
	}
}

// --- Sync_NilSkillRegistryNoPanic ---

func TestSyncSkillRegistry_NilSkillRegistryNoPanic(t *testing.T) {
	env := setupSyncEngine(t)
	ctx := context.Background()

	// Simulate a misconfigured engine with SkillRegistry nil.
	env.engine.SkillRegistry = nil

	// Must not panic — just log and return.
	assert.NotPanics(t, func() {
		env.engine.syncSkillRegistry(ctx, env.corpID)
	})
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
