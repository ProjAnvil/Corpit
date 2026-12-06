package engine

import (
	"time"
)

// AgentDecision is the EventAgentDecided payload: the settled outcome of an
// agent's explicit decide stage (the decide→answer graph's decide node).
// It is observability only — the decision has already been applied by the
// time the event fires. The eval harness collects these to judge gating
// behaviour ("why did the agent stay silent") that final-state metrics
// cannot see.
type AgentDecision struct {
	AgentID   string
	AgentName string
	// Reply is true when the agent proceeded to the answer stage; false
	// means silence.
	Reply bool
	// Reason is the model's short justification (persisted for
	// observability).
	Reason string
	// Thinking is the model's free-form reasoning (observability only).
	Thinking string
	// Source identifies the calling path: "event_scheduler" (mention /
	// group reply gating) or "auto_chat_scheduler" (CONSIDER mode).
	Source string
	At     time.Time
}

// publishAgentDecided fires EventAgentDecided for a settled decision.
func publishAgentDecided(bus *EventBus, corpID, roomID string, dec AgentDecision) {
	if bus == nil || dec.AgentID == "" {
		return
	}
	if dec.At.IsZero() {
		dec.At = time.Now()
	}
	bus.Publish(Event{
		Type:    EventAgentDecided,
		CorpID:  corpID,
		RoomID:  roomID,
		AgentID: dec.AgentID,
		Data:    dec,
	})
}
