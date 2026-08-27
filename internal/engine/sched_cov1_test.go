package engine_test

// sched_cov1_test.go supplements statement coverage for the scheduler-related
// sources owned by this file family: scheduler.go (RoomScheduler loop),
// event_scheduler.go, scheduler_registry.go, strategy.go, mention.go and
// cross_room_context.go. All top-level identifiers declared here carry the
// "sc" prefix so they cannot collide with other test files in the package.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// shared sc-prefixed helpers
// ---------------------------------------------------------------------------

// scRetryProvider is a mock provider that invokes the per-call OnRetry
// callback (if the runtime injected one) before returning a fixed response.
// It lets tests drive the scheduler retry-callback bodies (DSN_30 §5.2.2)
// without depending on the real provider retry stack.
type scRetryProvider struct {
	response string
}

func (p *scRetryProvider) Name() string                 { return "sc-retry" }
func (p *scRetryProvider) Ping(_ context.Context) error { return nil }
func (p *scRetryProvider) SupportsTools() bool          { return false }
func (p *scRetryProvider) Close() error                 { return nil }
func (p *scRetryProvider) QuerySync(_ context.Context, _ string, opts *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	if opts != nil && opts.OnRetry != nil {
		opts.OnRetry(1, 3, errors.New("sc: rate limited"), true)
	}
	return []provider.ProviderMessage{{
		Role: provider.RoleAssistant,
		Content: []provider.ContentBlock{
			{Type: provider.ContentText, Text: p.response},
		},
	}}, nil
}

// scErrStrategy always fails speaker selection.
type scErrStrategy struct{}

func (scErrStrategy) NextSpeaker(_ context.Context, _ *repository.ChatRoom, _ []*repository.RoomMember, _ *repository.Message, _ *engine.AgentRegistry) (string, error) {
	return "", errors.New("sc: strategy boom")
}

// scEmptyStrategy always selects nobody ("", nil).
type scEmptyStrategy struct{}

func (scEmptyStrategy) NextSpeaker(_ context.Context, _ *repository.ChatRoom, _ []*repository.RoomMember, _ *repository.Message, _ *engine.AgentRegistry) (string, error) {
	return "", nil
}

// scDoneWatcher subscribes to EventConversationDone for a room and records
// the Data payload of the last event seen.
type scDoneWatcher struct {
	seen atomic.Value // string
}

func scWatchDone(bus *engine.EventBus, roomID string) *scDoneWatcher {
	w := &scDoneWatcher{}
	bus.Subscribe(engine.EventConversationDone, func(e engine.Event) {
		if e.RoomID == roomID {
			if s, ok := e.Data.(engine.TerminationReason); ok {
				w.seen.Store(string(s))
			}
		}
	})
	return w
}

func (w *scDoneWatcher) reason() string {
	if v, ok := w.seen.Load().(string); ok {
		return v
	}
	return ""
}

