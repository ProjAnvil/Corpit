//go:build eval

package eval

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/mcp"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/tests/share"
)

// =====================================================================
// TC-S1 Scenario environment
//
// setupScriptedEnv (scripted_eval_test.go) shares share.SetupEngineEnv's
// TestCorp: 4 hand-seeded agents, no departments beyond two, no role
// templates. TC-S1 instead needs the REAL IT-company onboarding path:
//
//	SeedCorpFromWizard → 3 departments + 17 role templates + 4 default
//	agents → StartWithCorpID (production boot path) → case-Given hires a
//	NEW agent from a role template via Engine.HireAndBoot.
//
// share.SetupEngineEnv cannot host this (it seeds its own corp and boots
// before returning), so this builder mirrors its bootstrap mechanics but
// swaps seedData for SeedCorpFromWizard. Like share.SetupEngineEnv:
//
//   - CORPIT_HOME points at a temp dir (never the real ~/.corpit);
//   - the MCP bridge is wired before StartWithCorpID so agents carry the
//     production corpit_* tool set;
//   - the scripted provider is registered on the ENGINE's registry so
//     HireAgent requests with Provider="scripted" boot deterministically
//     (the seed templates' hardcoded "claude" agents boot on the real
//     Claude provider but are never contacted — no room membership, no
//     rules).
//
// The engine's UvManager is replaced with FakeUv: hello_world executes via
// the system python3 instead of `uv run` (no network, no uv bootstrap), and
// the script path is resolved repository-relative so the CWD-relative
// config.PyscriptsDir() never comes into play.
// =====================================================================

// scenarioCorpName is the IT company created by SeedCorpFromWizard.
const scenarioCorpName = "Corpit IT Scenario"

// scenarioSeededAgentNames mirrors engine.seedITCorp's default agents.
var scenarioSeededAgentNames = []string{"Alice Chen", "Bob Wu", "Diana Zhang", "Charlie Li"}

// scenarioSkillName is the workspace skill authored under the CEO's
// workspace before boot; the boot-time skill sync registers and
// system-grants it to the CEO, which qualifies her to Grant it to the new
// hire in the case's Given (DSN_33 grant chain).
const scenarioSkillName = "python-script-runner"

