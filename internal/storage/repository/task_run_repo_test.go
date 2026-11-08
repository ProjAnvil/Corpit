package repository_test

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// task_runs is the durable record of background work cycles: one row per
// attempt, written when the cycle starts and closed when it ends. It is what
// a poller (HTTP client, delegating agent) reads to learn how an attempt
// finished.

func taskRunFixture(t *testing.T) (*sql.DB, *repository.TaskRunRepo, *repository.Task) {
	t.Helper()
	db := setupTestDB(t)
	ctx := t.Context()

	corp := &repository.Corp{Name: "RunCorp", Mission: "m", Config: "{}"}
	require.NoError(t, repository.NewCorpRepo(db.DB).Create(ctx, corp))
	task := &repository.Task{CorpID: corp.ID, Title: "T", Status: repository.TaskStatusInProgress}
	require.NoError(t, repository.NewTaskRepo(db.DB).Create(ctx, task))
	return db.DB, repository.NewTaskRunRepo(db.DB), task
}

func TestTaskRunRepo_Start_RecordsRunningAttempt(t *testing.T) {
	_, repo, task := taskRunFixture(t)
	ctx := t.Context()

	run, err := repo.Start(ctx, task.ID, "agent-1")
	require.NoError(t, err)

	assert.NotEmpty(t, run.ID)
	assert.Equal(t, task.ID, run.TaskID)
	assert.Equal(t, "agent-1", run.AgentID)
	assert.Equal(t, repository.TaskRunRunning, run.Status)
	assert.False(t, run.StartedAt.IsZero(), "start must stamp started_at")
	assert.Nil(t, run.FinishedAt, "a running attempt has no finish time")
}

func TestTaskRunRepo_Start_UnknownTask_ReturnsError(t *testing.T) {
	_, repo, _ := taskRunFixture(t)

	_, err := repo.Start(t.Context(), "no-such-task", "agent-1")
	assert.Error(t, err, "task_id is a foreign key — orphan runs must be rejected")
}

func TestTaskRunRepo_Start_WhileRunning_ReturnsErrTaskRunActive(t *testing.T) {
	_, repo, task := taskRunFixture(t)
	ctx := t.Context()
	first, err := repo.Start(ctx, task.ID, "agent-1")
	require.NoError(t, err)

	_, err = repo.Start(ctx, task.ID, "agent-2")
	assert.ErrorIs(t, err, repository.ErrTaskRunActive, "a task holds at most one running attempt")

	_, err = repo.Finish(ctx, first.ID, repository.TaskRunSucceeded, "", "")
	require.NoError(t, err)
	_, err = repo.Start(ctx, task.ID, "agent-2")
	assert.NoError(t, err, "once the attempt closes, the task can run again")
}

func TestTaskRunRepo_RunningIndex_RejectsSecondRunningRow(t *testing.T) {
	db, _, task := taskRunFixture(t)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `INSERT INTO task_runs (id, task_id, agent_id) VALUES ('r1', ?, 'a')`, task.ID)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `INSERT INTO task_runs (id, task_id, agent_id) VALUES ('r2', ?, 'b')`, task.ID)
	assert.Error(t, err, "the partial unique index is the hard guard behind Start's claim")
}

func TestTaskRunRepo_Finish_ClosesRunningAttempt(t *testing.T) {
	_, repo, task := taskRunFixture(t)
	ctx := t.Context()
	run, err := repo.Start(ctx, task.ID, "agent-1")
	require.NoError(t, err)

	ok, err := repo.Finish(ctx, run.ID, repository.TaskRunSucceeded, "all done", "")
	require.NoError(t, err)
	assert.True(t, ok)

	got, err := repo.Get(ctx, run.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskRunSucceeded, got.Status)
	assert.Equal(t, "all done", got.Report)
	assert.Empty(t, got.Error)
	assert.NotNil(t, got.FinishedAt, "finish must stamp finished_at")
}

