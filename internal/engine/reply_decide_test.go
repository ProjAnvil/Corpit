package engine_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests for the decide→answer pipeline split across agent backends:
//
//   - LangChain backend (any provider implementing provider.ReplyDecider):
//     explicit decide stage gates the answer path.
//   - Claude SDK backend (profile.Provider == "claude"): no decide/monologue
//     call at all — the agent decides autonomously in the answer call via
//     the [PASS] protocol.
//   - Direct-API providers (openai etc.): legacy InnerMonologue, unchanged.

// decidingMockProvider adds a controllable provider.ReplyDecider
// implementation on top of the shared mockAIProvider, standing in for the
// LangChain backend (the only real provider with an explicit decide stage).
type decidingMockProvider struct {
	*mockAIProvider
	decision    *provider.ReplyDecision
	decideErr   error
	decideCalls int32
	lastCtx     *provider.DecideContext
}

func (m *decidingMockProvider) DecideReply(_ context.Context, dc *provider.DecideContext) (*provider.ReplyDecision, error) {
	atomic.AddInt32(&m.decideCalls, 1)
	m.lastCtx = dc
	return m.decision, m.decideErr
}

func (m *decidingMockProvider) DecideCalls() int { return int(atomic.LoadInt32(&m.decideCalls)) }

// recordingMockProvider is an answer-path mock that records every prompt it
// receives, letting tests distinguish WHICH pipeline stage invoked the
// provider (monologue prompt vs. reply prompt) and how many calls were made.
type recordingMockProvider struct {
	mu       sync.Mutex
	response string
	prompts  []string
}

func (p *recordingMockProvider) Name() string               { return "mock" }
func (p *recordingMockProvider) Ping(context.Context) error { return nil }
func (p *recordingMockProvider) SupportsTools() bool        { return false }
func (p *recordingMockProvider) Close() error               { return nil }
func (p *recordingMockProvider) QuerySync(_ context.Context, prompt string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	p.mu.Lock()
	p.prompts = append(p.prompts, prompt)
	p.mu.Unlock()
	return []provider.ProviderMessage{
		{
			Role: provider.RoleAssistant,
			Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: p.response},
			},
		},
	}, nil
}

func (p *recordingMockProvider) Calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.prompts)
}

func (p *recordingMockProvider) Prompts() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.prompts...)
}

// TestEventScheduler_DecideSilence_SkipsAnswer proves that on the
// event-scheduler group path, a SILENCE from the explicit decide stage
// short-circuits BEFORE the answer invocation: the provider's answer path is
// never called and EventAgentPassed is published (same outcome as [PASS]).
func TestEventScheduler_DecideSilence_SkipsAnswer(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	// Register an agent whose provider exposes a decide stage that always
	// votes SILENCE.
	ag := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	base := newMockProvider("this answer must never be produced")
	prov := &decidingMockProvider{
		mockAIProvider: base,
		decision:       &provider.ReplyDecision{Reply: false, Reason: "nothing to add"},
	}
	rt := agent.NewRuntime(agent.Profile{
		ID:   ag.ID,
		Name: "Alice",
		Role: "CEO",
	}, prov, nil)
	require.NoError(t, registry.Register(rt))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	passedCh := make(chan engine.Event, 4)
	eventBus.Subscribe(engine.EventAgentPassed, func(e engine.Event) { passedCh <- e })

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)
	sched.Start(ctx)
	defer sched.Stop()

	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "hello team", repository.MessageTypeText)
	require.NoError(t, err)

	select {
	case <-passedCh:
		// expected: decide SILENCE takes the pass path
	case <-time.After(5 * time.Second):
		t.Fatal("expected EventAgentPassed from decide-stage SILENCE")
	}

	// Give a hypothetical (buggy) answer invocation a chance to run, then
	// prove it never happened.
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, 0, base.CallCount(), "answer path must not run after decide SILENCE")
	assert.GreaterOrEqual(t, prov.DecideCalls(), 1, "decide stage should have been consulted")
}

