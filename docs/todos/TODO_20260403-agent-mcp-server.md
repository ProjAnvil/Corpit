# Corpit TODO — 2026-04-03 — Agent MCP Server（Agent MCP 服务器）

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
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: MCP Server 骨架 + JSON-RPC 处理 + SSE 传输层]
    task_p0_2[P0-2: Session Manager 身份验证与会话管理]
    task_p0_3[P0-3: Tool Registry 框架与动态注册]
    task_p1_1[P1-1: Chat 工具集（群聊 CRUD + 消息收发）]
    task_p1_2[P1-2: Agent 间 DM 私聊 + DM room 自动创建]
    task_p1_3[P1-3: Agent Discovery 工具集]
    task_p1_4[P1-4: Permission Gate 三层权限中间件]
    task_p2_1[P2-1: Task 工具集（子任务拆解/分配/状态更新）]
    task_p2_2[P2-2: Memory 工具集（仅限自己读写）]
    task_p2_3[P2-3: Rate Limiter 限流防护]
    task_p2_4[P2-4: 集成 API Server + Engine 启动流程]
    task_p3_1[P3-1: 单元测试 + 集成测试覆盖]
    task_p3_2[P3-2: 编译验证与端到端冒烟测试]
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

Corpit 当前 Agent 通过 in-process Tools 操控聊天、任务等功能——Tool handler 直接嵌入 Go 进程，耦合度高、扩展困难、无法对接外部客户端。本 TODO 的目标是为 Agent 提供一个标准的 **MCP (Model Context Protocol) Server**，将后端聊天、任务、记忆等接口以受控方式暴露给 Agent，使其能够自主操控 Corpit 的社交和协作功能。

**核心转变**：将 Agent 从"被引擎内嵌 tool 驱动的被动执行者"变为"通过标准 MCP 协议自主调用 Corpit 能力的一等公民"。

**核心原则：Agent 自治 + 人类可观测**
- Agent 通过 MCP 拥有的是**行动自由**，而非**行动隐蔽**。
- Agent 自建聊天室、安排任务、私聊 DM——人类在 Web 前端全部实时可见。
- Agent 所有 MCP tool 调用记录写入 `audit_logs`，人类可在前端审计日志页查阅。
- 技术实现：Agent 创建的所有资源写入同一个 Corp DB，Web 前端 REST API 读取同一份数据，SSE 实时推送确保最新状态。

**依赖**：PLAN_4 (HTTP API), PLAN_11 (群聊编排), PLAN_10 (事件驱动调度)

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/mcp -name "*.go" 2>/dev/null | head -20

# 2. 确认现有 in-process tools 的代码量
wc -l internal/engine/tools.go internal/engine/task_tools.go 2>/dev/null

# 3. 确认 stub 标记和 TODO
grep -rn "TODO\|FIXME\|stub\|unimplemented" internal/engine/tools.go internal/engine/task_tools.go 2>/dev/null | head -20

# 4. 确认现有 Engine 和 API Server 结构
grep -n "type Engine struct" internal/engine/engine.go 2>/dev/null
grep -n "func.*setupRoutes" internal/api/server.go 2>/dev/null

# 5. 确认测试覆盖
grep -rn "func Test" internal/engine/tools_test.go internal/engine/task_tools_test.go 2>/dev/null | wc -l

# 6. 确认现有聊天/消息/房间相关模块
find internal/ -name "*.go" | xargs grep -l "ChatRoom\|RoomManager\|Message" 2>/dev/null | head -10
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前 MCP Server 完全未实现（`internal/mcp/` 目录不存在），属于核心基础设施缺失，阻塞所有后续 Agent MCP 能力。

### [x] P0-1: MCP Server 骨架 + JSON-RPC 处理 + SSE 传输层

- **实际现状**（源码核实）：
  - 目录：`internal/mcp/` 不存在（需新建）
  - 现有 HTTP 服务：`internal/api/server.go` 使用 Fiber 框架
  - 传输层需求：SSE (Server-Sent Events)，复用现有 Fiber HTTP Server
  - 端点设计：
    - `POST /mcp/v1/message` — Agent -> Server (JSON-RPC request)
    - `GET /mcp/v1/sse?agent_id=X` — Server -> Agent (SSE 长连接推送 JSON-RPC response + notifications)
