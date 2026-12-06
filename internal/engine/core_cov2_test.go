package engine

// Core-coverage tests (batch 2): engine.go boot/credentials/config/hire paths.

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Start / StartWithCorpID -------------------------------------------------

func TestCcStart_NoCorps(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })
	t.Setenv("CORPIT_HOME", t.TempDir())

	eng := NewEngine(&config.Config{}, db.DB, db.DB)
	err = eng.Start(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no corp found")
}

func TestCcStart_DelegatesToFirstCorp(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })
	t.Setenv("CORPIT_HOME", t.TempDir())

	eng := NewEngine(&config.Config{}, db.DB, db.DB)
	ctx := context.Background()
	corp, err := eng.CorpManager.CreateCorp(ctx, "SoloCorp", "m")
	require.NoError(t, err)

	// Install a capturing claude factory so agent boot never needs a real CLI.
	reg, _ := newCapturingRegistry(t, "langchain", repository.NewProviderConfigRepo(db.DB))
	eng.ProviderRegistry = reg
	ag := &repository.Agent{
		CorpID: corp.ID, Name: "Boot", Role: "CEO", Level: "CEO",
		Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}", Status: "idle",
	}
	require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, ag))

	require.NoError(t, eng.Start(ctx))
	t.Cleanup(func() { eng.Stop() })
	assert.Equal(t, EngineStatusRunning, eng.Status())
	assert.Equal(t, corp.ID, eng.CorpID())
}

func TestCcStartWithCorpID_CorpNotFound(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	err := eng.StartWithCorpID(context.Background(), "ghost-corp")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get corp")
}

func TestCcStartWithCorpID_BrokenMemoryEngineConfig(t *testing.T) {
	eng, _, db := ccReadyEngine(t)
	ctx := context.Background()
	bad := &repository.Corp{Name: "BadMemCorp", Mission: "m", Config: `{"memory_engine":{"type":"removed_engine"}}`}
	require.NoError(t, repository.NewCorpRepo(db.DB).Create(ctx, bad))

	err := eng.StartWithCorpID(ctx, bad.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "init LadyM memory engine")
}

func TestCcStartWithCorpID_ListAgentsFailure(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	// Swap in an OrgManager backed by a closed DB so ListAgents fails while
	// everything else (corp lookup, LadyM) keeps working.
	closed, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, closed.Close())
	eng.OrgManager = NewOrgManager(repository.NewAgentRepo(closed.DB), repository.NewDeptRepo(closed.DB), corp.ID, eng.EventBus)

	err = eng.StartWithCorpID(ctx, corp.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "load agents")
}

func TestCcStartWithCorpID_LogFileOpenFailures(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	// Pre-create the three log targets as directories so OpenFile fails and
	// the warn branches fire. Startup must still succeed.
	logDir := config.CorpLogDir(corp.Name)
	for _, name := range []string{"provider.log", "agent.log", "scheduler.log"} {
		require.NoError(t, os.MkdirAll(filepath.Join(logDir, name), 0o755))
	}

	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
	t.Cleanup(func() { eng.Stop() })
	assert.Nil(t, eng.logFile)
	assert.Nil(t, eng.agentLogFile)
	assert.Nil(t, eng.schedulerLogFile)
}

// ccBootEnv is a full-boot engine: capturing claude provider factory, one
// agent row, optional memories/skills seeded before Start.
type ccBootEnv struct {
	eng  *Engine
	corp *repository.Corp
	db   *sql.DB
	cap  *capturedOpts
}

func ccNewBootEnv(t *testing.T, mutate func(cfg *config.Config)) *ccBootEnv {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	// encryption_keys lives in ddlGlobalV3 — create + seed like production init.
	_, err = db.DB.Exec(`CREATE TABLE IF NOT EXISTS encryption_keys (
		id          TEXT PRIMARY KEY,
		public_key  TEXT NOT NULL,
		private_key TEXT NOT NULL,
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
	)`)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	if mutate != nil {
		mutate(cfg)
	}
	eng := NewEngine(cfg, db.DB, db.DB)

	kp, err := crypto.GenerateKeyPair()
	require.NoError(t, err)
	require.NoError(t, eng.EncryptionKeyRepo.Create(context.Background(), &repository.EncryptionKey{
		ID: "cc-key", PublicKey: kp.PublicKeyPEM, PrivateKey: kp.PrivateKeyPEM,
	}))

	corp, err := eng.CorpManager.CreateCorp(context.Background(), "BootCorp", "boot")
	require.NoError(t, err)

	reg, cap := newCapturingRegistry(t, "langchain", repository.NewProviderConfigRepo(db.DB))
	eng.ProviderRegistry = reg
	return &ccBootEnv{eng: eng, corp: corp, db: db.DB, cap: cap}
}

