package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// TestAsProviderTools_DerivesApprovalRequired pins the sensitive-tool flag as
// derived from toolPermissionMap: anything that is not a read (or has no map
// entry) is not sensitive, and only non-read mapped tools require approval.
func TestAsProviderTools_DerivesApprovalRequired(t *testing.T) {
	// Guard the representative cases so a future permission-map edit cannot
	// silently turn an execute/read case into an untested one.
	assert.Equal(t, engine.ActionExecute, toolPermissionMap["corpit_run_shell"].Action)
	assert.Equal(t, engine.ActionCreate, toolPermissionMap["corpit_create_task"].Action)
	assert.Equal(t, engine.ActionRead, toolPermissionMap["corpit_list_members"].Action)
	_, exists := toolPermissionMap["corpit_whoami"]
	assert.False(t, exists, "corpit_whoami must stay exempt from the permission map")

	env := mcNewEnv(t)
	defs := env.server.AsProviderTools(env.agents["CEO"].ID, "Alice", env.corp.ID, nil)
	byName := make(map[string]bool, len(defs))
	for _, def := range defs {
		byName[def.Name] = def.ApprovalRequired
	}

	for _, tc := range []struct {
		name string
		want bool
	}{
		{"corpit_run_shell", true},
		{"corpit_create_task", true},
		{"corpit_list_members", false},
		{"corpit_whoami", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := byName[tc.name]
			require.True(t, ok, "tool %q must be exposed by AsProviderTools", tc.name)
			assert.Equal(t, tc.want, got,
				"ApprovalRequired for %q must match its permission action", tc.name)
		})
	}
}