// decideAutoChatFixture wires a single-agent AutoChatScheduler with a
// controllable provider, tuned so a keyword-matching human message lands in
// the CONSIDER band (composite ≥ ConsiderThreshold, < ReplyNowThreshold).
type decideAutoChatFixture struct {
	chatMgr     *engine.ChatRoomManager
	eventBus    *engine.EventBus
	registry    *engine.AgentRegistry
	coordinator *engine.SpeakingCoordinator
	sched       *engine.AutoChatScheduler
	roomID      string
	agentID     string
	memManager  *memory.Manager
}

func setupDecideAutoChat(t *testing.T, providerName string, prov provider.AIProvider) *decideAutoChatFixture {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))

	eventBus := engine.NewEventBus()
	agentRepo := repository.NewAgentRepo(db.DB)
	chatMgr := engine.NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		agentRepo,
		eventBus,
		corp.ID,
	)
	registry := engine.NewAgentRegistry()
	socialGraph := engine.NewSocialGraph(engine.SocialGraphDeps{LegacyRepo: repository.NewSocialEdgeRepo(db.DB)})
	topicTracker := engine.NewTopicTracker(5, nil, nil, eventBus)

	coordCfg := engine.DefaultSpeakingCoordinatorConfig()
	coordCfg.BatchWindow = 50 * time.Millisecond
	coordinator := engine.NewSpeakingCoordinator(coordCfg, chatMgr)

	// A real (hermetic, LadyM-backed) memory manager so the decide-context
	// enrichment path in AutoChatScheduler.buildReplyDecideContext runs.
	ladymEng, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:       db.DB,
		CorpID:   corp.ID,
		CorpName: corp.Name,
		ConfigJSON: `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.ToSlash(filepath.Join(t.TempDir(), "ladym.db")) + `"}}}`,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = ladymEng.Close() })
	memMgr := memory.NewManagerWithEngine(ladymEng, db.DB)

	ctx := context.Background()
	room, err := chatMgr.CreateRoom(ctx, "test-group", "decide split tests", "system")
	require.NoError(t, err)

	ag := &repository.Agent{CorpID: corp.ID, Name: "Alice", Role: "engineer", Level: "IC", Provider: providerName, Model: "test", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, ag))

	// Thresholds/weights tuned so that a message matching one persona keyword
	// (semantic 0.25) lands in CONSIDER: composite = 1.0 * 0.25 = 0.25, which
	// is ≥ 0.05 (consider) and < 0.95 (reply-now).
	profile := agent.Profile{
		ID:          ag.ID,
		Name:        "Alice",
		Role:        "engineer",
		Provider:    providerName,
		Personality: agent.PersonalityConfig{Persona: "golang docker kubernetes"},
		Participation: agent.ParticipationConfig{
			ReplyNowThreshold: 0.95,
			ConsiderThreshold: 0.05,
			GraphWeight:       0,
			SemanticWeight:    1,
			TopicWeight:       0,
		},
	}
	rt := agent.NewRuntime(profile, prov, nil)
	require.NoError(t, registry.Register(rt))
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))

	cfg := engine.DefaultAutoChatConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	sched := engine.NewAutoChatScheduler(
		room.ID, cfg, chatMgr, registry, eventBus,
		socialGraph, topicTracker, coordinator, memMgr, nil,
	)

	return &decideAutoChatFixture{
		chatMgr:     chatMgr,
		eventBus:    eventBus,
		registry:    registry,
		coordinator: coordinator,
		sched:       sched,
		roomID:      room.ID,
		agentID:     ag.ID,
		memManager:  memMgr,
	}
}

