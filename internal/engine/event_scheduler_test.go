package engine_test

import (
	"context"
	"fmt"
	"sync"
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

// mockAIProvider is a controllable mock AI provider for tests.
type mockAIProvider struct {
	mu        sync.Mutex
	response  string
	callCount int32
	err       error
	delay     time.Duration // artificial latency; if >0, sleeps or respects ctx
}

func newMockProvider(response string) *mockAIProvider {
	return &mockAIProvider{response: response}
}

func (m *mockAIProvider) Name() string                 { return "mock" }
func (m *mockAIProvider) Ping(_ context.Context) error { return nil }
func (m *mockAIProvider) QuerySync(ctx context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	atomic.AddInt32(&m.callCount, 1)
	m.mu.Lock()
	resp, err, d := m.response, m.err, m.delay
	m.mu.Unlock()

	// Simulate latency; honour context cancellation.
	if d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	if err != nil {
		return nil, err
	}
	return []provider.ProviderMessage{
		{
			Role: provider.RoleAssistant,
			Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: resp},
			},
		},
	}, nil
}
func (m *mockAIProvider) SupportsTools() bool { return false }
func (m *mockAIProvider) Close() error        { return nil }
func (m *mockAIProvider) CallCount() int      { return int(atomic.LoadInt32(&m.callCount)) }

func (m *mockAIProvider) SetError(err error) {
	m.mu.Lock()
	m.err = err
	m.mu.Unlock()
}

func (m *mockAIProvider) SetDelay(d time.Duration) {
	m.mu.Lock()
	m.delay = d
	m.mu.Unlock()
}

// setupEventSchedulerTest creates all dependencies for EventDrivenScheduler tests.
func setupEventSchedulerTest(t *testing.T) (
	*storage.DB,
	*repository.Corp,
	*engine.ChatRoomManager,
	*engine.TaskManager,
	*engine.AgentRegistry,
	*engine.EventBus,
) {
	t.Helper()
	db, corp := setupChatTestDB(t)
	eventBus := engine.NewEventBus()
	chatMgr := engine.NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		repository.NewAgentRepo(db.DB),
		eventBus,
		corp.ID,
	)
	taskRepo := repository.NewTaskRepo(db.DB)
	artifactRepo := repository.NewArtifactRepo(db.DB)
	taskMgr := engine.NewTaskManager(taskRepo, artifactRepo, chatMgr, eventBus, corp.ID)
	registry := engine.NewAgentRegistry()
	return db, corp, chatMgr, taskMgr, registry, eventBus
}

// registerMockAgent creates an agent in DB, creates a Runtime with a mock provider, and registers it.
func registerMockAgent(t *testing.T, db *storage.DB, corpID, name, role, level string, registry *engine.AgentRegistry, response string) (*repository.Agent, *mockAIProvider) {
	t.Helper()
	ag := createTestAgent(t, db, corpID, name, role, level)
	prov := newMockProvider(response)
	rt := agent.NewRuntime(agent.Profile{
		ID:    ag.ID,
		Name:  name,
		Role:  role,
		Level: agent.OrgLevel(level),
	}, prov, nil)
	require.NoError(t, registry.Register(rt))
	return ag, prov
}

// --- NewEventDrivenScheduler tests ---

func TestNewEventDrivenScheduler(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler("room-1", cfg, chatMgr, taskMgr, registry, eventBus)

	assert.NotNil(t, sched)
	assert.Equal(t, 0, sched.TurnCount())
}

func TestDefaultEventDrivenConfig(t *testing.T) {
	cfg := engine.DefaultEventDrivenConfig()
	assert.Equal(t, 50, cfg.MaxTurns)
	assert.Equal(t, 20, cfg.ContextLimit)
	assert.NotNil(t, cfg.PlanningStrategy)
	assert.Equal(t, 120*time.Second, cfg.ThinkTimeout)
	assert.Equal(t, 30*time.Minute, cfg.IdleTimeout)
}

// --- Start/Stop lifecycle ---

func TestEventDrivenScheduler_StartStop(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler("room-1", cfg, chatMgr, taskMgr, registry, eventBus)

	ctx := context.Background()
	sched.Start(ctx)

	// After Start, event bus should have subscribers for the 5 event types
	assert.Greater(t, eventBus.SubscriberCount(engine.EventRoomMessage), 0)
	assert.Greater(t, eventBus.SubscriberCount(engine.EventTaskAssigned), 0)
	assert.Greater(t, eventBus.SubscriberCount(engine.EventTaskDepResolved), 0)
	assert.Greater(t, eventBus.SubscriberCount(engine.EventAgentWorkDone), 0)
	assert.Greater(t, eventBus.SubscriberCount(engine.EventRoomPhaseChanged), 0)

	sched.Stop()

	// After Stop, subscriptions should be removed
	assert.Equal(t, 0, eventBus.SubscriberCount(engine.EventRoomMessage))
	assert.Equal(t, 0, eventBus.SubscriberCount(engine.EventTaskAssigned))
	assert.Equal(t, 0, eventBus.SubscriberCount(engine.EventTaskDepResolved))
	assert.Equal(t, 0, eventBus.SubscriberCount(engine.EventAgentWorkDone))
	assert.Equal(t, 0, eventBus.SubscriberCount(engine.EventRoomPhaseChanged))
}

