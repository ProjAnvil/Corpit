package memory_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEmbedder_Dimensions verifies the dim constants that ChromemEngine relies
// on for collection creation. These are properties of the upstream models, so
// a regression here means chromem-go renamed a model constant and we need to
// update our switch.
func TestEmbedder_Dimensions(t *testing.T) {
	t.Run("openai default (3-small)", func(t *testing.T) {
		e := memory.NewOpenAIEmbedder("fake-key", "")
		assert.Equal(t, 1536, e.Dimensions(), "text-embedding-3-small must report 1536 dims")
	})

	t.Run("openai 3-large", func(t *testing.T) {
		e := memory.NewOpenAIEmbedder("fake-key", "text-embedding-3-large")
		assert.Equal(t, 3072, e.Dimensions())
	})

	t.Run("openai ada-002", func(t *testing.T) {
		e := memory.NewOpenAIEmbedder("fake-key", "text-embedding-ada-002")
		assert.Equal(t, 1536, e.Dimensions())
	})

	t.Run("ollama default (nomic-embed-text)", func(t *testing.T) {
		e := memory.NewOllamaEmbedder("", "")
		assert.Equal(t, 768, e.Dimensions(), "nomic-embed-text must report 768 dims")
	})

	t.Run("ollama custom base url", func(t *testing.T) {
		e := memory.NewOllamaEmbedder("http://ollama.svc:11434/api", "")
		assert.Equal(t, "http://ollama.svc:11434/api", e.BaseURLForTest())
		assert.Equal(t, "nomic-embed-text", e.ModelForTest())
	})

	t.Run("openai empty key permitted at construction", func(t *testing.T) {
		// Empty key is permitted at construction so the never-fail factory
		// contract holds; Embed() itself will fail.
		e := memory.NewOpenAIEmbedder("", "")
		require.NotNil(t, e)
		_, err := e.Embed(context.Background(), "any text")
		assert.Error(t, err, "Embed without key must fail (so ChromemEngine can fall back to FTS5)")
	})
}

// fakeEmbedder is a deterministic in-memory EmbeddingProvider for ChromemEngine
// tests. It maps lowercased tokens to vector positions so that two texts
// sharing a token produce non-zero cosine similarity — exactly what we need
// to assert "store 'database optimization', query 'db optimization' hits".
//
// The fake never makes a network call and runs in microseconds, so the entire
// ChromemEngine test suite stays fast and CI-safe (Lead audit point F).
type fakeEmbedder struct {
	vocab map[string]int // token → dimension index
	dims  int
}

// newFakeEmbedder builds a fakeEmbedder where each input token occupies its
// OWN dimension (no synonym collision). Use this when tests only need any
// non-zero vector per document (e.g. fallback / delete tests).
func newFakeEmbedder(vocab []string) *fakeEmbedder {
	m := make(map[string]int, len(vocab))
	for i, w := range vocab {
		m[strings.ToLower(w)] = i
	}
	return &fakeEmbedder{vocab: m, dims: len(vocab)}
}

// newSemanticEmbedder builds a fakeEmbedder where each group of synonyms
// shares a single dimension. Two texts that use different words from the
// same group will produce non-zero cosine similarity — simulating real
// semantic similarity without any network call. Use this for tests that
// assert "different vocabulary, same meaning" matches.
//
// Example: newSemanticEmbedder([][]string{{"database","db"},{"tuning","optimization"}})
// maps database→0, db→0, tuning→1, optimization→1. Embedding "database
// tuning" yields [1,1]; embedding "db optimization" also yields [1,1]; their
// cosine similarity is 1.0.
func newSemanticEmbedder(groups [][]string) *fakeEmbedder {
	m := make(map[string]int)
	for i, group := range groups {
		for _, w := range group {
			m[strings.ToLower(w)] = i
		}
	}
	return &fakeEmbedder{vocab: m, dims: len(groups)}
}

func (f *fakeEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	vec := make([]float32, f.dims)
	for _, tok := range strings.Fields(strings.ToLower(text)) {
		tok = strings.Trim(tok, ".,;:!?\"'()[]{}")
		if i, ok := f.vocab[tok]; ok {
			vec[i] = 1.0
		}
	}
	return vec, nil
}

func (f *fakeEmbedder) Dimensions() int { return f.dims }

// TestFakeEmbedder_Deterministic is a sanity check on the test fixture itself.
func TestFakeEmbedder_Deterministic(t *testing.T) {
	t.Run("per-token vocab", func(t *testing.T) {
		e := newFakeEmbedder([]string{"database", "db", "tuning", "performance"})
		vec, err := e.Embed(context.Background(), "database performance tuning")
		require.NoError(t, err)
		assert.Equal(t, []float32{1.0, 0.0, 1.0, 1.0}, vec)
	})

	t.Run("semantic synonym groups", func(t *testing.T) {
		e := newSemanticEmbedder([][]string{
			{"database", "db"},
			{"performance", "speed"},
			{"tuning", "optimization"},
		})
		// Both phrases use synonyms from each group → identical vectors.
		v1, _ := e.Embed(context.Background(), "database performance tuning")
		v2, _ := e.Embed(context.Background(), "db speed optimization")
		assert.Equal(t, v1, v2, "synonymous phrases must embed identically")
		assert.Equal(t, []float32{1.0, 1.0, 1.0}, v1)
	})
}
