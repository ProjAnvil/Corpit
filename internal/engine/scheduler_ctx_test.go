package engine

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSchedulerSurvivesCallerCancel pins the production fix: a scheduler
// started (or lazily restarted) from a request-scoped context must survive
// that context's cancellation — the SendMessage handler's lazy restart
// previously bound the scheduler's lifetime to the HTTP request, killing
// in-flight generation with "langchain stream: context canceled" the
// moment the request completed.
func TestSchedulerSurvivesCallerCancel(t *testing.T) {
	eng := newPartnerTestEngine(t)
	// The bare engine does not wire ChatRoomManager (StartWithCorpID does);
	// attach it directly for this scheduler-lifecycle test. The corp row
	// must exist for the room's FK.
	corp, err := eng.CorpManager.CreateCorp(context.Background(), "ctx-detach-corp", "test")
	require.NoError(t, err)
	corpID := corp.ID
	eng.ChatRoomManager = NewChatRoomManager(eng.roomRepo, eng.messageRepo, eng.agentRepo, eng.EventBus, corpID)
	roomID := seedFreeformRoom(t, eng)

	// A caller context that gets canceled right after starting the scheduler.
	callerCtx, cancel := context.WithCancel(context.Background())
	err = eng.EnsureSchedulerForRoom(callerCtx, roomID, SchedulerTypeEventDriven)
	require.NoError(t, err)
	cancel()

	assert.True(t, eng.IsSchedulerRunning(roomID),
		"scheduler must survive the triggering request's cancellation")

	// And it stays running (no deferred cancellation lands a beat later).
	time.Sleep(50 * time.Millisecond)
	assert.True(t, eng.IsSchedulerRunning(roomID))

	// Explicit stop still works through the scheduler's own cancel.
	eng.StopConversation(roomID)
	assert.False(t, eng.IsSchedulerRunning(roomID))
}

// seedFreeformRoom creates a minimal group room via the chat manager.
func seedFreeformRoom(t *testing.T, eng *Engine) string {
	t.Helper()
	ctx := context.Background()
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "ctx-detach-room", "scheduler ctx detach test", "human")
	require.NoError(t, err)
	return room.ID
}
