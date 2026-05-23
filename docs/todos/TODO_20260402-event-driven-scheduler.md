# Corpit TODO — 2026-04-02 — Event Driven Scheduler（事件驱动调度器）

> **如何使用本模板**
> 1. 本文档由 PLAN 10 改写为 TODO 模板格式，删除此提示块即可直接使用。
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
    task_p0_1[P0-1: 新增 ChatRoom Phase 字段与 DB Migration]
    task_p0_2[P0-2: 新增 4 个事件类型到 EventBus]
    task_p0_3[P0-3: 实现 ChatRoom Phase 转换逻辑]
    task_p0_4[P0-4: 重写 EventDrivenScheduler 替换轮询调度]
    task_p0_5[P0-5: Engine 集成 EventDrivenScheduler 替换旧引用]
    task_p1_1[P1-1: 实现 Agent WorkOnTask 独立工作循环]
    task_p1_2[P1-2: 新增 Agent 工作状态 Working/Reporting]
    task_p1_3[P1-3: 新增 transition_phase 工具]
    task_p2_1[P2-1: EventDrivenScheduler 单元测试覆盖]
    task_p2_2[P2-2: ChatRoom Phase 转换测试覆盖]
    task_p3_1[P3-1: 全量编译验证与集成测试]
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

将 Corpit 的 Agent 调度从 **polling-based round-robin** 改为 **event-driven + phase-based** 模式。

**触发因素**：当前轮询调度模式在 Agent 独立工作场景下效率低下——Agent 被强制按轮次发言，即使没有需要汇报的内容也占用调度周期。引入事件驱动 + 三阶段制（Planning → Execution → Review）可实现：

- Agent "有事才说，没事干活"，提高执行效率
- 聊天室引入三阶段自动流转，结构化协作流程
- Agent 具备独立工作循环能力，完成后自动汇报
- 依赖关系驱动：上游子任务完成自动触发下游

**架构概览**：

| Phase | 描述 | 调度方式 |
|-------|------|---------|
| `planning` | 团队讨论、任务拆解、分工 | round-robin + @mention 优先 |
| `execution` | 各 Agent 独立工作 | 纯事件驱动 |
| `review` | 评审产出物、决定通过/返工 | 评审者唯一触发 |

**新增事件类型**：

| 事件 | 触发时机 |
|------|---------|
| `room.phase_changed` | 房间阶段转换 |
| `agent.work_completed` | Agent 独立工作循环完成 |
| `task.all_subtasks_assigned` | 所有子任务已分配 |
| `task.dependency_resolved` | 上游依赖完成 |

**Agent 工作状态扩展**：

```
idle → assigned → working → reporting → idle
```

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/engine internal/agent internal/storage -name "*.go" | head -30

# 2. 确认现有调度器代码量（是真实实现还是 stub）
wc -l internal/engine/scheduler.go internal/engine/chatroom.go internal/engine/eventbus.go

