---
id: "20260705-other-schedulers-cancel-lifecycle-tech-debts"
title: "技术债：其余 scheduler 的 cancel 裸读写 race + RoomScheduler done double-close"
status: done
assignee: lead
priority: P3
created: "2026-07-05"
updated: "2026-07-06"
tags: [tech-debt, concurrency, data-race, scheduler, cancel, start-stop, qa-scan-spillover]
depends_on: []
---

# 技术债：其余 scheduler 的 cancel 裸读写 race + RoomScheduler done double-close

## 背景

[[20260705-roomscheduler-start-stop-race-tech-debt]] 验收期间，corpit-qa 做 F 节同族防御扫描，
在另外 3 个 scheduler 发现**同模式**的 `cancel` 字段裸读写 race（与 RoomScheduler 修复前
完全相同的模式）。同时 engineer 在实施 RoomScheduler 修复时发现一个 RoomScheduler 自身的
`done` channel double-close 逻辑隐患（非 race）。合并登记（同主题、同修复模式、均 P3 低频）。

## 隐患

### A. AutoChatScheduler cancel 裸读写 race

```go
// internal/engine/auto_chat_scheduler.go
// line 156 (Start): ctx, s.cancel = context.WithCancel(ctx)   // 写 s.cancel，无锁
// line 184-185 (Stop): if s.cancel != nil { s.cancel() }       // 读 s.cancel，无锁
```

与 RoomScheduler 修复前完全同构。`Start` 与 `Stop` 并发操作同一实例 → data race。

### B. OrchestrationScheduler cancel 裸读写 race（**两处赋值**）

```go
// internal/engine/orchestration_scheduler.go
// line 221:         s.cancel = cancel                       // 写 s.cancel，无锁（某 helper 路径）
// line 548 (Start): ctx, s.cancel = context.WithCancel(ctx)  // 写 s.cancel，无锁
// line 175-176 (Stop): if s.cancel != nil { s.cancel() }     // 读 s.cancel，无锁
```

比 RoomScheduler 多一处 cancel 赋值点（L221），实施时**两处写**都要加锁保护。

### C. WorkCycleScheduler cancel 裸读写 race

```go
// internal/engine/work_cycle_scheduler.go
// line 73 (Start): ctx, wcs.cancel = context.WithCancel(ctx)  // 写 wcs.cancel，无锁
// line 93-94 (Stop): if wcs.cancel != nil { wcs.cancel() }     // 读 wcs.cancel，无锁
```

同模式。注意 receiver 名为 `wcs`。

### D. RoomScheduler done channel double-close（逻辑 panic，非 race）

```go
// internal/engine/scheduler.go
// NewRoomScheduler: done: make(chan struct{})     // 一次性初始化
// loop defer: close(s.done)                        // loop 退出 close
```

`s.done` 在 `NewRoomScheduler` 时一次性 `make`，loop 退出时 `close(done)` 且不可重置。
**Stop 后再 Start 同一实例**，第二个 loop 的 `defer close(s.done)` 会 double-close panic。

- 严重度：**低**——当前无调用方依赖 restart 语义，但本批次选择**支持 restart**（见下方方案）

## 目标

### A/B/C：3 个 scheduler cancel race（照搬已验证模式）

照搬 RoomScheduler commit `be8e7e9` 的修复模式：复用各自既有 mutex 保护 `cancel` 字段。
Stop 锁内只读引用并清空，解锁后再 `cancel()` + 等退出（防持锁等 done 死锁）。

### D：RoomScheduler 支持 restart 语义（用户指定方案）

**方案（Lead 与用户确认）**：Start 时发现已 start（`cancel != nil`），**先 stop 旧 loop 再 start 新 loop**。

取代 commit `be8e7e9` 的 Start 幂等（no-op）语义 → 改为"确保运行"。

**4 个实现关键约束（Lead 审计，engineer 必须遵守）**：

1. **restart 必须重新 `make(s.done)`** —— 旧 loop 已 `close(done)`，新 loop 需未 close 的 done；
   重新 make 天然防 double-close，**不需要 `sync.Once`**。
2. **Start 内不能递归调 `s.Stop()`** —— 会递归持锁死锁（Stop 也要 Lock mu）；必须**内联** stop 逻辑：
   读 cancel 引用 + 清空 → 解锁 → `cancel()` → `<-s.done` → 重新加锁重置 done。
3. **`Done()` 方法语义变化** —— restart 后持有旧 done 引用的等待方会立即收到信号（旧 loop 已退出）；
   合理语义，godoc 说明。
