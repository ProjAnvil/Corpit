# DSN_29 概览页面 (Dashboard) 重设计

## 1. 背景与目标

### 1.1 背景

当前概览页 `web/src/views/DashboardView.vue`（路由 `/dashboard`，且 `/` 重定向到此，即**默认首页**）存在 6 个客观痛点：

1. **信息扁平** —— 整页只有 4 个统计数字 + 3 个按钮 + 6 张房间卡 + 8 张 Agent 卡，全是静态列表，**无图表、无趋势、无占比**。
2. **体量单薄** —— 项目里唯一的"单栏"主页（NavRail 56px + 单 main 区）。兄弟页 `ChatView` / `AgentsView` 都至少两栏（NavRail + AppSidebar + main）。首页身份不配。
3. **无第一眼锚点** —— 落地直奔 4 个数字，**没有 Hero、没有公司画像**。
4. **数据浪费** —— `GET /api/v1/corp` 返回的 `name` / `mission` 没渲染；`departments` 只用了 `.length`，部门树没可视化。
5. **不够"活"** —— SSE 已连接但 Dashboard 没订阅任何事件（注：本期不接 SSE 实时流）。
6. **缺少专属 DSN** —— Dashboard 是少数没有专属 DSN 的核心页（Chat / Thinking / Relationship 都有）。

### 1.2 目标（SMART）

| 维度 | 目标 |
|------|------|
| **Specific** | 重写 `DashboardView.vue` 为「Hero 品牌锚点 + 驾驶舱主体」融合气质的页面 |
| **Measurable** | 落地首屏信息密度从「4 数字 + 3 按钮 + 14 卡」升级为「Hero + 4 KPI 卡（含占比）+ 2 张图表 + 活动流 + 团队/房间双 tile + CTA」 |
| **Achievable** | 0 后端改动、0 新依赖（手绘 SVG 图表），全部前端工作 |
| **Relevant** | 让首页配得上首页身份，渲染被浪费的 `corp.name` / `mission` / `departments` |
| **Time-bound** | 单次迭代完成，约 9 个新组件 + 1 个 composable + i18n 扩展 |

### 1.3 设计原则

- **保持 daisyUI 5 设计语言**，所有颜色走语义 token，**严禁硬编码色值**（这是现有 `ThinkingRadarChart.vue` 的已知缺陷，本 DSN 不重写它，但新组件必须避免）。
- **不引入重量级新依赖**（图表手绘 SVG，理由见 §6.2）。
- **以前端改动为主，基本不动后端**（一期 0 后端改动，§6.1 给出可选的未来聚合端点）。
- **明暗主题都要支持**（通过 `data-theme` 切换，不写 `@media (prefers-color-scheme)`）。
- **不破坏现有 API 契约**（不改 `GET /corp`、`/agents`、`/departments`、`/rooms` 的 schema）。

---

## 2. 范围与边界

### 2.1 做（In Scope）

- 重写 `DashboardView.vue`
- 新增 Hero 区（公司名 + Mission + 一行脉搏 + 状态徽章）
- 升级 4 张 KPI 卡（含迷你占比条 / 分布可视化）
- 新增 2 张 SVG 图表：Agent 状态环图、部门/级别分布条
- 重做活动流 / 团队 tile / 房间 tile（**为概览定制的新形态**，不复用 `AgentCard` / `RoomCard` 列表卡）
- 用上 `corp.name` / `mission` / `departments`
- 新增 i18n 文案（`zh-CN.ts` / `en-US.ts` 同步扩展 `dashboard.*` 命名空间）

### 2.2 不做（Out of Scope）

- ❌ 接 SSE 实时流（本期静态拉取 + 路由切换时刷新即可，避免引入事件订阅复杂度）
- ❌ 新增大量后端 API（§6.1 说明：本期 0 后端改动；可选 `/dashboard/summary` 聚合端点列为本期外优化项）
- ❌ 改全局壳（`NavRail` / `AppSidebar` / `App.vue`）
- ❌ 改兄弟页（`ChatView` / `AgentsView` / `ThinkingView`）
- ❌ 改现有 API 契约
- ❌ 引入图表库（vue-chartjs / Chart.js / unovis / echarts，理由见 §6.2）
- ❌ 接入 sparkline / 时间序列趋势（数据源不支持，§6.1 给降级方案）

### 2.3 与既有功能的边界

| 既有功能 | 关系 |
|---------|------|
| `SettingsView → OrgOverview`（`/settings/org`） | OrgOverview 是「设置面板内的组织摘要」，**轻量静态信息**。Dashboard 是「首页驾驶舱」，**重点是运行态势 + 入口聚合**。两者并存，不互斥。OrgOverview 不动。 |
| `AgentsView`（`/agents`） | Dashboard 的「团队 tile」是**入口卡片**，点击跳到 AgentsView，不替代其管理功能。 |
| `ThinkingView`（`/thinking`） | Dashboard 不展示决策记录详情，仅显示活跃 Agent 数。 |
| `RelationshipGraphView`（`/relationships`） | Dashboard 不渲染关系图，仅显示部门数。 |

---

## 3. 信息架构（骨架图）

### 3.1 整体布局

Dashboard 在 `App.vue` 全局壳下是单栏（`<NavRail/> + <main/>`，因为 `AppSidebar` 仅在 `/chat` `/agents` 路由显示）。**为提升体量与兄弟页视觉权重对齐，Dashboard 在 main 内部自带「主内容 + 右侧栏」两栏布局**，避免改全局壳。

