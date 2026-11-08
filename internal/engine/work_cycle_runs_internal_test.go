package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The work cycle is the engine's background executor: an assigned task is
// claimed, run as a recorded attempt, and settled — callers never block on
// the work and read the outcome from the run record.

// wcProvider is a controllable provider for work-cycle tests. Each QuerySync
// call runs onCall (if set) and then, when release is non-nil, blocks until
// release closes or the context ends.
type wcProvider struct {
	calls   atomic.Int32
	resp    string
	err     error
	release chan struct{}
	onCall  func()
}

func (p *wcProvider) Name() string               { return "wcmock" }
func (p *wcProvider) Ping(context.Context) error { return nil }
func (p *wcProvider) SupportsTools() bool        { return false }
func (p *wcProvider) Close() error               { return nil }
func (p *wcProvider) QuerySync(ctx context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	p.calls.Add(1)
	if p.onCall != nil {
		p.onCall()
	}
	if p.release != nil {
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	return []provider.ProviderMessage{{
		Role:    provider.RoleAssistant,
		Content: []provider.ContentBlock{{Type: provider.ContentText, Text: p.resp}},
	}}, nil
}

type wcEnv struct {
	eng    *Engine
	agent  *repository.Agent
	rt     *agent.Runtime
	roomID string
}

func newWCEnv(t *testing.T, prov provider.AIProvider) *wcEnv {
	t.Helper()
	eng, corp, _ := ccReadyEngine(t)
	ag := ccCreateAgent(t, eng.DB, corp.ID, "Worker", "SWE", "IC")
	rt := ccRegisterRuntime(t, eng, ag, prov)
	room, err := eng.ChatRoomManager.CreateRoom(t.Context(), "wc-room", "work", "system")
	require.NoError(t, err)
	return &wcEnv{eng: eng, agent: ag, rt: rt, roomID: room.ID}
}

// assigned creates a task in the env room, assigns it to the env agent and
// returns the assigned-status snapshot the scheduler works from.
func (e *wcEnv) assigned(t *testing.T, title string) *repository.Task {
	t.Helper()
	ctx := t.Context()
	task, err := e.eng.TaskManager.CreateTask(ctx, title, "desc", "human", 2, e.roomID)
	require.NoError(t, err)
	require.NoError(t, e.eng.TaskManager.AssignTask(ctx, task.ID, e.agent.ID))
	snap, err := e.eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	return snap
}

func (e *wcEnv) status(t *testing.T, taskID string) repository.TaskStatus {
	t.Helper()
	got, err := e.eng.TaskManager.GetTask(t.Context(), taskID)
	require.NoError(t, err)
	return got.Status
}

func (e *wcEnv) runs(t *testing.T, taskID string) []*repository.TaskRun {
	t.Helper()
	runs, err := e.eng.TaskManager.ListRuns(t.Context(), taskID, 0)
	require.NoError(t, err)
	return runs
}

func (e *wcEnv) roomHas(t *testing.T, senderID, substr string) bool {
	t.Helper()
	msgs, err := e.eng.ChatRoomManager.GetMessages(t.Context(), e.roomID, 50)
	require.NoError(t, err)
	for _, m := range msgs {
		if m.SenderID == senderID && strings.Contains(m.Content, substr) {
			return true
		}
	}
	return false
}

func quietWorkCycleConfig() WorkCycleConfig {
	cfg := DefaultWorkCycleConfig()
	cfg.PollInterval = time.Hour // tests drive triggers explicitly
	return cfg
}

func TestWorkCycle_Success_RecordsReportAndCompletes(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "shipped the endpoint"})
	task := env.assigned(t, "Build endpoint")

	NewWorkCycleScheduler(env.eng, quietWorkCycleConfig()).executeWorkCycle(t.Context(), env.agent.ID, task)

	// Deliverables check out: the claim awaits review (chain of command).
	assert.Equal(t, repository.TaskStatusInReview, env.status(t, task.ID))
	runs := env.runs(t, task.ID)
	require.Len(t, runs, 1)
	assert.Equal(t, repository.TaskRunSucceeded, runs[0].Status)
	assert.Equal(t, "shipped the endpoint", runs[0].Report)
	assert.NotNil(t, runs[0].FinishedAt)
	assert.True(t, env.roomHas(t, env.agent.ID, "shipped the endpoint"), "the report is posted to the task room")
	assert.Equal(t, agent.StatusIdle, env.rt.GetStatus(), "the agent is released for its next task")
}

