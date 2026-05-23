//go:build e2e

package e2e

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// E2EEnv wraps a full engine environment for end-to-end testing.
type E2EEnv struct {
	Engine   *engine.Engine
	DB       *sql.DB // corp DB raw handle
	GlobalDB *sql.DB // global DB raw handle
	TempDir  string
	CorpID   string
	Agents   map[string]*repository.Agent // name -> agent record
	Mock     *E2EMockProvider
	Cancel   context.CancelFunc
}

// SetupE2EEnv creates a fully-initialized E2E test environment with
// an in-memory SQLite database, migrated schema, a corp, 4 agents,
// and a started engine.
func SetupE2EEnv(t *testing.T) *E2EEnv {
	t.Helper()

	// Create temp directory for corp data
	tmpDir, err := os.MkdirTemp("", "corpit-e2e-*")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}

	// Save and override CORPIT_HOME
	prevHome := os.Getenv("CORPIT_HOME")
	os.Setenv("CORPIT_HOME", tmpDir)
	t.Cleanup(func() {
		if prevHome == "" {
			os.Unsetenv("CORPIT_HOME")
		} else {
			os.Setenv("CORPIT_HOME", prevHome)
		}
	})

	// Verify CORPIT_HOME is effective
	if config.HomeDir() != tmpDir {
		t.Fatalf("CORPIT_HOME not effective: got %s, want %s", config.HomeDir(), tmpDir)
	}

	// Open in-memory global DB.
	// In-memory SQLite databases are connection-local: each *sql.Conn gets
	// its own independent database.  To ensure all operations see the same
	// data, we pin the pool to a single connection via SetMaxOpenConns(1).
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

	// Open in-memory corp DB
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

	// Create engine
	cfg := config.DefaultConfig()
	eng := engine.NewEngine(cfg, globalDB.DB, corpDB.DB)

	// Override WorkspaceManager to use our test root
	eng.WorkspaceManager = engine.NewWorkspaceManager(filepath.Join(tmpDir, "corps"))

	// Create shared mock provider
	mock := NewE2EMockProvider()

	// Register the mock provider for each agent name so bootAgent can create it
	eng.ProviderRegistry.Register("e2e-mock", mockProviderFactory(mock))

	// Create provider config so resolveProviderAPIKey finds one (empty config is fine)
	provRepo := repository.NewProviderConfigRepo(globalDB.DB)
	_ = provRepo.Create(context.Background(), &repository.ProviderConfig{
		Name:    "e2e-mock",
		Type:    "e2e-mock",
		Config:  "{}",
		Enabled: true,
	})

	ctx, cancel := context.WithCancel(context.Background())

	env := &E2EEnv{
		Engine:   eng,
		DB:       corpDB.DB,
		GlobalDB: globalDB.DB,
		TempDir:  tmpDir,
		Agents:   make(map[string]*repository.Agent),
		Mock:     mock,
		Cancel:   cancel,
	}

	// Seed test data
	seedE2EData(t, env, ctx)

	// Start the engine (loads agents, creates runtimes)
	if err := eng.StartWithCorpID(ctx, env.CorpID); err != nil {
		env.Cleanup()
		t.Fatalf("start engine: %v", err)
	}

	return env
}

// Cleanup tears down the E2E environment: stops engine, closes DBs, removes temp dir.
func (env *E2EEnv) Cleanup() {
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

// seedE2EData creates a corp, departments, and 4 agents.
func seedE2EData(t *testing.T, env *E2EEnv, ctx context.Context) {
	t.Helper()

	// Create corp
	corp := &repository.Corp{
		Name:    "E2ETestCorp",
		Mission: "E2E testing corp for validating full system flows",
		Config:  "{}",
	}
	if err := env.Engine.CorpManager.CreateCorpRecord(ctx, corp); err != nil {
		t.Fatalf("create corp: %v", err)
	}
	env.CorpID = corp.ID
	env.Engine.SetCorpID(corp.ID)
	env.Engine.SetCorpInfo(corp.Name, corp.Mission)

	// Create departments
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

	// Create scheduler config
	schedRepo := repository.NewSchedulerConfigRepo(env.DB)
	_ = schedRepo.Create(ctx, &repository.SchedulerConfig{
		CorpID:            corp.ID,
		MaxTurnsPerRoom:   50,
		AgentThinkTimeout: "120s",
		IdleRoomTimeout:   "30m",
		DefaultStrategy:   "round-robin",
		StreamOutput:      true,
	})

	// Create 4 agents: CEO (Alice), VP (Bob), IC-Engineering (Charlie), IC-Design (Diana)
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
			Provider:     "e2e-mock",
			Model:        "",
			Personality:  personality,
			AllowedTools: []string{},
			ToolMode:     config.ToolModeRestricted,
		}
		cfgJSON, _ := json.Marshal(agentCfg)

		agentRec := &repository.Agent{
			CorpID:   corp.ID,
			DeptID:   def.DeptID,
			Name:     def.Name,
			Role:     def.Role,
			Level:    def.Level,
			Provider: "e2e-mock",
			Model:    "",
			Config:   string(cfgJSON),
			Status:   "idle",
		}
		if err := agentRepo.Create(ctx, agentRec); err != nil {
			t.Fatalf("create agent %s: %v", def.Name, err)
		}
		env.Agents[def.Name] = agentRec
	}
}

// AgentID returns the database ID for an agent by name.
func (env *E2EEnv) AgentID(name string) string {
	if a, ok := env.Agents[name]; ok {
		return a.ID
	}
	return ""
}

// AgentLevel returns the org level of the named agent.
func (env *E2EEnv) AgentLevel(name string) agent.OrgLevel {
	if a, ok := env.Agents[name]; ok {
		return agent.OrgLevel(a.Level)
	}
	return ""
}
