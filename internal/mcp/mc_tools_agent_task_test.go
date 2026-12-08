package mcp

// Handler-level tests for the agent identity tools (tools_agent.go) and the
// task tools (tools_task.go).

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ─── corpit_whoami ──────────────────────────────────────────────────

func TestMcToolWhoami(t *testing.T) {
	t.Run("success returns identity", func(t *testing.T) {
		env := mcNewEnv(t)
		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_whoami", map[string]any{})
		require.NoError(t, err)
		assert.Equal(t, env.agents["IC1"].ID, res["agent_id"])
		assert.Equal(t, "Bob", res["name"])
		assert.Equal(t, "SWE", res["role"])
		assert.Equal(t, "IC", res["level"])
		assert.Equal(t, env.depts["eng"].ID, res["department"])
		assert.NotEmpty(t, res["status"])
	})

	t.Run("unknown agent errors", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, &Session{AgentID: "ghost"}, "corpit_whoami", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "agent not found")
	})
}

// ─── corpit_list_departments / corpit_list_colleagues ───────────────

func TestMcToolListDepartments(t *testing.T) {
	env := mcNewEnv(t)
	res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_list_departments", map[string]any{})
	require.NoError(t, err)
	depts, ok := res["departments"].([]map[string]any)
	require.True(t, ok)
	assert.Len(t, depts, len(env.depts))
	assert.Equal(t, len(env.depts), res["total"])

	ids := make(map[string]bool, len(depts))
	for _, d := range depts {
		assert.NotEmpty(t, d["department_type"])
		assert.NotEmpty(t, d["name"])
		assert.Contains(t, d, "description")
		ids[d["department_type"].(string)] = true
	}
	assert.True(t, ids[env.depts["eng"].ID], "engineering type must be listed")
	assert.True(t, ids[env.depts["sales"].ID], "sales type must be listed")
}

func TestMcToolListColleagues(t *testing.T) {
	env := mcNewEnv(t)
	res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_list_colleagues",
		map[string]any{"department_type": env.depts["eng"].ID})
	require.NoError(t, err)
	assert.Equal(t, env.depts["eng"].ID, res["department_type"])
	assert.Equal(t, "Engineering", res["department"])

	agents, ok := res["agents"].([]map[string]any)
	require.True(t, ok)
	assert.Len(t, agents, 4, "only the engineering department is returned")
	assert.Equal(t, 4, res["total"])
	for _, a := range agents {
		assert.NotEmpty(t, a["agent_id"])
		assert.NotEmpty(t, a["name"])
		assert.NotEmpty(t, a["role"])
		assert.NotEmpty(t, a["level"])
		assert.NotEqual(t, "Carol", a["name"], "sales agent must not leak in")
	}
}

func TestMcToolListColleagues_DepartmentNameAlias(t *testing.T) {
	env := mcNewEnv(t)
	res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_list_colleagues",
		map[string]any{"department_type": "sales"})
	require.NoError(t, err)
	assert.Equal(t, env.depts["sales"].ID, res["department_type"])
	agents := res["agents"].([]map[string]any)
	require.Len(t, agents, 1)
	assert.Equal(t, "Carol", agents[0]["name"])
}

func TestMcToolListColleagues_RequiresDepartmentType(t *testing.T) {
	env := mcNewEnv(t)
	for _, args := range []map[string]any{nil, {}, {"department_type": "  "}} {
		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_list_colleagues", args)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "department_type is required")
	}
}

func TestMcToolListColleagues_UnknownDepartment(t *testing.T) {
	env := mcNewEnv(t)
	_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_list_colleagues",
		map[string]any{"department_type": "ghost-dept"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown department_type")
}

func TestMcToolListColleagues_CrossCorpDepartmentRejected(t *testing.T) {
	env := mcNewEnv(t)
	// A department ID from another corp must not resolve through this corp's roster.
	otherCorp := &repository.Corp{Name: "OtherCorp", Mission: "foreign", Config: "{}"}
	require.NoError(t, repository.NewCorpRepo(env.db.DB).Create(context.Background(), otherCorp))
	other := &repository.Department{CorpID: otherCorp.ID, Name: "Foreign"}
	require.NoError(t, repository.NewDeptRepo(env.db.DB).Create(context.Background(), other))
	_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_list_colleagues",
		map[string]any{"department_type": other.ID})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown department_type")
}

// ─── corpit_get_agent_status ────────────────────────────────────────

func TestMcToolGetAgentStatus(t *testing.T) {
	t.Run("agent_id required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_get_agent_status", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "agent_id is required")
	})

	t.Run("unknown agent errors", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_get_agent_status",
			map[string]any{"agent_id": "ghost"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "agent not found")
	})

	t.Run("success", func(t *testing.T) {
		env := mcNewEnv(t)
		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_get_agent_status",
			map[string]any{"agent_id": env.agents["IC1"].ID})
		require.NoError(t, err)
		assert.Equal(t, env.agents["IC1"].ID, res["agent_id"])
		assert.Equal(t, "Bob", res["name"])
		assert.Equal(t, "SWE", res["role"])
	})
}

