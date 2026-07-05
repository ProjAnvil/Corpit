# 技术债修复方案：Engine 并发隐患合并修复（4 项）

> 非 DSN 文档（不分配编号）。合并自两个 P3 todo：
> - `docs/todos/20260705-engine-event-scheduler-residual-race-tech-debt.md`（TD-A / TD-B）
> - `docs/todos/20260705-engine-schedulers-map-tech-debts.md`（隐患 1 / 隐患 2）
>
> 同文件 `internal/engine/engine.go`、同主题（engine 并发安全）、同优先级 P3，Lead 已确认合并一个批次。

---

## 背景

近期两轮 QA 同族防御扫描在 engine 并发路径上发现 4 处残余隐患：1 处 data race（`Engine.status` 裸字段）、1 处逻辑竞态（event_scheduler TOCTOU）、1 处理论 map race（Stop range-delete 未持锁）、1 处死代码（`Schedulers()` 暴露内部 map）。均为低频路径，非活跃阻断，但同主题同文件，合并一次性收尾。

## 目标

- TD-A：`Engine.status` 改 atomic，消除 Start/Stop/Status 间的 write-read data race
- TD-B：event_scheduler `invokeAgent` 入口用 CAS 占位，根治同一 agent 被并发重复 invoke
- 隐患 1：`Engine.Stop` 的 range-delete 加 `schedMu` 保护，消除理论 map race
- 隐患 2：删除（或改 snapshot）死代码 `Schedulers()`
- 回归：`go test -race -count=3 ./internal/engine/` 与 `go test ./...` 全绿

---

## 3 个技术判断点结论（先答 Lead 的 3 个问题）

### 判断点 1 — TD-A 选型：`atomic.Value`

**证据**：`EngineStatus` 定义为 `type EngineStatus string`（`internal/engine/engine.go:26`），底层是 string，不是整数枚举 → 不能用 `atomic.Int32`。

**选型结论**：用 `atomic.Value`（而非 `atomic.Pointer[EngineStatus]`）。

**理由**：
1. 一致性 —— 同仓 `agent.Runtime.status` 存的也是 string 类型 `AgentStatus`，用的就是 `atomic.Value`（`internal/agent/runtime.go:24` `status atomic.Value // stores AgentStatus`）。EngineStatus 同样是 string enum，照搬同一模式最自然。
2. `atomic.Pointer[EngineStatus]` 需要每次 Store 一个新分配的 `*EngineStatus`，对两个常量值的频繁切换属于无谓的堆分配；`atomic.Value` 对相同常量值在编译期已被 interning，Store/Load 零分配。
3. 读写三处（`Status()` 读、`Start`/`Stop` 写）改造量最小。

**三处改造写法**：

```go
// internal/engine/engine.go

type Engine struct {
    ...
    // status atomic.Value stores EngineStatus; concurrency-safe.
    // 与 agent.Runtime.status 同模式（atomic.Value + string enum）。
    status atomic.Value // stores EngineStatus
    ...
}

// NewEngine 改造：atomic.Value 零值未 Store 前 Load 会 panic，
// 不能在结构体字面量里初始化，需 return 后显式 Store。
func NewEngine(cfg *config.Config, globalDB, corpDB *sql.DB) *Engine {
    e := &Engine{
        // ... 原字段（删除 status: EngineStatusStopped 这一行）
    }
    e.status.Store(EngineStatusStopped) // 显式初始化，避免零值 panic
    return e
}

// StartWithCorpID line ~402
e.status.Store(EngineStatusRunning)

// Stop line ~893
e.status.Store(EngineStatusStopped)

// Status line ~1057
func (e *Engine) Status() EngineStatus {
    return e.status.Load().(EngineStatus)
}
```

注意：原 `NewEngine` 字面量 `status: EngineStatusStopped`（line 181）必须删除——零值 `atomic.Value` 在字面量赋值后仍属"未 Store"，首次 `Status()` 调用会 panic。必须在 return 前 `Store` 一次。

### 判断点 2 — TD-B CAS 可行性：可行，需在 agent 包加 1 个方法

**证据**：
- `Runtime.status` 字段已是 `atomic.Value`（`internal/agent/runtime.go:24`）
- `GetStatus`（line 294-296）`return r.status.Load().(AgentStatus)`
- `SetStatus`（line 308-311）`r.status.Store(s)`
- 项目 `go.mod` 声明 `go 1.26.1`，`(*atomic.Value).CompareAndSwap(old, new any) (swapped bool)` 自 Go 1.19 起可用 → **可直接 CAS**。

