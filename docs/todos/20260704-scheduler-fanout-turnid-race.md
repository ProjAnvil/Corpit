---
id: "20260704-scheduler-fanout-turnid-race"
title: "修复 OrchestrationScheduler.recordFanoutDecision 中 turnCount 裸读的潜在 DATA RACE"
status: pending
assignee: lead
priority: P3
created: "2026-07-04"
updated: "2026-07-04"
tags: [concurrency, data-race, scheduler, tech-debt]
depends_on: []
---

# 修复 OrchestrationScheduler.recordFanoutDecision 中 turnCount 裸读的潜在 DATA RACE

## 背景

在 [20260704-scheduler-stop-data-race.md](20260704-scheduler-stop-data-race.md) 治理过程中，
corpit-qa 做防御性 grep 扫描两个 scheduler 文件所有 `s.turnCount` / `s.roundCount` 读取点，
发现一处**未被现有测试覆盖的同族 DATA RACE 隐患**。本 ticket 专治此隐患。

## 根因（qa 防御扫描定位）

`internal/engine/orchestration_scheduler.go:672` 在 `recordFanoutDecision` 内构造 EventID：

```go
fmt.Sprintf("orch-fanout-%s-%d", s.roomID, s.turnCount)
```

**裸读 `s.turnCount` 未持 `s.mu`**。

- `recordFanoutDecision` 从 `onMessageFanout` 调用；`onMessageFanout` 由
  `go s.onMessageFanout(ctx, e)` 每 event 一个 goroutine 承载（[orchestration_scheduler.go:412](../../internal/engine/orchestration_scheduler.go#L412) 附近）。
- 多个并发 event → 多个 fanout goroutine 同时跑 `recordFanoutDecision` 裸读 `s.turnCount`，
  与 [orchestration_scheduler.go:580](../../internal/engine/orchestration_scheduler.go#L580) 持锁写 `s.turnCount++` 并发
  → **严格构成 DATA RACE**。
- 现有测试 `TestOrchConcurrent_DecisionRecordWritten` 只发单条消息、仅一个 fanout goroutine，
  未覆盖并发 event 场景，所以 `-race` 没触发。

**附带语义 bug**：不同 fanout goroutine 可能读到同一 `turnCount` 值 → 生成重复 EventID，
使 DecisionRecord 的 EventID 不唯一。

## 修复方向（给 engineer）

- 把 turn ID 作为**参数**从 `onMessageFanout` 传入 `recordFanoutDecision`，而非在 recordFanoutDecision 里裸读：
  - 在 `onMessageFanout` 持锁区（L580 附近 `s.mu.Lock()` 后）存局部 `myTurn := s.turnCount`，释放锁后再调
    `s.recordFanoutDecision(..., myTurn)`。
- 这样同时修了 race（读已持锁）和 EventID 语义（每个 fanout goroutine 用自己进锁时刻的快照值，不再裸读竞态）。
- 不要把整个 `recordFanoutDecision` 持锁（它做 DB 写，持锁会让 centralLoop/fanout 互相阻塞）——只把"取 turn 快照"那步持锁。

## 验收标准

- [ ] 新增并发 fanout 测试：连续发多条消息触发多个 `onMessageFanout` goroutine 并发，`-race` 下跑触发原 race
- [ ] 修复后 `go test -race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`
- [ ] EventID 唯一性：并发 fanout 场景下不产生重复 EventID（可加断言）
- [ ] 非 `-race` 全套回归零修改通过

## 备注

- **优先级 P3**：未被现有测试触发的潜在 race，生产并发场景下可能偶发；非阻塞。
- 关联：[20260704-scheduler-stop-data-race.md](20260704-scheduler-stop-data-race.md) 防御扫描发现（见其验收结论节）。
- 修这个同时解决 EventID 重复的语义 bug，一举两得。
