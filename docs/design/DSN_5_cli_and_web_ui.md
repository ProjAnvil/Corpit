## 5. CLI 命令与 Web UI

### 5.1 设计理念

Corpit 采用 **CLI 管理 + Web UI 交互** 的双接口模式：

- **CLI (Cobra)**：负责初始化、启动/停止服务、查看状态等管理操作
- **Web UI (Vue SPA)**：作为主要交互界面，提供实时聊天观察、Agent 管理、任务下达等功能
- **前端内嵌**：Web 前端通过 `go:embed` 编译进 Go 二进制，`corpit start` 后即可通过浏览器访问

### 5.2 CLI 命令

共 5 个 Cobra 子命令：

```bash
# 初始化公司
corpit init --name "Acme AI" --mission "Build great products"
#   → 创建 Global DB + Per-Corp DB
#   → 自动发现 Claude 配置
#   → Seed 默认 IT 公司四角色 (CEO/架构师/产品设计/工程师)

# 启动后台服务 (HTTP API + Engine + Web UI)
corpit start [--addr :8080]
#   → 后台守护进程模式 (写 PID 到 ~/.corpit/corpit.pid)
#   → 启动 Corp Engine, 加载所有 Agent
#   → 启动 Fiber HTTP/SSE 服务器
#   → 注册 MCP Server 路由
#   → 提供嵌入式 Web UI
#   → 日志输出到 ~/.corpit/corps/{name}/logs/

# 停止后台服务
corpit stop
#   → 读取 PID 文件，发送 SIGTERM 优雅停止

# 重启服务 (stop + start)
corpit restart

# 查看公司和 Agent 状态
corpit status
#   → 显示公司名称、使命、创建时间
#   → 列出所有 Agent 及其状态 (🟢idle / 🟡thinking / 🔵speaking / ⚫offline)
```

### 5.3 Web UI 概述

Web 前端作为 **主要交互界面**，通过嵌入式方式随 Go 二进制一同分发。

#### 技术栈

- **Vue (Vapor beta)**：无 Virtual DOM 编译时渲染
- **Vue Router 5**：SPA 路由
- **Pinia 3**：状态管理
- **Tailwind CSS 4 + daisyUI 5**：样式框架
- **lucide-vue-next**：图标库
- **markstream-vue**：流式 Markdown 渲染
- **SSE**：实时事件推送（复用 `/api/v1/ws` 端点）

#### 页面结构

| 路由 | 视图组件 | 功能 |
|------|---------|------|
| `/` , `/chat/:id` | ChatView | 聊天首页，左侧房间列表，右侧消息流，支持发消息 |
| `/agents` , `/agents/:id` | AgentsView | Agent 列表与详情，查看/编辑 Agent 设置 |
| `/tasks` | TasksView | 任务列表，创建与追踪 |
| `/settings/org` | SettingsView > OrgOverview | 组织架构概览 |
| `/settings/providers` | SettingsView > ProvidersSettings | AI Provider 配置 |
| `/settings/skills` | SettingsView > SkillsSettings | 外部技能扫描管理 |
| `/dashboard` | DashboardView | 公司概览仪表盘 |

#### 核心组件

| 组件 | 职责 |
|------|------|
| `AppSidebar` | 左侧导航栏，房间列表、导航入口 |
| `NavRail` | 顶层导航轨道（Chat/Agents/Tasks/Settings） |
| `ChatPanel` | 聊天消息面板，消息输入与发送 |
| `MessageBubble` | 单条消息气泡，支持 Markdown 渲染 |
| `StreamingBubble` | 流式消息渲染（Agent 正在输出时） |
| `MembersPanel` | 聊天室成员面板 |
| `CreateRoomDialog` | 创建群聊对话框 |
| `AgentCard` | Agent 卡片展示 |
| `AgentSettingsPanel` | Agent 设置编辑面板 |
| `StatusBadge` | Agent 状态徽章 |

#### 状态管理 (Pinia Stores)

| Store | 职责 |
|-------|------|
| `corp` | 公司信息、Agent 列表、部门数据 |
| `rooms` | 聊天室列表、消息、未读计数 |
| `settings` | AI 设置、Provider 配置 |
| `theme` | 主题切换（明/暗） |

#### 构建与嵌入

```
cd web && npm run build   →   web/dist/
go:embed all:dist         →   web/embed.go
go build                  →   包含前端的单一二进制
```

服务启动后，Fiber 通过 `/*` wildcard 路由提供静态文件服务：
- API 路径 (`/api/v1/*`, `/mcp/*`) 优先匹配
- 其余路径尝试从 `dist/` 读取文件
- 文件不存在则 fallback 到 `index.html`（SPA 路由支持）

### 5.4 用户工作流

```
人类（God 视角）
    │
    ├── corpit init --name "Acme AI"
    │       → 创建公司，自动 Seed 四角色 Agent
    │
    ├── corpit start
    │       → 后台启动 Engine + API + Web UI
    │       → 输出：Corp engine running, agents=4, addr=:8080
    │
    ├── 浏览器打开 http://localhost:8080
    │       ├── Chat 页面  → 查看/创建聊天室，观察 Agent 讨论
    │       ├── Agents 页面 → 查看 Agent 列表，编辑设置
    │       ├── Tasks 页面  → 创建任务，追踪进度
    │       └── Settings   → 管理 Provider / Skills / 组织架构
    │
    ├── corpit status
    │       → 🏢 Corp: Acme AI
    │       → 👥 Agents (4): 🟢 Alice (CEO), 🟢 Bob (Architect), ...
    │
    └── corpit stop
            → 优雅停止后台服务
```

---
