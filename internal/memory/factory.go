package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	ladymprov "github.com/ProjAnvil/LadyM/providers"
	"github.com/projanvil/langchain-golang/core/modelconfig"
	openaipartner "github.com/projanvil/langchain-golang/partners/openai"
)

// APIKeyResolver looks up an API key and base URL for a provider type.
// Implementations typically wrap Engine.resolveProviderCredentials so the
// memory engine reuses Corpit's encrypted provider_configs table (DSN_25)
// instead of reading env vars directly.
//
// Returns ("", "", nil) when no key is configured for the given provider
// type; callers decide whether that is fatal (LadyM with the openai
// embedding provider: yes — DSN_38 fail-fast) or benign.
type APIKeyResolver func(ctx context.Context, providerType string) (apiKey, baseURL string, err error)

// EngineDeps holds the inputs required to construct a MemoryEngine.
//
// Field semantics:
//
//   - DB, CorpID, ConfigJSON are required.
//   - CorpName is optional. When set, LadyMEngine uses it for the
//     human-readable database path (~/.corpit/corps/{corpName}/ladym.db).
//     When empty, the engine falls back to CorpID — still unique and stable.
//   - KeyResolver is optional for the default hashing embedding. It is
//     REQUIRED when LadyMOptions.Embedding is "openai" — the key must come
//     from the encrypted provider_configs table, never from Corp.Config.
type EngineDeps struct {
	DB          *sql.DB
	CorpID      string
	CorpName    string
	ConfigJSON  string
	KeyResolver APIKeyResolver
}

// NewMemoryEngineWithDeps is the memory engine factory. LadyM is Corpit's
// sole engine (DSN_38 v2/v3 rulings): this function unconditionally builds a
// LadyMEngine from the corp's persisted config and FAILS FAST — an
// unopenable database, a misconfigured embedding provider, or a missing API
// key returns an error that must propagate to the operator (corp startup
// aborts). Silently degrading to keyword search is forbidden: a corp that
// lost semantic recall without anyone noticing is worse than a corp that
// refuses to start with a clear message.
//
// Configuration matrix:
//
//   - configJSON empty                  → LadyM defaults (hashing, llm=none)
//   - JSON parse error                  → error (fail-fast)
//   - type empty or "ladym"             → LadyM with ladym_options
//   - type "fts5"/"chromem"/"hybrid"    → error (engines removed; actionable
//     message tells the operator to clear or update the corp config)
//   - type unknown                      → error (fail-fast)
//   - embedding "hashing" (default)     → offline, zero-config
//   - embedding "openai" without key    → error naming the fix
//   - embedding "ollama"                → local, keyless
//   - llm_provider "none" (default)     → heuristic consolidation
//   - llm_provider "ollama"             → local LLM, keyless
//   - llm_provider openai-class         → error (wired in DSN_38 P1)
func NewMemoryEngineWithDeps(deps EngineDeps) (MemoryEngine, error) {
	opts := LadyMOptions{}
	if deps.ConfigJSON != "" {
		cfg, ok := parseEngineConfigJSON(deps.ConfigJSON)
		if !ok {
			return nil, fmt.Errorf("memory engine config parse failed (corp %s): invalid JSON %q — "+
				"fix or clear the corp's memory_engine config", deps.CorpID, deps.ConfigJSON)
		}
		switch cfg.Type {
		case "", string(EngineTypeLadyM):
			if cfg.LadyMOptions != nil {
				opts = *cfg.LadyMOptions
			}
		default:
			return nil, RemovedEngineTypeError(cfg.Type)
		}
	}

	embedder, err := buildLadyMEmbedder(deps, opts)
	if err != nil {
		return nil, err
	}

	llm, err := buildLadyMLLM(deps, opts)
	if err != nil {
		return nil, err
	}

	engine, err := NewLadyMEngine(deps.DB, deps.CorpID, deps.CorpName, opts, embedder, llm)
	if err != nil {
		return nil, fmt.Errorf("memory engine init failed (corp %s): %w", deps.CorpID, err)
	}
	return engine, nil
}

