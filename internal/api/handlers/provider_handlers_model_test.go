package handlers_test

// provider_handlers_model_test.go — DSN_47 T9 (§9.2 decision: delete): the
// provider "model" field is retired end-to-end. Create/Update must not write
// a model key into provider_configs.config, DTOs must not echo one, and ping
// must resolve its fallback model from the partner default table
// (provider.DefaultModels) instead of a stored config model. PingTestProvider
// keeps its request-body model (it is unrelated to saved configs).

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

// TestCreateProvider_ModelFieldRetired: a create request carrying a model
// field is accepted but the model is dropped — neither the response DTO nor
// the stored config JSON contains a model key.
func TestCreateProvider_ModelFieldRetired(t *testing.T) {
	env := hcProviderEnv(t)

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers",
		`{"name":"retired-model","type":"langchain","partner":"ollama","model":"legacy-model"}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	body := readBody(t, resp)
	assert.NotContains(t, body, "model", "response DTO must not echo the retired model field")

	var cfg map[string]string
	require.NoError(t, json.Unmarshal([]byte(storedConfigFor(t, env, "retired-model")), &cfg))
	assert.NotContains(t, cfg, "model", "stored config must not persist the retired model field")
	assert.Equal(t, "ollama", cfg["partner"], "unrelated fields are still persisted")
}

// TestUpdateProvider_ModelFieldRetired: an update payload carrying model is
// a no-op for that field; a legacy model already in config is not touched by
// unrelated updates (retiring legacy rows is owned by the migration, DSN_47 T10).
func TestUpdateProvider_ModelFieldRetired(t *testing.T) {
	env := hcProviderEnv(t)

	id := hcCreateProvider(t, env, `{"name":"upd-retired","type":"langchain","partner":"ollama","model":"legacy-model"}`)
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id,
		`{"model":"should-be-ignored","base_url":"http://new:11434"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.NotContains(t, body, "model", "update response must not echo model")
	assert.Equal(t, "http://new:11434", body["base_url"])

	var cfg map[string]string
	require.NoError(t, json.Unmarshal([]byte(storedConfigFor(t, env, "upd-retired")), &cfg))
	assert.NotContains(t, cfg, "model", "update must not write a model key")
	assert.Equal(t, "http://new:11434", cfg["base_url"])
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

// TestPingProvider_ModelFallsBackToPartnerDefault: even when the stored
// config still contains a legacy model (pre-migration row), ping resolves the
// model from provider.DefaultModels for the config's partner. The langchain
// factory is replaced with a probe so the built QueryOptions can be asserted
// without a network round trip.
func TestPingProvider_ModelFallsBackToPartnerDefault(t *testing.T) {
	env := hcProviderEnv(t)

	var captured provider.QueryOptions
	env.eng.ProviderRegistry.Register("langchain", func(tools []provider.ToolDefinition, opts *provider.QueryOptions) (provider.AIProvider, error) {
		captured = *opts
		return &probeProvider{captured: opts}, nil
	})

	ctx := context.Background()
	legacyCfg, err := json.Marshal(map[string]string{
		"model":   "legacy-model",
		"partner": "openai",
		"api_key": "sk-ping",
	})
	require.NoError(t, err)
	require.NoError(t, env.eng.ProviderRegistry.SaveConfig(ctx, &repository.ProviderConfig{
		Name:    "ping-legacy-model",
		Type:    "langchain",
		Config:  string(legacyCfg),
		Enabled: true,
	}))

	// Resolve the id via the API listing.
	list := doGet(t, env.app, "/api/v1/providers")
	require.Equal(t, http.StatusOK, list.StatusCode)
	id := ""
	for _, raw := range readBody(t, list)["providers"].([]any) {
		pc := raw.(map[string]any)
		if pc["name"] == "ping-legacy-model" {
			id = pc["id"].(string)
		}
	}
	require.NotEmpty(t, id)

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers/"+id+"/ping", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, true, readBody(t, resp)["ok"])

	assert.Equal(t, provider.DefaultModelFor("openai"), captured.Model,
		"ping must use the partner default table, not the legacy config model")
	assert.NotEqual(t, "legacy-model", captured.Model)
}

// TestProviderDTO_ModelKeyOmitted: list/get responses carry no model key even
// for rows whose stored config still has one (pre-migration).
func TestProviderDTO_ModelKeyOmitted(t *testing.T) {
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
			assert.NotContains(t, pc, "model", "DTO must not expose model for legacy rows")
			assert.Equal(t, "anthropic", pc["partner"])
		}
	}
}

// Silence unused warnings for the handlers import when only helpers above are
// referenced from other files in this package.
var _ = handlers.New
