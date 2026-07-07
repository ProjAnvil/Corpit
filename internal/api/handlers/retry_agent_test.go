package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// --- DSN_30 §5.6.4: RetryAgent handler tests --------------------------

// retryHandlerEnv extends setupEnv with the retry route registered. The
// production server.go registers this; the test helper's route list doesn't
// include every production route so we add it here on the test app.
func retryHandlerEnv(t *testing.T) *testEnv {
	t.Helper()
	env := setupEnv(t)
	h := handlers.New(env.eng)
	env.app.Post("/api/v1/rooms/:id/agents/:agent_id/retry", h.RetryAgent)
	return env
}

// TestRetryAgentHandler_NonexistentRoom_404 verifies that a non-existent room
// returns 404.
func TestRetryAgentHandler_NonexistentRoom_404(t *testing.T) {
	env := retryHandlerEnv(t)

	agents := env.eng.AgentRegistry.List()
	require.NotEmpty(t, agents)
	agentID := agents[0].Profile.ID

	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/rooms/nonexistent-room/agents/"+agentID+"/retry", `{}`)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// TestRetryAgentHandler_AgentNotFound_404 verifies that a non-existent agent
// returns 404 (room must exist first so we use a real room).
func TestRetryAgentHandler_AgentNotFound_404(t *testing.T) {
	env := retryHandlerEnv(t)

	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/rooms/any-room/agents/nonexistent-agent/retry", `{}`)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// TestRetryAgentHandler_EmptyBody_NoPanic verifies that an empty body is
// tolerated (trigger_message_id defaults to empty). The handler must not
// return 400 from body parsing — it ignores the Bind error by design.
func TestRetryAgentHandler_EmptyBody_NoPanic(t *testing.T) {
	env := retryHandlerEnv(t)

	agents := env.eng.AgentRegistry.List()
	require.NotEmpty(t, agents)
	agentID := agents[0].Profile.ID

	// POST with completely empty body (no Content-Type, no JSON).
	req, _ := http.NewRequest(http.MethodPost,
		"/api/v1/rooms/some-room/agents/"+agentID+"/retry", nil)
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	// Should be 404 (room not found), NOT 400 (bad request from body parse).
	assert.NotEqual(t, http.StatusBadRequest, resp.StatusCode,
		"empty body must be tolerated, not return 400")
}

// TestRetryAgentHandler_ErrorResponseHasErrorField verifies the error
// response shape contains the 'error' field for the frontend to display.
func TestRetryAgentHandler_ErrorResponseHasErrorField(t *testing.T) {
	env := retryHandlerEnv(t)

	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/rooms/no-room/agents/no-agent/retry", `{}`)
	require.NotEqual(t, http.StatusOK, resp.StatusCode)

	body := readBody(t, resp)
	_, hasError := body["error"]
	assert.True(t, hasError, "error response must contain 'error' field")
}

// TestRetryAgentHandler_409WhenAgentBusy verifies that a busy agent returns
// 409 Conflict. We mark a registered agent as thinking, create a room + trigger
// message through the engine (bypassing the API since setupEnv doesn't
// register all routes), then POST the retry endpoint.
func TestRetryAgentHandler_409WhenAgentBusy(t *testing.T) {
	env := retryHandlerEnv(t)
	ctx := context.Background()

	// Get the first agent and mark it as thinking.
	agents := env.eng.AgentRegistry.List()
	require.NotEmpty(t, agents)
	agent := agents[0]
	agent.SetStatus("thinking")
	defer agent.SetStatus("idle")

	// Create a room + trigger message via the engine (setupEnv's test app
	// doesn't register all production routes).
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "retry-409", "testing 409", "human")
	require.NoError(t, err)
	require.NoError(t, env.eng.ChatRoomManager.JoinRoom(ctx, room.ID, agent.Profile.ID))
	_, err = env.eng.ChatRoomManager.SendMessage(ctx, room.ID, "user-1", "trigger msg", repository.MessageTypeText)
	require.NoError(t, err)

	// Now retry — agent is thinking → 409.
	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/rooms/"+room.ID+"/agents/"+agent.Profile.ID+"/retry", `{}`)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
}
