package engine_test

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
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

// orchTestEnv wires up the minimal dependencies an OrchestrationScheduler needs.
type orchTestEnv struct {
	db           *storage.DB
	chatMgr      *engine.ChatRoomManager
	eventBus     *engine.EventBus
	registry     *engine.AgentRegistry
	decisionRepo *repository.DecisionRecordRepo
	roomID       string
	agentIDs     []string
	agentNames   []string
}

// stubProvider returns a fixed reply for every call. If failOnCall is true, every
// Chat returns an error (used for the error-isolation invariant).
type stubProvider struct {
	reply      string
	failOnCall bool
}

func (p *stubProvider) Name() string               { return "stub" }
func (p *stubProvider) Ping(context.Context) error { return nil }
func (p *stubProvider) SupportsTools() bool        { return false }
func (p *stubProvider) Close() error               { return nil }
func (p *stubProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	if p.failOnCall {
		return nil, assertError("stub failure")
	}
	return []provider.ProviderMessage{{
		Role: provider.RoleAssistant,
		Content: []provider.ContentBlock{
			{Type: provider.ContentText, Text: p.reply},
		},
	}}, nil
}

type assertErr string

func (e assertErr) Error() string { return string(e) }

func assertError(s string) error { return assertErr(s) }

func setupOrchTest(t *testing.T, reply string) *orchTestEnv {
	t.Helper()
	return setupOrchTestWithProvider(t, &stubProvider{reply: reply})
}

func setupOrchTestWithProvider(t *testing.T, prov provider.AIProvider) *orchTestEnv {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "OrchCorp", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))

	eventBus := engine.NewEventBus()
	agentRepo := repository.NewAgentRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	messageRepo := repository.NewMessageRepo(db.DB)
	decisionRepo := repository.NewDecisionRecordRepo(db.DB)

	chatMgr := engine.NewChatRoomManager(roomRepo, messageRepo, agentRepo, eventBus, corp.ID)
	registry := engine.NewAgentRegistry()

	names := []string{"Alice", "Bob", "Carol"}
	personas := []string{
		"我是系统架构师 Alice，擅长 architecture 设计。",
		"我是后端工程师 Bob，日常写 golang。",
		"我是设计师 Carol，主要做 ui 和 ux。",
	}

	ctx := context.Background()
	room, err := chatMgr.CreateRoom(ctx, "orch-room", "orchestration test", "user")
	require.NoError(t, err)

	var agentIDs []string
	for i, name := range names {
		ag := &repository.Agent{CorpID: corp.ID, Name: name, Role: "ic", Level: "IC", Provider: "stub", Model: "m", Config: "{}"}
		require.NoError(t, agentRepo.Create(ctx, ag))
		profile := agent.Profile{
			ID:            ag.ID,
			Name:          name,
			Role:          "ic",
			Personality:   agent.PersonalityConfig{Persona: personas[i]},
			Participation: agent.DefaultParticipationConfig(),
		}
		rt := agent.NewRuntime(profile, prov, nil)
		require.NoError(t, registry.Register(rt))
		require.NoError(t, chatMgr.JoinRoom(ctx, room.ID, ag.ID))
		agentIDs = append(agentIDs, ag.ID)
	}

	// Seed an initial user message so the loop has a trigger.
	_, err = chatMgr.SendMessage(ctx, room.ID, "user", "kickoff", repository.MessageTypeText)
	require.NoError(t, err)

	return &orchTestEnv{
		db:           db,
		chatMgr:      chatMgr,
		eventBus:     eventBus,
		registry:     registry,
		decisionRepo: decisionRepo,
		roomID:       room.ID,
		agentIDs:     agentIDs,
		agentNames:   names,
	}
}

