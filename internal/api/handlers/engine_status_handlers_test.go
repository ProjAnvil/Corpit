package handlers_test

import (
	"net/http"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// statusGuardedApp wires the write endpoints that need a live engine, plus one
// read endpoint that must keep working while the engine is down.
func statusGuardedApp(env *testEnv) *fiber.App {
	app := fiber.New(fiber.Config{})
	api := app.Group("/api/v1")
	h := handlers.New(env.eng)
	api.Post("/rooms", h.CreateRoom)
	api.Post("/rooms/:id/messages", h.SendMessage)
	api.Post("/rooms/:id/agents/:agent_id/retry", h.RetryAgent)
	api.Get("/rooms", h.ListRoomsWithUnread)
	return app
}

// TestWriteHandlersRejectAStoppedEngine covers the window a corp switch leaves
// open: the engine is stopped, the old chatroom manager is still wired up, and
// the scheduler registry has already been cleared. Accepting a message there
// would persist it and then leave it with nothing to consume it.
//
// The same guard covers a paused corp, which had the same hole.
func TestWriteHandlersRejectAStoppedEngine(t *testing.T) {
	env := setupEnv(t)
	app := statusGuardedApp(env)

	// Running: writes are accepted as usual.
	assert.NotEqual(t, http.StatusServiceUnavailable,
		doPost(t, app, http.MethodPost, "/api/v1/rooms", `{"name":"r"}`).StatusCode)

	require.NoError(t, env.eng.Stop())

	assert.Equal(t, http.StatusServiceUnavailable,
		doPost(t, app, http.MethodPost, "/api/v1/rooms", `{"name":"r"}`).StatusCode,
		"creating a room needs a live engine")

	assert.Equal(t, http.StatusServiceUnavailable,
		doPost(t, app, http.MethodPost, "/api/v1/rooms/r1/messages", `{"content":"hi"}`).StatusCode,
		"sending a message needs a live engine")

	assert.Equal(t, http.StatusServiceUnavailable,
		doPost(t, app, http.MethodPost, "/api/v1/rooms/r1/agents/a1/retry", ``).StatusCode,
		"retrying an agent needs a live engine")
}

// TestReadHandlersStillWorkWhileStopped keeps the guard from over-reaching:
// browsing rooms while the corp is paused or switching must not break.
func TestReadHandlersStillWorkWhileStopped(t *testing.T) {
	env := setupEnv(t)
	app := statusGuardedApp(env)

	require.NoError(t, env.eng.Stop())

	assert.Equal(t, http.StatusOK, doGet(t, app, "/api/v1/rooms").StatusCode,
		"reading rooms must keep working while the engine is down")
}
