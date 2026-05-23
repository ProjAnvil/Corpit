# Corpit TODO — 2026-04-11 — Supervised Permission（受监督权限）

> **如何使用本 TODO**
> 1. 按"源码核实清单"确认实际状态后再填写条目。
> 2. 状态标记规则见末尾"状态约定"。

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
    task_p0_1[P0-1: ToolApprovalManager 核心逻辑]@{ priority: Very High }
    task_p0_2[P0-2: EventBus 新事件类型]@{ priority: Very High }
    task_p0_3[P0-3: Config 新字段 & 常量]@{ priority: Very High }
    task_p0_4[P0-4: Provider 层回调接口]@{ priority: Very High }
    task_p0_5[P0-5: Claude Provider 集成 CanUseTool]@{ priority: Very High }
    task_p0_6[P0-6: Engine struct 字段]@{ priority: Very High }
    task_p1_1[P1-1: Engine 初始化 & bootAgent 集成]@{ priority: High }
    task_p1_2[P1-2: API 端点 — 审批操作]@{ priority: High }
    task_p1_3[P1-3: SSE 事件推送]@{ priority: High }
    task_p1_4[P1-4: 单元测试 — ToolApprovalManager]@{ priority: High }
    task_p1_5[P1-5: 前端：聊天气泡审批按钮]@{ priority: High }
    task_p1_6[P1-6: 前端：Agent 设置页权限历史 tab]@{ priority: High }
    task_p2_1[P2-1: 设计文档更新]@{ priority: Medium }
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

> **动机**：当前 Corpit 所有 Agent 的工具权限是全自动决策的（`PermissionModeAcceptEdits`），
> 没有途径让人类用户在 Agent 执行危险操作前进行确认。用户需要一种 "supervised" 模式，
> 让 Agent 在调用工具前暂停，等待人类通过 Web UI 做出 Allow / Deny / Always Allow / Always Deny 决策。

**当前权限决策链**：

```
AI 请求工具 → Claude CLI → PermissionModeAcceptEdits (自动批准 CWD 内) → 执行
                                                                        ↓
                                                   CWD 外 → 自动拒绝 (无人类参与)
```

**Claude Agent SDK 能力**（`v0.1.55`）：

```go
type CanUseToolFunc func(toolName string, input map[string]interface{},
    ctx ToolPermissionContext) (PermissionResult, error)
```

- 当 `PermissionMode = "default"` 时，CLI 对危险操作触发 `can_use_tool` 请求
- SDK 调用 `CanUseTool` 回调，回调可返回 `PermissionResultAllow` 或 `PermissionResultDeny`
- 回调在 SDK goroutine 中执行，阻塞不影响其他 Agent

**关键约束**：

- `CanUseTool` 回调是阻塞式的 — 适合 channel-based 等待
- 每个 Agent 独立的 goroutine — 阻塞单个 Agent 不影响整体
- EventBus → SSE 通道已就绪 — 可把审批请求推送到前端
- 需要超时保护 — 防止无人审批时 Agent 永久挂起

**架构总览**：

```
┌──────────────────────────────────────────────────────────────────┐
│  Claude CLI                                                       │
│    ↓ can_use_tool 请求                                            │
├──────────────────────────────────────────────────────────────────┤
│  Claude Agent SDK (CanUseTool callback)                           │
│    ↓ 调用 ToolApprovalCallback                                   │
├──────────────────────────────────────────────────────────────────┤
│  ToolApprovalManager.RequestApproval()                            │
│    1. 匹配 SessionRule → 命中则立即返回 (快速路径)                │
│    2. 创建 PendingApproval → EventBus 推送 SSE                   │
│    3. 阻塞 channel 等待 + 超时保护                                │
├──────────────────────────────────────────────────────────────────┤
│  Web Frontend (SSE)                                               │
│    ← tool.approval_needed 事件                                   │
│    显示弹窗: Agent 名 / 工具名 / 参数                             │
│    [允许] [拒绝] [始终允许] [始终拒绝]                            │
│    → POST /api/v1/tool-approvals/:id                             │
├──────────────────────────────────────────────────────────────────┤
│  API Handler → ToolApprovalManager.Resolve()                      │
│    → 写入 channel → SDK 返回 Allow/Deny                          │
│    → "始终"决策自动写入 SessionRule                               │
└──────────────────────────────────────────────────────────────────┘
```

