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
			name:         "claude ignores corp defaults and partner",
			provider:     "claude",
			configJSON:   `{"partner":"openai"}`,
			wantProvider: "claude",
			wantPartner:  "",
		},
		{
			name:         "langchain reads partner from config JSON",
			provider:     "langchain",
			configJSON:   `{"partner":"openai"}`,
			wantProvider: "langchain",
			wantPartner:  "openai",
		},
		{
			name:         "langchain with missing partner key resolves empty partner",
			provider:     "langchain",
			configJSON:   `{}`,
			wantProvider: "langchain",
			wantPartner:  "",
		},
		{
			name:         "langchain with empty config resolves empty partner",
			provider:     "langchain",
			configJSON:   "",
			wantProvider: "langchain",
			wantPartner:  "",
		},
		{
			name:         "langchain with malformed config resolves empty partner",
			provider:     "langchain",
			configJSON:   `{invalid`,
			wantProvider: "langchain",
			wantPartner:  "",
		},
		{
			name:         "direct-API provider passes through with empty partner",
			provider:     "claude-api",
			configJSON:   `{"partner":"anthropic"}`,
			wantProvider: "claude-api",
			wantPartner:  "",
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
			name:         "claude_sdk default maps to claude with empty partner",
			corpBackend:  "claude_sdk",
			corpPartner:  "anthropic",
			wantProvider: "claude",
			wantPartner:  "",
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
			name:         "empty corp default falls back to claude",
			corpBackend:  "",
			corpPartner:  "anthropic",
			wantProvider: "claude",
			wantPartner:  "",
		},
		{
			name:         "invalid corp default falls back to claude_sdk without erroring",
			corpBackend:  "bogus",
			corpPartner:  "openai",
			wantProvider: "claude",
			wantPartner:  "",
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
