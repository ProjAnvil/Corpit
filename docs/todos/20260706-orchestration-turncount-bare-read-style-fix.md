---
id: "20260706-orchestration-turncount-bare-read-style-fix"
title: "style fix：OrchestrationScheduler turnCount 裸读改持锁/参数传递"
status: review
assignee: qa
priority: P4
created: "2026-07-06"
updated: "2026-07-06"
tags: [tech-debt, concurrency, style, orchestration, turncount, qa-observation]
depends_on: []
---

# style fix：OrchestrationScheduler turnCount 裸读改持锁/参数传递

## 背景

[[20260705-other-schedulers-cancel-lifecycle-tech-debts]] QA 验收 E 节同族扫描登记的轻微观察。
`-race -count=3` 全包零 WARNING 证实**非跨 goroutine race**（写都在同一 centralLoop goroutine 持锁、
外部只通过 `TurnCount()` 持锁读，读-读不报），但风格上与同批次 engineer 在 AutoChatScheduler.Stop
顺手修的"日志 turnCount 裸读"性质相同，统一收尾。

## 隐患

`internal/engine/orchestration_scheduler.go`：

```go
// L291-293（centralLoop 退出日志）
state := s.snapshotLoopState()                                  // 已持锁 snapshot，state.TurnCount 可用
if stop, reason := s.termination.ShouldStop(state); stop {
    s.logger.Info("central loop terminating", ..., "turns", s.turnCount)  // ← 裸读，应改 state.TurnCount
    return
}

// L519 / L528（recordCentralDecision）
func (s *OrchestrationScheduler) recordCentralDecision(agentID, selectedBy, reason, reply string) {
    ...
    EventID: fmt.Sprintf("orch-%s-%d", s.roomID, s.turnCount),  // ← 裸读
    ...
}
```

L752-756 的注释明确说 recordCentralDecision **设计上应通过参数传 turnCount** 避免无锁读，
且保证 turn number 一致性（fanout goroutine 会 advance s.turnCount）—— 但签名漏加了参数，
L528 还是裸读 s.turnCount，是设计意图与实现不一致的遗漏。

## 修复方向（Lead 已确认）

### 1. L293：改用 `state.TurnCount`
L291 已 `state := s.snapshotLoopState()`，直接把 L293 的 `s.turnCount` 替换为 `state.TurnCount`。

### 2. L519/L528/L324：recordCentralDecision 加 turnCount 参数
- 签名加 `turnCount int` 参数：`recordCentralDecision(agentID, selectedBy, reason, reply string, turnCount int)`
- 函数体内 L528 `s.turnCount` → `turnCount`（参数）
- 唯一调用点 L324（在 L327 Lock **之前**，当前未持锁）：在调用前持锁 snapshot turnCount 传入：

```go
// Record the decision for observability. Snapshot turnCount under lock
// to avoid racing with fanout goroutines that advance s.turnCount.
s.mu.Lock()
turn := s.turnCount
s.mu.Unlock()
s.recordCentralDecision(agentID, selectedBy, reason, reply, turn)
```

**注意 turn number 语义**：recordCentralDecision 记录的是"刚完成的这一轮"的决策，turnCount 此时是
**自增前**的值（自增在 L327-328）。snapshot 传入的 `turn` 应与该语义一致——即传自增前的 s.turnCount。
engineer 实施前请读 L752-756 注释和 centralLoop L313-340 段确认 turn number 语义，确保 EventID
`orch-{roomID}-{turn}` 的唯一性/一致性不被破坏。

## 子任务

- [x] L293：`s.turnCount` → `state.TurnCount`
- [x] L519/L528/L324：recordCentralDecision 加 turnCount 参数 + 调用点持锁 snapshot 传入
- [x] grep 复核 orchestration_scheduler.go 内**所有** `s.turnCount` / `s.roundCount` 裸读，确认无其他遗漏（L213 已用 `s.TurnCount()`、L225-228 TurnCount() 方法持锁、L366/377/528 等待确认是否在持锁段内或需一并修）
- [x] 回归 `-race -count=3 ./internal/engine/` 零 WARNING
- [x] `go test ./...` 通过

## 验收标准

- [x] L293 / L528 不再裸读 s.turnCount（改 state.TurnCount / 参数）
- [x] recordCentralDecision 签名加 turnCount 参数，调用点持锁传入
- [x] grep 复核无其他 turnCount/roundCount 裸读遗漏（或确认在持锁段内）
- [x] `-race -count=3 ./internal/engine/` 零 WARNING
- [x] `go test ./...` 通过
- [x] EventID 唯一性/turn number 语义不被破坏（既有 orchestration 测试不回归）

## 备注

