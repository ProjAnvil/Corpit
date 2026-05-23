//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// WaitForCondition polls until the condition is true or the timeout elapses.
// It fails the test if the condition is not met within the timeout.
func WaitForCondition(t *testing.T, timeout time.Duration, poll time.Duration, condition func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(poll)
	}
	if !condition() {
		t.Fatalf("condition not met within %s: %s", timeout, msg)
	}
}

// WaitForMessages waits for a room to have at least minCount messages and returns them.
func WaitForMessages(t *testing.T, env *E2EEnv, roomID string, minCount int, timeout time.Duration) []*repository.Message {
	t.Helper()
	ctx := context.Background()
	msgRepo := repository.NewMessageRepo(env.DB)

	var msgs []*repository.Message
	WaitForCondition(t, timeout, 50*time.Millisecond, func() bool {
		count, err := msgRepo.CountByRoom(ctx, roomID)
		if err != nil {
			return false
		}
		if count >= minCount {
			msgs, _ = msgRepo.ListByRoom(ctx, roomID, 100)
			return true
		}
		return false
	}, fmtMsg("room %s should have at least %d messages", roomID, minCount))

	return msgs
}

// WaitForTaskStatus waits for a task to reach the given status and returns the task.
func WaitForTaskStatus(t *testing.T, env *E2EEnv, taskID string, status repository.TaskStatus, timeout time.Duration) *repository.Task {
	t.Helper()
	ctx := context.Background()
	taskRepo := repository.NewTaskRepo(env.DB)

	var task *repository.Task
	WaitForCondition(t, timeout, 50*time.Millisecond, func() bool {
		loaded, err := taskRepo.GetByID(ctx, taskID)
		if err != nil {
			return false
		}
		task = loaded
		return loaded.Status == status
	}, fmtMsg("task %s should reach status %s", taskID, status))

	return task
}

// WaitForPhase waits for a room to reach the given phase.
func WaitForPhase(t *testing.T, env *E2EEnv, roomID string, phase repository.RoomPhase, timeout time.Duration) {
	t.Helper()
	ctx := context.Background()
	roomRepo := repository.NewRoomRepo(env.DB)

	WaitForCondition(t, timeout, 50*time.Millisecond, func() bool {
		room, err := roomRepo.GetRoom(ctx, roomID)
		if err != nil {
			return false
		}
		return room.Phase == phase
	}, fmtMsg("room %s should reach phase %s", roomID, phase))
}

// CountAgentMessages counts the number of messages from a specific agent in a room.
func CountAgentMessages(t *testing.T, env *E2EEnv, roomID string, agentID string) int {
	t.Helper()
	ctx := context.Background()
	msgRepo := repository.NewMessageRepo(env.DB)
	msgs, err := msgRepo.ListBySender(ctx, roomID, agentID, 100)
	require.NoError(t, err, "list messages for agent %s in room %s", agentID, roomID)
	return len(msgs)
}

// AssertAgentResponded asserts that an agent has sent at least one message in the room.
func AssertAgentResponded(t *testing.T, env *E2EEnv, roomID string, agentID string, msgAndArgs ...any) {
	t.Helper()
	count := CountAgentMessages(t, env, roomID, agentID)
	assert.True(t, count > 0, "expected agent %s to have responded in room %s, but found 0 messages", agentID, roomID)
}

// fmtMsg formats a wait condition message with optional arguments.
func fmtMsg(format string, args ...any) string {
	return fmt.Sprintf(format, args...) + " (timeout)"
}