**结论**：status 字段当前已 atomic，无需重写。`atomic.Value` 自带 `CompareAndSwap`，可在 agent 包加一个薄封装 `CompareAndSwapStatus` 暴露给 engine 包使用，避免 engine 直接操作 `interface{}` 类型断言。

**改造路径**：

```go
// internal/agent/runtime.go —— 新增方法

// CompareAndSwapStatus atomically transitions the agent status from old to new
// only if the current status equals old. Returns true if the swap succeeded.
// 用于 scheduler 的 invokeAgent 入口做单次占位，根治 check-then-go TOCTOU。
func (r *Runtime) CompareAndSwapStatus(old, new AgentStatus) bool {
    return r.status.CompareAndSwap(old, new)
}
```

```go
// internal/engine/event_scheduler.go invokeAgent line ~467-478 改造

func (s *EventDrivenScheduler) invokeAgent(ctx context.Context, agentID string) (retErr error) {
    rt, ok := s.registry.Get(agentID)
    if !ok {
        return fmt.Errorf("agent not found in registry: %s", agentID)
    }

    // CAS 占位：仅当 idle → thinking 成功时才继续。
    // CAS 失败说明 agent 已被其他 goroutine 占位（thinking/speaking/...），直接 return。
    if !rt.CompareAndSwapStatus(agent.StatusIdle, agent.StatusThinking) {
        s.logger.Debug("invoke skipped: agent already busy", "agent", agentID)
        s.logCorp(slog.LevelDebug, "invoke_skipped_busy", "agent", agentID)
        return nil
    }

    contextPrompt, err := s.buildContextPrompt(ctx, agentID)
    if err != nil {
        // CAS 已成功占位为 thinking，build context 失败需回滚为 idle，
        // 否则 agent 会被永久卡在 thinking。
        rt.SetStatus(agent.StatusIdle)
        return fmt.Errorf("build context: %w", err)
    }

    // 原 line 478 的 rt.SetStatus(agent.StatusThinking) 已由上方 CAS 完成。
    rt.ResetToolMessageSent()
    rt.WithCurrentRoom(s.roomID)
    s.eventBus.Publish(Event{ /* thinking 事件，原样保留 */ })
    ...
    // publishIdle defer 原样保留（panic/error 路径回滚为 idle）
}
```

**关键点**：
- CAS 失败行为：直接 `return nil`（不报错，因为这是正常的"已被占位"语义，不是错误），跳过本次 invoke。这比 `return err` 更合理——调用方无法区分"被占位"和"真错误"，会污染日志。
- `buildContextPrompt` 失败必须回滚 status 为 idle，否则 agent 永久卡 thinking。原代码在 SetStatus 之后、Chat 之前失败由 `publishIdle` defer 兜底，但 CAS 成功到 publishIdle 注册之间有窗口期（buildContextPrompt 失败时 publishIdle 尚未定义），需显式回滚。

**关于 event_scheduler.go:375 的前置 check**：
```go
if rt, ok := s.registry.Get(member.AgentID); ok && rt.GetStatus() == agent.StatusThinking {
    continue  // 优化：跳过已知 busy 的 agent，避免无谓 goroutine 启动
}
```
**保留**（它是性能优化，不是正确性依赖）。invokeAgent 内的 CAS 才是正确性保证；前置 check 只是减少 goroutine 启动开销。两者不冲突：check 通过后仍可能 TOCTOU，CAS 兜底。

**同族扫描（TD-B 范围界定）**：
- `scheduler.go:366 invokeAgentWithPass` → line 383 直接 `rt.SetStatus(StatusThinking)`，无前置 check，不是 check-then-go TOCTOU；但若需统一保护可后续批次加 CAS（**本批次不改**）。
- `auto_chat_scheduler.go:280 evaluateAgent` → line 287 直接 `rt.SetStatus`，无前置 check（fanout 时每个 agent 独立 goroutine，无 check-then-go），**本批次不改**。
- `orchestration_scheduler.go:428 invokeAgentSequential` → 中心化单 goroutine loop 选 agent，无并发 invoke 同一 agent 路径，**不存在 TOCTOU**。

→ TD-B 本批次**仅改 event_scheduler.go 一处**（invokeAgent line 467-478），agent 包加一个 `CompareAndSwapStatus` 方法。同族路径登记为后续观察项，不在本批次扩散。

