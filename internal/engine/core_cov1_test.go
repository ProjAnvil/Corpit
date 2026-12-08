package engine

// Core-coverage tests (batch 1): tools.go, task_tools.go,
// repository_accessors.go, personality_integration.go, message_types.go,
// memory_hook.go. New identifiers carry the "cc" prefix to avoid clashing
// with the scheduler-agent's parallel test files.

import (
	"context"
	"database/sql"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ccMockProvider is a lightweight controllable AIProvider.
type ccMockProvider struct {
	resp string
	err  error
}

func (m *ccMockProvider) Name() string               { return "ccmock" }
func (m *ccMockProvider) Ping(context.Context) error { return nil }
func (m *ccMockProvider) SupportsTools() bool        { return false }
func (m *ccMockProvider) Close() error               { return nil }
func (m *ccMockProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	if m.err != nil {
		return nil, m.err
	}
	return []provider.ProviderMessage{{
		Role:    provider.RoleAssistant,
		Content: []provider.ContentBlock{{Type: provider.ContentText, Text: m.resp}},
	}}, nil
}

// ccReadyEngine builds an Engine on a temp CORPIT_HOME + in-memory DB, with a
// corp record and all managers wired the way StartWithCorpID would (minus
// agent booting). Internal so tests can reach private repos.
func ccReadyEngine(t *testing.T) (*Engine, *repository.Corp, *storage.DB) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	corp := &repository.Corp{Name: "CcCorp", Mission: "core coverage", Config: "{}"}
	require.NoError(t, eng.CorpManager.CreateCorpRecord(context.Background(), corp))
	eng.SetCorpInfo(corp.Name, corp.Mission)
	eng.SetCorpID(corp.ID)
	eng.InitManagers()
	eng.PermissionManager = NewPermissionManager(eng.permPolicyRepo, eng.agentRepo, eng.EventBus)
	eng.SandboxManager = NewSandboxManager(eng.sandboxRepo, eng.EventBus)
	eng.AuditLogger = NewAuditLogger(eng.auditLogRepo, corp.ID, eng.EventBus)
	eng.ArtifactManager = NewArtifactManager(eng.DB, eng.TaskManager, eng.EventBus)
	eng.TopicTracker = NewTopicTracker(5, nil, eng.topicSnapshotRepo, eng.EventBus)
	eng.SocialGraph = NewSocialGraph(SocialGraphDeps{LegacyRepo: eng.socialEdgeRepo})
	eng.Onboarder = NewAgentOnboarder(
		eng.ChatRoomManager, eng.SocialGraph, eng.TopicTracker,
		eng.AgentRegistry, eng.MemoryManager, eng.EventBus,
	)
	// Attach the LadyM memory engine (normally done by StartWithCorpID).
	require.NoError(t, eng.ReloadMemoryEngine(context.Background(), corp.ID))
	return eng, corp, db
}

// ccCreateAgent inserts an agent row and returns it.
func ccCreateAgent(t *testing.T, db *sql.DB, corpID, name, role, level string) *repository.Agent {
	t.Helper()
	ag := &repository.Agent{
		CorpID: corpID, Name: name, Role: role, Level: level,
		Provider: "ccmock", Model: "cc", Config: "{}", Status: "idle",
	}
	require.NoError(t, repository.NewAgentRepo(db).Create(context.Background(), ag))
	return ag
}

// ccRegisterRuntime registers an in-memory runtime (with mock provider) for ag.
func ccRegisterRuntime(t *testing.T, eng *Engine, ag *repository.Agent, prov provider.AIProvider) *agent.Runtime {
	t.Helper()
	rt := agent.NewRuntime(agent.Profile{
		ID: ag.ID, Name: ag.Name, Role: ag.Role, Level: agent.OrgLevel(ag.Level),
	}, prov, eng.MemoryManager)
	require.NoError(t, eng.AgentRegistry.Register(rt))
	return rt
}

// ccFindTool returns the tool with the given name from defs.
func ccFindTool(t *testing.T, defs []provider.ToolDefinition, name string) provider.ToolDefinition {
	t.Helper()
	for _, d := range defs {
		if d.Name == name {
			return d
		}
	}
	t.Fatalf("tool %q not found", name)
	return provider.ToolDefinition{}
}

// ccToolText extracts the concatenated text blocks from a tool result map.
func ccToolText(t *testing.T, res map[string]any) string {
	t.Helper()
	blocks, ok := res["content"].([]map[string]any)
	if !ok {
		t.Fatalf("unexpected tool result shape: %#v", res)
	}
	out := ""
	for _, b := range blocks {
		if s, ok := b["text"].(string); ok {
			out += s
		}
	}
	return out
}

