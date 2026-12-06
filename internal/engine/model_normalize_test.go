package engine

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// newModelNormalizeEnv boots a minimal engine over an in-memory corp DB
// with the given provider configs and agents (no StartWithCorpID — the
// normalization pass is invoked directly).
func newModelNormalizeEnv(t *testing.T, providerConfigs []*repository.ProviderConfig, agents []*repository.Agent) *Engine {
	t.Helper()
	t.Setenv("CORPIT_HOME", t.TempDir())
	globalDB, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.MigrateGlobal(globalDB.DB))
	t.Cleanup(func() { _ = globalDB.Close() })
	corpDB, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.MigrateCorp(corpDB.DB))
	t.Cleanup(func() { _ = corpDB.Close() })

	eng := NewEngine(config.DefaultConfig(), globalDB.DB, corpDB.DB)
	// OrgManager.ListAgents scopes by the engine's corp id; the bare engine
	// has none until set (StartWithCorpID normally does this).
	eng.SetCorpID("corp-test")
	// OrgManager captured its own corp id at construction — align it too.
	eng.OrgManager.SetCorpID("corp-test")
	ctx := context.Background()
	provRepo := repository.NewProviderConfigRepo(globalDB.DB)
	for _, pc := range providerConfigs {
		require.NoError(t, provRepo.Create(ctx, pc))
	}
	for _, a := range agents {
		a.CorpID = "corp-test"
		require.NoError(t, eng.agentRepo.Create(ctx, a))
	}
	return eng
}

func modelCfgJSON(kv map[string]string) string {
	b, _ := json.Marshal(kv)
	return string(b)
}

func TestNormalizeAgentModels_SingleServiceDefaults(t *testing.T) {
	eng := newModelNormalizeEnv(t,
		[]*repository.ProviderConfig{{
			Name: "deepseek", Type: "langchain", Enabled: true,
			Config: modelCfgJSON(map[string]string{"partner": "openai", "model": "deepseek-v4-flash"}),
		}},
		[]*repository.Agent{
			{Name: "Alias", Role: "CEO", Level: "CEO", Model: "sonnet"},
			{Name: "Empty", Role: "Engineer", Level: "IC", Model: ""},
			{Name: "Valid", Role: "Designer", Level: "IC", Model: "glm-5"},
		})
	ctx := context.Background()

	listed, err := eng.OrgManager.ListAgents(ctx)
	require.NoError(t, err)
	eng.normalizeAgentModels(ctx, listed)

	after, err := eng.OrgManager.ListAgents(ctx)
	require.NoError(t, err)
	got := map[string]string{}
	for _, a := range after {
		got[a.Name] = a.Model
	}
	// Single enabled service: aliases and empty models default to its
	// pinned model; a valid explicit model is untouched.
	assert.Equal(t, "deepseek-v4-flash", got["Alias"], "retired alias is replaced by the single service's model")
	assert.Equal(t, "deepseek-v4-flash", got["Empty"], "empty model defaults to the single service's model")
	assert.Equal(t, "glm-5", got["Valid"], "valid model is untouched")
}

func TestNormalizeAgentModels_NoSingleServiceKeepsEmpty(t *testing.T) {
	eng := newModelNormalizeEnv(t,
		[]*repository.ProviderConfig{
			{Name: "a", Type: "langchain", Enabled: true, Config: modelCfgJSON(map[string]string{"partner": "openai", "model": "m-a"})},
			{Name: "b", Type: "langchain", Enabled: true, Config: modelCfgJSON(map[string]string{"partner": "anthropic", "model": "m-b"})},
		},
		[]*repository.Agent{
			{Name: "Alias", Role: "Engineer", Level: "IC", Model: "Opus"},
			{Name: "Empty", Role: "Engineer", Level: "IC", Model: ""},
		})
	ctx := context.Background()

	listed, err := eng.OrgManager.ListAgents(ctx)
	require.NoError(t, err)
	eng.normalizeAgentModels(ctx, listed)

	after, err := eng.OrgManager.ListAgents(ctx)
	require.NoError(t, err)
	got := map[string]string{}
	for _, a := range after {
		got[a.Name] = a.Model
	}
	// Two services: no unambiguous default — the alias is cleared to empty
	// (never sent upstream), empty stays empty (partner default table).
	assert.Equal(t, "", got["Alias"], "retired alias cleared even without a single service")
	assert.Equal(t, "", got["Empty"], "no default with 2+ enabled services")
}

func TestIsRetiredModelAlias(t *testing.T) {
	assert.True(t, provider.IsRetiredModelAlias("sonnet"))
	assert.True(t, provider.IsRetiredModelAlias(" Sonnet "))
	assert.True(t, provider.IsRetiredModelAlias("OPUS"))
	assert.False(t, provider.IsRetiredModelAlias("deepseek-v4-flash"))
	assert.False(t, provider.IsRetiredModelAlias(""))
}
