package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// corpit_get_task_result is the polling endpoint for agents: a delegator
// checks how a task it handed off is going without blocking on the work.

// mcAssignedTask creates a task in a room shared by creatorKey and the
// assignee, and assigns it.
func mcAssignedTask(t *testing.T, env *mcTestEnv, creatorKey, assigneeKey string) *repository.Task {
	t.Helper()
	ctx := t.Context()
	roomID := mcSetupRoom(t, env, "result-room-"+creatorKey+assigneeKey, creatorKey, assigneeKey)
	task, err := env.eng.TaskManager.CreateTask(ctx, "Draft the spec", "", env.agents[creatorKey].ID, 2, roomID)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, env.agents[assigneeKey].ID))
	return task
}

func TestMcToolGetTaskResult_NotStarted(t *testing.T) {
	env := mcNewEnv(t)
	task := mcAssignedTask(t, env, "Manager", "IC1")

	res, err := mcCall(t, env.server, env.mcSession("Manager"), "corpit_get_task_result",
		map[string]any{"task_id": task.ID})
	require.NoError(t, err)

	assert.Equal(t, task.ID, res["task_id"])
	assert.Equal(t, "Draft the spec", res["title"])
	assert.Equal(t, "assigned", res["status"])
	assert.Equal(t, env.agents["IC1"].ID, res["assigned_to"])
	assert.Nil(t, res["latest_run"])
	assert.Contains(t, res["hint"], "Not started")
}

func TestMcToolGetTaskResult_RunningThenFinished(t *testing.T) {
	env := mcNewEnv(t)
	ctx := t.Context()
	task := mcAssignedTask(t, env, "Manager", "IC1")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, env.agents["IC1"].ID))
	run, err := env.eng.TaskManager.StartRun(ctx, task.ID, env.agents["IC1"].ID)
	require.NoError(t, err)

	res, err := mcCall(t, env.server, env.mcSession("Manager"), "corpit_get_task_result",
		map[string]any{"task_id": task.ID})
	require.NoError(t, err)
	latest, ok := res["latest_run"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "running", latest["status"])
	assert.Contains(t, res["hint"], "still working")

	require.NoError(t, env.eng.TaskManager.FinishRun(ctx, run, repository.TaskRunSucceeded, "Spec drafted in docs/spec.md", ""))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusCompleted, env.agents["IC1"].ID))

	res, err = mcCall(t, env.server, env.mcSession("Manager"), "corpit_get_task_result",
		map[string]any{"task_id": task.ID})
	require.NoError(t, err)
	assert.Equal(t, "completed", res["status"])
	latest, ok = res["latest_run"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "succeeded", latest["status"])
	assert.Equal(t, "Spec drafted in docs/spec.md", latest["report"])
	assert.NotEmpty(t, latest["finished_at"])
	assert.Nil(t, res["hint"], "a settled task needs no hint")
	assert.Nil(t, res["runs"], "history is opt-in")
}

func TestMcToolGetTaskResult_HistoryOnRequest(t *testing.T) {
	env := mcNewEnv(t)
	ctx := t.Context()
	task := mcAssignedTask(t, env, "Manager", "IC1")
	for _, outcome := range []repository.TaskRunStatus{repository.TaskRunFailed, repository.TaskRunSucceeded} {
		run, err := env.eng.TaskManager.StartRun(ctx, task.ID, env.agents["IC1"].ID)
		require.NoError(t, err)
		require.NoError(t, env.eng.TaskManager.FinishRun(ctx, run, outcome, "", ""))
	}

	res, err := mcCall(t, env.server, env.mcSession("Manager"), "corpit_get_task_result",
		map[string]any{"task_id": task.ID, "history": float64(50)})
	require.NoError(t, err)
	runs, ok := res["runs"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, runs, 2, "history is capped by what exists")
	assert.Equal(t, "succeeded", runs[0]["status"], "newest first")
	assert.Equal(t, "failed", runs[1]["status"])
}

func TestMcToolGetTaskResult_AccessRules(t *testing.T) {
	env := mcNewEnv(t)
	task := mcAssignedTask(t, env, "Manager", "IC1")

	for _, key := range []string{"Manager", "IC1"} {
		_, err := mcCall(t, env.server, env.mcSession(key), "corpit_get_task_result",
			map[string]any{"task_id": task.ID})
		assert.NoError(t, err, "%s (creator / assignee / room member) may read the result", key)
	}

	_, err := mcCall(t, env.server, env.mcSession("IC2"), "corpit_get_task_result",
		map[string]any{"task_id": task.ID})
	require.Error(t, err, "an unrelated colleague may not read the result")
	assert.Contains(t, err.Error(), "not allowed")
}

