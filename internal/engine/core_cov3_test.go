package engine

// Core-coverage tests (batch 3): engine.go room/scheduler routing endpoints
// (CancelRoom, StartGroupChat, StartAutoGroupChat, StartAutoConversation,
// PersistRoomOrchestration, resolveScheduler/startSchedulerForRoom/
// EnsureSchedulerForRoom, startOrchestration) plus task_orchestrator.go and
// phase_evaluator.go flows.

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- CancelRoom ---------------------------------------------------------------

func TestCcCancelRoom(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	ag := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "CEO", "CEO")
	rt := ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "ok"})
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "cancel-me", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))

	// Agent busy → CancelRoom resets it to idle and restarts the scheduler.
	rt.SetStatus(agent.StatusThinking)
	got := ccSubscribeOnce(eng, EventAgentStatusChange)
	roomEvt := ccSubscribeOnce(eng, EventRoomCancelled)

	eng.StartAutoConversation(ctx, room.ID, eng.AutoChatConfigFromSettings())
	assert.True(t, eng.IsSchedulerRunning(room.ID))

	eng.CancelRoom(ctx, room.ID)
	assert.Equal(t, "idle", string(rt.GetStatus()))
	statusEvt := <-got
	assert.Equal(t, room.ID, statusEvt.RoomID)
	assert.Equal(t, ag.ID, statusEvt.AgentID)
	evt := <-roomEvt
	assert.Equal(t, room.ID, evt.RoomID)
	assert.True(t, eng.IsSchedulerRunning(room.ID), "scheduler should be restarted")
}

// ccSubscribeOnce subscribes and returns a channel delivering matching events.
func ccSubscribeOnce(eng *Engine, typ EventType) <-chan Event {
	ch := make(chan Event, 4)
	eng.EventBus.Subscribe(typ, func(e Event) { ch <- e })
	return ch
}

// --- StartGroupChat branches ----------------------------------------------------

func TestCcStartGroupChat_NilManager(t *testing.T) {
	e := &Engine{}
	_, err := e.StartGroupChat(context.Background(), "n", "p", []string{"a"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "chat room manager not initialized")
}

func TestCcStartGroupChat_NoAgents(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	_, err := eng.StartGroupChat(context.Background(), "n", "p", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at least one agent")

	_, err = eng.StartGroupChat(context.Background(), "n", "p", []string{})
	require.Error(t, err)
}

func TestCcStartGroupChat_CreateRoomFailure(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	eng.ChatRoomManager = NewChatRoomManager(
		repository.NewRoomRepo(eng.DB), repository.NewMessageRepo(eng.DB),
		repository.NewAgentRepo(eng.DB), eng.EventBus, "cc-corp",
	)
	// roomRepo works; break the manager by closing its backing DB clone is
	// not possible — use a canceled context instead to force CreateRoom error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := eng.StartGroupChat(ctx, "n", "p", []string{"a"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create group chat room")
}

func TestCcStartGroupChat_JoinFailureAndOnboarder(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	ag := ccCreateAgent(t, eng.DB, corp.ID, "Real", "R", "IC")
	// One real agent plus one ghost ID: JoinRoom fails for the ghost but the
	// flow continues (onboarder runs for the real member).
	room, err := eng.StartGroupChat(ctx, "mixed", "p", []string{ag.ID, "ghost-agent"})
	require.NoError(t, err)
	assert.True(t, eng.IsSchedulerRunning(room.ID))

	members, err := eng.ChatRoomManager.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)
}

// --- StartAutoGroupChat branches --------------------------------------------------

func TestCcStartAutoGroupChat_Branches(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()

	_, err := eng.StartAutoGroupChat(ctx, "n", "p", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at least one agent")

	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = eng.StartAutoGroupChat(ctxCancel, "n", "p", []string{"a"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create auto group chat room")
}

func TestCcStartAutoGroupChat_Success(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	ag := ccCreateAgent(t, eng.DB, corp.ID, "Auto", "R", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "hi"})
	room, err := eng.StartAutoGroupChat(ctx, "auto-room", "p", []string{ag.ID, "ghost-agent"})
	require.NoError(t, err)
	assert.True(t, eng.IsSchedulerRunning(room.ID))
	assert.Equal(t, SchedKindAutoChat, eng.SchedulerKindRunning(room.ID))

	msgs, err := eng.ChatRoomManager.GetMessages(ctx, room.ID, 20)
	require.NoError(t, err)
	assert.NotEmpty(t, msgs)
}

// --- StartAutoConversation distiller + scheduler logger ---------------------------

func TestCcStartAutoConversation_WithDistiller(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	ag := ccCreateAgent(t, eng.DB, corp.ID, "D", "R", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "hello"})
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "distill", "p", "human")
	require.NoError(t, err)

	sched := eng.StartAutoConversation(ctx, room.ID, eng.AutoChatConfigFromSettings())
	assert.NotNil(t, sched)
	assert.True(t, eng.IsSchedulerRunning(room.ID))
	assert.Equal(t, SchedKindAutoChat, eng.SchedulerKindRunning(room.ID))
}

func TestCcSchedulerKindRunning_Labels(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	ag := ccCreateAgent(t, eng.DB, corp.ID, "K", "R", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "x"})
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "kinds", "p", "human")
	require.NoError(t, err)

	assert.Equal(t, "", eng.SchedulerKindRunning(room.ID))
	eng.StartEventDrivenConversation(ctx, room.ID, eng.EventDrivenConfigFromSettings())
	assert.Equal(t, SchedKindEventDriven, eng.SchedulerKindRunning(room.ID))
	eng.StopConversation(room.ID)

	eng.StartConversation(ctx, room.ID, eng.ConversationConfigFromSettings())
	assert.Equal(t, SchedKindAutoChat, eng.SchedulerKindRunning(room.ID), "legacy room scheduler behaves like autochat")
	eng.StopConversation(room.ID)
}

