package engine

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Coverage-focused unit tests for the legacy RoomScheduler's
// invokeAgentWithPass (including its explicit decide-stage gate), the
// stripPassToken / decideActionString helpers, and the shared
// buildReplyDecideContext limit-defaulting branch. These live in the
// internal package so the unexported functions can be driven directly and
// synchronously — no scheduler loop, no goroutines, no timing assumptions.

// covMockProvider is a minimal controllable AIProvider for the internal
// coverage tests: canned response, injected error, or an injected panic.
type covMockProvider struct {
	mu       sync.Mutex
	response string
	err      error
	panics   bool
	calls    int32
}

func (m *covMockProvider) Name() string                 { return "cov-mock" }
func (m *covMockProvider) Ping(_ context.Context) error { return nil }
func (m *covMockProvider) SupportsTools() bool          { return false }
func (m *covMockProvider) Close() error                 { return nil }
func (m *covMockProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	atomic.AddInt32(&m.calls, 1)
	m.mu.Lock()
	resp, err, panics := m.response, m.err, m.panics
	m.mu.Unlock()
	if panics {
		panic("cov provider panic")
	}
	if err != nil {
		return nil, err
	}
	return []provider.ProviderMessage{{
		Role:    provider.RoleAssistant,
		Content: []provider.ContentBlock{{Type: provider.ContentText, Text: resp}},
	}}, nil
}

func (m *covMockProvider) CallCount() int { return int(atomic.LoadInt32(&m.calls)) }

// covDecidingProvider adds a controllable provider.ReplyDecider
// implementation on top of covMockProvider, standing in for the LangChain
// backend (the only real provider with an explicit decide stage).
type covDecidingProvider struct {
	*covMockProvider
	decision    *provider.ReplyDecision
	decideErr   error
	decideCalls int32
}

func (m *covDecidingProvider) DecideReply(_ context.Context, _ *provider.DecideContext) (*provider.ReplyDecision, error) {
	atomic.AddInt32(&m.decideCalls, 1)
	return m.decision, m.decideErr
}

func (m *covDecidingProvider) DecideCalls() int { return int(atomic.LoadInt32(&m.decideCalls)) }

// setupCovRoomScheduler builds a hermetic RoomScheduler fixture: in-memory
// DB, one group room, one registered agent (with the given provider) joined
// to the room, and one human trigger message.
func setupCovRoomScheduler(t *testing.T, prov provider.AIProvider) (*storage.DB, *ChatRoomManager, *AgentRegistry, *EventBus, *repository.ChatRoom, *repository.Agent) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	ctx := context.Background()
	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	eventBus := NewEventBus()
	agentRepo := repository.NewAgentRepo(db.DB)
	chatMgr := NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		agentRepo,
		eventBus,
		corp.ID,
	)
	registry := NewAgentRegistry()

	room, err := chatMgr.CreateRoom(ctx, "cov-room", "coverage tests", "system")
	require.NoError(t, err)

	ag := &repository.Agent{CorpID: corp.ID, Name: "Alice", Role: "engineer", Level: "IC", Provider: "mock", Model: "test", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, ag))

	rt := agent.NewRuntime(agent.Profile{ID: ag.ID, Name: ag.Name, Role: ag.Role}, prov, nil)
	require.NoError(t, registry.Register(rt))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "hello coverage", repository.MessageTypeText)
	require.NoError(t, err)

	return db, chatMgr, registry, eventBus, room, ag
}

// agentMessages returns the non-human, non-system messages currently in the room.
func agentMessages(t *testing.T, chatMgr *ChatRoomManager, roomID string) []*repository.Message {
	t.Helper()
	msgs, err := chatMgr.GetMessages(context.Background(), roomID, 50)
	require.NoError(t, err)
	var out []*repository.Message
	for _, m := range msgs {
		if m.SenderID != "human" && m.SenderID != "system" {
			out = append(out, m)
		}
	}
	return out
}

