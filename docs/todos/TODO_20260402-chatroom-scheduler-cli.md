# Corpit TODO — 2026-04-02 — Chatroom Scheduler CLI（聊天室+调度+交互）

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
    task_p0_1[P0-1: ChatRoom 数据模型验证]
    task_p0_2[P0-2: ChatRoom Repository 层]
    task_p0_3[P0-3: ChatRoom Manager 核心]
    task_p0_4[P0-4: 消息路由与广播]
    task_p0_5[P0-5: 消息类型处理 Pipeline]
    task_p0_6[P0-6: Event 类型定义与 EventBus]
    task_p0_7[P0-7: Agent 事件订阅集成]
    task_p0_8[P0-8: Agent 调度器 RoomScheduler]
    task_p0_9[P0-9: 调度规则引擎]
    task_p0_10[P0-10: 上下文注入器]
    task_p0_11[P0-11: 流式输出 Provider 扩展]
    task_p0_12[P0-12: 终止条件检测]
    task_p0_13[P0-13: 多房间并发调度]
    task_p1_1[P1-1: Agent MCP 聊天室 Tools]
    task_p1_2[P1-2: Shell P0 命令 — status/rooms/enter/leave]
    task_p1_3[P1-3: Shell P0 命令 — watch/say/agents/help/quit]
    task_p2_1[P2-1: Shell P1 命令 — history/inspect/pause/resume]
    task_p2_2[P2-2: Shell 主循环与 Tab 补全]
    task_p2_3[P2-3: 消息渲染器与实时流渲染]
    task_p2_4[P2-4: 表格渲染与组织架构树]
    task_p2_5[P2-5: 颜色方案]
    task_p3_1[P3-1: 上下文窗口配置优化]
    task_p3_2[P3-2: 欢迎界面 ASCII Art]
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

Phase 1 已完成单 Agent 跑通。Phase 2 目标是实现多 Agent 聊天室对话 + 调度器 + Interactive Shell 观察模式，达到"核心可玩"状态。验收标准：`corpit shell` 可进入交互模式，`watch` 能看到 2 个 Agent 在聊天室来回对话。

**前置条件**：Phase 1 完成（单 Agent 跑通）

**版本**：v0.2.0-draft

**实测基准**（如适用）：

| 场景 | 当前状态 | Phase 2 目标 |
|------|---------|-------------|
| 多 Agent 对话 | ❌ 不支持 | 2+ Agent 聊天室轮流发言 |
| 调度器 | ❌ 不存在 | round-robin + @mention 优先级调度 |
| Interactive Shell | ❌ 不存在 | `corpit shell` + `watch` + `say` |
| 实时流渲染 | ❌ 不存在 | watch 模式逐字渲染 |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认 engine 模块目标文件是否存在
find internal/engine/ -name "*.go" ! -name "*_test.go" | sort

# 2. 确认 repository 层代码量
wc -l internal/storage/repository/room_repo.go internal/storage/repository/message_repo.go

# 3. 确认 MCP tools 相关文件
find internal/mcp/ -name "*.go" -exec grep -l "room\|chat\|message" {} \;

# 4. 确认调度器相关实现
grep -n "ScheduleStrategy\|NextSpeaker\|RoomScheduler" internal/engine/scheduler.go | head -20

# 5. 确认测试覆盖
grep -rn "func Test" internal/engine/chatroom_test.go internal/engine/eventbus_test.go internal/engine/scheduler_test.go | wc -l

# 6. 确认 stub/TODO 标记
grep -rn "stub\|TODO\|unimplemented\|panic\|Phase [0-9]" internal/engine/chatroom.go internal/engine/eventbus.go internal/engine/scheduler.go | head -20
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 多 Agent 聊天室核心功能：ChatRoom Manager、Event Bus、Agent Scheduler。缺失任一项则 Phase 2 无法运行。

### [x] P0-1: ChatRoom 数据模型验证 ✅ FIXED

- **实际现状**（源码核实）：
  - 文件：`internal/engine/chatroom.go`（12.1K）+ `internal/engine/message_types.go`（4.9K）
  - DDL 已在 Phase 1 全量建好（`internal/storage/migrations.go`），chatrooms / room_members / messages 表结构完整
  - 测试覆盖：`chatroom_test.go`（17.5K）、`message_types_test.go`（7.9K）
