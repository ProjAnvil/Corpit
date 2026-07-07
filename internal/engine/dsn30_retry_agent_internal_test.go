package engine

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubRetryProvider is a minimal AIProvider that returns a canned response.
// Used by RetryAgent tests so the scheduler goroutine doesn't panic on a nil
// provider.
type stubRetryProvider struct{}

func (s *stubRetryProvider) Name() string                                                     { return "stub" }
func (s *stubRetryProvider) Ping(_ context.Context) error                                     { return nil }
func (s *stubRetryProvider) SupportsTools() bool                                              { return false }
func (s *stubRetryProvider) Close() error                                                     { return nil }
func (s *stubRetryProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return []provider.ProviderMessage{{
		Role: provider.RoleAssistant,
		Content: []provider.ContentBlock{{Type: provider.ContentText, Text: "stub reply"}},
	}}, nil
}

// --- Engine.RetryAgent unit tests (DSN_30 §5.6) ----------------------

// setupRetryAgentEngine creates a minimal Engine wired with ChatRoomManager,
// AgentRegistry, and messageRepo — enough to exercise RetryAgent's validation
// and trigger-resolution paths without booting real providers.
func setupRetryAgentEngine(t *testing.T) (*Engine, string, string) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))

	eventBus := NewEventBus()
	chatMgr := NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		repository.NewAgentRepo(db.DB),
		eventBus,
		corp.ID,
	)
	registry := NewAgentRegistry()

	e := &Engine{
		ChatRoomManager: chatMgr,
		AgentRegistry:   registry,
		EventBus:        eventBus,
		messageRepo:     repository.NewMessageRepo(db.DB),
		schedulers:      make(map[string]*RoomScheduler),
		edSchedulers:    make(map[string]*EventDrivenScheduler),
		acSchedulers:    make(map[string]*AutoChatScheduler),
		orchSchedulers:  make(map[string]*OrchestrationScheduler),
		logger:          slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError})),
	}

	ctx := context.Background()
	room, err := chatMgr.CreateRoom(ctx, "retry-test", "testing retry", "human")
	require.NoError(t, err)

	// Register an idle agent. Must exist in both the DB (for FK constraints on
	// room_members) and the in-memory registry (for RetryAgent's status check).
	agentRepo := repository.NewAgentRepo(db.DB)
	agRec := &repository.Agent{
		CorpID: corp.ID, Name: "RetryBot", Role: "tester",
		Level: "IC", Provider: "mock", Model: "test", Config: "{}", Status: "idle",
	}
	require.NoError(t, agentRepo.Create(ctx, agRec))
	rt := agent.NewRuntime(agent.Profile{
		ID:   agRec.ID,
		Name: "RetryBot",
		Role: "tester",
	}, &stubRetryProvider{}, nil)
	require.NoError(t, registry.Register(rt))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, agRec.ID))

	return e, room.ID, agRec.ID
}

// TestRetryAgent_ErrAgentBusy asserts that a non-idle agent produces
// ErrAgentBusy (DSN_30 §5.6.3 → HTTP 409).
func TestRetryAgent_ErrAgentBusy(t *testing.T) {
	e, roomID, agentID := setupRetryAgentEngine(t)
	ctx := context.Background()

	// Send a trigger message so we don't hit ErrNoTriggerMessage first.
	_, err := e.ChatRoomManager.SendMessage(ctx, roomID, "user-1", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	// Mark the agent as thinking.
	rt, ok := e.AgentRegistry.Get(agentID)
	require.True(t, ok)
	rt.SetStatus(agent.StatusThinking)

	_, _, err = e.RetryAgent(ctx, roomID, agentID, "")
	assert.ErrorIs(t, err, ErrAgentBusy)
}

// TestRetryAgent_ErrNoTriggerMessage asserts that a room with no non-self
// text message produces ErrNoTriggerMessage (DSN_30 §5.6.3 → HTTP 422).
func TestRetryAgent_ErrNoTriggerMessage(t *testing.T) {
	e, roomID, agentID := setupRetryAgentEngine(t)
	ctx := context.Background()

	// Room exists, agent is idle, but no trigger message.
	_, _, err := e.RetryAgent(ctx, roomID, agentID, "")
	assert.ErrorIs(t, err, ErrNoTriggerMessage)
}

// TestRetryAgent_RoomNotFound asserts that a non-existent room returns a
// generic error (→ HTTP 404).
func TestRetryAgent_RoomNotFound(t *testing.T) {
	e, _, agentID := setupRetryAgentEngine(t)
	ctx := context.Background()

	_, _, err := e.RetryAgent(ctx, "nonexistent-room", agentID, "")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrAgentBusy)
	assert.NotErrorIs(t, err, ErrNoTriggerMessage)
}

