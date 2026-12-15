package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/decision"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/internal/uvbridge"
	"github.com/rs/zerolog"
	slogzerolog "github.com/samber/slog-zerolog/v2"
)

// EngineStatus represents the overall corp engine state.
type EngineStatus string

const (
	EngineStatusStopped EngineStatus = "stopped"
	EngineStatusRunning EngineStatus = "running"
)

// MCPToolBridge provides MCP tools as provider-compatible tool definitions.
// This interface decouples the engine from the MCP package to avoid circular imports.
type MCPToolBridge interface {
	// allowed restricts the exposed tools to the agent's capability grant
	// set. nil exposes every registered tool; an empty (non-nil) slice
	// exposes none.
	AsProviderTools(agentID, agentName, corpID string, allowed []string) []provider.ToolDefinition
}

// UvBridge is the subset of uv operations exposed by uvbridge.UvManager.
// Declared in the engine package (rather than importing the concrete
// *uvbridge.UvManager) so handler-layer tests can inject a stub instead of
// running real uv venv / pip commands. The production NewEngine assigns the
// concrete uvbridge.UvManager, which satisfies this interface implicitly.
//
// Method semantics mirror uvbridge.UvManager exactly — see uv_manager.go
// for per-method docs. Renaming or re-signaturing a method here MUST be
// mirrored in the concrete type (the compiler will fail otherwise).
type UvBridge interface {
	GetOrInstallUv(ctx context.Context) (string, error)
	RunScript(ctx context.Context, scriptName, argsJSON string) (*uvbridge.ScriptResult, error)
	ResolveUvBinary(ctx context.Context, explicitPath string, allowDownload bool) (*uvbridge.UvBinaryResolution, error)
	DetectSystemUv(ctx context.Context) *uvbridge.SystemUvDetection
	CreatePersistentEnv(ctx context.Context, uvPath, corpName string) error
	PersistentEnvExists(corpName string) bool
	PipList(ctx context.Context, uvPath, corpName string) ([]uvbridge.PipPackage, error)
	PipInstall(ctx context.Context, uvPath, corpName string, packages []string) error
	PipUninstall(ctx context.Context, uvPath, corpName, packageName string) error
	CorpLock(corpName string) func()
}

// Engine is the central corp orchestrator.
type Engine struct {
	Config           *config.Config
	DB               *sql.DB // Corp-level DB (agents, memories, tasks, etc.)
	GlobalDB         *sql.DB // Global DB (corps index, templates, provider configs)
	MemoryManager    *memory.Manager
	DecayManager     *memory.DecayManager
	WorkspaceManager *WorkspaceManager
	AgentRegistry    *AgentRegistry
	ProviderRegistry *provider.Registry
	ChatRoomManager  *ChatRoomManager
	EventBus         *EventBus

	// Organization & task managers
	OrgManager        *OrgManager
	TaskManager       *TaskManager
	PermissionManager *PermissionManager
	SandboxManager    *SandboxManager
	AuditLogger       *AuditLogger

	// ShellRunner executes corpit_run_shell commands in the agent's working
	// scope. Lazily constructed on first use; replaceable in tests.
	ShellRunner *ShellRunner

	// SkillRegistry manages corp-level skill registration, authorization
	// filtering, and multi-agent grant/promote (DSN_24/DSN_33). Constructed
	// in NewEngine; its dependent managers (PermissionManager, OrgManager,
	// AuditLogger) are wired in StartWithCorpID via SetDeps.
	SkillRegistry *SkillRegistry

	// McpServiceRepo persists the corp's external MCP service registry
	// (DSN_40 §4.1). Exported because the HTTP handlers own the CRUD
	// lifecycle (with engine-driven affected-agent reboots); bootAgent
	// resolves each agent's effective set via ResolveAgentMcp.
	McpServiceRepo *repository.McpServiceRepo

	// decisionCfg holds the corp's live decision-engine configuration
	// (DSN_44). Hot-swapped by SetDecisionEngine (PATCH handler); schedulers
	// read it per CONSIDER-zone evaluation via DecisionEngineConfig —
	// lock-free, mirroring the SocialGraph published-snapshot pattern.
	decisionCfg atomic.Pointer[decision.EngineConfig]

	// Artifact & strategy managers
	ArtifactManager  *ArtifactManager
	CorpManager      *CorpManager
	StrategyRegistry *StrategyRegistry

	// Tool approval manager for supervised permission mode
	ToolApproval *ToolApprovalManager

	// Repos (private — converged into Manager methods)
	agentRepo         *repository.AgentRepo
	deptRepo          *repository.DeptRepo
	taskRepo          *repository.TaskRepo
	roomRepo          *repository.RoomRepo
	messageRepo       *repository.MessageRepo
	artifactRepo      *repository.ArtifactRepo
	auditLogRepo      *repository.AuditLogRepo
	permPolicyRepo    *repository.PermissionPolicyRepo
	sandboxRepo       *repository.SandboxPolicyRepo
	skillRegistryRepo *repository.SkillRegistryRepo
	roomContextRepo   *repository.RoomContextRepo

	// Scheduler config repo (private)
	schedulerConfigRepo *repository.SchedulerConfigRepo

	// Encryption key repo (global DB)
	EncryptionKeyRepo *repository.EncryptionKeyRepo

	// AppSettingsRepo is the global key/value store for runtime-editable
	// application preferences (DSN_32 §4.5.2). Currently stores
	// "uv.binary_path" — the user-configured uv binary path. Lives on the
	// global DB (not per-corp) because uv binary path is a global asset.
	AppSettingsRepo *repository.AppSettingsRepo

	// UvManager is the process-level shared singleton that owns all uv
	// operations: runtime lazy download (execution surface), three-tier
	// binary path resolution (management surface), per-corp persistent
	// Python environments, and pip install/uninstall with per-corp
	// serialization (DSN_32 §4.2.1, §4.4).
	//
	// Handlers MUST access it via h.eng.UvManager and MUST NOT instantiate
	// uvbridge.NewUvManager() themselves — the per-corp mutex (pipOpsMu)
	// is an instance field and per-request instances would defeat the
	// serialization guarantee (DSN_32 §4.4.4).
	//
	// The field is typed as the UvBridge interface so handler tests can
	// inject a stub instead of running real uv venv/pip commands.
	// Production code (NewEngine) assigns the concrete *uvbridge.UvManager.
	UvManager UvBridge

	// Auto group-chat repos (private)
	socialEdgeRepo     *repository.SocialEdgeRepo
	topicSnapshotRepo  *repository.TopicSnapshotRepo
	decisionRecordRepo *repository.DecisionRecordRepo

	// Auto group-chat infrastructure
	SocialGraph  *SocialGraph
	TopicTracker *TopicTracker
	Onboarder    *AgentOnboarder

	// TaskOrchestrator decomposes root tasks into assigned subtasks.
	TaskOrchestrator *TaskOrchestrator

	// ReviewWaker wakes a task's reviewer when it enters in_review.
	ReviewWaker *ReviewWaker

	// WorkCycleScheduler executes assigned tasks in the background and
	// records each attempt as a task run.
	WorkCycleScheduler *WorkCycleScheduler

	schedReg    *SchedulerRegistry
	corpID      string
	corpName    string
	corpMission string
	// corpWorkspaceScope is the corp-level workspace_scope default parsed
	// from Corp.Config ("workspace": {"scope": ...}); per-agent
	// AgentConfig.WorkspaceScope overrides it. Empty = corp-wide shared
	// workspace (pre-scope behaviour).
	corpWorkspaceScope string
	// status atomic.Value stores EngineStatus; concurrency-safe.
	// Same pattern as agent.Runtime.status (atomic.Value + string enum).
	// Loading a zero value before any Store panics, so NewEngine must Store
	// once before returning.
	status           atomic.Value // stores EngineStatus
	logger           *slog.Logger
	providerLogger   *slog.Logger
	agentLogger      *slog.Logger // corp-level agent activity log
	schedulerLogger  *slog.Logger // corp-level scheduler activity log
	logFile          io.Closer
	agentLogFile     io.Closer
	schedulerLogFile io.Closer
	decayCancel      context.CancelFunc // cancels the background decay goroutine
	mcpBridge        MCPToolBridge      // optional MCP tool bridge for agent tool provisioning

	// ExternalSkillScanner discovers skills from external coding CLIs (e.g. Claude Code).
	ExternalSkillScanner *config.ExternalSkillScanner

	// MetricsCollector aggregates provider and agent performance metrics.
	MetricsCollector *provider.MetricsCollector

	// bootMu guards the asynchronous agent-assembly state. Agent runtimes are
	// built after Start returns, so handlers and the boot goroutine share it.
	bootMu      sync.Mutex
	bootPending map[string]string // agent ID -> name, still assembling
	bootTotal   int
	booted      int
	bootFailed  int
	bootRunning bool
	bootEvents  []BootEvent
	bootCancel  context.CancelFunc
	bootDone    chan struct{} // closed when the assembly goroutine returns

	// reindexMu guards reindexJob. The mutex is zero-value-ready.
	reindexMu  sync.Mutex
	reindexJob *reindexJob // current or most-recent async reindex job

	// corpMu guards the active-corp identity. Request handlers read it
	// concurrently (CorpID / CorpName / CorpMission) while a switch rewrites
	// it, so an unlocked read races with StartWithCorpID.
	corpMu sync.RWMutex
	// switchMu serializes corp switches. Two concurrent switches would stop
	// and restart the engine twice and could end up booting two corps' agents
	// into one registry.
	switchMu sync.Mutex

	// contextAssemblers caches ContextAssemblerImpl instances per
	// fetchLimit, built lazily by StartConversation /
	// StartEventDrivenConversation / StartAutoConversation /
	// startOrchestration when the corp's feature flag
	// (FeaturesConfig.ContextAssemblerEnabled, DSN_36 §6.2) is on.
	//
	// Different scheduler types need different fetchLimits to preserve
	// byte-equality: RoomScheduler and EventDrivenScheduler use their
	// contextLimit (default 20); AutoChatScheduler and
	// OrchestrationScheduler hardcode 10. A single shared instance would
	// fetch the wrong message count and break byte-equality for the
	// latter two. The map is keyed by fetchLimit; instances are stateless
	// apart from their logger, so sharing across rooms with the same
	// fetchLimit is safe.
	//
	// contextAssemblerMu serialises the lazy init from concurrent
	// Start* callers; reads after init are lock-free because the map is
	// write-once per key.
	contextAssemblerMu sync.Mutex
	contextAssemblers  map[int]*ctxasm.ContextAssemblerImpl
}

// NewEngine creates a new Corp Engine, initializing all sub-modules.
// globalDB is the shared database for corps registry, templates, and provider configs.
// corpDB is the per-corp database for agents, memories, tasks, etc.
// For backward compatibility (tests), pass the same *sql.DB for both.
// hybridMemorySearchOption threads the features flag into the memory
// manager (DSN_42 W3); nil configs (some test harnesses) keep it off.
func hybridMemorySearchOption(cfg *config.Config) memory.ManagerOption {
	return memory.WithHybridSearch(cfg != nil && cfg.Features.HybridMemorySearch)
}

func NewEngine(cfg *config.Config, globalDB, corpDB *sql.DB) *Engine {
	eventBus := NewEventBus()
	roomRepo := repository.NewRoomRepo(corpDB)
	messageRepo := repository.NewMessageRepo(corpDB)
	agentRepo := repository.NewAgentRepo(corpDB)
	deptRepo := repository.NewDeptRepo(corpDB)
	taskRepo := repository.NewTaskRepo(corpDB)
	artifactRepo := repository.NewArtifactRepo(corpDB)
	auditLogRepo := repository.NewAuditLogRepo(corpDB)
	permPolicyRepo := repository.NewPermissionPolicyRepo(corpDB)
	sandboxRepo := repository.NewSandboxPolicyRepo(corpDB)
	skillRegistryRepo := repository.NewSkillRegistryRepo(corpDB)

	// A zero atomic.Value panics on Load before any Store, so status cannot be
	// initialized through this literal; construct the Engine first, then Store
	// explicitly. See the end of NewEngine.
	e := &Engine{
		Config:               cfg,
		DB:                   corpDB,
		GlobalDB:             globalDB,
		MemoryManager:        memory.NewManager(corpDB, hybridMemorySearchOption(cfg)),
		DecayManager:         memory.NewDecayManager(corpDB, memory.DefaultDecayConfig()),
		WorkspaceManager:     NewWorkspaceManager(config.CorpsDir()),
		AgentRegistry:        NewAgentRegistry(),
		ProviderRegistry:     provider.NewRegistry(repository.NewProviderConfigRepo(globalDB)),
		EventBus:             eventBus,
		OrgManager:           NewOrgManager(agentRepo, deptRepo, "", eventBus),
		CorpManager:          NewCorpManager(globalDB),
		agentRepo:            agentRepo,
		deptRepo:             deptRepo,
		roomRepo:             roomRepo,
		messageRepo:          messageRepo,
		taskRepo:             taskRepo,
		artifactRepo:         artifactRepo,
		auditLogRepo:         auditLogRepo,
		permPolicyRepo:       permPolicyRepo,
		sandboxRepo:          sandboxRepo,
		skillRegistryRepo:    skillRegistryRepo,
		roomContextRepo:      repository.NewRoomContextRepo(corpDB),
		SkillRegistry:        NewSkillRegistry(skillRegistryRepo),
		McpServiceRepo:       repository.NewMcpServiceRepo(corpDB),
		schedulerConfigRepo:  repository.NewSchedulerConfigRepo(corpDB),
		EncryptionKeyRepo:    repository.NewEncryptionKeyRepo(globalDB),
		AppSettingsRepo:      repository.NewAppSettingsRepo(globalDB),
		UvManager:            uvbridge.NewUvManager(),
		socialEdgeRepo:       repository.NewSocialEdgeRepo(corpDB),
		topicSnapshotRepo:    repository.NewTopicSnapshotRepo(corpDB),
		decisionRecordRepo:   repository.NewDecisionRecordRepo(corpDB),
		schedReg:             NewSchedulerRegistry(),
		logger:               slog.With("component", "engine"),
		ExternalSkillScanner: config.NewExternalSkillScanner(""),
		ToolApproval:         NewToolApprovalManager(eventBus),
	}
	e.status.Store(EngineStatusStopped) // explicit init; avoids Load panic on zero value
	return e
}

// Init seeds the default corp if the database is empty.
// For custom initialization, call SeedDefaultCorp or SeedCorpFromWizard directly.
func (e *Engine) Init(ctx context.Context) error {
	return e.SeedDefaultCorp(ctx)
}

// Start boots up the engine: loads agents from DB, creates runtimes.
func (e *Engine) Start(ctx context.Context) error {
	// Load corp from DB
	corps, err := e.CorpManager.ListCorps(ctx)
	if err != nil || len(corps) == 0 {
		return fmt.Errorf("no corp found, run 'corpit init' first")
	}
	return e.StartWithCorpID(ctx, corps[0].ID)
}

