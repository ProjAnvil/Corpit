package engine

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ProjAnvil/Corpit/internal/provider"
)

func TestApplyProviderEnvOverridesGlobalAndScoped(t *testing.T) {
	t.Setenv("CORPIT_PROVIDER_API_KEY", "global-key")
	t.Setenv("CORPIT_PROVIDER_BASE_URL", "https://global.example/v1")

	opts := &provider.QueryOptions{Partner: "openai", APIKey: "db-key", Model: "db-model"}
	applyProviderEnvOverrides(opts)
	assert.Equal(t, "global-key", opts.APIKey, "global env must override the stored key")
	assert.Equal(t, "https://global.example/v1", opts.BaseURL)
	assert.Equal(t, "db-model", opts.Model, "unset model env must leave the profile model")

	// Partner-scoped names beat the global ones.
	t.Setenv("CORPIT_PROVIDER_OPENAI_API_KEY", "scoped-key")
	t.Setenv("CORPIT_PROVIDER_OPENAI_BASE_URL", "https://scoped.example/v1")
	applyProviderEnvOverrides(opts)
	assert.Equal(t, "scoped-key", opts.APIKey)
	assert.Equal(t, "https://scoped.example/v1", opts.BaseURL)
}

func TestApplyProviderEnvOverridesPartnerAndModel(t *testing.T) {
	t.Setenv("CORPIT_PROVIDER_PARTNER", "anthropic")
	t.Setenv("CORPIT_PROVIDER_MODEL", "claude-3-7-sonnet")
	t.Setenv("CORPIT_PROVIDER_ANTHROPIC_API_KEY", "ant-key")

	opts := &provider.QueryOptions{Partner: "openai"}
	applyProviderEnvOverrides(opts)
	assert.Equal(t, "anthropic", opts.Partner, "partner env applies before scoped lookups")
	assert.Equal(t, "ant-key", opts.APIKey, "scoped lookup must use the overridden partner")
	assert.Equal(t, "claude-3-7-sonnet", opts.Model)
}

func TestApplyProviderEnvOverridesUnsetChangesNothing(t *testing.T) {
	opts := &provider.QueryOptions{
		Partner: "ollama", APIKey: "db-key", BaseURL: "http://db:11434",
		Model: "llama3", APIStyle: "chat_completions",
	}
	applyProviderEnvOverrides(opts)
	assert.Equal(t, "ollama", opts.Partner)
	assert.Equal(t, "db-key", opts.APIKey)
	assert.Equal(t, "http://db:11434", opts.BaseURL)
	assert.Equal(t, "llama3", opts.Model)
	assert.Equal(t, "chat_completions", opts.APIStyle)
}

func TestProviderEnvVarNaming(t *testing.T) {
	assert.Equal(t, "CORPIT_PROVIDER_API_KEY", providerEnvVar("", "API_KEY"))
	assert.Equal(t, "CORPIT_PROVIDER_OPENAI_API_KEY", providerEnvVar("OPENAI", "API_KEY"))
	assert.Equal(t, "ANTHROPIC", providerEnvPartner("anthropic"))
	assert.Equal(t, "GEMINI", providerEnvPartner("gemini"))
	assert.Equal(t, "", providerEnvPartner(""))
}