// scWaitClosed waits for ch to close within d.
func scWaitClosed(t *testing.T, ch <-chan struct{}, d time.Duration) bool {
	t.Helper()
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

// scDiscardLogger returns a logger writing to io.Discard for WithCorpLogger.
func scDiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// scFindMsg reports whether a message from sender with exactly content exists.
func scFindMsg(msgs []*repository.Message, sender, content string) bool {
	for _, m := range msgs {
		if m.SenderID == sender && m.Content == content {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// scheduler.go — RoomScheduler
// ---------------------------------------------------------------------------

// Full happy-path loop: one agent replies, max turns terminates the loop.
func TestScRoomScheduler_LoopRunsAndTerminatesOnMaxTurns(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-room", "SC Room", "system")
	require.NoError(t, err)
	ag, prov := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "sc full reply")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	w := scWatchDone(eventBus, room.ID)

	cfg := engine.DefaultConversationConfig()
	cfg.MaxTurns = 1
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewRoomScheduler(room.ID, cfg, chatMgr, registry, eventBus)
	sched.WithCorpLogger(scDiscardLogger())
	sched.SetMemoryManager(nil)

	sched.Start(ctx)
	defer sched.Stop()

	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "kickoff", repository.MessageTypeText)
	require.NoError(t, err)

	require.True(t, scWaitClosed(t, sched.Done(), 5*time.Second), "loop should exit after max turns")
	assert.Equal(t, 1, sched.TurnCount())
	assert.Equal(t, "max_turns", w.reason())

	msgs, err := chatMgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	assert.True(t, scFindMsg(msgs, ag.ID, "sc full reply"), "agent reply should be posted")
	assert.GreaterOrEqual(t, prov.CallCount(), 1)
}

// Every active member passing consecutively ends the conversation with
// TermAllPassed.
func TestScRoomScheduler_AllPassEndsConversation(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-pass", "SC Pass", "system")
	require.NoError(t, err)
	ag, _ := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "[PASS]")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	w := scWatchDone(eventBus, room.ID)

	var sawPassed atomic.Bool
	eventBus.Subscribe(engine.EventAgentPassed, func(e engine.Event) {
		if e.RoomID == room.ID {
			sawPassed.Store(true)
		}
	})

	cfg := engine.DefaultConversationConfig()
	cfg.MaxTurns = 10
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewRoomScheduler(room.ID, cfg, chatMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "discuss", repository.MessageTypeText)
	require.NoError(t, err)

	require.True(t, scWaitClosed(t, sched.Done(), 5*time.Second), "loop should exit when all agents pass")
	assert.Equal(t, "all_passed", w.reason())
	assert.True(t, sawPassed.Load(), "EventAgentPassed should fire for the passing agent")

	msgs, err := chatMgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	assert.False(t, scFindMsg(msgs, ag.ID, "[PASS]"), "[PASS] must not be persisted")
}

// Idle timeout with no traffic terminates the loop with TermNoMoreInput.
func TestScRoomScheduler_IdleTimeoutEndsLoop(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-idle", "SC Idle", "system")
	require.NoError(t, err)
	// A member is required so the loop reaches the no-messages wait instead
	// of exiting through the no-members branch.
	ag, _ := registerMockAgent(t, db, corp.ID, "IdleAlice", "SWE", "IC", registry, "unused")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	w := scWatchDone(eventBus, room.ID)

	cfg := engine.DefaultConversationConfig()
	cfg.IdleTimeout = 100 * time.Millisecond
	cfg.MaxTurns = 50
	sched := engine.NewRoomScheduler(room.ID, cfg, chatMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	require.True(t, scWaitClosed(t, sched.Done(), 5*time.Second), "idle timeout should stop the loop")
	assert.Equal(t, "no_more_input", w.reason())
}

// Muting every member makes the loop exit via the no-members branch.
func TestScRoomScheduler_MutedAgentsExcludedFromScheduling(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-mute", "SC Mute", "system")
	require.NoError(t, err)
	ag, _ := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "reply")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	cfg := engine.DefaultConversationConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewRoomScheduler(room.ID, cfg, chatMgr, registry, eventBus)

	// Pause/resume/mute state machine before the loop starts.
	require.False(t, sched.IsPaused())
	sched.Pause()
	require.True(t, sched.IsPaused())
	sched.Resume()
	require.False(t, sched.IsPaused())

	require.False(t, sched.IsMuted(ag.ID))
	sched.Mute(ag.ID)
	require.True(t, sched.IsMuted(ag.ID))

	sched.Start(ctx)
	defer sched.Stop()

	require.True(t, scWaitClosed(t, sched.Done(), 5*time.Second), "no active members should stop the loop")
	assert.Equal(t, 0, sched.TurnCount())

	sched.Unmute(ag.ID)
	assert.False(t, sched.IsMuted(ag.ID))
}

// A failing strategy is logged and retried; the loop keeps running until Stop.
func TestScRoomScheduler_StrategyErrorKeepsLoopAlive(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-strat-err", "SC Strat Err", "system")
	require.NoError(t, err)
	ag, _ := registerMockAgent(t, db, corp.ID, "StratAlice", "SWE", "IC", registry, "unused")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	cfg := engine.DefaultConversationConfig()
	cfg.Strategy = scErrStrategy{}
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewRoomScheduler(room.ID, cfg, chatMgr, registry, eventBus)
	sched.WithCorpLogger(scDiscardLogger())
	sched.Start(ctx)

	// The error branch sleeps 1s before retrying; give it time to run once.
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, 0, sched.TurnCount())
	sched.Stop()
	require.True(t, scWaitClosed(t, sched.Done(), time.Second), "Stop must close done")
}

// A strategy returning "" ends the conversation with TermNoMoreInput.
func TestScRoomScheduler_StrategyEmptyEndsConversation(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-strat-empty", "SC Strat Empty", "system")
	require.NoError(t, err)
	ag, _ := registerMockAgent(t, db, corp.ID, "EmptyAlice", "SWE", "IC", registry, "unused")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))
	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	w := scWatchDone(eventBus, room.ID)

	cfg := engine.DefaultConversationConfig()
	cfg.Strategy = scEmptyStrategy{}
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewRoomScheduler(room.ID, cfg, chatMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	require.True(t, scWaitClosed(t, sched.Done(), 5*time.Second), "empty selection should stop the loop")
	assert.Equal(t, "no_more_input", w.reason())
}