### 判断点 3 — 隐患 1 死锁分析：无死锁，但推荐 snapshot 方案

**证据**（4 个 Scheduler 的 Stop 实现逐一确认）：
- `RoomScheduler.Stop`（`scheduler.go:136-141`）：`cancel()` + `<-s.done`，不调用 Engine 任何方法，不抢 `schedMu`
- `EventDrivenScheduler.Stop`（`event_scheduler.go:134-144`）：unsubscribe + `cancel()` + `closeDoneOnce`，不回调 Engine
- `AutoChatScheduler.Stop`（`auto_chat_scheduler.go:183-193`）：`cancel()` + unsubscribe，不回调 Engine
- `OrchestrationScheduler.Stop`（`orchestration_scheduler.go:174-187`）：`cancel()` + unsubscribe + `coordinator.Stop()` + `closeDoneOnce`，不回调 Engine

**结论**：Stop 内直接 `schedMu.Lock()` 再 `sched.Stop()` **不会死锁**——没有任何 Stop 会反向回调 Engine 抢 `schedMu`。

**但推荐 snapshot 方案（非直接持锁）**，理由：
1. `RoomScheduler.Stop()` 会 `<-s.done` 阻塞等待 loop goroutine 退出，持锁期间阻塞会卡住所有并发 `StartConversation` / `StopConversation` / `IsSchedulerRunning` 等抢 `schedMu` 的调用（HTTP handler 路径）。虽然 Stop 是 Engine 整体关闭路径，理论上游已停服，但 snapshot 成本极低（一次 map copy），换来零锁持有期阻塞，更稳健。
2. 与 `StopConversation`（line 950-956）的持锁风格不冲突——`StopConversation` 持锁是因为只 Stop 单个 scheduler、阻塞可忽略；Stop 批量 Stop 多个，snapshot 更合适。

---

## 4 个隐患逐项方案

### TD-A：Engine.status 裸字段 → atomic.Value

**选型与写法见判断点 1。**

**影响文件**：
- `internal/engine/engine.go`
  - line 117 字段定义 `status EngineStatus` → `status atomic.Value`
  - line 181 `NewEngine` 字面量删除 `status:` 行，return 前 `e.status.Store(EngineStatusStopped)`
  - line 402 `e.status = EngineStatusRunning` → `e.status.Store(EngineStatusRunning)`
  - line 893 `e.status = EngineStatusStopped` → `e.status.Store(EngineStatusStopped)`
  - line 1057-1059 `Status()` 改为 `return e.status.Load().(EngineStatus)`

**测试**：
- 新增 `TestEngine_StatusConcurrent`：起 N goroutine 并发调 `Status()`，同时另一 goroutine 反复 `Start`/`Stop`（或直接 `Store`），`-race` 下零 WARNING。
- 复用既有 engine_test.go 中的 Status 断言（确认初始值 `stopped` 不变）。

### TD-B：event_scheduler TOCTOU → invokeAgent 入口 CAS 占位

**选型与写法见判断点 2。**

**影响文件**：
- `internal/agent/runtime.go`：新增 `CompareAndSwapStatus(old, new AgentStatus) bool` 方法（约 5 行）
- `internal/engine/event_scheduler.go`：改 `invokeAgent`（line 467-478 段），CAS 替代裸 `SetStatus`，CAS 失败 `return nil`，`buildContextPrompt` 失败显式回滚 idle

**测试**：
- 新增 `TestEventDrivenScheduler_InvokeAgentDedup`：构造 1 个 agent，起 N（如 20）goroutine 并发调 `invokeAgent(ctx, agentID)`，断言实际触发 `rt.Chat` 的次数 == 1（用 mock provider 计数）。其余 N-1 次应因 CAS 失败 `return nil`。
- 注意 mock provider 需阻塞 Chat（如 `select{}` 或 sleep），保证 CAS 窗口期内有并发竞争。

### 隐患 1：Stop range-delete 未持锁 → snapshot 方案

**写法**：

