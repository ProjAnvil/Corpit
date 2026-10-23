package engine_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/internal/templates"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeedCorpFromTemplate_GameStudio(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "game-studio", "Pixel Forge", "做能被记住的独立游戏", nil))

	corps, err := repository.NewCorpRepo(db.DB).List(ctx)
	require.NoError(t, err)
	require.Len(t, corps, 1)
	assert.Equal(t, "game-studio", corps[0].TemplateID, "the corp must remember which template built it")

	depts, err := repository.NewDeptRepo(db.DB).ListByCorpID(ctx, corps[0].ID)
	require.NoError(t, err)
	assert.Len(t, depts, 4)

	roles, err := eng.CorpManager.ListRoleTemplates(ctx, corps[0].ID)
	require.NoError(t, err)
	assert.Len(t, roles, 12)

	agents, err := repository.NewAgentRepo(db.DB).ListByCorpID(ctx, corps[0].ID)
	require.NoError(t, err)
	assert.Len(t, agents, 5)

	agentRoles := map[string]string{}
	for _, a := range agents {
		agentRoles[a.Name] = a.Role
	}
	assert.Equal(t, "制作人", agentRoles["Iris Lin"])
	assert.Equal(t, "主设计师", agentRoles["Marcus Zhao"])
	assert.Equal(t, "客户端工程师", agentRoles["Nora Kim"])
}

// TestSyncRoleTemplates_DoesNotLeakAcrossTemplates is the regression guard for
// the bug that made multi-template support impossible: syncing used to push the
// IT studio's 16 roles into every corp, whatever the corp actually was.
func TestSyncRoleTemplates_DoesNotLeakAcrossTemplates(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "game-studio", "Pixel Forge", "做游戏", nil))
	require.NoError(t, eng.SyncRoleTemplates(ctx))

	roles, err := eng.CorpManager.ListRoleTemplates(ctx, eng.CorpID())
	require.NoError(t, err)

	names := make(map[string]bool, len(roles))
	for _, r := range roles {
		names[r.Name] = true
	}
	assert.Len(t, roles, 12, "sync must not pull in roles from another template")
	assert.True(t, names["gameplay-engineer"])
	assert.False(t, names["backend-engineer"], "an IT role must never appear in a game studio")
	assert.False(t, names["data-engineer"], "an IT role must never appear in a game studio")
}

func TestSyncRoleTemplates_LegacyCorpFallsBackToDefault(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	// Reproduce a corp predating the template registry: an empty template_id.
	_, err := db.DB.ExecContext(ctx,
		`INSERT INTO corps (id, name, mission, template_id, config) VALUES (?, ?, ?, ?, ?)`,
		"legacy-corp", "Legacy Co", "old company", "", "")
	require.NoError(t, err)
	eng.SetCorpID("legacy-corp")

	require.NoError(t, eng.SyncRoleTemplates(ctx))

	roles, err := eng.CorpManager.ListRoleTemplates(ctx, "legacy-corp")
	require.NoError(t, err)
	assert.Len(t, roles, 16, "a corp with no template id must sync as it-studio")
}

func TestSeedCorpFromTemplate_UnknownIDIsRejected(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	err := eng.SeedCorpFromTemplate(ctx, "law-firm", "Nope", "should not exist", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "resolve corp template")

	corps, err := repository.NewCorpRepo(db.DB).List(ctx)
	require.NoError(t, err)
	assert.Empty(t, corps, "a bad template id must not leave a half-built corp behind")
}

func TestSeedCorpFromTemplate_EmptyIDUsesDefault(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedCorpFromTemplate(ctx, "", "Bare Corp", "no template given", nil))

	corps, err := repository.NewCorpRepo(db.DB).List(ctx)
	require.NoError(t, err)
	require.Len(t, corps, 1)
	assert.Equal(t, templates.DefaultID, corps[0].TemplateID)
}