func TestEventDrivenScheduler_DoneChannel(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler("room-1", cfg, chatMgr, taskMgr, registry, eventBus)

	doneCh := sched.Done()
	assert.NotNil(t, doneCh)

	ctx := context.Background()
	sched.Start(ctx)
	sched.Stop()

	// Done channel should be closed after Stop
	select {
	case <-doneCh:
		// expected
	case <-time.After(time.Second):
		t.Fatal("done channel not closed after Stop")
	}
}

// --- onRoomMessage in Planning phase ---

func TestEventDrivenScheduler_PlanningPhase_RoundRobin(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	// Register agents and add them to the room
	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "I'll plan this")
	ag2, prov2 := registerMockAgent(t, db, corp.ID, "Bob", "CTO", "VP", registry, "Sure, let me help")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag2.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Room is in planning phase by default. Send a human message.
	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "Let's discuss the project plan", repository.MessageTypeText)
	require.NoError(t, err)

	// Wait for async agent invocation
	time.Sleep(500 * time.Millisecond)

	// At least one agent should have been called
	totalCalls := prov1.CallCount() + prov2.CallCount()
	assert.Greater(t, totalCalls, 0, "at least one agent should respond in planning phase")
}

// --- onRoomMessage ignores system messages ---

func TestEventDrivenScheduler_IgnoresSystemMessages(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Publish a system message event directly
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: "system", Content: "Agent joined", Type: "system"},
	})

	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 0, prov1.CallCount(), "system messages should not trigger agent invocation")
}

// --- onRoomMessage ignores different rooms ---

func TestEventDrivenScheduler_IgnoresOtherRooms(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Publish a message for a different room
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: "other-room",
		Data:   &repository.Message{SenderID: "human", Content: "Hello", Type: "text"},
	})

	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 0, prov1.CallCount(), "should not react to messages from other rooms")
}

// --- onRoomMessage in Execution phase (mentions only) ---

func TestEventDrivenScheduler_ExecutionPhase_MentionTrigger(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "Got it")
	ag2, prov2 := registerMockAgent(t, db, corp.ID, "Bob", "CTO", "VP", registry, "Working on it")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag2.ID))

	// Move to execution phase
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Agent message mentioning Bob → only Bob should respond
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: ag1.ID, Content: "Hey @Bob can you check this?", Type: "text"},
	})

	time.Sleep(500 * time.Millisecond)

	assert.Equal(t, 0, prov1.CallCount(), "Alice should not be invoked (not mentioned)")
	assert.Greater(t, prov2.CallCount(), 0, "Bob should be invoked (mentioned)")
}

func TestEventDrivenScheduler_ExecutionPhase_HumanMessage(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "Yes sir")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Human message in execution phase should still trigger an agent
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: "user", Content: "Status update?", Type: "text"},
	})

	time.Sleep(500 * time.Millisecond)
	assert.Greater(t, prov1.CallCount(), 0, "agent should respond to human message in execution phase")
}

// --- onTaskAssigned ---

func TestEventDrivenScheduler_TaskAssigned_InExecution(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "SWE", "IC", registry, "Task done!")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	// Create a task with the room
	task, err := taskMgr.CreateTask(ctx, "Build API", "REST endpoints", "human", 2, false)
	require.NoError(t, err)

	// Move to execution
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Assign task (this sets task.RoomID and publishes EventTaskAssigned)
	// First manually set room_id on the task
	taskRepo := repository.NewTaskRepo(db.DB)
	require.NoError(t, taskRepo.UpdateRoomID(ctx, task.ID, room.ID))
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, ag1.ID))

	time.Sleep(800 * time.Millisecond)

	// Agent should have been triggered to work
	assert.Greater(t, prov1.CallCount(), 0, "agent should be triggered when task is assigned in execution phase")
}

func TestEventDrivenScheduler_TaskAssigned_InPlanning_NoWork(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "SWE", "IC", registry, "Task done!")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	task, err := taskMgr.CreateTask(ctx, "Build API", "REST endpoints", "human", 2, false)
	require.NoError(t, err)

	// Room stays in planning phase (default)
	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	taskRepo := repository.NewTaskRepo(db.DB)
	require.NoError(t, taskRepo.UpdateRoomID(ctx, task.ID, room.ID))
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, ag1.ID))

	time.Sleep(300 * time.Millisecond)

	// In planning phase, task assignment should NOT trigger work
	assert.Equal(t, 0, prov1.CallCount(), "task assignment in planning phase should not trigger agent work")
}

// --- onAgentWorkDone ---

