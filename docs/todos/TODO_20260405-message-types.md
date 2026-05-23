# Corpit TODO — 2026-04-05 — Message Types（消息类型系统）

> **来源**: PLAN 15 推迟项 — Message Type 扩展（task/decision/artifact）
> **目标**: 让已定义但未使用的 MessageType（task/decision/artifact）在 Engine 层真正生效，
>   配合结构化 Metadata 实现语义化消息路由和渲染
> **依赖**: PLAN 17 完成后实施

---

## Kanban 看板

```mermaid
kanban
  todo[待办]
    task_p1_1[P1-1: ChatRoomManager 结构化消息辅助方法]
    task_p1_2[P1-2: Task Tools 使用正确 MessageType]
    task_p2_1[P2-1: AutoChatScheduler 消息类型感知加权]
    task_p2_2[P2-2: EventDrivenScheduler 消息类型路由]
    task_p3_1[P3-1: Metadata 序列化/反序列化测试]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: 定义结构化 Metadata 类型]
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

Corpit 已在 `repository.MessageType` 中定义了 text / task / decision / artifact / system / thinking 六种消息类型，DB schema 也包含 `type`、`metadata`、`reply_to` 列。但 Engine 层几乎所有消息发送仍使用 `MessageTypeText`，导致结构化消息类型形同虚设，无法支撑后续的语义化路由、感知加权和渲染差异化。

**已有基础**：

- `repository.MessageType`: 已定义 text, task, decision, artifact, system, thinking
- `repository.Message.Metadata`: 已有 string 字段（存 JSON）
- `repository.Message.ReplyTo`: 已有回复引用字段
- `tools.go`: `send_message` 工具已支持 type 枚举参数
- DB schema: `messages` 表包含 `type`、`metadata`、`reply_to` 列

**差距总览**：

| 模块 | 问题 |
|------|------|
| `task_tools.go` | 任务报告用 `MessageTypeText` 而非 `MessageTypeTask` |
| `task_tools.go` | 产出物提交不发送 `MessageTypeArtifact` 消息 |
| `event_scheduler.go` | 不根据消息类型路由处理 |
| `auto_chat_scheduler.go` | onMessage 不区分消息类型 |
| ChatRoomManager | 无结构化消息发送辅助方法 |
| 前端渲染 | 无消息类型感知展示 |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认 MessageType 枚举定义
find internal/ -name "*.go" | xargs grep -l "MessageType" | head -10

# 2. 确认当前消息类型使用情况（是否全用 MessageTypeText）
grep -rn "MessageTypeText\|MessageTypeTask\|MessageTypeDecision\|MessageTypeArtifact" internal/ cmd/ | head -20

# 3. 确认 Message struct 定义（Metadata 字段类型）
find internal/ -name "*.go" | xargs grep -A5 "type Message struct" | head -20

# 4. 确认 ChatRoomManager 方法列表
grep -n "func (m \*ChatRoomManager)" internal/engine/chatroom.go | head -20

# 5. 确认 task_tools.go 中消息发送逻辑
grep -n "SendMessage\|MessageType" internal/engine/task_tools.go | head -20

# 6. 确认现有测试覆盖
grep -rn "func Test" internal/engine/*_test.go | grep -i "message\|task\|chatroom" | head -20

# 7. 确认 stub / TODO 标记
grep -rn "TODO\|FIXME\|HACK\|STUB" internal/engine/task_tools.go internal/engine/chatroom.go | head -10
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在类型系统不一致或核心消息流程断裂，阻塞结构化消息的基础能力。

### [x] P0-1: 定义结构化 Metadata 类型

- **实际现状**（源码核实）：
  - 文件：`internal/repository/` 中 `Message.Metadata` 为 `string` 类型，无类型化结构体
  - 关键证据：`Metadata` 字段直接存 JSON 字符串，无反序列化入口
  - stub 标记：无
- **影响**：所有消费方（AutoChat、EventScheduler、前端）无法解析 metadata 的语义含义，只能做 string 透传
- **目标**：
  1. 创建 `internal/engine/message_types.go`，定义 `TaskMessageMeta`、`DecisionMessageMeta`、`ArtifactMessageMeta` 结构体
  2. 实现各 Meta 的 `MarshalJSON` / `UnmarshalJSON` 和辅助解析函数
- **验收标准**：
  - `go test ./internal/engine/... -run TestTaskMessageMeta_MarshalJSON` 通过
  - `go test ./internal/engine/... -run TestParseMessageMeta_RoundTrip` 通过（序列化后再反序列化，字段一致）

**类型定义**：

```go
// TaskMessageMeta holds metadata for task-related messages.
type TaskMessageMeta struct {
    TaskID   string `json:"task_id"`
    Action   string `json:"action"` // "created", "assigned", "progress", "completed"
    Priority int    `json:"priority,omitempty"`
}