func TestSeedCorpFromWizard_UsesDefaultTemplate(t *testing.T) {
	eng, db := newTestEngine(t)
	ctx := context.Background()

	require.NoError(t, eng.SeedCorpFromWizard(ctx, "Wizard Corp", "from the wizard", nil))

	corps, err := repository.NewCorpRepo(db.DB).List(ctx)
	require.NoError(t, err)
	require.Len(t, corps, 1)
	assert.Equal(t, "it-studio", corps[0].TemplateID,
		"the wizard keeps its historical behaviour so existing callers are unaffected")
}

// TestEveryTemplate_SeedsAndSyncsCleanly walks all shipped templates through
// the real seed-then-restart cycle.
func TestEveryTemplate_SeedsAndSyncsCleanly(t *testing.T) {
	all, err := templates.All()
	require.NoError(t, err)

	for _, tmpl := range all {
		t.Run(tmpl.ID, func(t *testing.T) {
			eng, db := newTestEngine(t)
			ctx := context.Background()

			require.NoError(t, eng.SeedCorpFromTemplate(ctx, tmpl.ID, "Corp-"+tmpl.ID, tmpl.Mission, nil))

			corpID := eng.CorpID()
			require.NotEmpty(t, corpID)

			depts, err := repository.NewDeptRepo(db.DB).ListByCorpID(ctx, corpID)
			require.NoError(t, err)
			assert.Len(t, depts, len(tmpl.Departments))

			agents, err := repository.NewAgentRepo(db.DB).ListByCorpID(ctx, corpID)
			require.NoError(t, err)
			assert.Len(t, agents, len(tmpl.Team))

			// Every seeded agent must carry the persona its role defines.
			personaByRole := make(map[string]string, len(tmpl.Roles))
			for _, r := range tmpl.Roles {
				personaByRole[r.DisplayName] = r.Persona
			}
			for _, a := range agents {
				var cfg config.AgentConfig
				require.NoError(t, json.Unmarshal([]byte(a.Config), &cfg))
				want, ok := personaByRole[a.Role]
				require.True(t, ok, "agent %s has role %s which is not in the template", a.Name, a.Role)
				assert.NotEmpty(t, cfg.Personality.Persona, "agent %s seeded without a persona", a.Name)
				assert.Equal(t, want, cfg.Personality.Persona, "agent %s persona drifted from its role", a.Name)
			}

			// Simulate a restart: syncing must not change the role set.
			require.NoError(t, eng.SyncRoleTemplates(ctx))
			roles, err := eng.CorpManager.ListRoleTemplates(ctx, corpID)
			require.NoError(t, err)
			assert.Len(t, roles, len(tmpl.Roles))
			for _, r := range roles {
				assert.NotEmpty(t, r.Personality, "role %s synced without a persona", r.Name)
			}
		})
	}
}

// TestEveryTemplate_HasAReportingChain guards the delegation path: a
// one-person company still needs someone to delegate through.
func TestEveryTemplate_HasAReportingChain(t *testing.T) {
	all, err := templates.All()
	require.NoError(t, err)

	for _, tmpl := range all {
		t.Run(tmpl.ID, func(t *testing.T) {
			eng, _ := newTestEngine(t)
			ctx := context.Background()
			require.NoError(t, eng.SeedCorpFromTemplate(ctx, tmpl.ID, "Corp-"+tmpl.ID, "m", nil))

			agents, err := eng.OrgManager.ListAgents(ctx)
			require.NoError(t, err)

			byID := make(map[string]*repository.Agent, len(agents))
			for _, a := range agents {
				byID[a.ID] = a
			}
			managers := 0
			for _, a := range agents {
				if a.ReportsTo == "" {
					continue
				}
				_, ok := byID[a.ReportsTo]
				require.True(t, ok, "agent %s reports to a missing id", a.Name)
				assert.NotEqual(t, a.ID, a.ReportsTo, "agent %s must not report to itself", a.Name)
				managers++
			}
			assert.Positive(t, managers, "template %s seeded a flat org with no reporting lines", tmpl.ID)
		})
	}
}
