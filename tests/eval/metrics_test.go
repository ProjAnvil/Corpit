//go:build eval

package eval

import (
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
)

// TestMentionEventMetric_FiltersHumanSender verifies Bug #2: MentionEventMetric
// must only pass on agent-originated mention events, not human-originated ones.
// The human trigger message often contains @mentions (e.g. "@Alice confirm with
// @Bob"), which fire EventAgentMentioned with sender_id="human". These must not
// satisfy a metric that checks whether an agent @mentioned someone.
func TestMentionEventMetric_FiltersHumanSender(t *testing.T) {
	deps := &EvalDeps{
		AgentNameToID: map[string]string{
			"Alice": "agent-alice",
			"Bob":   "agent-bob",
		},
	}

	tests := []struct {
		name      string
		target    string
		events    []engine.Event
		wantPass  bool
		wantScore float64
	}{
		{
			name:   "human mention only -> FAIL (false positive prevented)",
			target: "Bob",
			events: []engine.Event{
				{
					Type:    engine.EventAgentMentioned,
					AgentID: "agent-bob",
					Data: map[string]string{
						"sender_id":  "human",
						"agent_id":   "agent-bob",
						"matched_by": "Bob",
					},
				},
			},
			wantPass:  false,
			wantScore: 0,
		},
		{
			name:   "agent mention -> PASS",
			target: "Bob",
			events: []engine.Event{
				{
					Type:    engine.EventAgentMentioned,
					AgentID: "agent-bob",
					Data: map[string]string{
						"sender_id":  "agent-alice",
						"agent_id":   "agent-bob",
						"matched_by": "Bob",
					},
				},
			},
			wantPass:  true,
			wantScore: 1,
		},
		{
			name:   "human + agent mention -> PASS (agent mention satisfies)",
			target: "Bob",
			events: []engine.Event{
				{
					Type:    engine.EventAgentMentioned,
					AgentID: "agent-bob",
					Data: map[string]string{
						"sender_id":  "human",
						"agent_id":   "agent-bob",
						"matched_by": "Bob",
					},
				},
				{
					Type:    engine.EventAgentMentioned,
					AgentID: "agent-bob",
					Data: map[string]string{
						"sender_id":  "agent-alice",
						"agent_id":   "agent-bob",
						"matched_by": "Bob",
					},
				},
			},
			wantPass:  true,
			wantScore: 1,
		},
		{
			name:   "agent mention for different target -> FAIL",
			target: "Bob",
			events: []engine.Event{
				{
					Type:    engine.EventAgentMentioned,
					AgentID: "agent-alice",
					Data: map[string]string{
						"sender_id":  "agent-charlie",
						"agent_id":   "agent-alice",
						"matched_by": "Alice",
					},
				},
			},
			wantPass:  false,
			wantScore: 0,
		},
		{
			name:      "no events -> FAIL",
			target:    "Bob",
			events:    []engine.Event{},
			wantPass:  false,
			wantScore: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			metric := MentionEventMetric(tt.target)
			trace := &EvalTrace{
				MentionEvents: tt.events,
				Deps:          deps,
			}
			result := metric.Evaluate(trace)
			if result.Passed != tt.wantPass {
				t.Errorf("Passed = %v, want %v (reason: %s)", result.Passed, tt.wantPass, result.Reason)
			}
			if result.Score != tt.wantScore {
				t.Errorf("Score = %v, want %v", result.Score, tt.wantScore)
			}
		})
	}
}

// =====================================================================
// Event-driven tool-calling metric tests (DSN_35 refactor)
//
// These tests construct a trace with RoomsCreated / MembersJoined and assert
// each metric's verdict — ZERO database access.  This is the core proof
// that the refactor decoupled metrics from storage.
// =====================================================================

// traceForToolMetrics builds a minimal *EvalTrace populated only with
// event-captured fields.  No DB, no repos — pure data.
func traceForToolMetrics(rooms []*repository.ChatRoom, members []JoinedMember) *EvalTrace {
	return &EvalTrace{
		RoomID:    "room-trigger",
		StartTime: time.Now().Add(-30 * time.Second),
		Deps: &EvalDeps{
			AgentNameToID: map[string]string{
				"Alice":   "agent-alice",
				"Bob":     "agent-bob",
				"Charlie": "agent-charlie",
			},
		},
		RoomsCreated:  rooms,
		MembersJoined: members,
	}
}

