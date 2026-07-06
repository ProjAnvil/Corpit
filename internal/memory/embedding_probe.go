package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// EmbeddingModelInfo describes a single embedding model discovered by
// ProbeEmbeddingModels. The Recommended flag is set for models known to
// produce embedding vectors (as opposed to chat models that happen to appear
// in the model list).
type EmbeddingModelInfo struct {
	// Name is the model identifier as reported by the provider
	// (e.g. "nomic-embed-text", "text-embedding-3-small").
	Name string `json:"name"`

	// Recommended is true for models in the known-embedding list. The
	// frontend uses this to highlight/sort models that are definitely
	// embedding-capable.
	Recommended bool `json:"recommended"`
}

// knownEmbeddingModels is the curated list of model name substrings that are
// known to produce embedding vectors. Used by ProbeEmbeddingModels to flag
// recommended models when the provider's API does not distinguish embedding
// models from chat models (e.g. Ollama's /api/tags returns everything).
//
// This list is intentionally conservative — false negatives (an embedding
// model not on the list) just means it won't be highlighted, which is fine.
// False positives (a chat model matching a substring) are unlikely given the
// specificity of these names.
var knownEmbeddingModels = []string{
	"nomic-embed-text",
	"mxbai-embed-large",
	"bge-m3",
	"bge-large",
	"bge-base",
	"all-minilm",
	"snowflake-arctic-embed",
	"text-embedding-3-small",
	"text-embedding-3-large",
	"text-embedding-ada-002",
	"text-embedding", // catch-all for OpenAI-style names
	"embed",          // catch-all for models with "embed" in the name
}

// probeTimeout is the default HTTP timeout for probing requests. 10 seconds
// is enough for a local Ollama or a fast OpenAI-compatible endpoint; remote
// endpoints with high latency may need a higher value configured by the
// caller in the future.
const probeTimeout = 10 * time.Second

// ProbeEmbeddingModels queries the given embedding provider for available
// models and returns a list annotated with recommended flags.
//
// provider must be "ollama" or "openai" (case-insensitive). baseURL must be
// an http(s) URL — non-http schemes are rejected to prevent file:// / ftp://
// SSRF vectors (basic protection per the 20260706 todo risk notes).
//
// apiKey is optional: Ollama does not require it, and OpenAI-compatible
// endpoints may be configured without auth for local proxies.
//
// The function is stateless: it does not read any saved corp configuration.
// The caller passes provider + baseURL + apiKey directly.
func ProbeEmbeddingModels(ctx context.Context, provider, baseURL, apiKey string) ([]EmbeddingModelInfo, error) {
	// Validate scheme — only http/https allowed.
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base url: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("unsupported scheme %q in base url (want http or https)", scheme)
	}

	provider = strings.ToLower(provider)
	switch provider {
	case "ollama":
		return probeOllama(ctx, baseURL, apiKey)
	case "openai":
		return probeOpenAICompatible(ctx, baseURL, apiKey)
	default:
		return nil, fmt.Errorf("unknown provider %q (want openai|ollama)", provider)
	}
}

// probeOllama queries GET {baseURL}/api/tags and extracts model names.
// Ollama's API does not distinguish embedding from chat models, so all models
// are returned with the known-embedding ones flagged as recommended.
func probeOllama(ctx context.Context, baseURL, apiKey string) ([]EmbeddingModelInfo, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/api/tags"

	body, err := probeHTTPGet(ctx, endpoint, apiKey)
	if err != nil {
		return nil, fmt.Errorf("ollama probe: %w", err)
	}

	// Ollama /api/tags response shape:
	//   {"models": [{"name": "nomic-embed-text:latest", ...}, ...]}
	var resp struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("ollama probe: parse response: %w", err)
	}

	models := make([]EmbeddingModelInfo, 0, len(resp.Models))
	for _, m := range resp.Models {
		if m.Name == "" {
			continue
		}
		models = append(models, EmbeddingModelInfo{
			Name:        m.Name,
			Recommended: isKnownEmbeddingModel(m.Name),
		})
	}

	if len(models) == 0 {
		return nil, fmt.Errorf("ollama probe: no models found at %s", endpoint)
	}
	return models, nil
}

// probeOpenAICompatible queries GET {baseURL}/v1/models and filters for
// models whose id contains "embedding" (the OpenAI convention for embedding
// models). Known embedding models are additionally flagged as recommended.
func probeOpenAICompatible(ctx context.Context, baseURL, apiKey string) ([]EmbeddingModelInfo, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/v1/models"

	body, err := probeHTTPGet(ctx, endpoint, apiKey)
	if err != nil {
		return nil, fmt.Errorf("openai probe: %w", err)
	}

	// OpenAI /v1/models response shape:
	//   {"data": [{"id": "text-embedding-3-small", ...}, ...]}
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("openai probe: parse response: %w", err)
	}

	models := make([]EmbeddingModelInfo, 0)
	for _, m := range resp.Data {
		if m.ID == "" {
			continue
		}
		// Only include models whose id contains "embedding" — the OpenAI
		// convention. This filters out chat/completion models that would
		// clutter the dropdown.
		if !strings.Contains(strings.ToLower(m.ID), "embedding") {
			continue
		}
		models = append(models, EmbeddingModelInfo{
			Name:        m.ID,
			Recommended: isKnownEmbeddingModel(m.ID),
		})
	}

	if len(models) == 0 {
		return nil, fmt.Errorf("openai probe: no embedding models found at %s", endpoint)
	}
	return models, nil
}

// probeHTTPGet performs an HTTP GET with the probe timeout and optional
// Bearer auth. Returns the raw response body on success.
func probeHTTPGet(ctx context.Context, endpoint, apiKey string) ([]byte, error) {
	httpCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(httpCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("request %s: HTTP %d: %s",
			endpoint, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	return io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // 1 MiB limit
}

// isKnownEmbeddingModel returns true if the model name contains any of the
// knownEmbeddingModels substrings (case-insensitive).
func isKnownEmbeddingModel(name string) bool {
	lower := strings.ToLower(name)
	for _, known := range knownEmbeddingModels {
		if strings.Contains(lower, known) {
			return true
		}
	}
	return false
}