// A trailing system message makes the loop wait instead of invoking agents.
func TestScRoomScheduler_SystemTailMessageWaits(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-sys", "SC Sys", "system")
	require.NoError(t, err)
	ag, _ := registerMockAgent(t, db, corp.ID, "SysAlice", "SWE", "IC", registry, "unused")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))
	_, err = chatMgr.SendMessage(ctx, room.ID, "system", "Agent joined the room", repository.MessageTypeSystem)
	require.NoError(t, err)

	cfg := engine.DefaultConversationConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewRoomScheduler(room.ID, cfg, chatMgr, registry, eventBus)
	sched.Start(ctx)

	time.Sleep(700 * time.Millisecond) // loop sleeps 500ms on system tail message
	assert.Equal(t, 0, sched.TurnCount())
	sched.Stop()
}

// No messages at all: loop waits for the initial message until stopped.
func TestScRoomScheduler_NoMessagesWaits(t *testing.T) {
	db, corp, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-empty", "SC Empty", "system")
	require.NoError(t, err)
	ag, _ := registerMockAgent(t, db, corp.ID, "WaitAlice", "SWE", "IC", registry, "unused")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	cfg := engine.DefaultConversationConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewRoomScheduler(room.ID, cfg, chatMgr, registry, eventBus)
	sched.Start(ctx)

	time.Sleep(700 * time.Millisecond)
	assert.Equal(t, 0, sched.TurnCount())
	sched.Stop()
}

// A missing room stops the loop through the GetRoom error branch.
func TestScRoomScheduler_MissingRoomStopsLoop(t *testing.T) {
	_, _, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	cfg := engine.DefaultConversationConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewRoomScheduler("sc-ghost-room", cfg, chatMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	require.True(t, scWaitClosed(t, sched.Done(), 3*time.Second), "GetRoom failure should stop the loop")
}

// Bug-fix lock-in: Stop before Start must return immediately instead of
// blocking forever on the never-closed done channel.
func TestScRoomScheduler_StopBeforeStartReturnsImmediately(t *testing.T) {
	_, _, chatMgr, _, registry, eventBus := setupEventSchedulerTest(t)

	cfg := engine.DefaultConversationConfig()
	sched := engine.NewRoomScheduler("sc-unstarted", cfg, chatMgr, registry, eventBus)

	finished := make(chan struct{})
	go func() {
		sched.Stop()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop before Start must return immediately")
	}

	// Repeated Stop stays a no-op.
	sched.Stop()
	assert.NotNil(t, sched.Done())
}

// ---------------------------------------------------------------------------
// event_scheduler.go — EventDrivenScheduler
// ---------------------------------------------------------------------------

// Phase lookup failure for a nonexistent room must not panic.
func TestScEventScheduler_PhaseLookupErrorIsDropped(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler("sc-ghost-room", cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: "sc-ghost-room",
		Data:   &repository.Message{SenderID: "human", Content: "hi", Type: "text"},
	})

	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 0, sched.TurnCount())
}

// Planning-phase room without members logs and returns.
func TestScEventScheduler_PlanningNoMembersIsSkipped(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-nomember", "SC NoMember", "system")
	require.NoError(t, err)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: "human", Content: "anyone?", Type: "text"},
	})

	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 0, sched.TurnCount())
}

// A thinking agent is skipped in the planning fan-out.
func TestScEventScheduler_PlanningSkipsBusyAgent(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-busy", "SC Busy", "system")
	require.NoError(t, err)
	ag, prov := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "busy reply")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	rt, ok := registry.Get(ag.ID)
	require.True(t, ok)
	rt.SetStatus(agent.StatusThinking)

	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: "human", Content: "status?", Type: "text"},
	})

	time.Sleep(400 * time.Millisecond)
	assert.Equal(t, 0, prov.CallCount(), "busy agent must not be invoked")
	rt.SetStatus(agent.StatusIdle)
}

// Human messages in execution phase rely on the planning strategy; errors and
// empty selections are dropped silently.
func TestScEventScheduler_ExecutionHumanStrategyFailureDropped(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-exec-strat", "SC ExecStrat", "system")
	require.NoError(t, err)
	ag, prov := registerMockAgent(t, db, corp.ID, "Alice", "SWE", "IC", registry, "exec reply")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	cfg.PlanningStrategy = scErrStrategy{}
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: "human", Content: "go", Type: "text"},
	})
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, 0, prov.CallCount(), "strategy error must drop the trigger")
}

func TestScEventScheduler_ExecutionHumanStrategyEmptyDropped(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-exec-empty", "SC ExecEmpty", "system")
	require.NoError(t, err)
	ag, prov := registerMockAgent(t, db, corp.ID, "Alice", "SWE", "IC", registry, "exec reply")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	cfg.PlanningStrategy = scEmptyStrategy{}
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: "user", Content: "go", Type: "text"},
	})
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, 0, prov.CallCount(), "empty strategy result must drop the trigger")
}