func TestMcToolGetTaskResult_InputErrors(t *testing.T) {
	t.Run("task manager unavailable", func(t *testing.T) {
		_, err := mcCall(t, mcBareServer(), &Session{AgentID: "a"}, "corpit_get_task_result",
			map[string]any{"task_id": "t"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task manager not available")
	})
	t.Run("task_id required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_get_task_result", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task_id is required")
	})
	t.Run("unknown task", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_get_task_result",
			map[string]any{"task_id": "missing"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "task not found")
	})
}

func TestMcToolGetTaskResult_IsPermissionMapped(t *testing.T) {
	perm, ok := toolPermissionMap["corpit_get_task_result"]
	require.True(t, ok, "reading task results is a task read, gated like list_my_tasks")
	assert.Equal(t, toolPermissionMap["corpit_list_my_tasks"], perm)
}

func TestMcToolCreateTask_Assignee(t *testing.T) {
	t.Run("assignee hands the deliverable over at creation", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "cta-room", "Manager", "IC1")

		res, err := mcCall(t, env.server, env.mcSession("Manager"), "corpit_create_task",
			map[string]any{"title": "Own deliverable", "room_id": roomID, "assignee": env.agents["IC1"].ID})
		require.NoError(t, err)
		assert.Equal(t, env.agents["IC1"].ID, res["assigned_to"])
		assert.Equal(t, "assigned", res["status"])

		got, err := env.eng.TaskManager.GetTask(t.Context(), res["task_id"].(string))
		require.NoError(t, err)
		assert.Equal(t, env.agents["IC1"].ID, got.AssignedTo)
	})

	t.Run("self-assignment is unlimited (owner decides what they own)", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "cap-room", "IC1")
		sess := env.mcSession("IC1")

		for i := range 4 {
			_, err := mcCall(t, env.server, sess, "corpit_create_task",
				map[string]any{"title": fmt.Sprintf("Self %d", i), "room_id": roomID, "assignee": env.agents["IC1"].ID})
			require.NoError(t, err)
		}
	})
}

func TestMcToolCreateSubtask_DelegationRules(t *testing.T) {
	t.Run("parent assignee must delegate to a colleague", func(t *testing.T) {
		env := mcNewEnv(t)
		task := mcAssignedTask(t, env, "Manager", "IC1")

		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_create_subtask",
			map[string]any{"parent_task_id": task.ID, "title": "My own step"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "assignee")

		_, err = mcCall(t, env.server, env.mcSession("IC1"), "corpit_create_subtask",
			map[string]any{"parent_task_id": task.ID, "title": "For me", "assignee": env.agents["IC1"].ID})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "someone else")

		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_create_subtask",
			map[string]any{"parent_task_id": task.ID, "title": "For Carol", "assignee": env.agents["IC2"].ID})
		require.NoError(t, err)
		assert.Equal(t, env.agents["IC2"].ID, res["assigned_to"])
	})

	t.Run("non-assignee may create without assignee (CEO flow)", func(t *testing.T) {
		env := mcNewEnv(t)
		task := mcAssignedTask(t, env, "Manager", "IC1")

		res, err := mcCall(t, env.server, env.mcSession("Manager"), "corpit_create_subtask",
			map[string]any{"parent_task_id": task.ID, "title": "Decomposed piece"})
		require.NoError(t, err)
		assert.Equal(t, "created", res["status"])

		// Duplicate open titles are rejected.
		_, err = mcCall(t, env.server, env.mcSession("Manager"), "corpit_create_subtask",
			map[string]any{"parent_task_id": task.ID, "title": "Decomposed piece"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "already exists")
	})
}

