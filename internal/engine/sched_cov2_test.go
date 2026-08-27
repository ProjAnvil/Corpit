package engine_test

// sched_cov2_test.go supplements statement coverage for work_cycle_scheduler.go,
// auto_chat_scheduler.go, orchestration_scheduler.go and speaking_coordinator.go.
// All top-level identifiers declared here carry the "sc" prefix.

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// work_cycle_scheduler.go
// ---------------------------------------------------------------------------

// scWorkEnv is an engine-backed fixture whose agent runtime has a working
// mock provider, so WorkOnTask can succeed end-to-end.
type scWorkEnv struct {
	eng     *engine.Engine
	roomID  string
	agentID string
	prov    *mockAIProvider
}

func scSetupWorkEngine(t *testing.T, reply string) *scWorkEnv {
	t.Helper()

	globalDB, err := storage.OpenMemory()
	require.NoError(t, err)
	globalDB.SetMaxOpenConns(1)
	require.NoError(t, storage.MigrateGlobal(globalDB.DB))

	corpDB, err := storage.OpenMemory()
	require.NoError(t, err)
	corpDB.SetMaxOpenConns(1)
	require.NoError(t, storage.MigrateCorp(corpDB.DB))

	eng := engine.NewEngine(nil, globalDB.DB, corpDB.DB)

	corp := &repository.Corp{Name: "ScWorkCorp", Mission: "test", Config: "{}"}
	require.NoError(t, eng.CorpManager.CreateCorpRecord(context.Background(), corp))
	eng.SetCorpID(corp.ID)
	eng.SetCorpInfo(corp.Name, corp.Mission)
	eng.InitManagers()

	ctx := context.Background()
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "sc-work-room", "work", "system")
	require.NoError(t, err)

	agentRepo := repository.NewAgentRepo(eng.DB)
	ag := &repository.Agent{CorpID: corp.ID, Name: "Walter", Role: "Engineer", Level: "IC", Provider: "sc-mock", Status: "idle", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, ag))

	prov := newMockProvider(reply)
	rt := agent.NewRuntime(agent.Profile{ID: ag.ID, Name: "Walter", Role: "Engineer", Level: agent.LevelIC}, prov, nil)
	require.NoError(t, eng.AgentRegistry.Register(rt))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))

	t.Cleanup(func() {
		eng.Stop()
		corpDB.Close()
		globalDB.Close()
	})
	return &scWorkEnv{eng: eng, roomID: room.ID, agentID: ag.ID, prov: prov}
}

// The poll loop auto-assigns a created task, executes the work cycle and
// completes the task.
func TestScWorkCycle_PollAutoAssignCompletesTask(t *testing.T) {
	env := scSetupWorkEngine(t, "sc work report")
	ctx := context.Background()

	cfg := engine.DefaultWorkCycleConfig()
	cfg.PollInterval = 50 * time.Millisecond
	wcs := engine.NewWorkCycleScheduler(env.eng, cfg)
	wcs.Start(ctx)
	defer wcs.Stop()

	task, err := env.eng.TaskManager.CreateTask(ctx, "SC Task", "build the api", "human", 2, env.roomID)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		loaded, err := env.eng.TaskManager.GetTask(ctx, task.ID)
		return err == nil && loaded.Status == repository.TaskStatusCompleted
	}, 10*time.Second, 100*time.Millisecond, "auto-assigned task should complete")

	msgs, err := env.eng.ChatRoomManager.GetMessages(ctx, env.roomID, 20)
	require.NoError(t, err)
	assert.True(t, scFindMsg(msgs, env.agentID, "sc work report"), "work report should be posted to the room")

	select {
	case <-wcs.Done():
		t.Fatal("Done must stay open while the scheduler runs")
	default:
	}
}

// Completing a task decrements the active count and hands the next created
// task to the freed agent (tryAssignNextTask path).
func TestScWorkCycle_CompletionAssignsNextTask(t *testing.T) {
	env := scSetupWorkEngine(t, "sc chained report")
	ctx := context.Background()

	cfg := engine.DefaultWorkCycleConfig()
	cfg.PollInterval = 50 * time.Millisecond
	cfg.MaxConcurrentPerAgent = 1
	wcs := engine.NewWorkCycleScheduler(env.eng, cfg)
	wcs.Start(ctx)
	defer wcs.Stop()

	task1, err := env.eng.TaskManager.CreateTask(ctx, "SC Task 1", "first", "human", 2, env.roomID)
	require.NoError(t, err)
	task2, err := env.eng.TaskManager.CreateTask(ctx, "SC Task 2", "second", "human", 2, env.roomID)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		ok := true
		for _, id := range []string{task1.ID, task2.ID} {
			loaded, err := env.eng.TaskManager.GetTask(ctx, id)
			if err != nil || loaded.Status != repository.TaskStatusCompleted {
				ok = false
			}
		}
		return ok
	}, 15*time.Second, 100*time.Millisecond, "both tasks should complete sequentially")

	assert.Equal(t, 0, wcs.ActiveCount(env.agentID), "active count should drain back to zero")
}

