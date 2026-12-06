package engine

import (
	"github.com/ProjAnvil/Corpit/internal/observer"
)

// NewEventBusLLMObserver returns an LLMObserver that republishes LLM-turn
// aspects onto the engine EventBus as EventLLMTurnStarted /
// EventLLMTurnCompleted. Wired in NewEngine so every runtime's model calls
// (answer and decide stages) become subscribable events with latency and
// error attribution. The observer never touches the observed call.
func NewEventBusLLMObserver(bus *EventBus) observer.LLMObserver {
	return observer.FuncLLMObserver{
		OnTurnStart: func(s observer.LLMTurnStart) {
			bus.Publish(Event{
				Type:    EventLLMTurnStarted,
				AgentID: s.AgentID,
				Data:    s,
			})
		},
		OnTurnEnd: func(e observer.LLMTurnEnd) {
			bus.Publish(Event{
				Type:    EventLLMTurnCompleted,
				AgentID: e.AgentID,
				Data:    e,
			})
		},
	}
}
