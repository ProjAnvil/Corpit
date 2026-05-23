package provider_test

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegistry_CreateClaude(t *testing.T) {
	registry := provider.NewRegistry(nil)
	assert.True(t, registry.Has("claude"))
	assert.True(t, registry.Has("openai"))
	assert.True(t, registry.Has("ollama"))

	p, err := registry.Create("claude", nil, &provider.QueryOptions{
		SystemPrompt: "test",
		Model:        "sonnet",
		MaxTurns:     5,
	})
	require.NoError(t, err)
	assert.Equal(t, "claude", p.Name())
	assert.True(t, p.SupportsTools())
}

func TestRegistry_UnknownProvider(t *testing.T) {
	registry := provider.NewRegistry(nil)
	_, err := registry.Create("anthropic-legacy", nil, &provider.QueryOptions{})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "unknown provider")
}

func TestRegistry_CustomFactory(t *testing.T) {
	registry := provider.NewRegistry(nil)
	registry.Register("mock", func(tools []provider.ToolDefinition, opts *provider.QueryOptions) (provider.AIProvider, error) {
		return &mockProvider{}, nil
	})
	assert.True(t, registry.Has("mock"))

	p, err := registry.Create("mock", nil, &provider.QueryOptions{})
	require.NoError(t, err)
	assert.Equal(t, "mock", p.Name())
}

func TestClaudeProvider_WithTools(t *testing.T) {
	tools := []provider.ToolDefinition{
		{
			Name:        "test_tool",
			Description: "A test tool",
			InputSchema: map[string]any{"type": "object"},
		},
	}
	p, err := provider.NewClaudeProvider(tools, &provider.QueryOptions{
		SystemPrompt: "test",
		Model:        "sonnet",
		MaxTurns:     5,
		WorkingDir:   "/tmp",
	})
	require.NoError(t, err)
	assert.Equal(t, "claude", p.Name())
	assert.True(t, p.SupportsTools())
	assert.NoError(t, p.Close())
}

type mockProvider struct{}

func (m *mockProvider) Name() string                 { return "mock" }
func (m *mockProvider) Ping(_ context.Context) error { return nil }
func (m *mockProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, nil
}
func (m *mockProvider) SupportsTools() bool { return false }
func (m *mockProvider) Close() error        { return nil }

// --- LoggingProvider tests ---

type recordingProvider struct {
	name     string
	response []provider.ProviderMessage
	err      error
	called   bool
}

func (r *recordingProvider) Name() string                 { return r.name }
func (r *recordingProvider) Ping(_ context.Context) error { return nil }
func (r *recordingProvider) SupportsTools() bool          { return true }
func (r *recordingProvider) Close() error                 { return nil }
func (r *recordingProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	r.called = true
	return r.response, r.err
}

func TestLoggingProvider_DelegatesAndLogs(t *testing.T) {
	inner := &recordingProvider{
		name: "test-provider",
		response: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentText, Text: "Hello, world!"},
				},
			},
		},
	}

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	lp := provider.NewLoggingProvider(inner, logger)

	assert.Equal(t, "test-provider", lp.Name())
	assert.True(t, lp.SupportsTools())

	msgs, err := lp.QuerySync(context.Background(), "Hi there", nil)
	require.NoError(t, err)
	assert.True(t, inner.called)
	assert.Len(t, msgs, 1)

	logOutput := buf.String()
	assert.Contains(t, logOutput, "provider_request")
	assert.Contains(t, logOutput, "provider_response")
	assert.Contains(t, logOutput, "Hi there")
	assert.Contains(t, logOutput, "test-provider")
}

func TestLoggingProvider_LogsError(t *testing.T) {
	inner := &recordingProvider{
		name: "fail-provider",
		err:  assert.AnError,
	}

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	lp := provider.NewLoggingProvider(inner, logger)
	_, err := lp.QuerySync(context.Background(), "test", nil)
	assert.Error(t, err)

	logOutput := buf.String()
	assert.Contains(t, logOutput, "provider_response_error")
}

func TestLoggingProvider_Ping(t *testing.T) {
	inner := &recordingProvider{name: "ping-test"}
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	lp := provider.NewLoggingProvider(inner, logger)
	assert.NoError(t, lp.Ping(context.Background()))
}
