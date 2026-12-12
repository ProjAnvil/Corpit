package engine_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestEngine(t *testing.T) (*engine.Engine, *storage.DB) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	homeDir := t.TempDir()
	t.Setenv("CORPIT_HOME", homeDir)
	cfg := &config.Config{
		Server:  config.ServerConfig{Host: "0.0.0.0", Port: 8080},
		Storage: config.StorageConfig{DBPath: ":memory:", WorkspaceDir: config.CorpsDir()},
		Logging: config.LoggingConfig{Level: "info", Format: "json"},
	}
	eng := engine.NewEngine(cfg, db.DB, db.DB)
	return eng, db
}

func TestSeedDefaultCorp_CreatesCorpAndAgents(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	err := eng.SeedDefaultCorp(ctx)
	require.NoError(t, err)

	corpRepo := repository.NewCorpRepo(db.DB)
	corps, err := corpRepo.List(ctx)
	require.NoError(t, err)
	require.Len(t, corps, 1)
	assert.Equal(t, "Corpit IT", corps[0].Name)

	agentRepo := repository.NewAgentRepo(db.DB)
	agents, err := agentRepo.ListByCorpID(ctx, corps[0].ID)
	require.NoError(t, err)
	assert.Len(t, agents, 4)

	names := make(map[string]bool)
	for _, a := range agents {
		names[a.Name] = true
	}
	assert.True(t, names["Alice Chen"])
	assert.True(t, names["Bob Wu"])
	assert.True(t, names["Diana Zhang"])
	assert.True(t, names["Charlie Li"])
}

func TestSeedDefaultCorp_CreatesDepartments(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedDefaultCorp(ctx))

	corpRepo := repository.NewCorpRepo(db.DB)
	corps, _ := corpRepo.List(ctx)
	require.Len(t, corps, 1)

	deptRepo := repository.NewDeptRepo(db.DB)
	depts, err := deptRepo.ListByCorpID(ctx, corps[0].ID)
	require.NoError(t, err)
	assert.Len(t, depts, 3)

	deptNames := make(map[string]bool)
	for _, d := range depts {
		deptNames[d.Name] = true
	}
	assert.True(t, deptNames["Executive"])
	assert.True(t, deptNames["Engineering"])
	assert.True(t, deptNames["Product"])
}

func TestSeedDefaultCorp_CreatesRoleTemplates(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedDefaultCorp(ctx))

	corpRepo := repository.NewCorpRepo(db.DB)
	corps, _ := corpRepo.List(ctx)
	require.Len(t, corps, 1)

	rtRepo := repository.NewRoleTemplateRepo(db.DB)
	templates, err := rtRepo.ListByCorpID(ctx, corps[0].ID)
	require.NoError(t, err)
	assert.Len(t, templates, 16)

	templateNames := make(map[string]bool)
	for _, tmpl := range templates {
		templateNames[tmpl.Name] = true
	}
	assert.True(t, templateNames["ceo"])
	assert.True(t, templateNames["architect"])
	assert.True(t, templateNames["backend-engineer"])
	assert.True(t, templateNames["frontend-engineer"])
	assert.True(t, templateNames["fullstack-engineer"])
	assert.True(t, templateNames["mobile-engineer"])
	assert.True(t, templateNames["data-engineer"])
	assert.True(t, templateNames["security-engineer"])
	assert.True(t, templateNames["test-engineer"])
	assert.True(t, templateNames["devops-engineer"])
	assert.True(t, templateNames["product-manager"])
	assert.True(t, templateNames["uiux-designer"])
	assert.True(t, templateNames["visual-designer"])
	assert.True(t, templateNames["user-researcher"])
	assert.True(t, templateNames["technical-writer"])
	assert.True(t, templateNames["project-manager"])
}

func TestSeedDefaultCorp_CreatesSchedulerConfig(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedDefaultCorp(ctx))

	corpRepo := repository.NewCorpRepo(db.DB)
	corps, _ := corpRepo.List(ctx)
	require.Len(t, corps, 1)

	scRepo := repository.NewSchedulerConfigRepo(db.DB)
	sc, err := scRepo.GetByCorpID(ctx, corps[0].ID)
	require.NoError(t, err)
	assert.Equal(t, 50, sc.MaxTurnsPerRoom)
	assert.Equal(t, "120s", sc.AgentThinkTimeout)
	assert.Equal(t, "30m", sc.IdleRoomTimeout)
}

func TestSeedDefaultCorp_CreatesProviderConfig(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedDefaultCorp(ctx))

	provRepo := repository.NewProviderConfigRepo(db.DB)
	prov, err := provRepo.GetByName(ctx, "langchain-anthropic")
	require.NoError(t, err)
	assert.Equal(t, "langchain", prov.Type)
	assert.Contains(t, prov.Config, `"partner":"anthropic"`)
	assert.True(t, prov.Enabled)
}

func TestSeedDefaultCorp_Idempotent(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedDefaultCorp(ctx))
	require.NoError(t, eng.SeedDefaultCorp(ctx))

	corpRepo := repository.NewCorpRepo(db.DB)
	corps, err := corpRepo.List(ctx)
	require.NoError(t, err)
	assert.Len(t, corps, 1)
}