// TestAutoChat_Consider_ClaudeSDK_AutonomousDecide proves the Claude SDK
// backend skips the monologue entirely on CONSIDER: exactly one provider call
// is made (the answer path — its prompt is the reply prompt, NOT the monologue
// prompt) and the agent's autonomous [PASS] is honored as silence +
// EventAgentPassed.
func TestAutoChat_Consider_ClaudeSDK_AutonomousDecide(t *testing.T) {
	prov := &recordingMockProvider{response: "[PASS]"}
	f := setupDecideAutoChat(t, "claude", prov)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.coordinator.Start(ctx)
	defer f.coordinator.Stop()

	passedCh := make(chan engine.Event, 4)
	f.eventBus.Subscribe(engine.EventAgentPassed, func(e engine.Event) { passedCh <- e })

	f.sched.Start(ctx)
	defer f.sched.Stop()

	_, err := f.chatMgr.SendMessage(ctx, f.roomID, "human", "let's talk about golang", repository.MessageTypeText)
	require.NoError(t, err)

	select {
	case <-passedCh:
		// expected: the agent autonomously passed inside the answer call
	case <-time.After(5 * time.Second):
		t.Fatal("expected EventAgentPassed from autonomous [PASS]")
	}

	prompts := prov.Prompts()
	require.Len(t, prompts, 1, "claude_sdk must make exactly one LLM call (the answer); a monologue call would be a second one")
	assert.Contains(t, prompts[0], "Recent conversation:", "the single call must be the reply-generation prompt")
	assert.NotContains(t, prompts[0], "内心独白", "the monologue prompt must never be built for claude_sdk")

	// [PASS] honored as silence: no agent message posted (the room only holds
	// the system creation notice and the human trigger).
	msgs, err := f.chatMgr.GetMessages(ctx, f.roomID, 50)
	require.NoError(t, err)
	for _, m := range msgs {
		assert.Contains(t, []string{"human", "system"}, m.SenderID, "no agent message should be posted after [PASS]")
		assert.NotContains(t, m.Content, "[PASS]", "the [PASS] token must never be persisted")
	}
}

