package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
)

// TestGetBootStatus_ReturnsProgress pins the REST half of the asynchronous
// boot protocol: the frontend reads this once, then follows SSE events.
func TestGetBootStatus_ReturnsProgress(t *testing.T) {
	env := setupEnv(t)
	h := handlers.New(env.eng)
	env.app.Get("/api/v1/boot/status", h.GetBootStatus)

	resp := doGet(t, env.app, "/api/v1/boot/status")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)

	assert.Contains(t, body, "running")
	assert.Contains(t, body, "total")
	assert.Contains(t, body, "pending")
	assert.Contains(t, body, "booted")
	assert.Contains(t, body, "failed")
	assert.Contains(t, body, "events")
	assert.Equal(t, false, body["running"])
	assert.Greater(t, body["booted"].(float64), float64(0))
	assert.IsType(t, []any{}, body["events"])
}
