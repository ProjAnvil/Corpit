# DSN_21 员工思考过程查看页面

## 背景

Corpit 的 AI Agent 在群聊中收到消息后，会经历一个三层决策流水线：

1. **感知层 (Perception)** -- 零 LLM 调用，基于社交图谱分 (graph_score)、语义匹配分 (semantic_score)、话题关联分 (topic_score) 计算综合分 (composite_score)，输出 REPLY_NOW / CONSIDER / SILENCE 决策。
2. **内心独白层 (Inner Monologue)** -- 仅 CONSIDER 决策进入此阶段，调用 LLM 进行自我推理，输出 REPLY 或 SILENCE 最终决策，附带 reasoning 和 thinking 内容。
3. **行动层** -- 执行回复或保持沉默。

当前系统已将这些决策过程记录到 `decision_records` 表，并通过 SSE 推送 `agent.thinking` 和 `agent.participation` 事件。但前端没有专门的页面来展示这些数据，用户无法了解 Agent 为什么选择发言或沉默。

本设计旨在为用户提供一个可观测性窗口，让他们能够：
- 实时观察 Agent 的思考过程
- 回溯历史决策记录
- 深入查看每条决策的评分明细和推理链

## 目标

- **具体**：新建 `/thinking` 页面，展示 Agent 决策记录的实时流和历史列表
- **可衡量**：支持按 Agent、按 Room、按决策类型筛选；决策详情展示完整评分四元组 + 推理文本
- **可达成**：复用现有 `DecisionRecordRepo`、SSE 事件体系和前端 API client 模式
- **相关性**：提升系统透明度和可调试性，帮助用户理解 Agent 行为
- **时限**：单次迭代完成，涉及 1 个后端 API 端点 + 1 个前端页面

## 页面布局

整体采用「导航栏 + 侧边栏列表 + 主内容详情」的三栏布局，与 ChatView 的「NavRail + Sidebar + ChatPanel」布局保持一致。

```
+--------+------------------+--------------------------------+-------------------+
| NavRail|  FilterSidebar   |      ThinkingFeedList          |   DetailPanel     |
| (56px) |    (240px)       |       (flex-1)                 |    (360px)        |
|        |                  |                                |                   |
| [logo] | [筛选条件]       | [决策记录时间线]               | [决策详情]        |
|        |                  |                                |                   |
| chat   | Agent: [下拉]    | +----------------------------+ | 评分雷达图       |
| agents | Room: [下拉]     | | 14:23:05  Alice  REPLY_NOW | | graph: 0.72      |
| tasks  | Decision:[下拉]  | |   composite: 0.82          | | semantic: 0.65   |
|        | Date: [日期]     | |   "与话题高度相关..."       | | topic: 0.91      |
| [new]  |                  | +----------------------------+ | composite: 0.82  |
|        | [统计摘要]       | | 14:22:58  Bob   SILENCE     | |                   |
| settings                  | |   composite: 0.23          | | 推理过程:         |
|        | 总决策数: 128    | |   "话题不相关..."           | | "用户提到了前端   |
|        | REPLY: 45        | +----------------------------+ |  框架，我是后端   |
|        | SILENCE: 68      | | 14:22:30  Carol CONSIDER    | |  工程师..."       |
|        | CONSIDER: 15     | |   composite: 0.52          | |                   |
|        |                  | |   -> monologue -> REPLY     | | 行动:             |
|        |                  | +----------------------------+ | - REPLY           |
|        |                  | | ...                         | |                   |
+--------+------------------+--------------------------------+-------------------+
```

### 实时思考流 (ThinkingFeedList)

当 SSE 推送 `agent.thinking` 事件时，在 FeedList 顶部插入一条实时思考指示卡片：

```
+----------------------------------------------------------+
| [脉冲动画] Alice 正在思考...                    14:25:03  |
|   上下文: 群聊 "技术讨论"                                |
|   触发消息: "大家觉得这个 API 设计怎么样？"              |
+----------------------------------------------------------+
```

当 `agent.participation` 事件到达时，该卡片被替换为完整的决策记录，并带有淡入动画。

### 布局响应式策略

- 宽度 >= 1280px：三栏完整展示
- 宽度 768px ~ 1279px：隐藏 FilterSidebar，筛选条件折叠为顶部工具栏
- 宽度 < 768px：单栏模式，点击列表项弹出详情 Sheet

## 组件拆分

### 新增文件

```
web/src/
  views/
    ThinkingView.vue              -- 页面容器，三栏布局
  components/thinking/
    ThinkingFilterSidebar.vue     -- 左侧筛选面板
    ThinkingFeedList.vue          -- 中间决策记录时间线
    ThinkingFeedCard.vue          -- 单条决策记录卡片
    ThinkingDetailPanel.vue       -- 右侧详情面板
    ThinkingRadarChart.vue        -- 评分雷达图（canvas 绘制）
    ThinkingLiveIndicator.vue     -- 实时思考动画指示器
```