- **影响**：无此骨架，所有 MCP Tool 无法注册、无法调用、无法测试。是整个 PLAN 的地基。
- **目标**：
  1. 创建 `internal/mcp/server.go`，实现 `Server` struct 和 `NewServer(eng *engine.Engine)` 构造函数
  2. 实现 `RegisterRoutes(app *fiber.App)` 挂载 MCP 端点
  3. 实现 JSON-RPC 2.0 请求解析与分发（`initialize`, `tools/list`, `tools/call`）
  4. 实现 SSE 长连接管理（客户端连接、事件推送、断线重连）
  5. 实现初始化握手协议（protocolVersion: `2024-11-05`）
- **验收标准**：
  - `go build ./internal/mcp/` 编译通过
  - `curl POST /mcp/v1/message` 返回合法 JSON-RPC 响应
  - `curl GET /mcp/v1/sse` 建立 SSE 连接并收到 `endpoint` 事件
  - `initialize` 握手返回 `{"protocolVersion":"2024-11-05","serverInfo":{"name":"corpit-mcp",...},"capabilities":{"tools":{}}}`

**核心接口**：

```go
package mcp

// Server implements the Model Context Protocol over SSE.
type Server struct {
    engine   *engine.Engine
    sessions *SessionManager
    tools    *ToolRegistry
    limiter  *RateLimiter
    logger   *slog.Logger
}

// NewServer creates a new MCP server backed by the engine.
func NewServer(eng *engine.Engine) *Server

// RegisterRoutes mounts the MCP endpoints on the Fiber app.
func (s *Server) RegisterRoutes(app *fiber.App)
```

---

### [x] P0-2: Session Manager 身份验证与会话管理

- **实际现状**（源码核实）：
  - 文件：`internal/mcp/session.go` 不存在（需新建）
  - 现有 Agent 身份：`internal/repository/` 中有 Agent CRUD
  - 现有权限：`internal/engine/` 中有 PermissionManager
- **影响**：无 Session 管理，MCP 调用无身份上下文，权限检查无法执行，安全模型形同虚设。
- **目标**：
  1. 定义 `MCPSession` struct：`SessionID`, `AgentID`, `AgentName`, `CorpID`, `CreatedAt`, `LastActive`, `Permissions`
  2. 实现 `SessionManager`：创建、验证、过期、续期
  3. 实现内部 Agent 简化路径（Engine 直接生成 session，无需 token）
  4. 实现外部客户端 token 认证路径（预留）
- **验收标准**：
  - `CreateInternalSession(agentID, agentName, corpID)` 返回合法 `*MCPSession`
  - `ValidateSession(sessionID)` 能正确验证和续期
  - 过期 session 被拒绝并返回 JSON-RPC error

**核心数据结构**：

```go
type MCPSession struct {
    SessionID   string
    AgentID     string    // bound agent identity
    AgentName   string    // for display/audit
    CorpID      string    // agent belongs to which corp
    CreatedAt   time.Time
    LastActive  time.Time
    Permissions []string  // cached permission tags
}
```

---

### [x] P0-3: Tool Registry 框架与动态注册

- **实际现状**（源码核实）：
  - 文件：`internal/mcp/tools.go` 不存在（需新建）
  - 现有 Tool 模式：`internal/engine/tools.go` 使用 `CreateChatRoomTools()` 返回 `[]Tool`
  - MCP 规范要求：每个 Tool 需声明 `name`, `description`, `inputSchema` (JSON Schema)
- **影响**：无 Tool Registry，无法注册和管理 MCP Tool，`tools/list` 和 `tools/call` 无法工作。
- **目标**：
  1. 定义 `ToolRegistry` struct，支持 `Register(name, schema, handler)` 动态注册
  2. 实现 `ListTools(session *MCPSession)` — 根据权限过滤返回可见 Tool 列表
  3. 实现 `CallTool(name, arguments, session)` — 路由到对应 handler 执行
  4. 定义标准 Tool Schema 格式（JSON Schema）
- **验收标准**：
  - 注册 N 个 Tool 后，`tools/list` 返回完整列表
  - `tools/call` 正确路由到注册的 handler
  - 未注册的 tool name 返回 JSON-RPC Method Not Found error
  - 不同权限的 session 看到不同的 tool 子集

---

## P1 — 核心差异化卖点缺口