func TestMcToolGetTaskResult_HintsForUnownedAndBlockedTasks(t *testing.T) {
	env := mcNewEnv(t)
	ctx := t.Context()
	roomID := mcSetupRoom(t, env, "hint-room", "Manager", "IC1")

	unowned, err := env.eng.TaskManager.CreateTask(ctx, "Nobody's yet", "", env.agents["Manager"].ID, 2, roomID)
	require.NoError(t, err)
	res, err := mcCall(t, env.server, env.mcSession("Manager"), "corpit_get_task_result",
		map[string]any{"task_id": unowned.ID})
	require.NoError(t, err)
	assert.Contains(t, res["hint"], "no assignee")

	blocked := mcAssignedTask(t, env, "Manager", "IC2")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, blocked.ID, repository.TaskStatusInProgress, env.agents["IC2"].ID))
	run, err := env.eng.TaskManager.StartRun(ctx, blocked.ID, env.agents["IC2"].ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.FinishRun(ctx, run, repository.TaskRunFailed, "", "provider exploded"))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, blocked.ID, repository.TaskStatusBlocked, env.agents["IC2"].ID))

	res, err = mcCall(t, env.server, env.mcSession("Manager"), "corpit_get_task_result",
		map[string]any{"task_id": blocked.ID})
	require.NoError(t, err)
	assert.Contains(t, res["hint"], "Reassign")
	latest, ok := res["latest_run"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "provider exploded", latest["error"])
	assert.NotContains(t, latest, "report", "an empty report is omitted")
}

func TestMcToolGetTaskResult_RoomlessTask_OnlyCreatorAndAssignee(t *testing.T) {
	env := mcNewEnv(t)
	ctx := t.Context()
	task, err := env.eng.TaskManager.CreateTask(ctx, "Roomless", "", env.agents["Manager"].ID, 2, "")
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, env.agents["IC1"].ID))

	_, err = mcCall(t, env.server, env.mcSession("IC1"), "corpit_get_task_result", map[string]any{"task_id": task.ID})
	assert.NoError(t, err)
	_, err = mcCall(t, env.server, env.mcSession("IC2"), "corpit_get_task_result", map[string]any{"task_id": task.ID})
	assert.Error(t, err, "without a room only the creator and the assignee may read it")
}

// The task-status tool is how an agent claims completion; declared
// deliverables must exist before the claim is accepted.

func TestMcToolUpdateTaskStatus_CompletionGatedOnDeliverables(t *testing.T) {
	env := mcNewEnv(t)
	ctx := t.Context()
	roomID := mcSetupRoom(t, env, "gate-room", "Manager", "IC1")
	task, err := env.eng.TaskManager.CreateTaskWithArtifacts(ctx, "Ship the doc", "", env.agents["Manager"].ID, 2, roomID,
		[]string{"docs/out.md"})
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, env.agents["IC1"].ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, env.agents["IC1"].ID))

	_, err = mcCall(t, env.server, env.mcSession("IC1"), "corpit_update_task_status",
		map[string]any{"task_id": task.ID, "status": "completed"})
	require.Error(t, err, "a completion claim without the deliverable is rejected")
	assert.Contains(t, err.Error(), "docs/out.md")
	got, err := env.eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusInProgress, got.Status)

	scope, err := env.eng.ResolveAgentScopeDir(ctx, env.agents["IC1"].ID)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(scope, "docs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(scope, "docs", "out.md"), []byte("done"), 0o644))

	res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_update_task_status",
		map[string]any{"task_id": task.ID, "status": "completed"})
	require.NoError(t, err)
	assert.Equal(t, "in_review", res["status"], "a completion claim lands in review, not completed")
	assert.Contains(t, res["note"], "review")
}

func TestMcToolUpdateTaskStatus_NonCompletionIsNotGated(t *testing.T) {
	env := mcNewEnv(t)
	ctx := t.Context()
	roomID := mcSetupRoom(t, env, "gate-room-2", "Manager", "IC1")
	task, err := env.eng.TaskManager.CreateTaskWithArtifacts(ctx, "Blocked doc", "", env.agents["Manager"].ID, 2, roomID,
		[]string{"docs/never.md"})
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, env.agents["IC1"].ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, env.agents["IC1"].ID))

	_, err = mcCall(t, env.server, env.mcSession("IC1"), "corpit_update_task_status",
		map[string]any{"task_id": task.ID, "status": "blocked"})
	assert.NoError(t, err, "only completion claims are checked against deliverables")
}

