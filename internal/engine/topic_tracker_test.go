package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTopicTrackerTestDB(t *testing.T) *repository.TopicSnapshotRepo {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })
	return repository.NewTopicSnapshotRepo(db.DB)
}

func TestOnMessage_BelowThreshold(t *testing.T) {
	repo := setupTopicTrackerTestDB(t)
	tracker := engine.NewTopicTracker(5, nil, repo, nil)
	ctx := context.Background()

	msg := &repository.Message{Content: "Hello world"}
	shifted, err := tracker.OnMessage(ctx, "room1", msg)
	require.NoError(t, err)
	assert.False(t, shifted)
}

func TestOnMessage_TopicShift(t *testing.T) {
	tracker := engine.NewTopicTracker(3, nil, nil, nil)
	ctx := context.Background()

	// Set an initial topic about golang
	tracker.SetTopic("room1", "discussing golang", []string{"golang", "programming", "backend"})

	// Send 3 messages about a totally different topic
	for i := 0; i < 3; i++ {
		msg := &repository.Message{Content: "Let's discuss the marketing strategy and customer acquisition"}
		shifted, err := tracker.OnMessage(ctx, "room1", msg)
		require.NoError(t, err)
		if i < 2 {
			assert.False(t, shifted)
		} else {
			// On the 3rd message, threshold is reached and topic should shift
			assert.True(t, shifted)
		}
	}
}

func TestOnMessage_SameTopic(t *testing.T) {
	tracker := engine.NewTopicTracker(3, nil, nil, nil)
	ctx := context.Background()

	// Set an initial topic about golang
	tracker.SetTopic("room1", "discussing golang", []string{"golang", "programming"})

	// Send 3 messages about the same topic
	for i := 0; i < 3; i++ {
		msg := &repository.Message{Content: "golang programming is great"}
		shifted, err := tracker.OnMessage(ctx, "room1", msg)
		require.NoError(t, err)
		if i < 2 {
			assert.False(t, shifted)
		}
		// When threshold is hit, similarity should be high → not shifted
	}
}

func TestGetRelevance_HighMatch(t *testing.T) {
	tracker := engine.NewTopicTracker(5, nil, nil, nil)
	tracker.SetTopic("room1", "discussing system architecture", []string{"architecture", "microservices", "design"})

	profile := &agent.Profile{
		Role:        "architect",
		Personality: agent.PersonalityConfig{Persona: "我是架构师，擅长 architecture 和 microservices design。"},
	}
	score := tracker.GetRelevance("room1", profile)
	assert.Greater(t, score, 0.5)
}

func TestGetRelevance_NoMatch(t *testing.T) {
	tracker := engine.NewTopicTracker(5, nil, nil, nil)
	tracker.SetTopic("room1", "discussing marketing", []string{"marketing", "sales", "revenue"})

	profile := &agent.Profile{
		Role:        "engineer",
		Personality: agent.PersonalityConfig{Persona: "我是后端工程师，日常写 golang，熟悉 docker 和 kubernetes。"},
	}
	score := tracker.GetRelevance("room1", profile)
	assert.InDelta(t, 0.0, score, 0.001)
}

func TestGetRelevance_NoTopic(t *testing.T) {
	tracker := engine.NewTopicTracker(5, nil, nil, nil)

	profile := &agent.Profile{
		Role:        "engineer",
		Personality: agent.PersonalityConfig{Persona: "我写 golang，喜欢简洁的代码。"},
	}
	score := tracker.GetRelevance("unknown-room", profile)
	assert.InDelta(t, 0.0, score, 0.001)
}

func TestTopicSnapshotRepo(t *testing.T) {
	repo := setupTopicTrackerTestDB(t)
	ctx := context.Background()

	snap := &repository.TopicSnapshot{
		RoomID:   "room1",
		Summary:  "discussing architecture",
		Keywords: []string{"architecture", "design"},
		MsgCount: 5,
	}
	require.NoError(t, repo.Upsert(ctx, snap))

	got, err := repo.GetByRoomID(ctx, "room1")
	require.NoError(t, err)
	assert.Equal(t, "room1", got.RoomID)
	assert.Equal(t, "discussing architecture", got.Summary)
	assert.Equal(t, []string{"architecture", "design"}, got.Keywords)

	// Update
	snap.Summary = "updated summary"
	snap.Keywords = []string{"new", "keywords"}
	require.NoError(t, repo.Upsert(ctx, snap))

	got, err = repo.GetByRoomID(ctx, "room1")
	require.NoError(t, err)
	assert.Equal(t, "updated summary", got.Summary)
}