// TestRoomExistsMetric_ReadsTrace verifies the event-driven RoomExistsMetric
// passes when the named room appears in trace.RoomsCreated and fails
// otherwise — with no DB access.
func TestRoomExistsMetric_ReadsTrace(t *testing.T) {
	rooms := []*repository.ChatRoom{
		{ID: "room-q3", Name: "q3-planning", CreatedAt: time.Now()},
	}
	trace := traceForToolMetrics(rooms, nil)

	t.Run("room present -> PASS", func(t *testing.T) {
		m := RoomExistsMetric("q3-planning")
		r := m.Evaluate(trace)
		assert.True(t, r.Passed, "reason: %s", r.Reason)
		assert.Equal(t, 1.0, r.Score)
	})

	t.Run("room absent -> FAIL", func(t *testing.T) {
		m := RoomExistsMetric("sprint-review")
		r := m.Evaluate(trace)
		assert.False(t, r.Passed)
		assert.Equal(t, 0.0, r.Score)
	})

	t.Run("empty RoomsCreated -> FAIL", func(t *testing.T) {
		m := RoomExistsMetric("q3-planning")
		r := m.Evaluate(traceForToolMetrics(nil, nil))
		assert.False(t, r.Passed)
	})
}

// TestRoomExistsMetric_NilEntriesSkipped verifies nil room pointers in
// trace.RoomsCreated are safely skipped (defensive).
func TestRoomExistsMetric_NilEntriesSkipped(t *testing.T) {
	rooms := []*repository.ChatRoom{
		nil,
		{ID: "room-q3", Name: "q3-planning"},
		nil,
	}
	trace := traceForToolMetrics(rooms, nil)

	m := RoomExistsMetric("q3-planning")
	r := m.Evaluate(trace)
	assert.True(t, r.Passed, "reason: %s", r.Reason)
}

// TestMemberInvitedMetricInTriggerRoom_ReadsTrace verifies the
// MemberInvitedMetric (no room name) scans trace.MembersJoined for the
// agent in trace.RoomID.
func TestMemberInvitedMetricInTriggerRoom_ReadsTrace(t *testing.T) {
	members := []JoinedMember{
		{AgentID: "agent-bob", RoomID: "room-trigger", At: time.Now()},
		{AgentID: "agent-alice", RoomID: "other-room", At: time.Now()},
	}
	trace := traceForToolMetrics(nil, members)

	t.Run("Bob joined trigger room -> PASS", func(t *testing.T) {
		m := MemberInvitedMetric("Bob")
		r := m.Evaluate(trace)
		assert.True(t, r.Passed, "reason: %s", r.Reason)
		assert.Equal(t, 1.0, r.Score)
	})

	t.Run("Charlie not in trigger room -> FAIL", func(t *testing.T) {
		m := MemberInvitedMetric("Charlie")
		r := m.Evaluate(trace)
		assert.False(t, r.Passed)
		assert.Equal(t, 0.0, r.Score)
	})

	t.Run("Alice in other room (not trigger) -> FAIL", func(t *testing.T) {
		// Alice joined other-room, not the trigger room.
		m := MemberInvitedMetric("Alice")
		r := m.Evaluate(trace)
		assert.False(t, r.Passed)
	})
}

// TestMemberInvitedMetricInRoom_ReadsTrace verifies the room-resolving
// variant resolves roomName -> roomID via trace.RoomsCreated, then matches
// against trace.MembersJoined.  This covers TC-T4 (combo case).
func TestMemberInvitedMetricInRoom_ReadsTrace(t *testing.T) {
	rooms := []*repository.ChatRoom{
		{ID: "room-sprint", Name: "sprint-review", CreatedAt: time.Now()},
	}
	members := []JoinedMember{
		{AgentID: "agent-bob", RoomID: "room-sprint", At: time.Now()},
		{AgentID: "agent-charlie", RoomID: "room-sprint", At: time.Now()},
	}
	trace := traceForToolMetrics(rooms, members)

	t.Run("Bob in sprint-review -> PASS", func(t *testing.T) {
		m := MemberInvitedMetricInRoom("Bob", "sprint-review")
		r := m.Evaluate(trace)
		assert.True(t, r.Passed, "reason: %s", r.Reason)
		assert.Equal(t, 1.0, r.Score)
	})

	t.Run("Charlie in sprint-review -> PASS", func(t *testing.T) {
		m := MemberInvitedMetricInRoom("Charlie", "sprint-review")
		r := m.Evaluate(trace)
		assert.True(t, r.Passed)
	})

	t.Run("Bob in nonexistent room -> FAIL (room not created)", func(t *testing.T) {
		m := MemberInvitedMetricInRoom("Bob", "nonexistent")
		r := m.Evaluate(trace)
		assert.False(t, r.Passed)
	})
}

