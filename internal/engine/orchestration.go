package engine

import (
	"encoding/json"
	"fmt"
)

// ChatOrchestrationMode selects how speakers are chosen in a group chat room.
//
// 注意：禁用 "OrchestrationStage" 命名——后者已被 task_orchestrator.go 占用
// 表示任务编排状态机，与本类型完全正交。
type ChatOrchestrationMode string

const (
	// ModeFreeform: 现有自由涌现式（AutoChatScheduler + 感知层 + [PASS]）。
	// 默认值，零行为变化。
	ModeFreeform ChatOrchestrationMode = "freeform"

	// ModeSequential: 严格按预设顺序链式触发（A→B→C→...）。
	ModeSequential ChatOrchestrationMode = "sequential"

	// ModeConcurrent: 并发扇出，所有 agent 同时被触发后聚合进入下一轮。
	ModeConcurrent ChatOrchestrationMode = "concurrent"

	// ModeHandoff: @mention 强化语义，被 @ 者获得下一轮独占发言权。
	ModeHandoff ChatOrchestrationMode = "handoff"

	// ModeGroupChat: 编排器主导的 selection_func 策略（round-robin / 感知 / 可插拔）。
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
// 未识别值返回错误，避免 DB 脏数据导致沉默错误。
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
// freeform → false（走 AutoChat）；其余 → true。
func (m ChatOrchestrationMode) NeedsOrchestrationScheduler() bool {
	return m != ModeFreeform
}

// IsCentralLoop reports whether m uses the central-loop code path
// (sequential / handoff) rather than the event-fanout path (concurrent / groupchat).
func (m ChatOrchestrationMode) IsCentralLoop() bool {
	return m == ModeSequential || m == ModeHandoff
}

// ChatOrchestrationConfig is the deserialized form of the orchestration_config JSON column.
// 不同 mode 用不同字段，未用字段保持零值。
//
// 注意命名：本类型专门服务于 ChatOrchestrationMode；task_orchestrator.go 内的
// OrchestrationConfig 是任务编排配置，与本类型完全正交，勿混用。
type ChatOrchestrationConfig struct {
	// Sequential: agent 顺序，按数组下标循环。空则按成员加入顺序 + 层级排序。
	AgentOrder []string `json:"agent_order,omitempty"`
	// Sequential: 循环几轮后停止（0 = 仅一轮，K = K+1 轮）。
	Rounds int `json:"rounds,omitempty"`
	// GroupChat: selection 策略名。"perception"(默认) | "round_robin" | 自定义注册名。
	SelectionFunc string `json:"selection_func,omitempty"`
	// GroupChat: round-robin 模式下每轮选 N 个（默认 1）。
	SelectPerTurn int `json:"select_per_turn,omitempty"`
	// Handoff: 连续多少轮无 @ 目标后停止（默认 2）。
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
