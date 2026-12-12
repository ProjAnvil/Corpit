package engine

import (
	"log/slog"
	"sync"
)

// EventType identifies the kind of event.
type EventType string

const (
	EventRoomCreated       EventType = "room.created"
	EventRoomArchived      EventType = "room.archived"
	EventRoomMessage       EventType = "room.message"
	EventAgentJoinedRoom   EventType = "agent.joined_room"
	EventAgentLeftRoom     EventType = "agent.left_room"
	EventAgentStatusChange EventType = "agent.status_change"
	EventAgentThinking     EventType = "agent.thinking"
	EventAgentPassed       EventType = "agent.passed"
	EventAgentHired        EventType = "agent.hired"
	EventAgentFired        EventType = "agent.fired"
	EventAgentPromoted     EventType = "agent.promoted"
	EventAgentReassigned   EventType = "agent.reassigned"
	EventAgentWorkDone     EventType = "agent.work_completed"
	EventSchedulerTick     EventType = "scheduler.tick"
	EventConversationDone  EventType = "conversation.done"
	EventTaskCreated       EventType = "task.created"
	EventTaskUpdated       EventType = "task.updated"
	EventTaskCompleted     EventType = "task.completed"
	EventTaskAssigned      EventType = "task.assigned"
	EventTaskDepResolved   EventType = "task.dependency_resolved"
	// EventTaskRunUpdated is published whenever a background work-cycle run
	// of a task changes state (started, finished, interrupted). SSE forwards
	// it as the kanban's live-refresh trigger; pollers read the run itself.
	// Data is map[string]string: run_id, task_id, agent_id, status.
	EventTaskRunUpdated EventType = "task.run_updated"
	// EventTaskStepsUpdated is published when the assignee replaces a task's
	// step list (corpit_update_plan). Data is map[string]string: task_id,
	// agent_id, steps (count).
	EventTaskStepsUpdated EventType = "task.steps_updated"
	// EventTaskReviewRequested is published when a task enters in_review.
	// Data is map[string]string: task_id, reviewer (agent ID or "human"),
	// assignee. The ReviewWaker wakes the reviewer in the task room.
	EventTaskReviewRequested EventType = "task.review_requested"
	EventPermissionDenied    EventType = "permission.denied"
	EventPermissionAllowed   EventType = "permission.allowed"
	EventTopicShifted        EventType = "room.topic_shifted"
	EventGroupSilence        EventType = "room.group_silence"
	EventAgentMentioned      EventType = "agent.mentioned"
	EventParticipation       EventType = "agent.participation"
	EventStreamDelta         EventType = "stream.delta"
	EventStreamEnd           EventType = "stream.end"
	// EventAgentRetry is published for each provider retry attempt (DSN_30 §5.1).
	// Data is map[string]any: message_id, attempt, max_attempts, category, will_retry.
	EventAgentRetry EventType = "agent.retry"
	// EventAgentFailed is published when a provider call fails permanently —
	// either retries are exhausted or the error was non-retryable (DSN_30 §5.1).
	// Cancelled errors do NOT publish this event (silent cleanup via stream.end).
	// Data is map[string]any: message_id, category, message, retryable.
	EventAgentFailed EventType = "agent.failed"
	// EventAgentCancelled is published when one agent's generation is stopped
	// on its own (per-agent cancel). Data is map[string]string: room_id,
	// agent_id, cancelled. The room scheduler keeps running.
	EventAgentCancelled EventType = "agent.cancelled"
	// EventRoomContextChanged is published after /clear or /compact changes
	// the room's context boundary. Data is map[string]string: room_id, action.
	EventRoomContextChanged        EventType = "room.context_changed"
	EventRoomCancelled             EventType = "room.cancelled"
	EventToolApprovalNeeded        EventType = "tool.approval_needed"
	EventToolApprovalResolved      EventType = "tool.approval_resolved"
	EventOrchestrationStageChanged EventType = "orchestration.stage_changed"
	// EventSocialGraphUpdated is published when the sealed social-graph
	// snapshot advances (DSN_45). The frontend uses it as a refetch trigger
	// for the relationship page; it carries no edge payload so the page's
	// active filters stay authoritative.
	EventSocialGraphUpdated EventType = "social_graph.updated"
	// EventToolCallStarted is published before a tool invocation is
	// attempted (ahead of permission checks), fanned out from the MCP
	// server's tool-call trace aspects. Data is observer.ToolCallStart.
	EventToolCallStarted EventType = "tool.call_started"
	// EventToolCallCompleted is published after a tool invocation settles
	// (ok/error/permission_denied/rate_limited), including handler
	// execution latency. Data is observer.ToolCallEnd.
	EventToolCallCompleted EventType = "tool.call_completed"
	// EventAgentBootState reports one agent's runtime-assembly transition
	// while the engine boots agents asynchronously. Data is map[string]any:
	// agent_id, agent_name, phase (booting/ready/failed/complete), error,
	// total, pending, booted, failed, running.
	EventAgentBootState EventType = "agent.boot_state"
	// EventAgentDecided is published when an agent's explicit decide stage
	// settles (reply vs silence, with the model's reason). Data is
	// AgentDecision.
	EventAgentDecided EventType = "agent.decided"
	// EventLLMTurnStarted is published before each LLM call (answer or
	// decide stage), fanned out from the runtime's LLM-turn aspects.
	// Data is observer.LLMTurnStart.
	EventLLMTurnStarted EventType = "llm.turn_started"
	// EventLLMTurnCompleted is published after each LLM call settles,
	// including the full provider round-trip latency. Data is
	// observer.LLMTurnEnd.
	EventLLMTurnCompleted EventType = "llm.turn_completed"
)

