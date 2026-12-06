package engine

// agent_profile_credentials_internal_test.go — DSN_47 T14 (§9.2): agent
// credential resolution gains a unified entry point, resolveAgentCredentials.
// A non-empty "provider_profile" key in the agent's config JSON resolves by
// EXACT provider-config name (must be enabled; no match is an error — never a
// silent env-var fallback, AC-11) and the effective partner comes from the
// profile row. An empty/absent profile falls back to legacy type+partner
// resolution with the caller's partner passed through unchanged.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// insertProfileRow seeds a provider_configs row from an arbitrary config map
// so tests can carry any combination of partner / api_key_encrypted /
// base_url / api_style.
func insertProfileRow(t *testing.T, eng *Engine, name string, configData map[string]string, enabled bool) {
	t.Helper()
	raw, err := json.Marshal(configData)
	require.NoError(t, err)
	require.NoError(t, repository.NewProviderConfigRepo(eng.GlobalDB).Create(
		context.Background(), &repository.ProviderConfig{
			Name: name, Type: "langchain", Config: string(raw), Enabled: enabled,
		}))
}

func encryptedTestKey(t *testing.T, eng *Engine, key string) string {
	t.Helper()
	ek, err := repository.NewEncryptionKeyRepo(eng.GlobalDB).Get(context.Background())
	require.NoError(t, err)
	enc, err := crypto.Encrypt(ek.PublicKey, key)
	require.NoError(t, err)
	return enc
}

// TestResolveAgentCredentials_ProfileMatch: the profile row supplies
// key/base_url/api_style AND the effective partner — even when the agent's
// config carries a different legacy partner and a decoy legacy row would have
// matched type+partner resolution.
func TestResolveAgentCredentials_ProfileMatch(t *testing.T) {
	eng := newPartnerTestEngine(t)

	insertProfileRow(t, eng, "my-prof", map[string]string{
		"partner":           "anthropic",
		"api_key_encrypted": encryptedTestKey(t, eng, "sk-prof"),
		"base_url":          "https://prof.proxy",
		"api_style":         "responses",
		"model":             "glm-5-air",
	}, true)
	// Decoy: legacy anthropic row that WOULD match if profile resolution
	// silently fell through to type+partner.
	insertProfileRow(t, eng, "legacy-anth", map[string]string{
		"partner":           "anthropic",
		"api_key_encrypted": encryptedTestKey(t, eng, "sk-legacy"),
	}, true)

	configJSON := `{"provider_profile":"my-prof","partner":"openai"}`
	key, baseURL, apiStyle, cfgModel, effPartner, err := eng.resolveAgentCredentials(
		context.Background(), configJSON, "langchain", "openai")
	require.NoError(t, err)
	assert.Equal(t, "sk-prof", key)
	assert.Equal(t, "https://prof.proxy", baseURL)
	assert.Equal(t, "responses", apiStyle)
	assert.Equal(t, "glm-5-air", cfgModel, "the profile row's pinned model surfaces for agents without their own")
	assert.Equal(t, "anthropic", effPartner, "effective partner must come from the profile row")
}

// TestResolveAgentCredentials_ProfileKeylessWithBaseURL: an ollama-style
// profile (no key, base_url present) resolves keyless with its partner.
func TestResolveAgentCredentials_ProfileKeylessWithBaseURL(t *testing.T) {
	eng := newPartnerTestEngine(t)

	insertProfileRow(t, eng, "ollama-prof", map[string]string{
		"partner":  "ollama",
		"base_url": "https://my-ollama:11434",
	}, true)

	key, baseURL, apiStyle, cfgModel, effPartner, err := eng.resolveAgentCredentials(
		context.Background(), `{"provider_profile":"ollama-prof"}`, "langchain", "")
	require.NoError(t, err)
	assert.Empty(t, key)
	assert.Equal(t, "https://my-ollama:11434", baseURL)
	assert.Empty(t, apiStyle)
	assert.Empty(t, cfgModel, "no pinned model on this profile")
	assert.Equal(t, "ollama", effPartner)
}

// TestResolveAgentCredentials_ProfileNotFound: a profile name with no row is
// an error naming the profile (AC-11: no silent env fallback).
func TestResolveAgentCredentials_ProfileNotFound(t *testing.T) {
	eng := newPartnerTestEngine(t)

	_, _, _, _, _, err := eng.resolveAgentCredentials(
		context.Background(), `{"provider_profile":"ghost"}`, "langchain", "anthropic")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ghost")
}

// TestResolveAgentCredentials_ProfileDisabled: a disabled profile row is
// treated as a miss — error, not fallback.
func TestResolveAgentCredentials_ProfileDisabled(t *testing.T) {
	eng := newPartnerTestEngine(t)

	insertProfileRow(t, eng, "off-prof", map[string]string{
		"partner": "anthropic",
	}, false)

	_, _, _, _, _, err := eng.resolveAgentCredentials(
		context.Background(), `{"provider_profile":"off-prof"}`, "langchain", "anthropic")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "off-prof")
}

// TestResolveAgentCredentials_EmptyProfileFallsBackToLegacy: absent /
// empty-string profile keeps the legacy type+partner behavior, and the
// effective partner is the caller's partner passed through unchanged.
func TestResolveAgentCredentials_EmptyProfileFallsBackToLegacy(t *testing.T) {
	eng := newPartnerTestEngine(t)

	insertProfileRow(t, eng, "legacy-anth", map[string]string{
		"partner":           "anthropic",
		"api_key_encrypted": encryptedTestKey(t, eng, "sk-legacy"),
		"base_url":          "https://legacy.proxy",
	}, true)

	for _, configJSON := range []string{"", `{}`, `{"partner":"anthropic"}`, `{"provider_profile":""}`, `{"provider_profile":"   "}`} {
		key, baseURL, apiStyle, cfgModel, effPartner, err := eng.resolveAgentCredentials(
			context.Background(), configJSON, "langchain", "anthropic")
		require.NoError(t, err, "configJSON=%q", configJSON)
		assert.Equal(t, "sk-legacy", key, "configJSON=%q", configJSON)
		assert.Equal(t, "https://legacy.proxy", baseURL, "configJSON=%q", configJSON)
		assert.Empty(t, apiStyle)
		assert.Empty(t, cfgModel, "configJSON=%q", configJSON)
		assert.Equal(t, "anthropic", effPartner, "configJSON=%q", configJSON)
	}
}