// --- stripPassToken --------------------------------------------------------

func TestStripPassToken(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"bare token", "[PASS]", ""},
		// Quirk: the "[PASS]" prefix is stripped before "[PASS]." is tried,
		// so the trailing period survives.
		{"token with period", "[PASS].", "."},
		{"token with surrounding whitespace", "  [PASS]  ", ""},
		{"token with trailing content", "[PASS] still useful", "still useful"},
		{"no token", "a normal reply", "a normal reply"},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, stripPassToken(tc.input))
		})
	}
}

// --- decideActionString ----------------------------------------------------

func TestDecideActionString(t *testing.T) {
	assert.Equal(t, "SILENCE", decideActionString(nil), "nil decision maps to SILENCE")
	assert.Equal(t, "REPLY", decideActionString(&provider.ReplyDecision{Reply: true}))
	assert.Equal(t, "SILENCE", decideActionString(&provider.ReplyDecision{Reply: false}))
}

// --- buildReplyDecideContext (shared helper) --------------------------------

// TestBuildReplyDecideContext_ZeroLimitDefaults covers the limit<=0 guard:
// a non-positive limit must fall back to the default fetch window while the
// context is still assembled from the room state.
func TestBuildReplyDecideContext_ZeroLimitDefaults(t *testing.T) {
	prov := &covMockProvider{response: "unused"}
	_, chatMgr, registry, _, room, ag := setupCovRoomScheduler(t, prov)
	ctx := context.Background()

	rt, ok := registry.Get(ag.ID)
	require.True(t, ok)

	dc := buildReplyDecideContext(ctx, chatMgr, registry, room.ID, rt, 0)
	require.NotNil(t, dc)
	assert.Equal(t, "Alice", dc.AgentName)
	assert.Equal(t, "engineer", dc.AgentRole)
	// The trigger is the human message; system messages are excluded.
	assert.Equal(t, "hello coverage", dc.TriggerMessage)
	assert.Equal(t, "Human (CEO/Observer)", dc.SenderName)
	require.NotEmpty(t, dc.ContextMessages)
	assert.Contains(t, dc.ContextMessages[len(dc.ContextMessages)-1], "hello coverage")
}

// --- RoomScheduler.invokeAgentWithPass --------------------------------------

func TestRoomScheduler_InvokeAgentWithPass_AgentNotFound(t *testing.T) {
	prov := &covMockProvider{response: "unused"}
	_, chatMgr, registry, eventBus, room, _ := setupCovRoomScheduler(t, prov)

	s := NewRoomScheduler(room.ID, DefaultConversationConfig(), chatMgr, registry, eventBus)
	passed, err := s.invokeAgentWithPass(context.Background(), "ghost-agent")
	require.Error(t, err)
	assert.False(t, passed)
	assert.Contains(t, err.Error(), "agent not found in registry")
}

// TestRoomScheduler_InvokeAgentWithPass_Reply covers the plain reply path: a
// substantive response is posted to the room and passed=false is returned.
func TestRoomScheduler_InvokeAgentWithPass_Reply(t *testing.T) {
	prov := &covMockProvider{response: "substantive reply"}
	_, chatMgr, registry, eventBus, room, ag := setupCovRoomScheduler(t, prov)

	s := NewRoomScheduler(room.ID, DefaultConversationConfig(), chatMgr, registry, eventBus)
	passed, err := s.invokeAgentWithPass(context.Background(), ag.ID)
	require.NoError(t, err)
	assert.False(t, passed)
	assert.Equal(t, 1, prov.CallCount())

	msgs := agentMessages(t, chatMgr, room.ID)
	require.Len(t, msgs, 1)
	assert.Equal(t, "substantive reply", msgs[0].Content)
}