> P1 = MCP Server 的核心价值在于让 Agent 自主操控聊天、私聊和协作功能。这些能力未实现则核心价值主张无法兑现。

### [x] P1-1: Chat 工具集（群聊 CRUD + 消息收发）

- **实际现状**（源码核实）：
  - 文件：`internal/mcp/tools_chat.go` 不存在（需新建）
  - 已有聊天基础设施：`ChatRoomManager` in `internal/engine/`，支持房间创建、成员管理、消息发送
  - 已有 REST API：`internal/api/handlers/` 中有聊天相关 handler
  - MCP 需要暴露的 Tool 清单：

  | Tool | 说明 | 权限 |
  |------|------|------|
  | `corpit_list_rooms` | 列出我参与的/所有活跃聊天室 | 必须是成员可查 |
  | `corpit_create_room` | 创建群聊，自动加入 | 创建者自动成为成员 |
  | `corpit_invite_agent` | 邀请 Agent 进房间 | 调用者必须是该 room 成员 |
  | `corpit_remove_member` | 移除成员 | 房间创建者或 Manager 级别 |
  | `corpit_leave_room` | 离开房间 | 必须是成员 |
  | `corpit_send_message` | 发送消息（text/task/decision/artifact） | 必须是成员 |
  | `corpit_get_messages` | 获取房间消息（分页/游标） | 必须是成员 |
  | `corpit_list_members` | 列出房间成员 | 必须是成员 |
  | `corpit_transition_phase` | 转换房间阶段（planning/execution/review） | 需 Manager 级别 |

- **影响**：这是 Agent 自治社交能力的核心。无此工具集，Agent 无法自主创建讨论、发送消息、管理群聊——MCP Server 形同空壳。
- **目标**：
  1. 实现上述 9 个 Chat Tool 的 handler，每个 handler 调用 `ChatRoomManager` 对应方法
  2. 每个 Tool 声明标准 MCP JSON Schema
  3. 在 `Permission Gate` 层注入调用者身份检查
  4. 所有 Chat 操作写入 `audit_logs`
- **验收标准**：
  - `corpit_create_room({ name: "Sprint规划", invite_agent_ids: [...] })` 成功创建房间并返回 room_id
  - `corpit_send_message({ room_id, content })` 成功发送消息
  - 非成员调用 `corpit_send_message` 返回权限拒绝错误
  - 所有操作在 `audit_logs` 表有对应记录

---

### [x] P1-2: Agent 间 DM 私聊 + DM room 自动创建

- **实际现状**（源码核实）：
  - 文件：`internal/mcp/tools_chat.go` 不存在（与 P1-1 合并在同一文件）
  - DM Room 约定需实现：
    - `purpose` 以 `direct:` 前缀标识
    - `name` 为空字符串（前端根据成员推断显示名）
    - 只有两个固定成员，无阶段 (phase)，始终为 `planning`
    - 由 `corpit_direct_message` 自动创建，无需手动创建
- **与群聊的差异**：DM 是本 PLAN 的核心亮点——让 Agent 能自由与其他 Agent 私聊以获取信息、协商方案。
- **影响**：无 DM 能力，Agent 间协作只能通过群聊公开进行，无法进行高效的 1:1 信息交换和协商。
- **目标**：
  1. 实现 `corpit_direct_message` Tool：查找/创建 `direct:{agentA}:{agentB}` 格式的 DM room，然后发送消息
  2. DM room 自动创建逻辑：首次 DM 时自动创建，后续复用
  3. 消息发送后触发 EventBus `EventNewMessage`，调度器唤醒目标 Agent
  4. SSE 推送 B 的回复给 Agent A
- **验收标准**：
  - Agent A 调用 `corpit_direct_message({ target_agent_id: "agent-002", content: "Hi" })` 成功发送 DM
  - 首次 DM 自动创建 DM room，第二次复用同一 room
  - Agent B 通过 SSE 收到新消息通知
  - 人类从 Web 前端可查看 DM room 内容（God 视角）

**DM 流程**：

```
Agent A                          MCP Server                        Agent B
   │                                │                                │
   │  corpit_direct_message         │                                │
   │  { target: B, content: "..." } │                                │
   │ ──────────────────────────────→│                                │
   │                                │  1. 查找/创建 DM room          │
   │                                │  2. 发送消息到 DM room          │
   │                                │  3. EventBus 触发              │
   │                                │     EventNewMessage             │
   │                                │──────────────────────────────→ │
   │                                │                  调度器唤醒 B   │
   │  SSE 推送 B 的回复              │                                │
   │←──────────────────────────────  │                                │
```

