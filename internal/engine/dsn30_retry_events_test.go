package engine_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/projanvil/langchain-golang/core/lcerrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failProvider is a minimal AIProvider that always returns the configured
// error. It is used by DSN_30 scheduler tests to drive the agent.failed path
// without depending on the real provider stack.
type failProvider struct {
	err error
}

func (f *failProvider) Name() string                 { return "fail" }
func (f *failProvider) Ping(_ context.Context) error { return nil }
func (f *failProvider) SupportsTools() bool          { return false }
func (f *failProvider) Close() error                 { return nil }
func (f *failProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, f.err
}

// --- Event constant + data-shape tests (DSN_30 §5.1) ----------------

// TestEventConstants_RetryAndFailedStringValues pins the literal event type
// strings that cross the SSE wire. Changing them silently is a wire-protocol
// break — the frontend dispatches on these strings.
func TestEventConstants_RetryAndFailedStringValues(t *testing.T) {
	assert.Equal(t, "agent.retry", string(engine.EventAgentRetry))
	assert.Equal(t, "agent.failed", string(engine.EventAgentFailed))
}

// TestEventBus_RetryEvent_DeliveredToSubscriber asserts the EventBus plumbing
// delivers agent.retry events with the documented Data shape.
func TestEventBus_RetryEvent_DeliveredToSubscriber(t *testing.T) {
	eb := engine.NewEventBus()
	var got engine.Event
	var wg sync.WaitGroup
	wg.Add(1)
	sub := eb.Subscribe(engine.EventAgentRetry, func(e engine.Event) {
		got = e
		wg.Done()
	})
	defer eb.Unsubscribe(sub)

	eb.Publish(engine.Event{
		Type:    engine.EventAgentRetry,
		RoomID:  "room-1",
		AgentID: "agent-1",
		Data: map[string]any{
			"message_id":   "msg-1",
			"attempt":      1,
			"max_attempts": 3,
			"category":     "rate_limited",
			"will_retry":   true,
		},
	})

	require.True(t, waitWithTimeout(&wg, time.Second), "subscriber did not receive event")
	assert.Equal(t, "room-1", got.RoomID)
	assert.Equal(t, "agent-1", got.AgentID)
	data, ok := got.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "msg-1", data["message_id"])
	assert.EqualValues(t, 1, data["attempt"])
	assert.EqualValues(t, 3, data["max_attempts"])
	assert.Equal(t, "rate_limited", data["category"])
	assert.Equal(t, true, data["will_retry"])
}

// TestEventBus_FailedEvent_DeliveredToSubscriber asserts agent.failed carries
// the documented category / message / retryable fields.
func TestEventBus_FailedEvent_DeliveredToSubscriber(t *testing.T) {
	eb := engine.NewEventBus()
	var got engine.Event
	var wg sync.WaitGroup
	wg.Add(1)
	sub := eb.Subscribe(engine.EventAgentFailed, func(e engine.Event) {
		got = e
		wg.Done()
	})
	defer eb.Unsubscribe(sub)

	eb.Publish(engine.Event{
		Type:    engine.EventAgentFailed,
		RoomID:  "room-1",
		AgentID: "agent-1",
		Data: map[string]any{
			"message_id": "msg-1",
			"category":   "rate_limited",
			"message":    "rate limited (429)",
			"retryable":  true,
		},
	})

	require.True(t, waitWithTimeout(&wg, time.Second), "subscriber did not receive event")
	data, ok := got.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "rate_limited", data["category"])
	assert.Equal(t, "rate limited (429)", data["message"])
	assert.Equal(t, true, data["retryable"])
}

// --- End-to-end: provider failure → agent.failed ---------------------

