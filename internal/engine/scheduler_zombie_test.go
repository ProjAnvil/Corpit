package engine_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEventDrivenScheduler_StartAfterStop_IsNoOp pins the audit-C1 zombie
// guard: starting an already-stopped EventDrivenScheduler must be a no-op.
// The old register→start window allowed StopRoom to finish first (scheduler
// stopped and removed from the registry), after which a late Start would
// still subscribe six handlers and launch an idle monitor for a scheduler
// no registry entry owns — a zombie that leaks subscriptions forever.
func TestEventDrivenScheduler_StartAfterStop_IsNoOp(t *testing.T) {
	_, _, chatMgr, taskMgr, agentReg, eventBus := setupEventSchedulerTest(t)

	room, err := chatMgr.CreateRoom(t.Context(), "zombie-guard", "zombie guard", "system")
	require.NoError(t, err)

	cfg := engine.DefaultEventDrivenConfig()
	cfg.StreamOutput = false
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, agentReg, eventBus)
	sched.Start(t.Context())
	sched.Stop()

	before := eventBus.SubscriberCount(engine.EventRoomMessage)
	sched.Start(t.Context()) // must be a no-op on a stopped scheduler

	assert.Equal(t, before, eventBus.SubscriberCount(engine.EventRoomMessage),
		"Start after Stop must not re-subscribe (zombie scheduler)")
	select {
	case <-sched.Done():
	default:
		t.Fatal("Done must remain closed after a second Start")
	}
}

// TestSchedulerRegistry_StopRoomVsStart_NoZombie races StopRoom against the
// register→start sequence (audit C1/C2). Regardless of interleaving, no
// zombie subscriptions may survive: every started scheduler is either
// stopped by StopRoom (with its subscriptions removed) or never starts
// because it was already stopped. Run with -race to also catch the
// unsynchronised cancel/subs access between Start and Stop.
func TestSchedulerRegistry_StopRoomVsStart_NoZombie(t *testing.T) {
	_, _, chatMgr, taskMgr, agentReg, eventBus := setupEventSchedulerTest(t)
	reg := engine.NewSchedulerRegistry()

	base := eventBus.SubscriberCount(engine.EventRoomMessage)

	// startMu serialises the register→start side across rounds. The race
	// under test is that sequence versus a concurrent StopRoom — two start
	// sequences racing each other would overwrite the registry entry and
	// orphan the previous scheduler (a separate registry-coverage gap, not
	// the C1/C2 window; the engine never starts two sequences for one room).
	var startMu sync.Mutex
	var wg sync.WaitGroup
	for i := range 30 {
		roomID := fmt.Sprintf("race-room-%d", i%4)
		wg.Go(func() {
			startMu.Lock()
			defer startMu.Unlock()
			if reg.IsRunning(roomID) {
				reg.StopRoom(roomID)
			}
			cfg := engine.DefaultEventDrivenConfig()
			cfg.StreamOutput = false
			s := engine.NewEventDrivenScheduler(roomID, cfg, chatMgr, taskMgr, agentReg, eventBus)
			reg.RegisterEventDriven(roomID, s)
			s.Start(t.Context())
		})
		wg.Go(func() {
			reg.StopRoom(roomID)
		})
	}
	wg.Wait()
	reg.StopAll()

	assert.Equal(t, base, eventBus.SubscriberCount(engine.EventRoomMessage),
		"all schedulers stopped: no zombie subscriptions may remain")
}
