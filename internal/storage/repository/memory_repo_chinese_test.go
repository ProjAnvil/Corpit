package repository_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMemoryRepo_Search_ChineseFTS verifies the DSN_37 fix at the repo layer:
// a Chinese query of >=3 runes must hit a memory containing that Chinese
// substring via the FTS5 trigram tokenizer.
func TestMemoryRepo_Search_ChineseFTS(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewMemoryRepo(db.DB)
	ctx := context.Background()

	require.NoError(t, repo.Create(ctx, &repository.Memory{
		OwnerID: "agent-cn", Scope: "agent",
		Category:   "decision",
		Content:    "团队决定采用 Kafka 作为消息队列",
		Importance: 0.9,
	}))

	hits, err := repo.Search(ctx, "消息队列", "agent-cn", "agent", 5)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Contains(t, hits[0].Content, "Kafka")
}

// TestMemoryRepo_Search_ShortQuery_LikeFallback verifies that queries shorter
// than 3 runes are routed to the LIKE-based substring search, returning
// results instead of the empty set that the trigram tokenizer would produce.
func TestMemoryRepo_Search_ShortQuery_LikeFallback(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewMemoryRepo(db.DB)
	ctx := context.Background()

	require.NoError(t, repo.Create(ctx, &repository.Memory{
		OwnerID: "agent-short", Scope: "agent",
		Category:   "fact",
		Content:    "Go programming language",
		Importance: 0.5,
	}))

	require.NoError(t, repo.Create(ctx, &repository.Memory{
		OwnerID: "agent-short", Scope: "agent",
		Category:   "fact",
		Content:    "数据库优化方案",
		Importance: 0.5,
	}))

	// 2-char English query — LIKE fallback must hit.
	hits, err := repo.Search(ctx, "go", "agent-short", "agent", 5)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 1, "LIKE fallback must hit for 2-char English query")
	assert.Contains(t, hits[0].Content, "Go")

	// 2-char Chinese query — LIKE fallback must hit.
	hits, err = repo.Search(ctx, "数据", "agent-short", "agent", 5)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(hits), 1, "LIKE fallback must hit for 2-char Chinese query")
	assert.Contains(t, hits[0].Content, "数据")
}

// TestMemoryRepo_Search_LikeEscaping verifies that LIKE wildcard characters
// (%, _) and the escape character (\) in user queries are properly escaped so
// they are treated as literal substrings, not as LIKE pattern operators.
func TestMemoryRepo_Search_LikeEscaping(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewMemoryRepo(db.DB)
	ctx := context.Background()

	// Seed content that contains literal % and _ characters.
	require.NoError(t, repo.Create(ctx, &repository.Memory{
		OwnerID: "agent-esc", Scope: "agent",
		Category:   "fact",
		Content:    "discount_rate is 50% off",
		Importance: 0.5,
	}))
	require.NoError(t, repo.Create(ctx, &repository.Memory{
		OwnerID: "agent-esc", Scope: "agent",
		Category:   "fact",
		Content:    "another memory without wildcards",
		Importance: 0.5,
	}))

	// Query "%" (1 char) — must only match the memory containing literal "%",
	// not match everything (which would happen if % were unescaped).
	hits, err := repo.Search(ctx, "%", "agent-esc", "agent", 10)
	require.NoError(t, err)
	require.Len(t, hits, 1, "escaped %% must only match content containing literal %%")
	assert.Contains(t, hits[0].Content, "50%")

	// Query "_" (1 char) — must only match content containing literal "_",
	// not match every single-character position (which would happen if _ were
	// unescaped as the LIKE single-char wildcard).
	hits, err = repo.Search(ctx, "_", "agent-esc", "agent", 10)
	require.NoError(t, err)
	require.Len(t, hits, 1, "escaped _ must only match content containing literal _")
	assert.Contains(t, hits[0].Content, "discount_rate")
}