// TestEventDrivenScheduler_InvokeAgent_FailurePublishesAgentFailed drives
// the full scheduler invoke path with a provider that always errors, then
// asserts the agent.failed event is published with the right category /
// retryable / message_id fields (DSN_30 §5.2.2).
func TestEventDrivenScheduler_InvokeAgent_FailurePublishesAgentFailed(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dsn30-fail", "DSN30 fail", "system")
	require.NoError(t, err)

	// Register an agent whose provider always 429s.
	agDB := createTestAgent(t, db, corp.ID, "Alice", "CTO", "VP")
	// DSN_45: the Claude error-result string no longer classifies. The engine
	// reports rate limiting through langchain's typed ProviderError.
	prov := &failProvider{err: lcerrors.NewProviderError("anthropic", "/v1/messages", 429, "rate limited", 0)}
	rt := agent.NewRuntime(agent.Profile{
		ID:    agDB.ID,
		Name:  "Alice",
		Role:  "CTO",
		Level: agent.LevelVP,
	}, prov, nil)
	require.NoError(t, registry.Register(rt))

	// Subscribe BEFORE invoking so we don't race the publish.
	var failedEv engine.Event
	var failedWg sync.WaitGroup
	failedWg.Add(1)
	subFailed := eventBus.Subscribe(engine.EventAgentFailed, func(e engine.Event) {
		failedEv = e
		failedWg.Done()
	})
	defer eventBus.Unsubscribe(subFailed)

	// Use the non-streaming path so the agent.failed path is exercised
	// without needing a stream.end assertion.
	cfg := engine.DefaultEventDrivenConfig()
	cfg.StreamOutput = false
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	// Send a message to trigger invokeAgent. registerMockAgent isn't used
	// because we need our failProvider variant.
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, agDB.ID))
	_, err = chatMgr.SendMessage(ctx, room.ID, "user-1", "hi", repository.MessageTypeText)
	require.NoError(t, err)

	require.True(t, waitWithTimeout(&failedWg, 5*time.Second),
		"agent.failed must fire when the provider errors")

	assert.Equal(t, room.ID, failedEv.RoomID)
	assert.Equal(t, agDB.ID, failedEv.AgentID)
	data, ok := failedEv.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "rate_limited", data["category"],
		"typed 429 ProviderError must classify as rate_limited")
	assert.Equal(t, true, data["retryable"])
	assert.NotEmpty(t, data["message_id"], "message_id must be present for frontend correlation")
}

// TestEventDrivenScheduler_InvokeAgent_CancelledDoesNotPublishAgentFailed
// asserts context.Canceled is silent: the agent.failed event MUST NOT fire
// (DSN_30 G8 — cancelled errors get stream.end cleanup only, never a banner).
func TestEventDrivenScheduler_InvokeAgent_CancelledDoesNotPublishAgentFailed(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dsn30-cancel", "DSN30 cancel", "system")
	require.NoError(t, err)

	agDB := createTestAgent(t, db, corp.ID, "Alice", "CTO", "VP")
	prov := &failProvider{err: context.Canceled}
	rt := agent.NewRuntime(agent.Profile{
		ID:    agDB.ID,
		Name:  "Alice",
		Role:  "CTO",
		Level: agent.LevelVP,
	}, prov, nil)
	require.NoError(t, registry.Register(rt))

	failedCount := int32(0)
	subFailed := eventBus.Subscribe(engine.EventAgentFailed, func(_ engine.Event) {
		// atomic increment via channel-free approach: tests don't run in
		// parallel within a single test function.
		failedCount++
	})
	defer eventBus.Unsubscribe(subFailed)

	cfg := engine.DefaultEventDrivenConfig()
	cfg.StreamOutput = true // streaming path so stream.end fires on cancel
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, agDB.ID))
	_, err = chatMgr.SendMessage(ctx, room.ID, "user-1", "hi", repository.MessageTypeText)
	require.NoError(t, err)

	// Give the scheduler a moment to process.
	time.Sleep(500 * time.Millisecond)

	assert.Equal(t, int32(0), failedCount,
		"agent.failed must NOT fire for context.Canceled — cancelled is silent (G8)")
}

// waitWithTimeout is a small helper so a missed event fails the test fast
// instead of blocking the full test timeout.
func waitWithTimeout(wg *sync.WaitGroup, d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}