// Execution-phase human message with no members returns early.
func TestScEventScheduler_ExecutionHumanNoMembersDropped(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-exec-nomem", "SC ExecNoMem", "system")
	require.NoError(t, err)
	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{
		Type:   engine.EventRoomMessage,
		RoomID: room.ID,
		Data:   &repository.Message{SenderID: "human", Content: "go", Type: "text"},
	})
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, 0, sched.TurnCount())
}

// Review-phase human messages: strategy failure / empty / no-members branches.
func TestScEventScheduler_ReviewHumanBranchesDropped(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	// Room with a member but a failing strategy.
	roomA, err := chatMgr.CreateRoom(ctx, "sc-rev-a", "SC Rev A", "system")
	require.NoError(t, err)
	ag, prov := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "review reply")
	require.NoError(t, chatMgr.JoinRoom(ctx, roomA.ID, ag.ID))
	require.NoError(t, chatMgr.TransitionPhase(ctx, roomA.ID, repository.RoomPhaseExecution))
	require.NoError(t, chatMgr.TransitionPhase(ctx, roomA.ID, repository.RoomPhaseReview))

	cfgA := engine.DefaultEventDrivenConfig()
	cfgA.ThinkTimeout = 5 * time.Second
	cfgA.PlanningStrategy = scErrStrategy{}
	schedA := engine.NewEventDrivenScheduler(roomA.ID, cfgA, chatMgr, taskMgr, registry, eventBus)
	schedA.Start(ctx)
	defer schedA.Stop()

	// Room with a member but a strategy that selects nobody.
	roomB, err := chatMgr.CreateRoom(ctx, "sc-rev-b", "SC Rev B", "system")
	require.NoError(t, err)
	require.NoError(t, chatMgr.JoinRoom(ctx, roomB.ID, ag.ID))
	require.NoError(t, chatMgr.TransitionPhase(ctx, roomB.ID, repository.RoomPhaseExecution))
	require.NoError(t, chatMgr.TransitionPhase(ctx, roomB.ID, repository.RoomPhaseReview))

	cfgB := engine.DefaultEventDrivenConfig()
	cfgB.ThinkTimeout = 5 * time.Second
	cfgB.PlanningStrategy = scEmptyStrategy{}
	schedB := engine.NewEventDrivenScheduler(roomB.ID, cfgB, chatMgr, taskMgr, registry, eventBus)
	schedB.Start(ctx)
	defer schedB.Stop()

	// Review room without any member.
	roomC, err := chatMgr.CreateRoom(ctx, "sc-rev-c", "SC Rev C", "system")
	require.NoError(t, err)
	require.NoError(t, chatMgr.TransitionPhase(ctx, roomC.ID, repository.RoomPhaseExecution))
	require.NoError(t, chatMgr.TransitionPhase(ctx, roomC.ID, repository.RoomPhaseReview))

	cfgC := engine.DefaultEventDrivenConfig()
	schedC := engine.NewEventDrivenScheduler(roomC.ID, cfgC, chatMgr, taskMgr, registry, eventBus)
	schedC.Start(ctx)
	defer schedC.Stop()

	for _, roomID := range []string{roomA.ID, roomB.ID, roomC.ID} {
		eventBus.Publish(engine.Event{
			Type:   engine.EventRoomMessage,
			RoomID: roomID,
			Data:   &repository.Message{SenderID: "user", Content: "ready?", Type: "text"},
		})
	}

	time.Sleep(400 * time.Millisecond)
	assert.Equal(t, 0, prov.CallCount(), "review-phase drops must not invoke the agent")
}

// Dependency resolution for an agent that exists only in the DB (no runtime)
// reaches triggerAgentWork's not-found branch and is dropped.
func TestScEventScheduler_DependencyResolvedUnregisteredAgent(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-dep", "SC Dep", "system")
	require.NoError(t, err)
	// DB-only agent (deliberately NOT registered in the runtime registry).
	dbAgent := createTestAgent(t, db, corp.ID, "Ghost", "SWE", "IC")

	task, err := taskMgr.CreateTask(ctx, "Ghost task", "work", "human", 2, "")
	require.NoError(t, err)
	taskRepo := repository.NewTaskRepo(db.DB)
	require.NoError(t, taskRepo.UpdateRoomID(ctx, task.ID, room.ID))
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, dbAgent.ID))

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{
		Type:   engine.EventTaskDepResolved,
		RoomID: room.ID,
		Data:   map[string]string{"task_id": task.ID, "agent_id": dbAgent.ID},
	})

	time.Sleep(300 * time.Millisecond)
	// No report should be posted (agent has no runtime).
	msgs, err := chatMgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	for _, m := range msgs {
		assert.NotEqual(t, dbAgent.ID, m.SenderID, "unregistered agent must not post a report")
	}
	assert.Equal(t, 0, sched.TurnCount())
}