// A task already in assigned status is picked up by the poll scan; a working
// runtime makes the poll skip it until the agent is idle again.
func TestScWorkCycle_PollSkipsWorkingAgent(t *testing.T) {
	env := scSetupWorkEngine(t, "sc assigned report")
	ctx := context.Background()

	// Assign while the scheduler is NOT running so the event path stays out.
	task, err := env.eng.TaskManager.CreateTask(ctx, "SC Assigned", "work", "human", 2, env.roomID)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, env.agentID))

	rt, ok := env.eng.AgentRegistry.Get(env.agentID)
	require.True(t, ok)
	rt.SetStatus(agent.StatusWorking)

	cfg := engine.DefaultWorkCycleConfig()
	cfg.PollInterval = 100 * time.Millisecond
	wcs := engine.NewWorkCycleScheduler(env.eng, cfg)
	wcs.Start(ctx)
	defer wcs.Stop()

	// Two poll ticks must not start work for a working agent.
	time.Sleep(350 * time.Millisecond)
	loaded, err := env.eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.NotEqual(t, repository.TaskStatusCompleted, loaded.Status, "working agent must be skipped by the poll")

	// Back to idle: the next tick executes the assigned task.
	rt.SetStatus(agent.StatusIdle)
	require.Eventually(t, func() bool {
		loaded, err := env.eng.TaskManager.GetTask(ctx, task.ID)
		return err == nil && loaded.Status == repository.TaskStatusCompleted
	}, 10*time.Second, 100*time.Millisecond, "idle agent should pick up the assigned task")
}

// onTaskAssigned guard branches: malformed data, empty ids, busy agent,
// non-assigned task and unknown runtime all bail out without side effects.
func TestScWorkCycle_OnTaskAssignedGuards(t *testing.T) {
	env := scSetupWorkEngine(t, "unused")
	ctx := context.Background()

	cfg := engine.DefaultWorkCycleConfig()
	cfg.PollInterval = 10 * time.Second // keep the poll loop quiet
	wcs := engine.NewWorkCycleScheduler(env.eng, cfg)
	wcs.Start(ctx)
	defer wcs.Stop()

	task, err := env.eng.TaskManager.CreateTask(ctx, "SC Guard", "work", "human", 2, env.roomID)
	require.NoError(t, err)

	// Malformed payload and empty identifiers.
	env.eng.EventBus.Publish(engine.Event{Type: engine.EventTaskAssigned, Data: "not-a-map"})
	env.eng.EventBus.Publish(engine.Event{Type: engine.EventTaskAssigned, Data: map[string]string{"agent_id": ""}})
	env.eng.EventBus.Publish(engine.Event{Type: engine.EventTaskAssigned, Data: map[string]string{"task_id": ""}})

	// Task not in assigned status (still created). Uses its own task so the
	// later AssignTask for the dbOnly-agent case cannot flip this task's
	// status before the async handler observes it.
	unassigned, err := env.eng.TaskManager.CreateTask(ctx, "SC Guard Unassigned", "work", "human", 2, env.roomID)
	require.NoError(t, err)
	env.eng.EventBus.Publish(engine.Event{Type: engine.EventTaskAssigned,
		Data: map[string]string{"agent_id": env.agentID, "task_id": unassigned.ID}})

	// Unknown runtime: DB-only agent.
	agentRepo := repository.NewAgentRepo(env.eng.DB)
	dbOnly := &repository.Agent{CorpID: env.eng.CorpID(), Name: "Ghost", Role: "Eng", Level: "IC", Provider: "x", Status: "idle", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, dbOnly))
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, dbOnly.ID))
	env.eng.EventBus.Publish(engine.Event{Type: engine.EventTaskAssigned,
		Data: map[string]string{"agent_id": dbOnly.ID, "task_id": task.ID}})

	// Busy agent (at capacity).
	wcs.SimulateActiveLoad(env.agentID, cfg.MaxConcurrentPerAgent)
	env.eng.EventBus.Publish(engine.Event{Type: engine.EventTaskAssigned,
		Data: map[string]string{"agent_id": env.agentID, "task_id": task.ID}})

	time.Sleep(300 * time.Millisecond)
	// The simulated load was set to MaxConcurrentPerAgent just before the
	// last publish; every guard must hold, so the count must be unchanged
	// (asserting 0 here would contradict the SimulateActiveLoad call).
	assert.Equal(t, cfg.MaxConcurrentPerAgent, wcs.ActiveCount(env.agentID),
		"guards must not change the active load")
}

// A failing WorkOnTask posts an error report to the task room and leaves the
// task uncompleted.
func TestScWorkCycle_WorkFailurePostsErrorReport(t *testing.T) {
	env := scSetupWorkEngine(t, "never returned")
	env.prov.SetError(errors.New("sc: work blew up"))
	ctx := context.Background()

	cfg := engine.DefaultWorkCycleConfig()
	cfg.PollInterval = 10 * time.Second
	wcs := engine.NewWorkCycleScheduler(env.eng, cfg)
	wcs.Start(ctx)
	defer wcs.Stop()

	task, err := env.eng.TaskManager.CreateTask(ctx, "SC Broken", "doomed", "human", 2, env.roomID)
	require.NoError(t, err)

	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, env.agentID))

	require.Eventually(t, func() bool {
		msgs, _ := env.eng.ChatRoomManager.GetMessages(ctx, env.roomID, 20)
		for _, m := range msgs {
			if m.SenderID == env.agentID && strings.Contains(m.Content, "I encountered an error") {
				return true
			}
		}
		return false
	}, 10*time.Second, 100*time.Millisecond, "error report should be posted to the room")

	loaded, err := env.eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.NotEqual(t, repository.TaskStatusCompleted, loaded.Status, "failed work must not complete the task")
}

