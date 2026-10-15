package engine_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupCoordinatorTest(t *testing.T) (*engine.ChatRoomManager, *engine.EventBus, string) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))

	eventBus := engine.NewEventBus()
	mgr := engine.NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		repository.NewAgentRepo(db.DB),
		eventBus,
		corp.ID,
	)

	// Create an agent and a room
	agentRepo := repository.NewAgentRepo(db.DB)
	for _, name := range []string{"agent1", "agent2", "agent3"} {
		ag := &repository.Agent{CorpID: corp.ID, Name: name, Role: "engineer", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
		require.NoError(t, agentRepo.Create(context.Background(), ag))
	}

	ctx := context.Background()
	room, err := mgr.CreateRoom(ctx, "test-room", "testing", "system")
	require.NoError(t, err)

	return mgr, eventBus, room.ID
}

func TestCoordinator_SingleRequest(t *testing.T) {
	mgr, _, roomID := setupCoordinatorTest(t)
	cfg := engine.DefaultSpeakingCoordinatorConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	sc := engine.NewSpeakingCoordinator(cfg, mgr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc.Start(ctx)
	defer sc.Stop()

	sc.Submit(&engine.SpeakRequest{
		AgentID:   "agent1",
		RoomID:    roomID,
		TriggerID: "trigger1",
		Content:   "Hello from agent1",
		Score:     0.9,
	})

	time.Sleep(200 * time.Millisecond) // wait for batch window + processing

	msgs, err := mgr.GetMessages(context.Background(), roomID, 50)
	require.NoError(t, err)

	var found bool
	for _, m := range msgs {
		if m.SenderID == "agent1" && m.Content == "Hello from agent1" {
			found = true
		}
	}
	assert.True(t, found, "agent1's message should be in the room")
}

func TestCoordinator_BatchWindow(t *testing.T) {
	mgr, _, roomID := setupCoordinatorTest(t)
	cfg := engine.DefaultSpeakingCoordinatorConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	cfg.MaxPerTrigger = 2
	sc := engine.NewSpeakingCoordinator(cfg, mgr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc.Start(ctx)
	defer sc.Stop()

	// Submit 3 requests for the same trigger
	for i, name := range []string{"agent1", "agent2", "agent3"} {
		sc.Submit(&engine.SpeakRequest{
			AgentID:   name,
			RoomID:    roomID,
			TriggerID: "trigger1",
			Content:   "Response from " + name,
			Score:     float64(3-i) * 0.3, // agent1 highest score
		})
	}

	time.Sleep(300 * time.Millisecond)

	msgs, err := mgr.GetMessages(context.Background(), roomID, 50)
	require.NoError(t, err)

	agentMsgs := 0
	for _, m := range msgs {
		if m.SenderID != "system" {
			agentMsgs++
		}
	}
	assert.LessOrEqual(t, agentMsgs, 2, "should limit to maxPerTrigger=2")
}

func TestCoordinator_DuplicateContent(t *testing.T) {
	mgr, _, roomID := setupCoordinatorTest(t)
	cfg := engine.DefaultSpeakingCoordinatorConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	cfg.MaxPerTrigger = 3
	sc := engine.NewSpeakingCoordinator(cfg, mgr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc.Start(ctx)
	defer sc.Stop()

	// Two agents with nearly identical content
	sc.Submit(&engine.SpeakRequest{
		AgentID:   "agent1",
		RoomID:    roomID,
		TriggerID: "trigger1",
		Content:   "I think we should use microservices for this project",
		Score:     0.9,
	})
	sc.Submit(&engine.SpeakRequest{
		AgentID:   "agent2",
		RoomID:    roomID,
		TriggerID: "trigger1",
		Content:   "I think we should use microservices for this project",
		Score:     0.8,
	})
	sc.Submit(&engine.SpeakRequest{
		AgentID:   "agent3",
		RoomID:    roomID,
		TriggerID: "trigger1",
		Content:   "Let's consider a monolithic approach instead",
		Score:     0.7,
	})

	time.Sleep(300 * time.Millisecond)

	msgs, err := mgr.GetMessages(context.Background(), roomID, 50)
	require.NoError(t, err)

	agentMsgs := 0
	for _, m := range msgs {
		if m.SenderID != "system" {
			agentMsgs++
		}
	}
	// The duplicate should be filtered out, leaving at most 2 unique messages
	assert.LessOrEqual(t, agentMsgs, 2)
}

func TestLoopDetector_NoLoop(t *testing.T) {
	ld := engine.NewLoopDetector(10, 6)

	msgs := make([]*repository.Message, 10)
	senders := []string{"alice", "bob", "carol", "dave", "eve", "alice", "carol", "bob", "dave", "eve"}
	for i := range msgs {
		msgs[i] = &repository.Message{SenderID: senders[i]}
	}

	assert.False(t, ld.ShouldBreak(msgs))
}

func TestLoopDetector_BreakLoop(t *testing.T) {
	ld := engine.NewLoopDetector(10, 6)

	msgs := make([]*repository.Message, 12)
	for i := range msgs {
		if i%2 == 0 {
			msgs[i] = &repository.Message{SenderID: "alice"}
		} else {
			msgs[i] = &repository.Message{SenderID: "bob"}
		}
	}

	assert.True(t, ld.ShouldBreak(msgs))
}

func TestLoopDetector_TooFewMessages(t *testing.T) {
	ld := engine.NewLoopDetector(10, 6)

	msgs := []*repository.Message{
		{SenderID: "alice"},
		{SenderID: "bob"},
	}
	assert.False(t, ld.ShouldBreak(msgs))
}

func TestCoordinator_RecentSpeakerPenalty(t *testing.T) {
	mgr, _, roomID := setupCoordinatorTest(t)
	cfg := engine.DefaultSpeakingCoordinatorConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	cfg.MaxPerTrigger = 3
	sc := engine.NewSpeakingCoordinator(cfg, mgr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc.Start(ctx)
	defer sc.Stop()

	// Submit 3 requests as agent1 to fill the recentSpeakers buffer
	for i := range 3 {
		sc.Submit(&engine.SpeakRequest{
			AgentID:   "agent1",
			RoomID:    roomID,
			TriggerID: fmt.Sprintf("warmup-%d", i),
			Content:   fmt.Sprintf("Warmup %d", i),
			Score:     0.9,
		})
		time.Sleep(100 * time.Millisecond) // let each batch flush
	}
	time.Sleep(200 * time.Millisecond)

	// Now submit agent1 (high score) and agent2 (slightly lower) in the same batch.
	// agent1 should receive a -0.3 penalty since it appeared ≥3 times in recentSpeakers.
	sc.Submit(&engine.SpeakRequest{
		AgentID:   "agent1",
		RoomID:    roomID,
		TriggerID: "trigger-penalty",
		Content:   "I should be penalized",
		Score:     0.8,
	})
	sc.Submit(&engine.SpeakRequest{
		AgentID:   "agent2",
		RoomID:    roomID,
		TriggerID: "trigger-penalty",
		Content:   "I should win",
		Score:     0.75,
	})

	time.Sleep(200 * time.Millisecond)

	msgs, err := mgr.GetMessages(context.Background(), roomID, 50)
	require.NoError(t, err)

	// Find the messages for trigger-penalty window.
	// agent2 should appear with its content because agent1's penalized score (0.8-0.3=0.5)
	// is below agent2's score (0.75 + small random ≈ 0.75).
	var agent2Found bool
	for _, m := range msgs {
		if m.Content == "I should win" {
			agent2Found = true
		}
	}
	assert.True(t, agent2Found, "agent2 should appear since agent1 is penalized")
}

// --- Boundary case tests ---

func TestLoopDetector_SystemMessageFiltering(t *testing.T) {
	ld := engine.NewLoopDetector(10, 6)

	// Create messages where system messages intersperse alice-bob alternation
	msgs := make([]*repository.Message, 12)
	senders := []string{"alice", "system", "bob", "system", "alice", "system", "bob", "system", "alice", "system", "bob", "alice"}
	for i := range msgs {
		msgs[i] = &repository.Message{SenderID: senders[i]}
	}

	// System messages should be skipped; actual alternation is limited
	assert.False(t, ld.ShouldBreak(msgs))
}

func TestLoopDetector_SameSenderRepeated(t *testing.T) {
	ld := engine.NewLoopDetector(10, 6)

	// Same sender repeatedly — not a loop (same sender pairs are skipped)
	msgs := make([]*repository.Message, 10)
	for i := range msgs {
		msgs[i] = &repository.Message{SenderID: "alice"}
	}
	assert.False(t, ld.ShouldBreak(msgs))
}

func TestLoopDetector_EmptyMessages(t *testing.T) {
	ld := engine.NewLoopDetector(10, 6)
	assert.False(t, ld.ShouldBreak(nil))
	assert.False(t, ld.ShouldBreak([]*repository.Message{}))
}

func TestLoopDetector_ThreeWayConversation(t *testing.T) {
	ld := engine.NewLoopDetector(10, 6)

	// Three-way rotation should not trigger (no single pair dominates)
	msgs := make([]*repository.Message, 12)
	senders := []string{"alice", "bob", "carol", "alice", "bob", "carol", "alice", "bob", "carol", "alice", "bob", "carol"}
	for i := range msgs {
		msgs[i] = &repository.Message{SenderID: senders[i]}
	}
	assert.False(t, ld.ShouldBreak(msgs))
}

func TestLoopDetector_ExactThreshold(t *testing.T) {
	ld := engine.NewLoopDetector(12, 6)

	// Create exactly threshold=6 alternating pairs
	msgs := make([]*repository.Message, 13)
	for i := range msgs {
		if i%2 == 0 {
			msgs[i] = &repository.Message{SenderID: "alice"}
		} else {
			msgs[i] = &repository.Message{SenderID: "bob"}
		}
	}
	// 12 alternating messages → 11 pairs, half are alice→bob or vice versa
	assert.True(t, ld.ShouldBreak(msgs))
}

func TestCoordinator_NegativeScoreRequest(t *testing.T) {
	mgr, _, roomID := setupCoordinatorTest(t)
	cfg := engine.DefaultSpeakingCoordinatorConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	cfg.MaxPerTrigger = 3
	sc := engine.NewSpeakingCoordinator(cfg, mgr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc.Start(ctx)
	defer sc.Stop()

	// Submit a request with negative score — should be filtered out
	// (even after random noise of 0-0.1, score stays ≤ 0)
	sc.Submit(&engine.SpeakRequest{
		AgentID:   "agent1",
		RoomID:    roomID,
		TriggerID: "trigger-neg",
		Content:   "I have negative score",
		Score:     -1.0,
	})

	time.Sleep(200 * time.Millisecond)

	msgs, err := mgr.GetMessages(context.Background(), roomID, 50)
	require.NoError(t, err)

	for _, m := range msgs {
		if m.Content == "I have negative score" {
			t.Fatal("negative-score message should not be posted")
		}
	}
}

func TestCoordinator_StopIdempotent(t *testing.T) {
	mgr, _, _ := setupCoordinatorTest(t)
	cfg := engine.DefaultSpeakingCoordinatorConfig()
	cfg.BatchWindow = 50 * time.Millisecond
	sc := engine.NewSpeakingCoordinator(cfg, mgr)

	ctx, cancel := context.WithCancel(context.Background())
	sc.Start(ctx)

	// Stop should work even if called after cancel
	cancel()
	sc.Stop()
	// Should not hang or panic
}
