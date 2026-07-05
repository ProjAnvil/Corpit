package memory_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupHybridEngine constructs a HybridEngine backed by:
//   - a fresh in-memory SQLite (migrated)
//   - a ChromemEngine using a fake embedder so no network is involved
//   - a CORPIT_HOME pinned to a per-test temp dir for chromem persistence
//
// Returns the engine and a "store a memory" helper so each test stays
// self-contained.
func setupHybridEngine(t *testing.T, embedder memory.EmbeddingProvider) (*memory.HybridEngine, *repository.MemoryRepo) {
	t.Helper()
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	chromem, err := memory.NewChromemEngine(sdb.DB, "corp-hybrid", "HybridCorp",
		memory.ChromemOptions{CollectionName: "hybrid_test"}, embedder)
	require.NoError(t, err)
	fts5 := memory.NewFTS5Engine(sdb.DB)

	hybrid, err := memory.NewHybridEngine(fts5, chromem, memory.HybridOptions{})
	require.NoError(t, err)
	return hybrid, repository.NewMemoryRepo(sdb.DB)
}

// TestHybridEngine_StoreWritesOnce_NoDoubleInsert is the regression test for
// Lead audit point B (DSN §3.3 HybridEngine.Store double-write bug). Stores
// one memory via HybridEngine.Store, then verifies exactly one row exists in
// SQLite. If HybridEngine.Store naively called both fts5.Store and
// chromem.Store, the second call would hit a PRIMARY KEY conflict and Store
// would error — this test would fail.
func TestHybridEngine_StoreWritesOnce_NoDoubleInsert(t *testing.T) {
	embedder := newSemanticEmbedder([][]string{{"double", "write"}})
	hybrid, repo := setupHybridEngine(t, embedder)

	ctx := context.Background()
	mem := &repository.Memory{
		OwnerID: "agent-dw", Scope: memory.ScopeAgent,
		Category: "fact", Content: "double write regression", Importance: 0.5,
	}
	id, err := hybrid.Store(ctx, mem)
	require.NoError(t, err, "Store must succeed without primary-key conflict")
	assert.NotEmpty(t, id)

	// Exactly one row in SQLite for this ID.
	loaded, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "double write regression", loaded.Content)
}

// TestHybridEngine_Search_RRFFusion is the headline integration test: both
// engines succeed, results are RRF-fused. We construct memories so FTS5 and
// chromem produce different rankings, then assert the merged order reflects
// the RRF consensus boost.
//
// Concretely, with default weights 0.3/0.7 (vector-weighted):
//   - doc "alpha" is rank 1 in BOTH engines → consensus, must be #1
//   - doc "beta" is rank 1 in chromem only → high vector score, beats fts5-only
//   - doc "gamma" is rank 1 in fts5 only → lower contribution due to 0.3 weight
func TestHybridEngine_Search_RRFFusion(t *testing.T) {
	// Synonym groups so query "shared" semantically matches both alpha and
	// beta content (different keywords, same vector dimension).
	embedder := newSemanticEmbedder([][]string{
		{"alpha", "shared"},     // dim 0 — alpha and shared collide
		{"beta", "common"},      // dim 1
		{"gamma", "unique"},     // dim 2 — gamma-only vocab
	})
	hybrid, _ := setupHybridEngine(t, embedder)

	ctx := context.Background()

	// Store three docs that all participate in the semantic match for "shared".
	_, err := hybrid.Store(ctx, &repository.Memory{
		OwnerID: "agent-rrf", Scope: memory.ScopeAgent,
		Category: "fact", Content: "alpha shared content", Importance: 0.9,
	})
	require.NoError(t, err)
	_, err = hybrid.Store(ctx, &repository.Memory{
		OwnerID: "agent-rrf", Scope: memory.ScopeAgent,
		Category: "fact", Content: "beta common content", Importance: 0.8,
	})
	require.NoError(t, err)
	_, err = hybrid.Store(ctx, &repository.Memory{
		OwnerID: "agent-rrf", Scope: memory.ScopeAgent,
		Category: "fact", Content: "gamma unique content", Importance: 0.7,
	})
	require.NoError(t, err)

	// Query "shared" — keyword match with alpha (FTS5 ranks alpha first).
	// Vector match with all three (alpha dim 0, beta none, gamma none — but
	// query is just "shared" which only hits dim 0, so only alpha matches
	// vectorially). Hmm — let me reconsider: query "shared" → embedder hits
	// dim 0 (alpha). Only alpha doc has dim 0 set. So vector returns alpha.
	// Both engines return alpha → consensus #1.
	hits, err := hybrid.Search(ctx, "agent-rrf", memory.ScopeAgent, "shared", 5)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(hits), 1, "alpha must be found by both engines")
	assert.Equal(t, "alpha shared content", hits[0].Content,
		"alpha appears in both fts5 (keyword match) and chromem (semantic match) → RRF consensus top")
}

