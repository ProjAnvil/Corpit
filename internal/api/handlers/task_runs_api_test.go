package handlers_test

import (
	"net/http"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Task results over HTTP: GET /tasks and GET /tasks/:id carry the latest
// background attempt, and GET /tasks/:id/runs serves the attempt history —
// the poll surface for the kanban and any external client.

// runFixture registers the runs route and records two attempts on a task:
// a failed one, then a succeeded one with a report.
func runFixture(t *testing.T) (*testEnv, *repository.Task) {
	t.Helper()
	env, ag, _, task := taskEnvFixture(t)
	env.app.Get("/api/v1/tasks/:id/runs", handlers.New(env.eng).ListTaskRuns)
	ctx := t.Context()

	failed, err := env.eng.TaskManager.StartRun(ctx, task.ID, ag.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.FinishRun(ctx, failed, repository.TaskRunFailed, "", "provider exploded"))
	ok, err := env.eng.TaskManager.StartRun(ctx, task.ID, ag.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.FinishRun(ctx, ok, repository.TaskRunSucceeded, "fixed the bug", ""))
	return env, task
}

func TestGetTaskEndpoint_IncludesLatestRun(t *testing.T) {
	env, task := runFixture(t)

	resp := doGet(t, env.app, "/api/v1/tasks/"+task.ID)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)

	latest, ok := body["latest_run"].(map[string]any)
	require.True(t, ok, "latest_run must be present once the task has run")
	assert.Equal(t, "succeeded", latest["status"])
	assert.Equal(t, "fixed the bug", latest["report"])
	assert.Equal(t, task.ID, latest["task_id"])
	assert.NotEmpty(t, latest["started_at"])
	assert.NotEmpty(t, latest["finished_at"])
}

func TestGetTaskEndpoint_NeverRan_OmitsLatestRun(t *testing.T) {
	env, _, _, task := taskEnvFixture(t)

	resp := doGet(t, env.app, "/api/v1/tasks/"+task.ID)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.NotContains(t, body, "latest_run")
}

func TestListTasksEndpoint_IncludesLatestRunPerTask(t *testing.T) {
	env, task := runFixture(t)
	idle, err := env.eng.TaskManager.CreateTask(t.Context(), "Idle", "", "human", 2, task.RoomID)
	require.NoError(t, err)

	resp := doGet(t, env.app, "/api/v1/tasks")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	items, ok := body["items"].([]any)
	require.True(t, ok)

	byID := map[string]map[string]any{}
	for _, it := range items {
		m := it.(map[string]any)
		byID[m["id"].(string)] = m
	}
	require.Contains(t, byID, task.ID)
	latest, ok := byID[task.ID]["latest_run"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "succeeded", latest["status"])
	assert.NotContains(t, byID[idle.ID], "latest_run")
}

func TestListTaskRunsEndpoint_NewestFirstWithLimit(t *testing.T) {
	env, task := runFixture(t)

	resp := doGet(t, env.app, "/api/v1/tasks/"+task.ID+"/runs")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	runs, ok := readBody(t, resp)["runs"].([]any)
	require.True(t, ok)
	require.Len(t, runs, 2)
	assert.Equal(t, "succeeded", runs[0].(map[string]any)["status"])
	failed := runs[1].(map[string]any)
	assert.Equal(t, "failed", failed["status"])
	assert.Equal(t, "provider exploded", failed["error"])

	resp = doGet(t, env.app, "/api/v1/tasks/"+task.ID+"/runs?limit=1")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	runs, ok = readBody(t, resp)["runs"].([]any)
	require.True(t, ok)
	assert.Len(t, runs, 1)
}

func TestListTaskRunsEndpoint_NoRuns_ReturnsEmptyList(t *testing.T) {
	env, _, _, task := taskEnvFixture(t)
	env.app.Get("/api/v1/tasks/:id/runs", handlers.New(env.eng).ListTaskRuns)

	resp := doGet(t, env.app, "/api/v1/tasks/"+task.ID+"/runs")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	runs, ok := readBody(t, resp)["runs"].([]any)
	require.True(t, ok, "an empty history is [] — never null")
	assert.Empty(t, runs)
}