// buildLadyMEmbedder constructs the Corpit-owned embedder injected into LadyM
// via ModelRouting. The default hashing path returns nil: LadyM (>= v0.5.1)
// ships a CJK-aware hashing provider natively — dictionary-backed Han word
// segmentation with a zero-dictionary per-character fallback, plus unigram and
// adjacent-bigram features — so Chinese recall (DSN_37) needs no Corpit-side
// adapter anymore.
//
// Unlike the retired chromem factory, failures here are FATAL: LadyM is the
// standard engine, not an optional upgrade, so an unusable embedding
// configuration must block startup with an actionable message rather than
// degrade to keyword search.
func buildLadyMEmbedder(deps EngineDeps, opts LadyMOptions) (EmbeddingProvider, error) {
	switch p := opts.Embedding; p {
	case "", "hashing":
		return nil, nil
	case "openai":
		apiKey, _, err := resolveAPIKey(deps, "openai")
		if err != nil {
			return nil, fmt.Errorf("resolve openai api key: %w", err)
		}
		if apiKey == "" {
			return nil, fmt.Errorf("ladym embedding provider %q requires an API key: none resolved from the encrypted "+
				"provider_configs store — configure the corp's openai provider key first", p)
		}
		return NewOpenAIEmbedder(apiKey, opts.EmbeddingModel), nil
	case "ollama":
		_, resolvedBaseURL, err := resolveAPIKey(deps, "ollama")
		if err != nil {
			return nil, fmt.Errorf("resolve ollama base url: %w", err)
		}
		baseURL := opts.EmbeddingBaseURL
		if baseURL == "" {
			baseURL = resolvedBaseURL
		}
		embedder := NewOllamaEmbedder(baseURL, opts.EmbeddingModel)
		// Probe real embedding dimensions so LadyM's stored-dimension check
		// compares against the actual model output. A dead Ollama daemon
		// fails fast here with a connection error — that is exactly the
		// signal the operator needs.
		if err := embedder.ProbeDimensions(context.Background()); err != nil {
			return nil, fmt.Errorf("ladym embedding provider %q unreachable at %s: %w", p, baseURL, err)
		}
		return embedder, nil
	default:
		return nil, fmt.Errorf("unknown ladym embedding provider %q (want hashing|openai|ollama)", p)
	}
}

// ParseEmbeddingOptions extracts the LadyM embedding options from a corp's
// memory_engine config JSON (DSN_49 C2 auxiliary wiring). Lenient by
// design: any parse failure yields the zero options (hashing → the caller
// disables the feature) instead of an error — auxiliary features degrade,
// they never block startup.
func ParseEmbeddingOptions(configJSON string) LadyMOptions {
	if configJSON == "" {
		return LadyMOptions{}
	}
	cfg, ok := parseEngineConfigJSON(configJSON)
	if !ok || cfg.LadyMOptions == nil {
		return LadyMOptions{}
	}
	return *cfg.LadyMOptions
}

// BuildEmbedderBestEffort constructs an embedding provider for auxiliary
// features (DSN_49 C2: the social graph's semantic search). Same provider
// matrix as buildLadyMEmbedder, but best-effort: no startup probing and no
// fatal errors — any failure yields nil and the caller disables the
// feature. The empty and "hashing" providers also yield nil: deterministic
// hash vectors carry no semantics and must not silently back a
// "similar agents" answer. Dimensions are NOT probed; the caller discovers
// the real dimension from the first Embed call.
func BuildEmbedderBestEffort(deps EngineDeps, opts LadyMOptions) EmbeddingProvider {
	switch opts.Embedding {
	case "openai":
		apiKey, _, err := resolveAPIKey(deps, "openai")
		if err != nil || apiKey == "" {
			return nil
		}
		return NewOpenAIEmbedder(apiKey, opts.EmbeddingModel)
	case "ollama":
		_, resolvedBaseURL, err := resolveAPIKey(deps, "ollama")
		if err != nil {
			return nil
		}
		baseURL := opts.EmbeddingBaseURL
		if baseURL == "" {
			baseURL = resolvedBaseURL
		}
		if baseURL == "" {
			return nil
		}
		return NewOllamaEmbedder(baseURL, opts.EmbeddingModel)
	default:
		return nil
	}
}

