package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Steps (the assignee's plan) and the review chain: an agent's completion
// claim lands the task in the pending-verification state (in_review); the assignee's superior in the
// chain of command (ReportsTo; the human above the CEO) approves or rejects.

// setReportsTo points an agent at its superior in the chain of command.
func setReportsTo(t *testing.T, repo *repository.AgentRepo, ctx context.Context, ag *repository.Agent, bossID string) {
	t.Helper()
	ag.ReportsTo = bossID
	require.NoError(t, repo.Update(ctx, ag))
}

func TestTaskManager_UpdateSteps_AssigneeReplacesPlan(t *testing.T) {
	db, corp, taskMgr, bus, roomID := setupTaskTest(t)
	ctx := t.Context()
	alice := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	task, err := taskMgr.CreateTask(ctx, "Do the thing", "", "human", 2, roomID)
	require.NoError(t, err)
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, alice.ID))

	var events []string
	bus.Subscribe(engine.EventTaskStepsUpdated, func(e engine.Event) {
		events = append(events, string(e.Type))
	})

	steps, err := taskMgr.UpdateSteps(ctx, task.ID, alice.ID, []repository.TaskStep{
		{Title: "调研", Status: repository.TaskStepInProgress},
		{Title: "实现", Status: repository.TaskStepPending},
	})
	require.NoError(t, err)
	require.Len(t, steps, 2)
	assert.Equal(t, repository.TaskStepInProgress, steps[0].Status)
	assert.Equal(t, []string{"task.steps_updated"}, events)

	got, err := taskMgr.ListSteps(ctx, task.ID)
	require.NoError(t, err)
	assert.Len(t, got, 2)

	// Wholesale replace with a shorter list.
	_, err = taskMgr.UpdateSteps(ctx, task.ID, alice.ID, []repository.TaskStep{
		{Title: "调研", Status: repository.TaskStepDone},
		{Title: "实现", Status: repository.TaskStepInProgress},
		{Title: "测试", Status: repository.TaskStepPending},
	})
	require.NoError(t, err)
	got, err = taskMgr.ListSteps(ctx, task.ID)
	require.NoError(t, err)
	assert.Len(t, got, 3)
}

func TestTaskManager_UpdateSteps_OnlyAssignee(t *testing.T) {
	db, corp, taskMgr, _, roomID := setupTaskTest(t)
	ctx := t.Context()
	alice := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	bob := createTestAgent(t, db, corp.ID, "Bob", "SWE", "IC")
	task, err := taskMgr.CreateTask(ctx, "T", "", "human", 2, roomID)
	require.NoError(t, err)
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, alice.ID))

	_, err = taskMgr.UpdateSteps(ctx, task.ID, bob.ID, []repository.TaskStep{{Title: "sabotage"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "only the assignee")

	_, err = taskMgr.UpdateSteps(ctx, task.ID, alice.ID, []repository.TaskStep{{Title: "ok"}})
	assert.NoError(t, err)
}

func TestTaskManager_UpdateSteps_Rules(t *testing.T) {
	db, corp, taskMgr, _, roomID := setupTaskTest(t)
	ctx := t.Context()
	alice := createTestAgent(t, db, corp.ID, "Alice", "SWE", "IC")
	task, err := taskMgr.CreateTask(ctx, "T", "", "human", 2, roomID)
	require.NoError(t, err)
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, alice.ID))

	_, err = taskMgr.UpdateSteps(ctx, task.ID, alice.ID, nil)
	require.Error(t, err, "an empty plan clears the list — use it only via the clearing form")
	assert.Contains(t, err.Error(), "at least one")

	many := make([]repository.TaskStep, 11)
	for i := range many {
		many[i] = repository.TaskStep{Title: "s"}
	}
	_, err = taskMgr.UpdateSteps(ctx, task.ID, alice.ID, many)
	require.Error(t, err, "plans are capped")
	assert.Contains(t, err.Error(), "at most 10")

	_, err = taskMgr.UpdateSteps(ctx, task.ID, alice.ID, []repository.TaskStep{
		{Title: "a", Status: repository.TaskStepInProgress},
		{Title: "b", Status: repository.TaskStepInProgress},
	})
	require.Error(t, err, "only one step may be in progress at a time")
	assert.Contains(t, err.Error(), "one step may be in progress")

	_, err = taskMgr.UpdateSteps(ctx, task.ID, alice.ID, []repository.TaskStep{{Title: ""}})
	require.Error(t, err, "steps need titles")
	assert.Contains(t, err.Error(), "title")
}

