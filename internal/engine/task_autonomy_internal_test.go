package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Autonomous task flow (DSN_54): agents claim cards from the board pool, the
// reviewer is woken when a task enters review, and a blocked task retries once
// before it is escalated.

func TestClaimTask_AssignsOpenCardOnce(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	alice := ccCreateAgent(t, eng.DB, corp.ID, "Claim A", "SWE", "IC")
	bob := ccCreateAgent(t, eng.DB, corp.ID, "Claim B", "SWE", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "claim-room", "pool", "human")
	require.NoError(t, err)

	task, err := eng.TaskManager.CreateTask(ctx, "Pool card", "desc", "human", 2, room.ID)
	require.NoError(t, err)

	open, err := eng.TaskManager.ListOpenTasks(ctx)
	require.NoError(t, err)
	require.Len(t, open, 1)
	assert.Equal(t, task.ID, open[0].ID)

	var assigned Event
	eng.EventBus.Subscribe(EventTaskAssigned, func(e Event) { assigned = e })

	got, err := eng.TaskManager.ClaimTask(ctx, task.ID, alice.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusAssigned, got.Status)
	assert.Equal(t, alice.ID, got.AssignedTo)
	assert.Equal(t, "claimed", assigned.Data.(map[string]string)["action"])

	// The card left the pool.
	open, err = eng.TaskManager.ListOpenTasks(ctx)
	require.NoError(t, err)
	assert.Empty(t, open)

	// A second claim loses: the card is owned.
	_, err = eng.TaskManager.ClaimTask(ctx, task.ID, bob.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already assigned")

	// A started card is not claimable either.
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))
	_, err = eng.TaskManager.ClaimTask(ctx, task.ID, bob.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already assigned")

	// Unassigned cards outside created are rejected too.
	stray, err := eng.TaskManager.CreateTask(ctx, "Stray", "", "human", 2, room.ID)
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, stray.ID, repository.TaskStatusCancelled))
	_, err = eng.TaskManager.ClaimTask(ctx, stray.ID, bob.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "only an unclaimed task")
}

func TestReviewRequest_WakesSuperior(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	mgr := ccCreateAgent(t, eng.DB, corp.ID, "Morgan", "Manager", "Manager")
	ic := ccCreateAgent(t, eng.DB, corp.ID, "Ivy", "SWE", "IC")
	agentRepo := repository.NewAgentRepo(eng.DB)
	ic.ReportsTo = mgr.ID
	require.NoError(t, agentRepo.Update(ctx, ic))

	room, err := eng.ChatRoomManager.CreateRoom(ctx, "review-room", "review", "human")
	require.NoError(t, err)
	task, err := eng.TaskManager.CreateTask(ctx, "Needs sign-off", "", "human", 2, room.ID)
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, ic.ID))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))

	waker := NewReviewWaker(eng)
	waker.Start(ctx)
	defer waker.Stop()

	require.NoError(t, eng.TaskManager.ClaimCompletion(ctx, task.ID, ic.ID))

	// The reviewer is now a member of the task room and was mentioned.
	member, err := eng.ChatRoomManager.IsMember(ctx, room.ID, mgr.ID)
	require.NoError(t, err)
	assert.True(t, member, "the reviewer joins the task room")

	msgs, err := eng.ChatRoomManager.GetMessages(ctx, room.ID, 50)
	require.NoError(t, err)
	var found *repository.Message
	for _, m := range msgs {
		if m.SenderID == systemActor && strings.Contains(m.Content, task.ID) {
			found = m
			break
		}
	}
	require.NotNil(t, found, "a review request lands in the task room")
	assert.Contains(t, found.Content, "@Morgan")
	assert.Contains(t, found.Content, "corpit_review_task")
}

