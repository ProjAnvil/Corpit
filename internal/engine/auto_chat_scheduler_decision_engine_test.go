package engine_test

// DSN_44 §4.4/§4.5 — decision-engine interception on the CONSIDER branch.
// The fixture forces every non-mentioned message into CONSIDER
// (ReplyNowThreshold > 1, ConsiderThreshold = 0, no mention override) so the
// four interception paths are exercised deterministically.

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/decision"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubDecisionEngine implements decision.Engine with a canned result.
type stubDecisionEngine struct {
	name string
	res  *decision.Result
}

func (s *stubDecisionEngine) Name() string { return s.name }

func (s *stubDecisionEngine) Decide(_ context.Context, _ *decision.Request) *decision.Result {
	return s.res
}

// considerFixture forces CONSIDER for every broadcast message.
type considerFixture struct {
	*autoChatTestFixture
	decisionRepo *repository.DecisionRecordRepo
}

func setupConsiderFixture(t *testing.T) *considerFixture {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "DecisionCorp", Mission: "t", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))

	eventBus := engine.NewEventBus()
	agentRepo := repository.NewAgentRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	messageRepo := repository.NewMessageRepo(db.DB)

	chatMgr := engine.NewChatRoomManager(roomRepo, messageRepo, agentRepo, eventBus, corp.ID)
	registry := engine.NewAgentRegistry()
	socialGraph := engine.NewSocialGraph(engine.SocialGraphDeps{LegacyRepo: repository.NewSocialEdgeRepo(db.DB)})
	topicTracker := engine.NewTopicTracker(5, nil, nil, eventBus)

	room, err := chatMgr.CreateRoom(context.Background(), "Decision Room", "decision engine test", "system")
	require.NoError(t, err)

	// Participation tuned so ANY broadcast message lands in CONSIDER:
	// ReplyNowThreshold above the composite ceiling, ConsiderThreshold 0,
	// mention override off (mentions would otherwise force REPLY_NOW).
	participation := agent.DefaultParticipationConfig()
	participation.ReplyNowThreshold = 1.01
	participation.ConsiderThreshold = 0.0
	participation.MentionOverride = false

	agentIDs := []string{}
	for i, name := range []string{"甲", "乙"} {
		ag := &repository.Agent{CorpID: corp.ID, Name: name, Role: "工程师", Level: "IC"}
		require.NoError(t, agentRepo.Create(context.Background(), ag))
		profile := agent.Profile{
			ID:            ag.ID,
			Name:          name,
			Role:          "工程师",
			Personality:   agent.PersonalityConfig{Persona: "认真负责"},
			Participation: participation,
		}
		rt := agent.NewRuntime(profile, &testMockProvider{response: `{"thinking":"t","action":"REPLY","reason":"r","content":"我照常回答"}`}, nil)
		require.NoError(t, registry.Register(rt))
		require.NoError(t, chatMgr.JoinRoom(context.Background(), room.ID, ag.ID))
		_ = i
		agentIDs = append(agentIDs, ag.ID)
	}

	coordCfg := engine.DefaultSpeakingCoordinatorConfig()
	coordCfg.BatchWindow = 50 * time.Millisecond
	coordinator := engine.NewSpeakingCoordinator(coordCfg, chatMgr)

	return &considerFixture{
		autoChatTestFixture: &autoChatTestFixture{
			db:           db,
			chatMgr:      chatMgr,
			eventBus:     eventBus,
			registry:     registry,
			socialGraph:  socialGraph,
			topicTracker: topicTracker,
			coordinator:  coordinator,
			roomID:       room.ID,
			agentIDs:     agentIDs,
		},
		decisionRepo: repository.NewDecisionRecordRepo(db.DB),
	}
}

func (f *considerFixture) startScheduler(t *testing.T, eng *stubDecisionEngine, mode string) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f.coordinator.Start(ctx)

	cfg := engine.DefaultAutoChatConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	sched := engine.NewAutoChatScheduler(
		f.roomID, cfg, f.chatMgr, f.registry, f.eventBus,
		f.socialGraph, f.topicTracker, f.coordinator, nil, f.decisionRepo,
	)
	sched.WithDecisionEngineProvider(func() (decision.Engine, *decision.EngineConfig) {
		return eng, &decision.EngineConfig{
			Type:      decision.TypeSystemOne,
			Mode:      mode,
			Threshold: 0.6,
		}
	})
	sched.Start(ctx)
	t.Cleanup(func() {
		sched.Stop()
		f.coordinator.Stop()
		cancel()
	})
	return cancel
}

