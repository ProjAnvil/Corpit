# DSN-21: 员工关系图谱页面

## 背景

Corpit 的 Agent 之间通过 `SocialGraph` 模块自动追踪社交关系。系统已具备完整的关系边记录能力（6 种边类型、权重累积、时间衰减、上限裁剪），但这些数据仅在内部用于调度决策和群聊参与度计算，缺少面向用户的可视化展示。

需要一个前端页面将 Agent 间的关系数据以图谱形式呈现，帮助用户直观理解公司内部的社交动态、协作偏好和潜在冲突。

## 目标

1. 提供 REST API 端点暴露社交图谱数据（节点 + 边），供前端消费
2. 构建全屏交互式图谱页面，支持节点点击、边点击、类型过滤和时间筛选
3. 复用现有 `SocialGraph` 和 `SocialEdgeRepo` 能力，最小化后端改动
4. 性能目标：50 个 Agent（最多 2500 条有向边）下首屏渲染 < 500ms

---

## 技术选型分析

### 候选库评估

| 维度 | D3.js (force) | vis-network | Cytoscape.js | force-graph (2d) |
|------|---------------|-------------|--------------|-------------------|
| **包体积** | ~80KB (仅 d3-force) | ~200KB | ~300KB | ~30KB |
| **力导向布局** | 手动组装 | 内置 | 内置 | 内置 |
| **Vue 集成** | 需手动桥接 | 需包装组件 | 需包装组件 | 需包装组件 |
| **自定义能力** | 极高 | 中等 | 高 | 高 |
| **Canvas/WebGL** | SVG | Canvas | Canvas/SVG | Canvas |
| **交互事件** | 手动绑定 | 内置丰富 | 内置丰富 | 内置丰富 |
| **大数据性能** | 中等 | 好 | 好 | 好（WebGL 可选） |

### 推荐: force-graph (2d-force-graph)

**理由**:

1. **轻量**: 核心仅 ~30KB gzip，不引入不必要的图表/分析功能
2. **Canvas 渲染**: 50+ Agent 时比 SVG 方案性能好一个数量级
3. **API 简洁**: 声明式配置节点/边样式，与 Vue 响应式数据天然契合
4. **交互内置**: 自带节点拖拽、缩放、平移、点击事件
5. **可扩展**: 同一作者提供 `3d-force-graph`（WebGL），未来如需 3D 可平滑升级
6. **无依赖冲突**: 不依赖 D3 全家桶，不与现有 mermaid 产生版本冲突

**放弃 D3.js 的原因**: 需要手动组装力导向模拟 + SVG 渲染层 + 事件系统，开发量是 force-graph 的 3-4 倍，且 SVG 在节点数超过 50 时性能明显下降。

**放弃 vis-network 的原因**: 体积较大，API 设计偏向"开箱即用"难以深度自定义视觉风格，且社区维护活跃度下降。

**放弃 Cytoscape.js 的原因**: 主要面向生物信息学和图分析场景，包体积最大（~300KB），大量功能（图算法、布局策略）本项目用不到。

---

## 页面布局

```
+-------------------------------------------------------------------+
| [sidebar]  |                                        [floating     |
|            |                                        filter panel]  |
| Agents     |                                                        |
| - Agent A  |               FORCE-DIRECTED GRAPH                     |
| - Agent B  |                                                        |
| - Agent C  |        o---[INVITED]---o---[MENTIONED]---o             |
|   ...      |        |              |                   |             |
|            |        o              o                   o             |
|            |                                                        |
|            |                                                        |
+-------------------------------------------------------------------+
|  [click node/edge -> bottom/right detail slide-out panel]          |
+-------------------------------------------------------------------+
```

### 布局要素

- **左侧边栏** (240px): 复用现有 App 布局的导航栏，新增 "Relations" 入口
- **主画布** (flex-1): 全屏 Canvas 力导向图，自适应容器尺寸
- **浮动过滤面板** (右上角, 可折叠): 关系类型过滤 checkbox + 时间范围滑块
- **详情面板** (右侧 slide-out, 360px): 点击节点或边时滑出，显示详细信息
- **工具栏** (画布顶部): 缩放控制、重置布局、全屏切换

