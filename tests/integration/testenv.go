//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// TestEnv holds all resources needed for integration testing.
type TestEnv struct {
	RootDir  string // CORPIT_HOME root
	GlobalDB *storage.DB
	CorpDB   *storage.DB
	Engine   *engine.Engine
	CorpID   string
	CorpName string
	AgentIDs map[string]string // agent name → ID
	DeptID   string

	prevCorpitHome string // saved for restore
}

// SetupTestEnv creates a fully-initialized test environment under testdata/.
// The directory is relative to the test file location.
func SetupTestEnv(t *testing.T) *TestEnv {
	t.Helper()

	// Determine testdata dir (next to test files)
	rootDir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatalf("resolve testdata path: %v", err)
	}

	// Save and override CORPIT_HOME
	prevHome := os.Getenv("CORPIT_HOME")
	os.Setenv("CORPIT_HOME", rootDir)

	// Cleanup on test finish
	t.Cleanup(func() {
		if prevHome == "" {
			os.Unsetenv("CORPIT_HOME")
		} else {
			os.Setenv("CORPIT_HOME", prevHome)
		}
		// Keep testdata for inspection when CORPIT_KEEP_TESTDATA=1
		if os.Getenv("CORPIT_KEEP_TESTDATA") != "1" {
			os.RemoveAll(rootDir)
		}
	})

	// Verify CORPIT_HOME is effective
	if config.HomeDir() != rootDir {
		t.Fatalf("CORPIT_HOME not effective: got %s, want %s", config.HomeDir(), rootDir)
	}

	// Create directory structure
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatalf("create root dir: %v", err)
	}

	env := &TestEnv{
		RootDir:        rootDir,
		AgentIDs:       make(map[string]string),
		prevCorpitHome: prevHome,
	}

	// Open global DB
	globalDBPath := filepath.Join(rootDir, "corpit.db")
	env.GlobalDB, err = storage.Open(globalDBPath)
	if err != nil {
		t.Fatalf("open global db: %v", err)
	}
	t.Cleanup(func() { env.GlobalDB.Close() })

	if err := storage.MigrateGlobal(env.GlobalDB.DB); err != nil {
		t.Fatalf("migrate global db: %v", err)
	}

	// Create corp directories
	corpName := "IntegrationTestCorp"
	env.CorpName = corpName
	corpDir := filepath.Join(rootDir, "corps", corpName)
	for _, sub := range []string{"agents", "workspace", "logs"} {
		if err := os.MkdirAll(filepath.Join(corpDir, sub), 0o755); err != nil {
			t.Fatalf("create corp subdir %s: %v", sub, err)
		}
	}

	// Open corp DB
	corpDBPath := filepath.Join(corpDir, "corp.db")
	env.CorpDB, err = storage.Open(corpDBPath)
	if err != nil {
		t.Fatalf("open corp db: %v", err)
	}
	t.Cleanup(func() { env.CorpDB.Close() })

	if err := storage.MigrateCorp(env.CorpDB.DB); err != nil {
		t.Fatalf("migrate corp db: %v", err)
	}

	// Create engine
	cfg := config.DefaultConfig()
	cfg.Storage.DBPath = globalDBPath
	eng := engine.NewEngine(cfg, env.GlobalDB.DB, env.CorpDB.DB)

	// Override WorkspaceManager to use our test root
	eng.WorkspaceManager = engine.NewWorkspaceManager(filepath.Join(rootDir, "corps"))

	env.Engine = eng

	// Seed all test data
	seedTestData(t, env)

	return env
}

// seedTestData injects all test data in one shot.
// It is idempotent: if data already exists (e.g. CORPIT_KEEP_TESTDATA=1), it
// loads existing IDs instead of re-inserting.
func seedTestData(t *testing.T, env *TestEnv) {
	t.Helper()
	ctx := context.Background()

	// Check if data was already seeded (provider config is the canary)
	provRepo := repository.NewProviderConfigRepo(env.GlobalDB.DB)
	existing, _ := provRepo.GetByName(ctx, "claude")
	if existing != nil {
		// Already seeded — reload IDs
		loadExistingIDs(t, env, ctx)
		return
	}

	// 1. Create Corp
	corp := &repository.Corp{
		Name:    env.CorpName,
		Mission: "Test corp for validating Corpit system integration",
		Config:  "{}",
	}
	if err := env.Engine.CorpManager.CreateCorpRecord(ctx, corp); err != nil {
		t.Fatalf("create corp: %v", err)
	}
	env.CorpID = corp.ID
	env.Engine.SetCorpID(corp.ID)
	env.Engine.SetCorpInfo(corp.Name, corp.Mission)
	env.Engine.InitManagers()

	// 2. Create Department
	dept := &repository.Department{
		CorpID:      corp.ID,
		Name:        "Engineering",
		Description: "Engineering department",
	}
	deptRepo := repository.NewDeptRepo(env.CorpDB.DB)
	if err := deptRepo.Create(ctx, dept); err != nil {
		t.Fatalf("create department: %v", err)
	}
	env.DeptID = dept.ID

	// 3. Create Provider Config
	if err := provRepo.Create(ctx, &repository.ProviderConfig{
		Name:    "claude",
		Type:    "claude",
		Config:  `{}`,
		Enabled: true,
	}); err != nil {
		t.Fatalf("create provider config: %v", err)
	}

	// 4. Create Agents + Workspaces + Skills + Memories
	seedAgentAlice(t, env, ctx)
	seedAgentBob(t, env, ctx)
}