func (e *ccBootEnv) addAgent(t *testing.T, name, level, cfgJSON, workspaceDir string) *repository.Agent {
	t.Helper()
	ag := &repository.Agent{
		CorpID: e.corp.ID, Name: name, Role: "R", Level: level,
		Provider: "langchain", Model: "claude-sonnet-4-5", Config: cfgJSON, Status: "idle",
		WorkspaceDir: workspaceDir,
	}
	require.NoError(t, repository.NewAgentRepo(e.db).Create(context.Background(), ag))
	return ag
}

func TestCcStartWithCorpID_FullBootWithSandboxAndSkills(t *testing.T) {
	env := ccNewBootEnv(t, func(cfg *config.Config) {
		cfg.Features.ContextAssemblerEnabled = true
		cfg.Features.ContextMemoryEnabled = true
		cfg.Features.ContextBudgetTotal = 8000
	})
	eng, corp := env.eng, env.corp
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	wsDir := t.TempDir()
	skillsDir := filepath.Join(wsDir, "skills")
	require.NoError(t, os.MkdirAll(skillsDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(skillsDir, "cc-boot-skill.md"),
		[]byte("---\nname: cc-boot-skill\ndescription: boot skill\n---\nBe helpful."), 0o644))
	ag := env.addAgent(t, "Supervised Sam", "IC",
		`{"permission_mode":"supervised","allowed_tools":["t1"]}`, wsDir)

	// Seed an encrypted langchain/anthropic credential row so bootAgent wires APIKey+BaseURL.
	ek, err := eng.EncryptionKeyRepo.Get(ctx)
	require.NoError(t, err)
	enc, err := crypto.Encrypt(ek.PublicKey, "sk-cc-boot")
	require.NoError(t, err)
	raw, err := json.Marshal(map[string]string{
		"api_key_encrypted": enc, "base_url": "https://cc.example", "partner": "anthropic",
	})
	require.NoError(t, err)
	require.NoError(t, repository.NewProviderConfigRepo(env.db).Create(ctx, &repository.ProviderConfig{
		Name: "langchain-anthropic", Type: "langchain", Config: string(raw), Enabled: true,
	}))

	// Seed a granted skill.
	skillRepo := repository.NewSkillRegistryRepo(env.db)
	sk := &repository.Skill{
		CorpID: corp.ID, Name: "cc-skill", Source: "workspace",
		Description: "d", FilePath: filepath.Join(wsDir, "skills", "cc-skill.md"),
		Enabled: true,
	}
	require.NoError(t, skillRepo.UpsertSkill(ctx, sk))
	require.NoError(t, skillRepo.GrantAgentSkill(ctx, ag.ID, sk.ID, "system"))

	// Attach LadyM once so we can pre-store a memory that survives the reload
	// inside StartWithCorpID (LadyM persists into the corp's ladym.db).
	require.NoError(t, eng.ReloadMemoryEngine(ctx, corp.ID))
	_, err = eng.MemoryManager.Store(ctx, ag.ID, memory.ScopeAgent, "fact", "boot memory", 0.9, nil)
	require.NoError(t, err)

	eng.EnableSandboxEnforcement = true
	eng.SandboxReadMode = ReadDeny

	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))

	// Agent booted and registered.
	rt, ok := eng.AgentRegistry.Get(ag.ID)
	require.True(t, ok, "agent should be registered after boot")
	assert.NotNil(t, rt.GetProvider())

	// Captured opts: credentials, enforcer, approval callback, skills side effects.
	require.NotNil(t, env.cap.opts)
	assert.Equal(t, "sk-cc-boot", env.cap.opts.APIKey)
	assert.Equal(t, "https://cc.example", env.cap.opts.BaseURL)
	assert.NotNil(t, env.cap.opts.SandboxEnforcer, "sandbox enforcer must be wired")
	assert.NotNil(t, env.cap.opts.ToolApprovalCallback, "supervised tier must carry approval callback")
	assert.Equal(t, config.PermissionModeSupervised, env.cap.opts.PermissionMode)
	assert.NotEmpty(t, env.cap.opts.AddDirs, "agent workspace zone should extend AddDirs")
	assert.NotNil(t, eng.schedulerLogger, "corp scheduler logger should be live")

	// ContextAssembler cache was populated by the boot-driven flags.
	eng.ResetContextAssemblers()
	assert.Nil(t, eng.contextAssemblers)

	// StartConversation exercises the assembler wiring + scheduler registry.
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "boot-room", "p", "human")
	require.NoError(t, err)
	sched := eng.StartConversation(ctx, room.ID, eng.ConversationConfigFromSettings())
	assert.True(t, eng.IsSchedulerRunning(room.ID))
	eng.StopConversation(room.ID)
	_ = sched

	// Cached assembler hit (second call with same limit).
	a1 := eng.getOrCreateContextAssembler(20)
	a2 := eng.getOrCreateContextAssembler(20)
	assert.Same(t, a1, a2)
}