```
┌─────────────────────────────────────────────────────────────────────────────┐
│  NavRail (56px, 全局)                                                        │
├─────────────────────────────────────────────────────────────────────────────┤
│  main (flex-1, DashboardView 拥有完全控制权)                                  │
│                                                                              │
│  ┌────────────────────────────────────────┐  ┌──────────────────────────┐  │
│  │  主内容列 (flex-1, min-w-0)             │  │  右侧栏 (360px, ≥1280)   │  │
│  │                                         │  │                          │  │
│  │  [1. Hero]                              │  │  [5. Activity Feed]      │  │
│  │  公司名 / Mission / 一行脉搏 / 状态      │  │  最近活动流              │  │
│  │                                         │  │  (复用 lastMessages)     │  │
│  │  [2. KPI Row]                           │  │                          │  │
│  │  4 张升级 KPI 卡（含占比条）             │  │  [6. Team Tile]          │  │
│  │                                         │  │  紧凑团队入口            │  │
│  │  [3. Visualization Row]                 │  │                          │  │
│  │  状态环图 + 分布条（部门/级别切换）       │  │  [7. Room Tile]          │  │
│  │                                         │  │  紧凑房间入口            │  │
│  │  [4. CTA Bar]                           │  │                          │  │
│  │  创建群聊 (主) / 查看团队 / 查看任务     │  │                          │  │
│  └────────────────────────────────────────┘  └──────────────────────────┘  │
└─────────────────────────────────────────────────────────────────────────────┘
```

### 3.2 信息流（数据→模块映射）

```
corpStore.corp ──────► [1. Hero: 公司名 / Mission / 状态徽章 / 运行天数]
corpStore.agents ────► [2. KPI #1 总数 + 按级别拆占比条]
                     ► [2. KPI #2 活跃 Agent 数 (status !== 'idle')]
                     ► [3. 状态环图: idle/thinking/speaking 占比]
                     ► [3. 分布条: 按级别 group-by]
                     ► [6. Team Tile: 头像墙]
corpStore.departments ► [3. 分布条: 按部门 group-by]
                     ► [1. Hero: 部门数脉搏]
roomsStore.rooms ────► [2. KPI #3 房间数]
                     ► [7. Room Tile: 最近房间列表]
roomsStore.lastMessages ► [5. Activity Feed: 各房间最后一条消息]
                       ► [2. KPI #4 今日消息量 (降级方案 §6.1)]
```

---

## 4. 视觉设计

### 4.1 [1] Hero 区

**职责**：第一眼品牌锚点，落地 0.5 秒内传达「这是哪家公司、在做什么、当前是否在运行」。

```
┌──────────────────────────────────────────────────────────────────┐
│  ┌──────┐                                                        │
│  │  🏢  │  Acme AI Studio                                        │
│  │ logo │  打造下一代 AI 产品研发团队                              │
│  └──────┘                                                        │
│                                                                  │
│  ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━ │
│   👥 12 Agent   ⚡ 3 活跃   🏛 4 部门   💬 今日 28 条            │
│   📅 已运行 47 天                          [● running]          │
│  ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━ │
└──────────────────────────────────────────────────────────────────┘
```

**视觉规范**：
- 卡片：`bg-gradient-to-br from-base-200 to-base-300 rounded-2xl p-6 border border-base-300`
- 公司名：`text-3xl font-bold text-base-content`
- Mission：`text-sm text-base-content/60 mt-1`
- 脉搏行：每个项用 `<icon class="w-4 h-4 text-primary">` + 数字（`text-base font-mono font-semibold`）+ label（`text-xs text-base-content/50`），项之间用 `divider divider-horizontal`
- 状态徽章：`<span class="badge badge-success badge-sm gap-1">` + 脉冲点（参考 `StatusBadge.vue` 思路），状态映射 `running → badge-success` / `paused → badge-warning` / 其他 → `badge-ghost`

**解决"section 标题太弱"问题**：Hero 不用 section 标题，本身就是锚点；公司名作为天然主标题。

### 4.2 [2] KPI Row（指标行）

**职责**：4 张升级 KPI 卡，每张带「迷你占比条」或「分布可视化」。

```
┌────────────────────┐ ┌────────────────────┐ ┌────────────────────┐ ┌────────────────────┐
│ 👥 Agent 总数       │ │ ⚡ 活跃 Agent       │ │ 🏛 群聊房间         │ │ 💬 今日消息         │
│                    │ │                    │ │                    │ │                    │
│      12            │ │      3 / 12        │ │      8             │ │      28            │
│                    │ │                    │ │                    │ │                    │
│ ── 按级别拆 ──      │ │ ███░░░░░░░ 25%     │ │ 5 群聊 · 3 DM       │ │ 上次活跃 2 分钟前   │
│ CEO▕VP▕Mgr▕IC      │ │ idle: 9 / active: 3│ │                    │ │                    │
└────────────────────┘ └────────────────────┘ └────────────────────┘ └────────────────────┘
```

**视觉规范**（每张卡 `KpiCard.vue`）：
- 卡片：`bg-base-200 rounded-xl p-4 border border-base-300 hover:border-primary/40 transition-colors`
- 顶部 icon：`w-9 h-9 rounded-lg flex items-center justify-center bg-{color}/15 text-{color}`（color ∈ primary / secondary / accent / info）
- 主数：`text-3xl font-bold font-mono text-base-content tabular-nums`
- 副信息（占比条 / 分布）通过 **slot** 注入，让每种 KPI 卡用不同形态：
  - **KPI #1（Agent 总数）**：4 段水平堆叠条（CEO / VP / Manager / IC），用 4 种 daisyUI 语义色（primary / secondary / accent / info）
  - **KPI #2（活跃 Agent）**：单条进度条（`active / total`），用 `bg-success` 填充 + `bg-base-300` 背景
  - **KPI #3（群聊房间）**：横向分裂条（群聊 vs DM），label "5 群聊 · 3 DM"
  - **KPI #4（今日消息）**：降级为「上次活跃 N 分钟前」（§6.1 降级说明），label 不显示数字趋势

