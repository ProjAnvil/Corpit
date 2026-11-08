package engine_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Run lifecycle on TaskManager: every state change of a background attempt
// is persisted and announced as task.run_updated, so pollers and the
// kanban's SSE refresh observe the same record.

type runEventRecorder struct {
	mu     sync.Mutex
	events []map[string]string
}

func recordRunEvents(bus *engine.EventBus) *runEventRecorder {
	rec := &runEventRecorder{}
	bus.Subscribe(engine.EventTaskRunUpdated, func(e engine.Event) {
		data, _ := e.Data.(map[string]string)
		rec.mu.Lock()
		rec.events = append(rec.events, data)
		rec.mu.Unlock()
	})
	return rec
}

func (r *runEventRecorder) statuses() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.events))
	for _, e := range r.events {
		out = append(out, e["status"])
	}
	return out
}

func inProgressTask(t *testing.T, taskMgr *engine.TaskManager, roomID, agentID string) *repository.Task {
	t.Helper()
	ctx := t.Context()
	task, err := taskMgr.CreateTask(ctx, "Write report", "desc", "human", 2, roomID)
	require.NoError(t, err)
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, agentID))
	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, agentID))
	return task
}

func TestTaskManager_StartRun_PersistsAndAnnounces(t *testing.T) {
	db, corp, taskMgr, bus, roomID := setupTaskTest(t)
	agent := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	task := inProgressTask(t, taskMgr, roomID, agent.ID)
	rec := recordRunEvents(bus)

	run, err := taskMgr.StartRun(t.Context(), task.ID, agent.ID)
	require.NoError(t, err)

	assert.Equal(t, repository.TaskRunRunning, run.Status)
	assert.Equal(t, []string{"running"}, rec.statuses())
	rec.mu.Lock()
	assert.Equal(t, run.ID, rec.events[0]["run_id"])
	assert.Equal(t, task.ID, rec.events[0]["task_id"])
	assert.Equal(t, agent.ID, rec.events[0]["agent_id"])
	rec.mu.Unlock()
}

func TestTaskManager_StartRun_UnknownTask_ReturnsError(t *testing.T) {
	_, _, taskMgr, bus, _ := setupTaskTest(t)
	rec := recordRunEvents(bus)

	_, err := taskMgr.StartRun(t.Context(), "missing", "a")
	assert.Error(t, err)
	assert.Empty(t, rec.statuses(), "a run that was never written must not be announced")
}

func TestTaskManager_FinishRun_ClosesAndAnnounces(t *testing.T) {
	db, corp, taskMgr, bus, roomID := setupTaskTest(t)
	ctx := t.Context()
	agent := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	task := inProgressTask(t, taskMgr, roomID, agent.ID)
	run, err := taskMgr.StartRun(ctx, task.ID, agent.ID)
	require.NoError(t, err)
	rec := recordRunEvents(bus)

	require.NoError(t, taskMgr.FinishRun(ctx, run, repository.TaskRunSucceeded, "report body", ""))

	runs, err := taskMgr.ListRuns(ctx, task.ID, 0)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, repository.TaskRunSucceeded, runs[0].Status)
	assert.Equal(t, "report body", runs[0].Report)
	assert.Equal(t, []string{"succeeded"}, rec.statuses())
}

func TestTaskManager_FinishRun_AfterRecovery_KeepsInterrupted(t *testing.T) {
	db, corp, taskMgr, bus, roomID := setupTaskTest(t)
	ctx := t.Context()
	agent := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	task := inProgressTask(t, taskMgr, roomID, agent.ID)
	run, err := taskMgr.StartRun(ctx, task.ID, agent.ID)
	require.NoError(t, err)
	_, err = taskMgr.RecoverInterruptedRuns(ctx)
	require.NoError(t, err)
	rec := recordRunEvents(bus)

	require.NoError(t, taskMgr.FinishRun(ctx, run, repository.TaskRunSucceeded, "late", ""),
		"a late finisher is not an error — its outcome is simply dropped")

	runs, err := taskMgr.ListRuns(ctx, task.ID, 1)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskRunInterrupted, runs[0].Status)
	assert.Empty(t, rec.statuses(), "a dropped outcome must not be announced")
}