func TestTaskRunRepo_Finish_AlreadyClosed_DoesNotOverwrite(t *testing.T) {
	_, repo, task := taskRunFixture(t)
	ctx := t.Context()
	run, err := repo.Start(ctx, task.ID, "agent-1")
	require.NoError(t, err)
	_, err = repo.InterruptRunning(ctx, "engine restarted")
	require.NoError(t, err)

	ok, err := repo.Finish(ctx, run.ID, repository.TaskRunSucceeded, "late report", "")
	require.NoError(t, err)
	assert.False(t, ok, "a run closed by recovery must not be reopened by a late finisher")

	got, err := repo.Get(ctx, run.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskRunInterrupted, got.Status)
	assert.Empty(t, got.Report)
}

func TestTaskRunRepo_Get_UnknownID_ReturnsErrNoRows(t *testing.T) {
	_, repo, _ := taskRunFixture(t)

	_, err := repo.Get(t.Context(), "missing")
	assert.ErrorIs(t, err, sql.ErrNoRows)
}

func TestTaskRunRepo_ListByTask_NewestFirstWithLimit(t *testing.T) {
	_, repo, task := taskRunFixture(t)
	ctx := t.Context()
	var ids []string
	for i := range 3 {
		run, err := repo.Start(ctx, task.ID, fmt.Sprintf("agent-%d", i))
		require.NoError(t, err)
		_, err = repo.Finish(ctx, run.ID, repository.TaskRunFailed, "", "retry")
		require.NoError(t, err)
		ids = append(ids, run.ID)
	}

	runs, err := repo.ListByTask(ctx, task.ID, 2)
	require.NoError(t, err)
	require.Len(t, runs, 2)
	// Runs started within the same second must still order by insertion.
	assert.Equal(t, ids[2], runs[0].ID)
	assert.Equal(t, ids[1], runs[1].ID)

	all, err := repo.ListByTask(ctx, task.ID, 0)
	require.NoError(t, err)
	assert.Len(t, all, 3, "a non-positive limit lists every run")
}

func TestTaskRunRepo_ListByTask_NoRuns_ReturnsEmpty(t *testing.T) {
	_, repo, task := taskRunFixture(t)

	runs, err := repo.ListByTask(t.Context(), task.ID, 5)
	require.NoError(t, err)
	assert.Empty(t, runs)
}

func TestTaskRunRepo_LatestByTasks_PicksNewestPerTask(t *testing.T) {
	db, repo, task := taskRunFixture(t)
	ctx := t.Context()
	other := &repository.Task{CorpID: task.CorpID, Title: "Other"}
	require.NoError(t, repository.NewTaskRepo(db).Create(ctx, other))
	idle := &repository.Task{CorpID: task.CorpID, Title: "Never ran"}
	require.NoError(t, repository.NewTaskRepo(db).Create(ctx, idle))

	older, err := repo.Start(ctx, task.ID, "a")
	require.NoError(t, err)
	_, err = repo.Finish(ctx, older.ID, repository.TaskRunFailed, "", "first try")
	require.NoError(t, err)
	newest, err := repo.Start(ctx, task.ID, "b")
	require.NoError(t, err)
	otherRun, err := repo.Start(ctx, other.ID, "c")
	require.NoError(t, err)

	latest, err := repo.LatestByTasks(ctx, []string{task.ID, other.ID, idle.ID})
	require.NoError(t, err)
	assert.Len(t, latest, 2, "tasks that never ran have no entry")
	assert.Equal(t, newest.ID, latest[task.ID].ID)
	assert.Equal(t, otherRun.ID, latest[other.ID].ID)
	assert.NotContains(t, latest, idle.ID)
}

func TestTaskRunRepo_LatestByTasks_EmptyInput_ReturnsEmptyMap(t *testing.T) {
	_, repo, _ := taskRunFixture(t)

	latest, err := repo.LatestByTasks(t.Context(), nil)
	require.NoError(t, err)
	assert.Empty(t, latest)
}