### 4.3 [3] Visualization Row（可视化行）

**职责**：2 张 SVG 图表。**全部手绘 SVG，0 新依赖**（理由见 §6.2）。

```
┌──────────────────────────────────┐ ┌──────────────────────────────────┐
│  Agent 状态分布                    │ │  组织分布  [部门 ▼]               │
│                                  │ │                                  │
│       ╭───╮                      │ │  工程 ████ 5                      │
│      ╱     ╲                     │ │  产品 ███  3                      │
│     │ 75%   │ idle               │ │  运营 ██   2                      │
│      ╲     ╱                     │ │  市场 █    1                      │
│       ╰───╯ 25% thinking/speaking│ │  高管 █    1                      │
│                                  │ │                                  │
│  ● idle 9  ● thinking 2  ● spk 1 │ │  [部门 | 级别] segmented toggle   │
└──────────────────────────────────┘ └──────────────────────────────────┘
```

**`StatusDonutChart.vue`（环图）规范**：
- SVG `<circle>` + `stroke-dasharray` + `stroke-dashoffset` 技法画环
- 每段一种 daisyUI 语义色：idle → `stroke-success` / thinking → `stroke-warning` / speaking → `stroke-info` / 其他 → `stroke-base-300`
- 中心显示总 Agent 数（`text-2xl font-bold`）
- 下方 legend：色点 + label + 数字
- 半径 / 周长通过 SVG `viewBox` 自适应，**所有尺寸用 SVG 单位，不用 px**
- 颜色绑定：通过 `:style="{ stroke: 'var(--s)' }"` 或直接 daisyUI class——验证 Vapor 模式下 SVG attribute 绑定（`stroke-success` 在 SVG 上 daisyUI 是否生效需 engineer 实测，**回退方案**：从 `getComputedStyle(document.documentElement).getPropertyValue('--p')` 读取 oklch 变量）

**`DistributionBar.vue`（水平条形图）规范**：
- 每行：左侧 label（部门名 / 级别名）、中间 `<rect>` 填充条（宽度按比例）、右侧数字
- 条形用 `fill="currentColor"` + 父容器 `class="text-primary"` / `text-secondary` 等切换
- 顶部 segmented control：`<button class="btn btn-xs">部门</button><button class="btn btn-xs btn-active">级别</button>`，切换时数据 group-by 重算
- 默认维度：**级别**（因为部门可能为 0，级别一定有值）

### 4.4 [4] CTA Bar

**职责**：明确的主操作入口，解决现状「3 个 ghost btn 没层级」的问题。

```
┌──────────────────────────────────────────────────────────────────┐
│  [+ 创建群聊]   [查看团队 →]   [查看任务 →]                       │
│  (btn-primary)  (btn-outline)  (btn-ghost)                       │
└──────────────────────────────────────────────────────────────────┘
```

- 主 CTA「创建群聊」复用现有 `CreateRoomDialog`（`@created` 跳转到 `/chat/:id`）
- 「查看团队」→ `router.push('/agents')`
- 「查看任务」→ `router.push('/tasks')`

### 4.5 [5] Activity Feed（右侧栏 · 活动流）

**职责**：复用现有 `roomsStore.lastMessages` Map（每个房间的最后一条消息预览），呈现为时间倒序的紧凑活动流。**不是** 把 `RoomCard` 列表塞进侧栏，而是新形态。

```
┌──────────────────────────────────┐
│  最近活动           [查看全部 →]  │
│  ────────────────────────────── │
│  ● 14:32  Alice → 技术讨论       │
│    "我觉得应该用 Vue Vapor..."   │
│                                  │
│  ● 14:28  Bob → 产品评审         │
│    "已完成 PRD 第 3 章..."        │
│                                  │
│  ● 14:15  Carol → 站会           │
│    "@Alice 周报已提交"            │
│                                  │
│  ● 13:50  user → 直接对话        │
│    "帮我整理一下..."              │
│                                  │
└──────────────────────────────────┘
```

**视觉规范**：
- 列表项：`flex gap-3 p-2 hover:bg-base-300/50 rounded-lg cursor-pointer`，点击跳转 `/chat/:room_id`
- 时间：`text-xs text-base-content/40 font-mono`，相对时间（`刚刚` / `N 分钟前` / `N 小时前`）——**复用 `RoomCard.vue` 中的 `timeAgo` 函数**，抽到 `web/src/utils/time.ts`
- 发送者：`text-xs font-medium text-base-content/70`，通过 `corpStore.agentName(sender_id)` 解析
- 房间名：`text-xs text-base-content/50`
- 消息预览：`text-xs text-base-content/60 line-clamp-2 truncate`
- 限制：最多 8 条；不足显示空态「暂无活动」

### 4.6 [6] Team Tile（右侧栏 · 团队入口）

**职责**：紧凑的团队入口，**头像墙形态**（不是 AgentCard 列表）。

```
┌──────────────────────────────────┐
│  团队 · 12 人        [查看全部 →] │
│  ┌──┐┌──┐┌──┐┌──┐┌──┐┌──┐       │
│  │A ││B ││C ││D ││E ││F │ +6    │
│  └──┘└──┘└──┘└──┘└──┘└──┘       │
│  3 活跃 · 9 空闲                  │
└──────────────────────────────────┘
```

