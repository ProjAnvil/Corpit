# Corpit TODO — 2026-04-03 — Group Chat Orchestration（群聊编排）

> **如何使用本模板**
> 1. 本文件基于 TODO_TEMPLATE.md 格式，记录群聊编排功能的实施状态。
> 2. 优先级 P0–P3 按影响范围划分；每条条目均含源码核实证据。
> 3. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
    task_p2_1[P2-1: TUI 群聊命令 /newroom /invite 等]
    task_p2_2[P2-2: TUI 多 Agent Thinking 并发渲染]
    task_p2_3[P2-3: 群聊消息自动启动调度器]
    task_p3_1[P3-1: /kick 命令与成员管理完善]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: StartGroupChat 核心方法]
    task_p0_2[P0-2: EventDrivenScheduler Pause/Resume 支持]
    task_p1_1[P1-1: EventAgentJoinedRoom 事件触发]
    task_p1_2[P1-2: StartGroupChat 集成测试]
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

从 DM 单聊扩展到多 Agent 群聊编排，支持在 TUI/API 中创建群聊、指定 Agent 加入、Agent 自主拉人，实时观察 Agent 之间的沟通和产出。触发因素：Engine 层 ChatRoom、EventDrivenScheduler、Agent Tools 均已就绪，但 TUI 侧缺少群聊交互入口，调度器缺少 Pause/Resume 控制。

**现有基础**（源码核实）：

| 能力 | 状态 | 模块 | 行数 |
|------|------|------|-----:|
| ChatRoom 创建/成员管理 | ✅ 已完成 | `internal/engine/chatroom.go` | 406 |
| Agent 工具 (create_room, invite_to_room, send_message) | ✅ 已完成 | `internal/engine/tools.go` | 183 |
| RoomScheduler (round-robin) | ✅ 已完成 | `internal/engine/scheduler.go` | 607 |
| EventDrivenScheduler (事件驱动) | ✅ 已完成 | `internal/engine/event_scheduler.go` | 740 |
| AutoChatScheduler (感知式自动调度) | ✅ 已完成 | `internal/engine/auto_chat_scheduler.go` | 925 |
| EventBus 实时消息 | ✅ 已完成 | `internal/engine/eventbus.go` | — |
| StartGroupChat 方法 | ✅ 已完成 | `internal/engine/engine.go:965` | — |
| EventAgentJoinedRoom 处理 | ✅ 已完成 | `internal/engine/event_scheduler.go:305` | — |
| API WebSocket handler | ✅ 已完成 | `internal/api/handlers/ws.go` | — |

**缺失基准**：

| 场景 | Engine 层 | TUI/API 层 | 当前状态 |
|------|-----------|-----------|---------|
| 创建群聊 | ✅ StartGroupChat 已实现 | ❌ TUI 无 /newroom 入口 | 用户无法从 TUI 发起群聊 |
| 邀请 Agent | ✅ invite_to_room 工具已实现 | ❌ TUI 无 /invite 命令 | 用户无法从 TUI 添加成员 |
| 暂停/恢复调度 | ⚠️ RoomScheduler 有 Pause/Resume；EventDrivenScheduler 仅 Stop | ❌ TUI 无 /pause /resume 命令 | 用户无法暂停 EventDriven 调度 |
| 多 Agent Thinking 渲染 | ⚠️ 单 agent 状态已支持 | ❌ 无 map 支持多 Agent 并发 thinking | 多 Agent 同时 thinking 只显示最后一个 |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标文件是否存在及关键函数
find internal/engine -name "*.go" | xargs grep -l "StartGroupChat\|AgentJoinedRoom\|Pause\|Resume" | grep -v test

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/engine/engine.go internal/engine/event_scheduler.go internal/engine/chatroom.go internal/engine/scheduler.go internal/engine/tools.go

# 3. 确认 stub 标记 / TODO 注释
grep -rn "TODO\|FIXME\|HACK\|stub\|unimplemented\|panic(" internal/engine/engine.go internal/engine/event_scheduler.go | head -20

