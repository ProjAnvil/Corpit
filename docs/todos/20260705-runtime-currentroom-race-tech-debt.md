---
id: "20260705-runtime-currentroom-race-tech-debt"
title: "技术债：agent.Runtime.CurrentRoom 裸字段并发写根治（多 scheduler 同族 race）"
status: pending
assignee: lead
priority: P3
created: "2026-07-05"
updated: "2026-07-05"
tags: [tech-debt, concurrency, data-race, runtime, scheduler]
depends_on: []
---

# 技术债：agent.Runtime.CurrentRoom 裸字段并发写根治（多 scheduler 同族 race）

## 背景

[[20260704-scheduler-fanout-turnid-race]] 验收期间，corpit-qa 做防御性同族扫描发现：
`agent.Runtime.CurrentRoom` 是裸 string 字段，`rt.WithCurrentRoom(roomID)` 直接赋值无锁。
orchestration_scheduler 已在本次通过 "pre-fanout 单次赋值 + 移除 per-call 写" 绕开
（修复在 `orchestration_scheduler.go` 内，未越界到 `agent/runtime.go`），但**根因未根治**。
QA 扫描 5 个 scheduler，其余并发路径仍存在同族 race 暴露面：

| 文件 | 并发路径 | 风险 |
|------|---------|------|
| `internal/engine/event_scheduler.go:480` (invokeAgent) | per-member fanout goroutine + StatusThinking check-then-set 非原子 | **中等** |
| `internal/engine/auto_chat_scheduler.go:657/689/717` | per-event goroutine + evaluateAgents per-member goroutine | **中等偏高** |
| `internal/engine/scheduler.go:385` / `internal/engine/onboarding.go:242` | 单 goroutine 顺序 | 低 |

并发消息事件下，两个 goroutine 可能对同一 agent Runtime 同时调 `WithCurrentRoom`
→ write-write / write-read race，与已修的 orchestration_scheduler 修复前**同构**。

## 目标

在 `internal/agent/runtime.go` 给 `CurrentRoom` 加并发保护（`sync.RWMutex` 或 `atomic.Value`），
根治裸字段写，使所有 scheduler 的 `WithCurrentRoom` 调用天然安全。

## 子任务

- [ ] 评估根治方案：`sync.RWMutex`（读多写少、兼容性好）vs `atomic.Value`（无锁但 interface 装箱）—— designer 给倾向
- [ ] `agent/runtime.go`：CurrentRoom 字段加锁或改 atomic，`WithCurrentRoom` + 所有读路径同步改造
- [ ] 回归三个并发 scheduler（orchestration / event / auto_chat）`-race -count=3`
- [ ] 评估能否回滚 orchestration_scheduler 的 `pinRoomContextOnMembers` 绕开（根治后可能不再需要）

## 验收标准

- [ ] `agent/runtime.go` CurrentRoom 并发安全（读路径 + 写路径）
- [ ] 三个并发 scheduler（orchestration / event / auto_chat）`-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`
- [ ] 非 `-race` 全套回归通过

## 备注

- **优先级 P3**：生产并发场景偶发，非阻断；现有绕开已保护 orchestration 路径
- 发现于 [[20260704-scheduler-fanout-turnid-race]] QA 防御性同族扫描
- 涉及 `agent.Runtime` 公共结构改动 + 跨 5 个 scheduler 读路径，**实施前建议评估是否需要 DSN**（接口/字段变更，向后兼容风险）—— 实施时由 lead 判断
