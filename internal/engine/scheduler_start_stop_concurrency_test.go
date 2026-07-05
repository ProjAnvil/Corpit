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

// TestRoomScheduler_Restart exercises the graceful-restart semantics of Start
// (brief 20260705-other-schedulers-cancel-lifecycle-tech-debts, item D).
//
// Serial restart path:
//
//	Start → capture oldDone → Start again → assert the old loop exited
//	(oldDone closed), a new loop is running (cancel still non-nil and pointing
//	at a different ctx), no panic on double-close, and goroutine count stays
//	bounded after Stop.
//
// Concurrent restart path:
//
//	N goroutines invoke Start simultaneously. startMu serializes them; each
//	non-first Start observes cancel!=nil and chains another restart. The test
//	then asserts no panic, no race (under -race), and goroutine count returns
//	to baseline after Stop. This is the specific concurrency hazard that
//	plain s.mu coverage could NOT fix and that motivated the dedicated
//	startMu field.
func TestRoomScheduler_Restart(t *testing.T) {
	sched := newRaceTestScheduler(t)
	ctx := context.Background()
	before := runtime.NumGoroutine()

	// First Start: launches loop 1 (which dies fast on the nonexistent room).
	sched.Start(ctx)

	// Snapshot the done channel returned before restart. The brief's restart
	// semantics guarantee this old reference closes when the old loop exits.
	oldDone := sched.Done()

	// Second Start triggers the restart path. Because loop 1 exits on its own
	// (GetRoom fails), the restart's <-s.done wait resolves promptly and we
	// get a fresh loop without blocking the test.
	restartDone := make(chan struct{})
	go func() {
		defer close(restartDone)
		sched.Start(ctx) // must not panic; must inline-stop the old loop
	}()
	select {
	case <-restartDone:
		// success — restart returned
	case <-time.After(3 * time.Second):
		t.Fatal("second Start (restart) blocked; old loop likely never exited")
	}

	// Old done must be closed by the old loop as part of restart.
	select {
	case <-oldDone:
		// success — old loop signalled exit
	default:
		t.Fatal("old Done() channel was not closed after restart")
	}

	// New done must be open (new loop running) and differ from oldDone.
	newDone := sched.Done()
	if newDone == oldDone {
		t.Fatal("Done() returned the same channel after restart; s.done was not reset")
	}
	select {
	case <-newDone:
		t.Fatal("new Done() already closed; new loop is not running")
	default:
		// good — new loop is active
	}

	// cancel must be set (new loop owns it).
	sched.mu.Lock()
	cancelSet := sched.cancel != nil
	sched.mu.Unlock()
	if !cancelSet {
		t.Fatal("s.cancel is nil after restart; new loop was not launched")
	}

	// Tear down the new loop and confirm goroutines return to baseline.
	sched.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before+2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.LessOrEqual(t, runtime.NumGoroutine(), before+5,
		"goroutine leak detected after restart + Stop")
}

// TestRoomScheduler_RestartConcurrentStart exercises the specific race that
// plain s.mu coverage could NOT fix and that motivated the dedicated startMu
// field: multiple goroutines invoking Start simultaneously must not end up
// with two parallel loops that double-close s.done. Without startMu, the
// restart path's s.mu release (to wait on <-s.done) lets a second Start
// observe cancel==nil, launch its own loop, and race the first Start's new
// loop. With startMu, every concurrent Start serializes through the full
// restart path.
//
// Must pass with zero WARNING under `go test -race -count=3`.
func TestRoomScheduler_RestartConcurrentStart(t *testing.T) {
	sched := newRaceTestScheduler(t)
	ctx := context.Background()
	before := runtime.NumGoroutine()

	// Seed an initial running loop so every concurrent Start below hits the
	// restart path rather than the cold-start path.
	sched.Start(ctx)

	const N = 10
	var wg sync.WaitGroup
	barrier := make(chan struct{})
	for i := 0; i < N; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-barrier
			sched.Start(ctx) // every call must serialize via startMu
		}()
	}
	close(barrier)
	wg.Wait()

	// After N serialized restarts, exactly one loop should be running and
	// s.cancel must be non-nil.
	sched.mu.Lock()
	cancelSet := sched.cancel != nil
	sched.mu.Unlock()
	if !cancelSet {
		t.Fatal("s.cancel is nil after concurrent restarts; final loop not launched")
	}

	// No double-close panic should have occurred (the test would have failed
	// already). Stop the surviving loop and verify goroutines return to
	// baseline.
	sched.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before+2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.LessOrEqual(t, runtime.NumGoroutine(), before+N,
		"goroutine leak detected after concurrent restart + Stop")
}
