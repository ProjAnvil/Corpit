package engine

import (
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

func testDiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestResolveBackendForAgent_ExplicitProviderWins(t *testing.T) {
	logger := testDiscardLogger()

	tests := []struct {
		name         string
		provider     string
		configJSON   string
		wantProvider string
		wantPartner  string
	}{
		{
			// DSN_45: a stale stored "claude" provider is repointed by
			// ddlCorpV19; if one still reaches here it falls back to
			// langchain rather than an unregistered provider name.
			name:         "stale claude provider falls back to langchain",
			provider:     "claude",
			configJSON:   `{"partner":"openai"}`,
			wantProvider: "langchain",
			wantPartner:  "openai",
		},
		{
			name:         "langchain reads partner from config JSON",
			provider:     "langchain",
			configJSON:   `{"partner":"openai"}`,
			wantProvider: "langchain",
			wantPartner:  "openai",
		},
		{
			// Empty partner no longer dead-ends the boot: it defaults to
			// anthropic so Claude-era agents keep running (DSN_45).
			name:         "langchain with missing partner key defaults to anthropic",
			provider:     "langchain",
			configJSON:   `{}`,
			wantProvider: "langchain",
			wantPartner:  "anthropic",
		},
		{
			name:         "langchain with empty config defaults to anthropic",
			provider:     "langchain",
			configJSON:   "",
			wantProvider: "langchain",
			wantPartner:  "anthropic",
		},
		{
			name:         "langchain with malformed config defaults to anthropic",
			provider:     "langchain",
			configJSON:   `{invalid`,
			wantProvider: "langchain",
			wantPartner:  "anthropic",
		},
		{
			// DSN_46: direct-era providers (openai/gemini/ollama) are retired
			// and redirect to langchain with the old provider name as the
			// partner. An explicit "partner" key in the config JSON wins over
			// the name-derived partner (the agent was migrated by hand).
			name:         "openai redirects to langchain; config JSON partner wins",
			provider:     "openai",
			configJSON:   `{"partner":"anthropic"}`,
			wantProvider: "langchain",
			wantPartner:  "anthropic",
		},
		{
			// DSN_46: config JSON from the direct era has no "partner" key,
			// so the old provider name becomes the langchain partner.
			name:         "openai without partner key derives partner from provider name",
			provider:     "openai",
			configJSON:   `{"model":"gpt-4o"}`,
			wantProvider: "langchain",
			wantPartner:  "openai",
		},
		{
			name:         "gemini redirects to langchain with gemini partner",
			provider:     "gemini",
			configJSON:   `{}`,
			wantProvider: "langchain",
			wantPartner:  "gemini",
		},
		{
			name:         "ollama redirects to langchain with ollama partner",
			provider:     "ollama",
			configJSON:   `{}`,
			wantProvider: "langchain",
			wantPartner:  "ollama",
		},
		{
			name:         "custom/mock provider passes through untouched",
			provider:     "mock",
			configJSON:   `{}`,
			wantProvider: "mock",
			wantPartner:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Corp defaults must be irrelevant when the provider is explicit.
			gotProvider, gotPartner := resolveBackendForAgent(
				tt.provider, tt.configJSON, "langchain", "ollama", logger, "agent-1", "AgentOne")
			assert.Equal(t, tt.wantProvider, gotProvider)
			assert.Equal(t, tt.wantPartner, gotPartner)
		})
	}
}

func TestResolveBackendForAgent_EmptyProviderUsesCorpDefault(t *testing.T) {
	logger := testDiscardLogger()

	tests := []struct {
		name         string
		corpBackend  string
		corpPartner  string
		wantProvider string
		wantPartner  string
	}{
		{
			// DSN_45: claude_sdk is retired. A stale stored value must still
			// boot on langchain rather than dead-end on an unknown provider.
			name:         "stale claude_sdk default maps to langchain",
			corpBackend:  "claude_sdk",
			corpPartner:  "anthropic",
			wantProvider: "langchain",
			wantPartner:  "anthropic",
		},
		{
			name:         "langchain default uses corp langchain partner",
			corpBackend:  "langchain",
			corpPartner:  "openai",
			wantProvider: "langchain",
			wantPartner:  "openai",
		},
		{
			name:         "langchain default with ollama partner",
			corpBackend:  "langchain",
			corpPartner:  "ollama",
			wantProvider: "langchain",
			wantPartner:  "ollama",
		},
		{
			name:         "empty corp default falls back to langchain",
			corpBackend:  "",
			corpPartner:  "anthropic",
			wantProvider: "langchain",
			wantPartner:  "anthropic",
		},
		{
			name:         "invalid corp default falls back to langchain without erroring",
			corpBackend:  "bogus",
			corpPartner:  "openai",
			wantProvider: "langchain",
			wantPartner:  "openai",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Config JSON partner must be irrelevant when the provider comes
			// from the corp default, not the agent record.
			gotProvider, gotPartner := resolveBackendForAgent(
				"", `{"partner":"ollama"}`, tt.corpBackend, tt.corpPartner, logger, "agent-1", "AgentOne")
			assert.Equal(t, tt.wantProvider, gotProvider)
			assert.Equal(t, tt.wantPartner, gotPartner)
		})
	}
}
