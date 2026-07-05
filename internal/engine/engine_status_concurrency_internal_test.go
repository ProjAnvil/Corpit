package engine

import (
	"sync"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEngine_StatusAtomic_NewEngineNoPanic 验证 NewEngine 末尾的
// status.Store(EngineStatusStopped) 生效——atomic.Value 零值 Load 会 panic，
// 若 NewEngine 字面量遗漏 Store，首次 Status() 会 panic。TD-A 关键回归点。
func TestEngine_StatusAtomic_NewEngineNoPanic(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	// NewEngine 后立即 Status() 不 panic，且返回 stopped。
	assert.Equal(t, EngineStatusStopped, eng.Status())
}

// TestEngine_StatusConcurrent 验证 Engine.status（atomic.Value）在
// 并发读 Status() + 并发写 status 下零 data race。TD-A 回归测试，
// 配合 `go test -race -count=3 ./internal/engine/` 验证。
func TestEngine_StatusConcurrent(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	require.Equal(t, EngineStatusStopped, eng.Status())

	const readers = 10
	const writes = 2000

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// reader pool: 持续调 Status()（Load 路径）
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = eng.Status()
				}
			}
		}()
	}

	// writer: 反复 Store（模拟 Start/Stop 切换的写路径）
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < writes; i++ {
			eng.status.Store(EngineStatusRunning)
			eng.status.Store(EngineStatusStopped)
		}
		close(stop)
	}()

	wg.Wait()

	// 最终状态稳定为 stopped
	assert.Equal(t, EngineStatusStopped, eng.Status())
}
