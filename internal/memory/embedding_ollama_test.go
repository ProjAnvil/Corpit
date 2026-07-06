package memory_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNormalizeOllamaBaseURL verifies the baseURL normalization logic that
// fixes Bug 1: chromem-go appends /embeddings to the baseURL, so without
// /api the request 404s. The function ensures /api is always present.
func TestNormalizeOllamaBaseURL(t *testing.T) {
	// normalizeOllamaBaseURL is unexported, so we verify its effect through
	// NewOllamaEmbedder.BaseURLForTest().
	cases := []struct {
		name     string
		input    string
		expected string
	}{
		{"bare root URL gets /api", "http://localhost:11434", "http://localhost:11434/api"},
		{"trailing slash stripped then /api added", "http://localhost:11434/", "http://localhost:11434/api"},
		{"already has /api unchanged", "http://localhost:11434/api", "http://localhost:11434/api"},
		{"custom port bare gets /api", "http://host:8080", "http://host:8080/api"},
		{"empty stays empty", "", ""},
		{"nested path with /api unchanged", "http://host:8080/proxy/api", "http://host:8080/proxy/api"},
		{"nested path without /api gets /api", "http://host:8080/proxy", "http://host:8080/proxy/api"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := memory.NewOllamaEmbedder(tc.input, "test-model")
			assert.Equal(t, tc.expected, e.BaseURLForTest())
		})
	}
}

