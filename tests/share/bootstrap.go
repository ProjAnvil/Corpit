// Package share provides common test-environment bootstrap logic shared
// between the e2e test suite (//go:build e2e) and the eval test suite
// (//go:build eval).  This package has no build tag so that both suites
// can import it regardless of which tags are active.
package share

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/mcp"
	"github.com/ProjAnvil/Corpit/internal/observer"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// TestingT is a minimal interface satisfied by *testing.T (and other
// testing-utility types).  It allows share functions to work in any
// build-tag context without a hard dependency on *testing.T.
type TestingT interface {
	Helper()
	Fatalf(format string, args ...any)
	Cleanup(func())
}

// EngineEnv wraps a full engine environment for testing.
type EngineEnv struct {
	Engine   *engine.Engine
	DB       *sql.DB // corp DB raw handle
	GlobalDB *sql.DB // global DB raw handle
	TempDir  string
	CorpID   string
	Agents   map[string]*repository.Agent // name -> agent record
	Cancel   context.CancelFunc
}

// BootstrapOptions configures the shared engine bootstrap.
type BootstrapOptions struct {
	// ProviderFactory registers as the named provider in the engine's
	// ProviderRegistry.  Pass nil to skip registration.
	ProviderFactory provider.ProviderFactory

	// ProviderName is the name under which ProviderFactory is registered
	// and the value stored in each seeded agent's Provider field.
	ProviderName string

	// ProviderConfigJSON is stored as the provider config record (used
	// by resolveProviderAPIKey).  Use "{}" for an empty config.
	ProviderConfigJSON string

	// ProviderModel is the model stored in each seeded agent's Model
	// field.  Empty string means "use provider default".
	ProviderModel string

	// Partner is the langchain partner backend (anthropic/openai/ollama).
	// When non-empty, a "partner" key is injected into each agent's config
	// JSON so that engine.bootAgent can read it and set opts.Partner.
	// Empty string means no "partner" key is written (backward compatible).
	Partner string

	// EnableMCP controls whether the MCP tool bridge is wired onto the
	// engine before StartWithCorpID boots agents.  When true,
	// eng.SetMCPBridge(mcp.NewServer(eng)) is called so agents receive the
	// production corpit_* MCP tool set (including name-aware tools like
	// corpit_invite_agent).  When false (default), the MCP bridge is nil
	// and agents fall back to legacy built-in tools — preserving the
	// existing behavior for e2e suites that use mock providers.
	EnableMCP bool

	// ToolObserver, when non-nil, is registered as a tool-call trace aspect
	// on the MCP server created for EnableMCP environments.  The eval suite
	// uses it to feed its ToolResultRecorder from the bridge itself, so
	// scripted and real-LLM modes record tool outcomes identically.
	ToolObserver observer.ToolObserver
}