// TestAutoChat_Consider_DirectAPI_LegacyMonologue proves direct-API providers
// keep the legacy InnerMonologue path on CONSIDER: the single provider call
// carries the monologue prompt, and a REPLY verdict's drafted content is
// posted verbatim (no separate answer call).
func TestAutoChat_Consider_DirectAPI_LegacyMonologue(t *testing.T) {
	prov := &recordingMockProvider{
		response: `{"thinking":"与 golang 相关","action":"REPLY","reason":"专业匹配","content":"monologue drafted reply"}`,
	}
	f := setupDecideAutoChat(t, "openai", prov)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.coordinator.Start(ctx)
	defer f.coordinator.Stop()

	f.sched.Start(ctx)
	defer f.sched.Stop()

	_, err := f.chatMgr.SendMessage(ctx, f.roomID, "human", "let's talk about golang", repository.MessageTypeText)
	require.NoError(t, err)

	// The legacy monologue posts decision.Content through the speaking
	// coordinator — poll until the agent message appears.
	deadline := time.Now().Add(5 * time.Second)
	var agentMsg *repository.Message
	for time.Now().Before(deadline) {
		msgs, err := f.chatMgr.GetMessages(ctx, f.roomID, 50)
		require.NoError(t, err)
		for _, m := range msgs {
			if m.SenderID != "human" && m.SenderID != "system" {
				agentMsg = m
			}
		}
		if agentMsg != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.NotNil(t, agentMsg, "legacy monologue REPLY should post the drafted content")
	assert.Equal(t, "monologue drafted reply", agentMsg.Content)

	prompts := prov.Prompts()
	require.Len(t, prompts, 1, "legacy monologue decides AND drafts in one call")
	assert.Contains(t, prompts[0], "内心独白", "direct-API CONSIDER must use the monologue prompt")
}

// --- AutoChat CONSIDER: LangChain explicit decide stage ---------------------

// waitAgentMessage polls the room until a non-human, non-system message
// appears or the deadline passes (nil).
func waitAgentMessage(t *testing.T, chatMgr *engine.ChatRoomManager, roomID string, timeout time.Duration) *repository.Message {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		msgs, err := chatMgr.GetMessages(ctx, roomID, 50)
		require.NoError(t, err)
		for _, m := range msgs {
			if m.SenderID != "human" && m.SenderID != "system" {
				return m
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

// startDecideFixture boots the coordinator + scheduler and returns a
// subscription channel for the given event type plus a cleanup func.
func startDecideFixture(t *testing.T, f *decideAutoChatFixture, evt engine.EventType) (context.Context, chan engine.Event) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f.coordinator.Start(ctx)
	t.Cleanup(f.coordinator.Stop)

	ch := make(chan engine.Event, 8)
	f.eventBus.Subscribe(evt, func(e engine.Event) { ch <- e })

	f.sched.Start(ctx)
	t.Cleanup(f.sched.Stop)
	return ctx, ch
}

// TestAutoChat_Consider_LangChain_DecideSilence proves the LangChain backend's
// explicit decide stage runs on CONSIDER and a SILENCE decision
// short-circuits before any answer call, persisting a SILENCE decision
// record (surfaced as EventParticipation).
func TestAutoChat_Consider_LangChain_DecideSilence(t *testing.T) {
	base := newMockProvider("this answer must never be produced")
	prov := &decidingMockProvider{
		mockAIProvider: base,
		decision:       &provider.ReplyDecision{Reply: false, Reason: "topic not relevant"},
	}
	f := setupDecideAutoChat(t, "langchain", prov)
	ctx, participationCh := startDecideFixture(t, f, engine.EventParticipation)

	_, err := f.chatMgr.SendMessage(ctx, f.roomID, "human", "let's talk about golang", repository.MessageTypeText)
	require.NoError(t, err)

	select {
	case e := <-participationCh:
		record, ok := e.Data.(*repository.DecisionRecord)
		require.True(t, ok, "EventParticipation carries the decision record")
		assert.Equal(t, "SILENCE", record.FinalAction)
		assert.Equal(t, "SILENCE", record.MonologueAction)
		assert.Equal(t, "topic not relevant", record.Reasoning)
	case <-time.After(5 * time.Second):
		t.Fatal("expected EventParticipation from decide-stage SILENCE")
	}

	assert.Equal(t, 0, base.CallCount(), "answer path must not run after decide SILENCE")
	assert.GreaterOrEqual(t, prov.DecideCalls(), 1)
	assert.Nil(t, waitAgentMessage(t, f.chatMgr, f.roomID, 300*time.Millisecond), "no reply may be posted after decide SILENCE")
}

// TestAutoChat_Consider_LangChain_DecideReply_PassHonored proves a REPLY
// decision falls through to the standard answer path (handleReplyNow), where
// the answer's [PASS] is still honored as silence — the safety net for
// decide-REPLY false positives.
func TestAutoChat_Consider_LangChain_DecideReply_PassHonored(t *testing.T) {
	base := newMockProvider("[PASS]")
	prov := &decidingMockProvider{
		mockAIProvider: base,
		decision:       &provider.ReplyDecision{Reply: true, Reason: "looks relevant"},
	}
	f := setupDecideAutoChat(t, "langchain", prov)
	ctx, passedCh := startDecideFixture(t, f, engine.EventAgentPassed)

	_, err := f.chatMgr.SendMessage(ctx, f.roomID, "human", "let's talk about golang", repository.MessageTypeText)
	require.NoError(t, err)

	select {
	case <-passedCh:
		// expected: answer path ran, [PASS] honored as silence
	case <-time.After(5 * time.Second):
		t.Fatal("expected EventAgentPassed from [PASS] answer after decide REPLY")
	}

	assert.GreaterOrEqual(t, prov.DecideCalls(), 1)
	assert.Equal(t, 1, base.CallCount(), "decide REPLY must run exactly one answer call")
	assert.Nil(t, waitAgentMessage(t, f.chatMgr, f.roomID, 300*time.Millisecond), "[PASS] must never be persisted")
}

// TestAutoChat_Consider_LangChain_DecideReply_AnswerError covers the
// handleReplyNow failure branch: the answer call fails and the error is
// dispatched to handleAutoFailure (agent.failed), with nothing posted.
func TestAutoChat_Consider_LangChain_DecideReply_AnswerError(t *testing.T) {
	base := newMockProvider("")
	base.SetError(errors.New("provider exploded"))
	prov := &decidingMockProvider{
		mockAIProvider: base,
		decision:       &provider.ReplyDecision{Reply: true, Reason: "looks relevant"},
	}
	f := setupDecideAutoChat(t, "langchain", prov)
	ctx, failedCh := startDecideFixture(t, f, engine.EventAgentFailed)

	_, err := f.chatMgr.SendMessage(ctx, f.roomID, "human", "let's talk about golang", repository.MessageTypeText)
	require.NoError(t, err)

	select {
	case <-failedCh:
		// expected: answer failure surfaces as agent.failed
	case <-time.After(5 * time.Second):
		t.Fatal("expected EventAgentFailed from failing answer call")
	}

	assert.GreaterOrEqual(t, prov.DecideCalls(), 1)
	assert.GreaterOrEqual(t, base.CallCount(), 1)
	assert.Nil(t, waitAgentMessage(t, f.chatMgr, f.roomID, 300*time.Millisecond))
}

// TestAutoChat_Consider_LangChain_DecideError_TreatedAsSilence proves a
// decide-stage construction failure degrades to silence (same contract as
// the legacy monologue) instead of failing the pipeline.
func TestAutoChat_Consider_LangChain_DecideError_TreatedAsSilence(t *testing.T) {
	base := newMockProvider("this answer must never be produced")
	prov := &decidingMockProvider{
		mockAIProvider: base,
		decideErr:      errors.New("graph compile failed"),
	}
	f := setupDecideAutoChat(t, "langchain", prov)
	ctx, participationCh := startDecideFixture(t, f, engine.EventParticipation)

	_, err := f.chatMgr.SendMessage(ctx, f.roomID, "human", "let's talk about golang", repository.MessageTypeText)
	require.NoError(t, err)

	select {
	case e := <-participationCh:
		record, ok := e.Data.(*repository.DecisionRecord)
		require.True(t, ok)
		assert.Equal(t, "SILENCE", record.FinalAction)
		assert.Contains(t, record.Reasoning, "decide stage error")
	case <-time.After(5 * time.Second):
		t.Fatal("expected EventParticipation from decide-stage error fallback")
	}

	assert.Equal(t, 0, base.CallCount(), "decide-stage error must degrade to silence, not answer")
	assert.Nil(t, waitAgentMessage(t, f.chatMgr, f.roomID, 300*time.Millisecond))
}

// TestAutoChat_BuildReplyDecideContext_MemoryEnrichment proves the AutoChat
// decide context is enriched beyond the shared helper: recalled memories
// land in DecideContext.Memories, and the trigger/sender fields come from
// the triggering message.
func TestAutoChat_BuildReplyDecideContext_MemoryEnrichment(t *testing.T) {
	base := newMockProvider("unused")
	prov := &decidingMockProvider{
		mockAIProvider: base,
		decision:       &provider.ReplyDecision{Reply: false, Reason: "quiet"},
	}
	f := setupDecideAutoChat(t, "langchain", prov)

	ctx := context.Background()
	_, err := f.memManager.Store(ctx, f.agentID, memory.ScopeAgent, "knowledge", "golang scheduler internals notes", 0.8, nil)
	require.NoError(t, err)

	_, participationCh := startDecideFixture(t, f, engine.EventParticipation)

	// Single clean keyword: matches the persona (CONSIDER band) and doubles
	// as a safe FTS5 query for memory recall.
	_, err = f.chatMgr.SendMessage(ctx, f.roomID, "human", "golang", repository.MessageTypeText)
	require.NoError(t, err)

	select {
	case <-participationCh:
	case <-time.After(5 * time.Second):
		t.Fatal("expected EventParticipation from decide-stage evaluation")
	}

	require.NotNil(t, prov.lastCtx, "decide stage must receive a DecideContext")
	assert.Equal(t, "golang", prov.lastCtx.TriggerMessage)
	assert.NotEmpty(t, prov.lastCtx.SenderName)
	assert.NotEmpty(t, prov.lastCtx.ContextMessages)
	assert.NotEmpty(t, prov.lastCtx.Memories, "recalled memories must enrich the decide context")
}

// TestAutoChat_Consider_DirectAPI_MonologuePassContent covers the legacy
// monologue's [PASS]-content guard: a REPLY verdict whose drafted content is
// a bare [PASS] is treated as silence with EventAgentPassed, never posted.
func TestAutoChat_Consider_DirectAPI_MonologuePassContent(t *testing.T) {
	prov := &recordingMockProvider{
		response: `{"thinking":"nothing new","action":"REPLY","reason":"forced","content":"[PASS]"}`,
	}
	f := setupDecideAutoChat(t, "openai", prov)
	ctx, passedCh := startDecideFixture(t, f, engine.EventAgentPassed)

	_, err := f.chatMgr.SendMessage(ctx, f.roomID, "human", "let's talk about golang", repository.MessageTypeText)
	require.NoError(t, err)

	select {
	case <-passedCh:
		// expected: [PASS] content honored as a pass
	case <-time.After(5 * time.Second):
		t.Fatal("expected EventAgentPassed from monologue [PASS] content")
	}

	assert.Nil(t, waitAgentMessage(t, f.chatMgr, f.roomID, 300*time.Millisecond), "[PASS] content must never be persisted")
	prompts := prov.Prompts()
	require.Len(t, prompts, 1)
	assert.Contains(t, prompts[0], "内心独白")
}

// --- EventDrivenScheduler: group decide-gate --------------------------------

// panicMockProvider is an answer-path provider that panics inside QuerySync,
// used to prove invokeAgentWithMsgID's deferred recover works.
type panicMockProvider struct{}

func (p *panicMockProvider) Name() string               { return "panic-mock" }
func (p *panicMockProvider) Ping(context.Context) error { return nil }
func (p *panicMockProvider) SupportsTools() bool        { return false }
func (p *panicMockProvider) Close() error               { return nil }
func (p *panicMockProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	panic("panicMockProvider exploded")
}

// registerDecidingAgent creates + registers an agent backed by a
// decidingMockProvider and joins it to the room.
func registerDecidingAgent(t *testing.T, db *storage.DB, corpID, roomID string, chatMgr *engine.ChatRoomManager, registry *engine.AgentRegistry, prov provider.AIProvider) *repository.Agent {
	t.Helper()
	ag := createTestAgent(t, db, corpID, "Alice", "engineer", "IC")
	rt := agent.NewRuntime(agent.Profile{ID: ag.ID, Name: "Alice", Role: "engineer"}, prov, nil)
	require.NoError(t, registry.Register(rt))
	require.NoError(t, chatMgr.JoinRoom(context.Background(), roomID, ag.ID))
	return ag
}

// TestEventScheduler_DecideReply_ProceedsToAnswer proves a REPLY decision
// from the explicit decide stage falls through to the normal answer
// invocation on the event-scheduler group path.
func TestEventScheduler_DecideReply_ProceedsToAnswer(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, _ := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	base := newMockProvider("decide-approved answer")
	prov := &decidingMockProvider{
		mockAIProvider: base,
		decision:       &provider.ReplyDecision{Reply: true, Reason: "relevant"},
	}
	ag := registerDecidingAgent(t, db, corp.ID, room.ID, chatMgr, registry, prov)
	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "status update?", repository.MessageTypeText)
	require.NoError(t, err)

	sched := engine.NewEventDrivenScheduler(room.ID, engine.DefaultEventDrivenConfig(), chatMgr, taskMgr, registry, engine.NewEventBus())
	require.NoError(t, sched.RetryAgent(ctx, ag.ID, nil, "stream-msg-1"))

	assert.Equal(t, 1, prov.DecideCalls())
	assert.Equal(t, 1, base.CallCount())
	msgs, err := chatMgr.GetMessages(ctx, room.ID, 50)
	require.NoError(t, err)
	var found bool
	for _, m := range msgs {
		if m.SenderID == ag.ID && m.Content == "decide-approved answer" {
			found = true
		}
	}
	assert.True(t, found, "decide REPLY must post the answer")
}

// TestEventScheduler_DecideError_FailsOpen proves a decide-stage error on
// the event-scheduler path logs and proceeds to the answer (fail open).
func TestEventScheduler_DecideError_FailsOpen(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, _ := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	base := newMockProvider("fail-open answer")
	prov := &decidingMockProvider{
		mockAIProvider: base,
		decideErr:      errors.New("decide stage exploded"),
	}
	ag := registerDecidingAgent(t, db, corp.ID, room.ID, chatMgr, registry, prov)
	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "status update?", repository.MessageTypeText)
	require.NoError(t, err)

	sched := engine.NewEventDrivenScheduler(room.ID, engine.DefaultEventDrivenConfig(), chatMgr, taskMgr, registry, engine.NewEventBus())
	require.NoError(t, sched.RetryAgent(ctx, ag.ID, nil, "stream-msg-1"))

	assert.Equal(t, 1, prov.DecideCalls())
	assert.Equal(t, 1, base.CallCount(), "decide error must fail open to the answer path")
}

// TestEventScheduler_DecideGate_SkippedInDirectRoom proves the decide-stage
// gate applies to group rooms only: in a DM the deciding provider is never
// consulted and the agent always answers.
func TestEventScheduler_DecideGate_SkippedInDirectRoom(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, _ := setupEventSchedulerTest(t)
	ctx := context.Background()

	base := newMockProvider("dm answer")
	prov := &decidingMockProvider{
		mockAIProvider: base,
		decision:       &provider.ReplyDecision{Reply: false, Reason: "would silence in a group"},
	}
	ag := createTestAgent(t, db, corp.ID, "Alice", "engineer", "IC")
	rt := agent.NewRuntime(agent.Profile{ID: ag.ID, Name: "Alice", Role: "engineer"}, prov, nil)
	require.NoError(t, registry.Register(rt))

	dmRoom, err := chatMgr.FindOrCreateDM(ctx, ag.ID, "Alice")
	require.NoError(t, err)
	_, err = chatMgr.SendMessage(ctx, dmRoom.ID, "human", "hi alice", repository.MessageTypeText)
	require.NoError(t, err)

	sched := engine.NewEventDrivenScheduler(dmRoom.ID, engine.DefaultEventDrivenConfig(), chatMgr, taskMgr, registry, engine.NewEventBus())
	require.NoError(t, sched.RetryAgent(ctx, ag.ID, nil, "stream-msg-1"))

	assert.Equal(t, 0, prov.DecideCalls(), "DM rooms must skip the decide-stage gate")
	assert.Equal(t, 1, base.CallCount())
	msgs, err := chatMgr.GetMessages(ctx, dmRoom.ID, 50)
	require.NoError(t, err)
	var found bool
	for _, m := range msgs {
		if m.SenderID == ag.ID && m.Content == "dm answer" {
			found = true
		}
	}
	assert.True(t, found, "DM answer must be posted even though decide would silence")
}

// TestEventScheduler_GroupPass_SuppressesMessage covers the group-room
// [PASS] answer path: no message is persisted and EventAgentPassed fires.
func TestEventScheduler_GroupPass_SuppressesMessage(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)
	ag, _ := registerMockAgent(t, db, corp.ID, "Alice", "engineer", "IC", registry, "[PASS]")
	require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))
	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "any thoughts?", repository.MessageTypeText)
	require.NoError(t, err)

	passedCh := make(chan engine.Event, 1)
	eventBus.Subscribe(engine.EventAgentPassed, func(e engine.Event) { passedCh <- e })

	sched := engine.NewEventDrivenScheduler(room.ID, engine.DefaultEventDrivenConfig(), chatMgr, taskMgr, registry, eventBus)
	require.NoError(t, sched.RetryAgent(ctx, ag.ID, nil, "stream-msg-1"))

	select {
	case <-passedCh:
	case <-time.After(time.Second):
		t.Fatal("expected EventAgentPassed for group [PASS]")
	}
	msgs, err := chatMgr.GetMessages(ctx, room.ID, 50)
	require.NoError(t, err)
	for _, m := range msgs {
		assert.NotEqual(t, ag.ID, m.SenderID, "group [PASS] must not persist a message")
	}
}

