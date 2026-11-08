package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// P0 contract fixes: cancellation stops the in-flight attempt, orphaned
// in_progress tasks are re-executed, a cancelled subtask no longer blocks its
// parent, duplicate subtasks are rejected, and pre-assigned roots skip CEO
// decomposition.

func TestWorkCycle_CancelTask_StopsInFlightRun(t *testing.T) {
	prov := &wcProvider{resp: "never", release: make(chan struct{})}
	env := newWCEnv(t, prov)
	ctx := t.Context()
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())
	wcs.Start(ctx)

	task := env.assigned(t, "Cancel me mid-run")
	require.Eventually(t, func() bool { return prov.calls.Load() == 1 }, 5*time.Second, 10*time.Millisecond)

	require.NoError(t, env.eng.TaskManager.CancelTaskBy(ctx, task.ID, "human"))

	require.Eventually(t, func() bool {
		runs := env.runs(t, task.ID)
		return len(runs) == 1 && runs[0].Status == repository.TaskRunInterrupted
	}, 5*time.Second, 20*time.Millisecond)
	runs := env.runs(t, task.ID)
	assert.Contains(t, runs[0].Error, "cancelled", "the run records why it was cut short")
	assert.Equal(t, repository.TaskStatusCancelled, env.status(t, task.ID))
	assert.Zero(t, wcs.ActiveCount(env.agent.ID), "the agent's slot is freed")

	wcs.Stop()
}

func TestWorkCycle_OrphanSweep_ReExecutesInProgressWithoutRun(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "resumed work"})
	ctx := t.Context()
	task := env.assigned(t, "Claimed in a chat turn")
	// A chat turn claimed the task but no work cycle ran: in_progress, no run.
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, env.agent.ID))

	cfg := DefaultWorkCycleConfig()
	cfg.PollInterval = 20 * time.Millisecond
	wcs := NewWorkCycleScheduler(env.eng, cfg)
	wcs.Start(ctx)
	defer wcs.Stop()

	require.Eventually(t, func() bool {
		return env.status(t, task.ID) == repository.TaskStatusInReview
	}, 5*time.Second, 20*time.Millisecond, "the sweep re-executes an in_progress task with no running attempt")
	runs := env.runs(t, task.ID)
	require.Len(t, runs, 1, "exactly one recorded attempt")
	assert.Equal(t, repository.TaskRunSucceeded, runs[0].Status)
}

func TestWorkCycle_OrphanSweep_SkipsRunningAndWaitingTasks(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	ctx := t.Context()

	// Running attempt: the sweep must not double-dispatch.
	live := env.assigned(t, "Already running")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, live.ID, repository.TaskStatusInProgress, env.agent.ID))
	_, err := env.eng.TaskManager.StartRun(ctx, live.ID, env.agent.ID)
	require.NoError(t, err)

	// Waiting for subtasks: not ready.
	waiting := env.assigned(t, "Waiting parent")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, waiting.ID, repository.TaskStatusInProgress, env.agent.ID))
	_, err = env.eng.TaskManager.CreateSubtask(ctx, waiting.ID, "Open child", "", env.agent.ID, 0)
	require.NoError(t, err)

	cfg := quietWorkCycleConfig()
	cfg.PollInterval = 20 * time.Millisecond
	wcs := NewWorkCycleScheduler(env.eng, cfg)
	wcs.Start(ctx)

	wcs.pollAssignWork(ctx)
	time.Sleep(100 * time.Millisecond)

	assert.Zero(t, prov.calls.Load(), "neither a running attempt nor an open-subtask parent is dispatched")
	wcs.Stop()
}

func TestTaskManager_CancelledSubtask_DoesNotBlockParent(t *testing.T) {
	env := newWCEnv(t, &wcProvider{})
	ctx := t.Context()
	parent := env.assigned(t, "Parent with a dropped child")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, parent.ID, repository.TaskStatusInProgress, env.agent.ID))

	done, err := env.eng.TaskManager.CreateSubtask(ctx, parent.ID, "Done child", "", env.agent.ID, 0)
	require.NoError(t, err)
	dropped, err := env.eng.TaskManager.CreateSubtask(ctx, parent.ID, "Dropped child", "", env.agent.ID, 0)
	require.NoError(t, err)

	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, done.ID, env.agent.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, done.ID, repository.TaskStatusCompleted, env.agent.ID))
	require.NoError(t, env.eng.TaskManager.CancelTaskBy(ctx, dropped.ID, "human"))

	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, parent.ID, repository.TaskStatusCompleted, env.agent.ID),
		"a cancelled subtask is settled: it must not block the parent forever")
}

