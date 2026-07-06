package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
)

// APIKeyResolver looks up an API key and base URL for an embedding provider
// type. Implementations typically wrap Engine.resolveProviderCredentials so
// the chromem engine can reuse Corpit's existing encrypted provider_configs
// table (DSN_25) instead of reading env vars directly.
//
// Returns ("", "", nil) when no key is configured for the given provider
// type — callers fall back to env vars or treat the missing key as a
// signal to construct an embedder that will fail at Embed() time.
type APIKeyResolver func(ctx context.Context, providerType string) (apiKey, baseURL string, err error)

// EngineDeps holds the inputs required to construct a MemoryEngine. It is the
// Phase 2 extension point: Phase 1's NewMemoryEngine(db, corpID, configJSON)
// is preserved as a thin wrapper around NewMemoryEngineWithDeps with only the
// required fields populated.
//
// Field semantics:
//
//   - DB, CorpID, ConfigJSON are required (same as Phase 1).
//   - CorpName is optional. When set, ChromemEngine uses it for the
//     human-readable persistence directory (~/.corpit/corps/{corpName}/chromem).
//     When empty, the engine falls back to CorpID — still unique and stable.
//   - KeyResolver is optional. When nil, OpenAI/Ollama embedders fall back to
//     chromem-go's default behaviour (read OPENAI_API_KEY env var / use
//     localhost Ollama URL). Engine.StartWithCorpID passes its
//     resolveProviderCredentials closure so the chromem engine reuses
//     Corpit's encrypted key store.
type EngineDeps struct {
	DB          *sql.DB
	CorpID      string
	CorpName    string
	ConfigJSON  string
	KeyResolver APIKeyResolver
}

// NewMemoryEngine constructs a MemoryEngine from the corp's persisted config
// JSON using only the required inputs. It is preserved for Phase 1 backward
// compatibility (EngineDeps-zero-value path). For full Phase 2 functionality
// (corp-name-aware persistence path, encrypted API key resolution) use
// NewMemoryEngineWithDeps.
//
// Like NewMemoryEngineWithDeps, this function NEVER returns an error: every
// configuration problem degrades gracefully to a default FTS5Engine.
func NewMemoryEngine(db *sql.DB, corpID, configJSON string) MemoryEngine {
	return NewMemoryEngineWithDeps(EngineDeps{
		DB:         db,
		CorpID:     corpID,
		ConfigJSON: configJSON,
	})
}

// NewMemoryEngineWithDeps is the Phase 2 factory entry point. It honours the
// same never-fail contract as NewMemoryEngine: every misconfiguration
// (parse error, unknown type, chromem-go init failure, missing API key)
// degrades to a default FTS5Engine with a slog.Warn, so corp startup is
// never blocked.
//
// Degradation matrix:
//
//   - configJSON empty                 → FTS5 silently
//   - JSON parse error                 → FTS5 + slog.Warn
//   - Type empty                       → FTS5 silently (the default)
//   - Type "fts5"                      → FTS5
//   - Type "chromem":
//     embedder construction failure  → FTS5 + slog.Warn
//     chromem-go init failure        → FTS5 + slog.Warn
//     otherwise                      → ChromemEngine
//   - Type "hybrid"                    → FTS5 + slog.Warn (Phase 3)
//   - Type unknown                     → FTS5 + slog.Warn
func NewMemoryEngineWithDeps(deps EngineDeps) MemoryEngine {
	// Empty config → default FTS5, no warning (this is the common case).
	if deps.ConfigJSON == "" {
		return NewFTS5Engine(deps.DB)
	}

	cfg, parseOK := parseEngineConfigJSON(deps.ConfigJSON)
	if !parseOK {
		slog.Warn("memory engine config parse failed; falling back to FTS5",
			"corp_id", deps.CorpID, "config_json", deps.ConfigJSON)
		return NewFTS5Engine(deps.DB)
	}

	// Empty Type defaults to FTS5 silently.
	if cfg.Type == "" || cfg.Type == string(EngineTypeFTS5) {
		return NewFTS5Engine(deps.DB)
	}

	switch cfg.Type {
	case string(EngineTypeChromem):
		engine, ok := tryNewChromemEngine(deps, cfg)
		if !ok {
			return NewFTS5Engine(deps.DB)
		}
		return engine
	case string(EngineTypeHybrid):
		engine, ok := tryNewHybridEngine(deps, cfg)
		if !ok {
			return NewFTS5Engine(deps.DB)
		}
		return engine
	default:
		slog.Warn("memory engine type unknown; falling back to FTS5",
			"corp_id", deps.CorpID, "requested_type", cfg.Type,
			"supported_types", []string{string(EngineTypeFTS5), string(EngineTypeChromem), string(EngineTypeHybrid)})
		return NewFTS5Engine(deps.DB)
	}
}

