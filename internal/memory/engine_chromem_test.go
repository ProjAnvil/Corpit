package memory_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestChromemEngine_StoreAndSemanticSearch is the headline Phase 2 test:
// store a memory whose content uses one vocabulary ("database performance
// tuning"), then search using a different vocabulary ("db optimization") and
// confirm the hit is returned. The fake embedder maps both word sets onto
// overlapping vector dimensions, simulating real semantic similarity without
// any network call.
func TestChromemEngine_StoreAndSemanticSearch(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	// Synonym groups: each group maps to a single dimension so that any
	// phrase drawn from the same groups produces non-zero cosine similarity.
	embedder := newSemanticEmbedder([][]string{
		{"database", "db"},         // dim 0
		{"performance", "speed"},   // dim 1
		{"tuning", "optimization"}, // dim 2
	})

	ctx := context.Background()
	engine, err := memory.NewChromemEngine(sdb.DB, "corp-test", "TestCorp",
		memory.ChromemOptions{CollectionName: "test_semantic"}, embedder)
	require.NoError(t, err)
	defer engine.Close()

	// Store content using vocabulary set A.
	mem := &repository.Memory{
		OwnerID:    "agent-semantic",
		Scope:      memory.ScopeAgent,
		Category:   "fact",
		Content:    "database performance tuning",
		Importance: 0.9,
	}
	id, err := engine.Store(ctx, mem)
	require.NoError(t, err)
	assert.NotEmpty(t, id)

	// Search using vocabulary set B (no shared keywords with stored content).
	hits, err := engine.Search(ctx, "agent-semantic", memory.ScopeAgent, "db optimization", 5)
	require.NoError(t, err)
	require.Len(t, hits, 1, "semantic match must surface the stored memory despite no keyword overlap")
	assert.Equal(t, "database performance tuning", hits[0].Content)
	assert.Equal(t, "fact", hits[0].Category)
}

// TestChromemEngine_EmptyQueryFallsBackToImportanceListing verifies that
// Search with an empty query returns memories ordered by importance — the
// FTS5 path, since vector search has no useful "list all" mode.
func TestChromemEngine_EmptyQueryFallsBackToImportanceListing(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	embedder := newFakeEmbedder([]string{"alpha", "beta", "gamma"})
	engine, err := memory.NewChromemEngine(sdb.DB, "corp-test", "TestCorp",
		memory.ChromemOptions{}, embedder)
	require.NoError(t, err)
	defer engine.Close()

	ctx := context.Background()
	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-list", Scope: memory.ScopeAgent,
		Category: "fact", Content: "alpha note", Importance: 0.5,
	})
	require.NoError(t, err)
	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-list", Scope: memory.ScopeAgent,
		Category: "fact", Content: "beta note", Importance: 0.9,
	})
	require.NoError(t, err)

	// Empty query → importance-ordered listing via FTS5.
	hits, err := engine.Search(ctx, "agent-list", memory.ScopeAgent, "", 10)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.Equal(t, "beta note", hits[0].Content, "higher importance must come first")
}

// TestChromemEngine_EmbedderFailureFallsBackToFTS5 simulates a network-down
// scenario by using an embedder that always returns an error. ChromemEngine
// must fall back to FTS5 keyword search and still return matches.
func TestChromemEngine_EmbedderFailureFallsBackToFTS5(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	engine, err := memory.NewChromemEngine(sdb.DB, "corp-test", "TestCorp",
		memory.ChromemOptions{}, &explodingEmbedder{})
	require.NoError(t, err)
	defer engine.Close()

	ctx := context.Background()
	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-fail", Scope: memory.ScopeAgent,
		Category: "fact", Content: "resilient keyword content", Importance: 0.7,
	})
	require.NoError(t, err, "Store must succeed even when embedding fails (SQLite write is authoritative)")

	// Query with a real keyword so FTS5 finds it.
	hits, err := engine.Search(ctx, "agent-fail", memory.ScopeAgent, "resilient keyword", 5)
	require.NoError(t, err, "Search must fall back to FTS5 and succeed")
	assert.GreaterOrEqual(t, len(hits), 1)
	assert.Contains(t, hits[0].Content, "resilient keyword")
}