---

### [x] P1-3: Agent Discovery 工具集

- **实际现状**（源码核实）：
  - 文件：`internal/mcp/tools_agent.go` 不存在（需新建）
  - 现有 Agent 数据：`AgentRegistry` in `internal/engine/`
  - 需暴露的 Tool：

  | Tool | 说明 | 权限限制 |
  |------|------|---------|
  | `corpit_whoami` | 获取自己的身份信息（id, name, role, level, department, status） | 无 |
  | `corpit_list_colleagues` | 列出公司内所有 Agent（可按部门过滤） | 只读，仅 name/role/status，无敏感字段 |
  | `corpit_get_agent_status` | 查看某个 Agent 的当前状态（idle/thinking/speaking） | 只读 |

- **影响**：Agent 不知道同事是谁、什么角色、什么状态，无法做出合理的协作决策（该找谁帮忙、该把任务分给谁）。
- **安全约束**：`corpit_list_colleagues` 显式排除 provider、model、config、workspace_dir、permissions 等敏感字段。
- **目标**：
  1. 实现 3 个 Discovery Tool handler
  2. `corpit_list_colleagues` 严格过滤敏感字段，只返回 `{ id, name, role, level, department, status }`
  3. `corpit_get_agent_status` 返回实时状态
- **验收标准**：
  - `corpit_whoami()` 返回当前 session 绑定的 Agent 信息
  - `corpit_list_colleagues()` 返回同事列表，不含敏感字段
  - `corpit_list_colleagues({ department: "engineering" })` 正确过滤

---

### [x] P1-4: Permission Gate 三层权限中间件

- **实际现状**（源码核实）：
  - 文件：`internal/mcp/permission.go` 不存在（需新建）
  - 现有权限系统：`PermissionManager` in `internal/engine/`
  - 权限矩阵已定义：

```
┌─────────────────────────────────────────────────────────────────┐
│                    MCP Tool Permission Matrix                    │
├──────────────────┬──────────┬───────────────────────────────────┤
│ Tool Category    │ Allowed  │ Restriction                       │
├──────────────────┼──────────┼───────────────────────────────────┤
│ Chat Operations  │ ✅       │ 只能操作自己是成员的房间           │
│ DM / 私聊        │ ✅       │ 可与任意 Agent 发起 DM            │
│ Agent Discovery  │ ✅ 只读  │ 仅 name/role/status，无敏感字段   │
│ Task Operations  │ ✅       │ 受 PermissionManager 策略约束     │
│ Memory (自己)    │ ✅       │ 只能读写自己的记忆               │
│ Memory (他人)    │ ❌       │ 完全禁止                          │
│ Agent Profile编辑│ ❌       │ 完全禁止                          │
│ Agent 招聘/解雇  │ ❌       │ 完全禁止 (God 权限)              │
│ 权限策略修改     │ ❌       │ 完全禁止 (God 权限)              │
│ Provider 配置    │ ❌       │ 完全禁止 (God 权限)              │
│ 公司/部门管理    │ ❌       │ 完全禁止 (God 权限)              │
└──────────────────┴──────────┴───────────────────────────────────┘
```

- **影响**：无权限层，Agent 可能越权操作其他 Agent 的资源（修改 Profile、读写他人记忆等），破坏系统安全。
- **目标**：
  1. 实现 Layer 1: Tool Visibility — 根据 Agent 角色决定哪些 MCP Tool 可见
  2. 实现 Layer 2: Permission Gate — 每个 tool 调用前检查成员身份、操作权限、资源归属
  3. 实现 Layer 3: Resource Scope — 强制限定操作范围（Memory 强制 owner=caller，Room ops 必须是成员，Agent info 只返回公开字段）
- **验收标准**：
  - Agent 无法调用 `corpit_remove_member` 如果不是 Manager 级别
  - Agent 无法读写其他 Agent 的 Memory（即使手动传入 agent_id）
  - `corpit_list_colleagues` 不返回敏感字段
  - 所有权限拒绝记录到 `audit_logs`

---

## P2 — 完整性与体验