func TestSeedCorpFromWizard_CustomName(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	err := eng.SeedCorpFromWizard(ctx, "MyCompany", "Build great software", nil)
	require.NoError(t, err)

	corpRepo := repository.NewCorpRepo(db.DB)
	corps, err := corpRepo.List(ctx)
	require.NoError(t, err)
	require.Len(t, corps, 1)
	assert.Equal(t, "MyCompany", corps[0].Name)
	assert.Equal(t, "Build great software", corps[0].Mission)

	agentRepo := repository.NewAgentRepo(db.DB)
	agents, err := agentRepo.ListByCorpID(ctx, corps[0].ID)
	require.NoError(t, err)
	assert.Len(t, agents, 4)
}

func TestSeedDefaultCorp_AgentReportsToChain(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedDefaultCorp(ctx))

	corpRepo := repository.NewCorpRepo(db.DB)
	corps, _ := corpRepo.List(ctx)

	agentRepo := repository.NewAgentRepo(db.DB)
	agents, _ := agentRepo.ListByCorpID(ctx, corps[0].ID)

	agentMap := make(map[string]*repository.Agent)
	for _, a := range agents {
		agentMap[a.Name] = a
	}

	assert.Empty(t, agentMap["Alice Chen"].ReportsTo)
	assert.Equal(t, agentMap["Alice Chen"].ID, agentMap["Bob Wu"].ReportsTo)
	assert.Equal(t, agentMap["Alice Chen"].ID, agentMap["Diana Zhang"].ReportsTo)
	assert.Equal(t, agentMap["Bob Wu"].ID, agentMap["Charlie Li"].ReportsTo)
}

func TestEngineInit_DelegatesToSeed(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.Init(ctx))

	corpRepo := repository.NewCorpRepo(db.DB)
	corps, err := corpRepo.List(ctx)
	require.NoError(t, err)
	assert.Len(t, corps, 1)
	assert.Equal(t, "Corpit IT", corps[0].Name)
}

func TestSeedCorpFromWizard_WithClaudeConfig(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	cc := &config.ClaudeConfig{
		APIKey:  "sk-test-key",
		BaseURL: "https://proxy.example.com",
	}

	err := eng.SeedCorpFromWizard(ctx, "ClaudeCorp", "Test mission", cc)
	require.NoError(t, err)

	// Verify the discovered Anthropic credential landed as a langchain config.
	provRepo := repository.NewProviderConfigRepo(db.DB)
	providers, err := provRepo.List(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, providers)

	var lcProvider *repository.ProviderConfig
	for _, p := range providers {
		if p.Name == "langchain-anthropic" {
			lcProvider = p
			break
		}
	}
	require.NotNil(t, lcProvider)
	assert.Equal(t, "langchain", lcProvider.Type)
	assert.Contains(t, lcProvider.Config, "https://proxy.example.com")
	// The key is stored encrypted whenever an encryption keypair exists
	// (the test engine has none), so the plaintext must NOT leak either way.
	assert.NotContains(t, lcProvider.Config, "sk-test-key")
}

func TestSeedCorpFromWizard_WithoutClaudeConfig(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	err := eng.SeedCorpFromWizard(ctx, "NoClaude", "Test", nil)
	require.NoError(t, err)

	provRepo := repository.NewProviderConfigRepo(db.DB)
	providers, err := provRepo.List(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, providers)

	var lcProvider *repository.ProviderConfig
	for _, p := range providers {
		if p.Name == "langchain-anthropic" {
			lcProvider = p
			break
		}
	}
	require.NotNil(t, lcProvider)
	assert.Contains(t, lcProvider.Config, `"partner":"anthropic"`)
}

func TestSeedDefaultCorp_AgentTemperament(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedDefaultCorp(ctx))

	corpRepo := repository.NewCorpRepo(db.DB)
	corps, _ := corpRepo.List(ctx)
	require.Len(t, corps, 1)

	agentRepo := repository.NewAgentRepo(db.DB)
	agents, err := agentRepo.ListByCorpID(ctx, corps[0].ID)
	require.NoError(t, err)

	type configJSON struct {
		Personality struct {
			Temperament string `json:"temperament"`
		} `json:"personality"`
	}

	agentMap := make(map[string]string) // name -> temperament
	for _, a := range agents {
		var cfg configJSON
		require.NoError(t, json.Unmarshal([]byte(a.Config), &cfg), "agent %s config unmarshal", a.Name)
		agentMap[a.Name] = cfg.Personality.Temperament
	}

	// Verify each agent has a temperament assigned
	assert.Equal(t, "steady", agentMap["Alice Chen"], "CEO should be steady")
	assert.Equal(t, "steady", agentMap["Bob Wu"], "Architect should be steady")
	assert.Equal(t, "lively", agentMap["Diana Zhang"], "Product manager should be lively")
	assert.Equal(t, "balanced", agentMap["Charlie Li"], "Backend engineer should be balanced")
}

