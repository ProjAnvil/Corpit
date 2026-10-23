package storage_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/internal/templates"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// openMigrated opens a memory DB, applies fn, and closes it when the test ends.
func openMigrated(t *testing.T, fn func(*sql.DB) error) *sql.DB {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, fn(db.DB))
	return db.DB
}

func TestMigrateGlobal_AddsTemplateIDColumn(t *testing.T) {
	raw := openMigrated(t, storage.MigrateGlobal)

	_, err := raw.Exec(`INSERT INTO corps (id, name) VALUES (?, ?)`, "c1", "Legacy Co")
	require.NoError(t, err)

	var templateID string
	require.NoError(t, raw.QueryRow(`SELECT template_id FROM corps WHERE id = ?`, "c1").Scan(&templateID))

	// The migration default and the repository default must agree, otherwise
	// new corps and pre-existing ones would resolve to different templates.
	assert.Equal(t, repository.DefaultCorpTemplateID, templateID)
}

func TestMigrateFullSchema_AddsTemplateIDColumn(t *testing.T) {
	raw := openMigrated(t, storage.Migrate)

	_, err := raw.Exec(`INSERT INTO corps (id, name) VALUES (?, ?)`, "c1", "Legacy Co")
	require.NoError(t, err)

	var templateID string
	require.NoError(t, raw.QueryRow(`SELECT template_id FROM corps WHERE id = ?`, "c1").Scan(&templateID))
	assert.Equal(t, repository.DefaultCorpTemplateID, templateID)
}

// TestMigrateCorp_HasNoCorpsTable guards the mistake that broke the CLI:
// corps lives in the global database, so a corps migration placed on the
// per-corp chain fails with "no such table: corps".
func TestMigrateCorp_HasNoCorpsTable(t *testing.T) {
	raw := openMigrated(t, storage.MigrateCorp)

	var name string
	err := raw.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='corps'`).Scan(&name)
	assert.ErrorIs(t, err, sql.ErrNoRows,
		"the per-corp database has no corps table; corps migrations belong to the global chain")
}

func TestCorpRepo_RoundTripsTemplateID(t *testing.T) {
	raw := openMigrated(t, storage.MigrateGlobal)
	repo := repository.NewCorpRepo(raw)
	ctx := context.Background()

	require.NoError(t, repo.Create(ctx, &repository.Corp{ID: "c1", Name: "A", TemplateID: "game-studio"}))
	require.NoError(t, repo.Create(ctx, &repository.Corp{ID: "c2", Name: "B"}))

	got, err := repo.GetByID(ctx, "c1")
	require.NoError(t, err)
	assert.Equal(t, "game-studio", got.TemplateID)

	got2, err := repo.GetByID(ctx, "c2")
	require.NoError(t, err)
	assert.Equal(t, repository.DefaultCorpTemplateID, got2.TemplateID,
		"a corp created without a template must land on the default")
}

// TestCorpUpdate_PreservesTemplateID pins template_id as write-once: a corp's
// org shape is decided at creation, and a later rename must not re-shape it.
func TestCorpUpdate_PreservesTemplateID(t *testing.T) {
	raw := openMigrated(t, storage.MigrateGlobal)
	repo := repository.NewCorpRepo(raw)
	ctx := context.Background()

	require.NoError(t, repo.Create(ctx, &repository.Corp{ID: "c1", Name: "A", TemplateID: "game-studio"}))

	corp, err := repo.GetByID(ctx, "c1")
	require.NoError(t, err)
	corp.Name = "Renamed"
	require.NoError(t, repo.Update(ctx, corp))

	got, err := repo.GetByID(ctx, "c1")
	require.NoError(t, err)
	assert.Equal(t, "Renamed", got.Name)
	assert.Equal(t, "game-studio", got.TemplateID, "updating a corp must not change its template")
}

// TestDefaultTemplateIDsAgree pins the default template id across the two
// places it is spelled out independently: the template registry and the
// storage default (which the migration's DEFAULT clause is already tied to).
// If they drift, new corps and pre-existing ones resolve to different
// templates and SyncRoleTemplates re-shapes companies on every boot.
func TestDefaultTemplateIDsAgree(t *testing.T) {
	assert.Equal(t, templates.DefaultID, repository.DefaultCorpTemplateID,
		"the template registry default and the storage default must name the same template")
}
