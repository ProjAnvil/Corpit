package mcp

// Shared fixtures for the coverage-oriented (mc-prefixed) tests. Everything
// here builds on the same primitives the existing tests use: in-memory SQLite
// + engine.NewEngine + manually wired managers (mirroring
// engine.StartWithCorpID without the heavyweight boot), plus a LadyM memory
// engine pinned to an explicit temp db path so no test ever touches the real
// ~/.corpit tree.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// mcTestEnv bundles a fully-wired engine-backed Server fixture: corp, two
// departments, agents at every org level, ChatRoomManager, TaskManager,
// PermissionManager, AuditLogger and a LadyM-backed MemoryManager.
type mcTestEnv struct {
	server *Server
	eng    *engine.Engine
	db     *storage.DB
	corp   *repository.Corp
	depts  map[string]*repository.Department
	agents map[string]*repository.Agent
}

// mcNewEnv builds the full fixture. CORPIT_HOME is redirected to a temp dir
// so any path-derived side effect (corp log dirs, workspaces) stays local.
func mcNewEnv(t *testing.T) *mcTestEnv {
	t.Helper()
	t.Setenv("CORPIT_HOME", t.TempDir())
	ctx := context.Background()

	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { _ = db.Close() })

	cfg := &config.Config{Storage: config.StorageConfig{DBPath: ":memory:"}}
	eng := engine.NewEngine(cfg, db.DB, db.DB)

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "McTestCorp", Mission: "coverage fixture", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	deptRepo := repository.NewDeptRepo(db.DB)
	depts := map[string]*repository.Department{
		"eng":   {CorpID: corp.ID, Name: "Engineering"},
		"sales": {CorpID: corp.ID, Name: "Sales"},
	}
	for _, d := range depts {
		require.NoError(t, deptRepo.Create(ctx, d))
	}

	agentRepo := repository.NewAgentRepo(db.DB)
	env := &mcTestEnv{
		eng:    eng,
		db:     db,
		corp:   corp,
		depts:  depts,
		agents: map[string]*repository.Agent{},
	}
	for _, spec := range []struct {
		key, name, role, level, dept string
	}{
		{"CEO", "Alice", "CEO", "CEO", "eng"},
		{"VP", "Pete", "VP Eng", "VP", "eng"},
		{"Manager", "Mallory", "Manager", "Manager", "eng"},
		{"IC1", "Bob", "SWE", "IC", "eng"},
		{"IC2", "Carol", "AE", "IC", "sales"},
	} {
		env.agents[spec.key] = mcPersistAgent(t, env, agentRepo, spec.key, spec.name, spec.role, spec.level, spec.dept)
	}

	// Wire managers, mirroring engine.StartWithCorpID.
	eng.ChatRoomManager = engine.NewChatRoomManager(
		repository.NewRoomRepo(db.DB), repository.NewMessageRepo(db.DB),
		agentRepo, eng.EventBus, corp.ID)
	eng.OrgManager.SetCorpID(corp.ID)
	eng.PermissionManager = engine.NewPermissionManager(
		repository.NewPermissionPolicyRepo(db.DB), agentRepo, eng.EventBus)
	eng.TaskManager = engine.NewTaskManager(
		repository.NewTaskRepo(db.DB), repository.NewArtifactRepo(db.DB),
		eng.ChatRoomManager, eng.EventBus, corp.ID)
	eng.TaskManager.SetAgentRepo(agentRepo)
	eng.AuditLogger = engine.NewAuditLogger(
		repository.NewAuditLogRepo(db.DB), corp.ID, eng.EventBus)

	// LadyM memory engine on an explicit temp db path (never the real
	// ~/.corpit/corps/.../ladym.db).
	ladym, err := memory.NewLadyMEngine(db.DB, corp.ID, "",
		memory.LadyMOptions{DBPath: filepath.Join(t.TempDir(), "ladym.db")}, nil, nil)
	require.NoError(t, err)
	eng.MemoryManager = memory.NewManagerWithEngine(ladym, db.DB)
	t.Cleanup(func() { _ = eng.MemoryManager.Close() })

	env.server = NewServer(eng)
	return env
}

