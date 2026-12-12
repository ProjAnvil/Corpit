package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// insertServiceConfig stores one langchain provider config row. It mirrors the
// production shape: partner, base_url, optional pinned model, optional default
// mark, and an encrypted API key.
func insertServiceConfig(t *testing.T, db *sql.DB, name, partner, apiKey, baseURL, model string, isDefault, enabled bool) {
	t.Helper()
	ctx := context.Background()
	data := map[string]string{
		"partner":           partner,
		"api_key_encrypted": "",
	}
	if baseURL != "" {
		data["base_url"] = baseURL
	}
	if model != "" {
		data["model"] = model
	}
	if isDefault {
		data["default"] = "true"
	}
	if apiKey != "" {
		ek, err := repository.NewEncryptionKeyRepo(db).Get(ctx)
		require.NoError(t, err)
		enc, err := crypto.Encrypt(ek.PublicKey, apiKey)
		require.NoError(t, err)
		data["api_key_encrypted"] = enc
	} else {
		delete(data, "api_key_encrypted")
	}
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	require.NoError(t, repository.NewProviderConfigRepo(db).Create(ctx, &repository.ProviderConfig{
		Name:    name,
		Type:    "langchain",
		Config:  string(raw),
		Enabled: enabled,
	}))
}

// TestResolveAgentCredentials_FallsBackToMarkedDefaultService covers the
// failure seen in production: an agent keeps a stale "anthropic" partner while
// the only configured service is an OpenAI-compatible endpoint. Without the
// fallback the agent boots with an empty API key and every LLM call returns
// 401, so the decide stage degrades to SILENCE.
func TestResolveAgentCredentials_FallsBackToMarkedDefaultService(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()
	insertServiceConfig(t, eng.GlobalDB, "deepseek", "openai",
		"sk-deepseek", "https://api.deepseek.com", "deepseek-v4-flash", true, true)

	key, baseURL, _, cfgModel, eff, err := eng.resolveAgentCredentials(
		ctx, `{"partner":"anthropic"}`, "langchain", "anthropic")
	require.NoError(t, err)
	assert.Equal(t, "sk-deepseek", key, "the default service key must reach the agent")
	assert.Equal(t, "https://api.deepseek.com", baseURL, "the default service endpoint must reach the agent")
	assert.Equal(t, "deepseek-v4-flash", cfgModel, "the pinned model must reach the agent")
	assert.Equal(t, "openai", eff, "the effective partner must match the endpoint protocol")
}

// TestResolveAgentCredentials_UsesOnlyEnabledServiceWithoutMark covers a
// config created at runtime before ensureDefaultServiceMarked runs again.
func TestResolveAgentCredentials_UsesOnlyEnabledServiceWithoutMark(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()
	insertServiceConfig(t, eng.GlobalDB, "deepseek", "openai",
		"sk-deepseek", "https://api.deepseek.com", "", false, true)

	key, _, _, _, eff, err := eng.resolveAgentCredentials(
		ctx, `{"partner":"anthropic"}`, "langchain", "anthropic")
	require.NoError(t, err)
	assert.Equal(t, "sk-deepseek", key, "a single enabled service is the unambiguous default")
	assert.Equal(t, "openai", eff)
}

// TestResolveAgentCredentials_KeepsMatchingLegacyPartner guards against
// redirecting agents that already resolve to a valid service.
func TestResolveAgentCredentials_KeepsMatchingLegacyPartner(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()
	insertServiceConfig(t, eng.GlobalDB, "anthropic-svc", "anthropic",
		"sk-anthropic", "https://proxy.anthropic", "claude-sonnet-4-5", false, true)
	insertServiceConfig(t, eng.GlobalDB, "deepseek", "openai",
		"sk-deepseek", "https://api.deepseek.com", "deepseek-v4-flash", true, true)

	key, _, _, cfgModel, eff, err := eng.resolveAgentCredentials(
		ctx, `{"partner":"anthropic"}`, "langchain", "anthropic")
	require.NoError(t, err)
	assert.Equal(t, "sk-anthropic", key, "a matching partner must win over the default service")
	assert.Equal(t, "claude-sonnet-4-5", cfgModel)
	assert.Equal(t, "anthropic", eff)
}