func TestEventDrivenScheduler_AgentWorkDone_PostsReport(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, _ := registerMockAgent(t, db, corp.ID, "Alice", "SWE", "IC", registry, "")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	initialTurns := sched.TurnCount()

	// Simulate agent work completion
	eventBus.Publish(engine.Event{
		Type:   engine.EventAgentWorkDone,
		RoomID: room.ID,
		Data:   map[string]string{"agent_id": ag1.ID, "report": "I completed the API endpoints"},
	})

	time.Sleep(200 * time.Millisecond)

	// Turn count should have incremented
	assert.Equal(t, initialTurns+1, sched.TurnCount())

	// Message should have been posted to the room
	msgs, err := chatMgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)

	found := false
	for _, m := range msgs {
		if m.SenderID == ag1.ID && m.Content == "I completed the API endpoints" {
			found = true
			break
		}
	}
	assert.True(t, found, "work report should be posted as a room message")
}

func TestEventDrivenScheduler_AgentWorkDone_IgnoresOtherRoom(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	initialTurns := sched.TurnCount()

	// Work done event for a different room
	eventBus.Publish(engine.Event{
		Type:   engine.EventAgentWorkDone,
		RoomID: "other-room",
		Data:   map[string]string{"agent_id": "a1", "report": "done"},
	})

	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, initialTurns, sched.TurnCount(), "should not increment turn count for other room events")
}

func TestEventDrivenScheduler_AgentWorkDone_IgnoresEmptyReport(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	initialTurns := sched.TurnCount()

	// Work done event with empty report
	eventBus.Publish(engine.Event{
		Type:   engine.EventAgentWorkDone,
		RoomID: room.ID,
		Data:   map[string]string{"agent_id": "a1", "report": ""},
	})

	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, initialTurns, sched.TurnCount(), "should not post empty report")
}

// --- onPhaseChanged ---

func TestEventDrivenScheduler_PhaseChanged_ToExecution_TriggersAgents(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "SWE", "IC", registry, "Working...")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	// Create and assign a task in the room
	task, err := taskMgr.CreateTask(ctx, "Build API", "REST endpoints", "human", 2, false)
	require.NoError(t, err)
	taskRepo := repository.NewTaskRepo(db.DB)
	require.NoError(t, taskRepo.UpdateRoomID(ctx, task.ID, room.ID))
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, ag1.ID))

	// Reset call count after assignment (which may trigger in planning phase)
	time.Sleep(100 * time.Millisecond)
	initialCalls := prov1.CallCount()

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Transition to execution phase (this publishes EventRoomPhaseChanged)
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))

	time.Sleep(800 * time.Millisecond)

	// Agent should have been triggered to work on their assigned task
	assert.Greater(t, prov1.CallCount(), initialCalls, "agents with tasks should be triggered when entering execution phase")
}

func TestEventDrivenScheduler_PhaseChanged_ToPlanning_NoTrigger(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "SWE", "IC", registry, "Planning...")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	// First go to execution, then back to planning
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	initialCalls := prov1.CallCount()

	// Go back to planning
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhasePlanning))

	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, initialCalls, prov1.CallCount(), "switching to planning should not auto-trigger agents")
}

// --- onDependencyResolved ---

func TestEventDrivenScheduler_DependencyResolved(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "SWE", "IC", registry, "Dependency resolved, starting!")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	// Create and assign a task
	task, err := taskMgr.CreateTask(ctx, "Build Frontend", "React UI", "human", 2, false)
	require.NoError(t, err)
	taskRepo := repository.NewTaskRepo(db.DB)
	require.NoError(t, taskRepo.UpdateRoomID(ctx, task.ID, room.ID))
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	initialCalls := prov1.CallCount()

	// Simulate dependency resolved event
	eventBus.Publish(engine.Event{
		Type:   engine.EventTaskDepResolved,
		RoomID: room.ID,
		Data:   map[string]string{"task_id": task.ID, "agent_id": ag1.ID},
	})

	time.Sleep(500 * time.Millisecond)
	assert.Greater(t, prov1.CallCount(), initialCalls, "agent should be triggered when dependency is resolved")
}

func TestEventDrivenScheduler_DependencyResolved_IgnoresOtherRoom(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	_, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "SWE", "IC", registry, "response")

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{
		Type:   engine.EventTaskDepResolved,
		RoomID: "other-room",
		Data:   map[string]string{"agent_id": "a1"},
	})

	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 0, prov1.CallCount())
}

// --- Max turns termination ---

func TestEventDrivenScheduler_MaxTurnsTermination(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, _ := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.MaxTurns = 2
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)

	var convDone atomic.Int32
	eventBus.Subscribe(engine.EventConversationDone, func(e engine.Event) {
		if e.RoomID == room.ID {
			convDone.Add(1)
		}
	})

	sched.Start(ctx)
	defer sched.Stop()

	// Send messages to trigger turns
	for i := 0; i < 4; i++ {
		eventBus.Publish(engine.Event{
			Type:   engine.EventRoomMessage,
			RoomID: room.ID,
			Data:   &repository.Message{SenderID: "human", Content: "message", Type: "text"},
		})
		time.Sleep(300 * time.Millisecond)
	}

	time.Sleep(500 * time.Millisecond)

	// Should have detected max turns
	assert.GreaterOrEqual(t, sched.TurnCount(), 2)
}

// --- TurnCount tracking ---

