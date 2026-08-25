package provider

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListBackends(t *testing.T) {
	backends := ListBackends()
	require.Len(t, backends, 2)

	byID := map[AgentBackend]BackendInfo{}
	for _, b := range backends {
		byID[b.ID] = b
	}

	sdk, ok := byID[BackendClaudeSDK]
	require.True(t, ok)
	assert.Equal(t, "Claude Agent SDK", sdk.DisplayName)
	assert.True(t, sdk.RequiresCLI)
	assert.Empty(t, sdk.Partners)

	lc, ok := byID[BackendLangChain]
	require.True(t, ok)
	assert.Equal(t, "LangChain", lc.DisplayName)
	assert.False(t, lc.RequiresCLI)
	assert.Equal(t, []string{PartnerAnthropic, PartnerOpenAI, PartnerOllama}, lc.Partners)
}

func TestMapBackendToProvider(t *testing.T) {
	name, err := MapBackendToProvider(BackendClaudeSDK)
	require.NoError(t, err)
	assert.Equal(t, "claude", name)

	name, err = MapBackendToProvider(BackendLangChain)
	require.NoError(t, err)
	assert.Equal(t, "langchain", name)

	_, err = MapBackendToProvider("bogus")
	assert.Error(t, err)

	_, err = MapBackendToProvider("")
	assert.Error(t, err)
}

func TestProviderBackend(t *testing.T) {
	b, ok := ProviderBackend("claude")
	assert.True(t, ok)
	assert.Equal(t, BackendClaudeSDK, b)

	b, ok = ProviderBackend("langchain")
	assert.True(t, ok)
	assert.Equal(t, BackendLangChain, b)

	// Direct-API providers are not agent backends.
	for _, name := range []string{"claude-api", "openai", "gemini", "ollama", "", "bogus"} {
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
	assert.True(t, IsValidBackend("claude_sdk"))
	assert.True(t, IsValidBackend("langchain"))
	assert.False(t, IsValidBackend("claude"))     // provider name, not backend ID
	assert.False(t, IsValidBackend("claude-api")) // direct-API provider, not a backend
	assert.False(t, IsValidBackend(""))
	assert.False(t, IsValidBackend("bogus"))
}

func TestIsValidPartner(t *testing.T) {
	assert.True(t, IsValidPartner("anthropic"))
	assert.True(t, IsValidPartner("openai"))
	assert.True(t, IsValidPartner("ollama"))
	assert.False(t, IsValidPartner("gemini"))
	assert.False(t, IsValidPartner(""))
	assert.False(t, IsValidPartner("bogus"))
}
