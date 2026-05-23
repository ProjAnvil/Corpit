---
id: "20260523-message-types"
title: "消息类型丰富化（decision/artifact 自动识别）"
status: pending
assignee: lead
priority: P1
created: "2026-05-23"
updated: "2026-05-23"
tags: [engine, mcp, frontend]
depends_on: []
---

# 消息类型丰富化（decision/artifact 自动识别）

## 目标

实现 Agent 输出中 decision/artifact 消息类型的自动识别和前端差异化渲染。

## 实际现状（源码核实）

- 已实现：`internal/engine/message_types.go` 定义了 text/task/decision/artifact/system 五种类型
- 已实现：前端 MessageBubble.vue 有类型渲染逻辑
- 缺失：Agent 实际输出只使用 text 类型，无 decision/artifact 自动识别

## 子任务
- [ ] 设计消息类型自动识别策略（规则匹配 vs LLM 辅助）
- [ ] 实现 Agent 输出后处理：识别 decision 类型（提取关键决策点和参与人）
- [ ] 实现 artifact 类型识别（关联具体产出物文件）
- [ ] 前端 decision 消息差异化渲染（决策高亮卡片）
- [ ] 前端 artifact 消息差异化渲染（产出物卡片 + 下载链接）
- [ ] 编写测试

## 验收标准
- [ ] Agent 讨论中做出的决策自动标记为 decision 类型
- [ ] 前端 decision 和 artifact 消息有区别于 text 的渲染样式
- [ ] 不影响现有 text 消息的正常显示

## 备注

设计文档 `docs/03_chatroom.md` 和 `docs/05_message_types.md` 有相关描述。