// loadExistingIDs reads IDs from an already-seeded database so that tests can
// reuse persistent testdata (CORPIT_KEEP_TESTDATA=1).
func loadExistingIDs(t *testing.T, env *TestEnv, ctx context.Context) {
	t.Helper()

	// Load corp
	corps, err := env.Engine.CorpManager.ListCorps(ctx)
	if err != nil || len(corps) == 0 {
		t.Fatalf("load existing corps: %v (count=%d)", err, len(corps))
	}
	env.CorpID = corps[0].ID
	env.Engine.SetCorpID(corps[0].ID)
	env.Engine.SetCorpInfo(corps[0].Name, corps[0].Mission)
	env.Engine.InitManagers()

	// Load department
	deptRepo := repository.NewDeptRepo(env.CorpDB.DB)
	dept, err := deptRepo.FindByName(ctx, env.CorpID, "Engineering")
	if err != nil {
		t.Fatalf("load existing department: %v", err)
	}
	env.DeptID = dept.ID

	// Load agents
	agentRepo := repository.NewAgentRepo(env.CorpDB.DB)
	agents, err := agentRepo.ListByCorpID(ctx, env.CorpID)
	if err != nil {
		t.Fatalf("load existing agents: %v", err)
	}
	for _, a := range agents {
		env.AgentIDs[a.Name] = a.ID
	}
}

// seedAgentAlice creates the Alice agent with skills and memories.
func seedAgentAlice(t *testing.T, env *TestEnv, ctx context.Context) {
	t.Helper()
	agentName := "Alice"

	// Create workspace on disk
	ws, err := env.Engine.WorkspaceManager.CreateWorkspace(
		env.CorpName, agentName, "Senior Engineer", "Engineering", "claude", "",
	)
	if err != nil {
		t.Fatalf("create Alice workspace: %v", err)
	}

	// Create agent record
	agentRec := &repository.Agent{
		CorpID:       env.CorpID,
		DeptID:       env.DeptID,
		Name:         agentName,
		Role:         "Senior Engineer",
		Level:        "IC",
		Provider:     "claude",
		Model:        "",
		WorkspaceDir: ws.Path,
		Config:       `{"name":"Alice","role":"Senior Engineer","level":"IC","provider":"claude","personality":{"persona":"严谨且有经验的工程师","temperament":"steady"}}`,
		Permissions:  "{}",
		Status:       "idle",
	}
	agentRepo := repository.NewAgentRepo(env.CorpDB.DB)
	if err := agentRepo.Create(ctx, agentRec); err != nil {
		t.Fatalf("create Alice agent record: %v", err)
	}
	env.AgentIDs[agentName] = agentRec.ID

	// Write skill files
	writeSkillFile(t, ws.Path, "code_review.md", skillCodeReview)
	writeSkillFile(t, ws.Path, "testing.md", skillTesting)

	// Seed memories
	memMgr := env.NewMemoryManager()
	seedMemories(t, ctx, memMgr, agentRec.ID, aliceMemories())
}

// seedAgentBob creates the Bob agent with skills and memories.
func seedAgentBob(t *testing.T, env *TestEnv, ctx context.Context) {
	t.Helper()
	agentName := "Bob"

	ws, err := env.Engine.WorkspaceManager.CreateWorkspace(
		env.CorpName, agentName, "Junior Engineer", "Engineering", "claude", "",
	)
	if err != nil {
		t.Fatalf("create Bob workspace: %v", err)
	}

	agentRec := &repository.Agent{
		CorpID:       env.CorpID,
		DeptID:       env.DeptID,
		Name:         agentName,
		Role:         "Junior Engineer",
		Level:        "IC",
		Provider:     "claude",
		Model:        "",
		WorkspaceDir: ws.Path,
		Config:       `{"name":"Bob","role":"Junior Engineer","level":"IC","provider":"claude","personality":{"persona":"好学上进的初级工程师","temperament":"lively"}}`,
		Permissions:  "{}",
		Status:       "idle",
	}
	agentRepo := repository.NewAgentRepo(env.CorpDB.DB)
	if err := agentRepo.Create(ctx, agentRec); err != nil {
		t.Fatalf("create Bob agent record: %v", err)
	}
	env.AgentIDs[agentName] = agentRec.ID

	// Bob only has the testing skill
	writeSkillFile(t, ws.Path, "testing.md", skillTesting)

	memMgr := env.NewMemoryManager()
	seedMemories(t, ctx, memMgr, agentRec.ID, bobMemories())
}

