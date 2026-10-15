package engine

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHealDirectEraConfigs covers the DSN_46 startup heal that migrates
// direct-era (openai/gemini/ollama) provider configs and agents to the single
// langchain engine. The partner value can ONLY be derived from the old row's
// type/provider name, so the heal must read the old row before rewriting it.
func TestHealDirectEraConfigs(t *testing.T) {
	ctx := context.Background()

	// fetchConfigByName reads a provider_configs row back by name.
	fetchConfigByName := func(t *testing.T, eng *Engine, name string) *repository.ProviderConfig {
		t.Helper()
		pc, err := repository.NewProviderConfigRepo(eng.GlobalDB).GetByName(ctx, name)
		require.NoError(t, err)
		return pc
	}

	// bindCorp inserts a corp record (agents.corp_id is FK-constrained) and
	// binds the engine to it, mirroring the repo-level setup used by the
	// existing engine tests (e.g. onboarding_test.go).
	bindCorp := func(t *testing.T, eng *Engine) string {
		t.Helper()
		corp := &repository.Corp{Name: "HealCorp", Mission: "testing", Config: "{}"}
		require.NoError(t, repository.NewCorpRepo(eng.GlobalDB).Create(ctx, corp))
		eng.corpID = corp.ID
		return corp.ID
	}

	t.Run("provider config migrates to langchain with derived partner", func(t *testing.T) {
		eng := newPartnerTestEngine(t)

		// Direct-era row: type=openai, config carries api_key_encrypted and
		// base_url, no partner key (direct-era binaries never wrote one).
		insertPlainConfig(t, eng.GlobalDB, "direct-openai", "openai",
			"sk-oai-heal", "https://proxy.oai.heal", true)

		before := fetchConfigByName(t, eng, "direct-openai")
		var beforeCfg map[string]string
		require.NoError(t, json.Unmarshal([]byte(before.Config), &beforeCfg))
		require.NotEmpty(t, beforeCfg["api_key_encrypted"])
		require.Empty(t, beforeCfg["partner"], "fixture must not pre-set a partner")

		eng.healDirectEraConfigs(ctx)

		after := fetchConfigByName(t, eng, "direct-openai")
		assert.Equal(t, "langchain", after.Type, "row must be re-typed to langchain")
		var afterCfg map[string]string
		require.NoError(t, json.Unmarshal([]byte(after.Config), &afterCfg))
		assert.Equal(t, "openai", afterCfg["partner"],
			"partner must be derived from the old type name")
		assert.Equal(t, beforeCfg["api_key_encrypted"], afterCfg["api_key_encrypted"],
			"encrypted key must survive the migration byte-for-byte")
		assert.Equal(t, "https://proxy.oai.heal", afterCfg["base_url"],
			"base_url must survive the migration")

		// The migrated ciphertext must still decrypt with the engine's key.
		ek, err := eng.EncryptionKeyRepo.Get(ctx)
		require.NoError(t, err)
		plain, err := crypto.Decrypt(ek.PrivateKey, afterCfg["api_key_encrypted"])
		require.NoError(t, err)
		assert.Equal(t, "sk-oai-heal", plain)
	})

	t.Run("agents migrate to langchain with derived partner", func(t *testing.T) {
		eng := newPartnerTestEngine(t)
		corpID := bindCorp(t, eng)

		// gemini agent with no partner in its config JSON.
		require.NoError(t, eng.agentRepo.Create(ctx, &repository.Agent{
			ID: "agent-gem", CorpID: corpID, Name: "GemAgent", Role: "dev", Level: "IC",
			Provider: "gemini", Config: `{"max_turns":5}`,
		}))
		// ollama agent that already carries an explicit partner — the heal
		// must re-point the provider but NOT overwrite the existing partner.
		require.NoError(t, eng.agentRepo.Create(ctx, &repository.Agent{
			ID: "agent-oll", CorpID: corpID, Name: "OllAgent", Role: "dev", Level: "IC",
			Provider: "ollama", Config: `{"partner":"anthropic"}`,
		}))

		eng.healDirectEraConfigs(ctx)

		gem, err := eng.agentRepo.GetByID(ctx, "agent-gem")
		require.NoError(t, err)
		assert.Equal(t, "langchain", gem.Provider)
		var gemCfg map[string]any
		require.NoError(t, json.Unmarshal([]byte(gem.Config), &gemCfg))
		assert.Equal(t, "gemini", gemCfg["partner"],
			"partner must be derived from the old provider name")
		assert.Equal(t, float64(5), gemCfg["max_turns"],
			"unrelated config keys must survive the rewrite")

		oll, err := eng.agentRepo.GetByID(ctx, "agent-oll")
		require.NoError(t, err)
		assert.Equal(t, "langchain", oll.Provider)
		var ollCfg map[string]any
		require.NoError(t, json.Unmarshal([]byte(oll.Config), &ollCfg))
		assert.Equal(t, "anthropic", ollCfg["partner"],
			"an existing non-empty partner must not be overwritten")
	})

	t.Run("second run changes nothing", func(t *testing.T) {
		eng := newPartnerTestEngine(t)
		corpID := bindCorp(t, eng)
		cfgRepo := repository.NewProviderConfigRepo(eng.GlobalDB)

		// Mix of direct-era rows: one with a key (openai), one keyless with
		// only a base_url (ollama), plus a direct-era agent.
		insertPlainConfig(t, eng.GlobalDB, "idem-openai", "openai", "sk-idem", "https://idem.oai", true)
		require.NoError(t, cfgRepo.Create(ctx, &repository.ProviderConfig{
			Name: "idem-ollama", Type: "ollama",
			Config: `{"base_url":"http://localhost:11434"}`, Enabled: true,
		}))
		require.NoError(t, eng.agentRepo.Create(ctx, &repository.Agent{
			ID: "agent-idem", CorpID: corpID, Name: "IdemAgent", Role: "dev", Level: "IC",
			Provider: "openai", Config: `{}`,
		}))

		eng.healDirectEraConfigs(ctx)

		// Snapshot every row after the first heal as type|config strings.
		snapshot := func() map[string]string {
			t.Helper()
			out := map[string]string{}
			pcs, err := cfgRepo.List(ctx)
			require.NoError(t, err)
			for _, pc := range pcs {
				out["pc:"+pc.Name] = pc.Type + "|" + pc.Config
			}
			ags, err := eng.agentRepo.ListByCorpID(ctx, eng.corpID)
			require.NoError(t, err)
			for _, ag := range ags {
				out["ag:"+ag.ID] = ag.Provider + "|" + ag.Config
			}
			return out
		}
		first := snapshot()

		// Sanity: the first heal actually migrated everything.
		assert.Contains(t, first["pc:idem-openai"], `"partner":"openai"`)
		assert.Contains(t, first["pc:idem-ollama"], `"partner":"ollama"`)
		assert.Contains(t, first["ag:agent-idem"], `"partner":"openai"`)

		// Second heal must be a byte-for-byte no-op.
		eng.healDirectEraConfigs(ctx)
		assert.Equal(t, first, snapshot(), "second heal run must not change any row")
	})
}