**用户决策选项**：

| 选项 | 行为 | 持久性 |
|------|------|--------|
| **Allow** | 允许此次工具调用 | 仅本次 |
| **Deny** | 拒绝此次工具调用 | 仅本次 |
| **Always Allow** | 允许并记录规则，后续同工具自动放行 | Session 级 |
| **Always Deny** | 拒绝并记录规则，后续同工具自动拒绝 | Session 级 |

**配置方式**：

```yaml
# 在 Agent 配置中指定 permission_mode
agents:
  - name: Alice
    role: CTO
    permission_mode: "supervised"  # 新增字段
    tool_mode: "restricted"
    # ...
```

- `permission_mode: "default"` — 维持现有行为（AcceptEdits，自动批准）
- `permission_mode: "supervised"` — 工具调用需要人类审批

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标文件是否存在
find internal/ cmd/ -name "*.go" | xargs grep -l "ToolApproval\|CanUseTool\|PermissionMode" 2>/dev/null

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/engine/tool_approval.go internal/api/handlers/approval_handlers.go 2>/dev/null

# 3. 确认 stub / TODO 标记
grep -rn "stub\|TODO\|unimplemented\|hack\|FIXME" internal/engine/tool_approval.go internal/provider/claude.go 2>/dev/null | head -20

# 4. 确认测试覆盖
grep -rn "func Test" internal/engine/tool_approval_test.go 2>/dev/null | wc -l

# 5. 确认前端组件是否存在
find web/src -name "ToolApprovalCard.vue" 2>/dev/null
grep -rn "tool.approval_needed\|resolveApproval" web/src/stores/ web/src/api/ 2>/dev/null | head -10

# 6. 确认 API 路由注册
grep -rn "tool-approvals" internal/api/server.go 2>/dev/null
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 核心审批机制的基础构件缺失将导致整个 Supervised 模式无法运行。

### [x] P0-1: ToolApprovalManager 核心逻辑 ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`engine/tool_approval.go`（新文件）
  - 关键实现：`PendingApproval` 结构体、`RequestApproval()` 方法（channel-based 阻塞等待）、`Resolve()` 方法、`matchRule()` 快速路径、`SessionRule` 管理
  - 核心数据结构：`pending map[string]*PendingApproval`、`rules []SessionRule`、`mu sync.Mutex`
- **影响**：审批请求的创建、阻塞、解除全部依赖此模块；缺失则整个 Supervised 模式无法运作
- **目标**：
  1. 实现 `PendingApproval` 结构体（含 `approvalID`、`agentID`、`agentName`、`toolName`、`input`、`ch chan ApprovalResponse`、`createdAt`）
  2. 实现 `RequestApproval()` — 创建 pending、推送 EventBus、阻塞等待 channel + 超时
  3. 实现 `Resolve()` — 写入 channel、触发 SDK 返回
  4. 实现 `matchRule()` — 精确匹配 & glob 模式匹配 SessionRule
- **验收标准**：`go test ./internal/engine/ -run TestNewToolApprovalManager` 通过；`RequestApproval()` 在无规则匹配时阻塞直到 `Resolve()` 被调用或超时

### [x] P0-2: EventBus 新事件类型 ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`engine/eventbus.go`
  - 新增事件常量：`EventToolApprovalNeeded`、`EventToolApprovalResolved`
  - 事件格式与现有 EventBus 模式一致
- **影响**：无事件类型则前端无法通过 SSE 收到审批请求，Supervised 模式无意义
- **目标**：
  1. 在 EventBus 事件类型枚举中注册 `tool.approval_needed` 和 `tool.approval_resolved`
  2. 确保事件 payload 包含 `approval_id`、`agent_name`、`tool_name`、`input`、`decision`
- **验收标准**：`go test ./internal/engine/ -run TestEventBus` 通过；`EventToolApprovalNeeded` 事件可被 subscriber 接收

### [x] P0-3: Config 新字段 & 常量 ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`config/config.go`
  - 新增常量：`PermissionModeSupervised = "supervised"`
  - AgentConfig 新增 `PermissionMode string` 字段