4. **Start 变成可能阻塞** —— restart 路径要等旧 loop 退出（`<-s.done`），调用方需知悉，godoc 注明。

## 子任务

- [v] 隐患 A：AutoChatScheduler Start/Stop 加锁（参考 RoomScheduler 模式 + 确认既有 mu 持锁点不死锁）
- [v] 隐患 B：OrchestrationScheduler Start/Stop + L221 赋值点加锁（**3 处 cancel 访问**都保护）
- [v] 隐患 C：WorkCycleScheduler Start/Stop 加锁（receiver 名 `wcs`）
- [v] 隐患 D：RoomScheduler Start 改 restart 语义（内联 stop + 重新 make done），取代本批次 no-op
- [v] A/B/C 各补真实 Start/Stop 并发测试（参考 scheduler_start_stop_concurrency_test.go 两阶段模式）
- [v] D 补 restart 测试（Start → Start 触发 restart → 验证旧 loop 退出 + 新 loop 启动 + 无 panic + 无泄漏）
- [v] 回归 `-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`

## 验收标准

- [v] A/B/C 三个 scheduler 的 cancel 字段并发访问无 data race
- [v] D RoomScheduler restart 不触发 double-close panic，旧/新 loop 生命周期正确
- [v] `-race -count=3 ./internal/engine/` 零 WARNING
- [v] `go test ./...` 通过
- [v] 测试有效性验证：去锁/去 restart 逻辑后 race detector 或 panic 能抓到（防假绿）

## 实施记录（2026-07-05 engineer）

### A. AutoChatScheduler cancel/subs race

- 文件：`internal/engine/auto_chat_scheduler.go`
- 复用既有 `s.mu`（同时保护 turnCount / episodicCounters / monologues / workingMems）。
- Start（L154-）：持锁检查 cancel!=nil（幂等 no-op）→ WithCancel 赋值 → subs append 全部在锁内 → Unlock → `go silenceMonitor` 在锁外启动（缩短临界区）。
- Stop（L196-）：持锁 snapshot cancel + subs + turnCount（顺手修复 stop 日志中 `s.turnCount` 裸读 race）→ Unlock → 锁外 cancel() + Unsubscribe（EventBus 自己的锁不与 s.mu 嵌套）。
- 语义变化：Start 由"无条件裸写 cancel"改为"幂等 no-op"（与 RoomScheduler 对齐）。无调用方依赖同实例重复 Start（`Engine.StartAutoChat` 每次新建实例）。
- 死锁结论：s.mu 现有持锁路径（TurnCount/onMessage/onTopicShift/onAgentJoined/getMonologue/getWorkingMemory/incEpisodicCounter）均不调 Start/Stop，加锁后无反向抢锁死锁；Stop 不等 done（AutoChatScheduler 无 close done 路径，silenceMonitor 仅靠 ctx cancel 退出）。

### B. OrchestrationScheduler cancel race（3 处赋值点收敛）

- 文件：`internal/engine/orchestration_scheduler.go`
- 复用既有 `s.mu`（与 lastUserMsgMu、doneOnce 三锁独立）。
- 关键改造：把原本散落在两处的 cancel 裸写——`startCentralLoop` 的 `s.cancel = cancel`（旧 L221）和 `startEventFanout` 的 `ctx, s.cancel = context.WithCancel`（旧 L548）——**全部收敛到 Start 入口**，由 Start 持锁一次性赋值，然后把已 cancel-ified 的 ctx 传给两个 helper。这样 3 处 cancel 访问（Start 写、Stop 读、helper 不再写）都在 s.mu 保护下。
- Stop 持锁只做 snapshot cancel + subs，锁外才 cancel() + Unsubscribe + coordinator.Stop + closeDoneOnce（避免 EventBus / coordinator 锁与 s.mu 嵌套）。
- 死锁结论：s.mu 现有持锁路径（TurnCount/RoundCount/updateHandoffIdle/pickNextSpeaker/centralLoop/snapshotLoopState/onMessageFanout）均不调 Start/Stop；Stop 不等 done（done 由 closeDoneOnce 关闭，loop 退出和 Stop 都通过 sync.Once 幂等 close）。

### C. WorkCycleScheduler cancel/subs race（receiver `wcs`）

