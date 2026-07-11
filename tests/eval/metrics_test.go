//go:build eval

package eval

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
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
