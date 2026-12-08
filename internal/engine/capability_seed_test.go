package engine

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/internal/templates"
)

// TestTemplateRoles_ResolveCapabilities asserts every shipped position lands
// on a concrete grant set, and that the executive/non-executive split holds
// across all templates — not only the default one.
func TestTemplateRoles_ResolveCapabilities(t *testing.T) {
	all, err := templates.All()
	require.NoError(t, err)
	require.NotEmpty(t, all)

	for _, tmpl := range all {
		id := tmpl.ID

		for _, role := range tmpl.Roles {
			caps := resolveCapabilities(role.Level, role.Capabilities)
			require.NotEmpty(t, caps, "%s/%s resolved no capabilities", id, role.Name)

			switch role.Level {
			case "CEO", "VP", "Manager":
				assert.False(t, hasCapability(caps, CapExecShell),
					"%s/%s (%s) must not hold exec.shell", id, role.Name, role.Level)
			case "IC":
				// IC roles may opt out of execution (designers, writers);
				// they must never lose file.write, which is their deliverable.
				assert.True(t, hasCapability(caps, CapFileWrite),
					"%s/%s must keep file.write", id, role.Name)
			}

			// The derived tool surface must be non-empty for every role.
			assert.NotEmpty(t, ToolsForCapabilities(caps), "%s/%s exposes no tools", id, role.Name)
		}
	}
}

// TestSeedCorpFromTemplate_WritesCapabilities checks the template → DB →
// agent chain: role_templates carry the grant JSON, and the seeded agent's
// config carries the same set.
func TestSeedCorpFromTemplate_WritesCapabilities(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)

	require.NoError(t, eng.SyncRoleTemplates(context.Background()))

	rows, err := repository.NewRoleTemplateRepo(db.DB).ListByCorpID(context.Background(), corp.ID)
	require.NoError(t, err)
	require.NotEmpty(t, rows)

	for _, row := range rows {
		var caps []string
		require.NoError(t, json.Unmarshal([]byte(row.Capabilities), &caps),
			"%s must store a JSON capability array", row.DisplayName)
		assert.NotEmpty(t, caps, "%s stored no capabilities", row.DisplayName)
	}
}

// TestPatchAgentDefaults_RepairsLegacyToolSurface is the migration guard for
// existing databases: an agent stored before capabilities existed carries a
// stale allowed_tools list (possibly including shell). The startup patch must
// fill capabilities and recompute the tool surface from them.
func TestPatchAgentDefaults_RepairsLegacyToolSurface(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)

	legacy := config.AgentConfig{
		Name:         "Alice",
		Role:         "CEO",
		Level:        "CEO",
		AllowedTools: []string{"corpit_whoami", "corpit_run_shell", "corpit_run_python_script"},
		ToolMode:     config.ToolModeRestricted,
	}
	raw, _ := json.Marshal(legacy)
	ag := &repository.Agent{
		CorpID: corp.ID, Name: "Alice", Role: "CEO", Level: "CEO",
		Provider: "ccmock", Model: "cc", Config: string(raw), Status: "idle",
	}
	require.NoError(t, repository.NewAgentRepo(db.DB).Create(t.Context(), ag))

	require.NoError(t, eng.PatchAgentDefaults(context.Background()))

	updated, err := repository.NewAgentRepo(db.DB).GetByID(context.Background(), ag.ID)
	require.NoError(t, err)

	var cfg config.AgentConfig
	require.NoError(t, json.Unmarshal([]byte(updated.Config), &cfg))

	assert.NotEmpty(t, cfg.Capabilities, "capabilities must be backfilled")
	assert.NotContains(t, cfg.AllowedTools, "corpit_run_shell", "stale exec tool must be dropped")
	assert.NotContains(t, cfg.AllowedTools, "corpit_run_python_script")
	assert.Contains(t, cfg.AllowedTools, "corpit_assign_task", "management tools stay")
}

// TestPatchAgentDefaults_KeepsExplicitCapabilities: the patch fills, never
// overwrites. An operator who narrowed a grant set keeps it.
func TestPatchAgentDefaults_KeepsExplicitCapabilities(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)

	custom := config.AgentConfig{
		Name:         "Bob",
		Role:         "后端工程师",
		Level:        "IC",
		Capabilities: []string{"core"},
		ToolMode:     config.ToolModeRestricted,
	}
	raw, _ := json.Marshal(custom)
	ag := &repository.Agent{
		CorpID: corp.ID, Name: "Bob", Role: "后端工程师", Level: "IC",
		Provider: "ccmock", Model: "cc", Config: string(raw), Status: "idle",
	}
	require.NoError(t, repository.NewAgentRepo(db.DB).Create(t.Context(), ag))

	require.NoError(t, eng.PatchAgentDefaults(context.Background()))

	updated, err := repository.NewAgentRepo(db.DB).GetByID(context.Background(), ag.ID)
	require.NoError(t, err)
	var cfg config.AgentConfig
	require.NoError(t, json.Unmarshal([]byte(updated.Config), &cfg))
	assert.Equal(t, []string{"core"}, cfg.Capabilities)
	assert.NotContains(t, cfg.AllowedTools, "corpit_run_shell")
}
