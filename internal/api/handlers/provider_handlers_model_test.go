package handlers_test

// provider_handlers_model_test.go — the provider config's optional "model"
// key, restored post-DSN_47 §9.2: configs may pin a custom model id (e.g.
// deepseek / glm / qwen served on an OpenAI-compatible base_url). These
// tests pin the full lifecycle: create stores it, update sets/clears it,
// DTOs echo it, and ping prefers it over the partner default table.
// Agents inherit it only when they carry no model of their own (engine
// resolveAgentCredentials — see the engine tests).

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// storedConfigFor returns the raw config JSON of the provider config saved
// under the given name.
func storedConfigFor(t *testing.T, env *testEnv, name string) string {
	t.Helper()
	configs, err := env.eng.ProviderRegistry.ListConfigs(context.Background())
	require.NoError(t, err)
	for _, pc := range configs {
		if pc.Name == name {
			return pc.Config
		}
	}
	t.Fatalf("provider config %q not found", name)
	return ""
}

// TestCreateProvider_ModelRoundTrip: a create request carrying a model
// stores it, echoes it in the DTO, and trims surrounding whitespace. An
// empty model stays absent (partner default applies).
func TestCreateProvider_ModelRoundTrip(t *testing.T) {
	env := hcProviderEnv(t)

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers",
		`{"name":"custom-model","type":"langchain","partner":"openai","base_url":"https://api.deepseek.com/v1","model":"  deepseek-v4-flash  "}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "deepseek-v4-flash", body["model"], "response DTO must echo the pinned model")

	var cfg map[string]string
	require.NoError(t, json.Unmarshal([]byte(storedConfigFor(t, env, "custom-model")), &cfg))
	assert.Equal(t, "deepseek-v4-flash", cfg["model"], "stored config must persist the model (trimmed)")
	assert.Equal(t, "openai", cfg["partner"])

	// Empty model = not pinned.
	resp2 := doPost(t, env.app, http.MethodPost, "/api/v1/providers",
		`{"name":"no-model","type":"langchain","partner":"ollama"}`)
	require.Equal(t, http.StatusCreated, resp2.StatusCode)
	var cfg2 map[string]string
	require.NoError(t, json.Unmarshal([]byte(storedConfigFor(t, env, "no-model")), &cfg2))
	assert.NotContains(t, cfg2, "model")
}

// TestUpdateProvider_ModelSetAndClear: update sets, replaces and clears the
// pinned model; unrelated keys are untouched.
func TestUpdateProvider_ModelSetAndClear(t *testing.T) {
	env := hcProviderEnv(t)

	id := hcCreateProvider(t, env, `{"name":"upd-model","type":"langchain","partner":"openai"}`)

	// Set.
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id,
		`{"model":"glm-5","base_url":"https://open.bigmodel.cn/api/paas/v4"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "glm-5", readBody(t, resp)["model"])
	cfg := storedCfgMap(t, env, "upd-model")
	assert.Equal(t, "glm-5", cfg["model"])
	assert.Equal(t, "https://open.bigmodel.cn/api/paas/v4", cfg["base_url"])

	// Replace.
	resp2 := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, `{"model":"qwen3-max"}`)
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	assert.Equal(t, "qwen3-max", readBody(t, resp2)["model"])
	assert.Equal(t, "qwen3-max", storedCfgMap(t, env, "upd-model")["model"])

	// Clear (empty string) — falls back to the partner default.
	resp3 := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, `{"model":""}`)
	require.Equal(t, http.StatusOK, resp3.StatusCode)
	assert.Empty(t, readBody(t, resp3)["model"])
	cfg3 := storedCfgMap(t, env, "upd-model")
	assert.NotContains(t, cfg3, "model", "clearing must delete the key")
	assert.Equal(t, "https://open.bigmodel.cn/api/paas/v4", cfg3["base_url"], "unrelated keys survive a clear")
}

// storedCfgMap decodes the named config's stored JSON into a FRESH map —
// decoding into a reused map merges and leaves stale keys behind.
func storedCfgMap(t *testing.T, env *testEnv, name string) map[string]string {
	t.Helper()
	var cfg map[string]string
	require.NoError(t, json.Unmarshal([]byte(storedConfigFor(t, env, name)), &cfg))
	return cfg
}

// probeProvider captures the QueryOptions a ping was built with and reports
// success, letting tests assert which model the handler resolved.
type probeProvider struct{ captured *provider.QueryOptions }

func (p *probeProvider) Name() string                   { return "langchain" }
func (p *probeProvider) Ping(ctx context.Context) error { return nil }
func (p *probeProvider) QuerySync(ctx context.Context, prompt string, opts *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, nil
}
func (p *probeProvider) SupportsTools() bool { return false }
func (p *probeProvider) Close() error        { return nil }