// --- tools.go (chat room tools) ---------------------------------------------

func TestCcChatRoomTools_CreateRoomJoinsCreator(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ag := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	tools := CreateChatRoomTools(ag.ID, eng.ChatRoomManager, eng.AgentRegistry)

	_, err := ccFindTool(t, tools, "create_room").Handler(ctx, map[string]any{"name": "cc-join"})
	require.NoError(t, err)

	rooms, err := eng.ChatRoomManager.ListActiveRooms(ctx)
	require.NoError(t, err)
	require.Len(t, rooms, 1)
	members, err := eng.ChatRoomManager.ListMembers(ctx, rooms[0].ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)
	assert.Equal(t, ag.ID, members[0].AgentID)
}

func TestCcChatRoomTools_JoinRoom(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ag := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	tools := CreateChatRoomTools(ag.ID, eng.ChatRoomManager, eng.AgentRegistry)
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "r", "p", "human")
	require.NoError(t, err)

	res, err := ccFindTool(t, tools, "join_room").Handler(ctx, map[string]any{"room_id": room.ID})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "joined")

	// Joining a nonexistent room must fail (FK on room_members).
	_, err = ccFindTool(t, tools, "join_room").Handler(ctx, map[string]any{"room_id": "no-such-room"})
	assert.Error(t, err)
}

func TestCcChatRoomTools_InviteToRoom(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ag := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "hi"})
	target := ccCreateAgent(t, eng.DB, corp.ID, "Bob", "Engineer", "IC")
	tools := CreateChatRoomTools(ag.ID, eng.ChatRoomManager, eng.AgentRegistry)
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "r", "p", "human")
	require.NoError(t, err)

	res, err := ccFindTool(t, tools, "invite_to_room").Handler(ctx, map[string]any{
		"room_id": room.ID, "agent_id": target.ID,
	})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "invited")

	// Inviting a nonexistent agent surfaces a clear error.
	_, err = ccFindTool(t, tools, "invite_to_room").Handler(ctx, map[string]any{
		"room_id": room.ID, "agent_id": "ghost",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

func TestCcChatRoomTools_SendMessage(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ag := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	tools := CreateChatRoomTools(ag.ID, eng.ChatRoomManager, eng.AgentRegistry)
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "r", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))

	res, err := ccFindTool(t, tools, "send_message").Handler(ctx, map[string]any{
		"room_id": room.ID, "content": "hello", "type": "text",
	})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "Message sent")

	msgs, err := eng.ChatRoomManager.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	// JoinRoom posts a system message, so the text reply is the second row.
	require.Len(t, msgs, 2)
	assert.Equal(t, repository.MessageTypeText, msgs[1].Type)
	assert.Equal(t, "hello", msgs[1].Content)

	// Default type when "type" is absent.
	_, err = ccFindTool(t, tools, "send_message").Handler(ctx, map[string]any{
		"room_id": room.ID, "content": "again",
	})
	require.NoError(t, err)

	// Sending to a nonexistent room errors at the repo layer.
	_, err = ccFindTool(t, tools, "send_message").Handler(ctx, map[string]any{
		"room_id": "ghost-room", "content": "x",
	})
	assert.Error(t, err)
}

func TestCcChatRoomTools_ListRooms(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()
	tools := CreateChatRoomTools("someone", eng.ChatRoomManager, eng.AgentRegistry)
	_, err := eng.ChatRoomManager.CreateRoom(ctx, "room-a", "pa", "human")
	require.NoError(t, err)

	res, err := ccFindTool(t, tools, "list_rooms").Handler(ctx, map[string]any{})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "room-a")
}

func TestCcChatRoomTools_TransitionPhase(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()
	tools := CreateChatRoomTools("someone", eng.ChatRoomManager, eng.AgentRegistry)
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "r", "p", "human")
	require.NoError(t, err)

	res, err := ccFindTool(t, tools, "transition_phase").Handler(ctx, map[string]any{
		"room_id": room.ID, "phase": "execution",
	})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "execution")

	// planning -> review is invalid.
	room2, err := eng.ChatRoomManager.CreateRoom(ctx, "r2", "p", "human")
	require.NoError(t, err)
	_, err = ccFindTool(t, tools, "transition_phase").Handler(ctx, map[string]any{
		"room_id": room2.ID, "phase": "review",
	})
	require.Error(t, err)
}

// --- task_tools.go -----------------------------------------------------------

