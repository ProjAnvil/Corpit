package repository_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupMcpRepo(t *testing.T) (*repository.McpServiceRepo, string) {
	t.Helper()
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "McpCorp", Mission: "m", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))
	return repository.NewMcpServiceRepo(db.DB), corp.ID
}

func mcpRow(name, transport string) *repository.McpServiceRow {
	return &repository.McpServiceRow{
		CorpID: "", Name: name, Transport: transport,
		ArgsJSON: "[]", Enabled: true,
		EnvBlob: "", HeadersBlob: "",
	}
}

func TestMcpServiceRepo_CRUD(t *testing.T) {
	repo, corpID := setupMcpRepo(t)
	ctx := context.Background()

	row := mcpRow("github", "stdio")
	row.CorpID = corpID
	row.Command = "npx"
	row.ArgsJSON = `["-y","x"]`
	row.EnvBlob = "ENC:BLOB"
	require.NoError(t, repo.Create(ctx, row))
	require.NotEmpty(t, row.ID)

	got, err := repo.GetByID(ctx, row.ID)
	require.NoError(t, err)
	assert.Equal(t, "github", got.Name)
	assert.Equal(t, "stdio", got.Transport)
	assert.Equal(t, "ENC:BLOB", got.EnvBlob, "blob must round-trip verbatim (encryption is the caller's concern)")
	assert.Equal(t, `["-y","x"]`, got.ArgsJSON)
	assert.True(t, got.Enabled)

	byName, err := repo.GetByName(ctx, corpID, "github")
	require.NoError(t, err)
	assert.Equal(t, row.ID, byName.ID)

	row.Command = "uvx"
	require.NoError(t, repo.Update(ctx, row))
	got, _ = repo.GetByID(ctx, row.ID)
	assert.Equal(t, "uvx", got.Command)

	require.NoError(t, repo.Delete(ctx, row.ID))
	_, err = repo.GetByID(ctx, row.ID)
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestMcpServiceRepo_NameUniquePerCorp(t *testing.T) {
	repo, corpID := setupMcpRepo(t)
	ctx := context.Background()
	a := mcpRow("dup", "stdio")
	a.CorpID = corpID
	require.NoError(t, repo.Create(ctx, a))
	b := mcpRow("dup", "http")
	b.CorpID = corpID
	b.URL = "https://x"
	err := repo.Create(ctx, b)
	require.Error(t, err, "UNIQUE(corp_id, name) must reject duplicates")
}

func TestMcpServiceRepo_ListFiltersEnabled(t *testing.T) {
	repo, corpID := setupMcpRepo(t)
	ctx := context.Background()
	for i, enabled := range []bool{true, false, true} {
		r := mcpRow(string(rune('a'+i)), "stdio")
		r.CorpID = corpID
		r.Enabled = enabled
		require.NoError(t, repo.Create(ctx, r))
	}
	all, err := repo.ListByCorpID(ctx, corpID, false)
	require.NoError(t, err)
	assert.Len(t, all, 3)
	on, err := repo.ListByCorpID(ctx, corpID, true)
	require.NoError(t, err)
	assert.Len(t, on, 2)
}
