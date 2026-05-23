---
id: "20260523-dashboard-view"
title: "注册 DashboardView 路由并实现概览页"
status: pending
assignee: lead
priority: P1
created: "2026-05-23"
updated: "2026-05-23"
tags: [frontend, ui]
depends_on: []
---

# 注册 DashboardView 路由并实现概览页

## 目标

启用已存在但未注册的 DashboardView，让用户进入 Web UI 后能看到公司运行概览。

## 实际现状（源码核实）

- 已实现：`web/src/views/DashboardView.vue` 文件存在
- 缺失：`web/src/router/index.ts` 中未注册 Dashboard 路由
- 缺失：侧边栏导航中无 Dashboard 入口

## 子任务
- [ ] 在 Vue Router 中注册 `/dashboard` 路由
- [ ] 实现概览页内容：Agent 状态卡片、活跃房间列表、任务进度条、最近事件流
- [ ] 侧边栏添加 Dashboard 导航入口
- [ ] 设置 Dashboard 为默认首页（`/` 重定向到 `/dashboard`）

## 验收标准
- [ ] 访问 `/` 自动跳转到 Dashboard
- [ ] Dashboard 显示 Agent 状态、活跃房间、任务进度等实时数据
- [ ] 侧边栏有 Dashboard 导航入口

## 备注

DashboardView.vue 可能已有基础结构，先读取确认现有内容再决定是扩展还是重写。