// --- PersistRoomOrchestration ------------------------------------------------------

func TestCcPersistRoomOrchestration(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "orch", "p", "human")
	require.NoError(t, err)

	// Empty mode defaults to freeform.
	room.OrchestrationMode = ""
	room.OrchestrationConfig = `{"rounds":3}`
	require.NoError(t, eng.PersistRoomOrchestration(ctx, room))

	got, err := eng.ChatRoomManager.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, string(ModeFreeform), got.OrchestrationMode)
	assert.Equal(t, `{"rounds":3}`, got.OrchestrationConfig)

	bare := &Engine{}
	err = bare.PersistRoomOrchestration(ctx, room)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "room repo not initialized")
}

// --- resolveScheduler / startSchedulerForRoom / EnsureSchedulerForRoom --------------

func TestCcResolveScheduler_Branches(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	// Nil manager → autochat.
	nilMgr := &Engine{}
	assert.Equal(t, "autochat", nilMgr.ResolveSchedulerForRoom(ctx, "r"))

	// Unknown room → autochat fallback.
	assert.Equal(t, "autochat", eng.ResolveSchedulerForRoom(ctx, "ghost-room"))

	// Direct room → autochat.
	dmAgt := ccCreateAgent(t, eng.DB, corp.ID, "DM Agent", "R", "IC")
	dm, err := eng.ChatRoomManager.FindOrCreateDM(ctx, dmAgt.ID, "DM Agent")
	require.NoError(t, err)
	assert.Equal(t, "autochat", eng.ResolveSchedulerForRoom(ctx, dm.ID))

	// Freeform room → autochat.
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "free", "p", "human")
	require.NoError(t, err)
	assert.Equal(t, "autochat", eng.ResolveSchedulerForRoom(ctx, room.ID))

	// Invalid persisted mode → autochat.
	require.NoError(t, eng.roomRepo.UpdateOrchestration(ctx, room.ID, "bogus-mode", ""))
	assert.Equal(t, "autochat", eng.ResolveSchedulerForRoom(ctx, room.ID))

	// Sequential mode → orchestration.
	require.NoError(t, eng.roomRepo.UpdateOrchestration(ctx, room.ID, string(ModeSequential), "{}"))
	assert.Equal(t, "orchestration", eng.ResolveSchedulerForRoom(ctx, room.ID))
}

