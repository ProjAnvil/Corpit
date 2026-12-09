package mcp

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The board pool: any agent lists unowned cards and claims one. ICs hold no
// task.assign permission, so claiming must work through the update tier.

func TestMcToolListOpenTasks(t *testing.T) {
	t.Run("task manager unavailable", func(t *testing.T) {
		s := mcBareServer()
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_list_open_tasks", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task manager not available")
	})

	t.Run("lists unowned cards and filters by room", func(t *testing.T) {
		env := mcNewEnv(t)
		ctx := context.Background()
		roomID := mcSetupRoom(t, env, "pool-room", "CEO")
		otherRoom := mcSetupRoom(t, env, "other-room", "CEO")
		task, err := env.eng.TaskManager.CreateTask(ctx, "unowned", "", env.agents["CEO"].ID, 2, roomID)
		require.NoError(t, err)

		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_list_open_tasks", nil)
		require.NoError(t, err)
		tasks, ok := res["tasks"].([]map[string]any)
		require.True(t, ok)
		require.Len(t, tasks, 1)
		assert.Equal(t, task.ID, tasks[0]["task_id"])
		assert.Equal(t, 1, res["count"])

		res, err = mcCall(t, env.server, env.mcSession("IC1"), "corpit_list_open_tasks",
			map[string]any{"room_id": otherRoom})
		require.NoError(t, err)
		assert.Empty(t, res["tasks"])
	})
}

func TestMcToolClaimTask(t *testing.T) {
	t.Run("task_id required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_claim_task", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task_id is required")
	})

	t.Run("IC claims a pool card once", func(t *testing.T) {
		env := mcNewEnv(t)
		ctx := context.Background()
		roomID := mcSetupRoom(t, env, "claim-room", "CEO")
		task, err := env.eng.TaskManager.CreateTask(ctx, "claimable", "", env.agents["CEO"].ID, 2, roomID)
		require.NoError(t, err)

		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_claim_task",
			map[string]any{"task_id": task.ID})
		require.NoError(t, err)
		assert.Equal(t, "assigned", res["status"])
		assert.Equal(t, env.agents["IC1"].ID, res["assigned_to"])

		// A second claim loses.
		_, err = mcCall(t, env.server, env.mcSession("IC2"), "corpit_claim_task",
			map[string]any{"task_id": task.ID})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "already assigned")
	})
}
