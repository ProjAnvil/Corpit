---
id: "20260705-autochat-episodiccounters-map-race"
title: "技术债：auto_chat_scheduler.episodicCounters 裸 map 并发写 race"
status: done
assignee: lead
priority: P2
created: "2026-07-05"
updated: "2026-07-05"
tags: [tech-debt, concurrency, data-race, map, auto-chat-scheduler]
depends_on: []
---

# 技术债：auto_chat_scheduler.episodicCounters 裸 map 并发写 race

## 背景

[[20260705-runtime-currentroom-race-tech-debt]] 验收期间，corpit-qa 做同族防御扫描发现：
`AutoChatScheduler.episodicCounters` 是 `map[string]int` 裸字段，无并发保护。

`onMessage`（auto_chat_scheduler.go:161 `go s.onMessage`）每条消息开新 goroutine，
其内 reply 路径（line 464 / 527 / 626 三处 `postReplyMemoryUpdate` 调用）会触发：

```go
// internal/engine/auto_chat_scheduler.go:643-645
s.episodicCounters[agentID]++
if s.episodicCounters[agentID] >= 20 {
    s.episodicCounters[agentID] = 0
}
```

Go map 即便不同 key 也**非并发安全**，并发读写会触发 `fatal error: concurrent map writes`
或 race detector 报警。触发条件：

- 同一 agent 连续两条消息触发 reply 路径
- 或两事件各 fanout evaluateAgent 撞同一 agent

与已修的 [[20260705-runtime-currentroom-race-tech-debt]] 修复前**完全同构**
（"并发路径写裸字段无同步"）。**注意**：现有 `-race -count=3` 测试场景未触发此 race
（消息间隔不够近），属于"测试盲区里的真实 race"，需主动加固。

## 目标

给 `episodicCounters` 加并发保护，根治裸 map 写。

## 子任务

- [v] 评估方案：`sync.Map`（无锁，但 int 装箱为 any）vs 在既有 `s.mu` 下访问 map（需确认 mu 作用域与持锁粒度）—— designer 给倾向
- [v] 实施：map 访问全部加保护（line 643-645 是主要写点；确认是否有其他读写点）
- [v] 补一个能稳定触发并发的测试（密集连续消息 / 多事件撞同一 agent），让 `-race` 能抓到
- [v] 回归 `-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`

## 验收标准

- [v] `episodicCounters` 并发安全（读路径 + 写路径）
- [v] 新增并发测试在 `-race` 下能稳定通过（即原 race 已被修复）
- [v] `-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`
- [v] 非 `-race` 全套回归通过

## 备注

- **优先级 P2**：真实 data race，与 CurrentRoom 修复前同构；测试盲区使其更隐蔽，生产并发场景下偶发 fatal
- 发现于 [[20260705-runtime-currentroom-race-tech-debt]] QA 同族防御扫描
- 实施前建议 lead 复核：`s.mu` 是否已在 auto_chat_scheduler 内存在、其持锁粒度是否适合保护此 map（若适合，方案 B 最省事）

## 验收结论（2026-07-05）

- **方案**：B（复用 `s.mu`）+ 抽 `incEpisodicCounter` helper——锁内完成 incr/read/reset 三步（整体原子），锁外启动 Distill goroutine（避免持锁启 goroutine）
- **先红后绿实证（qa 用 stash）**：修复前 `-race -count=5` 触发 6 个 WARNING（栈帧精确指 [auto_chat_scheduler.go:643](internal/engine/auto_chat_scheduler.go#L643)，调用链 onMessage.func1:274 → evaluateAgent:464 → postReplyMemoryUpdate:643）；修复后 0 WARNING
- **Lead 亲跑终审**：`go test -race -count=3 ./internal/engine/` exit 0，WARNING 计数 0，fatal map 计数 0，1824 passed
- QA 同族扫描另发现 engine.go 2 处既存 map 隐患（不同 struct / 不同 fanout，非同构），登记 [[20260705-engine-schedulers-map-tech-debts]]
