package engine_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCreateCorp_BackwardCompatible_NoConfig verifies the legacy CreateCorp
// signature still works and produces a corp with an empty Config string (so
// the factory will later pick the default FTS5 engine).
func TestCreateCorp_BackwardCompatible_NoConfig(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	corp, err := cm.CreateCorp(ctx, "Acme Corp", "World domination")
	require.NoError(t, err)
	assert.NotEmpty(t, corp.ID)
	assert.Equal(t, "Acme Corp", corp.Name)
	assert.Empty(t, corp.Config, "CreateCorp must leave Config empty (factory later defaults to FTS5)")
}

// TestCreateCorpWithEngine_NilConfigEquivalentToCreateCorp verifies the
// DSN §4.3 contract: CreateCorp(name, mission) and
// CreateCorpWithEngine(name, mission, nil) are behaviourally identical.
func TestCreateCorpWithEngine_NilConfigEquivalentToCreateCorp(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	c1, err := cm.CreateCorp(ctx, "Corp A", "mission a")
	require.NoError(t, err)

	c2, err := cm.CreateCorpWithEngine(ctx, "Corp B", "mission b", nil)
	require.NoError(t, err)

	// Both corps must have an empty Config (the canonical "use default FTS5"
	// signal consumed by memory.NewMemoryEngine).
	assert.Empty(t, c1.Config)
	assert.Empty(t, c2.Config)
	assert.NotEqual(t, c1.ID, c2.ID)

	// Verify both rows are persisted as expected.
	corps, err := cm.ListCorps(ctx)
	require.NoError(t, err)
	assert.Len(t, corps, 2)
}

// TestCreateCorpWithEngine_FTS5ConfigWritten verifies that passing a
// non-nil EngineConfig results in a properly-shaped JSON blob stored in
// Corp.Config. This is the contract that StartWithCorpID later consumes.
func TestCreateCorpWithEngine_FTS5ConfigWritten(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	cfg := &memory.EngineConfig{Type: "fts5"}
	corp, err := cm.CreateCorpWithEngine(ctx, "Configured Corp", "mission", cfg)
	require.NoError(t, err)
	assert.NotEmpty(t, corp.Config, "Corp.Config must be non-empty when engineConfig is provided")

	// The JSON shape must be the canonical wrapped form consumed by the
	// factory: {"memory_engine": { ... }}.
	var wrapper struct {
		MemoryEngine memory.EngineConfig `json:"memory_engine"`
	}
	require.NoError(t, json.Unmarshal([]byte(corp.Config), &wrapper))
	assert.Equal(t, "fts5", wrapper.MemoryEngine.Type)

	// Verify the persisted row round-trips through GetCorp.
	loaded, err := cm.GetCorp(ctx, corp.ID)
	require.NoError(t, err)
	assert.Equal(t, corp.Config, loaded.Config)
}

// TestCreateCorpWithEngine_ChromemConfigWritten verifies that a Phase 2-style
// chromem config persists correctly. Phase 1 only stores the config; the
// factory degrades to FTS5 at runtime. This test locks the wire format so
// Phase 2 wiring does not need to change CreateCorpWithEngine.
func TestCreateCorpWithEngine_ChromemConfigWritten(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	cfg := &memory.EngineConfig{
		Type: "chromem",
		ChromemOptions: &memory.ChromemOptions{
			CollectionName:    "corp_memories",
			DistanceFunc:      "cosine",
			EmbeddingProvider: "openai",
		},
	}
	corp, err := cm.CreateCorpWithEngine(ctx, "Vector Corp", "vectors", cfg)
	require.NoError(t, err)

	var wrapper struct {
		MemoryEngine memory.EngineConfig `json:"memory_engine"`
	}
	require.NoError(t, json.Unmarshal([]byte(corp.Config), &wrapper))
	assert.Equal(t, "chromem", wrapper.MemoryEngine.Type)
	require.NotNil(t, wrapper.MemoryEngine.ChromemOptions)
	assert.Equal(t, "corp_memories", wrapper.MemoryEngine.ChromemOptions.CollectionName)
	assert.Equal(t, "cosine", wrapper.MemoryEngine.ChromemOptions.DistanceFunc)
	assert.Equal(t, "openai", wrapper.MemoryEngine.ChromemOptions.EmbeddingProvider)

	// Sanity check: the factory currently degrades to FTS5 (Phase 1), but
	// does not return nil. This confirms the corp can still boot even with
	// a future-typed config.
	engine := memory.NewMemoryEngine(sdb.DB, corp.ID, corp.Config)
	require.NotNil(t, engine)
	require.NoError(t, engine.Close())
}

// TestCreateCorpWithEngine_HybridConfigWritten verifies that a Phase 3-style
// hybrid config persists correctly (round-trip).
func TestCreateCorpWithEngine_HybridConfigWritten(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	cfg := &memory.EngineConfig{
		Type: "hybrid",
		HybridOptions: &memory.HybridOptions{
			FTS5Weight:   0.4,
			VectorWeight: 0.6,
		},
	}
	corp, err := cm.CreateCorpWithEngine(ctx, "Hybrid Corp", "hybrid", cfg)
	require.NoError(t, err)

	var wrapper struct {
		MemoryEngine memory.EngineConfig `json:"memory_engine"`
	}
	require.NoError(t, json.Unmarshal([]byte(corp.Config), &wrapper))
	assert.Equal(t, "hybrid", wrapper.MemoryEngine.Type)
	require.NotNil(t, wrapper.MemoryEngine.HybridOptions)
	assert.InDelta(t, 0.4, wrapper.MemoryEngine.HybridOptions.FTS5Weight, 1e-9)
	assert.InDelta(t, 0.6, wrapper.MemoryEngine.HybridOptions.VectorWeight, 1e-9)
}