// DecisionMessageMeta holds metadata for decision/approval messages.
type DecisionMessageMeta struct {
    DecisionID string   `json:"decision_id"`
    Action     string   `json:"action"` // "proposed", "approved", "rejected"
    Voters     []string `json:"voters,omitempty"`
}

// ArtifactMessageMeta holds metadata for artifact/deliverable messages.
type ArtifactMessageMeta struct {
    ArtifactID string `json:"artifact_id"`
    TaskID     string `json:"task_id"`
    Type       string `json:"type"` // "code", "document", "design"
    Name       string `json:"name"`
}
```

---

## P1 — 核心差异化卖点缺口

> P1 = 结构化消息无法被发送或 Task Tools 未使用正确类型，导致消息类型系统不可用。

### [ ] P1-1: ChatRoomManager 结构化消息辅助方法

- **实际现状**（源码核实）：
  - 已实现部分：`internal/engine/chatroom.go` 有基础 `SendMessage` 方法
  - 缺失部分：无 `SendTaskMessage` / `SendDecisionMessage` / `SendArtifactMessage` 辅助方法
  - 测试覆盖：无结构化消息发送测试
- **影响**：所有需要发送类型化消息的调用方必须手动组装 metadata JSON，容易出错且无法统一校验
- **目标**：
  1. 在 `ChatRoomManager` 新增 `SendTaskMessage`、`SendDecisionMessage`、`SendArtifactMessage` 方法
  2. 每个方法内部将 Meta 序列化为 JSON 字符串，设置正确的 `MessageType`，调用底层 `SendMessage`
- **验收标准**：
  - `go test ./internal/engine/... -run TestSendTaskMessage` 通过
  - `go test ./internal/engine/... -run TestSendDecisionMessage` 通过
  - `go test ./internal/engine/... -run TestSendArtifactMessage` 通过
  - 验证发送后数据库中 `type` 列和 `metadata` 列值正确

**方法签名**：

```go
// SendTaskMessage sends a task-typed message with structured metadata.
func (m *ChatRoomManager) SendTaskMessage(ctx context.Context, roomID, senderID, content string, meta TaskMessageMeta) (*repository.Message, error)

// SendDecisionMessage sends a decision-typed message.
func (m *ChatRoomManager) SendDecisionMessage(ctx context.Context, roomID, senderID, content string, meta DecisionMessageMeta) (*repository.Message, error)

