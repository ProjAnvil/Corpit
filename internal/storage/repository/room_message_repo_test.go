package repository_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRoomRepo_CreateAndGet(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	room := &repository.ChatRoom{
		CorpID:    corp.ID,
		Name:      "general",
		Purpose:   "General discussion",
		CreatedBy: "agent-1",
	}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))
	assert.NotEmpty(t, room.ID)
	assert.Equal(t, "active", room.Status)

	got, err := roomRepo.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, "general", got.Name)
	assert.Equal(t, "General discussion", got.Purpose)
	assert.Equal(t, "active", got.Status)
}

func TestRoomRepo_ListActiveRooms(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	r1 := &repository.ChatRoom{CorpID: corp.ID, Name: "room1", CreatedBy: "a1"}
	r2 := &repository.ChatRoom{CorpID: corp.ID, Name: "room2", CreatedBy: "a2"}
	require.NoError(t, roomRepo.CreateRoom(ctx, r1))
	require.NoError(t, roomRepo.CreateRoom(ctx, r2))

	rooms, err := roomRepo.ListActiveRooms(ctx, corp.ID)
	require.NoError(t, err)
	assert.Len(t, rooms, 2)

	// Archive one
	require.NoError(t, roomRepo.ArchiveRoom(ctx, r1.ID))

	rooms, err = roomRepo.ListActiveRooms(ctx, corp.ID)
	require.NoError(t, err)
	assert.Len(t, rooms, 1)
	assert.Equal(t, "room2", rooms[0].Name)

	// All rooms should still show 2
	all, err := roomRepo.ListAllRooms(ctx, corp.ID)
	require.NoError(t, err)
	assert.Len(t, all, 2)
}

func TestRoomRepo_Members(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	agent1 := &repository.Agent{CorpID: corp.ID, Name: "Alice", Role: "CEO", Level: "CEO", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	agent2 := &repository.Agent{CorpID: corp.ID, Name: "Bob", Role: "CTO", Level: "VP", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, agent1))
	require.NoError(t, agentRepo.Create(ctx, agent2))

	room := &repository.ChatRoom{CorpID: corp.ID, Name: "dev", CreatedBy: agent1.ID}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))

	// Add members
	require.NoError(t, roomRepo.AddMember(ctx, room.ID, agent1.ID))
	require.NoError(t, roomRepo.AddMember(ctx, room.ID, agent2.ID))

	members, err := roomRepo.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 2)

	// Check membership
	isMember, err := roomRepo.IsMember(ctx, room.ID, agent1.ID)
	require.NoError(t, err)
	assert.True(t, isMember)

	// Remove member
	require.NoError(t, roomRepo.RemoveMember(ctx, room.ID, agent2.ID))

	members, err = roomRepo.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)

	isMember, err = roomRepo.IsMember(ctx, room.ID, agent2.ID)
	require.NoError(t, err)
	assert.False(t, isMember)
}

func TestRoomRepo_ListRoomsByAgent(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	agent1 := &repository.Agent{CorpID: corp.ID, Name: "Alice", Role: "CEO", Level: "CEO", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, agent1))

	r1 := &repository.ChatRoom{CorpID: corp.ID, Name: "room1", CreatedBy: "sys"}
	r2 := &repository.ChatRoom{CorpID: corp.ID, Name: "room2", CreatedBy: "sys"}
	require.NoError(t, roomRepo.CreateRoom(ctx, r1))
	require.NoError(t, roomRepo.CreateRoom(ctx, r2))
	require.NoError(t, roomRepo.AddMember(ctx, r1.ID, agent1.ID))
	require.NoError(t, roomRepo.AddMember(ctx, r2.ID, agent1.ID))

	rooms, err := roomRepo.ListRoomsByAgent(ctx, agent1.ID)
	require.NoError(t, err)
	assert.Len(t, rooms, 2)
}

func TestMessageRepo_CRUD(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	room := &repository.ChatRoom{CorpID: corp.ID, Name: "chat", CreatedBy: "sys"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))

	// Create messages
	m1 := &repository.Message{RoomID: room.ID, SenderID: "agent-1", Type: repository.MessageTypeText, Content: "Hello"}
	m2 := &repository.Message{RoomID: room.ID, SenderID: "agent-2", Type: repository.MessageTypeText, Content: "World"}
	m3 := &repository.Message{RoomID: room.ID, SenderID: "system", Type: repository.MessageTypeSystem, Content: "Agent joined"}
	require.NoError(t, msgRepo.Create(ctx, m1))
	require.NoError(t, msgRepo.Create(ctx, m2))
	require.NoError(t, msgRepo.Create(ctx, m3))
	assert.NotEmpty(t, m1.ID)

	// Get by ID
	got, err := msgRepo.GetByID(ctx, m1.ID)
	require.NoError(t, err)
	assert.Equal(t, "Hello", got.Content)
	assert.Equal(t, repository.MessageTypeText, got.Type)

	// List by room
	msgs, err := msgRepo.ListByRoom(ctx, room.ID, 10)
	require.NoError(t, err)
	assert.Len(t, msgs, 3)
	// Should be in chronological order
	assert.Equal(t, "Hello", msgs[0].Content)
	assert.Equal(t, "World", msgs[1].Content)

	// List by sender
	byAgent1, err := msgRepo.ListBySender(ctx, room.ID, "agent-1", 10)
	require.NoError(t, err)
	assert.Len(t, byAgent1, 1)

	// Count
	count, err := msgRepo.CountByRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, count)
}