- **影响**：无配置字段则无法在 YAML 中指定 `permission_mode: "supervised"`，功能无法启用
- **目标**：
  1. 在 `config` 包中定义 `PermissionModeSupervised` 常量
  2. 在 `AgentConfig` struct 中添加 `PermissionMode string` 字段
  3. 默认值为空/`"default"`，与现有行为完全兼容
- **验收标准**：YAML 配置 `permission_mode: "supervised"` 可被正确解析；默认值不改变现有行为

### [x] P0-4: Provider 层回调接口 ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`provider/provider.go`
  - `QueryOptions` 新增 `ToolApprovalCallback func(toolName string, input map[string]any) (bool, error)` 字段
  - `QueryOptions.PermissionMode` 字段
- **影响**：无回调接口定义则 Engine 无法将审批逻辑注入 Provider
- **目标**：
  1. 在 `QueryOptions` 中定义 `ToolApprovalCallback` 函数签名
  2. 添加 `PermissionMode` 字段
- **验收标准**：`QueryOptions` 编译通过；callback 签名与 Claude SDK `CanUseToolFunc` 兼容

### [x] P0-5: Claude Provider 集成 CanUseTool ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`provider/claude.go`
  - 当 `opts.PermissionMode == "supervised"` 且 `opts.ToolApprovalCallback != nil` 时，设置 SDK 的 `CanUseTool` 回调
  - 回调直接委托给 `opts.ToolApprovalCallback`
- **影响**：Claude Provider 不集成则 SDK 的 `can_use_tool` 请求无法被拦截
- **目标**：
  1. 在构建 Claude SDK `QueryOptions` 时，检测 `opts.PermissionMode`
  2. 若为 supervised，将 `opts.ToolApprovalCallback` 设置为 SDK 的 `CanUseTool` 回调
  3. 回调返回 bool 映射为 SDK 的 `PermissionResultAllow` / `PermissionResultDeny`
- **验收标准**：Supervised 模式下 Claude CLI 发出 `can_use_tool` 请求时，回调被正确触发

### [x] P0-6: Engine struct 字段 ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`engine/engine.go`（struct 定义部分）
  - `Engine` struct 新增 `ToolApproval *ToolApprovalManager` 字段
- **影响**：无 struct 字段则 Engine 无法持有 ToolApprovalManager 实例
- **目标**：
  1. 在 `Engine` struct 中添加 `ToolApproval *ToolApprovalManager` 字段
- **验收标准**：`Engine` struct 编译通过；`ToolApproval` 字段可通过 `e.ToolApproval` 访问

---

## P1 — 核心差异化卖点缺口

> P1 = Supervised 模式的端到端集成层（Engine 初始化、API、SSE、测试、前端），缺失则用户无法实际使用该功能。

### [x] P1-1: Engine 初始化 & bootAgent 集成 ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`engine/engine.go`（`NewEngine`、`bootAgent` 函数）
  - `NewEngine()` 中初始化 `ToolApproval: NewToolApprovalManager(eventBus)`
  - `bootAgent()` 中根据 `agentCfg.PermissionMode` 注入回调
- **影响**：Engine 不初始化 ToolApprovalManager 则即使配置了 supervised 模式也不生效
- **目标**：
  1. `NewEngine()` 返回前初始化 `ToolApprovalManager`
  2. `bootAgent()` 读取 `agentCfg.PermissionMode`，若为 supervised 则注入 `ToolApprovalCallback`
  3. 回调内调用 `e.ToolApproval.RequestApproval()`，将结果映射为 bool

```go
// bootAgent() 中注入回调：
if agentCfg.PermissionMode == config.PermissionModeSupervised {
    agentID := agentRec.ID
    agentName := agentRec.Name
    opts.PermissionMode = config.PermissionModeSupervised
    opts.ToolApprovalCallback = func(toolName string, input map[string]any) (bool, error) {
        resp := e.ToolApproval.RequestApproval(agentID, agentName, toolName, input)
        switch resp.Decision {
        case DecisionAllow, DecisionAlwaysAllow:
            return true, nil
        default:
            return false, nil
        }
    }
}
```

- **验收标准**：`go test ./internal/engine/ -run TestBootAgent_Supervised` 通过；supervised 模式的 Agent 在工具调用时阻塞等待审批

