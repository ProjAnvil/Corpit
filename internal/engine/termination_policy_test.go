package engine

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSequentialRoundPolicy(t *testing.T) {
	p := SequentialRoundPolicy{TargetRounds: 2}
	stop, _ := p.ShouldStop(LoopState{RoundCount: 1})
	assert.False(t, stop)
	stop, reason := p.ShouldStop(LoopState{RoundCount: 2})
	assert.True(t, stop)
	assert.Equal(t, "sequential rounds exhausted", reason)
}

func TestMaxIterationsPolicy(t *testing.T) {
	p := MaxIterationsPolicy{MaxTurns: 5}
	stop, _ := p.ShouldStop(LoopState{TurnCount: 4})
	assert.False(t, stop)
	stop, reason := p.ShouldStop(LoopState{TurnCount: 5})
	assert.True(t, stop)
	assert.Equal(t, "max turns reached", reason)
}

func TestMaxIterationsPolicy_ZeroDisabled(t *testing.T) {
	p := MaxIterationsPolicy{MaxTurns: 0}
	stop, _ := p.ShouldStop(LoopState{TurnCount: 9999})
	assert.False(t, stop)
}

func TestAllPassedPolicy(t *testing.T) {
	p := AllPassedPolicy{PassThreshold: 3}
	stop, _ := p.ShouldStop(LoopState{ConsecutiveNoAt: 2})
	assert.False(t, stop)
	stop, reason := p.ShouldStop(LoopState{ConsecutiveNoAt: 3})
	assert.True(t, stop)
	assert.Equal(t, "all agents passed", reason)
}

func TestHandoffNoTargetPolicy(t *testing.T) {
	p := HandoffNoTargetPolicy{IdleLimit: 2}
	stop, _ := p.ShouldStop(LoopState{ConsecutiveNoAt: 1})
	assert.False(t, stop)
	stop, reason := p.ShouldStop(LoopState{ConsecutiveNoAt: 2})
	assert.True(t, stop)
	assert.Equal(t, "handoff idle limit reached", reason)
}

func TestCompositePolicy_AnyStop(t *testing.T) {
	c := CompositePolicy{
		Policies: []TerminationPolicy{
			MaxIterationsPolicy{MaxTurns: 10},
			SequentialRoundPolicy{TargetRounds: 2},
		},
	}
	stop, _ := c.ShouldStop(LoopState{TurnCount: 3, RoundCount: 1})
	assert.False(t, stop)
	stop, reason := c.ShouldStop(LoopState{TurnCount: 10, RoundCount: 1})
	assert.True(t, stop)
	assert.Equal(t, "max turns reached", reason)
	stop, reason = c.ShouldStop(LoopState{TurnCount: 3, RoundCount: 2})
	assert.True(t, stop)
	assert.Equal(t, "sequential rounds exhausted", reason)
}