// tryNewChromemEngine attempts to construct a ChromemEngine from the given
// deps and chromem options. Returns (engine, true) on success, or
// (nil, false) after logging a warning on any failure — the factory caller
// then degrades to FTS5.
//
// Activation guard: when KeyResolver is nil AND the embedding provider is
// anything other than "ollama", we degrade to FTS5. Rationale: the default
// provider is OpenAI, which needs an API key we cannot obtain without a
// resolver. Constructing a ChromemEngine with an unprovisioned OpenAI
// embedder would still write the chromem-go persistence directory to disk
// and attempt a network call on every Store/Search — both undesirable for
// the bare NewMemoryEngine path used by Phase 1 tests and any caller that
// has not wired up credentials.
//
// Ollama is exempted because it is a local no-auth server: a corp can
// legitimately opt into chromem+ollama via the bare factory.
func tryNewChromemEngine(deps EngineDeps, cfg EngineConfig) (MemoryEngine, bool) {
	chromemOpts := ChromemOptions{}
	if cfg.ChromemOptions != nil {
		chromemOpts = *cfg.ChromemOptions
	}

	provider := chromemOpts.EmbeddingProvider
	if provider == "" {
		provider = "openai"
	}
	if deps.KeyResolver == nil && provider != "ollama" {
		slog.Warn("chromem engine: no API key resolver available for non-ollama provider; falling back to FTS5",
			"corp_id", deps.CorpID, "embedding_provider", provider)
		return nil, false
	}

	embedder, err := buildEmbedder(deps, chromemOpts)
	if err != nil {
		slog.Warn("chromem engine: embedder construction failed; falling back to FTS5",
			"corp_id", deps.CorpID, "error", err)
		return nil, false
	}

	engine, err := NewChromemEngine(deps.DB, deps.CorpID, deps.CorpName, chromemOpts, embedder)
	if err != nil {
		slog.Warn("chromem engine: init failed; falling back to FTS5",
			"corp_id", deps.CorpID, "error", err)
		return nil, false
	}
	slog.Info("memory engine initialized",
		"corp_id", deps.CorpID, "engine_type", "chromem",
		"embedding_provider", provider,
		"collection_name", chromemOpts.CollectionName)
	return engine, true
}

// tryNewHybridEngine attempts to construct a HybridEngine from the given deps.
// The construction reuses tryNewChromemEngine for the chromem leg (so all
// KeyResolver / activation guards / chromem-go init logic is shared), then
// wraps it with a fresh FTS5Engine via NewHybridEngine.
//
// Returns (engine, true) on success, or (nil, false) after logging a warning
// on any failure — the factory caller degrades to FTS5.
//
// Failure modes:
//   - chromem leg construction fails (no resolver for OpenAI provider,
//     chromem-go init error, embedder construction error) → fall back to FTS5
//     with the same warning tryNewChromemEngine already logged
//   - NewHybridEngine returns an error (currently only nil-input programming
//     bugs) → fall back to FTS5
//
// The hybrid leg carries its own ChromemOptions (typically the same as the
// chromem leg would consume alone); HybridOptions supply the RRF weights.
func tryNewHybridEngine(deps EngineDeps, cfg EngineConfig) (MemoryEngine, bool) {
	// Reuse the chromem construction path. tryNewChromemEngine already
	// honours the KeyResolver activation guard, embedder build, and
	// chromem-go init error handling.
	chromemEngine, ok := tryNewChromemEngine(deps, cfg)
	if !ok {
		// tryNewChromemEngine already logged a warning explaining why.
		// We add a hybrid-specific breadcrumb for operators scanning logs.
		slog.Warn("hybrid engine: chromem leg construction failed; falling back to FTS5",
			"corp_id", deps.CorpID)
		return nil, false
	}

	// ChromemEngine is required by NewHybridEngine — extract the concrete
	// type. tryNewChromemEngine returned MemoryEngine, but we know it is
	// *ChromemEngine because that is the only concrete type it produces on
	// the success path.
	concreteChromem, ok := chromemEngine.(*ChromemEngine)
	if !ok {
		slog.Warn("hybrid engine: chromem leg returned unexpected concrete type; falling back to FTS5",
			"corp_id", deps.CorpID, "concrete_type", fmt.Sprintf("%T", chromemEngine))
		return nil, false
	}

	fts5 := NewFTS5Engine(deps.DB)

	hybridOpts := HybridOptions{}
	if cfg.HybridOptions != nil {
		hybridOpts = *cfg.HybridOptions
	}

	hybrid, err := NewHybridEngine(fts5, concreteChromem, hybridOpts)
	if err != nil {
		slog.Warn("hybrid engine: init failed; falling back to FTS5",
			"corp_id", deps.CorpID, "error", err)
		return nil, false
	}

	fts5W, vecW := hybrid.Weights()
	slog.Info("memory engine initialized",
		"corp_id", deps.CorpID, "engine_type", "hybrid",
		"fts5_weight", fts5W, "vector_weight", vecW)
	return hybrid, true
}

