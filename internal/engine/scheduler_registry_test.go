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

// TestSchedulerRegistry_StopAllRaceFree 验证 StopAll 的 snapshot+clear 在
// 写锁保护下与并发的 RegisterRoom 不再触发
// `fatal error: concurrent map iteration and map write`。
//
// 配合 `go test -race -count=3` 验证零 WARNING 且无 map fatal。
func TestSchedulerRegistry_StopAllRaceFree(t *testing.T) {
	r := NewSchedulerRegistry()

	for i := 0; i < 20; i++ {
		r.RegisterRoom(fmt.Sprintf("seed-%d", i), newTestRoomScheduler(fmt.Sprintf("seed-%d", i)))
	}

	barrier := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		for i := 0; i < 50; i++ {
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

	// 清理 writer 在 StopAll 之后创建的残留 scheduler。
	r.StopAll()
}

// TestSchedulerRegistry_StopRoomRaceFree 验证 StopRoom（持写锁 Stop+delete）
// 与并发的 RegisterRoom 不触发 race。
func TestSchedulerRegistry_StopRoomRaceFree(t *testing.T) {
	r := NewSchedulerRegistry()

	for i := 0; i < 20; i++ {
		r.RegisterRoom(fmt.Sprintf("room-%d", i), newTestRoomScheduler(fmt.Sprintf("room-%d", i)))
	}

	barrier := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		for i := 0; i < 50; i++ {
			id := fmt.Sprintf("room-%d", i%20)
			r.RegisterRoom(id, newTestRoomScheduler(id))
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		for i := 0; i < 50; i++ {
			r.StopRoom(fmt.Sprintf("room-%d", i%20))
		}
	}()

	close(barrier)
	wg.Wait()
	r.StopAll()
}

// TestSchedulerRegistry_StopRoomRemovesEntry 验证 StopRoom 后 IsRunning
// 返回 false。
func TestSchedulerRegistry_StopRoomRemovesEntry(t *testing.T) {
	r := NewSchedulerRegistry()
	r.RegisterRoom("room-1", newTestRoomScheduler("room-1"))
	require.True(t, r.IsRunning("room-1"))

	r.StopRoom("room-1")
	require.False(t, r.IsRunning("room-1"))
}

// TestSchedulerRegistry_StopAllClearsAll 验证 StopAll 清空所有注册的
// scheduler。
func TestSchedulerRegistry_StopAllClearsAll(t *testing.T) {
	r := NewSchedulerRegistry()
	for i := 0; i < 5; i++ {
		r.RegisterRoom(fmt.Sprintf("room-%d", i), newTestRoomScheduler(fmt.Sprintf("room-%d", i)))
	}

	r.StopAll()

	for i := 0; i < 5; i++ {
		require.False(t, r.IsRunning(fmt.Sprintf("room-%d", i)))
	}
}

// TestSchedulerRegistry_KindRunning_Priority 验证 KindRunning 的优先级：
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

// TestSchedulerRegistry_LookupRetry_Priority 验证 LookupRetry 的优先级
// （orchestration > autochat > event_driven）以及 legacy RoomScheduler
// 不满足 retryCapableScheduler 的语义（返回 nil）。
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

// TestSchedulerRegistry_PauseResumeRoomOnly 验证 PauseRoom/ResumeRoom 只对
// legacy RoomScheduler 生效，对其他 scheduler 族和不存在 room 是 no-op。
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

// TestSchedulerRegistry_ConcurrentReadersWithWriter 验证多个并发读操作
// （IsRunning / KindRunning / LookupRetry）与并发写操作（RegisterRoom）
// 不触发 race。这覆盖了 SchedulerRegistry 单锁守护 4 map 的核心并发不变量。
func TestSchedulerRegistry_ConcurrentReadersWithWriter(t *testing.T) {
	r := NewSchedulerRegistry()
	r.RegisterRoom("room-0", newTestRoomScheduler("room-0"))

	barrier := make(chan struct{})
	var wg sync.WaitGroup

	// writer: 持写锁注册 room scheduler
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		for i := 0; i < 50; i++ {
			r.RegisterRoom(fmt.Sprintf("room-%d", i%10), newTestRoomScheduler(fmt.Sprintf("w-%d", i)))
		}
	}()

	// 3 个 reader goroutine 并发读 4 map
	for readerIdx := 0; readerIdx < 3; readerIdx++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-barrier
			for i := 0; i < 50; i++ {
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
