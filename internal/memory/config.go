package memory

// EngineType identifies which MemoryEngine implementation a corp uses.
type EngineType string

const (
	// EngineTypeFTS5 is the default SQLite FTS5 keyword-search engine.
	EngineTypeFTS5 EngineType = "fts5"
	// EngineTypeChromem is the chromem-go vector semantic-search engine.
	// Implemented in Phase 2.
	EngineTypeChromem EngineType = "chromem"
	// EngineTypeHybrid combines FTS5 and chromem via Reciprocal Rank Fusion.
	// Implemented in Phase 3.
	EngineTypeHybrid EngineType = "hybrid"
)

// EngineConfig defines the memory engine configuration persisted in
// repository.Corp.Config under the "memory_engine" JSON key.
//
// JSON shape (stored inside Corp.Config):
//
//	{
//	  "memory_engine": {
//	    "type": "fts5" | "chromem" | "hybrid",
//	    "chromem_options": { ... },   // optional
//	    "hybrid_options":  { ... }    // optional
//	  }
//	}
type EngineConfig struct {
	// Type selects the engine implementation. Empty defaults to "fts5".
	Type string `json:"type,omitempty"`

	// ChromemOptions configures the chromem-go engine. Only consulted when
	// Type is "chromem" or "hybrid".
	ChromemOptions *ChromemOptions `json:"chromem_options,omitempty"`

	// HybridOptions configures the hybrid engine's RRF weights. Only
	// consulted when Type is "hybrid".
	HybridOptions *HybridOptions `json:"hybrid_options,omitempty"`
}

// ChromemOptions holds chromem-go specific configuration.
type ChromemOptions struct {
	// CollectionName is the chromem-go collection name. Defaults to
	// "memories" when left empty.
	CollectionName string `json:"collection_name,omitempty"`

	// DistanceFunc selects the vector distance function. One of "cosine"
	// (default), "euclidean", or "dot".
	DistanceFunc string `json:"distance_func,omitempty"`

	// EmbeddingProvider selects the embedding backend. One of "openai"
	// (default) or "ollama".
	EmbeddingProvider string `json:"embedding_provider,omitempty"`
}

// HybridOptions configures the HybridEngine Reciprocal Rank Fusion weights.
type HybridOptions struct {
	// FTS5Weight is the FTS5 result weight in RRF scoring. Defaults to 0.3
	// when both FTS5Weight and VectorWeight are zero.
	FTS5Weight float64 `json:"fts5_weight,omitempty"`

	// VectorWeight is the vector result weight in RRF scoring. Defaults to
	// 0.7 when both FTS5Weight and VectorWeight are zero.
	VectorWeight float64 `json:"vector_weight,omitempty"`
}