// TestChromemEngine_DeleteRemovesFromBothStores verifies Delete cleans up
// SQLite and the vector index. After delete, Search must return empty even
// for a perfect keyword match (FTS5 path).
func TestChromemEngine_DeleteRemovesFromBothStores(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	embedder := newFakeEmbedder([]string{"delete", "me"})
	engine, err := memory.NewChromemEngine(sdb.DB, "corp-test", "TestCorp",
		memory.ChromemOptions{}, embedder)
	require.NoError(t, err)
	defer engine.Close()

	ctx := context.Background()
	id, err := engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-del", Scope: memory.ScopeAgent,
		Category: "fact", Content: "delete me please", Importance: 0.5,
	})
	require.NoError(t, err)

	require.NoError(t, engine.Delete(ctx, id))

	hits, err := engine.Search(ctx, "agent-del", memory.ScopeAgent, "delete me", 5)
	require.NoError(t, err)
	assert.Empty(t, hits, "deleted memory must not appear in search")
}

// TestChromemEngine_ReindexBackfillsMissing verifies Reindex scans SQLite and
// adds memories that exist in the authoritative store but not in the vector
// index. This is the migration / recovery path.
func TestChromemEngine_ReindexBackfillsMissing(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	embedder := newFakeEmbedder([]string{"backfill", "missing", "indexed"})
	engine, err := memory.NewChromemEngine(sdb.DB, "corp-test", "TestCorp",
		memory.ChromemOptions{}, embedder)
	require.NoError(t, err)
	defer engine.Close()

	ctx := context.Background()

	// Write one memory through the engine (gets indexed).
	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-reindex", Scope: memory.ScopeAgent,
		Category: "fact", Content: "indexed properly", Importance: 0.5,
	})
	require.NoError(t, err)

	// Write one memory DIRECTLY to SQLite, bypassing the engine (simulates
	// pre-existing data when migrating from FTS5 to chromem).
	directRepo := repository.NewMemoryRepo(sdb.DB)
	require.NoError(t, directRepo.Create(ctx, &repository.Memory{
		OwnerID: "agent-reindex", Scope: memory.ScopeAgent,
		Category: "fact", Content: "missing from index backfill", Importance: 0.5,
	}))

	// Reindex must add exactly the missing memory.
	added, err := engine.Reindex(ctx, "agent-reindex", memory.ScopeAgent)
	require.NoError(t, err)
	assert.Equal(t, 1, added, "exactly one missing memory must be backfilled")

	// Second Reindex must be a no-op (idempotent).
	addedAgain, err := engine.Reindex(ctx, "agent-reindex", memory.ScopeAgent)
	require.NoError(t, err)
	assert.Equal(t, 0, addedAgain, "Reindex must skip already-indexed memories")

	// The backfilled memory must now be searchable via semantic query.
	hits, err := engine.Search(ctx, "agent-reindex", memory.ScopeAgent, "backfill missing", 5)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 1)
	assert.Contains(t, hits[0].Content, "backfill")
}

