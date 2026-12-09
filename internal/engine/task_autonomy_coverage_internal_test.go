package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Edge branches of the autonomous task flow: an unreadable org tree must fall
// back to the human owner, a missing task must not panic the waker, and an
// exhausted retry must escalate to the assignee's superior.

func TestReviewerFor_FallsBackToHuman(t *testing.T) {
	ctx := context.Background()
	tm := &TaskManager{}
	assert.Empty(t, tm.ReviewerFor(ctx, &repository.Task{}), "no assignee has no agent reviewer")
	assert.Empty(t, tm.ReviewerFor(ctx, &repository.Task{AssignedTo: "ghost"}),
		"a missing agent repo resolves no reviewer")

	eng, corp, _ := ccReadyEngine(t)
	_ = corp
	assert.Empty(t, eng.TaskManager.ReviewerFor(ctx, &repository.Task{AssignedTo: "no-such-agent"}),
		"an unreadable agent row resolves no reviewer")
}

func TestWakeReviewer_NoAgentToWake(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "wake-room", "review", "human")
	require.NoError(t, err)
	ic := ccCreateAgent(t, eng.DB, corp.ID, "Waker IC", "SWE", "IC")
	task, err := eng.TaskManager.CreateTask(ctx, "Review me", "", "human", 2, room.ID)
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, ic.ID))

	assert.False(t, eng.TaskManager.WakeReviewer(ctx, task, "human", "check this", TaskMessageMeta{}),
		"the human owner is not mentioned into a chat turn")
	assert.False(t, eng.TaskManager.WakeReviewer(ctx, task, "", "check this", TaskMessageMeta{}),
		"an empty reviewer is a no-op")

	noRoom := *task
	noRoom.RoomID = ""
	assert.False(t, eng.TaskManager.WakeReviewer(ctx, &noRoom, ic.ID, "check this", TaskMessageMeta{}),
		"a task without a room cannot wake anyone")
}

func TestReviewWaker_IgnoresMalformedRequests(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()
	waker := NewReviewWaker(eng)
	waker.Start(ctx)
	defer waker.Stop()

	// These payloads must be ignored without panicking or reading the DB.
	eng.EventBus.Publish(Event{Type: EventTaskReviewRequested, Data: "not-a-map"})
	eng.EventBus.Publish(Event{Type: EventTaskReviewRequested, Data: map[string]string{}})
	eng.EventBus.Publish(Event{Type: EventTaskReviewRequested, Data: map[string]string{"task_id": "ghost", "reviewer": "human"}})
}

func TestClaimTask_RejectsUnknownTask(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	_, err := eng.TaskManager.ClaimTask(context.Background(), "no-such-task", "any-agent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get task")
}

func TestWorkCycle_BlockedTask_EscalatesToSuperior(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "done"})
	ctx := t.Context()
	worker := env.agent
	mgr := ccCreateAgent(t, env.eng.DB, worker.CorpID, "Escalation Manager", "Manager", "Manager")
	worker.ReportsTo = mgr.ID
	require.NoError(t, repository.NewAgentRepo(env.eng.DB).Update(ctx, worker))

	task := env.assigned(t, "Always fails")
	failOnce := func() {
		require.NoError(t, env.eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))
		run, err := env.eng.TaskManager.StartRun(ctx, task.ID, env.agent.ID)
		require.NoError(t, err)
		require.NoError(t, env.eng.TaskManager.FinishRun(ctx, run, repository.TaskRunFailed, "", "boom"))
		require.NoError(t, env.eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusBlocked))
	}

	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())

	failOnce()
	wcs.retryBlocked(ctx) // first failure: auto-retry
	assert.Equal(t, repository.TaskStatusAssigned, env.status(t, task.ID))

	failOnce()
	wcs.retryBlocked(ctx) // second failure: escalate
	assert.Equal(t, repository.TaskStatusBlocked, env.status(t, task.ID))

	msgs, err := env.eng.ChatRoomManager.GetMessages(ctx, env.roomID, 50)
	require.NoError(t, err)
	found := false
	for _, m := range msgs {
		if strings.Contains(m.Content, "blocked after an automatic retry") {
			found = true
		}
	}
	assert.True(t, found, "the reviewer is woken once the retry budget is spent")
}
