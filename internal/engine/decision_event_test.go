package engine

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublishAgentDecided(t *testing.T) {
	bus := NewEventBus()
	var got AgentDecision
	done := make(chan struct{})
	sub := bus.Subscribe(EventAgentDecided, func(evt Event) {
		d, ok := evt.Data.(AgentDecision)
		require.True(t, ok, "payload type = %T", evt.Data)
		got = d
		close(done)
	})
	defer bus.Unsubscribe(sub)

	publishAgentDecided(bus, "corp-1", "room-1", AgentDecision{
		AgentID:   "ag-1",
		AgentName: "Alice",
		Reply:     false,
		Reason:    "question addressed to Bob",
		Source:    "event_scheduler",
	})
	<-done

	assert.Equal(t, "ag-1", got.AgentID)
	assert.False(t, got.Reply)
	assert.Equal(t, "question addressed to Bob", got.Reason)
	assert.Equal(t, "event_scheduler", got.Source)
	assert.False(t, got.At.IsZero(), "publish must stamp At when unset")
}

func TestPublishAgentDecidedNilBusNoop(t *testing.T) {
	// Must not panic — nil bus or empty agent is dropped silently.
	publishAgentDecided(nil, "", "", AgentDecision{AgentID: "ag-1"})
	publishAgentDecided(NewEventBus(), "", "", AgentDecision{})
}
