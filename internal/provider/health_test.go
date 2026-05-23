package provider_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestHealthChecker_ProbeOnce_OllamaOK(t *testing.T) {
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

	os.Setenv("OLLAMA_HOST", srv.URL)
	defer os.Unsetenv("OLLAMA_HOST")

	reg := provider.NewRegistry(nil)
	hc := provider.NewHealthChecker(reg, 0, 1)

	states := hc.ProbeOnce(context.Background(), []string{"ollama"})
	require.Len(t, states, 1)
	assert.Equal(t, "ollama", states[0].Name)
	assert.Equal(t, provider.HealthOK, states[0].Status)
	assert.Empty(t, states[0].LastError)
}

func TestHealthChecker_ProbeOnce_OllamaDown(t *testing.T) {
	// Mock Ollama server that returns 500 on /api/tags
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	os.Setenv("OLLAMA_HOST", srv.URL)
	defer os.Unsetenv("OLLAMA_HOST")

	reg := provider.NewRegistry(nil)
	// threshold=1 so first failure trips circuit
	hc := provider.NewHealthChecker(reg, 0, 1)

	states := hc.ProbeOnce(context.Background(), []string{"ollama"})
	require.Len(t, states, 1)
	assert.Equal(t, "ollama", states[0].Name)
	assert.Equal(t, provider.HealthDown, states[0].Status)
	assert.NotEmpty(t, states[0].LastError)
}

func TestHealthChecker_ProbeOnce_OpenAIOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/models" {
			w.WriteHeader(http.StatusOK)
			json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{}})
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	os.Setenv("OPENAI_API_KEY", "test-key")
	os.Setenv("OPENAI_BASE_URL", srv.URL)
	defer os.Unsetenv("OPENAI_API_KEY")
	defer os.Unsetenv("OPENAI_BASE_URL")

	reg := provider.NewRegistry(nil)
	hc := provider.NewHealthChecker(reg, 0, 1)

	states := hc.ProbeOnce(context.Background(), []string{"openai"})
	require.Len(t, states, 1)
	assert.Equal(t, "openai", states[0].Name)
	assert.Equal(t, provider.HealthOK, states[0].Status)
}

func TestHealthChecker_ProbeOnce_MultipleProviders(t *testing.T) {
	// Ollama mock - healthy
	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]any{})
	}))
	defer ollamaSrv.Close()

	// OpenAI mock - unauthorized
	openaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer openaiSrv.Close()

	os.Setenv("OLLAMA_HOST", ollamaSrv.URL)
	os.Setenv("OPENAI_BASE_URL", openaiSrv.URL)
	os.Setenv("OPENAI_API_KEY", "bad-key")
	defer os.Unsetenv("OLLAMA_HOST")
	defer os.Unsetenv("OPENAI_BASE_URL")
	defer os.Unsetenv("OPENAI_API_KEY")

	reg := provider.NewRegistry(nil)
	hc := provider.NewHealthChecker(reg, 0, 1)

	states := hc.ProbeOnce(context.Background(), []string{"ollama", "openai"})
	require.Len(t, states, 2)

	stateMap := map[string]provider.HealthState{}
	for _, s := range states {
		stateMap[s.Name] = s
	}

	assert.Equal(t, provider.HealthOK, stateMap["ollama"].Status)
	assert.Equal(t, provider.HealthDown, stateMap["openai"].Status)
}
