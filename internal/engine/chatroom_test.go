package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupChatTestDB(t *testing.T) (*storage.DB, *repository.Corp) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))

	return db, corp
}

func createTestAgent(t *testing.T, db *storage.DB, corpID, name, role, level string) *repository.Agent {
	t.Helper()
	agentRepo := repository.NewAgentRepo(db.DB)
	ag := &repository.Agent{
		CorpID:   corpID,
		Name:     name,
		Role:     role,
		Level:    level,
		Provider: "langchain",
		Model:    "sonnet",
		Config:   "{}",
	}
	require.NoError(t, agentRepo.Create(context.Background(), ag))
	return ag
}

func newChatRoomManager(db *storage.DB, corpID string) (*engine.ChatRoomManager, *engine.EventBus) {
	eventBus := engine.NewEventBus()
	return engine.NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		repository.NewAgentRepo(db.DB),
		eventBus,
		corpID,
	), eventBus
}

func TestChatRoomManager_CreateRoom(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	var createdEvent engine.Event
	eventBus.Subscribe(engine.EventRoomCreated, func(e engine.Event) {
		createdEvent = e
	})

	room, err := mgr.CreateRoom(ctx, "general", "General discussion", "system")
	require.NoError(t, err)
	assert.NotEmpty(t, room.ID)
	assert.Equal(t, "general", room.Name)
	assert.Equal(t, "active", room.Status)

	// Verify event was published
	assert.Equal(t, engine.EventRoomCreated, createdEvent.Type)
	assert.Equal(t, room.ID, createdEvent.RoomID)
}

func TestChatRoomManager_JoinAndLeave(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	agent2 := createTestAgent(t, db, corp.ID, "Bob", "CTO", "VP")

	room, err := mgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	var joinEvents []engine.Event
	eventBus.Subscribe(engine.EventAgentJoinedRoom, func(e engine.Event) {
		joinEvents = append(joinEvents, e)
	})

	// Join
	require.NoError(t, mgr.JoinRoom(ctx, room.ID, agent1.ID))
	require.NoError(t, mgr.JoinRoom(ctx, room.ID, agent2.ID))

	members, err := mgr.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 2)
	assert.Len(t, joinEvents, 2)

	// Idempotent join
	require.NoError(t, mgr.JoinRoom(ctx, room.ID, agent1.ID))
	members, err = mgr.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 2)

	// Leave
	require.NoError(t, mgr.LeaveRoom(ctx, room.ID, agent2.ID))
	members, err = mgr.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)
}

func TestChatRoomManager_InviteAndKick(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	agent2 := createTestAgent(t, db, corp.ID, "Bob", "CTO", "VP")

	room, err := mgr.CreateRoom(ctx, "dev", "Development", agent1.ID)
	require.NoError(t, err)
	require.NoError(t, mgr.JoinRoom(ctx, room.ID, agent1.ID))

	// Invite
	require.NoError(t, mgr.InviteToRoom(ctx, room.ID, agent2.ID, "Alice"))
	members, err := mgr.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 2)

	// Kick
	require.NoError(t, mgr.KickMember(ctx, room.ID, agent2.ID, "Alice"))
	members, err = mgr.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)
}

func TestChatRoomManager_SendAndGetMessages(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")

	room, err := mgr.CreateRoom(ctx, "general", "General", "system")
	require.NoError(t, err)
	require.NoError(t, mgr.JoinRoom(ctx, room.ID, agent1.ID))

	var msgEvents []engine.Event
	eventBus.Subscribe(engine.EventRoomMessage, func(e engine.Event) {
		msgEvents = append(msgEvents, e)
	})

	// Send messages
	msg1, err := mgr.SendMessage(ctx, room.ID, agent1.ID, "Hello world", repository.MessageTypeText)
	require.NoError(t, err)
	assert.NotEmpty(t, msg1.ID)

	msg2, err := mgr.SendMessage(ctx, room.ID, agent1.ID, "Task: build feature", repository.MessageTypeTask)
	require.NoError(t, err)
	assert.NotEmpty(t, msg2.ID)

	// Verify events
	assert.Len(t, msgEvents, 2)

	// Get messages (exclude system join message)
	msgs, err := mgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(msgs), 2) // includes the system join message

	// Message count
	count, err := mgr.GetMessageCount(ctx, room.ID)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, count, 2)
}

func TestChatRoomManager_ArchiveRoom(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	var archivedEvent engine.Event
	eventBus.Subscribe(engine.EventRoomArchived, func(e engine.Event) {
		archivedEvent = e
	})

	room, err := mgr.CreateRoom(ctx, "temp", "Temporary", "system")
	require.NoError(t, err)

	require.NoError(t, mgr.ArchiveRoom(ctx, room.ID))

	// Verify
	got, err := mgr.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, "archived", got.Status)

	assert.Equal(t, engine.EventRoomArchived, archivedEvent.Type)
	assert.Equal(t, room.ID, archivedEvent.RoomID)
}