- 文件：`internal/engine/work_cycle_scheduler.go`
- 复用既有 `wcs.mu`（保护 active map）。
- Start 持锁检查 cancel!=nil（幂等 no-op）→ WithCancel + subs append 在锁内 → Unlock → 锁外 `go pollLoop`。
- Stop 持锁 snapshot cancel + subs → Unlock → 锁外 Unsubscribe + cancel() + **`<-wcs.done`**（**必须在锁外**，否则 pollLoop 抢不到 mu 无法服务 select，`<-wcs.done` 永远 hang → 死锁）。
- 死锁结论：wcs.mu 现有持锁路径（ActiveCount/CanAcceptWork/SimulateActiveLoad/onTaskCompleted/selectBestAgent/executeWorkCycle）均不调 Start/Stop；Stop 等 pollLoop 退出严格在锁外，无死锁。

### D. RoomScheduler restart 语义 + startMu 串行化

- 文件：`internal/engine/scheduler.go`
- **关键偏离 brief 参考写法**：在 s.mu 之外新增独立 `startMu sync.Mutex` 字段串行化 Start。原因：brief 的参考写法（仅用 s.mu）在**并发 Start+Start** 下有 race——restart 路径在 `<-s.done` 等待期间临时释放 s.mu，此时第二个 Start 可抢到锁看到 cancel==nil 走正常路径起新 loop，导致两个 loop 并行 + double-close s.done（实测：去 startMu 跑 `-race` 抓到 DATA RACE + `panic: close of closed channel`）。startMu 关闭这个窗口，让所有 Start 调用串行化，同时 s.mu 仍能在等旧 loop 退出时释放（loop 抢 mu 不死锁）。
- Start（L135-）：startMu.Lock → s.mu.Lock → 若 cancel!=nil 走 restart（持锁内读 oldCancel+清空+Unlock，锁外 oldCancel() + `<-s.done`，重新 Lock 后 `s.done = make(chan struct{})`）→ WithCancel 赋值 → Unlock → `go loop` → startMu.Unlock。
- s.done 重置时机（在等旧 loop 退出**之后**）：保证旧 loop 的 `defer close(s.done)` 读到的是它启动时的 done（Start 还没替换字段），同时并发 Stop 在 <-s.done 等到的也是旧 done（旧 loop 即将 close），不会卡在新 done 上。
- Stop（L185-）保持 brief 给定版本不变（持锁读/清 cancel → 锁外 cancel() + `<-s.done`）。startMu 不保护 Stop——并发 Stop 之间靠 snapshot cancel + 共享 done close 串行；并发 Start+Stop 靠 s.mu 协调，时序分析证明无死锁（Stop 持锁内不等 done，Start 等旧 done 时 Stop 可正常 snapshot+wait）。
- godoc 完整更新：Start 的并发安全语义、restart 语义、可能阻塞、Done() 引用变化（持有旧 done 的等待方会立即收到信号，需重新 Done() 观察新 loop）；Stop godoc 维持。

### 死锁分析一句话结论

| scheduler | 用的 mutex | Stop 等退出是否在锁外 |
|-----------|------------|----------------------|
| A AutoChatScheduler | s.mu（既有） | 不等 done（无 close done 路径） |
| B OrchestrationScheduler | s.mu（既有，+ lastUserMsgMu + doneOnce 独立） | 不等 done（doneOnce 关闭） |
| C WorkCycleScheduler | wcs.mu（既有） | `<-wcs.done` 严格在锁外 |
| D RoomScheduler | s.mu（既有） + **startMu（新加）** | `<-s.done` 严格在锁外 |

### Commit 列表

- `f0d62d0` `fix(engine): AutoChat/Orchestration/WorkCycle scheduler Start/Stop 加锁根治 cancel race`（A/B/C）
- `127b6dc` `fix(engine): RoomScheduler Start 改 restart 语义 + startMu 串行化根治 double-close`（D）

> 注：engineer 因 API 限额 429 在 commit 步骤前终止，Lead 亲自验证（build/vet/-race -count=3/全套 test 全绿）后按 engineer 既定计划完成 commit。

### 自测结果

| 命令 | 结果 |
|------|------|
| `go build ./...` | Success（exit 0） |
| `go vet ./...` | No issues（exit 0） |
| `go test ./internal/engine/ ./internal/agent/` | 729 passed |
| `go test -race -count=3 ./internal/engine/` | **1869 passed, 0 WARNING, 0 panic** |
| `go test ./...` | 1170 passed, 0 FAIL |

### 测试有效性证据（防假绿）

每个新测试都临时去掉修复跑 `-race -count=1 -run <测试名>`，确认 race detector 或 panic 能抓到：

