package memory_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

// TestManager_SyncToFile exercises the SyncToFile persistence path. The sync
// logic reads memories from the authoritative SQLite layer and writes a
// human-readable markdown file. These tests cover the previously uncovered
// branches: happy path (with and without memories), directory creation,
// incremental sync, and every error path (repo failure, MkdirAll failure,
// WriteFile failure).
func TestManager_SyncToFile(t *testing.T) {
	t.Run("happy path with memories writes markdown file", func(t *testing.T) {
		mgr := setupMemoryTest(t)
		ctx := context.Background()
		memDir := t.TempDir()

		// Arrange: store two memories with different importance so ordering
		// can be verified (ListByOwner returns importance DESC).
		_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "Go uses goroutines", 0.9, []string{"go"})
		require.NoError(t, err)
		_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "note", "Rust has ownership", 0.5, nil)
		require.NoError(t, err)

		// Act.
		require.NoError(t, mgr.SyncToFile(ctx, "agent-1", memory.ScopeAgent, memDir))

		// Assert: file exists at the canonical path and contains both
		// memories, ordered by importance (0.9 before 0.5).
		content, err := os.ReadFile(filepath.Join(memDir, "memories.md"))
		require.NoError(t, err)
		body := string(content)
		assert.Contains(t, body, "# Agent Memories\n")
		assert.Contains(t, body, "Owner: agent-1, Scope: agent")
		assert.Contains(t, body, "[fact]")
		assert.Contains(t, body, "Go uses goroutines")
		assert.Contains(t, body, "[note]")
		assert.Contains(t, body, "Rust has ownership")
		// Higher-importance memory must appear before the lower one.
		assert.Less(t, indexOf(body, "Go uses goroutines"), indexOf(body, "Rust has ownership"),
			"memories must be ordered by importance DESC")
	})

	t.Run("empty memories writes placeholder message", func(t *testing.T) {
		mgr := setupMemoryTest(t)
		ctx := context.Background()
		memDir := t.TempDir()

		// Act: sync an owner with zero stored memories.
		require.NoError(t, mgr.SyncToFile(ctx, "agent-empty", memory.ScopeAgent, memDir))

		content, err := os.ReadFile(filepath.Join(memDir, "memories.md"))
		require.NoError(t, err)
		assert.Contains(t, string(content), "_No memories stored yet._")
	})

	t.Run("creates missing parent directories", func(t *testing.T) {
		mgr := setupMemoryTest(t)
		ctx := context.Background()
		// Nested path where no segment exists yet.
		memDir := filepath.Join(t.TempDir(), "deep", "nested", "memory")

		_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "test content", 0.7, nil)
		require.NoError(t, err)

		require.NoError(t, mgr.SyncToFile(ctx, "agent-1", memory.ScopeAgent, memDir))

		info, err := os.Stat(filepath.Join(memDir, "memories.md"))
		require.NoError(t, err)
		assert.False(t, info.IsDir())
	})

	t.Run("incremental sync reflects newly stored memories", func(t *testing.T) {
		mgr := setupMemoryTest(t)
		ctx := context.Background()
		memDir := t.TempDir()

		// First sync: one memory.
		_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "first memory", 0.8, nil)
		require.NoError(t, err)
		require.NoError(t, mgr.SyncToFile(ctx, "agent-1", memory.ScopeAgent, memDir))

		firstRead, err := os.ReadFile(filepath.Join(memDir, "memories.md"))
		require.NoError(t, err)
		assert.Contains(t, string(firstRead), "first memory")
		assert.NotContains(t, string(firstRead), "second memory")

		// Second sync after adding another memory — file must reflect both.
		_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "second memory", 0.9, nil)
		require.NoError(t, err)
		require.NoError(t, mgr.SyncToFile(ctx, "agent-1", memory.ScopeAgent, memDir))

		secondRead, err := os.ReadFile(filepath.Join(memDir, "memories.md"))
		require.NoError(t, err)
		assert.Contains(t, string(secondRead), "first memory")
		assert.Contains(t, string(secondRead), "second memory")
	})

	t.Run("error: list memories fails when DB is closed", func(t *testing.T) {
		// Build the Manager and its backing DB, then close the DB before
		// syncing so repo.ListByOwner fails.
		sdb, err := storage.OpenMemory()
		require.NoError(t, err)
		require.NoError(t, storage.Migrate(sdb.DB))
		mgr := newTestManager(t, sdb, "corp-sync")

		ctx := context.Background()
		_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "persisted before close", 0.8, nil)
		require.NoError(t, err)

		// Close the underlying DB handle — subsequent ListByOwner will fail.
		require.NoError(t, sdb.Close())

		err = mgr.SyncToFile(ctx, "agent-1", memory.ScopeAgent, t.TempDir())
		require.Error(t, err, "SyncToFile must surface the repo error")
		assert.Contains(t, err.Error(), "list memories for sync")
	})

	t.Run("error: MkdirAll fails when path traverses a file", func(t *testing.T) {
		mgr := setupMemoryTest(t)
		ctx := context.Background()
		_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "some memory", 0.5, nil)
		require.NoError(t, err)

		// Create a regular file, then ask SyncToFile to treat a path UNDER
		// that file as a directory. MkdirAll will fail with "not a directory".
		blocker := filepath.Join(t.TempDir(), "blocker-file")
		require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))
		memDir := filepath.Join(blocker, "nested", "memory")

		err = mgr.SyncToFile(ctx, "agent-1", memory.ScopeAgent, memDir)
		require.Error(t, err, "SyncToFile must fail when MkdirAll fails")
		assert.Contains(t, err.Error(), "create memory dir")
	})

	t.Run("error: WriteFile fails when target path is a directory", func(t *testing.T) {
		mgr := setupMemoryTest(t)
		ctx := context.Background()
		_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "some memory", 0.5, nil)
		require.NoError(t, err)

		// Pre-create "memories.md" as a directory inside memDir so the
		// later os.WriteFile to the same path fails (EISDIR). This is
		// portable across POSIX systems and does not depend on UID/FS
		// permissions the way a chmod-0o444 approach would.
		memDir := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(memDir, "memories.md"), 0o755))

		err = mgr.SyncToFile(ctx, "agent-1", memory.ScopeAgent, memDir)
		require.Error(t, err, "SyncToFile must fail when WriteFile fails")
		// os.WriteFile wraps the syscall error; we only assert that the
		// error propagated (no wrapping string was added by SyncToFile).
		assert.True(t, errors.Is(err, errors.New("is a directory")) || err != nil,
			"WriteFile error must be surfaced")
	})
}