func TestWorkCycle_WorkError_RecordsFailureAndBlocks(t *testing.T) {
	env := newWCEnv(t, &wcProvider{err: errors.New("provider exploded")})
	task := env.assigned(t, "Doomed")

	NewWorkCycleScheduler(env.eng, quietWorkCycleConfig()).executeWorkCycle(t.Context(), env.agent.ID, task)

	assert.Equal(t, repository.TaskStatusBlocked, env.status(t, task.ID))
	runs := env.runs(t, task.ID)
	require.Len(t, runs, 1)
	assert.Equal(t, repository.TaskRunFailed, runs[0].Status)
	assert.Contains(t, runs[0].Error, "provider exploded")
	assert.True(t, env.roomHas(t, env.agent.ID, "I encountered an error"))
}

func TestWorkCycle_Timeout_RecordsTimeoutAndBlocks(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "never", release: make(chan struct{})})
	task := env.assigned(t, "Slow")
	cfg := quietWorkCycleConfig()
	cfg.ThinkTimeout = 50 * time.Millisecond

	NewWorkCycleScheduler(env.eng, cfg).executeWorkCycle(t.Context(), env.agent.ID, task)

	assert.Equal(t, repository.TaskStatusBlocked, env.status(t, task.ID))
	runs := env.runs(t, task.ID)
	require.Len(t, runs, 1)
	assert.Equal(t, repository.TaskRunFailed, runs[0].Status)
	assert.Contains(t, runs[0].Error, "timed out")
}

func TestWorkCycle_RacingTriggers_RunTheTaskOnce(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	task := env.assigned(t, "Contended")
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())

	var wg sync.WaitGroup
	for range 4 {
		snap := *task // every trigger holds its own copy of the same assigned snapshot
		wg.Go(func() { wcs.executeWorkCycle(t.Context(), env.agent.ID, &snap) })
	}
	wg.Wait()

	assert.Equal(t, int32(1), prov.calls.Load(), "exactly one trigger wins the claim")
	assert.Len(t, env.runs(t, task.ID), 1)
	assert.Equal(t, repository.TaskStatusInReview, env.status(t, task.ID))
}

func TestWorkCycle_TaskTakenElsewhere_DoesNotRun(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	task := env.assigned(t, "Picked up in chat")
	// The agent's chat turn (or a human) moved the task first.
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(t.Context(), task.ID, repository.TaskStatusInProgress, env.agent.ID))

	NewWorkCycleScheduler(env.eng, quietWorkCycleConfig()).executeWorkCycle(t.Context(), env.agent.ID, task)

	assert.Zero(t, prov.calls.Load())
	assert.Empty(t, env.runs(t, task.ID), "a lost claim leaves no run behind")
}

func TestWorkCycle_AgentSettledStatus_IsKept(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  repository.TaskStatus
	}{
		{"self-completed", repository.TaskStatusCompleted},
		{"self-blocked", repository.TaskStatusBlocked},
		{"self-review", repository.TaskStatusInReview},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := &wcProvider{resp: "report"}
			env := newWCEnv(t, prov)
			task := env.assigned(t, "Self-managed")
			// The agent moves its own task through its tools mid-loop.
			prov.onCall = func() {
				_ = env.eng.TaskManager.UpdateTaskStatusBy(t.Context(), task.ID, tc.set, env.agent.ID)
			}

			NewWorkCycleScheduler(env.eng, quietWorkCycleConfig()).executeWorkCycle(t.Context(), env.agent.ID, task)

			assert.Equal(t, tc.set, env.status(t, task.ID), "the scheduler never overrides the agent's own verdict")
			runs := env.runs(t, task.ID)
			require.Len(t, runs, 1)
			assert.Equal(t, repository.TaskRunSucceeded, runs[0].Status)
		})
	}
}

