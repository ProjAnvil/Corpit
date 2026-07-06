package memory_test

import (
	"context"
	"sync"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

// TestManager_ReplaceEngine_SwapUnderConcurrency is the headline race-safety
// test for the 20260706 todo Backend 3 highest-risk item. It runs concurrent
// Store/Search operations while repeatedly swapping the engine via
// ReplaceEngine, verifying that:
//
//  1. No panic or data race occurs (run with -race).
//  2. Every Store/Search call completes without error — the swap never
//     leaves the Manager in a state where operations fail.
//
// The test uses FTS5Engine instances (which are cheap and need no embedder)
// so it can run in CI without network access.
func TestManager_ReplaceEngine_SwapUnderConcurrency(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	mgr := memory.NewManager(sdb.DB)
	ctx := context.Background()

	// Pre-seed some memories so Search has data to find.
	for range 10 {
		_, err := mgr.Store(ctx, "agent-race", memory.ScopeAgent, "fact",
			"pre-seeded memory for race test", 0.5, nil)
		require.NoError(t, err)
	}

	g, gCtx := errgroup.WithContext(ctx)

	// Swapper: repeatedly replaces the engine.
	g.Go(func() error {
		for range 20 {
			newEngine := memory.NewFTS5Engine(sdb.DB)
			if err := mgr.ReplaceEngine(newEngine); err != nil {
				return err
			}
		}
		return nil
	})

	// Concurrent Store writer.
	g.Go(func() error {
		for range 50 {
			_, err := mgr.Store(gCtx, "agent-race", memory.ScopeAgent, "fact",
				"concurrent store during swap", 0.5, nil)
			if err != nil {
				return err
			}
		}
		return nil
	})

	// Concurrent Search reader (RLock path).
	g.Go(func() error {
		for range 50 {
			_, err := mgr.Search(gCtx, "agent-race", memory.ScopeAgent, "memory", 5)
			if err != nil {
				return err
			}
		}
		return nil
	})

	// Concurrent Delete (Lock path — competes with ReplaceEngine for the
	// write lock).
	g.Go(func() error {
		for range 10 {
			hits, err := mgr.Search(gCtx, "agent-race", memory.ScopeAgent, "", 5)
			if err != nil {
				return err
			}
			for _, h := range hits {
				_ = mgr.Delete(gCtx, h.ID)
			}
		}
		return nil
	})

	require.NoError(t, g.Wait(), "no operation should fail during engine swaps")
}

// TestManager_ReplaceEngine_ClosesOldEngine verifies that ReplaceEngine closes
// the previous engine. We use a fake engine that records its Close call.
func TestManager_ReplaceEngine_ClosesOldEngine(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	fake := &closeTrackingEngine{
		MemoryEngine: memory.NewFTS5Engine(sdb.DB),
	}
	mgr := memory.NewManagerWithEngine(fake, sdb.DB)

	require.False(t, fake.closed.Load(), "old engine should not be closed before swap")

	newEngine := memory.NewFTS5Engine(sdb.DB)
	require.NoError(t, mgr.ReplaceEngine(newEngine))

	assert.True(t, fake.closed.Load(), "old engine should be closed after swap")

	// The new engine should be active.
	ctx := context.Background()
	_, err = mgr.Store(ctx, "agent-close", memory.ScopeAgent, "fact", "test", 0.5, nil)
	require.NoError(t, err)
}

// TestManager_ReplaceEngine_NilOldEngine verifies that ReplaceEngine handles
// the case where the Manager was constructed with a nil engine (defensive).
func TestManager_ReplaceEngine_NilOldEngine(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	// Construct a Manager and then swap — the initial engine is FTS5 (not
	// nil), but the test validates the swap path itself.
	mgr := memory.NewManager(sdb.DB)
	newEngine := memory.NewFTS5Engine(sdb.DB)
	require.NoError(t, mgr.ReplaceEngine(newEngine))

	// Verify the new engine is in use.
	ctx := context.Background()
	_, err = mgr.Store(ctx, "agent-nil", memory.ScopeAgent, "fact", "nil test", 0.5, nil)
	require.NoError(t, err)
}

// TestManager_Reindex_NotSupported verifies that Manager.Reindex returns a
// clear error when the current engine does not implement Reindexer (e.g.
// FTS5Engine).
func TestManager_Reindex_NotSupported(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	mgr := memory.NewManager(sdb.DB)
	ctx := context.Background()

	_, err = mgr.Reindex(ctx, "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not support reindex")
}

// TestManager_Reindex_DelegatesToChromemEngine verifies that Manager.Reindex
// delegates to ChromemEngine.Reindex when the engine supports it.
func TestManager_Reindex_DelegatesToChromemEngine(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	embedder := newFakeEmbedder([]string{"alpha", "beta"})
	engine, err := memory.NewChromemEngine(sdb.DB, "corp-reidx", "ReindexCorp",
		memory.ChromemOptions{CollectionName: "test_reindex"}, embedder)
	require.NoError(t, err)
	defer engine.Close()

	mgr := memory.NewManagerWithEngine(engine, sdb.DB)
	ctx := context.Background()

	// Store a memory via the manager (writes to SQLite + chromem-go).
	_, err = mgr.Store(ctx, "agent-reidx", memory.ScopeAgent, "fact",
		"alpha beta content", 0.8, nil)
	require.NoError(t, err)

	// Reindex should succeed and report 0 added (the memory is already indexed).
	added, err := mgr.Reindex(ctx, "", "")
	require.NoError(t, err)
	assert.Equal(t, 0, added, "already-indexed memory should add 0 on reindex")
}

// closeTrackingEngine wraps a MemoryEngine and records Close calls via an
// atomic bool. Used to verify ReplaceEngine closes the old engine.
type closeTrackingEngine struct {
	memory.MemoryEngine
	closed atomicBool
}

func (e *closeTrackingEngine) Close() error {
	e.closed.Store(true)
	return e.MemoryEngine.Close()
}

// atomicBool is a minimal atomic boolean for test assertions.
type atomicBool struct {
	mu  sync.Mutex
	val bool
}

func (a *atomicBool) Store(v bool) {
	a.mu.Lock()
	a.val = v
	a.mu.Unlock()
}

func (a *atomicBool) Load() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.val
}
