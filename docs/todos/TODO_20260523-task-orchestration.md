---
id: "20260523-task-orchestration"
title: "实现任务全流程自动化编排"
status: pending
assignee: lead
priority: P1
created: "2026-05-23"
updated: "2026-05-23"
tags: [engine, task, core]
depends_on: ["20260523-room-phase-auto"]
---

# 实现任务全流程自动化编排

## 目标

实现从"人类下达任务"到"Agent 协作完成"的端到端自动化编排链路。

## 实际现状（源码核实）

- 已实现：`internal/engine/task.go` + `task_tools.go`（~400 行）— 任务 CRUD、子任务、状态流转
- 已实现：`internal/agent/runtime.go` 中 WorkOnTask 方法（470 行）
- 已实现：MCP 工具 create_task/update_task_status/assign_task/list_my_tasks
- 缺失：无端到端自动化编排——需要人工逐步触发

## 子任务
- [ ] 设计 TaskOrchestrator 模块
- [ ] 实现：接收高层任务 → 自动创建聊天室
- [ ] 实现：CEO 自动拆解任务为子任务
- [ ] 实现：VP 自动组建团队（邀请相关 Agent）
- [ ] 实现：Agent 讨论后自动分配子任务
- [ ] 实现：独立执行阶段 → 汇报阶段自动衔接
- [ ] 通过 Engine 事件总线串联各步骤
- [ ] 提供人类介入点（审批/修改决策）
- [ ] 编写集成测试

## 验收标准
- [ ] 通过 API 创建一个任务后，Agent 能自动完成从拆解到执行的全流程
- [ ] 人类可在关键节点介入审批
- [ ] 集成测试通过

## 备注

依赖 Room Phase 自动流转（20260523-room-phase-auto）完成后才能实现完整链路。