func TestCcTaskTools_CreateSubtask(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ceo := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	parent, err := eng.TaskManager.CreateTask(ctx, "parent", "d", ceo.ID, 2, "")
	require.NoError(t, err)

	tools := CreateTaskTools(ceo.ID, eng.TaskManager, eng.PermissionManager)
	res, err := ccFindTool(t, tools, "create_subtask").Handler(ctx, map[string]any{
		"parent_task_id": parent.ID, "title": "sub", "description": "sd",
		"priority": float64(1),
	})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "Subtask created")

	// Nonexistent parent -> error propagates.
	_, err = ccFindTool(t, tools, "create_subtask").Handler(ctx, map[string]any{
		"parent_task_id": "ghost", "title": "sub",
	})
	require.Error(t, err)
}

func TestCcTaskTools_AssignDeniedForIC(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ic := ccCreateAgent(t, eng.DB, corp.ID, "Charlie", "Dev", "IC")
	task, err := eng.TaskManager.CreateTask(ctx, "t", "d", ic.ID, 0, "")
	require.NoError(t, err)

	tools := CreateTaskTools(ic.ID, eng.TaskManager, eng.PermissionManager)
	_, err = ccFindTool(t, tools, "assign_task").Handler(ctx, map[string]any{
		"task_id": task.ID, "agent_id": ic.ID,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "permission denied")
}

func TestCcTaskTools_AssignTask(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ceo := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	ic := ccCreateAgent(t, eng.DB, corp.ID, "Charlie", "Dev", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "taskroom", "p", "human")
	require.NoError(t, err)
	task, err := eng.TaskManager.CreateTask(ctx, "t", "d", ceo.ID, 0, room.ID)
	require.NoError(t, err)

	tools := CreateTaskTools(ceo.ID, eng.TaskManager, eng.PermissionManager)
	res, err := ccFindTool(t, tools, "assign_task").Handler(ctx, map[string]any{
		"task_id": task.ID, "agent_id": ic.ID,
	})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "assigned")

	// Assignee joined the task room.
	members, err := eng.ChatRoomManager.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)

	// Double-assign: created -> assigned is not a valid transition.
	_, err = ccFindTool(t, tools, "assign_task").Handler(ctx, map[string]any{
		"task_id": task.ID, "agent_id": ic.ID,
	})
	require.Error(t, err)
}

func TestCcTaskTools_UpdateTaskStatus(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ceo := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	task, err := eng.TaskManager.CreateTask(ctx, "t", "d", ceo.ID, 0, "")
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, ceo.ID))

	tools := CreateTaskTools(ceo.ID, eng.TaskManager, eng.PermissionManager)
	res, err := ccFindTool(t, tools, "update_task_status").Handler(ctx, map[string]any{
		"task_id": task.ID, "status": "in_progress",
	})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "in_progress")

	// Invalid transition (in_progress -> assigned).
	_, err = ccFindTool(t, tools, "update_task_status").Handler(ctx, map[string]any{
		"task_id": task.ID, "status": "assigned",
	})
	require.Error(t, err)

	// Unknown task.
	_, err = ccFindTool(t, tools, "update_task_status").Handler(ctx, map[string]any{
		"task_id": "ghost", "status": "in_progress",
	})
	require.Error(t, err)
}

func TestCcTaskTools_ReportProgress(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ceo := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "pr", "p", "human")
	require.NoError(t, err)
	task, err := eng.TaskManager.CreateTask(ctx, "t", "d", ceo.ID, 0, room.ID)
	require.NoError(t, err)

	tools := CreateTaskTools(ceo.ID, eng.TaskManager, eng.PermissionManager)
	res, err := ccFindTool(t, tools, "report_progress").Handler(ctx, map[string]any{
		"task_id": task.ID, "report": "half done",
	})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "Progress report sent")

	// Without a room the report is only logged.
	task2, err := eng.TaskManager.CreateTask(ctx, "t2", "d", ceo.ID, 0, "")
	require.NoError(t, err)
	res, err = ccFindTool(t, tools, "report_progress").Handler(ctx, map[string]any{
		"task_id": task2.ID, "report": "no room",
	})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "no room associated")

	// Unknown task -> wrapped error.
	_, err = ccFindTool(t, tools, "report_progress").Handler(ctx, map[string]any{
		"task_id": "ghost", "report": "x",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get task")
}

func TestCcTaskTools_ListMyTasks(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ic := ccCreateAgent(t, eng.DB, corp.ID, "Charlie", "Dev", "IC")
	task, err := eng.TaskManager.CreateTask(ctx, "mine", "d", ic.ID, 0, "")
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, ic.ID))

	tools := CreateTaskTools(ic.ID, eng.TaskManager, eng.PermissionManager)
	res, err := ccFindTool(t, tools, "list_my_tasks").Handler(ctx, map[string]any{})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "mine")
}

