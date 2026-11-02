package engine

import (
	"encoding/json"
	"fmt"
)

// ChatOrchestrationMode selects how speakers are chosen in a group chat room.
//
// Note: do NOT name this "OrchestrationStage" — that name is already taken by
// task_orchestrator.go for the task orchestration state machine, which is
// completely orthogonal to this type.
type ChatOrchestrationMode string

const (
	// ModeFreeform: the existing emergent/freeform behaviour (AutoChatScheduler
	// + perception layer + [PASS]). The default; zero behaviour change.
	ModeFreeform ChatOrchestrationMode = "freeform"

	// ModeSequential: strictly chained turns in a preset order (A→B→C→...).
	ModeSequential ChatOrchestrationMode = "sequential"

	// ModeConcurrent: parallel fan-out; all agents are triggered at once, then
	// results aggregate into the next round.
	ModeConcurrent ChatOrchestrationMode = "concurrent"

	// ModeHandoff: @mention with strengthened semantics — the mentioned agent
	// gains exclusive speaking rights for the next turn.
	ModeHandoff ChatOrchestrationMode = "handoff"

	// ModeGroupChat: orchestrator-driven selection_func strategy (round-robin /
	// perception / pluggable).
	ModeGroupChat ChatOrchestrationMode = "groupchat"
)

// validModes is the set of accepted ChatOrchestrationMode values.
var validModes = map[ChatOrchestrationMode]bool{
	ModeFreeform:   true,
	ModeSequential: true,
	ModeConcurrent: true,
	ModeHandoff:    true,
	ModeGroupChat:  true,
}

// ParseMode validates s and returns the corresponding ChatOrchestrationMode.
// Unrecognized values return an error so dirty DB data cannot fail silently.
func ParseMode(s string) (ChatOrchestrationMode, error) {
	m := ChatOrchestrationMode(s)
	if !validModes[m] {
		return "", fmt.Errorf("invalid orchestration mode %q (want one of freeform, sequential, concurrent, handoff, groupchat)", s)
	}
	return m, nil
}

// String returns the string form of m.
func (m ChatOrchestrationMode) String() string { return string(m) }

// NeedsOrchestrationScheduler reports whether m requires the OrchestrationScheduler
// rather than the legacy AutoChatScheduler.
// freeform → false (AutoChat path); everything else → true.
func (m ChatOrchestrationMode) NeedsOrchestrationScheduler() bool {
	return m != ModeFreeform
}

// IsCentralLoop reports whether m uses the central-loop code path
// (sequential / handoff) rather than the event-fanout path (concurrent / groupchat).
func (m ChatOrchestrationMode) IsCentralLoop() bool {
	return m == ModeSequential || m == ModeHandoff
}

// ChatOrchestrationConfig is the deserialized form of the orchestration_config JSON column.
// Different modes use different fields; unused fields stay zero-valued.
//
// Naming note: this type serves ChatOrchestrationMode only; the
// OrchestrationConfig in task_orchestrator.go is the task orchestration
// config, completely orthogonal to this type — do not mix them up.
type ChatOrchestrationConfig struct {
	// Sequential: agent order, cycled by array index. Empty falls back to
	// join order + hierarchy rank.
	AgentOrder []string `json:"agent_order,omitempty"`
	// Sequential: how many cycles to run before stopping (0 = a single round,
	// K = K+1 rounds).
	Rounds int `json:"rounds,omitempty"`
	// GroupChat: selection strategy name. "perception" (default) |
	// "round_robin" | a custom registered name.
	SelectionFunc string `json:"selection_func,omitempty"`
	// GroupChat: how many speakers to select per turn in round-robin mode
	// (default 1).
	SelectPerTurn int `json:"select_per_turn,omitempty"`
	// Handoff: stop after this many consecutive turns without an @ target
	// (default 2).
	HandoffIdleLimit int `json:"handoff_idle_limit,omitempty"`
}

// MarshalConfig serializes cfg to a JSON string. Empty/zero config marshals to "".
func MarshalConfig(cfg ChatOrchestrationConfig) (string, error) {
	if isEmptyConfig(cfg) {
		return "", nil
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("marshal orchestration config: %w", err)
	}
	return string(b), nil
}

// UnmarshalConfig deserializes a JSON string into ChatOrchestrationConfig.
// Empty string yields the zero value.
func UnmarshalConfig(s string) (ChatOrchestrationConfig, error) {
	if s == "" {
		return ChatOrchestrationConfig{}, nil
	}
	var cfg ChatOrchestrationConfig
	if err := json.Unmarshal([]byte(s), &cfg); err != nil {
		return ChatOrchestrationConfig{}, fmt.Errorf("unmarshal orchestration config: %w", err)
	}
	return cfg, nil
}

// isEmptyConfig reports whether every field of cfg is the zero value.
func isEmptyConfig(cfg ChatOrchestrationConfig) bool {
	return len(cfg.AgentOrder) == 0 &&
		cfg.Rounds == 0 &&
		cfg.SelectionFunc == "" &&
		cfg.SelectPerTurn == 0 &&
		cfg.HandoffIdleLimit == 0
}