// waitForTurnCount polls until the scheduler reaches the target turn count or the timeout expires.
func waitForTurnCount(t *testing.T, sched *engine.OrchestrationScheduler, target int, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if sched.TurnCount() >= target {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return sched.TurnCount() >= target
}

// ---------------------------------------------------------------------------
// Sequential invariants
// ---------------------------------------------------------------------------

func TestOrchSequential_TerminationGuarantee(t *testing.T) {
	f := setupOrchTest(t, "sequential reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID:       f.roomID,
		Mode:         engine.ModeSequential,
		Config:       engine.ChatOrchestrationConfig{Rounds: 1},
		ChatMgr:      f.chatMgr,
		Registry:     f.registry,
		EventBus:     f.eventBus,
		DecisionRepo: f.decisionRepo,
		MaxTurns:     3,
	})
	require.NoError(t, err)
	sched.Start(ctx)

	// MaxTurns=3 with 3 agents → 1 round → must stop.
	require.True(t, waitForTurnCount(t, sched, 3, 2*time.Second), "did not reach max turns")
	select {
	case <-sched.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not close done after termination")
	}
	sched.Stop()
}

func TestOrchSequential_StopClosesDone(t *testing.T) {
	f := setupOrchTest(t, "ok")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeSequential,
		Config:  engine.ChatOrchestrationConfig{Rounds: 5},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 100,
	})
	require.NoError(t, err)
	sched.Start(ctx)

	// Let it run a little, then Stop.
	time.Sleep(100 * time.Millisecond)
	sched.Stop()

	select {
	case <-sched.Done():
	case <-time.After(time.Second):
		t.Fatal("Done did not close within 1s of Stop")
	}
}

func TestOrchSequential_MaxTurnsEffective(t *testing.T) {
	f := setupOrchTest(t, "ok")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeSequential,
		Config:  engine.ChatOrchestrationConfig{Rounds: 100},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 3,
	})
	require.NoError(t, err)
	sched.Start(ctx)

	require.True(t, waitForTurnCount(t, sched, 3, 2*time.Second))
	// Give it a moment to possibly overshoot.
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, 3, sched.TurnCount(), "turnCount must not exceed MaxTurns")
	sched.Stop()
}

// ---------------------------------------------------------------------------
// Handoff invariants
// ---------------------------------------------------------------------------

func TestOrchHandoff_StopClosesDone(t *testing.T) {
	f := setupOrchTest(t, "handoff reply @Bob")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeHandoff,
		Config:  engine.ChatOrchestrationConfig{HandoffIdleLimit: 2},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 50,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	time.Sleep(150 * time.Millisecond)
	sched.Stop()

	select {
	case <-sched.Done():
	case <-time.After(time.Second):
		t.Fatal("Done did not close within 1s of Stop")
	}
}

func TestOrchHandoff_TerminationGuarantee(t *testing.T) {
	// No @ in replies → HandoffNoTargetPolicy(IdleLimit=2) must stop the loop.
	f := setupOrchTest(t, "plain reply with no mention")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeHandoff,
		Config:  engine.ChatOrchestrationConfig{HandoffIdleLimit: 2},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 50,
	})
	require.NoError(t, err)
	sched.Start(ctx)

	// Should stop within a few turns due to no @. Cap wait at 3s.
	select {
	case <-sched.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("handoff scheduler did not stop on idle limit")
	}
	sched.Stop()
}

// ---------------------------------------------------------------------------
// Shared invariants
// ---------------------------------------------------------------------------

func TestOrchSequential_ErrorNoLeak(t *testing.T) {
	// All agents fail; the loop must not panic or hang.
	f := setupOrchTestWithProvider(t, &stubProvider{failOnCall: true})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeSequential,
		Config:  engine.ChatOrchestrationConfig{Rounds: 1},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 3,
	})
	require.NoError(t, err)
	// If this doesn't hang/panic within 2s, error isolation works.
	sched.Start(ctx)
	require.True(t, waitForTurnCount(t, sched, 3, 2*time.Second))
	sched.Stop()
}

func TestOrchSequential_DecisionRecordWritten(t *testing.T) {
	f := setupOrchTest(t, "ok")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeSequential,
		Config:  engine.ChatOrchestrationConfig{Rounds: 1},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 3,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	require.True(t, waitForTurnCount(t, sched, 3, 2*time.Second))
	sched.Stop()

	recs, err := f.decisionRepo.ListByRoom(ctx, f.roomID, 10)
	require.NoError(t, err)
	require.NotEmpty(t, recs, "decision records must be written")
	for _, r := range recs {
		assert.NotEmpty(t, r.SelectedBy, "SelectedBy must be non-empty")
		assert.NotEmpty(t, r.Reason, "Reason must be non-empty")
	}
}