---

## 图谱视觉设计规范

### 节点 (Agent)

| 属性 | 规则 |
|------|------|
| **形状** | 圆形 |
| **大小** | 按组织层级缩放: CEO=32px, VP=28px, Manager=24px, IC=20px |
| **填充色** | 按部门着色，使用 daisyUI 调色板 |
| **边框** | 2px solid，颜色为填充色加深 20% |
| **标签** | Agent 名称，显示在节点下方，font-size 12px |
| **状态指示** | 节点右上角小圆点: idle=gray, thinking=yellow pulse, speaking=green, offline=dimmed 50% opacity |
| **悬停** | 节点放大 120%，显示 tooltip（角色、部门、状态） |

### 部门颜色映射 (daisyUI palette)

```
engineering  -> primary   (#570df8 紫色)
product      -> secondary (#f000b8 粉色)
operations   -> accent    (#1d99f3 蓝色)
executive    -> warning   (#f5a623 金色)
default      -> neutral   (#94a3b8 灰色)
```

### 边 (关系)

| 边类型 | 颜色 | 线型 | 含义 |
|--------|------|------|------|
| INVITED | emerald (#10b981) | 实线 | 邀请入职关系 |
| INVITED_BY | teal (#14b8a6) | 实线 | 被邀请关系 |
| MENTIONED | blue (#3b82f6) | 虚线 | 提及/引用 |
| REPLIED_TO | cyan (#06b6d4) | 实线 | 回复互动 |
| CO_DISCUSSED | violet (#8b5cf6) | 实线 | 共同讨论 |
| REACTED | amber (#f59e0b) | 点线 | 反应/互动 |
| IGNORED | red (#ef4444) | 长虚线 | 忽视（负权重） |

**边粗细**: 映射公式 `width = 1 + (abs(weight) / MaxEdgeWeight) * 4`，范围 [1px, 5px]
**边透明度**: 正权重边 opacity=0.7，负权重边 opacity=0.5 + 红色脉动动画
**方向**: 有向边，使用箭头指向 to_id 方向，箭头大小与粗细一致
**悬停**: 高亮该边及其两端节点，其余元素降低 opacity 至 0.2

### 图谱交互

| 操作 | 效果 |
|------|------|
| 点击节点 | 右侧面板展示 Agent 详情 + 与该 Agent 相关的所有边列表 |
| 点击边 | 右侧面板展示边详情（类型、权重、事件次数、最后更新时间、创建时间） |
| 拖拽节点 | 调整节点位置，力导向模拟响应 |
| 滚轮缩放 | 画布缩放 |
| 拖拽空白区域 | 画布平移 |
| 双击节点 | 定位到该 Agent，其关联边高亮 |
| 悬停节点 | 显示 tooltip，关联边高亮 |

---

## 组件拆分

```
web/src/
  views/
    RelationshipGraphView.vue          # 页面容器，组合以下子组件
  components/relationship-graph/
    ForceGraph.vue                     # Canvas 图谱渲染，封装 force-graph 库
    GraphFilterPanel.vue               # 浮动过滤面板（类型、时间）
    GraphToolbar.vue                   # 缩放/重置/全屏工具栏
    NodeDetailPanel.vue                # 右侧 Agent 详情面板
    EdgeDetailPanel.vue                # 右侧 Edge 详情面板
    GraphLegend.vue                     # 图例（颜色、线型说明）
  composables/
    useRelationshipGraph.ts            # 图谱数据获取与缓存
  api/
    relationships.ts                   # 关系图谱 API 调用封装
  types/
    index.ts                           # 新增 SocialEdge, GraphNode, GraphEdge 类型
```

### 组件职责

**RelationshipGraphView.vue** (页面入口)
- 组合所有子组件
- 管理选中状态（selectedNode, selectedEdge）
- 处理路由 `/relationships`

**ForceGraph.vue** (核心渲染)
- 封装 `force-graph` 库实例
- 接收 nodes/edges props，声明式配置样式
- 暴露 click、hover 事件给父组件
- 处理 resize 响应

**GraphFilterPanel.vue** (过滤控制)
- 7 种边类型的 checkbox 过滤
- 时间范围滑块（min=最早边创建时间，max=now）
- 应用过滤后 emit filtered-edges 给父组件

**GraphToolbar.vue** (工具栏)
- 放大、缩小、重置布局、适应画布
- 全屏切换

**NodeDetailPanel.vue** (节点详情)
- 显示 Agent 信息: 名称、角色、层级、部门、状态
- 列出该 Agent 涉及的所有边（出边 + 入边）
- 点击列表中的边可切换到 EdgeDetailPanel

**EdgeDetailPanel.vue** (边详情)
- 显示: from Agent 名称 -> to Agent 名称
- 关系类型（带颜色标签）
- 权重值、事件次数、归一化得分
- 最后更新时间、创建时间
- 关闭按钮

**GraphLegend.vue** (图例)
- 显示边类型颜色和线型对照
- 部门颜色对照

---

## 数据流设计

### 初始加载

```
RelationshipGraphView mounted
  |
  +-> useRelationshipGraph().loadGraph()
  |     |
  |     +-> GET /api/v1/social-graph  (并行请求)
  |     +-> GET /api/v1/agents         (已有 API, 用于节点信息)
  |     |
  |     +-> 合并为 { nodes: GraphNode[], edges: GraphEdge[] }
  |
  +-> ForceGraph 接收 graphData prop
        |
        +-> force-graph 实例渲染 Canvas
```

### 交互流程

```
用户点击节点
  -> ForceGraph emit('node-click', agentId)
  -> RelationshipGraphView 设置 selectedNode = agentId
  -> NodeDetailPanel 显示，请求 GET /api/v1/social-graph/agents/:id/edges
  -> 显示出边 + 入边列表

用户点击边
  -> ForceGraph emit('edge-click', { from, to, type })
  -> RelationshipGraphView 设置 selectedEdge = { from, to, type }
  -> EdgeDetailPanel 显示，从已加载数据中查找详情

用户调整过滤器
  -> GraphFilterPanel emit('filter-change', { types, timeRange })
  -> RelationshipGraphView 计算过滤后的 edges
  -> ForceGraph 接收新的 filteredEdges prop
  -> force-graph 实例更新显示
```

### 实时更新 (SSE)

```
SSE event: agent.status_change
  -> 更新对应节点的状态指示器

SSE event: agent.hired / agent.fired
  -> 重新加载图谱数据

SSE event: room.message (含互动)
  -> 后端 RecordInteraction 已处理
  -> 前端可选: 定期轮询刷新边权重（每 30s）或手动刷新按钮
```

---

## API 接口需求

### 1. GET /api/v1/social-graph

获取完整社交图谱数据（所有节点和边）。

**Response**:
```json
{
  "nodes": [
    {
      "id": "agent-001",
      "name": "Alice",
      "role": "Tech Lead",
      "level": "Manager",
      "department": "engineering",
      "status": "idle"
    }
  ],
  "edges": [
    {
      "id": "edge-001",
      "from_id": "agent-001",
      "to_id": "agent-002",
      "from_name": "Alice",
      "to_name": "Bob",
      "edge_type": "MENTIONED",
      "weight": 1.8,
      "event_count": 3,
      "normalized_weight": 0.72,
      "last_update": "2026-05-23T10:30:00Z",
      "created_at": "2026-05-20T08:00:00Z"
    }
  ],
  "stats": {
    "total_agents": 12,
    "total_edges": 45,
    "edge_type_counts": {
      "INVITED": 5,
      "MENTIONED": 12,
      "REPLIED_TO": 10,
      "CO_DISCUSSED": 8,
      "REACTED": 6,
      "IGNORED": 2,
      "INVITED_BY": 2
    }
  }
}
```

**Query Parameters**:
| 参数 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| types | string | 全部 | 逗号分隔的边类型过滤 |
| min_weight | float | 0 | 最小权重阈值 |
| since | string (RFC3339) | 无 | 仅返回 last_update >= since 的边 |

### 2. GET /api/v1/social-graph/agents/:id/edges

获取指定 Agent 涉及的所有边（出边 + 入边）。

**Response**:
```json
{
  "agent_id": "agent-001",
  "outgoing": [
    {
      "id": "edge-001",
      "to_id": "agent-002",
      "to_name": "Bob",
      "edge_type": "MENTIONED",
      "weight": 1.8,
      "event_count": 3,
      "last_update": "2026-05-23T10:30:00Z",
      "created_at": "2026-05-20T08:00:00Z"
    }
  ],
  "incoming": [
    {
      "id": "edge-005",
      "from_id": "agent-003",
      "from_name": "Carol",
      "edge_type": "REPLIED_TO",
      "weight": 0.8,
      "event_count": 2,
      "last_update": "2026-05-23T09:15:00Z",
      "created_at": "2026-05-21T14:00:00Z"
    }
  ]
}
```

### 3. GET /api/v1/social-graph/stats

获取图谱统计摘要。

**Response**:
```json
{
  "total_agents": 12,
  "total_edges": 45,
  "total_interactions": 156,
  "edge_type_counts": {
    "INVITED": 5,
    "MENTIONED": 12,
    "REPLIED_TO": 10,
    "CO_DISCUSSED": 8,
    "REACTED": 6,
    "IGNORED": 2,
    "INVITED_BY": 2
  },
  "most_connected": [
    { "agent_id": "agent-001", "name": "Alice", "edge_count": 15 }
  ],
  "strongest_relationships": [
    { "from": "Alice", "to": "Bob", "weight": 4.8, "edge_type": "CO_DISCUSSED" }
  ]
}
```

---

## 后端实现方案

### 新增文件

```
internal/api/handlers/social_graph_handlers.go    # HTTP handler
```

### 新增 Repository 方法

在 `SocialEdgeRepo` 中新增:

```go
// ListAll returns all edges in the social graph (for full graph export).
func (r *SocialEdgeRepo) ListAll(ctx context.Context) ([]*SocialEdge, error)

// ListAllWithFilter returns edges filtered by type list and minimum weight.
func (r *SocialEdgeRepo) ListAllWithFilter(ctx context.Context, types []string, minWeight float64) ([]*SocialEdge, error)

// Stats returns aggregate graph statistics.
func (r *SocialEdgeRepo) Stats(ctx context.Context) (*GraphStats, error)
```

### Handler 设计

```go
type SocialGraphHandler struct {
    engine *engine.Engine
}

func NewSocialGraphHandler(engine *engine.Engine) *SocialGraphHandler

func (h *SocialGraphHandler) GetGraph(c fiber.Ctx) error
// GET /api/v1/social-graph
// 参数: types, min_weight, since
// 逻辑:
//   1. 从 AgentRegistry 获取所有活跃 Agent 列表作为 nodes
//   2. 从 SocialEdgeRepo.ListAllWithFilter 获取 edges
//   3. 计算每条边的 normalized_weight (weight / MaxEdgeWeight)
//   4. 组装 stats (edge_type_counts)
//   5. 返回 JSON

func (h *SocialGraphHandler) GetAgentEdges(c fiber.Ctx) error
// GET /api/v1/social-graph/agents/:id/edges
// 逻辑:
//   1. ListByAgent(ctx, agentID) 获取出边
//   2. ListEdgesToAgent(ctx, agentID) 获取入边
//   3. 组装 agent name 映射
//   4. 返回 { outgoing, incoming }

func (h *SocialGraphHandler) GetStats(c fiber.Ctx) error
// GET /api/v1/social-graph/stats
// 逻辑:
//   1. 聚合统计: edge_type_counts, total counts
//   2. 计算 most_connected (top 5 by edge count)
//   3. 计算 strongest_relationships (top 5 by weight)
```

### 路由注册

在 `internal/api/server.go` 的 `setupRoutes` 中新增:

```go
// Social graph
sgh := handlers.NewSocialGraphHandler(s.engine)
api.Get("/social-graph", sgh.GetGraph)
api.Get("/social-graph/stats", sgh.GetStats)
api.Get("/social-graph/agents/:id/edges", sgh.GetAgentEdges)
```

---

## 前端类型定义

```typescript
// types/index.ts 新增

export interface GraphNode {
  id: string
  name: string
  role: string
  level: string
  department: string
  status: string
}

export interface SocialEdge {
  id: string
  from_id: string
  to_id: string
  from_name: string
  to_name: string
  edge_type: EdgeType
  weight: number
  event_count: number
  normalized_weight: number
  last_update: string
  created_at: string
}

export type EdgeType =
  | 'INVITED'
  | 'INVITED_BY'
  | 'MENTIONED'
  | 'REPLIED_TO'
  | 'CO_DISCUSSED'
  | 'REACTED'
  | 'IGNORED'

export interface GraphStats {
  total_agents: number
  total_edges: number
  edge_type_counts: Record<EdgeType, number>
}

export interface SocialGraphResponse {
  nodes: GraphNode[]
  edges: SocialEdge[]
  stats: GraphStats
}

export interface AgentEdgesResponse {
  agent_id: string
  outgoing: SocialEdge[]
  incoming: SocialEdge[]
}
```

---

## 路由注册

```typescript
// router/index.ts 新增
{
  path: '/relationships',
  name: 'relationships',
  component: () => import('@/views/RelationshipGraphView.vue'),
}
```

---

## Composable: useRelationshipGraph

```typescript
// composables/useRelationshipGraph.ts

export function useRelationshipGraph() {
  const nodes = ref<GraphNode[]>([])
  const edges = ref<SocialEdge[]>([])
  const stats = ref<GraphStats | null>(null)
  const loading = ref(false)
  const error = ref<string | null>(null)

  // 过滤状态
  const enabledTypes = ref<Set<EdgeType>>(new Set(allEdgeTypes))
  const timeRange = ref<{ min: string; max: string }>({ min: '', max: '' })

  // 计算属性: 过滤后的边
  const filteredEdges = computed(() =>
    edges.value.filter(e => {
      if (!enabledTypes.value.has(e.edge_type)) return false
      if (timeRange.value.min && e.last_update < timeRange.value.min) return false
      if (timeRange.value.max && e.last_update > timeRange.value.max) return false
      return true
    })
  )

  async function loadGraph() { ... }
  async function loadAgentEdges(agentId: string): Promise<AgentEdgesResponse> { ... }

  return {
    nodes, edges, stats, filteredEdges,
    enabledTypes, timeRange,
    loading, error,
    loadGraph, loadAgentEdges,
  }
}
```

---

## 交互流程

### 流程 1: 初始加载

```
1. 用户点击侧边栏 "Relations" 入口
2. 路由跳转到 /relationships
3. RelationshipGraphView mounted 触发
4. useRelationshipGraph().loadGraph() 发起 API 请求
5. 加载中显示 loading 骨架屏
6. 数据返回后，ForceGraph 组件接收 nodes + filteredEdges
7. force-graph 初始化力导向模拟，Canvas 渲染
8. 渲染完成后 loading 状态解除
```

### 流程 2: 点击节点查看详情

```
1. 用户点击某 Agent 节点
2. ForceGraph emit('node-click', agentId)
3. RelationshipGraphView 设置 selectedNode = agentId, selectedEdge = null
4. NodeDetailPanel 滑出
5. 调用 loadAgentEdges(agentId) 获取完整边列表
6. 面板显示 Agent 信息 + 出边列表 + 入边列表
7. 图谱上该节点关联的边高亮，其余元素 opacity 降低
```

### 流程 3: 点击边查看详情

```
1. 用户点击某条边
2. ForceGraph emit('edge-click', edgeData)
3. RelationshipGraphView 设置 selectedEdge = edgeData
4. EdgeDetailPanel 滑出
5. 面板显示: from -> to, 类型标签, 权重, 事件次数, 时间信息
6. 图谱上该边高亮
```

### 流程 4: 过滤关系类型

```
1. 用户在 FilterPanel 中取消勾选 "IGNORED"
2. enabledTypes 移除 "IGNORED"
3. filteredEdges computed 重新计算
4. ForceGraph 接收新的 filteredEdges prop
5. force-graph 更新渲染，移除 IGNORED 边
```

### 流程 5: 时间筛选

```
1. 用户拖动时间范围滑块选择最近 7 天
2. timeRange 更新为 { min: 7天前ISO, max: now }
3. filteredEdges computed 过滤掉 last_update < 7天前 的边
4. ForceGraph 更新渲染
```

---

## 影响范围

### 后端新增文件
- `internal/api/handlers/social_graph_handlers.go` -- 3 个 handler 方法

### 后端修改文件
- `internal/api/server.go` -- 注册 3 条新路由
- `internal/storage/repository/social_edge_repo.go` -- 新增 ListAll, ListAllWithFilter, Stats 方法

### 前端新增文件
- `web/src/views/RelationshipGraphView.vue`
- `web/src/components/relationship-graph/ForceGraph.vue`
- `web/src/components/relationship-graph/GraphFilterPanel.vue`
- `web/src/components/relationship-graph/GraphToolbar.vue`
- `web/src/components/relationship-graph/NodeDetailPanel.vue`
- `web/src/components/relationship-graph/EdgeDetailPanel.vue`
- `web/src/components/relationship-graph/GraphLegend.vue`
- `web/src/composables/useRelationshipGraph.ts`
- `web/src/api/relationships.ts`

### 前端修改文件
- `web/src/router/index.ts` -- 新增 /relationships 路由
- `web/src/types/index.ts` -- 新增 SocialEdge, GraphNode 等类型
- `web/package.json` -- 新增 force-graph 依赖

---

## 风险和缓解

| 风险 | 概率 | 影响 | 缓解措施 |
|------|------|------|----------|
| force-graph 库停止维护 | 低 | 中 | API 简单，可 fork 或替换为纯 Canvas 自实现 |
| 大量边时 Canvas 渲染卡顿 | 低 | 高 | 引入 min_weight 过滤阈值，默认仅显示 weight > 0.3 的边；极端情况切换至 WebGL 渲染器 |
| 力导向布局震荡不收敛 | 中 | 低 | 设置固定迭代次数上限，收敛后冻结；用户可手动拖拽调整 |
| 社交数据为空（新公司） | 中 | 低 | 展示空状态提示："Agents 尚未产生社交互动"，引导用户创建房间开始对话 |
| 边重叠导致难以点击 | 中 | 中 | 边悬停时放大 hitbox 区域；提供边列表替代点击交互 |
| 社交数据敏感 | 低 | 中 | IGNORED 等负权重边默认隐藏，需手动开启过滤显示 |

---

## 评审检查清单

- [x] 接口最小化: 3 个只读 GET 端点，不暴露写入能力
- [x] 向后兼容: 新增路由和 handler，不修改现有 API
- [x] 错误可观测: handler 返回标准 ErrorResponse，日志记录查询失败
- [x] 测试可验证: ListAll/ListAllWithFilter 可通过现有 test DB 测试，handler 可用 httptest 覆盖
- [x] 性能可接受: ListAll 查询有 from_id/to_id 索引支持；50 Agent 场景下数据量 < 100KB JSON
- [x] 前端一致性: 复用 Pinia store 模式、API client 封装、daisyUI 组件风格
