package engine_test

import (
	"context"
	"sync"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEngine_ConcurrentSchedulerAccess tests that concurrent reads/writes
// to the scheduler maps are safe (no race conditions).
func TestEngine_ConcurrentSchedulerAccess(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	eng := engine.NewEngine(cfg, db.DB, db.DB)

	corp := &repository.Corp{Name: "ConcurrencyCorp", Mission: "Testing concurrency", Config: "{}"}
	require.NoError(t, eng.CorpManager.CreateCorpRecord(context.Background(), corp))

	eng.SetCorpInfo(corp.Name, corp.Mission)
	eng.SetCorpID(corp.ID)
	eng.InitManagers()

	// Create rooms for testing
	ctx := context.Background()
	roomIDs := make([]string, 10)
	for i := range 10 {
		room, err := eng.ChatRoomManager.CreateRoom(ctx, "room", "test", "system")
		require.NoError(t, err)
		roomIDs[i] = room.ID
	}

	// Concurrent IsSchedulerRunning reads with no races
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			roomID := roomIDs[idx%len(roomIDs)]
			_ = eng.IsSchedulerRunning(roomID)
		}(i)
	}
	wg.Wait()

	// All rooms should report not running
	for _, id := range roomIDs {
		assert.False(t, eng.IsSchedulerRunning(id))
	}
}

// TestEngine_ConcurrentStopNonexistent tests that concurrent Stop calls
// on nonexistent schedulers don't panic or race.
func TestEngine_ConcurrentStopNonexistent(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	eng := engine.NewEngine(cfg, db.DB, db.DB)

	corp := &repository.Corp{Name: "ConcurrencyCorp2", Mission: "Testing", Config: "{}"}
	require.NoError(t, eng.CorpManager.CreateCorpRecord(context.Background(), corp))

	eng.SetCorpInfo(corp.Name, corp.Mission)
	eng.SetCorpID(corp.ID)
	eng.InitManagers()

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			eng.StopConversation("nonexistent-room")
		}(i)
	}
	wg.Wait()
}

// TestInterfaceSatisfaction verifies the compile-time interface checks
// at runtime by creating instances and using them through interfaces.
func TestInterfaceSatisfaction_RoomManager(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))

	eventBus := engine.NewEventBus()
	var mgr engine.RoomManager = engine.NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		repository.NewAgentRepo(db.DB),
		eventBus,
		corp.ID,
	)

	ctx := context.Background()
	room, err := mgr.CreateRoom(ctx, "interface-test", "test", "system")
	require.NoError(t, err)
	assert.NotEmpty(t, room.ID)

	rooms, err := mgr.ListActiveRooms(ctx)
	require.NoError(t, err)
	assert.Len(t, rooms, 1)
}

func TestInterfaceSatisfaction_SocialGrapher(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	var sg engine.SocialGrapher = engine.NewSocialGraph(engine.SocialGraphDeps{LegacyRepo: repository.NewSocialEdgeRepo(db.DB)})

	ctx := context.Background()
	err = sg.RecordInteraction(ctx, "alice", "bob", "MENTIONED")
	require.NoError(t, err)

	score, err := sg.GetRelationScore(ctx, "alice", "bob")
	require.NoError(t, err)
	assert.Greater(t, score, 0.0)
}

func TestInterfaceSatisfaction_AgentStore(t *testing.T) {
	var store engine.AgentStore = engine.NewAgentRegistry()

	runtimes := store.List()
	assert.Empty(t, runtimes)

	_, ok := store.Get("nonexistent")
	assert.False(t, ok)
}

func TestInterfaceSatisfaction_TopicTrackable(t *testing.T) {
	var tt engine.TopicTrackable = engine.NewTopicTracker(5, nil, nil, nil)

	tt.SetTopic("room1", "go architecture", []string{"go", "architecture"})

	topic := tt.GetTopic("room1")
	require.NotNil(t, topic)
	assert.Equal(t, "go architecture", topic.Summary)
	assert.Equal(t, []string{"go", "architecture"}, topic.Keywords)
}