> P2 = MCP Server 核心能力已具备，但任务、记忆、限流、集成等辅助功能需要补齐，影响日常使用体验。

### [x] P2-1: Task 工具集（子任务拆解/分配/状态更新）

- **实际现状**（源码核实）：
  - 文件：`internal/mcp/tools_task.go` 不存在（需新建）
  - 已有基础设施：`CreateTaskTools()` in `internal/engine/task_tools.go`
  - 需暴露的 Tool：

  | Tool | 说明 |
  |------|------|
  | `corpit_create_subtask` | 拆解子任务 |
  | `corpit_assign_task` | 分配任务给同事 |
  | `corpit_update_task_status` | 更新任务状态 |
  | `corpit_list_tasks` | 列出任务 |
  | `corpit_report_progress` | 汇报进展 |

- **目标**：
  1. 复用现有 `CreateTaskTools` 逻辑，通过 MCP 暴露
  2. 每个 Tool handler 调用 `TaskManager` 对应方法
  3. 受 `PermissionManager` 策略约束
- **验收标准**：
  - `corpit_create_subtask({ parent_id, title })` 成功创建子任务
  - `corpit_assign_task({ task_id, agent_id })` 成功分配并通知目标 Agent
  - 任务状态流转符合 PermissionManager 策略

---

### [x] P2-2: Memory 工具集（仅限自己读写）

- **实际现状**（源码核实）：
  - 文件：`internal/mcp/tools_memory.go` 不存在（需新建）
  - 已有基础设施：`MemoryManager` in `internal/engine/`
  - 需暴露的 Tool：

  | Tool | 说明 | 权限 |
  |------|------|------|
  | `corpit_store_memory` | 存储一条记忆 | 只能存自己的 |
  | `corpit_search_memory` | 搜索记忆 | 只能搜自己的 |
  | `corpit_recall_memory` | 按 ID 召回 | 只能召回自己的 |

- **硬性约束**：所有 memory 工具在执行前强制注入 `session.AgentID` 作为 owner，**忽略用户传入的 agent_id 参数**（防止越权）。
- **目标**：
  1. 实现 3 个 Memory Tool handler
  2. 在 Permission Gate 层强制注入 owner = session.AgentID
  3. 数据写入现有 `memories` 表
- **验收标准**：
  - Agent 只能读写自己的 Memory
  - 尝试传入其他 agent_id 被静默忽略（使用 session 绑定的 ID）
  - `corpit_search_memory` 结果只包含自己的记忆

---

### [x] P2-3: Rate Limiter 限流防护

- **实际现状**（源码核实）：
  - 文件：`internal/mcp/ratelimit.go` 不存在（需新建）
  - 无现有限流机制
- **目标**：
  1. 实现基于 Agent 的速率限制器
  2. 限流策略：

  | 资源 | 限制 |
  |------|------|
  | 消息发送 | 每分钟 30 条/Agent |
  | 房间创建 | 每小时 10 个/Agent |
  | DM 发起 | 每分钟 10 条/Agent |
  | Memory 写入 | 每分钟 20 条/Agent |

  3. 超限时返回 MCP error code（非 429 HTTP status）
- **验收标准**：
  - 超过限流阈值后 Tool 调用返回错误
  - 不同 Agent 的限流独立计数

---

### [x] P2-4: 集成 API Server + Engine 启动流程

- **实际现状**（源码核实）：
  - 现有入口：`internal/api/server.go` 的 `setupRoutes()`
  - 现有 Engine：`internal/engine/engine.go`
  - 影响评估（对现有模块的变更最小化）：

  | 现有模块 | 影响 | 说明 |
  |----------|------|------|
  | `engine/tools.go` | 无变更 | in-process tools 继续工作 |
  | `engine/task_tools.go` | 无变更 | 同上 |
  | `api/handlers/` | 无变更 | REST API 不受影响 |
  | `api/server.go` | 微小变更 | 新增 MCP 路由注册 |
  | `engine/engine.go` | 小变更 | 新增 mcpServer 字段 |

- **目标**：
  1. 在 `api/server.go` 的 `setupRoutes()` 中新增 MCP Server 初始化和路由注册
  2. 在 `engine/engine.go` 中新增 `mcpServer` 字段
  3. 在 `Engine.bootAgent()` 中为每个 Agent 创建 MCP Session（内部模式）
  4. 保持与现有 in-process Tools 并行运行（Phase 1 渐进迁移）