// A failing WorkOnTask produces an error report posted back to the room.
func TestScEventScheduler_WorkFailurePostsErrorReport(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-workfail", "SC WorkFail", "system")
	require.NoError(t, err)
	ag, prov := registerMockAgent(t, db, corp.ID, "Alice", "SWE", "IC", registry, "unused")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))
	prov.SetError(errors.New("sc: work exploded"))

	task, err := taskMgr.CreateTask(ctx, "Broken task", "doomed work", "human", 2, room.ID)
	require.NoError(t, err)

	require.NoError(t, chatMgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, ag.ID))

	var found atomic.Bool
	require.Eventually(t, func() bool {
		msgs, err := chatMgr.GetMessages(ctx, room.ID, 20)
		if err != nil {
			return false
		}
		for _, m := range msgs {
			if m.SenderID == ag.ID && strings.Contains(m.Content, "I encountered an error") {
				found.Store(true)
			}
		}
		return found.Load()
	}, 5*time.Second, 100*time.Millisecond, "error report should be posted to the room")

	assert.GreaterOrEqual(t, sched.TurnCount(), 1, "work-done turn should be counted")
}

// The provider-level retry callback surfaces as EventAgentRetry via the
// scheduler-injected buildRetryCallback closure.
func TestScEventScheduler_RetryCallbackPublishesAgentRetry(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-retry", "SC Retry", "system")
	require.NoError(t, err)

	prov := &scRetryProvider{response: "after retry"}
	// registerMockAgent always uses the shared mock provider; build the
	// runtime manually so the scRetryProvider is used instead.
	ag := createTestAgent(t, db, corp.ID, "RetryAlice", "CEO", "CEO")
	rt := agent.NewRuntime(agent.Profile{ID: ag.ID, Name: "RetryAlice", Role: "CEO", Level: agent.OrgLevel("CEO")}, prov, nil)
	require.NoError(t, registry.Register(rt))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	var mu sync.Mutex
	var retries []engine.Event
	eventBus.Subscribe(engine.EventAgentRetry, func(e engine.Event) {
		if e.RoomID == room.ID {
			mu.Lock()
			retries = append(retries, e)
			mu.Unlock()
		}
	})

	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "trigger retry", repository.MessageTypeText)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(retries) > 0
	}, 5*time.Second, 50*time.Millisecond, "agent.retry event must be published")

	mu.Lock()
	defer mu.Unlock()
	data, ok := retries[0].Data.(map[string]any)
	require.True(t, ok, "agent.retry Data must be map[string]any")
	assert.NotEmpty(t, data["message_id"])
	assert.EqualValues(t, 1, data["attempt"])
	assert.EqualValues(t, 3, data["max_attempts"])
	assert.Equal(t, true, data["will_retry"])
}

// DM bare-[PASS] with streaming on: stream.end("") is emitted, nothing posted.
func TestScEventScheduler_DMBarePassStreamEnd(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	ag, _ := registerMockAgent(t, db, corp.ID, "Alice", "ENG", "IC", registry, "[PASS]")
	room, err := chatMgr.CreateRoom(ctx, "", "direct:"+ag.ID, "user")
	require.NoError(t, err)
	require.NoError(t, chatMgr.SetRoomType(ctx, room.ID, repository.RoomTypeDirect))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	cfg.StreamOutput = true
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	var ends atomic.Int32
	eventBus.Subscribe(engine.EventStreamEnd, func(e engine.Event) {
		if e.RoomID == room.ID && e.AgentID == ag.ID {
			ends.Add(1)
		}
	})

	_, err = chatMgr.SendMessage(ctx, room.ID, "user", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	require.Eventually(t, func() bool { return ends.Load() > 0 }, 5*time.Second, 50*time.Millisecond,
		"bare PASS in DM must emit an empty stream.end")

	msgs, err := chatMgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	for _, m := range msgs {
		assert.NotEqual(t, ag.ID, m.SenderID, "no agent message should be persisted for bare PASS")
	}
}

// DM "[PASS]. …" is stripped to the remaining content and posted (sync path).
func TestScEventScheduler_DMPassPrefixStrippedSync(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	ag, _ := registerMockAgent(t, db, corp.ID, "Alice", "ENG", "IC", registry, "[PASS]. still answering")
	room, err := chatMgr.CreateRoom(ctx, "", "direct:"+ag.ID, "user")
	require.NoError(t, err)
	require.NoError(t, chatMgr.SetRoomType(ctx, room.ID, repository.RoomTypeDirect))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	cfg.StreamOutput = false
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	_, err = chatMgr.SendMessage(ctx, room.ID, "user", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		msgs, _ := chatMgr.GetMessages(ctx, room.ID, 10)
		return scFindMsg(msgs, ag.ID, ". still answering") || scFindMsg(msgs, ag.ID, "still answering")
	}, 5*time.Second, 50*time.Millisecond, "stripped DM reply should be posted")

	rt, ok := registry.Get(ag.ID)
	require.True(t, ok)
	assert.Equal(t, agent.StatusIdle, rt.GetStatus())
}

