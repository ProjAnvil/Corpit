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

func TestOllamaProvider_BasicQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/chat", r.URL.Path)
		resp := map[string]any{
			"message": map[string]any{
				"role":    "assistant",
				"content": "Ollama response",
			},
			"done": true,
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	os.Setenv("OLLAMA_HOST", srv.URL)
	defer os.Unsetenv("OLLAMA_HOST")

	p, err := provider.NewOllamaProvider(nil, &provider.QueryOptions{
		SystemPrompt: "You are a test bot",
		Model:        "llama3",
		MaxTurns:     5,
	})
	require.NoError(t, err)
	assert.Equal(t, "ollama", p.Name())
	assert.True(t, p.SupportsTools())

	msgs, err := p.QuerySync(t.Context(), "Hello", nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	assert.Equal(t, "Ollama response", msgs[0].Content[0].Text)
}

func TestOllamaProvider_BaseURLFromOpts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"models":[]}`))
			return
		}
		resp := map[string]any{
			"message": map[string]any{"role": "assistant", "content": "remote response"},
			"done":    true,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	// Unset env to ensure it uses opts.BaseURL
	os.Unsetenv("OLLAMA_HOST")

	p, err := provider.NewOllamaProvider(nil, &provider.QueryOptions{
		SystemPrompt: "test",
		Model:        "llama3",
		BaseURL:      srv.URL,
	})
	require.NoError(t, err)

	// Verify ping works via BaseURL
	require.NoError(t, p.Ping(t.Context()))

	// Verify query works via BaseURL
	msgs, err := p.QuerySync(t.Context(), "hello", nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	assert.Equal(t, "remote response", msgs[0].Content[0].Text)
}

func TestOllamaProvider_BaseURLPriority(t *testing.T) {
	// BaseURL from opts should take priority over OLLAMA_HOST env
	srvOpts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"models":[]}`))
	}))
	defer srvOpts.Close()

	srvEnv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srvEnv.Close()

	os.Setenv("OLLAMA_HOST", srvEnv.URL)
	defer os.Unsetenv("OLLAMA_HOST")

	p, err := provider.NewOllamaProvider(nil, &provider.QueryOptions{
		SystemPrompt: "test",
		Model:        "llama3",
		BaseURL:      srvOpts.URL,
	})
	require.NoError(t, err)

	// Should pass because opts.BaseURL takes priority over bad OLLAMA_HOST
	require.NoError(t, p.Ping(t.Context()))
}

func TestOllamaProvider_ToolCalling(t *testing.T) {
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		var resp map[string]any
		if callCount == 1 {
			resp = map[string]any{
				"message": map[string]any{
					"role": "assistant",
					"tool_calls": []map[string]any{
						{
							"function": map[string]any{
								"name":      "get_weather",
								"arguments": map[string]any{"city": "Tokyo"},
							},
						},
					},
				},
				"done": true,
			}
		} else {
			resp = map[string]any{
				"message": map[string]any{
					"role":    "assistant",
					"content": "Weather in Tokyo: sunny",
				},
				"done": true,
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	os.Setenv("OLLAMA_HOST", srv.URL)
	defer os.Unsetenv("OLLAMA_HOST")

	tools := []provider.ToolDefinition{
		{
			Name:        "get_weather",
			Description: "Get weather for a city",
			InputSchema: map[string]any{"type": "object"},
			Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
				return map[string]any{"weather": "sunny", "city": args["city"]}, nil
			},
		},
	}

	p, err := provider.NewOllamaProvider(tools, &provider.QueryOptions{
		SystemPrompt: "test",
		Model:        "llama3",
		MaxTurns:     5,
	})
	require.NoError(t, err)

	msgs, err := p.QuerySync(t.Context(), "Weather in Tokyo?", nil)
	require.NoError(t, err)
	assert.Equal(t, 2, callCount)
	require.Len(t, msgs, 2)
	assert.Equal(t, provider.ContentToolUse, msgs[0].Content[0].Type)
	assert.Equal(t, "Weather in Tokyo: sunny", msgs[1].Content[0].Text)
}

func TestOllamaProvider_ServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":"model not found"}`))
	}))
	defer srv.Close()

	os.Setenv("OLLAMA_HOST", srv.URL)
	defer os.Unsetenv("OLLAMA_HOST")

	p, err := provider.NewOllamaProvider(nil, &provider.QueryOptions{
		SystemPrompt: "test",
		Model:        "nonexistent",
		MaxTurns:     5,
	})
	require.NoError(t, err)

	_, err = p.QuerySync(t.Context(), "hello", nil)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "500")
}