### [x] P1-2: API 端点 — 审批操作 ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`api/handlers/approval_handlers.go`（新文件）、`api/server.go`
  - 路由已注册：`GET /tool-approvals`、`POST /tool-approvals/:id`、`GET /tool-approvals/rules`、`DELETE /tool-approvals/rules/:id`
- **影响**：无 API 端点则前端无法提交审批决策，Supervised 模式无法闭环
- **目标**：
  1. `POST /api/v1/tool-approvals/:id` — 提交审批决策（allow/deny/always_allow/always_deny）
  2. `GET /api/v1/tool-approvals` — 列出待审批请求
  3. `GET /api/v1/tool-approvals/rules` — 列出 Session 规则
  4. `DELETE /api/v1/tool-approvals/rules/:id` — 删除规则

```go
// server.go — setupRoutes()
api.Get("/tool-approvals", h.ListPendingApprovals)
api.Post("/tool-approvals/:id", h.ResolveToolApproval)
api.Get("/tool-approvals/rules", h.ListApprovalRules)
api.Delete("/tool-approvals/rules/:id", h.RemoveApprovalRule)
```

**API 契约**：

```json
// POST /api/v1/tool-approvals/:id — Request:
{ "decision": "allow" | "deny" | "always_allow" | "always_deny", "message": "optional reason" }
// Response (200):
{ "ok": true }
// Response (404):
{ "error": "approval not found" }

// GET /api/v1/tool-approvals — Response:
{ "approvals": [
    { "id": "uuid", "agent_id": "a1", "agent_name": "Alice", "tool_name": "Bash",
      "input": {"command": "rm -rf /tmp"}, "created_at": "2026-04-11T..." }
] }

// GET /api/v1/tool-approvals/rules — Response:
{ "rules": [
    { "id": "uuid", "tool_name": "Bash", "decision": "always_allow", "agent_id": "a1" }
] }
```

- **验收标准**：`curl` 调用上述 4 个端点全部返回预期响应；`POST /tool-approvals/:id` 后 Agent goroutine 解除阻塞

### [x] P1-3: SSE 事件推送 ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`api/handlers/ws.go`
  - `allTypes` 切片新增 `engine.EventToolApprovalNeeded` 和 `engine.EventToolApprovalResolved`
- **影响**：前端通过 SSE 接收审批请求的通道；缺失则审批 UI 无法实时展示
- **目标**：
  1. 在 `ws.go` 的 SSE 事件类型列表中注册 `tool.approval_needed` 和 `tool.approval_resolved`

```go
// ws.go — allTypes 切片新增：
engine.EventToolApprovalNeeded,
engine.EventToolApprovalResolved,
```

**SSE 事件格式**：

```json
// tool.approval_needed
{
  "type": "tool.approval_needed",
  "agent_id": "agent-uuid",
  "timestamp": "2026-04-11T12:00:00Z",
  "data": {
    "approval_id": "uuid",
    "agent_name": "Alice (CTO)",
    "tool_name": "Bash",
    "input": { "command": "npm install" },
    "created_at": "2026-04-11T12:00:00Z"
  }
}

// tool.approval_resolved
{
  "type": "tool.approval_resolved",
  "agent_id": "agent-uuid",
  "timestamp": "2026-04-11T12:00:01Z",
  "data": {
    "approval_id": "uuid",
    "tool_name": "Bash",
    "decision": "allow",
    "message": ""
  }
}
```

- **验收标准**：SSE 连接可收到 `tool.approval_needed` 和 `tool.approval_resolved` 事件；事件格式符合上述 schema

### [x] P1-4: 单元测试 — ToolApprovalManager ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`engine/tool_approval_test.go`（新文件）
  - 16 个测试用例，覆盖核心审批流程、规则匹配、并发、脱敏、事件发布
- **影响**：无测试覆盖则审批核心逻辑的正确性无法保证
- **目标**：

