---
id: "20260704-scheduler-stop-data-race"
title: "修复 Scheduler.Stop() 中 turnCount/roundCount 的 DATA RACE（日志裸读未持锁）"
status: done
assignee: lead
priority: P2
created: "2026-07-04"
updated: "2026-07-04"
tags: [concurrency, data-race, scheduler, tech-debt]
depends_on: []
---

# 修复 Scheduler.Stop() 中 turnCount/roundCount 的 DATA RACE

## 背景

在 baseline flaky 治理（[20260704-baseline-flaky-tests.md](20260704-baseline-flaky-tests.md)）过程中，
corpit-qa 用 `go test -race` 发现 4 个 scheduler 测试在 `-race` 下**确定性失败**（非 flaky）。
engineer 初判为「panic + close(s.done) 二次关闭」，**经 qa 复现纠正**：实际是 `WARNING: DATA RACE`，
根因是 Stop() 停止日志**裸读** `s.turnCount` / `s.roundCount` 未持 `s.mu`，与并发写竞争。

## 症状

```
go test -race -count=1 -run 'TestEventDrivenScheduler|TestOrchHandoff_StopClosesDone' ./internal/engine/
```

4 个测试 100% 失败（连续 3 次复现，确定性）：
- `TestEventDrivenScheduler_TaskAssigned_InExecution`
- `TestEventDrivenScheduler_PhaseChanged_ToExecution_TriggersAgents`
- `TestEventDrivenScheduler_DependencyResolved`
- `TestOrchHandoff_StopClosesDone`

不加 `-race` 全绿。

## 根因（qa 准确诊断）

race trace 指向两条 Read/Write 对：

| 位置 | 操作 | 是否持 `s.mu` |
|------|------|--------------|
| `internal/engine/event_scheduler.go:142` | Stop() 日志 `s.logCorp(..., "turns", s.turnCount)` **读** turnCount | ❌ 未持锁 |
| `internal/engine/event_scheduler.go:280` | `onAgentWorkDone` 内 `s.turnCount++` **写** | ✅ 持锁 |
| `internal/engine/orchestration_scheduler.go:186` | Stop() 日志 `logger.Info(..., "turns", s.turnCount, "rounds", s.roundCount)` **读** | ❌ 未持锁 |
| `internal/engine/orchestration_scheduler.go:291/301` | centralLoop 内 `s.turnCount++` / `s.roundCount++` **写** | ✅ 持锁 |

**不是 close(s.done) 二次关闭**——`close(s.done)` 在当前测试/生产路径都只调一次。
（OrchestrationScheduler 已有 `sync.Once` 保护 done；EventDrivenScheduler 没有，是潜在 footgun 但当前不触发。）

## 影响评估

- **生产影响有限**：Stop() 与 agent 工作 goroutine 并发时读到撕裂数值仅用于日志，不 crash、不破坏数据。
- **真实代价**：阻塞 CI 启用 `-race`——启用即 4 个测试红，无法把 `-race` 纳入常规回归。

## 修复方向（给 engineer）

- 在 Stop() 的停止日志读取 `turnCount`/`roundCount` 前加锁：
  - 方案 A：用现成的加锁访问器（如已有 `TurnCount()` 则直接用；没有就加）
  - 方案 B：`s.mu.Lock(); tc := s.turnCount; rc := s.roundCount; s.mu.Unlock()` 后再打日志
- 顺手补防御：给 `EventDrivenScheduler.done` 的 close 加 `sync.Once`，对齐 `OrchestrationScheduler`，
  防御未来 double-Stop。
- 不要把加锁范围扩大到整个 Stop()（Stop 还要做 cancel/drain，避免持锁等 goroutine 造成死锁）。

## 验收标准

- [x] `go test -race -count=1 -run 'TestEventDrivenScheduler|TestOrchHandoff_StopClosesDone' ./internal/engine/` 全绿
- [x] `go test -race ./internal/engine/...` 零 `WARNING: DATA RACE`
- [x] 现有非 `-race` 全套回归零修改通过
- [x] EventDrivenScheduler.done 的 close 加了 `sync.Once` 防御

## 备注

- **优先级 P2**：非阻塞生产，但建议在启用 `-race` CI 前治理。
- engineer 在 flaky 治理时初判为 panic/double-close，被 qa 纠正——本 todo 沿用 qa 的准确根因。
- 关联：flaky 治理验收报告（[20260704-baseline-flaky-tests.md](20260704-baseline-flaky-tests.md) 验收结论节）。

## 验收结论（Lead 2026-07-04 关闭）

**修复落地**：
- EventDrivenScheduler：结构体加 `doneOnce sync.Once`，Stop() 的 `close(s.done)` → 新增 `closeDoneOnce()`
  （对齐 OrchestrationScheduler，防御 double-Stop）；停止日志裸读 → `TurnCount()`。
- OrchestrationScheduler：停止日志两个裸读 → `TurnCount()` + 新增对称 `RoundCount()` 加锁访问器。
- 红线守住：Stop 的 cancel/unsubscribe/coordinator.Stop/drain 均不持 `s.mu`，仅访问器内部短锁读标量。

**Lead 亲自 -race 核实**（不信汇总）：4 个原失败测试全绿；全包 `WARNING: DATA RACE` 计数 = 0。

**QA 独立验收**：code review 通过；`-race` 全包 601 passed + `-count=3` 加强 180 passed 零 race；
非 race 全套 678 passed；死锁红线复核通过；todo 清单 4/4 ✅。

**防御性扫描发现（同族隐患）**：qa grep 发现 [orchestration_scheduler.go:672](../../internal/engine/orchestration_scheduler.go#L672)
`recordFanoutDecision` 内 `s.turnCount` 裸读（从 `onMessageFanout` 多 goroutine 并发调用）严格构成 DATA RACE，
仅因现有测试单消息/单 fanout goroutine 未触发。已新建 P3 follow-up
[20260704-scheduler-fanout-turnid-race.md](20260704-scheduler-fanout-turnid-race.md)（同时修 turn ID 语义不准）。