// Group-room PASS with streaming emits EventAgentPassed + empty stream.end.
func TestScEventScheduler_GroupPassStreamEnd(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "sc-gpass", "SC GPass", "system")
	require.NoError(t, err)
	ag, _ := registerMockAgent(t, db, corp.ID, "Alice", "CEO", "CEO", registry, "[PASS]")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	cfg := engine.DefaultEventDrivenConfig()
	cfg.ThinkTimeout = 5 * time.Second
	cfg.StreamOutput = true
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	var passed atomic.Int32
	var ends atomic.Int32
	eventBus.Subscribe(engine.EventAgentPassed, func(e engine.Event) {
		if e.RoomID == room.ID {
			passed.Add(1)
		}
	})
	eventBus.Subscribe(engine.EventStreamEnd, func(e engine.Event) {
		if e.RoomID == room.ID && e.AgentID == ag.ID {
			ends.Add(1)
		}
	})

	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	require.Eventually(t, func() bool { return passed.Load() > 0 && ends.Load() > 0 }, 5*time.Second, 50*time.Millisecond,
		"group PASS must publish EventAgentPassed and an empty stream.end")

	msgs, err := chatMgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	assert.False(t, scFindMsg(msgs, ag.ID, "[PASS]"), "PASS must not persist in group rooms")
}

// Agent-join in a nonexistent room: phase lookup fails, handler returns.
func TestScEventScheduler_AgentJoinedPhaseErrorDropped(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler("sc-join-ghost", cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	eventBus.Publish(engine.Event{
		Type:    engine.EventAgentJoinedRoom,
		RoomID:  "sc-join-ghost",
		AgentID: "someone",
	})

	time.Sleep(150 * time.Millisecond)
	assert.Equal(t, 0, sched.TurnCount())
}

// ---------------------------------------------------------------------------
// scheduler_registry.go — StopRoom across all four families
// ---------------------------------------------------------------------------

func TestScSchedulerRegistry_StopRoomStopsAllFamilies(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()
	room, err := chatMgr.CreateRoom(ctx, "sc-reg", "SC Reg", "system")
	require.NoError(t, err)

	edCfg := engine.DefaultEventDrivenConfig()
	ed := engine.NewEventDrivenScheduler(room.ID, edCfg, chatMgr, taskMgr, registry, eventBus)
	ed.Start(ctx)

	ac := engine.NewAutoChatScheduler(room.ID, engine.AutoChatConfig{}, chatMgr, registry, eventBus, nil, nil, nil, nil, nil)
	ac.Start(ctx)

	orch, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:   room.ID,
		Mode:     engine.ModeSequential,
		ChatMgr:  chatMgr,
		Registry: registry,
		EventBus: eventBus,
		MaxTurns: 1,
	})
	require.NoError(t, err)

	roomCfg := engine.DefaultConversationConfig()
	rs := engine.NewRoomScheduler(room.ID, roomCfg, chatMgr, registry, eventBus)
	rs.Start(ctx)

	r := engine.NewSchedulerRegistry()
	r.RegisterRoom(room.ID, rs)
	r.RegisterEventDriven(room.ID, ed)
	r.RegisterAutoChat(room.ID, ac)
	r.RegisterOrchestration(room.ID, orch)
	require.True(t, r.IsRunning(room.ID))

	r.StopRoom(room.ID)
	require.False(t, r.IsRunning(room.ID), "StopRoom must clear every family")

	// Stopping an unknown room is a no-op.
	r.StopRoom("sc-reg")
	assert.False(t, r.IsRunning("sc-unknown"))
}

// ---------------------------------------------------------------------------
// strategy.go
// ---------------------------------------------------------------------------

