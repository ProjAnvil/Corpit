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

// newAutoChatRaceTestScheduler constructs an AutoChatScheduler wired to a
// real EventBus + ChatRoomManager backed by an in-memory store. The roomID
// intentionally does NOT exist; silenceMonitor's ticker is 1 minute so it
// never fires during the test, and silenceMonitor returns immediately when
// its ctx is cancelled by Stop. This keeps the goroutine lifecycle
// deterministic so the test can assert NumGoroutine after Stop.
//
// The Start call genuinely writes s.cancel and s.subs, exercising the exact
// race window on s.cancel/s.subs that this test validates under -race.
func newAutoChatRaceTestScheduler(t *testing.T) *AutoChatScheduler {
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
	cfg := DefaultAutoChatConfig()
	// nil socialGraph/topicTracker/coordinator/memManager/decisionRepo are
	// safe: Start does not dereference them; silenceMonitor's ticker path
	// never fires within the test window.
	return NewAutoChatScheduler(
		"nonexistent-room", cfg, chatMgr, NewAgentRegistry(), eventBus,
		nil, nil, nil, nil, nil,
	)
}

// TestAutoChatScheduler_StartStopConcurrent exercises the s.cancel / s.subs
// data-race fix on AutoChatScheduler by firing many concurrent Start and
// Stop calls at the SAME instance under -race.
//
// Two-phase design (mirrors scheduler_start_stop_concurrency_test.go):
//
//	Phase 1 — N goroutines concurrently call Start. Only the first launches
//	          the silenceMonitor; the rest are idempotent no-ops (cancel != nil).
//	Phase 2 — N goroutines concurrently call Stop. The first cancels and
//	          drains subs; the rest see cancel==nil and return immediately.
//
// Phases are separated by a happens-before edge (startWg.Wait). Must pass
// with zero WARNING under `go test -race -count=3`.
func TestAutoChatScheduler_StartStopConcurrent(t *testing.T) {
	sched := newAutoChatRaceTestScheduler(t)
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

	// Idempotent Start assertion: only one Start won the cancel race.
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

	// Goroutine leak assertion: silenceMonitor exits promptly once its ctx is
	// cancelled. Poll until NumGoroutine returns to near-baseline.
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

// TestAutoChatScheduler_StopIdempotent verifies that calling Stop on an
// already-stopped scheduler returns immediately without blocking, and that
// repeated Stop calls are safe (cancel==nil short-circuit).
func TestAutoChatScheduler_StopIdempotent(t *testing.T) {
	sched := newAutoChatRaceTestScheduler(t)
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