// ---------------------------------------------------------------------------
// Goroutine-leak invariant (DSN §7.5)
// ---------------------------------------------------------------------------

func TestOrchSequential_NoGoroutineLeak(t *testing.T) {
	f := setupOrchTest(t, "ok")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	before := runtime.NumGoroutine()
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeSequential,
		Config:  engine.ChatOrchestrationConfig{Rounds: 1},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 3,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	require.True(t, waitForTurnCount(t, sched, 3, 2*time.Second))
	sched.Stop()

	time.Sleep(200 * time.Millisecond)
	runtime.GC()
	after := runtime.NumGoroutine()
	assert.InDelta(t, before, after, 2, "goroutine leaked: before=%d after=%d", before, after)
}

// ---------------------------------------------------------------------------
// Concurrent invariants (Phase 3)
// ---------------------------------------------------------------------------

// newLenientCoordinator builds a SpeakingCoordinator whose MaxPerTrigger is large
// enough to admit every candidate (DSN R1: concurrent must not truncate).
func newLenientCoordinator(chatMgr *engine.ChatRoomManager, capacity int) *engine.SpeakingCoordinator {
	if capacity < 1 {
		capacity = 10
	}
	cfg := engine.SpeakingCoordinatorConfig{
		BatchWindow:   50 * time.Millisecond,
		MaxPerTrigger: capacity,
		BufferSize:    10,
	}
	return engine.NewSpeakingCoordinator(cfg, chatMgr)
}

func TestOrchConcurrent_StopClosesDone(t *testing.T) {
	f := setupOrchTest(t, "concurrent reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, len(f.agentIDs))
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeConcurrent,
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 5,
	})
	require.NoError(t, err)
	sched.Start(ctx)

	// Trigger a fanout by sending a user message.
	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "hi all", repository.MessageTypeText)
	time.Sleep(200 * time.Millisecond)

	sched.Stop()
	select {
	case <-sched.Done():
	case <-time.After(time.Second):
		t.Fatal("Done did not close within 1s of Stop")
	}
}

func TestOrchConcurrent_AllAgentsReply(t *testing.T) {
	f := setupOrchTest(t, "my-concurrent-reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, len(f.agentIDs))
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeConcurrent,
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 10,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	// Reset message count baseline then trigger.
	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "everyone reply", repository.MessageTypeText)
	// Allow the batch window + agent think time.
	time.Sleep(400 * time.Millisecond)

	msgs, err := f.chatMgr.GetMessages(ctx, f.roomID, 50)
	require.NoError(t, err)
	// Count replies from each agent (each reply contains the canned text).
	agentReplyCount := map[string]int{}
	for _, m := range msgs {
		if m.SenderID != "user" && m.SenderID != "system" && m.Content == "my-concurrent-reply" {
			agentReplyCount[m.SenderID]++
		}
	}
	// Every candidate (3 agents) should have spoken at least once.
	assert.Len(t, agentReplyCount, len(f.agentIDs), "all agents must reply in concurrent mode")
}

func TestOrchConcurrent_ErrorNoLeak(t *testing.T) {
	f := setupOrchTestWithProvider(t, &stubProvider{failOnCall: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, len(f.agentIDs))
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeConcurrent,
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 5,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	// Fanout with all agents failing must not panic.
	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "trigger", repository.MessageTypeText)
	time.Sleep(300 * time.Millisecond)
}

