package handlers_test

// messages_before_test.go — GET /rooms/:id/messages?before=<msg_id> serves
// the strictly-older page so clients can page backwards past the initial
// recent-N window. Contract: items ascending, next_cursor = items[0].id (the
// next request's before value, empty when exhausted), has_more = older
// history exists. `before` and `cursor` are mutually exclusive (400).

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedRoomMessages creates a room and inserts contents in order, returning
// the persisted messages (same insertion order).
func seedRoomMessages(t *testing.T, env *testEnv, contents ...string) (*repository.ChatRoom, []*repository.Message) {
	t.Helper()
	ctx := context.Background()
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "history", "paging test", "human")
	require.NoError(t, err)

	msgRepo := repository.NewMessageRepo(env.db)
	var msgs []*repository.Message
	for _, c := range contents {
		m := &repository.Message{RoomID: room.ID, SenderID: "human", Type: repository.MessageTypeText, Content: c}
		require.NoError(t, msgRepo.Create(ctx, m))
		msgs = append(msgs, m)
	}
	return room, msgs
}

func TestListMessages_BeforeReturnsOlderPageAscending(t *testing.T) {
	env := setupEnv(t)
	room, msgs := seedRoomMessages(t, env, "m1", "m2", "m3", "m4", "m5")

	resp := doGet(t, env.app, fmt.Sprintf("/api/v1/rooms/%s/messages?before=%s&limit=2", room.ID, msgs[4].ID))
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)

	items, ok := body["items"].([]any)
	require.True(t, ok, "response should have an items array")
	require.Len(t, items, 2)
	assert.Equal(t, "m3", items[0].(map[string]any)["content"], "items must be ascending")
	assert.Equal(t, "m4", items[1].(map[string]any)["content"])
	assert.Equal(t, msgs[2].ID, body["next_cursor"], "next_cursor must be items[0].id (next before value)")
	assert.Equal(t, true, body["has_more"], "older history exists beyond this page")

	// Follow the cursor one more page back: m1, m2 — exhausted.
	resp2 := doGet(t, env.app, fmt.Sprintf("/api/v1/rooms/%s/messages?before=%s&limit=2", room.ID, body["next_cursor"]))
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	body2 := readBody(t, resp2)
	items2 := body2["items"].([]any)
	require.Len(t, items2, 2)
	assert.Equal(t, "m1", items2[0].(map[string]any)["content"])
	assert.Equal(t, "m2", items2[1].(map[string]any)["content"])
	assert.Equal(t, false, body2["has_more"])
	_, hasCursor := body2["next_cursor"]
	assert.False(t, hasCursor, "next_cursor must be empty when no older messages remain")
}

func TestListMessages_BeforePartialPageHasMoreFalse(t *testing.T) {
	env := setupEnv(t)
	room, msgs := seedRoomMessages(t, env, "m1", "m2")

	resp := doGet(t, env.app, fmt.Sprintf("/api/v1/rooms/%s/messages?before=%s&limit=20", room.ID, msgs[1].ID))
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)

	items := body["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, "m1", items[0].(map[string]any)["content"])
	assert.Equal(t, false, body["has_more"], "no older history beyond m1")
	_, hasCursor := body["next_cursor"]
	assert.False(t, hasCursor)
}

func TestListMessages_BeforeAtOldestIsEmpty(t *testing.T) {
	env := setupEnv(t)
	room, msgs := seedRoomMessages(t, env, "m1", "m2", "m3")

	resp := doGet(t, env.app, fmt.Sprintf("/api/v1/rooms/%s/messages?before=%s", room.ID, msgs[0].ID))
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)

	items := body["items"].([]any)
	assert.Empty(t, items)
	assert.Equal(t, false, body["has_more"])
}

func TestListMessages_BeforeAndCursorMutuallyExclusive(t *testing.T) {
	env := setupEnv(t)
	room, msgs := seedRoomMessages(t, env, "m1", "m2", "m3")

	resp := doGet(t, env.app, fmt.Sprintf("/api/v1/rooms/%s/messages?before=%s&cursor=%s", room.ID, msgs[2].ID, msgs[1].ID))
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode,
		"before and cursor together must be rejected with 400")
}

func TestListMessages_BeforeUnknownIDRejected(t *testing.T) {
	env := setupEnv(t)
	room, _ := seedRoomMessages(t, env, "m1")

	resp := doGet(t, env.app, fmt.Sprintf("/api/v1/rooms/%s/messages?before=does-not-exist", room.ID))
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode,
		"an unknown before anchor is a client error, not a server error")
}