```go
// internal/engine/engine.go Stop() line ~874-889 改造

// Stop all schedulers — 先持锁 snapshot + 清空 map，解锁后逐个 Stop，
// 避免 sched.Stop() 阻塞（RoomScheduler.Stop 会等 done）期间持有 schedMu。
func (e *Engine) Stop() error {
    ...
    // snapshot 4 个 scheduler map
    e.schedMu.Lock()
    roomScheds := make([]*RoomScheduler, 0, len(e.schedulers))
    for id, s := range e.schedulers {
        roomScheds = append(roomScheds, s)
        delete(e.schedulers, id)
    }
    edScheds := make([]*EventDrivenScheduler, 0, len(e.edSchedulers))
    for id, s := range e.edSchedulers {
        edScheds = append(edScheds, s)
        delete(e.edSchedulers, id)
    }
    acScheds := make([]*AutoChatScheduler, 0, len(e.acSchedulers))
    for id, s := range e.acSchedulers {
        acScheds = append(acScheds, s)
        delete(e.acSchedulers, id)
    }
    orchScheds := make([]*OrchestrationScheduler, 0, len(e.orchSchedulers))
    for id, s := range e.orchSchedulers {
        orchScheds = append(orchScheds, s)
        delete(e.orchSchedulers, id)
    }
    e.schedMu.Unlock()

    // 解锁后逐个 Stop（可能阻塞，但不影响其他持锁路径）
    for _, s := range roomScheds { s.Stop() }
    for _, s := range edScheds   { s.Stop() }
    for _, s := range acScheds   { s.Stop() }
    for _, s := range orchScheds { s.Stop() }

    for _, rt := range e.AgentRegistry.List() {
        rt.SetStatus(agent.StatusOffline)
    }
    e.status.Store(EngineStatusStopped) // TD-A: atomic.Store
    ...
}
```

**影响文件**：
- `internal/engine/engine.go` Stop 方法（line 874-889 段重构）

**测试**：
- 新增 `TestEngine_StopConcurrentWithStart`：一 goroutine 反复 `StartConversation`，另一 goroutine `Stop()`，`-race -count=3` 零 WARNING 且无 `fatal error: concurrent map iteration and map write`。

### 隐患 2：`Schedulers()` 死代码 → 删除

**grep 复核结果**：
```
$ grep -rn "\.Schedulers\b" --include="*.go" <repo>
internal/engine/engine.go:1052:func (e *Engine) Schedulers() map[string]*RoomScheduler {
```
全仓（含测试、含 cmd/、含 internal/）**仅定义处 1 条命中，零调用方**。确认是死代码。

**方案**：直接删除 `Schedulers()` 方法（line 1051-1054）。无需改 snapshot（无调用方意味着无破坏）。

**影响文件**：
- `internal/engine/engine.go` 删除 line 1051-1054

**测试**：无新增（删除死代码无需测试）；`go build ./...` 确认无编译错误。

---

## 风险与缓解

| 风险 | 严重度 | 缓解 |
|------|--------|------|
| TD-A: `NewEngine` 字面量初始化遗漏 `Store` → 首次 `Status()` panic | 高 | memo 已明确"删除字面量 + return 前 Store"；QA 验收含"启动后立即查 Status 不 panic"用例 |
| TD-B: CAS 成功后 `buildContextPrompt` 失败未回滚 → agent 卡 thinking | 中 | memo 已在伪码中标注显式回滚 `rt.SetStatus(StatusIdle)`；QA 测试覆盖该路径 |
| TD-B: CAS 改变 `invokeAgent` 语义（CAS 失败 return nil 而非 err） | 低 | 调用方（event_scheduler 内 5 处 `go func(){ s.invokeAgent(...) }()`）本就只 log error，不区分 nil/err；语义无回归 |
| 隐患 1: snapshot 期间新 `StartConversation` 可能向已清空 map 写入 | 极低 | Stop 是 Engine 整体关闭路径，此时不应再 StartConversation；即便发生，map 写入与已 Stop 的 scheduler 解耦，不会 panic（map 在锁内是可写的）。登记为可接受行为 |
| 隐患 2: 未来需暴露 schedulers 时需重建 API | 极低 | 删除前无调用方，重建时改返回 snapshot（参考 `SchedulerKindRunning` 风格）；本批次不留 deprecated wrapper |

---

## Engineer 实施检查清单

按顺序执行（依赖关系：TD-A 的 `status` 改造与隐患 1 的 Stop 改造在同一方法 Stop 内，建议同 commit）：

- [ ] **TD-A**：`internal/engine/engine.go`
  - [ ] line 117 字段改 `status atomic.Value`
  - [ ] `NewEngine` 删除字面量 `status:`，return 前 `e.status.Store(EngineStatusStopped)`
  - [ ] line 402 改 `e.status.Store(EngineStatusRunning)`
  - [ ] line 893 改 `e.status.Store(EngineStatusStopped)`
  - [ ] line 1057-1059 `Status()` 改 `return e.status.Load().(EngineStatus)`
