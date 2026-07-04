package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestResolveScheduler_FreeformGroupRoom verifies a group room with default mode
// resolves to AutoChat (so freeform behaviour is preserved).
func TestResolveScheduler_FreeformGroupRoom(t *testing.T) {
	f := setupOrchTest(t, "ok")
	// Default room created in setup is a group room with empty (→freeform) mode.
	got := f.enginesResolveDecision(t)
	assert.Equal(t, "autochat", got)
}

// TestResolveScheduler_SequentialRoom resolves to OrchestrationScheduler.
func TestResolveScheduler_SequentialRoom(t *testing.T) {
	f := setupOrchTest(t, "ok")
	require.NoError(t, f.roomRepo().UpdateOrchestration(context.Background(), f.roomID, "sequential", ""))
	got := f.enginesResolveDecision(t)
	assert.Equal(t, "orchestration", got)
}

// TestResolveScheduler_DMRoom_ForceAutoChat verifies DM rooms always resolve to
// AutoChat even when the mode column says sequential (DSN R6).
func TestResolveScheduler_DMRoom_ForceAutoChat(t *testing.T) {
	f := setupOrchTest(t, "ok")
	require.NoError(t, f.roomRepo().UpdateOrchestration(context.Background(), f.roomID, "sequential", ""))
	require.NoError(t, f.roomRepo().UpdateRoomType(context.Background(), f.roomID, repository.RoomTypeDirect))
	got := f.enginesResolveDecision(t)
	assert.Equal(t, "autochat", got, "DM rooms must always use AutoChat regardless of mode")
}

// TestResolveScheduler_AllNonFreeformModesRouteToOrchestration is a table-driven check
// for concurrent / handoff / groupchat.
func TestResolveScheduler_AllNonFreeformModesRouteToOrchestration(t *testing.T) {
	modes := []string{"concurrent", "handoff", "groupchat"}
	for _, m := range modes {
		t.Run(m, func(t *testing.T) {
			f := setupOrchTest(t, "ok")
			require.NoError(t, f.roomRepo().UpdateOrchestration(context.Background(), f.roomID, m, ""))
			got := f.enginesResolveDecision(t)
			assert.Equal(t, "orchestration", got)
		})
	}
}

// --- helpers bridging the orchTestEnv (which has no *Engine) to the resolve test ---
// The setupOrchTest fixture builds components without a full Engine; resolveScheduler
// lives on Engine. We expose just enough via the room repo + the registry on a minimal
// engine here.

func (f *orchTestEnv) roomRepo() *repository.RoomRepo {
	return repository.NewRoomRepo(f.db.DB)
}

// enginesResolveDecision builds a minimal Engine shell whose ChatRoomManager wraps the
// fixture's room repo, then calls ResolveSchedulerForRoom.
func (f *orchTestEnv) enginesResolveDecision(t *testing.T) string {
	t.Helper()
	// We cannot construct a full Engine here (no config), but ResolveSchedulerForRoom
	// only needs ChatRoomManager. Construct a lightweight Engine via NewEngine on the
	// fixture DB to get a real ChatRoomManager bound to the same room row.
	eng := engine.NewEngine(nil, f.db.DB, f.db.DB)
	eng.InitManagers()
	// InitManagers uses eng.corpID which is "" here; override the ChatRoomManager's
	// corp scope by reading the room directly via the repo (GetRoom ignores corpID).
	return eng.ResolveSchedulerForRoom(context.Background(), f.roomID)
}