func TestChatRoomManager_ListRoomsByAgent(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")

	r1, _ := mgr.CreateRoom(ctx, "room1", "", "system")
	r2, _ := mgr.CreateRoom(ctx, "room2", "", "system")
	mgr.CreateRoom(ctx, "room3", "", "system") // agent not a member

	require.NoError(t, mgr.JoinRoom(ctx, r1.ID, agent1.ID))
	require.NoError(t, mgr.JoinRoom(ctx, r2.ID, agent1.ID))

	rooms, err := mgr.ListRoomsByAgent(ctx, agent1.ID)
	require.NoError(t, err)
	assert.Len(t, rooms, 2)
}

func TestChatRoomManager_FindOrCreateDM(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")

	// First call creates the DM room
	room1, err := mgr.FindOrCreateDM(ctx, agent1.ID, "Alice")
	require.NoError(t, err)
	assert.NotEmpty(t, room1.ID)
	assert.Equal(t, "dm:Alice", room1.Name)
	assert.Equal(t, "Direct message with Alice", room1.Purpose)

	// Second call returns the same room (idempotent)
	room2, err := mgr.FindOrCreateDM(ctx, agent1.ID, "Alice")
	require.NoError(t, err)
	assert.Equal(t, room1.ID, room2.ID)

	// Agent should be a member
	members, err := mgr.ListMembers(ctx, room1.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)
	assert.Equal(t, agent1.ID, members[0].AgentID)
}

func TestChatRoomManager_FindOrCreateDM_MultipleAgents(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	agent2 := createTestAgent(t, db, corp.ID, "Bob", "CTO", "VP")

	dm1, err := mgr.FindOrCreateDM(ctx, agent1.ID, "Alice")
	require.NoError(t, err)
	dm2, err := mgr.FindOrCreateDM(ctx, agent2.ID, "Bob")
	require.NoError(t, err)

	// Different agents should get different DM rooms
	assert.NotEqual(t, dm1.ID, dm2.ID)
	assert.Equal(t, "dm:Alice", dm1.Name)
	assert.Equal(t, "dm:Bob", dm2.Name)
}

// --- Phase transition tests ---

func TestValidPhaseTransition(t *testing.T) {
	tests := []struct {
		from  repository.RoomPhase
		to    repository.RoomPhase
		valid bool
	}{
		{repository.RoomPhasePlanning, repository.RoomPhaseExecution, true},
		{repository.RoomPhasePlanning, repository.RoomPhaseReview, false},
		{repository.RoomPhaseExecution, repository.RoomPhaseReview, true},
		{repository.RoomPhaseExecution, repository.RoomPhasePlanning, true},
		{repository.RoomPhaseReview, repository.RoomPhasePlanning, true},
		{repository.RoomPhaseReview, repository.RoomPhaseExecution, true},
		{repository.RoomPhaseReview, repository.RoomPhaseReview, false},
		{repository.RoomPhasePlanning, repository.RoomPhasePlanning, false},
		{repository.RoomPhaseExecution, repository.RoomPhaseExecution, false},
		{"unknown", repository.RoomPhasePlanning, false},
	}

	for _, tt := range tests {
		t.Run(string(tt.from)+"->"+string(tt.to), func(t *testing.T) {
			assert.Equal(t, tt.valid, engine.ValidPhaseTransition(tt.from, tt.to))
		})
	}
}

func TestChatRoomManager_TransitionPhase_Success(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	// Verify default phase is planning
	phase, err := mgr.GetRoomPhase(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhasePlanning, phase)

	// Subscribe to phase change events
	var phaseEvents []engine.Event
	eventBus.Subscribe(engine.EventRoomPhaseChanged, func(e engine.Event) {
		phaseEvents = append(phaseEvents, e)
	})

	// Transition planning → execution
	err = mgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution)
	require.NoError(t, err)

	phase, err = mgr.GetRoomPhase(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhaseExecution, phase)

	// Verify event was published
	require.Len(t, phaseEvents, 1)
	assert.Equal(t, engine.EventRoomPhaseChanged, phaseEvents[0].Type)
	assert.Equal(t, room.ID, phaseEvents[0].RoomID)
	data := phaseEvents[0].Data.(map[string]string)
	assert.Equal(t, "planning", data["from"])
	assert.Equal(t, "execution", data["to"])

	// Transition execution → review
	err = mgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseReview)
	require.NoError(t, err)

	phase, err = mgr.GetRoomPhase(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhaseReview, phase)
	assert.Len(t, phaseEvents, 2)
}

func TestChatRoomManager_TransitionPhase_Invalid(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	// Default phase is planning; cannot go directly to review
	err = mgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseReview)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid phase transition")

	// Cannot stay in same phase
	err = mgr.TransitionPhase(ctx, room.ID, repository.RoomPhasePlanning)
	assert.Error(t, err)
}

func TestChatRoomManager_TransitionPhase_FullCycle(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "dev", "Development", "system")
	require.NoError(t, err)

	// planning → execution → review → planning (full cycle)
	require.NoError(t, mgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))
	require.NoError(t, mgr.TransitionPhase(ctx, room.ID, repository.RoomPhaseReview))
	require.NoError(t, mgr.TransitionPhase(ctx, room.ID, repository.RoomPhasePlanning))

	phase, err := mgr.GetRoomPhase(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhasePlanning, phase)
}

