package engine

// DSN_38 erratum (2026-10-15): legacy memory-engine segments (fts5/chromem/
// hybrid) auto-heal to LadyM at startup instead of aborting. These tests pin
// the mapping (chromem vector options → LadyM analogs) and the boundary
// (unknown types keep the factory fail-fast).

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHealLegacyMemoryEngine_MapsChromemVectorOptions(t *testing.T) {
	// The exact legacy shape found in the wild (pre-DSN_38 corp DB).
	legacy := `{"memory_engine":{"type":"hybrid",` +
		`"chromem_options":{"embedding_provider":"ollama","embedding_model":"qwen3-embedding:0.6b",` +
		`"embedding_base_url":"http://localhost:11434"},` +
		`"hybrid_options":{"fts5_weight":0.3}}}`

	healed, changed := healLegacyMemoryEngine(legacy)
	require.True(t, changed)
	assert.Equal(t, "ladym", healed.Type)
	require.NotNil(t, healed.LadyMOptions)
	assert.Equal(t, "ollama", healed.LadyMOptions.Embedding)
	assert.Equal(t, "qwen3-embedding:0.6b", healed.LadyMOptions.EmbeddingModel)
	assert.Equal(t, "http://localhost:11434", healed.LadyMOptions.EmbeddingBaseURL)
}

func TestHealLegacyMemoryEngine_BareFormAndDefaults(t *testing.T) {
	// Bare (unwrapped) EngineConfig JSON carries chromem_options at the top
	// level — the heal must find them there too.
	bare := `{"type":"chromem","chromem_options":{"embedding_provider":"openai",` +
		`"embedding_model":"text-embedding-3-small"}}`
	healed, changed := healLegacyMemoryEngine(bare)
	require.True(t, changed)
	assert.Equal(t, "ladym", healed.Type)
	require.NotNil(t, healed.LadyMOptions)
	assert.Equal(t, "openai", healed.LadyMOptions.Embedding)

	// fts5 has no vector options — heals to LadyM defaults.
	healed, changed = healLegacyMemoryEngine(`{"memory_engine":{"type":"fts5"}}`)
	require.True(t, changed)
	assert.Equal(t, "ladym", healed.Type)
	assert.Nil(t, healed.LadyMOptions)
}

func TestHealLegacyMemoryEngine_LeavesKnownAndUnknownAlone(t *testing.T) {
	_, changed := healLegacyMemoryEngine("")
	assert.False(t, changed)

	_, changed = healLegacyMemoryEngine(`{"memory_engine":{"type":"ladym"}}`)
	assert.False(t, changed)

	// Unknown types are NOT healed — the factory's fail-fast stays
	// authoritative for genuine config corruption.
	_, changed = healLegacyMemoryEngine(`{"memory_engine":{"type":"bogus"}}`)
	assert.False(t, changed)

	// Unparsable JSON is not healed either.
	_, changed = healLegacyMemoryEngine("not json")
	assert.False(t, changed)
}

func TestReloadMemoryEngine_AutoHealsLegacyAndFailsFastOnUnknown(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })
	t.Setenv("CORPIT_HOME", t.TempDir())

	cfg := &config.Config{
		Storage: config.StorageConfig{DBPath: ":memory:", WorkspaceDir: config.CorpsDir()},
	}
	eng := NewEngine(cfg, db.DB, db.DB)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)

	// fts5 segment (offline-safe: heals to LadyM hashing defaults).
	legacy, err := eng.CorpManager.CreateCorp(ctx, "HealCorp", "m")
	require.NoError(t, err)
	legacy.Config = `{"memory_engine":{"type":"fts5"}}`
	require.NoError(t, corpRepo.Update(ctx, legacy))

	require.NoError(t, eng.ReloadMemoryEngine(ctx, legacy.ID))

	// Segment rewritten → the heal happens exactly once (second reload is a
	// plain ladym load, and the config is stable).
	cfgAfter, err := eng.CorpManager.GetCorpMemoryEngine(ctx, legacy.ID)
	require.NoError(t, err)
	assert.Equal(t, "ladym", cfgAfter.Type)
	require.NoError(t, eng.ReloadMemoryEngine(ctx, legacy.ID))

	// Unknown type keeps the actionable fail-fast.
	bogus, err := eng.CorpManager.CreateCorp(ctx, "BogusCorp", "m")
	require.NoError(t, err)
	bogus.Config = `{"memory_engine":{"type":"bogus"}}`
	require.NoError(t, corpRepo.Update(ctx, bogus))

	err = eng.ReloadMemoryEngine(ctx, bogus.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `memory engine type "bogus" no longer exists`)
}
