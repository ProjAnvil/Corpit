package handlers_test

// DSN_44 §4.3 — decision-engine HTTP endpoints.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/decision"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupDecisionEnv builds the shared test env plus a corp and registers the
// three decision-engine routes (setupEnv's route list predates DSN_44).
func setupDecisionEnv(t *testing.T) (*testEnv, *repository.Corp) {
	t.Helper()
	env := setupEnv(t)

	h := handlers.New(env.eng)
	api := env.app.Group("/api/v1")
	api.Get("/corps/:id/decision-engine", h.GetCorpDecisionEngine)
	api.Patch("/corps/:id/decision-engine", h.UpdateCorpDecisionEngine)
	api.Post("/corps/:id/decision-engine/test", h.TestCorpDecisionEngine)

	corp, err := env.eng.CorpManager.CreateCorp(context.Background(), "DecisionCorp", "t")
	require.NoError(t, err)
	return env, corp
}

func deReq(t *testing.T, env *testEnv, method, path, body string) (*http.Response, string) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, path, reader)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	raw, _ := io.ReadAll(resp.Body)
	return resp, string(raw)
}

func TestDecisionEngine_GetDefaultsToBuiltin(t *testing.T) {
	env, corp := setupDecisionEnv(t)

	resp, body := deReq(t, env, http.MethodGet, "/api/v1/corps/"+corp.ID+"/decision-engine", "")
	assert.Equal(t, 200, resp.StatusCode)

	var dto struct {
		Type string `json:"type"`
		Mode string `json:"mode"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &dto))
	assert.Equal(t, decision.TypeBuiltin, dto.Type)
	assert.Equal(t, decision.ModeActive, dto.Mode)
}

func TestDecisionEngine_PatchPersistsAndHotSwaps(t *testing.T) {
	env, corp := setupDecisionEnv(t)

	payload := `{"type":"systemone","mode":"shadow","threshold":0.65,` +
		`"systemone":{"backend":"ollama","base_url":"http://localhost:11434","model":"tev1:0.8b"}}`
	resp, body := deReq(t, env, http.MethodPatch, "/api/v1/corps/"+corp.ID+"/decision-engine", payload)
	assert.Equal(t, 200, resp.StatusCode, body)

	// Persisted segment survives a fresh read.
	cfg, err := env.eng.CorpManager.GetCorpDecisionEngine(context.Background(), corp.ID)
	require.NoError(t, err)
	assert.Equal(t, decision.TypeSystemOne, cfg.Type)
	assert.Equal(t, decision.ModeShadow, cfg.Mode)
	require.NotNil(t, cfg.SystemOne)
	assert.Equal(t, decision.BackendOllama, cfg.SystemOne.Backend)

	// Hot swap took effect on the live engine.
	assert.Equal(t, decision.ModeShadow, env.eng.DecisionEngineConfig().Mode)

	// Round trip back to builtin restores the fall-through.
	resp, body = deReq(t, env, http.MethodPatch, "/api/v1/corps/"+corp.ID+"/decision-engine", `{"type":"builtin"}`)
	assert.Equal(t, 200, resp.StatusCode, body)
	assert.True(t, env.eng.DecisionEngineConfig().IsBuiltin())
}

func TestDecisionEngine_PatchRejectsInvalidConfig(t *testing.T) {
	env, corp := setupDecisionEnv(t)

	cases := []string{
		`{"type":"magic"}`,
		`{"type":"systemone"}`,                                                       // missing section
		`{"type":"systemone","systemone":{"backend":"unknown"}}`,                     // bad backend
		`{"type":"systemone","systemone":{"backend":"typesafe"}}`,                    // typesafe needs base_url
		`{"type":"builtin","threshold":0.99}`,                                        // out of range
		`{"type":"builtin","mode":"sometimes"}`,                                      // bad mode
		`{"type":"systemone","systemone":{"backend":"ollama","base_url":"not a url"}}`, // bad URL
	}
	for _, payload := range cases {
		resp, body := deReq(t, env, http.MethodPatch, "/api/v1/corps/"+corp.ID+"/decision-engine", payload)
		assert.Equal(t, 400, resp.StatusCode, "payload %s must be rejected: %s", payload, body)
	}
}

func TestDecisionEngine_TestEndpointProbesWithoutPersisting(t *testing.T) {
	env, corp := setupDecisionEnv(t)

	// Fake local systemone endpoint standing in for Ollama.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"answers":{"reply":{"type":"noul","noul":0.91}}}`))
	}))
	t.Cleanup(srv.Close)

	payload := `{"type":"systemone","systemone":{"backend":"ollama","base_url":"` + srv.URL + `","model":"tev1-test"}}`
	resp, body := deReq(t, env, http.MethodPost, "/api/v1/corps/"+corp.ID+"/decision-engine/test", payload)
	assert.Equal(t, 200, resp.StatusCode, body)

	var res struct {
		OK          bool    `json:"ok"`
		Engine      string  `json:"engine"`
		Probability float64 `json:"probability"`
		Reply       bool    `json:"reply"`
		LatencyMs   int64   `json:"latency_ms"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &res))
	assert.True(t, res.OK)
	assert.Equal(t, decision.TypeSystemOne, res.Engine)
	assert.InDelta(t, 0.91, res.Probability, 1e-9)
	assert.True(t, res.Reply)

	// The probe must NOT persist anything.
	cfg, err := env.eng.CorpManager.GetCorpDecisionEngine(context.Background(), corp.ID)
	require.NoError(t, err)
	assert.True(t, cfg.IsBuiltin())

	// Builtin type has nothing to test.
	resp, _ = deReq(t, env, http.MethodPost, "/api/v1/corps/"+corp.ID+"/decision-engine/test", `{"type":"builtin"}`)
	assert.Equal(t, 400, resp.StatusCode)
}
