---
id: "20260705-roomscheduler-start-stop-race-tech-debt"
title: "技术债：RoomScheduler.Start/Stop 自身 data race（engine 批次实施期间发现）"
status: done
assignee: lead
priority: P3
created: "2026-07-05"
updated: "2026-07-05"
tags: [tech-debt, concurrency, data-race, roomscheduler, start-stop, engine-batch-spillover]
depends_on: []
---

# 技术债：RoomScheduler.Start/Stop 自身 data race（engine 批次实施期间发现）

## 背景

[[20260705-engine-schedulers-map-tech-debts]] 实施期间（隐患 1 的 `TestEngine_StopConcurrentWithStart`），
race detector 发现 RoomScheduler 自身的 Start/Stop 并发不安全。**非本批次引入**，是既存隐患；
本批次通过白盒测试规避（手工构造"已就绪"scheduler，不触发真实 Start/Stop），未修 RoomScheduler 自身。
独立登记，后续批次处理。

## 隐患

```go
// internal/engine/scheduler.go
// line 131 (Start): s.cancel = context.CancelFunc(...)  // 写 s.cancel，无锁
// line 137-138 (Stop): if s.cancel != nil { s.cancel(); s.cancel = nil }  // 读/写 s.cancel
```

- `Start` 写 `s.cancel` 无保护，`Stop` 读/写 `s.cancel` 无保护 → 同一 RoomScheduler 实例的 Start/Stop 并发触发 data race
- **触发路径**：`Engine.StartConversation`（[engine.go:911-921](internal/engine/engine.go#L911-L921)）在 `schedMu.Unlock()` **之后**才调 `sched.Start(ctx)`；若此时 `Engine.Stop` 已 snapshot 拿到该 sched 并在锁外 `sched.Stop()`，两者并发操作同一 sched 实例 → race
- 严重度：**低-中**（Engine.Stop 是关闭路径，正常不与 StartConversation 并发；但理论存在，race detector 已证实）

## 目标

- `RoomScheduler.Start/Stop` 对 `s.cancel` 的访问加并发保护（`sync.Mutex` 或 `atomic.Value`/`sync.Once`）
- 或重构 Start/Stop 使 cancel 的生命周期不依赖字段读写顺序（如 `context.AfterFunc` / 已 cancel 的 context 多次调用幂等）

## 子任务

- [x] 评估修复方案（mutex vs atomic.Value vs context.AfterFunc），优先不破坏现有 Start/Stop 语义
- [x] 实施修复 + 补**真实** Start/Stop 并发测试（替代当前白盒规避）
- [~] 拆除 [[20260705-engine-schedulers-map-tech-debts]] 中 `TestEngine_StopMapSnapshotRaceFree` 的白盒规避，改用真实 StartConversation 触发
- [x] 回归 `-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`

## 验收标准

- [x] RoomScheduler Start/Stop 在并发下无 data race
- [x] `-race -count=3 ./internal/engine/` 零 WARNING
- [~] 隐患 1 的 Stop+StartConversation 测试可改用真实路径（不再白盒规避）—— Lead 决策保留 engine 层白盒，scheduler 层真实路径已补；qa 复核合理（见验收记录 D）
- [x] `go test ./...` 通过

## 备注

- 发现于 [[20260705-engine-schedulers-map-tech-debts]] 实施过程，engineer 主动登记
- **P3**：既存隐患、低频触发路径（Engine.Stop 关闭时通常不再 StartConversation），非阻断
- 与 engine 并发批次同族但范围独立（RoomScheduler 自身 vs Engine 层），单独建档
- 修复后可顺带验证 [[20260705-engine-schedulers-map-tech-debts]] 的白盒测试是否能转真实路径

## 实施记录（2026-07-05 engineer）

### 方案

采用 Lead 选型：**复用既有 `s.mu sync.Mutex` 保护 `s.cancel`**。

### Commit

- `fix(engine): RoomScheduler Start/Stop 加锁根治 s.cancel data race`

### 改动文件

- `internal/engine/scheduler.go` — Start/Stop 方法加 `s.mu` 锁保护 `s.cancel`，更新 godoc 注释说明并发安全语义
- `internal/engine/scheduler_start_stop_concurrency_test.go`（新增）— 真实 Start/Stop 并发测试

### 语义变化（QA 需验）

1. **Start 幂等化**：`cancel != nil` 时 Start 为 no-op（原行为是覆盖 cancel 并再起一个 loop goroutine，属于调用方 bug 且会导致 `s.done` double-close panic）。已检查 `engine.go` 调用方：`StartConversation`（L950）和 `CancelRoom`（L1052）均不会对同一实例重复 Start，新语义不破坏现有调用方。
2. **Stop 幂等化**：`cancel == nil` 时跳过 `cancel()`，`<-s.done` 因 loop 已退出 `close(done)` 立即返回。重复 Stop 安全。与原行为基本等价。

### 自测命令结果

| 命令 | 结果 |
|------|------|
| `go build ./...` | exit 0 |
| `go vet ./...` | exit 0, No issues |
| `go test ./internal/engine/ ./internal/agent/` | 721 passed |
| `go test -race -count=3 ./internal/engine/` | 1845 passed, 0 WARNING: DATA RACE, 0 concurrent map fatal |
| `go test ./...` | 1162 passed |

### 关于白盒规避（子任务 3）

按 Lead 决策保留 `engine_stop_concurrency_test.go` 的 `newReadyRoomScheduler` 白盒 helper，不拆除。该测试聚焦 Engine 层 4-map snapshot+clear 修复，与 RoomScheduler Start/Stop race 是两个不同层面的隐患。RoomScheduler 层的并发安全由本次新建的 `scheduler_start_stop_concurrency_test.go` 覆盖；Engine 层端到端真实路径由既有 engine 测试组合覆盖。子任务 3 标记 `[~]`（部分完成：白盒规避保留，真实路径覆盖已由 scheduler 层测试补充）。

### 测试设计说明

`TestRoomScheduler_StartStopConcurrent` 采用两阶段设计（阶段 1 并发 Start，阶段 2 并发 Stop），阶段间有 happens-before 边界。原因：RoomScheduler 的 `s.done` 是一次性初始化的 channel（`NewRoomScheduler` 中 `make`），loop 退出时 `close(done)`。Start→Stop→Start 序列会导致第二个 loop 的 `defer close(s.done)` double-close panic —— 这是 RoomScheduler 既存设计限制，不在本任务修复范围。两阶段方案在每阶段内均有 N=20 goroutine 并发操作 `s.cancel`，race detector 能有效检测无锁时的 DATA RACE。

## 验收记录（2026-07-05 qa）

### A. 必跑命令（亲自跑原始命令）

为绕过 harness 汇总（项目铁律：信原始命令，不信汇总），用 `go test -race -c` 编出带 tsan 的二进制 `/tmp/engine_race_test`（`nm | grep __tsan` 命中 292 项，证实 race runtime 已链入），再直接跑该二进制拿原始 stderr。

| 命令 | 结果 |
|------|------|
| `go build ./...` | exit 0 |
| `go vet ./...` | exit 0, No issues |
| `go test ./internal/engine/ ./internal/agent/` | exit 0, 721 passed (engine=615, agent=106) |
| `go test -race -count=3 ./internal/engine/` | exit 0, 1845 passed（615×3）, stderr 0 `WARNING: DATA RACE`, 0 `fatal error: concurrent map iteration and map write` —— 通过二进制 raw 输出 `grep -E "WARNING: DATA RACE\|fatal error: concurrent map"` 0 行 |
| `go test ./...` | exit 0, 1162 passed in 13 packages, 0 FAIL |

### B. 数据竞争专项

- [x] `-race -count=3 ./internal/engine/` 输出零 `WARNING: DATA RACE`（grep raw log 确认）
- [x] 输出零 `fatal error: concurrent map iteration and map write`
- [x] `TestRoomScheduler_StartStopConcurrent` 在 -race 下通过，N=20 goroutine 同实例并发 Start（阶段 1 写-写竞争）+ 并发 Stop（阶段 2 读-写竞争），race detector 在无锁时会报（见 E 节反向验证）

### C. 实现正确性（scheduler.go:129-165）

- [x] Start：`s.mu.Lock()` → `if s.cancel != nil { Unlock; return }` → `ctx, s.cancel = context.WithCancel(ctx)` → `Unlock` → `go s.loop(ctx)`，幂等语义正确
- [x] Stop：`Lock` → 读 cancel 引用 + 清空 → `Unlock` → `cancel()` → `<-s.done`，持锁内不 `<-done`（否则 loop 抢 mu 死锁），实现正确
- [x] godoc 在 Start/Stop 上方均注明「concurrency-safe and idempotent」并解释防死锁理由（锁外等 done）

### D. 语义变化回归（防破坏调用方）

grep 全仓库 `RoomScheduler` `.Start(`/`.Stop(` 调用方（注意区分 EventDrivenScheduler/AutoChatScheduler/OrchestrationScheduler，签名独立不在本范围）：

- 生产代码仅 1 处直接调 `RoomScheduler.Start`：`engine.go:950` `StartConversation` —— 每次都 `NewRoomScheduler` 创建新实例后 Start，**不会**对同一实例重复 Start
- 生产代码仅 1 处直接调 `RoomScheduler.Stop`：`engine.go:985` `StopConversation` —— 单次调用，幂等化无影响
- engine.go:989/993/997 是 ed/ac/orch 三类**独立** scheduler 类型，不在本任务范围
- 既有 `scheduler_test.go` / `engine_group_chat_test.go` 等回归测试无失败

**幂等化语义变化对调用方零影响**。

### 子任务 3 `[~]`（白盒规避保留）—— qa 表态

engineer 引用 Lead 决策：保留 `engine_stop_concurrency_test.go` 中 `newReadyRoomScheduler` 白盒 helper，因为该测试聚焦 **Engine 层 4-map snapshot+clear** 修复（`Engine.schedMu` 保护 `e.schedulers` 等 4 个 map），与 RoomScheduler 自身的 `s.cancel` race 是**不同层面**的隐患。RoomScheduler 层的真实并发已由本次新建的 `scheduler_start_stop_concurrency_test.go` 覆盖。

**qa 复核：决策合理**。Engine 层端到端测试若改走真实 `StartConversation` 触发，会同时验证 Engine.map race 和 RoomScheduler.Start/Stop race 两层问题，违背测试单一关注点原则；分两层测试更清晰。子任务 3 维持 `[~]` 状态。

### E. 测试有效性（防"假绿"）

- [x] 临时把 `scheduler.go` Start/Stop 的 4 行 `s.mu.Lock/Unlock` 注释掉，重跑 `-race -count=1 -run TestRoomScheduler_StartStopConcurrent`：
  - exit 1，**race detector 报 4 条** `WARNING: DATA RACE`，定位到 `scheduler.go:138/141`（Start 读/写 `s.cancel`）+ `scheduler.go:156/157`（Stop 读/写 `s.cancel`）—— 证明测试**真能抓到 race**，非空转
  - raw log（`~/Library/Application Support/rtk/tee/1783245743_go_test.log`）含 `Read at 0x... by goroutine` + `Write at 0x... by goroutine` 完整 race 报告
- [x] 恢复锁后重跑同一测试：1 passed, exit 0
- [x] 恢复后 `git diff internal/engine/scheduler.go` 干净（工作区仅余两份前批次遗留 modified todo 文件，非本次引入）
- [x] 测试用例覆盖：阶段 1 并发 Start（N=20，写-写竞争）+ 阶段 2 并发 Stop（N=20，读-写竞争），两阶段 happens-before 边界清晰

### F. 同族防御扫描（**有发现，登记给 Lead**）

grep `internal/engine/*.go` 中其他 scheduler 的 Start/Stop 实现，发现 **3 个同族 race**（与 RoomScheduler 修复前同模式：`s.cancel` 裸字段读写无锁）：

| 文件 | 行号 | 隐患 |
|------|------|------|
| `auto_chat_scheduler.go` | L156（Start 写 `s.cancel`）/ L184-185（Stop 读 `s.cancel`）| 同模式 race，**未登记** |
| `orchestration_scheduler.go` | L221（写）/ L548（Start 写）/ L175-176（Stop 读）| 同模式 race，**未登记** |
| `work_cycle_scheduler.go` | L73（Start 写 `wcs.cancel`）/ L93-94（Stop 读 `wcs.cancel`）| 同模式 race，**未登记** |

已存 tech-debt 覆盖情况：
- `20260705-engine-event-scheduler-residual-race-tech-debt.md`（event_scheduler.cancel，已 done）—— 同模式已修
- `20260705-autochat-episodiccounters-map-race.md`（auto_chat 的 episodicCounters map，非 cancel 字段）
- `20260704-scheduler-stop-data-race.md`（turnCount/roundCount，非 cancel 字段）

**建议 Lead 为 auto_chat/orchestration/work_cycle 三个 scheduler 的 cancel 字段 race 单独建档**（同族批量修复）。本批次不强制修。

### G. 范围核对

- [x] `git diff --stat HEAD~1 HEAD`：仅 `scheduler.go`(+27/-3) + `scheduler_start_stop_concurrency_test.go`(新增 166 行) + todo 文档(+96)，3 文件，无顺手混入的无关改动
- [x] 工作区状态：本次验收未引入意外改动（两份前批次遗留 modified todo 文件 `20260705-engine-event-scheduler-residual-race-tech-debt.md` / `20260705-engine-schedulers-map-tech-debts.md` 属正常遗留）

### H. goroutine / 内存采样

- [x] `scheduler_start_stop_concurrency_test.go:71` 取 `runtime.NumGoroutine()` 基线，L119-125 在 3s 内轮询直至 ≤ baseline+2，L126-127 `require.LessOrEqual(t, runtime.NumGoroutine(), before+N, "goroutine leak detected after concurrent Start/Stop")` —— loop goroutine 正常退出无泄漏。每轮 `-count=3` 均通过该断言。

### 验收结论

**通过**。所有验收标准达标。子任务 3 的 Lead 决策（白盒规避保留）经复核合理。同族扫描发现 3 个相邻 scheduler 的同模式 race（见 F 节），建议 Lead 后续建档跟进，本批次不阻断。