**视觉规范**：
- 头像墙：`grid grid-cols-6 gap-2`，每个头像 `w-9 h-9 rounded-lg flex items-center justify-center`，复用 `agentColor(agent.id)` 着色、`roleIcon(agent.role)` 作图标（与 AgentCard 一致）
- 头像有 status 时叠加 `<span class="absolute -bottom-0.5 -right-0.5 w-2.5 h-2.5 rounded-full ring-2 ring-base-200" :class="statusDotClass">`（绿点 idle / 黄点 thinking / 蓝点 speaking）
- 超过 12 人显示 `+N` 占位（点击跳 `/agents`）
- 底部一行：`text-xs text-base-content/50`，活跃统计

### 4.7 [7] Room Tile（右侧栏 · 房间入口）

**职责**：紧凑的房间入口，同样不是 RoomCard 列表，而是横向 chip 流。

```
┌──────────────────────────────────┐
│  群聊 · 8 个          [查看全部 →] │
│  ┌─────────────┐ ┌─────────────┐ │
│  │ 技术讨论 ●2  │ │ 产品评审     │ │
│  └─────────────┘ └─────────────┘ │
│  ┌─────────────┐ ┌─────────────┐ │
│  │ 站会         │ │ 周报        │ │
│  └─────────────┘ └─────────────┘ │
└──────────────────────────────────┘
```

**视觉规范**：
- `grid grid-cols-2 gap-2`
- 每个 chip：`btn btn-ghost btn-sm bg-base-300/50 justify-start text-xs gap-2`，左侧 phase badge（`badge badge-primary badge-xs badge-outline`），右侧 truncate 房间名，有未读时加红点（`<span class="badge badge-error badge-xs">N</span>`）
- 最多 8 个 chip，超出折叠为 `+N 个房间` chip

### 4.8 关于"section 标题太弱"问题的统一处理

现状 `DashboardView.vue` 用 `text-xs font-semibold text-base-content/40 uppercase tracking-wider`——字号 12px、透明度 0.4，太弱。**统一升级**：

| 元素 | class |
|------|-------|
| 区块标题（如「最近活动」「团队」） | `text-sm font-semibold text-base-content/70` |
| 区块右上角"查看全部" | `btn btn-ghost btn-xs gap-1 text-base-content/50 hover:text-primary` |
| Hero 公司名（主标题） | `text-3xl font-bold text-base-content` |
| KPI 卡主数 | `text-3xl font-bold font-mono tabular-nums` |
| KPI 卡副信息 | `text-xs text-base-content/50` |

---

## 5. 数据来源映射表

| 模块 | 字段 | API | Store 路径 | 备注 |
|------|------|-----|-----------|------|
| Hero · 公司名 | `corp.name` | `GET /api/v1/corp` | `corpStore.corp.name` | 现状未渲染 |
| Hero · Mission | `corp.mission` | 同上 | `corpStore.corp.mission` | 现状未渲染 |
| Hero · 状态徽章 | `corp.status` | 同上 | `corpStore.corp.status` | `running` / `paused` / 其他 |
| Hero · 运行天数 | 计算自 `corp.created_at` | 同上 | `corpStore.corp.created_at` | `floor((now - created_at) / 86400_000)` |
| Hero · Agent 数脉搏 | `agents.length` | `GET /api/v1/agents` | `corpStore.agents.length` | |
| Hero · 活跃 Agent 数脉搏 | `agents.filter(a => ['thinking','speaking'].includes(a.status)).length` | 同上 | `corpStore.agents` | |
| Hero · 部门数脉搏 | `departments.length` | `GET /api/v1/departments` | `corpStore.departments.length` | |
| Hero · 今日消息脉搏 | 见 §6.1 降级 | `roomsStore.lastMessages` | 降级为「最近活跃房间数」 | |
| KPI #1 Agent 总数 | `agents.length` | 同上 | `corpStore.agents` | |
| KPI #1 按级别拆 | `agents.groupBy(level)` | 同上 | `corpStore.agents` | 4 段：CEO / VP / Manager / IC |
| KPI #2 活跃 Agent | 同 Hero 活跃数 | 同上 | 同上 | |
| KPI #3 房间数 | `rooms.length` | `GET /api/v1/rooms` | `roomsStore.rooms.length` | |
| KPI #3 群聊 vs DM | `rooms.groupBy(room_type)` | 同上 | `roomsStore.rooms` | `group` / `direct` |
| KPI #4 今日消息（降级） | 上次活跃时间 | — | `roomsStore.lastMessages` | 见 §6.1 |
| 状态环图 | `agents.groupBy(status)` | `GET /api/v1/agents` | `corpStore.agents` | idle / thinking / speaking / 其他 |
| 分布条 · 按部门 | `agents.groupBy(dept_id)` + `departments.name` join | `/agents` + `/departments` | `corpStore.agents` + `corpStore.departments` | dept_id 为空归入「未分配」 |
| 分布条 · 按级别 | `agents.groupBy(level)` | `/agents` | `corpStore.agents` | CEO / VP / Manager / IC |
| 活动流 | 各房间最后一条消息 | 由 `roomsStore.fetchLastMessages` 已批量拉取 | `roomsStore.lastMessages` Map | 已有数据，0 新调用 |
| 团队 tile 头像墙 | `agents.slice(0, 12)` | `/agents` | `corpStore.agents` | |
| 房间 tile chip 流 | `sortedRooms.slice(0, 8)` | `/rooms` | `roomsStore.sortedRooms` | |

**关键观察**：所有数据都已被 `corpStore.loadAll()` 和 `roomsStore.fetchRooms()`（含 `fetchLastMessages`）拉取——**Dashboard 进入时 0 次额外 API 调用**。

---

## 6. 调研结论