// TestOllamaEmbedder_BaseURLNormalization_HitsCorrectEndpoint is the
// end-to-end Bug 1 regression test. It starts an httptest.Server that
// records the request path, constructs an OllamaEmbedder with a BARE root
// URL (no /api), calls Embed, and verifies the server received the request
// at /api/embeddings (not /embeddings which would 404).
//
// Without the normalizeOllamaBaseURL fix, chromem-go would append
// /embeddings to the bare root → the request hits /embeddings → the
// httptest.Server (which only handles /api/embeddings) returns 404 → Embed
// returns an error.
func TestOllamaEmbedder_BaseURLNormalization_HitsCorrectEndpoint(t *testing.T) {
	var receivedPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedPath = r.URL.Path
		// Respond with a valid ollama embedding response.
		w.Header().Set("Content-Type", "application/json")
		// Ollama /api/embeddings response shape:
		// {"embedding": [0.1, 0.2, ...]}
		resp := map[string]any{
			"embedding": []float32{0.1, 0.2, 0.3},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	// Construct with the BARE server URL (no /api). This mirrors the
	// real-world user input: "http://localhost:11434".
	embedder := memory.NewOllamaEmbedder(srv.URL, "test-model")
	require.Equal(t, srv.URL+"/api", embedder.BaseURLForTest(),
		"normalizeOllamaBaseURL must append /api to the bare URL")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	vec, err := embedder.Embed(ctx, "test text")
	require.NoError(t, err, "Embed must succeed — the request must hit /api/embeddings, not /embeddings")
	assert.Len(t, vec, 3)
	assert.Equal(t, "/api/embeddings", receivedPath,
		"chromem-go must have requested /api/embeddings (the normalized path)")
}

// TestOllamaEmbedder_ProbeDimensions_DiscoversRealDims is the Bug 2
// regression test. It verifies that ProbeDimensions makes a real embedding
// request and updates the dims field to match the returned vector length.
//
// Without this fix, dims was hardcoded to 768, causing wrong
// effectiveCollectionName for non-768-dim models (e.g. qwen3-embedding
// at 1024 dims). Two different-dim models would both land in
// "memories_768", defeating the collection isolation.
func TestOllamaEmbedder_ProbeDimensions_DiscoversRealDims(t *testing.T) {
	t.Run("1024-dim model overrides default 768", func(t *testing.T) {
		srv := mockOllamaEmbeddingsServer(1024)
		defer srv.Close()

		embedder := memory.NewOllamaEmbedder(srv.URL, "qwen3-embedding")
		assert.Equal(t, 768, embedder.Dimensions(),
			"before probe, dims should be the 768 default")

		err := embedder.ProbeDimensions(context.Background())
		require.NoError(t, err)

		assert.Equal(t, 1024, embedder.Dimensions(),
			"after probe, dims must reflect the real model output (1024)")
	})

	t.Run("768-dim model stays at 768", func(t *testing.T) {
		srv := mockOllamaEmbeddingsServer(768)
		defer srv.Close()

		embedder := memory.NewOllamaEmbedder(srv.URL, "nomic-embed-text")
		err := embedder.ProbeDimensions(context.Background())
		require.NoError(t, err)

		assert.Equal(t, 768, embedder.Dimensions())
	})

	t.Run("512-dim model overrides default", func(t *testing.T) {
		srv := mockOllamaEmbeddingsServer(512)
		defer srv.Close()

		embedder := memory.NewOllamaEmbedder(srv.URL, "small-model")
		err := embedder.ProbeDimensions(context.Background())
		require.NoError(t, err)

		assert.Equal(t, 512, embedder.Dimensions(),
			"dims must be 512, not the 768 default")
	})
}

// TestOllamaEmbedder_ProbeDimensions_UnreachableFallsBackToDefault
// verifies the never-block contract: when ollama is unreachable, the probe
// fails and dims stays at the 768 default. Engine startup is not blocked.
func TestOllamaEmbedder_ProbeDimensions_UnreachableFallsBackToDefault(t *testing.T) {
	// Use a port that is almost certainly not listening.
	embedder := memory.NewOllamaEmbedder("http://127.0.0.1:1", "test-model")
	assert.Equal(t, 768, embedder.Dimensions(), "default before probe")

	err := embedder.ProbeDimensions(context.Background())
	require.Error(t, err, "probe to unreachable host must fail")

	assert.Equal(t, 768, embedder.Dimensions(),
		"after failed probe, dims must stay at the 768 default (never-block contract)")
}

// TestOllamaEmbedder_ProbeDimensions_DifferentModelsDifferentDims verifies
// that two different models (via separate mock servers returning different
// vector lengths) produce different Dimensions() values. This is the
// collection-isolation guarantee: different dims → different collection names
// → no dimension-lock conflict.
func TestOllamaEmbedder_ProbeDimensions_DifferentModelsDifferentDims(t *testing.T) {
	srvA := mockOllamaEmbeddingsServer(768)
	defer srvA.Close()
	srvB := mockOllamaEmbeddingsServer(1024)
	defer srvB.Close()

	embedderA := memory.NewOllamaEmbedder(srvA.URL, "nomic-embed-text")
	require.NoError(t, embedderA.ProbeDimensions(context.Background()))

	embedderB := memory.NewOllamaEmbedder(srvB.URL, "qwen3-embedding")
	require.NoError(t, embedderB.ProbeDimensions(context.Background()))

	assert.NotEqual(t, embedderA.Dimensions(), embedderB.Dimensions(),
		"two models with different dims must report different Dimensions() "+
			"(otherwise collection isolation breaks)")
	assert.Equal(t, 768, embedderA.Dimensions())
	assert.Equal(t, 1024, embedderB.Dimensions())
}

// TestOllamaEmbedder_EmbedAfterProbeUsesCorrectDims verifies the full
// round-trip: probe discovers dims → Embed succeeds → returned vector
// length matches Dimensions(). This proves the dims field is consistent
// across the probe and the regular Embed call.
func TestOllamaEmbedder_EmbedAfterProbeUsesCorrectDims(t *testing.T) {
	srv := mockOllamaEmbeddingsServer(1024)
	defer srv.Close()

	embedder := memory.NewOllamaEmbedder(srv.URL, "qwen3-embedding")
	require.NoError(t, embedder.ProbeDimensions(context.Background()))
	require.Equal(t, 1024, embedder.Dimensions())

	ctx := context.Background()
	vec, err := embedder.Embed(ctx, "test content")
	require.NoError(t, err)
	assert.Len(t, vec, 1024, "Embed output length must match Dimensions()")
}

// mockOllamaEmbeddingsServer creates an httptest.Server that responds to
// POST /api/embeddings with a vector of the given dimension count.
func mockOllamaEmbeddingsServer(dims int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// chromem-go posts to {baseURL}/embeddings. Our baseURL has /api
		// so the full path is /api/embeddings.
		if r.URL.Path != "/api/embeddings" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")

		// Build a vector of the requested dimension count.
		vec := make([]float32, dims)
		for i := range dims {
			vec[i] = float32(i) * 0.001
		}
		resp := map[string]any{"embedding": vec}
		_ = json.NewEncoder(w).Encode(resp)
	}))
}