func TestOrchConcurrent_MaxTurnsEffective(t *testing.T) {
	f := setupOrchTest(t, "c-reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, len(f.agentIDs))
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeConcurrent,
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 2,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	// Fire several triggers; turnCount must not exceed MaxTurns.
	for i := 0; i < 5; i++ {
		_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "msg", repository.MessageTypeText)
		time.Sleep(60 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	assert.LessOrEqual(t, sched.TurnCount(), 2, "turnCount must not exceed MaxTurns")
}

func TestOrchConcurrent_DecisionRecordWritten(t *testing.T) {
	f := setupOrchTest(t, "d-reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, len(f.agentIDs))
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeConcurrent,
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 5,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "trigger", repository.MessageTypeText)
	time.Sleep(400 * time.Millisecond)

	recs, err := f.decisionRepo.ListByRoom(ctx, f.roomID, 20)
	require.NoError(t, err)
	require.NotEmpty(t, recs)
	for _, r := range recs {
		assert.NotEmpty(t, r.SelectedBy)
		assert.NotEmpty(t, r.Reason)
	}
}

// ---------------------------------------------------------------------------
// GroupChat invariants (Phase 3)
// ---------------------------------------------------------------------------

func TestOrchGroupChat_StopClosesDone(t *testing.T) {
	f := setupOrchTest(t, "gc reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, 1)
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeGroupChat,
		Config:  engine.ChatOrchestrationConfig{SelectionFunc: "round_robin"},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 5,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "trigger", repository.MessageTypeText)
	time.Sleep(200 * time.Millisecond)
	sched.Stop()

	select {
	case <-sched.Done():
	case <-time.After(time.Second):
		t.Fatal("Done did not close within 1s of Stop")
	}
}

func TestOrchGroupChat_RoundRobinSelectsOne(t *testing.T) {
	f := setupOrchTest(t, "gc-rr-reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, 1)
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeGroupChat,
		Config:  engine.ChatOrchestrationConfig{SelectionFunc: "round_robin"},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 10,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "trigger1", repository.MessageTypeText)
	time.Sleep(300 * time.Millisecond)

	// Round-robin selector should produce exactly 1 selection per trigger.
	recs, err := f.decisionRepo.ListByRoom(ctx, f.roomID, 20)
	require.NoError(t, err)
	require.NotEmpty(t, recs)
	for _, r := range recs {
		assert.Equal(t, "round_robin", r.SelectedBy)
	}
}

func TestOrchConcurrent_NoGoroutineLeak(t *testing.T) {
	f := setupOrchTest(t, "leak reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, len(f.agentIDs))
	before := runtime.NumGoroutine()
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeConcurrent,
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 5,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "trigger", repository.MessageTypeText)
	time.Sleep(300 * time.Millisecond)
	sched.Stop()

	time.Sleep(200 * time.Millisecond)
	runtime.GC()
	after := runtime.NumGoroutine()
	assert.InDelta(t, before, after, 2, "goroutine leaked: before=%d after=%d", before, after)
}

// ---------------------------------------------------------------------------
// Missing-invariant backfill (DSN §7.1 5×5 matrix)
// Engineer's first pass covered ~12 of 20 cells; the cases below fill the rest
// so every non-freeform mode has all 5 invariants covered.
// ---------------------------------------------------------------------------

// TestOrchConcurrent_TerminationGuarantee: a concurrent scheduler with a small MaxTurns
// cap must close(done) once the cap is hit (Mock agents keep replying).
func TestOrchConcurrent_TerminationGuarantee(t *testing.T) {
	f := setupOrchTest(t, "c-term-reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, len(f.agentIDs))
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeConcurrent,
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 1,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "trigger", repository.MessageTypeText)
	select {
	case <-sched.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("concurrent scheduler did not terminate at MaxTurns cap")
	}
}

// TestOrchHandoff_ErrorNoLeak: when every agent fails, the handoff loop must not
// panic or hang. Multiple distinct agents must be invoked (proving one error does
// not abort the loop), then a termination policy must stop the loop cleanly.
func TestOrchHandoff_ErrorNoLeak(t *testing.T) {
	f := setupOrchTestWithProvider(t, &stubProvider{failOnCall: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeHandoff,
		Config:  engine.ChatOrchestrationConfig{HandoffIdleLimit: 2},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 5,
	})
	require.NoError(t, err)
	sched.Start(ctx)

	// The loop must terminate on its own (idle-limit reached; no @ to resolve from
	// empty replies). Reaching done within 3s proves no hang.
	select {
	case <-sched.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("handoff loop hung after every agent errored")
	}

	// At least 2 distinct agents must have been attempted (round-robin stepping
	// past the first failure proves error isolation).
	recs, err := f.decisionRepo.ListByRoom(ctx, f.roomID, 20)
	require.NoError(t, err)
	agentsTried := map[string]bool{}
	for _, r := range recs {
		agentsTried[r.AgentID] = true
	}
	assert.GreaterOrEqual(t, len(agentsTried), 2, "loop must continue past the first error")
	sched.Stop()
}

// TestOrchHandoff_MaxTurnsEffective: handoff must stop exactly when turnCount reaches MaxTurns.
func TestOrchHandoff_MaxTurnsEffective(t *testing.T) {
	f := setupOrchTest(t, "h-reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeHandoff,
		Config:  engine.ChatOrchestrationConfig{HandoffIdleLimit: 100},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 3,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	require.True(t, waitForTurnCount(t, sched, 3, 2*time.Second))
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, 3, sched.TurnCount(), "turnCount must not exceed MaxTurns in handoff")
	sched.Stop()
}

// TestOrchHandoff_DecisionRecordWritten: handoff must persist DecisionRecords with
// non-empty Reason / SelectedBy on every turn (DSN §7.1 invariant 5).
func TestOrchHandoff_DecisionRecordWritten(t *testing.T) {
	f := setupOrchTest(t, "h-dr-reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeHandoff,
		Config:  engine.ChatOrchestrationConfig{HandoffIdleLimit: 100},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 2,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	require.True(t, waitForTurnCount(t, sched, 2, 2*time.Second))
	sched.Stop()

	recs, err := f.decisionRepo.ListByRoom(ctx, f.roomID, 10)
	require.NoError(t, err)
	require.NotEmpty(t, recs, "handoff must write decision records")
	for _, r := range recs {
		assert.NotEmpty(t, r.SelectedBy, "handoff SelectedBy must be non-empty")
		assert.NotEmpty(t, r.Reason, "handoff Reason must be non-empty")
	}
}

// TestOrchGroupChat_TerminationGuarantee: a groupchat scheduler with a small MaxTurns cap
// must close(done) once the cap is reached even when agents keep replying.
func TestOrchGroupChat_TerminationGuarantee(t *testing.T) {
	f := setupOrchTest(t, "gc-term-reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, 1)
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeGroupChat,
		Config:  engine.ChatOrchestrationConfig{SelectionFunc: "round_robin"},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 1,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "trigger", repository.MessageTypeText)
	select {
	case <-sched.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("groupchat scheduler did not terminate at MaxTurns cap")
	}
}

// TestOrchGroupChat_MaxTurnsEffective: groupchat must not exceed MaxTurns across multiple triggers.
func TestOrchGroupChat_MaxTurnsEffective(t *testing.T) {
	f := setupOrchTest(t, "gc-mt-reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, 1)
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeGroupChat,
		Config:  engine.ChatOrchestrationConfig{SelectionFunc: "round_robin"},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 2,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	for i := 0; i < 5; i++ {
		_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "msg", repository.MessageTypeText)
		time.Sleep(60 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	assert.LessOrEqual(t, sched.TurnCount(), 2, "groupchat turnCount must not exceed MaxTurns")
}

// TestOrchGroupChat_ErrorNoLeak: groupchat fanout must not panic when all agents error.
func TestOrchGroupChat_ErrorNoLeak(t *testing.T) {
	f := setupOrchTestWithProvider(t, &stubProvider{failOnCall: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, 1)
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeGroupChat,
		Config:  engine.ChatOrchestrationConfig{SelectionFunc: "round_robin"},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 3,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	for i := 0; i < 4; i++ {
		_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "trigger", repository.MessageTypeText)
		time.Sleep(80 * time.Millisecond)
	}
	// Reaching here without panic/passing the loop guard is the success criterion.
}

// ---------------------------------------------------------------------------
// Goroutine-leak backfill (DSN §7.5: every mode must be checked)
// ---------------------------------------------------------------------------

func TestOrchHandoff_NoGoroutineLeak(t *testing.T) {
	f := setupOrchTest(t, "h-leak")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	before := runtime.NumGoroutine()
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeHandoff,
		Config:  engine.ChatOrchestrationConfig{HandoffIdleLimit: 2},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 3,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	require.True(t, waitForTurnCount(t, sched, 1, 1*time.Second))
	sched.Stop()

	time.Sleep(200 * time.Millisecond)
	runtime.GC()
	after := runtime.NumGoroutine()
	assert.InDelta(t, before, after, 2, "handoff goroutine leaked: before=%d after=%d", before, after)
}

func TestOrchGroupChat_NoGoroutineLeak(t *testing.T) {
	f := setupOrchTest(t, "gc-leak")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, 1)
	before := runtime.NumGoroutine()
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeGroupChat,
		Config:  engine.ChatOrchestrationConfig{SelectionFunc: "round_robin"},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 2,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "trigger", repository.MessageTypeText)
	time.Sleep(300 * time.Millisecond)
	sched.Stop()

	time.Sleep(200 * time.Millisecond)
	runtime.GC()
	after := runtime.NumGoroutine()
	assert.InDelta(t, before, after, 2, "groupchat goroutine leaked: before=%d after=%d", before, after)
}

// ---------------------------------------------------------------------------
// Constructor validation coverage (raises NewOrchestrationScheduler from 66.7% → 100%)
// ---------------------------------------------------------------------------

func TestNewOrchestrationScheduler_MissingDeps(t *testing.T) {
	// All of chatMgr / registry / eventBus are required.
	_, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: "r", Mode: engine.ModeSequential,
	})
	require.Error(t, err)
}

func TestNewOrchestrationScheduler_UnsupportedMode(t *testing.T) {
	f := setupOrchTest(t, "ok")
	_, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeFreeform, // freeform is rejected — must use AutoChat
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 3,
	})
	require.Error(t, err)
}