// StartWithCorpID boots up the engine for a specific corp.
func (e *Engine) StartWithCorpID(ctx context.Context, corpID string) error {
	e.logger.Info("starting corp engine", "corp_id", corpID)

	corp, err := e.CorpManager.GetCorp(ctx, corpID)
	if err != nil {
		return fmt.Errorf("get corp %s: %w", corpID, err)
	}
	e.corpMu.Lock()
	e.corpID = corp.ID
	e.corpName = corp.Name
	e.corpMission = corp.Mission
	e.corpWorkspaceScope = config.ParseCorpWorkspaceConfig(corp.Config).Scope
	e.corpMu.Unlock()

	// DSN_44: hydrate the decision-engine hot-swap slot from the corp's
	// persisted decision_engine segment. Absent segment = builtin (the
	// scheduler falls through to the legacy decide paths).
	if seg, ok := decision.ParseSegment(corp.Config); ok {
		e.SetDecisionEngine(seg)
	} else {
		e.SetDecisionEngine(nil)
	}

	// DSN_38: LadyM is the sole memory engine. Rebuild it from the corp's
	// persisted config on every boot — an empty config means LadyM defaults
	// (hashing embedding, llm=none). Construction is fail-fast: a broken
	// LadyM setup (unopenable DB, unreachable embedding provider, legacy
	// engine type in old configs) aborts corp startup with an actionable
	// error instead of silently degrading to keyword search.
	if err := e.ReloadMemoryEngine(ctx, corp.ID); err != nil {
		return fmt.Errorf("init LadyM memory engine: %w", err)
	}

	// Setup provider interaction log file under corp logs dir
	if err := config.EnsureCorpLogDir(e.corpName); err != nil {
		e.logger.Warn("failed to create corp log dir", "error", err)
	} else {
		logPath := filepath.Join(config.CorpLogDir(e.corpName), "provider.log")
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			e.logger.Warn("failed to open provider log file", "path", logPath, "error", err)
		} else {
			e.logFile = f
			zl := zerolog.New(f).With().Timestamp().Logger()
			e.providerLogger = slog.New(slogzerolog.Option{
				Level:  slog.LevelDebug,
				Logger: &zl,
			}.NewZerologHandler())
			e.logger.Info("provider logging enabled", "path", logPath)
		}

		// Agent activity log
		agentLogPath := filepath.Join(config.CorpLogDir(e.corpName), "agent.log")
		if af, err := os.OpenFile(agentLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err != nil {
			e.logger.Warn("failed to open agent log file", "path", agentLogPath, "error", err)
		} else {
			e.agentLogFile = af
			zla := zerolog.New(af).With().Timestamp().Logger()
			e.agentLogger = slog.New(slogzerolog.Option{
				Level:  slog.LevelDebug,
				Logger: &zla,
			}.NewZerologHandler())
			e.logger.Info("agent logging enabled", "path", agentLogPath)
		}

		// Scheduler activity log
		schedLogPath := filepath.Join(config.CorpLogDir(e.corpName), "scheduler.log")
		if sf, err := os.OpenFile(schedLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err != nil {
			e.logger.Warn("failed to open scheduler log file", "path", schedLogPath, "error", err)
		} else {
			e.schedulerLogFile = sf
			zls := zerolog.New(sf).With().Timestamp().Logger()
			e.schedulerLogger = slog.New(slogzerolog.Option{
				Level:  slog.LevelDebug,
				Logger: &zls,
			}.NewZerologHandler())
			e.logger.Info("scheduler logging enabled", "path", schedLogPath)
		}
	}

	// Initialize ChatRoomManager
	e.ChatRoomManager = NewChatRoomManager(
		e.roomRepo, e.messageRepo, e.agentRepo, e.EventBus, e.corpID,
	).WithRoomContextRepo(e.roomContextRepo)

	// DSN_46: migrate direct-era rows and agents (openai/gemini/ollama) to
	// langchain + partner BEFORE the Claude-era heal — the claude heal
	// defaults empty partners to anthropic, which would clobber the correct
	// partner for direct-era agents.
	e.healDirectEraConfigs(ctx)

	// DSN_45: repair stored Claude-era settings before any agent boots, so a
	// corp created by an older binary keeps running on langchain.
	e.healClaudeEraConfigs(ctx)

	// Initialize auto group-chat infrastructure
	// DSN_41: the social graph runs on the embedded Vectra engine. The
	// corpName set above scopes the snapshot file; the frozen legacy table
	// serves as the one-time migration source.
	e.SocialGraph = NewSocialGraph(e.newSocialGraphDeps())
	// TopicTracker initialized after agent boot to obtain a real AI provider

	// Initialize organization & task managers
	e.OrgManager.SetCorpID(e.corpID)
	e.PermissionManager = NewPermissionManager(e.permPolicyRepo, e.agentRepo, e.EventBus)
	e.SandboxManager = NewSandboxManager(e.sandboxRepo, e.EventBus)
	e.TaskManager = NewTaskManager(e.taskRepo, e.artifactRepo, e.ChatRoomManager, e.EventBus, e.corpID)
	e.TaskManager.SetAgentRepo(e.agentRepo)
	e.AuditLogger = NewAuditLogger(e.auditLogRepo, e.corpID, e.EventBus)

	// DSN_47 §9.4 (T32): restore the persisted external skill scan source so
	// a custom scan path survives restarts. An empty stored value keeps the
	// default ~/.claude/skills source.
	if src := e.SkillScanSource(ctx); src != "" && e.ExternalSkillScanner != nil {
		e.ExternalSkillScanner.SetSource(config.SourceClaude, src)
	}

	// Wire SkillRegistry dependencies now that all managers are constructed.
	e.SkillRegistry.SetDeps(
		e.PermissionManager, e.OrgManager, e.AuditLogger,
		e.WorkspaceManager, e.ExternalSkillScanner,
	)
	e.SkillRegistry.SetCorpID(e.corpID)

	// Initialize Task Orchestrator for complex task management
	e.TaskOrchestrator = NewTaskOrchestrator(e, e.EventBus, DefaultOrchestrationConfig())
	e.TaskOrchestrator.Start(ctx)

	// Wake the chain of command when a task enters review.
	e.ReviewWaker = NewReviewWaker(e)
	e.ReviewWaker.Start(ctx)

	// Initialize artifact & strategy managers
	e.ArtifactManager = NewArtifactManager(e.DB, e.TaskManager, e.EventBus)
	e.StrategyRegistry = NewStrategyRegistry()

	// Initialize metrics collector
	e.MetricsCollector = provider.NewMetricsCollector()

	// Load and register agents
	agents, err := e.OrgManager.ListAgents(ctx)
	if err != nil {
		return fmt.Errorf("load agents: %w", err)
	}

	// Patch empty persona / allowed_tools for agents created before these defaults existed
	if err := e.PatchAgentDefaults(ctx); err != nil {
		e.logger.Warn("patch agent defaults failed", "error", err)
	}

	// Sync role templates — ensures new templates are added and existing ones updated
	if err := e.SyncRoleTemplates(ctx); err != nil {
		e.logger.Warn("sync role templates failed", "error", err)
	}

	// DSN_33 §8 (dev-phase simplified): sync the skill registry on every boot.
	// Scans workspace + external sources, clears old system/migration grants,
	// and re-authorizes each agent for its source skills (granted_by='system').
	// Workspace files are kept in place as the content source. Errors are
	// logged but never abort startup — agents just see an empty skill layer.
	e.syncSkillRegistry(ctx, e.corpID)

	// Boot-time migrations above (PatchAgentDefaults, the skill and MCP syncs)
	// rewrite agents.config in the database. The slice loaded at line 469 is
	// now stale: writing it back during model normalization would undo those
	// repairs. Re-read before any repair that persists an agent row.
	agents, err = e.OrgManager.ListAgents(ctx)
	if err != nil {
		return fmt.Errorf("reload agents after boot migrations: %w", err)
	}

	// Seed the explicit default-service mark (pre-flag rows created by the
	// "single enabled service" rule get persisted as the default), then
	// validate and repair agent models BEFORE any boot: retired aliases are
	// cleared, and model-less agents default to the marked service's model.
	// The repairs persist — this is the data fix, not a compat shim.
	e.ensureDefaultServiceMarked(ctx)
	e.normalizeAgentModels(ctx, agents)

	// TopicTracker starts without a provider: agent runtimes assemble
	// asynchronously after Start returns. finishAgentBoot attaches the first
	// booted runtime's provider through SetProvider.
	e.TopicTracker = NewTopicTracker(5, nil, e.topicSnapshotRepo, e.EventBus)

	// Initialize the agent onboarder
	e.Onboarder = NewAgentOnboarder(
		e.ChatRoomManager,
		e.SocialGraph,
		e.TopicTracker,
		e.AgentRegistry,
		e.MemoryManager,
		e.EventBus,
	)

	e.status.Store(EngineStatusRunning)
	e.logger.Info("corp engine started", "agents_booting", len(agents))

	// Agent runtimes assemble off the start path. woca engine v0.4.1 makes
	// engine.New concurrency-safe, so the assemblies run in parallel and
	// readiness no longer waits for the slowest MCP dial.
	e.startAgentBoots(agents)

	// Background task execution. Recover first: this process has no live
	// work cycles yet, so any run still marked running is an orphan of the
	// previous one and its task must not stay in_progress forever.
	if _, err := e.TaskManager.RecoverInterruptedRuns(ctx); err != nil {
		e.logger.Error("work-cycle recovery failed", "error", err)
	}
	e.WorkCycleScheduler = NewWorkCycleScheduler(e, DefaultWorkCycleConfig())
	e.WorkCycleScheduler.Start(ctx)

	// Start background memory decay goroutine
	e.startMemoryDecay()

	return nil
}

// ResolveAgentScopeDir resolves an agent's working directory under
// workspace_scope rules (agent override > corp default > corp-wide shared
// workspace) — the same resolution bootAgent performs. Deterministic gates
// that run outside a provider session (e.g. the work-cycle artifact gate)
// use it to locate deliverables.
func (e *Engine) ResolveAgentScopeDir(ctx context.Context, agentID string) (string, error) {
	if e.WorkspaceManager == nil || e.agentRepo == nil {
		return "", fmt.Errorf("workspace manager not initialized")
	}
	rec, err := e.agentRepo.GetByID(ctx, agentID)
	if err != nil {
		return "", fmt.Errorf("get agent: %w", err)
	}
	var agentCfg config.AgentConfig
	if rec.Config != "" {
		json.Unmarshal([]byte(rec.Config), &agentCfg)
	}
	return e.WorkspaceManager.ResolveWorkingDir(e.corpName, e.corpWorkspaceScope, agentCfg.WorkspaceScope)
}

func (e *Engine) bootAgent(ctx context.Context, agentRec *repository.Agent) error {
	// Parse personality from config JSON
	var agentCfg config.AgentConfig
	json.Unmarshal([]byte(agentRec.Config), &agentCfg)

	// Model validation: retired Claude CLI aliases (sonnet/opus/haiku) can
	// never resolve on any partner — treat them as empty so the provider
	// config's pinned model takes over instead of an upstream 400.
	agentModel := strings.TrimSpace(agentRec.Model)
	if provider.IsRetiredModelAlias(agentModel) {
		agentModel = ""
	}

	profile := agent.Profile{
		ID:         agentRec.ID,
		Name:       agentRec.Name,
		Role:       agentRec.Role,
		Department: agentRec.DeptID,
		Level:      agent.OrgLevel(agentRec.Level),
		ReportsTo:  agentRec.ReportsTo,
		Provider:   agentRec.Provider,
		Model:      agentModel,
		Personality: agent.PersonalityConfig{
			Persona:     agentCfg.Personality.Persona,
			Temperament: agent.Temperament(agentCfg.Personality.Temperament),
		},
		AllowedTools: agentCfg.AllowedTools,
		Locale:       agentCfg.Locale,
		MaxTurns:     agentCfg.MaxTurns,
		Aliases:      agentCfg.Aliases,
		// Participation defaults (or the config JSON's "participation"
		// override) — never the zero struct: MentionOverride=false would
		// silently disable the @mention boost. See participationConfig.go.
		Participation: participationFromConfig(agentRec.Config),
	}

	// Build system prompt. DSN_45: no WithToolPrefix — the "mcp__<server>__"
	// namespace was a Claude Agent SDK convention. langchain-golang exposes
	// corp tools under their registered names, so telling the model to
	// expect a prefix pointed it at tool names that do not exist.
	builder := agent.NewPromptBuilder(profile).
		WithCorp(e.corpName, e.corpMission)

	// Inject colleagues list into system prompt (Layer 2)
	allAgents, err := e.OrgManager.ListAgents(ctx)
	if err == nil {
		var colleagues []agent.ColleagueInfo
		for _, a := range allAgents {
			if a.ID == agentRec.ID {
				continue // exclude self
			}
			colleagues = append(colleagues, agent.ColleagueInfo{
				Name:       a.Name,
				Role:       a.Role,
				Department: a.DeptID,
				Level:      agent.OrgLevel(a.Level),
			})
		}
		builder.WithColleagues(colleagues)
	}

	// Prompt language: agent override beats the corp default. Resolved before
	// any layer is built so every layer speaks the same language.
	locale := agent.ResolveLocale(agentCfg.Locale)
	if strings.TrimSpace(agentCfg.Locale) == "" && e.Config != nil {
		locale = agent.ResolveLocale(e.Config.Locale)
	}
	builder.WithLocale(locale)

	// Org-tree slice (who manages me, who reports to me). Without this an
	// executive that cannot name its reports has one way left to get work
	// done: do it itself.
	if line, err := e.ReportingLineFor(ctx, agentRec.ID); err == nil {
		builder.WithReportingLine(line)
	} else {
		e.logger.Warn("resolve reporting line failed; prompt omits org tree",
			"agent", agentRec.Name, "error", err)
	}

	// Load skills — DSN_33 progressive disclosure (Level 0 index).
	//
	// The agent's authorized skills are read from the SkillRegistry
	// (syncSkillRegistry ran earlier in StartWithCorpID to register and grant
	// every agent's source skills). Only Name + Description are injected — the
	// full Content is served on demand via corpit_skill_view, which reads from
	// the skills table's file_path. This keeps the system prompt from growing
	// linearly with skill-file size (anti-bloat contract, DSN_33 §6.3).
	var sc []agent.SkillContent
	if e.SkillRegistry != nil {
		granted, err := e.SkillRegistry.ListGranted(ctx, agentRec.ID)
		if err != nil {
			e.logger.Warn("list granted skills failed; skipping skill layer",
				"agent", agentRec.Name, "error", err)
		} else {
			for _, s := range granted {
				sc = append(sc, agent.SkillContent{
					Name:        s.Name,
					Description: s.Description,
					// Content intentionally omitted — served on demand via
					// corpit_skill_view (reads from skills table file_path).
				})
			}
		}
	}

	if len(sc) > 0 {
		builder.WithSkills(sc)
	}

	// Inject top-N high-importance memories into system prompt
	topMemories, err := e.MemoryManager.Search(ctx, agentRec.ID, memory.ScopeAgent, "", 5)
	if err == nil && len(topMemories) > 0 {
		var memContents []agent.MemorySnippet
		for _, m := range topMemories {
			memContents = append(memContents, agent.MemorySnippet{
				Category:   m.Category,
				Content:    m.Content,
				Importance: m.Importance,
			})
		}
		builder.WithMemories(memContents)
	}

	// Inject dynamic personality offsets from social graph and memories
	if offsets := e.ComputeDynamicPersonality(ctx, agentRec.ID); offsets != nil {
		builder.WithDynamicPersonality(offsets)
	}

	// Resolve the agent's working directory (sandbox CWD) under
	// workspace_scope rules BEFORE the prompt is built — the workspace
	// contract layer needs it. Agent-level AgentConfig.WorkspaceScope
	// overrides the corp-level default (Corp.Config "workspace.scope"), and
	// any value other than ""/"corp" narrows the CWD to a validated subpath
	// of the corp workspace (e.g. "src" → {corp}/workspace/src). Resolution
	// is escape-safe — absolute paths, ".." elements and symlink escapes
	// return an error and fail the boot instead of silently widening.
	workingDir, err := e.WorkspaceManager.ResolveWorkingDir(e.corpName, e.corpWorkspaceScope, agentCfg.WorkspaceScope)
	if err != nil {
		return fmt.Errorf("resolve workspace_scope: %w", err)
	}
	corpRoot := e.WorkspaceManager.GetCorpWorkspacePath(e.corpName)

	// Resolve the agent's DSN_26 permission tier once and reuse it for both
	// the system prompt (PROD P2-1) and the SandboxEnforcer below. Resolving
	// here (rather than only in the sandbox branch) keeps a single source of
	// truth for the agent's capabilities.
	permissionTier := config.ResolvePermissionMode(agentCfg.PermissionMode)
	builder.WithPermissionTier(permissionTier)

	// Capability resolution (capability.go). The grant set is the authority
	// unit: job level only supplies a default. Everything downstream — the
	// prompt's authority layer, the tool surface handed to the model, and the
	// per-call gate in the MCP bridge — reads this one list, so an executive
	// position without exec.shell cannot reach a shell at any layer.
	caps := resolveCapabilities(agentRec.Level, agentCfg.Capabilities)
	allowedTools := ToolsForCapabilities(caps)
	builder.WithCapabilities(CapabilityStrings(caps))

	// Workspace contract (harness ①): state filesystem boundaries in the
	// system prompt so the agent cooperates with the sandbox instead of
	// discovering it by collision. The hook layer enforces the same rules
	// mechanically.
	privateOutput := ""
	if agentRec.WorkspaceDir != "" {
		privateOutput = filepath.Join(agentRec.WorkspaceDir, "output")
	}
	builder.WithWorkspaceContract(agent.WorkspaceContract{
		ScopeDir:   workingDir,
		PrivateDir: privateOutput,
		Narrowed:   workingDir != corpRoot,
	})

	systemPrompt := builder.Build()

	// Initialize sandbox policy for this agent (creates defaults if missing)
	if e.SandboxManager != nil {
		if err := e.SandboxManager.InitAgentPolicy(ctx, agentRec.ID, agent.OrgLevel(agentRec.Level), agentRec.WorkspaceDir, workingDir); err != nil {
			e.logger.Warn("failed to init sandbox policy", "agent", agentRec.Name, "error", err)
		}
		// For agents whose zones predate workspace_scope, swap the
		// auto-created corp-root zone for the narrowed dir so a stale
		// corp-root ZoneAll cannot silently undo the narrowing. Zones the
		// user granted (ask-and-remember, UI) are preserved.
		if err := e.SandboxManager.AlignSharedZone(ctx, agentRec.ID, corpRoot, workingDir); err != nil {
			e.logger.Warn("failed to align shared zone with workspace_scope", "agent", agentRec.Name, "error", err)
		}
	}

	// Build tool set — MCP bridge is the superset (includes memory tools with auditing & rate limiting)
	var tools []provider.ToolDefinition
	if e.mcpBridge != nil {
		// MCP tools include memory operations; skip built-in memTools to avoid duplication
		tools = append(tools, e.mcpBridge.AsProviderTools(agentRec.ID, agentRec.Name, e.corpID, allowedTools)...)
	} else {
		// Fallback: use built-in memory tools + legacy tools directly
		tempRT := agent.NewRuntime(profile, nil, e.MemoryManager)
		memTools := tempRT.CreateMemoryTools()
		tools = append(tools, memTools...)

		if e.ChatRoomManager != nil {
			tools = append(tools, CreateChatRoomTools(agentRec.ID, e.ChatRoomManager, e.AgentRegistry)...)
		}
		if e.TaskManager != nil && e.PermissionManager != nil {
			tools = append(tools, CreateTaskTools(agentRec.ID, e.TaskManager, e.PermissionManager)...)
		}
	}

	maxTurns := profile.MaxTurns
	if maxTurns <= 0 {
		// 50 (was 10): real multi-file work legitimately needs a dozen-plus
		// tool rounds — scaffolding a Go project (list → read → write
		// go.mod/main/tests/README/.gitignore, then a revision pass) hit the
		// old cap of 10 and the whole turn died on GraphRecursionError,
		// which is deliberately non-retryable ("increase max_turns" is the
		// sanctioned remedy, langchain.go isRetryableLangChainError). 50
		// stays well under the summarizer's own turn budget. Per-agent
		// "max_turns" config still overrides.
		maxTurns = 50
	}

	// workingDir was resolved above under workspace_scope rules (agent
	// override > corp default > corp-wide shared workspace).

	// Temperature merge (DSN_47 §3.2): an explicit agent-level
	// model_params.temperature (including an explicit 0) overrides the
	// temperament-derived default; absent model_params keeps it.
	temperature := profile.Personality.Temperament.Temperature()
	if agentCfg.ModelParams != nil && agentCfg.ModelParams.Temperature != nil {
		temperature = *agentCfg.ModelParams.Temperature
	}

	opts := &provider.QueryOptions{
		AgentID:      agentRec.ID,
		SystemPrompt: systemPrompt,
		Model:        agentModel,
		MaxTurns:     maxTurns,
		Tools:        tools,
		WorkingDir:   workingDir,
		AllowedTools: allowedTools,
		Temperature:  temperature,
		ToolMode:     agentCfg.ToolMode,
		// Resolve the configured permission_mode to a canonical DSN_26 tier
		// (restricted/open/supervised) and forward it to the provider. This
		// MUST happen here rather than only in the supervised branch below,
		// otherwise DB-configured "open" agents leave PermissionMode as the
		// zero value "" and the Claude provider falls through its tier switch
		// to AcceptEdits instead of BypassPermissions (DSN_26 Bug A).
		PermissionMode: config.ResolvePermissionMode(agentCfg.PermissionMode),
	}
	// External MCP services assembled onto this agent (DSN_40 §5). Failure
	// degrades to an empty set — the agent boots with corp tools only.
	if specs, err := e.ResolveAgentMcp(ctx, agentRec.ID); err != nil {
		e.logger.Warn("resolve agent mcp services failed; booting without external MCP",
			"agent", agentRec.Name, "error", err)
	} else if len(specs) > 0 {
		opts.MCPServers = specs
	}

	// Supervised permission mode: inject CanUseTool callback so the Claude
	// CLI pauses for human approval before running dangerous tools.
	//
	// This boot-time closure is the ROOM-LESS fallback: providers are created
	// once per agent boot, so no room context exists here. Schedulers override
	// it per turn with a room-scoped callback via Runtime.SetToolApprovalCallback
	// (see event/orchestration/auto_chat schedulers); those callbacks publish
	// approval events carrying RoomID. This baked callback still serves paths
	// with no room context (topic tracker, sandbox enforcer).
	if agentCfg.PermissionMode == config.PermissionModeSupervised && e.ToolApproval != nil {
		agentID := agentRec.ID
		agentName := agentRec.Name
		opts.PermissionMode = config.PermissionModeSupervised
		opts.ToolApprovalCallback = func(toolName string, input map[string]any) (bool, error) {
			resp := e.ToolApproval.RequestApprovalBoundary("", agentID, agentName, toolName, "", input)
			switch resp.Decision {
			case DecisionAllow, DecisionAlwaysAllow:
				return true, nil
			default:
				return false, nil
			}
		}
	}

	// Derive additional allowed directories from SandboxManager TrustedZones.
	// The CWD (corp workspace) is always accessible; AddDirs extends scope to
	// other trusted zones (e.g. agent's own workspace).
	if e.SandboxManager != nil {
		zones, _ := e.SandboxManager.ListTrustedZones(context.Background(), agentRec.ID)
		for _, z := range zones {
			if z.ZonePath != workingDir {
				opts.AddDirs = append(opts.AddDirs, z.ZonePath)
			}
		}
	}

	// Harness ②③ wiring (see harness.go): the Stop hook gates completion
	// claims on expected task artifacts existing on disk; the PostToolUse
	// hook audits where Write/Edit mutations land; the PreCompact hook
	// re-injects boundary constraints so they survive compaction.
	agentID := agentRec.ID
	scopeDir := workingDir
	opts.StopValidator = func(ctx context.Context) string {
		return e.ValidateTaskArtifacts(ctx, agentID, scopeDir)
	}
	opts.PostToolObserver = func(ctx context.Context, toolName string, toolInput map[string]any, _ any) {
		e.ObserveToolLanding(ctx, agentID, toolName, toolInput, scopeDir)
	}
	opts.CompactContextProvider = func(_ context.Context) string {
		return e.WorkspaceConstraintText(locale, scopeDir, privateOutput)
	}

	// Resolve the concrete registry provider name + partner for this agent.
	// An explicit agentRec.Provider always wins (for langchain the partner is
	// read from the agent's config JSON); an empty provider falls back to the
	// corp-level default backend (AISettings.AgentBackend / LangChainPartner).
	// See backend_resolve.go for the full rule set. The resolved provider —
	// not necessarily agentRec.Provider — drives both credential resolution
	// and ProviderRegistry.Create below.
	corpBackend, corpPartner := e.corpBackendDefaults()
	providerName, partner := resolveBackendForAgent(
		agentRec.Provider, agentRec.Config, corpBackend, corpPartner,
		e.logger, agentRec.ID, agentRec.Name,
	)
	// DSN_47 §9.2: unified credential entry. A non-empty provider_profile in
	// the agent's config JSON resolves by exact provider-config name and
	// overrides the partner (effectivePartner); otherwise legacy type+partner
	// resolution applies unchanged.
	apiKey, baseURL, apiStyle, cfgModel, effectivePartner, credErr := e.resolveAgentCredentials(
		context.Background(), agentRec.Config, providerName, partner)
	if credErr != nil {
		// Credential resolution failed (decryption error, DB error, etc.).
		// Previously this err was swallowed by an `if err == nil` guard,
		// leaving opts.APIKey empty and producing a context-free upstream
		// "401 invalid x-api-key". Fail fast here instead: a partner that
		// expected to resolve a key but could not decrypt it should not boot
		// an agent that will silently send empty credentials upstream.
		//
		// Keyless / env-fallback providers are NOT affected: those paths
		// return ("", "", "", nil) from resolveProviderCredentials and skip
		// this branch entirely (legitimate empty resolution is not an error).
		e.logger.Error(
			"resolve provider credentials failed; aborting agent boot "+
				"(decryption failure or DB error while reading provider_configs)",
			"agent_id", agentRec.ID,
			"agent_name", agentRec.Name,
			"provider", providerName,
			"partner", partner,
			"error", credErr,
		)
		return fmt.Errorf("boot agent %q: resolve provider credentials for provider=%q partner=%q: %w",
			agentRec.Name, providerName, partner, credErr)
	}
	// The profile's partner (when provider_profile resolved) or the legacy
	// partner otherwise — assigned AFTER resolution so opts.Partner always
	// matches the row the credentials came from.
	opts.Partner = effectivePartner
	if apiKey != "" {
		opts.APIKey = apiKey
	}
	// base_url is plaintext (not encrypted) and applies to every provider
	// that reads opts.BaseURL (langchain/openai/ollama/claude_api). It is
	// read from the SAME config row that produced the api_key, so partner
	// consistency is guaranteed.
	if baseURL != "" {
		opts.BaseURL = baseURL
	}
	// Model precedence: the agent's own model wins; otherwise the matched
	// provider config's pinned model (e.g. deepseek/glm/qwen on an
	// OpenAI-compatible base_url); empty leaves the partner default to the
	// provider constructor. CORPIT_PROVIDER_MODEL (applied after this) still
	// overrides everything.
	if opts.Model == "" && cfgModel != "" {
		opts.Model = cfgModel
	}
	// api_style (DSN_47 §3.1): explicit upstream protocol selection for the
	// openai partner, read from the SAME config row that produced the key and
	// base_url above. Empty string keeps the auto mode (BaseURL heuristic).
	opts.APIStyle = apiStyle

	// External env injection (CORPIT_PROVIDER_*): explicit overrides on top
	// of the resolved profile — see provider_env.go. Partner-scoped names
	// beat global ones; unset variables change nothing.
	applyProviderEnvOverrides(opts)

	prov, err := e.ProviderRegistry.Create(providerName, tools, opts)
	if err != nil {
		return fmt.Errorf("create provider: %w", err)
	}

	// Wrap provider with logging if provider logger is available
	var aiProv provider.AIProvider = prov
	if e.providerLogger != nil {
		aiProv = provider.NewLoggingProvider(prov, e.providerLogger.With("agent", agentRec.Name))
	}

	rt := agent.NewRuntime(profile, aiProv, e.MemoryManager)
	rt.WithWorkspace(agentRec.WorkspaceDir)
	// LLM-turn trace aspects fan out onto the EventBus (answer + decide
	// stages, with round-trip latency and error attribution).
	rt.WithLLMObserver(NewEventBusLLMObserver(e.EventBus))
	if e.agentLogger != nil {
		rt.WithCorpLogger(e.agentLogger)
	}
	return e.AgentRegistry.Register(rt)
}

// resolveProviderCredentials looks up an enabled provider config matching the
// given type and returns the decrypted API key, the plaintext base_url and the
// optional api_style from the SAME config row. Returns ("", "", "", nil) if no
// config is stored — callers fall back to env vars.
//
// The partner parameter is only meaningful for the langchain provider, which
// supports multiple partner backends (anthropic / openai / ollama) distinguished
// by the "partner" key in the config JSON. For any other providerType, partner
// is ignored and the first enabled config of that type is used (behavior is
// unchanged from before the partner parameter was added).
//
// base_url is NOT encrypted (unlike api_key_encrypted); it is read directly
// from configData["base_url"]. When a matched config has no api_key_encrypted
// (e.g. ollama), the loop still considers it a match if it carries a base_url,
// so that proxy endpoints for keyless providers also work. Otherwise the row is
// skipped and the search continues.
//
// api_style (DSN_47 §3.1) is the optional explicit upstream protocol
// selection for the openai partner ("responses" | "chat_completions"). It is
// read from configData["api_style"] on the same matched row — both in-loop
// return points (keyless+base_url early return and keyed return) surface it;
// "" means "auto" (BaseURL heuristic, unchanged default).
// SetDecisionEngine hot-swaps the live decision-engine configuration
// (DSN_44 §4.2). nil reverts to builtin. In-flight CONSIDER evaluations keep
// whatever they already loaded.
func (e *Engine) SetDecisionEngine(cfg *decision.EngineConfig) {
	if cfg.IsBuiltin() {
		e.decisionCfg.Store(&decision.EngineConfig{Type: decision.TypeBuiltin})
		return
	}
	e.decisionCfg.Store(cfg.Normalized())
}

// DecisionEngineConfig returns the live decision-engine configuration; never
// nil. Zero-value engines (tests, bare startup) read as builtin.
func (e *Engine) DecisionEngineConfig() *decision.EngineConfig {
	if cfg := e.decisionCfg.Load(); cfg != nil {
		return cfg
	}
	return &decision.EngineConfig{Type: decision.TypeBuiltin}
}

// DecisionEngine returns the live decision engine. The builtin engine is a
// no-op sentinel — schedulers fall through to the legacy decide paths.
func (e *Engine) DecisionEngine() decision.Engine {
	eng, _ := e.DecisionEngineWithConfig()
	return eng
}

// DecisionEngineWithConfig returns the live decision engine and its config
// (mode/threshold) from one atomic read, so a hot-swap between the two calls
// can never mix generations (DSN_44 §4.2).
func (e *Engine) DecisionEngineWithConfig() (decision.Engine, *decision.EngineConfig) {
	cfg := e.DecisionEngineConfig()
	if cfg.IsBuiltin() {
		return decision.BuiltinEngine{}, cfg
	}
	return decision.NewSystemOneEngine(cfg, e.typeSafeKeyFunc()), cfg
}

// typeSafeKeyFunc resolves the TypeSafe cloud API key from the encrypted
// provider_configs table (type "typesafe").
func (e *Engine) typeSafeKeyFunc() decision.KeyFunc {
	return func(ctx context.Context) (string, error) {
		return e.ResolveTypeSafeAPIKey(ctx)
	}
}

// ResolveTypeSafeAPIKey resolves the stored TypeSafe cloud API key for the
// decision engine (DSN_44). Empty key with nil error means "not configured".
func (e *Engine) ResolveTypeSafeAPIKey(ctx context.Context) (string, error) {
	key, _, _, _, err := e.resolveProviderCredentials(ctx, "typesafe", "")
	return key, err
}

// resolveProviderCredentials looks up an enabled provider config matching the
// given type and returns the decrypted API key, the plaintext base_url, the
// optional api_style and the optional pinned model id from the SAME config
// row. Returns zero values when no config is stored — callers fall back to
// env vars (and, for the model, the partner default table).
func (e *Engine) resolveProviderCredentials(ctx context.Context, providerType, partner string) (apiKey, baseURL, apiStyle, model string, err error) {
	if e.EncryptionKeyRepo == nil {
		return "", "", "", "", nil
	}
	configs, err := e.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return "", "", "", "", err
	}
	for _, pc := range configs {
		if pc.Type != providerType || !pc.Enabled {
			continue
		}
		var configData map[string]string
		if err := json.Unmarshal([]byte(pc.Config), &configData); err != nil {
			continue
		}
		// langchain selects among multiple partner configs by matching the
		// "partner" key. Non-langchain types fall through and ignore partner.
		if providerType == "langchain" {
			if configData["partner"] != partner {
				continue
			}
		}
		// Capture base_url (plaintext) for every matched row regardless of
		// whether an api_key is present, so keyless providers (ollama) with
		// a custom endpoint still get their proxy wired up.
		rowBaseURL := configData["base_url"]
		rowModel := strings.TrimSpace(configData["model"])

		encrypted, hasKey := configData["api_key_encrypted"]
		if !hasKey || encrypted == "" {
			// Keyless match: only return if we have a base_url to contribute.
			// Otherwise keep scanning (a later row for the same partner might
			// carry the key).
			if rowBaseURL != "" {
				return "", rowBaseURL, configData["api_style"], rowModel, nil
			}
			continue
		}
		encKey, err := e.EncryptionKeyRepo.Get(ctx)
		if err != nil {
			return "", "", "", "", err
		}
		decrypted, err := crypto.Decrypt(encKey.PrivateKey, encrypted)
		if err != nil {
			return "", "", "", "", err
		}
		return decrypted, rowBaseURL, configData["api_style"], rowModel, nil
	}
	return "", "", "", "", nil
}