// SendArtifactMessage sends an artifact-typed message.
func (m *ChatRoomManager) SendArtifactMessage(ctx context.Context, roomID, senderID, content string, meta ArtifactMessageMeta) (*repository.Message, error)
```

### [ ] P1-2: Task Tools 使用正确 MessageType

- **实际现状**（源码核实）：
  - 已实现部分：`internal/engine/task_tools.go` 中 `report_progress` 等工具已发送消息
  - 缺失部分：所有消息均使用 `MessageTypeText`，无结构化 metadata
  - 关键证据：`report_progress` 直接调用 `SendMessage`，type 硬编码为 `MessageTypeText`
- **影响**：任务进度、状态变更、产出物提交等语义化消息无法被下游（感知、路由、渲染）区分处理
- **目标**：
  1. `report_progress` 改用 `SendTaskMessage(..., TaskMessageMeta{Action: "progress"})`
  2. `update_task_status` 状态变更时发送 `SendTaskMessage(...)` 附带状态内容
  3. `create_artifact` 改用 `SendArtifactMessage(...)`
- **验收标准**：
  - `go test ./internal/engine/... -run TestTaskTools_UseCorrectMessageType` 通过
  - 调用 `report_progress` 后验证消息 type 为 `MessageTypeTask`
  - 调用 `create_artifact` 后验证消息 type 为 `MessageTypeArtifact`

| 工具 | 当前 | 修复后 |
|------|------|--------|
| `report_progress` | `MessageTypeText` | `SendTaskMessage(..., TaskMessageMeta{Action: "progress"})` |
| `update_task_status` | 无消息 | `SendTaskMessage(...)` with status change content |
| `create_artifact` | 无消息 | `SendArtifactMessage(...)` |

---

## P2 — 完整性与体验

> P2 = 结构化消息已可发送，但调度层未消费消息类型语义，影响智能感知和事件路由的精细化程度。

### [ ] P2-1: AutoChatScheduler 消息类型感知加权

- **实际现状**（源码核实）：
  - 已实现：`internal/engine/auto_chat_scheduler.go` 中 `onMessage` 对所有消息统一处理
  - 缺失：不区分 `task` / `decision` / `artifact` 类型，无感知加权逻辑
- **目标**：
  1. 在感知层增加消息类型加权：
     - `task` 消息：仅被 assigned agent 感知强化 (+0.3 composite)
     - `decision` 消息：所有有权限的 agent 感知强化 (+0.2 composite)
     - `artifact` 消息：reviewer 角色感知强化 (+0.2 composite)
  2. 解析消息 metadata 以提取 TaskID / DecisionID 等字段用于匹配
- **验收标准**：
  - `go test ./internal/engine/... -run TestAutoChat_TypeAwarePerception` 通过
  - 验证 task 消息对 assigned agent 的 perception score 提升 ≥ 0.3
  - 验证非 assigned agent 的 perception score 不变

### [ ] P2-2: EventDrivenScheduler 消息类型路由

- **实际现状**（源码核实）：
  - 已实现：`internal/engine/event_scheduler.go` 有基础事件调度逻辑
  - 缺失：不根据消息类型路由到不同处理流程
- **目标**：
  1. Execution 阶段收到 `task` 消息 → 触发 assigned agent
  2. Review 阶段收到 `artifact` 消息 → 触发 reviewer agents
  3. `decision` 消息 → 广播 `EventDecisionMade`
- **验收标准**：
  - `task` 消息在 Execution 阶段触发 assigned agent 执行
  - `artifact` 消息在 Review 阶段触发 reviewer 评审流程
  - `decision` 消息触发 `EventDecisionMade` 广播事件

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（完整测试覆盖、前端渲染等）。

### [ ] P3-1: Metadata 序列化/反序列化完整测试

- **实际现状**（源码核实）：不存在，需随 `message_types.go` 一起创建
- **目标**：
  1. 创建 `internal/engine/message_types_test.go`
  2. 覆盖 `TaskMessageMeta`、`DecisionMessageMeta`、`ArtifactMessageMeta` 的 JSON 序列化
  3. 覆盖 RoundTrip（序列化 → 反序列化 → 字段一致性）测试
  4. 覆盖边界情况（空字段、omitempty 行为、非法 JSON 输入）
- **验收标准**：
  - `go test ./internal/engine/... -run TestTaskMessageMeta_MarshalJSON` 通过
  - `go test ./internal/engine/... -run TestDecisionMessageMeta_MarshalJSON` 通过
  - `go test ./internal/engine/... -run TestArtifactMessageMeta_MarshalJSON` 通过
  - `go test ./internal/engine/... -run TestParseMessageMeta_RoundTrip` 通过
  - 测试覆盖率 ≥ 90%（`message_types.go`）

### [ ] P3-2: ChatRoomManager 结构化消息测试

- **实际现状**（源码核实）：`internal/engine/chatroom_test.go` 无结构化消息相关测试
- **目标**：
  1. 新增 `TestSendTaskMessage` / `TestSendDecisionMessage` / `TestSendArtifactMessage`
  2. 验证消息的 type 字段、metadata JSON 内容、数据库存储正确性
- **验收标准**：
  - 三个测试全部通过
  - 验证 mock DB 中存储的 `type` 和 `metadata` 列值符合预期

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: Metadata 基础** | P0-1 | 所有 Meta 类型定义完成，序列化/反序列化测试通过 |
| **M1: 消息发送管道** | P1-1, P1-2 | ChatRoomManager 辅助方法可用，Task Tools 使用正确类型 |
| **M2: 智能感知与路由** | P2-1, P2-2 | AutoChat 感知加权生效，EventScheduler 按类型路由 |
| **M3: 测试完善** | P3-1, P3-2 | 测试覆盖率达标，无遗留 stub |

---

## 附：关键文件索引

| 文件 | 说明 | 操作 | 状态 |
|------|------|------|------|
| `internal/engine/message_types.go` | 结构化 Metadata 类型定义 + 辅助函数 | 创建 | ❌ 不存在 |
| `internal/engine/message_types_test.go` | Metadata 序列化/反序列化测试 | 创建 | ❌ 不存在 |
| `internal/engine/chatroom.go` | ChatRoomManager，新增 SendTaskMessage/SendDecisionMessage/SendArtifactMessage | 修改 | ⚠️ 仅有基础 SendMessage |
| `internal/engine/chatroom_test.go` | ChatRoomManager 测试 | 修改 | ⚠️ 无结构化消息测试 |
| `internal/engine/task_tools.go` | 修复 report_progress/create_artifact 使用正确 MessageType | 修改 | ❌ 全部使用 MessageTypeText |
| `internal/engine/auto_chat_scheduler.go` | 消息类型感知 perception 加权 | 修改 | ❌ 不区分消息类型 |
| `internal/engine/event_scheduler.go` | 消息类型路由 | 修改 | ❌ 不根据类型路由 |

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