func TestMcToolUpdateTaskStatus_RecordsActor(t *testing.T) {
	env := mcNewEnv(t)
	task := mcAssignedTask(t, env, "Manager", "IC1")
	var actor string
	// A completion claim lands in review, announced as task.updated.
	env.eng.EventBus.Subscribe(engine.EventTaskUpdated, func(e engine.Event) {
		if data, ok := e.Data.(map[string]string); ok && data["task_id"] == task.ID {
			actor = data["actor"]
		}
	})

	_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_update_task_status",
		map[string]any{"task_id": task.ID, "status": "completed"})
	require.NoError(t, err)
	assert.Equal(t, env.agents["IC1"].ID, actor, "the audit trail must say which agent moved the task")
}

func TestMcToolUpdatePlan(t *testing.T) {
	t.Run("assignee publishes and updates the plan", func(t *testing.T) {
		env := mcNewEnv(t)
		task := mcAssignedTask(t, env, "Manager", "IC1")

		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_update_plan",
			map[string]any{"task_id": task.ID, "steps": []any{
				map[string]any{"title": "调研", "status": "done"},
				map[string]any{"title": "实现", "status": "in_progress"},
				map[string]any{"title": "测试"},
			}})
		require.NoError(t, err)
		steps, ok := res["steps"].([]map[string]any)
		require.True(t, ok)
		require.Len(t, steps, 3)
		assert.Equal(t, "调研", steps[0]["title"])
		assert.Equal(t, "done", steps[0]["status"])
		assert.Equal(t, "pending", steps[2]["status"], "an omitted status defaults to pending")

		got, err := env.eng.TaskManager.ListSteps(t.Context(), task.ID)
		require.NoError(t, err)
		assert.Len(t, got, 3, "the call itself persisted the plan to the board")
	})

	t.Run("only the assignee", func(t *testing.T) {
		env := mcNewEnv(t)
		task := mcAssignedTask(t, env, "Manager", "IC1")
		_, err := mcCall(t, env.server, env.mcSession("IC2"), "corpit_update_plan",
			map[string]any{"task_id": task.ID, "steps": []any{map[string]any{"title": "x"}}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "only the assignee")
	})

	t.Run("two in_progress steps rejected", func(t *testing.T) {
		env := mcNewEnv(t)
		task := mcAssignedTask(t, env, "Manager", "IC1")
		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_update_plan",
			map[string]any{"task_id": task.ID, "steps": []any{
				map[string]any{"title": "a", "status": "in_progress"},
				map[string]any{"title": "b", "status": "in_progress"},
			}})
		require.Error(t, err)
	})
}

func TestMcToolReviewTask(t *testing.T) {
	env := mcNewEnv(t)
	ctx := t.Context()
	agentRepo := repository.NewAgentRepo(env.db.DB)
	setReportsTo(t, agentRepo, ctx, env.agents["IC1"], env.agents["Manager"].ID)

	task := mcAssignedTask(t, env, "Manager", "IC1")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, env.agents["IC1"].ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInReview, env.agents["IC1"].ID))

	_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_review_task",
		map[string]any{"task_id": task.ID, "decision": "approve"})
	require.Error(t, err, "the assignee cannot review their own task")

	_, err = mcCall(t, env.server, env.mcSession("IC2"), "corpit_review_task",
		map[string]any{"task_id": task.ID, "decision": "approve"})
	require.Error(t, err, "a peer is not in the chain of command")

	res, err := mcCall(t, env.server, env.mcSession("Manager"), "corpit_review_task",
		map[string]any{"task_id": task.ID, "decision": "approve"})
	require.NoError(t, err)
	assert.Equal(t, "completed", res["status"])

	task2, err := env.eng.TaskManager.CreateTask(ctx, "Rework", "", env.agents["Manager"].ID, 2, task.RoomID)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task2.ID, env.agents["IC1"].ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task2.ID, repository.TaskStatusInProgress, env.agents["IC1"].ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task2.ID, repository.TaskStatusInReview, env.agents["IC1"].ID))
	res, err = mcCall(t, env.server, env.mcSession("Manager"), "corpit_review_task",
		map[string]any{"task_id": task2.ID, "decision": "reject", "note": "redo"})
	require.NoError(t, err)
	assert.Equal(t, "assigned", res["status"])
}

// setReportsTo points an agent at its superior in the chain of command.
func setReportsTo(t *testing.T, repo *repository.AgentRepo, ctx context.Context, ag *repository.Agent, bossID string) {
	t.Helper()
	ag.ReportsTo = bossID
	require.NoError(t, repo.Update(ctx, ag))
}