// configProviderProfile extracts the "provider_profile" key from an agent's
// config JSON (DSN_47 §5.2.2). Empty string means "not set". A malformed
// config JSON is treated as unset — boot's later config parsing surfaces it.
func configProviderProfile(configJSON string) string {
	if configJSON == "" {
		return ""
	}
	var cfg struct {
		ProviderProfile string `json:"provider_profile"`
	}
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return ""
	}
	return strings.TrimSpace(cfg.ProviderProfile)
}

// resolveAgentCredentials resolves the credentials for one agent boot. It
// first consults the agent's config "provider_profile" key (DSN_47 §5.2.2,
// decision 9.2): a non-empty profile resolves by exact provider-config name
// and returns the partner stored in that profile. An empty/absent profile
// falls back to legacy type+partner matching. A missing or disabled profile
// is an error — no silent env-var fallback (AC-11). The cfgModel return is
// the matched config row's optional pinned model id (empty = not pinned);
// bootAgent applies it only when the agent itself carries no model.
//
// When legacy type+partner matching finds no usable enabled row, resolution
// falls back to the marked default service (or the only enabled service).
// Without this fallback a stale partner such as "anthropic" leaves opts.APIKey
// empty while the only configured service is an OpenAI-compatible endpoint.
// The agent boots, but every LLM call returns 401 and the decide stage
// degrades to SILENCE. The effective partner is taken from the default row,
// so buildPartnerChatModel uses the protocol that matches its base_url.
func (e *Engine) resolveAgentCredentials(ctx context.Context, configJSON, providerName, partner string) (apiKey, baseURL, apiStyle, cfgModel, effectivePartner string, err error) {
	profile := configProviderProfile(configJSON)
	if profile == "" {
		matched, matchErr := e.hasMatchingProviderConfig(ctx, providerName, partner)
		if matchErr != nil {
			return "", "", "", "", "", matchErr
		}
		if !matched {
			if pc, data := e.markedDefaultService(ctx); pc != nil {
				return e.credentialsFromRow(ctx, pc, data)
			}
		}
		apiKey, baseURL, apiStyle, cfgModel, err = e.resolveProviderCredentials(ctx, providerName, partner)
		return apiKey, baseURL, apiStyle, cfgModel, partner, err
	}

	configs, err := e.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return "", "", "", "", "", err
	}
	for _, pc := range configs {
		if pc.Name != profile || !pc.Enabled {
			continue
		}
		var configData map[string]string
		if err := json.Unmarshal([]byte(pc.Config), &configData); err != nil {
			return "", "", "", "", "", fmt.Errorf("provider profile %q has invalid config JSON: %w", profile, err)
		}
		return e.credentialsFromRow(ctx, pc, configData)
	}
	return "", "", "", "", "", fmt.Errorf("provider profile %q not found or disabled", profile)
}

