package engine

import (
	"fmt"
	"sync"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/require"
)

// newReadyRoomScheduler returns a RoomScheduler pre-initialized to a
// "already started and immediately stoppable" state: cancel is a no-op and
// done is already closed, so Stop() returns instantly without touching any
// goroutine. This lets us exercise Engine.Stop's map snapshot/clear path
// without triggering RoomScheduler.Start/Stop's own race (an independent
// issue outside this batch's scope) and without leaking loop goroutines.
func newReadyRoomScheduler(roomID string) *RoomScheduler {
	s := &RoomScheduler{
		roomID: roomID,
		done:   make(chan struct{}),
	}
	s.cancel = func() {}
	close(s.done)
	return s
}

// TestEngine_StopMapSnapshotRaceFree verifies that Engine.Stop's 4-map
// snapshot+clear (now performed by SchedulerRegistry.StopAll) under the
// write lock no longer triggers
// `fatal error: concurrent map iteration and map write` when racing with
// concurrent RegisterRoom calls (hazard-1 regression).
//
// Design trade-off: concurrency is not triggered through a real
// StartConversation, because StartConversation calls RoomScheduler.Start
// (scheduler.go:131 writes s.cancel without a lock), which would form a
// Start/Stop race on the same scheduler instance with the Stop path's
// s.cancel read — an independent RoomScheduler hazard outside this batch's
// memo. Instead we white-box construct "ready" RoomSchedulers and register
// them directly, focusing on the SchedulerRegistry-level locked map
// snapshot fix, with no loop goroutine leak. The other 3 maps
// (ed/ac/orch) use the same locked snapshot pattern, so the race logic is
// equivalent and not duplicated.
//
// Run with `go test -race -count=3` to verify zero WARNINGs and no map
// fatal.
func TestEngine_StopMapSnapshotRaceFree(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	// seed: 20 "ready" RoomSchedulers populate the map
	for i := range 20 {
		eng.schedReg.RegisterRoom(fmt.Sprintf("seed-%d", i), newReadyRoomScheduler(fmt.Sprintf("seed-%d", i)))
	}

	// Concurrency window: the barrier releases in sync to maximize Stop vs
	// map-write contention.
	barrier := make(chan struct{})
	var wg sync.WaitGroup

	// writer: writes new entries to the room map (mimicking
	// StartConversation's map-write path, but without calling sched.Start,
	// avoiding the RoomScheduler.Start/Stop race)
	const writes = 50
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		for i := range writes {
			s := newReadyRoomScheduler(fmt.Sprintf("writer-%d", i))
			eng.schedReg.RegisterRoom(s.roomID, s)
		}
	}()

	// stopper: calls the real Engine.Stop() — schedReg.StopAll inside takes
	// a write-locked snapshot + clear
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		require.NoError(t, eng.Stop())
	}()

	close(barrier)
	wg.Wait()

	// Backstop: a second Stop cleans up leftover schedulers the writer
	// registered after Stop ran. Stop is idempotent when ranging an empty
	// map; RoomScheduler.done is already closed so Stop returns instantly.
	require.NoError(t, eng.Stop())
}
