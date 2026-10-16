package provider_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHealthChecker_InitialState(t *testing.T) {
	reg := provider.NewRegistry(nil)
	hc := provider.NewHealthChecker(reg, 1*time.Hour, 3)

	st := hc.State("claude")
	assert.Equal(t, provider.HealthOK, st.Status)
	assert.True(t, hc.IsAvailable("claude"))
	assert.True(t, hc.IsAvailable("nonexistent"))
}

func TestHealthChecker_AllStates(t *testing.T) {
	reg := provider.NewRegistry(nil)
	hc := provider.NewHealthChecker(reg, 1*time.Hour, 3)

	states := hc.AllStates()
	assert.Empty(t, states) // No probes have run yet
}

// langChainPartnerFactory builds a factory constructing a langchain provider
// pinned to the given partner and base URL. DSN_46 removed the direct
// openai/gemini/ollama providers, so health-probe tests exercise the
// equivalent langchain partner providers against the same mock servers.
func langChainPartnerFactory(partner, baseURL, apiKey string) provider.ProviderFactory {
	return func(tools []provider.ToolDefinition, opts *provider.QueryOptions) (provider.AIProvider, error) {
		if opts == nil {
			opts = &provider.QueryOptions{}
		}
		opts.Partner = partner
		opts.BaseURL = baseURL
		opts.APIKey = apiKey
		return provider.NewLangChainProvider(tools, opts)
	}
}

func TestHealthChecker_ProbeOnce_OllamaPartnerOK(t *testing.T) {
	// Mock Ollama server that responds OK to both /api/chat and /api/tags
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			w.WriteHeader(http.StatusOK)
			json.NewEncoder(w).Encode(map[string]any{"models": []any{}})
		case "/api/chat":
			json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]any{"role": "assistant", "content": "ok"},
				"done":    true,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	reg := provider.NewRegistry(nil)
	reg.Register("lc-ollama", langChainPartnerFactory(provider.PartnerOllama, srv.URL, ""))
	hc := provider.NewHealthChecker(reg, 0, 1)

	states := hc.ProbeOnce(context.Background(), []string{"lc-ollama"})
	require.Len(t, states, 1)
	assert.Equal(t, "lc-ollama", states[0].Name)
	assert.Equal(t, provider.HealthOK, states[0].Status)
	assert.Empty(t, states[0].LastError)
}

func TestHealthChecker_ProbeOnce_OllamaPartnerDown(t *testing.T) {
	// Mock Ollama server that returns 500 on every request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	reg := provider.NewRegistry(nil)
	// threshold=1 so first failure trips circuit
	hc := provider.NewHealthChecker(reg, 0, 1)
	reg.Register("lc-ollama", langChainPartnerFactory(provider.PartnerOllama, srv.URL, ""))

	states := hc.ProbeOnce(context.Background(), []string{"lc-ollama"})
	require.Len(t, states, 1)
	assert.Equal(t, "lc-ollama", states[0].Name)
	assert.Equal(t, provider.HealthDown, states[0].Status)
	assert.NotEmpty(t, states[0].LastError)
}

func TestHealthChecker_ProbeOnce_OpenAIPartnerOK(t *testing.T) {
	// The openai partner with a custom BaseURL routes to the Chat
	// Completions API (DSN_46: third-party OpenAI-compatible endpoints
	// reject the Responses API's tool serialization), so the mock answers
	// with a minimal valid chat.completion payload.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]any{
			"id":     "cc_1",
			"object": "chat.completion",
			"model":  "gpt-4o-mini",
			"choices": []any{map[string]any{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}))
	defer srv.Close()

	reg := provider.NewRegistry(nil)
	reg.Register("lc-openai", langChainPartnerFactory(provider.PartnerOpenAI, srv.URL, "test-key"))
	hc := provider.NewHealthChecker(reg, 0, 1)

	states := hc.ProbeOnce(context.Background(), []string{"lc-openai"})
	require.Len(t, states, 1)
	assert.Equal(t, "lc-openai", states[0].Name)
	assert.Equal(t, provider.HealthOK, states[0].Status)
}

func TestHealthChecker_ProbeOnce_MultipleProviders(t *testing.T) {
	// Ollama partner mock - healthy
	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]any{"role": "assistant", "content": "ok"},
			"done":    true,
		})
	}))
	defer ollamaSrv.Close()

	// OpenAI partner mock - unauthorized
	openaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer openaiSrv.Close()

	reg := provider.NewRegistry(nil)
	reg.Register("lc-ollama", langChainPartnerFactory(provider.PartnerOllama, ollamaSrv.URL, ""))
	reg.Register("lc-openai", langChainPartnerFactory(provider.PartnerOpenAI, openaiSrv.URL, "bad-key"))
	hc := provider.NewHealthChecker(reg, 0, 1)

	states := hc.ProbeOnce(context.Background(), []string{"lc-ollama", "lc-openai"})
	require.Len(t, states, 2)

	stateMap := map[string]provider.HealthState{}
	for _, s := range states {
		stateMap[s.Name] = s
	}

	assert.Equal(t, provider.HealthOK, stateMap["lc-ollama"].Status)
	assert.Equal(t, provider.HealthDown, stateMap["lc-openai"].Status)
}