// buildEmbedder constructs an EmbeddingProvider matching the chromem options.
//
// Field precedence (per DSN_28 §5 + 20260706 todo):
//
//   - Model: opts.EmbeddingModel takes priority; empty falls back to the
//     provider's built-in default (text-embedding-3-small for OpenAI,
//     nomic-embed-text for Ollama). The model is passed straight to the
//     embedder constructor which applies its own default when given "".
//   - BaseURL: opts.EmbeddingBaseURL takes priority; empty falls back to the
//     KeyResolver-provided baseURL. This applies to Ollama (and OpenAI when
//     the KeyResolver returns a non-empty baseURL, e.g. for a proxy).
//
// Falls back to env-var-based OpenAI when no KeyResolver is provided (so the
// factory still works in environments that rely on OPENAI_API_KEY).
func buildEmbedder(deps EngineDeps, opts ChromemOptions) (EmbeddingProvider, error) {
	provider := opts.EmbeddingProvider
	if provider == "" {
		provider = "openai" // matches chromem-go default
	}

	switch provider {
	case "openai":
		apiKey, resolvedBaseURL, err := resolveAPIKey(deps, "openai")
		if err != nil {
			return nil, fmt.Errorf("resolve openai api key: %w", err)
		}
		// Empty apiKey is permitted: the embedder will fail at Embed() time
		// (which ChromemEngine treats as a fallback signal). This preserves
		// the never-fail factory contract.
		//
		// opts.EmbeddingModel is forwarded as-is: when empty, NewOpenAIEmbedder
		// applies its own default (text-embedding-3-small), preserving the
		// pre-existing behaviour byte-for-byte.
		_ = resolvedBaseURL // OpenAI baseURL override is handled at the SDK level; not yet wired.
		return NewOpenAIEmbedder(apiKey, opts.EmbeddingModel), nil
	case "ollama":
		// Ollama is local; the API key path only contributes a baseURL.
		_, resolvedBaseURL, err := resolveAPIKey(deps, "ollama")
		if err != nil {
			return nil, fmt.Errorf("resolve ollama base url: %w", err)
		}
		// opts.EmbeddingBaseURL overrides the KeyResolver-provided URL.
		// When both are empty, NewOllamaEmbedder applies its own default.
		baseURL := opts.EmbeddingBaseURL
		if baseURL == "" {
			baseURL = resolvedBaseURL
		}
		embedder := NewOllamaEmbedder(baseURL, opts.EmbeddingModel)
		// Probe real embedding dimensions. Best-effort: on failure the
		// embedder keeps its default dims (768). NewOllamaEmbedder already
		// normalizes the baseURL (appends /api if missing) so the probe
		// hits /api/embeddings rather than /embeddings.
		_ = embedder.ProbeDimensions(context.Background())
		return embedder, nil
	default:
		return nil, fmt.Errorf("unknown embedding provider %q (want openai|ollama)", provider)
	}
}

// resolveAPIKey consults the optional KeyResolver. When the resolver is nil
// or returns no key, the caller's embedder will be constructed with empty
// values and ChromemEngine falls back to FTS5 at query time. This keeps
// factory construction resilient to missing credentials.
func resolveAPIKey(deps EngineDeps, providerType string) (apiKey, baseURL string, err error) {
	if deps.KeyResolver == nil {
		return "", "", nil
	}
	return deps.KeyResolver(context.Background(), providerType)
}

// ParseEngineConfigJSON parses the Corp.Config blob into an EngineConfig.
// It accepts both the canonical wrapped shape
// ({"memory_engine": {...}}) and a bare EngineConfig JSON ({...}).
// Returns (cfg, true) on success, (zero, false) on any parse error so the
// caller can apply the degrade-to-FTS5 policy uniformly.
//
// Exported so the API layer can read back the persisted engine config for
// the GET /corps/:id/memory-engine endpoint without duplicating the parse
// precedence (wrapped-then-bare).
func ParseEngineConfigJSON(configJSON string) (EngineConfig, bool) {
	return parseEngineConfigJSON(configJSON)
}

// parseEngineConfigJSON parses the Corp.Config blob into an EngineConfig.
// It accepts both the canonical wrapped shape
// ({"memory_engine": {...}}) and a bare EngineConfig JSON ({...}).
// Returns (cfg, true) on success, (zero, false) on any parse error so the
// caller can apply the degrade-to-FTS5 policy uniformly.
func parseEngineConfigJSON(configJSON string) (EngineConfig, bool) {
	// First try the canonical wrapped form.
	var wrapper struct {
		MemoryEngine EngineConfig `json:"memory_engine"`
	}
	if err := json.Unmarshal([]byte(configJSON), &wrapper); err == nil && wrapper.MemoryEngine.Type != "" {
		return wrapper.MemoryEngine, true
	}

	// Fall back to a bare EngineConfig.
	var cfg EngineConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return EngineConfig{}, false
	}
	return cfg, true
}
