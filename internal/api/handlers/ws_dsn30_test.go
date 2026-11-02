package handlers

import (
	"slices"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// TestSSEWhitelist_IncludesRetryAndFailed is the R9 guard (DSN_30 §10.2):
// EventAgentRetry and EventAgentFailed MUST appear in the SSE forwarded
// allowlist, or the engine can publish them but the frontend never receives
// them. This was the single highest-risk integration point called out in
// DSN_30 §8 R9 ("SSE allowlist omission").
func TestSSEWhitelist_IncludesRetryAndFailed(t *testing.T) {
	if !slices.Contains(sseForwardedEventTypes, engine.EventAgentRetry) {
		t.Errorf("SSE whitelist must forward %q — frontend would never receive retry events (DSN_30 R9)",
			engine.EventAgentRetry)
	}
	if !slices.Contains(sseForwardedEventTypes, engine.EventAgentFailed) {
		t.Errorf("SSE whitelist must forward %q — frontend would never receive failure events (DSN_30 R9)",
			engine.EventAgentFailed)
	}
}

// TestSSEWhitelist_IncludesCoreStreamEvents guards the pre-DSN_30 streaming
// contract: stream.delta and stream.end MUST remain forwarded (regression
// guard for the refactor that lifted allTypes to package scope).
func TestSSEWhitelist_IncludesCoreStreamEvents(t *testing.T) {
	for _, et := range []engine.EventType{
		engine.EventStreamDelta,
		engine.EventStreamEnd,
		engine.EventAgentStatusChange,
		engine.EventAgentThinking,
		engine.EventRoomMessage,
	} {
		if !slices.Contains(sseForwardedEventTypes, et) {
			t.Errorf("SSE whitelist regression: %q is missing", et)
		}
	}
}