| 测试 | 去掉的修复 | 抓到的现象 |
|------|-----------|-----------|
| `TestAutoChatScheduler_StartStopConcurrent` | Start/Stop 的 s.mu 加锁 | `WARNING: DATA RACE` @ auto_chat_scheduler.go:164 (Start 写 cancel) + L168 (subs append) |
| `TestOrchestrationScheduler_StartStopConcurrent` | Start/Stop 的 s.mu 加锁 | `WARNING: DATA RACE` × 29（cancel/subs 多处竞争） |
| `TestWorkCycleScheduler_StartStopConcurrent` | Start/Stop 的 wcs.mu 加锁 | `WARNING: DATA RACE` × 37（cancel/subs/done 多处竞争） |
| `TestRoomScheduler_RestartConcurrentStart` | startMu 字段 | `WARNING: DATA RACE` + `panic: close of closed channel`（双 loop 并行 close 同一 done） |

恢复修复后所有测试绿。`git diff` 已干净（备份在 `/tmp/*.bak`）。

### 内存/goroutine 采样

每个并发测试都用 `runtime.NumGoroutine()` + 3s 截止时间轮询，断言 Stop 后 goroutine 回到 `before+N` 之内（容差 2-5），确认无 goroutine 泄漏。`-race -count=3` 全包跑完无残留 goroutine 警告。

## 验收记录（2026-07-06 qa）

QA 独立复核 A/B/C/D 四项修复。结论：**全部通过**，验收标准 5/5 维持 [v]，status 置 done。

### A 节：必跑命令（亲自跑原始命令，不信 LSP/harness 汇总）

| 命令 | 实测结果（QA 跑） |
|------|------------------|
| `go build ./...` | Success（exit 0） |
| `go vet ./...` | No issues（exit 0） |
| `go test ./internal/engine/ ./internal/agent/` | exit 0；0 FAIL（harness 摘要 729 passed） |
| `go test -race -c ./internal/engine/` 编 tsan 二进制 + 直接跑 `-test.count=3` + grep raw stderr | **RACE_WARNINGS=0 / FATAL_MAP=0 / PANICS=0 / PASSED=1593 / FAILED=0** |
| `go test ./...` | exit 0；0 FAIL（harness 摘要 1170 passed in 13 packages） |

`-race -count=3 ./internal/engine/` 全包零 WARNING 零 panic，与 engineer 自测表（1869 passed）数字差异仅因 harness 计数口径不同（行 vs 用例），实质一致。

### B 节：反向验证（防假绿，临时去修复跑 race 二进制抓证据）

| 测试 | 临时 mutation | 抓到的现象（QA 独立复核） |
|------|--------------|---------------------------|
| `TestRoomScheduler_RestartConcurrentStart` | 注释 scheduler.go L156-157 的 `s.startMu.Lock()/defer s.startMu.Unlock()` | `WARNING: DATA RACE` @ scheduler.go:176（并发 Start 写 s.cancel）+ `panic: close of closed channel` @ scheduler.go:423（loop defer close 双 loop 并发关同一 done） |
| `TestAutoChatScheduler_StartStopConcurrent` | 注释 Start/Stop 中 5 处 `s.mu.Lock/Unlock` | `WARNING: DATA RACE × 10` + `race detected during execution of test` 测试 FAIL |

恢复后两文件 `git diff` 均为空。**重点 1（D 的 startMu 偏离）反向证据成立**：去 startMu 必然触发 DATA RACE + double-close panic，证实 startMu 是必要的、非冗余的——engineer 对 Lead brief 的反驳正确。

### C 节：实现正确性 + 死锁分析独立复核