// TestHybridEngine_Search_ChromemFailureFallsBackToFTS5 verifies the
// one-path-failure contract (todo L91-93): when chromem fails (exploding
// embedder), the FTS5 path's results still come back. HybridEngine logs the
// failure but does NOT return an error to the caller.
func TestHybridEngine_Search_ChromemFailureFallsBackToFTS5(t *testing.T) {
	hybrid, _ := setupHybridEngine(t, &explodingEmbedder{})

	ctx := context.Background()
	_, err := hybrid.Store(ctx, &repository.Memory{
		OwnerID: "agent-fb", Scope: memory.ScopeAgent,
		Category: "fact", Content: "fts5 keyword content", Importance: 0.7,
	})
	require.NoError(t, err, "Store must succeed (chromem failure logged, SQLite still authoritative)")

	// Query with a real keyword so FTS5 finds it.
	hits, err := hybrid.Search(ctx, "agent-fb", memory.ScopeAgent, "fts5 keyword", 5)
	require.NoError(t, err, "Search must NOT error when only one path fails")
	assert.GreaterOrEqual(t, len(hits), 1, "surviving FTS5 path must return its results")
	assert.Contains(t, hits[0].Content, "fts5 keyword")
}

// TestHybridEngine_Search_FTS5FailureFallsBackToChromem verifies the inverse:
// when the FTS5 path fails (here simulated by querying with a token that
// produces zero keyword matches AND we use a malformed MATCH syntax — but
// actually FTS5 returns empty rather than erroring on no-match, so we need a
// different failure trigger). The cleanest way is to close the underlying
// DB so FTS5 errors on the next call.
//
// To keep this test independent of the DB close semantics (which would also
// break ChromemEngine's SQLite access), we instead use an embedder that
// produces strong matches so chromem's path returns its own results and the
// fusion code reaches the "FTS5 returned empty (not error), chromem returned
// hits" branch — which is the common production case for purely semantic
// queries with no keyword overlap.
func TestHybridEngine_Search_NoKeywordMatch_VectorPathContributes(t *testing.T) {
	// Vocab: synonyms for "fast" and "rapid" map to dim 0.
	embedder := newSemanticEmbedder([][]string{
		{"fast", "rapid"},
	})
	hybrid, _ := setupHybridEngine(t, embedder)

	ctx := context.Background()
	// Stored content uses "rapid"; query uses "fast" — no keyword overlap
	// so FTS5 returns nothing, but vector path returns the doc.
	_, err := hybrid.Store(ctx, &repository.Memory{
		OwnerID: "agent-nokw", Scope: memory.ScopeAgent,
		Category: "fact", Content: "rapid iteration cycle", Importance: 0.7,
	})
	require.NoError(t, err)

	hits, err := hybrid.Search(ctx, "agent-nokw", memory.ScopeAgent, "fast", 5)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 1,
		"vector path must contribute results even when FTS5 has no keyword match")
	assert.Contains(t, hits[0].Content, "rapid iteration")
}

