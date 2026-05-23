package provider_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIProvider_BasicQuery(t *testing.T) {
	// Fake OpenAI server that returns a canned response.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/chat/completions", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		resp := map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role":    "assistant",
						"content": "Hello, world!",
					},
					"finish_reason": "stop",
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	os.Setenv("OPENAI_BASE_URL", srv.URL)
	os.Setenv("OPENAI_API_KEY", "test-key")
	defer os.Unsetenv("OPENAI_BASE_URL")
	defer os.Unsetenv("OPENAI_API_KEY")

	p, err := provider.NewOpenAIProvider(nil, &provider.QueryOptions{
		SystemPrompt: "You are a test bot",
		Model:        "gpt-4o-mini",
		MaxTurns:     5,
	})
	require.NoError(t, err)
	assert.Equal(t, "openai", p.Name())
	assert.True(t, p.SupportsTools())

	msgs, err := p.QuerySync(t.Context(), "Say hello", nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	assert.Equal(t, provider.RoleAssistant, msgs[0].Role)
	require.Len(t, msgs[0].Content, 1)
	assert.Equal(t, "Hello, world!", msgs[0].Content[0].Text)
}

func TestOpenAIProvider_ToolCalling(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		var resp map[string]any
		if callCount == 1 {
			// First call: return tool call
			resp = map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"role": "assistant",
							"tool_calls": []map[string]any{
								{
									"id":   "call_1",
									"type": "function",
									"function": map[string]any{
										"name":      "get_time",
										"arguments": `{}`,
									},
								},
							},
						},
						"finish_reason": "tool_calls",
					},
				},
			}
		} else {
			// Second call: return final text
			resp = map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"role":    "assistant",
							"content": "The time is 12:00",
						},
						"finish_reason": "stop",
					},
				},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	os.Setenv("OPENAI_BASE_URL", srv.URL)
	os.Setenv("OPENAI_API_KEY", "test-key")
	defer os.Unsetenv("OPENAI_BASE_URL")
	defer os.Unsetenv("OPENAI_API_KEY")

	tools := []provider.ToolDefinition{
		{
			Name:        "get_time",
			Description: "Returns the current time",
			InputSchema: map[string]any{"type": "object"},
			Handler: func(_ context.Context, _ map[string]any) (map[string]any, error) {
				return map[string]any{"time": "12:00"}, nil
			},
		},
	}

	p, err := provider.NewOpenAIProvider(tools, &provider.QueryOptions{
		SystemPrompt: "You are a test bot",
		Model:        "gpt-4o-mini",
		MaxTurns:     5,
	})
	require.NoError(t, err)

	msgs, err := p.QuerySync(t.Context(), "What time is it?", nil)
	require.NoError(t, err)
	assert.Equal(t, 2, callCount)
	require.Len(t, msgs, 2)
	// First message has tool call
	assert.Equal(t, provider.ContentToolUse, msgs[0].Content[0].Type)
	// Second message has final answer
	assert.Equal(t, "The time is 12:00", msgs[1].Content[0].Text)
}

func TestOpenAIProvider_APIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"message":"rate limited","type":"rate_limit_error"}}`))
	}))
	defer srv.Close()

	os.Setenv("OPENAI_BASE_URL", srv.URL)
	os.Setenv("OPENAI_API_KEY", "test-key")
	defer os.Unsetenv("OPENAI_BASE_URL")
	defer os.Unsetenv("OPENAI_API_KEY")

	p, err := provider.NewOpenAIProvider(nil, &provider.QueryOptions{
		SystemPrompt: "test",
		Model:        "gpt-4o-mini",
		MaxTurns:     5,
	})
	require.NoError(t, err)

	_, err = p.QuerySync(t.Context(), "hello", nil)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "429")
}