func TestCcStartSchedulerForRoom_Idempotent(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	ag := ccCreateAgent(t, eng.DB, corp.ID, "S", "R", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "x"})
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "idem", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))

	require.NoError(t, eng.StartSchedulerForRoom(ctx, room.ID))
	assert.True(t, eng.IsSchedulerRunning(room.ID))
	// Second call is a no-op.
	require.NoError(t, eng.StartSchedulerForRoom(ctx, room.ID))
	assert.True(t, eng.IsSchedulerRunning(room.ID))
	eng.StopConversation(room.ID)
	assert.False(t, eng.IsSchedulerRunning(room.ID))
}

func TestCcStartOrchestration_Modes(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	ag := ccCreateAgent(t, eng.DB, corp.ID, "O", "R", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "x"})

	mkRoom := func(name, mode, cfgJSON string) *repository.ChatRoom {
		r, err := eng.ChatRoomManager.CreateRoom(ctx, name, "p", "human")
		require.NoError(t, err)
		require.NoError(t, eng.roomRepo.UpdateOrchestration(ctx, r.ID, mode, cfgJSON))
		require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, r.ID, ag.ID))
		return r
	}

	seq := mkRoom("seq", string(ModeSequential), `{"rounds":2}`)
	require.NoError(t, eng.StartSchedulerForRoom(ctx, seq.ID))
	assert.Equal(t, SchedKindOrchestration, eng.SchedulerKindRunning(seq.ID))

	conc := mkRoom("conc", string(ModeConcurrent), `{}`)
	require.NoError(t, eng.StartSchedulerForRoom(ctx, conc.ID))
	assert.Equal(t, SchedKindOrchestration, eng.SchedulerKindRunning(conc.ID))

	gc := mkRoom("gc", string(ModeGroupChat), `{"selection_func":"round_robin"}`)
	require.NoError(t, eng.StartSchedulerForRoom(ctx, gc.ID))
	assert.Equal(t, SchedKindOrchestration, eng.SchedulerKindRunning(gc.ID))

	hand := mkRoom("hand", string(ModeHandoff), `{"handoff_idle_limit":3}`)
	require.NoError(t, eng.startOrchestration(ctx, hand.ID))
	assert.True(t, eng.IsSchedulerRunning(hand.ID))

	// Bad orchestration_config JSON → construction error surfaces.
	bad := mkRoom("bad", string(ModeSequential), "not-json")
	err := eng.startOrchestration(ctx, bad.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unmarshal orchestration config")

	// Unknown room → get room error.
	err = eng.startOrchestration(ctx, "ghost-room")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get room for orchestration")
}

func TestCcStartOrchestration_WithContextAssembler(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	eng.Config.Features.ContextAssemblerEnabled = true
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	ag := ccCreateAgent(t, eng.DB, corp.ID, "CA", "R", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "x"})
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "ca-orch", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.roomRepo.UpdateOrchestration(ctx, room.ID, string(ModeConcurrent), "{}"))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))

	require.NoError(t, eng.startOrchestration(ctx, room.ID))
	assert.Equal(t, SchedKindOrchestration, eng.SchedulerKindRunning(room.ID))
}