// hasMatchingProviderConfig reports whether legacy type+partner resolution
// can find an enabled row that carries credentials or a base_url. A row with
// neither is skipped by resolveProviderCredentials, so it must not count as a
// match: counting it would keep the stale partner and skip the default-service
// fallback.
func (e *Engine) hasMatchingProviderConfig(ctx context.Context, providerType, partner string) (bool, error) {
	if e.ProviderRegistry == nil {
		return false, nil
	}
	configs, err := e.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return false, err
	}
	for _, pc := range configs {
		if pc.Type != providerType || !pc.Enabled {
			continue
		}
		var data map[string]string
		if json.Unmarshal([]byte(pc.Config), &data) != nil {
			continue
		}
		if providerType == "langchain" && data["partner"] != partner {
			continue
		}
		if data["api_key_encrypted"] == "" && data["base_url"] == "" {
			continue
		}
		return true, nil
	}
	return false, nil
}

// credentialsFromRow decrypts and returns one provider config row's
// credentials. The effective partner comes from the row, not from the agent,
// so the chat model protocol always matches the endpoint that serves the key.
func (e *Engine) credentialsFromRow(ctx context.Context, pc *repository.ProviderConfig, data map[string]string) (apiKey, baseURL, apiStyle, cfgModel, effectivePartner string, err error) {
	eff := data["partner"]
	rowModel := strings.TrimSpace(data["model"])
	encrypted := data["api_key_encrypted"]
	if encrypted == "" {
		// Keyless row (e.g. ollama or a base_url-only proxy): wire the
		// endpoint and let key resolution fall back to environment variables.
		return "", data["base_url"], data["api_style"], rowModel, eff, nil
	}
	if e.EncryptionKeyRepo == nil {
		return "", "", "", "", "", fmt.Errorf("provider config %q carries an api key but encryption is not initialized", pc.Name)
	}
	encKey, err := e.EncryptionKeyRepo.Get(ctx)
	if err != nil {
		return "", "", "", "", "", err
	}
	decrypted, err := crypto.Decrypt(encKey.PrivateKey, encrypted)
	if err != nil {
		return "", "", "", "", "", err
	}
	return decrypted, data["base_url"], data["api_style"], rowModel, eff, nil
}

// startMemoryDecay launches a background goroutine that periodically
// decays memory importance, evicts excess memories, and cleans up expired entries.
func (e *Engine) startMemoryDecay() {
	ctx, cancel := context.WithCancel(context.Background())
	e.decayCancel = cancel

	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if n, err := e.DecayManager.DecayAll(ctx); err != nil {
					e.logger.Error("memory decay failed", "error", err)
				} else if n > 0 {
					e.logger.Info("memory decay completed", "decayed", n)
				}

				if n, err := e.DecayManager.CleanExpired(ctx); err != nil {
					e.logger.Error("expired memory cleanup failed", "error", err)
				} else if n > 0 {
					e.logger.Info("expired memories cleaned", "count", n)
				}

				// DSN_41: social edge decay (λ per day). The hourly tick gates
				// on 24h since the last decay; lastDecay round-trips through
				// the graph snapshot across restarts.
				if e.SocialGraph != nil && time.Since(e.SocialGraph.MetaLastDecay()) >= 24*time.Hour {
					if n, err := e.SocialGraph.DecayAll(ctx); err != nil {
						e.logger.Error("social graph decay failed", "error", err)
					} else if n > 0 {
						e.logger.Info("social graph decay completed", "decayed", n)
					}
				}
			}
		}
	}()
}

// Stop shuts down the engine.
func (e *Engine) Stop() error {
	e.logger.Info("stopping corp engine")
	// Report stopped from the first statement, not the last. Teardown walks
	// the schedulers and closes providers, and a request admitted during that
	// window would start a scheduler that StopAll has already forgotten about.
	e.status.Store(EngineStatusStopped)
	// Cancel agent assemblies still in flight before tearing down providers.
	e.cancelAgentBoots()
	// Stop background task execution first: in-flight attempts record their
	// interruption while the audit logger and repositories are still live.
	if e.WorkCycleScheduler != nil {
		e.WorkCycleScheduler.Stop()
	}
	// Stop memory decay
	if e.decayCancel != nil {
		e.decayCancel()
		e.decayCancel = nil
	}
	// Stop audit logger
	if e.AuditLogger != nil {
		e.AuditLogger.Stop()
	}
	// Stop task orchestrator
	if e.TaskOrchestrator != nil {
		e.TaskOrchestrator.Stop()
	}
	if e.ReviewWaker != nil {
		e.ReviewWaker.Stop()
	}
	// Stop all schedulers — SchedulerRegistry.StopAll snapshots the four maps
	// under the write lock, clears them, then stops each scheduler outside the
	// lock (scheduler Stop may block on <-done).
	e.schedReg.StopAll()
	// DSN_41: flush the social graph snapshot after all writers (schedulers)
	// have stopped, so tail interactions are persisted.
	if e.SocialGraph != nil {
		e.SocialGraph.Close()
	}
	for _, rt := range e.AgentRegistry.List() {
		rt.SetStatus(agent.StatusOffline)
	}
	// DSN_42 W1: close every agent's provider so external MCP connections
	// (stdio children, HTTP sessions) are reaped on engine shutdown. Agents
	// intentionally stay registered — Stop→Start must keep working — so the
	// runtimes remain reachable via the registry.
	for _, rt := range e.AgentRegistry.List() {
		if rt == nil || !rt.HasProvider() {
			continue
		}
		if prov := rt.GetProvider(); prov != nil {
			if err := prov.Close(); err != nil {
				e.logger.Warn("close provider on engine stop", "error", err)
			}
		}
	}
	// Close corp log files
	if e.logFile != nil {
		e.logFile.Close()
		e.logFile = nil
	}
	if e.agentLogFile != nil {
		e.agentLogFile.Close()
		e.agentLogFile = nil
	}
	if e.schedulerLogFile != nil {
		e.schedulerLogFile.Close()
		e.schedulerLogFile = nil
	}
	return nil
}

// StartConversation creates and starts a room scheduler for the given room.
func (e *Engine) StartConversation(ctx context.Context, roomID string, cfg RoomConversationConfig) *RoomScheduler {
	sched := NewRoomScheduler(roomID, cfg, e.ChatRoomManager, e.AgentRegistry, e.EventBus)
	// Memory hook (PROD memory roadmap task A P1): episodic writes on the
	// human-conversation main path, attributed with chat:/speaker: tags.
	sched.SetMemoryManager(e.MemoryManager)
	if e.schedulerLogger != nil {
		sched.WithCorpLogger(e.schedulerLogger)
	}
	// Feature flag (DSN_36 §6.2 step 1.3): wire ContextAssembler when the
	// corp's flag is ON. The flag defaults to false (FeaturesConfig zero
	// value), so absent configuration leaves the legacy inlined prompt
	// builder as the sole code path — byte-equal to pre-DSN_36 behaviour
	// (DSN_36 §6.3).
	if e.Config != nil && e.Config.Features.ContextAssemblerEnabled {
		assembl := e.getOrCreateContextAssembler(cfg.ContextLimit)
		// SceneSpec mirrors the legacy RoomScheduler behaviour so the
		// assembler's output is byte-equal to the inlined path:
		//   - ResolveSenderNames=true: agentRepo.GetByID resolution
		//   - IncludeTimestamp=false:  no "[HH:MM]" prefix
		//   - IncludeRoomPurpose=true:  RoomScheduler prints Purpose on
		//                               every path (DM and group alike)
		//   - RoomType="":              derived per-call from
		//                               room.IsDirect() inside Assemble,
		//                               matching the legacy isDirect branch
		sceneSpec := ctxasm.SceneSpec{
			ResolveSenderNames: true,
			IncludeTimestamp:   false,
			IncludeRoomPurpose: true,
		}
		sched.SetContextAssembler(assembl, sceneSpec)
	}
	e.schedReg.RegisterRoom(roomID, sched)
	sched.Start(ctx)
	return sched
}