// TestEventScheduler_DirectPass_StripsToken covers the DM [PASS]-with-content
// path: the token is stripped and the remaining content is posted.
func TestEventScheduler_DirectPass_StripsToken(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, _ := setupEventSchedulerTest(t)
	ctx := context.Background()

	ag, _ := registerMockAgent(t, db, corp.ID, "Alice", "engineer", "IC", registry, "[PASS] here is the real answer")
	dmRoom, err := chatMgr.FindOrCreateDM(ctx, ag.ID, "Alice")
	require.NoError(t, err)
	_, err = chatMgr.SendMessage(ctx, dmRoom.ID, "human", "hi alice", repository.MessageTypeText)
	require.NoError(t, err)

	sched := engine.NewEventDrivenScheduler(dmRoom.ID, engine.DefaultEventDrivenConfig(), chatMgr, taskMgr, registry, engine.NewEventBus())
	require.NoError(t, sched.RetryAgent(ctx, ag.ID, nil, "stream-msg-1"))

	msgs, err := chatMgr.GetMessages(ctx, dmRoom.ID, 50)
	require.NoError(t, err)
	var found bool
	for _, m := range msgs {
		if m.SenderID == ag.ID {
			found = true
			assert.Equal(t, "here is the real answer", m.Content, "the [PASS] token must be stripped in DMs")
		}
	}
	assert.True(t, found, "stripped DM reply must be posted")
}

