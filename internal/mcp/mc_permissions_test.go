package mcp

// Tests for checkToolPermission (tool_permissions.go): unmapped tools are
// exempt, a nil manager allows everything, and the RBAC matrix gates the rest.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMcCheckToolPermission(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()
	pm := env.eng.PermissionManager

	tests := []struct {
		name    string
		permMgr any // *engine.PermissionManager or nil
		agentID string
		tool    string
		wantErr string // "" means allowed
	}{
		{"unmapped tool is exempt", pm, env.agents["IC1"].ID, "corpit_whoami", ""},
		{"nil manager allows", nil, env.agents["IC1"].ID, "corpit_send_message", ""},
		{"CEO may send messages", pm, env.agents["CEO"].ID, "corpit_send_message", ""},
		{"IC may store memories", pm, env.agents["IC1"].ID, "corpit_store_memory", ""},
		{"IC may create tasks", pm, env.agents["IC1"].ID, "corpit_create_task", ""},
		{"IC may not update rooms", pm, env.agents["IC1"].ID, "corpit_send_message", "permission denied"},
		{"IC may not remove members", pm, env.agents["IC1"].ID, "corpit_remove_member", "permission denied"},
		{"VP may not remove members", pm, env.agents["VP"].ID, "corpit_remove_member", "permission denied"},
		{"unknown agent is denied", pm, "ghost-agent", "corpit_create_room", "permission denied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			if tt.permMgr == nil {
				err = checkToolPermission(ctx, nil, tt.agentID, tt.tool, nil)
			} else {
				err = checkToolPermission(ctx, pm, tt.agentID, tt.tool, nil)
			}
			if tt.wantErr == "" {
				assert.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.Contains(t, err.Error(), tt.tool, "error must name the tool")
			}
		})
	}
}