func TestTaskRunRepo_LatestByTasks_ManyIDs_SpansQueryChunks(t *testing.T) {
	db, repo, task := taskRunFixture(t)
	ctx := t.Context()
	ids := make([]string, 0, 1201)
	for i := range 1200 {
		ids = append(ids, fmt.Sprintf("absent-%d", i))
	}
	other := &repository.Task{CorpID: task.CorpID, Title: "Tail"}
	require.NoError(t, repository.NewTaskRepo(db).Create(ctx, other))
	run, err := repo.Start(ctx, other.ID, "a")
	require.NoError(t, err)
	ids = append(ids, other.ID) // lands in the last chunk

	latest, err := repo.LatestByTasks(ctx, ids)
	require.NoError(t, err)
	require.Contains(t, latest, other.ID)
	assert.Equal(t, run.ID, latest[other.ID].ID)
}

func TestTaskRunRepo_InterruptRunning_ClosesOnlyRunningAttempts(t *testing.T) {
	_, repo, task := taskRunFixture(t)
	ctx := t.Context()
	done, err := repo.Start(ctx, task.ID, "a")
	require.NoError(t, err)
	_, err = repo.Finish(ctx, done.ID, repository.TaskRunFailed, "", "boom")
	require.NoError(t, err)
	live, err := repo.Start(ctx, task.ID, "b")
	require.NoError(t, err)

	interrupted, err := repo.InterruptRunning(ctx, "engine restarted")
	require.NoError(t, err)
	require.Len(t, interrupted, 1)
	assert.Equal(t, live.ID, interrupted[0].ID)
	assert.Equal(t, task.ID, interrupted[0].TaskID)
	assert.Equal(t, "b", interrupted[0].AgentID)
	assert.Equal(t, repository.TaskRunInterrupted, interrupted[0].Status)

	got, err := repo.Get(ctx, live.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskRunInterrupted, got.Status)
	assert.Equal(t, "engine restarted", got.Error)
	assert.NotNil(t, got.FinishedAt)

	untouched, err := repo.Get(ctx, done.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskRunFailed, untouched.Status)
	assert.Equal(t, "boom", untouched.Error)

	again, err := repo.InterruptRunning(ctx, "engine restarted")
	require.NoError(t, err)
	assert.Empty(t, again, "a second sweep finds nothing to interrupt")
}

func TestTaskRunRepo_DeletingTask_CascadesRuns(t *testing.T) {
	db, repo, task := taskRunFixture(t)
	ctx := t.Context()
	run, err := repo.Start(ctx, task.ID, "a")
	require.NoError(t, err)

	require.NoError(t, repository.NewTaskRepo(db).Delete(ctx, task.ID))

	_, err = repo.Get(ctx, run.ID)
	assert.ErrorIs(t, err, sql.ErrNoRows, "runs belong to their task and go with it")
}

func TestCanTransition_RequeueFromBlockedAndReview(t *testing.T) {
	tests := []struct {
		from, to repository.TaskStatus
		ok       bool
	}{
		// Retry: a failed or interrupted attempt lands in blocked; moving it
		// back to assigned hands it to the background executor again.
		{repository.TaskStatusBlocked, repository.TaskStatusAssigned, true},
		// Rework: a reviewer can send an in_review task back for another attempt.
		{repository.TaskStatusInReview, repository.TaskStatusAssigned, true},
		// Terminal states stay terminal.
		{repository.TaskStatusCompleted, repository.TaskStatusAssigned, false},
		{repository.TaskStatusCancelled, repository.TaskStatusAssigned, false},
		// An attempt in flight cannot be requeued under its own feet.
		{repository.TaskStatusInProgress, repository.TaskStatusAssigned, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.from)+"->"+string(tt.to), func(t *testing.T) {
			assert.Equal(t, tt.ok, repository.CanTransition(tt.from, tt.to))
		})
	}
}
