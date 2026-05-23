# Corpit TODO — 2026-04-02 — Gap Closure（缺口闭合）

> **前置**: Phase 1–5 已有代码骨架
> **目标**: 将 7 个已识别的差距逐一闭合，使系统达到端到端可运行状态

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
    task_p2_1[P2-1: Shell 补全 kick/invite/mute/unmute 命令]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: Agent Runtime 上下文字段补全]@{ priority: Very High }
    task_p0_2[P0-2: Provider 流式输出实现]@{ priority: Very High }
    task_p0_3[P0-3: Scheduler 对接 Config]@{ priority: Very High }
    task_p1_1[P1-1: WebSocket 实时事件推送]@{ priority: High }
    task_p1_2[P1-2: Memory 多层级作用域查询]@{ priority: High }
    task_p2_2[P2-2: REST API 补全 POST /corps 与 POST /departments]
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

Phase 1–5 为 Corpit 搭建了代码骨架，但经过全面审查发现 7 处关键缺口：部分核心结构体缺少必要字段、流式输出仅有接口无实现、WebSocket 是纯占位、Shell 缺少交互命令、REST 端点不完整、Memory 无法跨层级查询、Scheduler 未读取配置。本 TODO 逐一闭合这些差距，使系统达到端到端可运行。

**实测基准**：

| 场景 | 当前状态 | 目标 |
|------|---------|------|
| `go build ./...` | 编译通过（骨架） | 编译通过（功能完整） |
| `go test ./...` | 基础测试通过 | 全量测试通过 |
| Agent 上下文感知 | Runtime 仅持有 Profile/Status | 可感知 Room/Workspace/Permissions/EventBus |
| Provider 流式 | 仅 `QuerySync` | OpenAI/Ollama 实现 `QueryStream` |
| WebSocket `/ws` | 返回 JSON 占位提示 | 真实连接 + 事件推送 |
| Shell 命令 | 缺 kick/invite/mute/unmute | 全部可用 |
| REST 端点 | 缺 POST /corps、POST /departments | 返回 201 |
| Memory 查询 | 单层 scope | 跨层级 agent→room→dept→corp |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/ -name "*.go" | xargs grep -l "<关键词>" | head -30

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/agent/runtime.go internal/engine/engine.go internal/engine/scheduler.go
wc -l internal/provider/openai.go internal/provider/ollama.go
wc -l internal/api/handlers/handlers.go internal/api/server.go
wc -l internal/cli/shell.go internal/memory/manager.go

# 3. 确认 stub 标记
grep -rn "stub\|TODO\|FIXME\|unimplemented\|Phase [0-9]\|placeholder" internal/ --include="*.go" | head -30

# 4. 确认测试覆盖
grep -rn "func Test\|func TestMain\|t\.Run" internal/ --include="*_test.go" | wc -l

# 5. 确认接口定义
grep -rn "type.*interface\s*{" internal/ --include="*.go"