func TestCcEnsureSchedulerForRoom_Matrix(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	ag := ccCreateAgent(t, eng.DB, corp.ID, "E", "R", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "x"})

	mkRoom := func(name string) *repository.ChatRoom {
		r, err := eng.ChatRoomManager.CreateRoom(ctx, name, "p", "human")
		require.NoError(t, err)
		return r
	}

	// freeform + event_driven hint.
	r1 := mkRoom("hint-ed")
	require.NoError(t, eng.EnsureSchedulerForRoom(ctx, r1.ID, SchedulerTypeEventDriven))
	assert.Equal(t, SchedKindEventDriven, eng.SchedulerKindRunning(r1.ID))
	// Already running → nil, unchanged.
	require.NoError(t, eng.EnsureSchedulerForRoom(ctx, r1.ID, SchedulerTypeAuto))
	assert.Equal(t, SchedKindEventDriven, eng.SchedulerKindRunning(r1.ID))
	eng.StopConversation(r1.ID)

	// freeform + legacy hint → event driven.
	r2 := mkRoom("hint-legacy")
	require.NoError(t, eng.EnsureSchedulerForRoom(ctx, r2.ID, LegacyFreeformHint))
	assert.Equal(t, SchedKindEventDriven, eng.SchedulerKindRunning(r2.ID))
	eng.StopConversation(r2.ID)

	// freeform + auto/"" hint → autochat.
	r3 := mkRoom("hint-auto")
	require.NoError(t, eng.EnsureSchedulerForRoom(ctx, r3.ID, SchedulerTypeAuto))
	assert.Equal(t, SchedKindAutoChat, eng.SchedulerKindRunning(r3.ID))
	eng.StopConversation(r3.ID)

	r4 := mkRoom("hint-empty")
	require.NoError(t, eng.EnsureSchedulerForRoom(ctx, r4.ID, ""))
	assert.Equal(t, SchedKindAutoChat, eng.SchedulerKindRunning(r4.ID))
	eng.StopConversation(r4.ID)

	// DM → autochat regardless of hint.
	dm, err := eng.ChatRoomManager.FindOrCreateDM(ctx, ag.ID, "agent-e")
	require.NoError(t, err)
	require.NoError(t, eng.EnsureSchedulerForRoom(ctx, dm.ID, SchedulerTypeEventDriven))
	assert.Equal(t, SchedKindAutoChat, eng.SchedulerKindRunning(dm.ID))
	eng.StopConversation(dm.ID)

	// Orchestration-mode room wins over hints.
	r5 := mkRoom("hint-orch")
	require.NoError(t, eng.roomRepo.UpdateOrchestration(ctx, r5.ID, string(ModeSequential), "{}"))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, r5.ID, ag.ID))
	require.NoError(t, eng.EnsureSchedulerForRoom(ctx, r5.ID, SchedulerTypeAuto))
	assert.Equal(t, SchedKindOrchestration, eng.SchedulerKindRunning(r5.ID))
}

func TestCcMaxTurnsAndThinkTimeoutForRoom(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)
	eng.SetCorpID(corp.ID)
	ccSetSchedulerConfig(t, db.DB, corp.ID, &repository.SchedulerConfig{
		CorpID: corp.ID, MaxTurnsPerRoom: 3, AgentThinkTimeout: "9s",
	})
	assert.Equal(t, 3, eng.maxTurnsForRoom())
	assert.Equal(t, 9*time.Second, eng.thinkTimeoutForRoom())
}

// --- task_orchestrator.go --------------------------------------------------------

func ccNewOrchestrator(t *testing.T, cfg OrchestrationConfig) (*TaskOrchestrator, *Engine, *repository.Corp) {
	t.Helper()
	eng, corp, _ := ccReadyEngine(t)
	eng.TaskOrchestrator = NewTaskOrchestrator(eng, eng.EventBus, cfg)
	return eng.TaskOrchestrator, eng, corp
}

func TestCcTaskOrchestrator_GetStateNotFound(t *testing.T) {
	to, _, _ := ccNewOrchestrator(t, DefaultOrchestrationConfig())
	_, err := to.GetState("ghost")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "orchestration state not found")
}

func TestCcTaskOrchestrator_OnTaskCreatedGuards(t *testing.T) {
	to, eng, corp := ccNewOrchestrator(t, DefaultOrchestrationConfig())
	ctx := context.Background()
	_ = corp

	// Task without room: onTaskCreated skips (no orchestration state).
	task, err := eng.TaskManager.CreateTask(ctx, "t", "d", "ceo", 1, "")
	require.NoError(t, err)
	to.onTaskCreated(Event{Data: task})
	_, err = to.GetState(task.ID)
	require.Error(t, err)

	// Wrong Data type: ignored.
	to.onTaskCreated(Event{Data: "not-a-task"})

	// Subtask (has parent): ignored.
	parent, err := eng.TaskManager.CreateTask(ctx, "p", "d", "ceo", 1, "some-room")
	require.NoError(t, err)
	sub, err := eng.TaskManager.CreateSubtask(ctx, parent.ID, "s", "d", "ceo", 0)
	require.NoError(t, err)
	to.onTaskCreated(Event{Data: &repository.Task{ID: sub.ID, ParentID: parent.ID, RoomID: "r"}})
	_, err = to.GetState(sub.ID)
	require.Error(t, err)

	_ = corp
}

