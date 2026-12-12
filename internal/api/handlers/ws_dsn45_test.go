package handlers

import (
	"slices"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// frontendConsumedEventTypes mirrors every event type the web client has a
// handler for. It is the machine-checkable twin of the `evt.type === '...'`
// branches in web/src/stores/rooms.ts and web/src/stores/thinking.ts.
//
// The failure mode this guard exists for (DSN_45): the engine publishes an
// event, the frontend already has a handler for it, but the SSE forwarding
// allowlist omits it. Nothing errors — the handler simply never fires, and
// the page looks "stuck" until the user manually refetches. That is exactly
// how agent.participation sat dead in thinking.ts:119.
var frontendConsumedEventTypes = []engine.EventType{
	engine.EventRoomCreated,
	engine.EventRoomMessage,
	engine.EventRoomCancelled,
	engine.EventAgentJoinedRoom,
	engine.EventAgentLeftRoom,
	engine.EventAgentStatusChange,
	engine.EventAgentThinking,
	engine.EventAgentPassed,
	engine.EventAgentRetry,
	engine.EventAgentFailed,
	engine.EventAgentCancelled,
	engine.EventAgentBootState,
	engine.EventStreamDelta,
	engine.EventStreamEnd,
	engine.EventToolApprovalNeeded,
	engine.EventToolApprovalResolved,
	engine.EventParticipation,
	engine.EventSocialGraphUpdated,
	// web/src/views/TasksView.vue refetches the board on these.
	engine.EventTaskCreated,
	engine.EventTaskUpdated,
	engine.EventTaskCompleted,
	engine.EventTaskAssigned,
	engine.EventTaskRunUpdated,
	engine.EventTaskStepsUpdated,
}

// TestSSEWhitelist_CoversFrontendHandlers is the defense-in-depth guard for
// the silent-protocol-break class of bug. A new frontend handler for an
// unforwarded event fails here instead of shipping as a page that never
// updates.
func TestSSEWhitelist_CoversFrontendHandlers(t *testing.T) {
	for _, et := range frontendConsumedEventTypes {
		if !slices.Contains(sseForwardedEventTypes, et) {
			t.Errorf("SSE allowlist omits %q, which the frontend handles — "+
				"add it to sseForwardedEventTypes in ws.go or the handler is dead code", et)
		}
	}
}

// TestSSEWhitelist_IncludesParticipation pins the DSN_45 fix: the thinking
// page's live feed depends on agent.participation reaching the browser.
func TestSSEWhitelist_IncludesParticipation(t *testing.T) {
	if !slices.Contains(sseForwardedEventTypes, engine.EventParticipation) {
		t.Errorf("SSE allowlist must forward %q — the thinking page feed would never update",
			engine.EventParticipation)
	}
}
