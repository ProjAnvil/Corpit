package memory_test

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

// newSwapLadyMEngine builds a LadyM engine sharing one SQLite file across
// swaps (WAL allows the brief overlap while the manager lock serializes
// access). Used by the swap tests.
func newSwapLadyMEngine(t *testing.T, sdb *storage.DB, path string) memory.MemoryEngine {
	t.Helper()
	engine, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:        sdb.DB,
		CorpID:    "corp-swap",
		CorpName:  "corp-swap",
		ConfigJSON: `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.ToSlash(path) + `"}}}`,
	})
	require.NoError(t, err)
	return engine
}

// TestManager_ReplaceEngine_SwapUnderConcurrency is the headline race-safety
// test: it runs concurrent Store/Search/Delete operations while repeatedly
// swapping the engine via ReplaceEngine, verifying that:
//
//  1. No panic or data race occurs (run with -race).
//  2. Every Store/Search call completes without error — the swap never
//     leaves the Manager in a state where operations fail.
//
// LadyM engines share one SQLite file (WAL mode) so the swap path exercises
// real engine teardown/construction, offline via the hashing embedder.
func TestManager_ReplaceEngine_SwapUnderConcurrency(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	dbPath := filepath.Join(t.TempDir(), "swap-ladym.db")
	mgr := memory.NewManagerWithEngine(newSwapLadyMEngine(t, sdb, dbPath), sdb.DB)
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
			newEngine := newSwapLadyMEngine(t, sdb, dbPath)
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

	dbPath := filepath.Join(t.TempDir(), "close-ladym.db")
	fake := &closeTrackingEngine{
		MemoryEngine: newSwapLadyMEngine(t, sdb, dbPath),
	}
	mgr := memory.NewManagerWithEngine(fake, sdb.DB)

	require.False(t, fake.closed.Load(), "old engine should not be closed before swap")

	newEngine := newSwapLadyMEngine(t, sdb, dbPath)
	require.NoError(t, mgr.ReplaceEngine(newEngine))

	assert.True(t, fake.closed.Load(), "old engine should be closed after swap")

	// The new engine should be active.
	ctx := context.Background()
	_, err = mgr.Store(ctx, "agent-close", memory.ScopeAgent, "fact", "test content zeta", 0.5, nil)
	require.NoError(t, err)
}

// TestManager_ReplaceEngine_FromNilEngine verifies the boot path: NewManager
// starts with a nil engine (DSN_38 placeholder semantics) and the first
// ReplaceEngine attaches the real one without touching the nil old engine.
func TestManager_ReplaceEngine_FromNilEngine(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	mgr := memory.NewManager(sdb.DB)

	// Engine-backed operations are rejected before the engine is attached.
	_, err = mgr.Store(context.Background(), "agent-nil", memory.ScopeAgent, "fact", "too early", 0.5, nil)
	require.Error(t, err, "Store must fail before an engine is attached")
	assert.Contains(t, err.Error(), "not initialized")

	newEngine := newSwapLadyMEngine(t, sdb, filepath.Join(t.TempDir(), "nil-ladym.db"))
	require.NoError(t, mgr.ReplaceEngine(newEngine))

	// Verify the new engine is in use.
	ctx := context.Background()
	_, err = mgr.Store(ctx, "agent-nil", memory.ScopeAgent, "fact", "nil test theta", 0.5, nil)
	require.NoError(t, err)
}

// TestManager_Reindex_NotSupported verifies that Manager.Reindex returns a
// clear error when the current engine does not implement Reindexer (nil
// placeholder engine).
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

// TestManager_Reindex_DelegatesToLadyMEngine verifies that Manager.Reindex
// delegates to LadyMEngine.Reindex.
func TestManager_Reindex_DelegatesToLadyMEngine(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	mgr := newTestManager(t, sdb, "corp-mgr-reidx")
	ctx := context.Background()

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