### 组件职责

| 组件 | 职责 | Props | Events |
|------|------|-------|--------|
| `ThinkingView` | 页面容器，管理三栏布局和路由状态 | 无 | 无 |
| `ThinkingFilterSidebar` | 渲染筛选表单、统计摘要 | agents, rooms | @filter-change |
| `ThinkingFeedList` | 决策记录虚拟滚动列表 + 实时插入 | records, liveItems | @select |
| `ThinkingFeedCard` | 单条决策记录的摘要展示 | record, live | 无 |
| `ThinkingDetailPanel` | 展示完整评分、推理、行动 | record | @close |
| `ThinkingRadarChart` | canvas 雷达图绘制四维评分 | graph, semantic, topic, composite | 无 |
| `ThinkingLiveIndicator` | 思考中脉冲动画 | agentName, roomName, triggerContent | 无 |

### 新增 Store

```
web/src/stores/thinking.ts       -- 思考过程状态管理
```

### 新增类型

```
web/src/types/index.ts           -- 添加 DecisionRecord 接口
```

## 数据流设计

### 数据流总览

```
SSE Events (agent.thinking, agent.participation)
    |
    v
thinkingStore.handleSSEEvent()
    |
    +---> liveThinkingItems (实时思考中)
    +---> recentRecords (实时到达的决策记录)
    |
REST API (/api/v1/decisions)
    |
    v
thinkingStore.fetchRecords(filters)
    |
    +---> historicalRecords (历史分页数据)
    |
    v
ThinkingFeedList = [...liveThinkingItems, ...recentRecords, ...historicalRecords]
```

### State 结构

```typescript
// stores/thinking.ts

interface ThinkingState {
  // 筛选条件
  filters: {
    agentId: string | null
    roomId: string | null
    decision: DecisionType | null   // 'REPLY_NOW' | 'CONSIDER' | 'SILENCE' | null
    dateFrom: string | null
    dateTo: string | null
  }

  // 实时思考中的 Agent (从 agent.thinking SSE 事件构建)
  liveThinking: Map<string, {
    agentId: string
    agentName: string
    roomId: string
    roomName: string
    triggerContent: string
    startedAt: string
  }>

  // 历史决策记录 (REST API 分页加载)
  records: DecisionRecord[]
  nextCursor: string | null
  hasMore: boolean
  loading: boolean

  // 当前选中的详情
  selectedRecordId: string | null

  // 统计摘要
  stats: {
    total: number
    replyNow: number
    consider: number
    silence: number
  } | null
}
```

### SSE 事件处理

现有 SSE 连接 (`roomsStore.startSSE()`) 已经订阅了所有事件类型。为避免重复连接，thinking 页面复用同一 SSE 通道：

1. `agent.thinking` 事件到达时，提取 agent_id 和 room_id，在 `liveThinking` Map 中插入条目
2. `agent.participation` 事件到达时（携带 DecisionRecord 数据），将 live 条目移除，将决策记录插入 `records` 数组头部
3. `agent.status_change` 事件中 status=idle 时，若该 agent 在 `liveThinking` 中但无对应 participation 事件，则超时清除

如果当前路由不在 `/thinking` 页面，SSE 事件仍正常接收但不更新 thinkingStore（通过 watch route 判断是否激活）。

## API 接口需求

### 新增端点

#### 1. 列出决策记录（支持筛选和分页）

```
GET /api/v1/decisions
```

**查询参数：**

| 参数 | 类型 | 必选 | 说明 |
|------|------|------|------|
| `agent_id` | string | 否 | 按 Agent ID 筛选 |
| `room_id` | string | 否 | 按 Room ID 筛选 |
| `decision` | string | 否 | 按决策类型筛选: REPLY_NOW / CONSIDER / SILENCE |
| `date_from` | string (RFC3339) | 否 | 起始时间 |
| `date_to` | string (RFC3339) | 否 | 截止时间 |
| `cursor` | string | 否 | 分页游标 |
| `limit` | int | 否 | 每页数量，默认 50，最大 200 |

**响应格式：**

```json
{
  "items": [
    {
      "id": "01HX...",
      "event_id": "01HX...",
      "agent_id": "01HX...",
      "room_id": "01HX...",
      "graph_score": 0.72,
      "semantic_score": 0.65,
      "topic_score": 0.91,
      "composite_score": 0.82,
      "decision": "REPLY_NOW",
      "monologue_action": "",
      "final_action": "REPLY",
      "reasoning": "用户提到了前端框架选型，与我的角色高度相关...",
      "created_at": "2026-05-23T14:23:05Z"
    }
  ],
  "next_cursor": "01HX...",
  "has_more": true,
  "stats": {
    "total": 128,
    "reply_now": 45,
    "consider": 15,
    "silence": 68
  }
}
```

