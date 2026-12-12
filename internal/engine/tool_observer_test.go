package engine

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/observer"
)

func TestEventBusToolObserverRepublishesAspects(t *testing.T) {
	bus := NewEventBus()
	obs := NewEventBusToolObserver(bus)

	var starts []observer.ToolCallStart
	var ends []observer.ToolCallEnd
	done := make(chan struct{})
	startSub := bus.Subscribe(EventToolCallStarted, func(evt Event) {
		s, ok := evt.Data.(observer.ToolCallStart)
		require.True(t, ok, "start payload type = %T", evt.Data)
		starts = append(starts, s)
	})
	endSub := bus.Subscribe(EventToolCallCompleted, func(evt Event) {
		e, ok := evt.Data.(observer.ToolCallEnd)
		require.True(t, ok, "end payload type = %T", evt.Data)
		ends = append(ends, e)
		close(done)
	})
	defer bus.Unsubscribe(startSub)
	defer bus.Unsubscribe(endSub)

	obs.OnToolStart(observer.ToolCallStart{
		CorpID: "corp-1", AgentID: "ag-1", AgentName: "Alice",
		Tool: "corpit_send_message", Args: map[string]any{"room_id": "r1"},
	})
	obs.OnToolEnd(observer.ToolCallEnd{
		CorpID: "corp-1", AgentID: "ag-1", AgentName: "Alice",
		Tool: "corpit_send_message", Status: observer.ToolStatusOK,
		Result:   map[string]any{"content": []map[string]any{{"type": "text", "text": "sent"}}},
		Duration: 25 * time.Millisecond,
	})

	<-done
	require.Len(t, starts, 1)
	assert.Equal(t, "corpit_send_message", starts[0].Tool)
	assert.Equal(t, "ag-1", starts[0].AgentID)

	require.Len(t, ends, 1)
	assert.Equal(t, observer.ToolStatusOK, ends[0].Status)
	assert.Equal(t, 25*time.Millisecond, ends[0].Duration)
}