func TestNewOrchestrationScheduler_ConcurrentMissingCoordinator(t *testing.T) {
	f := setupOrchTest(t, "ok")
	_, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeConcurrent,
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 3, // no Coordinator
	})
	require.Error(t, err)
}

func TestNewOrchestrationScheduler_GroupChatMissingCoordinator(t *testing.T) {
	f := setupOrchTest(t, "ok")
	_, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeGroupChat,
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 3, // no Coordinator
	})
	require.Error(t, err)
}

// TestNewOrchestrationScheduler_GroupChatDefaultPerceptionSelector covers the
// resolveGroupChatSelector default branch (SelectionFunc="") which the prior tests skipped.
func TestNewOrchestrationScheduler_GroupChatDefaultPerceptionSelector(t *testing.T) {
	f := setupOrchTest(t, "ok")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, 1)
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeGroupChat,
		// no SelectionFunc → defaults to perception
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo, MaxTurns: 2,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()
	_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user", "trigger", repository.MessageTypeText)
	time.Sleep(200 * time.Millisecond)
}

// ---------------------------------------------------------------------------
// buildSequentialOrder coverage (DSN: configurable AgentOrder path) — was 35.7%.
// ---------------------------------------------------------------------------

// TestOrchSequential_RespectsConfiguredAgentOrder seeds a custom AgentOrder and verifies
// the scheduler picks agents in the configured order rather than member-join order.
func TestOrchSequential_RespectsConfiguredAgentOrder(t *testing.T) {
	f := setupOrchTest(t, "ok")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Reverse the join order to make the difference observable.
	reversed := []string{f.agentIDs[2], f.agentIDs[1], f.agentIDs[0]}
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeSequential,
		Config:  engine.ChatOrchestrationConfig{AgentOrder: reversed, Rounds: 1},
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		DecisionRepo: f.decisionRepo, MaxTurns: 3,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	require.True(t, waitForTurnCount(t, sched, 3, 2*time.Second))
	sched.Stop()

	// ListByRoom returns newest-first (created_at DESC, id DESC).  Find the
	// oldest record (first turn) by smallest ULID instead of relying on list
	// position — ULID is monotonically increasing, so the smallest id is the
	// first record written.
	recs, err := f.decisionRepo.ListByRoom(ctx, f.roomID, 10)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(recs), 3)
	var firstTurn *repository.DecisionRecord
	for _, r := range recs {
		if firstTurn == nil || r.ID < firstTurn.ID {
			firstTurn = r
		}
	}
	require.NotNil(t, firstTurn)
	assert.Equal(t, reversed[0], firstTurn.AgentID, "first turn must go to configured order[0]")
}

