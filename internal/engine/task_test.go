package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTaskTest(t *testing.T) (*storage.DB, *repository.Corp, *engine.TaskManager, *engine.EventBus) {
	t.Helper()
	db, corp := setupChatTestDB(t)
	eventBus := engine.NewEventBus()
	taskRepo := repository.NewTaskRepo(db.DB)
	artifactRepo := repository.NewArtifactRepo(db.DB)
	chatMgr := engine.NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		repository.NewAgentRepo(db.DB),
		eventBus,
		corp.ID,
	)
	taskMgr := engine.NewTaskManager(taskRepo, artifactRepo, chatMgr, eventBus, corp.ID)
	return db, corp, taskMgr, eventBus
}

func TestTaskManager_CreateTask(t *testing.T) {
	_, _, taskMgr, eventBus := setupTaskTest(t)
	ctx := context.Background()

	var created engine.Event
	eventBus.Subscribe(engine.EventTaskCreated, func(e engine.Event) {
		created = e
	})

	task, err := taskMgr.CreateTask(ctx, "Build API", "REST API", "human", 2, false)
	require.NoError(t, err)
	assert.NotEmpty(t, task.ID)
	assert.Equal(t, "Build API", task.Title)
	assert.Equal(t, repository.TaskStatusCreated, task.Status)
	assert.Equal(t, engine.EventTaskCreated, created.Type)
}

func TestTaskManager_CreateTaskWithAutoRoom(t *testing.T) {
	_, _, taskMgr, _ := setupTaskTest(t)
	ctx := context.Background()

	task, err := taskMgr.CreateTask(ctx, "Build API", "REST API", "human", 2, true)
	require.NoError(t, err)
	assert.NotEmpty(t, task.RoomID)
}

func TestTaskManager_AssignTask(t *testing.T) {
	db, corp, taskMgr, eventBus := setupTaskTest(t)
	ctx := context.Background()

	agent1 := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")

	var assigned engine.Event
	eventBus.Subscribe(engine.EventTaskAssigned, func(e engine.Event) {
		assigned = e
	})

	task, err := taskMgr.CreateTask(ctx, "Build API", "REST API", "human", 2, true)
	require.NoError(t, err)

	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, agent1.ID))

	got, err := taskMgr.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusAssigned, got.Status)
	assert.Equal(t, agent1.ID, got.AssignedTo)
	assert.Equal(t, engine.EventTaskAssigned, assigned.Type)
	if data, ok := assigned.Data.(map[string]string); ok {
		assert.Equal(t, agent1.ID, data["agent_id"])
	} else {
		t.Fatal("expected Data to be map[string]string")
	}
}

func TestTaskManager_UpdateTaskStatus_FSM(t *testing.T) {
	_, _, taskMgr, _ := setupTaskTest(t)
	ctx := context.Background()

	task, err := taskMgr.CreateTask(ctx, "Task", "Desc", "human", 3, false)
	require.NoError(t, err)

	// Invalid: created → completed
	err = taskMgr.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusCompleted)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid")

	// Valid: created → assigned
	require.NoError(t, taskMgr.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusAssigned))

	// Valid: assigned → in_progress
	require.NoError(t, taskMgr.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))

	// Valid: in_progress → completed
	require.NoError(t, taskMgr.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusCompleted))
}

func TestTaskManager_CreateSubtask(t *testing.T) {
	_, _, taskMgr, _ := setupTaskTest(t)
	ctx := context.Background()

	parent, err := taskMgr.CreateTask(ctx, "Parent", "Desc", "human", 2, true)
	require.NoError(t, err)

	child, err := taskMgr.CreateSubtask(ctx, parent.ID, "Child", "Sub desc", "human", 1)
	require.NoError(t, err)
	assert.Equal(t, parent.ID, child.ParentID)
	assert.Equal(t, parent.RoomID, child.RoomID)

	subs, err := taskMgr.ListSubtasks(ctx, parent.ID)
	require.NoError(t, err)
	assert.Len(t, subs, 1)
}

func TestTaskManager_CancelTask_CascadesToSubtasks(t *testing.T) {
	_, _, taskMgr, _ := setupTaskTest(t)
	ctx := context.Background()

	parent, _ := taskMgr.CreateTask(ctx, "Parent", "Desc", "human", 2, false)
	child, _ := taskMgr.CreateSubtask(ctx, parent.ID, "Child", "Sub", "human", 1)

	require.NoError(t, taskMgr.CancelTask(ctx, parent.ID))

	got, _ := taskMgr.GetTask(ctx, parent.ID)
	assert.Equal(t, repository.TaskStatusCancelled, got.Status)

	gotChild, _ := taskMgr.GetTask(ctx, child.ID)
	assert.Equal(t, repository.TaskStatusCancelled, gotChild.Status)
}

func TestTaskManager_CreateArtifact(t *testing.T) {
	db, corp, taskMgr, _ := setupTaskTest(t)
	ctx := context.Background()

	task, _ := taskMgr.CreateTask(ctx, "Task", "Desc", "human", 3, false)

	ag := createTestAgent(t, db, corp.ID, "Worker", "SWE", "IC")
	artifact, err := taskMgr.CreateArtifact(ctx, task.ID, ag.ID, "code", "main.go", "package main")
	require.NoError(t, err)
	assert.NotEmpty(t, artifact.ID)
	assert.Equal(t, "main.go", artifact.Name)

	artifacts, err := taskMgr.ListArtifacts(ctx, task.ID)
	require.NoError(t, err)
	assert.Len(t, artifacts, 1)
}

func TestTaskManager_ListTasks(t *testing.T) {
	_, _, taskMgr, _ := setupTaskTest(t)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		_, err := taskMgr.CreateTask(ctx, "Task", "Desc", "human", 3, false)
		require.NoError(t, err)
	}

	tasks, err := taskMgr.ListTasks(ctx, nil)
	require.NoError(t, err)
	assert.Len(t, tasks, 3)

	status := repository.TaskStatusAssigned
	tasks, err = taskMgr.ListTasks(ctx, &status)
	require.NoError(t, err)
	assert.Len(t, tasks, 0)
}

func TestTaskManager_ListTasksByAssignee(t *testing.T) {
	db, corp, taskMgr, _ := setupTaskTest(t)
	ctx := context.Background()

	ag := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	task, _ := taskMgr.CreateTask(ctx, "Task", "Desc", "human", 3, false)
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, ag.ID))

	tasks, err := taskMgr.ListTasksByAssignee(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, tasks, 1)
}