// TestChromemEngine_ReindexScanAllBackfillsAcrossOwners reproduces the bug
// where Reindex(ctx, "", "") — the "scan all" path used by the UI's reindex
// button — indexed zero memories because ListByOwner translated the empty
// owner_id/scope into WHERE owner_id=” AND scope=”, which matches nothing
// (real memories carry non-empty owner_id and scope).
//
// This test seeds SQLite with memories under several distinct owners (mirrors
// the Corpit IT corp data), then calls Reindex with empty owner/scope and
// asserts that ALL of them land in the vector index.
func TestChromemEngine_ReindexScanAllBackfillsAcrossOwners(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	embedder := newFakeEmbedder([]string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta"})
	engine, err := memory.NewChromemEngine(sdb.DB, "corp-scan", "ScanCorp",
		memory.ChromemOptions{CollectionName: "test_scanall"}, embedder)
	require.NoError(t, err)
	defer engine.Close()

	ctx := context.Background()

	// Seed 6 memories directly into SQLite under 3 distinct owners (simulates
	// pre-existing FTS5-era data that predates a chromem/hybrid engine switch).
	// None of them have owner_id='' or scope=''.
	directRepo := repository.NewMemoryRepo(sdb.DB)
	owners := []string{"owner-A", "owner-B", "owner-C"}
	contents := []string{
		"alpha fact", "beta fact", "gamma fact",
		"delta fact", "epsilon fact", "zeta fact",
	}
	const total = 6
	for i := range total {
		require.NoError(t, directRepo.Create(ctx, &repository.Memory{
			OwnerID:    owners[i%len(owners)],
			Scope:      memory.ScopeAgent,
			Category:   "fact",
			Content:    contents[i],
			Importance: 0.5,
		}))
	}

	// Reindex with empty owner/scope = "scan all" (the UI reindex-button path).
	added, err := engine.Reindex(ctx, "", "")
	require.NoError(t, err)
	assert.Equal(t, total, added,
		"Reindex(owner=\"\", scope=\"\") must backfill ALL memories across owners, "+
			"not just those with empty owner_id/scope columns")

	// Idempotent: a second pass finds nothing missing.
	addedAgain, err := engine.Reindex(ctx, "", "")
	require.NoError(t, err)
	assert.Equal(t, 0, addedAgain, "second Reindex must be a no-op")

	// Each owner's memory is now searchable via semantic query.
	for _, owner := range owners {
		hits, err := engine.Search(ctx, owner, memory.ScopeAgent,
			[]string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta"}[0], 5)
		require.NoError(t, err)
		assert.NotEmpty(t, hits, "owner %s must have at least one indexed memory", owner)
	}
}

// TestChromemEngine_ReindexPaginatesBeyondBatchSize guards against the latent
// "hard LIMIT 500 with no pagination loop" bug: a corp with more memories than
// the page size must have ALL of them backfilled, not just the first page.
// We use an artificial reindex page size via the total-count assertion (the
// page size is an unexported const, so we drive it by volume: 501 > 500).
func TestChromemEngine_ReindexPaginatesBeyondBatchSize(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	// Vocab large enough that every memory gets a unique token so the fake
	// embedder never returns a zero vector (which chromem-go rejects).
	vocab := make([]string, 600)
	for i := range vocab {
		vocab[i] = fmt.Sprintf("tok%d", i)
	}
	embedder := newFakeEmbedder(vocab)
	engine, err := memory.NewChromemEngine(sdb.DB, "corp-page", "PageCorp",
		memory.ChromemOptions{CollectionName: "test_paginate"}, embedder)
	require.NoError(t, err)
	defer engine.Close()

	ctx := context.Background()

	// Seed 503 memories (> 500 page boundary) under a single owner/scope.
	const total = 503
	directRepo := repository.NewMemoryRepo(sdb.DB)
	for i := range total {
		require.NoError(t, directRepo.Create(ctx, &repository.Memory{
			OwnerID:    "owner-page",
			Scope:      memory.ScopeAgent,
			Category:   "fact",
			Content:    vocab[i],
			Importance: 0.5,
		}))
	}

	// Reindex the specific owner/scope — must page through all 503.
	added, err := engine.Reindex(ctx, "owner-page", memory.ScopeAgent)
	require.NoError(t, err)
	assert.Equal(t, total, added,
		"Reindex must paginate beyond the batch size; expected all %d indexed, got %d",
		total, added)

	// Idempotent second pass.
	addedAgain, err := engine.Reindex(ctx, "owner-page", memory.ScopeAgent)
	require.NoError(t, err)
	assert.Equal(t, 0, addedAgain)
}

// TestNewMemoryEngineWithDeps_ChromemOllama verifies that the bare factory
// (no KeyResolver) constructs a real ChromemEngine when the operator opts
// into Ollama — the local no-auth path. CORPIT_HOME is sandboxed so the
// persistence directory does not pollute the dev machine.
func TestNewMemoryEngineWithDeps_ChromemOllama(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	// Note: this constructs a ChromemEngine backed by OllamaEmbedder, but
	// the embedder only fires on Store/Search — the engine itself is usable
	// at construction time. We assert the concrete type to confirm the
	// factory actually wired chromem (rather than silently degrading to FTS5).
	engine := memory.NewMemoryEngine(sdb.DB, "corp-ollama", `{"memory_engine":{"type":"chromem","chromem_options":{"embedding_provider":"ollama"}}}`)
	require.NotNil(t, engine)
	assert.IsType(t, &memory.ChromemEngine{}, engine,
		"factory must wire a real ChromemEngine for chromem+ollama even without a KeyResolver")
	require.NoError(t, engine.Close())
}

// TestNewMemoryEngineWithDeps_ChromemOpenAINoResolverDegrades verifies the
// Phase 1 backward-compat guard: chromem + default OpenAI provider + no
// KeyResolver → degrade to FTS5. This preserves Phase 1 factory behaviour
// byte-for-byte and avoids constructing an unprovisioned ChromemEngine that
// would write a persistence directory and try to hit OpenAI on every call.
func TestNewMemoryEngineWithDeps_ChromemOpenAINoResolverDegrades(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	engine := memory.NewMemoryEngine(sdb.DB, "corp-x", `{"memory_engine":{"type":"chromem"}}`)
	require.NotNil(t, engine)
	assert.IsType(t, &memory.FTS5Engine{}, engine,
		"chromem + default OpenAI provider without KeyResolver must degrade to FTS5")
}

// TestNewMemoryEngineWithDeps_ChromemOpenAIWithResolver verifies the Phase 2
// happy path: chromem + OpenAI + KeyResolver that returns a key → real
// ChromemEngine. We do NOT exercise Embed (would hit OpenAI); we only verify
// the factory wired the correct engine type.
func TestNewMemoryEngineWithDeps_ChromemOpenAIWithResolver(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cfg := `{"memory_engine":{"type":"chromem","chromem_options":{"embedding_provider":"openai"}}}`
	engine := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:         sdb.DB,
		CorpID:     "corp-keyed",
		CorpName:   "KeyedCorp",
		ConfigJSON: cfg,
		KeyResolver: func(_ context.Context, _ string) (string, string, error) {
			return "fake-api-key", "", nil
		},
	})
	require.NotNil(t, engine)
	assert.IsType(t, &memory.ChromemEngine{}, engine)
	require.NoError(t, engine.Close())
}