func TestScRoleMatchStrategy_SelectsBestAndFallsBack(t *testing.T) {
	registry := engine.NewAgentRegistry()
	rtA := agent.NewRuntime(agent.Profile{ID: "a", Name: "Alice", Role: "backend engineer"}, nil, nil)
	rtB := agent.NewRuntime(agent.Profile{ID: "b", Name: "Bob", Role: "designer", Personality: agent.PersonalityConfig{Persona: "ui and ux"}}, nil, nil)
	require.NoError(t, registry.Register(rtA))
	require.NoError(t, registry.Register(rtB))

	s := &engine.RoleMatchStrategy{}
	members := []*repository.RoomMember{{AgentID: "a"}, {AgentID: "b"}, {AgentID: "ghost"}}

	// Role keywords pick Alice.
	next, err := s.NextSpeaker(context.Background(), nil, members, &repository.Message{SenderID: "human", Content: "please fix the backend service"}, registry)
	require.NoError(t, err)
	assert.Equal(t, "a", next)

	// Human sender keeps every member a candidate (sender not a member).
	// Ghost is not registered → skipped; when nobody scores, the round-robin
	// fallback picks the first candidate.
	onlyGhost := []*repository.RoomMember{{AgentID: "ghost"}}
	next, err = s.NextSpeaker(context.Background(), nil, onlyGhost, &repository.Message{SenderID: "human", Content: "nothing matches"}, registry)
	require.NoError(t, err)
	assert.Equal(t, "ghost", next)

	// No candidates at all (sender is the only member) → "".
	next, err = s.NextSpeaker(context.Background(), nil, []*repository.RoomMember{{AgentID: "a"}}, &repository.Message{SenderID: "a", Content: "hello"}, registry)
	require.NoError(t, err)
	assert.Empty(t, next)
}