func TestDecisionEngine_ActiveLowConfidence_PassesSilently(t *testing.T) {
	f := setupConsiderFixture(t)
	f.startScheduler(t, &stubDecisionEngine{
		name: "stub",
		res:  &decision.Result{Reply: false, Probability: 0.14, LatencyMs: 5},
	}, decision.ModeActive)

	passes := 0
	sub := f.eventBus.Subscribe(engine.EventAgentPassed, func(ev engine.Event) {
		if data, ok := ev.Data.(map[string]string); ok && data["variant"] == "low_confidence" {
			passes++
		}
	})
	t.Cleanup(func() { f.eventBus.Unsubscribe(sub) })

	_, err := f.chatMgr.SendMessage(context.Background(), f.roomID, "human", "随便聊聊", repository.MessageTypeText)
	require.NoError(t, err)
	time.Sleep(600 * time.Millisecond)

	// No agent replies: the engine silenced every CONSIDER before any LLM call.
	agentSet := map[string]bool{f.agentIDs[0]: true, f.agentIDs[1]: true}
	msgs, err := f.chatMgr.GetMessages(context.Background(), f.roomID, 50)
	require.NoError(t, err)
	for _, m := range msgs {
		assert.False(t, agentSet[m.SenderID], "no agent reply expected on low confidence, got sender %s", m.SenderID)
	}

	records, err := f.decisionRepo.ListByRoom(context.Background(), f.roomID, 50)
	require.NoError(t, err)
	require.NotEmpty(t, records)
	for _, rec := range records {
		assert.Equal(t, "stub", rec.Engine)
		assert.Equal(t, decision.ModeActive, rec.EngineMode)
		assert.Equal(t, "SILENCE", rec.FinalAction)
		assert.InDelta(t, 0.14, rec.EngineProbability, 1e-9)
		assert.Contains(t, rec.Reasoning, "low confidence")
	}
	assert.GreaterOrEqual(t, passes, 1, "low-confidence pass event must fire")
}

func TestDecisionEngine_ActiveReply_GeneratesViaMainAgent(t *testing.T) {
	f := setupConsiderFixture(t)
	f.startScheduler(t, &stubDecisionEngine{
		name: "stub",
		res:  &decision.Result{Reply: true, Probability: 0.97, LatencyMs: 5},
	}, decision.ModeActive)

	_, err := f.chatMgr.SendMessage(context.Background(), f.roomID, "human", "数据库查询很慢", repository.MessageTypeText)
	require.NoError(t, err)
	time.Sleep(800 * time.Millisecond)

	// The engine green-lit the reply; the mock provider drafts it.
	agentSet := map[string]bool{f.agentIDs[0]: true, f.agentIDs[1]: true}
	msgs, err := f.chatMgr.GetMessages(context.Background(), f.roomID, 50)
	require.NoError(t, err)
	replied := false
	for _, m := range msgs {
		if agentSet[m.SenderID] {
			replied = true
		}
	}
	assert.True(t, replied, "high-confidence verdict must fall through to the answer path")

	records, err := f.decisionRepo.ListByRoom(context.Background(), f.roomID, 50)
	require.NoError(t, err)
	require.NotEmpty(t, records)
	for _, rec := range records {
		assert.Equal(t, decision.ModeActive, rec.EngineMode)
		assert.Equal(t, "REPLY", rec.MonologueAction)
	}
}

func TestDecisionEngine_Shadow_RecordsButFallsThrough(t *testing.T) {
	f := setupConsiderFixture(t)
	// Shadow verdict says silence; the legacy path (mock provider) will
	// still reply — both sides land in the same record.
	f.startScheduler(t, &stubDecisionEngine{
		name: "stub",
		res:  &decision.Result{Reply: false, Probability: 0.30, LatencyMs: 5},
	}, decision.ModeShadow)

	_, err := f.chatMgr.SendMessage(context.Background(), f.roomID, "human", "数据库查询很慢", repository.MessageTypeText)
	require.NoError(t, err)
	time.Sleep(800 * time.Millisecond)

	agentSet := map[string]bool{f.agentIDs[0]: true, f.agentIDs[1]: true}
	msgs, err := f.chatMgr.GetMessages(context.Background(), f.roomID, 50)
	require.NoError(t, err)
	replied := false
	for _, m := range msgs {
		if agentSet[m.SenderID] {
			replied = true
		}
	}
	assert.True(t, replied, "shadow mode must not change the original path")

	records, err := f.decisionRepo.ListByRoom(context.Background(), f.roomID, 50)
	require.NoError(t, err)
	require.NotEmpty(t, records)
	for _, rec := range records {
		assert.Equal(t, "stub", rec.Engine)
		assert.Equal(t, decision.ModeShadow, rec.EngineMode)
		assert.InDelta(t, 0.30, rec.EngineProbability, 1e-9)
		assert.Contains(t, rec.Reason, "decision engine shadow")
		// original-path verdict coexists for agreement analysis
		assert.NotEmpty(t, rec.FinalAction)
	}
}

