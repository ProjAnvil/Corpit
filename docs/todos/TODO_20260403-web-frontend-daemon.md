# Corpit TODO — 2026-04-03 — Web Frontend Daemon（Web 前端守护进程）

> **如何使用本模板**
> 1. 复制为 `docs/todos/TODO_YYMMDD_{topic}.md`，删除本提示块。
> 2. 填写"背景"和"实测基准"（如有），然后按优先级填写每条 TODO 条目。
> 3. **写之前先扫描源码**（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 4. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
    task_p1_1[P1-1: 实现 corpit serve 后台进程与 PID 管理]
    task_p1_2[P1-2: 创建 web/embed.go 并在 API server 挂载静态文件服务]
    task_p1_3[P1-3: 新增 GET /api/v1/corps 和 POST /api/v1/rooms 端点]
    task_p1_4[P1-4: 前端 API client + TypeScript 类型定义]
    task_p2_1[P2-1: 前端路由 + Pinia Store + 全局样式与 CSS Variables]
    task_p2_2[P2-2: 实现各页面组件（仪表盘、聊天、团队、任务）]
    task_p2_3[P2-3: Makefile 集成 web 构建与编译验证]
    task_p3_1[P3-1: SSE 实时消息推送集成]
    task_p3_2[P3-2: 响应式布局与侧边栏折叠]
    task_p3_3[P3-3: 安全加固（localhost 限制、PID 权限、中间件扩展点）]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: 更新 DESIGN.md 编写 PLAN 文档]