- [ ] **TD-B**：
  - [ ] `internal/agent/runtime.go` 新增 `CompareAndSwapStatus(old, new AgentStatus) bool`
  - [ ] `internal/engine/event_scheduler.go` `invokeAgent`（line 467-478）改 CAS 占位 + buildContext 失败回滚
  - [ ] 保留 line 375 的前置 check（性能优化，不删）
- [ ] **隐患 1**：`internal/engine/engine.go` Stop（line 874-889）改 snapshot 方案
- [ ] **隐患 2**：`internal/engine/engine.go` 删除 `Schedulers()`（line 1051-1054）
- [ ] 自测：`go build ./...` 通过
- [ ] 自测：`go vet ./...` 通过
- [ ] 自测：`go test ./internal/engine/ ./internal/agent/` 通过
- [ ] 自测：`go test -race -count=3 ./internal/engine/` 零 WARNING

**建议 commit 拆分**（Engineer 可酌情）：
1. `fix(engine): Engine.status 改 atomic.Value 根治 data race`（TD-A）
2. `fix(engine): Stop range-delete 改 snapshot 持锁消除 map race`（隐患 1，依赖 commit 1 的 atomic.Store）
3. `fix(agent,engine): invokeAgent 入口 CAS 占位根治 TOCTOU`（TD-B）
4. `refactor(engine): 删除死代码 Schedulers()`（隐患 2）

---

## QA 验收要点

### 必跑命令（亲自跑，不信 LSP 缓存）

```
go build ./...
go vet ./...
go test ./internal/engine/ ./internal/agent/
go test -race -count=3 ./internal/engine/
go test ./...
```

### 数据竞争专项（TD-A / 隐患 1）

- [ ] `-race -count=3 ./internal/engine/` 输出零 `WARNING: DATA RACE`
- [ ] 输出零 `fatal error: concurrent map iteration and map write`
- [ ] TD-A 测试：并发 `Status()` + `Start`/`Stop` 不触发 race
- [ ] 隐患 1 测试：并发 `Stop` + `StartConversation` 不触发 map race

### 逻辑竞态专项（TD-B）

- [ ] TD-B 测试：N=20 goroutine 并发 `invokeAgent` 同一 agent，`rt.Chat` 实际调用次数 == 1
- [ ] TD-B 测试：CAS 失败路径 `return nil`（不报 error），日志含 `invoke_skipped_busy`
- [ ] TD-B 测试：`buildContextPrompt` 失败后 agent status 回滚为 idle（不卡 thinking）

### 死代码删除（隐患 2）

- [ ] `grep -rn "\.Schedulers\b" --include="*.go"` 零命中（方法已删）
- [ ] `go build ./...` 通过（无残留引用）

### 回归

- [ ] `go test ./...` 全绿（非 -race）
- [ ] 既有 `agent_test.go` 的 Status 相关断言不回归
- [ ] 既有 engine_test.go 的 Stop / StartConversation 用例不回归

### 同族防御扫描（QA D 节）

- [ ] grep 扫描 `internal/engine/*.go` 与 `internal/agent/*.go` 中其他 `SetStatus(StatusThinking)` 调用点，确认本批次范围界定（scheduler.go / auto_chat_scheduler.go / orchestration_scheduler.go 为后续观察项，本批次不改）已在 memo 中明确登记，无遗漏的活跃 TOCTOU。

---

## 附：调研证据索引

| 判断点 | 关键证据 |
|--------|---------|
| TD-A 类型 | `internal/engine/engine.go:26` `type EngineStatus string` |
| TD-A 同模式参考 | `internal/agent/runtime.go:24` `status atomic.Value // stores AgentStatus` |
| TD-B status 已 atomic | `internal/agent/runtime.go:24,294-296,308-311` |
| TD-B Go 版本支持 CAS | `go.mod` `go 1.26.1`（`atomic.Value.CompareAndSwap` 自 1.19） |
| TD-B TOCTOU 现场 | `internal/engine/event_scheduler.go:375`(check) + `:381`(go) + `:478`(set) |
| 隐患 1 无死锁证据 | `scheduler.go:136` / `event_scheduler.go:134` / `auto_chat_scheduler.go:183` / `orchestration_scheduler.go:174` 四个 Stop 均不回调 Engine |
| 隐患 2 死代码确认 | `grep -rn "\.Schedulers\b"` 全仓仅 `engine.go:1052` 定义处，零调用方 |