| 测试 | 验证点 |
|------|--------|
| `TestNewToolApprovalManager` | 构造函数，初始状态正确 |
| `TestRequestApproval_AllowOnce` | 提交 Allow → 回调解除阻塞，返回 allow |
| `TestRequestApproval_DenyOnce` | 提交 Deny → 回调返回 deny |
| `TestRequestApproval_AlwaysAllow` | 提交 AlwaysAllow → 创建 SessionRule → 后续自动放行 |
| `TestRequestApproval_AlwaysDeny` | 提交 AlwaysDeny → 创建 SessionRule → 后续自动拒绝 |
| `TestRequestApproval_Timeout` | 超时 → 自动 deny |
| `TestMatchRule_ExactMatch` | SessionRule 精确匹配 |
| `TestMatchRule_GlobPattern` | SessionRule glob 匹配 (`mcp__corp__*`) |
| `TestMatchRule_AgentScope` | 规则仅对指定 Agent 生效 |
| `TestResolve_NotFound` | 解决不存在的 approval → 返回 ErrApprovalNotFound |
| `TestResolve_InvalidDecision` | 非法 decision → 返回 ErrInvalidDecision |
| `TestListPending` | 列出所有待审批请求 |
| `TestSessionRules_CRUD` | 列出/删除 Session 规则 |
| `TestConcurrentApprovals` | 多个 Agent 并发请求审批 |
| `TestSanitizeInput` | 敏感字段被脱敏 |
| `TestEventPublished` | EventBus 收到 approval_needed 和 approval_resolved 事件 |

- **验收标准**：`go test ./internal/engine/ -run TestToolApproval -v` 全部通过；`go test -race` 无 data race

### [x] P1-5: 前端 — 聊天气泡审批按钮 ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 新文件：`web/src/components/ToolApprovalCard.vue`
  - 修改文件：`web/src/components/ChatPanel.vue`、`web/src/stores/rooms.ts`、`web/src/types/index.ts`、`web/src/api/client.ts`
- **影响**：无审批 UI 则用户无法在 Web 界面做出审批决策
- **目标**：
  1. `types/index.ts`：新增 `ToolApproval`、`SessionRule` 接口
  2. `api/client.ts`：新增 4 个 API 函数（listPendingApprovals, resolveToolApproval, listApprovalRules, removeApprovalRule）
  3. `stores/rooms.ts`：新增 `pendingApprovals` reactive Map、`resolvedApprovals` reactive Map、SSE handler 处理审批事件、`resolveApproval()` action
  4. `components/ToolApprovalCard.vue`（新）：卡片样式 — 左侧 agent 头像，工具名称+参数，4 个按钮；审批后显示结果文本
  5. `ChatPanel.vue`：在 messages 列表后渲染 `ToolApprovalCard`

**用户体验流程**：

```
Agent 请求工具 → SSE tool.approval_needed →
  ChatPanel 显示审批卡片（含 4 个按钮）→
  用户点击按钮 → API 调用 → SSE tool.approval_resolved →
  卡片切换为"用户选择了 XXX"状态（淡化显示）
```

- **验收标准**：Supervised Agent 请求工具时，聊天面板中显示审批卡片；点击按钮后卡片切换为结果状态

### [x] P1-6: 前端 — Agent 设置页权限历史 tab ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 修改文件：`web/src/views/AgentsView.vue`
  - `SettingsTab` 类型新增 `'permissions'`
  - 侧栏导航新增"权限审批"tab（图标 ShieldAlert）
- **影响**：用户无法查看和管理 Session 规则，Always Allow/Deny 的规则只能通过重启引擎清除
- **目标**：
  1. `AgentsView.vue` 新增"权限审批"tab
  2. 调用 `GET /api/v1/tool-approvals/rules` 获取 SessionRule 列表
  3. 按 `agent_id` 过滤只显示当前 Agent 的规则
  4. 每条规则提供删除按钮，调用 `DELETE /api/v1/tool-approvals/rules/:id`
  5. 删除后立即生效：下一次 `can_use_tool` 请求不再命中已删除规则（`RemoveSessionRule()` 在 `mu.Lock()` 下直接修改 slice）

- **验收标准**：Agent 设置页显示"权限审批"tab；可列出、删除 SessionRule；删除后 `matchRule()` 不再命中已删除规则

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（文档缺失），影响日常开发体验。

### [x] P2-1: 设计文档更新 ✅ FIXED (2026-04-11)

- **实际现状**（源码核实）：
  - 文件：`docs/design/08_sandbox_permission.md`
  - 需新增"Supervised 模式"章节