// Stop closes the done channel; Start is idempotent.
func TestScWorkCycle_StopClosesDoneAndStartIsIdempotent(t *testing.T) {
	env := scSetupWorkEngine(t, "unused")
	ctx := context.Background()

	cfg := engine.DefaultWorkCycleConfig()
	cfg.PollInterval = 10 * time.Second
	wcs := engine.NewWorkCycleScheduler(env.eng, cfg)

	wcs.Start(ctx)
	wcs.Start(ctx) // second Start is a no-op
	assert.Equal(t, 1, env.eng.EventBus.SubscriberCount(engine.EventTaskAssigned),
		"double Start must not subscribe twice")

	wcs.Stop()
	require.True(t, scWaitClosed(t, wcs.Done(), 2*time.Second), "Stop must close done")

	// ActiveCount / CanAcceptWork / SimulateActiveLoad plumbing.
	assert.Equal(t, 0, wcs.ActiveCount("anyone"))
	wcs.SimulateActiveLoad("anyone", 2)
	assert.Equal(t, 2, wcs.ActiveCount("anyone"))
	assert.False(t, wcs.CanAcceptWork("anyone"))
}

// ---------------------------------------------------------------------------
// auto_chat_scheduler.go
// ---------------------------------------------------------------------------

// A joined agent introduces itself through the full join pipeline.
func TestScAutoChat_JoinIntroductionPosted(t *testing.T) {
	f := setupAutoChatTest(t)
	ctx := context.Background()

	f.coordinator.Start(ctx)
	defer f.coordinator.Stop()

	cfg := engine.DefaultAutoChatConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewAutoChatScheduler(
		f.roomID, cfg, f.chatMgr, f.registry, f.eventBus,
		f.socialGraph, f.topicTracker, f.coordinator, nil, nil,
	)
	sched.Start(ctx)
	defer sched.Stop()

	joiner := f.agentIDs[0]
	f.eventBus.Publish(engine.Event{
		Type:    engine.EventAgentJoinedRoom,
		RoomID:  f.roomID,
		AgentID: joiner,
	})

	require.Eventually(t, func() bool {
		msgs, _ := f.chatMgr.GetMessages(ctx, f.roomID, 50)
		return scFindMsg(msgs, joiner, "Mock reply from agent")
	}, 5*time.Second, 100*time.Millisecond, "joined agent should introduce itself")
}

// onAgentJoined guard branches: empty id, unknown agent, exhausted turns and
// provider-less runtimes all return before generating anything.
func TestScAutoChat_JoinGuardBranches(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-join", "SC Join", "system")
	require.NoError(t, err)

	// Provider-less runtime (HasProvider == false).
	bare := createTestAgent(t, db, corp.ID, "Bare", "SWE", "IC")
	bareRt := agent.NewRuntime(agent.Profile{ID: bare.ID, Name: "Bare", Role: "SWE", Level: agent.OrgLevel("IC")}, nil, nil)
	require.NoError(t, registry.Register(bareRt))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, bare.ID))

	cfg := engine.DefaultAutoChatConfig()
	cfg.ThinkTimeout = 2 * time.Second
	sched := engine.NewAutoChatScheduler(room.ID, cfg, chatMgr, registry, eventBus, nil, nil, nil, nil, nil)
	sched.WithCorpLogger(scDiscardLogger())
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{Type: engine.EventAgentJoinedRoom, RoomID: room.ID, AgentID: ""})
	eventBus.Publish(engine.Event{Type: engine.EventAgentJoinedRoom, RoomID: room.ID, AgentID: "sc-ghost-agent"})
	eventBus.Publish(engine.Event{Type: engine.EventAgentJoinedRoom, RoomID: room.ID, AgentID: bare.ID})

	time.Sleep(600 * time.Millisecond) // join path sleeps 200ms before the provider check

	msgs, err := chatMgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	// JoinRoom itself posts a system "joined the room" message; the guards
	// must only prevent the JOINER from producing its own introduction.
	for _, m := range msgs {
		assert.NotEqual(t, bare.ID, m.SenderID, "provider-less joiner must not speak")
	}
	assert.Equal(t, 0, sched.TurnCount())
}

// MaxTurns already exhausted: join is dropped before the introduction.
func TestScAutoChat_JoinDroppedWhenTurnsExhausted(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-join-max", "SC JoinMax", "system")
	require.NoError(t, err)
	ag, _ := registerMockAgent(t, db, corp.ID, "MaxAlice", "SWE", "IC", registry, "should not appear")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	cfg := engine.DefaultAutoChatConfig()
	cfg.MaxTurns = 0 // any join is already over budget
	sched := engine.NewAutoChatScheduler(room.ID, cfg, chatMgr, registry, eventBus, nil, nil, nil, nil, nil)
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{Type: engine.EventAgentJoinedRoom, RoomID: room.ID, AgentID: ag.ID})
	time.Sleep(500 * time.Millisecond)

	msgs, err := chatMgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	// JoinRoom posts a system "joined the room" message; exhausted turns
	// must only suppress the agent's own introduction.
	for _, m := range msgs {
		assert.NotEqual(t, ag.ID, m.SenderID, "exhausted turns must drop the join introduction")
	}
}

// onTopicShift handles malformed payloads and summary updates without panic.
func TestScAutoChat_TopicShiftPayloads(t *testing.T) {
	_, _, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-topic", "SC Topic", "system")
	require.NoError(t, err)

	sched := engine.NewAutoChatScheduler(room.ID, engine.AutoChatConfig{}, chatMgr, registry, eventBus, nil, nil, nil, nil, nil)
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{Type: engine.EventTopicShifted, RoomID: room.ID, Data: "not-a-map"})
	eventBus.Publish(engine.Event{Type: engine.EventTopicShifted, RoomID: room.ID,
		Data: map[string]any{"summary": "new topic summary"}})

	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 0, sched.TurnCount())
}