// ─── task tools ─────────────────────────────────────────────────────

func TestMcToolCreateTask(t *testing.T) {
	t.Run("task manager unavailable", func(t *testing.T) {
		s := mcBareServer()
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_create_task",
			map[string]any{"title": "t"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task manager not available")
	})

	t.Run("room context required", func(t *testing.T) {
		env := mcNewEnv(t)
		ag := mcAddAgent(t, env, "fresh7", "Fresh7", "SWE", "IC", "eng")
		_, err := mcCall(t, env.server, &Session{AgentID: ag.ID}, "corpit_create_task",
			map[string]any{"title": "t"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task requires a room context")
	})

	t.Run("success with explicit room and priority", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "task-room", "CEO")
		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_create_task",
			map[string]any{"title": "ship it", "description": "d", "priority": float64(1), "room_id": roomID})
		require.NoError(t, err)
		assert.NotEmpty(t, res["task_id"])
		assert.Equal(t, "ship it", res["title"])
		assert.Equal(t, roomID, res["room_id"])
		assert.Equal(t, "created", res["status"])
	})
}

func TestMcToolCreateSubtask(t *testing.T) {
	t.Run("task manager unavailable", func(t *testing.T) {
		s := mcBareServer()
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_create_subtask",
			map[string]any{"parent_task_id": "p", "title": "t"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task manager not available")
	})

	t.Run("success creates child task", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "sub-room", "CEO")
		parent, err := env.eng.TaskManager.CreateTask(context.Background(), "parent", "", env.agents["CEO"].ID, 3, roomID)
		require.NoError(t, err)

		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_create_subtask",
			map[string]any{"parent_task_id": parent.ID, "title": "child", "priority": float64(2)})
		require.NoError(t, err)
		assert.NotEmpty(t, res["task_id"])
		assert.Equal(t, parent.ID, res["parent_id"])
		assert.Equal(t, "child", res["title"])
	})
}

func TestMcToolUpdateTaskStatus(t *testing.T) {
	t.Run("task manager unavailable", func(t *testing.T) {
		s := mcBareServer()
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_update_task_status",
			map[string]any{"task_id": "t", "status": "blocked"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task manager not available")
	})

	t.Run("both fields required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_update_task_status",
			map[string]any{"task_id": "t"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task_id and status are required")
	})

	t.Run("success updates status", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "upd-room", "CEO")
		task, err := env.eng.TaskManager.CreateTask(context.Background(), "to-update", "", env.agents["CEO"].ID, 3, roomID)
		require.NoError(t, err)
		require.NoError(t, env.eng.TaskManager.AssignTask(context.Background(), task.ID, env.agents["IC1"].ID))
		// The system starts work; the agent reports the outcome.
		require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(context.Background(), task.ID, "in_progress", "system"))

		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_update_task_status",
			map[string]any{"task_id": task.ID, "status": "blocked"})
		require.NoError(t, err)
		assert.Equal(t, task.ID, res["task_id"])
		assert.Equal(t, "blocked", res["status"])
	})

	t.Run("in_progress is system-managed", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_update_task_status",
			map[string]any{"task_id": "t", "status": "in_progress"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "system-managed")
	})
}

func TestMcToolAssignTask(t *testing.T) {
	t.Run("task manager unavailable", func(t *testing.T) {
		s := mcBareServer()
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_assign_task",
			map[string]any{"task_id": "t", "agent_id": "b"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task manager not available")
	})

	t.Run("both fields required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_assign_task",
			map[string]any{"task_id": "t"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task_id and agent_id are required")
	})

	t.Run("success assigns", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "asg-room", "CEO")
		task, err := env.eng.TaskManager.CreateTask(context.Background(), "to-assign", "", env.agents["CEO"].ID, 3, roomID)
		require.NoError(t, err)

		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_assign_task",
			map[string]any{"task_id": task.ID, "agent_id": env.agents["IC1"].ID})
		require.NoError(t, err)
		assert.Equal(t, env.agents["IC1"].ID, res["assigned_to"])

		// And list_my_tasks now returns it.
		list, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_list_my_tasks", map[string]any{})
		require.NoError(t, err)
		tasks, ok := list["tasks"].([]map[string]any)
		require.True(t, ok)
		require.Len(t, tasks, 1)
		assert.Equal(t, task.ID, tasks[0]["task_id"])
		assert.Equal(t, "to-assign", tasks[0]["title"])
		assert.Equal(t, env.agents["CEO"].ID, tasks[0]["created_by"])
	})
}

func TestMcToolListMyTasks(t *testing.T) {
	t.Run("task manager unavailable", func(t *testing.T) {
		s := mcBareServer()
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_list_my_tasks", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task manager not available")
	})

	t.Run("empty list succeeds", func(t *testing.T) {
		env := mcNewEnv(t)
		res, err := mcCall(t, env.server, env.mcSession("VP"), "corpit_list_my_tasks", nil)
		require.NoError(t, err)
		assert.Empty(t, res["tasks"])
	})
}