func TestCcBootAgent_MCPBridgeTools(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()

	reg, cap := newCapturingRegistry(t, "langchain", repository.NewProviderConfigRepo(eng.GlobalDB))
	eng.ProviderRegistry = reg
	eng.SetMCPBridge(ccMCPBridge{})
	rec := newClaudeBootAgentRecord(config.PermissionModeOpen)
	require.NoError(t, eng.bootAgent(ctx, rec))

	require.NotNil(t, cap.opts)
	found := false
	for _, tl := range cap.opts.Tools {
		if tl.Name == "cc_bridge_tool" {
			found = true
		}
	}
	assert.True(t, found, "MCP bridge tool should be provisioned")
}

// ccMCPBridge is a minimal MCPToolBridge stub.
type ccMCPBridge struct{}

func (ccMCPBridge) AsProviderTools(agentID, agentName, corpID string) []provider.ToolDefinition {
	return []provider.ToolDefinition{{
		Name:        "cc_bridge_tool",
		Description: "bridge tool",
		Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			return toolTextResult("ok"), nil
		},
	}}
}

func TestCcBootAgent_CredentialResolutionFailure(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()
	eng.SetCorpInfo("CredCorp", "m")

	// A langchain row whose api_key_encrypted cannot be decrypted.
	raw, err := json.Marshal(map[string]string{"api_key_encrypted": "!!!not-ciphertext!!!", "partner": "anthropic"})
	require.NoError(t, err)
	require.NoError(t, repository.NewProviderConfigRepo(eng.GlobalDB).Create(ctx, &repository.ProviderConfig{
		Name: "langchain-anthropic", Type: "langchain", Config: string(raw), Enabled: true,
	}))

	rec := newClaudeBootAgentRecord("")
	err = eng.bootAgent(ctx, rec)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resolve provider credentials")
}

func TestCcBootAgent_UnknownProvider(t *testing.T) {
	eng := newPartnerTestEngine(t)
	eng.SetCorpInfo("NoProvCorp", "m")
	rec := newClaudeBootAgentRecord("")
	rec.Provider = "cc-unknown-provider"
	err := eng.bootAgent(context.Background(), rec)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create provider")
}

// --- resolveProviderCredentials error paths -----------------------------------

