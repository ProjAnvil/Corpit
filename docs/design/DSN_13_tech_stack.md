## 12. 技术选型

### 12.1 核心技术栈

| 层次 | 技术 | 理由 |
|------|------|------|
| **语言** | Go 1.25+ | 跨平台编译、高并发、项目偏好 |
| **AI SDK** | claude-agent-sdk-golang | 项目自有 SDK、Go 原生调用 Claude CLI |
| **Web 框架** | Fiber v3 | 高性能 HTTP 框架、Express 风格 API |
| **实时推送** | SSE (Server-Sent Events) | 轻量、HTTP 原生、无需额外依赖 |
| **数据库** | SQLite (via modernc.org/sqlite) | 零部署、单文件、SQL 完整、FTS5 全文检索 |
| **CLI** | Cobra | Go 标准 CLI 框架 |
| **配置** | Viper | 与 Cobra 配合、支持 YAML/ENV |
| **日志** | zerolog + slog | zerolog 用于文件日志，slog 作为标准接口适配 |
| **ID 生成** | ULID | 有序、可排序、URL 安全 |
| **前端框架** | Vue (Vapor beta) | 无 Virtual DOM 编译时渲染，极致轻量高性能 |
| **前端路由** | Vue Router 5 | SPA 客户端路由 |
| **状态管理** | Pinia 3 | Vue 官方状态管理 |
| **CSS 框架** | Tailwind CSS 4 + daisyUI 5 | 原子化 CSS + 语义化组件库 |
| **图标** | lucide-vue-next | 轻量矢量图标库 |
| **构建工具** | Vite 8 | 下一代前端构建工具 |
| **前端类型** | TypeScript 6 | 类型安全 |
| **前端嵌入** | go:embed | 前端 SPA 编译后内嵌到 Go 二进制 |

### 12.2 AI Provider 实现

| Provider | 状态 | 实现方式 |
|----------|------|---------|
| **Claude** | ✅ 已实现 | 通过 `claude-agent-sdk-golang` 调用本地 Claude CLI，支持 MCP 工具集成 |
| **Claude-API** | ✅ 已实现 | 通过 `anthropic-sdk-go` 直接调用 Anthropic HTTP API |
| **OpenAI** | ✅ 已实现 | 通过 `openai-go/v3` 调用 OpenAI HTTP API (`/v1/chat/completions`) |
| **Gemini** | ✅ 已实现 | 通过 `google.golang.org/genai` 调用 Google Gemini API |
| **Ollama** | ✅ 已实现 | 调用本地 Ollama API (`/api/chat`) |

### 12.3 项目目录结构

