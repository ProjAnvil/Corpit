package handlers

import (
	"slices"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// The kanban refreshes on task events; without forwarding, background runs
// and step updates would finish silently and the board would show stale cards.
func TestSSEWhitelist_ForwardsTaskRunEvents(t *testing.T) {
	for _, et := range []engine.EventType{engine.EventTaskAssigned, engine.EventTaskRunUpdated, engine.EventTaskStepsUpdated} {
		if !slices.Contains(sseForwardedEventTypes, et) {
			t.Errorf("SSE allowlist must forward %q — the task board would never refresh", et)
		}
	}
}
