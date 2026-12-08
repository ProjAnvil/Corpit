package engine_test

// tool_approval_roomid_test.go — approval requests must carry the room that
// triggered them so the frontend no longer needs an ownership-fallback to
// place a pending approval card. RequestApprovalBoundary gained a roomID
// first parameter; the legacy RequestApproval keeps an empty RoomID.

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A timed-out approval must publish tool.approval_resolved. Without it the
// ask card stays pending in the browser and its buttons return 404, because
// the manager no longer holds the ID.
func TestRequestApprovalBoundary_TimeoutPublishesResolved(t *testing.T) {
	m, eb := newTestApprovalManager(t)
	m.SetTimeout(100 * time.Millisecond)

	resolved := make(chan engine.Event, 2)
	eb.Subscribe(engine.EventToolApprovalResolved, func(e engine.Event) { resolved <- e })

	resp := m.RequestApprovalBoundary("room-9", "agent-1", "Alice", "corpit_invite_agent", "", nil)
	assert.Equal(t, engine.DecisionDeny, resp.Decision)
	assert.Empty(t, m.ListPending(), "timed out approval should be cleaned up")

	select {
	case evt := <-resolved:
		assert.Equal(t, "room-9", evt.RoomID)
		data, ok := evt.Data.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "deny", data["decision"])
		assert.Equal(t, true, data["timed_out"])
		assert.NotEmpty(t, data["approval_id"])
	case <-time.After(time.Second):
		t.Fatal("timeout must publish tool.approval_resolved so the ask card leaves the client")
	}
}

// The needed event must expose agent_id and room_id in its data as well as on
// the envelope, so a reconnected client can render the card without guessing.
func TestRequestApprovalBoundary_NeededEventCarriesAgentAndRoom(t *testing.T) {
	m, eb := newTestApprovalManager(t)
	m.SetTimeout(2 * time.Second)

	needed := make(chan engine.Event, 2)
	eb.Subscribe(engine.EventToolApprovalNeeded, func(e engine.Event) { needed <- e })

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.RequestApprovalBoundary("room-5", "agent-7", "Bob", "corpit_invite_agent", "", map[string]any{"reason": "review"})
	}()

	select {
	case evt := <-needed:
		data, ok := evt.Data.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "agent-7", data["agent_id"])
		assert.Equal(t, "room-5", data["room_id"])
		assert.Equal(t, "corpit_invite_agent", data["tool_name"])
	case <-time.After(time.Second):
		t.Fatal("expected tool.approval_needed event")
	}

	// Resolve so the goroutine does not wait for the full timeout.
	require.Eventually(t, func() bool { return len(m.ListPending()) == 1 }, time.Second, 10*time.Millisecond)
	require.NoError(t, m.Resolve(m.ListPending()[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAllow}))
	<-done
}

// The tool.approval_needed event must carry RoomID, and the PendingApproval
// surfaced by ListPending must expose the same value.
func TestRequestApprovalBoundary_EventCarriesRoomID(t *testing.T) {
	m, eb := newTestApprovalManager(t)

	var gotRoomID atomic.Value
	eb.Subscribe(engine.EventToolApprovalNeeded, func(e engine.Event) {
		gotRoomID.Store(e.RoomID)
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.RequestApprovalBoundary("room-42", "agent-1", "Alice", "Bash", "", nil)
	}()

	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	assert.Equal(t, "room-42", gotRoomID.Load(),
		"tool.approval_needed event must carry the triggering room's ID")

	pending := m.ListPending()
	require.Len(t, pending, 1)
	assert.Equal(t, "room-42", pending[0].RoomID,
		"PendingApproval must expose RoomID so the API can forward it")

	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}

// The room-scoped variant preserves the boundary key alongside roomID.
func TestRequestApprovalBoundary_RoomAndBoundaryTogether(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.RequestApprovalBoundary("room-7", "agent-2", "Bob", "Write", "/outside/A",
			map[string]any{"path": "/outside/A/f"})
	}()

	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	pending := m.ListPending()
	require.Len(t, pending, 1)
	assert.Equal(t, "room-7", pending[0].RoomID)
	assert.Equal(t, "/outside/A", pending[0].BoundaryKey)

	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}

// The legacy RequestApproval (no room context — enforcer/topic_tracker paths)
// keeps an empty RoomID, unchanged.
func TestRequestApproval_LegacyKeepsEmptyRoomID(t *testing.T) {
	m, eb := newTestApprovalManager(t)

	var gotRoomID atomic.Value
	eb.Subscribe(engine.EventToolApprovalNeeded, func(e engine.Event) {
		gotRoomID.Store(e.RoomID)
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.RequestApproval("agent-1", "Alice", "Bash", nil)
	}()

	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	assert.Empty(t, gotRoomID.Load())
	pending := m.ListPending()
	require.Len(t, pending, 1)
	assert.Empty(t, pending[0].RoomID)

	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}
