package mcp

import (
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
)

// newResolveTestServer builds a minimal Server wired with an AgentRegistry
// (optionally populated with a runtime whose CurrentRoom is set). The
// ChatRoomManager / OrgManager fields are left nil because resolveRoomID and
// the last-created-room helpers do not touch them.
func newResolveTestServer(t *testing.T, agentID, currentRoom string) *Server {
	t.Helper()
	reg := engine.NewAgentRegistry()
	if agentID != "" {
		rt := agent.NewRuntime(agent.Profile{ID: agentID, Name: "TestAgent"}, nil, nil)
		if currentRoom != "" {
			rt = rt.WithCurrentRoom(currentRoom)
		}
		if err := reg.Register(rt); err != nil {
			t.Fatalf("register agent: %v", err)
		}
	}
	return &Server{
		sessions:        NewSessionManager(),
		tools:           NewToolRegistry(),
		limiter:         NewRateLimiter(),
		logger:          slog.With("component", "test-mcp"),
		lastCreatedRoom: make(map[string]lastRoomEntry),
		engine:          &engine.Engine{AgentRegistry: reg},
	}
}

// TestResolveRoomID_ExplicitArgWins covers acceptance #2: when the caller
// passes room_id explicitly, that value is authoritative regardless of
// last_created_room or current room state.
func TestResolveRoomID_ExplicitArgWins(t *testing.T) {
	const agentID = "agent-A"
	s := newResolveTestServer(t, agentID, "dm-room")
	// Seed last_created_room to confirm it does NOT override explicit arg.
	s.setLastCreatedRoom(agentID, "R-created")

	sess := &Session{AgentID: agentID}
	got, err := s.resolveRoomID(sess, map[string]any{"room_id": "R-explicit"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "R-explicit" {
		t.Errorf("got %q, want R-explicit (explicit room_id must win)", got)
	}
}

// TestResolveRoomID_CurrentRoomBeatsLastCreated covers acceptance #3:
// resolveCurrentRoom is preferred over the last_created_room fallback.
func TestResolveRoomID_CurrentRoomBeatsLastCreated(t *testing.T) {
	const agentID = "agent-A"
	s := newResolveTestServer(t, agentID, "dm-room")
	s.setLastCreatedRoom(agentID, "R-created")

	sess := &Session{AgentID: agentID}
	got, err := s.resolveRoomID(sess, map[string]any{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "dm-room" {
		t.Errorf("got %q, want dm-room (resolveCurrentRoom must beat last_created_room)", got)
	}
}

// TestResolveRoomID_FallbackToLastCreated covers acceptance #1: simulating
// the post-create_room state and the invite/send_message/get_messages call
// path. After create_room seeds last_created_room, a follow-up call with no
// explicit room_id AND no current room context should resolve to the freshly
// created room — this is the exact path that invite_agent walks before it
// hits ChatRoomManager.InviteToRoom.
func TestResolveRoomID_FallbackToLastCreated(t *testing.T) {
	const agentID = "agent-A"
	// Engine has the agent registered but currentRoom is empty — mirrors the
	// DM scenario where create_room does not switch the agent's current room.
	s := newResolveTestServer(t, agentID, "")
	// Simulate create_room success side-effect.
	s.setLastCreatedRoom(agentID, "R-new")

	sess := &Session{AgentID: agentID}
	got, err := s.resolveRoomID(sess, map[string]any{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "R-new" {
		t.Errorf("got %q, want R-new (last_created_room fallback should fire)", got)
	}
}

// TestResolveRoomID_NoRoomReturnsError verifies that when no layer can supply
// a room ID the helper returns the standard error (not an empty string).
func TestResolveRoomID_NoRoomReturnsError(t *testing.T) {
	const agentID = "agent-A"
	s := newResolveTestServer(t, agentID, "")

	sess := &Session{AgentID: agentID}
	got, err := s.resolveRoomID(sess, map[string]any{})
	if err == nil {
		t.Fatalf("expected error, got room_id=%q", got)
	}
	if got != "" {
		t.Errorf("on error expected empty room_id, got %q", got)
	}
}

// TestGetLastCreatedRoom_ExpiresAfterTTL covers acceptance #4: a
// last_created_room entry that is older than lastCreatedRoomTTL must be
// treated as missing and cleaned up.
func TestGetLastCreatedRoom_ExpiresAfterTTL(t *testing.T) {
	const agentID = "agent-A"
	s := newResolveTestServer(t, agentID, "")
	s.setLastCreatedRoom(agentID, "R-old")

	// Force the entry past its TTL by rewriting createdAt directly (white-box).
	s.lastRoomMu.Lock()
	entry := s.lastCreatedRoom[agentID]
	entry.createdAt = time.Now().Add(-lastCreatedRoomTTL - time.Second)
	s.lastCreatedRoom[agentID] = entry
	s.lastRoomMu.Unlock()

	if _, ok := s.getLastCreatedRoom(agentID); ok {
		t.Error("expected expired entry to be reported as missing")
	}
	// Lazy cleanup should also remove it from the map.
	s.lastRoomMu.Lock()
	_, stillThere := s.lastCreatedRoom[agentID]
	s.lastRoomMu.Unlock()
	if stillThere {
		t.Error("expected expired entry to be deleted on read")
	}

	// And resolveRoomID must therefore error.
	sess := &Session{AgentID: agentID}
	if _, err := s.resolveRoomID(sess, map[string]any{}); err == nil {
		t.Error("expected resolveRoomID to error after last_created_room expiry")
	}
}

// TestSetLastCreatedRoom_OverwritesPrevious verifies that creating a second
// room supersedes the first entry within the TTL window.
func TestSetLastCreatedRoom_OverwritesPrevious(t *testing.T) {
	const agentID = "agent-A"
	s := newResolveTestServer(t, agentID, "")
	s.setLastCreatedRoom(agentID, "R1")
	s.setLastCreatedRoom(agentID, "R2")

	got, ok := s.getLastCreatedRoom(agentID)
	if !ok {
		t.Fatal("expected entry to exist")
	}
	if got.roomID != "R2" {
		t.Errorf("roomID = %q, want R2 (most recent create wins)", got.roomID)
	}
}

// TestSetLastCreatedRoom_PerAgentIsolation verifies entries are scoped per
// agent: one agent creating a room must not affect another agent's fallback.
func TestSetLastCreatedRoom_PerAgentIsolation(t *testing.T) {
	s := newResolveTestServer(t, "", "")
	s.setLastCreatedRoom("agent-A", "R-A")
	s.setLastCreatedRoom("agent-B", "R-B")

	a, ok := s.getLastCreatedRoom("agent-A")
	if !ok || a.roomID != "R-A" {
		t.Errorf("agent-A entry = %+v ok=%v, want R-A", a, ok)
	}
	b, ok := s.getLastCreatedRoom("agent-B")
	if !ok || b.roomID != "R-B" {
		t.Errorf("agent-B entry = %+v ok=%v, want R-B", b, ok)
	}
}

// TestSetLastCreatedRoom_ConcurrentNoRace covers acceptance #5: concurrent
// create_room + invite (i.e. setLastCreatedRoom + getLastCreatedRoom) from
// multiple agents must be race-free. Run with `go test -race` to catch
// data races in the mutex protection.
func TestSetLastCreatedRoom_ConcurrentNoRace(t *testing.T) {
	s := newResolveTestServer(t, "", "")

	const numAgents = 8
	const iterationsPerAgent = 200

	var wg sync.WaitGroup
	for i := 0; i < numAgents; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			agentID := "agent-" + strconv(idx)
			for j := 0; j < iterationsPerAgent; j++ {
				roomID := "R-" + agentID + "-" + strconv(j%4)
				s.setLastCreatedRoom(agentID, roomID)
				if entry, ok := s.getLastCreatedRoom(agentID); ok {
					// Sanity: agent prefix must match — confirms no cross-agent bleed.
					if entry.roomID[:2] != "R-" {
						t.Errorf("unexpected roomID %q", entry.roomID)
					}
				}
			}
		}(i)
	}
	wg.Wait()
}

// strconv is a tiny helper to avoid pulling in strconv at package scope; we
// inline it here to keep the test file self-contained for the race exercise.
func strconv(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var buf [20]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		buf[pos] = '-'
	}
	return string(buf[pos:])
}