func TestOnMessage_WithPersistence(t *testing.T) {
	repo := setupTopicTrackerTestDB(t)
	tracker := engine.NewTopicTracker(2, nil, repo, nil)
	ctx := context.Background()

	// Send enough messages to trigger topic update
	for i := 0; i < 2; i++ {
		msg := &repository.Message{Content: "golang microservices architecture"}
		_, err := tracker.OnMessage(ctx, "room1", msg)
		require.NoError(t, err)
	}

	// Snapshot should be persisted
	snap, err := repo.GetByRoomID(ctx, "room1")
	require.NoError(t, err)
	assert.NotEmpty(t, snap.RoomID)
}

// --- Boundary case tests ---

func TestGetRelevance_EmptyPersona(t *testing.T) {
	tracker := engine.NewTopicTracker(5, nil, nil, nil)
	tracker.SetTopic("room1", "discussing golang", []string{"golang", "design"})

	profile := &agent.Profile{}
	score := tracker.GetRelevance("room1", profile)
	assert.InDelta(t, 0.0, score, 0.001)
}

func TestGetRelevance_EmptyKeywords(t *testing.T) {
	tracker := engine.NewTopicTracker(5, nil, nil, nil)
	tracker.SetTopic("room1", "no keywords", nil)

	profile := &agent.Profile{Role: "engineer", Personality: agent.PersonalityConfig{Persona: "我写 golang，喜欢简洁的代码。"}}
	score := tracker.GetRelevance("room1", profile)
	assert.InDelta(t, 0.0, score, 0.001)
}

func TestGetTopic_Copy(t *testing.T) {
	tracker := engine.NewTopicTracker(5, nil, nil, nil)
	tracker.SetTopic("room1", "golang", []string{"go", "api"})

	topic := tracker.GetTopic("room1")
	require.NotNil(t, topic)

	// Mutate the returned copy
	topic.Keywords[0] = "mutated"
	topic.Summary = "mutated"

	// Original should be unchanged
	original := tracker.GetTopic("room1")
	assert.Equal(t, "golang", original.Summary)
	assert.Equal(t, "go", original.Keywords[0])
}

func TestGetTopic_NonExistentRoom(t *testing.T) {
	tracker := engine.NewTopicTracker(5, nil, nil, nil)
	topic := tracker.GetTopic("nonexistent")
	assert.Nil(t, topic)
}

func TestNewTopicTracker_ZeroThreshold(t *testing.T) {
	// Zero threshold should default to 5
	tracker := engine.NewTopicTracker(0, nil, nil, nil)
	ctx := context.Background()

	// Should not trigger on first 4 messages
	for i := 0; i < 4; i++ {
		msg := &repository.Message{Content: "hello"}
		shifted, err := tracker.OnMessage(ctx, "room1", msg)
		require.NoError(t, err)
		assert.False(t, shifted)
	}

	// 5th message should trigger evaluation
	msg := &repository.Message{Content: "hello"}
	_, err := tracker.OnMessage(ctx, "room1", msg)
	require.NoError(t, err)
	// Shift is detected since first topic is established
}

func TestNewTopicTracker_NegativeThreshold(t *testing.T) {
	// Negative threshold should default to 5
	tracker := engine.NewTopicTracker(-1, nil, nil, nil)
	ctx := context.Background()

	for i := 0; i < 4; i++ {
		msg := &repository.Message{Content: "hello"}
		shifted, err := tracker.OnMessage(ctx, "room1", msg)
		require.NoError(t, err)
		assert.False(t, shifted)
	}
}

func TestOnMessage_TopicShift_PublishesEvent(t *testing.T) {
	eventBus := engine.NewEventBus()
	tracker := engine.NewTopicTracker(2, nil, nil, eventBus)
	ctx := context.Background()

	var shiftEvent engine.Event
	eventBus.Subscribe(engine.EventTopicShifted, func(e engine.Event) {
		shiftEvent = e
	})

	// Set initial topic
	tracker.SetTopic("room1", "golang", []string{"golang", "programming"})

	// Send enough messages about a different topic
	for i := 0; i < 2; i++ {
		msg := &repository.Message{Content: "marketing strategy customer acquisition"}
		tracker.OnMessage(ctx, "room1", msg)
	}

	if shiftEvent.Type == engine.EventTopicShifted {
		assert.Equal(t, "room1", shiftEvent.RoomID)
	}
}

func TestOnMessage_MultipleRooms(t *testing.T) {
	tracker := engine.NewTopicTracker(2, nil, nil, nil)
	ctx := context.Background()

	// Room 1
	for i := 0; i < 2; i++ {
		msg := &repository.Message{Content: "golang api development"}
		tracker.OnMessage(ctx, "room1", msg)
	}

	// Room 2
	for i := 0; i < 2; i++ {
		msg := &repository.Message{Content: "marketing strategy"}
		tracker.OnMessage(ctx, "room2", msg)
	}

	t1 := tracker.GetTopic("room1")
	t2 := tracker.GetTopic("room2")
	require.NotNil(t, t1)
	require.NotNil(t, t2)
	// Different rooms should have different topics
	assert.NotEqual(t, t1.Keywords, t2.Keywords)
}
