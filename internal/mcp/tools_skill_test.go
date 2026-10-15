package mcp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// --- Test fixture: engine + server with wired SkillRegistry ---

// skillToolTestEnv bundles the test server with the repos and agents needed
// to exercise the four DSN_33 skill MCP tools.
type skillToolTestEnv struct {
	server    *Server
	repo      *repository.SkillRegistryRepo
	agents    map[string]*repository.Agent
	corpID    string
	corpName  string
	skillsDir string // temp dir holding on-disk skill files for ReadContent
}

// newSkillToolServer builds a Server backed by a real in-memory engine with
// a fully wired SkillRegistry (PermissionManager, OrgManager, AuditLogger).
// Four agents (CEO, VP, Manager, IC) are created in a single department with
// a reporting chain IC→Manager→VP→CEO so permission/scope checks exercise
// realistic org hierarchy.
func newSkillToolServer(t *testing.T) *skillToolTestEnv {
	t.Helper()
	ctx := context.Background()

	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{Storage: config.StorageConfig{DBPath: ":memory:"}}
	eng := engine.NewEngine(cfg, db.DB, db.DB)

	// Corp
	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "SkillTestCorp", Mission: "Testing skills", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))
	eng.SetCorpInfo(corp.Name, corp.Mission)
	eng.SetCorpID(corp.ID)

	// Department
	deptRepo := repository.NewDeptRepo(db.DB)
	dept := &repository.Department{CorpID: corp.ID, Name: "Engineering"}
	require.NoError(t, deptRepo.Create(ctx, dept))

	// Agents at every level
	agentRepo := repository.NewAgentRepo(db.DB)
	agents := map[string]*repository.Agent{}
	for _, level := range []string{"CEO", "VP", "Manager", "IC"} {
		ag := &repository.Agent{
			CorpID:   corp.ID,
			DeptID:   dept.ID,
			Name:     "Agent-" + level,
			Role:     level,
			Level:    level,
			Provider: "langchain",
			Model:    "sonnet",
			Config:   "{}",
		}
		require.NoError(t, agentRepo.Create(ctx, ag))
		agents[level] = ag
	}
	// Reporting chain
	agents["IC"].ReportsTo = agents["Manager"].ID
	require.NoError(t, agentRepo.Update(ctx, agents["IC"]))
	agents["Manager"].ReportsTo = agents["VP"].ID
	require.NoError(t, agentRepo.Update(ctx, agents["Manager"]))

	// Wire managers on engine
	eng.OrgManager.SetCorpID(corp.ID)
	eventBus := engine.NewEventBus()
	eng.PermissionManager = engine.NewPermissionManager(
		repository.NewPermissionPolicyRepo(db.DB), agentRepo, eventBus)
	eng.AuditLogger = engine.NewAuditLogger(
		repository.NewAuditLogRepo(db.DB), corp.ID, eventBus)

	// Wire SkillRegistry deps
	eng.SkillRegistry.SetDeps(
		eng.PermissionManager, eng.OrgManager, eng.AuditLogger,
		eng.WorkspaceManager, nil)
	eng.SkillRegistry.SetCorpID(corp.ID)

	// Create temp dir for on-disk skill files (used by ReadContent tests).
	skillsDir := t.TempDir()

	// Build server
	s := &Server{
		engine:   eng,
		sessions: NewSessionManager(),
		tools:    NewToolRegistry(),
		limiter:  NewRateLimiter(),
	}
	s.registerSkillTools()

	return &skillToolTestEnv{
		server:    s,
		repo:      repository.NewSkillRegistryRepo(db.DB),
		agents:    agents,
		corpID:    corp.ID,
		corpName:  corp.Name,
		skillsDir: skillsDir,
	}
}

// makeSession creates a Session for the given agent level.
func (env *skillToolTestEnv) makeSession(level string) *Session {
	ag := env.agents[level]
	return &Session{
		AgentID:   ag.ID,
		AgentName: ag.Name,
		CorpID:    env.corpID,
	}
}

