package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The human supervision endpoints: PATCH status (with actor attribution),
// assign, and cancel — the backend surface the kanban board needs so the
// CEO can move a card without waiting for an agent.

func taskEnvFixture(t *testing.T) (*testEnv, *repository.Agent, string, *repository.Task) {
	t.Helper()
	env := setupEnv(t)
	ctx := context.Background()

	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), Name: "Dev", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "m", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "task-room", "for task", ag.ID)
	require.NoError(t, err)

	task, err := env.eng.TaskManager.CreateTask(ctx, "Fix bug", "desc", "human", 2, room.ID)
	require.NoError(t, err)
	return env, ag, room.ID, task
}

func TestUpdateTaskStatusEndpoint_ValidTransitions(t *testing.T) {
	env, _, _, task := taskEnvFixture(t)

	// created → assigned
	resp := doPost(t, env.app, http.MethodPatch, "/api/v1/tasks/"+task.ID+"/status", `{"status":"assigned"}`)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "assigned", body["status"])

	// assigned → in_progress is system-managed: the work cycle sets it.
	resp = doPost(t, env.app, http.MethodPatch, "/api/v1/tasks/"+task.ID+"/status", `{"status":"in_progress"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "humans assign; they do not claim work by hand")

	// assigned → completed (no expected artifacts → gate passes)
	resp = doPost(t, env.app, http.MethodPatch, "/api/v1/tasks/"+task.ID+"/status", `{"status":"completed"}`)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body = readBody(t, resp)
	assert.Equal(t, "completed", body["status"])
	assert.NotNil(t, body["completed_at"], "completion must be timestamped in the DTO")
}

func TestUpdateTaskStatusEndpoint_RejectsInvalidTransition(t *testing.T) {
	env, _, _, task := taskEnvFixture(t)

	// created → completed skips the FSM: must be a 400, not a silent success.
	resp := doPost(t, env.app, http.MethodPatch, "/api/v1/tasks/"+task.ID+"/status", `{"status":"completed"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// Unknown status value is a 400 too.
	resp = doPost(t, env.app, http.MethodPatch, "/api/v1/tasks/"+task.ID+"/status", `{"status":"vibes"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestUpdateTaskStatusEndpoint_NotFound(t *testing.T) {
	env := setupEnv(t)
	resp := doPost(t, env.app, http.MethodPatch, "/api/v1/tasks/no-such-task/status", `{"status":"assigned"}`)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestAssignTaskEndpoint_AssignsAgent(t *testing.T) {
	env, ag, _, task := taskEnvFixture(t)

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/tasks/"+task.ID+"/assign", `{"agent_id":"`+ag.ID+`"}`)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, ag.ID, body["assigned_to"])
	assert.Equal(t, "assigned", body["status"])
}

func TestDeleteTaskEndpoint_CancelsTask(t *testing.T) {
	env, _, _, task := taskEnvFixture(t)

	resp := doPost(t, env.app, http.MethodDelete, "/api/v1/tasks/"+task.ID, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "cancelled", body["status"])

	got, err := env.eng.TaskManager.GetTask(context.Background(), task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusCancelled, got.Status)
}