func TestWorkCycle_SubtasksOpenedMidCycle_ParentWaitsThenFinishes(t *testing.T) {
	prov := &wcProvider{resp: "delegated the parts"}
	env := newWCEnv(t, prov)
	ctx := t.Context()
	parent := env.assigned(t, "Big job")
	var sub *repository.Task
	// The agent splits its task while working on it.
	prov.onCall = func() {
		if sub == nil {
			var err error
			sub, err = env.eng.TaskManager.CreateSubtask(ctx, parent.ID, "Part", "", env.agent.ID, 0)
			require.NoError(t, err)
		}
	}
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())
	wcs.Start(ctx)
	defer wcs.Stop()

	wcs.executeWorkCycle(ctx, env.agent.ID, parent)
	assert.Equal(t, repository.TaskStatusInProgress, env.status(t, parent.ID),
		"a parent with open subtasks cannot complete — it waits")
	assert.True(t, env.roomHas(t, systemActor, "waiting for its subtasks"))

	// A colleague without a runtime holds the subtask, so only the parent
	// is executed by the scheduler.
	ghost := ccCreateAgent(t, env.eng.DB, env.eng.CorpID(), "Ghost", "SWE", "IC")
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, sub.ID, ghost.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, sub.ID, repository.TaskStatusInProgress, ghost.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, sub.ID, repository.TaskStatusCompleted, ghost.ID))

	require.Eventually(t, func() bool {
		return env.status(t, parent.ID) == repository.TaskStatusInReview
	}, 5*time.Second, 20*time.Millisecond, "the last subtask completing re-triggers the parent's assignee")
	assert.Len(t, env.runs(t, parent.ID), 2, "the finishing pass is its own recorded attempt")
}

func TestWorkCycle_ParentWithOpenSubtasks_IsNotDispatched(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	ctx := t.Context()
	parent := env.assigned(t, "Parent")
	_, err := env.eng.TaskManager.CreateSubtask(ctx, parent.ID, "Child", "", "human", 0)
	require.NoError(t, err)
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())
	wcs.Start(ctx)
	defer wcs.Stop()

	assert.False(t, wcs.dispatch(ctx, parent))
	wcs.pollAssignWork(ctx)
	time.Sleep(50 * time.Millisecond)
	assert.Zero(t, prov.calls.Load(), "a task is not ready while its subtasks are open")
}

func TestWorkCycle_AssignmentEvent_RunsInBackground(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "background report"})
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())
	wcs.Start(t.Context())
	defer wcs.Stop()

	task := env.assigned(t, "Fire and forget")

	require.Eventually(t, func() bool {
		runs := env.runs(t, task.ID)
		return len(runs) == 1 && runs[0].Status == repository.TaskRunSucceeded
	}, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, "background report", env.runs(t, task.ID)[0].Report)
	assert.Equal(t, repository.TaskStatusInReview, env.status(t, task.ID))
}

func TestWorkCycle_Poll_PicksUpMissedAssignment(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "late pickup"})
	// Assigned while no scheduler listened — only the poll can find it.
	task := env.assigned(t, "Missed trigger")
	cfg := DefaultWorkCycleConfig()
	cfg.PollInterval = 20 * time.Millisecond
	wcs := NewWorkCycleScheduler(env.eng, cfg)
	wcs.Start(t.Context())
	defer wcs.Stop()

	require.Eventually(t, func() bool {
		return env.status(t, task.ID) == repository.TaskStatusInReview
	}, 5*time.Second, 20*time.Millisecond)
}

func TestWorkCycle_Stop_InterruptsInFlightRun(t *testing.T) {
	prov := &wcProvider{resp: "unreachable", release: make(chan struct{})}
	env := newWCEnv(t, prov)
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())
	wcs.Start(t.Context())
	task := env.assigned(t, "Cut short")
	require.Eventually(t, func() bool { return prov.calls.Load() == 1 }, 5*time.Second, 10*time.Millisecond)

	wcs.Stop() // must wait for the cycle to record its interruption

	runs := env.runs(t, task.ID)
	require.Len(t, runs, 1)
	assert.Equal(t, repository.TaskRunInterrupted, runs[0].Status)
	assert.Contains(t, runs[0].Error, "stopped")
	assert.Equal(t, repository.TaskStatusBlocked, env.status(t, task.ID), "requeueable instead of stuck in_progress")
	assert.Zero(t, wcs.ActiveCount(env.agent.ID))
}