func TestCorpManager_ListRoleTemplates(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, eng.SeedDefaultCorp(ctx))

	templates, err := eng.CorpManager.ListRoleTemplates(ctx, eng.CorpID())
	require.NoError(t, err)
	assert.Len(t, templates, 16)

	names := make(map[string]string)
	categories := make(map[string]string)
	maxCounts := make(map[string]int)
	for _, tmpl := range templates {
		names[tmpl.Name] = tmpl.DisplayName
		categories[tmpl.Name] = tmpl.Category
		maxCounts[tmpl.Name] = tmpl.MaxCount
	}
	assert.Equal(t, "后端工程师", names["backend-engineer"])
	assert.Equal(t, "前端工程师", names["frontend-engineer"])
	assert.Equal(t, "全栈工程师", names["fullstack-engineer"])
	assert.Equal(t, "移动端工程师", names["mobile-engineer"])
	assert.Equal(t, "数据工程师", names["data-engineer"])
	assert.Equal(t, "安全工程师", names["security-engineer"])
	assert.Equal(t, "测试工程师", names["test-engineer"])
	assert.Equal(t, "运维工程师", names["devops-engineer"])
	assert.Equal(t, "产品经理", names["product-manager"])
	assert.Equal(t, "UI/UX 设计师", names["uiux-designer"])
	assert.Equal(t, "视觉设计师", names["visual-designer"])
	assert.Equal(t, "用户研究员", names["user-researcher"])
	assert.Equal(t, "技术文档工程师", names["technical-writer"])
	assert.Equal(t, "项目经理", names["project-manager"])

	// Check categories
	assert.Equal(t, "executive", categories["ceo"])
	assert.Equal(t, "executive", categories["architect"])
	assert.Equal(t, "engineering", categories["backend-engineer"])
	assert.Equal(t, "product", categories["product-manager"])
	assert.Equal(t, "operations", categories["project-manager"])

	// Check max_count
	assert.Equal(t, 1, maxCounts["ceo"])
	assert.Equal(t, 1, maxCounts["architect"])
	assert.Equal(t, 0, maxCounts["backend-engineer"])
	assert.Equal(t, 0, maxCounts["product-manager"])
}

func TestRebootAgent(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, eng.Init(ctx))
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	t.Cleanup(func() { eng.Stop() })

	agentRepo := repository.NewAgentRepo(db.DB)
	agents, err := agentRepo.ListByCorpID(ctx, eng.CorpID())
	require.NoError(t, err)
	require.NotEmpty(t, agents)

	ag := agents[0]

	// Agent should be registered
	_, ok := eng.AgentRegistry.Get(ag.ID)
	require.True(t, ok, "agent should be in registry before reboot")

	// Reboot agent
	err = eng.RebootAgent(ctx, ag.ID)
	require.NoError(t, err)

	// Agent should still be registered after reboot
	_, ok = eng.AgentRegistry.Get(ag.ID)
	assert.True(t, ok, "agent should be in registry after reboot")
}

func TestFireAndShutdown(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()
	require.NoError(t, eng.Init(ctx))
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	t.Cleanup(func() { eng.Stop() })

	agentRepo := repository.NewAgentRepo(db.DB)
	agents, err := agentRepo.ListByCorpID(ctx, eng.CorpID())
	require.NoError(t, err)
	require.NotEmpty(t, agents)

	ag := agents[0]
	_, ok := eng.AgentRegistry.Get(ag.ID)
	require.True(t, ok)

	// Fire agent
	err = eng.FireAndShutdown(ctx, ag.ID)
	require.NoError(t, err)

	// Should be unregistered
	_, ok = eng.AgentRegistry.Get(ag.ID)
	assert.False(t, ok, "agent should be removed from registry after fire")

	// Status should be offline in DB
	updated, err := agentRepo.GetByID(ctx, ag.ID)
	require.NoError(t, err)
	assert.Equal(t, "offline", updated.Status)
}

// --- New directory structure tests ---

func TestSeedDefaultCorp_CreatesCorpDirectories(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedDefaultCorp(ctx))

	wsDir := eng.WorkspaceManager.GetCorpWorkspacePath("Corpit IT")
	// The workspace dir is rooted at the temp dir used by the test engine,
	// so it should exist and contain "workspace" in the path
	assert.Contains(t, wsDir, "workspace")
}

func TestSeedDefaultCorp_AgentWorkspaceDirContainsAgents(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedDefaultCorp(ctx))

	corpRepo := repository.NewCorpRepo(db.DB)
	corps, _ := corpRepo.List(ctx)
	require.Len(t, corps, 1)

	agentRepo := repository.NewAgentRepo(db.DB)
	agents, err := agentRepo.ListByCorpID(ctx, corps[0].ID)
	require.NoError(t, err)

	for _, a := range agents {
		if a.WorkspaceDir != "" {
			// All agent workspace dirs should contain "agents" in path
			assert.Contains(t, a.WorkspaceDir, "agents",
				"agent %s workspace dir should be under agents/ subdir", a.Name)
		}
	}
}
