package engine

import (
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The engine owns one WorkCycleScheduler for the corp: boot recovers the
// runs a previous process left open, then starts the background executor;
// Stop interrupts what is still in flight.

func TestEngineStart_RecoversOrphanedRunsBeforeExecuting(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := t.Context()
	ag := ccCreateAgent(t, eng.DB, corp.ID, "Crashed", "SWE", "IC")

	// State a crashed process leaves behind: the task in progress, its run open.
	task, err := eng.TaskManager.CreateTask(ctx, "Half done", "", "human", 2, "")
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, ag.ID))
	require.NoError(t, eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, ag.ID))
	_, err = eng.TaskManager.StartRun(ctx, task.ID, ag.ID)
	require.NoError(t, err)

	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	t.Cleanup(func() { eng.Stop() })

	runs, err := eng.TaskManager.ListRuns(ctx, task.ID, 0)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, repository.TaskRunInterrupted, runs[0].Status)
	got, err := eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusBlocked, got.Status)
	require.NotNil(t, eng.WorkCycleScheduler, "boot starts the background executor")
}

func TestEngine_AssignedTaskRunsInBackgroundAndStopInterrupts(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := t.Context()
	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))

	quick := ccCreateAgent(t, eng.DB, corp.ID, "Quick", "SWE", "IC")
	ccRegisterRuntime(t, eng, quick, &wcProvider{resp: "engine-level report"})
	slowProv := &wcProvider{resp: "never", release: make(chan struct{})}
	slow := ccCreateAgent(t, eng.DB, corp.ID, "Slow", "SWE", "IC")
	ccRegisterRuntime(t, eng, slow, slowProv)
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "engine-wc", "work", "system")
	require.NoError(t, err)

	done, err := eng.TaskManager.CreateTask(ctx, "Quick job", "", "human", 2, room.ID)
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, done.ID, quick.ID))
	require.Eventually(t, func() bool {
		runs, err := eng.TaskManager.ListRuns(ctx, done.ID, 1)
		return err == nil && len(runs) == 1 && runs[0].Status == repository.TaskRunSucceeded
	}, 5*time.Second, 20*time.Millisecond, "assignment alone runs the task in the background")

	pending, err := eng.TaskManager.CreateTask(ctx, "Long job", "", "human", 2, room.ID)
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, pending.ID, slow.ID))
	require.Eventually(t, func() bool { return slowProv.calls.Load() == 1 }, 5*time.Second, 10*time.Millisecond)

	require.NoError(t, eng.Stop())

	runs, err := eng.TaskManager.ListRuns(ctx, pending.ID, 1)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, repository.TaskRunInterrupted, runs[0].Status, "Stop records the cut-short attempt")
}