// registerSkillOnDisk creates a temp skill file, upserts the skill in the
// repo with that file_path, and optionally grants it to the given agent.
func (env *skillToolTestEnv) registerSkillOnDisk(t *testing.T, name, description, content string, grantToLevel string) {
	t.Helper()
	ctx := context.Background()

	file := filepath.Join(env.skillsDir, name+".md")
	require.NoError(t, os.WriteFile(file, []byte(content), 0o644))

	require.NoError(t, env.repo.UpsertSkill(ctx, &repository.Skill{
		CorpID:      env.corpID,
		Name:        name,
		Source:      "workspace",
		Description: description,
		FilePath:    file,
		Enabled:     true,
	}))

	if grantToLevel != "" {
		skill, err := env.repo.GetSkillByName(ctx, name)
		require.NoError(t, err)
		require.NoError(t, env.repo.GrantAgentSkill(ctx, env.agents[grantToLevel].ID, skill.ID, "system"))
	}
}

// --- corpit_skills_list ---

func TestSkillsList_OnlyLevel0Fields(t *testing.T) {
	env := newSkillToolServer(t)
	ctx := context.Background()

	// Register a skill with full content and grant it to the IC.
	env.registerSkillOnDisk(t, "golang", "Go best practices",
		"# Golang\nDetailed content that should NOT appear in the list response.", "IC")

	sess := env.makeSession("IC")
	res, err := env.server.tools.Call(ctx, sess, "corpit_skills_list", map[string]any{})
	require.NoError(t, err)

	result, ok := res.(map[string]any)
	require.True(t, ok)
	skills, ok := result["skills"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, skills, 1)

	// Must contain name and description.
	assert.Equal(t, "golang", skills[0]["name"])
	assert.Equal(t, "Go best practices", skills[0]["description"])

	// Must NOT contain content/body/text fields.
	_, hasContent := skills[0]["content"]
	assert.False(t, hasContent, "Level 0 list must not include content")
}

// --- corpit_skill_view ---