// TestRoomScheduler_InvokeAgentWithPass_PassResponse covers the [PASS] path:
// passed=true, nothing is persisted, and EventAgentPassed is published.
func TestRoomScheduler_InvokeAgentWithPass_PassResponse(t *testing.T) {
	prov := &covMockProvider{response: "[PASS]"}
	_, chatMgr, registry, eventBus, room, ag := setupCovRoomScheduler(t, prov)

	passedCh := make(chan Event, 1)
	eventBus.Subscribe(EventAgentPassed, func(e Event) { passedCh <- e })

	s := NewRoomScheduler(room.ID, DefaultConversationConfig(), chatMgr, registry, eventBus)
	passed, err := s.invokeAgentWithPass(context.Background(), ag.ID)
	require.NoError(t, err)
	assert.True(t, passed)

	select {
	case e := <-passedCh:
		assert.Equal(t, ag.ID, e.AgentID)
	case <-time.After(time.Second):
		t.Fatal("expected EventAgentPassed for [PASS] response")
	}
	assert.Empty(t, agentMessages(t, chatMgr, room.ID), "a [PASS] response must not be persisted")
}

// TestRoomScheduler_InvokeAgentWithPass_DecideSilence covers the explicit
// decide-stage gate: a SILENCE decision short-circuits before the answer
// call, counts as a pass, and publishes EventAgentPassed.
func TestRoomScheduler_InvokeAgentWithPass_DecideSilence(t *testing.T) {
	base := &covMockProvider{response: "this answer must never be produced"}
	prov := &covDecidingProvider{
		covMockProvider: base,
		decision:        &provider.ReplyDecision{Reply: false, Reason: "nothing to add"},
	}
	_, chatMgr, registry, eventBus, room, ag := setupCovRoomScheduler(t, prov)

	passedCh := make(chan Event, 1)
	eventBus.Subscribe(EventAgentPassed, func(e Event) { passedCh <- e })

	s := NewRoomScheduler(room.ID, DefaultConversationConfig(), chatMgr, registry, eventBus)
	passed, err := s.invokeAgentWithPass(context.Background(), ag.ID)
	require.NoError(t, err)
	assert.True(t, passed, "decide-stage SILENCE counts as a pass")

	select {
	case e := <-passedCh:
		assert.Equal(t, ag.ID, e.AgentID)
	case <-time.After(time.Second):
		t.Fatal("expected EventAgentPassed from decide-stage SILENCE")
	}
	assert.Equal(t, 1, prov.DecideCalls())
	assert.Equal(t, 0, base.CallCount(), "answer path must not run after decide SILENCE")
	assert.Empty(t, agentMessages(t, chatMgr, room.ID))
}

// TestRoomScheduler_InvokeAgentWithPass_DecideErrorFailsOpen covers the
// fail-open contract: a decide-stage error logs a warning and the agent
// proceeds to the normal answer invocation.
func TestRoomScheduler_InvokeAgentWithPass_DecideErrorFailsOpen(t *testing.T) {
	base := &covMockProvider{response: "fail-open reply"}
	prov := &covDecidingProvider{
		covMockProvider: base,
		decideErr:       errors.New("decide stage exploded"),
	}
	_, chatMgr, registry, eventBus, room, ag := setupCovRoomScheduler(t, prov)

	s := NewRoomScheduler(room.ID, DefaultConversationConfig(), chatMgr, registry, eventBus)
	passed, err := s.invokeAgentWithPass(context.Background(), ag.ID)
	require.NoError(t, err)
	assert.False(t, passed)
	assert.Equal(t, 1, prov.DecideCalls())
	assert.Equal(t, 1, base.CallCount(), "decide error must fail open to the answer path")

	msgs := agentMessages(t, chatMgr, room.ID)
	require.Len(t, msgs, 1)
	assert.Equal(t, "fail-open reply", msgs[0].Content)
}