func TestCcResolveProviderCredentials_ErrorPaths(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()

	// Row with malformed JSON is skipped silently.
	require.NoError(t, repository.NewProviderConfigRepo(eng.GlobalDB).Create(ctx, &repository.ProviderConfig{
		Name: "badjson", Type: "claude", Config: "not-json", Enabled: true,
	}))
	key, base, _, _, err := eng.resolveProviderCredentials(ctx, "claude", "")
	require.NoError(t, err)
	assert.Empty(t, key)
	assert.Empty(t, base)

	// Row with a key but no encryption_keys row → Get error.
	eng2 := newPartnerTestEngine(t)
	_, err = eng2.GlobalDB.Exec("DELETE FROM encryption_keys")
	require.NoError(t, err)
	raw, _ := json.Marshal(map[string]string{"api_key_encrypted": "whatever"})
	require.NoError(t, repository.NewProviderConfigRepo(eng2.GlobalDB).Create(ctx, &repository.ProviderConfig{
		Name: "claude", Type: "claude", Config: string(raw), Enabled: true,
	}))
	_, _, _, _, err = eng2.resolveProviderCredentials(ctx, "claude", "")
	require.Error(t, err)

	// ListConfigs on a closed DB → error.
	db3, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db3.DB))
	eng3 := NewEngine(&config.Config{}, db3.DB, db3.DB)
	require.NoError(t, db3.Close())
	_, _, _, _, err = eng3.resolveProviderCredentials(ctx, "claude", "")
	require.Error(t, err)

	// Nil EncryptionKeyRepo → legitimate empty resolution.
	eng4 := NewEngine(&config.Config{}, eng.GlobalDB, eng.GlobalDB)
	eng4.EncryptionKeyRepo = nil
	k, b, _, _, err := eng4.resolveProviderCredentials(ctx, "claude", "")
	require.NoError(t, err)
	assert.Empty(t, k)
	assert.Empty(t, b)
}

func TestCcComputeDisabledBuiltins_NilPermissionManager(t *testing.T) {
	eng := newPartnerTestEngine(t)
	eng.PermissionManager = nil
	got := eng.computeDisabledBuiltins("a", []string{"Write"})
	assert.Equal(t, []string{"Write"}, got)
}

// --- *ConfigFromSettings family ------------------------------------------------

func ccSetSchedulerConfig(t *testing.T, db *sql.DB, corpID string, sc *repository.SchedulerConfig) {
	t.Helper()
	repo := repository.NewSchedulerConfigRepo(db)
	sc.CorpID = corpID
	if existing, err := repo.GetByCorpID(context.Background(), corpID); err == nil && existing != nil {
		sc.ID = existing.ID
		require.NoError(t, repo.Update(context.Background(), sc))
		return
	}
	require.NoError(t, repo.Create(context.Background(), sc))
}

func TestCcConversationConfigFromSettings(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)

	// No corpID bound → defaults.
	eng.SetCorpID("")
	cfg := eng.ConversationConfigFromSettings()
	assert.Equal(t, DefaultConversationConfig().MaxTurns, cfg.MaxTurns)

	eng.SetCorpID(corp.ID)
	ccSetSchedulerConfig(t, db.DB, corp.ID, &repository.SchedulerConfig{
		CorpID: corp.ID, MaxTurnsPerRoom: 7,
		AgentThinkTimeout: "11s", IdleRoomTimeout: "22m", StreamOutput: false,
	})
	cfg = eng.ConversationConfigFromSettings()
	assert.Equal(t, 7, cfg.MaxTurns)
	assert.Equal(t, 11*time.Second, cfg.ThinkTimeout)
	assert.Equal(t, 22*time.Minute, cfg.IdleTimeout)
	assert.False(t, cfg.StreamOutput)

	// Unparseable durations keep the previous (default) values.
	ccSetSchedulerConfig(t, db.DB, corp.ID, &repository.SchedulerConfig{
		CorpID: corp.ID, MaxTurnsPerRoom: 0,
		AgentThinkTimeout: "bogus", IdleRoomTimeout: "nope", StreamOutput: true,
	})
	cfg = eng.ConversationConfigFromSettings()
	assert.Equal(t, DefaultConversationConfig().MaxTurns, cfg.MaxTurns)
	assert.Equal(t, DefaultConversationConfig().ThinkTimeout, cfg.ThinkTimeout)
	assert.Equal(t, DefaultConversationConfig().IdleTimeout, cfg.IdleTimeout)
	assert.True(t, cfg.StreamOutput)
}

