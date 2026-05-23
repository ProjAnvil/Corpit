---
id: "20260523-perf-monitor"
title: "性能监控面板（Provider 响应时间、Agent 利用率）"
status: pending
assignee: lead
priority: P3
created: "2026-05-23"
updated: "2026-05-23"
tags: [frontend, monitoring]
depends_on: []
---

# 性能监控面板（Provider 响应时间、Agent 利用率）

## 目标

在 Web UI 中添加运行时性能监控面板，展示 Provider 和 Agent 的运行指标。

## 实际现状（源码核实）

- 已实现：`internal/provider/health.go` — Provider 健康检查
- 已实现：`internal/provider/middleware.go` — 请求日志
- 缺失：无运行时性能指标收集和可视化

## 子任务
- [ ] 设计指标收集模型（Provider 响应时间、Token 用量、错误率、Agent 利用率、任务吞吐量）
- [ ] 后端实现指标收集和聚合 API
- [ ] 前端实现监控面板组件（图表、趋势线）
- [ ] 集成到 Dashboard 或独立页面

## 验收标准
- [ ] Dashboard 或独立页面能看到 Provider 响应时间趋势
- [ ] 能看到各 Agent 的利用率
- [ ] 数据实时更新

## 备注

可考虑使用轻量级方案（如 Go runtime metrics + 简单聚合），避免引入重型监控依赖。