**stats 字段说明：** 首页请求（无 cursor）时，后端额外返回筛选条件下的统计摘要；翻页请求（有 cursor）时不返回 stats 以节省计算。

#### 2. 获取单条决策记录详情

```
GET /api/v1/decisions/:id
```

**响应格式：**

```json
{
  "id": "01HX...",
  "event_id": "01HX...",
  "agent_id": "01HX...",
  "room_id": "01HX...",
  "graph_score": 0.72,
  "semantic_score": 0.65,
  "topic_score": 0.91,
  "composite_score": 0.82,
  "decision": "REPLY_NOW",
  "monologue_action": "",
  "final_action": "REPLY",
  "reasoning": "...",
  "created_at": "2026-05-23T14:23:05Z",
  "trigger_message": {
    "id": "01HX...",
    "sender_id": "user",
    "content": "大家觉得这个 API 设计怎么样？",
    "type": "text",
    "created_at": "2026-05-23T14:23:03Z"
  }
}
```

`trigger_message` 为可选字段，通过 `event_id` 关联 messages 表获取触发消息内容。

### 后端实现要点

在 `internal/api/handlers/handlers.go` 中新增 handler：

- `ListDecisions` -- 调用 `DecisionRecordRepo` 的现有查询方法（`ListByAgent`, `ListByRoom`）并新增通用 `List` 方法支持多维度筛选
- `GetDecision` -- 新增 `GetByID` repo 方法

在 `internal/storage/repository/decision_record_repo.go` 中新增：

- `List(ctx, filters, limit, cursor)` -- 通用查询，支持 agent_id、room_id、decision、时间范围筛选
- `GetByID(ctx, id)` -- 按 ID 获取单条记录
- `CountByDecision(ctx, filters)` -- 统计各决策类型的数量

在 `internal/api/server.go` 的 `setupRoutes` 中注册路由：

```go
// Decision records
api.Get("/decisions", h.ListDecisions)
api.Get("/decisions/:id", h.GetDecision)
```

### 前端 API Client 新增

在 `web/src/api/client.ts` 中新增：

```typescript
export function listDecisions(params?: {
  agent_id?: string
  room_id?: string
  decision?: string
  date_from?: string
  date_to?: string
  cursor?: string
  limit?: number
}): Promise<PaginatedResponse<DecisionRecord> & { stats?: DecisionStats }>

export function getDecision(id: string): Promise<DecisionRecordDetail>
```

在 `web/src/types/index.ts` 中新增：

```typescript
export type DecisionType = 'REPLY_NOW' | 'CONSIDER' | 'SILENCE'
export type FinalAction = 'REPLY' | 'SILENCE'

export interface DecisionRecord {
  id: string
  event_id: string
  agent_id: string
  room_id: string
  graph_score: number
  semantic_score: number
  topic_score: number
  composite_score: number
  decision: DecisionType
  monologue_action: string
  final_action: FinalAction
  reasoning: string
  created_at: string
}

export interface DecisionRecordDetail extends DecisionRecord {
  trigger_message?: {
    id: string
    sender_id: string
    content: string
    type: string
    created_at: string
  }
}

export interface DecisionStats {
  total: number
  reply_now: number
  consider: number
  silence: number
}
```

## 交互流程

### 流程 1：进入思考过程页面

1. 用户点击 NavRail 中的「思考」导航项（新增）
2. 路由跳转到 `/thinking`
3. `ThinkingView` 挂载，触发 `thinkingStore.fetchRecords()` 加载初始数据
4. 同时，thinkingStore 注册 SSE 事件监听，开始接收实时事件
5. 页面展示最近 50 条决策记录 + 统计摘要

### 流程 2：筛选历史决策

1. 用户在 FilterSidebar 中选择筛选条件（如选择某个 Agent）
2. 触发 `@filter-change` 事件
3. thinkingStore 用新筛选条件重新调用 `listDecisions()`
4. FeedList 重新渲染，统计摘要同步更新

### 流程 3：实时观察思考过程

1. SSE 推送 `agent.thinking` 事件
2. thinkingStore 在 `liveThinking` Map 中插入条目
3. FeedList 顶部出现 ThinkingLiveIndicator 卡片，带脉冲动画
4. SSE 推送 `agent.participation` 事件（携带完整决策记录）
5. live 条目被移除，决策记录卡片以淡入动画插入列表顶部
6. 若用户此时正在查看该 Agent 的详情面板，面板自动更新

### 流程 4：查看决策详情

1. 用户点击 FeedList 中的某条决策记录卡片
2. `selectedRecordId` 被设置
3. DetailPanel 从右侧滑入，展示：
   - Agent 名称和头像
   - 触发消息内容
   - 四维评分雷达图（graph / semantic / topic / composite）
   - 决策路径：Perception 结果 -> (可选) Monologue 结果 -> Final Action
   - 推理文本（reasoning），以引用块样式展示
