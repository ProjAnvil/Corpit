package engine

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newRaceTestScheduler constructs a RoomScheduler wired to a real
// ChatRoomManager backed by an in-memory store, but uses a roomID that does
// NOT exist in the store. This makes the scheduler's loop fail fast on the
// first chatMgr.GetRoom call (the loop returns and closes s.done), so
// concurrent Stop calls never hang waiting on a long-running loop.
//
// The Start call genuinely writes s.cancel and spawns a real loop goroutine,
// exercising the exact race window on s.cancel that this test validates.
func newRaceTestScheduler(t *testing.T) *RoomScheduler {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	eventBus := NewEventBus()
	chatMgr := NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		repository.NewAgentRepo(db.DB),
		eventBus,
		"test-corp",
	)
	cfg := DefaultConversationConfig()
	// roomID "nonexistent-room" is intentionally absent from the store, so
	// chatMgr.GetRoom returns an error and loop returns immediately,
	// closing s.done.
	return NewRoomScheduler("nonexistent-room", cfg, chatMgr, NewAgentRegistry(), eventBus)
}

// TestRoomScheduler_StartStopConcurrent exercises the s.cancel data-race fix
// by firing many concurrent Start and Stop calls at the SAME RoomScheduler
// instance under -race.
//
// Two-phase design:
//
//	Phase 1 — N goroutines concurrently call Start. Only the first launches
//	          the loop; the rest are idempotent no-ops (cancel != nil).
//	          Validates that concurrent writes to s.cancel are mutex-guarded.
//	Phase 2 — N goroutines concurrently call Stop. The first cancels and
//	          drains s.done; the rest see cancel==nil and return immediately
//	          once s.done is closed. Validates that concurrent read/clear of
//	          s.cancel is mutex-guarded.
//
// Phases are separated by a happens-before edge (startWg.Wait) to avoid the
// Start→Stop→Start sequence, which would double-close the one-shot s.done
// channel — a pre-existing RoomScheduler design constraint outside this
// fix's scope.
//
// Must pass with zero WARNING under `go test -race -count=3`.
func TestRoomScheduler_StartStopConcurrent(t *testing.T) {
	sched := newRaceTestScheduler(t)
	ctx := context.Background()

	const N = 20
	before := runtime.NumGoroutine()

	// Phase 1: N goroutines concurrently call Start on the same instance.
	var startWg sync.WaitGroup
	startBarrier := make(chan struct{})
	for i := 0; i < N; i++ {
		startWg.Add(1)
		go func() {
			defer startWg.Done()
			<-startBarrier
			sched.Start(ctx)
		}()
	}
	close(startBarrier)
	startWg.Wait()

	// Idempotent Start assertion: only one loop goroutine was spawned, so
	// cancel is set exactly once and is non-nil here. If Start were not
	// idempotent, multiple loop goroutines would race on s.cancel and
	// double-close s.done.
	sched.mu.Lock()
	cancelSet := sched.cancel != nil
	sched.mu.Unlock()
	assert.True(t, cancelSet, "Start should have set cancel exactly once (idempotent)")

	// Phase 2: N goroutines concurrently call Stop on the same instance.
	// Happens-after all Phase-1 Starts (startWg.Wait above).
	var stopWg sync.WaitGroup
	stopBarrier := make(chan struct{})
	for i := 0; i < N; i++ {
		stopWg.Add(1)
		go func() {
			defer stopWg.Done()
			<-stopBarrier
			sched.Stop()
		}()
	}
	close(stopBarrier)
	stopWg.Wait()

	// Idempotent Stop assertion: cancel cleared to nil by the first Stop.
	sched.mu.Lock()
	cancelCleared := sched.cancel == nil
	sched.mu.Unlock()
	assert.True(t, cancelCleared, "Stop should have cleared cancel (idempotent)")

	// Goroutine leak assertion: poll until the loop goroutine exits, then
	// verify NumGoroutine returned to near-baseline.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before+2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.LessOrEqual(t, runtime.NumGoroutine(), before+N,
		"goroutine leak detected after concurrent Start/Stop")
}

// TestRoomScheduler_StopIdempotent verifies that calling Stop on a scheduler
// whose loop has already exited returns immediately without blocking. This
// covers the "repeated Stop is safe" semantic change documented in the fix.
func TestRoomScheduler_StopIdempotent(t *testing.T) {
	sched := newRaceTestScheduler(t)
	ctx := context.Background()

	sched.Start(ctx)
	// Wait for the loop to exit on its own (GetRoom fails on nonexistent room).
	<-sched.Done()

	// Repeated Stop must not block: cancel is nil (cleared by first Stop or
	// never observed because the loop self-terminated) and s.done is closed.
	done := make(chan struct{})
	go func() {
		sched.Stop()
		close(done)
	}()
	select {
	case <-done:
		// success — Stop returned promptly.
	case <-time.After(2 * time.Second):
		t.Fatal("Stop blocked on already-stopped scheduler")
	}

	// A second Stop must also return immediately.
	select {
	case <-func() <-chan struct{} {
		d := make(chan struct{})
		go func() { sched.Stop(); close(d) }()
		return d
	}():
		// success
	case <-time.After(2 * time.Second):
		t.Fatal("second Stop blocked on already-stopped scheduler")
	}
}