// getOrCreateContextAssembler lazily builds (and caches on the Engine) a
// ContextAssemblerImpl for the given fetchLimit, used by every scheduler
// on this engine when the feature flag is on. The assembler is configured
// so that byte-equality holds when compaction is off (DSN_36 §6.3):
//
//   - fetchLimit matches the scheduler's legacy GetMessages count — same
//     message count as the legacy path, so the rendered message list
//     matches. RoomScheduler / EventDrivenScheduler pass contextLimit
//     (default 20); AutoChatScheduler / OrchestrationScheduler pass 10
//     (hardcoded in their legacy paths).
//   - When FeaturesConfig.ContextBudgetTotal > 0, a real TokenBudget is
//     built via BuildBudget(total, DefaultBudgetRatio()) and compaction
//     may trigger when history exceeds budget.History. When
//     ContextBudgetTotal is 0 (default), the budget is MaxInt32 which
//     disables compaction — byte-equal with the legacy prompt builder
//     (DSN_36 §1.5).
//   - MemorySelector: DSN_36 §2.4 update — when Features.ContextMemoryEnabled
//     is true, a memorySelectorImpl is wired (per-turn dual-path retrieval).
//     Flag OFF (default) keeps nilMemorySelector for byte-equality.
//   - The constructor-injected compactor uses a nil provider as fallback;
//     a ProviderResolver is injected so Assemble constructs a per-call
//     compactor with the agent's real provider when compaction is active.
//     When budget is MaxInt32 (compaction off), the compactor's Compact
//     short-circuits before any provider call, so byte-equal holds.
//
// The cache is keyed by fetchLimit so that schedulers with different
// limits get independent instances (a single shared instance would fetch
// the wrong message count and break byte-equality). Instances are
// stateless apart from their logger, so sharing across rooms with the
// same fetchLimit is safe.
func (e *Engine) getOrCreateContextAssembler(fetchLimit int) *ctxasm.ContextAssemblerImpl {
	e.contextAssemblerMu.Lock()
	defer e.contextAssemblerMu.Unlock()
	if e.contextAssemblers == nil {
		e.contextAssemblers = make(map[int]*ctxasm.ContextAssemblerImpl)
	}
	if a, ok := e.contextAssemblers[fetchLimit]; ok {
		return a
	}

	est := ctxasm.NewDefaultEstimator()

	// Budget: when ContextBudgetTotal > 0, build a real budget that
	// enables compaction. Otherwise use MaxInt32 so the compactor's
	// token trigger never fires — preserving byte-equal output.
	var budget ctxasm.TokenBudget
	if e.Config != nil && e.Config.Features.ContextBudgetTotal > 0 {
		budget = ctxasm.BuildBudget(
			e.Config.Features.ContextBudgetTotal,
			ctxasm.DefaultBudgetRatio(),
		)
	} else {
		budget = ctxasm.TokenBudget{
			Total:   math.MaxInt32,
			History: math.MaxInt32,
		}
	}

	// Constructor-injected compactor with nil provider — used as the
	// fallback when ProviderResolver is absent or returns nil. Even if
	// compaction somehow triggered through this path, the offline
	// fallback (keep recent, drop older without summary) would run
	// instead of calling an LLM.
	compactor := ctxasm.NewConversationCompactor(est, nil)

	log := e.logger
	if log == nil {
		log = slog.Default()
	}
	opts := []ctxasm.Option{
		ctxasm.WithResolver(ctxasm.NewAgentResolver(e.agentRepo)),
		ctxasm.WithFetchLimit(fetchLimit),
		ctxasm.WithProviderResolver(func(agentID string) provider.AIProvider {
			rt, ok := e.AgentRegistry.Get(agentID)
			if !ok {
				return nil
			}
			return rt.GetProvider()
		}),
		ctxasm.WithLogger(log.With("component", "context_assembler", "fetch_limit", fetchLimit)),
	}
	// DSN_36 §2.4: wire MemorySelector when the feature flag is on.
	// Flag OFF (default) ⇒ no MemorySelector ⇒ nilMemorySelector ⇒
	// Select returns nil ⇒ FormatMemoryBlock(nil)="" ⇒ byte-equal
	// with Batch 3.
	if e.Config != nil && e.Config.Features.ContextMemoryEnabled {
		opts = append(opts, ctxasm.WithMemorySelector(
			ctxasm.NewMemorySelector(e.MemoryManager, est),
		))
	}
	a := ctxasm.NewContextAssembler(
		e.ChatRoomManager,
		compactor,
		est,
		budget,
		opts...,
	)
	e.contextAssemblers[fetchLimit] = a
	return a
}

// ResetContextAssemblers clears all cached ContextAssembler instances so the
// next getOrCreateContextAssembler call rebuilds them with the current
// FeaturesConfig. This is intended for test infrastructure (the eval suite)
// where different cases require different feature-flag combinations — the
// cached assembler was built under a previous config and would use stale
// values unless cleared.
func (e *Engine) ResetContextAssemblers() {
	e.contextAssemblerMu.Lock()
	defer e.contextAssemblerMu.Unlock()
	e.contextAssemblers = nil
}

// ConversationConfigFromSettings builds a RoomConversationConfig from the database scheduler config.
func (e *Engine) ConversationConfigFromSettings() RoomConversationConfig {
	cfg := DefaultConversationConfig()
	if e.schedulerConfigRepo == nil || e.corpID == "" {
		return cfg
	}
	sc, err := e.schedulerConfigRepo.GetByCorpID(context.Background(), e.corpID)
	if err != nil {
		return cfg
	}
	if sc.MaxTurnsPerRoom > 0 {
		cfg.MaxTurns = sc.MaxTurnsPerRoom
	}
	if sc.AgentThinkTimeout != "" {
		if d, err := time.ParseDuration(sc.AgentThinkTimeout); err == nil {
			cfg.ThinkTimeout = d
		}
	}
	if sc.IdleRoomTimeout != "" {
		if d, err := time.ParseDuration(sc.IdleRoomTimeout); err == nil {
			cfg.IdleTimeout = d
		}
	}
	// DSN_29 P0-B: propagate StreamOutput so event_scheduler (which consumes
	// EventDrivenConfig, but EventDrivenConfigFromSettings mirrors this logic)
	// honors the corp-wide streaming toggle. Without this line, every room
	// driven by the event-driven scheduler would silently fall back to the
	// default — true on a fresh install, but never updated when the user
	// toggles the setting off.
	cfg.StreamOutput = sc.StreamOutput
	return cfg
}

// StopConversation stops a room scheduler.
func (e *Engine) StopConversation(roomID string) {
	e.schedReg.StopRoom(roomID)
}

// CancelRoom cancels all ongoing agent work in a room by stopping and
// restarting the scheduler. All thinking agents are reset to idle. The
// frontend receives a room.cancelled event to clear UI indicators.
func (e *Engine) CancelRoom(ctx context.Context, roomID string) {
	// Reset all agents in the room to idle
	members, err := e.ChatRoomManager.ListMembers(ctx, roomID)
	if err == nil {
		for _, m := range members {
			if rt, ok := e.AgentRegistry.Get(m.AgentID); ok {
				rt.SetStatus(agent.StatusIdle)
				e.EventBus.Publish(Event{
					Type:    EventAgentStatusChange,
					RoomID:  roomID,
					AgentID: m.AgentID,
					Data:    agent.StatusIdle,
				})
			}
		}
	}

	// Stop the scheduler — this cancels the context and kills all in-flight goroutines
	e.StopConversation(roomID)

	// Broadcast cancel event to frontend
	e.EventBus.Publish(Event{
		Type:   EventRoomCancelled,
		RoomID: roomID,
		Data:   map[string]string{"room_id": roomID},
	})

	// Restart the scheduler so the room remains interactive
	e.restartScheduler(ctx, roomID)
}

// CancelAgent stops a single agent's in-flight generation in a room.
//
// Unlike CancelRoom this does NOT stop or restart the scheduler: the
// scheduler's turn goroutine receives the cancelled turn context, unwinds,
// and the room stays interactive for every other agent. The human-facing
// chat-box button keeps the cancel-all semantics of CancelRoom.
func (e *Engine) CancelAgent(ctx context.Context, roomID, agentID string) bool {
	rt, ok := e.AgentRegistry.Get(agentID)
	if !ok {
		return false
	}
	cancelled := rt.CancelTurn(roomID)
	rt.SetStatus(agent.StatusIdle)
	e.EventBus.Publish(Event{
		Type:    EventAgentStatusChange,
		RoomID:  roomID,
		AgentID: agentID,
		Data:    agent.StatusIdle,
	})
	e.EventBus.Publish(Event{
		Type:    EventAgentCancelled,
		RoomID:  roomID,
		AgentID: agentID,
		Data: map[string]string{
			"room_id":   roomID,
			"agent_id":  agentID,
			"cancelled": strconv.FormatBool(cancelled),
		},
	})
	return cancelled
}

// DSN_30 §5.6.3: sentinel errors for the manual-retry path.
var (
	// ErrAgentBusy is returned by RetryAgent when the target agent is not idle
	// (already thinking / speaking / working). The caller should map this to
	// HTTP 409 Conflict.
	ErrAgentBusy = errors.New("agent is not idle; retry after current work completes")
	// ErrNoTriggerMessage is returned by RetryAgent when the room has no
	// non-self message that could serve as a trigger for the retry. The caller
	// should map this to HTTP 422 Unprocessable Entity.
	ErrNoTriggerMessage = errors.New("no non-self message in room to use as trigger")
)

// retryCapableScheduler is the contract each scheduler family implements to
// support manual retry (DSN_30 §5.6). The engine routes to the running
// scheduler via this interface so RetryAgent stays scheduler-agnostic.
//
// Semantics: the scheduler MUST
//  1. Use newMsgID as the streamingMessages correlation key for all emitted
//     agent.retry / agent.failed / stream.delta / stream.end events.
//  2. Trigger is the message the agent should reply to; it carries the
//     trigger's SenderID / Content for memory updates and logging. The
//     scheduler's context-prompt builder reads the room's history itself
//     (resend semantics — no new user message is persisted).
//  3. Handle CAS / status transitions internally (same as the normal invoke
//     path), so a concurrent message event that already grabbed the agent
//     silently no-ops instead of double-invoking.
type retryCapableScheduler interface {
	RetryAgent(ctx context.Context, agentID string, trigger *repository.Message, newMsgID string) error
}

// RetryAgent re-triggers a single agent's reply for a given trigger message.
// It is the manual-retry entry point for failed bubbles (DSN_30 §5.6).
//
// Semantics ("resend message" model, DSN_30 §5.6.5):
//   - Does NOT create a new user message — reuses the existing trigger.
//   - Context inheritance is automatic: the scheduler's buildContextPrompt
//     reads the room's message history (which is unchanged).
//   - The failed bubble's partial text is NOT continued — a fresh LLM call
//     starts with a new message_id.
//   - Idempotency: returns ErrAgentBusy if the agent is not idle.
//
// triggerMsgID empty → uses the last non-self message in the room.
// Returns the new message ID (for the frontend's streamingMessages Map) and
// the trigger message ID that was used.
func (e *Engine) RetryAgent(ctx context.Context, roomID, agentID, triggerMsgID string) (newMsgID, usedTriggerID string, err error) {
	// 1. Validate room exists.
	if e.ChatRoomManager == nil {
		return "", "", fmt.Errorf("chat room manager not initialized")
	}
	room, err := e.ChatRoomManager.GetRoom(ctx, roomID)
	if err != nil || room == nil {
		return "", "", fmt.Errorf("room %s: %w", roomID, err)
	}

	// 2. Validate agent exists and is idle.
	rt, ok := e.AgentRegistry.Get(agentID)
	if !ok {
		return "", "", fmt.Errorf("agent %s: not found", agentID)
	}
	if rt.GetStatus() != agent.StatusIdle {
		return "", "", ErrAgentBusy
	}

	// 3. Resolve trigger message.
	var trigger *repository.Message
	if triggerMsgID != "" {
		msg, getErr := e.messageRepo.GetByID(ctx, triggerMsgID)
		if getErr != nil {
			return "", "", fmt.Errorf("trigger message %s: %w", triggerMsgID, getErr)
		}
		trigger = msg
	} else {
		// Default: last non-self message in the room.
		msgs, _ := e.ChatRoomManager.GetMessagesUnbounded(ctx, roomID, 50)
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].SenderID != agentID && msgs[i].Type == repository.MessageTypeText {
				trigger = msgs[i]
				break
			}
		}
	}
	if trigger == nil {
		return "", "", ErrNoTriggerMessage
	}

	// 4. Allocate new message ID for frontend correlation.
	newMsgID = repository.NewID()

	// 5. Route to the running scheduler. If none is running, start one so the
	// retry button is resilient to scheduler teardown (e.g. after CancelRoom).
	// The design doc (§5.6.5) says "do not restart the scheduler"; we interpret
	// that as "don't stop+restart", not "don't ensure one is running". Starting
	// a fresh scheduler is the conservative choice — flagged for lead
	// confirmation.
	if !e.IsSchedulerRunning(roomID) {
		if startErr := e.startSchedulerForRoom(ctx, roomID); startErr != nil {
			return "", "", fmt.Errorf("start scheduler for retry: %w", startErr)
		}
	}

	sched := e.lookupRetryScheduler(roomID)
	if sched == nil {
		return "", "", fmt.Errorf("no retry-capable scheduler running for room %s", roomID)
	}

	// 6. Execute in a goroutine to avoid blocking the HTTP handler. The
	// scheduler's RetryAgent handles status CAS internally; if the agent
	// becomes busy between the idle check above and the goroutine start, the
	// CAS fails and the retry silently no-ops (same dedup semantics as a
	// duplicate room.message event).
	go func() {
		if retryErr := sched.RetryAgent(context.Background(), agentID, trigger, newMsgID); retryErr != nil {
			e.logger.Warn("manual retry failed",
				"room", roomID, "agent", agentID, "error", retryErr)
		}
	}()

	return newMsgID, trigger.ID, nil
}

// lookupRetryScheduler returns the running scheduler for the room that
// implements retryCapableScheduler, or nil if none. Priority matches
// SchedulerKindRunning: orchestration > autochat > event_driven > legacy.
func (e *Engine) lookupRetryScheduler(roomID string) retryCapableScheduler {
	return e.schedReg.LookupRetry(roomID)
}

// restartScheduler re-creates the appropriate scheduler for a room via the factory
// (DSN_27 §4.7). All former branches on room_type/mode are funnelled through
// startSchedulerForRoom so orchestration-mode rooms are handled uniformly.
func (e *Engine) restartScheduler(ctx context.Context, roomID string) {
	_ = e.startSchedulerForRoom(ctx, roomID)
}

