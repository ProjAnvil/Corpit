package provider

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListBackends(t *testing.T) {
	backends := ListBackends()
	require.Len(t, backends, 1)

	byID := map[AgentBackend]BackendInfo{}
	for _, b := range backends {
		byID[b.ID] = b
	}

	lc, ok := byID[BackendLangChain]
	require.True(t, ok)
	assert.Equal(t, "LangChain", lc.DisplayName)
	assert.False(t, lc.RequiresCLI)
	assert.Equal(t, []string{PartnerAnthropic, PartnerOpenAI, PartnerOllama, PartnerGemini}, lc.Partners)
}

func TestMapBackendToProvider(t *testing.T) {
	name, err := MapBackendToProvider(BackendLangChain)
	require.NoError(t, err)
	assert.Equal(t, "langchain", name)

	_, err = MapBackendToProvider("bogus")
	assert.Error(t, err)

	_, err = MapBackendToProvider("")
	assert.Error(t, err)
}

func TestProviderBackend(t *testing.T) {
	b, ok := ProviderBackend("langchain")
	assert.True(t, ok)
	assert.Equal(t, BackendLangChain, b)

	// Direct-API providers are not agent backends.
	for _, name := range []string{"claude", "claude-api", "openai", "gemini", "ollama", "", "bogus"} {
		b, ok := ProviderBackend(name)
		assert.False(t, ok, "provider %q should not map to a backend", name)
		assert.Equal(t, AgentBackend(""), b)
	}
}

// TestBackendProviderRoundTrip ensures every backend maps to a provider that
// reverse-maps to the same backend.
func TestBackendProviderRoundTrip(t *testing.T) {
	for _, info := range ListBackends() {
		name, err := MapBackendToProvider(info.ID)
		require.NoError(t, err)
		back, ok := ProviderBackend(name)
		require.True(t, ok)
		assert.Equal(t, info.ID, back)
	}
}

func TestIsValidBackend(t *testing.T) {
	assert.True(t, IsValidBackend("langchain"))
	assert.False(t, IsValidBackend("claude_sdk")) // retired with the SDK engine (DSN_45)
	assert.False(t, IsValidBackend("claude"))     // provider name, not backend ID
	assert.False(t, IsValidBackend("claude-api")) // direct-API provider, not a backend
	assert.False(t, IsValidBackend(""))
	assert.False(t, IsValidBackend("bogus"))
}

func TestIsValidPartner(t *testing.T) {
	assert.True(t, IsValidPartner("anthropic"))
	assert.True(t, IsValidPartner("openai"))
	assert.True(t, IsValidPartner("ollama"))
	assert.True(t, IsValidPartner("gemini")) // DSN_47 §9.5 (task 18): gemini is a first-class partner
	assert.False(t, IsValidPartner(""))
	assert.False(t, IsValidPartner("bogus"))
}

// TestListBackendsIncludesGeminiPartner guards DSN_47 §9.5: the langchain
// backend advertises all four partners so UI dropdowns and validation errors
// cannot drift from the registry.
func TestListBackendsIncludesGeminiPartner(t *testing.T) {
	backends := ListBackends()
	require.Len(t, backends, 1)
	assert.ElementsMatch(t,
		[]string{PartnerAnthropic, PartnerOpenAI, PartnerOllama, PartnerGemini},
		backends[0].Partners)
}