func TestReviewRequest_TopOfChainStaysHuman(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ceo := ccCreateAgent(t, eng.DB, corp.ID, "Cora", "CEO", "CEO")

	room, err := eng.ChatRoomManager.CreateRoom(ctx, "ceo-review", "review", "human")
	require.NoError(t, err)
	task, err := eng.TaskManager.CreateTask(ctx, "CEO deliverable", "", "human", 2, room.ID)
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, ceo.ID))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))

	var got Event
	eng.EventBus.Subscribe(EventTaskReviewRequested, func(e Event) { got = e })

	waker := NewReviewWaker(eng)
	waker.Start(ctx)
	defer waker.Stop()

	require.NoError(t, eng.TaskManager.ClaimCompletion(ctx, task.ID, ceo.ID))

	data := got.Data.(map[string]string)
	assert.Equal(t, "human", data["reviewer"], "the CEO reports to the human owner")

	msgs, err := eng.ChatRoomManager.GetMessages(ctx, room.ID, 50)
	require.NoError(t, err)
	for _, m := range msgs {
		assert.NotContains(t, m.Content, "@Cora", "no agent is woken for a human review")
	}
}

func TestWorkCycle_BlockedTask_RetriesOnceThenEscalates(t *testing.T) {
	env := newWCEnv(t, &wcProvider{resp: "done"})
	ctx := t.Context()
	task := env.assigned(t, "Flaky work")
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))

	fail := func() {
		run, err := env.eng.TaskManager.StartRun(ctx, task.ID, env.agent.ID)
		require.NoError(t, err)
		require.NoError(t, env.eng.TaskManager.FinishRun(ctx, run, repository.TaskRunFailed, "", "boom"))
		require.NoError(t, env.eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusBlocked))
	}

	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())

	fail()
	require.Equal(t, repository.TaskStatusBlocked, env.status(t, task.ID))
	wcs.retryBlocked(ctx)
	assert.Equal(t, repository.TaskStatusAssigned, env.status(t, task.ID), "the first failure is retried automatically")

	// Second failure: no third attempt, the card stays blocked for a human or
	// the assignee's superior to reassign.
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))
	fail()
	wcs.retryBlocked(ctx)
	assert.Equal(t, repository.TaskStatusBlocked, env.status(t, task.ID))

	wcs.mu.Lock()
	notified := wcs.blockedNotified[task.ID]
	wcs.mu.Unlock()
	assert.NotEmpty(t, notified, "the exhausted retry is escalated once")

	// Re-running the sweep does not re-notify.
	wcs.retryBlocked(ctx)
	wcs.mu.Lock()
	assert.Equal(t, notified, wcs.blockedNotified[task.ID])
	wcs.mu.Unlock()
}

func TestWorkCycle_ScanPool_OffersEachVersionOnce(t *testing.T) {
	prov := &wcProvider{resp: "no suitable task"}
	env := newWCEnv(t, prov)
	ctx := t.Context()
	_, err := env.eng.TaskManager.CreateTask(ctx, "Open card", "desc", "human", 2, env.roomID)
	require.NoError(t, err)

	wcs := NewWorkCycleScheduler(env.eng, quietWorkCycleConfig())
	wcs.mu.Lock()
	wcs.running = true
	wcs.mu.Unlock()
	defer func() {
		wcs.mu.Lock()
		wcs.running = false
		wcs.mu.Unlock()
	}()

	wcs.scanPool(ctx)
	require.Eventually(t, func() bool { return prov.calls.Load() > 0 }, 2*time.Second, 10*time.Millisecond,
		"an idle agent is offered the pool")

	before := prov.calls.Load()
	wcs.scanPool(ctx) // same pool version: no second offer
	time.Sleep(100 * time.Millisecond)
	assert.Equal(t, before, prov.calls.Load())
}

func TestPoolVersionOf_ChangesWithPool(t *testing.T) {
	assert.Equal(t, poolVersionOf(nil), poolVersionOf([]*repository.Task{}))
	base := time.Now()
	a := []*repository.Task{{ID: "a", UpdatedAt: base}}
	b := []*repository.Task{{ID: "a", UpdatedAt: base}, {ID: "b", UpdatedAt: base}}
	assert.NotEqual(t, poolVersionOf(a), poolVersionOf(b))
	c := []*repository.Task{{ID: "a", UpdatedAt: base.Add(time.Second)}}
	assert.NotEqual(t, poolVersionOf(a), poolVersionOf(c))
}