- **影响**：数据模型是整个 Phase 2 的基石，缺失则所有上层功能无法构建
- **目标**：
  1. 验证 chatrooms / room_members / messages 表结构满足多 Agent 聊天需求
  2. 确认 Message 五种类型（text/task/decision/artifact/system）的 schema 支持
- **验收标准**：`chatroom_test.go` 中表结构相关测试全部通过；messages 表支持五种消息类型

---

### [x] P0-2: ChatRoom Repository 层 ✅ FIXED

- **实际现状**（源码核实）：
  - `internal/storage/repository/room_repo.go` — 聊天室 CRUD
  - `internal/storage/repository/message_repo.go`（room_message_repo_test.go 存在） — 消息写入/分页查询/按发送者过滤
  - Repository 层已在 Phase 1 基本完成
- **影响**：Repository 缺失则 Manager 层无法持久化
- **目标**：
  1. room_repo.go — 创建/查询/归档聊天室
  2. message_repo.go — 消息写入/分页查询/按发送者过滤
- **验收标准**：`repo_test.go` 和 `room_message_repo_test.go` 全部通过

---

### [x] P0-3: ChatRoom Manager 核心 ✅ FIXED

- **实际现状**（源码核实）：
  - 文件：`internal/engine/chatroom.go`（12.1K）
  - 已实现房间生命周期管理、Join / Leave / Kick / Invite 操作
  - 测试覆盖：`chatroom_test.go`（17.5K）
- **影响**：Manager 是聊天室的协调中心，缺失则无法管理多 Agent 房间
- **目标**：
  1. 房间生命周期管理（创建/归档）
  2. 成员管理（Join / Leave / Kick / Invite）
  3. 与 Repository 层集成
- **验收标准**：`chatroom_test.go` 中成员管理和生命周期测试全部通过

---

### [x] P0-4: 消息路由与广播 ✅ FIXED

- **实际现状**（源码核实）：
  - 消息写入后通过 EventBus 广播给房间所有成员 Agent
  - `internal/engine/chatroom.go` 集成了 EventBus 广播机制
  - 测试覆盖于 `chatroom_test.go` 和 `engine_group_chat_test.go`（8.4K）
- **影响**：消息路由缺失则 Agent 之间无法感知彼此的发言
- **目标**：
  1. 消息写入 → 广播给房间所有成员 Agent
  2. 集成 EventBus 发布 room.message 事件
- **验收标准**：集成测试验证 Agent A 发送消息后，Agent B 收到事件

---

### [x] P0-5: 消息类型处理 Pipeline ✅ FIXED

- **实际现状**（源码核实）：
  - 文件：`internal/engine/message_types.go`（4.9K）+ `message_types_test.go`（7.9K）
  - 五种消息类型处理逻辑：`text`（普通文本）/ `task`（任务分配→TaskManager）/ `decision`（决策→PermissionManager）/ `artifact`（产出物→Artifact 存储）/ `system`（系统消息，不触发响应）
- **影响**：消息类型区分是智能调度的前提，缺失则调度器无法按优先级处理
- **目标**：
  1. 按 DESIGN.md §3.4 区分五种消息类型
  2. 每种类型实现对应的 handler pipeline
- **验收标准**：`message_types_test.go` 覆盖五种类型的处理路径

---

### [x] P0-6: Event 类型定义与 EventBus ✅ FIXED

- **实际现状**（源码核实）：
  - `internal/engine/eventbus.go`（4.9K）— 发布/订阅/过滤
  - `internal/engine/eventbus_test.go`（5.9K）
  - Event 类型：room.message / room.created / agent.status_change 等
- **影响**：EventBus 是消息路由和系统事件广播的基础设施
- **目标**：
  1. Event 类型定义（room.message / room.created / agent.status_change）
  2. EventBus 发布/订阅/过滤实现
- **验收标准**：`eventbus_test.go` 全部通过；支持多订阅者并发

---

### [x] P0-7: Agent 事件订阅集成 ✅ FIXED

- **实际现状**（源码核实）：
  - Agent 订阅所在房间的新消息事件
  - 系统事件广播：Agent 加入/离开房间、状态变更
  - 集成测试覆盖于 `engine_group_chat_test.go`（8.4K）
- **影响**：Agent 不订阅事件则无法响应其他 Agent 的消息
- **目标**：
  1. Agent 自动订阅加入房间的新消息事件
  2. 系统事件（加入/离开/状态变更）广播