### 6.1 调研点 1：sparkline / 今日消息量 / 活跃度趋势的数据源

**结论：现有 API 不支持时间序列，本期降级为「占比 / 分布」类可视化，sparkline 留作未来优化。**

**逐项分析**：

| 数据需求 | 现有 API 可行性 | 粒度 | 决策 |
|---------|----------------|------|------|
| 今日消息量（精确数字） | 需遍历所有 rooms × 拉 messages × 前端过滤 `created_at >= today`。N+1 查询，房间 ≥30 时网络成本不可控 | 精确 | **不做**，降级 |
| 今日消息量（近似） | 用 `roomsStore.lastMessages` 看每房间最后一条是否今天内 | 近似 | **降级为「最近活跃时间」** |
| 7/14 天消息量趋势（sparkline） | 无法获得。`listMessages` 只能翻页拉历史，前端分箱内存不可控 | 不可行 | **本期不做 sparkline** |
| Agent 活跃度趋势 | 同上 | 不可行 | 用「当前状态分布」替代（瞬时快照） |
| 决策记录趋势 | `GET /decisions?date_from=&date_to=` + `stats.total` 可按天算 | 可行 | 不在本期 Dashboard 范围（ThinkingView 已有） |

**KPI 卡 sparkline 决策**：
- ❌ 不做任何 sparkline / 折线
- ✅ KPI #1 / #2 / #3 用**占比条 / 分布条**替代（同样能传达「相对量」信息，且只需一次 API）
- ✅ KPI #4「今日消息」**降级为「上次活跃 N 分钟前」**（取 `lastMessages` 中最新的 `created_at`），不显示数字

**未来优化（不在本期）**：
- 后端新增 `GET /api/v1/dashboard/summary` 聚合端点，返回 `{ messages_today, messages_last_7d: [{date,count}, ...], decisions_today, active_agents_peak }`
- 前端拿到 7d 时序数据后，KPI 卡可加 sparkline
- 此端点对 SQLite 是简单的 `SELECT date(created_at), count(*) FROM messages WHERE created_at >= ? GROUP BY date` 查询，性能可接受

### 6.2 调研点 2：图表实现选型

**结论：手绘 SVG。0 新依赖。**

**选型对比**：

| 方案 | bundle 增加 | Vue Vapor 兼容性 | 维护成本 | 决策 |
|------|------------|-----------------|---------|------|
| **vue-chartjs + chart.js** | ~200KB（gzipped ~70KB） | ⚠️ Vapor 仍是 beta，第三方指令式组件依赖 mount 钩子，未官方验证 | 中（API 升级跟踪） | ❌ |
| **unovis** | ~150KB | ⚠️ Vue 适配仍活跃迭代，Vapor 兼容性未知 | 中 | ❌ |
| **echarts** | ~800KB | ✅ 但太重 | 高 | ❌ |
| **apexcharts** | ~150KB | ⚠️ 同上 | 中 | ❌ |
| **手绘 canvas**（参考 `ThinkingRadarChart.vue`） | 0 | ✅ | 低 | ⚠️ 备选 |
| **手绘 SVG**（推荐） | 0 | ✅ DOM 直接绑定，Vapor 友好 | 低 | ✅ **采纳** |

**选 SVG 而非 canvas 的理由**：
1. 环图 / 水平条形图不需要像素级操作，SVG 的 `<circle>` + `stroke-dasharray` / `<rect>` 完全胜任
2. SVG 元素是 DOM，**可直接 a11y**（`<title>` / `<desc>` / `role="img"`），canvas 需要额外的 fallback 文本
3. SVG 用 CSS 控制颜色（`stroke` / `fill` 走 `currentColor` 或 daisyUI 语义 class），**明暗主题自动适配**；canvas 必须监听主题切换重绘
4. SVG 动画走 CSS / SMIL，比 canvas 的 `requestAnimationFrame` 简单
5. 项目已有 `ThinkingRadarChart.vue` canvas 先例，团队有图表手绘经验——但新组件**改进其颜色硬编码缺陷**

**已知风险与对冲**：
- daisyUI 语义色 class（如 `stroke-success`）在 SVG `<circle>` 上的生效情况，取决于 daisyUI 是否给 SVG 元素也注入颜色变量。**Engineer 实施时需先做 spike 验证**：
  - 若生效：直接 `class="stroke-success"`
  - 若不生效：fallback 读取 `getComputedStyle(el).getPropertyValue('--su')`（success 的 oklch 变量）注入 `:style="{ stroke: 'var(--su)' }"`
  - 极端 fallback：用固定语义色值表（从 daisyUI 5 默认主题取），但需在主题切换时手动重绘——**不推荐**

### 6.3 调研点 3：Agent 状态分布数据

**结论：按 6 值分类设计，默认渲染 4 类（idle / thinking / speaking / 其他），offline 作为兜底。**

**证据链**：

| 来源 | 内容 |
|------|------|
| `internal/api/handlers/handlers.go` `agentDTO.Status` | 运行时状态来自 `h.eng.AgentRegistry.Get(a.ID).GetStatus()`，若无 runtime 则保留 DB `status` 字段 |
| `internal/agent/profile.go:14-23` | 定义 6 个常量：`StatusIdle` / `StatusThinking` / `StatusSpeaking` / `StatusWorking` / `StatusReporting` / `StatusOffline` |
| `internal/agent/runtime.go` | `SetStatus` 调用只出现 3 种：`StatusIdle` / `StatusThinking` / `StatusSpeaking`（line 51, 129, 154, 186, 222, 239, 250, 281, 480） |
| `DSN_10` DDL `agents.status` | `CHECK(status IN ('idle','thinking','speaking','working','reporting','offline'))` |
| `web/src/components/StatusBadge.vue` | 已支持 4 个 case：`idle / thinking / speaking / offline`，其他落到 `badge-ghost` default |