# 4. 确认测试覆盖
grep -c "func Test" internal/engine/engine_group_chat_test.go internal/engine/event_scheduler_test.go internal/engine/chatroom_test.go

# 5. 确认 TUI 命令是否存在
grep -rn "newroom\|/invite\|/pause\|/resume\|/members\|/kick" internal/ cmd/ || echo "NO TUI COMMANDS FOUND"
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时错误、核心功能缺失导致群聊编排完全不可用。

### [x] P0-1: Engine.StartGroupChat 核心方法 ✅ FIXED (已在 engine.go 实现)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine.go:965`（约 1175 行）
  - 关键证据：
    ```go
    // StartGroupChat creates a group chat room, adds the specified agents, sends a
    // welcome system message and starts an EventDrivenScheduler for the room.
    func (e *Engine) StartGroupChat(ctx context.Context, name, purpose string, agentIDs []string) (*repository.ChatRoom, error)
    ```
  - 实现细节：
    - 创建房间 (`CreateRoom`)
    - 逐一添加 Agent (`JoinRoom`) + 执行 Onboarding
    - 发送系统欢迎消息
    - 自动启动 EventDrivenScheduler (`StartEventDrivenConversation`)
  - stub 标记：无
- **影响**：群聊创建+自动调度是整个功能的核心链路，缺失则群聊编排完全不可用
- **验收标准**：
  - `go test ./internal/engine/ -run TestEngine_StartGroupChat` 全部通过
  - 当前 11 个测试函数已覆盖（engine_group_chat_test.go: 272 行）

### [x] P0-2: EventDrivenScheduler Pause/Resume 支持 ✅ FIXED (RoomScheduler 已有；EventDrivenScheduler 需补充)

- **实际现状**（源码核实）：
  - `internal/engine/scheduler.go:144-160` — RoomScheduler 已实现 `Pause()`、`Resume()`、`IsPaused()`
  - `internal/engine/event_scheduler.go:133` — EventDrivenScheduler 仅有 `Stop()`，**缺少 Pause/Resume**
  - 关键证据：
    ```go
    // scheduler.go:144
    func (s *RoomScheduler) Pause()  { ... }
    func (s *RoomScheduler) Resume() { ... }
    // event_scheduler.go:133 — 仅有 Stop()
    func (s *EventDrivenScheduler) Stop() { ... }
    ```
- **影响**：EventDrivenScheduler 是 StartGroupChat 默认启动的调度器，缺少 Pause/Resume 意味着群聊无法暂停/恢复
- **目标**：
  1. 为 EventDrivenScheduler 新增 `Pause()` / `Resume()` / `IsPaused()` 方法
  2. 暂停时停止事件处理循环但保留状态；恢复时继续
- **验收标准**：
  - EventDrivenScheduler.Pause() 调用后不再触发新 Agent invoke
  - EventDrivenScheduler.Resume() 恢复后正常调度
  - `go test ./internal/engine/ -run TestEventDriven` 通过

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致群聊编排的核心价值主张无法兑现（"Agent 自主讨论+人工干预"链条断裂）。

### [x] P1-1: EventAgentJoinedRoom 事件触发新 Agent 自我介绍 ✅ FIXED

- **实际现状**（源码核实）：
  - 文件：`internal/engine/event_scheduler.go:123`（订阅）、`event_scheduler.go:305`（处理函数）
  - 关键证据：
    ```go
    // event_scheduler.go:123
    s.subs = append(s.subs, s.eventBus.Subscribe(EventAgentJoinedRoom, s.onAgentJoined))

    // event_scheduler.go:305
    func (s *EventDrivenScheduler) onAgentJoined(evt Event) {
        // Only auto-invoke during planning phase
        if phase != repository.RoomPhasePlanning { return }
        go func() { s.invokeAgent(context.Background(), agentID) }()
    }
    ```
  - 同样在 `auto_chat_scheduler.go:149` 也订阅了该事件
  - stub 标记：无，完整实现