func TestEventDrivenScheduler_TurnCount_Increments(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, _ := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	assert.Equal(t, 0, sched.TurnCount())

	// Trigger a planning phase message
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: "human", Content: "Hello team", Type: "text"},
	})

	time.Sleep(500 * time.Millisecond)

	// Turn count should have incremented from the agent's response
	assert.Greater(t, sched.TurnCount(), 0, "turn count should increase after agent invocation")
}

// --- Review phase ---

func TestEventDrivenScheduler_ReviewPhase_HumanMessage(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "Review looks good")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	// Move to execution, then review
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseReview))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Human message in review phase
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: "user", Content: "Is this ready?", Type: "text"},
	})

	time.Sleep(500 * time.Millisecond)
	assert.Greater(t, prov1.CallCount(), 0, "agent should respond to human in review phase")
}

func TestEventDrivenScheduler_ReviewPhase_MentionTrigger(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "Approved")
	ag2, prov2 := registerMockAgent(t, db, corp.ID, "Bob", "CTO", "VP", registry, "Let me check")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag2.ID))

	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseReview))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Agent message mentioning Alice in review
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: ag2.ID, Content: "@Alice please review", Type: "text"},
	})

	time.Sleep(500 * time.Millisecond)
	assert.Greater(t, prov1.CallCount(), 0, "Alice should be invoked when mentioned in review")
	assert.Equal(t, 0, prov2.CallCount(), "Bob should not be invoked (not mentioned)")
}

// --- Bad event data handling ---

func TestEventDrivenScheduler_BadEventData(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// All of these should not panic
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   "not a *Message", // wrong type
	})
	eventBus.Publish(engine.Event{
		Type:   engine.EventTaskAssigned,
		RoomID: room.ID,
		Data:   42, // wrong type
	})
	eventBus.Publish(engine.Event{
		Type:   engine.EventAgentWorkDone,
		RoomID: room.ID,
		Data:   nil, // nil
	})
	eventBus.Publish(engine.Event{
		Type:   engine.EventTaskDepResolved,
		RoomID: room.ID,
		Data:   "bad data",
	})
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomPhaseChanged,
		RoomID: room.ID,
		Data:   123,
	})

	time.Sleep(200 * time.Millisecond)

	// No panic means pass
	assert.Equal(t, 0, sched.TurnCount())
}

// --- Concurrent event handling ---

func TestEventDrivenScheduler_ConcurrentEvents(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, _ := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	cfg.MaxTurns = 100 // high limit
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)

	// Blast concurrent events
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			eventBus.Publish(engine.Event{
				Type:   engine.EventRoomMessage,
				RoomID: room.ID,
				Data: &repository.Message{
					SenderID: "human",
					Content:  "Concurrent message",
					Type:     "text",
				},
			})
		}()
	}
	wg.Wait()

	// Wait for goroutines to process, then stop scheduler BEFORE DB closes
	time.Sleep(2 * time.Second)
	sched.Stop()

	// Primary goal: no panics, no deadlocks under concurrent load.
	// Some events may succeed, some may fail due to goroutine timing — that's OK.
	// The test passing without panic/deadlock is the real assertion.
}

// --- Multiple schedulers for different rooms ---

func TestEventDrivenScheduler_MultipleRoomsIndependent(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room1, err := chatMgr.CreateRoom(ctx, "room1", "Room 1", "system")
	require.NoError(t, err)
	room2, err := chatMgr.CreateRoom(ctx, "room2", "Room 2", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "Room1 response")
	ag2, prov2 := registerMockAgent(t, db, corp.ID, "Bob", "CTO", "VP", registry, "Room2 response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room1.ID, ag1.ID))
	require.NoError(t, chatMgr.JoinRoom(ctx, room2.ID, ag2.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched1 := engine.NewEventDrivenScheduler(room1.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched2 := engine.NewEventDrivenScheduler(room2.ID, cfg, chatMgr, taskMgr, registry, eventBus)

	sched1.Start(ctx)
	sched2.Start(ctx)
	defer sched1.Stop()
	defer sched2.Stop()

	// Send message only to room1
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room1.ID,
		Data:   &repository.Message{SenderID: "human", Content: "Hello Room 1", Type: "text"},
	})

	time.Sleep(500 * time.Millisecond)

	// Only room1's agents should have responded
	assert.Greater(t, prov1.CallCount(), 0, "Room1 agent should respond")
	assert.Equal(t, 0, prov2.CallCount(), "Room2 agent should not respond to Room1 message")
}

// --- onAgentJoined tests ---

func TestEventDrivenScheduler_AgentJoined_PlanningPhase_Triggers(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "planning", "Planning room", "system")
	require.NoError(t, err)

	// Register agent first, but do NOT add to room yet
	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "Hello, I just joined!")

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	initialCalls := prov1.CallCount()

	// Now join the room — this publishes EventAgentJoinedRoom
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	// Wait for async agent invocation
	time.Sleep(500 * time.Millisecond)

	assert.Greater(t, prov1.CallCount(), initialCalls, "agent should be invoked after joining in planning phase")
}