func TestDecisionEngine_Error_SilencesWithVisiblePass(t *testing.T) {
	f := setupConsiderFixture(t)
	f.startScheduler(t, &stubDecisionEngine{
		name: "stub",
		res:  &decision.Result{Err: assert.AnError},
	}, decision.ModeActive)

	errPasses := 0
	sub := f.eventBus.Subscribe(engine.EventAgentPassed, func(ev engine.Event) {
		if data, ok := ev.Data.(map[string]string); ok && data["variant"] == "engine_error" {
			errPasses++
		}
	})
	t.Cleanup(func() { f.eventBus.Unsubscribe(sub) })

	_, err := f.chatMgr.SendMessage(context.Background(), f.roomID, "human", "数据库查询很慢", repository.MessageTypeText)
	require.NoError(t, err)
	time.Sleep(600 * time.Millisecond)

	agentSet := map[string]bool{f.agentIDs[0]: true, f.agentIDs[1]: true}
	msgs, err := f.chatMgr.GetMessages(context.Background(), f.roomID, 50)
	require.NoError(t, err)
	for _, m := range msgs {
		assert.False(t, agentSet[m.SenderID], "engine failure silences — never falls back to the main model, got sender %s", m.SenderID)
	}

	records, err := f.decisionRepo.ListByRoom(context.Background(), f.roomID, 50)
	require.NoError(t, err)
	require.NotEmpty(t, records)
	for _, rec := range records {
		assert.Equal(t, "error", rec.EngineMode)
		assert.Equal(t, "SILENCE", rec.FinalAction)
		assert.Contains(t, rec.Reasoning, "decision engine error")
	}
	assert.GreaterOrEqual(t, errPasses, 1, "engine_error pass event must fire")
}

func TestDecisionEngine_Builtin_ZeroConfigIsNoop(t *testing.T) {
	// A bare engine has no decision segment: the live config reads builtin
	// and DecisionEngine returns the no-op sentinel (every pre-DSN_44
	// scheduler test exercises this fall-through end to end).
	eng := &engine.Engine{}
	cfg := eng.DecisionEngineConfig()
	assert.True(t, cfg.IsBuiltin())
	assert.Equal(t, decision.TypeBuiltin, eng.DecisionEngine().Name())

	// Hot-swap round trip: systemone → back to builtin.
	eng.SetDecisionEngine(&decision.EngineConfig{
		Type:      decision.TypeSystemOne,
		Mode:      decision.ModeShadow,
		SystemOne: &decision.SystemOneOptions{Backend: decision.BackendOllama},
	})
	assert.Equal(t, decision.TypeSystemOne, eng.DecisionEngineConfig().Type)
	eng.SetDecisionEngine(nil)
	assert.True(t, eng.DecisionEngineConfig().IsBuiltin())
}

func TestCorpConfig_DecisionAndMemorySegmentsCoexist(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()
	corp, err := eng.CorpManager.CreateCorp(ctx, "SegCorp", "m")
	require.NoError(t, err)

	require.NoError(t, eng.CorpManager.UpdateCorpMemoryEngine(ctx, corp.ID, &memory.EngineConfig{Type: string(memory.EngineTypeLadyM)}))
	require.NoError(t, eng.CorpManager.UpdateCorpDecisionEngine(ctx, corp.ID, &decision.EngineConfig{
		Type:      decision.TypeSystemOne,
		Mode:      decision.ModeShadow,
		SystemOne: &decision.SystemOneOptions{Backend: decision.BackendOllama},
	}))

	// The decision write must not wipe the memory segment (pre-DSN_44 the
	// column was whole-replaced on every memory PATCH; segment merge keeps
	// both).
	mcfg, err := eng.CorpManager.GetCorpMemoryEngine(ctx, corp.ID)
	require.NoError(t, err)
	assert.Equal(t, string(memory.EngineTypeLadyM), mcfg.Type)

	// And the reverse: clearing the memory segment keeps the decision one.
	require.NoError(t, eng.CorpManager.UpdateCorpMemoryEngine(ctx, corp.ID, nil))
	dcfg, err := eng.CorpManager.GetCorpDecisionEngine(ctx, corp.ID)
	require.NoError(t, err)
	assert.Equal(t, decision.TypeSystemOne, dcfg.Type)
	assert.Equal(t, decision.ModeShadow, dcfg.Mode)
}

func TestDecisionEngine_ShadowError_NeverAltersBehavior(t *testing.T) {
	// Shadow mode's contract is absolute: even an engine failure must not
	// change the outcome — the legacy path still runs, and the failure is
	// only annotated on the record (engine_mode=error).
	f := setupConsiderFixture(t)
	f.startScheduler(t, &stubDecisionEngine{
		name: "stub",
		res:  &decision.Result{Err: assert.AnError},
	}, decision.ModeShadow)

	_, err := f.chatMgr.SendMessage(context.Background(), f.roomID, "human", "数据库查询很慢", repository.MessageTypeText)
	require.NoError(t, err)
	time.Sleep(800 * time.Millisecond)

	// The legacy path replied despite the engine error.
	agentSet := map[string]bool{f.agentIDs[0]: true, f.agentIDs[1]: true}
	msgs, err := f.chatMgr.GetMessages(context.Background(), f.roomID, 50)
	require.NoError(t, err)
	replied := false
	for _, m := range msgs {
		if agentSet[m.SenderID] {
			replied = true
		}
	}
	assert.True(t, replied, "shadow mode must swallow engine errors without silencing anyone")

	records, err := f.decisionRepo.ListByRoom(context.Background(), f.roomID, 50)
	require.NoError(t, err)
	require.NotEmpty(t, records)
	for _, rec := range records {
		assert.Equal(t, "error", rec.EngineMode)
		assert.Contains(t, rec.Reason, "shadow call failed")
	}
}
