# Web 前端与后台服务模式

详见 [PLAN_12_web_frontend_daemon.md](../plan/PLAN_12_web_frontend_daemon.md)

## 概述

Web UI 是 Corpit 的 **主要交互界面**，通过内嵌 Vue SPA 提供完整的公司管理体验。

## 核心设计

### 后台服务模式

- `corpit start` 以后台守护进程方式运行，写 PID 到 `~/.corpit/corpit.pid`，并告知用户打开浏览器。
- `corpit stop` 读取 PID 文件发送 SIGTERM 优雅停止服务。
- `corpit restart` 先 stop 再 start，支持快速重启。
- 前端静态文件通过 `go:embed` 内嵌到二进制中，无需额外部署。

### 前端技术栈

- **Vue (Vapor beta)**：无 Virtual DOM 的编译时渲染，极致轻量和高性能。
- **Pinia 3**：状态管理。
- **Vue Router 5**：SPA 路由。
- **Tailwind CSS 4 + daisyUI 5**：原子化 CSS + 语义化组件库。
- **lucide-vue-next**：轻量矢量图标库。
- **markstream-vue**：流式 Markdown 渲染（用于 Agent 输出）。
- **mermaid**：图表渲染。
- **TypeScript 6**：类型安全。
- **SSE（Server-Sent Events）**：实时事件推送，复用现有 `/api/v1/ws` 端点。

### 页面结构

| 路由 | 视图 | 功能 |
|------|------|------|
| `/` , `/chat/:id` | ChatView | 聊天首页，房间列表 + 消息流 + 发消息 |
| `/agents` , `/agents/:id` | AgentsView | Agent 列表与详情，设置编辑 |
| `/tasks` | TasksView | 任务创建与追踪 |
| `/dashboard` | DashboardView | 公司概览仪表盘 |
| `/settings/org` | OrgOverview | 组织架构概览 |
| `/settings/providers` | ProvidersSettings | AI Provider 配置 |
| `/settings/skills` | SkillsSettings | 外部技能扫描管理 |

### Pinia Stores

| Store | 职责 |
|-------|------|
| `corp` | 公司信息、Agent 列表、部门、角色模板 |
| `rooms` | 聊天室列表、消息、未读计数 |
| `settings` | AI 设置、Provider 配置 |
| `theme` | 主题切换（明/暗模式） |

### 静态文件服务

```
web/embed.go     → go:embed all:dist
internal/api/server.go    → GET /* 静态文件 fallback（SPA 支持）
```

API 路径 (`/api/v1/*`, `/mcp/*`) 优先匹配，其余路径从嵌入的 `dist/` 中读取文件，文件不存在则 fallback 到 `index.html`。

### 构建流程

```
cd web && npm run build  →  dist/  →  go:embed  →  go build
```

最终输出为包含前端的单一 Go 二进制文件。