func TestEventDrivenScheduler_AgentJoined_ExecutionPhase_NoTrigger(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "exec", "Execution room", "system")
	require.NoError(t, err)

	// Need at least one member to transition to execution
	agDummy, _ := registerMockAgent(t, db, corp.ID, "Dummy", "PM", "IC", registry, "ok")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, agDummy.ID))

	// Move to execution phase
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "I joined during execution")

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	initialCalls := prov1.CallCount()

	// Join during execution phase
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	time.Sleep(300 * time.Millisecond)

	assert.Equal(t, initialCalls, prov1.CallCount(), "agent should NOT be auto-invoked when joining in execution phase")
}

func TestEventDrivenScheduler_AgentJoined_ReviewPhase_NoTrigger(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "review", "Review room", "system")
	require.NoError(t, err)

	agDummy, _ := registerMockAgent(t, db, corp.ID, "Dummy", "PM", "IC", registry, "ok")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, agDummy.ID))

	// Move to execution, then review
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseReview))

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "I joined during review")

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	initialCalls := prov1.CallCount()

	// Join during review phase
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	time.Sleep(300 * time.Millisecond)

	assert.Equal(t, initialCalls, prov1.CallCount(), "agent should NOT be auto-invoked when joining in review phase")
}

func TestEventDrivenScheduler_AgentJoined_IgnoresOtherRooms(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "myroom", "My room", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "Hi")

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	initialCalls := prov1.CallCount()

	// Publish a join event for a different room
	eventBus.Publish(engine.Event{
		Type:    engine.EventAgentJoinedRoom,
		RoomID:  "other-room",
		AgentID: ag1.ID,
	})

	time.Sleep(200 * time.Millisecond)

	assert.Equal(t, initialCalls, prov1.CallCount(), "should not react to join events from other rooms")
}

func TestEventDrivenScheduler_AgentJoined_EmptyAgentID(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "myroom", "My room", "system")
	require.NoError(t, err)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Publish a join event with empty agent ID — should not panic
	eventBus.Publish(engine.Event{
		Type:    engine.EventAgentJoinedRoom,
		RoomID:  room.ID,
		AgentID: "",
	})

	time.Sleep(100 * time.Millisecond)
	// No assertion needed — just ensure no panic
}

func TestEventDrivenScheduler_SubscribesAgentJoined(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler("room-1", cfg, chatMgr, taskMgr, registry, eventBus)

	ctx := context.Background()
	sched.Start(ctx)

	// Should subscribe to EventAgentJoinedRoom
	assert.Greater(t, eventBus.SubscriberCount(engine.EventAgentJoinedRoom), 0,
		"scheduler should subscribe to EventAgentJoinedRoom")

	sched.Stop()

	// Should unsubscribe after stop
	assert.Equal(t, 0, eventBus.SubscriberCount(engine.EventAgentJoinedRoom),
		"subscription should be removed after stop")
}

// ===================================================================
// DM (1-on-1 private chat) scenario tests
// ===================================================================

func TestEventDrivenScheduler_DM_SingleAgent_UserMessage(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	// Create a DM-style room with purpose = "direct:<agentID>"
	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "Hello! How can I help?")
	room, err := chatMgr.CreateRoom(ctx, "", fmt.Sprintf("direct:%s", ag1.ID), "user")
	require.NoError(t, err)

	// DM room: only the agent is a member (user is not a "member" in DB)
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// User sends a DM — senderID is "user"
	_, err = chatMgr.SendMessage(ctx, room.ID, "user", "Hi Alice", repository.MessageTypeText)
	require.NoError(t, err)

	time.Sleep(500 * time.Millisecond)

	assert.Greater(t, prov1.CallCount(), 0, "agent should be invoked when user sends a DM")
}

func TestEventDrivenScheduler_DM_AgentReply_NoLoop(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "Hello!")
	room, err := chatMgr.CreateRoom(ctx, "", fmt.Sprintf("direct:%s", ag1.ID), "user")
	require.NoError(t, err)
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Agent sends a message (simulating the agent's own response)
	// This should NOT re-trigger the agent (would cause infinite loop)
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: ag1.ID, Content: "I have an update", Type: "text"},
	})

	time.Sleep(300 * time.Millisecond)

	assert.Equal(t, 0, prov1.CallCount(), "agent's own message should not re-trigger invocation in DM")
}

// ===================================================================
// Provider error / timeout → idle status recovery
// ===================================================================

func TestEventDrivenScheduler_ProviderError_AgentReturnsToIdle(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	// Make the provider always return an error
	prov1.SetError(fmt.Errorf("provider: service unavailable"))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Send a human message to trigger agent invocation
	_, err = chatMgr.SendMessage(ctx, room.ID, "user", "Hello", repository.MessageTypeText)
	require.NoError(t, err)

	time.Sleep(500 * time.Millisecond)

	// Even though provider failed, agent should be back to idle
	rt, ok := registry.Get(ag1.ID)
	require.True(t, ok)
	assert.Equal(t, agent.StatusIdle, rt.GetStatus(),
		"agent should return to idle after provider error")
}