- **缺失**：无设计文档则新贡献者无法理解 Supervised 模式的设计意图和使用方式
- **目标**：
  1. 在 `docs/design/08_sandbox_permission.md` 中新增"Supervised 模式"章节
  2. 说明：配置方式、决策流程、SessionRule 机制、超时行为、与现有 Zone-Based 沙箱的关系
- **验收标准**：文档涵盖配置、流程、规则、超时、与 Zone-Based 沙箱的关系

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度。

### [ ] P3-1: SessionRule 持久化

- **实际现状**（源码核实）：SessionRule 存储在内存 slice 中，引擎重启后清空
- **目标**：未来可扩展到 DB 持久化，使 Always Allow/Deny 规则跨 Session 生效
- **验收标准**：规则可写入 SQLite/Postgres，引擎重启后规则仍然存在

### [ ] P3-2: 非 Claude Provider 的权限审批机制

- **实际现状**（源码核实）：当前仅 Claude CLI 触发 `can_use_tool`，其他 provider (OpenAI, Gemini) 无此机制
- **目标**：为其他 Provider 设计类似的工具审批拦截点
- **验收标准**：OpenAI/Gemini Provider 支持 supervised 模式

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 核心机制** | P0-1 ~ P0-6 | ToolApprovalManager 核心逻辑、事件类型、配置、Provider 集成全部就绪 |
| **M1: 端到端集成** | P1-1 ~ P1-6 | Engine 初始化、API 端点、SSE 推送、单元测试、前端审批 UI、权限历史 tab 全部完成 |
| **M2: 文档与体验** | P2-1 | 设计文档更新完成 |

---

## 风险与注意事项

1. **超时保护**：默认 5 分钟，可调。超时后自动 Deny，避免 Agent 永久挂起
2. **Agent 隔离**：阻塞发生在单 Agent 的 goroutine，不影响其他 Agent
3. **SessionRule 生命周期**：规则仅在内存中，引擎重启后清空。如需持久化，未来扩展到 DB
4. **输入脱敏**：展示给用户前，自动 redact password/secret/token 等字段
5. **不影响现有模式**：`permission_mode` 默认值为空/`"default"`，与现有行为完全兼容
6. **仅 Claude Provider**：当前仅 Claude CLI 触发 `can_use_tool`，其他 provider (OpenAI, Gemini) 无此机制

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/engine/tool_approval.go` | ToolApprovalManager 核心逻辑（新文件） | ✅ 完整 |
| `internal/engine/tool_approval_test.go` | 单元测试 16 个用例（新文件） | ✅ 完整 |
| `internal/engine/eventbus.go` | 新增 EventToolApprovalNeeded/Resolved | ✅ 完整 |
| `internal/engine/engine.go` | Engine struct 字段 + NewEngine 初始化 + bootAgent 注入 | ✅ 完整 |
| `internal/config/config.go` | PermissionModeSupervised 常量 + AgentConfig.PermissionMode | ✅ 完整 |
| `internal/provider/provider.go` | QueryOptions.ToolApprovalCallback 接口定义 | ✅ 完整 |
| `internal/provider/claude.go` | Claude Provider 集成 CanUseTool 回调 | ✅ 完整 |
| `internal/api/handlers/approval_handlers.go` | 审批 API handlers（新文件） | ✅ 完整 |
| `internal/api/server.go` | 路由注册 | ✅ 完整 |
| `internal/api/handlers/ws.go` | SSE 事件类型注册 | ✅ 完整 |
| `web/src/components/ToolApprovalCard.vue` | 审批卡片组件（新文件） | ✅ 完整 |
| `web/src/components/ChatPanel.vue` | 聊天面板集成审批卡片 | ✅ 完整 |
| `web/src/stores/rooms.ts` | pendingApprovals/resolvedApprovals 状态 | ✅ 完整 |
| `web/src/types/index.ts` | ToolApproval/SessionRule 接口 | ✅ 完整 |
| `web/src/api/client.ts` | 审批 API 函数 | ✅ 完整 |
| `web/src/views/AgentsView.vue` | 权限审批 tab | ✅ 完整 |
| `docs/design/08_sandbox_permission.md` | 设计文档 — Supervised 模式章节 | ✅ 完整 |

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
- stub 标记（`// TODO`、`unimplemented()`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