# 6. 确认 StreamingProvider 接口
grep -n "StreamingProvider\|QueryStream\|StreamCallback" internal/provider/*.go
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 核心结构体缺少必要字段或核心功能仅有接口无实现，阻塞端到端可运行。

### [x] P0-1: Agent Runtime 上下文字段补全

- **实际现状**（源码核实）：
  - 文件：`internal/agent/runtime.go`
  - `Runtime` 只持有 `Profile`, `Status`, `provider`, `memMgr`, `logger`
  - Agent 无法感知自己当前所在的聊天室、工作空间路径、权限、收件箱或事件总线
  - `Engine.bootAgent()` 创建 Runtime 后无上下文注入
- **影响**：Agent 在运行时无法获取任何执行上下文，后续 Gap（mute、WebSocket 等）均依赖此基础设施
- **目标**：
  1. 在 `Runtime` 中增加上下文字段：`WorkspaceDir`, `CurrentRoom`, `Permissions`, `Inbox`, `EventBus`
  2. 新增 `InboxMessage` 类型
  3. 提供 `With*` 方法注入，不破坏现有构造函数签名
  4. `Engine.bootAgent()` 调用 `With*` 方法注入上下文

  ```go
  type Runtime struct {
      // 现有
      Profile  Profile
      Status   AgentStatus
      provider provider.AIProvider
      memMgr   *memory.Manager
      logger   *slog.Logger

      // 新增上下文
      WorkspaceDir string           // 工作空间路径
      CurrentRoom  string           // 当前所在 room ID
      Permissions  []string         // 该 agent 拥有的权限标签
      Inbox        chan InboxMessage // 异步收件箱
      EventBus     *engine.EventBus // 事件总线引用 (仅用于发布)
  }

  type InboxMessage struct {
      From    string
      Content string
      Type    string // "direct", "mention", "system"
  }
  ```

  注入时机：`Engine.bootAgent()` 在创建 Runtime 后调用 `rt.WithWorkspace(...)`, `rt.WithEventBus(...)` 等。

- **改动文件**：
  - `internal/agent/runtime.go` — 增加字段 + With 方法
  - `internal/engine/engine.go` `bootAgent()` — 调用 With 方法注入
- **验收标准**：`go build ./...` 编译通过；Agent Runtime 可通过 `rt.CurrentRoom`, `rt.WorkspaceDir` 等字段获取上下文；相关单元测试通过

---

### [x] P0-2: Provider 流式输出实现

- **实际现状**（源码核实）：
  - 文件：`internal/provider/provider.go` — `AIProvider` 接口已有 `Close()` 方法，`StreamingProvider` 接口已定义（含 `QueryStream`），`StreamCallback` 类型已定义
  - 文件：`internal/provider/openai.go` — 仅有 `QuerySync`，无流式实现
  - 文件：`internal/provider/ollama.go` — 仅有 `QuerySync`，无流式实现
  - `ClaudeProvider` 通过 SDK 已内部处理流式，暂不需额外实现
- **影响**：Agent 对话无法实时流式输出，用户体验差；`StreamingProvider` 接口形同虚设
- **目标**：
  1. OpenAI Provider 实现 `QueryStream`：请求中 `"stream": true`，逐行读取 SSE `data:` 前缀
  2. Ollama Provider 实现 `QueryStream`：请求中 `"stream": true`，逐行读取 NDJSON

  ```go
  // OpenAI
  func (p *OpenAIProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, cb StreamCallback) ([]ProviderMessage, error)

  // Ollama
  func (p *OllamaProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, cb StreamCallback) ([]ProviderMessage, error)
  ```

- **改动文件**：
  - `internal/provider/openai.go` — 新增 `QueryStream`
  - `internal/provider/ollama.go` — 新增 `QueryStream`
- **验收标准**：OpenAI 和 Ollama Provider 均实现 `StreamingProvider` 接口；`go build ./...` 编译通过；流式回调可正确接收增量 token

---

### [x] P0-3: Scheduler 对接 Config

- **实际现状**（源码核实）：
  - 文件：`internal/engine/scheduler.go` — `RoomScheduler` 有 `maxTurns` 但不从 config 读取
  - 无 think timeout 和 idle timeout 实现
  - `config.SchedulerConfig` 已定义三个字段：`max_turns_per_room`（默认 50）、`agent_think_timeout`（默认 "120s"）、`idle_room_timeout`（默认 "30m"）
  - `Engine.StartConversation()` 未读取 `Config.Scheduler` 构建 scheduler 参数
- **影响**：Scheduler 无法按配置控制轮次上限、思考超时和空闲超时，系统行为不可控
- **目标**：
  1. `Engine.StartConversation()` 读取 `Config.Scheduler` 构建 `RoomConversationConfig`
  2. `RoomScheduler.invokeAgent()` 使用 `context.WithTimeout` 设置 think timeout
  3. `RoomScheduler.loop()` 跟踪最后消息时间，超过 idle timeout 自动结束
- **改动文件**：
  - `internal/engine/engine.go` `StartConversation()` — 从 config 构建 scheduler 参数
  - `internal/engine/scheduler.go` — 增加 `thinkTimeout`, `idleTimeout` 字段 + 对应逻辑
- **验收标准**：Scheduler 的 `max_turns`, `think_timeout`, `idle_timeout` 从 config 读取；超时行为符合配置预期

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现（实时协作、智能记忆等）。

### [x] P1-1: WebSocket 实时事件推送

- **实际现状**（源码核实）：
  - 文件：`internal/api/handlers/handlers.go` — `WebSocketStream` handler 返回一个 JSON 占位提示，无真实 WebSocket 连接
  - 文件：`internal/api/server.go` — 路由存在但指向占位 handler
  - 无 `ws.go` 文件
- **影响**：前端/客户端无法实时接收 Room 事件和 Agent 状态变更，实时协作能力为零
- **目标**：
  1. 新建 `internal/api/handlers/ws.go`，使用 Fiber v3 的 WebSocket 支持
  2. 客户端连接 `ws://host/api/v1/ws?types=room.message,agent.status_change`
  3. 服务端订阅 EventBus，过滤匹配的事件类型
  4. 将事件 JSON 序列化后写入 WebSocket
  5. 客户端断开时 Unsubscribe

  ```
  WSEvent {
      type:      string   // EventType
      timestamp: string   // RFC3339
      data:      any      // 事件 payload
      room_id:   string
      agent_id:  string
  }
  ```

  **依赖**：
  - `github.com/gofiber/contrib/websocket` (Fiber v3 WebSocket adaptor)
  - 若不引入额外依赖，使用 Fiber 内置 SSE 作为降级方案

- **改动文件**：
  - `internal/api/handlers/ws.go` (新建)
  - `internal/api/handlers/handlers.go` — 删除占位 `WebSocketStream`
  - `internal/api/server.go` — 路由更新
- **验收标准**：WebSocket `/ws` 端点可建立真实连接并接收事件；客户端断开后服务端正确 Unsubscribe；`go build ./...` 编译通过

---

### [x] P1-2: Memory 多层级作用域查询

- **实际现状**（源码核实）：
  - 文件：`internal/memory/manager.go` — `Manager.Store()` 只写单层 scope，`Search()` 只搜索指定的 scope
  - Agent 无法穿透查找其所在 department 或 corp 级别的记忆
- **影响**：Agent 只能访问自身 scope 的记忆，无法获取部门/公司级别的共享知识，智能协作能力受限
- **目标**：
  1. 新增 `SearchHierarchical` 方法，按 scope 层级依次搜索并合并结果
  2. 搜索顺序：`agent` → `room` → `department` → `corp`
  3. 每层最多取 `limit/层数` 条，去重后返回

  ```go
  func (m *Manager) SearchHierarchical(ctx context.Context, agentID, deptID, corpID, query string, limit int) ([]SearchResult, error)
  ```

  Agent 的 recall 工具在调用时可选择使用此方法。

- **改动文件**：
  - `internal/memory/manager.go` — 新增 `SearchHierarchical`
- **验收标准**：`memory.SearchHierarchical` 可跨层级搜索；结果按 scope 层级优先级排列；去重逻辑正确；`go test ./internal/memory/...` 通过

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（命令缺失、端点不完整），影响日常使用体验。

### [ ] P2-1: Shell 补全 kick/invite/mute/unmute 命令

- **实际现状**（源码核实）：
  - 文件：`internal/cli/shell.go` — 缺少 `kick`, `invite`, `mute`, `unmute` 命令
  - `ChatRoomManager` 已实现 `KickMember()` 和 `InviteToRoom()`，但 Shell 未暴露
  - `mute/unmute` 没有后端实现
- **缺失部分**：
  - Shell 命令注册：`kick`, `invite`, `mute`, `unmute` 四个命令未在 help 和 dispatcher 中注册
  - 后端 mute 逻辑：`RoomScheduler` 中无 muted agent 过滤机制
- **目标**：

  | 命令 | 语法 | 调用 |
  |------|------|------|
  | `kick` | `kick <agent-name>` (需在 room 中) | `ChatRoomManager.KickMember(roomID, agentID, "human")` |
  | `invite` | `invite <agent-name>` (需在 room 中) | `ChatRoomManager.InviteToRoom(roomID, agentID, "human")` |
  | `mute` | `mute <agent-name>` | Scheduler 跳过该 agent |
  | `unmute` | `unmute <agent-name>` | 取消跳过 |

  **mute/unmute 实现**：在 `RoomScheduler` 中维护一个 `mutedAgents map[string]bool`，`NextSpeaker` 过滤 muted agents。

- **改动文件**：
  - `internal/cli/shell.go` — 新增 `cmdKick`, `cmdInvite`, `cmdMute`, `cmdUnmute` + help 更新
  - `internal/engine/scheduler.go` — 增加 `Mute`/`Unmute` + 过滤逻辑
- **验收标准**：`shell` 中 `kick`, `invite`, `mute`, `unmute` 命令可用；help 输出包含新命令；muted agent 不会被 Scheduler 选中发言

---

### [x] P2-2: REST API 补全 POST /corps 与 POST /departments

- **实际现状**（源码核实）：
  - 文件：`internal/api/server.go` — 路由中无 `POST /corps` 和 `POST /departments`
  - 文件：`internal/api/handlers/handlers.go` — 无对应 handler 函数
  - 底层 Repo 已有 `Create` 方法（`CorpRepo.Create`, `DeptRepo.Create`）
- **缺失部分**：仅缺 HTTP 层（handler + 路由），底层已就绪
- **目标**：

  | 方法 | 路径 | 功能 |
  |------|------|------|
  | `POST /api/v1/corps` | 创建新公司 | 调用 `CorpRepo.Create` |
  | `POST /api/v1/departments` | 创建新部门 | 调用 `DeptRepo.Create` |

  请求体采用与现有 DTO 一致的 JSON 格式。

- **改动文件**：
  - `internal/api/handlers/handlers.go` — 新增 `CreateCorp`, `CreateDepartment`
  - `internal/api/server.go` — 增加路由
- **验收标准**：`POST /corps` 和 `POST /departments` 返回 201；请求体校验失败返回 400；`go build ./...` 编译通过

---

## 实现顺序

```
1. P0-1 (Agent Runtime 字段)   — 基础设施, 后续依赖
2. P0-3 (Scheduler config)    — 与 P0-1 同层, 无依赖
3. P1-2 (Memory 层级查询)      — 独立模块
4. P0-2 (Provider 流式)        — 独立模块
5. P2-1 (Shell 命令)           — 依赖 P0-1 mute 功能
6. P2-2 (REST 端点)            — 独立
7. P1-1 (WebSocket)            — 最复杂, 最后实现
```

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 基础设施就绪** | P0-1, P0-3 | `go build ./...` 通过；Runtime 字段可访问；Scheduler 从 config 读取参数 |
| **M1: 核心能力闭合** | P0-2, P1-2 | Provider 流式可用；Memory 可跨层级搜索 |
| **M2: 交互体验补全** | P2-1, P2-2 | Shell 4 个新命令可用；REST 2 个新端点返回 201 |
| **M3: 实时推送就绪** | P1-1 | WebSocket 可建立连接并推送事件 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/agent/runtime.go` | Agent Runtime 上下文 | ⚠️ 缺上下文字段 |
| `internal/engine/engine.go` | Engine 主循环 + bootAgent | ⚠️ bootAgent 缺上下文注入 |
| `internal/engine/scheduler.go` | RoomScheduler | ⚠️ 有 maxTurns 但未从 config 读取；无 mute 逻辑 |
| `internal/provider/provider.go` | AIProvider + StreamingProvider 接口 | ✅ 接口已定义 |
| `internal/provider/openai.go` | OpenAI Provider | ⚠️ 缺 QueryStream |
| `internal/provider/ollama.go` | Ollama Provider | ⚠️ 缺 QueryStream |
| `internal/api/handlers/handlers.go` | REST API handlers | ⚠️ 缺 CreateCorp/CreateDepartment |
| `internal/api/handlers/ws.go` | WebSocket handler | ❌ 文件不存在 |
| `internal/api/server.go` | 路由注册 | ⚠️ 缺 3 条路由 |
| `internal/cli/shell.go` | Shell 命令 | ⚠️ 缺 4 个命令 |
| `internal/memory/manager.go` | Memory 管理器 | ⚠️ 缺 SearchHierarchical |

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
- stub 标记（`// Phase X stub`、`// TODO`、`// FIXME`、`// placeholder`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出、HTTP 状态码），不写"功能正常"
