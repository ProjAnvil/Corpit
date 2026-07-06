package memory_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestProbeEmbeddingModels_Ollama verifies that ProbeEmbeddingModels correctly
// parses an Ollama /api/tags response and flags known embedding models.
func TestProbeEmbeddingModels_Ollama(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/tags", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"models": [
				{"name": "nomic-embed-text:latest"},
				{"name": "mxbai-embed-large:latest"},
				{"name": "llama3:8b"},
				{"name": "qwen2:7b"},
				{"name": "bge-m3:latest"}
			]
		}`))
	}))
	defer srv.Close()

	models, err := memory.ProbeEmbeddingModels(context.Background(), "ollama", srv.URL, "")
	require.NoError(t, err)

	require.Len(t, models, 5, "all ollama models should be returned (not filtered)")

	// Build a lookup map for easier assertions.
	byName := make(map[string]memory.EmbeddingModelInfo, len(models))
	for _, m := range models {
		byName[m.Name] = m
	}

	// Known embedding models must be flagged recommended.
	assert.True(t, byName["nomic-embed-text:latest"].Recommended,
		"nomic-embed-text should be recommended")
	assert.True(t, byName["mxbai-embed-large:latest"].Recommended,
		"mxbai-embed-large should be recommended")
	assert.True(t, byName["bge-m3:latest"].Recommended,
		"bge-m3 should be recommended")

	// Chat models must NOT be recommended.
	assert.False(t, byName["llama3:8b"].Recommended,
		"llama3 should not be recommended")
	assert.False(t, byName["qwen2:7b"].Recommended,
		"qwen2 should not be recommended")
}

// TestProbeEmbeddingModels_OpenAI verifies that ProbeEmbeddingModels correctly
// parses an OpenAI-compatible /v1/models response and filters for embedding
// models.
func TestProbeEmbeddingModels_OpenAI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/models", r.URL.Path)
		assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{"id": "text-embedding-3-small"},
				{"id": "text-embedding-3-large"},
				{"id": "text-embedding-ada-002"},
				{"id": "gpt-4o"},
				{"id": "gpt-4o-mini"},
				{"id": "dall-e-3"}
			]
		}`))
	}))
	defer srv.Close()

	models, err := memory.ProbeEmbeddingModels(context.Background(), "openai", srv.URL, "test-key")
	require.NoError(t, err)

	// Only embedding models should be returned (gpt-4o, dall-e filtered out).
	require.Len(t, models, 3, "only embedding models should be returned")

	for _, m := range models {
		assert.True(t, m.Recommended, "OpenAI embedding models should be recommended: %s", m.Name)
		assert.Contains(t, strings.ToLower(m.Name), "embedding")
	}
}

// TestProbeEmbeddingModels_RejectsNonHTTP verifies that non-http(s) schemes
// are rejected (basic SSRF protection).
func TestProbeEmbeddingModels_RejectsNonHTTP(t *testing.T) {
	cases := []string{
		"file:///etc/passwd",
		"ftp://example.com",
		"javascript:alert(1)",
		"ssh://host",
	}
	for _, baseURL := range cases {
		t.Run(baseURL, func(t *testing.T) {
			_, err := memory.ProbeEmbeddingModels(context.Background(), "ollama", baseURL, "")
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unsupported scheme")
		})
	}
}

// TestProbeEmbeddingModels_Unreachable verifies a friendly error when the
// remote endpoint is not reachable.
func TestProbeEmbeddingModels_Unreachable(t *testing.T) {
	// Use a port that is almost certainly not listening.
	_, err := memory.ProbeEmbeddingModels(context.Background(), "ollama",
		"http://127.0.0.1:1", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ollama probe")
}

// TestProbeEmbeddingModels_UnknownProvider verifies the provider validation.
func TestProbeEmbeddingModels_UnknownProvider(t *testing.T) {
	_, err := memory.ProbeEmbeddingModels(context.Background(), "claude",
		"http://localhost:11434", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown provider")
}

// TestProbeEmbeddingModels_EmptyModelList verifies the error when the provider
// returns an empty model list.
func TestProbeEmbeddingModels_EmptyModelList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models": []}`))
	}))
	defer srv.Close()

	_, err := memory.ProbeEmbeddingModels(context.Background(), "ollama", srv.URL, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no models found")
}

// TestProbeEmbeddingModels_HTTPError verifies that non-200 responses produce
// a clear error.
func TestProbeEmbeddingModels_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error": "invalid api key"}`))
	}))
	defer srv.Close()

	_, err := memory.ProbeEmbeddingModels(context.Background(), "ollama", srv.URL, "bad-key")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP 401")
}

// TestProbeEmbeddingModels_CaseInsensitiveProvider verifies the provider
// parameter is case-insensitive.
func TestProbeEmbeddingModels_CaseInsensitiveProvider(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models": [{"name": "nomic-embed-text"}]}`))
	}))
	defer srv.Close()

	models, err := memory.ProbeEmbeddingModels(context.Background(), "OLLAMA", srv.URL, "")
	require.NoError(t, err)
	require.Len(t, models, 1)
	assert.True(t, models[0].Recommended)
}
