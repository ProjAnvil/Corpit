package handlers

import (
	"slices"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// TestSSEWhitelist_ForwardsContextAndCancelEvents guards the targeted events
// added for per-agent cancel, /clear / /compact and asynchronous agent boot.
// Without these the frontend handlers would be dead code.
func TestSSEWhitelist_ForwardsContextAndCancelEvents(t *testing.T) {
	for _, et := range []engine.EventType{
		engine.EventAgentCancelled,
		engine.EventRoomContextChanged,
		engine.EventAgentBootState,
	} {
		if !slices.Contains(sseForwardedEventTypes, et) {
			t.Errorf("SSE allowlist must forward %q", et)
		}
	}
}
