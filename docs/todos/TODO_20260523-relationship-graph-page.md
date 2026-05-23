---
id: "20260523-relationship-graph-page"
title: "实现员工关系图谱页面"
status: review
assignee: qa
priority: P1
created: "2026-05-23"
updated: "2026-05-23"
tags: [frontend, backend, visualization]
depends_on: []
design_doc: "docs/design/DSN_21_relationship_graph_page.md"
---

# 实现员工关系图谱页面

## 目标

新建 `/relationships` 页面，以力导向图可视化 Agent 之间的社交关系网络，支持节点/边交互、类型过滤和时间筛选。

## DSN 落回分析

- **依赖表**: `social_edges` + `agents` — 字段覆盖度 100%，无需 DDL 变更
- **后端引擎**: `engine.SocialGraph` 已实现完整图谱逻辑（6 种边类型、Sigmoid 归一化、时间衰减）
- **需要新增**: 3 个 REST API 端点 + 前端可视化页面

## 实际现状（源码核实）

- 已实现：`social_edges` 表含 from_id / to_id / edge_type / weight / event_count / last_update
- 已实现：`engine.SocialGraph` 完整图谱引擎
- 已实现：`internal/storage/repository/social_edge_repo.go` 基础方法（ListByAgent 等）
- 缺失：`social_edge_repo.go` 中无 ListAll / ListAllWithFilter / Stats 方法
- 缺失：无 `/api/v1/social-graph` API 端点
- 缺失：前端无 `/relationships` 路由和图谱组件
- 缺失：未安装 `force-graph` npm 依赖

## 子任务

### 后端 (P0 — 正确性阻塞)

- [x] **BE-1**: 在 `social_edge_repo.go` 新增 `ListAll(ctx)` 获取所有边
- [x] **BE-2**: 在 `social_edge_repo.go` 新增 `ListAllWithFilter(ctx, types, minWeight, since)` 按条件筛选
- [x] **BE-3**: 在 `social_edge_repo.go` 新增 `Stats(ctx)` 聚合统计
- [x] **BE-4**: 新建 `handlers/social_graph_handlers.go`，实现 `GetGraph` handler — `GET /api/v1/social-graph`
- [x] **BE-5**: 在同文件实现 `GetAgentEdges` handler — `GET /api/v1/social-graph/agents/:id/edges`
- [x] **BE-6**: 在同文件实现 `GetStats` handler — `GET /api/v1/social-graph/stats`
- [x] **BE-7**: 在 `server.go` 注册 3 条 social-graph 路由

### 前端 (P1 — 核心差异化)

- [x] **FE-1**: `bun add force-graph` 安装依赖
- [x] **FE-2**: 在 `types/index.ts` 新增 GraphNode / SocialEdge / EdgeType / GraphStats / SocialGraphResponse / AgentEdgesResponse 类型
- [x] **FE-3**: 新建 `api/relationships.ts` 封装 social-graph API 调用
- [x] **FE-4**: 新建 `composables/useRelationshipGraph.ts` 数据获取与缓存 composable
- [x] **FE-5**: 新建 `views/RelationshipGraphView.vue` 页面容器
- [x] **FE-6**: 新建 `components/relationship-graph/ForceGraph.vue` Canvas 图谱渲染组件
- [x] **FE-7**: 新建 `components/relationship-graph/GraphFilterPanel.vue` 浮动过滤面板（7 种边类型 checkbox + 时间滑块）
- [x] **FE-8**: 新建 `components/relationship-graph/GraphToolbar.vue` 缩放/重置/全屏工具栏
- [x] **FE-9**: 新建 `components/relationship-graph/NodeDetailPanel.vue` 节点详情面板
- [x] **FE-10**: 新建 `components/relationship-graph/EdgeDetailPanel.vue` 边详情面板
- [x] **FE-11**: 新建 `components/relationship-graph/GraphLegend.vue` 图例
- [x] **FE-12**: 在 `router/index.ts` 注册 `/relationships` 路由
- [x] **FE-13**: 在 `NavRail.vue` 新增「关系」导航项

### 验证 (P2)

- [x] **QA-1**: 后端 handler HTTP 测试通过
- [ ] **QA-2**: 图谱渲染正常，节点按部门着色、按层级缩放大小
- [ ] **QA-3**: 7 种边类型颜色和线型区分正确
- [ ] **QA-4**: 节点点击弹出详情面板，边点击弹出边详情
- [ ] **QA-5**: 类型过滤和时间筛选功能正常
- [ ] **QA-6**: IGNORED 负权重边默认隐藏
- [ ] **QA-7**: 50 Agent 场景下首屏渲染 < 500ms

## 验收标准

- [x] `GET /api/v1/social-graph` 返回完整图谱数据（nodes + edges + stats）
- [x] `GET /api/v1/social-graph/agents/:id/edges` 返回指定 Agent 出入边
- [x] `GET /api/v1/social-graph/stats` 返回聚合统计
- [ ] `/relationships` 页面展示力导向图，交互流畅
- [ ] 节点/边点击详情、类型过滤、时间筛选均可用

## 备注

- 详细设计见 `docs/design/DSN_21_relationship_graph_page.md`
- 前端库选型：`force-graph`（30KB gzip，Canvas 渲染，声明式 API）
- IGNORED 负权重边默认隐藏，需手动开启过滤显示
- 新公司空数据时展示空状态引导提示

## 验证记录

- 2026-05-23: `go test ./...` 通过
- 2026-05-23: `go build ./...` 通过
- 2026-05-23: `cd web && bun run build-only` 通过；存在既有 CSS `:deep` 和大 chunk 警告
- 2026-05-23: `cd web && bun run type-check` 未通过，剩余错误位于既有 ChatPanel / EmojiPicker / MentionDropdown / RoomDetailView / 旧测试文件，非本任务新增文件
