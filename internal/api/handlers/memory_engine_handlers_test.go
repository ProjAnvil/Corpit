package handlers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
)

// memTestEnv wraps the standard testEnv with the memory-engine routes wired.
type memTestEnv struct {
	app    *fiber.App
	eng    *engine.Engine
	sdb    *storage.DB
	corpID string
}

// setupMemoryEnv creates a test environment with memory-engine routes wired,
// matching the pattern in handlers_test.go but scoped to the new endpoints.
func setupMemoryEnv(t *testing.T) *memTestEnv {
	t.Helper()
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	sdb.DB.SetMaxOpenConns(1)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())

	eng := engine.NewEngine(nil, sdb.DB, sdb.DB)
	ctx := context.Background()
	corp, err := eng.CorpManager.CreateCorp(ctx, "test-corp", "test mission")
	require.NoError(t, err)
	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))

	h := handlers.New(eng)
	app := fiber.New(fiber.Config{})
	api := app.Group("/api/v1")

	api.Post("/corps", h.CreateCorp)
	api.Patch("/corps/:id/memory-engine", h.UpdateCorpMemoryEngine)
	api.Post("/corps/:id/memory/reindex", h.ReindexCorpMemory)
	api.Get("/corps/:id/memory/reindex", h.GetReindexStatus)
	api.Post("/memory/probe-embedding-models", h.ProbeEmbeddingModels)

	return &memTestEnv{app: app, eng: eng, sdb: sdb, corpID: corp.ID}
}

// TestCreateCorp_WithMemoryEngine verifies that POST /corps with a
// memory_engine config persists the config correctly.
func TestCreateCorp_WithMemoryEngine(t *testing.T) {
	env := setupMemoryEnv(t)
	ctx := context.Background()

	body := `{
		"name": "chromem-corp",
		"mission": "test chromem",
		"memory_engine": {
			"type": "fts5",
			"chromem_options": {
				"embedding_provider": "ollama",
				"embedding_model": "nomic-embed-text",
				"embedding_base_url": "http://localhost:11434"
			}
		}
	}`

	req, _ := http.NewRequest("POST", "/api/v1/corps", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, fiber.StatusCreated, resp.StatusCode)

	var result struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, "chromem-corp", result.Name)
	assert.NotEmpty(t, result.ID)

	// Verify the config was persisted.
	corp, err := env.eng.CorpManager.GetCorp(ctx, result.ID)
	require.NoError(t, err)
	assert.Contains(t, corp.Config, "memory_engine")
	assert.Contains(t, corp.Config, "nomic-embed-text")
	assert.Contains(t, corp.Config, "http://localhost:11434")
}

// TestCreateCorp_NoMemoryEngine verifies backward compatibility: creating a
// corp without memory_engine works (same as before).
func TestCreateCorp_NoMemoryEngine(t *testing.T) {
	env := setupMemoryEnv(t)
	ctx := context.Background()

	body := `{"name": "plain-corp", "mission": "no engine config"}`

	req, _ := http.NewRequest("POST", "/api/v1/corps", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, fiber.StatusCreated, resp.StatusCode)

	var result struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))

	corp, err := env.eng.CorpManager.GetCorp(ctx, result.ID)
	require.NoError(t, err)
	assert.Empty(t, corp.Config, "corp without memory_engine should have empty config")
}

// TestUpdateCorpMemoryEngine_PatchAndReload verifies the PATCH endpoint
// writes config and triggers engine reload.
func TestUpdateCorpMemoryEngine_PatchAndReload(t *testing.T) {
	env := setupMemoryEnv(t)
	ctx := context.Background()
	corpID := env.corpID

	body := `{
		"memory_engine": {
			"type": "fts5"
		}
	}`

	req, _ := http.NewRequest("PATCH", "/api/v1/corps/"+corpID+"/memory-engine", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result struct {
		OK         bool   `json:"ok"`
		CorpID     string `json:"corp_id"`
		EngineType string `json:"engine_type"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.True(t, result.OK)
	assert.Equal(t, corpID, result.CorpID)
	assert.Equal(t, "fts5", result.EngineType)

	// Verify the config was persisted in the DB.
	corp, err := env.eng.CorpManager.GetCorp(ctx, corpID)
	require.NoError(t, err)
	assert.Contains(t, corp.Config, "memory_engine")
	assert.Contains(t, corp.Config, "fts5")
}

// TestUpdateCorpMemoryEngine_EmptyBody verifies validation.
func TestUpdateCorpMemoryEngine_EmptyBody(t *testing.T) {
	env := setupMemoryEnv(t)
	corpID := env.corpID

	req, _ := http.NewRequest("PATCH", "/api/v1/corps/"+corpID+"/memory-engine", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

// TestReindexCorpMemory_ReturnsJobStatus verifies that the reindex endpoint
// returns a job status immediately (async).
func TestReindexCorpMemory_ReturnsJobStatus(t *testing.T) {
	env := setupMemoryEnv(t)
	corpID := env.corpID

	body := `{"owner_id": "", "scope": ""}`
	req, _ := http.NewRequest("POST", "/api/v1/corps/"+corpID+"/memory/reindex", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var status engine.ReindexJobStatus
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&status))
	// Status should be running or already completed/failed (FTS5 fails fast).
	assert.Contains(t, []string{"running", "completed", "failed"}, status.Status)
}

// TestGetReindexStatus_NotFound verifies 404 when no reindex has been started.
func TestGetReindexStatus_NotFound(t *testing.T) {
	env := setupMemoryEnv(t)
	corpID := env.corpID

	req, _ := http.NewRequest("GET", "/api/v1/corps/"+corpID+"/memory/reindex", nil)
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, fiber.StatusNotFound, resp.StatusCode)
}

// TestProbeEmbeddingModels_Validation verifies request validation.
func TestProbeEmbeddingModels_Validation(t *testing.T) {
	env := setupMemoryEnv(t)

	t.Run("missing provider", func(t *testing.T) {
		body := `{"base_url": "http://localhost:11434"}`
		req, _ := http.NewRequest("POST", "/api/v1/memory/probe-embedding-models", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := env.app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
	})

	t.Run("missing base_url", func(t *testing.T) {
		body := `{"provider": "ollama"}`
		req, _ := http.NewRequest("POST", "/api/v1/memory/probe-embedding-models", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := env.app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
	})
}

// TestProbeEmbeddingModels_BadGatewayOnUnreachable verifies that an
// unreachable endpoint produces a 502 Bad Gateway (not 500).
func TestProbeEmbeddingModels_BadGatewayOnUnreachable(t *testing.T) {
	env := setupMemoryEnv(t)

	body := `{"provider": "ollama", "base_url": "http://127.0.0.1:1"}`
	req, _ := http.NewRequest("POST", "/api/v1/memory/probe-embedding-models", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, fiber.StatusBadGateway, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(respBody), "ollama probe")
}

// Compile-time assertion to keep memory import used.
var _ = memory.ScopeAgent