```
corpit/
├── cmd/
│   └── corpit/
│       ├── main.go              # CLI 入口 (Cobra root command)
│       └── commands.go          # 子命令：init / start / stop / restart / status
├── internal/
│   ├── engine/
│   │   ├── engine.go            # Corp Engine 核心编排器
│   │   ├── org.go               # Org Manager (组织架构)
│   │   ├── task.go              # Task Manager (任务管理)
│   │   ├── chatroom.go          # ChatRoom Manager (聊天室管理)
│   │   ├── scheduler.go         # RoomScheduler (轮次调度)
│   │   ├── event_scheduler.go   # EventDrivenScheduler (事件驱动调度)
│   │   ├── auto_chat_scheduler.go # AutoChatScheduler (自动群聊)
│   │   ├── eventbus.go          # Event Bus (事件总线)
│   │   ├── permission.go        # Permission Manager (权限控制)
│   │   ├── sandbox.go           # Sandbox Manager (沙箱权限)
│   │   ├── workspace.go         # Workspace Manager (工作目录)
│   │   ├── registry.go          # Agent Registry (Agent 注册/状态)
│   │   ├── social_graph.go      # Social Graph (Agent 社交图谱)
│   │   ├── topic_tracker.go     # Topic Tracker (话题追踪)
│   │   ├── onboarding.go        # Agent Onboarder (入职引导)
│   │   ├── speaking_coordinator.go # Speaking Coordinator (发言协调)
│   │   ├── strategy.go          # Strategy Registry (调度策略)
│   │   ├── artifact.go          # Artifact Manager (产出物管理)
│   │   ├── audit.go             # Audit Logger (审计日志)
│   │   ├── multicorp.go         # Corp Manager (多公司管理)
│   │   ├── seed.go              # Seed (初始化种子数据)
│   │   ├── message_types.go     # 结构化消息类型
│   │   ├── interfaces.go        # 并发接口定义
│   │   ├── tools.go             # Engine 级工具集成
│   │   └── task_tools.go        # 任务相关工具
│   ├── agent/
│   │   ├── runtime.go           # Agent Runtime (运行时实例)
│   │   ├── profile.go           # Agent Profile 定义
│   │   ├── prompt.go            # 系统提示词构建
│   │   ├── perception.go        # 社交感知 (Perception)
│   │   ├── inner_monologue.go   # 内心独白 (Inner Monologue)
│   │   ├── working_memory.go    # 工作记忆 (Working Memory)
│   │   └── participation_config.go # 参与度配置
│   ├── provider/
│   │   ├── provider.go          # AIProvider 接口定义
│   │   ├── registry.go          # Provider Registry (DB 持久化)
│   │   ├── claude.go            # Claude Provider (CLI SDK)
│   │   ├── claude_api.go        # Claude-API Provider (Anthropic HTTP SDK)
│   │   ├── openai.go            # OpenAI Provider (HTTP API)
│   │   ├── gemini.go            # Gemini Provider (Google Gen AI SDK)
│   │   ├── ollama.go            # Ollama Provider (本地 API)
│   │   ├── health.go            # Provider 健康检查
│   │   └── middleware.go        # Provider 中间件 (ToolApproval 回调等)
│   ├── memory/
│   │   ├── manager.go           # Memory Manager (读写/生命周期)
│   │   ├── decay.go             # Decay Manager (记忆衰减)
│   │   ├── distill.go           # Distiller (记忆蒸馏)
│   │   └── search.go            # FTS5 全文检索
│   ├── storage/
│   │   ├── sqlite.go            # SQLite 连接管理 (WAL 模式)
│   │   ├── migrations.go        # Schema 迁移 (Global + Corp)
│   │   └── repository/
│   │       ├── agent_repo.go
│   │       ├── room_repo.go
│   │       ├── message_repo.go
│   │       ├── task_repo.go
│   │       ├── memory_repo.go
│   │       ├── permission_repo.go
│   │       ├── sandbox_repo.go
│   │       ├── dept_repo.go
│   │       ├── corp_repo.go
│   │       ├── artifact_repo.go
│   │       ├── audit_log_repo.go
│   │       ├── provider_config_repo.go
│   │       ├── role_template_repo.go
│   │       ├── scheduler_config_repo.go
│   │       ├── social_edge_repo.go
│   │       ├── topic_snapshot_repo.go
│   │       └── decision_record_repo.go
│   ├── mcp/
│   │   ├── server.go            # MCP Server (JSON-RPC over HTTP+SSE)
│   │   ├── tools.go             # MCP 工具注册入口
│   │   ├── tools_agent.go       # Agent 工具组
│   │   ├── tools_chat.go        # Chat 工具组
│   │   ├── tools_memory.go      # Memory 工具组
│   │   ├── tools_task.go        # Task 工具组
│   │   ├── session.go           # MCP Session 管理
│   │   └── ratelimit.go         # 速率限制
│   ├── api/
│   │   ├── server.go            # Fiber HTTP Server + 路由注册
│   │   └── handlers/
│   │       ├── handlers.go      # REST API handlers
│   │       ├── ws.go            # SSE 事件流 handler
│   │       └── pagination.go    # 分页工具
│   └── config/
│       ├── config.go            # 配置结构定义
│       ├── paths.go             # 路径常量与帮助函数
│       ├── claude_discover.go   # Claude 配置自动发现
│       └── skill_scanner.go     # 外部技能扫描
├── web/
│   ├── embed.go                 # go:embed all:dist
│   ├── package.json             # 前端依赖
│   ├── vite.config.ts           # Vite 构建配置
│   └── src/
│       ├── App.vue              # 根组件
│       ├── main.ts              # 入口
│       ├── router/              # Vue Router 路由定义
│       ├── stores/              # Pinia 状态管理 (corp, rooms, settings, theme)
│       ├── views/               # 页面视图
│       │   ├── ChatView.vue     # 聊天页 (默认首页)
│       │   ├── AgentsView.vue   # Agent 列表与详情
│       │   ├── TasksView.vue    # 任务管理
│       │   ├── DashboardView.vue # 公司仪表盘
│       │   ├── RoomsView.vue    # 聊天室列表
│       │   ├── RoomDetailView.vue # 聊天室详情
│       │   ├── SettingsView.vue # 设置页面
│       │   └── settings/        # 设置子页面 (Org/Providers/Skills)
│       ├── components/          # 共享组件 (ChatPanel, MessageBubble, AppSidebar, ...)
│       ├── api/                 # API 客户端封装
│       ├── types/               # TypeScript 类型定义
│       └── utils/               # 工具函数
├── configs/
│   └── example.yaml             # 示例配置文件
├── docs/
│   └── design/                  # 设计文档 (本目录)
├── go.mod
├── go.sum
├── Makefile
└── README.md
```

### 12.4 数据存储架构

采用 **双库架构**：

| 数据库 | 路径 | 职责 |
|--------|------|------|
| **Global DB** | `~/.corpit/corpit.db` | 公司索引、角色模板、Provider 配置 |
| **Per-Corp DB** | `~/.corpit/corps/{name}/corp.db` | Agent、部门、聊天室、消息、记忆、任务、权限等 |

### 12.5 配置文件示例（极简版）

```yaml
# ~/.corpit/corpit.yaml
server:
  host: "0.0.0.0"
  port: 8080

logging:
  level: "info"
  format: "json"

frontend:
  api_url: "http://localhost:5173"
```

> **说明**：所有部门、员工、Provider、角色、性格等功能性配置全部数据库化，通过 CLI/Web 前端动态管理。YAML 配置仅保留服务器地址、日志级别和开发时前端 URL 等基础项。

---