// TestEventScheduler_DirectPass_BareTokenSuppressed covers the DM bare-PASS
// safety net: an agent that only emits [PASS] in a DM is suppressed (with a
// warning) rather than posting an empty message.
func TestEventScheduler_DirectPass_BareTokenSuppressed(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, _ := setupEventSchedulerTest(t)
	ctx := context.Background()

	ag, _ := registerMockAgent(t, db, corp.ID, "Alice", "engineer", "IC", registry, "[PASS]")
	dmRoom, err := chatMgr.FindOrCreateDM(ctx, ag.ID, "Alice")
	require.NoError(t, err)
	_, err = chatMgr.SendMessage(ctx, dmRoom.ID, "human", "hi alice", repository.MessageTypeText)
	require.NoError(t, err)

	sched := engine.NewEventDrivenScheduler(dmRoom.ID, engine.DefaultEventDrivenConfig(), chatMgr, taskMgr, registry, engine.NewEventBus())
	require.NoError(t, sched.RetryAgent(ctx, ag.ID, nil, "stream-msg-1"))

	msgs, err := chatMgr.GetMessages(ctx, dmRoom.ID, 50)
	require.NoError(t, err)
	for _, m := range msgs {
		assert.NotEqual(t, ag.ID, m.SenderID, "a bare [PASS] in a DM must not persist a message")
	}
}

