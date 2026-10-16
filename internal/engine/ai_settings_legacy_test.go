package engine

// ai_settings_legacy_test.go — DSN_47 T19 (P2-E): GetAISettings reports how
// many agents still boot on the corp-level default engine (Provider == "").
// The count is computed on read and must also be 0 on the no-corp early
// return branch.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func TestCcAISettings_LegacyDefaultAgents(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)
	ctx := context.Background()

	// No agents at all → 0.
	s := eng.GetAISettings(ctx)
	assert.Equal(t, 0, s.LegacyDefaultAgents)

	// Two agents without an explicit provider + one with → 2.
	mk := func(name, prov string) {
		t.Helper()
		ag := &repository.Agent{
			CorpID: corp.ID, Name: name, Role: "Dev", Level: "IC",
			Provider: prov, Status: "idle",
		}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, ag))
	}
	mk("LegacyOne", "")
	mk("LegacyTwo", "")
	mk("ExplicitOne", "langchain")

	s = eng.GetAISettings(ctx)
	assert.Equal(t, 2, s.LegacyDefaultAgents)

	// No corp bound (early-return branch) → 0, even with legacy rows present.
	eng.SetCorpID("")
	s = eng.GetAISettings(ctx)
	assert.Equal(t, 0, s.LegacyDefaultAgents)
}
