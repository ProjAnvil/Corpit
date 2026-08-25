package memory_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFTS5Engine_ChineseSearch verifies the core DSN_37 fix: a Chinese query
// must hit a memory whose content contains that Chinese substring. Before the
// trigram tokenizer migration this returned 0 results because the unicode61
// tokenizer collapsed the entire Chinese text into a single giant token.
func TestFTS5Engine_ChineseSearch(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := memory.NewFTS5Engine(sdb.DB)
	ctx := context.Background()

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-cn", Scope: memory.ScopeAgent,
		Category: "decision", Content: "团队决定采用 Kafka 作为消息队列",
		Importance: 0.9,
	})
	require.NoError(t, err)

	hits, err := engine.Search(ctx, "agent-cn", memory.ScopeAgent, "消息队列", 5)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Contains(t, hits[0].Content, "Kafka")
}

// TestFTS5Engine_ChineseSearch_PartialSubstring verifies that a mixed
// Chinese-English substring query also hits via trigram matching.
func TestFTS5Engine_ChineseSearch_PartialSubstring(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := memory.NewFTS5Engine(sdb.DB)
	ctx := context.Background()

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-cn2", Scope: memory.ScopeAgent,
		Category: "decision", Content: "团队决定采用 Kafka 作为消息队列",
		Importance: 0.8,
	})
	require.NoError(t, err)

	hits, err := engine.Search(ctx, "agent-cn2", memory.ScopeAgent, "采用 Kafka", 5)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 1)
}

// TestFTS5Engine_EnglishSearch_NotRegressed verifies that the trigram
// tokenizer does not degrade English search: multi-word AND queries and
// whole-word queries must still match.
func TestFTS5Engine_EnglishSearch_NotRegressed(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := memory.NewFTS5Engine(sdb.DB)
	ctx := context.Background()

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-en", Scope: memory.ScopeAgent,
		Category: "fact", Content: "Go channels enable concurrency",
		Importance: 0.7,
	})
	require.NoError(t, err)

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-en", Scope: memory.ScopeAgent,
		Category: "fact", Content: "SQLite FTS5 powers keyword search",
		Importance: 0.6,
	})
	require.NoError(t, err)

	// Multi-word AND query — trigram produces tokens for each word; both words
	// must be present in the same document.
	hits, err := engine.Search(ctx, "agent-en", memory.ScopeAgent, "channels concurrency", 5)
	require.NoError(t, err)
	require.Len(t, hits, 1, "multi-word AND query must still match")
	assert.Contains(t, hits[0].Content, "channels")

	// Whole-word query — trigram covers this as a superset of substring match.
	hits, err = engine.Search(ctx, "agent-en", memory.ScopeAgent, "keyword", 5)
	require.NoError(t, err)
	require.Len(t, hits, 1, "English whole-word query must still match")
	assert.Equal(t, "SQLite FTS5 powers keyword search", hits[0].Content)
}

// TestFTS5Engine_ShortQuery_LikeFallback verifies that queries shorter than 3
// runes (which trigram cannot tokenize) are routed to the LIKE fallback path
// in MemoryRepo.Search, covering both English and Chinese short queries.
func TestFTS5Engine_ShortQuery_LikeFallback(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := memory.NewFTS5Engine(sdb.DB)
	ctx := context.Background()

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-short", Scope: memory.ScopeAgent,
		Category: "fact", Content: "Go programming language",
		Importance: 0.5,
	})
	require.NoError(t, err)

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-short", Scope: memory.ScopeAgent,
		Category: "fact", Content: "数据库优化方案",
		Importance: 0.5,
	})
	require.NoError(t, err)

	// 2-char English query — must hit via LIKE fallback.
	hits, err := engine.Search(ctx, "agent-short", memory.ScopeAgent, "go", 5)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 1, "LIKE fallback must hit for 2-char English query")

	// 2-char Chinese query — must hit via LIKE fallback.
	hits, err = engine.Search(ctx, "agent-short", memory.ScopeAgent, "数据", 5)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 1, "LIKE fallback must hit for 2-char Chinese query")
}

// TestFTS5Engine_SearchHierarchical_Chinese verifies that hierarchical search
// across agent → department → corp scopes returns Chinese-content memories
// from multiple scopes without duplicates.
func TestFTS5Engine_SearchHierarchical_Chinese(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })

	engine := memory.NewFTS5Engine(sdb.DB)
	ctx := context.Background()

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "agent-h", Scope: memory.ScopeAgent,
		Category: "decision", Content: "agent 层消息队列选型记录",
		Importance: 0.9,
	})
	require.NoError(t, err)

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "dept-h", Scope: memory.ScopeDepartment,
		Category: "decision", Content: "dept 层消息队列架构决策",
		Importance: 0.8,
	})
	require.NoError(t, err)

	_, err = engine.Store(ctx, &repository.Memory{
		OwnerID: "corp-h", Scope: memory.ScopeCorp,
		Category: "decision", Content: "corp 层消息队列全局规范",
		Importance: 0.7,
	})
	require.NoError(t, err)

	hits, err := engine.SearchHierarchical(ctx, "agent-h", "dept-h", "corp-h", "消息队列", 10)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 3, "all three scope levels should contribute")

	// Verify no duplicate IDs (de-duplication contract).
	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		assert.False(t, seen[h.ID], "duplicate ID in hierarchical results: %s", h.ID)
		seen[h.ID] = true
	}
}
