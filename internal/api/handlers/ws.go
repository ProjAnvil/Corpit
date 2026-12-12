package handlers

import (
	"bufio"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// WSEvent is the JSON envelope pushed to SSE clients.
type WSEvent struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	RoomID    string `json:"room_id,omitempty"`
	AgentID   string `json:"agent_id,omitempty"`
	Data      any    `json:"data,omitempty"`
}

// sseForwardedEventTypes is the allowlist of engine events the SSE handler
// subscribes to and forwards to connected clients. It is package-level so
// tests can assert specific events (DSN_30 §10.2: "SSE allowlist unit tests
// assert agent.retry/failed are forwarded") without standing up a full SSE round-trip.
//
// Editing this slice is the single point of change when adding a new
// SSE-forwarded event — failing to add an event here is a silent protocol
// break (the engine publishes it but the frontend never receives it).
var sseForwardedEventTypes = []engine.EventType{
	engine.EventRoomCreated,
	engine.EventRoomArchived,
	engine.EventRoomMessage,
	engine.EventAgentJoinedRoom,
	engine.EventAgentLeftRoom,
	engine.EventAgentStatusChange,
	engine.EventAgentThinking,
	engine.EventAgentPassed,
	engine.EventAgentHired,
	engine.EventAgentFired,
	engine.EventAgentPromoted,
	engine.EventAgentReassigned,
	engine.EventSchedulerTick,
	engine.EventConversationDone,
	engine.EventTaskCreated,
	engine.EventTaskUpdated,
	engine.EventTaskCompleted,
	// The task board refreshes on assignment (a requeued task leaves the
	// blocked column), on every background run state change, and whenever
	// the assignee republishes the step plan.
	engine.EventTaskAssigned,
	engine.EventTaskRunUpdated,
	engine.EventTaskStepsUpdated,
	// A task entering review changes its card (reviewer shown, human override
	// available), so the board refreshes on the review request too.
	engine.EventTaskReviewRequested,
	engine.EventPermissionDenied,
	engine.EventStreamDelta,
	engine.EventStreamEnd,
	engine.EventRoomCancelled,
	// Per-agent cancel and room context commands carry targeted SSE events
	// so the UI can clean up one agent or show the context change.
	engine.EventAgentCancelled,
	engine.EventRoomContextChanged,
	// Asynchronous agent boot reports per-agent progress so the UI can show
	// the booting dot and the event feed before the engine is fully staffed.
	engine.EventAgentBootState,
	engine.EventToolApprovalNeeded,
	engine.EventToolApprovalResolved,
	// DSN_30 §5.1: retry / failed events MUST be forwarded to SSE clients or
	// the frontend never learns about provider failures. The accompanying test
	// TestSSEWhitelist_IncludesRetryAndFailed (R9) guards against regressions.
	engine.EventAgentRetry,
	engine.EventAgentFailed,
	// DSN_45: agent.participation carries the decision record the thinking
	// page prepends to its feed. It was published since the page shipped but
	// never forwarded, leaving web/src/stores/thinking.ts:119 dead code —
	// new reasoning only appeared after a manual refetch.
	engine.EventParticipation,
	// DSN_45: social_graph.updated is the relationship page's refetch
	// trigger; without it the graph is a snapshot frozen at mount time.
	engine.EventSocialGraphUpdated,
}

// EventStream streams engine events to the client via Server-Sent Events.
// Query params:
//
//	types — comma-separated event types to subscribe to (default: all).
func (h *Handler) EventStream(c fiber.Ctx) error {
	// Parse optional type filter
	filterSet := make(map[engine.EventType]bool)
	if raw := c.Query("types"); raw != "" {
		for t := range strings.SplitSeq(raw, ",") {
			t = strings.TrimSpace(t)
			if t != "" {
				filterSet[engine.EventType(t)] = true
			}
		}
	}

	c.Set("Content-Type", "text/event-stream")
	c.Set("Cache-Control", "no-cache")
	c.Set("Connection", "keep-alive")
	c.Set("X-Accel-Buffering", "no")

	// Use Fiber's streaming response via SendStreamWriter
	return c.SendStreamWriter(func(w *bufio.Writer) {
		events := make(chan engine.Event, 64)

		allTypes := sseForwardedEventTypes

		var subs []engine.Subscription
		for _, et := range allTypes {
			sub := h.eng.EventBus.Subscribe(et, func(evt engine.Event) {
				if len(filterSet) > 0 && !filterSet[evt.Type] {
					return
				}
				select {
				case events <- evt:
				default:
				}
			})
			subs = append(subs, sub)
		}

		defer func() {
			for _, sub := range subs {
				h.eng.EventBus.Unsubscribe(sub)
			}
		}()

		// Initial comment to establish connection
		fmt.Fprintf(w, ": connected\n\n")
		w.Flush()

		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case evt := <-events:
				wsEvt := WSEvent{
					Type:      string(evt.Type),
					Timestamp: time.Now().Format(time.RFC3339),
					RoomID:    evt.RoomID,
					AgentID:   evt.AgentID,
					Data:      normalizeEventData(evt),
				}
				data, err := json.Marshal(wsEvt)
				if err != nil {
					continue
				}
				_, err = fmt.Fprintf(w, "data: %s\n\n", data)
				if err != nil {
					return // client disconnected
				}
				if err = w.Flush(); err != nil {
					return
				}

			case <-ticker.C:
				_, err := fmt.Fprintf(w, ": keepalive %s\n\n", time.Now().Format(time.RFC3339))
				if err != nil {
					return
				}
				if err = w.Flush(); err != nil {
					return
				}
			}
		}
	})
}

// normalizeEventData converts raw repository structs into DTOs with proper
// JSON tags so that SSE clients receive the same field names as the REST API.
func normalizeEventData(evt engine.Event) any {
	switch d := evt.Data.(type) {
	case *repository.Message:
		return toMessageDTO(d)
	case *repository.ChatRoom:
		return toRoomDTO(d)
	case *repository.Task:
		return toTaskDTO(d, "")
	case *repository.DecisionRecord:
		// agent.participation carries a raw repository struct. Without this
		// case the SSE client received Go field names (ID, ThinkingText, ...)
		// while the REST endpoint returned snake_case. Normalize to the same
		// DTO so both the live feed and the history read the same shape.
		return toDecisionRecordDTO(d)
	default:
		return evt.Data
	}
}
