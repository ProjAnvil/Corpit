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
// the factory will later pick LadyM defaults).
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
	assert.Empty(t, corp.Config, "CreateCorp must leave Config empty (factory later defaults to LadyM)")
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

	// Both corps must have an empty Config (the canonical "LadyM defaults"
	// signal consumed by memory.NewMemoryEngineWithDeps).
	assert.Empty(t, c1.Config)
	assert.Empty(t, c2.Config)
	assert.NotEqual(t, c1.ID, c2.ID)

	// Verify both rows are persisted as expected.
	corps, err := cm.ListCorps(ctx)
	require.NoError(t, err)
	assert.Len(t, corps, 2)
}

// TestCreateCorpWithEngine_LadyMConfigWritten verifies that passing a
// non-nil EngineConfig results in a properly-shaped JSON blob stored in
// Corp.Config. This is the contract that StartWithCorpID later consumes.
func TestCreateCorpWithEngine_LadyMConfigWritten(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	cfg := &memory.EngineConfig{Type: string(memory.EngineTypeLadyM)}
	corp, err := cm.CreateCorpWithEngine(ctx, "Configured Corp", "mission", cfg)
	require.NoError(t, err)
	assert.NotEmpty(t, corp.Config, "Corp.Config must be non-empty when engineConfig is provided")

	// The JSON shape must be the canonical wrapped form consumed by the
	// factory: {"memory_engine": { ... }}.
	var wrapper struct {
		MemoryEngine memory.EngineConfig `json:"memory_engine"`
	}
	require.NoError(t, json.Unmarshal([]byte(corp.Config), &wrapper))
	assert.Equal(t, string(memory.EngineTypeLadyM), wrapper.MemoryEngine.Type)

	// Verify the persisted row round-trips through GetCorp.
	loaded, err := cm.GetCorp(ctx, corp.ID)
	require.NoError(t, err)
	assert.Equal(t, corp.Config, loaded.Config)
}

// TestCreateCorpWithEngine_LadyMOptionsWritten verifies that LadyMOptions
// sub-fields (embedding provider/model/base_url) persist and round-trip —
// the wire format the frontend settings page relies on.
func TestCreateCorpWithEngine_LadyMOptionsWritten(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	cfg := &memory.EngineConfig{
		Type: string(memory.EngineTypeLadyM),
		LadyMOptions: &memory.LadyMOptions{
			Embedding:        "ollama",
			EmbeddingModel:   "nomic-embed-text",
			EmbeddingBaseURL: "http://localhost:11434",
		},
	}
	corp, err := cm.CreateCorpWithEngine(ctx, "Vector Corp", "vectors", cfg)
	require.NoError(t, err)

	var wrapper struct {
		MemoryEngine memory.EngineConfig `json:"memory_engine"`
	}
	require.NoError(t, json.Unmarshal([]byte(corp.Config), &wrapper))
	assert.Equal(t, string(memory.EngineTypeLadyM), wrapper.MemoryEngine.Type)
	require.NotNil(t, wrapper.MemoryEngine.LadyMOptions)
	assert.Equal(t, "ollama", wrapper.MemoryEngine.LadyMOptions.Embedding)
	assert.Equal(t, "nomic-embed-text", wrapper.MemoryEngine.LadyMOptions.EmbeddingModel)
	assert.Equal(t, "http://localhost:11434", wrapper.MemoryEngine.LadyMOptions.EmbeddingBaseURL)
}