**结论**：
- API 实际返回值 99% 是 `idle / thinking / speaking`
- DDL 与 Go 常量保留了 `working / reporting / offline` 兜底（未来扩展）
- **环图分类策略**：默认渲染 `idle` / `thinking` / `speaking` 三段；若 API 返回其他值（`working` / `reporting` / `offline` / 空串），合并为「其他」类（用 `stroke-base-300`）
- StatusBadge.vue 现状不显式处理 `working` / `reporting`，落到 default ghost——**本 DSN 范围内不动 StatusBadge**（避免影响 AgentCard / AgentsView），Dashboard 内部状态→颜色映射独立实现

### 6.4 调研点 4：部门/级别分布数据

**结论：完全可用，支持「按部门」和「按级别」两个维度切换。**

**证据链**：

| 来源 | 内容 |
|------|------|
| `DSN_10` DDL `agents.level` | `CHECK(level IN ('CEO','VP','Manager','IC'))` —— 4 值固定枚举 |
| `internal/agent/profile.go:6-11` | `OrgLevel` 4 常量：`LevelCEO` / `LevelVP` / `LevelManager` / `LevelIC` |
| `agentDTO.Level` / `agentDTO.DeptID` | `/agents` 返回 `level` (string) + `dept_id` (string) |
| `deptDTO` | `/departments` 返回 `{ id, name, description, head_agent_id, created_at }` |
| `CreateRoomDialog.vue` LEVEL_RANK | 前端已有 `LEVEL_RANK: Record<string, number> = { CEO: 0, VP: 1, Manager: 2, IC: 3 }` —— **可抽到 `web/src/utils/agentLevel.ts` 复用** |

**结论**：
- **按级别**：前端 `agents.reduce((acc, a) => { acc[a.level] = (acc[a.level] ?? 0) + 1; return acc }, {})`，固定 4 桶，按 LEVEL_RANK 排序
- **按部门**：`agents.reduce(...)` by `dept_id`，再 join `departments.find(d => d.id === dept_id)?.name`；`dept_id === ''` 归入「未分配」桶
- 两维度都基于一次 `listAgents` + 一次 `listDepartments`（已在 `corpStore.loadAll` 拉取），**0 额外 API**
- segmented control 切换维度，默认显示**级别**（保证有数据；部门可能为空）

---

## 7. 响应式策略

参考 DSN_22 的三档断点范式：

### 7.1 ≥ 1280px（桌面）

```
┌───────────────────────────────────┬──────────────────────┐
│  主内容列 (flex-1, min-w-0)        │  右侧栏 (360px)       │
│  [Hero]                            │  [Activity Feed]      │
│  [KPI Row: grid-cols-4]            │  [Team Tile]          │
│  [Viz Row: grid-cols-2]            │  [Room Tile]          │
│  [CTA Bar]                         │                      │
└───────────────────────────────────┴──────────────────────┘
```

- 主内容 + 右侧栏两栏
- KPI 卡 4 列均分
- 可视化行 2 列均分

### 7.2 768px ~ 1279px（平板）

```
┌──────────────────────────────────────────────────────────┐
│  单栏布局（右侧栏内容下移到主内容下方）                     │
│  [Hero]                                                  │
│  [KPI Row: grid-cols-2 → 4 卡变 2×2 网格]                 │
│  [Viz Row: grid-cols-2 → 2 列保持，但每个图表缩小]         │
│  [CTA Bar]                                               │
│  [Activity Feed: grid-cols-2 与 Team Tile 并排]           │
│  [Room Tile: 占满一行]                                    │
└──────────────────────────────────────────────────────────┘
```

- 右侧栏移到主内容下方，Activity Feed 与 Team Tile 横向并排（`grid-cols-2`）
- KPI 卡 2×2 网格
- 可视化行保持 2 列

### 7.3 < 768px（移动）

```
┌────────────────────────┐
│  完全单栏堆叠            │
│  [Hero]                │
│    脉搏行换行成 2 行     │
│  [KPI: grid-cols-2]    │
│  [Viz: grid-cols-1]    │
│    环图与分布条堆叠      │
│  [CTA Bar]             │
│    主 CTA 全宽          │
│  [Activity Feed]       │
│  [Team Tile]           │
│    头像墙 grid-cols-6   │
│    → 仍 6 列 (头像小)   │
│  [Room Tile]           │
│    chip 流 grid-cols-1 │
└────────────────────────┘
```

- 所有区块单列堆叠
- Hero 脉搏行换行为 2 行（每行 3 个项）
- KPI 2 列
- 可视化行堆叠
- 团队头像墙保持 6 列（头像本身小）
- 房间 chip 流改为 1 列
- CTA：主按钮全宽，次按钮平分

**实现**：用 Tailwind 响应式前缀 `xl:grid-cols-4 md:grid-cols-2 grid-cols-2` 等，**所有断点用 daisyUI 默认的 `lg` / `md` / `sm` 而非自定义像素**。

---

## 8. 影响范围

### 8.1 新增文件