```

**列定义**：

| 列 | 对应状态 | 何时移入 |
|----|---------|---------|
| 待办 | `[ ]` | 创建 TODO 条目时 |
| 进行中 | `[~]` | Agent 开始实现时 |
| 待验证 | `[v]` | 实现完成，等待验证验收标准 |
| 阻塞 | `[!]` | 发现阻塞且无法自行解决时 |
| 已完成 | `[x]` | 验收标准全部通过时 |

---

## 背景

Corpit 当前仅有 TUI 界面，用户交互受限。PLAN_12 旨在为 Corpit 添加 Web 前端和后台守护进程模式，使用户可通过浏览器与 Corpit 交互，同时 `corpit serve` 以后台进程运行，`corpit stop` 优雅关闭。

依赖：PLAN_4 (HTTP API)、PLAN_11 (群聊编排)。

**技术选型基准**：

| 层 | 选择 | 理由 |
|----|------|------|
| 前端框架 | Vue 3 Vapor 模式 (beta) | 无 Virtual DOM，编译时渲染，极致轻量 |
| 状态管理 | Pinia 3 | Vue 官方推荐，TS 友好 |
| 路由 | Vue Router 5 | SPA hash/history 路由 |
| 构建 | Vite 8 | 快速 HMR，tree-shaking |
| 实时通信 | SSE (复用 /api/v1/ws) | 服务端推送事件，无需额外 WebSocket 依赖 |
| 内嵌 | Go embed | 编译时嵌入 dist/，单二进制分发 |
| 样式 | 原生 CSS + CSS Variables | 零依赖，配合 Vapor 追求极致轻量 |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在（Go 后端）
find internal/ cmd/ -name "*.go" | xargs grep -l "serve\|foreground\|PID\|embed" | grep -v vendor

# 2. 确认 web 目录与前端源码是否存在
find web/ -name "*.go" -o -name "*.vue" -o -name "*.ts" | head -40

# 3. 确认 API 端点注册
grep -rn "corps\|/rooms" internal/ --include="*.go" | head -20

# 4. 确认 Makefile 是否包含 web 构建步骤
grep -n "web\|npm\|vite" Makefile

# 5. 确认 stub 标记
grep -rn "TODO\|FIXME\|stub\|HACK" internal/ web/ --include="*.go" --include="*.ts" --include="*.vue" | head -20

# 6. 确认测试覆盖
grep -rn "func Test\|describe(" internal/ web/ --include="*.go" --include="*.ts" | wc -l
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时错误、panic、内存安全问题，或阻塞核心产出（如 release binary 无法生成）。

### [x] P0-1: 更新 DESIGN.md 编写 PLAN 文档 ✅ FIXED (2026-04-03)

- **实际现状**（源码核实）：
  - 文件：`docs/todos/PLAN_12_web_frontend_daemon.md`（已存在）
  - 关键证据：文档包含完整的技术选型、页面设计、目录结构
  - stub 标记：无
- **影响**：无阻塞，文档已完成
- **目标**：
  1. 编写 PLAN 文档覆盖前端架构和后台守护进程设计 ✅
- **验收标准**：文档存在且涵盖目标、技术选型、页面设计、实施步骤 ✅

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现（Web UI 无法启动或无法与后端通信）。

### [ ] P1-1: 实现 corpit serve 后台进程与 PID 管理

- **实际现状**（源码核实）：
  - 文件：`cmd/corpit/` 下需新增 serve/stop 子命令
  - 关键证据：当前仅有 TUI 入口，无 `serve` / `stop` 命令
  - stub 标记：不存在
- **影响**：用户无法以后台进程模式运行 Corpit，Web UI 无法启动
- **目标**：
  1. 实现 `corpit serve`：重新 exec 自身 `--foreground` 为后台进程，父进程写 PID 后退出并打印 URL
  2. 实现 `corpit stop`：读 PID → `kill(pid, SIGTERM)` → 删除 PID 文件
  3. 实现 `corpit serve --foreground`（内部标志）：实际运行 HTTP 服务（不暴露给用户）
  4. PID 文件路径：`~/.corpit/corpit.pid`
- **验收标准**：`corpit serve` 后台启动并输出 URL；`corpit stop` 优雅关闭进程；PID 文件正确创建/删除

### [ ] P1-2: 创建 web/embed.go 并在 API server 挂载静态文件服务

- **实际现状**（源码核实）：
  - 文件：`web/embed.go` 需新建
  - 关键证据：无 embed 声明，无静态文件服务
- **影响**：前端静态文件无法内嵌到二进制，无法通过浏览器访问 Web UI
- **目标**：
  1. 创建 `web/embed.go`：
     ```go
     package web

     import "embed"

     //go:embed all:dist
     var Dist embed.FS
     ```
  2. Fiber 添加 `/*` catch-all 路由，从 `embed.FS` 提供静态文件
  3. SPA fallback：所有非 `/api/` 路径返回 `index.html`
- **验收标准**：`go build` 成功内嵌 dist/；浏览器访问根路径返回 index.html；`/api/` 路由不受影响

### [ ] P1-3: 新增 GET /api/v1/corps 和 POST /api/v1/rooms 端点

- **实际现状**（源码核实）：
  - 文件：`internal/` 下需新增 handler
  - 关键证据：当前 API 可能缺少这两个端点
- **影响**：前端无法获取公司列表和创建聊天室
- **目标**：
  1. `GET /api/v1/corps`：返回所有公司列表
  2. `POST /api/v1/rooms`：创建新聊天室
- **验收标准**：curl 调用返回正确 JSON 响应；错误情况返回合适的状态码

### [ ] P1-4: 前端 API client + TypeScript 类型定义

- **实际现状**（源码核实）：
  - 文件：`web/src/api/client.ts` 和 `web/src/types/index.ts` 需新建
  - 关键证据：无前端源码
- **影响**：前端页面无法与后端通信
- **目标**：
  1. 创建 `web/src/api/client.ts`：HTTP API 客户端 + SSE 连接
  2. 创建 `web/src/types/index.ts`：TypeScript 类型定义（Corp、Room、Agent、Message 等）
- **验收标准**：TypeScript 编译通过；API client 可调用后端端点

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（页面缺失、样式不完整、构建未集成），影响日常开发体验。

### [ ] P2-1: 前端路由 + Pinia Store + 全局样式与 CSS Variables

- **实际现状**（源码核实）：
  - 文件：`web/src/router/index.ts`、`web/src/stores/*.ts`、`web/src/style.css` 需新建
  - 缺失：路由配置、状态管理、全局样式体系
- **目标**：
  1. 创建路由配置：`/` → Dashboard, `/rooms` → Rooms, `/agents` → Agents, `/tasks` → Tasks
  2. 创建 Pinia stores：`corp.ts`、`rooms.ts`、`agents.ts`
  3. 创建全局样式：CSS Variables 定义颜色/间距，暗色主题默认
- **验收标准**：路由切换正常；Store 状态响应式更新；暗色主题渲染正确

### [ ] P2-2: 实现各页面组件（仪表盘、聊天、团队、任务）

- **实际现状**（源码核实）：
  - 已实现部分：设计文档已有完整页面结构和组件划分
  - 缺失部分：所有 Vue 组件均未创建
- **目标**：
  1. 实现布局组件：`AppLayout.vue`（整体布局）、`AppSidebar.vue`（侧边栏）
  2. 实现通用组件：`AgentCard.vue`、`RoomCard.vue`、`ChatPanel.vue`、`MessageBubble.vue`、`CreateRoomDialog.vue`、`StatusBadge.vue`、`CorpHeader.vue`
  3. 实现页面视图：
     - **仪表盘 (DashboardView)**：公司信息卡片 + Agent 概览网格 + 最近活跃房间 + 快速操作按钮
     - **聊天 (RoomsView + RoomDetailView)**：左侧房间列表（搜索 + 状态标签过滤）+ 右侧消息流 + 成员列表 + 消息输入框
     - **创建群聊对话框 (CreateRoomDialog)**：群聊名称 + 主题输入 + Agent 多选列表
     - **团队 (AgentsView)**：Agent 卡片网格 + 点击进入详情（基本信息 + 记忆列表 + 最近活动）
     - **任务 (TasksView)**：任务列表（状态过滤、优先级排序）+ 任务详情
  4. 目录结构：
     ```
     web/src/
     ├── App.vue
     ├── main.ts
     ├── style.css
     ├── api/client.ts
     ├── types/index.ts
     ├── router/index.ts
     ├── stores/
     │   ├── corp.ts
     │   ├── rooms.ts
     │   └── agents.ts
     ├── views/
     │   ├── DashboardView.vue
     │   ├── RoomsView.vue
     │   ├── RoomDetailView.vue
     │   ├── AgentsView.vue
     │   └── TasksView.vue
     └── components/
         ├── AppLayout.vue
         ├── AppSidebar.vue
         ├── CorpHeader.vue
         ├── AgentCard.vue
         ├── RoomCard.vue
         ├── ChatPanel.vue
         ├── MessageBubble.vue
         ├── CreateRoomDialog.vue
         └── StatusBadge.vue
     ```
- **验收标准**：所有页面路由可达；组件渲染无报错；Agent 状态颜色编码正确（idle/thinking/speaking/offline）

### [ ] P2-3: Makefile 集成 web 构建与编译验证

- **实际现状**（源码核实）：
  - 文件：`Makefile` 需更新
  - 缺失：无 `web` 构建目标
- **目标**：
  1. 添加 Makefile 目标：
     ```makefile
     web:
     	cd web && npm install && npm run build

     build: web
     	go build -o bin/corpit ./cmd/corpit
     ```
  2. 配置 Vite 开发模式 proxy，将 `/api` 转发到 Go 后端
- **验收标准**：`make build` 一条命令完成前端构建 + Go 编译；`npm run dev` + `corpit serve --foreground` 开发模式正常工作

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（SSE 集成、响应式、安全加固等）。

### [ ] P3-1: SSE 实时消息推送集成

- **实际现状**（源码核实）：前端 API client 预留 SSE 接口，但未实际对接后端 SSE 端点
- **目标**：
  1. 前端 SSE 客户端对接 `/api/v1/ws` 端点
  2. 消息实时渲染，无需手动刷新
  3. SSE 断线自动重连
- **验收标准**：后端发送消息后，前端 1 秒内渲染；断线重连后消息不丢失

### [ ] P3-2: 响应式布局与侧边栏折叠

- **实际现状**（源码核实）：基础布局存在，但未适配不同窗口尺寸
- **目标**：
  1. 侧边栏可折叠（移动端默认折叠）
  2. 主内容区自适应宽度
  3. 聊天面板在小屏幕下全屏切换
- **验收标准**：在 320px ~ 1920px 宽度范围内布局不溢出；侧边栏折叠/展开动画流畅

### [ ] P3-3: 安全加固（localhost 限制、PID 权限、中间件扩展点）

- **实际现状**（源码核实）：安全措施未实现
- **目标**：
  1. 仅监听 localhost（默认 `127.0.0.1:8080`），不暴露到外网
  2. PID 文件权限 `0600`
  3. API 无认证（本地工具），但预留 Fiber 中间件扩展点
- **验收标准**：绑定 `0.0.0.0` 时启动失败或打印警告；PID 文件权限为 `0600`；中间件注册点存在

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 后台进程可用** | P0-1, P1-1 | `corpit serve` 后台启动 + `corpit stop` 优雅关闭 |
| **M1: Web UI 可访问** | P1-2, P1-3, P1-4 | 浏览器访问 `http://localhost:8080` 看到 Corpit 页面 |
| **M2: 核心页面完整** | P2-1, P2-2, P2-3 | 仪表盘/聊天/团队/任务页面全部可用，`make build` 一键构建 |
| **M3: 生产就绪** | P3-1, P3-2, P3-3 | SSE 实时推送、响应式布局、安全加固全部完成 |

---

## 附：关键文件索引

| 文件 | 说明 | 行数 | 状态 |
|------|------|-----:|------|
| `cmd/corpit/main.go` | Corpit CLI 入口，需添加 serve/stop 子命令 | N | ⚠️ 部分 |
| `internal/daemon/` | PID 管理与后台进程逻辑 | - | ❌ 不存在 |
| `web/embed.go` | Go embed 声明，内嵌 dist/ | - | ❌ 不存在 |
| `web/src/api/client.ts` | 前端 HTTP API 客户端 + SSE | - | ❌ 不存在 |
| `web/src/types/index.ts` | TypeScript 类型定义 | - | ❌ 不存在 |
| `web/src/router/index.ts` | Vue Router 路由配置 | - | ❌ 不存在 |
| `web/src/stores/*.ts` | Pinia Store（corp/rooms/agents） | - | ❌ 不存在 |
| `web/src/views/*.vue` | 页面视图组件 | - | ❌ 不存在 |
| `web/src/components/*.vue` | UI 组件 | - | ❌ 不存在 |
| `Makefile` | 构建脚本，需添加 web 目标 | N | ⚠️ 部分 |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 ✅ FIXED (YYYY-MM-DD) |
| ⚠️ | 存在代码，但质量/完整性不达标 |
| ❌ | 完全未实现 / 纯 stub |
| ✅ | 完整实现，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- stub 标记（`// TODO`、`// FIXME`、`// HACK`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出、curl 响应），不写"功能正常"
