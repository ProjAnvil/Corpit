package repository_test

// message_repo_before_test.go — ListByRoomBefore backs the API's "load
// older" pagination: messages strictly earlier than the anchor (insertion
// order — created_at with rowid as the tie-break, mirroring ListByRoomAfter's
// rowid-based comparator), ascending output, room-scoped, limit-bounded.
// Unknown anchors return an error (same contract as ListByRoomAfter).

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedBeforeRoom seeds 5 messages (m1..m5 in insertion order) in one room and
// 1 message in a second room (to prove room scoping).
func seedBeforeRoom(t *testing.T) (*repository.MessageRepo, string, []*repository.Message) {
	t.Helper()
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	room := &repository.ChatRoom{CorpID: corp.ID, Name: "chat", CreatedBy: "sys"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))
	other := &repository.ChatRoom{CorpID: corp.ID, Name: "other", CreatedBy: "sys"}
	require.NoError(t, roomRepo.CreateRoom(ctx, other))

	var msgs []*repository.Message
	for _, c := range []string{"m1", "m2", "m3", "m4", "m5"} {
		m := &repository.Message{RoomID: room.ID, SenderID: "a1", Content: c}
		require.NoError(t, msgRepo.Create(ctx, m))
		msgs = append(msgs, m)
	}
	// Same insertion moment, different room — must never leak into room pages.
	leak := &repository.Message{RoomID: other.ID, SenderID: "a2", Content: "other-room"}
	require.NoError(t, msgRepo.Create(ctx, leak))
	return msgRepo, room.ID, msgs
}

func TestMessageRepo_ListByRoomBefore_Pagination(t *testing.T) {
	msgRepo, roomID, msgs := seedBeforeRoom(t)
	ctx := context.Background()

	// First page back from the newest message: the 2 messages immediately
	// older than m5, in ascending order.
	page1, err := msgRepo.ListByRoomBefore(ctx, roomID, msgs[4].ID, 2)
	require.NoError(t, err)
	require.Len(t, page1, 2)
	assert.Equal(t, "m3", page1[0].Content)
	assert.Equal(t, "m4", page1[1].Content)

	// Second page: anchored at m3 (the oldest item of page 1).
	page2, err := msgRepo.ListByRoomBefore(ctx, roomID, msgs[2].ID, 2)
	require.NoError(t, err)
	require.Len(t, page2, 2)
	assert.Equal(t, "m1", page2[0].Content)
	assert.Equal(t, "m2", page2[1].Content)
}

func TestMessageRepo_ListByRoomBefore_PartialPage(t *testing.T) {
	msgRepo, roomID, msgs := seedBeforeRoom(t)
	ctx := context.Background()

	// Only m1 is older than m2 — a larger limit must return just that.
	got, err := msgRepo.ListByRoomBefore(ctx, roomID, msgs[1].ID, 10)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "m1", got[0].Content)
}

func TestMessageRepo_ListByRoomBefore_AnchorAtOldest(t *testing.T) {
	msgRepo, roomID, msgs := seedBeforeRoom(t)
	ctx := context.Background()

	got, err := msgRepo.ListByRoomBefore(ctx, roomID, msgs[0].ID, 10)
	require.NoError(t, err)
	assert.Empty(t, got, "nothing is older than the oldest message")
}

func TestMessageRepo_ListByRoomBefore_UnknownAnchor(t *testing.T) {
	msgRepo, roomID, _ := seedBeforeRoom(t)
	ctx := context.Background()

	_, err := msgRepo.ListByRoomBefore(ctx, roomID, "nonexistent-id", 10)
	require.Error(t, err, "unknown anchor must return an error (aligned with ListByRoomAfter)")
}

func TestMessageRepo_ListByRoomBefore_RoomScoped(t *testing.T) {
	msgRepo, roomID, msgs := seedBeforeRoom(t)
	ctx := context.Background()

	got, err := msgRepo.ListByRoomBefore(ctx, roomID, msgs[4].ID, 10)
	require.NoError(t, err)
	// m1..m4 (everything strictly older than m5) — and never the other
	// room's message even though it shares the insertion moment.
	require.Len(t, got, 4)
	for _, m := range got {
		assert.Equal(t, roomID, m.RoomID)
		assert.NotEqual(t, "other-room", m.Content)
	}
}