func TestTaskManager_ReviewChain_ApproveAndReject(t *testing.T) {
	db, corp, taskMgr, bus, roomID := setupTaskTest(t)
	ctx := t.Context()
	ceo := createTestAgent(t, db, corp.ID, "Ceo", "CEO", "CEO")
	mgr := createTestAgent(t, db, corp.ID, "Morgan", "Manager", "Manager")
	ic := createTestAgent(t, db, corp.ID, "Ivy", "SWE", "IC")
	agentRepo := repository.NewAgentRepo(db.DB)
	setReportsTo(t, agentRepo, ctx, mgr, ceo.ID)
	setReportsTo(t, agentRepo, ctx, ic, mgr.ID)

	task, err := taskMgr.CreateTask(ctx, "Needs review", "", "human", 2, roomID)
	require.NoError(t, err)
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, ic.ID))
	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, ic.ID))
	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInReview, ic.ID))

	// Wrong reviewers: a peer, the assignee, someone else's boss.
	peer := createTestAgent(t, db, corp.ID, "Peer", "SWE", "IC")
	for _, actor := range []string{peer.ID, ic.ID, mgr.ID + "x"} {
		err := taskMgr.ReviewTask(ctx, task.ID, "approve", actor, "")
		require.Error(t, err, "actor %s must not review", actor)
		assert.Contains(t, err.Error(), "reviewer")
	}

	var statuses []string
	bus.Subscribe(engine.EventTaskUpdated, func(e engine.Event) {
		if data, ok := e.Data.(map[string]string); ok && data["task_id"] == task.ID {
			statuses = append(statuses, data["status"])
		}
	})

	// Direct manager approves → completed.
	require.NoError(t, taskMgr.ReviewTask(ctx, task.ID, "approve", mgr.ID, "looks good"))
	got, err := taskMgr.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusCompleted, got.Status)

	// Reject path: back to assigned for another attempt.
	task2, err := taskMgr.CreateTask(ctx, "Rework", "", "human", 2, roomID)
	require.NoError(t, err)
	require.NoError(t, taskMgr.AssignTask(ctx, task2.ID, ic.ID))
	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, task2.ID, repository.TaskStatusInProgress, ic.ID))
	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, task2.ID, repository.TaskStatusInReview, ic.ID))
	require.NoError(t, taskMgr.ReviewTask(ctx, task2.ID, "reject", mgr.ID, "redo the export"))
	got, err = taskMgr.GetTask(ctx, task2.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusAssigned, got.Status)
}

func TestTaskManager_ReviewChain_CEOReviewedByHuman(t *testing.T) {
	db, corp, taskMgr, _, roomID := setupTaskTest(t)
	ctx := t.Context()
	ceo := createTestAgent(t, db, corp.ID, "Ceo", "CEO", "CEO")
	task, err := taskMgr.CreateTask(ctx, "CEO deliverable", "", "human", 2, roomID)
	require.NoError(t, err)
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, ceo.ID))
	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, ceo.ID))
	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInReview, ceo.ID))

	require.Error(t, taskMgr.ReviewTask(ctx, task.ID, "approve", ceo.ID, ""),
		"the CEO cannot approve their own work")

	require.NoError(t, taskMgr.ReviewTask(ctx, task.ID, "approve", "human", ""), "the CEO's reviewer is the human owner")
	got, err := taskMgr.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusCompleted, got.Status)
}

func TestTaskManager_AgentCompletion_LandsInReview(t *testing.T) {
	db, corp, taskMgr, _, roomID := setupTaskTest(t)
	ctx := t.Context()
	ic := createTestAgent(t, db, corp.ID, "Ivy", "SWE", "IC")
	task, err := taskMgr.CreateTask(ctx, "Claimed done", "", "human", 2, roomID)
	require.NoError(t, err)
	require.NoError(t, taskMgr.AssignTask(ctx, task.ID, ic.ID))
	require.NoError(t, taskMgr.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInProgress, ic.ID))

	// An agent's completion claim never finishes the task directly: it moves
	// to review, where the chain of command decides.
	require.NoError(t, taskMgr.ClaimCompletion(ctx, task.ID, ic.ID))
	got, err := taskMgr.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusInReview, got.Status)
}