// Event carries data through the event bus.
type Event struct {
	Type    EventType
	CorpID  string
	RoomID  string
	AgentID string
	Data    any
}

// EventHandler is invoked when a matching event occurs.
type EventHandler func(Event)

// Subscription identifies a registered handler.
type Subscription struct {
	id       uint64
	eventTyp EventType
}

// EventBus implements a simple in-process publish/subscribe system.
type EventBus struct {
	mu       sync.RWMutex
	handlers map[EventType]map[uint64]EventHandler
	nextID   uint64
	logger   *slog.Logger
}

// NewEventBus creates a new event bus.
func NewEventBus() *EventBus {
	return &EventBus{
		handlers: make(map[EventType]map[uint64]EventHandler),
		logger:   slog.With("component", "eventbus"),
	}
}

// Subscribe registers a handler for the given event type. Returns a subscription for later unsubscription.
func (eb *EventBus) Subscribe(eventType EventType, handler EventHandler) Subscription {
	eb.mu.Lock()
	defer eb.mu.Unlock()

	eb.nextID++
	id := eb.nextID

	if eb.handlers[eventType] == nil {
		eb.handlers[eventType] = make(map[uint64]EventHandler)
	}
	eb.handlers[eventType][id] = handler

	return Subscription{id: id, eventTyp: eventType}
}

// Unsubscribe removes a handler by its subscription.
func (eb *EventBus) Unsubscribe(sub Subscription) {
	eb.mu.Lock()
	defer eb.mu.Unlock()

	if handlers, ok := eb.handlers[sub.eventTyp]; ok {
		delete(handlers, sub.id)
		if len(handlers) == 0 {
			delete(eb.handlers, sub.eventTyp)
		}
	}
}

// Publish emits an event to all subscribed handlers. Handlers run synchronously in order.
func (eb *EventBus) Publish(event Event) {
	eb.mu.RLock()
	handlers := make([]EventHandler, 0)
	if hs, ok := eb.handlers[event.Type]; ok {
		for _, h := range hs {
			handlers = append(handlers, h)
		}
	}
	eb.mu.RUnlock()

	for _, h := range handlers {
		h(event)
	}
}

// PublishAsync emits an event to all handlers concurrently.
func (eb *EventBus) PublishAsync(event Event) {
	eb.mu.RLock()
	handlers := make([]EventHandler, 0)
	if hs, ok := eb.handlers[event.Type]; ok {
		for _, h := range hs {
			handlers = append(handlers, h)
		}
	}
	eb.mu.RUnlock()

	for _, h := range handlers {
		go h(event)
	}
}

// SubscriberCount returns the number of handlers for a given event type.
func (eb *EventBus) SubscriberCount(eventType EventType) int {
	eb.mu.RLock()
	defer eb.mu.RUnlock()
	return len(eb.handlers[eventType])
}

// SubscribeAll subscribes a handler to all events.
func (eb *EventBus) SubscribeAll(handler EventHandler) []Subscription {
	types := []EventType{
		EventRoomCreated, EventRoomArchived, EventRoomMessage,
		EventAgentJoinedRoom, EventAgentLeftRoom, EventAgentStatusChange,
		EventAgentHired, EventAgentFired, EventAgentPromoted, EventAgentReassigned,
		EventAgentWorkDone,
		EventSchedulerTick, EventConversationDone,
		EventTaskCreated, EventTaskUpdated, EventTaskCompleted,
		EventTaskAssigned, EventTaskDepResolved,
		EventPermissionDenied,
		EventPermissionAllowed,
	}
	subs := make([]Subscription, 0, len(types))
	for _, t := range types {
		subs = append(subs, eb.Subscribe(t, handler))
	}
	return subs
}
