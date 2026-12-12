package handlers_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// /compact may call a provider, so these requests need a longer app.Test
// timeout than the 1s default used by the shared doPost helper.
func doPostContext(t *testing.T, env *testEnv, path, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.app.Test(req, fiber.TestConfig{Timeout: 15 * time.Second})
	require.NoError(t, err)
	return resp
}

func postRoomMessage(t *testing.T, env *testEnv, roomID, content string) {
	t.Helper()
	_, err := env.eng.ChatRoomManager.SendMessage(context.Background(), roomID, "user", content, repository.MessageTypeText)
	require.NoError(t, err)
}

func TestHCApplyRoomContext_ClearTrimsAgentHistoryButKeepsChatLog(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "clear-room")
	postRoomMessage(t, env, room.ID, "old-topic")
	postRoomMessage(t, env, room.ID, "still-old")

	resp := doPostContext(t, env, "/api/v1/rooms/"+room.ID+"/context", `{"action":"clear"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, true, body["ok"])
	assert.Equal(t, "clear", body["action"])
	assert.NotEmpty(t, body["boundary_message_id"])
	assert.Equal(t, false, body["summary_present"])

	// Context assembly sees no history; the REST list still serves both rows.
	contextMsgs, err := env.eng.ChatRoomManager.GetMessages(context.Background(), room.ID, 50)
	require.NoError(t, err)
	assert.Empty(t, contextMsgs, "clear must remove history from every agent context")
	rawMsgs, err := env.eng.ChatRoomManager.GetMessagesUnbounded(context.Background(), room.ID, 50)
	require.NoError(t, err)
	assert.Len(t, rawMsgs, 2, "clear must not delete persisted chat messages")

	list := doGet(t, env.app, "/api/v1/rooms/"+room.ID+"/messages")
	require.Equal(t, http.StatusOK, list.StatusCode)
	assert.Len(t, readBody(t, list)["items"], 2, "the human chat log stays intact")

	// A message after the boundary becomes the only visible context.
	postRoomMessage(t, env, room.ID, "new-topic")
	contextMsgs, err = env.eng.ChatRoomManager.GetMessages(context.Background(), room.ID, 50)
	require.NoError(t, err)
	require.Len(t, contextMsgs, 1)
	assert.Equal(t, "new-topic", contextMsgs[0].Content)
}

func TestHCApplyRoomContext_CompactInjectsSummaryForAllAgents(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "compact-room")
	postRoomMessage(t, env, room.ID, "decision: use sqlite")
	postRoomMessage(t, env, room.ID, "decision: ship on friday")

	resp := doPostContext(t, env, "/api/v1/rooms/"+room.ID+"/context", `{"action":"compact"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "compact", body["action"])
	assert.Equal(t, float64(2), body["messages_compacted"])
	assert.Equal(t, true, body["summary_present"])

	contextMsgs, err := env.eng.ChatRoomManager.GetMessages(context.Background(), room.ID, 50)
	require.NoError(t, err)
	require.Len(t, contextMsgs, 1, "compact replaces raw history with one summary message")
	assert.Equal(t, repository.MessageTypeSystem, contextMsgs[0].Type)
	assert.Contains(t, contextMsgs[0].Content, "[Conversation context summary]")
	assert.Contains(t, contextMsgs[0].Content, "use sqlite")

	rawMsgs, err := env.eng.ChatRoomManager.GetMessagesUnbounded(context.Background(), room.ID, 50)
	require.NoError(t, err)
	assert.Len(t, rawMsgs, 2, "compact must not delete persisted chat messages")
}

func TestHCApplyRoomContext_RejectsUnknownAction(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "bad-action-room")
	resp := doPostContext(t, env, "/api/v1/rooms/"+room.ID+"/context", `{"action":"delete"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestHCApplyRoomContext_CompactKeepsPreviousSummaryWhenNoNewMessages(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "repeat-compact-room")
	postRoomMessage(t, env, room.ID, "first context")

	first := doPostContext(t, env, "/api/v1/rooms/"+room.ID+"/context", `{"action":"compact"}`)
	require.Equal(t, http.StatusOK, first.StatusCode)
	second := doPostContext(t, env, "/api/v1/rooms/"+room.ID+"/context", `{"action":"compact"}`)
	require.Equal(t, http.StatusOK, second.StatusCode)
	assert.Equal(t, true, readBody(t, second)["summary_present"], "the stored summary must survive a no-op compact")
}

func TestHCCancelAgent_ReturnsTargetedResult(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "cancel-agent-room")

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/agents/unknown-agent/cancel", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, true, body["ok"])
	assert.Equal(t, "unknown-agent", body["agent_id"])
	assert.Equal(t, false, body["cancelled"], "an unknown agent has no in-flight turn")
}
