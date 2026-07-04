package handlers_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
)

// setupEnvWithCreateRoom extends setupEnv to register POST /rooms (CreateRoom),
// which the shared helper omits. Returns the app + engine.
func setupEnvWithCreateRoom(t *testing.T) *testEnv {
	t.Helper()
	env := setupEnv(t)
	h := handlers.New(env.eng)
	env.app.Post("/api/v1/rooms", h.CreateRoom)
	return env
}

func TestCreateRoom_DefaultFreeform(t *testing.T) {
	env := setupEnvWithCreateRoom(t)
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms",
		`{"name":"plain","purpose":"test"}`)
	require.Equal(t, fiber.StatusCreated, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "freeform", body["orchestration_mode"])
	assert.Nil(t, body["orchestration_config"]) // empty config omitted
}

func TestCreateRoom_SequentialMode(t *testing.T) {
	env := setupEnvWithCreateRoom(t)
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms",
		`{"name":"seq","purpose":"test","orchestration_mode":"sequential","orchestration_config":{"agent_order":["a","b"],"rounds":1}}`)
	require.Equal(t, fiber.StatusCreated, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "sequential", body["orchestration_mode"])
	cfg, ok := body["orchestration_config"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "a", cfg["agent_order"].([]any)[0])
}

func TestCreateRoom_InvalidMode_400(t *testing.T) {
	env := setupEnvWithCreateRoom(t)
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms",
		`{"name":"bad","purpose":"test","orchestration_mode":"magentic"}`)
	require.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

func TestCreateRoom_DM_ForcedFreeform(t *testing.T) {
	env := setupEnvWithCreateRoom(t)
	// direct: prefix triggers DM room; mode sequential must be coerced to freeform.
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms",
		`{"name":"","purpose":"direct:alice","orchestration_mode":"sequential"}`)
	require.Equal(t, fiber.StatusCreated, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "freeform", body["orchestration_mode"])
	assert.Equal(t, "direct", body["room_type"])
}

func TestCreateRoom_DM_NoName_OK(t *testing.T) {
	env := setupEnvWithCreateRoom(t)
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms",
		`{"purpose":"direct:bob"}`)
	require.Equal(t, fiber.StatusCreated, resp.StatusCode)
}

func TestCreateRoom_InvalidConfig_400(t *testing.T) {
	env := setupEnvWithCreateRoom(t)
	// orchestration_config is a JSON object; sending a non-marshallable value isn't
	// possible via raw JSON string, but an invalid payload that breaks Bind should 400.
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms",
		`{invalid json`)
	require.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

// Verify the audit log entry was written after CreateRoom with a non-default mode.
func TestCreateRoom_AuditLogWritten(t *testing.T) {
	env := setupEnvWithCreateRoom(t)
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms",
		`{"name":"audited","purpose":"test","orchestration_mode":"handoff"}`)
	require.Equal(t, fiber.StatusCreated, resp.StatusCode)
	var body map[string]any
	dec := json.NewDecoder(resp.Body)
	require.NoError(t, dec.Decode(&body))
	roomID, _ := body["id"].(string)
	require.NotEmpty(t, roomID)

	// Read audit log via direct DB query — the action must be orchestration_mode_set.
	rows, err := env.db.Query(`SELECT action FROM audit_logs WHERE action LIKE 'orchestration%'`)
	require.NoError(t, err)
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var a string
		require.NoError(t, rows.Scan(&a))
		actions = append(actions, a)
	}
	t.Logf("orchestration audit actions: %v", actions)
	require.NotEmpty(t, actions, "no orchestration_mode_set audit entry written")
	assert.Equal(t, "orchestration_mode_set", actions[0])
}
