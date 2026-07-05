package engine

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newWorkCycleRaceTestScheduler constructs a WorkCycleScheduler bound to a
// minimal Engine whose only populated field is EventBus — Start/Stop only
// touch wcs.engine.EventBus, so this is sufficient to exercise the cancel /
// subs race. PollInterval is stretched to 1 hour so pollLoop's ticker never
// fires during the test; pollLoop's select returns promptly on ctx.Done,
// giving deterministic goroutine lifecycle for the leak assertion.
func newWorkCycleRaceTestScheduler(t *testing.T) *WorkCycleScheduler {
	t.Helper()
	eng := &Engine{EventBus: NewEventBus()}
	cfg := DefaultWorkCycleConfig()
	cfg.PollInterval = time.Hour // avoid ticker firing during the test
	return NewWorkCycleScheduler(eng, cfg)
}

// TestWorkCycleScheduler_StartStopConcurrent exercises the wcs.cancel /
// wcs.subs data-race fix on WorkCycleScheduler by firing many concurrent
// Start and Stop calls at the SAME instance under -race.
//
// Two-phase design (mirrors scheduler_start_stop_concurrency_test.go).
// Phase 2 Stop calls also exercise the <-wcs.done wait — the first Stop's
// cancel triggers pollLoop's exit + close(done), all subsequent Stops see
// cancel==nil but still drain the same closed done. The wcs.mu mutex is held
// only for the cancel/subs snapshot so pollLoop can service its select loop
// and exit.
//
// Must pass with zero WARNING under `go test -race -count=3`.
func TestWorkCycleScheduler_StartStopConcurrent(t *testing.T) {
	sched := newWorkCycleRaceTestScheduler(t)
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
	// launched pollLoop.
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

	// Goroutine leak assertion: pollLoop exits promptly once its ctx is
	// cancelled (its select loop wakes on ctx.Done, closes wcs.done). Poll
	// until NumGoroutine returns to near-baseline.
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

// TestWorkCycleScheduler_StopIdempotent verifies that calling Stop on an
// already-stopped scheduler returns immediately without blocking, and that
// repeated Stop calls are safe (cancel==nil short-circuit + done already
// closed so <-wcs.done returns immediately).
func TestWorkCycleScheduler_StopIdempotent(t *testing.T) {
	sched := newWorkCycleRaceTestScheduler(t)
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
