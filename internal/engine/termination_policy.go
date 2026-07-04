package engine

import (
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// TerminationPolicy decides whether the orchestration loop should stop.
// 中心化 loop 路径专用（sequential / handoff）。
type TerminationPolicy interface {
	// ShouldStop returns stop=true if the loop must terminate. reason is a human-readable
	// explanation written to DecisionRecord.Reason / audit log.
	ShouldStop(state LoopState) (stop bool, reason string)
}

// LoopState is the read-only snapshot a TerminationPolicy inspects each iteration.
type LoopState struct {
	RoomID          string
	Mode            ChatOrchestrationMode
	TurnCount       int
	MaxTurns        int
	RoundCount      int // sequential 已完成的完整轮数
	ConsecutiveNoAt int // handoff 连续无 @ 的轮数
	LastSpeakers    []string
	Members         []*repository.RoomMember
}

// --- 内置实现 ---

// SequentialRoundPolicy stops after TargetRounds complete rounds.
// TargetRounds corresponds to config.Rounds+1 (0 → 一轮).
type SequentialRoundPolicy struct {
	TargetRounds int
}

// ShouldStop implements TerminationPolicy.
func (p SequentialRoundPolicy) ShouldStop(state LoopState) (bool, string) {
	if state.RoundCount >= p.TargetRounds {
		return true, "sequential rounds exhausted"
	}
	return false, ""
}

// MaxIterationsPolicy stops when TurnCount reaches MaxTurns.
// 通常作为组合策略与其他 policy AND 组合。
type MaxIterationsPolicy struct {
	MaxTurns int
}

// ShouldStop implements TerminationPolicy.
func (p MaxIterationsPolicy) ShouldStop(state LoopState) (bool, string) {
	if p.MaxTurns > 0 && state.TurnCount >= p.MaxTurns {
		return true, "max turns reached"
	}
	return false, ""
}

// AllPassedPolicy stops after PassThreshold consecutive PASS decisions.
// 仅适用于允许 [PASS] 的模式（groupchat）。
type AllPassedPolicy struct {
	PassThreshold int
}

// ShouldStop implements TerminationPolicy.
func (p AllPassedPolicy) ShouldStop(state LoopState) (bool, string) {
	if p.PassThreshold > 0 && state.ConsecutiveNoAt >= p.PassThreshold {
		return true, "all agents passed"
	}
	return false, ""
}

// HandoffNoTargetPolicy stops after IdleLimit consecutive rounds with no @ target.
type HandoffNoTargetPolicy struct {
	IdleLimit int
}

// ShouldStop implements TerminationPolicy.
func (p HandoffNoTargetPolicy) ShouldStop(state LoopState) (bool, string) {
	if p.IdleLimit > 0 && state.ConsecutiveNoAt >= p.IdleLimit {
		return true, "handoff idle limit reached"
	}
	return false, ""
}

// CompositePolicy AND-combines multiple policies: any policy returning stop halts the loop.
type CompositePolicy struct {
	Policies []TerminationPolicy
}

// ShouldStop implements TerminationPolicy.
func (c CompositePolicy) ShouldStop(state LoopState) (bool, string) {
	for _, p := range c.Policies {
		if stop, reason := p.ShouldStop(state); stop {
			return true, reason
		}
	}
	return false, ""
}