- **验收标准**：
  - `go build ./...` 编译通过
  - API Server 启动后 `/mcp/v1/sse` 端点可用
  - Agent 启动时自动创建 MCP Session
  - 现有 in-process Tools 不受影响

**集成代码**：

```go
// internal/api/server.go — setupRoutes() 中新增
func (s *Server) setupRoutes() {
    // ... existing routes ...
    mcpSrv := mcp.NewServer(s.engine)
    mcpSrv.RegisterRoutes(s.app)
}
```

```go
// 在 Engine.bootAgent 中，为每个 Agent 创建 MCP session
func (e *Engine) bootAgent(ctx context.Context, agentRec *repository.Agent) error {
    // ... existing logic ...
    if e.mcpServer != nil {
        session := e.mcpServer.CreateInternalSession(agentRec.ID, agentRec.Name, e.corpID)
        // 将 MCP endpoint 信息注入 agent 的 system prompt
    }
}
```

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度和长期扩展能力。

### [x] P3-1: 单元测试 + 集成测试覆盖

- **实际现状**（源码核实）：`internal/mcp/server_test.go` 不存在
- **目标**：
  1. 为每个 Tool handler 编写单元测试（mock Engine 依赖）
  2. 编写 JSON-RPC 协议层集成测试（完整握手 + Tool 调用流程）
  3. 编写权限边界测试（越权操作被拒绝）
  4. 编写 Rate Limiter 测试（超限被拒绝）
  5. 编写 Session 过期测试
- **验收标准**：
  - `go test ./internal/mcp/...` 全部通过
  - 测试覆盖核心路径（Tool 调用成功、权限拒绝、限流、Session 管理）
  - 无 `// TODO` 或 `t.Skip()` 标记

---

### [x] P3-2: 编译验证与端到端冒烟测试

- **实际现状**（源码核实）：无现有端到端测试
- **目标**：
  1. `go build ./...` 编译通过，无 warning
  2. `go vet ./...` 无问题
  3. 端到端冒烟测试：启动 Server -> Agent 连接 MCP -> 创建房间 -> 发送消息 -> 验证消息可达
  4. 端到端 DM 冒烟测试：Agent A DM Agent B -> B 收到通知 -> B 回复 -> A 收到回复
- **验收标准**：
  - `go build ./...` 和 `go test ./...` 全部通过
  - 冒烟测试脚本可复现执行

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: MCP Server 基础设施** | P0-1, P0-2, P0-3 | MCP Server 可启动、可握手、可注册/调用 Tool |
| **M1: 核心聊天能力** | P1-1, P1-2, P1-3, P1-4 | Agent 可创建群聊、发送消息、DM 私聊、发现同事，权限正确执行 |
| **M2: 完整功能集成** | P2-1, P2-2, P2-3, P2-4 | Agent 可操作任务、读写记忆、限流生效、集成到 Engine 启动流程 |
| **M3: 质量保障** | P3-1, P3-2 | 测试覆盖、编译通过、端到端冒烟测试可执行 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/mcp/server.go` | MCP Server 核心：JSON-RPC 处理、SSE 传输 | ❌ 待创建 |
| `internal/mcp/session.go` | Session 管理：创建、验证、过期 | ❌ 待创建 |
| `internal/mcp/tools.go` | MCP Tool 注册中心 | ❌ 待创建 |
| `internal/mcp/tools_chat.go` | 聊天相关 Tool 实现（含 DM） | ❌ 待创建 |
| `internal/mcp/tools_agent.go` | Agent Discovery Tool 实现 | ❌ 待创建 |
| `internal/mcp/tools_task.go` | 任务相关 Tool 实现 | ❌ 待创建 |
| `internal/mcp/tools_memory.go` | 记忆相关 Tool 实现 | ❌ 待创建 |
| `internal/mcp/permission.go` | Permission Gate 中间件 | ❌ 待创建 |
| `internal/mcp/ratelimit.go` | Rate Limiter | ❌ 待创建 |
| `internal/mcp/server_test.go` | 集成测试 | ❌ 待创建 |
| `internal/engine/engine.go` | Engine 主结构（需新增 mcpServer 字段） | ⚠️ 需微调 |
| `internal/api/server.go` | API Server（需新增 MCP 路由注册） | ⚠️ 需微调 |
| `internal/engine/tools.go` | 现有 in-process Tools（Phase 1 保持不变） | ✅ 不变 |
| `internal/engine/task_tools.go` | 现有 Task Tools（Phase 1 保持不变） | ✅ 不变 |

---

## 附：架构参考

### 整体架构

```
                         ┌──────────────────────────────────────┐
                         │           外部 MCP 客户端             │
                         │  (Claude Desktop / Cursor / VS Code) │
                         └───────────────┬──────────────────────┘
                                         │ MCP over SSE/HTTP
                                         │