func TestEventDrivenScheduler_ProviderTimeout_AgentReturnsToIdle(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	// Simulate a slow provider that exceeds the timeout
	prov1.SetDelay(3 * time.Second)

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 500 * time.Millisecond // very short timeout for test
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	_, err = chatMgr.SendMessage(ctx, room.ID, "user", "Hello", repository.MessageTypeText)
	require.NoError(t, err)

	// Wait enough for timeout to fire + cleanup
	time.Sleep(1500 * time.Millisecond)

	rt, ok := registry.Get(ag1.ID)
	require.True(t, ok)
	assert.Equal(t, agent.StatusIdle, rt.GetStatus(),
		"agent should return to idle after context timeout")
	assert.Equal(t, 1, prov1.CallCount(), "provider should have been called once")
}

// ===================================================================
// Busy-agent deduplication
// ===================================================================

func TestEventDrivenScheduler_BusyAgent_SkippedInPlanning(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	// Make provider slow so agent stays in "thinking" for a while
	prov1.SetDelay(2 * time.Second)

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// First message triggers invocation — agent starts thinking (slow provider)
	_, err = chatMgr.SendMessage(ctx, room.ID, "user", "First message", repository.MessageTypeText)
	require.NoError(t, err)

	// Wait a bit so agent is now "thinking"
	time.Sleep(200 * time.Millisecond)

	// Second message while agent is still thinking — should be skipped
	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: "user", Content: "Second message", Type: "text"},
	})

	// Wait for the slow provider to finish
	time.Sleep(3 * time.Second)

	// Agent should have been called only once (second invocation skipped)
	assert.Equal(t, 1, prov1.CallCount(),
		"agent should not be invoked twice concurrently; busy agent should be skipped")
}

// ===================================================================
// Status events published correctly
// ===================================================================

func TestEventDrivenScheduler_StatusEvents_ThinkingThenIdle(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, _ := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	// Collect status change events
	var statusMu sync.Mutex
	var statuses []string
	eventBus.Subscribe(engine.EventAgentStatusChange, func(e engine.Event) {
		if e.AgentID == ag1.ID {
			if s, ok := e.Data.(agent.AgentStatus); ok {
				statusMu.Lock()
				statuses = append(statuses, string(s))
				statusMu.Unlock()
			}
		}
	})

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	_, err = chatMgr.SendMessage(ctx, room.ID, "user", "Hello", repository.MessageTypeText)
	require.NoError(t, err)

	time.Sleep(500 * time.Millisecond)

	statusMu.Lock()
	defer statusMu.Unlock()

	// Should see: thinking → idle (and possibly "speaking" in between from Runtime)
	require.GreaterOrEqual(t, len(statuses), 2, "should have at least thinking + idle status events")
	assert.Equal(t, "thinking", statuses[0], "first status should be thinking")
	assert.Equal(t, "idle", statuses[len(statuses)-1], "last status should be idle")
}

func TestEventDrivenScheduler_StatusEvents_ErrorStillPublishesIdle(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "response")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag1.ID))

	prov1.SetError(fmt.Errorf("provider error"))

	var statusMu sync.Mutex
	var statuses []string
	eventBus.Subscribe(engine.EventAgentStatusChange, func(e engine.Event) {
		if e.AgentID == ag1.ID {
			if s, ok := e.Data.(agent.AgentStatus); ok {
				statusMu.Lock()
				statuses = append(statuses, string(s))
				statusMu.Unlock()
			}
		}
	})

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	_, err = chatMgr.SendMessage(ctx, room.ID, "user", "Hello", repository.MessageTypeText)
	require.NoError(t, err)

	time.Sleep(500 * time.Millisecond)

	statusMu.Lock()
	defer statusMu.Unlock()

	require.GreaterOrEqual(t, len(statuses), 2, "should have at least thinking + idle")
	assert.Equal(t, "thinking", statuses[0], "first status should be thinking")
	assert.Equal(t, "idle", statuses[len(statuses)-1], "last status should be idle even after error")
}

// =====================================================================
// Direct Message (DM / Private Chat) Tests
// =====================================================================

