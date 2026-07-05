---
id: "20260705-roomscheduler-start-stop-race-tech-debt"
title: "技术债：RoomScheduler.Start/Stop 自身 data race（engine 批次实施期间发现）"
status: review
assignee: qa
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
- [ ] 隐患 1 的 Stop+StartConversation 测试可改用真实路径（不再白盒规避）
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
