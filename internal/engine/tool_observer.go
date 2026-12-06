package engine

import (
	"github.com/ProjAnvil/Corpit/internal/observer"
)

// NewEventBusToolObserver returns a ToolObserver that republishes tool-call
// trace aspects onto the engine EventBus as EventToolCallStarted /
// EventToolCallCompleted. This is the production wiring: the api layer
// injects it into mcp.NewServer so every tool invocation — in-process
// bridge and JSON-RPC alike — becomes a subscribable event with status and
// handler latency. The observer never touches the observed call.
func NewEventBusToolObserver(bus *EventBus) observer.ToolObserver {
	return observer.FuncObserver{
		OnStart: func(s observer.ToolCallStart) {
			bus.Publish(Event{
				Type:    EventToolCallStarted,
				CorpID:  s.CorpID,
				AgentID: s.AgentID,
				Data:    s,
			})
		},
		OnEnd: func(e observer.ToolCallEnd) {
			bus.Publish(Event{
				Type:    EventToolCallCompleted,
				CorpID:  e.CorpID,
				AgentID: e.AgentID,
				Data:    e,
			})
		},
	}
}