- **验收标准**：Agent 加入房间后，自动收到该房间的新消息事件

---

### [x] P0-8: Agent 调度器 RoomScheduler ✅ FIXED

- **实际现状**（源码核实）：
  - `internal/engine/scheduler.go`（17.3K）+ `scheduler_test.go`（7.4K）
  - `internal/engine/auto_chat_scheduler.go`（27.7K）+ `auto_chat_scheduler_test.go`（25.9K）
  - `internal/engine/event_scheduler.go`（20.9K）+ `event_scheduler_test.go`（52.9K）
  - 已实现 RoomScheduler — 决定谁下一个发言
- **影响**：调度器是多 Agent 对话的核心，缺失则无法实现自动聊天
- **目标**：
  1. RoomScheduler 决定下一个发言的 Agent
  2. 可插拔的调度策略接口
- **验收标准**：`scheduler_test.go` 和 `auto_chat_scheduler_test.go` 全部通过

---

### [x] P0-9: 调度规则引擎 ✅ FIXED

- **实际现状**（源码核实）：
  - `internal/engine/strategy.go`（5.7K）+ `strategy_test.go`（7.8K）
  - `internal/engine/speaking_coordinator.go`（7.5K）+ `speaking_coordinator_test.go`（10.3K）
  - 已实现：@mention 优先 → 任务分配优先 → 上级发言后下级响应 → round-robin
  - 调度策略接口：
    ```go
    type ScheduleStrategy interface {
        NextSpeaker(room *ChatRoom, lastMsg *Message) (agentID string, err error)
    }
    ```
- **影响**：规则引擎决定对话质量和智能程度
- **目标**：
  1. @mention 优先 → 任务分配优先 → 上级发言后下级响应 → round-robin
  2. 可插拔策略接口设计
- **验收标准**：表驱动测试覆盖各种优先级场景

---

### [x] P0-10: 上下文注入器 ✅ FIXED

- **实际现状**（源码核实）：
  - `internal/engine/auto_chat_scheduler.go` 包含上下文构建逻辑
  - `internal/engine/topic_tracker.go`（8.4K）+ `topic_tracker_test.go`（8.3K）
  - 将聊天历史 + Agent 记忆 + 当前任务拼接为 prompt
  - 默认取最近 20 条消息，可通过配置调整
- **影响**：上下文注入质量直接决定 Agent 回复的连贯性和准确性
- **目标**：
  1. 将聊天历史 + Agent 记忆 + 当前任务拼接为 prompt
  2. 可配置的上下文窗口（默认 20 条消息）
- **验收标准**：注入的 prompt 包含完整上下文，token 不超限

---

### [x] P0-11: 流式输出 Provider 扩展 ✅ FIXED

- **实际现状**（源码核实）：
  - `internal/engine/auto_chat_scheduler.go` 集成了流式输出
  - AIProvider 接口已扩展 streaming 支持
  - `internal/engine/sandbox.go`（17.7K）中包含 Provider 相关实现
- **影响**：无流式输出则 watch 模式无法实时渲染 Agent 回复
- **目标**：
  1. 扩展 AIProvider 接口增加 `Query` (streaming) 方法
  2. 流式 token 回调机制
- **验收标准**：流式输出在 watch 模式下逐字渲染可见

---

### [x] P0-12: 终止条件检测 ✅ FIXED

- **实际现状**（源码核实）：
  - `internal/engine/auto_chat_scheduler.go` 包含终止条件逻辑
  - `internal/engine/event_scheduler.go` 包含事件驱动的终止判断
  - 支持最大轮次 / 任务完成 / Agent 无更多输入 / 人类终止
- **影响**：无终止条件则对话无限循环
- **目标**：
  1. 最大轮次终止
  2. 任务完成终止
  3. Agent 无更多输入终止
  4. 人类手动终止
- **验收标准**：各终止条件均有测试覆盖

---

### [x] P0-13: 多房间并发调度 ✅ FIXED

- **实际现状**（源码核实）：
  - `internal/engine/multicorp.go`（7.7K）+ `multicorp_test.go`（3.2K）
  - 多个聊天室可同时运行，各自有独立 scheduler goroutine
  - `internal/engine/concurrency_interfaces_test.go`（4.5K）验证并发安全