func TestScLoadBalanceStrategy_NilTaskManager(t *testing.T) {
	s := engine.NewLoadBalanceStrategy(nil)
	members := []*repository.RoomMember{{AgentID: "a"}, {AgentID: "b"}}
	next, err := s.NextSpeaker(context.Background(), nil, members, &repository.Message{SenderID: "human", Content: "hi"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "a", next)

	next, err = s.NextSpeaker(context.Background(), nil, nil, &repository.Message{SenderID: "human", Content: "hi"}, nil)
	require.NoError(t, err)
	assert.Empty(t, next)
}

func TestScActivityWeightedStrategy_PrefersSilentAgents(t *testing.T) {
	registry := engine.NewAgentRegistry()
	require.NoError(t, registry.Register(agent.NewRuntime(agent.Profile{ID: "a", Name: "A"}, nil, nil)))
	require.NoError(t, registry.Register(agent.NewRuntime(agent.Profile{ID: "b", Name: "B"}, nil, nil)))

	s := engine.NewActivityWeightedStrategy()
	members := []*repository.RoomMember{{AgentID: "a"}, {AgentID: "b"}}

	// Nobody has spoken: first candidate wins.
	next, err := s.NextSpeaker(context.Background(), nil, members, &repository.Message{SenderID: "human", Content: "go"}, registry)
	require.NoError(t, err)
	assert.Equal(t, "a", next)

	// "a" just spoke (recorded by the strategy): only "b" is a candidate and
	// has never spoken → "b".
	next, err = s.NextSpeaker(context.Background(), nil, members, &repository.Message{SenderID: "a", Content: "done"}, registry)
	require.NoError(t, err)
	assert.Equal(t, "b", next)

	// Being selected does not count as having spoken: "b" still wins.
	next, err = s.NextSpeaker(context.Background(), nil, members, &repository.Message{SenderID: "human", Content: "again"}, registry)
	require.NoError(t, err)
	assert.Equal(t, "b", next)

	// "b" spoke too → both have history → the earlier speaker ("a") wins.
	next, err = s.NextSpeaker(context.Background(), nil, members, &repository.Message{SenderID: "b", Content: "me too"}, registry)
	require.NoError(t, err)
	assert.Equal(t, "a", next)

	// No candidates (sender is the only member, non-human).
	next, err = s.NextSpeaker(context.Background(), nil, []*repository.RoomMember{{AgentID: "a"}}, &repository.Message{SenderID: "a", Content: "me"}, registry)
	require.NoError(t, err)
	assert.Empty(t, next)
}

// nonSenderCandidates: human sender refills candidates; "system" is filtered.
func TestScStrategies_SystemMemberFilteredForHumanSender(t *testing.T) {
	registry := engine.NewAgentRegistry()
	require.NoError(t, registry.Register(agent.NewRuntime(agent.Profile{ID: "a", Name: "A", Role: "dev"}, nil, nil)))

	s := &engine.RoleMatchStrategy{}
	members := []*repository.RoomMember{{AgentID: "system"}, {AgentID: "a"}}
	next, err := s.NextSpeaker(context.Background(), nil, members, &repository.Message{SenderID: "human", Content: "dev work please"}, registry)
	require.NoError(t, err)
	assert.Equal(t, "a", next)
}

// ---------------------------------------------------------------------------
// mention.go
// ---------------------------------------------------------------------------

func TestScMention_FirstNameAmbiguityAndBlankNames(t *testing.T) {
	registry := engine.NewAgentRegistry()
	bobWu := agent.NewRuntime(agent.Profile{ID: "wu", Name: "Bob Wu"}, nil, nil)
	bobSmith := agent.NewRuntime(agent.Profile{ID: "smith", Name: "Bob Smith"}, nil, nil)
	blank := agent.NewRuntime(agent.Profile{ID: "nobody", Name: "   "}, nil, nil)
	carol := agent.NewRuntime(agent.Profile{ID: "carol", Name: "Carol Ng", Aliases: []string{"cz"}}, nil, nil)
	require.NoError(t, registry.Register(bobWu))
	require.NoError(t, registry.Register(bobSmith))
	require.NoError(t, registry.Register(blank))
	require.NoError(t, registry.Register(carol))

	// Ambiguous first name ("Bob" x2) resolves to nobody.
	assert.Empty(t, engine.MentionIDs(engine.ExtractMentions("hey @bob", registry)))

	// Unique first name resolves; blank-name agents are skipped inside the
	// first-name lookup.
	got := engine.MentionIDs(engine.ExtractMentions("hey @carol and @blank", registry))
	assert.Equal(t, []string{"carol"}, got)

	// Unique alias resolves; duplicated alias does not.
	got = engine.MentionIDs(engine.ExtractMentions("ping @cz", registry))
	assert.Equal(t, []string{"carol"}, got)
	assert.Empty(t, engine.MentionIDs(engine.ExtractMentions("ping @bob", registry)))

	// Full name + agent-id literal.
	got = engine.MentionIDs(engine.ExtractMentions("ping @Bob_Wu @wu", registry))
	assert.Equal(t, []string{"wu"}, got)

	// High-fidelity mention (agent-id literal) suppresses the first-name layer.
	got = engine.MentionIDs(engine.ExtractMentions("@wu also cc @bob", registry))
	assert.Equal(t, []string{"wu"}, got)

	// Nil registry / empty registry short-circuit.
	assert.Nil(t, engine.ExtractMentions("hi @bob", nil))
	assert.Nil(t, engine.ExtractMentions("hi @bob", engine.NewAgentRegistry()))
}

func TestScContainsNameFallback_WordBoundaries(t *testing.T) {
	assert.False(t, engine.ContainsNameFallback("BobSmith is here", "Bob"))
	assert.False(t, engine.ContainsNameFallback("BobWu joined", "Bob Wu"))
	assert.True(t, engine.ContainsNameFallback("hey bob can you check", "bob"))
	assert.True(t, engine.ContainsNameFallback("BOB please", "Bob"))
	assert.False(t, engine.ContainsNameFallback("nothing here", ""))
}

// ---------------------------------------------------------------------------
// cross_room_context.go
// ---------------------------------------------------------------------------

func TestScCrossRoomContext_NonexistentCurrentRoom(t *testing.T) {
	eng, memMgr, cleanup := setupCrossRoomTest(t)
	defer cleanup()
	ctx := context.Background()

	agentRepo := repository.NewAgentRepo(eng.DB)
	agentRec := &repository.Agent{CorpID: eng.CorpID(), Name: "Cara", Role: "Eng", Level: "IC", Provider: "t", Status: "idle", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, agentRec))

	roomA, err := eng.ChatRoomManager.CreateRoom(ctx, "sc-crc-a", "api design", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, roomA.ID, agentRec.ID))

	_, err = memMgr.Store(ctx, agentRec.ID, memory.ScopeAgent, "decision",
		"Use REST over gRPC for the public API.", 0.8, nil)
	require.NoError(t, err)

	crc := engine.NewCrossRoomContext(eng.ChatRoomManager, memMgr)

	// Current room does not exist → GetRoom fails → no purpose hint, but the
	// other-room summary is still produced.
	summary, err := crc.BuildCrossRoomSummary(ctx, agentRec.ID, "sc-crc-ghost")
	require.NoError(t, err)
	assert.Contains(t, summary, "REST over gRPC")
	assert.NotContains(t, summary, "The current room's purpose is")

	// Inject appends the summary to a base prompt.
	base := "You are Cara."
	injected := crc.InjectCrossRoomContext(ctx, agentRec.ID, "sc-crc-ghost", base)
	assert.Contains(t, injected, base)
	assert.Contains(t, injected, "Cross-Room Context")

	// Agent with no other rooms → prompt unchanged.
	same := crc.InjectCrossRoomContext(ctx, agentRec.ID, roomA.ID, base)
	assert.Equal(t, base, same)
}