func TestCcTaskOrchestrator_FullFlow(t *testing.T) {
	// No approval stage: created → decomposing → executing.
	to, eng, corp := ccNewOrchestrator(t, OrchestrationConfig{
		AutoDecompose: true,
	})
	eng.TaskOrchestrator = to
	ctx := context.Background()

	ceo := ccCreateAgent(t, eng.DB, corp.ID, "CEO", "CEO", "CEO")
	ccRegisterRuntime(t, eng, ceo, &ccMockProvider{resp: "plan"})
	ic := ccCreateAgent(t, eng.DB, corp.ID, "IC", "Dev", "IC")
	ccRegisterRuntime(t, eng, ic, &ccMockProvider{resp: "work"})

	room, err := eng.ChatRoomManager.CreateRoom(ctx, "orch-flow", "p", "human")
	require.NoError(t, err)

	stageCh := ccSubscribeOnce(eng, EventOrchestrationStageChanged)
	parent, err := eng.TaskManager.CreateTask(ctx, "build", "d", ceo.ID, 1, room.ID)
	require.NoError(t, err)
	// A pre-existing subtask lets the decompose step land in StageExecuting.
	_, err = eng.TaskManager.CreateSubtask(ctx, parent.ID, "pre-existing", "d", ceo.ID, 0)
	require.NoError(t, err)

	// The CEO runtime's Chat will fail safely on the mock; decomposeTask then
	// collects the subtask above and proceeds to team assembly/planning.
	to.onTaskCreated(Event{Data: parent})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st, err := to.GetState(parent.ID)
		if err == nil && st.Stage == StageExecuting {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st, err := to.GetState(parent.ID)
	require.NoError(t, err)
	assert.Equal(t, StageExecuting, st.Stage)
	assert.Equal(t, room.ID, st.RoomID)
	select { // at least one stage event was published
	case <-stageCh:
	default:
		t.Fatal("expected a stage-changed event")
	}
}

func TestCcTaskOrchestrator_DecomposeRecordsAssignees(t *testing.T) {
	to, eng, corp := ccNewOrchestrator(t, OrchestrationConfig{
		AutoDecompose: true,
	})
	ctx := context.Background()

	ceo := ccCreateAgent(t, eng.DB, corp.ID, "CEO2", "CEO", "CEO")
	ccRegisterRuntime(t, eng, ceo, &ccMockProvider{resp: "ok"})
	ic := ccCreateAgent(t, eng.DB, corp.ID, "IC2", "Dev", "IC")
	ccRegisterRuntime(t, eng, ic, &ccMockProvider{resp: "ok"})

	room, err := eng.ChatRoomManager.CreateRoom(ctx, "appr", "p", "human")
	require.NoError(t, err)

	parent, err := eng.TaskManager.CreateTask(ctx, "appr-task", "d", ceo.ID, 1, room.ID)
	require.NoError(t, err)
	sub, err := eng.TaskManager.CreateSubtask(ctx, parent.ID, "appr-sub", "d", ceo.ID, 0)
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, sub.ID, ic.ID))

	to.onTaskCreated(Event{Data: parent})

	// Decomposition lands in executing, and the CEO's per-subtask assignee is
	// recorded on the state — there is no approval gate in between.
	var st *OrchestrationState
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		got, err := to.GetState(parent.ID)
		if err == nil && got.Stage == StageExecuting {
			st = got
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.NotNil(t, st, "decomposition must land in executing")
	require.Equal(t, []string{sub.ID}, st.Subtasks)
	assert.Equal(t, ic.ID, st.Assignees[sub.ID])
}