// TestResolveAgentCredentials_DoesNotGuessWithTwoUnmarkedServices guards the
// documented policy: with 2+ enabled services and no default mark the engine
// never picks one.
func TestResolveAgentCredentials_DoesNotGuessWithTwoUnmarkedServices(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()
	insertServiceConfig(t, eng.GlobalDB, "svc-a", "openai",
		"sk-a", "https://a.example", "m-a", false, true)
	insertServiceConfig(t, eng.GlobalDB, "svc-b", "anthropic",
		"sk-b", "https://b.example", "m-b", false, true)

	key, baseURL, _, _, eff, err := eng.resolveAgentCredentials(
		ctx, `{"partner":"gemini"}`, "langchain", "gemini")
	require.NoError(t, err)
	assert.Empty(t, key, "no default is marked, so no key must be invented")
	assert.Empty(t, baseURL)
	assert.Equal(t, "gemini", eff, "the legacy partner must stay unchanged")
}

// TestResolveAgentCredentials_ProfileWinsOverDefault guards the explicit
// provider_profile path, which resolves by exact service name.
func TestResolveAgentCredentials_ProfileWinsOverDefault(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()
	insertServiceConfig(t, eng.GlobalDB, "deepseek", "openai",
		"sk-deepseek", "https://api.deepseek.com", "deepseek-v4-flash", true, true)
	insertServiceConfig(t, eng.GlobalDB, "anthropic-svc", "anthropic",
		"sk-anthropic", "https://proxy.anthropic", "claude-sonnet-4-5", false, true)

	key, _, _, _, eff, err := eng.resolveAgentCredentials(
		ctx, `{"partner":"gemini","provider_profile":"anthropic-svc"}`, "langchain", "gemini")
	require.NoError(t, err)
	assert.Equal(t, "sk-anthropic", key, "the named profile must win over the default service")
	assert.Equal(t, "anthropic", eff)
}

// TestDefaultServiceModel_ReadsMarkedRow verifies the boot-time model repair
// reads the same default row as credential resolution.
func TestDefaultServiceModel_ReadsMarkedRow(t *testing.T) {
	eng := newPartnerTestEngine(t)
	insertServiceConfig(t, eng.GlobalDB, "deepseek", "openai",
		"sk-deepseek", "https://api.deepseek.com", "deepseek-v4-flash", true, true)

	model, name := eng.defaultServiceModel(context.Background())
	assert.Equal(t, "deepseek-v4-flash", model)
	assert.Equal(t, "deepseek", name)
}

// TestPatchAgentDefaults_PreservesServiceBinding is the regression guard for
// the restart data loss: PatchAgentDefaults rewrote agents.config from a typed
// struct that did not model partner or provider_profile.
func TestPatchAgentDefaults_PreservesServiceBinding(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()
	corp := &repository.Corp{Name: "BindingCorp", Mission: "testing", Config: "{}"}
	require.NoError(t, repository.NewCorpRepo(eng.GlobalDB).Create(ctx, corp))
	eng.corpID = corp.ID
	eng.OrgManager.SetCorpID(corp.ID)

	cfg := map[string]any{
		"partner":                "openai",
		"provider_profile":       "deepseek",
		"model_params":           map[string]any{"temperature": 0.4},
		"disabled_builtin_tools": []string{"bash"},
		"personality":            map[string]any{"persona": "existing persona", "temperament": "balanced"},
		"allowed_tools":          []string{"not-derived"}, // forces a rewrite
		"tool_mode":              "restricted",
		"workspace_scope":        "src",
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	ag := &repository.Agent{
		ID:       "agent-with-binding",
		CorpID:   corp.ID,
		Name:     "Bound Agent",
		Role:     "Engineer",
		Level:    "IC",
		Provider: "langchain",
		Model:    "deepseek-v4-flash",
		Config:   string(raw),
	}
	require.NoError(t, eng.OrgManager.CreateAgent(ctx, ag))
	require.NoError(t, eng.PatchAgentDefaults(ctx))

	stored, err := eng.OrgManager.GetAgent(ctx, ag.ID)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(stored.Config), &got))
	assert.Equal(t, "openai", got["partner"], "the legacy partner must survive the boot rewrite")
	assert.Equal(t, "deepseek", got["provider_profile"], "the service binding must survive the boot rewrite")
	assert.Equal(t, "src", got["workspace_scope"], "unknown keys must survive the boot rewrite")
	assert.Contains(t, got, "model_params", "model sampling overrides must survive the boot rewrite")
	assert.Contains(t, got, "disabled_builtin_tools", "tool overrides must survive the boot rewrite")
}
