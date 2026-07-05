package engine_test

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEventDrivenScheduler_InvokeAgentDedup 验证 invokeAgent 入口的 CAS 占位
// 根治同一 agent 被并发重复 invoke（TD-B 回归）。
//
// N=20 goroutine 并发调 InvokeAgentForTest 同一 agent，mock provider 的
// Chat 设 200ms delay 制造竞争窗口。CAS 保证只有 1 个 goroutine 进入 Chat
// （idle→thinking 占位成功），其余 N-1 个 CAS 失败 return nil。
//
// goroutine 安全（coordinator 关切点）：mockAIProvider.QuerySync 的 delay
// 路径有 `<-ctx.Done()` 可退出分支（响应 thinkTimeout ctx 继承自父 ctx），
// Chat 是同步调用，wg.Wait() 后所有 invokeAgent goroutine 已退出。测试末尾
// 断言 NumGoroutine 不爆炸增长。
func TestEventDrivenScheduler_InvokeAgentDedup(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)

	ag, prov := registerMockAgent(t, db, corp.ID, "DedupAgent", "role", "IC", registry, "ok")
	// 200ms delay 制造竞争窗口：让首个 CAS 成功的 goroutine 停在 Chat 内，
	// 其余 N-1 个 goroutine 在此期间跑 invokeAgent 的 CAS 路径。
	prov.SetDelay(200 * time.Millisecond)

	ctx := context.Background()
	room, err := chatMgr.CreateRoom(ctx, "dedup-room", "test", "system")
	require.NoError(t, err)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)

	rt, ok := registry.Get(ag.ID)
	require.True(t, ok)
	require.Equal(t, agent.StatusIdle, rt.GetStatus())

	const N = 20
	startGoroutines := runtime.NumGoroutine()

	var wg sync.WaitGroup
	errs := make([]error, N)
	barrier := make(chan struct{})
	for i := 0; i < N; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-barrier // 同步放行：所有 goroutine 同时起跑，最大化 CAS 竞争
			errs[idx] = sched.InvokeAgentForTest(ctx, ag.ID)
		}(i)
	}
	close(barrier)
	wg.Wait()

	// 核心断言：CAS dedup 保证只有 1 次 Chat
	assert.Equal(t, 1, prov.CallCount(),
		"CAS should dedupe %d concurrent invokes to exactly 1 Chat call", N)

	// 所有 invokeAgent 都 return nil（1 个成功完成 + N-1 个 CAS 失败 return nil）
	for i, e := range errs {
		assert.NoErrorf(t, e, "invokeAgent[%d] should return nil (CAS-fail is normal dedup, not error)", i)
	}

	// goroutine 不泄漏：wg.Wait() 后所有 invokeAgent goroutine 已退出。
	// 给 runtime 一点时间回收，容忍 race detector 的少量噪声。
	time.Sleep(50 * time.Millisecond)
	delta := runtime.NumGoroutine() - startGoroutines
	assert.Lessf(t, delta, 5,
		"goroutine leak: started with %d, now %d (delta %d)",
		startGoroutines, runtime.NumGoroutine(), delta)

	// agent 最终回到 idle（invokeAgent 的 publishIdle defer 兜底）
	assert.Equal(t, agent.StatusIdle, rt.GetStatus())
}

// TestEventDrivenScheduler_InvokeAgentBuildContextRollback 验证 CAS 成功后
// buildContextPrompt 失败时，status 被显式回滚为 idle（不卡 thinking）。
//
// 这是 TD-B 改造的关键二阶效应：CAS 把 invokeAgent 内语句顺序改了
// （CAS 从 buildContextPrompt 之后移到之前），buildContextPrompt 失败时
// status 已是 thinking，下方 publishIdle defer 此时尚未注册无法兜底，
// 必须显式 SetStatus(idle) 回滚，否则 agent 永久卡死。
//
// 构造方式：用独立关闭的 DB 构造 closedChatMgr，让 buildContextPrompt 内的
// chatMgr.GetMessages 因 DB 关闭返回 error。
func TestEventDrivenScheduler_InvokeAgentBuildContextRollback(t *testing.T) {
	db, corp, _, taskMgr, registry, eventBus := setupEventSchedulerTest(t)

	ag, _ := registerMockAgent(t, db, corp.ID, "RollbackAgent", "role", "IC", registry, "ok")

	// 独立关闭的 DB 构造 closedChatMgr —— GetMessages 会因 DB 关闭返回 error。
	// 不关闭 setupEventSchedulerTest 的 db（避免 t.Cleanup 二次 Close）。
	closedDB, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(closedDB.DB))
	closedChatMgr := engine.NewChatRoomManager(
		repository.NewRoomRepo(closedDB.DB),
		repository.NewMessageRepo(closedDB.DB),
		repository.NewAgentRepo(closedDB.DB),
		eventBus, corp.ID,
	)
	closedDB.Close() // 关闭 DB，后续查询返回 "sql: database is closed"

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler("rollback-room", cfg, closedChatMgr, taskMgr, registry, eventBus)

	rt, ok := registry.Get(ag.ID)
	require.True(t, ok)
	require.Equal(t, agent.StatusIdle, rt.GetStatus())

	err = sched.InvokeAgentForTest(context.Background(), ag.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "build context")

	// 关键断言：CAS 已把 status 设为 thinking，buildContextPrompt 失败后
	// 必须显式回滚为 idle，否则 agent 永久卡 thinking。
	assert.Equal(t, agent.StatusIdle, rt.GetStatus(),
		"buildContextPrompt failure must roll status back to idle (not stuck in thinking)")
}