| scheduler | Start 持锁检查 cancel 幂等 | Stop snapshot cancel 后锁外清理 | 死锁分析复核结论 |
|-----------|----------------------------|--------------------------------|------------------|
| A AutoChatScheduler | ✓（L162-194，idempotent no-op） | ✓（L203-220，turnCount 顺手 snapshot 已加锁） | s.mu 持锁路径均不调 Start/Stop；silenceMonitor 仅靠 ctx 退出无 close done 路径，Stop 不等 done ✓ |
| B OrchestrationScheduler | ✓（L172-187，idempotent no-op） | ✓（L195-214，cancel/subs snapshot，coordinator.Stop/closeDoneOnce 在锁外） | s.mu 持锁路径均不调 Start/Stop；helper（startCentralLoop/startEventFanout）**不再写 s.cancel**（3 处访问全收敛到 Start 入口）；done 由 doneOnce sync.Once 幂等 close，Stop 不等 done ✓ |
| C WorkCycleScheduler | ✓（L78-98，idempotent no-op） | ✓（L108-124，cancel/subs snapshot，Unsubscribe/cancel/`<-wcs.done` 在锁外） | wcs.mu 持锁路径均不调 Start/Stop；`<-wcs.done` **严格在锁外**（L122），pollLoop 可服务 select 退出，无死锁 ✓ |
| D RoomScheduler | ✓（L155-183，restart 路径 startMu 串行 + 内联 stop + 重置 done） | ✓（L185-203，cancel snapshot，`<-s.done` 严格在锁外） | **死锁四象限独立复核**：(1) Start+Start 靠 startMu 串行；(2) Start+Stop：Stop 持锁不等 done，Start restart 等旧 done 时 Stop 可正常 snapshot；(3) Stop+Stop：snapshot cancel + 共享 done close 串行；(4) loop 抢 s.mu：Start restart 等旧 loop 退出时 s.mu 已释放（L174 Unlock），loop 可正常工作 ✓ |

**重点 2（D restart 语义正确性）**：
- TestRoomScheduler_Restart 已验证：Start→Start 后旧 Done() 引用 close（旧 loop 干净退出），新 Done() 拿到新 channel（不 close，新 loop 运行中），cancel 非 nil。
- Start→Stop→Start 序列：Stop 后 done 已 close，再 Start 走 restart 路径时 `<-s.done` 立即返回（旧 done 已 close），重新 `make(chan struct{})` 启动新 loop。逻辑成立。
- godoc 完整：Start L135-154 说明并发安全语义、restart 语义、startMu 必要性、Done() 引用变化、可能阻塞；Stop L185-203 说明幂等与阻塞点。

**重点 3（A/B/C 死锁分析复核）**：见上表，未照抄 engineer 结论，独立 grep 各 mu 持锁点确认无 Start/Stop 反向调用、`<-done` 严格在锁外、helper 不再裸写 s.cancel。

### D 节：语义变化回归

4 个 scheduler 的生产 Start 调用方全量核对（grep engine.go）：

| scheduler | 生产调用点 | 上下文 | 是否依赖"同实例重复 Start" |
|-----------|-----------|--------|---------------------------|
| A AutoChatScheduler.Start | engine.go:1323（StartAutoConversation） | `NewAutoChatScheduler(...)` 后 Start，每次新实例 | 否 ✓ |
| B OrchestrationScheduler.Start | engine.go:1594（startOrchestration） | `NewOrchestrationScheduler(deps)` 后 Start，每次新实例 | 否 ✓ |
| C WorkCycleScheduler.Start | **无生产调用**（仅自身定义文件，未在 engine.go 中实例化） | — | 否 ✓ |
| D RoomScheduler.Start | engine.go:950（StartConversation） | `NewRoomScheduler(...)` 后 Start，每次新实例 | 否（restart 是本批次新指定语义）✓ |

A/B/C 改 idempotent no-op、D 改 restart 均无生产调用方受影响。`go test ./...` 全绿覆盖既有 scheduler_test.go / engine_*_test.go。

### E 节：同族防御扫描（重点）