| 路径 | 职责 |
|------|------|
| `web/src/components/dashboard/DashboardHero.vue` | Hero 区（公司名 / Mission / 脉搏 / 状态） |
| `web/src/components/dashboard/KpiCard.vue` | 单张 KPI 卡（通用壳，含 icon + 主数 + 副信息 slot） |
| `web/src/components/dashboard/StatusDonutChart.vue` | SVG 环图：Agent 状态分布 |
| `web/src/components/dashboard/DistributionBar.vue` | SVG 水平条形图：部门/级别分布（含 segmented toggle） |
| `web/src/components/dashboard/ActivityFeed.vue` | 活动流列表（复用 lastMessages） |
| `web/src/components/dashboard/TeamTile.vue` | 团队头像墙入口 |
| `web/src/components/dashboard/RoomTile.vue` | 房间 chip 流入口 |
| `web/src/components/dashboard/DashboardCtaBar.vue` | CTA 按钮条（封装 CreateRoomDialog 触发） |
| `web/src/composables/useDashboardMetrics.ts` | KPI / 分布计算逻辑（可单测，纯函数） |
| `web/src/utils/time.ts` | 抽离 `timeAgo` 函数（被 ActivityFeed 与 RoomCard 共用） |
| `web/src/utils/agentLevel.ts` | 抽离 `LEVEL_RANK` / 级别排序（被 DistributionBar 与 CreateRoomDialog 共用） |
| `web/src/components/dashboard/__tests__/*.spec.ts` | 每个组件 + composable 的单测 |

### 8.2 修改文件

| 路径 | 变更类型 | 说明 |
|------|---------|------|
| `web/src/views/DashboardView.vue` | **重写** | 全新两栏布局，编排 8 个子组件 |
| `web/src/i18n/zh-CN.ts` | 扩展 | 在现有 `dashboard.*` 命名空间下新增 ~25 个 key（hero.*、kpi.*、viz.*、activity.*、team.*、room.*） |
| `web/src/i18n/en-US.ts` | 扩展 | 同步镜像 zh-CN 的 key |

### 8.3 不动文件（明确边界）

- ❌ `internal/**`（后端 0 改动）
- ❌ `web/src/App.vue` / `web/src/components/NavRail.vue` / `web/src/components/AppSidebar.vue`（全局壳）
- ❌ `web/src/router/index.ts`（路由 `/dashboard` 已存在）
- ❌ `web/src/stores/corp.ts` / `rooms.ts` / `theme.ts`（已有所需数据）
- ❌ `web/src/api/client.ts`（0 新调用）
- ❌ 兄弟页（`ChatView` / `AgentsView` / `ThinkingView` / `RelationshipGraphView`）
- ❌ `web/src/components/AgentCard.vue` / `RoomCard.vue` / `StatusBadge.vue` / `CreateRoomDialog.vue`（Dashboard 不复用列表卡，CreateRoomDialog 仅以现有 props 复用）

### 8.4 待重构项（本期不做，记录备忘）

- `ThinkingRadarChart.vue` 颜色硬编码 → 应改为读取 daisyUI 语义色变量（与本期 `StatusDonutChart.vue` 的实现方式对齐）
- `RoomCard.vue` 中 `timeAgo` 函数 → 抽到 `utils/time.ts` 后由 RoomCard 引用（避免重复，但需回归测试 RoomCard）

---

## 9. 风险与缓解

### 9.1 风险：daisyUI 语义色 class 在 SVG 元素上不生效

**描述**：`<circle class="stroke-success">` 在 daisyUI 5 + Tailwind 4 下是否实际注入颜色，取决于 daisyUI 是否给 SVG 子元素也应用语义 token。如果不生效，环图会变成纯灰。

**缓解**：
1. Engineer 实施第一步做 **spike**：写一个最小 SVG demo 验证 `stroke-success` / `fill-primary` 是否生效
2. 若不生效，fallback 路径优先级：
   - Level 1：用 CSS 变量 `:style="{ stroke: 'var(--su)' }"`（`--su` 是 daisyUI 5 的 success-color CSS 变量）
   - Level 2：用 `getComputedStyle` 在 mount 时读取颜色，watch 主题切换重绘
   - Level 3（兜底，不推荐）：固定 oklch 色值表 + 主题切换监听
3. spike 结果纳入实施 PR 描述

### 9.2 风险：Vue Vapor 模式下 SVG attribute 响应性

**描述**：Vapor 模式是编译时优化，对 `:stroke-dasharray="..."` 等动态 SVG attribute 的响应性追踪是否完整，需验证。

**缓解**：
- 环图的 `stroke-dasharray` 在数据确定后是常量字符串，可在 `computed` 中算好整个 attribute 值
- 若 Vapor 对 SVG attribute 的响应性有问题，fallback 为 `v-html` 整个 SVG（性能可接受，因为数据变化频率低）

### 9.3 风险：API 返回的 agent.status 不在 6 个枚举内

**描述**：理论上 `agentDTO.Status` 可能返回空串（agent 未启动 runtime 时，DB 默认值是 `'idle'`，但极端情况下可能为空）。

**缓解**：环图分类时，所有非 `idle/thinking/speaking` 值（含空串）归入「其他」桶，用中性色 `stroke-base-300`，避免渲染异常。

### 9.4 风险：大量 Agent 时头像墙溢出

**描述**：Agent 数 ≥ 50 时，头像墙即使每行 6 个也有 8+ 行，挤压其他模块。

**缓解**：硬上限 12 个头像 + `+N` 占位（点击跳 `/agents`），与现有 Dashboard 的 8 张 AgentCard 限制对齐。

### 9.5 风险：部门数据为空时分布图空白

**描述**：新公司可能 0 部门，按部门维度渲染会全空。

**缓解**：
- 默认显示「按级别」维度（保证有数据）
- 按部门维度渲染时，若 0 部门显示空态：「暂无部门，前往设置 → 组织 创建」

### 9.6 风险：活动流「房间最后一条消息」可能过时

**描述**：`roomsStore.lastMessages` 仅在 `fetchRooms` 时拉取一次，Dashboard 进入时若已在其他页面停留较久，数据可能过时。