func TestChatRoomManager_TransitionPhase_NonexistentRoom(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	err := mgr.TransitionPhase(ctx, "nonexistent-room-id", repository.RoomPhaseExecution)
	assert.Error(t, err)
}

func TestChatRoomManager_GetRoomPhase_Default(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "general", "General", "system")
	require.NoError(t, err)

	phase, err := mgr.GetRoomPhase(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhasePlanning, phase)
}

// --- Boundary case tests ---

func TestChatRoomManager_ListActiveRooms(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	// Initially no rooms
	rooms, err := mgr.ListActiveRooms(ctx)
	require.NoError(t, err)
	assert.Len(t, rooms, 0)

	// Create rooms
	mgr.CreateRoom(ctx, "room1", "", "system")
	mgr.CreateRoom(ctx, "room2", "", "system")
	r3, _ := mgr.CreateRoom(ctx, "room3", "", "system")

	rooms, err = mgr.ListActiveRooms(ctx)
	require.NoError(t, err)
	assert.Len(t, rooms, 3)

	// Archive one room
	require.NoError(t, mgr.ArchiveRoom(ctx, r3.ID))

	rooms, err = mgr.ListActiveRooms(ctx)
	require.NoError(t, err)
	assert.Len(t, rooms, 2)
}

func TestChatRoomManager_GetRoom_NonExistent(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	_, err := mgr.GetRoom(ctx, "nonexistent-id")
	assert.Error(t, err)
}

func TestChatRoomManager_GetMessageCount_EmptyRoom(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "empty-room", "", "system")
	require.NoError(t, err)

	count, err := mgr.GetMessageCount(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, count)
}

func TestChatRoomManager_GetMessages_EmptyRoom(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "empty-room", "", "system")
	require.NoError(t, err)

	msgs, err := mgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	assert.Len(t, msgs, 0)
}

func TestChatRoomManager_GetMessages_LimitExact(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "test-room", "", "system")
	require.NoError(t, err)

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	mgr.SendMessage(ctx, room.ID, agent1.ID, "hello", repository.MessageTypeText)
	mgr.SendMessage(ctx, room.ID, agent1.ID, "world", repository.MessageTypeText)
	mgr.SendMessage(ctx, room.ID, agent1.ID, "third", repository.MessageTypeText)

	// Limit=1 should return exactly 1 message
	msgs, err := mgr.GetMessages(ctx, room.ID, 1)
	require.NoError(t, err)
	assert.Len(t, msgs, 1)
}

func TestChatRoomManager_SearchMessages(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	room, err := mgr.CreateRoom(ctx, "search-room", "", "system")
	require.NoError(t, err)

	mgr.SendMessage(ctx, room.ID, agent1.ID, "golang is great for APIs", repository.MessageTypeText)
	mgr.SendMessage(ctx, room.ID, agent1.ID, "python is great for ML", repository.MessageTypeText)
	mgr.SendMessage(ctx, room.ID, agent1.ID, "golang concurrency rocks", repository.MessageTypeText)

	results, err := mgr.SearchMessages(ctx, room.ID, "golang", 10)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(results), 2)
}

func TestChatRoomManager_SearchMessages_NoResults(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "search-room", "", "system")
	require.NoError(t, err)

	results, err := mgr.SearchMessages(ctx, room.ID, "nonexistent-keyword", 10)
	require.NoError(t, err)
	assert.Len(t, results, 0)
}

func TestChatRoomManager_SearchAllMessages(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")

	room1, _ := mgr.CreateRoom(ctx, "room1", "", "system")
	room2, _ := mgr.CreateRoom(ctx, "room2", "", "system")

	mgr.SendMessage(ctx, room1.ID, agent1.ID, "golang api design", repository.MessageTypeText)
	mgr.SendMessage(ctx, room2.ID, agent1.ID, "golang testing patterns", repository.MessageTypeText)
	mgr.SendMessage(ctx, room1.ID, agent1.ID, "python scripting", repository.MessageTypeText)

	results, err := mgr.SearchAllMessages(ctx, "golang", 10)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(results), 2)
}

func TestChatRoomManager_JoinRoom_Idempotent(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	room, _ := mgr.CreateRoom(ctx, "test", "", "system")

	require.NoError(t, mgr.JoinRoom(ctx, room.ID, agent1.ID))
	require.NoError(t, mgr.JoinRoom(ctx, room.ID, agent1.ID)) // idempotent

	members, err := mgr.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)
}

func TestChatRoomManager_InviteAlreadyMember(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	room, _ := mgr.CreateRoom(ctx, "test", "", "system")

	require.NoError(t, mgr.JoinRoom(ctx, room.ID, agent1.ID))
	// Invite an existing member — should be no-op
	require.NoError(t, mgr.InviteToRoom(ctx, room.ID, agent1.ID, "system"))

	members, err := mgr.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)
}