// SetupEngineEnv creates a fully-initialized test environment with
// an in-memory SQLite database, migrated schema, a corp, 4 agents,
// and a started engine.  The provider for each agent is set from opts.
//
// The caller is responsible for calling env.Cleanup() (typically via
// defer).
func SetupEngineEnv(t TestingT, opts BootstrapOptions) *EngineEnv {
	t.Helper()

	// --- temp directory + CORPIT_HOME ---

	tmpDir, err := os.MkdirTemp("", "corpit-test-*")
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

	// --- databases ---

	// In-memory SQLite databases are connection-local: each *sql.Conn
	// gets its own independent database.  To ensure all operations see
	// the same data, we pin the pool to a single connection via
	// SetMaxOpenConns(1).
	globalDB, err := storage.OpenMemory()
	if err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("open global memory db: %v", err)
	}
	globalDB.SetMaxOpenConns(1)
	if err := storage.MigrateGlobal(globalDB.DB); err != nil {
		globalDB.Close()
		os.RemoveAll(tmpDir)
		t.Fatalf("migrate global db: %v", err)
	}

	corpDB, err := storage.OpenMemory()
	if err != nil {
		globalDB.Close()
		os.RemoveAll(tmpDir)
		t.Fatalf("open corp memory db: %v", err)
	}
	corpDB.SetMaxOpenConns(1)
	if err := storage.MigrateCorp(corpDB.DB); err != nil {
		corpDB.Close()
		globalDB.Close()
		os.RemoveAll(tmpDir)
		t.Fatalf("migrate corp db: %v", err)
	}

	// --- engine ---

	cfg := config.DefaultConfig()
	eng := engine.NewEngine(cfg, globalDB.DB, corpDB.DB)
	eng.WorkspaceManager = engine.NewWorkspaceManager(filepath.Join(tmpDir, "corps"))

	// Wire the MCP tool bridge so bootAgent installs the production
	// corpit_* tool set (superset of legacy tools, includes name-aware
	// variants like corpit_invite_agent).  Must be set before
	// StartWithCorpID because that is when bootAgent reads e.mcpBridge.
	if opts.EnableMCP {
		eng.SetMCPBridge(mcp.NewServer(eng, mcp.WithToolObserver(opts.ToolObserver)))
	}

	// Register provider factory if provided.
	if opts.ProviderFactory != nil {
		eng.ProviderRegistry.Register(opts.ProviderName, opts.ProviderFactory)
	}

	// Create provider config record so resolveProviderAPIKey finds one.
	provRepo := repository.NewProviderConfigRepo(globalDB.DB)
	_ = provRepo.Create(context.Background(), &repository.ProviderConfig{
		Name:    opts.ProviderName,
		Type:    opts.ProviderName,
		Config:  opts.ProviderConfigJSON,
		Enabled: true,
	})

	ctx, cancel := context.WithCancel(context.Background())

	env := &EngineEnv{
		Engine:   eng,
		DB:       corpDB.DB,
		GlobalDB: globalDB.DB,
		TempDir:  tmpDir,
		Agents:   make(map[string]*repository.Agent),
		Cancel:   cancel,
	}

	// Seed corp, departments, and 4 agents.
	seedData(t, env, ctx, opts.ProviderName, opts.ProviderModel, opts.Partner)

	// Start the engine (loads agents, creates runtimes).
	if err := eng.StartWithCorpID(ctx, env.CorpID); err != nil {
		env.Cleanup()
		t.Fatalf("start engine: %v", err)
	}
	// Agent runtimes assemble asynchronously. E2E flows assert against a
	// populated registry, so wait for that phase before handing back the env.
	if err := eng.WaitForAgentBoots(ctx); err != nil {
		env.Cleanup()
		t.Fatalf("wait for agent boots: %v", err)
	}

	return env
}

// Cleanup tears down the environment: stops engine, cancels context,
// closes DBs, and removes the temp directory.
func (env *EngineEnv) Cleanup() {
	if env.Engine != nil {
		env.Engine.Stop()
	}
	if env.Cancel != nil {
		env.Cancel()
	}
	if env.DB != nil {
		env.DB.Close()
	}
	if env.GlobalDB != nil {
		env.GlobalDB.Close()
	}
	if env.TempDir != "" {
		os.RemoveAll(env.TempDir)
	}
}

// AgentID returns the database ID for an agent by name.
func (env *EngineEnv) AgentID(name string) string {
	if a, ok := env.Agents[name]; ok {
		return a.ID
	}
	return ""
}

// AgentLevel returns the org level of the named agent.
func (env *EngineEnv) AgentLevel(name string) agent.OrgLevel {
	if a, ok := env.Agents[name]; ok {
		return agent.OrgLevel(a.Level)
	}
	return ""
}

