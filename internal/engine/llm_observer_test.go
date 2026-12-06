package engine

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/observer"
)

func TestEventBusLLMObserverRepublishesAspects(t *testing.T) {
	bus := NewEventBus()
	obs := NewEventBusLLMObserver(bus)

	var ends []observer.LLMTurnEnd
	done := make(chan struct{})
	startSub := bus.Subscribe(EventLLMTurnStarted, func(evt Event) {
		s, ok := evt.Data.(observer.LLMTurnStart)
		require.True(t, ok, "start payload type = %T", evt.Data)
		assert.Equal(t, "ag-1", s.AgentID)
	})
	endSub := bus.Subscribe(EventLLMTurnCompleted, func(evt Event) {
		e, ok := evt.Data.(observer.LLMTurnEnd)
		require.True(t, ok, "end payload type = %T", evt.Data)
		ends = append(ends, e)
		close(done)
	})
	defer bus.Unsubscribe(startSub)
	defer bus.Unsubscribe(endSub)

	obs.OnLLMTurnStart(observer.LLMTurnStart{
		AgentID: "ag-1", AgentName: "Alice", Purpose: observer.LLMPurposeDecide,
	})
	obs.OnLLMTurnEnd(observer.LLMTurnEnd{
		AgentID: "ag-1", AgentName: "Alice", Purpose: observer.LLMPurposeDecide,
		Status: observer.LLMStatusOK, Duration: 820 * time.Millisecond,
	})

	<-done
	require.Len(t, ends, 1)
	assert.Equal(t, observer.LLMPurposeDecide, ends[0].Purpose)
	assert.Equal(t, 820*time.Millisecond, ends[0].Duration)
}