// setupScenarioEnv builds an eval environment whose corp was created by the
// production wizard seeding path. The caller owns env.Cleanup().
func setupScenarioEnv(t *testing.T, source *ScriptSource) *EvalEnv {
	t.Helper()

	// ScriptSource identity resolution is anchored on the construction-time
	// system prompt, so every agent that will ever boot under the scripted
	// provider must be registered BEFORE its HireAndBoot/boot call.
	for _, name := range scenarioSeededAgentNames {
		source.AddAgent(name)
	}

	// --- temp CORPIT_HOME (mirrors share.SetupEngineEnv) ---
	tmpDir, err := os.MkdirTemp("", "corpit-scenario-*")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}
	prevHome := os.Getenv("CORPIT_HOME")
	os.Setenv("CORPIT_HOME", tmpDir)
	t.Cleanup(func() {
		if prevHome == "" {
			os.Unsetenv("CORPIT_HOME")
		} else {
			os.Setenv("CORPIT_HOME", prevHome)
		}
	})
	if config.HomeDir() != tmpDir {
		t.Fatalf("CORPIT_HOME not effective: got %s, want %s", config.HomeDir(), tmpDir)
	}

	// --- databases (single-connection in-memory SQLite) ---
	globalDB, err := storage.OpenMemory()
	if err != nil {
		t.Fatalf("open global memory db: %v", err)
	}
	globalDB.SetMaxOpenConns(1)
	if err := storage.MigrateGlobal(globalDB.DB); err != nil {
		t.Fatalf("migrate global db: %v", err)
	}
	corpDB, err := storage.OpenMemory()
	if err != nil {
		t.Fatalf("open corp memory db: %v", err)
	}
	corpDB.SetMaxOpenConns(1)
	if err := storage.MigrateCorp(corpDB.DB); err != nil {
		t.Fatalf("migrate corp db: %v", err)
	}

	// --- engine + scripted provider on the ENGINE registry ---
	registry := provider.NewRegistry(nil)
	RegisterScriptedProvider(registry, source)
	factory := makeProviderFactory(registry, "scripted", "", "", "")

	cfg := config.DefaultConfig()
	eng := engine.NewEngine(cfg, globalDB.DB, corpDB.DB)
	eng.WorkspaceManager = engine.NewWorkspaceManager(filepath.Join(tmpDir, "corps"))
	eng.SetMCPBridge(mcp.NewServer(eng))
	eng.ProviderRegistry.Register("scripted", factory)

	// Provider config row so resolveProviderCredentials finds an enabled
	// (keyless) "scripted" record — mirrors share.SetupEngineEnv.
	provRepo := repository.NewProviderConfigRepo(globalDB.DB)
	_ = provRepo.Create(context.Background(), &repository.ProviderConfig{
		Name:    "scripted",
		Type:    "scripted",
		Config:  "{}",
		Enabled: true,
	})

	// CI-safe execution surface: python3 runs the real pyscripts; uv never
	// bootstraps, no network. Must be set before any agent can call
	// corpit_run_python_script; mcp.Server holds the same *engine.Engine
	// pointer, so the field swap is visible to the handler.
	eng.UvManager = NewFakeUv(t)

	ctx, cancel := context.WithCancel(context.Background())

	env := &EvalEnv{
		EngineEnv: &share.EngineEnv{
			Engine:   eng,
			DB:       corpDB.DB,
			GlobalDB: globalDB.DB,
			TempDir:  tmpDir,
			Agents:   make(map[string]*repository.Agent),
			Cancel:   cancel,
		},
	}

	// --- NEW CORP via the production IT-company template ---
	if err := eng.SeedCorpFromWizard(ctx, scenarioCorpName,
		"TC-S1 场景公司：验证新公司从模板种子到 agent 执行 Python 脚本的全链路", nil); err != nil {
		env.Cleanup()
		t.Fatalf("SeedCorpFromWizard: %v", err)
	}
	corps, err := eng.CorpManager.ListCorps(ctx)
	if err != nil || len(corps) == 0 {
		env.Cleanup()
		t.Fatalf("list seeded corps: %v (count %d)", err, len(corps))
	}
	env.CorpID = corps[0].ID
	eng.SetCorpID(env.CorpID)
	eng.SetCorpInfo(corps[0].Name, corps[0].Mission)

	// --- author the CEO's workspace skill BEFORE boot ---
	// seedITCorp leaves WorkspaceDir unpersisted on the DB record (it only
	// sets the in-memory field after CreateAgent), which would make the
	// boot-time skill sync skip every seeded agent. Persist the CEO's
	// workspace path so the PRODUCTION sync path runs end-to-end:
	// StartWithCorpID → syncSkillRegistry → SkillRegistry.Sync (scans
	// agents/<name>/skills/) → authorizeAgentSourceSkills (system grant).
	ceoWorkspace := eng.WorkspaceManager.GetWorkspacePath(scenarioCorpName, scenarioSeededAgentNames[0])
	ceoAg, err := eng.OrgManager.FindAgentByName(ctx, scenarioSeededAgentNames[0])
	if err != nil {
		env.Cleanup()
		t.Fatalf("find seeded CEO: %v", err)
	}
	ceoAg.WorkspaceDir = ceoWorkspace
	if err := eng.OrgManager.UpdateAgent(ctx, ceoAg); err != nil {
		env.Cleanup()
		t.Fatalf("persist CEO workspace dir: %v", err)
	}

	skillPath := filepath.Join(ceoWorkspace, "skills", scenarioSkillName+".md")
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		env.Cleanup()
		t.Fatalf("create CEO skills dir: %v", err)
	}
	skillContent := fmt.Sprintf(`---
name: %s
description: 通过 corpit_run_python_script 执行公司预注册的 Python 脚本并解读输出。
---

# Python 脚本执行

使用 corpit_run_python_script 工具运行公司预注册脚本（如 hello_world），
参数通过 args 对象传入，结果以 JSON 返回。
`, scenarioSkillName)
	if err := os.WriteFile(skillPath, []byte(skillContent), 0o644); err != nil {
		env.Cleanup()
		t.Fatalf("write CEO skill file: %v", err)
	}

	// --- production boot path (loads agents, syncs skills, boots runtimes) ---
	if err := eng.StartWithCorpID(ctx, env.CorpID); err != nil {
		env.Cleanup()
		t.Fatalf("StartWithCorpID: %v", err)
	}

	// Seed agents into the eval lookup tables (the hired agent is added by
	// the case Given after HireAndBoot).
	for _, name := range scenarioSeededAgentNames {
		ag, err := eng.OrgManager.FindAgentByName(ctx, name)
		if err != nil {
			env.Cleanup()
			t.Fatalf("find seeded agent %s: %v", name, err)
		}
		env.Agents[name] = ag
	}
	nameToID := make(map[string]string, len(env.Agents))
	for name, agent := range env.Agents {
		nameToID[name] = agent.ID
	}
	env.Deps = &EvalDeps{
		AgentNameToID: nameToID,
		Registry:      eng.AgentRegistry,
		ToolResults:   source.Results(),
	}

	// Same rationale as setupScriptedEnv: the orchestrator's auto-decompose
	// pipeline races with scenario cases.
	if eng.TaskOrchestrator != nil {
		eng.TaskOrchestrator.Stop()
	}

	return env
}
