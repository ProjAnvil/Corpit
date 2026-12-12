package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

// TestEngine_ReloadMemoryEngine_SwapUnderConcurrency is the engine-level race
// safety test for the 20260706 todo Backend 3 highest-risk item. It exercises
// the full Engine.ReloadMemoryEngine path while concurrent goroutines call
// MemoryManager.Store/Search.
//
// Unlike the memory-package-level race test, this one goes through the real
// Engine.ReloadMemoryEngine → Manager.ReplaceEngine path and verifies no
// data race or panic at the engine layer.
//
// Run with: go test -race ./internal/engine/ -run TestEngine_ReloadMemoryEngine_SwapUnderConcurrency
func TestEngine_ReloadMemoryEngine_SwapUnderConcurrency(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())

	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	ctx := context.Background()

	// Create a corp (LadyM defaults — hashing embedding, no config needed).
	corp, err := eng.CorpManager.CreateCorp(ctx, "race-corp", "race test")
	require.NoError(t, err)

	// Boot the engine's memory manager for this corp.
	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))

	// Pre-seed memories.
	for i := range 5 {
		_, err := eng.MemoryManager.Store(ctx, "agent-race", memory.ScopeAgent,
			"fact", fmt.Sprintf("seeded memory %d", i), 0.5, nil)
		require.NoError(t, err)
	}

	g, gCtx := errgroup.WithContext(ctx)

	// Reloader: repeatedly calls ReloadMemoryEngine.
	g.Go(func() error {
		for range 10 {
			if err := eng.ReloadMemoryEngine(gCtx, corp.ID); err != nil {
				return err
			}
		}
		return nil
	})

	// Concurrent Store writer.
	g.Go(func() error {
		for i := range 30 {
			_, err := eng.MemoryManager.Store(gCtx, "agent-race", memory.ScopeAgent,
				"fact", fmt.Sprintf("concurrent store %d", i), 0.5, nil)
			if err != nil {
				return err
			}
		}
		return nil
	})

	// Concurrent Search reader.
	g.Go(func() error {
		for range 30 {
			_, err := eng.MemoryManager.Search(gCtx, "agent-race", memory.ScopeAgent,
				"memory", 5)
			if err != nil {
				return err
			}
		}
		return nil
	})

	require.NoError(t, g.Wait(), "no operation should fail during engine reloads")
}

// TestEngine_ReloadMemoryEngine_PersistsAndRebuilds verifies the full PATCH
// flow: update config → reload → new engine type is active.
func TestEngine_ReloadMemoryEngine_PersistsAndRebuilds(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())

	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	ctx := context.Background()

	// Create a corp with default (no engine config).
	corp, err := eng.CorpManager.CreateCorp(ctx, "reload-corp", "reload test")
	require.NoError(t, err)
	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))

	// Verify initial engine is LadyM and working.
	_, err = eng.MemoryManager.Store(ctx, "agent", memory.ScopeAgent,
		"fact", "initial ladym memory", 0.8, nil)
	require.NoError(t, err)
	hits, err := eng.MemoryManager.Search(ctx, "agent", memory.ScopeAgent, "initial", 5)
	require.NoError(t, err)
	require.NotEmpty(t, hits)

	// Update config to explicit LadyM options (simulates PATCH).
	ladymCfg := &memory.EngineConfig{
		Type:         string(memory.EngineTypeLadyM),
		LadyMOptions: &memory.LadyMOptions{},
	}
	require.NoError(t, eng.CorpManager.UpdateCorpMemoryEngine(ctx, corp.ID, ladymCfg))

	// Reload the engine.
	require.NoError(t, eng.ReloadMemoryEngine(ctx, corp.ID))

	// Verify the corp's Config was persisted.
	updated, err := eng.CorpManager.GetCorp(ctx, corp.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, updated.Config)

	var persisted struct {
		MemoryEngine *memory.EngineConfig `json:"memory_engine"`
	}
	require.NoError(t, json.Unmarshal([]byte(updated.Config), &persisted))
	require.NotNil(t, persisted.MemoryEngine)
	assert.Equal(t, string(memory.EngineTypeLadyM), persisted.MemoryEngine.Type)

	// Store + Search should still work after reload.
	_, err = eng.MemoryManager.Store(ctx, "agent", memory.ScopeAgent,
		"fact", "post-reload memory gamma", 0.7, nil)
	require.NoError(t, err)

	hits, err = eng.MemoryManager.Search(ctx, "agent", memory.ScopeAgent, "gamma", 5)
	require.NoError(t, err)
	require.NotEmpty(t, hits)
}

// TestEngine_StartReindex_FailFastOnNilEngine verifies that reindex on a
// Manager without an engine (nil placeholder — engine not attached) completes
// the job with a failed status.
func TestEngine_StartReindex_FailFastOnNilEngine(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())

	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	ctx := context.Background()

	// No StartWithCorpID — the Manager keeps its nil placeholder engine, which
	// does not implement Reindexer.
	status := eng.StartReindex(ctx, "", "")
	assert.Equal(t, "running", status.Status)

	// Wait for the background goroutine to finish.
	require.Eventually(t, func() bool {
		s := eng.GetReindexStatus()
		return s != nil && s.Status != "running"
	}, 5*time.Second, 50*time.Millisecond, "reindex job should complete")

	final := eng.GetReindexStatus()
	require.NotNil(t, final)
	assert.Equal(t, "failed", final.Status)
	assert.Contains(t, final.Error, "does not support reindex")
}

// TestEngine_StartReindex_DuplicateReturnsExisting verifies that calling
// StartReindex while a job is running returns the existing job's status
// instead of starting a duplicate.
func TestEngine_StartReindex_DuplicateReturnsExisting(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())

	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	// Manually inject a slow engine that blocks on Reindex to keep the job
	// in "running" state for the duration of the test. The embedded
	// MemoryEngine interface is nil — only Reindex is ever called on it.
	slow := &slowReindexEngine{
		MemoryEngine: nil,
		block:        make(chan struct{}),
	}
	eng.MemoryManager = memory.NewManagerWithEngine(slow, db.DB)

	ctx := context.Background()

	// Start the first reindex.
	status1 := eng.StartReindex(ctx, "", "")
	assert.Equal(t, "running", status1.Status)

	// Start a second reindex while the first is running.
	status2 := eng.StartReindex(ctx, "", "")
	assert.Equal(t, "running", status2.Status)

	// Both should refer to the same job (same StartedAt).
	assert.Equal(t, status1.StartedAt, status2.StartedAt,
		"duplicate StartReindex should return the existing job")

	// Unblock the slow engine to let the goroutine finish.
	close(slow.block)

	require.Eventually(t, func() bool {
		s := eng.GetReindexStatus()
		return s != nil && s.Status != "running"
	}, 5*time.Second, 50*time.Millisecond)
}

// slowReindexEngine wraps a MemoryEngine and blocks on Reindex until the
// block channel is closed. Used to test the duplicate-reindex guard.
type slowReindexEngine struct {
	memory.MemoryEngine
	block chan struct{}
	done  atomic.Bool
}

func (e *slowReindexEngine) Reindex(_ context.Context, _, _ string) (int, error) {
	<-e.block
	e.done.Store(true)
	return 0, nil
}