func TestSkillView_RequiresAuthorization(t *testing.T) {
	env := newSkillToolServer(t)

	// Register a skill but do NOT grant it to the IC.
	env.registerSkillOnDisk(t, "secret", "A secret skill", "# Secret\n...", "")

	sess := env.makeSession("IC")
	_, err := env.server.tools.Call(context.Background(), sess, "corpit_skill_view", map[string]any{
		"name": "secret",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not authorized")
}

func TestSkillView_Level1_ReturnsContent(t *testing.T) {
	env := newSkillToolServer(t)

	env.registerSkillOnDisk(t, "golang", "Go tips", "# Golang\nYou know Go.", "IC")

	sess := env.makeSession("IC")
	res, err := env.server.tools.Call(context.Background(), sess, "corpit_skill_view", map[string]any{
		"name": "golang",
	})
	require.NoError(t, err)

	result, ok := res.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "golang", result["name"])
	assert.Contains(t, result["content"], "You know Go")
}

func TestSkillView_PathTraversalRejected(t *testing.T) {
	env := newSkillToolServer(t)
	ctx := context.Background()

	// Create a directory skill with a file outside it.
	skillDir := filepath.Join(env.skillsDir, "bundle-skill")
	require.NoError(t, os.MkdirAll(skillDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("main content"), 0o644))

	// Place a secret file in the PARENT of skillDir.
	parentSecret := filepath.Join(env.skillsDir, "secret.txt")
	require.NoError(t, os.WriteFile(parentSecret, []byte("password123"), 0o644))

	require.NoError(t, env.repo.UpsertSkill(ctx, &repository.Skill{
		CorpID:   env.corpID,
		Name:     "bundle",
		Source:   "workspace",
		FilePath: skillDir,
		Enabled:  true,
	}))
	skill, err := env.repo.GetSkillByName(ctx, "bundle")
	require.NoError(t, err)
	require.NoError(t, env.repo.GrantAgentSkill(ctx, env.agents["IC"].ID, skill.ID, "system"))

	sess := env.makeSession("IC")
	_, err = env.server.tools.Call(ctx, sess, "corpit_skill_view", map[string]any{
		"name": "bundle",
		"path": "../secret.txt",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "traversal rejected")
}

// --- corpit_grant_skill ---

func TestGrantSkill_RequiresOwnGrantFirst(t *testing.T) {
	env := newSkillToolServer(t)

	// Register a skill but do NOT grant it to the CEO (caller).
	env.registerSkillOnDisk(t, "unheld", "A skill the caller does not have", "# Content", "")

	sess := env.makeSession("CEO")
	_, err := env.server.tools.Call(context.Background(), sess, "corpit_grant_skill", map[string]any{
		"skill_name":      "unheld",
		"target_agent_id": env.agents["IC"].ID,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "do not have access")
}

func TestGrantSkill_PermissionDenied(t *testing.T) {
	env := newSkillToolServer(t)

	// IC has the skill.
	env.registerSkillOnDisk(t, "ic-skill", "IC's skill", "# Content", "IC")

	// IC tries to grant to Manager → permission denied (IC cannot assign).
	sess := env.makeSession("IC")
	_, err := env.server.tools.Call(context.Background(), sess, "corpit_grant_skill", map[string]any{
		"skill_name":      "ic-skill",
		"target_agent_id": env.agents["Manager"].ID,
	})
	require.Error(t, err)
	// Grant internally rejects with permission denied or scope error.
	assert.Contains(t, err.Error(), "permission denied")
}

func TestGrantSkill_CEOCanGrant(t *testing.T) {
	env := newSkillToolServer(t)
	ctx := context.Background()

	// CEO has the skill.
	env.registerSkillOnDisk(t, "ceo-skill", "CEO's skill", "# Content", "CEO")

	sess := env.makeSession("CEO")
	res, err := env.server.tools.Call(ctx, sess, "corpit_grant_skill", map[string]any{
		"skill_name":      "ceo-skill",
		"target_agent_id": env.agents["IC"].ID,
	})
	require.NoError(t, err)

	result, ok := res.(map[string]any)
	require.True(t, ok)
	assert.True(t, result["granted"].(bool))

	// Verify the IC now has access.
	granted, err := env.repo.IsGranted(ctx, env.agents["IC"].ID, "ceo-skill")
	require.NoError(t, err)
	assert.True(t, granted)
}

// --- corpit_promote_skill ---

func TestPromoteSkill_ManagerDeniedByDefault(t *testing.T) {
	env := newSkillToolServer(t)

	// Register a skill.
	env.registerSkillOnDisk(t, "promote-target", "Skill to promote", "# Content", "")

	sess := env.makeSession("Manager")
	_, err := env.server.tools.Call(context.Background(), sess, "corpit_promote_skill", map[string]any{
		"skill_name": "promote-target",
		"org_level":  "IC",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "permission denied")
}

func TestPromoteSkill_CEOCanPromote(t *testing.T) {
	env := newSkillToolServer(t)
	ctx := context.Background()

	env.registerSkillOnDisk(t, "promote-ok", "Skill to promote", "# Content", "")

	sess := env.makeSession("CEO")
	res, err := env.server.tools.Call(ctx, sess, "corpit_promote_skill", map[string]any{
		"skill_name": "promote-ok",
		"org_level":  "IC",
	})
	require.NoError(t, err)

	result, ok := res.(map[string]any)
	require.True(t, ok)
	assert.True(t, result["promoted"].(bool))

	// Verify the IC now has access via role default.
	granted, err := env.repo.IsGranted(ctx, env.agents["IC"].ID, "promote-ok")
	require.NoError(t, err)
	assert.True(t, granted)
}

func TestPromoteSkill_InvalidOrgLevel(t *testing.T) {
	env := newSkillToolServer(t)

	env.registerSkillOnDisk(t, "bad-level", "Skill", "# Content", "")

	sess := env.makeSession("CEO")
	_, err := env.server.tools.Call(context.Background(), sess, "corpit_promote_skill", map[string]any{
		"skill_name": "bad-level",
		"org_level":  "Director", // not a valid level
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid org_level")
}

// --- Schema registration ---

func TestRegisterSkillTools_AllFourRegistered(t *testing.T) {
	env := newSkillToolServer(t)

	names := map[string]bool{
		"corpit_skills_list":   false,
		"corpit_skill_view":    false,
		"corpit_grant_skill":   false,
		"corpit_promote_skill": false,
	}
	for _, schema := range env.server.tools.List() {
		if _, ok := names[schema.Name]; ok {
			names[schema.Name] = true
		}
	}
	for name, found := range names {
		assert.True(t, found, "tool %q must be registered", name)
	}
}