func TestTaskManager_LatestRuns_KeyedByTask(t *testing.T) {
	db, corp, taskMgr, _, roomID := setupTaskTest(t)
	ctx := t.Context()
	agent := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	ran := inProgressTask(t, taskMgr, roomID, agent.ID)
	idle, err := taskMgr.CreateTask(ctx, "Idle", "", "human", 2, roomID)
	require.NoError(t, err)
	run, err := taskMgr.StartRun(ctx, ran.ID, agent.ID)
	require.NoError(t, err)

	latest, err := taskMgr.LatestRuns(ctx, []string{ran.ID, idle.ID})
	require.NoError(t, err)
	require.Contains(t, latest, ran.ID)
	assert.Equal(t, run.ID, latest[ran.ID].ID)
	assert.NotContains(t, latest, idle.ID)
}

func TestTaskManager_RecoverInterruptedRuns_BlocksOrphanedTasks(t *testing.T) {
	db, corp, taskMgr, bus, roomID := setupTaskTest(t)
	ctx := t.Context()
	alice := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	bob := createTestAgent(t, db, corp.ID, "Bob", "SWE", "IC")

	orphan := inProgressTask(t, taskMgr, roomID, alice.ID)
	_, err := taskMgr.StartRun(ctx, orphan.ID, alice.ID)
	require.NoError(t, err)

	// The agent completed this one before the crash; only the run row was
	// left open. Recovery must close the run without touching the task.
	settled := inProgressTask(t, taskMgr, roomID, bob.ID)
	_, err = taskMgr.StartRun(ctx, settled.ID, bob.ID)
	require.NoError(t, err)
	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, settled.ID, repository.TaskStatusCompleted, bob.ID))

	rec := recordRunEvents(bus)
	n, err := taskMgr.RecoverInterruptedRuns(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.ElementsMatch(t, []string{"interrupted", "interrupted"}, rec.statuses())

	got, err := taskMgr.GetTask(ctx, orphan.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusBlocked, got.Status, "an orphaned in_progress task becomes visible as blocked")

	got, err = taskMgr.GetTask(ctx, settled.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusCompleted, got.Status, "a task that already moved on keeps its status")

	runs, err := taskMgr.ListRuns(ctx, orphan.ID, 1)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskRunInterrupted, runs[0].Status)
	assert.Contains(t, runs[0].Error, "restarted")

	msgs, err := repository.NewMessageRepo(db.DB).ListByRoom(ctx, roomID, 50)
	require.NoError(t, err)
	var notices int
	for _, m := range msgs {
		if m.SenderID == "system" && strings.Contains(m.Content, orphan.Title) && strings.Contains(m.Content, "blocked") {
			notices++
		}
	}
	assert.Equal(t, 1, notices, "the room learns which task was interrupted — exactly once")

	n, err = taskMgr.RecoverInterruptedRuns(ctx)
	require.NoError(t, err)
	assert.Zero(t, n, "recovery is idempotent")
}

func TestTaskManager_InterruptRun_ClosesRunAndBlocksTask(t *testing.T) {
	db, corp, taskMgr, bus, roomID := setupTaskTest(t)
	ctx := t.Context()
	agent := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	task := inProgressTask(t, taskMgr, roomID, agent.ID)
	run, err := taskMgr.StartRun(ctx, task.ID, agent.ID)
	require.NoError(t, err)
	rec := recordRunEvents(bus)

	require.NoError(t, taskMgr.InterruptRun(ctx, run, "interrupted: the engine stopped"))

	runs, err := taskMgr.ListRuns(ctx, task.ID, 1)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskRunInterrupted, runs[0].Status)
	assert.Equal(t, "interrupted: the engine stopped", runs[0].Error)
	assert.Equal(t, []string{"interrupted"}, rec.statuses())

	got, err := taskMgr.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusBlocked, got.Status)
}

func TestTaskManager_RequeueBlockedTask_ReassignsForAnotherAttempt(t *testing.T) {
	db, corp, taskMgr, bus, roomID := setupTaskTest(t)
	ctx := t.Context()
	agent := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	task := inProgressTask(t, taskMgr, roomID, agent.ID)
	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusBlocked, agent.ID))

	var assigned []string
	bus.Subscribe(engine.EventTaskAssigned, func(e engine.Event) {
		data, _ := e.Data.(map[string]string)
		assigned = append(assigned, data["task_id"])
	})

	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, agent.ID), "blocked → assigned is the retry path")

	got, err := taskMgr.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusAssigned, got.Status)
	assert.Equal(t, []string{task.ID}, assigned, "requeue announces task.assigned so the executor picks it up")
}