// resolveAPIKey consults the optional KeyResolver.
func resolveAPIKey(deps EngineDeps, providerType string) (apiKey, baseURL string, err error) {
	if deps.KeyResolver == nil {
		return "", "", nil
	}
	return deps.KeyResolver(context.Background(), providerType)
}

// buildLadyMLLM constructs the Corpit-owned LLM injected into LadyM's five
// cognitive operations (consolidate / proceduralize / attention gate / L5 /
// L6) via ModelRouting — DSN_38 P1. openai-class models resolve credentials
// through the encrypted provider_configs store (KeyResolver), never LadyM's
// env-var LLMAPIKey path. nil means LadyM's own config path applies (none /
// ollama).
func buildLadyMLLM(deps EngineDeps, opts LadyMOptions) (ladymprov.LLMProvider, error) {
	switch p := opts.LLMProvider; p {
	case "", "none", "ollama":
		// "none" is the offline heuristic default; "ollama" is local and
		// keyless — both go through LadyM's config path inside the engine.
		return nil, nil
	case "openai":
		apiKey, resolvedBaseURL, err := resolveAPIKey(deps, "openai")
		if err != nil {
			return nil, fmt.Errorf("resolve openai api key: %w", err)
		}
		if apiKey == "" {
			return nil, fmt.Errorf("ladym llm provider %q requires an API key: none resolved from the encrypted "+
				"provider_configs store — configure the corp's openai provider key first", p)
		}
		model := opts.LLMModel
		if model == "" {
			model = "gpt-4o-mini"
		}
		baseURL := opts.LLMBaseURL
		if baseURL == "" {
			baseURL = resolvedBaseURL
		}
		var modelOpts []modelconfig.Option
		modelOpts = append(modelOpts, modelconfig.WithModel(model), modelconfig.WithAPIKey(apiKey))
		if baseURL != "" {
			modelOpts = append(modelOpts, modelconfig.WithBaseURL(baseURL))
		}
		cm := openaipartner.NewChatModel(modelOpts...)
		// structuredMethod "" = LadyM's default (function calling) — works
		// on official OpenAI models and degrades to schema-prompt on
		// compatible endpoints.
		return ladymprov.WrapChatModel(cm, ""), nil
	default:
		return nil, fmt.Errorf("unknown ladym llm provider %q (want none|ollama|openai)", p)
	}
}

// ParseEngineConfigJSON parses the Corp.Config blob into an EngineConfig.
// It accepts both the canonical wrapped shape
// ({"memory_engine": {...}}) and a bare EngineConfig JSON ({...}).
// Returns (cfg, true) on success, (zero, false) on any parse error.
//
// Exported so the API layer can read back the persisted engine config for the
// GET /corps/:id/memory-engine endpoint without duplicating the parse
// precedence (wrapped-then-bare).
func ParseEngineConfigJSON(configJSON string) (EngineConfig, bool) {
	return parseEngineConfigJSON(configJSON)
}

// parseEngineConfigJSON parses the Corp.Config blob into an EngineConfig.
// It accepts both the canonical wrapped shape ({"memory_engine": {...}}) and
// a bare EngineConfig JSON ({...}).
func parseEngineConfigJSON(configJSON string) (EngineConfig, bool) {
	// First try the canonical wrapped form. The wrapper matches when it
	// carries ANY engine field — with LadyM as the sole engine the type is
	// usually empty, so a Type-only check would wrongly fall through to the
	// bare parse and silently drop ladym_options.
	var wrapper struct {
		MemoryEngine EngineConfig `json:"memory_engine"`
	}
	if err := json.Unmarshal([]byte(configJSON), &wrapper); err == nil &&
		(wrapper.MemoryEngine.Type != "" || wrapper.MemoryEngine.LadyMOptions != nil) {
		return wrapper.MemoryEngine, true
	}

	// Fall back to a bare EngineConfig.
	var cfg EngineConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return EngineConfig{}, false
	}
	return cfg, true
}
