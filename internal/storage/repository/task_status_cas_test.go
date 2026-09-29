package repository_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UpdateStatusExpected is the compare-and-swap status write the TaskManager
// uses to close the read-validate-write TOCTOU window between FSM validation
// and the UPDATE itself: the write only lands when the row is still in the
// status the validator saw.

func casFixture(t *testing.T, status repository.TaskStatus) (*repository.TaskRepo, *repository.Task) {
	t.Helper()
	db := setupTestDB(t)
	ctx := context.Background()

	corp := &repository.Corp{Name: "CasCorp", Mission: "m", Config: "{}"}
	require.NoError(t, repository.NewCorpRepo(db.DB).Create(ctx, corp))

	repo := repository.NewTaskRepo(db.DB)
	task := &repository.Task{CorpID: corp.ID, Title: "T", Status: status}
	require.NoError(t, repo.Create(ctx, task))
	return repo, task
}

func TestTaskRepo_UpdateStatusExpected_LandsWhenFromMatches(t *testing.T) {
	repo, task := casFixture(t, repository.TaskStatusInProgress)
	ctx := context.Background()

	ok, err := repo.UpdateStatusExpected(ctx, task.ID, repository.TaskStatusInProgress, repository.TaskStatusCompleted)
	require.NoError(t, err)
	assert.True(t, ok, "CAS write should land when current status matches")

	got, err := repo.GetByID(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusCompleted, got.Status)
	assert.NotNil(t, got.CompletedAt, "completing via CAS must stamp completed_at")
}

func TestTaskRepo_UpdateStatusExpected_MissesWhenStatusMoved(t *testing.T) {
	repo, task := casFixture(t, repository.TaskStatusAssigned)
	ctx := context.Background()

	// A concurrent writer moves the task on before the CAS lands.
	require.NoError(t, repo.UpdateStatus(ctx, task.ID, repository.TaskStatusInProgress))

	ok, err := repo.UpdateStatusExpected(ctx, task.ID, repository.TaskStatusAssigned, repository.TaskStatusCancelled)
	require.NoError(t, err)
	assert.False(t, ok, "CAS write must report a miss when the row moved concurrently")

	got, err := repo.GetByID(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusInProgress, got.Status, "missed CAS must not clobber the concurrent status")
	assert.Nil(t, got.CompletedAt)
}

func TestTaskRepo_UpdateStatusExpected_MissOnUnknownID(t *testing.T) {
	repo, _ := casFixture(t, repository.TaskStatusAssigned)

	ok, err := repo.UpdateStatusExpected(context.Background(), "no-such-task", repository.TaskStatusAssigned, repository.TaskStatusInProgress)
	require.NoError(t, err)
	assert.False(t, ok)
}
