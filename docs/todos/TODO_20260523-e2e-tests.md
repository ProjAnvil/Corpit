---
id: "20260523-e2e-tests"
title: "E2E 测试套件"
status: pending
assignee: lead
priority: P2
created: "2026-05-23"
updated: "2026-05-23"
tags: [testing, quality]
depends_on: ["20260523-room-phase-auto"]
---

# E2E 测试套件

## 目标

编写端到端测试，覆盖从 init 到 agent 协作完成的完整用户流程。

## 实际现状（源码核实）

- 已实现：52 个单元测试文件，~15,000 行
- 部分实现：7 个集成测试（agent_self_test, memory_test, skill_test, workspace_test）
- 缺失：无端到端测试验证完整用户流程

## 子任务
- [ ] 设计 E2E 测试框架（基于 testing + httptest，或引入专门工具）
- [ ] 编写流程 1：init → start → 验证 Agent 加载
- [ ] 编写流程 2：创建房间 → Agent 群聊 → 验证消息传递
- [ ] 编写流程 3：创建任务 → Agent 自动协作 → 验证完成
- [ ] 覆盖三种调度器模式（Round-Robin、Event-Driven、Auto-Chat）
- [ ] 添加 `make test-e2e` 目标

## 验收标准
- [ ] `make test-e2e` 通过
- [ ] 覆盖至少 3 个核心业务流程
- [ ] 三种调度器模式各有至少 1 个 E2E 测试

## 备注

依赖 Room Phase 自动流转完成，否则任务全流程 E2E 无法验证。测试需要 mock Provider 以避免实际 AI API 调用。