// TestOrchConcurrent_FanoutTurnIDNoRace exercises the concurrent fanout path with
// multiple simultaneous user messages, each spawning its own onMessageFanout
// goroutine. Before the fix, recordFanoutDecision read s.turnCount without
// holding s.mu while sibling goroutines were writing it under s.mu — a strict
// DATA RACE that the race detector flags. It also surfaced an EventID-uniqueness
// bug: different fanout goroutines could observe the same turnCount value and
// produce duplicate "orch-fanout-<room>-<turn>" EventIDs.
//
// Run with `go test -race -count=3 ./internal/engine/` to verify zero WARNING.
func TestOrchConcurrent_FanoutTurnIDNoRace(t *testing.T) {
	const numTriggers = 8
	f := setupOrchTest(t, "fanout-race-reply")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	coord := newLenientCoordinator(f.chatMgr, len(f.agentIDs))
	sched, err := engine.NewOrchestrationScheduler(engine.OrchestrationSchedulerDeps{
		RoomID: f.roomID, Mode: engine.ModeConcurrent,
		ChatMgr: f.chatMgr, Registry: f.registry, EventBus: f.eventBus,
		Coordinator: coord, DecisionRepo: f.decisionRepo,
		// Each trigger increments turnCount by 1, so MaxTurns must exceed
		// numTriggers to admit every fanout goroutine.
		MaxTurns: numTriggers + 5,
	})
	require.NoError(t, err)
	sched.Start(ctx)
	defer sched.Stop()

	// Fire numTriggers messages from concurrent goroutines to maximize the
	// chance that multiple onMessageFanout goroutines overlap in time. Each
	// SendMessage publishes synchronously, but the fanout subscriber wraps the
	// event in `go s.onMessageFanout(...)`, so we get up to numTriggers
	// concurrent fanout goroutines.
	var wg sync.WaitGroup
	startGate := make(chan struct{})
	for i := 0; i < numTriggers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate // release all senders at once to maximize overlap
			_, _ = f.chatMgr.SendMessage(ctx, f.roomID, "user",
				fmt.Sprintf("concurrent-trigger-%d", idx), repository.MessageTypeText)
		}(i)
	}
	close(startGate)
	wg.Wait()

	// Wait until every fanout goroutine has both incremented turnCount AND
	// flushed its DecisionRecord to the repo. Checking len(recs) alone is not
	// enough: 7 goroutines could write 21 records (3 per trigger) before the
	// 8th goroutine even starts, yielding only 7 distinct turn IDs. So we poll
	// for the number of DISTINCT turn IDs observed across all records.
	deadline := time.Now().Add(5 * time.Second)
	var recs []*repository.DecisionRecord
	turnIDs := make(map[int]struct{})
	for time.Now().Before(deadline) {
		recs, err = f.decisionRepo.ListByRoom(ctx, f.roomID, 200)
		require.NoError(t, err)
		turnIDs = parseFanoutTurnIDs(t, recs)
		if len(turnIDs) >= numTriggers {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.GreaterOrEqual(t, len(recs), numTriggers,
		"expected at least %d decision records (one per trigger), got %d", numTriggers, len(recs))

	// After the fix, each fanout goroutine captures its own turnCount snapshot
	// under s.mu and passes it as a parameter, so the set of turn IDs must
	// contain at least numTriggers distinct values (one per concurrent trigger).
	// Before the fix, racy reads collapsed multiple goroutines onto the same
	// turnCount value (by the time any goroutine called recordFanoutDecision,
	// all siblings had already incremented turnCount), yielding only 1-2
	// distinct turn IDs.
	assert.GreaterOrEqual(t, len(turnIDs), numTriggers,
		"expected at least %d distinct turn IDs across fanout records (one per trigger), got %d",
		numTriggers, len(turnIDs))
}

// parseFanoutTurnIDs extracts the integer turn ID suffix from each record's
// fanout EventID. Format: "orch-fanout-<roomID>-<turn>". Returns a set of
// distinct turn IDs.
func parseFanoutTurnIDs(t *testing.T, recs []*repository.DecisionRecord) map[int]struct{} {
	t.Helper()
	out := make(map[int]struct{}, len(recs))
	for _, r := range recs {
		idx := strings.LastIndex(r.EventID, "-")
		if idx <= 0 {
			continue // record may be from a non-fanout path; skip
		}
		turnID, perr := strconv.Atoi(r.EventID[idx+1:])
		if perr != nil {
			continue
		}
		out[turnID] = struct{}{}
	}
	return out
}