func TestTaskManager_CreateSubtask_DuplicateOpenTitle_Rejected(t *testing.T) {
	env := newWCEnv(t, &wcProvider{})
	ctx := t.Context()
	parent := env.assigned(t, "Parent")
	_, err := env.eng.TaskManager.CreateSubtask(ctx, parent.ID, "Same title", "", env.agent.ID, 0)
	require.NoError(t, err)

	_, err = env.eng.TaskManager.CreateSubtask(ctx, parent.ID, "Same title", "", env.agent.ID, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists")
}

func TestTaskOrchestrator_SkipsPreAssignedRoot(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := t.Context()
	ceo := ccCreateAgent(t, eng.DB, corp.ID, "The CEO", "CEO", "CEO")
	ccRegisterRuntime(t, eng, ceo, &ccMockProvider{resp: "plan summarized"})
	worker := ccCreateAgent(t, eng.DB, corp.ID, "W", "SWE", "IC")

	to := NewTaskOrchestrator(eng, eng.EventBus, DefaultOrchestrationConfig())
	to.Start(ctx)
	defer to.Stop()

	room, err := eng.ChatRoomManager.CreateRoom(ctx, "orch-room", "work", ceo.ID)
	require.NoError(t, err)

	orchestrated, err := eng.TaskManager.CreateTask(ctx, "Needs decomposition", "", "human", 2, room.ID)
	require.NoError(t, err)

	owned, err := eng.TaskManager.CreateTaskWithAssignee(ctx, "Registered deliverable", "", worker.ID, 2, room.ID, nil, worker.ID)
	require.NoError(t, err)

	// The unassigned root's creation event is what the orchestrator consumes.
	fresh, err := eng.TaskManager.GetTask(ctx, orchestrated.ID)
	require.NoError(t, err)
	eng.EventBus.Publish(Event{Type: EventTaskCreated, CorpID: corp.ID, Data: fresh})

	require.Eventually(t, func() bool {
		to.mu.RLock()
		defer to.mu.RUnlock()
		_, ok := to.states[orchestrated.ID]
		return ok
	}, 2*time.Second, 10*time.Millisecond, "an unassigned root is orchestrated")

	to.mu.RLock()
	_, ok := to.states[owned.ID]
	to.mu.RUnlock()
	assert.False(t, ok, "a root created with an assignee is not decomposed")
}

func TestWorkCycle_SubtaskNotes_ReachWorkPrompt(t *testing.T) {
	var gotPrompt string
	prov := &wcProvider{resp: "parent summarized"}
	prov.onCall = func() {}
	env := newWCEnv(t, &promptCapture{inner: prov, capture: &gotPrompt})
	ctx := t.Context()

	parent := env.assigned(t, "Parent with results")
	child, err := env.eng.TaskManager.CreateSubtask(ctx, parent.ID, "调研竞品", "", env.agent.ID, 0)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, child.ID, env.agent.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, child.ID, repository.TaskStatusCompleted, env.agent.ID))
	run, err := env.eng.TaskManager.StartRun(ctx, child.ID, env.agent.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.FinishRun(ctx, run, repository.TaskRunSucceeded, "竞品 A/B 对比结论：……", ""))

	NewWorkCycleScheduler(env.eng, quietWorkCycleConfig()).executeWorkCycle(ctx, env.agent.ID, parent)

	assert.Contains(t, gotPrompt, "调研竞品", "the parent's prompt carries its subtasks")
	assert.Contains(t, gotPrompt, "竞品 A/B 对比结论", "and their latest results")
	assert.True(t, strings.Contains(gotPrompt, "Subtasks"))
}

// promptCapture wraps a provider and records the last prompt it received.
type promptCapture struct {
	inner   *wcProvider
	capture *string
}

func (p *promptCapture) Name() string { return p.inner.Name() }
func (p *promptCapture) Ping(ctx context.Context) error {
	return p.inner.Ping(ctx)
}
func (p *promptCapture) SupportsTools() bool { return p.inner.SupportsTools() }
func (p *promptCapture) Close() error        { return p.inner.Close() }
func (p *promptCapture) QuerySync(ctx context.Context, msg string, opts *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	*p.capture = msg
	return p.inner.QuerySync(ctx, msg, opts)
}
