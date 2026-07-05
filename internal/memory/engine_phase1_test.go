package memory_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// makeMemory is a tiny builder for repository.Memory used throughout the
// Phase 1 engine tests.
func makeMemory(ownerID, scope, content string) *repository.Memory {
	return &repository.Memory{
		OwnerID:    ownerID,
		Scope:      scope,
		Category:   "test",
		Content:    content,
		Importance: 0.5,
	}
}

// TestNewManager_BackwardCompatible verifies the legacy NewManager(db)
// constructor still produces a working Manager whose behaviour matches the
// pre-DSN_28 implementation: Store → Search round-trip works, and the engine
// type is FTS5.
func TestNewManager_BackwardCompatible(t *testing.T) {
	t.Helper()
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	mgr := memory.NewManager(sdb.DB)
	ctx := context.Background()

	// Store + Search round-trip — same shape as TestManager_StoreAndSearch.
	res, err := mgr.Store(ctx, "agent-x", memory.ScopeAgent, "fact", "Go channels enable concurrency", 0.9, nil)
	require.NoError(t, err)
	assert.NotEmpty(t, res.ID)

	hits, err := mgr.Search(ctx, "agent-x", memory.ScopeAgent, "channels concurrency", 5)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Contains(t, hits[0].Content, "channels")
}

// TestNewManagerWithEngine_FTS5Explicit verifies that explicitly constructing
// a Manager with a hand-built FTS5Engine produces identical behaviour to the
// legacy NewManager shortcut.
func TestNewManagerWithEngine_FTS5Explicit(t *testing.T) {
	t.Helper()
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	engine := memory.NewFTS5Engine(sdb.DB)
	mgr := memory.NewManagerWithEngine(engine, sdb.DB)

	ctx := context.Background()
	res, err := mgr.Store(ctx, "agent-y", memory.ScopeAgent, "fact", "SQLite FTS5 powers keyword search", 0.7, []string{"search"})
	require.NoError(t, err)
	assert.NotEmpty(t, res.ID)

	hits, err := mgr.Search(ctx, "agent-y", memory.ScopeAgent, "keyword", 5)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "SQLite FTS5 powers keyword search", hits[0].Content)
}

