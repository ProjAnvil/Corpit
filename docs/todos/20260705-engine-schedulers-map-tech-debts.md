---
id: "20260705-engine-schedulers-map-tech-debts"
title: "技术债：engine.go 既存 map 相关隐患（QA 同族扫描发现）"
status: done
assignee: lead
priority: P3
created: "2026-07-05"
updated: "2026-07-05"
tags: [tech-debt, concurrency, map, engine, qa-scan]
depends_on: []
---

# 技术债：engine.go 既存 map 相关隐患（QA 同族扫描发现）

## 背景

[[20260705-autochat-episodiccounters-map-race]] 验收期间，corpit-qa 做 D 节同族防御扫描，
在 internal/engine/engine.go 发现 2 处既存 map 相关隐患。**非本次 race 引入**，且与
episodicCounters race 不同 struct / 不同锁 / 不同 fanout 路径，**无同构关系**。

## 隐患

### 1. Engine.Stop range-delete 未持 schedMu（理论 map race）

- 位置：[internal/engine/engine.go:874-885](internal/engine/engine.go#L874-L885)
- 现状：`for roomID, sched := range e.schedulers { delete(e.schedulers, roomID) }` 等四个 range-delete 未持 `e.schedMu`
- 风险：与 `StartConversation`（约 line 917）/ `StopConversation`（约 line 953）并发时会触发
  `fatal error: concurrent map iteration and map write`
- 严重度：**低**（关闭路径通常单线程执行，理论 race）

### 2. Engine.Schedulers 暴露内部 map 引用（死代码）

- 位置：[internal/engine/engine.go:1051-1053](internal/engine/engine.go#L1051-L1053)
- 现状：`func (e *Engine) Schedulers() map[string]Scheduler { return e.schedulers }` 直接返回内部 map
- 风险：调用方可绕过 schedMu 读写内部 map；QA 全仓 grep 无任何调用方，等同死代码
- 严重度：**极低**（无调用方）

## 目标

- 隐患 1：Stop 的 range-delete 加 schedMu 保护（或先 snapshot 再解锁后逐个 Stop）
- 隐患 2：删除 `Schedulers()`，或改为返回 snapshot（先确认确无调用方）

## 子任务

- [x] 隐患 1：Stop range-delete 加锁（需 designer 确认与 schedMu 既有持锁点不冲突 / 不死锁）
- [x] 隐患 2：删除 `Schedulers()` 或改 snapshot（grep 复核无调用方）
- [x] 回归 `-race -count=3 ./internal/engine/` 零 WARNING

## 验收标准

- [x] 两处隐患修复
- [x] `-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`
- [x] `go test ./...` 通过

## 实施记录（2026-07-05 engineer）

按 `docs/design/20260705-engine-concurrency-tech-debt-fix-plan.md` 实施，隐患 1 / 隐患 2 分别独立 commit：

- **隐患 1** commit `fix(engine): Stop range-delete 改 snapshot 持锁消除 map race`
  - `internal/engine/engine.go` `Stop()`：4 个 map 改为持 `schedMu` 锁 snapshot + clear，解锁后逐个 Stop（RoomScheduler.Stop 会 `<-done` 阻塞，不能持锁）
  - 新增 `internal/engine/engine_stop_concurrency_test.go`（白盒）：`TestEngine_StopMapSnapshotRaceFree`
  - 选型：snapshot 方案而非直接持锁 Stop，避免持锁期间 `<-done` 阻塞卡住并发 HTTP handler
- **隐患 2** commit `refactor(engine): 删除死代码 Schedulers()`
  - `internal/engine/engine.go` 删除 `Schedulers()` 方法
  - 实施前再次 `grep -rn "Schedulers()" --include="*.go" internal/ cmd/` 复核零调用方，确认死代码

### 自测结果

| 命令 | 结果 |
|------|------|
| `go build ./...` | exit 0 |
| `go vet ./...` | exit 0 |
| `go test ./internal/engine/ ./internal/agent/` | 全绿 |
| `go test -race -count=3 ./internal/engine/` | 全绿，DATA RACE=0，map fatal=0（268s） |
| `go test ./...` | 全绿 |
| `grep -rn "Schedulers()" --include="*.go"` | 零命中（方法已删） |

### 测试设计取舍（隐患 1）

不通过真实 `StartConversation` 触发 Stop 并发——因为 `StartConversation` 会调用 `RoomScheduler.Start`（`scheduler.go:131` 写 `s.cancel` 无锁），与 Stop 路径的 `s.cancel` 读构成同一 scheduler 实例的 Start/Stop race（独立隐患，登记见 TD-A/B todo）。改为白盒手工构造"已就绪"的 RoomScheduler（`done` 已 close、`cancel` 为 no-op）直接写入 map，聚焦验证 Engine 层 map snapshot 持锁修复，且无 loop goroutine 泄漏。其余 3 个 map（`edSchedulers`/`acSchedulers`/`orchSchedulers`）采用相同 snapshot 持锁模式，race 逻辑等价，不重复构造。

### 内存采样

`TestEngine_StopMapSnapshotRaceFree` 不启动真实 scheduler goroutine（手工构造的 scheduler 无 loop），无 goroutine 泄漏风险。新测试整体 peak RSS 与既存测试基线一致（~583 MB vs ~593 MB，差异在噪声范围）。

## 备注

- 发现于 [[20260705-autochat-episodiccounters-map-race]] QA D 节同族扫描
- **P3**：理论 race / 死代码，非活跃 race，可在后续批次处理
- 实施前建议 designer 快速确认 Stop 加锁方案是否与既有 schedMu 持锁点死锁