// DM sync path branches: provider error, empty reply and PASS stripping.
func TestScAutoChat_DirectSyncBranches(t *testing.T) {
	t.Run("provider error publishes agent failed", func(t *testing.T) {
		f := setupDirectChatTest(t, &failProvider{err: errors.New("sc dm failure")})
		ctx := context.Background()

		var failed atomic.Int32
		f.eventBus.Subscribe(engine.EventAgentFailed, func(e engine.Event) {
			if e.RoomID == f.roomID {
				failed.Add(1)
			}
		})

		cfg := engine.DefaultAutoChatConfig()
		cfg.StreamOutput = false
		cfg.ThinkTimeout = 5 * time.Second
		sched := engine.NewAutoChatScheduler(f.roomID, cfg, f.chatMgr, f.registry, f.eventBus, nil, nil, nil, nil, nil)
		sched.Start(ctx)
		defer sched.Stop()

		_, err := f.chatMgr.SendMessage(ctx, f.roomID, "user", "hello", repository.MessageTypeText)
		require.NoError(t, err)

		require.Eventually(t, func() bool { return failed.Load() > 0 }, 5*time.Second, 50*time.Millisecond,
			"sync DM failure must publish agent.failed")
	})

	t.Run("empty reply is not posted", func(t *testing.T) {
		f := setupDirectChatTest(t, &testMockProvider{response: ""})
		ctx := context.Background()

		cfg := engine.DefaultAutoChatConfig()
		cfg.StreamOutput = false
		cfg.ThinkTimeout = 5 * time.Second
		sched := engine.NewAutoChatScheduler(f.roomID, cfg, f.chatMgr, f.registry, f.eventBus, nil, nil, nil, nil, nil)
		sched.Start(ctx)
		defer sched.Stop()

		_, err := f.chatMgr.SendMessage(ctx, f.roomID, "user", "hello", repository.MessageTypeText)
		require.NoError(t, err)

		time.Sleep(500 * time.Millisecond)
		msgs, err := f.chatMgr.GetMessages(ctx, f.roomID, 10)
		require.NoError(t, err)
		for _, m := range msgs {
			assert.NotEqual(t, f.agentID, m.SenderID, "empty reply must not be posted")
		}
	})

	t.Run("pass prefix is stripped in dm", func(t *testing.T) {
		f := setupDirectChatTest(t, &testMockProvider{response: "[PASS] sure thing"})
		ctx := context.Background()

		cfg := engine.DefaultAutoChatConfig()
		cfg.StreamOutput = false
		cfg.ThinkTimeout = 5 * time.Second
		sched := engine.NewAutoChatScheduler(f.roomID, cfg, f.chatMgr, f.registry, f.eventBus, nil, nil, nil, nil, nil)
		sched.Start(ctx)
		defer sched.Stop()

		_, err := f.chatMgr.SendMessage(ctx, f.roomID, "user", "hello", repository.MessageTypeText)
		require.NoError(t, err)

		require.Eventually(t, func() bool {
			msgs, _ := f.chatMgr.GetMessages(ctx, f.roomID, 10)
			return scFindMsg(msgs, f.agentID, "sure thing")
		}, 5*time.Second, 50*time.Millisecond, "stripped DM content should be posted")
	})

	t.Run("bare pass suppressed in dm", func(t *testing.T) {
		f := setupDirectChatTest(t, &testMockProvider{response: "[PASS]"})
		ctx := context.Background()

		cfg := engine.DefaultAutoChatConfig()
		cfg.StreamOutput = false
		cfg.ThinkTimeout = 5 * time.Second
		sched := engine.NewAutoChatScheduler(f.roomID, cfg, f.chatMgr, f.registry, f.eventBus, nil, nil, nil, nil, nil)
		sched.Start(ctx)
		defer sched.Stop()

		_, err := f.chatMgr.SendMessage(ctx, f.roomID, "user", "hello", repository.MessageTypeText)
		require.NoError(t, err)

		time.Sleep(500 * time.Millisecond)
		msgs, err := f.chatMgr.GetMessages(ctx, f.roomID, 10)
		require.NoError(t, err)
		for _, m := range msgs {
			assert.NotEqual(t, f.agentID, m.SenderID, "bare PASS must not be posted in DM")
		}
	})
}