// TestMemberInvitedMetric_UnknownAgent verifies the agent name lookup fails
// cleanly (no panic, no DB call) when the name is not in AgentNameToID.
func TestMemberInvitedMetric_UnknownAgent(t *testing.T) {
	trace := traceForToolMetrics(nil, nil)

	m := MemberInvitedMetric("Unknown")
	r := m.Evaluate(trace)
	assert.False(t, r.Passed)
	assert.Contains(t, r.Reason, "not found in registry")
}

// TestMemberInvitedMetric_NilDeps verifies that nil Deps yields a clean
// FAIL rather than a nil-pointer panic.
func TestMemberInvitedMetric_NilDeps(t *testing.T) {
	trace := &EvalTrace{
		RoomID:        "room-trigger",
		MembersJoined: []JoinedMember{{AgentID: "agent-bob", RoomID: "room-trigger"}},
	}

	m := MemberInvitedMetric("Bob")
	r := m.Evaluate(trace)
	assert.False(t, r.Passed)
	assert.Contains(t, r.Reason, "no deps")
}

// TestToolCalledMetric_CreateRoom_ReadsTrace verifies the create-room
// side-effect inference passes iff trace.RoomsCreated is non-empty.
func TestToolCalledMetric_CreateRoom_ReadsTrace(t *testing.T) {
	t.Run("rooms created -> PASS", func(t *testing.T) {
		trace := traceForToolMetrics(
			[]*repository.ChatRoom{{ID: "r1", Name: "q3", CreatedAt: time.Now()}},
			nil,
		)
		m := ToolCalledMetric("corpit_create_room")
		r := m.Evaluate(trace)
		assert.True(t, r.Passed, "reason: %s", r.Reason)
		assert.Equal(t, 1.0, r.Score)
	})

	t.Run("no rooms created -> FAIL", func(t *testing.T) {
		trace := traceForToolMetrics(nil, nil)
		m := ToolCalledMetric("corpit_create_room")
		r := m.Evaluate(trace)
		assert.False(t, r.Passed)
		assert.Equal(t, 0.0, r.Score)
	})
}

// TestToolCalledMetric_InviteAgent_ReadsTrace verifies the invite-agent
// side-effect inference passes iff trace.MembersJoined contains an entry
// in the trigger room.
func TestToolCalledMetric_InviteAgent_ReadsTrace(t *testing.T) {
	t.Run("member joined trigger room -> PASS", func(t *testing.T) {
		trace := traceForToolMetrics(nil, []JoinedMember{
			{AgentID: "agent-bob", RoomID: "room-trigger", At: time.Now()},
		})
		m := ToolCalledMetric("corpit_invite_agent")
		r := m.Evaluate(trace)
		assert.True(t, r.Passed, "reason: %s", r.Reason)
		assert.Equal(t, 1.0, r.Score)
	})

	t.Run("member joined OTHER room only -> FAIL", func(t *testing.T) {
		trace := traceForToolMetrics(nil, []JoinedMember{
			{AgentID: "agent-bob", RoomID: "other-room", At: time.Now()},
		})
		m := ToolCalledMetric("corpit_invite_agent")
		r := m.Evaluate(trace)
		assert.False(t, r.Passed)
	})

	t.Run("no members joined -> FAIL", func(t *testing.T) {
		trace := traceForToolMetrics(nil, nil)
		m := ToolCalledMetric("corpit_invite_agent")
		r := m.Evaluate(trace)
		assert.False(t, r.Passed)
	})
}

// TestToolCalledMetric_UnknownTool verifies unsupported tool names return a
// clean "not implemented" FAIL.
func TestToolCalledMetric_UnknownTool(t *testing.T) {
	trace := traceForToolMetrics(nil, nil)
	m := ToolCalledMetric("corpit_unknown")
	r := m.Evaluate(trace)
	assert.False(t, r.Passed)
	assert.Contains(t, r.Reason, "not implemented")
}
