---
id: "20260523-audit-ui"
title: "Web UI 审计日志查看页面"
status: pending
assignee: lead
priority: P2
created: "2026-05-23"
updated: "2026-05-23"
tags: [frontend, ui]
depends_on: []
---

# Web UI 审计日志查看页面

## 目标

在前端添加审计日志查看页面，让用户能在 Web UI 中查看和筛选系统审计日志。

## 实际现状（源码核实）

- 已实现：`internal/engine/audit.go` — 审计日志记录
- 已实现：HTTP API `/api/corps/{id}/audit` 审计查询接口
- 缺失：前端无审计日志查看页面

## 子任务
- [ ] 创建 AuditLogView.vue
- [ ] 实现审计日志列表展示（时间、Agent、事件类型、详情）
- [ ] 实现时间范围筛选
- [ ] 实现事件类型过滤
- [ ] 实现 Agent 过滤
- [ ] 侧边栏添加审计日志入口
- [ ] Vue Router 注册路由

## 验收标准
- [ ] Web UI 能查看审计日志列表
- [ ] 筛选和过滤功能正常
- [ ] 数据与 API 返回一致

## 备注

API 已就绪，只需前端对接。