// TestRoomScheduler_InvokeAgentWithPass_DirectRoomSkipsGate proves the
// decide-stage gate applies to group rooms only: in a DM room the deciding
// provider is never consulted and the agent always answers.
func TestRoomScheduler_InvokeAgentWithPass_DirectRoomSkipsGate(t *testing.T) {
	base := &covMockProvider{response: "dm reply"}
	prov := &covDecidingProvider{
		covMockProvider: base,
		decision:        &provider.ReplyDecision{Reply: false, Reason: "would silence in a group"},
	}
	_, chatMgr, registry, eventBus, _, ag := setupCovRoomScheduler(t, prov)
	ctx := context.Background()

	dmRoom, err := chatMgr.FindOrCreateDM(ctx, ag.ID, ag.Name)
	require.NoError(t, err)
	_, err = chatMgr.SendMessage(ctx, dmRoom.ID, "human", "hi alice", repository.MessageTypeText)
	require.NoError(t, err)

	s := NewRoomScheduler(dmRoom.ID, DefaultConversationConfig(), chatMgr, registry, eventBus)
	passed, err := s.invokeAgentWithPass(ctx, ag.ID)
	require.NoError(t, err)
	assert.False(t, passed)
	assert.Equal(t, 0, prov.DecideCalls(), "DM rooms must skip the decide-stage gate")
	assert.Equal(t, 1, base.CallCount())

	msgs := agentMessages(t, chatMgr, dmRoom.ID)
	require.Len(t, msgs, 1)
	assert.Equal(t, "dm reply", msgs[0].Content)
}

// TestRoomScheduler_InvokeAgentWithPass_ChatError covers the answer-call
// failure path: the error is wrapped and returned, nothing is posted.
func TestRoomScheduler_InvokeAgentWithPass_ChatError(t *testing.T) {
	prov := &covMockProvider{err: errors.New("provider boom")}
	_, chatMgr, registry, eventBus, room, ag := setupCovRoomScheduler(t, prov)

	s := NewRoomScheduler(room.ID, DefaultConversationConfig(), chatMgr, registry, eventBus)
	passed, err := s.invokeAgentWithPass(context.Background(), ag.ID)
	require.Error(t, err)
	assert.False(t, passed)
	assert.Contains(t, err.Error(), "provider boom")
	assert.Empty(t, agentMessages(t, chatMgr, room.ID))
}

// TestRoomScheduler_InvokeAgentWithPass_PanicRecovered covers the panic
// safety net in the deferred cleanup: a panicking provider is recovered, the
// agent status is reset to idle, and no panic escapes.
func TestRoomScheduler_InvokeAgentWithPass_PanicRecovered(t *testing.T) {
	prov := &covMockProvider{panics: true}
	_, chatMgr, registry, eventBus, room, ag := setupCovRoomScheduler(t, prov)

	s := NewRoomScheduler(room.ID, DefaultConversationConfig(), chatMgr, registry, eventBus)
	assert.NotPanics(t, func() {
		passed, err := s.invokeAgentWithPass(context.Background(), ag.ID)
		assert.False(t, passed)
		assert.NoError(t, err, "RoomScheduler's recover does not convert panics into errors")
	})

	rt, ok := registry.Get(ag.ID)
	require.True(t, ok)
	assert.Equal(t, agent.StatusIdle, rt.GetStatus(), "panic cleanup must reset the agent to idle")
}

// TestRoomScheduler_InvokeAgentWithPass_BuildContextError covers the
// context-build failure branch (here: storage layer unavailable).
func TestRoomScheduler_InvokeAgentWithPass_BuildContextError(t *testing.T) {
	prov := &covMockProvider{response: "unused"}
	db, chatMgr, registry, eventBus, room, ag := setupCovRoomScheduler(t, prov)

	// Closing the DB makes the message fetch inside buildContextPrompt fail.
	require.NoError(t, db.Close())

	s := NewRoomScheduler(room.ID, DefaultConversationConfig(), chatMgr, registry, eventBus)
	passed, err := s.invokeAgentWithPass(context.Background(), ag.ID)
	require.Error(t, err)
	assert.False(t, passed)
	assert.Contains(t, err.Error(), "build context")
	assert.Equal(t, 0, prov.CallCount())
}
