---
id: "20260523-thinking-process-page"
title: "实现员工思考过程查看页面"
status: review
assignee: qa
priority: P1
created: "2026-05-23"
updated: "2026-05-23"
tags: [frontend, backend, observability]
depends_on: []
design_doc: "docs/design/DSN_22_thinking_process_page.md"
---

# 实现员工思考过程查看页面

## 目标

新建 `/thinking` 页面，展示 Agent 决策记录的实时流和历史列表，让用户了解 Agent 为什么选择发言或沉默。

## DSN 落回分析

- **依赖表**: `decision_records` — 字段覆盖度 100%，无需 DDL 变更
- **SSE 事件**: 复用已有 `agent.thinking` 和 `agent.participation` 事件，无需新增
- **需要新增**: 2 个 REST API 端点 + 前端页面

## 实际现状（源码核实）

- 已实现：`decision_records` 表包含 graph_score / semantic_score / topic_score / composite_score / decision / reasoning / actions
- 已实现：SSE 推送 `agent.thinking` 和 `agent.participation` 事件
- 已实现：`internal/storage/repository/decision_record_repo.go` 基础 CRUD
- 缺失：`decision_record_repo.go` 中无通用 List / GetByID / CountByDecision 方法
- 缺失：无 `/api/v1/decisions` API 端点
- 缺失：前端无 `/thinking` 路由和页面组件

## 子任务

### 后端 (P0 — 正确性阻塞)

- [x] **BE-1**: 在 `decision_record_repo.go` 新增 `List(ctx, filters, limit, cursor)` 通用多维度筛选查询
- [x] **BE-2**: 在 `decision_record_repo.go` 新增 `GetByID(ctx, id)` 按 ID 获取单条记录
- [x] **BE-3**: 在 `decision_record_repo.go` 新增 `CountByDecision(ctx, filters)` 按 decision 类型统计
- [x] **BE-4**: 在 `handlers.go` 新增 `ListDecisions` handler — `GET /api/v1/decisions`
- [x] **BE-5**: 在 `handlers.go` 新增 `GetDecision` handler — `GET /api/v1/decisions/:id`
- [x] **BE-6**: 在 `server.go` 注册 `/decisions` 和 `/decisions/:id` 路由

### 前端 (P1 — 核心差异化)

- [x] **FE-1**: 在 `types/index.ts` 新增 DecisionRecord / DecisionRecordDetail / DecisionStats 类型
- [x] **FE-2**: 在 `api/client.ts` 新增 `listDecisions()` 和 `getDecision()` 方法
- [x] **FE-3**: 新建 `stores/thinking.ts` Pinia store（筛选、实时思考、历史记录、SSE 事件处理）
- [x] **FE-4**: 新建 `views/ThinkingView.vue` 页面容器（三栏布局）
- [x] **FE-5**: 新建 `components/thinking/ThinkingFilterSidebar.vue` 筛选面板
- [x] **FE-6**: 新建 `components/thinking/ThinkingFeedList.vue` 决策记录时间线列表
- [x] **FE-7**: 新建 `components/thinking/ThinkingFeedCard.vue` 单条决策卡片
- [x] **FE-8**: 新建 `components/thinking/ThinkingDetailPanel.vue` 详情面板
- [x] **FE-9**: 新建 `components/thinking/ThinkingRadarChart.vue` 评分雷达图
- [x] **FE-10**: 新建 `components/thinking/ThinkingLiveIndicator.vue` 实时思考脉冲动画
- [x] **FE-11**: 修改 `stores/rooms.ts` 暴露 SSE 事件给 thinkingStore
- [x] **FE-12**: 在 `router/index.ts` 注册 `/thinking` 路由
- [x] **FE-13**: 在 `NavRail.vue` 新增「思考」导航项

### 验证 (P2)

- [x] **QA-1**: 后端 handler HTTP 测试通过
- [ ] **QA-2**: 前端页面三栏/双栏/单栏响应式布局正常
- [ ] **QA-3**: SSE 实时思考指示器工作（agent.thinking → agent.participation 流转正常）
- [ ] **QA-4**: 筛选（Agent/Room/Decision/日期）功能正常
- [ ] **QA-5**: 决策详情展示完整评分四元组 + 推理文本 + 触发消息

## 验收标准

- [x] `GET /api/v1/decisions` 返回分页决策记录，支持多维度筛选
- [x] `GET /api/v1/decisions/:id` 返回完整决策详情含触发消息
- [ ] `/thinking` 页面实时展示 Agent 思考过程
- [ ] 历史记录可按 Agent / Room / Decision 类型筛选
- [ ] 决策详情面板展示雷达图 + 推理文本 + 行动记录

## 备注

- 详细设计见 `docs/design/DSN_22_thinking_process_page.md`
- SSE 事件复用 roomsStore 已有通道，不新建连接
- 雷达图基线从 0.3 起始提升可读性
- `agent.thinking` 事件增加 300ms debounce 防闪烁

## 验证记录

- 2026-05-23: `go test ./...` 通过
- 2026-05-23: `go build ./...` 通过
- 2026-05-23: `cd web && bun run build-only` 通过；存在既有 CSS `:deep` 和大 chunk 警告
- 2026-05-23: `cd web && bun run type-check` 未通过，剩余错误位于既有 ChatPanel / EmojiPicker / MentionDropdown / RoomDetailView / 旧测试文件，非本任务新增文件
