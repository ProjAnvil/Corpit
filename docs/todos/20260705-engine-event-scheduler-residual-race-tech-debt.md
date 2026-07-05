---
id: "20260705-engine-event-scheduler-residual-race-tech-debt"
title: "技术债：Engine.status 裸字段 + event_scheduler TOCTOU（残余并发隐患）"
status: review
assignee: qa
priority: P3
created: "2026-07-05"
updated: "2026-07-05"
tags: [tech-debt, concurrency, data-race, toctou, engine, event-scheduler]
depends_on: []
---

# 技术债：Engine.status 裸字段 + event_scheduler TOCTOU（残余并发隐患）

## 背景

[[20260705-runtime-currentroom-race-tech-debt]] 验收期间，corpit-qa 同族防御扫描发现
两处残余并发隐患，合并登记（均 P3，低频路径）：

### TD-A：Engine.status 裸字段读写

```go
// internal/engine/engine.go
type Engine struct {
    ...
    status EngineStatus  // line 117，裸字段
    ...
}
// line 402 (Start):  e.status = EngineStatusRunning
// line 893 (Stop):   e.status = EngineStatusStopped
// line 1058 (Status): return e.status   // HTTP handler 并发读
```

`Engine` 仅有 `schedMu sync.RWMutex`（line 109，护 schedulers），`status` 无锁。
HTTP handler 调 `Status()`（line 1057）与 `Start`/`Stop` 并发 → write-read race。

### TD-B：event_scheduler TOCTOU（逻辑竞态，非 data race）

```go
// internal/engine/event_scheduler.go:375 区域
if rt.GetStatus() == StatusThinking { ... }  // atomic 读，本身安全
...
go func() { s.invokeAgent(...) }()            // invokeAgent 内 line 480 SetStatus(Thinking)
```

`status` 已 atomic（无 data race），但 check-then-go 不原子：两 goroutine 可同时通过
idle 检查 → 同一 agent 被重复 invoke。缓解方向：在 invokeAgent 入口加 CAS
（`CompareAndSwap(idle, thinking)`）做单次占位。

## 目标

- TD-A：`Engine.status` 改 atomic（`atomic.Value` 或 `atomic.Pointer[EngineStatus]`）
- TD-B：event_scheduler invokeAgent 入口用 CAS 占位，根治重复 invoke

## 子任务

- [x] TD-A：Engine.status 改 atomic，Start/Stop/Status 同步改造
- [x] TD-B：评估 invokeAgent CAS 占位方案（需确认 Status 类型可 CAS），实施
- [x] 回归 `-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`

## 验收标准

- [x] TD-A `Engine.status` 并发安全
- [x] TD-B 重复 invoke 在并发测试下不再发生
- [x] `-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`
- [x] 非 `-race` 全套回归通过

## 实施记录（2026-07-05 engineer）

按 `docs/design/20260705-engine-concurrency-tech-debt-fix-plan.md` 实施，TD-A / TD-B 分别独立 commit：

- **TD-A** commit `fix(engine): Engine.status 改 atomic.Value 根治 data race`
  - `internal/engine/engine.go`：字段 `EngineStatus` → `atomic.Value`；`NewEngine` 删字面量 + return 前 `Store`；Start/Stop 改 `Store`；Status 改 `Load().(EngineStatus)`
  - 新增 `internal/engine/engine_status_concurrency_internal_test.go`：`TestEngine_StatusAtomic_NewEngineNoPanic` + `TestEngine_StatusConcurrent`
- **TD-B** commit `fix(agent,engine): invokeAgent 入口 CAS 占位根治 TOCTOU`
  - `internal/agent/runtime.go`：新增 `CompareAndSwapStatus(old, new) bool`
  - `internal/engine/event_scheduler.go`：`invokeAgent` CAS 占位（失败 return nil），`buildContextPrompt` 失败显式 `SetStatus(idle)` 回滚
  - 新增 `internal/engine/event_scheduler_export_test.go`（暴露 `InvokeAgentForTest`）+ `event_scheduler_cas_test.go`（Dedup + Rollback 测试）

### 自测结果

| 命令 | 结果 |
|------|------|
| `go build ./...` | exit 0 |
| `go vet ./...` | exit 0 |
| `go test ./internal/engine/ ./internal/agent/` | 全绿 |
| `go test -race -count=3 ./internal/engine/` | 全绿，DATA RACE=0，map fatal=0（268s） |
| `go test ./...` | 全绿 |

### 内存采样（响应 coordinator 追加要求）

- 4 个新测试 peak RSS ≈ 583 MB
- 既存并发测试（`TestEngine_ConcurrentSchedulerAccess` + `TestEngine_ConcurrentStopNonexistent`）peak RSS ≈ 593 MB
- 两者基线一致，新测试无额外内存开销
- `TestEventDrivenScheduler_InvokeAgentDedup` 末尾断言 `runtime.NumGoroutine()` delta < 5（无泄漏）
- mock provider 的 delay 路径响应 `ctx.Done`（可退出），`wg.Wait()` 后所有 goroutine 已退出

### 发现的新隐患（独立于本批次，登记给 lead/qa 关注）

实施隐患 1 的 `TestEngine_StopConcurrentWithStart` 期间，race detector 发现 `RoomScheduler.Start`（`scheduler.go:131` 写 `s.cancel` 无锁）与 `RoomScheduler.Stop`（`scheduler.go:137-138` 读 `s.cancel`）之间的 data race——这是 RoomScheduler 自身 Start/Stop 不并发安全的问题，非本批次 memo 范围。根因：`StartConversation` 在 `schedMu.Unlock()` 之后才调 `sched.Start(ctx)`，若此时 `Engine.Stop` snapshot 拿到该 sched 并 Stop，会触发同一 sched 实例的 Start/Stop race。本批次通过白盒测试（手工构造"已就绪"scheduler）规避，未修 RoomScheduler 自身。建议后续单独登记。

## 备注

- **优先级 P3**：均为低频路径（生命周期 / agent 调度入口），非阻断
- 发现于 [[20260705-runtime-currentroom-race-tech-debt]] QA 同族防御扫描
- 与 [[20260705-autochat-episodiccounters-map-race]] 同批扫出，优先级更低
