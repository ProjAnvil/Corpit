package memory

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestBuildEmbedder_NewFieldsBackwardCompatible verifies the 20260706 todo
// Backend 1 contract: when EmbeddingModel and EmbeddingBaseURL are empty,
// buildEmbedder must produce an embedder that is indistinguishable from the
// pre-change factory output.
//
// This is the byte-for-byte backward-compatibility guard: existing memory
// tests must pass without modification.
func TestBuildEmbedder_NewFieldsBackwardCompatible(t *testing.T) {
	t.Run("ollama empty opts matches legacy default model", func(t *testing.T) {
		deps := EngineDeps{
			CorpID: "test-corp",
			// No KeyResolver — simulates the bare NewMemoryEngine path.
		}
		embedder, err := buildEmbedder(deps, ChromemOptions{
			EmbeddingProvider: "ollama",
		})
		assert.NoError(t, err)
		require := assertOllamaEmbedder(t, embedder)
		// Empty model → NewOllamaEmbedder defaults to nomic-embed-text.
		assert.Equal(t, "nomic-embed-text", require.ModelForTest())
		// Empty baseURL + no resolver → normalizeOllamaBaseURL("") = "" →
		// chromem-go applies its own default internally. BaseURLForTest
		// returns "" because that is what we stored.
		assert.Equal(t, "", require.BaseURLForTest())
	})

	t.Run("ollama empty opts with resolver baseURL matches legacy", func(t *testing.T) {
		deps := EngineDeps{
			CorpID: "test-corp",
			KeyResolver: func(_ context.Context, _ string) (string, string, error) {
				return "", "http://resolved:11434", nil
			},
		}
		embedder, err := buildEmbedder(deps, ChromemOptions{
			EmbeddingProvider: "ollama",
		})
		assert.NoError(t, err)
		oe := assertOllamaEmbedder(t, embedder)
		assert.Equal(t, "nomic-embed-text", oe.ModelForTest())
		// normalizeOllamaBaseURL appends /api to the resolver-provided URL.
		assert.Equal(t, "http://resolved:11434/api", oe.BaseURLForTest())
	})

	t.Run("openai empty model falls through to SDK default", func(t *testing.T) {
		deps := EngineDeps{
			CorpID: "test-corp",
			KeyResolver: func(_ context.Context, _ string) (string, string, error) {
				return "fake-key", "", nil
			},
		}
		embedder, err := buildEmbedder(deps, ChromemOptions{
			EmbeddingProvider: "openai",
		})
		assert.NoError(t, err)
		oe, ok := embedder.(*OpenAIEmbedder)
		if !ok {
			t.Fatalf("expected *OpenAIEmbedder, got %T", embedder)
		}
		// text-embedding-3-small → 1536 dims (the SDK default).
		assert.Equal(t, 1536, oe.Dimensions())
	})
}

// TestBuildEmbedder_NewFieldsConfigApplied verifies that non-empty
// EmbeddingModel / EmbeddingBaseURL values are forwarded to the embedder
// constructor and override the defaults / resolver-provided values.
//
// Note: NewOllamaEmbedder normalizes the baseURL to include /api (Bug 1 fix).
// The assertions below reflect the normalized form.
func TestBuildEmbedder_NewFieldsConfigApplied(t *testing.T) {
	t.Run("ollama custom model and baseURL override resolver", func(t *testing.T) {
		deps := EngineDeps{
			CorpID: "test-corp",
			KeyResolver: func(_ context.Context, _ string) (string, string, error) {
				return "", "http://resolver-default:11434", nil
			},
		}
		embedder, err := buildEmbedder(deps, ChromemOptions{
			EmbeddingProvider: "ollama",
			EmbeddingModel:    "mxbai-embed-large",
			// opts.EmbeddingBaseURL must take priority over the resolver URL.
			EmbeddingBaseURL: "http://ollama-proxy:8080",
		})
		assert.NoError(t, err)
		oe := assertOllamaEmbedder(t, embedder)
		assert.Equal(t, "mxbai-embed-large", oe.ModelForTest(),
			"opts.EmbeddingModel must override the default")
		// Normalized: /api appended.
		assert.Equal(t, "http://ollama-proxy:8080/api", oe.BaseURLForTest(),
			"opts.EmbeddingBaseURL must override the resolver-provided URL (with /api normalization)")
	})

	t.Run("ollama custom model only, baseURL falls back to resolver", func(t *testing.T) {
		deps := EngineDeps{
			CorpID: "test-corp",
			KeyResolver: func(_ context.Context, _ string) (string, string, error) {
				return "", "http://fallback:11434", nil
			},
		}
		embedder, err := buildEmbedder(deps, ChromemOptions{
			EmbeddingProvider: "ollama",
			EmbeddingModel:    "bge-m3",
		})
		assert.NoError(t, err)
		oe := assertOllamaEmbedder(t, embedder)
		assert.Equal(t, "bge-m3", oe.ModelForTest())
		// Normalized: /api appended to the resolver-provided URL.
		assert.Equal(t, "http://fallback:11434/api", oe.BaseURLForTest(),
			"empty opts.EmbeddingBaseURL must fall back to resolver URL (with /api normalization)")
	})

	t.Run("ollama custom baseURL only, model falls back to default", func(t *testing.T) {
		deps := EngineDeps{
			CorpID: "test-corp",
		}
		embedder, err := buildEmbedder(deps, ChromemOptions{
			EmbeddingProvider: "ollama",
			EmbeddingBaseURL:  "http://custom:11434",
		})
		assert.NoError(t, err)
		oe := assertOllamaEmbedder(t, embedder)
		assert.Equal(t, "nomic-embed-text", oe.ModelForTest())
		// Normalized: /api appended.
		assert.Equal(t, "http://custom:11434/api", oe.BaseURLForTest())
	})

	t.Run("openai custom model changes dimensions", func(t *testing.T) {
		deps := EngineDeps{
			CorpID: "test-corp",
			KeyResolver: func(_ context.Context, _ string) (string, string, error) {
				return "fake-key", "", nil
			},
		}
		embedder, err := buildEmbedder(deps, ChromemOptions{
			EmbeddingProvider: "openai",
			EmbeddingModel:    "text-embedding-3-large",
		})
		assert.NoError(t, err)
		oe, ok := embedder.(*OpenAIEmbedder)
		if !ok {
			t.Fatalf("expected *OpenAIEmbedder, got %T", embedder)
		}
		// text-embedding-3-large → 3072 dims (proves the custom model was used).
		assert.Equal(t, 3072, oe.Dimensions())
	})
}

// assertOllamaEmbedder type-asserts the embedder to *OllamaEmbedder and
// returns it, failing the test if the assertion fails.
func assertOllamaEmbedder(t *testing.T, e EmbeddingProvider) *OllamaEmbedder {
	t.Helper()
	oe, ok := e.(*OllamaEmbedder)
	if !ok {
		t.Fatalf("expected *OllamaEmbedder, got %T", e)
	}
	return oe
}