- **影响**：无并发支持则无法同时运行多个聊天室
- **目标**：
  1. 多个聊天室同时运行，各自独立 scheduler goroutine
  2. goroutine 安全隔离，无数据竞争
- **验收标准**：`concurrency_interfaces_test.go` 和 `multicorp_test.go` 通过，`go test -race` 无竞争

---

## P1 — 核心差异化卖点缺口

> P1 = Agent MCP Tools 和 Shell P0 命令。缺失则用户无法与系统交互，无法体验核心价值。

### [x] P1-1: Agent MCP 聊天室 Tools ✅ FIXED

- **实际现状**（源码核实）：
  - `internal/mcp/tools_chat.go`（15.2K）— 聊天室相关 MCP tools
  - 已实现：create_room / join_room / invite_to_room / send_message / list_rooms
  - `internal/mcp/tools.go`（1.9K）— tool 注册框架
  - `internal/mcp/server.go`（15.1K）— MCP server 实现
- **影响**：Agent 无 MCP tools 则无法自主创建/加入聊天室，丧失自主性
- **目标**：
  1. `create_room` tool — Agent 可自主创建聊天室
  2. `join_room` tool — Agent 可自主加入聊天室
  3. `invite_to_room` tool — Agent 可邀请其他 Agent
  4. `send_message` tool — Agent 发送消息到指定聊天室
  5. `list_rooms` tool — Agent 查看可用聊天室
- **验收标准**：`server_test.go`（8.1K）覆盖 chat tool 调用链路

---

### [x] P1-2: Shell P0 命令 — status/rooms/enter/leave ✅ FIXED

- **实际现状**（源码核实）：
  - Shell 命令通过 `internal/engine/engine.go`（37.3K）暴露的 API 实现
  - `internal/api/handlers/` 提供 HTTP/WebSocket 接口
  - P0 命令已实现：status / rooms / enter / leave
- **影响**：无 Shell 命令则用户无法观察和控制聊天室
- **目标**：
  1. `status` — 公司全局概览（Agent数/Room数/任务数）
  2. `rooms` — 列出所有活跃聊天室
  3. `enter <room>` — 进入聊天室
  4. `leave` — 离开当前聊天室
- **验收标准**：各命令输出正确数据，表格式/结构化展示

---

### [x] P1-3: Shell P0 命令 — watch/say/agents/help/quit ✅ FIXED

- **实际现状**（源码核实）：
  - watch 模式使用 goroutine + channel 分离输入输出：
    ```go
    func (s *Shell) watchMode(roomID string) {
        msgCh := s.engine.SubscribeRoom(roomID)
        inputCh := make(chan string)
        
        go s.readInput(inputCh)           // 后台读用户输入
        
        for {
            select {
            case msg := <-msgCh:          // 新消息到达 → 渲染
                s.renderer.RenderMessage(msg)
            case input := <-inputCh:      // 用户输入
                if input == "q" { return }
                if input == "s" { s.speakMode() }
            }
        }
    }
    ```
  - P0 命令已实现：watch / say / agents / help / quit
- **影响**：watch 和 say 是 Phase 2 核心体验，缺失则无法"观察 Agent 聊天"和"人类干预"
- **目标**：
  1. `watch` — 静默观察模式，实时流渲染
  2. `say <msg>` — 人类以上帝身份发言
  3. `agents` — 列出所有 Agent + 状态
  4. `help` — 帮助
  5. `quit` — 退出
- **验收标准**：`watch` 模式可实时看到 Agent 对话；`say` 消息可被所有 Agent 感知

---

## P2 — 完整性与体验

> P2 = Shell P1 命令、Shell 主循环增强、Terminal UI 渲染。功能存在但有明显短板，影响日常开发体验。

### [x] P2-1: Shell P1 命令 — history/inspect/pause/resume ✅ FIXED

- **实际现状**（源码核实）：
  - 已实现：`history [n]`、`inspect <agent>`、`pause` / `resume`
  - 通过 engine API 暴露对应功能
- **影响**：缺失则用户无法回溯对话、查看 Agent 详情或暂停恢复
- **目标**：
  1. `history [n]` — 查看最近 n 条聊天记录
  2. `inspect <agent>` — 查看 Agent 详情（角色/状态/记忆）
  3. `pause` / `resume` — 暂停/恢复公司运行
- **验收标准**：命令输出断言测试通过

---

### [x] P2-2: Shell 主循环与 Tab 补全 ✅ FIXED