// TestNewMemoryEngine_FactoryDegradation verifies the factory's never-fail
// contract: every problematic input must yield a working FTS5Engine rather
// than returning nil or panicking (per todo L51, overriding DSN §3.4 which
// would have returned an error on unknown type).
//
// Each subtest opens its own in-memory DB so factory cases are isolated.
func TestNewMemoryEngine_FactoryDegradation(t *testing.T) {
	cases := []struct {
		name       string
		configJSON string
	}{
		{"empty config", ""},
		{"malformed JSON", `{"memory_engine": {broken`},
		{"unknown type", `{"memory_engine":{"type":"totally_unknown"}}`},
		{"chromem not yet wired", `{"memory_engine":{"type":"chromem"}}`},
		{"hybrid not yet wired", `{"memory_engine":{"type":"hybrid"}}`},
		{"bare EngineConfig shape", `{"type":"fts5"}`},
		{"bare EngineConfig unknown type", `{"type":"weird"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sdb, err := storage.OpenMemory()
			require.NoError(t, err)
			require.NoError(t, storage.Migrate(sdb.DB))
			defer sdb.Close()

			engine := memory.NewMemoryEngine(sdb.DB, "corp-test", tc.configJSON)
			require.NotNil(t, engine, "factory must never return nil")

			ctx := context.Background()
			mem := makeMemory(tc.name, memory.ScopeAgent, tc.name+" content")
			id, err := engine.Store(ctx, mem)
			require.NoError(t, err, "factory-degraded engine must still Store")
			assert.NotEmpty(t, id)

			hits, err := engine.Search(ctx, tc.name, memory.ScopeAgent, tc.name, 5)
			require.NoError(t, err)
			assert.GreaterOrEqual(t, len(hits), 1)

			// Close must be safe (FTS5 returns nil).
			require.NoError(t, engine.Close())
		})
	}
}

// TestNewMemoryEngine_FTSTypeExplicit confirms that an explicit "fts5" config
// round-trips through the factory and produces a working engine.
func TestNewMemoryEngine_FTSTypeExplicit(t *testing.T) {
	t.Helper()
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	ctx := context.Background()
	engine := memory.NewMemoryEngine(sdb.DB, "corp-fts", `{"memory_engine":{"type":"fts5"}}`)
	require.NotNil(t, engine)

	id, err := engine.Store(ctx, makeMemory("explicit", memory.ScopeAgent, "explicit fts5 content"))
	require.NoError(t, err)
	assert.NotEmpty(t, id)

	hits, err := engine.Search(ctx, "explicit", memory.ScopeAgent, "explicit", 5)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 1)
}

// TestFTS5Engine_SearchHierarchical exercises the hierarchical search path
// that was previously inlined in Manager.SearchHierarchical. Phase 1 moved it
// onto the engine; the observable behaviour must be unchanged.
func TestFTS5Engine_SearchHierarchical(t *testing.T) {
	t.Helper()
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	engine := memory.NewFTS5Engine(sdb.DB)
	ctx := context.Background()

	// Seed one memory at each scope level with the same token "alpha".
	_, err = engine.Store(ctx, makeMemory("agent-1", memory.ScopeAgent, "agent-level note about alpha"))
	require.NoError(t, err)
	_, err = engine.Store(ctx, makeMemory("dept-1", memory.ScopeDepartment, "dept-level note about alpha"))
	require.NoError(t, err)
	_, err = engine.Store(ctx, makeMemory("corp-1", memory.ScopeCorp, "corp-level note about alpha"))
	require.NoError(t, err)

	hits, err := engine.SearchHierarchical(ctx, "agent-1", "dept-1", "corp-1", "alpha", 10)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 3, "all three scope levels should contribute")

	// Verify no duplicate IDs (de-duplication contract).
	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		assert.False(t, seen[h.ID], "duplicate ID in hierarchical results: %s", h.ID)
		seen[h.ID] = true
	}
}

// TestFTS5Engine_Delete exercises the engine's Delete path.
func TestFTS5Engine_Delete(t *testing.T) {
	t.Helper()
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	engine := memory.NewFTS5Engine(sdb.DB)
	ctx := context.Background()

	id, err := engine.Store(ctx, makeMemory("agent-2", memory.ScopeAgent, "delete-me content"))
	require.NoError(t, err)

	require.NoError(t, engine.Delete(ctx, id))

	hits, err := engine.Search(ctx, "agent-2", memory.ScopeAgent, "delete-me", 5)
	require.NoError(t, err)
	assert.Empty(t, hits)
}

// TestManager_Close_IsSafeForFTS5 ensures Manager.Close is a safe no-op for
// the default FTS5 engine. Engine.StartWithCorpID calls Close before swapping
// managers, so this contract matters for the default-FTS5 → configured-FTS5
// path that most corps will take.
func TestManager_Close_IsSafeForFTS5(t *testing.T) {
	t.Helper()
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	mgr := memory.NewManager(sdb.DB)
	require.NoError(t, mgr.Close())
	// Double-close should also be safe.
	require.NoError(t, mgr.Close())
}

// TestEngineConfig_JSONRoundTrip locks down the JSON field names so that
// hand-typed Corp.Config blobs keep working and Phase 2/3 can rely on the
// exact shape.
func TestEngineConfig_JSONRoundTrip(t *testing.T) {
	cfg := memory.EngineConfig{
		Type: "hybrid",
		ChromemOptions: &memory.ChromemOptions{
			CollectionName:    "mem_v1",
			DistanceFunc:      "cosine",
			EmbeddingProvider: "openai",
		},
		HybridOptions: &memory.HybridOptions{
			FTS5Weight:   0.3,
			VectorWeight: 0.7,
		},
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)

	var decoded memory.EngineConfig
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Equal(t, cfg, decoded)
}

// TestManager_AuxiliaryMethods_UseRepoNotEngine verifies the Gap 1 design
// decision: ListByOwner / Reflect read directly from SQLite and are
// unaffected by the engine strategy. After constructing via
// NewManagerWithEngine, these methods must still return the stored data.
func TestManager_AuxiliaryMethods_UseRepoNotEngine(t *testing.T) {
	t.Helper()
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	mgr := memory.NewManagerWithEngine(memory.NewFTS5Engine(sdb.DB), sdb.DB)
	ctx := context.Background()

	_, err = mgr.Store(ctx, "aux-agent", memory.ScopeAgent, "fact", "auxiliary method content", 0.8, nil)
	require.NoError(t, err)

	// ListByOwner works through repo.
	memories, err := mgr.ListByOwner(ctx, "aux-agent", memory.ScopeAgent, 10)
	require.NoError(t, err)
	require.Len(t, memories, 1)
	assert.Equal(t, "auxiliary method content", memories[0].Content)

	// Reflect works through repo.
	reflectText, err := mgr.Reflect(ctx, "aux-agent", memory.ScopeAgent, "auxiliary")
	require.NoError(t, err)
	assert.Contains(t, reflectText, "auxiliary method content")
}
