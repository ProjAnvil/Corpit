package provider

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pvOpenTestDB opens an in-memory sqlite DB with migrations applied.
func pvOpenTestDB(t *testing.T) *repository.ProviderConfigRepo {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })
	return repository.NewProviderConfigRepo(db.DB)
}

func TestRegistry_ListRegistered_BuiltIns(t *testing.T) {
	r := NewRegistry(nil)
	names := r.ListRegistered()
	// The "langchain" key is the persisted provider name. The woca engine
	// is the only registered implementation.
	assert.ElementsMatch(t, []string{
		"langchain",
	}, names)
}

func TestRegistry_ListRegistered_Custom(t *testing.T) {
	r := NewRegistry(nil)
	r.Register("pv-custom", func(_ []ToolDefinition, _ *QueryOptions) (AIProvider, error) {
		return nil, assert.AnError
	})
	assert.True(t, r.Has("pv-custom"))
	assert.Contains(t, r.ListRegistered(), "pv-custom")
}

func TestRegistry_ConfigLifecycle_WithRepo(t *testing.T) {
	repo := pvOpenTestDB(t)
	r := NewRegistry(repo)
	ctx := context.Background()

	cfg := &repository.ProviderConfig{Name: "pv-openai", Type: "openai", Config: "{}", Enabled: true}
	require.NoError(t, r.SaveConfig(ctx, cfg))
	assert.NotEmpty(t, cfg.ID)

	got, err := r.GetConfig(ctx, "pv-openai")
	require.NoError(t, err)
	assert.Equal(t, "openai", got.Type)
	assert.True(t, got.Enabled)

	all, err := r.ListConfigs(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 1)

	got.Config = `{"model":"gpt-4o"}`
	require.NoError(t, r.UpdateConfig(ctx, got))
	updated, err := r.GetConfig(ctx, "pv-openai")
	require.NoError(t, err)
	assert.Equal(t, `{"model":"gpt-4o"}`, updated.Config)

	require.NoError(t, r.DeleteConfig(ctx, got.ID))
	empty, err := r.ListConfigs(ctx)
	require.NoError(t, err)
	assert.Empty(t, empty)
}

func TestRegistry_ConfigMethods_NilRepo_Error(t *testing.T) {
	r := NewRegistry(nil)
	ctx := context.Background()

	err := r.SaveConfig(ctx, &repository.ProviderConfig{})
	assert.ErrorContains(t, err, "not configured")

	_, err = r.GetConfig(ctx, "x")
	assert.ErrorContains(t, err, "not configured")

	_, err = r.ListConfigs(ctx)
	assert.ErrorContains(t, err, "not configured")

	err = r.UpdateConfig(ctx, &repository.ProviderConfig{})
	assert.ErrorContains(t, err, "not configured")

	err = r.DeleteConfig(ctx, "id")
	assert.ErrorContains(t, err, "not configured")
}

func TestRegistry_Create_Unknown(t *testing.T) {
	r := NewRegistry(nil)
	_, err := r.Create("pv-nope", nil, nil)
	assert.ErrorContains(t, err, "unknown provider")
}

// TestRegistry_LangChainResolvesToReplyDecider pins the production wiring:
// the persisted "langchain" key must resolve to a provider that implements
// ReplyDecider, so group-chat schedulers keep an explicit decide stage now
// that the woca engine is the only agent runtime.
func TestRegistry_LangChainResolvesToReplyDecider(t *testing.T) {
	t.Parallel()
	r := NewRegistry(nil)
	p, err := r.Create("langchain", nil, &QueryOptions{
		Partner:    PartnerOllama,
		Model:      DefaultModelFor(PartnerOllama),
		WorkingDir: t.TempDir(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, p.Close()) })
	_, ok := p.(ReplyDecider)
	assert.True(t, ok, "the langchain registry key must resolve to a ReplyDecider")
}
