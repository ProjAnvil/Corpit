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
