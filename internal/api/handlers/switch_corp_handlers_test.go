package handlers_test

import (
	"net/http"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// corpSwitchApp wires only the endpoints the switch flow needs.
func corpSwitchApp(env *testEnv) *fiber.App {
	app := fiber.New(fiber.Config{})
	api := app.Group("/api/v1")
	h := handlers.New(env.eng)
	api.Get("/corp", h.GetCorp)
	api.Post("/corps", h.CreateCorp)
	api.Post("/corp/switch", h.SwitchCorp)
	return app
}

// TestSwitchCorpAPI_SwitchesAndGetCorpFollows covers the whole point of the
// endpoint: GET /corp used to always answer with the first row, so a switch
// would have been invisible to the UI.
func TestSwitchCorpAPI_SwitchesAndGetCorpFollows(t *testing.T) {
	env := setupEnv(t)
	app := corpSwitchApp(env)

	before := readBody(t, doGet(t, app, "/api/v1/corp"))
	require.NotEmpty(t, before["id"])

	created := doPost(t, app, http.MethodPost, "/api/v1/corps",
		`{"name":"Beta Games","mission":"build games","template_id":"game-studio"}`)
	require.Equal(t, http.StatusCreated, created.StatusCode)
	betaID := readBody(t, created)["id"].(string)
	require.NotEmpty(t, betaID)

	resp := doPost(t, app, http.MethodPost, "/api/v1/corp/switch", `{"corp_id":"`+betaID+`"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	switched := readBody(t, resp)
	assert.Equal(t, betaID, switched["id"])
	assert.Equal(t, "Beta Games", switched["name"])

	// The UI reads GET /corp, so it has to report the switched-to company.
	current := readBody(t, doGet(t, app, "/api/v1/corp"))
	assert.Equal(t, betaID, current["id"], "GET /corp must follow the switch")
	assert.Equal(t, "Beta Games", current["name"])
}

func TestSwitchCorpAPI_RejectsBadInput(t *testing.T) {
	env := setupEnv(t)
	app := corpSwitchApp(env)

	assert.Equal(t, http.StatusBadRequest,
		doPost(t, app, http.MethodPost, "/api/v1/corp/switch", `{"corp_id":""}`).StatusCode,
		"an empty corp id is a bad request")

	assert.Equal(t, http.StatusNotFound,
		doPost(t, app, http.MethodPost, "/api/v1/corp/switch", `{"corp_id":"no-such-corp"}`).StatusCode,
		"an unknown corp must be a 404, resolved before the engine is touched")
}

// TestSwitchCorpAPI_UnknownCorpLeavesTheEngineRunning guards the ordering: an
// unknown id must fail before the engine is stopped, or a typo would take the
// running company down.
func TestSwitchCorpAPI_UnknownCorpLeavesTheEngineRunning(t *testing.T) {
	env := setupEnv(t)
	app := corpSwitchApp(env)

	before := readBody(t, doGet(t, app, "/api/v1/corp"))

	doPost(t, app, http.MethodPost, "/api/v1/corp/switch", `{"corp_id":"no-such-corp"}`)

	after := readBody(t, doGet(t, app, "/api/v1/corp"))
	assert.Equal(t, before["id"], after["id"], "a rejected switch must not change the active corp")
}
