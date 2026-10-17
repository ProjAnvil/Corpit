package memory

import "fmt"

// EngineType identifies the MemoryEngine implementation a corp uses.
//
// DSN_38 v2/v3 rulings: LadyM is Corpit's de facto standard and ONLY memory
// engine. The former fts5/chromem/hybrid engines were removed outright — no
// backward compatibility, no data migration (the project is in development).
type EngineType string

const (
	// EngineTypeLadyM is the LadyM brain-inspired multi-tier memory engine —
	// the sole engine and the default for every corp.
	EngineTypeLadyM EngineType = "ladym"
)

// ValidType reports whether t is a persistable engine type: empty (equivalent
// to LadyM defaults) or "ladym" — the only engine (DSN_38). Used by the
// PATCH /corps/:id/memory-engine handler to validate BEFORE persisting, so a
// rejected type can never dirty Corp.Config (DSN_47 T35).
func ValidType(t string) bool {
	return t == "" || t == string(EngineTypeLadyM)
}

// RemovedEngineTypeError returns the actionable fail-fast error for a removed
// or unknown engine type (DSN_38). The factory (construction time) and the
// PATCH handler (pre-persist validation, DSN_47 T35) both format the message
// here so the two surfaces cannot drift.
func RemovedEngineTypeError(t string) error {
	return fmt.Errorf("memory engine type %q no longer exists: LadyM is the only engine (DSN_38). "+
		"Clear the corp's memory_engine config or set type=%q — note that memories written by the removed "+
		"engines are not migrated; run a reindex after startup if needed",
		t, string(EngineTypeLadyM))
}

// RemovedEngineTypes lists the engine types retired by DSN_38. Corps still
// carrying one of these segments are auto-healed to LadyM at startup (DSN_38
// erratum 2026-10-15: the original fail-fast blocked startup until manual DB
// surgery — the heal maps the old vector-embedding options where a LadyM
// analog exists and rewrites the segment so it happens exactly once).
// Unknown types keep the factory's fail-fast.
var RemovedEngineTypes = map[string]bool{
	"fts5":    true,
	"chromem": true,
	"hybrid":  true,
}

// EngineConfig defines the memory engine configuration persisted in
// repository.Corp.Config under the "memory_engine" JSON key.
//
// JSON shape (stored inside Corp.Config):
//
//	{
//	  "memory_engine": {
//	    "type": "ladym",
//	    "ladym_options": { ... }   // optional
//	  }
//	}
//
// Type is effectively redundant (there is only one engine) but is kept so the
// persisted shape stays self-describing and legacy configs carrying a removed
// type can be rejected with an actionable message instead of silently
// reinterpreting chromem/hybrid options that no longer exist.
type EngineConfig struct {
	// Type selects the engine implementation. Empty and "ladym" are
	// equivalent. Any other value is a configuration error (fail-fast).
	Type string `json:"type,omitempty"`

	// LadyMOptions configures the LadyM engine. When nil the factory applies
	// LadyM defaults: hashing embedding (offline, deterministic) and
	// llm.provider="none" (heuristic consolidation).
	LadyMOptions *LadyMOptions `json:"ladym_options,omitempty"`
}

// LadyMOptions holds LadyM-specific configuration (DSN_38 §3.2).
//
// Only the model-facing parameters live here. The API key is NEVER stored in
// this struct — it is resolved at runtime from the encrypted provider_configs
// table via the factory's KeyResolver, same governance as the retired
// ChromemOptions.
type LadyMOptions struct {
	// DBPath overrides the LadyM SQLite file location. When empty the factory
	// falls back to config.LadyMDBPath(corpName).
	DBPath string `json:"db_path,omitempty"`

	// Embedding selects the embedding backend. One of "hashing" (default,
	// zero-config, offline, deterministic), "openai", or "ollama".
	Embedding string `json:"embedding,omitempty"`

	// EmbeddingModel overrides the embedding model name. When empty the
	// provider default applies (text-embedding-3-small for OpenAI,
	// nomic-embed-text for Ollama).
	EmbeddingModel string `json:"embedding_model,omitempty"`

	// EmbeddingBaseURL overrides the embedding API base URL. When empty the
	// KeyResolver-provided baseURL applies (Ollama default
	// http://localhost:11434).
	EmbeddingBaseURL string `json:"embedding_base_url,omitempty"`

	// LLMProvider selects the LLM backend LadyM uses for System-2 cognitive
	// operations (consolidate / proceduralize / L5 / L6). One of "none"
	// (default — heuristic mode, fully offline) or "ollama" (local, no key).
	// OpenAI/Anthropic routing arrives with ModelRouting reuse in P1; asking
	// for it now fails fast with an actionable message.
	LLMProvider string `json:"llm_provider,omitempty"`

	// LLMModel overrides the LLM model name used when LLMProvider is set.
	LLMModel string `json:"llm_model,omitempty"`

	// LLMBaseURL overrides the LLM API base URL (Ollama endpoint etc.).
	LLMBaseURL string `json:"llm_base_url,omitempty"`

	// IndexWorkspace enables LadyM code-symbol indexing of the corp workspace
	// (eng.IndexCode) — the unique capability no previous engine had. Default
	// false; wiring ships in P1, so a true value currently logs a warning and
	// is otherwise ignored (fail-fast would block corps on an unbuilt path).
	IndexWorkspace bool `json:"index_workspace,omitempty"`
}