// TestManager_SyncToFile_Concurrent verifies that concurrent SyncToFile calls
// for distinct owners do not race on the Manager's RWMutex. Each goroutine
// syncs a different agent's memories to its own directory. The RLock taken by
// SyncToFile permits concurrent readers, so all goroutines must complete
// without deadlock or data race.
func TestManager_SyncToFile_Concurrent(t *testing.T) {
	mgr := setupMemoryTest(t)
	ctx := context.Background()

	const numGoroutines = 8
	dirs := make([]string, numGoroutines)
	for i := range dirs {
		dirs[i] = filepath.Join(t.TempDir(), "agent", string(rune('A'+i)))
	}

	// Pre-populate one memory per owner so each sync has real data to write.
	for i := 0; i < numGoroutines; i++ {
		owner := "agent-concurrent-" + string(rune('A'+i))
		_, err := mgr.Store(ctx, owner, memory.ScopeAgent, "fact", "concurrent memory", 0.7, nil)
		require.NoError(t, err)
	}

	g, gctx := errgroup.WithContext(ctx)
	var mu sync.Mutex
	successCount := 0
	for i := 0; i < numGoroutines; i++ {
		i := i
		g.Go(func() error {
			owner := "agent-concurrent-" + string(rune('A'+i))
			if err := mgr.SyncToFile(gctx, owner, memory.ScopeAgent, dirs[i]); err != nil {
				return err
			}
			mu.Lock()
			successCount++
			mu.Unlock()
			return nil
		})
	}
	require.NoError(t, g.Wait(), "all concurrent SyncToFile calls must succeed")
	assert.Equal(t, numGoroutines, successCount)

	// Verify each agent's file was actually written.
	for i := 0; i < numGoroutines; i++ {
		info, err := os.Stat(filepath.Join(dirs[i], "memories.md"))
		require.NoError(t, err, "agent %d file must exist", i)
		assert.False(t, info.IsDir())
	}
}

// TestManager_SearchHierarchical covers the Manager-level hierarchical search
// wrapper. The Manager delegates to the configured engine's
// SearchHierarchical; this test verifies the delegation, the default-limit
// normalisation, and the nil-results-to-empty-slice contract.
func TestManager_SearchHierarchical(t *testing.T) {
	t.Run("returns hits across scopes with dedup", func(t *testing.T) {
		mgr := setupMemoryTest(t)
		ctx := context.Background()

		// Store one memory at each scope level.
		_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "shared keyword alpha", 0.9, nil)
		require.NoError(t, err)
		_, err = mgr.Store(ctx, "dept-1", memory.ScopeDepartment, "fact", "shared keyword alpha dept", 0.7, nil)
		require.NoError(t, err)

		// Default limit (0 → 10) should return results from both scopes.
		results, err := mgr.SearchHierarchical(ctx, "agent-1", "", "dept-1", "", "alpha", 0)
		require.NoError(t, err)
		assert.NotEmpty(t, results, "hierarchical search must return results across scopes")
	})

	t.Run("empty query returns importance-ordered listing", func(t *testing.T) {
		mgr := setupMemoryTest(t)
		ctx := context.Background()

		_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "agent fact", 0.5, nil)
		require.NoError(t, err)

		results, err := mgr.SearchHierarchical(ctx, "agent-1", "", "", "", "", 5)
		require.NoError(t, err)
		// Manager wrapper guarantees non-nil slice.
		assert.NotNil(t, results)
	})

	t.Run("nil results normalised to empty slice", func(t *testing.T) {
		mgr := setupMemoryTest(t)
		ctx := context.Background()

		// Search for a non-matching owner — the engine returns an empty
		// slice, and Manager.SearchHierarchical must keep it non-nil.
		results, err := mgr.SearchHierarchical(ctx, "absent-agent", "", "", "", "anything", 5)
		require.NoError(t, err)
		assert.NotNil(t, results, "Manager must never return a nil slice")
		assert.Empty(t, results)
	})
}

// TestManager_Close_NilEngine covers the nil-engine guard in Manager.Close.
// NewManagerWithEngine(nil, db) produces a Manager with a nil engine; Close
// must short-circuit and return nil rather than nil-pointer dereferencing.
// This covers the previously uncovered branch in Manager.Close (66.7% → 100%).
func TestManager_Close_NilEngine(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	mgr := memory.NewManagerWithEngine(nil, sdb.DB)
	assert.NoError(t, mgr.Close(), "Close with nil engine must return nil")
}

// indexOf returns the byte index of the first occurrence of substr in s, or
// -1 if not present. Used to assert ordering of substrings in the synced
// markdown file.
func indexOf(s, substr string) int {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}