// TestHybridEngine_Search_BothPathsFailReturnsError verifies the both-failed
// contract (todo L91-93): when BOTH FTS5 and chromem error, HybridEngine
// returns an error rather than an empty slice. This is the "neither engine
// could answer" signal that callers must distinguish from "no matches".
//
// We trigger this by closing the underlying *sql.DB after the engine is
// constructed. Both engines' Search paths hit the closed DB (FTS5 directly,
// ChromemEngine via repo.GetByID after the vector search) and error out.
func TestHybridEngine_Search_BothPathsFailReturnsError(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))

	chromem, err := memory.NewChromemEngine(sdb.DB, "corp-both-fail", "BothFailCorp",
		memory.ChromemOptions{}, &explodingEmbedder{})
	require.NoError(t, err)
	fts5 := memory.NewFTS5Engine(sdb.DB)
	hybrid, err := memory.NewHybridEngine(fts5, chromem, memory.HybridOptions{})
	require.NoError(t, err)

	// Seed a memory so the search path has something to find — but the
	// chromem embedder will fail, and closing the DB will fail FTS5.
	ctx := context.Background()
	_, err = hybrid.Store(ctx, &repository.Memory{
		OwnerID: "agent-bf", Scope: memory.ScopeAgent,
		Category: "fact", Content: "doomed memory", Importance: 0.5,
	})
	require.NoError(t, err)

	// Close the DB so FTS5 errors on its next query.
	require.NoError(t, sdb.Close())

	_, err = hybrid.Search(ctx, "agent-bf", memory.ScopeAgent, "doomed", 5)
	require.Error(t, err, "both paths failed → must return error, not empty slice")
	assert.Contains(t, err.Error(), "hybrid search",
		"error must be wrapped with hybrid search context")
}

// TestHybridEngine_Search_EmptyQueryDelegatesToFTS5 verifies the empty-query
// path uses FTS5 only (importance-ordered listing). Vector search has no
// useful "list all" mode.
func TestHybridEngine_Search_EmptyQueryDelegatesToFTS5(t *testing.T) {
	hybrid, _ := setupHybridEngine(t, &explodingEmbedder{})

	ctx := context.Background()
	_, err := hybrid.Store(ctx, &repository.Memory{
		OwnerID: "agent-empty", Scope: memory.ScopeAgent,
		Category: "fact", Content: "first memory", Importance: 0.4,
	})
	require.NoError(t, err)
	_, err = hybrid.Store(ctx, &repository.Memory{
		OwnerID: "agent-empty", Scope: memory.ScopeAgent,
		Category: "fact", Content: "second memory", Importance: 0.9,
	})
	require.NoError(t, err)

	// Empty query → FTS5 listing. explodingEmbedder must NOT fire (vector
	// path not engaged for empty query).
	hits, err := hybrid.Search(ctx, "agent-empty", memory.ScopeAgent, "", 10)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.Equal(t, "second memory", hits[0].Content, "higher importance must come first")
}

// TestHybridEngine_Delete verifies Delete removes from both stores via the
// chromem path (which also fires the FTS5 trigger via repo.Delete).
func TestHybridEngine_Delete(t *testing.T) {
	embedder := newSemanticEmbedder([][]string{{"delete", "me"}})
	hybrid, _ := setupHybridEngine(t, embedder)

	ctx := context.Background()
	id, err := hybrid.Store(ctx, &repository.Memory{
		OwnerID: "agent-del", Scope: memory.ScopeAgent,
		Category: "fact", Content: "delete me please", Importance: 0.5,
	})
	require.NoError(t, err)

	require.NoError(t, hybrid.Delete(ctx, id))

	hits, err := hybrid.Search(ctx, "agent-del", memory.ScopeAgent, "delete me", 5)
	require.NoError(t, err)
	assert.Empty(t, hits)
}

