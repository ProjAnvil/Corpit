---
id: "20260523-work-cycle-auto"
title: "Agent 工作循环自动化（调度器驱动 WorkOnTask）"
status: done
assignee: lead
priority: P2
created: "2026-05-23"
updated: "2026-05-23"
tags: [engine, agent, core]
depends_on: ["20260523-task-orchestration"]
---

# Agent 工作循环自动化（调度器驱动 WorkOnTask）

## 目标

实现调度器自动将任务分配给空闲 Agent 并触发 WorkOnTask 工作循环。

## 实际现状（源码核实）

- 已实现：`internal/agent/runtime.go` 中 WorkOnTask 方法
- 已实现：Task 状态机（todo → in_progress → done）
- 缺失：调度器不会自动将任务分配给空闲 Agent 并触发 WorkOnTask

## 子任务
- [ ] 在调度器中实现任务分配策略（按技能匹配、负载均衡）
- [ ] 实现空闲 Agent 检测和自动任务接收
- [ ] 实现自动触发 WorkOnTask 进入工作循环
- [ ] 任务完成后自动更新状态并通知相关方
- [ ] 编写测试

## 验收标准
- [ ] 分配给 Agent 的任务能自动触发工作循环
- [ ] 任务完成后状态自动更新
- [ ] 负载均衡：不会所有任务都集中到一个 Agent

## 备注

依赖任务全流程编排（20260523-task-orchestration）完成。

2026-11-08：本 TODO 标 done 时 `WorkCycleScheduler` 在生产代码中零调用（只有测试引用）。直到 DSN_50 才真正接线为全引擎后台执行器，并修复了活跃计数双减、空闲检查先查后占竞态、成功后 agent 停在 reporting 三处缺陷。自动分派未分派任务（AutoAssign）默认关闭。