// mcPersistAgent inserts an agent row and records it in the env.
func mcPersistAgent(t *testing.T, env *mcTestEnv, agentRepo *repository.AgentRepo,
	key, name, role, level, deptKey string) *repository.Agent {
	t.Helper()
	ag := &repository.Agent{
		CorpID:   env.corp.ID,
		DeptID:   env.depts[deptKey].ID,
		Name:     name,
		Role:     role,
		Level:    level,
		Provider: "langchain",
		Model:    "sonnet",
		Config:   "{}",
	}
	require.NoError(t, agentRepo.Create(context.Background(), ag))
	return ag
}

// mcAddAgent registers one more agent under a fresh key, so per-case state
// (lastCreatedRoom, sessions, rate-limit rings) never bleeds between cases.
func mcAddAgent(t *testing.T, env *mcTestEnv, key, name, role, level, deptKey string) *repository.Agent {
	t.Helper()
	return mcPersistAgent(t, env, repository.NewAgentRepo(env.db.DB), key, name, role, level, deptKey)
}

// mcSession creates an internal MCP session for the named agent.
func (env *mcTestEnv) mcSession(key string) *Session {
	ag := env.agents[key]
	return env.server.CreateInternalSession(ag.ID, ag.Name, env.corp.ID)
}

// mcBareServer returns a Server backed by an engine with no managers wired.
// Tools whose handlers guard on `manager == nil` return their
// "not available" error without panicking.
func mcBareServer() *Server {
	return NewServer(&engine.Engine{})
}

// mcClosedDBServer returns a Server whose ChatRoomManager and OrgManager sit
// on an already-closed SQLite handle, so every repo call fails — used to
// exercise the error branches of the chat tool handlers.
func mcClosedDBServer(t *testing.T) *Server {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	require.NoError(t, db.Close())

	agentRepo := repository.NewAgentRepo(db.DB)
	eng := &engine.Engine{
		ChatRoomManager: engine.NewChatRoomManager(
			repository.NewRoomRepo(db.DB), repository.NewMessageRepo(db.DB),
			agentRepo, engine.NewEventBus(), "corp-closed"),
		OrgManager: engine.NewOrgManager(agentRepo,
			repository.NewDeptRepo(db.DB), "corp-closed", engine.NewEventBus()),
	}
	return NewServer(eng)
}

// mcAllToolNames is the full set of tools registered by registerAllTools.
var mcAllToolNames = []string{
	// chat
	"corpit_create_room", "corpit_list_rooms", "corpit_send_message",
	"corpit_get_messages", "corpit_invite_agent", "corpit_leave_room",
	"corpit_remove_member", "corpit_list_members", "corpit_direct_message",
	// agent
	"corpit_whoami", "corpit_list_departments", "corpit_list_colleagues", "corpit_get_agent_status",
	// task
	"corpit_create_task", "corpit_create_subtask", "corpit_update_task_status",
	"corpit_assign_task", "corpit_list_my_tasks", "corpit_get_task_result",
	"corpit_update_plan", "corpit_review_task",
	"corpit_list_open_tasks", "corpit_claim_task",
	// memory
	"corpit_store_memory", "corpit_search_memory", "corpit_recall_memory",
	// python
	"corpit_run_python_script",
	// skill
	"corpit_skills_list", "corpit_skill_view", "corpit_grant_skill",
	"corpit_promote_skill",
	// web (DSN_42 W3)
	"corpit_read_url",
	// social graph queries (DSN_43) + agent search (DSN_49 C1/C2)
	"corpit_social_query", "corpit_social_connections", "corpit_social_search",
	"corpit_social_similar",
	// file surface (scoped write/read — the Write-tool gap DSN_45 left)
	"corpit_write_file", "corpit_read_file",
	// native shell surface (bash in the working scope)
	"corpit_run_shell",
	// org structure (read-only tree + own position)
	"corpit_org_tree",
}

// mcAutoApproveInvites resolves every human invite approval with allow.
// ToolApprovalManager.RequestApprovalBoundary blocks until Resolve, so tests
// that exercise a successful invite must drive the human side of the ask card.
func mcAutoApproveInvites(t *testing.T, env *mcTestEnv) {
	t.Helper()
	env.eng.EventBus.Subscribe(engine.EventToolApprovalNeeded, func(evt engine.Event) {
		data, ok := evt.Data.(map[string]any)
		if !ok {
			return
		}
		id, _ := data["approval_id"].(string)
		if id == "" {
			return
		}
		_ = env.eng.ToolApproval.Resolve(id, engine.ApprovalResponse{Decision: engine.DecisionAllow})
	})
}