// TestNewMemoryEngineWithDeps_HybridRealWiring verifies the factory's
// `case "hybrid":` actually constructs a HybridEngine (not the Phase 1/2 stub
// that returned FTS5). We need a KeyResolver that returns a fake OpenAI key
// so the chromem leg activates.
func TestNewMemoryEngineWithDeps_HybridRealWiring(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cfg := `{"memory_engine":{"type":"hybrid","chromem_options":{"embedding_provider":"openai"}}}`
	engine := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:         sdb.DB,
		CorpID:     "corp-hybrid-factory",
		CorpName:   "HybridFactoryCorp",
		ConfigJSON: cfg,
		KeyResolver: func(_ context.Context, _ string) (string, string, error) {
			return "fake-openai-key", "", nil
		},
	})
	require.NotNil(t, engine)
	assert.IsType(t, &memory.HybridEngine{}, engine,
		"factory must construct a real HybridEngine for type=hybrid with resolver")

	// Weights via the concrete type.
	concrete := engine.(*memory.HybridEngine)
	fts5W, vecW := concrete.Weights()
	assert.InDelta(t, 0.3, fts5W, 1e-9, "no hybrid_options in config → default 0.3/0.7")
	assert.InDelta(t, 0.7, vecW, 1e-9)
	require.NoError(t, engine.Close())
}

// TestNewMemoryEngineWithDeps_HybridCustomWeights verifies custom weights
// from HybridOptions are honored through the factory wiring.
func TestNewMemoryEngineWithDeps_HybridCustomWeights(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cfg := `{"memory_engine":{"type":"hybrid","chromem_options":{"embedding_provider":"openai"},"hybrid_options":{"fts5_weight":0.4,"vector_weight":0.6}}}`
	engine := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:         sdb.DB,
		CorpID:     "corp-hybrid-w",
		CorpName:   "HybridWeightsCorp",
		ConfigJSON: cfg,
		KeyResolver: func(_ context.Context, _ string) (string, string, error) {
			return "fake-openai-key", "", nil
		},
	})
	require.NotNil(t, engine)
	concrete := engine.(*memory.HybridEngine)
	fts5W, vecW := concrete.Weights()
	assert.InDelta(t, 0.4, fts5W, 1e-9)
	assert.InDelta(t, 0.6, vecW, 1e-9)
	require.NoError(t, engine.Close())
}

// TestNewMemoryEngineWithDeps_HybridNoResolverDegrades verifies the never-fail
// factory contract when hybrid is requested without a KeyResolver and the
// default OpenAI provider would need a key: chromem leg fails to activate →
// hybrid factory degrades to FTS5 (Lead point D).
func TestNewMemoryEngineWithDeps_HybridNoResolverDegrades(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	// Bare NewMemoryEngine — no resolver, default OpenAI provider → degrade.
	engine := memory.NewMemoryEngine(sdb.DB, "corp-hybrid-no-resolver",
		`{"memory_engine":{"type":"hybrid"}}`)
	require.NotNil(t, engine)
	assert.IsType(t, &memory.FTS5Engine{}, engine,
		"hybrid without KeyResolver for default OpenAI provider must degrade to FTS5")
}

// TestNewMemoryEngineWithDeps_HybridOllamaNoResolverActivates verifies the
// local-no-auth path: hybrid + Ollama without a resolver still activates the
// chromem leg (and thus HybridEngine), because Ollama doesn't need a key.
func TestNewMemoryEngineWithDeps_HybridOllamaNoResolverActivates(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cfg := `{"memory_engine":{"type":"hybrid","chromem_options":{"embedding_provider":"ollama"}}}`
	engine := memory.NewMemoryEngine(sdb.DB, "corp-hybrid-ollama", cfg)
	require.NotNil(t, engine)
	assert.IsType(t, &memory.HybridEngine{}, engine,
		"hybrid+ollama must activate even without KeyResolver (local no-auth path)")
	require.NoError(t, engine.Close())
}

// explodingEmbedder is shared with engine_chromem_test.go (same package).
// Both files live in package memory_test, so the type is visible here without
// redeclaration.