// StartEventDrivenConversation creates and starts an event-driven scheduler for a room.
func (e *Engine) StartEventDrivenConversation(ctx context.Context, roomID string, cfg EventDrivenConfig) *EventDrivenScheduler {
	// Scheduler lifetime belongs to the ENGINE, never to the triggering
	// request: the lazy restart path (EnsureSchedulerForRoom via the
	// SendMessage handler) passes an HTTP request context, and a scheduler
	// bound to it died the moment that request completed — mid-generation
	// "langchain stream: context canceled". WithoutCancel keeps context
	// values, drops the request's cancellation; Stop still works through
	// the scheduler's own cancel.
	ctx = context.WithoutCancel(ctx)
	sched := NewEventDrivenScheduler(roomID, cfg, e.ChatRoomManager, e.TaskManager, e.AgentRegistry, e.EventBus)
	// Memory hook (PROD memory roadmap task A P1): episodic writes with
	// chat:/speaker: attribution on every conversational surface.
	sched.SetMemoryManager(e.MemoryManager)
	// Room-scoped approval hook: supervised-mode approvals raised during a
	// turn carry this room's ID on the pending approval + SSE event.
	sched.SetToolApprovalManager(e.ToolApproval)
	// Decision store: the group-chat decide stage persists its verdict here
	// so the thinking page has history, not only a live pulse.
	sched.SetDecisionRepo(e.decisionRecordRepo)
	if e.schedulerLogger != nil {
		sched.WithCorpLogger(e.schedulerLogger)
	}
	// Feature flag (DSN_36 §6.2 B3.0): wire ContextAssembler when the
	// corp's flag is ON. fetchLimit = cfg.ContextLimit (same as the
	// legacy GetMessages call) and the base SceneSpec mirrors the legacy
	// EventDrivenScheduler behaviour so flag ON produces a byte-equal
	// prompt. Flag OFF ⇒ SetContextAssembler never called ⇒ legacy path.
	if e.Config != nil && e.Config.Features.ContextAssemblerEnabled {
		assembl := e.getOrCreateContextAssembler(cfg.ContextLimit)
		sceneSpec := ctxasm.SceneSpec{
			ResolveSenderNames: true,
			IncludeTimestamp:   false,
			IncludeRoomPurpose: true,
			// RoomType left "" — derived per-call from room.IsDirect().
		}
		sched.SetContextAssembler(assembl, sceneSpec)
	}
	e.schedReg.RegisterEventDriven(roomID, sched)
	sched.Start(ctx)
	return sched
}

// EventDrivenConfigFromSettings builds an EventDrivenConfig from the database scheduler config.
func (e *Engine) EventDrivenConfigFromSettings() EventDrivenConfig {
	cfg := DefaultEventDrivenConfig()
	if e.schedulerConfigRepo == nil || e.corpID == "" {
		return cfg
	}
	sc, err := e.schedulerConfigRepo.GetByCorpID(context.Background(), e.corpID)
	if err != nil {
		return cfg
	}
	if sc.MaxTurnsPerRoom > 0 {
		cfg.MaxTurns = sc.MaxTurnsPerRoom
	}
	if sc.AgentThinkTimeout != "" {
		if d, err := time.ParseDuration(sc.AgentThinkTimeout); err == nil {
			cfg.ThinkTimeout = d
		}
	}
	if sc.IdleRoomTimeout != "" {
		if d, err := time.ParseDuration(sc.IdleRoomTimeout); err == nil {
			cfg.IdleTimeout = d
		}
	}
	// DSN_29 P0-B: propagate StreamOutput so event_scheduler honors the
	// corp-wide streaming toggle.
	cfg.StreamOutput = sc.StreamOutput
	return cfg
}

// Status returns the current engine status (concurrency-safe).
func (e *Engine) Status() EngineStatus {
	return e.status.Load().(EngineStatus)
}

// CorpID returns the current corp ID.
func (e *Engine) CorpID() string {
	e.corpMu.RLock()
	defer e.corpMu.RUnlock()
	return e.corpID
}

// SetCorpID switches the active corp. Use with caution: agents won't reload automatically.
func (e *Engine) SetCorpID(id string) {
	e.corpMu.Lock()
	defer e.corpMu.Unlock()
	e.corpID = id
}

// SwitchCorp moves the running engine to a different corp.
//
// Stop() deliberately leaves agent runtimes registered so that a same-corp
// Stop→Start keeps working (DSN_42 W1). Switching corps has to undo that:
// otherwise the previous corp's employees stay in the registry and answer
// alongside the new corp's agents.
//
// If the new corp fails to start, the previous one is started again — a failed
// switch must not leave the server running with no corp at all.
func (e *Engine) SwitchCorp(ctx context.Context, corpID string) error {
	if corpID == "" {
		return fmt.Errorf("corp id is required")
	}
	if _, err := e.CorpManager.GetCorp(ctx, corpID); err != nil {
		return fmt.Errorf("get corp %s: %w", corpID, err)
	}
	// Serialize switches. Two at once would stop and restart the engine twice
	// and could boot two corps' agents into one registry.
	e.switchMu.Lock()
	defer e.switchMu.Unlock()

	if corpID == e.CorpID() {
		return nil
	}

	previous := e.CorpID()
	e.logger.Info("switching corp", "from", previous, "to", corpID)

	if err := e.Stop(); err != nil {
		return fmt.Errorf("stop engine before corp switch: %w", err)
	}

	// One atomic clear. Unregistering from a List() snapshot would leave
	// behind anything registered between the snapshot and the unregisters.
	dropped := e.AgentRegistry.Clear()
	e.logger.Info("cleared agents for corp switch", "dropped", dropped)

	if err := e.StartWithCorpID(ctx, corpID); err != nil {
		// Roll back so a failed switch does not leave the server running with
		// no corp at all. If the rollback also fails the engine really is down,
		// and the error has to say so — otherwise the caller reports a plain
		// switch failure while every agent capability is dead.
		if previous == "" {
			return fmt.Errorf("start corp %s: %w (no previous corp to roll back to; engine is stopped)",
				corpID, err)
		}
		if rbErr := e.StartWithCorpID(ctx, previous); rbErr != nil {
			e.logger.Error("rollback after failed corp switch failed",
				"corp_id", previous, "error", rbErr)
			return fmt.Errorf("start corp %s: %w (rollback to %s also failed: %v; engine is stopped)",
				corpID, err, previous, rbErr)
		}
		return fmt.Errorf("start corp %s: %w (rolled back to %s)", corpID, err, previous)
	}

	e.logger.Info("corp switched", "corp_id", corpID, "agents", e.AgentRegistry.Count())
	return nil
}

// ReloadMemoryEngine rebuilds the LadyM MemoryEngine from the corp's persisted
// config and atomically swaps it into the MemoryManager via
// Manager.ReplaceEngine.
//
// This is the single entry point for both startup-time wiring (StartWithCorpID)
// and runtime hot-swap (PATCH /corps/:id/memory-engine). The swap is serialized
// with concurrent Store/Search/Delete under the Manager's write lock, so no
// data race can occur even when agents are actively using memory while the
// engine is replaced.
//
// DSN_38 fail-fast: NewMemoryEngineWithDeps returns an error on any LadyM
// construction failure (bad config, unreachable embedding provider, unknown
// engine type). The old engine keeps running in that case — the swap
// only happens after the new engine was built successfully.
//
// DSN_38 erratum (2026-10-15): engine types retired by DSN_38 (fts5/chromem/
// hybrid) no longer abort startup. Corps still carrying one of those legacy
// segments are auto-healed to LadyM — the old chromem vector options are
// mapped to their LadyM analogs so an existing Ollama/OpenAI embedding setup
// survives — and the segment is rewritten so the heal happens exactly once.
// Genuinely unknown types keep the fail-fast.
func (e *Engine) ReloadMemoryEngine(ctx context.Context, corpID string) error {
	corp, err := e.CorpManager.GetCorp(ctx, corpID)
	if err != nil {
		return fmt.Errorf("get corp %s for memory reload: %w", corpID, err)
	}

	configJSON := corp.Config
	if healed, changed := healLegacyMemoryEngine(corp.Config); changed {
		e.logger.Warn("legacy memory engine config auto-healed to LadyM (DSN_38 erratum); "+
			"vector options mapped where possible — run a reindex after startup if retrieval looks thin",
			"corp_id", corp.ID, "healed_type", healed.Type)
		if err := e.CorpManager.UpdateCorpMemoryEngine(ctx, corp.ID, healed); err != nil {
			return fmt.Errorf("heal legacy memory engine config: %w", err)
		}
		wrapped := struct {
			MemoryEngine *memory.EngineConfig `json:"memory_engine"`
		}{MemoryEngine: healed}
		data, err := json.Marshal(wrapped)
		if err != nil {
			return fmt.Errorf("marshal healed engine config: %w", err)
		}
		configJSON = string(data)
	}

	newEngine, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:         e.DB,
		CorpID:     corp.ID,
		CorpName:   corp.Name,
		ConfigJSON: configJSON,
		KeyResolver: func(ctx context.Context, providerType string) (string, string, error) {
			key, baseURL, _, _, err := e.resolveProviderCredentials(ctx, providerType, "")
			return key, baseURL, err
		},
	})
	if err != nil {
		return fmt.Errorf("build memory engine: %w", err)
	}

	if e.MemoryManager == nil {
		// Defensive: NewEngine always creates a Manager, so this only triggers
		// in tests that construct a bare Engine. Create one now.
		e.MemoryManager = memory.NewManagerWithEngine(newEngine, e.DB)
	} else {
		if err := e.MemoryManager.ReplaceEngine(newEngine); err != nil {
			return fmt.Errorf("replace memory engine: %w", err)
		}
	}

	e.logger.Info("memory engine reloaded",
		"corp_id", corp.ID, "engine_type", fmt.Sprintf("%T", newEngine))
	return nil
}

// healLegacyMemoryEngine rewrites a pre-DSN_38 memory_engine segment
// (fts5/chromem/hybrid) into LadyM. The old chromem vector options map to
// their LadyM analogs (embedding provider/model/base URL) so an existing
// Ollama/OpenAI embedding setup survives the heal; fts5/hybrid have no
// analog and heal to LadyM defaults. Unknown types are NOT healed — the
// factory's fail-fast stays authoritative for them.
func healLegacyMemoryEngine(configJSON string) (*memory.EngineConfig, bool) {
	cfg, ok := memory.ParseEngineConfigJSON(configJSON)
	if !ok || cfg.Type == "" || cfg.Type == string(memory.EngineTypeLadyM) {
		return nil, false
	}
	if !memory.RemovedEngineTypes[cfg.Type] {
		return nil, false
	}

	healed := &memory.EngineConfig{Type: string(memory.EngineTypeLadyM)}
	// chromem_options sits one level down in the canonical wrapped form
	// ({"memory_engine":{...}}) and at the top in the bare form — both are
	// accepted by ParseEngineConfigJSON, so unwrap first when present.
	chromemJSON := configJSON
	var wrapped struct {
		MemoryEngine json.RawMessage `json:"memory_engine"`
	}
	if err := json.Unmarshal([]byte(configJSON), &wrapped); err == nil && len(wrapped.MemoryEngine) > 0 {
		chromemJSON = string(wrapped.MemoryEngine)
	}
	var raw struct {
		ChromemOptions *struct {
			EmbeddingProvider string `json:"embedding_provider"`
			EmbeddingModel    string `json:"embedding_model"`
			EmbeddingBaseURL  string `json:"embedding_base_url"`
		} `json:"chromem_options"`
	}
	_ = json.Unmarshal([]byte(chromemJSON), &raw)
	if co := raw.ChromemOptions; co != nil &&
		(co.EmbeddingProvider == "ollama" || co.EmbeddingProvider == "openai") {
		healed.LadyMOptions = &memory.LadyMOptions{
			Embedding:        co.EmbeddingProvider,
			EmbeddingModel:   co.EmbeddingModel,
			EmbeddingBaseURL: co.EmbeddingBaseURL,
		}
	}
	return healed, true
}

// InitManagers initializes ChatRoomManager, TaskManager, and other managers
// using the current corpID. Useful for test setup without a full Start.
func (e *Engine) InitManagers() {
	e.OrgManager.SetCorpID(e.corpID)
	e.ChatRoomManager = NewChatRoomManager(
		e.roomRepo, e.messageRepo, e.agentRepo, e.EventBus, e.corpID,
	).WithRoomContextRepo(e.roomContextRepo)
	e.TaskManager = NewTaskManager(e.taskRepo, e.artifactRepo, e.ChatRoomManager, e.EventBus, e.corpID)
	e.TaskManager.SetAgentRepo(e.agentRepo)
	// DSN_41: close the previous instance first so re-init cannot leak its
	// publisher goroutine. Schedulers/onboarders built before the rebuild
	// keep stale pointers — InitManagers has no production callers, tests
	// own that trade-off.
	if e.SocialGraph != nil {
		e.SocialGraph.Close()
	}
	e.SocialGraph = NewSocialGraph(e.newSocialGraphDeps())
}

// newSocialGraphDeps assembles the Vectra-backed social graph dependencies
// (DSN_41 §5.3): the corp-scoped snapshot path, config knobs, the frozen
// legacy table as migration source, and an agent lookup for node labelling.
// Test harnesses may build engines with nil Config/agentRepo, so every
// dependency degrades to its zero value instead of panicking.
func (e *Engine) newSocialGraphDeps() SocialGraphDeps {
	var cfg config.SocialConfig
	if e.Config != nil {
		cfg = e.Config.Social
	}
	deps := SocialGraphDeps{
		CorpName: e.corpName,
		CorpID:   e.corpID,
		EventBus: e.EventBus,
		Cfg:      cfg,
		AgentInfo: func(id string) (name, role string, ok bool) {
			if e.agentRepo == nil {
				return "", "", false
			}
			ag, err := e.agentRepo.GetByID(context.Background(), id)
			if err != nil || ag == nil {
				return "", "", false
			}
			return ag.Name, ag.Role, true
		},
		Logger: e.logger,
	}
	if e.socialEdgeRepo != nil {
		deps.LegacyRepo = e.socialEdgeRepo
	}
	deps.Embed = e.buildSocialEmbedFn()
	return deps
}

// buildSocialEmbedFn wires the DSN_49 C2 semantic-search embedder from the
// corp's memory-engine embedding configuration (construction-time snapshot:
// memory hot-reloads do not rewire it — restart to pick up a model change).
// Best-effort by contract: no provider / the deterministic hashing provider
// / any construction failure yields nil, which disables the feature instead
// of blocking startup (the fail-fast probing of the LadyM path is
// deliberately not reused here).
func (e *Engine) buildSocialEmbedFn() func(ctx context.Context, text string) ([]float32, error) {
	if e.CorpManager == nil || e.corpID == "" {
		return nil
	}
	corp, err := e.CorpManager.GetCorp(context.Background(), e.corpID)
	if err != nil {
		e.logger.Warn("social graph semantic search disabled: corp config unavailable", "error", err)
		return nil
	}
	opts := memory.ParseEmbeddingOptions(corp.Config)
	provider := memory.BuildEmbedderBestEffort(memory.EngineDeps{
		KeyResolver: func(ctx context.Context, providerType string) (string, string, error) {
			key, baseURL, _, _, err := e.resolveProviderCredentials(ctx, providerType, "")
			return key, baseURL, err
		},
	}, opts)
	if provider == nil {
		return nil
	}
	e.logger.Info("social graph semantic search enabled",
		"embedding", opts.Embedding, "model", opts.EmbeddingModel)
	return provider.Embed
}