func TestCcEventDrivenConfigFromSettings(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)
	eng.SetCorpID(corp.ID)
	ccSetSchedulerConfig(t, db.DB, corp.ID, &repository.SchedulerConfig{
		CorpID: corp.ID, MaxTurnsPerRoom: 9,
		AgentThinkTimeout: "3s", IdleRoomTimeout: "4m", StreamOutput: false,
	})
	cfg := eng.EventDrivenConfigFromSettings()
	assert.Equal(t, 9, cfg.MaxTurns)
	assert.Equal(t, 3*time.Second, cfg.ThinkTimeout)
	assert.Equal(t, 4*time.Minute, cfg.IdleTimeout)
	assert.False(t, cfg.StreamOutput)

	// No corp → defaults.
	eng.SetCorpID("")
	d := eng.EventDrivenConfigFromSettings()
	assert.Equal(t, DefaultEventDrivenConfig().MaxTurns, d.MaxTurns)
}

func TestCcAutoChatConfigFromSettings(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)
	eng.SetCorpID(corp.ID)
	ccSetSchedulerConfig(t, db.DB, corp.ID, &repository.SchedulerConfig{
		CorpID: corp.ID, MaxTurnsPerRoom: 12,
		AgentThinkTimeout: "5s", IdleRoomTimeout: "6m", StreamOutput: true,
	})
	cfg := eng.AutoChatConfigFromSettings()
	assert.Equal(t, 12, cfg.MaxTurns)
	assert.Equal(t, 5*time.Second, cfg.ThinkTimeout)
	assert.Equal(t, 6*time.Minute, cfg.IdleTimeout)
	assert.True(t, cfg.StreamOutput)

	eng.SetCorpID("")
	d := eng.AutoChatConfigFromSettings()
	assert.Equal(t, DefaultAutoChatConfig().MaxTurns, d.MaxTurns)

	// Engine without scheduler repo (bare struct) → defaults.
	bare := &Engine{}
	assert.Equal(t, DefaultAutoChatConfig().ThinkTimeout, bare.AutoChatConfigFromSettings().ThinkTimeout)
	assert.Equal(t, DefaultEventDrivenConfig().ThinkTimeout, bare.EventDrivenConfigFromSettings().ThinkTimeout)
	assert.Equal(t, DefaultConversationConfig().ThinkTimeout, bare.ConversationConfigFromSettings().ThinkTimeout)
}

// --- ReloadMemoryEngine / accessors ---------------------------------------------

func TestCcReloadMemoryEngine_ErrorPaths(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	err := eng.ReloadMemoryEngine(context.Background(), "ghost")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get corp")
}

func TestCcReloadMemoryEngine_NilManager(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	eng.MemoryManager = nil
	require.NoError(t, eng.ReloadMemoryEngine(context.Background(), corp.ID))
	assert.NotNil(t, eng.MemoryManager)
}

func TestCcEngineAccessors(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	assert.Equal(t, "CcCorp", eng.CorpName())
	assert.Equal(t, "core coverage", eng.CorpMission())
	eng.SetCorpInfo("N", "M")
	assert.Equal(t, "N", eng.CorpName())
	assert.Equal(t, "M", eng.CorpMission())
	eng.SetCorpID("cid")
	assert.Equal(t, "cid", eng.CorpID())
	eng.SetMCPBridge(nil)
	assert.Equal(t, EngineStatusStopped, eng.Status())
}

// --- HireAndBoot / FireAndShutdown / RebootAgent --------------------------------