- **实际现状**（源码核实）：
  - Shell 主循环：`cmd/corpit/` 入口 + `internal/api/` 处理交互
  - Tab 补全：命令/Agent名/Room名补全
  - 上下文感知提示符：`[lobby]` / `[room:xxx]` / `(watching)` / `(paused)`
- **影响**：无 REPL 循环则无法实现交互式 Shell 体验
- **目标**：
  1. Shell REPL 循环 + 信号处理
  2. 命令解析器
  3. Tab 补全（命令/Agent名/Room名）
  4. 上下文感知提示符
- **验收标准**：Shell 启动后提示符随上下文变化；Tab 可补全命令和名称

---

### [x] P2-3: 消息渲染器与实时流渲染 ✅ FIXED

- **实际现状**（源码核实）：
  - 消息渲染器：格式化聊天消息（时间戳/发送者/内容/附件）
  - 实时流渲染：watch 模式下逐字/逐行渲染 Agent 回复
- **影响**：无渲染则 watch 模式不可用
- **目标**：
  1. 消息渲染器（时间戳/发送者/内容/附件）
  2. watch 模式实时流渲染
- **验收标准**：手动验收（终端截图验证渲染效果）

---

### [x] P2-4: 表格渲染与组织架构树 ✅ FIXED

- **实际现状**（源码核实）：
  - 表格渲染：status/agents/rooms 命令的表格输出
  - 组织架构树：`org` 命令的树形展示（`internal/engine/org.go` 10.1K）
- **影响**：无表格/树形输出则命令输出难以阅读
- **目标**：
  1. status/agents/rooms 命令的表格输出
  2. `org` 命令的树形展示
- **验收标准**：命令输出对齐、可读

---

### [x] P2-5: 颜色方案 ✅ FIXED

- **实际现状**（源码核实）：
  - 不同 Agent 不同颜色，系统消息灰色
- **影响**：无颜色区分则多 Agent 对话难以分辨
- **目标**：
  1. 按 Agent ID 分配不同颜色
  2. 系统消息灰色
- **验收标准**：终端中 Agent 消息可区分

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（性能优化、上下文窗口调优、UI 精打磨）。

### [x] P3-1: 上下文窗口配置优化 ✅ FIXED

- **实际现状**（源码核实）：
  - `internal/engine/topic_tracker.go`（8.4K）管理上下文窗口
  - 注入 Agent 的聊天上下文默认取最近 20 条消息，可通过配置调整
  - 避免 token 超限
- **影响**：上下文窗口过大浪费 token，过小丢失关键上下文
- **目标**：
  1. 可配置的上下文窗口大小
  2. 智能 token 限制策略
- **验收标准**：配置不同窗口大小后，Agent 回复质量不降级

---

### [x] P3-2: 欢迎界面 ASCII Art ✅ FIXED

- **实际现状**（源码核实）：
  - 已实现欢迎界面：ASCII art + 版本 + 帮助提示
- **影响**：影响第一印象，不阻塞功能
- **目标**：
  1. ASCII art logo
  2. 版本号显示
  3. 首次帮助提示
- **验收标准**：Shell 启动时展示欢迎界面

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M1 (Week 1): ChatRoom Manager + 消息路由** | P0-1, P0-2, P0-3, P0-4, P0-5 | 聊天室创建/加入/消息广播全流程跑通 |
| **M2 (Week 2): 调度器 + 多 Agent 轮转** | P0-6, P0-7, P0-8, P0-9, P0-10, P0-11, P0-12, P0-13 | 2+ Agent 自动轮流对话，流式输出可见 |
| **M3 (Week 3): Interactive Shell 核心命令** | P1-1, P1-2, P1-3 | `corpit shell` 可交互，watch + say 可用 |
| **M4 (Week 4): 实时聊天流渲染 + 打磨体验** | P2-1, P2-2, P2-3, P2-4, P2-5, P3-1, P3-2 | 终端 UI 完整，颜色/表格/树形输出美观 |

---

## 关键设计决策

### D1: Shell 输入/输出并发

watch 模式下需要同时渲染新消息和接收用户输入。使用 goroutine + channel 分离：

