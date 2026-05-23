package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMultiCorp_CreateAndList(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	c1, err := cm.CreateCorp(ctx, "Acme Corp", "World domination")
	require.NoError(t, err)
	assert.NotEmpty(t, c1.ID)
	assert.Equal(t, "Acme Corp", c1.Name)

	c2, err := cm.CreateCorp(ctx, "Beta Inc", "Innovation")
	require.NoError(t, err)
	assert.NotEqual(t, c1.ID, c2.ID)

	corps, err := cm.ListCorps(ctx)
	require.NoError(t, err)
	assert.Len(t, corps, 2)
}

func TestMultiCorp_ExportImport(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	yaml := []byte(`
name: Exported Corp
mission: Testing export
departments:
  - name: Engineering
    description: Builds stuff
    agents:
      - name: Alice
        role: Developer
        level: IC
        provider: claude
        model: claude-sonnet-4-20250514
`)

	corp, err := cm.ImportCorp(ctx, yaml)
	require.NoError(t, err)
	assert.Equal(t, "Exported Corp", corp.Name)

	// Verify export round-trips.
	exported, err := cm.ExportCorp(ctx, corp.ID)
	require.NoError(t, err)
	assert.Contains(t, string(exported), "Exported Corp")
	assert.Contains(t, string(exported), "Engineering")
	assert.Contains(t, string(exported), "Alice")
}

func TestMultiCorp_DataIsolation(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	c1, err := cm.CreateCorp(ctx, "Corp A", "A")
	require.NoError(t, err)
	c2, err := cm.CreateCorp(ctx, "Corp B", "B")
	require.NoError(t, err)

	// Verify they have distinct IDs.
	assert.NotEqual(t, c1.ID, c2.ID)

	// Delete one corp — the other should survive.
	err = cm.DeleteCorp(ctx, c1.ID)
	require.NoError(t, err)

	corps, err := cm.ListCorps(ctx)
	require.NoError(t, err)
	assert.Len(t, corps, 1)
	assert.Equal(t, "Corp B", corps[0].Name)
}

func TestMultiCorp_ListRoleTemplates(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	defer sdb.Close()

	cm := engine.NewCorpManager(sdb.DB)
	ctx := context.Background()

	corp, err := cm.CreateCorp(ctx, "TestCorp", "testing")
	require.NoError(t, err)

	// Initially empty
	templates, err := cm.ListRoleTemplates(ctx, corp.ID)
	require.NoError(t, err)
	assert.Len(t, templates, 0)

	// Seed templates
	require.NoError(t, cm.SeedRoleTemplates(ctx, []repository.RoleTemplate{
		{CorpID: corp.ID, Name: "dev", DisplayName: "Developer", Level: "IC"},
		{CorpID: corp.ID, Name: "pm", DisplayName: "PM", Level: "Manager"},
	}))

	templates, err = cm.ListRoleTemplates(ctx, corp.ID)
	require.NoError(t, err)
	assert.Len(t, templates, 2)
	assert.Equal(t, "Developer", templates[0].DisplayName)
}