// DM streaming path with a cancelled error emits a silent stream.end.
func TestScAutoChat_DirectStreamCancelledIsSilent(t *testing.T) {
	f := setupDirectChatTest(t, &failProvider{err: context.Canceled})
	ctx := context.Background()

	var failed atomic.Int32
	var ends atomic.Int32
	f.eventBus.Subscribe(engine.EventAgentFailed, func(e engine.Event) {
		if e.RoomID == f.roomID {
			failed.Add(1)
		}
	})
	f.eventBus.Subscribe(engine.EventStreamEnd, func(e engine.Event) {
		if e.RoomID == f.roomID && e.AgentID == f.agentID {
			ends.Add(1)
		}
	})

	cfg := engine.DefaultAutoChatConfig()
	cfg.StreamOutput = true
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewAutoChatScheduler(f.roomID, cfg, f.chatMgr, f.registry, f.eventBus, nil, nil, nil, nil, nil)
	sched.Start(ctx)
	defer sched.Stop()

	_, err := f.chatMgr.SendMessage(ctx, f.roomID, "user", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	require.Eventually(t, func() bool { return ends.Load() > 0 }, 5*time.Second, 50*time.Millisecond,
		"cancelled DM stream must emit an empty stream.end")
	assert.Equal(t, int32(0), failed.Load(), "cancelled errors must not publish agent.failed")
}

// RetryAgent: unknown agent errors; the DM retry path posts the reply and
// surfaces the retry callback event.
func TestScAutoChat_RetryAgentPaths(t *testing.T) {
	f := setupDirectChatTest(t, &scRetryProvider{response: "sc dm retry reply"})
	ctx := context.Background()

	var retries atomic.Int32
	f.eventBus.Subscribe(engine.EventAgentRetry, func(e engine.Event) {
		if e.RoomID == f.roomID {
			retries.Add(1)
		}
	})

	cfg := engine.DefaultAutoChatConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewAutoChatScheduler(f.roomID, cfg, f.chatMgr, f.registry, f.eventBus, nil, nil, nil, nil, nil)

	err := sched.RetryAgent(ctx, "sc-ghost-agent", &repository.Message{RoomID: f.roomID, Content: "x"}, "sc-retry-mid")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")

	trigger := &repository.Message{ID: "sc-trigger", RoomID: f.roomID, SenderID: "user", Content: "hello", Type: repository.MessageTypeText}
	require.NoError(t, sched.RetryAgent(ctx, f.agentID, trigger, "sc-retry-mid"))

	require.Eventually(t, func() bool {
		msgs, _ := f.chatMgr.GetMessages(ctx, f.roomID, 10)
		return scFindMsg(msgs, f.agentID, "sc dm retry reply")
	}, 5*time.Second, 50*time.Millisecond, "retry reply should be posted")

	assert.GreaterOrEqual(t, retries.Load(), int32(1), "retry callback should publish agent.retry")
}

// Zero-valued config is normalised; Stop before Start is a no-op.
func TestScAutoChat_ZeroConfigAndStopWithoutStart(t *testing.T) {
	_, _, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)

	sched := engine.NewAutoChatScheduler("sc-zero-room", engine.AutoChatConfig{}, chatMgr, registry, eventBus, nil, nil, nil, nil, nil)
	assert.Equal(t, 0, sched.TurnCount())

	finished := make(chan struct{})
	go func() {
		sched.Stop()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop without Start must return immediately")
	}
}

// ---------------------------------------------------------------------------
// orchestration_scheduler.go
// ---------------------------------------------------------------------------

// RetryAgent on the central-loop path posts the reply to the room.
func TestScOrchRetry_SequentialPostsReply(t *testing.T) {
	f := setupOrchTest(t, "sc retry reply")
	ctx := context.Background()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:       f.roomID,
		Mode:         engine.ModeSequential,
		Config:       engine.ChatOrchestrationConfig{Rounds: 1},
		ChatMgr:      f.chatMgr,
		Registry:     f.registry,
		EventBus:     f.eventBus,
		DecisionRepo: f.decisionRepo,
		MaxTurns:     5,
	})
	require.NoError(t, err)

	trigger := &repository.Message{ID: "sc-trig", RoomID: f.roomID, SenderID: "user", Content: "retry me", Type: repository.MessageTypeText}
	require.NoError(t, sched.RetryAgent(ctx, f.agentIDs[0], trigger, "sc-retry-msg"))

	msgs, err := f.chatMgr.GetMessages(ctx, f.roomID, 20)
	require.NoError(t, err)
	assert.True(t, scFindMsg(msgs, f.agentIDs[0], "sc retry reply"), "retry reply should be posted")
}

// RetryAgent failure paths: generic errors publish agent.failed; cancelled
// errors stay silent; unknown agents error out.
func TestScOrchRetry_FailureAndUnknownAgent(t *testing.T) {
	ctx := context.Background()

	// Generic failure → agent.failed.
	f := setupOrchTestWithProvider(t, &stubProvider{failOnCall: true})
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:   f.roomID,
		Mode:     engine.ModeSequential,
		ChatMgr:  f.chatMgr,
		Registry: f.registry,
		EventBus: f.eventBus,
		MaxTurns: 5,
	})
	require.NoError(t, err)

	var failed atomic.Int32
	f.eventBus.Subscribe(engine.EventAgentFailed, func(e engine.Event) {
		if e.RoomID == f.roomID {
			failed.Add(1)
		}
	})
	trigger := &repository.Message{ID: "sc-trig", RoomID: f.roomID, SenderID: "user", Content: "x", Type: repository.MessageTypeText}
	err = sched.RetryAgent(ctx, f.agentIDs[0], trigger, "sc-m1")
	require.Error(t, err)
	require.Eventually(t, func() bool { return failed.Load() > 0 }, 3*time.Second, 50*time.Millisecond,
		"generic retry failure must publish agent.failed")

	err = sched.RetryAgent(ctx, "sc-ghost-agent", trigger, "sc-m2")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not registered")

	// Cancelled failure → silent (no agent.failed).
	f2 := setupOrchTestWithProvider(t, &failProvider{err: context.Canceled})
	sched2, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:   f2.roomID,
		Mode:     engine.ModeSequential,
		ChatMgr:  f2.chatMgr,
		Registry: f2.registry,
		EventBus: f2.eventBus,
		MaxTurns: 5,
	})
	require.NoError(t, err)

	var failed2 atomic.Int32
	f2.eventBus.Subscribe(engine.EventAgentFailed, func(e engine.Event) {
		if e.RoomID == f2.roomID {
			failed2.Add(1)
		}
	})
	err = sched2.RetryAgent(ctx, f2.agentIDs[0], trigger, "sc-m3")
	require.Error(t, err)
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, int32(0), failed2.Load(), "cancelled retry failure must stay silent")
}