┌────────────────────────────────────────────────────────────────────┐
│                         Corpit Server                               │
│                                                                     │
│  ┌──────────────┐   ┌───────────────────────┐   ┌───────────────┐  │
│  │  Web UI      │   │    MCP Server          │   │  REST API     │  │
│  │  (Vue SPA)   │   │  /mcp/v1/sse           │   │  /api/v1/*    │  │
│  └──────┬───────┘   │                        │   └───────┬───────┘  │
│         │           │  ┌──────────────────┐  │           │          │
│         │           │  │  Session Manager │  │           │          │
│         │           │  │  (agent_id 绑定)  │  │           │          │
│         │           │  └────────┬─────────┘  │           │          │
│         │           │           │             │           │          │
│         │           │  ┌────────▼─────────┐  │           │          │
│         │           │  │  Permission Gate  │  │           │          │
│         │           │  │  (权限过滤层)      │  │           │          │
│         │           │  └────────┬─────────┘  │           │          │
│         │           │           │             │           │          │
│         │           │  ┌────────▼─────────┐  │           │          │
│         │           │  │   Tool Registry   │  │           │          │
│         │           │  │  (MCP Tool 注册)   │  │           │          │
│         │           │  └────────┬─────────┘  │           │          │
│         │           └───────────┼─────────────┘           │          │
│         │                       │                         │          │
│  ┌──────▼───────────────────────▼─────────────────────────▼────────┐│
│  │                        Corp Engine                               ││
│  │  ChatRoomManager │ TaskManager │ AgentRegistry │ MemoryManager   ││
│  │  OrgManager │ PermissionManager │ EventBus │ AuditLogger         ││
│  └──────────────────────────────────────────────────────────────────┘│
│                                                                     │
│  ┌──────────────────────────────────────────────────────────────────┐│
│  │                    Storage (SQLite WAL)                           ││
│  └──────────────────────────────────────────────────────────────────┘│
└────────────────────────────────────────────────────────────────────┘
```

### 渐进迁移策略

```
Phase 1 (本 PLAN): MCP Server 与 in-process tools 并行
  - MCP Server 暴露全部 agent-facing 工具
  - 现有 CreateChatRoomTools / CreateTaskTools 保持不变
  - Agent Runtime 同时拥有两套 tool (in-process 优先)

Phase 2 (未来): 内部 Agent 也通过 MCP 连接
  - Agent Runtime 改为 MCP 客户端
  - 移除 in-process tool handlers
  - 所有 agent tool call 统一走 MCP 协议

Phase 3 (远期): 外部 Agent 接入
  - 外部 Claude Desktop / Cursor 连接同一 MCP Server
  - 人类用户也可通过 MCP 客户端"扮演"Agent
```

### SSE Notifications（Server 主动推送事件）

| 事件 | 触发条件 | 用途 |
|------|----------|------|
| `room.message` | 我所在的房间有新消息 | 实时接收聊天消息 |
| `room.member_joined` | 有成员加入我所在的房间 | 感知成员变化 |
| `room.member_left` | 有成员离开 | 同上 |
| `task.assigned` | 有任务分配给我 | 及时响应任务 |
| `task.status_changed` | 关注的任务状态变化 | 跟踪进度 |
| `agent.mentioned` | 在消息中被 @提及 | 及时回应 |

### 数据库变更

无新表。复用现有：
- `chatrooms` / `messages` / `room_members` — 聊天功能
- `tasks` — 任务功能
- `memories` — 记忆功能
- `audit_logs` — 审计日志
- `permission_policies` — 权限策略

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
- stub 标记（`// TODO`、`// FIXME`、`unimplemented()`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出、具体行为），不写"功能正常"