// TestPingProvider_PrefersConfigModel: when the stored config pins a model,
// ping uses it; without a pinned model, ping falls back to the partner
// default table (provider.DefaultModels). The langchain factory is replaced
// with a probe so the built QueryOptions can be asserted without a network
// round trip.
func TestPingProvider_PrefersConfigModel(t *testing.T) {
	env := hcProviderEnv(t)

	var captured provider.QueryOptions
	env.eng.ProviderRegistry.Register("langchain", func(tools []provider.ToolDefinition, opts *provider.QueryOptions) (provider.AIProvider, error) {
		captured = *opts
		return &probeProvider{captured: opts}, nil
	})

	ctx := context.Background()
	pinnedCfg, err := json.Marshal(map[string]string{
		"model":   "deepseek-v4-flash",
		"partner": "openai",
		"api_key": "sk-ping",
	})
	require.NoError(t, err)
	require.NoError(t, env.eng.ProviderRegistry.SaveConfig(ctx, &repository.ProviderConfig{
		Name:    "ping-pinned-model",
		Type:    "langchain",
		Config:  string(pinnedCfg),
		Enabled: true,
	}))
	unpinnedCfg, err := json.Marshal(map[string]string{
		"partner": "openai",
		"api_key": "sk-ping",
	})
	require.NoError(t, err)
	require.NoError(t, env.eng.ProviderRegistry.SaveConfig(ctx, &repository.ProviderConfig{
		Name:    "ping-unpinned-model",
		Type:    "langchain",
		Config:  string(unpinnedCfg),
		Enabled: true,
	}))

	// Resolve ids via the API listing.
	list := doGet(t, env.app, "/api/v1/providers")
	require.Equal(t, http.StatusOK, list.StatusCode)
	pinnedID, unpinnedID := "", ""
	for _, raw := range readBody(t, list)["providers"].([]any) {
		pc := raw.(map[string]any)
		switch pc["name"] {
		case "ping-pinned-model":
			pinnedID = pc["id"].(string)
		case "ping-unpinned-model":
			unpinnedID = pc["id"].(string)
		}
	}
	require.NotEmpty(t, pinnedID)
	require.NotEmpty(t, unpinnedID)

	// Pinned: the config model wins over the partner default.
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers/"+pinnedID+"/ping", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, true, readBody(t, resp)["ok"])
	assert.Equal(t, "deepseek-v4-flash", captured.Model,
		"ping must use the config's pinned model")

	// Unpinned: the partner default table applies.
	resp2 := doPost(t, env.app, http.MethodPost, "/api/v1/providers/"+unpinnedID+"/ping", "")
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	assert.Equal(t, true, readBody(t, resp2)["ok"])
	assert.Equal(t, provider.DefaultModelFor("openai"), captured.Model,
		"without a pinned model ping uses the partner default")
}

// TestProviderDTO_ModelExposed: list/get responses surface the stored model
// (including rows written before the key was restored).
func TestProviderDTO_ModelExposed(t *testing.T) {
	env := hcProviderEnv(t)

	ctx := context.Background()
	legacyCfg, err := json.Marshal(map[string]string{"model": "legacy-model", "partner": "anthropic"})
	require.NoError(t, err)
	require.NoError(t, env.eng.ProviderRegistry.SaveConfig(ctx, &repository.ProviderConfig{
		Name:    "legacy-row",
		Type:    "langchain",
		Config:  string(legacyCfg),
		Enabled: true,
	}))

	resp := doGet(t, env.app, "/api/v1/providers")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	for _, raw := range readBody(t, resp)["providers"].([]any) {
		pc := raw.(map[string]any)
		if pc["name"] == "legacy-row" {
			assert.Equal(t, "legacy-model", pc["model"], "DTO must expose the stored model")
			assert.Equal(t, "anthropic", pc["partner"])
		}
	}
}

// Silence unused warnings for the handlers import when only helpers above are
// referenced from other files in this package.
var _ = handlers.New

// TestProviderDefaultFlag: the "default" mark is exclusive — create marks,
// a later create/update marking another config clears the first — and a
// disabled config cannot be the default.
func TestProviderDefaultFlag(t *testing.T) {
	env := hcProviderEnv(t)

	// Create two enabled configs.
	id1 := hcCreateProvider(t, env, `{"name":"svc-a","type":"langchain","partner":"openai","model":"m-a"}`)
	id2 := hcCreateProvider(t, env, `{"name":"svc-b","type":"langchain","partner":"anthropic","model":"m-b"}`)

	// Mark the first as default.
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id1, `{"is_default":true}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, true, readBody(t, resp)["is_default"])

	// Marking the second clears the first (exclusive).
	resp2 := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id2, `{"is_default":true}`)
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	list := doGet(t, env.app, "/api/v1/providers")
	require.Equal(t, http.StatusOK, list.StatusCode)
	states := map[string]bool{}
	for _, raw := range readBody(t, list)["providers"].([]any) {
		pc := raw.(map[string]any)
		if pc["name"] == "svc-a" || pc["name"] == "svc-b" {
			states[pc["name"].(string)] = pc["is_default"] == true
		}
	}
	assert.False(t, states["svc-a"], "previous default must be cleared")
	assert.True(t, states["svc-b"], "new default must be set")

	// Create-with-default also clears existing marks.
	id3 := hcCreateProvider(t, env, `{"name":"svc-c","type":"langchain","partner":"ollama","is_default":true}`)
	list2 := doGet(t, env.app, "/api/v1/providers")
	for _, raw := range readBody(t, list2)["providers"].([]any) {
		pc := raw.(map[string]any)
		if pc["name"] == "svc-b" {
			assert.False(t, pc["is_default"] == true, "create-with-default must clear prior marks")
		}
	}

	// A disabled config cannot be the default.
	resp3 := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id3, `{"is_default":true,"enabled":false}`)
	assert.Equal(t, http.StatusBadRequest, resp3.StatusCode)

	// Unmark works.
	resp4 := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id3, `{"is_default":false}`)
	require.Equal(t, http.StatusOK, resp4.StatusCode)
	assert.NotEqual(t, true, readBody(t, resp4)["is_default"])
}