- 发现于 [[20260705-other-schedulers-cancel-lifecycle-tech-debts]] QA E 节同族扫描
- **P4**：非活跃 race（race detector 不报），纯风格一致性修复
- 单文件、小改动，不需 DSN
- 与已 done 的 scheduler 并发批次同主题但范围极小，单独建档便于追溯

## 实施记录（2026-07-06 engineer）

### 改动行（`internal/engine/orchestration_scheduler.go` 单文件）

1. **L293**（centralLoop 退出日志）：`"turns", s.turnCount` → `"turns", state.TurnCount`。
   上一行 L291 已 `state := s.snapshotLoopState()`，`state.TurnCount` 即持锁 snapshot 的值。
2. **L323-332**（centralLoop 决策记录段）：在调用 `recordCentralDecision` 前新增
   `s.mu.Lock() / turn := s.turnCount / s.mu.Unlock()` 三行 snapshot，并把 `turn` 作为新参数传入。
   snapshot 在"Advance counters"自增（L335 `s.turnCount++`）**之前**取值，`turn` 是 0-indexed 的
   "刚完成这一轮"的 turn number，与原裸读值完全一致。
3. **L526-537 recordCentralDecision godoc**：扩写注释，说明 turnCount 参数的来源（caller 持锁 snapshot）、
   语义（pre-increment、0-indexed）、为何要与 recordFanoutDecision 的 turnID 参数保持同款风格。
4. **L537 签名**：`recordCentralDecision(agentID, selectedBy, reason, reply string)` →
   `recordCentralDecision(agentID, selectedBy, reason, reply string, turnCount int)`。
5. **L546 函数体**：`fmt.Sprintf("orch-%s-%d", s.roomID, s.turnCount)` →
   `fmt.Sprintf("orch-%s-%d", s.roomID, turnCount)`。

### turn number 语义处理结论

- `recordCentralDecision` 唯一调用点在 centralLoop L313-332 段（reply 已生成之后、计数自增之前）。
- 原 L528 裸读 `s.turnCount` 此时是**自增前**的值，即"刚完成的这一轮"的 0-indexed 序号。
- 新增 snapshot `turn := s.turnCount` 也在自增前取值，**值与原裸读完全相同**——EventID
  `orch-{roomID}-{turn}` 的格式、唯一性、单调性均不被破坏。
- 既有 orchestration 测试（`orchestration_scheduler_test.go` L930-1016）仅断言 fanout 路径的
  `orch-fanout-<room>-<turn>` 格式，未涉及 central 路径的 EventID，回归零风险。
- centralLoop 是单 goroutine 顺序执行，turnCount 写都在该 goroutine 持锁段内；本修复纯风格统一：
  让 turnCount 的所有读访问都走"持锁"或"snapshot 参数"两条纪律路径，与 recordFanoutDecision
  / TurnCount() / snapshotLoopState() 保持一致。

### grep 复核结论（子任务 3）

`grep -n "s\.turnCount\|s\.roundCount" orchestration_scheduler.go` 复核全部 21 处命中：

| 行 | 上下文 | 持锁状态 |
|---|---|---|
| L228/235 | `TurnCount()` / `RoundCount()` 方法 return | 持锁 ✓ |
| L293 | centralLoop 退出日志 | **已修** → `state.TurnCount` |
| L330 | 新增 snapshot `turn := s.turnCount` | 持锁 ✓（新增） |
| L336/342/343/346 | centralLoop 自增计数段 | 持锁 ✓（L335-348 Lock 块） |
| L374 | pickNextSpeaker sequential `idx := s.turnCount % len(order)` | 持锁 ✓（L373-375 Lock 块） |
| L385 | pickNextSpeaker handoff `idx := s.turnCount % len(members)` | 持锁 ✓（L384-386 Lock 块） |
| L546 | recordCentralDecision EventID | **已修** → 参数 `turnCount` |
| L565/567 | snapshotLoopState 组装 LoopState | 持锁 ✓（L559-560 Lock 块） |
| L668/673/674 | onMessageFanout 持锁段 | 持锁 ✓（L667-675 Lock 块） |
| L325/530/661-662/770-774 | 均为注释文字，非代码读 | n/a |

**结论：除已修复的 L293 / L546 外，无其他锁外裸读遗漏。**

### 自测结果（亲自跑，记录 exit code）

| 命令 | exit code | 结果 |
|---|---|---|
| `go build ./...` | 0 | Success |
| `go vet ./...` | 0 | No issues found |
| `go test ./internal/engine/` | 0 | 623 passed in 1 package |
| `go test -race -count=3 ./internal/engine/` | 0 | 1869 passed, **零 WARNING**（DATA RACE count = 0） |
| `go test ./...` | 0 | 1170 passed in 13 packages |
| `gofmt -l orchestration_scheduler.go` | 0 | （无输出，已格式化） |

回滚无影响；既有 orchestration 测试全绿，central/fanout 两路 EventID 均无回归。