// writeSkillFile writes a skill markdown file to the agent's skills directory.
func writeSkillFile(t *testing.T, wsPath, filename, content string) {
	t.Helper()
	skillsDir := filepath.Join(wsPath, "skills")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatalf("create skills dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillsDir, filename), []byte(content), 0o644); err != nil {
		t.Fatalf("write skill file %s: %v", filename, err)
	}
}

type memoryDef struct {
	Category   string
	Content    string
	Importance float64
	Tags       []string
}

func seedMemories(t *testing.T, ctx context.Context, mgr *memory.Manager, ownerID string, defs []memoryDef) {
	t.Helper()
	for _, def := range defs {
		_, err := mgr.Store(ctx, ownerID, memory.ScopeAgent, def.Category, def.Content, def.Importance, def.Tags)
		if err != nil {
			t.Fatalf("seed memory for %s: %v", ownerID, err)
		}
	}
}

func aliceMemories() []memoryDef {
	return []memoryDef{
		{
			Category:   "technical",
			Content:    "Go 项目中推荐使用 table-driven tests，这样可以方便地添加新的测试用例",
			Importance: 0.9,
			Tags:       []string{"go", "testing"},
		},
		{
			Category:   "preference",
			Content:    "偏好使用 zerolog 作为日志库，因为它零分配且性能优秀",
			Importance: 0.7,
			Tags:       []string{"logging", "preference"},
		},
		{
			Category:   "experience",
			Content:    "处理过 SQLite WAL 模式下的并发写入问题，需要设置合理的 busy_timeout",
			Importance: 0.8,
			Tags:       []string{"sqlite", "concurrency"},
		},
	}
}

func bobMemories() []memoryDef {
	return []memoryDef{
		{
			Category:   "technical",
			Content:    "学习了 Go 的 context 包用法，context.WithCancel 和 context.WithTimeout 是最常用的",
			Importance: 0.6,
			Tags:       []string{"go", "context"},
		},
		{
			Category:   "experience",
			Content:    "第一次参与代码审查，学到了很多关于代码质量的知识",
			Importance: 0.5,
			Tags:       []string{"review", "learning"},
		},
	}
}

// --- Skill File Contents ---

const skillCodeReview = `---
name: code_review
description: 代码审查技能，专注于代码质量和最佳实践
version: "1.0"
depends: []
---

# Code Review Skill

你是一位经验丰富的代码审查员。在审查代码时，请关注：

- 代码可读性和命名规范
- 错误处理是否完善
- 性能和安全隐患
- 测试覆盖率
- SOLID 原则的遵守程度

审查输出格式：
1. **问题级别**：Critical / Warning / Suggestion
2. **位置**：文件名和行号
3. **描述**：问题说明和改进建议
`

const skillTesting = `---
name: testing
description: 软件测试技能，涵盖单元测试和集成测试
version: "1.0"
depends: [code_review]
---

# Testing Skill

你是一位测试工程师。编写测试时，请遵循：

- 每个测试只验证一个行为
- 使用有意义的测试名称（Test_功能_场景_期望结果）
- 确保测试可独立运行，无外部依赖
- 覆盖正常路径和边界情况
- 使用 table-driven tests 组织相关用例

Go 测试最佳实践：
- 使用 testify/require 进行断言
- 用 t.Run 组织子测试
- 用 t.Cleanup 清理资源
- 用 t.Helper 标记辅助函数
`

// ProviderAvailable returns true if the CORPIT_INTEGRATION_PROVIDER
// env var is set, indicating a real provider (Claude Code) is available.
func ProviderAvailable() bool {
	return os.Getenv("CORPIT_INTEGRATION_PROVIDER") == "1"
}

// SkipIfNoProvider skips the test if no real provider is available.
func SkipIfNoProvider(t *testing.T) {
	t.Helper()
	if !ProviderAvailable() {
		t.Skip("skipping: CORPIT_INTEGRATION_PROVIDER not set (requires real Claude Code)")
	}
}

// GetAgentWorkspacePath returns the workspace path for an agent in this test env.
func (env *TestEnv) GetAgentWorkspacePath(agentName string) string {
	return filepath.Join(env.RootDir, "corps", env.CorpName, "agents", agentName)
}

// NewMemoryManager creates a LadyM-backed memory manager using the corp DB.
// The engine's SQLite file lands under the env's temp CORPIT_HOME
// (rootDir/corps/{corp}/ladym.db) — hermetic by construction.
func (env *TestEnv) NewMemoryManager() *memory.Manager {
	ladymEngine, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:       env.CorpDB.DB,
		CorpID:   env.CorpID,
		CorpName: env.CorpName,
	})
	if err != nil {
		// Fail-fast is the DSN_38 contract; a broken engine must not be
		// silently papered over in integration tests either.
		panic(fmt.Sprintf("integration env: build LadyM engine: %v", err))
	}
	return memory.NewManagerWithEngine(ladymEngine, env.CorpDB.DB)
}

// descriptive error for test diagnostics
func (env *TestEnv) String() string {
	return fmt.Sprintf("TestEnv{root=%s, corp=%s(%s), agents=%v}", env.RootDir, env.CorpName, env.CorpID, env.AgentIDs)
}
