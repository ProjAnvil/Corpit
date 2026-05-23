---
id: "20260523-room-phase-auto"
title: "实现 Room Phase 自动流转"
status: pending
assignee: lead
priority: P0
created: "2026-05-23"
updated: "2026-05-23"
tags: [engine, chatroom, core]
depends_on: []
---

# 实现 Room Phase 自动流转

## 目标

实现 Room Phase（planning → execution → review）的自动流转，使 Agent 群聊能自动化推进协作流程。

## 实际现状（源码核实）

- 已实现：`internal/engine/chatroom.go` — Room 有 Phase 字段（planning/execution/review）
- 已实现：`internal/mcp/` 中 `transition_phase` MCP 工具（手动切换）
- 缺失：无自动流转逻辑（基于时间/消息数/共识达成自动推进 Phase）
- 设计文档 `docs/03_chatroom.md` 描述了自动流转规则

## 子任务
- [ ] 在 chatroom manager 或 auto_chat_scheduler 中实现 Phase 流转评估逻辑
- [ ] 规则：planning 阶段达成共识 → 自动进入 execution
- [ ] 规则：execution 阶段任务完成 → 自动进入 review
- [ ] 支持可配置的每个阶段最小/最大持续时间
- [ ] Phase 变更时通过 Event Bus 发送通知
- [ ] 编写单元测试覆盖各流转场景

## 验收标准
- [ ] Agent 群聊中 Phase 能自动从 planning → execution → review 流转
- [ ] 无需人工通过 MCP 工具手动切换
- [ ] 单元测试通过，覆盖正常流转和边界情况

## 备注

这是任务全流程自动化编排（20260523-task-orchestration）的前置依赖。设计参考 docs/03_chatroom.md。