// seedData creates a corp, departments, and 4 agents (Alice/CEO,
// Bob/VP, Charlie/IC-Engineering, Diana/IC-Design).
// Each agent's provider and model are set from the given values.
// When partner is non-empty, a "partner" key is injected into each agent's
// config JSON so that engine.bootAgent can read it for langchain providers.
func seedData(t TestingT, env *EngineEnv, ctx context.Context, providerName, modelName, partner string) {
	t.Helper()

	corp := &repository.Corp{
		Name:    "TestCorp",
		Mission: "Testing corp for validating full system flows",
		Config:  "{}",
	}
	if err := env.Engine.CorpManager.CreateCorpRecord(ctx, corp); err != nil {
		t.Fatalf("create corp: %v", err)
	}
	env.CorpID = corp.ID
	env.Engine.SetCorpID(corp.ID)
	env.Engine.SetCorpInfo(corp.Name, corp.Mission)

	engDept := &repository.Department{
		CorpID:      corp.ID,
		Name:        "Engineering",
		Description: "Engineering department",
	}
	designDept := &repository.Department{
		CorpID:      corp.ID,
		Name:        "Design",
		Description: "Design department",
	}
	deptRepo := repository.NewDeptRepo(env.DB)
	if err := deptRepo.Create(ctx, engDept); err != nil {
		t.Fatalf("create engineering dept: %v", err)
	}
	if err := deptRepo.Create(ctx, designDept); err != nil {
		t.Fatalf("create design dept: %v", err)
	}

	schedRepo := repository.NewSchedulerConfigRepo(env.DB)
	_ = schedRepo.Create(ctx, &repository.SchedulerConfig{
		CorpID:            corp.ID,
		MaxTurnsPerRoom:   50,
		AgentThinkTimeout: "120s",
		IdleRoomTimeout:   "30m",
		StreamOutput:      true,
	})

	type agentDef struct {
		Name        string
		Role        string
		Level       string
		DeptID      string
		Temperament string
	}
	agents := []agentDef{
		{Name: "Alice", Role: "CEO", Level: "CEO", DeptID: engDept.ID, Temperament: "steady"},
		{Name: "Bob", Role: "VP of Engineering", Level: "VP", DeptID: engDept.ID, Temperament: "steady"},
		{Name: "Charlie", Role: "Software Engineer", Level: "IC", DeptID: engDept.ID, Temperament: "balanced"},
		{Name: "Diana", Role: "UI Designer", Level: "IC", DeptID: designDept.ID, Temperament: "lively"},
	}

	agentRepo := repository.NewAgentRepo(env.DB)

	for _, def := range agents {
		personality := config.PersonalityConfig{
			Persona:     fmt.Sprintf("I am %s, the %s.", def.Name, def.Role),
			Temperament: def.Temperament,
		}
		agentCfg := config.AgentConfig{
			Name:         def.Name,
			Role:         def.Role,
			Level:        def.Level,
			Provider:     providerName,
			Model:        modelName,
			Personality:  personality,
			AllowedTools: []string{},
			ToolMode:     config.ToolModeRestricted,
		}
		cfgJSON, _ := json.Marshal(agentCfg)

		// Inject "partner" key into the agent config JSON for langchain
		// providers. bootAgent reads this key (engine.go:702-710) to set
		// opts.Partner before creating the provider. When partner is empty
		// the JSON is left untouched (backward compatible for non-langchain
		// providers and e2e mock tests).
		if partner != "" {
			var raw map[string]any
			if json.Unmarshal(cfgJSON, &raw) == nil {
				raw["partner"] = partner
				if enriched, err := json.Marshal(raw); err == nil {
					cfgJSON = enriched
				}
			}
		}

		agentRec := &repository.Agent{
			CorpID:   corp.ID,
			DeptID:   def.DeptID,
			Name:     def.Name,
			Role:     def.Role,
			Level:    def.Level,
			Provider: providerName,
			Model:    modelName,
			Config:   string(cfgJSON),
			Status:   "idle",
		}
		if err := agentRepo.Create(ctx, agentRec); err != nil {
			t.Fatalf("create agent %s: %v", def.Name, err)
		}
		env.Agents[def.Name] = agentRec
	}
}