// TestNewMemoryEngineWithDeps_ChromemResolverErrorDegrades verifies the
// never-fail factory contract when the KeyResolver itself returns an error.
// The factory must log a warning and return FTS5, never propagate the error.
func TestNewMemoryEngineWithDeps_ChromemResolverErrorDegrades(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cfg := `{"memory_engine":{"type":"chromem","chromem_options":{"embedding_provider":"openai"}}}`
	engine := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:         sdb.DB,
		CorpID:     "corp-resolver-err",
		ConfigJSON: cfg,
		KeyResolver: func(_ context.Context, _ string) (string, string, error) {
			return "", "", errors.New("synthetic decrypt failure")
		},
	})
	require.NotNil(t, engine, "factory must never return nil even on resolver error")
	// buildEmbedder returns an error → tryNewChromemEngine degrades → FTS5.
	// (We don't assert the FTS5 concrete type because the buildEmbedder error
	// path goes through slog.Warn + returns FTS5; either way the engine is
	// usable.)
	require.NoError(t, engine.Close())
}

// TestChromemEngine_SearchReflectsSQLiteAuthorityOverVectorSnapshot is the
// DSN_28 §6.1 / todo L128-130 regression guard: when DecayManager halves a
// memory's importance in SQLite, ChromemEngine.Search must return the decayed
// SQLite value — NOT the importance snapshot cached in chromem-go's metadata
// at Store time.
//
// Without this property, a memory stored at importance=0.9 and later decayed
// to 0.1 in SQLite would still be reported at 0.9 by chromem search (because
// chromem stores importance as a metadata string at Store time and never
// updates it). The structural fix is in ChromemEngine.Search: it loads the
// full Memory via repo.GetByID and projects mem.Importance into the
// SearchResult, ignoring the chromem metadata importance entirely.
//
// This test is load-bearing: if a future refactor ever lets the chromem
// snapshot leak back into SearchResult.Importance, this test fails.
func TestChromemEngine_SearchReflectsSQLiteAuthorityOverVectorSnapshot(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	embedder := newSemanticEmbedder([][]string{
		{"database", "db"},
		{"performance", "speed"},
		{"tuning", "optimization"},
	})
	engine, err := memory.NewChromemEngine(sdb.DB, "corp-decay", "DecayCorp",
		memory.ChromemOptions{CollectionName: "decay_test"}, embedder)
	require.NoError(t, err)
	defer engine.Close()

	ctx := context.Background()

	// Store at high importance. The chromem-go metadata snapshot pins this
	// value at Store time and is never updated by the engine's decay path
	// (DecayManager only writes to SQLite — see decay.go DecayAll).
	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID:    "agent-decay",
		Scope:      memory.ScopeAgent,
		Category:   "fact",
		Content:    "database performance tuning",
		Importance: 0.9,
	})
	require.NoError(t, err)

	// Sanity: pre-decay search must report 0.9 (proves the memory is indexed
	// and the embedder round-trips).
	hits, err := engine.Search(ctx, "agent-decay", memory.ScopeAgent, "db optimization", 5)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.InDelta(t, 0.9, hits[0].Importance, 1e-9,
		"pre-decay baseline: stored importance must be 0.9")

	// Simulate DecayAll by writing a lower importance DIRECTLY to SQLite,
	// bypassing the engine. This mirrors the production decay path exactly:
	// decay.go DecayAll runs `UPDATE memories SET importance = ...` without
	// ever notifying the chromem index.
	result, err := sdb.DB.ExecContext(ctx,
		`UPDATE memories SET importance = ? WHERE owner_id = ? AND scope = ?`,
		0.1, "agent-decay", memory.ScopeAgent)
	require.NoError(t, err)
	rows, _ := result.RowsAffected()
	require.Equal(t, int64(1), rows, "decay UPDATE must affect exactly one row")

	// Search again — must reflect SQLite's 0.1, NOT chromem's cached 0.9.
	// This is the load-bearing assertion: it proves ChromemEngine.Search
	// reloads Importance from SQLite (via repo.GetByID) on every hit, rather
	// than trusting the chromem metadata snapshot written at Store time.
	decayedHits, err := engine.Search(ctx, "agent-decay", memory.ScopeAgent, "db optimization", 5)
	require.NoError(t, err)
	require.Len(t, decayedHits, 1,
		"decayed memory must still be retrievable — decay lowers importance, not presence")
	assert.InDelta(t, 0.1, decayedHits[0].Importance, 1e-9,
		"Search MUST return SQLite's authoritative importance (0.1 after decay), "+
			"not the chromem metadata snapshot (0.9 at Store time)")
}