func TestCcHireAndBoot_NilOrgManager(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	eng.OrgManager = nil
	_, err := eng.HireAndBoot(context.Background(), HireRequest{Name: "X"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "org manager not initialized")
}

func TestCcHireAndBoot_DeptNotFound(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	_, err := eng.HireAndBoot(context.Background(), HireRequest{Name: "X", DeptName: "ghost-dept"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "department not found")
}

func TestCcHireAndBoot_WorkspaceFailure(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	eng.SetCorpInfo("bad\x00corp", "m")
	rec, err := eng.HireAndBoot(context.Background(), HireRequest{Name: "X", Role: "R", Level: "IC"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create workspace")
	assert.NotNil(t, rec, "agent record should still be returned")
}

func TestCcHireAndBoot_BootFailure(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	rec, err := eng.HireAndBoot(context.Background(), HireRequest{
		Name: "NoProv", Role: "R", Level: "IC", Provider: "cc-missing",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boot agent")
	assert.NotNil(t, rec)
	_ = corp
}

func TestCcHireAndBoot_Success(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: corp.ID, Name: "Eng", Description: "d"}
	require.NoError(t, repository.NewDeptRepo(db.DB).Create(ctx, dept))

	reg, _ := newCapturingRegistry(t, "langchain", repository.NewProviderConfigRepo(eng.GlobalDB))
	eng.ProviderRegistry = reg

	rec, err := eng.HireAndBoot(ctx, HireRequest{
		Name: "Hired", Role: "Dev", Level: "IC", DeptID: dept.ID,
		Provider: "langchain", Persona: "p", Temperament: "steady",
	})
	require.NoError(t, err)
	assert.NotEmpty(t, rec.WorkspaceDir)
	_, ok := eng.AgentRegistry.Get(rec.ID)
	assert.True(t, ok)
}

func TestCcFireAndShutdown_NilOrgManager(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	eng.OrgManager = nil
	err := eng.FireAndShutdown(context.Background(), "a")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "org manager not initialized")
}

func TestCcRebootAgent_NotFound(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	err := eng.RebootAgent(context.Background(), "ghost")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get agent for reboot")
}

// --- AI settings ---------------------------------------------------------------

func TestCcAISettings(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)
	ctx := context.Background()

	// Defaults with no corp bound.
	eng.SetCorpID("")
	s := eng.GetAISettings(ctx)
	assert.True(t, s.StreamOutput)
	assert.Equal(t, string(provider.BackendLangChain), s.AgentBackend)

	err := eng.UpdateAISettings(ctx, AISettings{StreamOutput: true})
	require.Error(t, err, "no corp bound → repo error")

	eng.SetCorpID(corp.ID)
	ccSetSchedulerConfig(t, db.DB, corp.ID, &repository.SchedulerConfig{
		CorpID: corp.ID, StreamOutput: false,
	})

	// Empty backend/partner keep their current values.
	require.NoError(t, eng.UpdateAISettings(ctx, AISettings{StreamOutput: false}))
	got := eng.GetAISettings(ctx)
	assert.False(t, got.StreamOutput)
	assert.Equal(t, string(provider.BackendLangChain), got.AgentBackend)
	assert.Equal(t, provider.PartnerAnthropic, got.LangChainPartner)

	require.NoError(t, eng.UpdateAISettings(ctx, AISettings{
		StreamOutput: true, AgentBackend: "langchain", LangChainPartner: "openai",
	}))
	got = eng.GetAISettings(ctx)
	assert.True(t, got.StreamOutput)
	assert.Equal(t, "langchain", got.AgentBackend)
	assert.Equal(t, "openai", got.LangChainPartner)
}

// --- RecordAudit --------------------------------------------------------------

func TestCcRecordAudit(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)
	ctx := context.Background()
	require.NoError(t, eng.RecordAudit(ctx, "cc-agent", "cc.action", `{"k":1}`))

	logs, err := repository.NewAuditLogRepo(db.DB).ListByCorpID(ctx, corp.ID, nil, nil, nil, 10)
	require.NoError(t, err)
	assert.Len(t, logs, 1)

	bare := &Engine{}
	err = bare.RecordAudit(ctx, "a", "b", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "audit log repo not initialized")
}

// --- RetryAgent missing branches --------------------------------------------------

func TestCcRetryAgent_NilChatRoomManager(t *testing.T) {
	e := &Engine{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	_, _, err := e.RetryAgent(context.Background(), "r", "a", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "chat room manager not initialized")
}

func TestCcRetryAgent_TriggerMsgNotFound(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ag := ccCreateAgent(t, eng.DB, corp.ID, "Retry", "R", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "x"})
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "rr", "p", "human")
	require.NoError(t, err)

	_, _, err = eng.RetryAgent(ctx, room.ID, ag.ID, "ghost-msg")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "trigger message")
}