// TestRetryAgent_AgentNotFound asserts that a non-existent agent returns a
// generic error (→ HTTP 404).
func TestRetryAgent_AgentNotFound(t *testing.T) {
	e, roomID, _ := setupRetryAgentEngine(t)
	ctx := context.Background()

	// Add a trigger message so we pass the room validation.
	_, err := e.ChatRoomManager.SendMessage(ctx, roomID, "user-1", "hi", repository.MessageTypeText)
	require.NoError(t, err)

	_, _, err = e.RetryAgent(ctx, roomID, "nonexistent-agent", "")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrAgentBusy)
	assert.NotErrorIs(t, err, ErrNoTriggerMessage)
}

// TestRetryAgent_ResolvesDefaultTrigger verifies that when triggerMsgID is
// empty, RetryAgent resolves the last non-self text message in the room.
// It also verifies the "resend" semantics: no new user message is persisted.
func TestRetryAgent_ResolvesDefaultTrigger(t *testing.T) {
	e, roomID, agentID := setupRetryAgentEngine(t)
	ctx := context.Background()

	// Seed a trigger message from a human user.
	trigger, err := e.ChatRoomManager.SendMessage(ctx, roomID, "user-1", "please retry me", repository.MessageTypeText)
	require.NoError(t, err)

	// RetryAgent starts a scheduler + goroutine; the goroutine posts the
	// agent's reply asynchronously. The key assertion is the trigger
	// resolution + no new USER message (resend semantics — the agent reply
	// is a separate agent message, not a user message).
	_, usedTrigger, retryErr := e.RetryAgent(ctx, roomID, agentID, "")
	require.NoError(t, retryErr)
	assert.Equal(t, trigger.ID, usedTrigger,
		"RetryAgent should resolve the last non-self message as trigger")

	// Give the async goroutine time to post the reply, then verify NO new
	// message from "user-1" was created (only the agent's reply may appear).
	time.Sleep(300 * time.Millisecond)
	msgsAfter, err := e.ChatRoomManager.GetMessages(ctx, roomID, 50)
	require.NoError(t, err)
	userMsgCount := 0
	for _, m := range msgsAfter {
		if m.SenderID == "user-1" {
			userMsgCount++
		}
	}
	assert.Equal(t, 1, userMsgCount,
		"RetryAgent must not persist a new user message (resend semantics): expected exactly 1 user message (the original trigger)")
}

// TestRetryAgent_SpecificTriggerMsgID verifies that an explicit
// trigger_message_id is honored over the default "last message" resolution.
func TestRetryAgent_SpecificTriggerMsgID(t *testing.T) {
	e, roomID, agentID := setupRetryAgentEngine(t)
	ctx := context.Background()

	// Seed two messages.
	msg1, err := e.ChatRoomManager.SendMessage(ctx, roomID, "user-1", "first", repository.MessageTypeText)
	require.NoError(t, err)
	msg2, err := e.ChatRoomManager.SendMessage(ctx, roomID, "user-1", "second", repository.MessageTypeText)
	require.NoError(t, err)

	// Request the FIRST message as trigger, not the default (msg2).
	_, usedTrigger, retryErr := e.RetryAgent(ctx, roomID, agentID, msg1.ID)
	require.NoError(t, retryErr)
	assert.Equal(t, msg1.ID, usedTrigger,
		"RetryAgent should honor explicit trigger_message_id, not the default last message")
	assert.NotEqual(t, msg2.ID, usedTrigger)
}

// TestLookupRetryScheduler_NoScheduler verifies the scheduler lookup returns
// nil when no scheduler is running for the room.
func TestLookupRetryScheduler_NoScheduler(t *testing.T) {
	e, _, _ := setupRetryAgentEngine(t)
	sched := e.lookupRetryScheduler("no-such-room")
	assert.Nil(t, sched)
}

// TestRetryCapableScheduler_Interface asserts all three scheduler types
// satisfy the retryCapableScheduler interface at compile time.
func TestRetryCapableScheduler_Interface(t *testing.T) {
	var _ retryCapableScheduler = (*EventDrivenScheduler)(nil)
	var _ retryCapableScheduler = (*AutoChatScheduler)(nil)
	var _ retryCapableScheduler = (*OrchestrationScheduler)(nil)
}
