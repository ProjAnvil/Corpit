---
id: "20260523-cross-room-context"
title: "跨聊天室上下文传递优化"
status: pending
assignee: lead
priority: P3
created: "2026-05-23"
updated: "2026-05-23"
tags: [engine, memory]
depends_on: []
---

# 跨聊天室上下文传递优化

## 目标

优化 Agent 在多个房间参与讨论时的上下文传递，避免信息孤岛。

## 实际现状（源码核实）

- 已实现：DM 工具（direct_message MCP 工具）
- 已实现：Agent 记忆系统（store/recall/search_memory）
- 缺失：Agent 切换房间时无自动关联上下文机制

## 子任务
- [ ] 设计跨房间上下文传递策略
- [ ] Agent 进入新房间时自动携带相关记忆摘要
- [ ] 实现房间间结论/决策的自动引用
- [ ] 编写测试

## 验收标准
- [ ] Agent 在 Room B 中能引用 Room A 讨论过的结论
- [ ] 上下文传递不影响单房间内的正常对话

## 备注

核心依赖已有记忆系统，主要是策略层面的设计。