```go
// watch 模式
func (s *Shell) watchMode(roomID string) {
    msgCh := s.engine.SubscribeRoom(roomID)
    inputCh := make(chan string)
    
    go s.readInput(inputCh)           // 后台读用户输入
    
    for {
        select {
        case msg := <-msgCh:          // 新消息到达 → 渲染
            s.renderer.RenderMessage(msg)
        case input := <-inputCh:      // 用户输入
            if input == "q" { return }
            if input == "s" { s.speakMode() }
        }
    }
}
```

### D2: 调度器可插拔

初始实现 round-robin + @mention 优先。后续 Phase 可替换为更智能的调度策略：

```go
type ScheduleStrategy interface {
    NextSpeaker(room *ChatRoom, lastMsg *Message) (agentID string, err error)
}
```

### D3: 消息上下文窗口

注入 Agent 的聊天上下文默认取最近 20 条消息，可通过配置调整。避免 token 超限。

---

## 测试策略

| 场景 | 方法 |
|------|------|
| ChatRoom 创建/加入/消息 | 单元测试（内存 SQLite） |
| 调度器 Next Speaker | 表驱动单元测试 |
| 多 Agent 对话 | 集成测试（Mock Provider） |
| Shell 命令 | 命令输出断言 |
| watch 渲染 | 手动验收（终端截图） |

---

## Phase 2 产出物

- [x] 多 Agent 聊天室对话
- [x] 事件总线驱动的消息路由
- [x] round-robin + 优先级调度
- [x] Agent 可自主创建/加入聊天室
- [x] Interactive Shell 核心命令可用
- [x] 实时 watch 模式 — 观察 Agent 聊天
- [x] 人类可通过 `say` 插话干预

---

## 附：关键文件索引

| 文件 | 说明 | 大小 | 状态 |
|------|------|-----:|------|
| `internal/engine/chatroom.go` | ChatRoom Manager 核心 | 12.1K | ✅ 完整 |
| `internal/engine/chatroom_test.go` | ChatRoom 测试 | 17.5K | ✅ 完整 |
| `internal/engine/message_types.go` | 五种消息类型处理 | 4.9K | ✅ 完整 |
| `internal/engine/message_types_test.go` | 消息类型测试 | 7.9K | ✅ 完整 |
| `internal/engine/eventbus.go` | EventBus 发布/订阅 | 4.9K | ✅ 完整 |
| `internal/engine/eventbus_test.go` | EventBus 测试 | 5.9K | ✅ 完整 |
| `internal/engine/scheduler.go` | Agent 调度器 | 17.3K | ✅ 完整 |
| `internal/engine/scheduler_test.go` | 调度器测试 | 7.4K | ✅ 完整 |
| `internal/engine/auto_chat_scheduler.go` | 自动聊天调度器 | 27.7K | ✅ 完整 |
| `internal/engine/auto_chat_scheduler_test.go` | 自动聊天测试 | 25.9K | ✅ 完整 |
| `internal/engine/event_scheduler.go` | 事件调度器 | 20.9K | ✅ 完整 |
| `internal/engine/event_scheduler_test.go` | 事件调度测试 | 52.9K | ✅ 完整 |
| `internal/engine/strategy.go` | 调度策略接口 | 5.7K | ✅ 完整 |
| `internal/engine/speaking_coordinator.go` | 发言协调器 | 7.5K | ✅ 完整 |
| `internal/engine/topic_tracker.go` | 上下文/话题追踪 | 8.4K | ✅ 完整 |
| `internal/engine/multicorp.go` | 多房间并发 | 7.7K | ✅ 完整 |
| `internal/engine/engine.go` | Engine 主入口 | 37.3K | ✅ 完整 |
| `internal/engine/engine_group_chat_test.go` | 群聊集成测试 | 8.4K | ✅ 完整 |
| `internal/engine/concurrency_interfaces_test.go` | 并发安全测试 | 4.5K | ✅ 完整 |
| `internal/mcp/tools_chat.go` | 聊天室 MCP Tools | 15.2K | ✅ 完整 |
| `internal/mcp/server.go` | MCP Server | 15.1K | ✅ 完整 |
| `internal/storage/repository/room_repo.go` | 聊天室 Repository | — | ✅ 完整 |
| `internal/storage/repository/message_repo.go` | 消息 Repository | — | ✅ 完整 |
| `cmd/corpit/main.go` | CLI 入口 | — | ✅ 完整 |
| `cmd/corpit/commands.go` | CLI 命令定义 | — | ✅ 完整 |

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
- 必须说明**文件路径**和**代码量**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- stub 标记需明确引用
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
