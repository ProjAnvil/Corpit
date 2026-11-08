package engine

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Resume replays done-step results into the next work prompt; restart resets
// the progress; both are human-only.

func TestResume_ReplaysDoneStepResultsIntoPrompt(t *testing.T) {
	var gotPrompt string
	prov := &wcProvider{resp: "resumed and finished"}
	env := newWCEnv(t, &promptCapture{inner: prov, capture: &gotPrompt})
	ctx := t.Context()
	task := env.assigned(t, "Interrupted")
	_, err := env.eng.TaskManager.UpdateSteps(ctx, task.ID, env.agent.ID, []repository.TaskStep{
		{Title: "定位缺陷", Status: repository.TaskStepDone, Result: "是空指针，在 parser.go:42"},
		{Title: "修复并测试", Status: repository.TaskStepInProgress},
	})
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, env.agent.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusBlocked, env.agent.ID))

	_, err = env.eng.TaskManager.ResumeTask(ctx, task.ID, env.agent.ID)
	require.Error(t, err, "agents cannot resume")
	require.NoError(t, func() error { _, err := env.eng.TaskManager.ResumeTask(ctx, task.ID, "human"); return err }())

	NewWorkCycleScheduler(env.eng, quietWorkCycleConfig()).executeWorkCycle(ctx, env.agent.ID, task)
	assert.Contains(t, gotPrompt, "already done")
	assert.Contains(t, gotPrompt, "定位缺陷")
	assert.Contains(t, gotPrompt, "是空指针", "the done step's result is replayed")
}

func TestRestart_ResetsStepProgress(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "fresh"})
	ctx := t.Context()
	task := env.assigned(t, "Restart me")
	_, err := env.eng.TaskManager.UpdateSteps(ctx, task.ID, env.agent.ID, []repository.TaskStep{
		{Title: "one", Status: repository.TaskStepDone, Result: "partial"},
		{Title: "two", Status: repository.TaskStepPending},
	})
	require.NoError(t, err)
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, env.agent.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusBlocked, env.agent.ID))

	got, err := env.eng.TaskManager.RestartTask(ctx, task.ID, "human")
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusAssigned, got.Status)
	steps, err := env.eng.TaskManager.ListSteps(ctx, task.ID)
	require.NoError(t, err)
	require.Len(t, steps, 2)
	assert.Equal(t, repository.TaskStepPending, steps[0].Status)
	assert.Empty(t, steps[0].Result, "restart wipes results too")
}

func TestArchiveTask_GuardsAndEvents(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "done"})
	ctx := t.Context()

	settled := env.assigned(t, "Done deal")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, settled.ID, repository.TaskStatusInProgress, env.agent.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, settled.ID, repository.TaskStatusInReview, env.agent.ID))
	require.NoError(t, env.eng.TaskManager.ReviewTask(ctx, settled.ID, "approve", "human", ""))

	require.Error(t, env.eng.TaskManager.ArchiveTask(ctx, settled.ID, env.agent.ID, false), "agents cannot archive")
	require.NoError(t, env.eng.TaskManager.ArchiveTask(ctx, settled.ID, "human", false))
	got, err := env.eng.TaskManager.GetTask(ctx, settled.ID)
	require.NoError(t, err)
	require.NotNil(t, got.ArchivedAt)
	require.NoError(t, env.eng.TaskManager.ArchiveTask(ctx, settled.ID, "human", false), "archiving is idempotent")

	active, err := env.eng.TaskManager.ListTasks(ctx, nil)
	require.NoError(t, err)
	for _, tk := range active {
		assert.NotEqual(t, settled.ID, tk.ID)
	}
	archived, err := env.eng.TaskManager.ListArchivedTasks(ctx, nil)
	require.NoError(t, err)
	require.Len(t, archived, 1)

	require.NoError(t, env.eng.TaskManager.UnarchiveTask(ctx, settled.ID, "human"))
	require.Error(t, env.eng.TaskManager.UnarchiveTask(ctx, settled.ID, env.agent.ID), "agents cannot unarchive")

	// Non-settled requires abandon (which cancels).
	open := env.assigned(t, "Still open")
	require.Error(t, env.eng.TaskManager.ArchiveTask(ctx, open.ID, "human", false))
	require.NoError(t, env.eng.TaskManager.ArchiveTask(ctx, open.ID, "human", true))
	got, err = env.eng.TaskManager.GetTask(ctx, open.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusCancelled, got.Status)
}

func TestReopenTask_HumanOnly(t *testing.T) {
	env := newWCEnv(t, &wcProvider{})
	ctx := t.Context()
	task := env.assigned(t, "Approved too soon")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, env.agent.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInReview, env.agent.ID))
	require.NoError(t, env.eng.TaskManager.ReviewTask(ctx, task.ID, "approve", "human", ""))

	require.Error(t, env.eng.TaskManager.ReopenTask(ctx, task.ID, env.agent.ID))
	require.NoError(t, env.eng.TaskManager.ReopenTask(ctx, task.ID, "human"))
	got, err := env.eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusInReview, got.Status)
}

// compile-time: promptCapture stays in sync with the provider interface.
var _ provider.AIProvider = (*promptCapture)(nil)