QA 在 internal/engine/*.go 全量扫描各 scheduler 的 lifecycle 字段裸访问（done/subs/turnCount/lastActivity/consecutivePasses/roundCount/consecutiveNoAt/lastUserMsgID/active）：

- **A AutoChatScheduler.Stop 日志 turnCount 已正确用 snapshot 局部变量**（L209 `turnCount := s.turnCount` 持锁，L219 logCorp 用局部变量）——engineer 顺手修复完整 ✓
- **B OrchestrationScheduler.Stop 日志**用 `s.TurnCount()`/`s.RoundCount()` 持锁调用（L213）✓
- **C/D Stop 日志**不读 lifecycle 字段 ✓
- **未发现新的同族 race 隐患**。已修复的 cancel 字段加锁方案覆盖完整。

**登记一项轻微观察（不阻塞验收）**：
- OrchestrationScheduler `centralLoop` 内 L293（`s.logger.Info("central loop terminating", ..., "turns", s.turnCount)`）和 L528（`recordCentralDecision` 中 `fmt.Sprintf("orch-%s-%d", s.roomID, s.turnCount)`）裸读 turnCount。**经分析不构成跨 goroutine race**（写都在同一 centralLoop goroutine 内持锁，race detector 不报；外部 TurnCount() 持锁读与这些裸读是读-读不 race）——`-race -count=3` 全包跑零 WARNING 已证实。但风格上与 engineer 在 A 顺手修的"Stop 日志 turnCount 裸读"性质相同，建议后续批次统一改为用 `state.TurnCount`（snapshotLoopState 已返回 LoopState 含 TurnCount）。优先级低，不阻塞本批次。

### F 节：范围核对

```
$ git diff --stat f0d62d0~1 127b6dc
 internal/engine/auto_chat_scheduler.go             |  41 +++++- 
 ...heduler_start_stop_concurrency_internal_test.go | 145 ++++++++++++++++++
 internal/engine/orchestration_scheduler.go          |  52 +++++--
 ...heduler_start_stop_concurrency_internal_test.go | 149 +++++++++++++++++++++
 internal/engine/scheduler.go                        |  52 ++++++-
 .../scheduler_start_stop_concurrency_test.go        | 143 ++++++++++++++++++++
 internal/engine/work_cycle_scheduler.go             |  40 +++++-
 ...heduler_start_stop_concurrency_internal_test.go | 125 +++++++++++++++++
 8 files changed, 717 insertions(+), 30 deletions(-)
```

4 源 + 4 测试 = 8 文件，无顺手混入的无关代码 ✓。`git log --oneline -5` 顶部为 f0d62d0/127b6dc/409db64，commit 历史清晰 ✓。

### G 节：goroutine 采样断言 + D 重点压测

- 各并发测试末尾 `runtime.NumGoroutine()` 断言容差设计合理：测试内并发度 N 的场景用 `before+N` 兜底（最坏情况下 goroutine 还没回收），配合 3s 轮询等待回收；TestRoomScheduler_Restart 用更严的 `before+5`。
- **QA 自行设计的 stress 压测**（50 worker × 2s 持续反复 Start 同一 RoomScheduler 实例，每次都触发 restart 路径）实测：**64828 次 restart / 0 panic / 0 race WARNING / NumGoroutine final=4=baseline**（旧 loop 全部干净退出，goroutine 完全回收，无累积无泄漏）。这是 restart 语义最易暴露问题的场景，startMu 表现完美。

### 验收总结

| 维度 | 结论 |
|------|------|
| 代码正确性 | ✓ A/B/C 各 Start 持锁 idempotent / Stop snapshot+锁外清理；D restart 内联 stop + startMu 串行 + 重新 make done |
| 死锁分析 | ✓ 4 scheduler 死锁四象限（Start+Start / Start+Stop / Stop+Stop / loop 抢锁）独立复核无死锁 |
| 测试覆盖 | ✓ 4 新测试文件 + scheduler_start_stop_concurrency_test.go 扩展，含 idempotent / StopIdempotent / Restart / RestartConcurrentStart / stress |
| 反向证据 | ✓ startMu 去锁抓到 DATA RACE + close-of-closed panic；s.mu 去锁抓到 10× DATA RACE |
| 语义回归 | ✓ 4 scheduler 生产调用方全部每次新建实例，无依赖"同实例重复 Start" |
| 同族扫描 | ✓ 未发现新 race；登记一项 OrchestrationScheduler L293/L528 turnCount 裸读轻微观察（不阻塞） |
| 范围核对 | ✓ 4 源 + 4 测试，无混入 |

**status: done / assignee: lead**。

## 备注

- 发现于 [[20260705-roomscheduler-start-stop-race-tech-debt]] QA F 节同族扫描 + engineer 实施记录
- **P3**：均为 scheduler lifecycle 低频路径，与已修复的 RoomScheduler race 同模式
- 修复模式已验证：参考 [[20260705-roomscheduler-start-stop-race-tech-debt]] 的 `s.mu` 复用方案（commit be8e7e9）
- 与已 done 的 engine 并发批次（[[20260705-engine-schedulers-map-tech-debts]] /
  [[20260705-engine-event-scheduler-residual-race-tech-debt]]）同主题但范围独立（scheduler 自身 cancel 字段），
  单独建档
- **实施前 engineer 需确认**：A/B/C 各自既有 mutex 的持锁点，避免加锁后与既有路径死锁
  （参考上一批次 `20260705-engine-concurrency-tech-debt-fix-plan.md` 判断点 3 的死锁分析方法）
- **D 方案决策者**：用户指定 restart（先 stop 再 start），Lead 审计后确认可行并补充 4 个实现约束
