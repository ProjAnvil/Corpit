package handlers_test

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// corpTemplateApp wires only the template endpoints onto a fresh app.
func corpTemplateApp(env *testEnv) *fiber.App {
	app := fiber.New(fiber.Config{})
	api := app.Group("/api/v1")
	h := handlers.New(env.eng)
	api.Get("/corp-templates", h.ListCorpTemplates)
	api.Post("/corps", h.CreateCorp)
	return app
}

func TestListCorpTemplatesAPI(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, corpTemplateApp(env), "/api/v1/corp-templates")
	require.Equal(t, http.StatusOK, resp.StatusCode)

	body := readBody(t, resp)
	list, ok := body["templates"].([]any)
	require.True(t, ok, "response must carry a templates array")
	assert.Len(t, list, 5)

	// The picker needs id, name, summary and a default marker.
	first := list[0].(map[string]any)
	for _, key := range []string{"id", "name", "mission", "summary", "departments", "roles", "team", "default"} {
		assert.Contains(t, first, key, "template summary is missing %s", key)
	}

	defaults := 0
	for _, item := range list {
		if item.(map[string]any)["default"] == true {
			defaults++
		}
	}
	assert.Equal(t, 1, defaults, "exactly one template must be flagged as the default")
}

func TestCreateCorp_WithTemplateID(t *testing.T) {
	env := setupEnv(t)
	app := corpTemplateApp(env)

	resp := doPost(t, app, http.MethodPost, "/api/v1/corps",
		`{"name":"Game Co","template_id":"game-studio"}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	corps, err := repository.NewCorpRepo(env.db).List(context.Background())
	require.NoError(t, err)

	var found bool
	for _, c := range corps {
		if c.Name == "Game Co" {
			found = true
			assert.Equal(t, "game-studio", c.TemplateID,
				"the template must be persisted so later boots sync the right role set")
		}
	}
	assert.True(t, found, "the created corp must be readable back")
}

func TestCreateCorp_NoTemplateIDUsesDefault(t *testing.T) {
	env := setupEnv(t)
	app := corpTemplateApp(env)

	resp := doPost(t, app, http.MethodPost, "/api/v1/corps", `{"name":"Plain Co"}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	corps, err := repository.NewCorpRepo(env.db).List(context.Background())
	require.NoError(t, err)

	var found bool
	for _, c := range corps {
		if c.Name == "Plain Co" {
			found = true
			assert.Equal(t, "it-studio", c.TemplateID,
				"a corp created without a template must behave exactly as before this feature")
		}
	}
	assert.True(t, found, "the corp must actually have been created")
}

func TestCreateCorp_UnknownTemplateIDIsRejected(t *testing.T) {
	env := setupEnv(t)
	app := corpTemplateApp(env)

	resp := doPost(t, app, http.MethodPost, "/api/v1/corps",
		`{"name":"Bad Co","template_id":"law-firm"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// fiber.NewError renders a plain-text body, not JSON.
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Contains(t, string(raw), "unknown corp template")
	assert.Contains(t, string(raw), "game-studio",
		"the response must list what is actually available")

	corps, err := repository.NewCorpRepo(env.db).List(context.Background())
	require.NoError(t, err)
	for _, c := range corps {
		assert.NotEqual(t, "Bad Co", c.Name, "a rejected template must not create a corp")
	}
}
