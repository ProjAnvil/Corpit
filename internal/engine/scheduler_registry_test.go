package engine

import (
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// newTestRoomScheduler constructs a RoomScheduler in a state that is safe to
// Stop / Pause / Resume from a test: the done channel is pre-closed (Stop
// returns instantly), cancel is a no-op, and the logger discards output so
// Pause/Resume can log without panicking on a nil receiver.
func newTestRoomScheduler(roomID string) *RoomScheduler {
	s := &RoomScheduler{
		roomID: roomID,
		done:   make(chan struct{}),
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	s.cancel = func() {}
	close(s.done)
	return s
}

// TestSchedulerRegistry_StopAllRaceFree verifies that StopAll's
// snapshot+clear, taken under the write lock alongside concurrent
// RegisterRoom calls, no longer triggers
// `fatal error: concurrent map iteration and map write`.
//
// Run with `go test -race -count=3` to verify zero WARNINGs and no map fatal.
func TestSchedulerRegistry_StopAllRaceFree(t *testing.T) {
	r := NewSchedulerRegistry()

	for i := range 20 {
		r.RegisterRoom(fmt.Sprintf("seed-%d", i), newTestRoomScheduler(fmt.Sprintf("seed-%d", i)))
	}

	barrier := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		for i := range 50 {
			r.RegisterRoom(fmt.Sprintf("writer-%d", i), newTestRoomScheduler(fmt.Sprintf("writer-%d", i)))
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		r.StopAll()
	}()

	close(barrier)
	wg.Wait()

	// Cleanup: schedulers the writer registered after StopAll ran.
	r.StopAll()
}

// TestSchedulerRegistry_StopRoomRaceFree verifies that StopRoom (Stop+delete
// under the write lock) does not race with concurrent RegisterRoom.
func TestSchedulerRegistry_StopRoomRaceFree(t *testing.T) {
	r := NewSchedulerRegistry()

	for i := range 20 {
		r.RegisterRoom(fmt.Sprintf("room-%d", i), newTestRoomScheduler(fmt.Sprintf("room-%d", i)))
	}

	barrier := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		for i := range 50 {
			id := fmt.Sprintf("room-%d", i%20)
			r.RegisterRoom(id, newTestRoomScheduler(id))
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		for i := range 50 {
			r.StopRoom(fmt.Sprintf("room-%d", i%20))
		}
	}()

	close(barrier)
	wg.Wait()
	r.StopAll()
}

// TestSchedulerRegistry_StopRoomRemovesEntry verifies that IsRunning returns
// false after StopRoom.
func TestSchedulerRegistry_StopRoomRemovesEntry(t *testing.T) {
	r := NewSchedulerRegistry()
	r.RegisterRoom("room-1", newTestRoomScheduler("room-1"))
	require.True(t, r.IsRunning("room-1"))

	r.StopRoom("room-1")
	require.False(t, r.IsRunning("room-1"))
}

// TestSchedulerRegistry_StopAllClearsAll verifies that StopAll clears every
// registered scheduler.
func TestSchedulerRegistry_StopAllClearsAll(t *testing.T) {
	r := NewSchedulerRegistry()
	for i := range 5 {
		r.RegisterRoom(fmt.Sprintf("room-%d", i), newTestRoomScheduler(fmt.Sprintf("room-%d", i)))
	}

	r.StopAll()

	for i := range 5 {
		require.False(t, r.IsRunning(fmt.Sprintf("room-%d", i)))
	}
}

// TestSchedulerRegistry_KindRunning_Priority verifies KindRunning's priority:
// orchestration > autochat > event_driven > legacy room (→ autochat) > none。
func TestSchedulerRegistry_KindRunning_Priority(t *testing.T) {
	t.Run("none", func(t *testing.T) {
		r := NewSchedulerRegistry()
		require.Equal(t, "", r.KindRunning("x"))
	})

	t.Run("room reports autochat", func(t *testing.T) {
		r := NewSchedulerRegistry()
		r.RegisterRoom("x", newTestRoomScheduler("x"))
		require.Equal(t, SchedKindAutoChat, r.KindRunning("x"))
	})

	t.Run("ed reports event_driven", func(t *testing.T) {
		r := NewSchedulerRegistry()
		r.RegisterEventDriven("x", &EventDrivenScheduler{})
		require.Equal(t, SchedKindEventDriven, r.KindRunning("x"))
	})

	t.Run("ac reports autochat", func(t *testing.T) {
		r := NewSchedulerRegistry()
		r.RegisterAutoChat("x", &AutoChatScheduler{})
		require.Equal(t, SchedKindAutoChat, r.KindRunning("x"))
	})

	t.Run("orch reports orchestration", func(t *testing.T) {
		r := NewSchedulerRegistry()
		r.RegisterOrchestration("x", &OrchestrationScheduler{})
		require.Equal(t, SchedKindOrchestration, r.KindRunning("x"))
	})

	t.Run("orch wins over ac", func(t *testing.T) {
		r := NewSchedulerRegistry()
		r.RegisterAutoChat("x", &AutoChatScheduler{})
		r.RegisterOrchestration("x", &OrchestrationScheduler{})
		require.Equal(t, SchedKindOrchestration, r.KindRunning("x"))
	})

	t.Run("ac wins over ed", func(t *testing.T) {
		r := NewSchedulerRegistry()
		r.RegisterEventDriven("x", &EventDrivenScheduler{})
		r.RegisterAutoChat("x", &AutoChatScheduler{})
		require.Equal(t, SchedKindAutoChat, r.KindRunning("x"))
	})

	t.Run("ed wins over room", func(t *testing.T) {
		r := NewSchedulerRegistry()
		r.RegisterRoom("x", newTestRoomScheduler("x"))
		r.RegisterEventDriven("x", &EventDrivenScheduler{})
		require.Equal(t, SchedKindEventDriven, r.KindRunning("x"))
	})
}

// TestSchedulerRegistry_LookupRetry_Priority verifies LookupRetry's priority
// (orchestration > autochat > event_driven) and that the legacy RoomScheduler
// does not satisfy the retryCapableScheduler semantics (returns nil).
func TestSchedulerRegistry_LookupRetry_Priority(t *testing.T) {
	t.Run("none returns nil", func(t *testing.T) {
		r := NewSchedulerRegistry()
		require.Nil(t, r.LookupRetry("x"))
	})

	t.Run("room returns nil (no retry)", func(t *testing.T) {
		r := NewSchedulerRegistry()
		r.RegisterRoom("x", newTestRoomScheduler("x"))
		require.Nil(t, r.LookupRetry("x"))
	})

	t.Run("ed", func(t *testing.T) {
		r := NewSchedulerRegistry()
		s := &EventDrivenScheduler{}
		r.RegisterEventDriven("x", s)
		require.Same(t, s, r.LookupRetry("x"))
	})

	t.Run("ac wins over ed", func(t *testing.T) {
		r := NewSchedulerRegistry()
		ac := &AutoChatScheduler{}
		r.RegisterEventDriven("x", &EventDrivenScheduler{})
		r.RegisterAutoChat("x", ac)
		require.Same(t, ac, r.LookupRetry("x"))
	})

	t.Run("orch wins over ac", func(t *testing.T) {
		r := NewSchedulerRegistry()
		orch := &OrchestrationScheduler{}
		r.RegisterAutoChat("x", &AutoChatScheduler{})
		r.RegisterOrchestration("x", orch)
		require.Same(t, orch, r.LookupRetry("x"))
	})
}

// TestSchedulerRegistry_PauseResumeRoomOnly verifies that PauseRoom/ResumeRoom
// only affect the legacy RoomScheduler and are no-ops for other scheduler
// families and unknown rooms.
func TestSchedulerRegistry_PauseResumeRoomOnly(t *testing.T) {
	t.Run("pause/resume room scheduler", func(t *testing.T) {
		r := NewSchedulerRegistry()
		s := newTestRoomScheduler("x")
		r.RegisterRoom("x", s)

		r.PauseRoom("x")
		require.True(t, s.IsPaused())

		r.ResumeRoom("x")
		require.False(t, s.IsPaused())
	})

	t.Run("pause no-op for non-room scheduler", func(t *testing.T) {
		r := NewSchedulerRegistry()
		r.RegisterEventDriven("x", &EventDrivenScheduler{})
		// Should not panic — no-op for non-RoomScheduler families.
		r.PauseRoom("x")
		r.ResumeRoom("x")
	})

	t.Run("pause no-op for unknown room", func(t *testing.T) {
		r := NewSchedulerRegistry()
		r.PauseRoom("nonexistent")
		r.ResumeRoom("nonexistent")
	})
}

// TestSchedulerRegistry_ConcurrentReadersWithWriter verifies that multiple
// concurrent reads (IsRunning / KindRunning / LookupRetry) alongside a
// concurrent writer (RegisterRoom) do not race. This covers the core
// concurrency invariant of SchedulerRegistry's single lock guarding 4 maps.
func TestSchedulerRegistry_ConcurrentReadersWithWriter(t *testing.T) {
	r := NewSchedulerRegistry()
	r.RegisterRoom("room-0", newTestRoomScheduler("room-0"))

	barrier := make(chan struct{})
	var wg sync.WaitGroup

	// writer: registers room schedulers under the write lock
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		for i := range 50 {
			r.RegisterRoom(fmt.Sprintf("room-%d", i%10), newTestRoomScheduler(fmt.Sprintf("w-%d", i)))
		}
	}()

	// 3 reader goroutines concurrently read the 4 maps
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-barrier
			for i := range 50 {
				_ = r.IsRunning(fmt.Sprintf("room-%d", i%10))
				_ = r.KindRunning(fmt.Sprintf("room-%d", i%10))
				_ = r.LookupRetry(fmt.Sprintf("room-%d", i%10))
			}
		}()
	}

	close(barrier)
	wg.Wait()
	r.StopAll()
}
