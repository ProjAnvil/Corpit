package repository

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSettingsRepoForTest(t *testing.T) *AppSettingsRepo {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.MigrateGlobal(db.DB))
	t.Cleanup(func() { _ = db.Close() })
	return NewAppSettingsRepo(db.DB)
}

func TestAppSettings_Get_MissingKeyIsEmpty(t *testing.T) {
	repo := newSettingsRepoForTest(t)
	v, err := repo.Get(context.Background(), "never.set")
	require.NoError(t, err, "missing key must NOT return an error")
	assert.Empty(t, v, "missing key should resolve to empty string")
}

func TestAppSettings_SetAndGet(t *testing.T) {
	repo := newSettingsRepoForTest(t)
	ctx := context.Background()

	require.NoError(t, repo.Set(ctx, AppSettingsKeyUvBinaryPath, "/usr/local/bin/uv"))

	got, err := repo.Get(ctx, AppSettingsKeyUvBinaryPath)
	require.NoError(t, err)
	assert.Equal(t, "/usr/local/bin/uv", got)
}

func TestAppSettings_Set_OverwritesExistingValue(t *testing.T) {
	repo := newSettingsRepoForTest(t)
	ctx := context.Background()

	require.NoError(t, repo.Set(ctx, AppSettingsKeyUvBinaryPath, "/first"))
	require.NoError(t, repo.Set(ctx, AppSettingsKeyUvBinaryPath, "/second"))

	got, err := repo.Get(ctx, AppSettingsKeyUvBinaryPath)
	require.NoError(t, err)
	assert.Equal(t, "/second", got)
}

func TestAppSettings_Set_EmptyValueClearsExplicitPath(t *testing.T) {
	// An empty value is a legitimate, storable state meaning "revert to
	// auto-detection". Set must NOT reject or swallow it.
	repo := newSettingsRepoForTest(t)
	ctx := context.Background()

	require.NoError(t, repo.Set(ctx, AppSettingsKeyUvBinaryPath, "/explicit/uv"))
	require.NoError(t, repo.Set(ctx, AppSettingsKeyUvBinaryPath, ""))

	got, err := repo.Get(ctx, AppSettingsKeyUvBinaryPath)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestAppSettings_Get_DistinctKeysAreIndependent(t *testing.T) {
	repo := newSettingsRepoForTest(t)
	ctx := context.Background()

	require.NoError(t, repo.Set(ctx, "k1", "v1"))
	require.NoError(t, repo.Set(ctx, "k2", "v2"))

	v1, _ := repo.Get(ctx, "k1")
	v2, _ := repo.Get(ctx, "k2")
	assert.Equal(t, "v1", v1)
	assert.Equal(t, "v2", v2)
}

func TestAppSettings_Set_KeyIsCaseSensitive(t *testing.T) {
	repo := newSettingsRepoForTest(t)
	ctx := context.Background()

	require.NoError(t, repo.Set(ctx, "Key", "mixed"))
	require.NoError(t, repo.Set(ctx, "key", "lower"))

	mixed, _ := repo.Get(ctx, "Key")
	lower, _ := repo.Get(ctx, "key")
	assert.Equal(t, "mixed", mixed)
	assert.Equal(t, "lower", lower)
}

// Confirm AppSettingsKeyUvBinaryPath is the documented contract value.
// Handlers and the frontend rely on this exact string — pin it in a test
// so a future rename surfaces at test time, not at runtime.
func TestAppSettingsKeyUvBinaryPath_Contract(t *testing.T) {
	assert.Equal(t, "uv.binary_path", AppSettingsKeyUvBinaryPath)
}