// RetryAgent on the fanout path (concurrent mode) posts the reply.
func TestScOrchRetry_ConcurrentFanoutPath(t *testing.T) {
	f := setupOrchTest(t, "sc fan retry reply")
	ctx := context.Background()

	coord := engine.NewSpeakingCoordinator(engine.DefaultSpeakingCoordinatorConfig(), f.chatMgr)
	coord.Start(ctx)
	defer coord.Stop()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:      f.roomID,
		Mode:        engine.ModeConcurrent,
		ChatMgr:     f.chatMgr,
		Registry:    f.registry,
		EventBus:    f.eventBus,
		Coordinator: coord,
		MaxTurns:    10,
	})
	require.NoError(t, err)

	trigger := &repository.Message{ID: "sc-trig", RoomID: f.roomID, SenderID: "user", Content: "go", Type: repository.MessageTypeText}
	require.NoError(t, sched.RetryAgent(ctx, f.agentIDs[1], trigger, "sc-fan-retry"))

	require.Eventually(t, func() bool {
		msgs, _ := f.chatMgr.GetMessages(ctx, f.roomID, 30)
		return scFindMsg(msgs, f.agentIDs[1], "sc fan retry reply")
	}, 5*time.Second, 50*time.Millisecond, "fanout retry reply should be posted")
}

// Full concurrent fanout: a user message fans out replies through the
// coordinator and exercises the retry callback injection.
func TestScOrchFanout_ConcurrentFullFlow(t *testing.T) {
	f := setupOrchTestWithProvider(t, &scRetryProvider{response: "sc fanout reply"})
	ctx := context.Background()

	coordCfg := engine.DefaultSpeakingCoordinatorConfig()
	coordCfg.BatchWindow = 50 * time.Millisecond
	coord := engine.NewSpeakingCoordinator(coordCfg, f.chatMgr)
	coord.Start(ctx)
	defer coord.Stop()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:       f.roomID,
		Mode:         engine.ModeConcurrent,
		ChatMgr:      f.chatMgr,
		Registry:     f.registry,
		EventBus:     f.eventBus,
		Coordinator:  coord,
		DecisionRepo: f.decisionRepo,
		MaxTurns:     10,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	var retries atomic.Int32
	f.eventBus.Subscribe(engine.EventAgentRetry, func(e engine.Event) {
		if e.RoomID == f.roomID {
			retries.Add(1)
		}
	})

	f.eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: f.roomID,
		Data:   &repository.Message{ID: "sc-fan-trig", RoomID: f.roomID, SenderID: "user", Content: "everyone reply", Type: repository.MessageTypeText},
	})

	require.Eventually(t, func() bool {
		msgs, _ := f.chatMgr.GetMessages(ctx, f.roomID, 30)
		for _, m := range msgs {
			if m.Content == "sc fanout reply" {
				return true
			}
		}
		return false
	}, 5*time.Second, 50*time.Millisecond, "fanout replies should reach the room")

	assert.GreaterOrEqual(t, sched.TurnCount(), 1)
	assert.GreaterOrEqual(t, retries.Load(), int32(1), "orch retry callback should publish agent.retry")
}

// Fanout silence variants: PASS, provider error and empty reply all record a
// SILENCE decision and post nothing.
func TestScOrchFanout_SilenceVariants(t *testing.T) {
	cases := []struct {
		name string
		prov provider.AIProvider
	}{
		{"pass", &stubProvider{reply: "[PASS]"}},
		{"error", &stubProvider{failOnCall: true}},
		{"empty", &stubProvider{reply: ""}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := setupOrchTestWithProvider(t, tc.prov)
			ctx := context.Background()

			coord := engine.NewSpeakingCoordinator(engine.DefaultSpeakingCoordinatorConfig(), f.chatMgr)
			coord.Start(ctx)
			defer coord.Stop()

			sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
				RoomID:       f.roomID,
				Mode:         engine.ModeConcurrent,
				ChatMgr:      f.chatMgr,
				Registry:     f.registry,
				EventBus:     f.eventBus,
				Coordinator:  coord,
				DecisionRepo: f.decisionRepo,
				MaxTurns:     10,
			})
			require.NoError(t, err)
			sched.Start(ctx)
			defer sched.Stop()

			before := len(scMustListMsgs(t, f, ctx))
			f.eventBus.Publish(engine.Event{
				Type:   engine.EventRoomMessage,
				RoomID: f.roomID,
				Data:   &repository.Message{ID: "sc-sil-trig", RoomID: f.roomID, SenderID: "user", Content: "quiet please", Type: repository.MessageTypeText},
			})

			require.Eventually(t, func() bool {
				recs, err := f.decisionRepo.ListByRoom(ctx, f.roomID, 20)
				if err != nil {
					return false
				}
				for _, r := range recs {
					if r.FinalAction == "SILENCE" {
						return true
					}
				}
				return false
			}, 5*time.Second, 50*time.Millisecond, "silence variant must record a SILENCE decision")

			// No agent message beyond the kickoff seed.
			after := scMustListMsgs(t, f, ctx)
			assert.LessOrEqual(t, len(after), before, "silence variants must not post replies")
		})
	}
}

func scMustListMsgs(t *testing.T, f *orchTestEnv, ctx context.Context) []*repository.Message {
	t.Helper()
	msgs, err := f.chatMgr.GetMessages(ctx, f.roomID, 50)
	require.NoError(t, err)
	return msgs
}

