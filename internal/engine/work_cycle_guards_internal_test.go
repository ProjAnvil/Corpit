package engine

import (
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Guard and failure paths of the background executor: malformed triggers,
// lost claims and storage failures must neither run work twice nor leave a
// task stuck.

func TestWorkCycle_MalformedTriggers_AreIgnored(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	cfg := quietWorkCycleConfig()
	cfg.AutoAssign = true
	wcs := NewWorkCycleScheduler(env.eng, cfg)
	wcs.Start(t.Context())
	defer wcs.Stop()

	for _, data := range []any{
		"not-a-map",
		map[string]string{},
		map[string]string{"task_id": "no-such-task"},
	} {
		env.eng.EventBus.Publish(Event{Type: EventTaskAssigned, Data: data})
		env.eng.EventBus.Publish(Event{Type: EventTaskDepResolved, Data: data})
		env.eng.EventBus.Publish(Event{Type: EventTaskCompleted, Data: data})
	}

	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, prov.calls.Load())
}

func TestWorkCycle_CompletedUnassignedTask_DoesNotHandOutWork(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	ctx := t.Context()
	cfg := quietWorkCycleConfig()
	cfg.AutoAssign = true
	wcs := NewWorkCycleScheduler(env.eng, cfg)
	wcs.Start(ctx)
	defer wcs.Stop()
	orphan, err := env.eng.TaskManager.CreateTask(ctx, "No owner", "", "human", 2, env.roomID)
	require.NoError(t, err)

	// A completion event for a task without an assignee frees nobody.
	env.eng.EventBus.Publish(Event{Type: EventTaskCompleted, Data: map[string]string{"task_id": orphan.ID}})

	got, err := env.eng.TaskManager.GetTask(ctx, orphan.ID)
	require.NoError(t, err)
	assert.Empty(t, got.AssignedTo)
}

func TestWorkCycle_UnknownAgentOrSettledTask_DoesNotRun(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	task := env.assigned(t, "Guarded")
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())

	wcs.executeWorkCycle(t.Context(), "no-such-agent", task)

	settled := *task
	settled.Status = repository.TaskStatusCompleted
	wcs.executeWorkCycle(t.Context(), env.agent.ID, &settled)

	assert.Zero(t, prov.calls.Load())
	assert.Empty(t, env.runs(t, task.ID))
	assert.Equal(t, repository.TaskStatusAssigned, env.status(t, task.ID))
}

func TestWorkCycle_InProgressRetrigger_WithLiveRun_DoesNotDoubleRun(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	ctx := t.Context()
	task := env.assigned(t, "Already running")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, env.agent.ID))
	_, err := env.eng.TaskManager.StartRun(ctx, task.ID, env.agent.ID)
	require.NoError(t, err)
	snap, err := env.eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)

	NewWorkCycleScheduler(env.eng, quietWorkCycleConfig()).executeWorkCycle(ctx, env.agent.ID, snap)

	assert.Zero(t, prov.calls.Load(), "the running run is the claim — a re-trigger must not start a second attempt")
	assert.Len(t, env.runs(t, task.ID), 1)
}

func TestWorkCycle_Release_KeepsRemainingSlots(t *testing.T) {
	env := newWCEnv(t, &wcProvider{})
	cfg := quietWorkCycleConfig()
	cfg.MaxConcurrentPerAgent = 3
	wcs := NewWorkCycleScheduler(env.eng, cfg)

	wcs.SimulateActiveLoad(env.agent.ID, 2)
	wcs.release(env.agent.ID)
	assert.Equal(t, 1, wcs.ActiveCount(env.agent.ID))
	assert.True(t, wcs.CanAcceptWork(env.agent.ID))

	wcs.release(env.agent.ID)
	assert.Zero(t, wcs.ActiveCount(env.agent.ID), "the last slot drops the entry")
}

func TestWorkCycle_SubtaskCheckFailure_IsNotReady(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	task := env.assigned(t, "Unreadable children")
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())
	wcs.Start(t.Context())
	defer wcs.Stop()
	_, err := env.eng.DB.Exec(`ALTER TABLE tasks RENAME COLUMN parent_id TO parent_ref`)
	require.NoError(t, err)

	assert.False(t, wcs.dispatch(t.Context(), task), "an unverifiable task is retried by the next trigger, not run blind")
	assert.Zero(t, prov.calls.Load())
}

func TestWorkCycle_FailedRunRecordFailure_StillBlocksTask(t *testing.T) {
	prov := &wcProvider{err: assert.AnError}
	env := newWCEnv(t, prov)
	ctx := t.Context()
	task := env.assigned(t, "Ledger breaks mid-run")
	// The ledger becomes unwritable while the agent is working: closing the
	// run fails, but the task must still leave in_progress.
	prov.onCall = func() {
		_, err := env.eng.DB.Exec(`CREATE TRIGGER block_run_finish BEFORE UPDATE ON task_runs
			BEGIN SELECT RAISE(ABORT, 'ledger offline'); END`)
		require.NoError(t, err)
	}

	NewWorkCycleScheduler(env.eng, quietWorkCycleConfig()).executeWorkCycle(ctx, env.agent.ID, task)

	assert.Equal(t, repository.TaskStatusBlocked, env.status(t, task.ID))
	runs := env.runs(t, task.ID)
	require.Len(t, runs, 1)
	assert.Equal(t, repository.TaskRunRunning, runs[0].Status,
		"the unclosable run stays open — the next boot's recovery sweep closes it")
}

func TestTaskManager_InterruptRun_AlreadyClosed_IsNoOp(t *testing.T) {
	env := newWCEnv(t, &wcProvider{})
	ctx := t.Context()
	task := env.assigned(t, "Closed twice")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, env.agent.ID))
	run, err := env.eng.TaskManager.StartRun(ctx, task.ID, env.agent.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.FinishRun(ctx, run, repository.TaskRunSucceeded, "done", ""))

	require.NoError(t, env.eng.TaskManager.InterruptRun(ctx, run, "late stop"))

	runs := env.runs(t, task.ID)
	assert.Equal(t, repository.TaskRunSucceeded, runs[0].Status)
	assert.Equal(t, repository.TaskStatusInProgress, env.status(t, task.ID), "a settled attempt does not block its task")
}

func TestTaskManager_BlockInterruptedTask_UnknownTask_IsNoOp(t *testing.T) {
	env := newWCEnv(t, &wcProvider{})
	env.eng.TaskManager.blockInterruptedTask(t.Context(), "no-such-task", "reason")
}

func TestTaskManager_RunLedgerUnavailable_ReturnsErrors(t *testing.T) {
	env := newWCEnv(t, &wcProvider{})
	ctx := t.Context()
	task := env.assigned(t, "No ledger")
	run, err := env.eng.TaskManager.StartRun(ctx, task.ID, env.agent.ID)
	require.NoError(t, err)
	_, err = env.eng.DB.Exec(`DROP TABLE task_runs`)
	require.NoError(t, err)

	assert.Error(t, env.eng.TaskManager.FinishRun(ctx, run, repository.TaskRunSucceeded, "", ""))
	assert.Error(t, env.eng.TaskManager.InterruptRun(ctx, run, "x"))
	_, err = env.eng.TaskManager.RecoverInterruptedRuns(ctx)
	assert.Error(t, err)
}

func TestEngine_MissingTaskDeliverables_WithoutTaskManager(t *testing.T) {
	assert.Nil(t, (&Engine{}).MissingTaskDeliverables(t.Context(), "a", "t"))
}
