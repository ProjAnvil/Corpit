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

// TestEngine_StopMapSnapshotRaceFree 验证 Engine.Stop 的 4-map snapshot+clear
// 在 schedMu 保护下与并发的持锁 map write 不再触发
// `fatal error: concurrent map iteration and map write`（隐患 1 回归）。
//
// 设计取舍：不通过真实的 StartConversation 触发并发，因为 StartConversation
// 会调用 RoomScheduler.Start（scheduler.go:131 写 s.cancel，无锁），与
// Stop 路径的 s.cancel 读构成同一 scheduler 实例的 Start/Stop race——
// 这是 RoomScheduler 自身的独立隐患，不在本批次 memo 范围内。
// 改为白盒手工构造"已就绪"的 RoomScheduler 直接写入 map，聚焦验证
// Engine 层 map snapshot 持锁修复，且无 loop goroutine 泄漏。
// 其余 3 个 map（edSchedulers/acSchedulers/orchSchedulers）采用相同
// snapshot 持锁模式，race 逻辑等价，不重复构造。
//
// 配合 `go test -race -count=3` 验证零 WARNING 且无 map fatal。
func TestEngine_StopMapSnapshotRaceFree(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	// seed: 20 个"已就绪"的 RoomScheduler 建立 map 内容
	for i := 0; i < 20; i++ {
		eng.schedulers[fmt.Sprintf("seed-%d", i)] = newReadyRoomScheduler(fmt.Sprintf("seed-%d", i))
	}

	// 并发窗口：barrier 同步放行，最大化 Stop 与 map write 的竞争概率
	barrier := make(chan struct{})
	var wg sync.WaitGroup

	// writer: 持锁往 schedulers map 写入新 entry（模拟 StartConversation 的
	// map write 路径，但不调 sched.Start，避免 RoomScheduler.Start/Stop race）
	const writes = 50
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		for i := 0; i < writes; i++ {
			s := newReadyRoomScheduler(fmt.Sprintf("writer-%d", i))
			eng.schedMu.Lock()
			eng.schedulers[s.roomID] = s
			eng.schedMu.Unlock()
		}
	}()

	// stopper: 调真实的 Engine.Stop()——持 schedMu snapshot + clear
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-barrier
		require.NoError(t, eng.Stop())
	}()

	close(barrier)
	wg.Wait()

	// 兜底：第二次 Stop 清理 writer 在 Stop 之后创建的残留 scheduler。
	// Stop 对空 map range 幂等；RoomScheduler.done 已 close，Stop 立即返回。
	require.NoError(t, eng.Stop())
}