// CorpName returns the cached corp name.
func (e *Engine) CorpName() string {
	e.corpMu.RLock()
	defer e.corpMu.RUnlock()
	return e.corpName
}

// CorpMission returns the cached corp mission.
func (e *Engine) CorpMission() string {
	e.corpMu.RLock()
	defer e.corpMu.RUnlock()
	return e.corpMission
}

// SetCorpInfo updates the cached corp name and mission.

// SetMCPBridge sets the MCP tool bridge for agent tool provisioning.
// Must be called before Start() so bootAgent can use MCP tools.
func (e *Engine) SetMCPBridge(bridge MCPToolBridge) {
	e.mcpBridge = bridge
}

// SetCorpInfo updates the cached corp name and mission.
func (e *Engine) SetCorpInfo(name, mission string) {
	e.corpName = name
	e.corpMission = mission
}

// HireAndBoot creates a new agent via OrgManager, sets up workspace, and boots the runtime.
func (e *Engine) HireAndBoot(ctx context.Context, req HireRequest) (*repository.Agent, error) {
	if e.OrgManager == nil {
		return nil, fmt.Errorf("org manager not initialized")
	}

	agentRec, err := e.OrgManager.HireAgent(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("hire agent: %w", err)
	}

	// Create workspace
	deptName := ""
	if agentRec.DeptID != "" {
		if dept, err := e.OrgManager.GetDept(ctx, agentRec.DeptID); err == nil {
			deptName = dept.Name
		}
	}

	var agentCfg config.AgentConfig
	json.Unmarshal([]byte(agentRec.Config), &agentCfg)

	ws, err := e.WorkspaceManager.CreateWorkspace(
		e.corpName, agentRec.Name, agentRec.Role, deptName,
		agentRec.Provider, agentRec.Model,
	)
	if err != nil {
		return agentRec, fmt.Errorf("create workspace: %w", err)
	}
	agentRec.WorkspaceDir = ws.Path
	// Persist the workspace dir so boot-time skill sync does not skip this
	// agent on the next restart (regression flagged in bdfb2b0).
	if err := e.OrgManager.UpdateAgent(ctx, agentRec); err != nil {
		e.logger.Warn("persist workspace dir failed", "agent", agentRec.Name, "error", err)
	}

	// Boot the runtime
	if err := e.bootAgent(ctx, agentRec); err != nil {
		return agentRec, fmt.Errorf("boot agent: %w", err)
	}

	// DSN_41: register the hire in the social graph so the node carries the
	// agent label before any interaction creates edges through it.
	if e.SocialGraph != nil {
		e.SocialGraph.EnsureAgentNode(agentRec.ID, agentRec.Name, agentRec.Role)
	}

	return agentRec, nil
}

// FireAndShutdown fires an agent via OrgManager and removes runtime.
func (e *Engine) FireAndShutdown(ctx context.Context, agentID string) error {
	if e.OrgManager == nil {
		return fmt.Errorf("org manager not initialized")
	}

	if err := e.OrgManager.FireAgent(ctx, agentID); err != nil {
		return fmt.Errorf("fire agent: %w", err)
	}

	// DSN_42 W1: close the provider before unregistering so external MCP
	// stdio children and HTTP sessions owned by langchain providers are
	// reaped on every agent exit path.
	e.closeAgentProvider(agentID)

	// Remove from registry
	e.AgentRegistry.Unregister(agentID)
	return nil
}

// closeAgentProvider closes the agent's AI provider (if present) before an
// exit path (fire/reboot/shutdown). All current providers have no-op or
// idempotent Close implementations; langchain's closes external MCP
// connections (DSN_42 W1). Must run BEFORE Unregister — afterwards the
// runtime is no longer retrievable.
func (e *Engine) closeAgentProvider(agentID string) {
	rt, ok := e.AgentRegistry.Get(agentID)
	if !ok {
		return
	}
	if rt == nil || !rt.HasProvider() {
		return
	}
	if prov := rt.GetProvider(); prov != nil {
		if err := prov.Close(); err != nil {
			e.logger.Warn("close provider on agent exit", "agent", agentID, "error", err)
		}
	}
}

// RebootAgent tears down and re-boots an agent runtime so that config changes
// (external skills, personality, tools, etc.) take effect without restarting
// the whole engine.
func (e *Engine) RebootAgent(ctx context.Context, agentID string) error {
	a, err := e.OrgManager.GetAgent(ctx, agentID)
	if err != nil {
		return fmt.Errorf("get agent for reboot: %w", err)
	}
	e.closeAgentProvider(agentID)
	if err := e.AgentRegistry.Unregister(agentID); err != nil {
		e.logger.Warn("unregister before reboot", "agent", agentID, "error", err)
	}
	return e.bootAgent(ctx, a)
}

// StartGroupChat creates a group chat room, adds the specified agents, sends a
// welcome system message and starts an EventDrivenScheduler for the room.
// It returns the created room. The human user is NOT added as a member since
// the human observes via the TUI, not as a room member.
func (e *Engine) StartGroupChat(ctx context.Context, name, purpose string, agentIDs []string) (*repository.ChatRoom, error) {
	if e.ChatRoomManager == nil {
		return nil, fmt.Errorf("chat room manager not initialized")
	}
	if len(agentIDs) == 0 {
		return nil, fmt.Errorf("at least one agent must be specified")
	}

	// Create the room
	room, err := e.ChatRoomManager.CreateRoom(ctx, name, purpose, "human")
	if err != nil {
		return nil, fmt.Errorf("create group chat room: %w", err)
	}

	// Add all specified agents and run onboarding
	for _, agentID := range agentIDs {
		if err := e.ChatRoomManager.JoinRoom(ctx, room.ID, agentID); err != nil {
			e.logger.Error("failed to add agent to group chat", "agent", agentID, "room", room.ID, "error", err)
			continue
		}
		if e.Onboarder != nil {
			if _, err := e.Onboarder.Onboard(ctx, room.ID, agentID, "human"); err != nil {
				e.logger.Warn("onboarding failed", "agent", agentID, "error", err)
			}
		}
	}

	// Send a welcome system message
	welcomeMsg := fmt.Sprintf("Group chat '%s' started. Purpose: %s", name, purpose)
	e.ChatRoomManager.SendMessage(ctx, room.ID, "system", welcomeMsg, repository.MessageTypeSystem)

	// Start event-driven scheduler (freeform sub-type: event_driven).
	cfg := e.EventDrivenConfigFromSettings()
	e.StartEventDrivenConversation(ctx, room.ID, cfg)

	e.logger.Info("group chat started", "room", room.ID, "name", name, "agents", len(agentIDs))
	return room, nil
}

// StartAutoGroupChat creates a group chat room with auto-scheduling (perception-based).
// Unlike StartGroupChat (event-driven), this uses the AutoChatScheduler with social graph,
// topic tracking, and inner monologue for natural agent participation.
func (e *Engine) StartAutoGroupChat(ctx context.Context, name, purpose string, agentIDs []string) (*repository.ChatRoom, error) {
	if e.ChatRoomManager == nil {
		return nil, fmt.Errorf("chat room manager not initialized")
	}
	if len(agentIDs) == 0 {
		return nil, fmt.Errorf("at least one agent must be specified")
	}

	// Create the room
	room, err := e.ChatRoomManager.CreateRoom(ctx, name, purpose, "human")
	if err != nil {
		return nil, fmt.Errorf("create auto group chat room: %w", err)
	}

	// Add all specified agents and run onboarding
	for _, agentID := range agentIDs {
		if err := e.ChatRoomManager.JoinRoom(ctx, room.ID, agentID); err != nil {
			e.logger.Error("failed to add agent to auto group chat", "agent", agentID, "room", room.ID, "error", err)
			continue
		}
		if e.Onboarder != nil {
			if _, err := e.Onboarder.Onboard(ctx, room.ID, agentID, "human"); err != nil {
				e.logger.Warn("onboarding failed", "agent", agentID, "error", err)
			}
		}
	}

	// Send a welcome system message
	welcomeMsg := fmt.Sprintf("Auto group chat '%s' started. Purpose: %s", name, purpose)
	e.ChatRoomManager.SendMessage(ctx, room.ID, "system", welcomeMsg, repository.MessageTypeSystem)

	// Start auto-chat scheduler
	cfg := e.AutoChatConfigFromSettings()
	e.StartAutoConversation(ctx, room.ID, cfg)

	e.logger.Info("auto group chat started", "room", room.ID, "name", name, "agents", len(agentIDs))
	return room, nil
}

// StartAutoConversation creates and starts an auto-chat scheduler for a room.
func (e *Engine) StartAutoConversation(ctx context.Context, roomID string, cfg AutoChatConfig) *AutoChatScheduler {
	// Same detachment rule as StartEventDrivenConversation above.
	ctx = context.WithoutCancel(ctx)
	coordCfg := SpeakingCoordinatorConfig{
		BatchWindow:   cfg.BatchWindow,
		MaxPerTrigger: cfg.MaxRepliesPerTrigger,
		BufferSize:    10,
	}
	coordinator := NewSpeakingCoordinator(coordCfg, e.ChatRoomManager)
	coordinator.SetMemoryManager(e.MemoryManager) // task A P1 episodic hook
	coordinator.Start(ctx)

	sched := NewAutoChatScheduler(
		roomID, cfg,
		e.ChatRoomManager,
		e.AgentRegistry,
		e.EventBus,
		e.SocialGraph,
		e.TopicTracker,
		coordinator,
		e.MemoryManager,
		e.decisionRecordRepo,
	)
	if e.schedulerLogger != nil {
		sched.WithCorpLogger(e.schedulerLogger)
	}
	// Room-scoped approval hook: DM rooms resolve to AutoChat, so
	// supervised-mode approvals in 1-on-1 chats carry the room's ID too.
	sched.SetToolApprovalManager(e.ToolApproval)
	// DSN_44: decision-engine provider — read per CONSIDER evaluation so
	// PATCH hot-swaps take effect on the next message.
	sched.WithDecisionEngineProvider(e.DecisionEngineWithConfig)
	// Feature flag (DSN_36 §6.2 B3.0): wire ContextAssembler when the
	// corp's flag is ON. fetchLimit = 10 (hardcoded in the legacy
	// generateReply / generateDirectReply / generateDirectReplyStream
	// paths) and the base SceneSpec mirrors the legacy AutoChatScheduler
	// behaviour so flag ON produces a byte-equal prompt. The DM paths
	// (generateDirectReply / generateDirectReplyStream) will override
	// IncludeRoomPurpose=false per-call in step 2.2 (DM suppresses the
	// Purpose line). Flag OFF ⇒ legacy path.
	if e.Config != nil && e.Config.Features.ContextAssemblerEnabled {
		assembl := e.getOrCreateContextAssembler(10)
		sceneSpec := ctxasm.SceneSpec{
			ResolveSenderNames: false,
			IncludeTimestamp:   true,
			IncludeRoomPurpose: true,
			// RoomType left "" — derived per-call from room.IsDirect().
		}
		sched.SetContextAssembler(assembl, sceneSpec)
	}
	e.schedReg.RegisterAutoChat(roomID, sched)

	// Inject distiller if we have a provider and memory manager
	if e.MemoryManager != nil {
		agents := e.AgentRegistry.List()
		if len(agents) > 0 {
			if prov := agents[0].GetProvider(); prov != nil {
				sched.SetDistiller(memory.NewDistiller(e.MemoryManager, prov))
			}
		}
	}

	sched.Start(ctx)
	return sched
}

// AutoChatConfigFromSettings builds an AutoChatConfig from the database scheduler config.
func (e *Engine) AutoChatConfigFromSettings() AutoChatConfig {
	cfg := DefaultAutoChatConfig()
	if e.schedulerConfigRepo == nil || e.corpID == "" {
		return cfg
	}
	sc, err := e.schedulerConfigRepo.GetByCorpID(context.Background(), e.corpID)
	if err != nil {
		return cfg
	}
	if sc.MaxTurnsPerRoom > 0 {
		cfg.MaxTurns = sc.MaxTurnsPerRoom
	}
	if sc.AgentThinkTimeout != "" {
		if d, err := time.ParseDuration(sc.AgentThinkTimeout); err == nil {
			cfg.ThinkTimeout = d
		}
	}
	if sc.IdleRoomTimeout != "" {
		if d, err := time.ParseDuration(sc.IdleRoomTimeout); err == nil {
			cfg.IdleTimeout = d
		}
	}
	cfg.StreamOutput = sc.StreamOutput
	return cfg
}

// PersistRoomOrchestration writes the orchestration_mode + orchestration_config columns
// for the given room. Used by CreateRoom handler (DSN_27 §4.8) after the room row exists.
func (e *Engine) PersistRoomOrchestration(ctx context.Context, room *repository.ChatRoom) error {
	if e.roomRepo == nil {
		return fmt.Errorf("room repo not initialized")
	}
	if room.OrchestrationMode == "" {
		room.OrchestrationMode = string(ModeFreeform)
	}
	return e.roomRepo.UpdateOrchestration(ctx, room.ID, room.OrchestrationMode, room.OrchestrationConfig)
}

// schedulerKind labels which scheduler family a room should use.
type schedulerKind int

const (
	schedulerAutoChat schedulerKind = iota
	schedulerOrchestration
)

// resolveScheduler is the SINGLE decision point for "which scheduler should this room run"
// (DSN_27 §4.7). All callers must go through startSchedulerForRoom rather than branching
// on mode themselves.
//
// Decision matrix:
//
//	room_type=direct            → AutoChat (freeform behaviour), mode ignored
//	mode=freeform               → AutoChat
//	mode ∈ {sequential,concurrent,handoff,groupchat} → OrchestrationScheduler
func (e *Engine) resolveScheduler(ctx context.Context, roomID string) schedulerKind {
	if e.ChatRoomManager == nil {
		return schedulerAutoChat
	}
	room, err := e.ChatRoomManager.GetRoom(ctx, roomID)
	if err != nil || room == nil {
		return schedulerAutoChat // safe fallback
	}
	if room.IsDirect() {
		return schedulerAutoChat // DM exemption
	}
	mode, err := ParseMode(room.OrchestrationMode)
	if err != nil {
		return schedulerAutoChat
	}
	if mode.NeedsOrchestrationScheduler() {
		return schedulerOrchestration
	}
	return schedulerAutoChat
}