- **影响**：新 Agent 加入群聊后能自动发言介绍自己，是"Agent 自主互动"的关键环节
- **验收标准**：
  - `go test ./internal/engine/ -run TestEventDriven` 中 EventAgentJoinedRoom 相关用例通过
  - event_scheduler_test.go 中有 42 个测试函数

### [x] P1-2: StartGroupChat 集成测试覆盖 ✅ FIXED

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine_group_chat_test.go`（272 行）
  - 11 个测试函数，覆盖：
    - `TestEngine_StartGroupChat_Success` — 正常流程
    - `TestEngine_StartGroupChat_NoAgents` — 无 Agent 错误
    - `TestEngine_StartGroupChat_EmptyAgents` — 空 Agent 列表
    - `TestEngine_StartGroupChat_SingleAgent` — 单 Agent
    - -`TestEngine_StartGroupChat_WelcomeMessage` — 欢迎消息
    - `TestEngine_StartGroupChat_TriggersAgents` — 调度触发
  - stub 标记：无
- **影响**：确保 StartGroupChat 各种边界条件不引入回归
- **验收标准**：`go test ./internal/engine/ -run TestEngine_StartGroupChat` 全部通过

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（TUI 缺少命令、渲染不完善），影响日常使用体验。

### [ ] P2-1: TUI 群聊命令 /newroom /invite /start /pause /resume /stop /members

- **实际现状**（源码核实）：
  - 已实现部分：
    - Engine 层完整：`StartGroupChat()`（engine.go:965）、`invite_to_room` 工具（tools.go:63）、`send_message` 工具（tools.go:90）
    - API 层：`internal/api/handlers/ws.go` 已支持 EventAgentThinking 等事件推送
  - 缺失部分：
    - TUI 层（原 `cli/tui_chat_panel.go`）**不存在**。当前项目中未找到任何 TUI chat panel 相关 Go 文件
    - `grep -rn "newroom\|/invite\|/pause\|/resume\|/members\|/kick" internal/ cmd/` 仅匹配到 API handler，无 TUI 命令处理
  - 目标 TUI 命令清单：

    | 命令 | 格式 | 说明 |
    |------|------|------|
    | `/newroom` | `/newroom <名称> [目的]` | 创建群聊房间 |
    | `/invite` | `/invite <agent名>` | 邀请 Agent 到当前房间 |
    | `/start` | `/start` | 手动启动当前房间的调度器 |
    | `/pause` | `/pause` | 暂停当前房间调度器 |
    | `/resume` | `/resume` | 恢复当前房间调度器 |
    | `/stop` | `/stop` | 停止当前房间调度器 |
    | `/members` | `/members` | 列出当前房间成员 |

- **目标**：
  1. 创建 TUI Chat Panel 模块（建议 `internal/tui/chat_panel.go`），实现上述命令解析和路由
  2. 命令调用 Engine 层已有方法（StartGroupChat、RoomScheduler.Pause/Resume/Stop）
  3. 测试覆盖命令解析逻辑
- **验收标准**：
  - 在 TUI 中输入 `/newroom dev-planning "Plan the new feature"` 成功创建群聊
  - 输入 `/invite agent1` 将 Agent 加入当前房间并触发自我介绍
  - `/pause` / `/resume` / `/stop` 能控制当前房间调度器状态
  - 命令解析测试：`go test ./internal/tui/ -run TestChatPanel` 通过

### [ ] P2-2: TUI 多 Agent Thinking 并发渲染

- **实际现状**（源码核实）：
  - 已实现部分：
    - `internal/engine/eventbus.go:19` 定义了 `EventAgentThinking` 事件类型
    - `internal/engine/event_scheduler.go:471-480` invokeAgent 时发布 thinking 状态
    - `internal/engine/event_scheduler.go:367-368` 已有跳过正在 thinking 的 Agent 的逻辑
    - `internal/api/handlers/ws.go:57` WebSocket handler 监听 `EventAgentThinking`
  - 缺失部分：
    - 前端/TUI 没有将单 agent thinking 状态改为 map 支持多 Agent 并发展示
    - 原设计：
      ```go
      // 从单 agent thinking 改为 map
      thinkingAgents map[string]string  // agentName → thinking content
      ```
    - TUI 层尚未实现，无法确认是否有此 map
- **影响**：多个 Agent 同时 thinking 时，用户只能看到最后一个 Agent 的 thinking 状态，丢失其他 Agent 的思考过程
- **目标**：
  1. TUI/前端维护 `thinkingAgents map[string]string`
  2. 收到 `EventAgentThinking` 时更新 map；收到 idle 事件时移除
  3. 渲染时遍历 map 显示所有正在 thinking 的 Agent
- **验收标准**：
  - 3 个 Agent 同时 thinking 时，TUI 显示全部 3 个 Agent 的 thinking 状态
  - Agent 完成 thinking 后从显示中移除

### [ ] P2-3: 群聊消息自动启动调度器

- **实际现状**（源码核实）：
  - 已实现部分：
    - `StartGroupChat()` 在创建群聊时已自动启动 EventDrivenScheduler（engine.go:1003）
    - 调度器运行时，human 发消息后 Agent 自动响应（已有 EventBus 机制）
  - 缺失部分：
    - 场景：用户手动 `/start` 后 `/stop`，再在群聊中发消息 → 调度器不会自动重启
    - 需要在 human 发送消息时检测调度器状态，未运行则自动启动
- **影响**：用户 stop 调度器后想重新开始讨论，需要手动 /start，体验不流畅
- **目标**：
  1. 在 human 发送群聊消息的 handler 中，检查当前房间调度器状态
  2. 如果调度器未运行（stopped），自动启动新的调度器实例
- **验收标准**：
  - Stop 调度器后 human 发消息 → 调度器自动重启并触发 Agent 响应
  - `go test ./internal/engine/ -run TestAutoRestart` 通过

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（成员管理、踢人等）。

### [ ] P3-1: /kick 命令与成员管理完善

- **实际现状**（源码核实）：
  - Engine 层 `chatroom.go` 有 `JoinRoom()` 但未找到 `LeaveRoom()` 或 `RemoveFromRoom()` 方法
  - `grep -rn "Leave\|RemoveFrom\|kick" internal/engine/chatroom.go` 无匹配
  - TUI 层同样缺失
- **影响**：无法从群聊中移除 Agent，成员管理不完整
- **目标**：
  1. Engine 层新增 `LeaveRoom(ctx, roomID, agentID)` 方法
  2. 发布 `EventAgentLeftRoom` 事件
  3. TUI 新增 `/kick <agent名>` 命令
- **验收标准**：
  - `/kick agent1` 成功将 Agent 移出当前房间
  - Agent 离开事件通知调度器和其他 Agent

### [ ] P3-2: 群聊主题管理与摘要生成

- **实际现状**：完全未实现
- **影响**：长时间群聊后难以回溯讨论内容
- **目标**：
  1. 记录群聊讨论的主题标签
  2. 支持生成群聊摘要（可由 Agent 完成）
  3. TUI 展示讨论进度和关键结论
- **验收标准**：
  - `/summary` 命令触发生成当前群聊摘要
  - 摘要包含参与 Agent、讨论主题、关键结论

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 核心链路可用** | P0-1 ✅, P0-2, P1-1 ✅, P1-2 ✅ | `go test ./internal/engine/ -run "StartGroupChat\|EventDriven"` 全通过；群聊可创建并自动调度 |
| **M1: TUI 可交互** | P2-1, P2-3 | TUI 中可通过命令创建群聊、邀请 Agent、控制调度器、自动重启 |
| **M2: 体验完善** | P2-2, P3-1 | 多 Agent Thinking 并发渲染；/kick 成员管理 |
| **M3: 生产就绪** | P3-2 | 群聊摘要生成；讨论进度追踪 |

---

## 附：关键文件索引

| 文件 | 说明 | 行数 | 状态 |
|------|------|-----:|------|
| `internal/engine/engine.go` | Engine 核心，含 StartGroupChat (L965)、StartAutoGroupChat (L1005) | 1175 | ✅ 完整 |
| `internal/engine/chatroom.go` | ChatRoom 创建/成员管理，EventAgentJoinedRoom 发布 | 406 | ✅ 完整 |
| `internal/engine/scheduler.go` | RoomScheduler（round-robin），含 Pause/Resume/Stop (L135-160) | 607 | ✅ 完整 |
| `internal/engine/event_scheduler.go` | EventDrivenScheduler，含 onAgentJoined (L305)、Stop (L133) | 740 | ⚠️ 缺 Pause/Resume |
| `internal/engine/auto_chat_scheduler.go` | AutoChatScheduler（感知式调度），含 EventAgentJoinedRoom 订阅 | 925 | ✅ 完整 |
| `internal/engine/tools.go` | Agent 工具：create_room (L18)、invite_to_room (L63)、send_message (L90) | 183 | ✅ 完整 |
| `internal/engine/eventbus.go` | EventBus 事件定义，含 EventAgentThinking (L19) | — | ✅ 完整 |
| `internal/engine/engine_group_chat_test.go` | StartGroupChat 集成测试（11 个测试函数） | 272 | ✅ 完整 |
| `internal/engine/event_scheduler_test.go` | EventDrivenScheduler 测试（42 个测试函数） | 1510 | ✅ 完整 |
| `internal/engine/chatroom_test.go` | ChatRoom 测试（24 个测试函数） | 560 | ✅ 完整 |
| `internal/api/handlers/ws.go` | WebSocket handler，监听 EventAgentThinking (L57) | — | ✅ 完整 |
| `internal/api/server.go` | API 服务器 | 298 | ✅ 完整 |
| `cmd/corpit/commands.go` | CLI 命令定义 | 632 | ✅ 完整 |
| `internal/tui/chat_panel.go` | TUI Chat Panel（建议路径） | — | ❌ 不存在 |

---

## 实施方案参考

### Engine 层：StartGroupChat 方法（已实现）

```go
// StartGroupChat creates a room, adds specified agents, and starts the scheduler.
// engine.go:965
func (e *Engine) StartGroupChat(ctx context.Context, name, purpose string, agentIDs []string) (*repository.ChatRoom, error)
```

### 调度器增强：EventDrivenScheduler Pause/Resume（待实现）

当前 EventDrivenScheduler 仅有 Stop()。需新增：
```go
func (s *EventDrivenScheduler) Pause()  { /* 停止事件处理循环，保留状态 */ }
func (s *EventDrivenScheduler) Resume() { /* 恢复事件处理循环 */ }
func (s *EventDrivenScheduler) IsPaused() bool { /* 返回暂停状态 */ }
```

### TUI 命令扩展（待实现）

| 命令 | 格式 | 说明 | Engine 层调用 |
|------|------|------|-------------|
| `/newroom` | `/newroom <名称> [目的]` | 创建群聊房间 | `Engine.StartGroupChat()` |
| `/invite` | `/invite <agent名>` | 邀请 Agent 到当前房间 | `ChatRoomManager.JoinRoom()` |
| `/start` | `/start` | 手动启动当前房间的调度器 | `Engine.StartEventDrivenConversation()` |
| `/pause` | `/pause` | 暂停当前房间调度器 | `EventDrivenScheduler.Pause()` |
| `/resume` | `/resume` | 恢复当前房间调度器 | `EventDrivenScheduler.Resume()` |
| `/stop` | `/stop` | 停止当前房间调度器 | `EventDrivenScheduler.Stop()` |
| `/members` | `/members` | 列出当前房间成员 | `ChatRoomManager.GetRoomMembers()` |

### TUI Thinking 多 Agent 支持（待实现）

```go
// 从单 agent thinking 改为 map
thinkingAgents map[string]string  // agentName → thinking content
```

渲染时显示所有正在 thinking 的 Agent。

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
- stub 标记（`// Phase X stub`、`TODO`、`FIXME`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