// Hitting MaxTurns on the fanout path closes the done channel.
func TestScOrchFanout_MaxTurnsClosesDone(t *testing.T) {
	f := setupOrchTest(t, "sc maxturns reply")
	ctx := context.Background()

	coord := engine.NewSpeakingCoordinator(engine.DefaultSpeakingCoordinatorConfig(), f.chatMgr)
	coord.Start(ctx)
	defer coord.Stop()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:      f.roomID,
		Mode:        engine.ModeConcurrent,
		ChatMgr:     f.chatMgr,
		Registry:    f.registry,
		EventBus:    f.eventBus,
		Coordinator: coord,
		MaxTurns:    1,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	f.eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: f.roomID,
		Data:   &repository.Message{ID: "sc-mt-1", RoomID: f.roomID, SenderID: "user", Content: "one", Type: repository.MessageTypeText},
	})
	require.Eventually(t, func() bool { return sched.TurnCount() >= 1 }, 3*time.Second, 50*time.Millisecond)

	f.eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: f.roomID,
		Data:   &repository.Message{ID: "sc-mt-2", RoomID: f.roomID, SenderID: "user", Content: "two", Type: repository.MessageTypeText},
	})

	require.True(t, scWaitClosed(t, sched.Done(), 3*time.Second), "max turns must close done on the fanout path")
}

// A nonexistent room makes pinRoomContextOnMembers log and return.
func TestScOrchFanout_PinMembersFailureIsNonFatal(t *testing.T) {
	f := setupOrchTest(t, "unused")
	ctx := context.Background()

	coord := engine.NewSpeakingCoordinator(engine.DefaultSpeakingCoordinatorConfig(), f.chatMgr)
	coord.Start(ctx)
	defer coord.Stop()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:      "sc-orch-ghost",
		Mode:        engine.ModeConcurrent,
		ChatMgr:     f.chatMgr,
		Registry:    f.registry,
		EventBus:    f.eventBus,
		Coordinator: coord,
		MaxTurns:    5,
	})
	require.NoError(t, err)
	sched.Start(ctx)

	// Malformed fanout payloads must be dropped without panic.
	f.eventBus.Publish(engine.Event{Type: engine.EventRoomMessage, RoomID: "sc-orch-ghost", Data: "not-a-message"})
	f.eventBus.Publish(engine.Event{Type: engine.EventRoomMessage, RoomID: "sc-orch-ghost",
		Data: &repository.Message{SenderID: "system", Content: "sys", Type: "system"}})

	time.Sleep(200 * time.Millisecond)
	sched.Stop()
	require.True(t, scWaitClosed(t, sched.Done(), 2*time.Second), "Stop must close done")
}

// Groupchat mode with round-robin selection posts a reply through the
// coordinator (covers the ModeGroupChat prompt branch).
func TestScOrchGroupChat_RoundRobinReplies(t *testing.T) {
	f := setupOrchTest(t, "sc gc reply")
	ctx := context.Background()

	coordCfg := engine.DefaultSpeakingCoordinatorConfig()
	coordCfg.BatchWindow = 50 * time.Millisecond
	coord := engine.NewSpeakingCoordinator(coordCfg, f.chatMgr)
	coord.Start(ctx)
	defer coord.Stop()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:      f.roomID,
		Mode:        engine.ModeGroupChat,
		Config:      engine.ChatOrchestrationConfig{SelectionFunc: "round_robin"},
		ChatMgr:     f.chatMgr,
		Registry:    f.registry,
		EventBus:    f.eventBus,
		Coordinator: coord,
		MaxTurns:    10,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	f.eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: f.roomID,
		Data:   &repository.Message{ID: "sc-gc-trig", RoomID: f.roomID, SenderID: "user", Content: "pick someone", Type: repository.MessageTypeText},
	})

	require.Eventually(t, func() bool {
		msgs, _ := f.chatMgr.GetMessages(ctx, f.roomID, 30)
		for _, m := range msgs {
			if m.Content == "sc gc reply" {
				return true
			}
		}
		return false
	}, 5*time.Second, 50*time.Millisecond, "groupchat round-robin should produce a reply")
}

// A sequential PASS records a SILENCE decision (the SendMessage PASS guard
// makes the post fail; the decision path still records SILENCE).
func TestScOrchSequential_PassRecordsSilence(t *testing.T) {
	f := setupOrchTestWithProvider(t, &stubProvider{reply: "[PASS]"})
	ctx := context.Background()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:       f.roomID,
		Mode:         engine.ModeSequential,
		Config:       engine.ChatOrchestrationConfig{Rounds: 1},
		ChatMgr:      f.chatMgr,
		Registry:     f.registry,
		EventBus:     f.eventBus,
		DecisionRepo: f.decisionRepo,
		MaxTurns:     6,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	require.True(t, waitForTurnCount(t, sched, 3, 5*time.Second), "sequential round must run")

	require.Eventually(t, func() bool {
		recs, err := f.decisionRepo.ListByRoom(ctx, f.roomID, 20)
		if err != nil {
			return false
		}
		for _, r := range recs {
			if r.FinalAction == "SILENCE" {
				return true
			}
		}
		return false
	}, 5*time.Second, 50*time.Millisecond, "PASS turns must record SILENCE decisions")
}