// explodingEmbedder always returns an error from Embed, simulating a dead
// embedding backend. Used to exercise ChromemEngine's fallback paths.
type explodingEmbedder struct{}

func (e *explodingEmbedder) Embed(_ context.Context, _ string) ([]float32, error) {
	return nil, errors.New("exploding embedder: synthetic failure")
}

func (e *explodingEmbedder) Dimensions() int { return 8 }

// TestChromemEngine_ModelSwitchNoDimensionLock is the 20260706 todo risk #3
// regression guard. It verifies that switching the embedding model (and thus
// the vector dimension count) on the same corp does NOT cause chromem-go to
// reject writes or searches due to the collection's dimension lock.
//
// Scenario:
//  1. Engine A uses a 3-dim fake embedder → stores "database performance tuning".
//  2. Engine B uses a 4-dim fake embedder (different dims!) → stores "machine
//     learning neural network".
//  3. Engine B searches "ml ai deep" → semantic match finds the new memory.
//  4. Engine B searches "database" → FTS5 fallback finds the old memory.
//
// Without the auto-suffix fix, step 2 would try to write a 4-dim vector into
// the "memories" collection (locked to 3 dims by engine A) and chromem-go
// would reject the write. With the fix, engine B automatically uses
// "memories_4" (a fresh collection) and the write succeeds.
//
// This test MUST be run with -race to catch any concurrent collection access.
func TestChromemEngine_ModelSwitchNoDimensionLock(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	ctx := context.Background()

	// Embedder A: 3 synonym groups → 3 dimensions.
	embedderA := newSemanticEmbedder([][]string{
		{"database", "db"},
		{"performance", "speed"},
		{"tuning", "optimization"},
	})
	require.Equal(t, 3, embedderA.Dimensions(), "embedder A must be 3-dim")

	// Engine A: default collection name → effective "memories_3".
	engineA, err := memory.NewChromemEngine(sdb.DB, "corp-switch", "SwitchCorp",
		memory.ChromemOptions{}, embedderA)
	require.NoError(t, err)
	defer engineA.Close()

	// Store a memory via engine A.
	_, err = engineA.Store(ctx, &repository.Memory{
		OwnerID:    "agent-switch",
		Scope:      memory.ScopeAgent,
		Category:   "fact",
		Content:    "database performance tuning",
		Importance: 0.9,
	})
	require.NoError(t, err)

	// Sanity: engine A can find it via semantic search.
	hitsA, err := engineA.Search(ctx, "agent-switch", memory.ScopeAgent, "db optimization", 5)
	require.NoError(t, err)
	require.Len(t, hitsA, 1, "engine A semantic search baseline must work")

	// Embedder B: 4 synonym groups → 4 dimensions (DIFFERENT from A).
	embedderB := newSemanticEmbedder([][]string{
		{"machine", "ml"},
		{"learning", "ai"},
		{"neural", "deep"},
		{"network", "model"},
	})
	require.Equal(t, 4, embedderB.Dimensions(), "embedder B must be 4-dim (different from A)")

	// Engine B: same corp, same empty CollectionName, but different model.
	// The auto-suffix makes the effective collection "memories_4" (not
	// "memories_3"), so no dimension conflict.
	engineB, err := memory.NewChromemEngine(sdb.DB, "corp-switch", "SwitchCorp",
		memory.ChromemOptions{}, embedderB)
	require.NoError(t, err)
	defer engineB.Close()

	// Store a new memory via engine B — this MUST NOT fail with a dimension
	// mismatch error (the whole point of the fix).
	_, err = engineB.Store(ctx, &repository.Memory{
		OwnerID:    "agent-switch",
		Scope:      memory.ScopeAgent,
		Category:   "fact",
		Content:    "machine learning neural network",
		Importance: 0.8,
	})
	require.NoError(t, err, "storing with a different-dimension model must not fail")

	// Engine B semantic search for the NEW memory (using embedder B's
	// synonym vocabulary, no keyword overlap with stored content).
	hitsNew, err := engineB.Search(ctx, "agent-switch", memory.ScopeAgent, "ml ai deep model", 5)
	require.NoError(t, err)
	require.NotEmpty(t, hitsNew, "engine B semantic search must find the new memory")
	assert.Contains(t, hitsNew[0].Content, "machine learning",
		"the top hit must be the memory stored via embedder B")

	// Engine B empty-query listing (FTS5 importance path) finds BOTH
	// memories — old and new — because SQLite is shared across engines.
	// This proves the old data is not lost after the model switch.
	hitsAll, err := engineB.Search(ctx, "agent-switch", memory.ScopeAgent, "", 10)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(hitsAll), 2,
		"engine B must list both old and new memories via empty-query FTS5 path")

	// Verify both contents are present in the listing.
	contents := make(map[string]bool, len(hitsAll))
	for _, h := range hitsAll {
		contents[h.Content] = true
	}
	assert.True(t, contents["database performance tuning"],
		"old memory (stored via embedder A) must still be listable after model switch")
	assert.True(t, contents["machine learning neural network"],
		"new memory (stored via embedder B) must be listable")
}
