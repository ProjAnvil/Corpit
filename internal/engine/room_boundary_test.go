package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFilterRoomMembers_DropsOutsiders guards the dispatch boundary: an
// @mention resolved against the whole registry must not pull an agent from
// another room into the conversation.
func TestFilterRoomMembers_DropsOutsiders(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	inRoom := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	outsider := createTestAgent(t, db, corp.ID, "Bob", "VP", "VP")

	room, err := mgr.CreateRoom(ctx, "dev", "p", "system")
	require.NoError(t, err)
	require.NoError(t, mgr.JoinRoom(ctx, room.ID, inRoom.ID))

	matches := []engine.MentionMatch{
		{AgentID: inRoom.ID, MatchedBy: "full_name"},
		{AgentID: outsider.ID, MatchedBy: "full_name"},
	}
	got := engine.FilterRoomMembers(ctx, matches, room.ID, mgr)
	require.Len(t, got, 1)
	assert.Equal(t, inRoom.ID, got[0].AgentID)
}

// TestFilterRoomMembers_EmptyRoomDeniesAll covers the fail-closed case where
// no member list can be resolved.
func TestFilterRoomMembers_EmptyRoomDeniesAll(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	matches := []engine.MentionMatch{{AgentID: ag.ID}}
	assert.Empty(t, engine.FilterRoomMembers(ctx, matches, "no-such-room", mgr))
}

// TestSendMessage_RejectsOfflineSender is the write-side guard: a fired agent
// that still holds a runtime must not be persisted as a speaker.
func TestSendMessage_RejectsOfflineSender(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	room, err := mgr.CreateRoom(ctx, "dev", "p", "system")
	require.NoError(t, err)
	require.NoError(t, mgr.JoinRoom(ctx, room.ID, ag.ID))
	require.NoError(t, repository.NewAgentRepo(db.DB).UpdateStatus(ctx, ag.ID, "offline"))

	_, err = mgr.SendMessage(ctx, room.ID, ag.ID, "hello", repository.MessageTypeText)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "offline")
}

// TestSendMessage_AllowsHumanAndSystem keeps the non-agent paths open.
func TestSendMessage_AllowsHumanAndSystem(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "dev", "p", "system")
	require.NoError(t, err)

	_, err = mgr.SendMessage(ctx, room.ID, "user", "hello", repository.MessageTypeText)
	require.NoError(t, err)
	_, err = mgr.SendMessage(ctx, room.ID, "system", "joined", repository.MessageTypeSystem)
	require.NoError(t, err)
}

// TestChatRoomTools_SendMessage_RejectsNonMember verifies the legacy tool
// cannot post into a room the session agent never joined.
func TestChatRoomTools_SendMessage_RejectsNonMember(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Alice", "CEO", "CEO")
	room, err := mgr.CreateRoom(ctx, "dev", "p", "system")
	require.NoError(t, err)

	tools := engine.CreateChatRoomTools(ag.ID, mgr, engine.NewAgentRegistry())
	var send *provider.ToolDefinition
	for i := range tools {
		if tools[i].Name == "send_message" {
			send = &tools[i]
			break
		}
	}
	require.NotNil(t, send)
	_, err = send.Handler(ctx, map[string]any{"room_id": room.ID, "content": "x"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not an active member")

	msgs, err := mgr.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	assert.Empty(t, msgs)
}
