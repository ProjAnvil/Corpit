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

// newOrchestrationRaceTestScheduler constructs an OrchestrationScheduler in
// ModeSequential wired to a real EventBus + ChatRoomManager backed by an
// in-memory store. The roomID intentionally does NOT exist; centralLoop
// polls chatMgr.ListMembers every 200ms (returns empty for a nonexistent
// room) and exits promptly when ctx is cancelled by Stop.
//
// ModeSequential is chosen because it does NOT require a coordinator,
// keeping the test fixture minimal while still exercising the cancel/subs
// race on the central-loop path (the same path that previously had a bare
// s.cancel write on L221).
func newOrchestrationRaceTestScheduler(t *testing.T) *OrchestrationScheduler {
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
	deps := OrchestrationSchedulerDeps{
		RoomID:   "nonexistent-room",
		Mode:     ModeSequential,
		ChatMgr:  chatMgr,
		Registry: NewAgentRegistry(),
		EventBus: eventBus,
	}
	sched, err := NewOrchestrationScheduler(deps)
	require.NoError(t, err)
	return sched
}

// TestOrchestrationScheduler_StartStopConcurrent exercises the s.cancel /
// s.subs data-race fix on OrchestrationScheduler by firing many concurrent
// Start and Stop calls at the SAME instance under -race.
//
// This is the test that would previously have caught the bare s.cancel write
// on L221 (startCentralLoop) racing against the bare s.cancel read on L175
// (Stop). With the fix, all three cancel access points (Start entry,
// startCentralLoop helper, Stop) are now consolidated under s.mu.
//
// Two-phase design (mirrors scheduler_start_stop_concurrency_test.go). Must
// pass with zero WARNING under `go test -race -count=3`.
func TestOrchestrationScheduler_StartStopConcurrent(t *testing.T) {
	sched := newOrchestrationRaceTestScheduler(t)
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

	// Idempotent Start assertion: only one Start won the cancel race and
	// launched centralLoop.
	sched.mu.Lock()
	cancelSet := sched.cancel != nil
	sched.mu.Unlock()
	assert.True(t, cancelSet, "Start should have set cancel exactly once (idempotent)")

	// Phase 2: N goroutines concurrently call Stop on the same instance.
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

	// Goroutine leak assertion: centralLoop exits promptly once its ctx is
	// cancelled (its select loop wakes on ctx.Done). Poll until NumGoroutine
	// returns to near-baseline.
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

// TestOrchestrationScheduler_StopIdempotent verifies that calling Stop on an
// already-stopped scheduler returns immediately without blocking, and that
// repeated Stop calls are safe (cancel==nil short-circuit + doneOnce guards
// the channel close).
func TestOrchestrationScheduler_StopIdempotent(t *testing.T) {
	sched := newOrchestrationRaceTestScheduler(t)
	ctx := context.Background()

	sched.Start(ctx)
	sched.Stop()

	// Repeated Stop must not block.
	done := make(chan struct{})
	go func() {
		sched.Stop()
		close(done)
	}()
	select {
	case <-done:
		// success
	case <-time.After(2 * time.Second):
		t.Fatal("second Stop blocked on already-stopped scheduler")
	}
}
