package repository_test

import (
	"database/sql"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// task_steps is the assignee's published plan for a task — written by the
// corpit_update_plan tool call itself (call = persistence), replaced
// wholesale on each call.

func stepFixture(t *testing.T) (*repository.TaskStepRepo, *sql.DB, *repository.Task) {
	t.Helper()
	db, _, task := taskRunFixture(t)
	return repository.NewTaskStepRepo(db), db, task
}

func TestTaskStepRepo_ReplaceSteps_SwapsWholesale(t *testing.T) {
	repo, _, task := stepFixture(t)
	ctx := t.Context()

	require.NoError(t, repo.ReplaceSteps(ctx, task.ID, "run-1", []repository.TaskStep{
		{Title: "调研", Status: repository.TaskStepDone},
		{Title: "写代码", Status: repository.TaskStepInProgress},
		{Title: "测试", Status: repository.TaskStepPending},
	}))

	require.NoError(t, repo.ReplaceSteps(ctx, task.ID, "run-2", []repository.TaskStep{
		{Title: "调研", Status: repository.TaskStepDone},
		{Title: "写代码", Status: repository.TaskStepDone},
	}))

	got, err := repo.ListByTask(ctx, task.ID)
	require.NoError(t, err)
	require.Len(t, got, 2, "replace is wholesale: old rows are gone")
	assert.Equal(t, "调研", got[0].Title)
	assert.Equal(t, repository.TaskStepDone, got[0].Status)
	assert.Equal(t, 0, got[0].Idx)
	assert.Equal(t, "run-2", got[0].RunID, "provenance is the run that wrote the list")
	assert.Equal(t, 1, got[1].Idx)
	assert.False(t, got[1].UpdatedAt.IsZero())
}

func TestTaskStepRepo_ReplaceSteps_EmptyClearsList(t *testing.T) {
	repo, _, task := stepFixture(t)
	ctx := t.Context()
	require.NoError(t, repo.ReplaceSteps(ctx, task.ID, "run-1", []repository.TaskStep{{Title: "only"}}))
	require.NoError(t, repo.ReplaceSteps(ctx, task.ID, "run-1", nil))

	got, err := repo.ListByTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestTaskStepRepo_ListByTask_NoSteps(t *testing.T) {
	repo, _, task := stepFixture(t)
	got, err := repo.ListByTask(t.Context(), task.ID)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestTaskStepRepo_DeletingTask_CascadesSteps(t *testing.T) {
	repo, db, task := stepFixture(t)
	ctx := t.Context()
	require.NoError(t, repo.ReplaceSteps(ctx, task.ID, "r", []repository.TaskStep{{Title: "s"}}))
	require.NoError(t, repository.NewTaskRepo(db).Delete(ctx, task.ID))

	got, err := repo.ListByTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Empty(t, got, "steps belong to their task and go with it")
}