// TestEventScheduler_InvokeAgent_NotFound covers the unknown-agent guard.
func TestEventScheduler_InvokeAgent_NotFound(t *testing.T) {
	_, _, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)
	sched := engine.NewEventDrivenScheduler("room-1", engine.DefaultEventDrivenConfig(), chatMgr, taskMgr, registry, eventBus)

	err := sched.RetryAgent(context.Background(), "ghost-agent", nil, "stream-msg-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "agent not found in registry")
}

// TestEventScheduler_InvokeAgent_PanicRecovered covers the deferred recover
// in invokeAgentWithMsgID: a panicking provider is converted into an error
// instead of crashing the scheduler.
func TestEventScheduler_InvokeAgent_PanicRecovered(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, _ := setupEventSchedulerTest(t)
	ctx := context.Background()

	room, err := chatMgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)
	ag := registerDecidingAgent(t, db, corp.ID, room.ID, chatMgr, registry, &panicMockProvider{})
	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "hello", repository.MessageTypeText)
	require.NoError(t, err)

	sched := engine.NewEventDrivenScheduler(room.ID, engine.DefaultEventDrivenConfig(), chatMgr, taskMgr, registry, engine.NewEventBus())
	err = sched.RetryAgent(ctx, ag.ID, nil, "stream-msg-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "panic")

	// The panic cleanup must reset the agent to idle.
	rt, ok := registry.Get(ag.ID)
	require.True(t, ok)
	assert.Equal(t, agent.StatusIdle, rt.GetStatus())
}
