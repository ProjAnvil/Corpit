package engine_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Multiple writers (LLM tools, WorkCycleScheduler, orchestrator, human API)
// converge on TaskManager.UpdateTaskStatusBy. These tests pin the stability
// contract: same-status writes are idempotent, the actor is visible in the
// event (and therefore the audit log), a concurrently moved task yields an
// explicit conflict error instead of a silent clobber, and cancellation is
// observable.

func TestTaskManager_UpdateTaskStatus_IdempotentSameStatus(t *testing.T) {
	_, _, taskMgr, _, _ := setupTaskTest(t)
	ctx := context.Background()

	task, err := taskMgr.CreateTask(ctx, "T", "D", "human", 3, "")
	require.NoError(t, err)
	require.NoError(t, taskMgr.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusAssigned))
	require.NoError(t, taskMgr.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))
	require.NoError(t, taskMgr.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusCompleted))

	// A second writer re-asserts the same terminal status: no error, no
	// state change (completed_at must stay untouched).
	require.NoError(t, taskMgr.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusCompleted))
	got, err := taskMgr.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusCompleted, got.Status)
}

func TestTaskManager_UpdateTaskStatusBy_ActorRecordedInEvent(t *testing.T) {
	_, _, taskMgr, eventBus, _ := setupTaskTest(t)
	ctx := context.Background()

	task, err := taskMgr.CreateTask(ctx, "T", "D", "human", 3, "")
	require.NoError(t, err)

	var updated engine.Event
	eventBus.Subscribe(engine.EventTaskUpdated, func(e engine.Event) {
		updated = e
	})

	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusAssigned, "agent-42"))

	require.Equal(t, engine.EventTaskUpdated, updated.Type, "status change must publish task.updated")
	assert.Equal(t, "agent-42", updated.AgentID, "actor must be the event subject so audit rows carry it")
	if data, ok := updated.Data.(map[string]string); ok {
		assert.Equal(t, "agent-42", data["actor"])
		assert.Equal(t, string(repository.TaskStatusAssigned), data["status"])
	} else {
		t.Fatal("expected Data to be map[string]string")
	}
}

func TestTaskManager_UpdateTaskStatusFromBy_ConflictWhenRowMovedConcurrently(t *testing.T) {
	db, _, taskMgr, _, _ := setupTaskTest(t)
	ctx := context.Background()

	task, err := taskMgr.CreateTask(ctx, "T", "D", "human", 3, "")
	require.NoError(t, err)
	require.NoError(t, taskMgr.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusAssigned))

	// Scheduler holds a snapshot of the task while assigned…
	stale, err := taskMgr.GetTask(ctx, task.ID)
	require.NoError(t, err)

	// …but the row moves (LLM tool wrote blocked) before the scheduler's
	// validated write lands.
	repo := repository.NewTaskRepo(db.DB)
	moved, err := repo.UpdateStatusExpected(ctx, task.ID, repository.TaskStatusAssigned, repository.TaskStatusBlocked)
	require.NoError(t, err)
	require.True(t, moved)

	// assigned→in_progress is FSM-legal, so the only possible failure is
	// the compare-and-swap miss.
	err = taskMgr.UpdateTaskStatusFromBy(ctx, stale, repository.TaskStatusInProgress, "agent-1")
	require.Error(t, err)
	assert.True(t, errors.Is(err, engine.ErrTaskStatusConflict), "expected ErrTaskStatusConflict, got: %v", err)

	got, err := taskMgr.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusBlocked, got.Status, "conflicting write must not clobber the moved status")
}

func TestTaskManager_CancelTaskBy_PublishesEventsForParentAndSubtasks(t *testing.T) {
	_, _, taskMgr, eventBus, roomID := setupTaskTest(t)
	ctx := context.Background()

	parent, err := taskMgr.CreateTask(ctx, "P", "D", "human", 2, roomID)
	require.NoError(t, err)
	sub, err := taskMgr.CreateSubtask(ctx, parent.ID, "S", "D", "human", 2)
	require.NoError(t, err)

	var events []engine.Event
	eventBus.Subscribe(engine.EventTaskUpdated, func(e engine.Event) {
		events = append(events, e)
	})

	require.NoError(t, taskMgr.CancelTaskBy(ctx, parent.ID, "human"))

	seen := map[string]string{} // task_id -> status
	for _, e := range events {
		if data, ok := e.Data.(map[string]string); ok {
			seen[data["task_id"]] = data["status"]
		}
	}
	assert.Equal(t, string(repository.TaskStatusCancelled), seen[parent.ID], "parent cancel must be observable")
	assert.Equal(t, string(repository.TaskStatusCancelled), seen[sub.ID], "subtask cancel must be observable")

	got, err := taskMgr.GetTask(ctx, sub.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusCancelled, got.Status)
}