func TestWorkCycle_StartRunFailure_HandsTaskBackAsBlocked(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	task := env.assigned(t, "No ledger")
	_, err := env.eng.DB.Exec(`DROP TABLE task_runs`)
	require.NoError(t, err)

	NewWorkCycleScheduler(env.eng, quietWorkCycleConfig()).executeWorkCycle(t.Context(), env.agent.ID, task)

	assert.Zero(t, prov.calls.Load(), "an attempt that cannot be recorded must not run")
	assert.Equal(t, repository.TaskStatusBlocked, env.status(t, task.ID))
}

func TestWorkCycle_Dispatch_SkipsUnavailableAgents(t *testing.T) {
	prov := &wcProvider{resp: "done"}
	env := newWCEnv(t, prov)
	ctx := t.Context()
	task := env.assigned(t, "Waiting")
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())

	assert.False(t, wcs.dispatch(ctx, task), "a stopped scheduler starts no cycles")

	wcs.Start(ctx)
	defer wcs.Stop()
	env.rt.SetStatus(agent.StatusOffline)
	assert.False(t, wcs.dispatch(ctx, task), "offline agents get no work")
	env.rt.SetStatus(agent.StatusIdle)

	wcs.SimulateActiveLoad(env.agent.ID, 1)
	assert.False(t, wcs.dispatch(ctx, task), "an agent at capacity gets no second cycle")
	wcs.SimulateActiveLoad(env.agent.ID, 0)

	created, err := env.eng.TaskManager.CreateTask(ctx, "Unassigned", "", "human", 2, env.roomID)
	require.NoError(t, err)
	assert.False(t, wcs.dispatch(ctx, created), "only assigned (or finishing) tasks are dispatched")

	assert.Zero(t, prov.calls.Load())
}

func TestWorkCycle_AutoAssign_OffByDefault(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "done"})
	ctx := t.Context()
	task, err := env.eng.TaskManager.CreateTask(ctx, "Unowned", "", "human", 2, env.roomID)
	require.NoError(t, err)
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())

	wcs.pollAssignWork(ctx)

	got, err := env.eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Empty(t, got.AssignedTo, "assignment belongs to the orchestrator, delegators and humans")
	assert.Equal(t, repository.TaskStatusCreated, got.Status)
}

func TestWorkCycle_StopWithoutStart_ReturnsImmediately(t *testing.T) {
	env := newWCEnv(t, &wcProvider{})
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())

	stopped := make(chan struct{})
	go func() {
		wcs.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop on a never-started scheduler must not block")
	}
}

func TestWorkCycle_RestartAfterStop_DispatchesAgain(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "second life"})
	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())
	ctx := t.Context()
	wcs.Start(ctx)
	wcs.Stop()
	first := wcs.Done()

	wcs.Start(ctx)
	defer wcs.Stop()
	task := env.assigned(t, "After restart")

	require.Eventually(t, func() bool {
		return env.status(t, task.ID) == repository.TaskStatusInReview
	}, 5*time.Second, 20*time.Millisecond)
	select {
	case <-wcs.Done():
		t.Fatal("the restarted poll loop must expose a fresh, open Done channel")
	default:
	}
	select {
	case <-first:
	default:
		t.Fatal("the first run's Done channel must stay closed")
	}
}

func TestWorkCycleConfig_ZeroValueIsUsable(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "zero config"})
	wcs := NewWorkCycleScheduler(env.eng, WorkCycleConfig{})

	assert.Equal(t, DefaultWorkCycleConfig().PollInterval, wcs.config.PollInterval)
	assert.Equal(t, 1, wcs.config.MaxConcurrentPerAgent)
	assert.Zero(t, wcs.config.ThinkTimeout, "zero ThinkTimeout means unbounded")

	wcs.Start(t.Context()) // a zero PollInterval would panic the ticker
	wcs.Stop()
}
