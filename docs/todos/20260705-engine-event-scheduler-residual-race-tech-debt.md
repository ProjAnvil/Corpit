---
id: "20260705-engine-event-scheduler-residual-race-tech-debt"
title: "技术债：Engine.status 裸字段 + event_scheduler TOCTOU（残余并发隐患）"
status: pending
assignee: lead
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

- [ ] TD-A：Engine.status 改 atomic，Start/Stop/Status 同步改造
- [ ] TD-B：评估 invokeAgent CAS 占位方案（需确认 Status 类型可 CAS），实施
- [ ] 回归 `-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`

## 验收标准

- [ ] TD-A `Engine.status` 并发安全
- [ ] TD-B 重复 invoke 在并发测试下不再发生
- [ ] `-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`
- [ ] 非 `-race` 全套回归通过

## 备注

- **优先级 P3**：均为低频路径（生命周期 / agent 调度入口），非阻断
- 发现于 [[20260705-runtime-currentroom-race-tech-debt]] QA 同族防御扫描
- 与 [[20260705-autochat-episodiccounters-map-race]] 同批扫出，优先级更低