**缓解**：
- Dashboard `onMounted` 时调用 `roomsStore.fetchRooms()` 刷新（已有逻辑，仅触发一次）
- 本期不接 SSE 实时刷新（out of scope），数据陈旧度可接受
- 未来接入 SSE 后，活动流可实时更新

### 9.7 风险：i18n key 命名空间膨胀

**描述**：Dashboard 新增 ~25 个 key，若全平铺在 `dashboard.*` 下会难维护。

**缓解**：分命名空间组织：
```typescript
dashboard: {
  hero: { ... },
  kpi: { agentsTotal, activeAgents, rooms, messages, ... },
  viz: { statusTitle, distributionTitle, byDept, byLevel, ... },
  activity: { title, viewAll, empty, ... },
  team: { title, viewAll, active, idle, ... },
  room: { title, viewAll, empty, ... },
  cta: { createGroupChat, viewTeam, viewTasks },
  // 保留现有 key 兼容（quickActions / createGroupChat / viewTeam / viewTasks）
}
```

---

## 10. 可测试性

### 10.1 单元测试（Vitest）

| 测试对象 | 测试要点 |
|---------|---------|
| `useDashboardMetrics.ts` | 给定 mock agents/rooms 数组，断言 KPI 计算正确（总数、活跃数、按级别 group-by、按部门 group-by） |
| `StatusDonutChart.vue` | 给定 status 分布数据，断言 SVG `<circle>` 的 `stroke-dasharray` 属性正确分段 |
| `DistributionBar.vue` | segmented toggle 切换「部门 ↔ 级别」时，渲染的行数与 label 正确；点击 toggle 触发 emit |
| `DashboardHero.vue` | 给定 mock corp，断言公司名 / Mission / 运行天数 / 状态徽章 class 正确 |
| `KpiCard.vue` | slot 内容正确渲染；icon / 主数 / 副信息布局正确 |
| `ActivityFeed.vue` | 给定 mock lastMessages Map，断言列表项排序、时间格式化、空态 |
| `TeamTile.vue` | agents > 12 时显示 `+N`；status 点颜色映射 |
| `RoomTile.vue` | 未读数 badge 显示；房间数 > 8 时折叠 |
| `time.ts` | `timeAgo` 各档位（刚刚 / N 分钟前 / N 小时前 / N 天前）边界值 |
| `agentLevel.ts` | `LEVEL_RANK` 排序正确性 |

### 10.2 视觉验证（人工）

| 场景 | 验证点 |
|------|-------|
| 默认首页（`/` 重定向 `/dashboard`） | Hero 锚点第一眼可见；4 KPI + 2 图表 + 活动流 + 团队 + 房间全部渲染 |
| 明主题 ↔ 暗主题切换 | 所有模块颜色跟随；环图 / 分布条颜色不丢失 |
| Agent 数 = 0 | 空态正确（Hero 显示 0，环图全空，分布条全空） |
| 部门数 = 0 | 分布条默认显示「按级别」；切换到「按部门」显示空态 |
| 房间数 = 0 | 活动流空态；房间 tile 空态 |
| CreateRoomDialog 流程 | CTA → 弹窗 → 创建 → 跳转 `/chat/:id` |

### 10.3 响应式验证

| 断点 | 验证方法 |
|------|---------|
| ≥ 1280px | 浏览器开发者工具调成 1440×900，确认两栏布局，KPI 4 列 |
| 768 ~ 1279px | 调成 1024×768，确认单栏，KPI 2×2，Activity Feed 与 Team Tile 并排 |
| < 768px | 调成 375×667（iPhone），确认全单栏堆叠，Hero 脉搏换行 |

### 10.4 数据正确性验证

- 对比 `/api/v1/agents` 返回的 `agents.length` 与 Hero / KPI #1 显示的数字一致
- 对比 `agents.filter(a => a.status === 'thinking').length` 与环图 thinking 段的数字一致
- 对比 `/api/v1/departments` 返回的部门数与 Hero 脉搏显示的部门数一致

### 10.5 向后兼容验证

- `/dashboard` 路由仍可访问
- `/` 仍重定向到 `/dashboard`
- `CreateRoomDialog` 现有 props / events 不变
- `corpStore` / `roomsStore` 公共 API 不变
- 现有 `dashboard.*` i18n key（如 `dashboard.createGroupChat`）保留兼容（旧引用不会断）——按 §9.7 在子命名空间内重新组织，但顶层 `dashboard.createGroupChat` 等保留作为别名

---

## 设计评审检查清单

- [x] **接口最小化** —— 0 新 API，0 新 store，所有数据来自现有 `corpStore` / `roomsStore`
- [x] **向后兼容** —— 不改路由 / API 契约 / 现有组件 props；i18n key 顶层兼容
- [x] **错误可观测** —— 数据为空时有明确空态；agent.status 异常值归入「其他」桶不崩溃
- [x] **测试可验证** —— `useDashboardMetrics` 纯函数可单测；每个组件独立可测
- [x] **性能可接受** —— 进入页面 0 次额外 API；所有图表 SVG 静态渲染，无轮询
- [x] **一致性** —— 与 `ThinkingView` / `RelationshipGraphView` 子目录范式一致（`components/<page>/`）；颜色全走 daisyUI 语义 token
- [x] **依赖克制** —— 0 新依赖（图表手绘 SVG）
- [x] **明暗主题** —— 所有颜色用语义 class，通过 `data-theme` 切换
- [x] **响应式** —— 三档断点明确，每档布局规则清晰
- [x] **范围可控** —— 9 个新组件 + 1 个 composable + i18n 扩展，单次迭代可完成