# 3. 确认 stub 标记和 TODO
grep -rn "stub\|TODO\|FIXME\|panic\|unimplemented" internal/engine/*.go internal/agent/*.go | head -30

# 4. 确认测试覆盖
grep -rn "func Test" internal/engine/*_test.go internal/agent/*_test.go 2>/dev/null | wc -l

# 5. 确认现有 ChatRoom 模型（是否已有 Phase 字段）
grep -n "Phase\|phase" internal/storage/repository/room_repo.go internal/storage/migrations.go 2>/dev/null | head -20

# 6. 确认现有 EventBus 事件类型
grep -n "Event\|event" internal/engine/eventbus.go 2>/dev/null | head -20

# 7. 确认 Agent 状态定义
grep -n "Status\|status\|State\|state" internal/agent/profile.go 2>/dev/null | head -20
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前调度器核心架构缺陷，轮询模式无法支持事件驱动和阶段制，阻塞整个调度升级。

### [x] P0-1: 新增 ChatRoom Phase 字段与 DB Migration

- **实际现状**（源码核实）：
  - 文件：`internal/storage/repository/room_repo.go`（需核实行数）
  - ChatRoom 模型当前无 Phase 字段
  - `internal/storage/migrations.go` 中无 phase 相关 DDL
- **影响**：没有 Phase 字段，房间无法区分 planning/execution/review 阶段，三阶段制无法实现
- **目标**：
  1. 在 `storage/migrations.go` 新增 `ddlCorpV4`：`ALTER chatrooms ADD phase TEXT DEFAULT 'planning'`
  2. 在 `room_repo.go` ChatRoom 结构体增加 `Phase string` 字段
  3. 新增 `UpdatePhase(roomID, phase string) error` 方法
- **验收标准**：`go test ./internal/storage/...` 通过；ChatRoom 可读写 Phase 字段

---

### [x] P0-2: 新增 4 个事件类型到 EventBus

- **实际现状**（源码核实）：
  - 文件：`internal/engine/eventbus.go`（需核实行数）
  - 当前事件类型不包含 `room.phase_changed`、`agent.work_completed`、`task.all_subtasks_assigned`、`task.dependency_resolved`
- **影响**：没有这些事件类型，EventDrivenScheduler 无法响应阶段转换、任务完成等关键信号
- **目标**：
  1. 定义 `EventRoomPhaseChanged` 事件类型，携带 oldPhase/newPhase
  2. 定义 `EventAgentWorkCompleted` 事件类型，携带 agentID/taskID/产出物
  3. 定义 `EventAllSubtasksAssigned` 事件类型，携带 parentTaskID
  4. 定义 `EventDependencyResolved` 事件类型，携带 taskID/resolvedBy
- **验收标准**：`go test ./internal/engine/...` 中 EventBus 发布/订阅测试通过

---

### [x] P0-3: 实现 ChatRoom Phase 转换逻辑

- **实际现状**（源码核实）：
  - 文件：`internal/engine/chatroom.go`（需核实行数）
  - 当前无 Phase 相关方法
- **影响**：房间无法在 planning → execution → review 之间流转，三阶段制无法运作
- **目标**：
  1. 新增 `TransitionPhase(newPhase string) error` 方法，含合法性校验（只允许 planning→execution→review→planning 循环）
  2. 新增 `GetRoomPhase() string` 方法
  3. TransitionPhase 成功后发布 `room.phase_changed` 事件
- **验收标准**：`go test ./internal/engine/...` 中 phase 转换测试通过；非法转换返回 error

---

### [x] P0-4: 重写 EventDrivenScheduler 替换轮询调度

- **实际现状**（源码核实）：
  - 文件：`internal/engine/scheduler.go`（需核实行数）
  - 当前为 polling-based round-robin 实现
- **影响**：核心调度机制不支持事件驱动，Agent 被强制轮次发言，无法实现"有事才说"
- **目标**：
  1. 实现 `EventDrivenScheduler` 结构体，订阅 EventBus 事件
  2. `planning` 阶段：保留 round-robin + @mention 优先策略
  3. `execution` 阶段：纯事件驱动，监听 `agent.work_completed` 和 `task.dependency_resolved`
  4. `review` 阶段：仅评审者被触发发言
  5. 监听 `task.all_subtasks_assigned` 事件触发 execution 阶段开始
- **验收标准**：`go test ./internal/engine/scheduler_test.go` 重写为 EventDrivenScheduler 测试，全部通过

---

### [x] P0-5: Engine 集成 EventDrivenScheduler 替换旧引用

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine.go`（需核实行数）
  - 当前引用旧 RoomScheduler
- **影响**：即使 EventDrivenScheduler 实现完毕，Engine 仍使用旧调度器，新逻辑无法生效
- **目标**：
  1. 在 `engine.go` 中将 `RoomScheduler` 引用替换为 `EventDrivenScheduler`
  2. 确保 Engine 初始化时正确注入 EventBus 依赖
  3. 更新所有调用点适配新调度器接口
- **验收标准**：`go build ./...` 编译通过；`go test ./...` 全量测试通过

---

## P1 — 核心差异化卖点缺口

> P1 = 事件驱动架构的功能不完整导致"Agent 独立工作"核心价值主张无法兑现。

### [x] P1-1: 实现 Agent WorkOnTask 独立工作循环

- **实际现状**（源码核实）：
  - 文件：`internal/agent/runtime.go`（需核实行数）
  - 当前 Agent 无独立工作循环能力，仅在轮到发言时才执行
- **影响**：Agent 无法在 execution 阶段独立执行任务（读取任务 → 工具调用 → 产出物 → 汇报），事件驱动模式的核心优势无法体现
- **目标**：
  1. 新增 `WorkOnTask(ctx context.Context, task Task) error` 方法
  2. 工作循环：读取任务描述 → 调用工具执行 → 生成产出物 → 发布 `agent.work_completed` 事件
  3. 支持上下文取消（ctx.Done）以实现任务中断
  4. 错误处理：区分可重试错误与致命错误
- **验收标准**：Agent 可独立执行任务并在完成后触发事件；`go test ./internal/agent/...` 通过

---

### [x] P1-2: 新增 Agent 工作状态 Working/Reporting

- **实际现状**（源码核实）：
  - 文件：`internal/agent/profile.go`（需核实行数）
  - 当前 Agent 状态不包含 `working` 和 `reporting`
- **影响**：Agent 工作状态机不完整，无法准确追踪 Agent 是在执行任务还是汇报结果
- **目标**：
  1. 在 `profile.go` 新增 `StatusWorking = "working"` 和 `StatusReporting = "reporting"` 常量
  2. 状态流转：`idle → assigned → working → reporting → idle`
  3. 确保状态转换是线程安全的
- **验收标准**：Agent 状态可正确流转；并发场景下状态不冲突

---

### [x] P1-3: 新增 transition_phase 工具

- **实际现状**（源码核实）：
  - 文件：`internal/engine/tools.go`（需核实行数）
  - 当前无 phase 转换相关工具
- **影响**：Agent（特别是 Manager/Librarian）无法主动推进房间阶段，三阶段流转依赖外部触发
- **目标**：
  1. 新增 `transition_phase` MCP 工具，参数：`target_phase`
  2. 工具内部调用 `chatroom.TransitionPhase()`
  3. 权限控制：只有特定角色（Manager）可触发 phase 转换
- **验收标准**：Agent 可通过工具调用推进房间阶段；非授权角色调用返回权限错误

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（测试覆盖不足、边界场景未处理），影响日常开发体验和代码质量信心。

### [x] P2-1: EventDrivenScheduler 单元测试覆盖

- **实际现状**（源码核实）：
  - 文件：`internal/engine/scheduler_test.go`（需核实行数）
  - 当前测试为旧 RoomScheduler 的测试
- **缺失**：EventDrivenScheduler 在各 phase 下的调度行为未测试；事件响应逻辑未验证
- **目标**：
  1. 重写 `scheduler_test.go` 为 EventDrivenScheduler 测试
  2. 覆盖场景：planning 阶段 round-robin 调度、execution 阶段事件驱动、review 阶段评审者触发
  3. 覆盖边界：无 Agent 可调度时的空转、事件乱序处理、并发安全
- **验收标准**：`go test ./internal/engine/scheduler_test.go -v` 全部通过，覆盖主路径和边界场景

---

### [x] P2-2: ChatRoom Phase 转换测试覆盖

- **实际现状**（源码核实）：
  - 文件：`internal/engine/chatroom_test.go`（需核实行数）
  - 当前无 phase 转换相关测试
- **缺失**：合法转换路径、非法转换拒绝、事件发布验证均无测试
- **目标**：
  1. 新增 `TestTransitionPhase_Success`：planning→execution→review→planning 循环
  2. 新增 `TestTransitionPhase_InvalidTransition`：如 planning→review 应返回 error
  3. 新增 `TestTransitionPhase_EventPublished`：验证 `room.phase_changed` 事件正确发布
- **验收标准**：`go test ./internal/engine/chatroom_test.go -v` 全部通过

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（全量编译验证、集成测试、性能基准等）。

### [x] P3-1: 全量编译验证与集成测试

- **实际现状**（源码核实）：尚未进行全量编译和端到端验证
- **目标**：
  1. `go build ./...` 全量编译通过
  2. `go test ./...` 全量测试通过
  3. 端到端场景：创建房间 → planning 讨论 → 任务拆解 → execution 独立执行 → review 评审 → 循环
  4. 性能基准：对比轮询模式 vs 事件驱动模式在 5 Agent 场景下的调度延迟
- **验收标准**：`go build ./...` && `go test ./...` 零错误；端到端场景可完整运行

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 数据层与事件基础** | P0-1, P0-2 | Phase 字段可读写；4 个新事件可发布/订阅 |
| **M1: 调度器核心** | P0-3, P0-4, P0-5 | EventDrivenScheduler 替换旧调度器；三阶段流转可运行 |
| **M2: Agent 独立工作能力** | P1-1, P1-2, P1-3 | Agent 可独立执行任务并汇报；状态机完整；工具可用 |
| **M3: 测试覆盖与验证** | P2-1, P2-2, P3-1 | 全量测试通过；端到端场景验证；编译零错误 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/storage/migrations.go` | 新增 ddlCorpV4 Phase DDL | ❌ 未实现 |
| `internal/storage/repository/room_repo.go` | ChatRoom Phase 字段 + UpdatePhase | ❌ 未实现 |
| `internal/engine/eventbus.go` | 新增 4 个事件类型 | ❌ 未实现 |
| `internal/engine/chatroom.go` | TransitionPhase / GetRoomPhase | ❌ 未实现 |
| `internal/engine/scheduler.go` | 重写为 EventDrivenScheduler | ❌ 未实现 |
| `internal/engine/task.go` | checkParentCompletion 发布 dependency_resolved | ❌ 未实现 |
| `internal/engine/engine.go` | 集成 EventDrivenScheduler | ❌ 未实现 |
| `internal/engine/tools.go` | 新增 transition_phase 工具 | ❌ 未实现 |
| `internal/agent/runtime.go` | WorkOnTask 独立工作循环 | ❌ 未实现 |
| `internal/agent/profile.go` | StatusWorking / StatusReporting | ❌ 未实现 |
| `internal/engine/scheduler_test.go` | 重写为 EventDrivenScheduler 测试 | ❌ 未实现 |
| `internal/engine/chatroom_test.go` | Phase 转换测试 | ❌ 未实现 |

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
- stub 标记（`// TODO`、`// FIXME`、`panic("not implemented")`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出、benchmark 数字），不写"功能正常"