// TestEventDrivenScheduler_DM_UserMessageTriggersAgent verifies that in a DM
// room (purpose = "direct:{agentId}"), a user message triggers the agent to
// respond and the response is persisted to the room.
func TestEventDrivenScheduler_DM_UserMessageTriggersAgent(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	// Register a single agent with a known response
	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "Engineer", "IC", registry, "Hello! How can I help you?")

	// Create a DM room with purpose "direct:{agentId}" — same as frontend
	dmRoom, err := chatMgr.CreateRoom(ctx, "", fmt.Sprintf("direct:%s", ag1.ID), "user")
	require.NoError(t, err)
	require.NoError(t, chatMgr.JoinRoom(ctx, dmRoom.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(dmRoom.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// User sends a DM
	_, err = chatMgr.SendMessage(ctx, dmRoom.ID, "user", "Hi Alice, can you help me?", repository.MessageTypeText)
	require.NoError(t, err)

	// Wait for async agent invocation
	time.Sleep(800 * time.Millisecond)

	// Assert: agent provider was called
	assert.Greater(t, prov1.CallCount(), 0, "agent should be invoked for DM user message")

	// Assert: agent response is in room messages
	msgs, err := chatMgr.GetMessages(ctx, dmRoom.ID, 10)
	require.NoError(t, err)

	foundAgentResponse := false
	for _, m := range msgs {
		if m.SenderID == ag1.ID && m.Content == "Hello! How can I help you?" {
			foundAgentResponse = true
			break
		}
	}
	assert.True(t, foundAgentResponse, "agent response should be persisted in DM room messages")

	// Assert: turn count incremented
	assert.Equal(t, 1, sched.TurnCount(), "turn count should be 1 after one agent response")
}

// TestEventDrivenScheduler_DM_AgentResponseDoesNotRetrigger ensures that
// when an agent's response is posted back to the DM room, it does NOT cause
// the agent to be invoked again (avoiding infinite loops).
func TestEventDrivenScheduler_DM_AgentResponseDoesNotRetrigger(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "Engineer", "IC", registry, "Got it!")

	dmRoom, err := chatMgr.CreateRoom(ctx, "", fmt.Sprintf("direct:%s", ag1.ID), "user")
	require.NoError(t, err)
	require.NoError(t, chatMgr.JoinRoom(ctx, dmRoom.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(dmRoom.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// User sends first message
	_, err = chatMgr.SendMessage(ctx, dmRoom.ID, "user", "Hello", repository.MessageTypeText)
	require.NoError(t, err)

	// Wait for agent to process and respond (response triggers another EventRoomMessage)
	time.Sleep(800 * time.Millisecond)

	callsAfterFirstMsg := prov1.CallCount()
	assert.Equal(t, 1, callsAfterFirstMsg, "agent should be invoked exactly once for user message")

	// Wait extra time to see if agent self-triggers
	time.Sleep(500 * time.Millisecond)

	assert.Equal(t, callsAfterFirstMsg, prov1.CallCount(),
		"agent should NOT be re-triggered by its own response in DM")
}

// TestEventDrivenScheduler_DM_MultipleUserMessages verifies that multiple
// sequential user messages each trigger an agent response in a DM room.
func TestEventDrivenScheduler_DM_MultipleUserMessages(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	ag1, prov1 := registerMockAgent(t, db, corp.ID, "Alice", "Engineer", "IC", registry, "Acknowledged")

	dmRoom, err := chatMgr.CreateRoom(ctx, "", fmt.Sprintf("direct:%s", ag1.ID), "user")
	require.NoError(t, err)
	require.NoError(t, chatMgr.JoinRoom(ctx, dmRoom.ID, ag1.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(dmRoom.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Send first message and wait for response
	_, err = chatMgr.SendMessage(ctx, dmRoom.ID, "user", "First question", repository.MessageTypeText)
	require.NoError(t, err)
	time.Sleep(800 * time.Millisecond)
	assert.Equal(t, 1, prov1.CallCount(), "agent should respond to first message")

	// Send second message and wait for response
	_, err = chatMgr.SendMessage(ctx, dmRoom.ID, "user", "Second question", repository.MessageTypeText)
	require.NoError(t, err)
	time.Sleep(800 * time.Millisecond)
	assert.Equal(t, 2, prov1.CallCount(), "agent should respond to second message")

	// Verify total turns
	assert.Equal(t, 2, sched.TurnCount(), "should have 2 turns after 2 user messages")
}

// TestEventDrivenScheduler_DM_vs_GroupRoom_NoConflict verifies that a DM
// scheduler and a group room scheduler running concurrently do not interfere
// with each other — messages in one room don't trigger agents in the other.
func TestEventDrivenScheduler_DM_vs_GroupRoom_NoConflict(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	// DM agent
	agDM, provDM := registerMockAgent(t, db, corp.ID, "Alice", "Engineer", "IC", registry, "DM reply")
	// Group agent
	agGroup, provGroup := registerMockAgent(t, db, corp.ID, "Bob", "Designer", "IC", registry, "Group reply")

	// Create DM room
	dmRoom, err := chatMgr.CreateRoom(ctx, "", fmt.Sprintf("direct:%s", agDM.ID), "user")
	require.NoError(t, err)
	require.NoError(t, chatMgr.JoinRoom(ctx, dmRoom.ID, agDM.ID))

	// Create group room
	groupRoom, err := chatMgr.CreateRoom(ctx, "team-chat", "Team discussion", "user")
	require.NoError(t, err)
	require.NoError(t, chatMgr.JoinRoom(ctx, groupRoom.ID, agGroup.ID))

	// Start both schedulers
	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second

	dmSched := engine.NewEventDrivenScheduler(dmRoom.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	dmSched.Start(ctx)
	defer dmSched.Stop()

	groupSched := engine.NewEventDrivenScheduler(groupRoom.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	groupSched.Start(ctx)
	defer groupSched.Stop()

	// Send message only in DM room
	_, err = chatMgr.SendMessage(ctx, dmRoom.ID, "user", "DM message", repository.MessageTypeText)
	require.NoError(t, err)

	time.Sleep(800 * time.Millisecond)

	// DM agent should respond
	assert.Greater(t, provDM.CallCount(), 0, "DM agent should be invoked")
	// Group agent should NOT be triggered
	assert.Equal(t, 0, provGroup.CallCount(), "group agent should NOT be triggered by DM message")

	// Now send message in group room
	_, err = chatMgr.SendMessage(ctx, groupRoom.ID, "user", "Group message", repository.MessageTypeText)
	require.NoError(t, err)

	time.Sleep(800 * time.Millisecond)

	// Group agent should respond
	assert.Greater(t, provGroup.CallCount(), 0, "group agent should be invoked")
	// DM agent call count should not have increased
	assert.Equal(t, 1, provDM.CallCount(), "DM agent should NOT be triggered by group message")
}

// --- DSN_29 P0-B: streaming-branch tests ---
//
// These verify the StreamOutput-gated path in invokeAgent. When cfg.StreamOutput
// is true, the scheduler pre-allocates a message ID and publishes stream.delta /
// stream.end events so the frontend can render the reply token-by-token. When
// false, the synchronous Chat path runs and no stream events fire.

// TestEventDrivenScheduler_StreamOutputTrue_PublishesStreamEnd (DSN_29 P0-B)
// drives the streaming branch: a scheduler configured with StreamOutput=true
// must emit a stream.end event carrying the agent's reply after invokeAgent
// resolves. The mock provider does not implement StreamingProvider, so the
// runtime falls back to Chat→QuerySync and the streaming machinery delivers
// the full reply as a single delta — that is what the event_scheduler
// publishes stream.end for.
func TestEventDrivenScheduler_StreamOutputTrue_PublishesStreamEnd(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "stream-test", "Stream Test", "system")
	require.NoError(t, err)

	ag, _ := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "streaming reply")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	cfg.StreamOutput = true
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	var sawStreamEnd atomic.Bool
	var sawStreamDelta atomic.Bool
	var endEvent engine.Event
	var endEventMu sync.Mutex
	eventBus.Subscribe(engine.EventStreamEnd, func(e engine.Event) {
		if e.RoomID == room.ID && e.AgentID == ag.ID {
			// DSN_30: write endEvent under the mutex BEFORE releasing via
			// sawStreamEnd.Store. The test main goroutine polls
			// sawStreamEnd.Load() and only reads endEvent after seeing true,
			// so the mutex-locked write provides the happens-before edge that
			// the previous bare assignment (Store-then-assign) lacked — that
			// ordering was flagged by -race as a data race.
			endEventMu.Lock()
			endEvent = e
			endEventMu.Unlock()
			sawStreamEnd.Store(true)
		}
	})
	eventBus.Subscribe(engine.EventStreamDelta, func(e engine.Event) {
		if e.RoomID == room.ID && e.AgentID == ag.ID {
			sawStreamDelta.Store(true)
		}
	})

	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	require.Eventually(t, func() bool { return sawStreamEnd.Load() }, 3*time.Second, 50*time.Millisecond,
		"stream.end must fire after the streaming branch runs")
	assert.True(t, sawStreamDelta.Load(), "stream.delta must fire before stream.end")

	// Read endEvent under the same mutex that guards the handler's write.
	endEventMu.Lock()
	endData := endEvent.Data
	endEventMu.Unlock()
	data, ok := endData.(map[string]string)
	require.True(t, ok, "stream.end Data must be map[string]string")
	assert.NotEmpty(t, data["message_id"], "stream.end must carry the pre-allocated message ID")
	assert.Contains(t, data["content"], "streaming reply",
		"stream.end content must carry the final reply text")

	// The reply should also be persisted as a normal message.
	msgs, err := chatMgr.GetMessages(ctx, room.ID, 50)
	require.NoError(t, err)
	var hasReply bool
	for _, m := range msgs {
		if m.SenderID == ag.ID && m.Content == "streaming reply" {
			hasReply = true
		}
	}
	assert.True(t, hasReply, "streaming reply must be persisted via SendMessage")
}

// TestEventDrivenScheduler_StreamOutputFalse_NoStreamEvents (DSN_29 P0-B) is the
// sync-path counterpart: when StreamOutput is false (the corp disabled it),
// invokeAgent must use the synchronous Chat path and MUST NOT publish any
// stream.delta / stream.end events. The reply is still persisted normally.
func TestEventDrivenScheduler_StreamOutputFalse_NoStreamEvents(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sync-test", "Sync Test", "system")
	require.NoError(t, err)

	ag, _ := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "sync reply")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	cfg.StreamOutput = false
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	var streamEvents atomic.Int32
	eventBus.Subscribe(engine.EventStreamEnd, func(e engine.Event) {
		if e.RoomID == room.ID && e.AgentID == ag.ID {
			streamEvents.Add(1)
		}
	})
	eventBus.Subscribe(engine.EventStreamDelta, func(e engine.Event) {
		if e.RoomID == room.ID && e.AgentID == ag.ID {
			streamEvents.Add(1)
		}
	})

	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		msgs, _ := chatMgr.GetMessages(ctx, room.ID, 50)
		for _, m := range msgs {
			if m.SenderID == ag.ID && m.Content == "sync reply" {
				return true
			}
		}
		return false
	}, 3*time.Second, 50*time.Millisecond, "agent reply must be persisted on the sync path")

	// Give a brief grace period for any stray stream events.
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, int32(0), streamEvents.Load(),
		"sync path must not publish stream.delta / stream.end events")
}
