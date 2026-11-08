package repository_test

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Storage failures surface as errors from every TaskRunRepo call — the
// scheduler and the recovery sweep depend on seeing them rather than on a
// silent empty result.

func TestTaskRunRepo_ClosedDB_EveryCallFails(t *testing.T) {
	db, repo, task := taskRunFixture(t)
	ctx := t.Context()
	run, err := repo.Start(ctx, task.ID, "a")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	_, err = repo.Start(ctx, task.ID, "a")
	assert.Error(t, err)
	_, err = repo.Finish(ctx, run.ID, repository.TaskRunSucceeded, "", "")
	assert.Error(t, err)
	_, err = repo.Get(ctx, run.ID)
	assert.Error(t, err)
	_, err = repo.ListByTask(ctx, task.ID, 5)
	assert.Error(t, err)
	_, err = repo.LatestByTasks(ctx, []string{task.ID})
	assert.Error(t, err)
	_, err = repo.InterruptRunning(ctx, "x")
	assert.Error(t, err)
}

func TestTaskRepo_Runs_NilRepoYieldsNil(t *testing.T) {
	var tasks *repository.TaskRepo
	assert.Nil(t, tasks.Runs())
}