// A scheduler without a DecisionRepo runs the loop and skips recording.
func TestScOrchSequential_NoDecisionRepo(t *testing.T) {
	f := setupOrchTest(t, "sc norepo reply")
	ctx := context.Background()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:   f.roomID,
		Mode:     engine.ModeSequential,
		Config:   engine.ChatOrchestrationConfig{Rounds: 1},
		ChatMgr:  f.chatMgr,
		Registry: f.registry,
		EventBus: f.eventBus,
		MaxTurns: 3,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	require.True(t, waitForTurnCount(t, sched, 1, 5*time.Second), "loop must run without a decision repo")
}

// ---------------------------------------------------------------------------
// speaking_coordinator.go
// ---------------------------------------------------------------------------

func TestScCoordinator_CheckLoopDelegates(t *testing.T) {
	mgr, _, _ := setupCoordinatorTest(t)
	sc := engine.NewSpeakingCoordinator(engine.DefaultSpeakingCoordinatorConfig(), mgr)

	alternating := make([]*repository.Message, 12)
	for i := range alternating {
		if i%2 == 0 {
			alternating[i] = &repository.Message{SenderID: "agent1"}
		} else {
			alternating[i] = &repository.Message{SenderID: "agent2"}
		}
	}
	assert.True(t, sc.CheckLoop(alternating))

	diverse := []*repository.Message{
		{SenderID: "agent1"}, {SenderID: "agent2"}, {SenderID: "agent3"},
		{SenderID: "agent1"}, {SenderID: "agent3"}, {SenderID: "agent2"},
	}
	assert.False(t, sc.CheckLoop(diverse))
	assert.False(t, sc.CheckLoop(nil))
}

func TestScCoordinator_SubmitQueueFullDrops(t *testing.T) {
	mgr, _, _ := setupCoordinatorTest(t)
	sc := engine.NewSpeakingCoordinator(engine.DefaultSpeakingCoordinatorConfig(), mgr)

	// Do NOT Start: nothing drains the queue, so the 101st submit drops.
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for i := 0; i < 105; i++ {
			sc.Submit(&engine.SpeakRequest{
				AgentID:   "agent1",
				RoomID:    "sc-any-room",
				TriggerID: "sc-trig",
				Content:   "overflow",
				Score:     1.0,
			})
		}
	}()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("Submit loop must not block when the queue is full")
	}
}

func TestScCoordinator_LoopDetectedDropsBatch(t *testing.T) {
	mgr, _, roomID := setupCoordinatorTest(t)
	ctx := context.Background()

	// Seed the room with a long agent1/agent2 alternation so the loop
	// detector fires on the next batch.
	for i := 0; i < 12; i++ {
		sender := "agent1"
		if i%2 == 1 {
			sender = "agent2"
		}
		// Bypass the public SendMessage to control senders precisely.
		_, err := mgr.SendMessage(ctx, roomID, sender, "loop seed "+strings.Repeat("x", i%3), repository.MessageTypeText)
		require.NoError(t, err)
	}

	cfg := engine.DefaultSpeakingCoordinatorConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	sc := engine.NewSpeakingCoordinator(cfg, mgr)
	ctx2, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc.Start(ctx2)
	defer sc.Stop()

	before := len(scMustMsgs(t, mgr, ctx, roomID))
	sc.Submit(&engine.SpeakRequest{
		AgentID:   "agent3",
		RoomID:    roomID,
		TriggerID: "sc-loop-trig",
		Content:   "should be dropped",
		Score:     1.0,
	})

	time.Sleep(300 * time.Millisecond)
	after := len(scMustMsgs(t, mgr, ctx, roomID))
	assert.Equal(t, before, after, "loop-detected batch must be dropped")
}

func TestScCoordinator_PassContentSuppressed(t *testing.T) {
	mgr, _, roomID := setupCoordinatorTest(t)
	ctx := context.Background()

	cfg := engine.DefaultSpeakingCoordinatorConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	sc := engine.NewSpeakingCoordinator(cfg, mgr)
	ctx2, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc.Start(ctx2)
	defer sc.Stop()

	sc.Submit(&engine.SpeakRequest{
		AgentID:   "agent1",
		RoomID:    roomID,
		TriggerID: "sc-pass-trig",
		Content:   "[PASS]",
		Score:     0.9,
	})

	time.Sleep(300 * time.Millisecond)
	for _, m := range scMustMsgs(t, mgr, ctx, roomID) {
		assert.NotEqual(t, "[PASS]", m.Content, "PASS content must be suppressed by the coordinator")
	}
}

func TestScCoordinator_SendFailureContinues(t *testing.T) {
	mgr, _, roomID := setupCoordinatorTest(t)
	ctx := context.Background()

	cfg := engine.DefaultSpeakingCoordinatorConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	sc := engine.NewSpeakingCoordinator(cfg, mgr)
	ctx2, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc.Start(ctx2)
	defer sc.Stop()

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		sc.Submit(&engine.SpeakRequest{
			AgentID:   "agent1",
			RoomID:    "sc-nonexistent-room",
			TriggerID: "sc-fail-trig",
			Content:   "into the void",
			Score:     1.0,
		})
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("Submit must not block")
	}

	time.Sleep(300 * time.Millisecond)
	for _, m := range scMustMsgs(t, mgr, ctx, roomID) {
		assert.NotEqual(t, "into the void", m.Content)
	}
}

func scMustMsgs(t *testing.T, mgr *engine.ChatRoomManager, ctx context.Context, roomID string) []*repository.Message {
	t.Helper()
	msgs, err := mgr.GetMessages(ctx, roomID, 50)
	require.NoError(t, err)
	return msgs
}