// startSchedulerForRoom is the single entry point for launching a room's scheduler.
// CreateRoom handler, StartGroupChat, StartAutoGroupChat and restartScheduler must
// call this instead of branching on mode themselves (DSN_27 R5).
func (e *Engine) startSchedulerForRoom(ctx context.Context, roomID string) error {
	if e.IsSchedulerRunning(roomID) {
		return nil
	}
	switch e.resolveScheduler(ctx, roomID) {
	case schedulerOrchestration:
		return e.startOrchestration(ctx, roomID)
	default:
		cfg := e.AutoChatConfigFromSettings()
		e.StartAutoConversation(ctx, roomID, cfg)
		return nil
	}
}

// StartSchedulerForRoom is the exported wrapper around startSchedulerForRoom so the
// HTTP handler layer (in a different package) can invoke the factory without
// duplicating the decision matrix.
func (e *Engine) StartSchedulerForRoom(ctx context.Context, roomID string) error {
	return e.startSchedulerForRoom(ctx, roomID)
}

// SchedulerTypeAuto and SchedulerTypeEventDriven name the freeform sub-types
// historically carried by the CreateRoom request's scheduler_type field. They
// are NOT persisted; EnsureSchedulerForRoom consumes them only at creation time
// to split freeform rooms between AutoChat and EventDriven.
const (
	SchedulerTypeAuto        = "auto"
	SchedulerTypeEventDriven = "event_driven"
)

// LegacyFreeformHint is the sentinel passed by the SendMessage fallback path
// when consulting EnsureSchedulerForRoom. SendMessage's request body carries
// no scheduler_type field, and the column is not persisted; the pre-fix
// behaviour for freeform rooms was EventDriven. Preserving it is an explicit
// one-period tradeoff called out in DSN_27 §4.7 (freeform precise recovery is
// out of scope for R5).
const LegacyFreeformHint = "legacy_event_driven_default"

// EnsureSchedulerForRoom is the single entry point HTTP handlers must use to
// launch a scheduler for a room (DSN_27 §4.7 / R5). Both CreateRoom and
// SendMessage fallback call this instead of branching on mode/DM themselves.
//
// Decision matrix:
//
//	DM (room_type=direct)                    → AutoChat  (DM is exempt from orchestration)
//	orchestration mode (non-DM)              → OrchestrationScheduler
//	freeform (non-DM):
//	    freeformHint = "event_driven"         → EventDriven
//	    freeformHint = "auto" | ""             → AutoChat
//	    freeformHint = LegacyFreeformHint      → EventDriven (preserves SendMessage fallback)
//
// freeformHint is consulted only for freeform rooms. Callers:
//   - CreateRoom handler passes the request's SchedulerType ("auto" /
//     "event_driven"); empty defaults to AutoChat.
//   - SendMessage fallback passes LegacyFreeformHint because SchedulerType is
//     not persisted and the historical behaviour for freeform rooms was
//     EventDriven (preserved as a one-period tradeoff).
//
// The helper is idempotent: if a scheduler is already running it returns nil
// without side effect. Room-lookup failure falls back to AutoChat and returns
// the underlying error so the caller can log it.
func (e *Engine) EnsureSchedulerForRoom(ctx context.Context, roomID, freeformHint string) error {
	if e.IsSchedulerRunning(roomID) {
		return nil
	}
	// orchestration mode (non-DM) → OrchestrationScheduler; DM resolves to AutoChat
	// via resolveScheduler's DM-exempt rule.
	if e.resolveScheduler(ctx, roomID) == schedulerOrchestration {
		return e.startOrchestration(ctx, roomID)
	}
	// DM → AutoChat unconditionally.
	if e.ChatRoomManager != nil && e.ChatRoomManager.IsDirectRoom(ctx, roomID) {
		e.StartAutoConversation(ctx, roomID, e.AutoChatConfigFromSettings())
		return nil
	}
	// freeform → split by hint.
	if freeformHint == SchedulerTypeEventDriven || freeformHint == LegacyFreeformHint {
		e.StartEventDrivenConversation(ctx, roomID, e.EventDrivenConfigFromSettings())
		return nil
	}
	e.StartAutoConversation(ctx, roomID, e.AutoChatConfigFromSettings())
	return nil
}

// SchedulerKindRunning returns a short label describing which scheduler family
// is currently running for the room, or "" if none is.
//
// Possible values: "autochat", "event_driven", "orchestration", "".
// Used by tests and operational dashboards; dispatch logic must not consult it
// (use ResolveSchedulerForRoom for decisions, this method only reports state).
func (e *Engine) SchedulerKindRunning(roomID string) string {
	return e.schedReg.KindRunning(roomID)
}

// Scheduler kind labels returned by SchedulerKindRunning.
const (
	SchedKindOrchestration = "orchestration"
	SchedKindAutoChat      = "autochat"
	SchedKindEventDriven   = "event_driven"
)

// ResolveSchedulerForRoom is the exported wrapper around resolveScheduler for tests
// and handler code that only need the decision without starting anything.
func (e *Engine) ResolveSchedulerForRoom(ctx context.Context, roomID string) string {
	switch e.resolveScheduler(ctx, roomID) {
	case schedulerOrchestration:
		return "orchestration"
	default:
		return "autochat"
	}
}

// startOrchestration builds and starts an OrchestrationScheduler for the room based on
// its persisted mode + config. Returns an error if the scheduler cannot be constructed.
func (e *Engine) startOrchestration(ctx context.Context, roomID string) error {
	// Same detachment rule as StartEventDrivenConversation: the scheduler
	// outlives whichever request triggered its (re)start.
	ctx = context.WithoutCancel(ctx)
	room, err := e.ChatRoomManager.GetRoom(ctx, roomID)
	if err != nil {
		return fmt.Errorf("get room for orchestration: %w", err)
	}
	mode, err := ParseMode(room.OrchestrationMode)
	if err != nil {
		return fmt.Errorf("parse mode: %w", err)
	}
	cfg, err := UnmarshalConfig(room.OrchestrationConfig)
	if err != nil {
		return fmt.Errorf("unmarshal orchestration config: %w", err)
	}

	deps := OrchestrationSchedulerDeps{
		RoomID:       roomID,
		Mode:         mode,
		Config:       cfg,
		ChatMgr:      e.ChatRoomManager,
		Registry:     e.AgentRegistry,
		EventBus:     e.EventBus,
		DecisionRepo: e.decisionRecordRepo,
		MaxTurns:     e.maxTurnsForRoom(),
		ThinkTimeout: e.thinkTimeoutForRoom(),
		SocialGraph:  e.SocialGraph,
		TopicTracker: e.TopicTracker,
	}

	// Concurrent / groupchat modes need a SpeakingCoordinator. Concurrent uses a
	// lenient coordinator whose MaxPerTrigger = number of members so the broadcast
	// is never truncated (DSN R1). GroupChat uses the default-truncate coordinator.
	if mode == ModeConcurrent || mode == ModeGroupChat {
		members, _ := e.ChatRoomManager.ListMembers(ctx, roomID)
		capacity := len(members)
		if mode == ModeGroupChat {
			capacity = 2 // default cap; groupchat wants truncation like freeform
		}
		if capacity < 1 {
			capacity = 1
		}
		coordCfg := SpeakingCoordinatorConfig{
			BatchWindow:   300 * time.Millisecond,
			MaxPerTrigger: capacity,
			BufferSize:    10,
		}
		deps.Coordinator = NewSpeakingCoordinator(coordCfg, e.ChatRoomManager)
		deps.Coordinator.SetMemoryManager(e.MemoryManager) // task A P1 episodic hook
	}

	sched, err := NewOrchestrationScheduler(deps)
	if err != nil {
		return fmt.Errorf("build orchestration scheduler: %w", err)
	}
	// Memory hook (PROD memory roadmap task A P1).
	sched.SetMemoryManager(e.MemoryManager)
	// Room-scoped approval hook: supervised-mode approvals raised during a
	// turn carry this room's ID on the pending approval + SSE event.
	sched.SetToolApprovalManager(e.ToolApproval)
	if e.schedulerLogger != nil {
		sched.WithCorpLogger(e.schedulerLogger)
	}
	// Feature flag (DSN_36 §6.2 B3.0): wire ContextAssembler when the
	// corp's flag is ON. fetchLimit = 10 (hardcoded in legacy
	// buildCentralLoopPrompt / generateFanoutReplyWithMsgID) and the
	// base SceneSpec mirrors the legacy OrchestrationScheduler behaviour
	// so flag ON produces a byte-equal prompt. OrchestrationMode is
	// pinned to string(mode) at construction — s.mode is immutable after
	// NewOrchestrationScheduler, so no per-call override is needed for
	// this field. Flag OFF ⇒ legacy path.
	if e.Config != nil && e.Config.Features.ContextAssemblerEnabled {
		assembl := e.getOrCreateContextAssembler(10)
		sceneSpec := ctxasm.SceneSpec{
			ResolveSenderNames: false,
			IncludeTimestamp:   true,
			IncludeRoomPurpose: true,
			OrchestrationMode:  string(mode),
			// RoomType left "" — orchestration rooms are always group-type.
		}
		sched.SetContextAssembler(assembl, sceneSpec)
	}
	e.schedReg.RegisterOrchestration(roomID, sched)
	sched.Start(ctx)
	e.logger.Info("orchestration scheduler started", "room", roomID, "mode", mode)
	return nil
}

// maxTurnsForRoom returns the configured MaxTurns for schedulers (from scheduler_config).
func (e *Engine) maxTurnsForRoom() int {
	cfg := e.AutoChatConfigFromSettings()
	return cfg.MaxTurns
}

// thinkTimeoutForRoom returns the configured think timeout for schedulers.
func (e *Engine) thinkTimeoutForRoom() time.Duration {
	cfg := e.AutoChatConfigFromSettings()
	return cfg.ThinkTimeout
}

// RecordAudit writes an audit_log entry attributed to agentID/action with detailJSON.
// detailJSON should already be a JSON-encoded string.
func (e *Engine) RecordAudit(ctx context.Context, agentID, action, detailJSON string) error {
	if e.auditLogRepo == nil {
		return fmt.Errorf("audit log repo not initialized")
	}
	return e.auditLogRepo.Create(ctx, &repository.AuditLog{
		CorpID:  e.corpID,
		AgentID: agentID,
		Action:  action,
		Detail:  detailJSON,
	})
}

// IsSchedulerRunning checks whether a scheduler is active for the given room.
func (e *Engine) IsSchedulerRunning(roomID string) bool {
	return e.schedReg.IsRunning(roomID)
}

// PauseConversation pauses the RoomScheduler for a room if one is running.
func (e *Engine) PauseConversation(roomID string) {
	e.schedReg.PauseRoom(roomID)
}

// ResumeConversation resumes the RoomScheduler for a room if one is paused.
func (e *Engine) ResumeConversation(roomID string) {
	e.schedReg.ResumeRoom(roomID)
}

// ---------------------------------------------------------------------------
// AI Settings (corp-level)
// ---------------------------------------------------------------------------

// AISettings holds global AI behaviour preferences for the corp.
//
// AgentBackend / LangChainPartner are the corp-level defaults used when an
// agent boots without an explicit provider (see backend_resolve.go). Empty
// strings on input mean "keep the current value"; reads always return the
// effective value (compiled-in defaults langchain / anthropic when unset).
type AISettings struct {
	StreamOutput     bool   `json:"stream_output"`
	AgentBackend     string `json:"agent_backend"`
	LangChainPartner string `json:"langchain_partner"`
	// LegacyDefaultAgents (DSN_47 T19) counts agents whose Provider is empty
	// — members still booting on the corp-level default engine above.
	// Computed on read; never persisted.
	LegacyDefaultAgents int `json:"legacy_default_agents"`
}

// GetAISettings returns the corp-level AI settings.
func (e *Engine) GetAISettings(ctx context.Context) AISettings {
	s := AISettings{
		StreamOutput:     true,
		AgentBackend:     string(provider.BackendLangChain),
		LangChainPartner: provider.PartnerAnthropic,
	}
	// Computed before the early return so both branches carry the count; the
	// no-corp branch resolves to 0 by definition (no corp → no members).
	s.LegacyDefaultAgents = e.countLegacyDefaultAgents(ctx)
	if e.schedulerConfigRepo == nil || e.corpID == "" {
		return s
	}
	s.StreamOutput, _ = e.schedulerConfigRepo.GetStreamOutput(ctx, e.corpID)
	s.AgentBackend, s.LangChainPartner = e.schedulerConfigRepo.GetAgentDefaults(ctx, e.corpID)
	return s
}

// countLegacyDefaultAgents counts agents in the current corp whose Provider
// is empty — i.e. members that boot on the corp-level default engine instead
// of an explicitly configured provider. A listing failure degrades to 0
// rather than failing the settings read.
func (e *Engine) countLegacyDefaultAgents(ctx context.Context) int {
	if e.OrgManager == nil || e.corpID == "" {
		return 0
	}
	agents, err := e.OrgManager.ListAgents(ctx)
	if err != nil {
		return 0
	}
	n := 0
	for _, a := range agents {
		if a.Provider == "" {
			n++
		}
	}
	return n
}

// SkillScanSource returns the corp's persisted external skill scan source
// directory (DSN_47 §9.4), or "" when unset / repo not ready. Consumed by
// StartWithCorpID to re-point the scanner after a restart.
func (e *Engine) SkillScanSource(ctx context.Context) string {
	if e.schedulerConfigRepo == nil || e.corpID == "" {
		return ""
	}
	path, _ := e.schedulerConfigRepo.GetSkillScanSource(ctx, e.corpID)
	return path
}

// PersistSkillScanSource persists the external skill scan source directory
// for the CURRENT corp (DSN_47 §9.4). Called by the ScanExternalSkills
// handler after SetSource; corpID comes from the engine, never the request.
func (e *Engine) PersistSkillScanSource(ctx context.Context, path string) error {
	if e.schedulerConfigRepo == nil || e.corpID == "" {
		return fmt.Errorf("scheduler config repo not initialised")
	}
	return e.schedulerConfigRepo.UpdateSkillScanSource(ctx, e.corpID, path)
}

// UpdateAISettings persists the corp-level AI settings. Empty AgentBackend /
// LangChainPartner keep their current values (matching how partial PUT
// payloads behave for stream_output's absence semantics at the handler layer).
func (e *Engine) UpdateAISettings(ctx context.Context, s AISettings) error {
	if e.schedulerConfigRepo == nil || e.corpID == "" {
		return fmt.Errorf("scheduler config repo not initialised")
	}
	if err := e.schedulerConfigRepo.UpdateStreamOutput(ctx, e.corpID, s.StreamOutput); err != nil {
		return err
	}
	backend, partner := s.AgentBackend, s.LangChainPartner
	if backend == "" || partner == "" {
		curBackend, curPartner := e.schedulerConfigRepo.GetAgentDefaults(ctx, e.corpID)
		if backend == "" {
			backend = curBackend
		}
		if partner == "" {
			partner = curPartner
		}
	}
	return e.schedulerConfigRepo.UpdateAgentDefaults(ctx, e.corpID, backend, partner)
}