func TestCcTaskOrchestrator_OnSubtaskCompleted(t *testing.T) {
	to, eng, corp := ccNewOrchestrator(t, DefaultOrchestrationConfig())
	ctx := context.Background()
	to.Start(ctx)
	t.Cleanup(to.Stop)

	ceo := ccCreateAgent(t, eng.DB, corp.ID, "CEO4", "CEO", "CEO")
	ic := ccCreateAgent(t, eng.DB, corp.ID, "IC4", "Dev", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "subc", "p", "human")
	require.NoError(t, err)

	parent, err := eng.TaskManager.CreateTask(ctx, "parent", "d", ceo.ID, 1, room.ID)
	require.NoError(t, err)
	sub, err := eng.TaskManager.CreateSubtask(ctx, parent.ID, "sub1", "d", ceo.ID, 0)
	require.NoError(t, err)

	st := &OrchestrationState{
		TaskID: parent.ID, RoomID: room.ID, Stage: StageExecuting, CEOID: ceo.ID,
		Assignees: map[string]string{sub.ID: ic.ID}, Subtasks: []string{sub.ID},
	}
	to.mu.Lock()
	to.states[parent.ID] = st
	to.mu.Unlock()

	// Non-map payloads and unknown IDs are ignored.
	to.onSubtaskCompleted(Event{Data: "junk"})
	to.onSubtaskCompleted(Event{Data: map[string]string{}})
	to.onSubtaskCompleted(Event{Data: map[string]string{"task_id": "ghost"}})

	// All subtasks settled. The parent already has an assignee here, so the
	// orchestrator only advances its stage — the assignee's finishing pass is
	// driven by task.dependency_resolved (no work-cycle scheduler in this
	// fixture, so the task itself stays in progress).
	require.NoError(t, eng.TaskManager.AssignTask(ctx, parent.ID, ceo.ID))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, parent.ID, repository.TaskStatusInProgress))
	require.NoError(t, eng.TaskManager.AssignTask(ctx, sub.ID, ic.ID))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, sub.ID, repository.TaskStatusInProgress))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, sub.ID, repository.TaskStatusCompleted))

	deadline := time.Now().Add(2 * time.Second)
	var stage OrchestrationStage
	for time.Now().Before(deadline) {
		to.mu.RLock()
		stage = st.Stage
		to.mu.RUnlock()
		if stage == StageReporting {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	assert.Equal(t, StageReporting, st.Stage)

	got, err := eng.TaskManager.GetTask(ctx, parent.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusInProgress, got.Status)
}

// An orchestrated root still in created when its subtasks settle is handed to
// the CEO: the CEO's work cycle summarizes the subtask results and claims
// completion, which lands in review (F1 — created → completed was illegal).
func TestCcTaskOrchestrator_AllSubtasksDone_HandsCreatedParentToCEO(t *testing.T) {
	to, eng, corp := ccNewOrchestrator(t, DefaultOrchestrationConfig())
	ctx := t.Context()
	to.Start(ctx)
	t.Cleanup(to.Stop)

	ceo := ccCreateAgent(t, eng.DB, corp.ID, "CEO9", "CEO", "CEO")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "subc9", "p", "human")
	require.NoError(t, err)

	parent, err := eng.TaskManager.CreateTask(ctx, "parent9", "d", "human", 1, room.ID)
	require.NoError(t, err)
	sub, err := eng.TaskManager.CreateSubtask(ctx, parent.ID, "sub9", "d", ceo.ID, 0)
	require.NoError(t, err)

	st := &OrchestrationState{
		TaskID: parent.ID, RoomID: room.ID, Stage: StageExecuting, CEOID: ceo.ID,
		Assignees: map[string]string{sub.ID: ceo.ID}, Subtasks: []string{sub.ID},
	}
	to.mu.Lock()
	to.states[parent.ID] = st
	to.mu.Unlock()

	require.NoError(t, eng.TaskManager.AssignTask(ctx, sub.ID, ceo.ID))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, sub.ID, repository.TaskStatusInProgress))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, sub.ID, repository.TaskStatusCompleted))

	require.Eventually(t, func() bool {
		got, err := eng.TaskManager.GetTask(ctx, parent.ID)
		return err == nil && got.AssignedTo == ceo.ID && got.Status == repository.TaskStatusAssigned
	}, 2*time.Second, 10*time.Millisecond, "the created parent is handed to the CEO, who finishes it with a work cycle")
}

// --- phase_evaluator.go -----------------------------------------------------------