func TestCcTaskTools_CreateArtifact(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ceo := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "ar", "p", "human")
	require.NoError(t, err)
	task, err := eng.TaskManager.CreateTask(ctx, "t", "d", ceo.ID, 0, room.ID)
	require.NoError(t, err)

	tools := CreateTaskTools(ceo.ID, eng.TaskManager, eng.PermissionManager)
	res, err := ccFindTool(t, tools, "create_artifact").Handler(ctx, map[string]any{
		"task_id": task.ID, "type": "code", "name": "main.go", "content": "package main",
	})
	require.NoError(t, err)
	assert.Contains(t, ccToolText(t, res), "main.go")
}

// --- repository_accessors.go ---------------------------------------------------

func TestCcRepositoryAccessors(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	// DSN_41: the SocialEdgeRepo accessor is gone (frozen table is
	// migration-only); the social graph itself is the live engine.
	assert.NotNil(t, eng.SocialGraph)
	assert.NotNil(t, eng.DecisionRecordRepo())
	assert.NotNil(t, eng.MessageRepo())
}

// --- personality_integration.go -------------------------------------------------

func TestCcComputeDynamicPersonality_NilGraph(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	eng.SocialGraph = nil
	assert.Nil(t, eng.ComputeDynamicPersonality(context.Background(), "a1"))
}

func TestCcComputeDynamicPersonality_WithRooms(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ag := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	other := ccCreateAgent(t, eng.DB, corp.ID, "Bob", "Dev", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "hi"})
	ccRegisterRuntime(t, eng, other, &ccMockProvider{resp: "hi"})

	room, err := eng.ChatRoomManager.CreateRoom(ctx, "dp", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, other.ID))

	// Exercise the member-collection path. Offsets may be nil (no history),
	// the goal is to cover the traversal without panic.
	off := eng.ComputeDynamicPersonality(ctx, ag.ID)
	_ = off
}

func TestCcMemorySearcherAdapter(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()
	_, err := eng.MemoryManager.Store(ctx, "cc-a1", memory.ScopeAgent, "fact", "adapter fact", 0.7, nil)
	require.NoError(t, err)

	a := &memorySearcherAdapter{mgr: eng.MemoryManager}
	snips, err := a.SearchMemories(ctx, "agent", "cc-a1", "adapter", 5)
	require.NoError(t, err)
	assert.NotEmpty(t, snips)
	assert.Equal(t, "adapter fact", snips[0].Content)

	// Error path: broken manager (closed DB).
	db2, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db2.DB))
	mgr := memory.NewManager(db2.DB)
	require.NoError(t, db2.Close())
	_, err = (&memorySearcherAdapter{mgr: mgr}).SearchMemories(ctx, "agent", "x", "q", 5)
	assert.Error(t, err)
}

// --- message_types.go -------------------------------------------------------------

func TestCcMarshalMeta_UnmarshalableFallsBackToEmptyObject(t *testing.T) {
	assert.Equal(t, "{}", MarshalMeta(make(chan int)))
}

// --- memory_hook.go ---------------------------------------------------------------

func TestCcRecordEpisodicReply(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ag := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	human := "human-user"
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "ep", "p", "human")
	require.NoError(t, err)

	// Nil deps: no-op, no panic.
	recordEpisodicReply(ctx, nil, nil, nil, room.ID, ag.ID, "reply")

	// Empty room: no trigger, no store.
	recordEpisodicReply(ctx, eng.MemoryManager, eng.ChatRoomManager, nil, room.ID, ag.ID, "reply")

	_, err = eng.ChatRoomManager.SendMessage(ctx, room.ID, human, "question", repository.MessageTypeText)
	require.NoError(t, err)
	recordEpisodicReply(ctx, eng.MemoryManager, eng.ChatRoomManager, nil, room.ID, ag.ID, "my reply")

	res, err := eng.MemoryManager.Search(ctx, ag.ID, memory.ScopeAgent, "", 10)
	require.NoError(t, err)
	assert.NotEmpty(t, res, "episodic memory should be stored for non-self trigger")

	// Self-triggered turn records nothing further.
	n := len(res)
	_, err = eng.ChatRoomManager.SendMessage(ctx, room.ID, ag.ID, "self", repository.MessageTypeText)
	require.NoError(t, err)
	recordEpisodicReply(ctx, eng.MemoryManager, eng.ChatRoomManager, nil, room.ID, ag.ID, "self reply")
	res2, _ := eng.MemoryManager.Search(ctx, ag.ID, memory.ScopeAgent, "", 10)
	assert.Len(t, res2, n)
}