func TestListTaskRunsEndpoint_UnknownTask_404(t *testing.T) {
	env := setupEnv(t)
	env.app.Get("/api/v1/tasks/:id/runs", handlers.New(env.eng).ListTaskRuns)

	resp := doGet(t, env.app, "/api/v1/tasks/missing/runs")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestListTaskRunsEndpoint_BadLimit_400(t *testing.T) {
	env, _, _, task := taskEnvFixture(t)
	env.app.Get("/api/v1/tasks/:id/runs", handlers.New(env.eng).ListTaskRuns)

	for _, q := range []string{"abc", "-1", "0"} {
		resp := doGet(t, env.app, "/api/v1/tasks/"+task.ID+"/runs?limit="+q)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "limit=%s", q)
	}
}

func TestAssignTaskEndpoint_RequeuesBlockedTask(t *testing.T) {
	env, ag, _, task := taskEnvFixture(t)
	ctx := t.Context()
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, ag.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, ag.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusBlocked, ag.ID))

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task.ID+"/assign", `{"agent_id":"`+ag.ID+`"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, "the kanban's retry button reassigns a blocked task")
	assert.Equal(t, "assigned", readBody(t, resp)["status"])
}

// The review chain over HTTP: approve completes, reject requeues, and the
// activity feed surfaces the assignee's tool calls since the latest run.

func TestReviewEndpoint_ApproveAndReject(t *testing.T) {
	env, ag, _, task := taskEnvFixture(t)
	ctx := t.Context()
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, ag.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, ag.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInReview, ag.ID))

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task.ID+"/review", `{"decision":"approve"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "completed", body["status"])

	task2, err := env.eng.TaskManager.CreateTask(ctx, "Rework", "", "human", 2, task.RoomID)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task2.ID, ag.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task2.ID, repository.TaskStatusInProgress, ag.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task2.ID, repository.TaskStatusInReview, ag.ID))

	resp = doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task2.ID+"/review", `{"decision":"reject","note":"redo"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "assigned", readBody(t, resp)["status"])

	// Invalid verdict and non-reviewable tasks are 400s.
	resp = doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task2.ID+"/review", `{"decision":"maybe"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	resp = doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task2.ID+"/review", `{"decision":"approve"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "an assigned task is not awaiting review")
}

func TestReviewEndpoint_UnknownTask_404(t *testing.T) {
	env := setupEnv(t)
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/tasks/missing/review", `{"decision":"approve"}`)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestTaskActivityEndpoint_ReturnsToolCallsSinceLatestRun(t *testing.T) {
	env := setupEnv(t)
	env.app.Get("/api/v1/tasks/:id/activity", handlers.New(env.eng).ListTaskActivity)
	ctx := t.Context()
	ag := &repository.Agent{CorpID: env.eng.CorpID(), Name: "W", Role: "Dev", Level: "IC", Provider: "langchain", Model: "m", Status: "idle"}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "act-room", "p", ag.ID)
	require.NoError(t, err)
	task, err := env.eng.TaskManager.CreateTask(ctx, "With activity", "", "human", 2, room.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, ag.ID))

	// No run yet: nothing to anchor a window on.
	resp := doGet(t, env.app, "/api/v1/tasks/"+task.ID+"/activity")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Empty(t, body["activity"])

	run, err := env.eng.TaskManager.StartRun(ctx, task.ID, ag.ID)
	require.NoError(t, err)
	env.eng.AuditLogger.Log(ctx, ag.ID, "mcp:corpit_read_url", map[string]any{"url": "https://x"})
	env.eng.AuditLogger.Log(ctx, ag.ID, "permission.denied", map[string]any{})
	require.NoError(t, env.eng.TaskManager.FinishRun(ctx, run, repository.TaskRunSucceeded, "done", ""))

	resp = doGet(t, env.app, "/api/v1/tasks/"+task.ID+"/activity")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body = readBody(t, resp)
	items, ok := body["activity"].([]any)
	require.True(t, ok)
	require.Len(t, items, 1, "only mcp tool calls within the latest run's window")
	entry := items[0].(map[string]any)
	assert.Equal(t, "corpit_read_url", entry["tool"])
	assert.NotEmpty(t, entry["created_at"])
}

// P1b: resume/restart, archive/unarchive and reopen over HTTP.

// listedIDs returns the task IDs on one board page as a set.
func listedIDs(t *testing.T, env *testEnv, query string) map[string]bool {
	t.Helper()
	resp := doGet(t, env.app, "/api/v1/tasks"+query)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	out := map[string]bool{}
	for _, it := range readBody(t, resp)["items"].([]any) {
		out[it.(map[string]any)["id"].(string)] = true
	}
	return out
}

func blockedTaskWithSteps(t *testing.T, env *testEnv, ag *repository.Agent) *repository.Task {
	t.Helper()
	ctx := t.Context()
	task, err := env.eng.TaskManager.CreateTask(ctx, "Interrupted work", "", "human", 2, "")
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, ag.ID))
	_, err = env.eng.TaskManager.UpdateSteps(ctx, task.ID, ag.ID, []repository.TaskStep{
		{Title: "step one", Status: repository.TaskStepDone, Result: "found the bug"},
		{Title: "step two", Status: repository.TaskStepInProgress},
	})
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, ag.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusBlocked, ag.ID))
	return task
}

func TestResumeAndRestartEndpoints(t *testing.T) {
	env, ag, _, _ := taskEnvFixture(t)
	task := blockedTaskWithSteps(t, env, ag)

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task.ID+"/resume", `{}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "assigned", readBody(t, resp)["status"])

	// Block again, then restart: step progress resets.
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(t.Context(), task.ID, repository.TaskStatusInProgress, ag.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(t.Context(), task.ID, repository.TaskStatusBlocked, ag.ID))
	resp = doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task.ID+"/restart", `{}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	steps, err := env.eng.TaskManager.ListSteps(t.Context(), task.ID)
	require.NoError(t, err)
	require.Len(t, steps, 2)
	for _, st := range steps {
		assert.Equal(t, repository.TaskStepPending, st.Status, "restart resets progress")
		assert.Empty(t, st.Result)
	}

	// A non-blocked task cannot be resumed.
	resp = doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task.ID+"/resume", `{}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestArchiveEndpoints(t *testing.T) {
	env, ag, _, task := taskEnvFixture(t)
	ctx := t.Context()

	// A non-settled task requires abandon.
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task.ID+"/archive", `{}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	resp = doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task.ID+"/archive", `{"abandon":true}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "cancelled", body["status"])
	assert.NotNil(t, body["archived_at"])

	// The active board no longer lists it; the archived view does.
	assert.False(t, listedIDs(t, env, "")[task.ID], "archived task leaves the active board")
	assert.True(t, listedIDs(t, env, "?archived=true")[task.ID], "archived view lists it")

	// Unarchive restores it (cancelled stays cancelled).
	resp = doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task.ID+"/unarchive", `{}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.True(t, listedIDs(t, env, "")[task.ID])

	// A completed task archives directly, and reopen undoes an approval.
	done := blockedTaskWithSteps(t, env, ag)
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, done.ID, repository.TaskStatusInProgress, ag.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, done.ID, repository.TaskStatusInReview, ag.ID))
	require.NoError(t, env.eng.TaskManager.ReviewTask(ctx, done.ID, "approve", "human", ""))
	resp = doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+done.ID+"/archive", `{}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, "settled tasks archive without abandon")

	resp = doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+done.ID+"/review", `{"decision":"reopen"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, "reopen pulls an approved task back into review")
	assert.Equal(t, "in_review", readBody(t, resp)["status"])
}