func TestMessageRepo_ListByRoomAfter(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	room := &repository.ChatRoom{CorpID: corp.ID, Name: "chat", CreatedBy: "sys"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))

	m1 := &repository.Message{RoomID: room.ID, SenderID: "a1", Content: "first"}
	require.NoError(t, msgRepo.Create(ctx, m1))
	m2 := &repository.Message{RoomID: room.ID, SenderID: "a2", Content: "second"}
	require.NoError(t, msgRepo.Create(ctx, m2))

	after, err := msgRepo.ListByRoomAfter(ctx, room.ID, m1.ID)
	require.NoError(t, err)
	assert.Len(t, after, 1)
	assert.Equal(t, "second", after[0].Content)
}

func TestMessageRepo_ListLastMessages(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	r1 := &repository.ChatRoom{CorpID: corp.ID, Name: "one", CreatedBy: "sys"}
	r2 := &repository.ChatRoom{CorpID: corp.ID, Name: "two", CreatedBy: "sys"}
	r3 := &repository.ChatRoom{CorpID: corp.ID, Name: "empty", CreatedBy: "sys"}
	require.NoError(t, roomRepo.CreateRoom(ctx, r1))
	require.NoError(t, roomRepo.CreateRoom(ctx, r2))
	require.NoError(t, roomRepo.CreateRoom(ctx, r3))

	// r1: three messages (created within the same second — the rowid
	// tie-break in ListLastMessages must pick the newest insertion).
	for _, c := range []string{"r1-old", "r1-mid", "r1-latest"} {
		require.NoError(t, msgRepo.Create(ctx, &repository.Message{
			RoomID: r1.ID, SenderID: "a1", Content: c,
		}))
	}
	// r2: one message only.
	require.NoError(t, msgRepo.Create(ctx, &repository.Message{
		RoomID: r2.ID, SenderID: "a2", Content: "r2-only",
	}))
	// r3: no messages at all.

	last, err := msgRepo.ListLastMessages(ctx, []string{r1.ID, r2.ID, r3.ID})
	require.NoError(t, err)

	// Multi-message room → only the latest message is returned.
	require.Len(t, last, 2, "rooms without messages must be absent from the result")
	m1, ok := last[r1.ID]
	require.True(t, ok)
	assert.Equal(t, "r1-latest", m1.Content)
	assert.Equal(t, "a1", m1.SenderID)
	assert.False(t, m1.CreatedAt.IsZero())

	// Single-message room → that message.
	m2, ok := last[r2.ID]
	require.True(t, ok)
	assert.Equal(t, "r2-only", m2.Content)

	// Empty room → no entry.
	_, ok = last[r3.ID]
	assert.False(t, ok)

	// Empty input → empty map, no error, no query.
	empty, err := msgRepo.ListLastMessages(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, empty)
}

func TestMessageRepo_Types(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	room := &repository.ChatRoom{CorpID: corp.ID, Name: "chat", CreatedBy: "sys"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))

	types := []repository.MessageType{
		repository.MessageTypeText,
		repository.MessageTypeTask,
		repository.MessageTypeDecision,
		repository.MessageTypeArtifact,
		repository.MessageTypeSystem,
	}
	for _, mt := range types {
		msg := &repository.Message{RoomID: room.ID, SenderID: "a1", Type: mt, Content: string(mt)}
		require.NoError(t, msgRepo.Create(ctx, msg))
		got, err := msgRepo.GetByID(ctx, msg.ID)
		require.NoError(t, err)
		assert.Equal(t, mt, got.Type)
	}
}

func TestRoomRepo_FindByName(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	room := &repository.ChatRoom{
		CorpID:    corp.ID,
		Name:      "dm:Alice",
		Purpose:   "Direct message with Alice",
		CreatedBy: "human",
	}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))

	// Find existing
	found, err := roomRepo.FindByName(ctx, corp.ID, "dm:Alice")
	require.NoError(t, err)
	assert.Equal(t, room.ID, found.ID)
	assert.Equal(t, "dm:Alice", found.Name)

	// Not found
	_, err = roomRepo.FindByName(ctx, corp.ID, "dm:Bob")
	assert.Error(t, err)

	// Archived rooms should not be found
	require.NoError(t, roomRepo.ArchiveRoom(ctx, room.ID))
	_, err = roomRepo.FindByName(ctx, corp.ID, "dm:Alice")
	assert.Error(t, err)
}