4. 再次点击同一卡片或点击 DetailPanel 关闭按钮关闭面板

### 流程 5：加载更多历史

1. 用户滚动到 FeedList 底部
2. 触发 `thinkingStore.fetchRecords(cursor)` 加载下一页
3. 新数据追加到 `records` 数组尾部
4. 直到 `hasMore === false`

## 影响范围

### 后端

| 文件 | 变更类型 | 说明 |
|------|----------|------|
| `internal/storage/repository/decision_record_repo.go` | 修改 | 新增 List、GetByID、CountByDecision 方法 |
| `internal/api/handlers/handlers.go` | 修改 | 新增 ListDecisions、GetDecision handler |
| `internal/api/server.go` | 修改 | 注册 /decisions 路由 |

### 前端

| 文件 | 变更类型 | 说明 |
|------|----------|------|
| `web/src/types/index.ts` | 修改 | 新增 DecisionRecord 相关类型 |
| `web/src/api/client.ts` | 修改 | 新增 listDecisions、getDecision |
| `web/src/stores/thinking.ts` | 新增 | 思考过程状态管理 |
| `web/src/stores/rooms.ts` | 修改 | 暴露 SSE 事件给 thinkingStore 或改为共享机制 |
| `web/src/router/index.ts` | 修改 | 新增 /thinking 路由 |
| `web/src/components/NavRail.vue` | 修改 | 新增「思考」导航项 |
| `web/src/views/ThinkingView.vue` | 新增 | 页面容器 |
| `web/src/components/thinking/*.vue` | 新增 | 7 个新组件（见上方组件拆分） |

## 风险和缓解

### 风险 1：SSE 事件竞争

**描述：** `agent.thinking` 和 `agent.participation` 事件可能几乎同时到达，导致 live indicator 闪烁过快。

**缓解：** 对 `agent.thinking` 事件增加 300ms debounce，如果在 debounce 期间收到对应的 `agent.participation` 事件，则跳过 live indicator 直接展示决策记录。

### 风险 2：大量历史数据的查询性能

**描述：** decision_records 表数据量随时间增长，全表统计查询可能变慢。

**缓解：**
- 首页统计使用 `CountByDecision` 方法，SQL 使用 `COUNT(CASE WHEN ...)` 单次扫描
- 查询强制带 `ORDER BY created_at DESC LIMIT ?`，利用 idx_decision_records_room 和 idx_decision_records_agent 索引
- 后续可考虑增加 `created_at` 索引

### 风险 3：SSE 事件订阅管理

**描述：** thinking 页面需要接收 `agent.thinking` 和 `agent.participation` 事件，但当前 SSE 连接由 roomsStore 管理。

**缓解：** 两种方案可选：
- 方案 A（推荐）：thinkingStore 直接监听 roomsStore 中已有的 SSE 事件流（通过 Pinia 的 `$subscribe` 或共享 EventSource）。roomsStore 已经订阅了所有事件类型，thinkingStore 只需在 `onEvent` 回调中处理 `agent.thinking` 和 `agent.participation`。
- 方案 B：roomsStore 暴露一个 `onEvent(callback)` 注册机制，thinkingStore 注册自己的回调。

选择方案 A，因为它不需要修改 SSE 连接管理逻辑，仅需在 roomsStore 的事件处理链中增加分发点。

### 风险 4：雷达图在小数据差异下的可读性

**描述：** 四维评分差异可能很小（如 0.72 vs 0.65 vs 0.68 vs 0.70），雷达图难以区分。

**缓解：** 雷达图的基线从 0.3 开始（而非 0），放大差异区间。同时在雷达图各顶点标注精确数值。

## 设计评审检查清单

- [x] **接口最小化** -- 后端仅新增 2 个 API 端点（list + get），复用现有 DecisionRecordRepo
- [x] **向后兼容** -- 不修改现有 API 和数据模型，仅新增端点
- [x] **错误可观测** -- API 遵循现有 ErrorResponse 格式，前端错误展示与 AgentsView 一致
- [x] **测试可验证** -- 后端 handler 可通过 HTTP 测试覆盖，前端组件通过 Vitest 单元测试
- [x] **性能可接受** -- 查询带 LIMIT，统计使用 COUNT 聚合，列表使用虚拟滚动（考虑大量记录时）
- [x] **SSE 复用** -- 不新建 SSE 连接，复用 roomsStore 已有通道
- [x] **路由一致性** -- 新路由 `/thinking` 与现有 `/agents`、`/tasks` 风格一致
- [x] **组件拆分** -- 单一职责，每个组件不超过 200 行
- [x] **状态管理** -- 使用独立 Pinia store，不污染 roomsStore 或 corpStore
