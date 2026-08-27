package memory_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSearcher covers the Searcher type in search.go, which was previously
// untested (0% coverage). The Searcher provides filtered full-text search
// across memories with an optional category filter and FTS5 query path.
func TestSearcher(t *testing.T) {
	setup := func(t *testing.T) (*memory.Searcher, context.Context) {
		t.Helper()
		sdb, err := storage.OpenMemory()
		require.NoError(t, err)
		require.NoError(t, storage.Migrate(sdb.DB))
		t.Cleanup(func() { sdb.Close() })

		searcher := memory.NewSearcher(sdb.DB)
		ctx := context.Background()

		// Seed memories with different categories and content so both the
		// FTS5 path and the filtered-list path have data to work with.
		mgr := newTestManager(t, sdb, "corp-searcher")
		_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "Go compiles to machine code", 0.9, nil)
		require.NoError(t, err)
		_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "Rust guarantees memory safety", 0.8, nil)
		require.NoError(t, err)
		_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "opinion", "Go is simpler than Rust", 0.5, nil)
		require.NoError(t, err)

		return searcher, ctx
	}

	t.Run("FTS query returns matching memories", func(t *testing.T) {
		searcher, ctx := setup(t)

		results, err := searcher.Search(ctx, memory.SearchOptions{
			OwnerID: "agent-1",
			Scope:   memory.ScopeAgent,
			Query:   "machine code",
			Limit:   10,
		})
		require.NoError(t, err)
		require.Len(t, results, 1)
		assert.Contains(t, results[0].Content, "Go compiles")
	})

	t.Run("empty query falls back to filtered list", func(t *testing.T) {
		searcher, ctx := setup(t)

		results, err := searcher.Search(ctx, memory.SearchOptions{
			OwnerID: "agent-1",
			Scope:   memory.ScopeAgent,
			Limit:   10,
		})
		require.NoError(t, err)
		assert.Len(t, results, 3, "all memories returned when no query or category filter")
	})

	t.Run("category filter narrows results", func(t *testing.T) {
		searcher, ctx := setup(t)

		results, err := searcher.Search(ctx, memory.SearchOptions{
			OwnerID:  "agent-1",
			Scope:    memory.ScopeAgent,
			Category: "fact",
			Limit:    10,
		})
		require.NoError(t, err)
		assert.Len(t, results, 2, "only fact-category memories")
		for _, r := range results {
			assert.Equal(t, "fact", r.Category)
		}
	})

	t.Run("default limit applied when zero", func(t *testing.T) {
		searcher, ctx := setup(t)

		results, err := searcher.Search(ctx, memory.SearchOptions{
			OwnerID: "agent-1",
			Scope:   memory.ScopeAgent,
			Limit:   0, // should default to 10
		})
		require.NoError(t, err)
		assert.NotNil(t, results)
	})

	t.Run("FTS query with no matches returns empty", func(t *testing.T) {
		searcher, ctx := setup(t)

		results, err := searcher.Search(ctx, memory.SearchOptions{
			OwnerID: "agent-1",
			Scope:   memory.ScopeAgent,
			Query:   "nonexistentterm12345",
			Limit:   10,
		})
		require.NoError(t, err)
		assert.Empty(t, results)
	})

	t.Run("filteredList with absent owner returns empty", func(t *testing.T) {
		searcher, ctx := setup(t)

		results, err := searcher.Search(ctx, memory.SearchOptions{
			OwnerID: "absent-agent",
			Scope:   memory.ScopeAgent,
			Limit:   10,
		})
		require.NoError(t, err)
		assert.Empty(t, results)
	})

	t.Run("FTS search surfaces repo error when DB is closed", func(t *testing.T) {
		// Build the Searcher with its own DB so we can close it without
		// affecting other subtests. The FTS5 query against a closed handle
		// must return a wrapped error rather than panicking.
		sdb, err := storage.OpenMemory()
		require.NoError(t, err)
		require.NoError(t, storage.Migrate(sdb.DB))

		mgr := newTestManager(t, sdb, "corp-searcher")
		ctx := context.Background()
		_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "persisted before close", 0.7, nil)
		require.NoError(t, err)

		searcher := memory.NewSearcher(sdb.DB)
		require.NoError(t, sdb.Close(), "close DB to force repo.Search failure")

		_, err = searcher.Search(ctx, memory.SearchOptions{
			OwnerID: "agent-1",
			Scope:   memory.ScopeAgent,
			Query:   "persisted",
			Limit:   10,
		})
		require.Error(t, err, "ftsSearch must surface the repo error")
		assert.Contains(t, err.Error(), "fts search")
	})

	t.Run("filteredList surfaces repo error when DB is closed", func(t *testing.T) {
		sdb, err := storage.OpenMemory()
		require.NoError(t, err)
		require.NoError(t, storage.Migrate(sdb.DB))

		mgr := newTestManager(t, sdb, "corp-searcher")
		ctx := context.Background()
		_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "persisted before close", 0.7, nil)
		require.NoError(t, err)

		searcher := memory.NewSearcher(sdb.DB)
		require.NoError(t, sdb.Close(), "close DB to force repo.ListByOwner failure")

		_, err = searcher.Search(ctx, memory.SearchOptions{
			OwnerID: "agent-1",
			Scope:   memory.ScopeAgent,
			Limit:   10,
		})
		require.Error(t, err, "filteredList must surface the repo error")
		assert.Contains(t, err.Error(), "filtered list")
	})
}
