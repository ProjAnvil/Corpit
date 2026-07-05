package memory

import (
	"context"
	"fmt"

	"github.com/philippgille/chromem-go"
)

// EmbeddingProvider generates vector embeddings for text. Implementations wrap
// external embedding APIs (OpenAI, Ollama) so the ChromemEngine can stay
// decoupled from any specific HTTP client or SDK.
//
// The interface is intentionally minimal — Embed produces a vector, Dimensions
// reports the vector length. Dimensions MUST be stable across calls for a
// given instance, because chromem-go's collection establishes its dimension
// from the first AddDocument and rejects mismatched vectors afterwards.
type EmbeddingProvider interface {
	// Embed converts text into a fixed-length []float32 vector.
	Embed(ctx context.Context, text string) ([]float32, error)

	// Dimensions returns the embedding vector length. Must match the actual
	// length returned by Embed for the lifetime of the instance.
	Dimensions() int
}

// OpenAIEmbedder generates embeddings via OpenAI's Embeddings API. It wraps
// chromem-go's NewEmbeddingFuncOpenAI to inherit that library's HTTP client,
// retry, and batching behaviour rather than reimplementing them.
//
// The API key is injected by the caller (typically resolved from Corpit's
// provider_configs table via Engine.resolveProviderCredentials). When no key
// is available the embedder still constructs — Embed calls will then fail and
// ChromemEngine falls back to FTS5 search, preserving the never-block-startup
// contract.
type OpenAIEmbedder struct {
	apiKey  string
	model   chromem.EmbeddingModelOpenAI
	wrapped chromem.EmbeddingFunc
	dims    int
}

// NewOpenAIEmbedder constructs an OpenAIEmbedder for the given model.
//
// model may be "" (defaults to text-embedding-3-small to match chromem-go's
// default). apiKey may be "" — Embed will return an error in that case, which
// ChromemEngine treats as a fallback signal rather than fatal.
func NewOpenAIEmbedder(apiKey, model string) *OpenAIEmbedder {
	m := chromem.EmbeddingModelOpenAI(model)
	if m == "" {
		m = chromem.EmbeddingModelOpenAI3Small
	}
	return &OpenAIEmbedder{
		apiKey:  apiKey,
		model:   m,
		wrapped: chromem.NewEmbeddingFuncOpenAI(apiKey, m),
		// OpenAI's text-embedding-3-small and text-embedding-ada-002 both
		// produce 1536-dim vectors; text-embedding-3-large produces 3072.
		// We compute this up front so ChromemEngine can size buffers and
		// so collection creation can validate dimensions on first write.
		dims: openAIDimensionsForModel(m),
	}
}

// Embed calls OpenAI's embeddings endpoint via chromem-go's HTTP machinery.
func (e *OpenAIEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if e.apiKey == "" {
		return nil, fmt.Errorf("openai embedder: api key is empty")
	}
	vec, err := e.wrapped(ctx, text)
	if err != nil {
		return nil, fmt.Errorf("openai embed: %w", err)
	}
	return vec, nil
}

// Dimensions returns the configured model's vector length.
func (e *OpenAIEmbedder) Dimensions() int { return e.dims }

// openAIDimensionsForModel maps a chromem.EmbeddingModelOpenAI constant to its
// output dimension count. This is a property of the model itself (not the
// API call), so we can hardcode it without a round-trip.
func openAIDimensionsForModel(m chromem.EmbeddingModelOpenAI) int {
	switch m {
	case chromem.EmbeddingModelOpenAI3Large:
		return 3072
	case chromem.EmbeddingModelOpenAI2Ada, chromem.EmbeddingModelOpenAI3Small:
		return 1536
	default:
		// Unknown model — assume 1536 (the most common OpenAI default) and
		// let the first Embed call reveal the true dimension via chromem-go's
		// own length-check. The fallback keeps construction resilient to
		// user-typed model names that aren't in our switch.
		return 1536
	}
}

// OllamaEmbedder generates embeddings via a locally-running Ollama instance.
// It is intended for offline / privacy-sensitive corps that cannot use the
// OpenAI API. Ollama does not require an API key — only a reachable baseURL.
//
// Like OpenAIEmbedder, this wraps chromem-go's NewEmbeddingFuncOllama so we
// inherit HTTP/retry behaviour for free.
type OllamaEmbedder struct {
	baseURL string
	model   string
	wrapped chromem.EmbeddingFunc
	dims    int
}

// NewOllamaEmbedder constructs an OllamaEmbedder.
//
// model may be "" (defaults to "nomic-embed-text", the most common embedding
// model bundled with Ollama). baseURL may be "" (defaults to Ollama's default
// "http://localhost:11434/api" inside chromem-go).
func NewOllamaEmbedder(baseURL, model string) *OllamaEmbedder {
	m := model
	if m == "" {
		m = "nomic-embed-text"
	}
	return &OllamaEmbedder{
		baseURL: baseURL,
		model:   m,
		wrapped: chromem.NewEmbeddingFuncOllama(m, baseURL),
		// nomic-embed-text outputs 768-dim vectors. We treat this as the
		// default; if the operator configures a different model the first
		// Embed call reveals the true dimension and chromem-go enforces
		// consistency from there.
		dims: 768,
	}
}

// Embed calls the configured Ollama /api/embeddings endpoint.
func (e *OllamaEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	vec, err := e.wrapped(ctx, text)
	if err != nil {
		return nil, fmt.Errorf("ollama embed: %w", err)
	}
	return vec, nil
}

// Dimensions returns the model's vector length.
func (e *OllamaEmbedder) Dimensions() int { return e.dims }

// BaseURLForTest returns the configured Ollama base URL. Exported for test
// assertions only; not part of the EmbeddingProvider interface.
func (e *OllamaEmbedder) BaseURLForTest() string { return e.baseURL }

// ModelForTest returns the configured Ollama model. Exported for test
// assertions only; not part of the EmbeddingProvider interface.
func (e *OllamaEmbedder) ModelForTest() string { return e.model }

// asChromemEmbeddingFunc adapts an EmbeddingProvider to chromem-go's
// EmbeddingFunc signature so ChromemEngine can register the same provider
// with both chromem (collection creation) and its own Search/Reindex paths.
func asChromemEmbeddingFunc(p EmbeddingProvider) chromem.EmbeddingFunc {
	if p == nil {
		return nil
	}
	return func(ctx context.Context, text string) ([]float32, error) {
		return p.Embed(ctx, text)
	}
}
