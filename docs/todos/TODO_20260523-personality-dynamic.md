---
id: "20260523-personality-dynamic"
title: "Agent 性格系统增强（基于记忆动态调整）"
status: pending
assignee: lead
priority: P3
created: "2026-05-23"
updated: "2026-05-23"
tags: [agent, memory]
depends_on: []
---

# Agent 性格系统增强（基于记忆动态调整）

## 目标

实现基于记忆和交互历史的 Agent 性格动态调整，使社交行为更真实。

## 实际现状（源码核实）

- 已实现：`internal/agent/profile.go`（79 行）— 静态角色和性格配置
- 已实现：`internal/engine/social_graph.go`（124 行）— 社交图谱
- 缺失：性格不会随交互历史动态变化

## 子任务
- [ ] 设计性格参数动态调整模型（信任度、亲密度、合作偏好）
- [ ] 基于记忆和社交图谱计算性格偏移量
- [ ] 将性格变化反映在 system prompt 中
- [ ] 编写测试

## 验收标准
- [ ] Agent 互动历史能影响后续对话的语气和协作倾向
- [ ] 多次合作的 Agent 表现出更高的信任度
- [ ] 性格变化渐进且可追溯

## 备注

社交图谱已有基础数据，主要是将图谱状态映射到行为参数。
