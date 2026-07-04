# DSN_27：多 Agent 群聊 Orchestration 模式增强

> 在 Corpit 房间粒度引入"编排模式"概念，让用户为群聊房间在 5 种调度语义中选择：
> 自由涌现（freeform）、严格链式（sequential）、并发扇出（concurrent）、社交化转交（handoff）、
> 编排器主导（groupchat）。一期不改 freeform 行为，新模式通过独立 OrchestrationScheduler 承载。

- **状态**：draft（待 Lead 审计）
- **作者**：designer
- **创建日期**：2026-07-03
- **关联**：[DSN_17 群聊编排前置](DSN_17_group_chat_orchestration.md)、[DSN_18 自动群聊](DSN_18_auto_group_chat.md)、
  [todo 20260703-chat-orchestration-modes](../todos/20260703-chat-orchestration-modes.md)
- **参考实现**：`agent-framework/python/packages/orchestrations`（Sequential / Concurrent / Handoff / GroupChat / Magentic 5 种 builder）

---

## 1. 背景与动机

### 1.1 业务上下文

Corpit 当前群聊只有一种编排语义——**自由涌现式**（freeform）：
`AutoChatScheduler` 在 `EventRoomMessage` 上扇出，每个 agent 跑三层感知层（社交图 + 语义匹配 + 话题）+ 内心独白，
自主决定 `[PASS]` / 发言；`SpeakingCoordinator` 批处理聚合、限流、去重、循环检测。这套机制在 DSN_18 中定型，
生产稳定，但只覆盖"自然对话"这一种风格。

实际工作中存在大量需要**严格编排**的场景：

- **评审流水线**：CEO → 架构师 → 工程师 顺序产出意见，不能跳序、不能并发。
- **并发采集**：3 个调研 agent 同时各自检索，全部完成后进入聚合轮。
- **专家转交**：triage agent 通过 @mention 把发言权交给特定专家，期间其他人静默。
- **可插拔选人**：用 round-robin / 自定义打分函数决定谁接话，而非感知层。

微软 Agent Framework 的 `orchestrations` 包正好把上述模式抽象成 5 种 builder。本设计把这些语义移植到 Corpit，
让用户在创建房间时选择编排方式，现有 agent（CEO / 架构师 / 产品 / 工程师）零改造兼容。

### 1.2 现状架构简图（freeform 调度链路）

```
CreateRoom handler
   └─ scheduler_type ∈ {"event_driven","auto"} 散落判断
      └─ Start{Auto,EventDriven}Conversation
         └─ AutoChatScheduler
              ├─ onMessage: 扇出 evaluateAgent(per member)
              │    ├─ MentionModeExclusive 静默非 @ 者
              │    ├─ DegradationMode=Minimal 只回 @
              │    └─ Perceive(graph+semantic+topic) → DecisionSilence/Consider/ReplyNow
              ├─ ReplyNow / Consider → SpeakingCoordinator.Submit
              └─ SpeakingCoordinator
                   ├─ BatchWindow 聚合
                   ├─ MaxPerTrigger=2 截断（默认）
                   ├─ LoopDetector 切断 A↔B 往返
                   └─ 排序后 SendMessage 落库
```

### 1.3 Gap 分析

| 需求 | 现状能力 | 缺口 |
|------|---------|------|
| 严格按序 A→B→C→A | 无——感知层可能让 B 沉默 | 需要中心化 loop + 发言令牌 |
| 并发全员发言一轮 | SpeakingCoordinator 会做 MaxPerTrigger=2 截断 | 新模式需 bypass |
| @mention 独占发言权 | MentionModeExclusive 接近，但只静默当轮、不锁定下一轮 | 需要跨轮锁定语义 |
| 可插拔选人策略 | 固定走感知层 | 需要 SpeakerSelector 接口 |
| 房间级模式标识 | 仅有 room_type(group/direct) | 需要新列 orchestration_mode |

---

## 2. 目标与非目标

### 2.1 SMART 目标（一期）

1. **可枚举**：定义 `ChatOrchestrationMode` 枚举，含 `freeform | sequential | concurrent | handoff | groupchat` 共 5 种。
2. **可持久化**：`chatrooms` 表新增 `orchestration_mode` / `orchestration_config` 两列，默认 `freeform`，向后兼容。
3. **可选择**：创建房间时（API + 前端）可指定 mode；mode=`freeform` 时现有房间行为零变化。
4. **可调度**：每种非 freeform 模式由新建 `OrchestrationScheduler` 承载，每种满足"终止保证 / 错误不泄漏 /
   Stop 后 Done 关闭 / MaxTurns 生效 / DecisionRecord 写入"5 项不变式。
5. **可观测**：新增 `EventOrchestrationModeChanged` 事件 + `audit_log` 落盘；DecisionRecord 增加
   `Reason` / `SelectedBy` 字段记录模式选择理由。

### 2.2 一期范围（必须做）

- 4 种新模式 + freeform 共 5 种编排方式
- 新建独立 `OrchestrationScheduler`，内部双代码路径
- `SpeakerSelector` + `TerminationPolicy` 两个内部接口
- 数据库迁移（chatrooms 加 2 列）+ DecisionRecord 加 2 列
- `resolveScheduler(roomID)` 工厂统一封装 scheduler 启动判断
- 前端 `CreateRoomDialog` 模式选择 + Sequential 顺序编辑
- DM 房间豁免（强制 freeform 行为）

### 2.3 非目标（明确不做）

- **Magentic 模式**：manager agent + 进度账本 + 计划评审。理由：与"日常运作"哲学冲突、成本爆炸、
  多数场景可由 groupchat+selection_func 替代。二期扩展点保留接口。
- **房间运行中热切换 mode**：涉及 scheduler 优雅 Stop + 状态保留 + 消息交接，复杂度高。一期仅创建时选定。
- **显式 `corpit_handoff_to` MCP 工具**：一期用 @mention 表达 handoff。减少工具表面积与 prompt 改造。
- **修改 freeform 行为**：AutoChatScheduler 一行代码不动，现有测试零修改通过。

---

## 3. 现状分析

### 3.1 现有 scheduler 体系

| Scheduler | 文件 | 范式 | 使用场景 |
|-----------|------|------|---------|
| `RoomScheduler` | `scheduler.go` | 中心化 loop + `ScheduleStrategy` | legacy，planning 阶段 round-robin |
| `EventDrivenScheduler` | `event_scheduler.go` | 事件扇出 + phase 感知 | 任务驱动群聊（执行/评审阶段） |
| `AutoChatScheduler` | `auto_chat_scheduler.go` | 事件扇出 + 感知层 + 内心独白 | freeform 自由涌现群聊（主力） |

引擎层散落 4 处"启动哪个 scheduler"的判断点：
`CreateRoom` handler（line 591-598）、`StartGroupChat` / `StartAutoGroupChat`、`restartScheduler`、
`SendMessage` 间接路径。这些点目前各自硬编码 if/else，是 factory 化的必要动机。

### 3.2 AutoChatScheduler 关键耦合点（新模式必须规避）

- `MentionModeExclusive`（默认）：消息含 @mention 时非 @ 者**当轮**静默。
  Sequential 要求"无人 @ 也按序"，与 exclusive 冲突。
- `DegradationMode=Minimal`：只回 @。Sequential 同样冲突。
- `MaxRepliesPerTrigger=2`：截断到 2 个 agent。Sequential 链 / Concurrent 全员需 bypass。
- `LoopDetector`（windowSize=10, threshold=6）：A↔B 往返 6 次触发切断。
  Handoff 合法 A→B→A→B 会被误判。
- `SpeakingCoordinator.processGroup`：MaxPerTrigger 截断 + 排序 + 去重。
  Concurrent 模式需用 MaxPerTrigger=∞ 或绕过 coordinator。

### 3.3 命名冲突提示

`internal/engine/task_orchestrator.go:14` 已定义 `OrchestrationStage`（任务编排状态机：
created / decomposing / planning / executing / reporting / completed）。
**本设计禁用 `OrchestrationStage` 命名**，统一用 `ChatOrchestrationMode`，与任务编排完全正交。

---

## 4. 方案设计

### 4.1 整体架构

```
                            ┌─────────────────────────────────────┐
                            │  resolveScheduler(roomID) 工厂       │
                            │  (统一封装 scheduler 启动判断)        │
                            └───────┬─────────────────┬───────────┘
                                    │                 │
                   mode=freeform ───┘                 └─── mode ∈ {seq,concur,handoff,gc}
                            │                                   │
                ┌───────────▼──────────┐         ┌──────────────▼──────────────┐
                │ AutoChatScheduler    │         │ OrchestrationScheduler      │
                │ (不动)               │         │ (新建)                      │
                │ - 感知层 + [PASS]    │         │                             │
                │ - SpeakingCoord      │         │  双代码路径：                │
                └──────────────────────┘         │  ┌─ 中心化 loop (seq/handoff)│
                                                 │  │   - 发言令牌              │
                                                 │  │   - TerminationPolicy    │
                                                 │  └─ 事件扇出 (concur/gc)    │
                                                 │      - SpeakerSelector     │
                                                 │      - SpeakingCoordinator │
                                                 └─────────────────────────────┘
```

**设计原则**：
- AutoChatScheduler 是生产稳定路径，零修改。
- OrchestrationScheduler 与 AutoChat 在引擎层并列注册（独立的 `orchSchedulers map[string]*OrchestrationScheduler`）。
- 模式间互斥：一个房间同时只有一个 scheduler 运行，由 mode 决定。
- 中心化 loop 复用 `RoomScheduler` 范式（cancel + done + select），但状态机不同。

### 4.2 五种模式调度语义

| 模式 | 触发方式 | 选人策略 | 终止条件 | 与 freeform 关键差异 |
|------|---------|---------|---------|---------------------|
| `freeform` | EventRoomMessage 扇出 | 感知层打分 | MaxTurns / AllPassed / 闲时 | （现有，不动） |
| `sequential` | 中心化 loop，单触发 | `agent_order` 数组下标递增 | 走完 K 轮 / MaxTurns | 强制顺序，忽略感知评分；MaxRepliesPerTrigger bypass |
| `concurrent` | EventRoomMessage 扇出 | 全员 REPLY_NOW（不分评分） | 全员回完一轮即止 | 用 SpeakingCoordinator 但 MaxPerTrigger=∞ |
| `handoff` | 中心化 loop + 发言令牌 | 默认 = 上一发言者 @ 的目标；无 @ 时回退 round-robin | 连续 N 轮无 @ 目标（HandoffNoTarget） / MaxTurns | 跨轮独占；LoopDetector mode-aware |
| `groupchat` | EventRoomMessage 扇出 | 可插拔 `selection_func`：`perception`（默认）/ `round_robin` / 自定义 | MaxTurns / AllPassed | 策略接口化，默认等同 freeform 的感知层 |

### 4.3 `ChatOrchestrationMode` 类型定义

```go
// internal/engine/orchestration.go（新文件）

// ChatOrchestrationMode selects how speakers are chosen in a group chat room.
//
// 注意：禁用 "OrchestrationStage" 命名——后者已被 task_orchestrator.go 占用
// 表示任务编排状态机，与本类型完全正交。
type ChatOrchestrationMode string

const (
    // ModeFreeform: 现有自由涌现式（AutoChatScheduler + 感知层 + [PASS]）。
    // 默认值，零行为变化。
    ModeFreeform ChatOrchestrationMode = "freeform"

    // ModeSequential: 严格按预设顺序链式触发（A→B→C→...）。
    ModeSequential ChatOrchestrationMode = "sequential"

    // ModeConcurrent: 并发扇出，所有 agent 同时被触发后聚合进入下一轮。
    ModeConcurrent ChatOrchestrationMode = "concurrent"

    // ModeHandoff: @mention 强化语义，被 @ 者获得下一轮独占发言权。
    ModeHandoff ChatOrchestrationMode = "handoff"

    // ModeGroupChat: 编排器主导的 selection_func 策略（round-robin / 感知 / 可插拔）。
    ModeGroupChat ChatOrchestrationMode = "groupchat"
)

// OrchestrationConfig 是 orchestration_config JSON 列的反序列化结构。
// 不同 mode 用不同字段，未用字段保持零值。
type OrchestrationConfig struct {
    // Sequential: agent 顺序，按数组下标循环。空则按成员加入顺序 + 层级排序。
    AgentOrder []string `json:"agent_order,omitempty"`
    // Sequential: 循环几轮后停止（0 = 仅一轮，K = K+1 轮）。
    Rounds int `json:"rounds,omitempty"`
    // GroupChat: selection 策略名。"perception"(默认) | "round_robin" | 自定义注册名。
    SelectionFunc string `json:"selection_func,omitempty"`
    // GroupChat: round-robin 模式下每轮选 N 个（默认 1）。
    SelectPerTurn int `json:"select_per_turn,omitempty"`
    // Handoff: 连续多少轮无 @ 目标后停止（默认 2）。
    HandoffIdleLimit int `json:"handoff_idle_limit,omitempty"`
}

// ParseMode 校验字符串并返回 ChatOrchestrationMode。
// 未识别值返回错误，避免 DB 脏数据导致沉默错误。
func ParseMode(s string) (ChatOrchestrationMode, error) { ... }

// NeedsOrchestrationScheduler 判断是否需要走 OrchestrationScheduler（而非 AutoChat）。
// freeform → false（走 AutoChat）；其余 → true。
func (m ChatOrchestrationMode) NeedsOrchestrationScheduler() bool {
    return m != ModeFreeform
}
```

### 4.4 `SpeakerSelector` 接口（事件扇出路径策略）

```go
// internal/engine/speaker_selector.go（新文件）

// SpeakerSelector decides which agents should speak for a given trigger message.
// 用于 OrchestrationScheduler 的"事件扇出路径"（concurrent / groupchat）。
// sequential / handoff 走中心化 loop，不经过此接口。
type SpeakerSelector interface {
    // SelectNext 返回本轮应发言的 agent 列表（可多于 1 个用于 concurrent）。
    // candidates 已排除 sender 和不在场成员。
    SelectNext(ctx context.Context, room *repository.ChatRoom,
        trigger *repository.Message, candidates []*repository.RoomMember,
    ) []SelectionResult
}

// SelectionResult 是 SelectNext 的单条结果。
type SelectionResult struct {
    AgentID string
    Score   float64 // 用于 SpeakingCoordinator 排序，concurrent 全员同分即可
    Reason  string  // 写入 DecisionRecord.Reason，便于审计
}

// --- 内置实现 ---

// PerceptionSelector: 复用 AutoChat 感知层（graph+semantic+topic+mentioned）。
// GroupChat 默认策略，语义等同 freeform 但绕过 [PASS]/inner monologue（在 OrchestrationScheduler 内）。
type PerceptionSelector struct {
    socialGraph  *SocialGraph
    topicTracker *TopicTracker
    registry     *AgentRegistry
}

// RoundRobinSelector: 轮询，记忆 lastIdx per room。
type RoundRobinSelector struct {
    mu      sync.Mutex
    lastIdx map[string]int // roomID → 下标
}

// ConcurrentSelector: 全员返回，Score=1.0，Reason="concurrent_broadcast"。
type ConcurrentSelector struct{}

// selectorRegistry 支持自定义 selection_func 注册（二期扩展点）。
type selectorRegistry struct {
    funcs map[string]SpeakerSelector
}
```

### 4.5 `TerminationPolicy` 接口（中心化 loop 终止判定）

```go
// internal/engine/termination_policy.go（新文件）

// TerminationPolicy decides whether the orchestration loop should stop.
// 中心化 loop 路径专用（sequential / handoff）。
type TerminationPolicy interface {
    ShouldStop(state LoopState) (stop bool, reason string)
}

// LoopState 是 policy 判定依据的快照（只读快照，loop 每轮重新构建）。
type LoopState struct {
    RoomID        string
    Mode          ChatOrchestrationMode
    TurnCount     int
    MaxTurns      int
    RoundCount    int         // sequential 已完成的完整轮数
    ConsecutiveNoAt int       // handoff 连续无 @ 的轮数
    LastSpeakers  []string    // 最近发言序列（用于循环检测）
    Members       []*repository.RoomMember
}

// --- 内置实现 ---

// SequentialRoundPolicy: 走完 K 轮后停止（K 来自 config.Rounds+1，0 表示一轮）。
type SequentialRoundPolicy struct{ TargetRounds int }

// MaxIterationsPolicy: 包装现有 MaxTurns 语义，TurnCount >= MaxTurns 即停。
// 通常作为组合策略与其他 policy AND 组合。
type MaxIterationsPolicy struct{ MaxTurns int }

// AllPassedPolicy: 连续全员 PASS（仅适用于允许 [PASS] 的模式）。
type AllPassedPolicy struct{ PassThreshold int }

// HandoffNoTargetPolicy: 连续 N 轮无 @ 目标 → 停止（默认 N=2）。
type HandoffNoTargetPolicy struct{ IdleLimit int }

// CompositePolicy: AND 组合多个 policy，任一返回 stop 即停。
type CompositePolicy struct{ Policies []TerminationPolicy }
```

### 4.6 `OrchestrationScheduler` 双代码路径

```go
// internal/engine/orchestration_scheduler.go（新文件）

// OrchestrationScheduler 承载 4 种非 freeform 编排模式。
//
// 内部双代码路径：
//   - 中心化 loop 路径（sequential / handoff）：放弃 onMessage 扇出，
//     用类似 RoomScheduler 的中心 loop + 发言令牌
//   - 事件扇出路径（concurrent / groupchat）：复用 SpeakingCoordinator + SpeakerSelector
type OrchestrationScheduler struct {
    roomID   string
    mode     ChatOrchestrationMode
    config   OrchestrationConfig

    chatMgr     *ChatRoomManager
    registry    *AgentRegistry
    eventBus    *EventBus
    coordinator *SpeakingCoordinator   // 仅 concur/gc 用
    decisionRepo *repository.DecisionRecordRepo

    // 中心化 loop 路径
    termination TerminationPolicy

    // 事件扇出路径
    selector    SpeakerSelector

    // 公共状态
    turnCount   int
    cancel      context.CancelFunc
    done        chan struct{}
    subs        []Subscription
    mu          sync.Mutex
    logger      *slog.Logger
    corpLogger  *slog.Logger
}

func NewOrchestrationScheduler(...) (*OrchestrationScheduler, error) {
    // 校验 mode + config，按 mode 选择 selector / termination
}

// Start 按 mode 走不同入口
func (s *OrchestrationScheduler) Start(ctx context.Context) {
    switch s.mode {
    case ModeSequential, ModeHandoff:
        s.startCentralLoop(ctx)   // 不订阅 EventRoomMessage
    case ModeConcurrent, ModeGroupChat:
        s.startEventFanout(ctx)   // 订阅 EventRoomMessage + 用 coordinator
    }
}
```

#### 4.6.1 中心化 loop 路径（sequential / handoff）

```go
// 伪代码
func (s *OrchestrationScheduler) startCentralLoop(ctx context.Context) {
    ctx, s.cancel = context.WithCancel(ctx)
    go func() {
        defer close(s.done)
        for {
            // 1. 取 trigger 消息（最近一条非系统消息）
            // 2. 计算下一个发言者
            //    - sequential: order[turnCount % len(order)]
            //    - handoff: 从 trigger 内容 @mention 解析；无 @ 则回退 round-robin
            // 3. 构造 LoopState，调用 termination.ShouldStop
            // 4. invokeAgentSequential(agentID, modeSpecificPrompt)
            //    - 不走感知层（强制发言，不 [PASS]）
            //    - sequential: prompt 注入"你处于严格按序链，请直接产出意见"
            //    - handoff: prompt 注入"你可以用 @name 把发言权交给下一位"
            // 5. SendMessage 落库 → 触发 EventRoomMessage
            //    （注意：AutoChat 不在本房间运行，不会二次扇出）
            // 6. turnCount++，更新 handoff 状态
        }
    }()
}
```

**Sequential 关键约束**：
- 不订阅 EventRoomMessage，避免自己发的消息触发自我扇出。
- 当用户发新消息时，loop 把它当作新 trigger，从 order[0] 重启链。
- `Rounds` 控制循环轮数；MaxTurns 作为硬上限兜底。

**Handoff 关键约束**：
- 解析 trigger 的 @mention；命中即赋发言令牌；未命中则 `HandoffNoTargetPolicy` 计数 +1。
- LoopDetector 在本路径**禁用**（mode-aware，见风险章节），改用 TerminationPolicy 控制。
- 跨轮锁定：上一发言者 @ 的目标在下一轮**独占**发言权，其他人本轮静默。

#### 4.6.2 事件扇出路径（concurrent / groupchat）

```go
func (s *OrchestrationScheduler) startEventFanout(ctx context.Context) {
    ctx, s.cancel = context.WithCancel(ctx)
    s.subs = append(s.subs, s.eventBus.Subscribe(EventRoomMessage, func(e Event) {
        if e.RoomID == s.roomID {
            go s.onMessageFanout(ctx, e)
        }
    }))
    // coordinator 已在构造时 Start
}

func (s *OrchestrationScheduler) onMessageFanout(ctx context.Context, e Event) {
    msg := e.Data.(*repository.Message)
    if msg.SenderID == "system" { return }

    members, _ := s.chatMgr.ListMembers(ctx, s.roomID)
    candidates := filterOutSender(members, msg.SenderID)

    selections := s.selector.SelectNext(ctx, room, msg, candidates)
    for _, sel := range selections {
        rt, _ := s.registry.Get(sel.AgentID)
        reply, err := s.generateReply(ctx, rt, msg, s.modeSpecificPrompt())
        if err != nil { continue }
        if IsPassResponse(reply) {
            // groupchat 仍允许 [PASS]；concurrent 视为沉默
            s.recordDecision(sel, "PASS", sel.Reason)
            continue
        }
        s.coordinator.Submit(&SpeakRequest{
            AgentID: sel.AgentID, RoomID: s.roomID,
            TriggerID: msg.ID, Content: reply, Score: sel.Score,
        })
        s.recordDecision(sel, "REPLY", sel.Reason)
    }
}
```

**Concurrent 关键约束**：
- 用专用 `ConcurrentCoordinator`：MaxPerTrigger = ∞（即 `len(candidates)`），LoopDetector 禁用。
  实现方式：构造时传 `SpeakingCoordinatorConfig{MaxPerTrigger: len(members)}`，并在 `processGroup` 前置
  `if mode==concurrent { skip loop check }`，或直接构造一个不带 LoopDetector 的 coordinator 变体。
- 不做内容去重（concurrent 本就可能各有角度）。

**GroupChat 关键约束**：
- 默认 selector = PerceptionSelector（语义等同 freeform，但 prompt 不教 [PASS]）。
- `selection_func="round_robin"` 时用 RoundRobinSelector。
- 自定义 selection_func 通过 `selectorRegistry` 注册（二期）。

### 4.7 `resolveScheduler` 工厂

```go
// internal/engine/engine.go 内新增

// resolveScheduler 统一封装"房间该启动哪个 scheduler"的判断。
// 所有调用点（CreateRoom handler、StartGroupChat、StartAutoGroupChat、
// restartScheduler、SendMessage 间接路径）必须经过此函数，禁止再写 if mode == ...。
//
// 决策矩阵：
//   room_type=direct            → AutoChat（freeform 行为），忽略 mode
//   mode=freeform               → AutoChat
//   mode ∈ {sequential,concurrent,handoff,groupchat} → OrchestrationScheduler
func (e *Engine) resolveScheduler(ctx context.Context, roomID string) schedulerKind {
    room, err := e.ChatRoomManager.GetRoom(ctx, roomID)
    if err != nil || room == nil {
        return schedulerAutoChat // 安全回退
    }
    if room.IsDirect() {
        return schedulerAutoChat // DM 豁免
    }
    mode, _ := ParseMode(room.OrchestrationMode)
    if mode.NeedsOrchestrationScheduler() {
        return schedulerOrchestration
    }
    return schedulerAutoChat
}

// 启动入口
func (e *Engine) startSchedulerForRoom(ctx context.Context, roomID string) error {
    switch e.resolveScheduler(ctx, roomID) {
    case schedulerOrchestration:
        return e.startOrchestration(ctx, roomID)
    default:
        cfg := e.AutoChatConfigFromSettings()
        e.StartAutoConversation(ctx, roomID, cfg)
        return nil
    }
}
```

**改造点**：
- `handlers.go::CreateRoom` (line 591-598)：删除 if/else，调用 `eng.startSchedulerForRoom`。
- `engine.go::StartGroupChat` / `StartAutoGroupChat`：合并为一个 `startGroupChat(ctx, name, purpose, agentIDs, mode, config)`。
- `engine.go::restartScheduler` (line 965-975)：调用 `startSchedulerForRoom`。
- 现有 `SchedulerType` 请求字段保留作为 `freeform` 事件驱动 vs 自动群聊的细分（在 freeform 内部），
  但 orchestration_mode 是更高层调度语义。

### 4.8 数据模型变更

#### 4.8.1 chatrooms 表（新建 migration `ddlCorpV11`）

```sql
-- ddlCorpV11: orchestration 模式（参考 ddlCorpV9 room_type 模板）
ALTER TABLE chatrooms ADD COLUMN orchestration_mode TEXT NOT NULL DEFAULT 'freeform';
ALTER TABLE chatrooms ADD COLUMN orchestration_config TEXT NOT NULL DEFAULT '';

-- 现有房间全部 backfill 为 freeform（已是 DEFAULT，无需显式 UPDATE）
```

迁移注册（参考 `internal/storage/migrations.go` 现有 ddlCorpV9-V10 的注册模式）：
在 `corpMigrations` 数组追加 `{Version: version{0, 0, 10}, SQL: ddlCorpV11}`。

#### 4.8.2 decision_records 表（新建 migration `ddlCorpV12`）

```sql
-- ddlCorpV12: DecisionRecord 增加模式审计字段
ALTER TABLE decision_records ADD COLUMN reason TEXT NOT NULL DEFAULT '';
ALTER TABLE decision_records ADD COLUMN selected_by TEXT NOT NULL DEFAULT '';
-- selected_by: 触发选择的来源，如 "perception" / "round_robin" / "sequential_order" /
--              "handoff_mention" / "concurrent_broadcast"
```

#### 4.8.3 Go 结构体变更

```go
// internal/storage/repository/room_repo.go

type ChatRoom struct {
    ID         string
    CorpID     string
    Name       string
    Purpose    string
    TaskID     string
    RoomType   RoomType
    Phase      RoomPhase
    Status     string
    CreatedBy  string
    CreatedAt  time.Time
    ArchivedAt *time.Time

    // 新增字段
    OrchestrationMode   string // ChatOrchestrationMode 的字符串值，默认 "freeform"
    OrchestrationConfig string // JSON 字符串，反序列化为 engine.OrchestrationConfig
}
```

`CreateRoom` / `GetRoom` / `scanRooms` / `ListActiveRooms` / `ListRoomsByAgent` / `FindByName` 的 SQL 和
Scan 调用全部加两列。`CreateRoom` 默认值 `orchestration_mode='freeform'`。

```go
// internal/storage/repository/decision_record_repo.go

type DecisionRecord struct {
    ID              string
    EventID         string
    AgentID         string
    RoomID          string
    GraphScore      float64
    SemanticScore   float64
    TopicScore      float64
    CompositeScore  float64
    Decision        string
    MonologueAction string
    FinalAction     string
    Reasoning       string
    CreatedAt       time.Time

    // 新增字段（向后兼容：旧数据零值为 ""，新模式写入选择理由）
    Reason     string // 人类可读的选择理由（如 "round_robin idx=2"）
    SelectedBy string // 选择来源标识（perception / round_robin / sequential_order / ...）
}
```

`Create` / `scanDecisionRecord` 的 SQL 与 Scan 同步加两列，旧数据自动回填 ""。

#### 4.8.4 `roomDTO` 与 API 契约

```go
// internal/api/handlers/handlers.go

type roomDTO struct {
    ID                  string `json:"id"`
    Name                string `json:"name"`
    Purpose             string `json:"purpose,omitempty"`
    TaskID              string `json:"task_id,omitempty"`
    RoomType            string `json:"room_type"`
    Phase               string `json:"phase"`
    Status              string `json:"status"`
    CreatedBy           string `json:"created_by"`
    CreatedAt           string `json:"created_at"`

    // 新增
    OrchestrationMode   string `json:"orchestration_mode"`             // 默认 "freeform"
    OrchestrationConfig any    `json:"orchestration_config,omitempty"` // 反序列化后的对象，无则省略
}

type createRoomReq struct {
    Name                string   `json:"name"`
    Purpose             string   `json:"purpose"`
    AgentIDs            []string `json:"agent_ids"`
    SchedulerType       string   `json:"scheduler_type"`        // 保留：freeform 内部细分
    OrchestrationMode   string   `json:"orchestration_mode"`    // 新增：默认 "freeform"
    OrchestrationConfig any      `json:"orchestration_config"`  // 新增：可选 JSON
}
```

`CreateRoom` handler 校验 `OrchestrationMode`（用 `engine.ParseMode`），非法返回 400。
合法值写入 `room.OrchestrationMode` + 序列化 `OrchestrationConfig` 为 JSON 字符串。
DM 房间（`purpose` 前缀 `direct:`）强制覆盖 mode 为 `freeform`（DM 豁免）。

### 4.9 前端设计

#### 4.9.1 `CreateRoomDialog.vue` 改造

现有调度模式选择（line 118-148）只有 2 个 radio（event_driven / auto）。
改造为两段式：

```
[ 编排模式 Orchestration Mode ]（radio group，5 选 1）
  ○ 自由涌现 (freeform)    —— 感知层 + agent 自主 [PASS]，自然对话
  ○ 严格链式 (sequential)  —— 按预设顺序 A→B→C 触发
  ○ 并发扇出 (concurrent)  —— 全员同时发言一轮后聚合
  ○ 社交转交 (handoff)     —— @mention 转交发言权，跨轮独占
  ○ 编排主导 (groupchat)   —— 可插拔选人策略（感知/轮询/自定义）

[ freeform 细分 ]（仅 freeform 显示，沿用现有 2 radio）
  ○ 事件驱动 / ○ 自动群聊

[ Sequential 配置 ]（仅 sequential 显示）
  - agent 顺序编辑（拖拽排序 + 上下箭头）
  - 默认顺序：按成员层级自动生成（CEO → 架构师 → 产品 → 工程师）
  - 循环轮数输入（默认 1）

[ GroupChat 配置 ]（仅 groupchat 显示）
  - selection 策略下拉：perception（默认） / round_robin
  - round_robin 模式显示"每轮选 N 个"输入
```

**实现要点**：
- `selectedAgents` 变化时，sequential 默认顺序自动按 agent.level 重排（C-level → Senior → Junior）。
- 拖拽用原生 HTML5 drag-and-drop 或引入 `vuedraggable`（已有依赖则复用）。
- 提交时透传 `orchestration_mode` + `orchestration_config`（按 mode 构造对应字段）。

#### 4.9.2 类型与 store 扩展

```ts
// web/src/types/index.ts
export type ChatOrchestrationMode =
  | 'freeform' | 'sequential' | 'concurrent' | 'handoff' | 'groupchat'

export interface OrchestrationConfig {
  agent_order?: string[]
  rounds?: number
  selection_func?: 'perception' | 'round_robin'
  select_per_turn?: number
  handoff_idle_limit?: number
}

export interface Room {
  id: string
  name: string
  purpose?: string
  room_type: string
  phase: string
  // ...
  orchestration_mode: ChatOrchestrationMode  // 新增
  orchestration_config?: OrchestrationConfig  // 新增
}

// web/src/stores/rooms.ts
async function createRoom(
  name: string,
  purpose: string,
  agentIds: string[],
  opts: {
    schedulerType?: string
    orchestrationMode?: ChatOrchestrationMode
    orchestrationConfig?: OrchestrationConfig
  } = {},
) {
  return await apiCreateRoom(name, purpose, agentIds, opts.schedulerType ?? 'event_driven', {
    orchestration_mode: opts.orchestrationMode ?? 'freeform',
    orchestration_config: opts.orchestrationConfig,
  })
}
```

`apiCreateRoom` 的请求 body 增加两个字段。一期不做房间设置面板的 mode 切换 UI（房间设置面板保留只读显示）。

### 4.10 audit 与事件

```go
// internal/engine/events.go（追加）

const (
    // EventOrchestrationModeChanged 在房间 orchestration_mode 变更时发布（一期仅在创建时一次性写入，
    // 二期热切换时复用）。审计同时落 audit_log。
    EventOrchestrationModeChanged EventType = "orchestration_mode_changed"
)
```

`audit_log` 表写入：
```json
{
  "action": "orchestration_mode_set",
  "detail": {"room_id":"...", "mode":"sequential", "config":{"agent_order":[...],"rounds":2}}
}
```

由 `CreateRoom` handler 在创建房间后调用 `auditRepo.Record(ctx, agentID="user", action, detail)`。

---

## 5. 现有 Agent 兼容性

| 模式 | prompt 改造 | 工具改造 | 兼容性 |
|------|-----------|---------|--------|
| freeform | 无 | 无 | 100% |
| sequential | `buildContextPrompt` 注入场景提示：<br>`"You are in a strict sequential turn chain (A→B→C). Speak directly to the topic. Do NOT use [PASS]."` | 无 | prompt-only，agent profile 不改 |
| concurrent | 注入 `"This is a concurrent round. All members speak in parallel. Provide your independent perspective. Do NOT use [PASS]."` | 无 | prompt-only |
| handoff | 注入 `"You are in handoff mode. The current speaker holds the floor. To pass the floor, end your reply with '@name'. If you have nothing to add, briefly defer with '@<next>' instead of [PASS]."` | 一期不新增 MCP 工具，靠 @mention | prompt-only |
| groupchat | 注入 `"This is an orchestrated group chat. The orchestrator decides who speaks next."` groupchat 允许 [PASS] | 无 | prompt-only |

所有改造集中在 `OrchestrationScheduler.buildContextPrompt`，**不动** AutoChat / Room / EventDriven 的 prompt 路径。
现有 4 个内置 agent（CEO / 架构师 / 产品 / 工程师）的 profile / personality / 工具表面积零变更。

**与 Phase 的关系**：mode 与 phase（planning / execution / review）正交。
Sequential 房间仍可在不同 phase 下运行，phase 影响 prompt 提示但不影响调度顺序。
一期建议 sequential / handoff 主要用于 `execution` phase，文档注明。

---

## 6. 风险与缓解

逐条覆盖 todo 文件"关键风险"清单。

### R1 [P0] MaxRepliesPerTrigger（默认 2）截断 Sequential 链 / Concurrent 并发

**风险描述**：`SpeakingCoordinatorConfig.MaxPerTrigger` 默认 2（`DefaultAutoChatConfig.MaxRepliesPerTrigger=2`）。
Sequential 链需要 A→B→C→D 4 个连续发言，会被截断到前 2 个。Concurrent 需要全员 N 个发言，同样被截断。

**缓解措施**：
- Sequential **不走** SpeakingCoordinator（中心化 loop 路径直接 SendMessage）。
- Concurrent 走专用 coordinator，构造时 `MaxPerTrigger = max(len(members), 1)`，且 LoopDetector 禁用。
- 在 `OrchestrationScheduler` 构造函数中 assert：mode=concurrent 时 MaxPerTrigger 必须 ≥ candidates 数量。

### R2 [P0] LoopDetector 在 Handoff 下误判 A→B→A 合法往返

**风险描述**：`LoopDetector{windowSize:10, threshold:6}` 检测 A↔B 往返。Handoff 模式下 triage(A) → expert(B) → triage(A) → expert(B) 是**合法**的转交回合，6 次往返内会被误判为循环切断。

**缓解措施**：
- Handoff / Sequential 走中心化 loop 路径，**完全不接入** LoopDetector。
- Concurrent 路径的 coordinator 实例化时传 `loopDetector=nil` 或 `windowSize=∞`（提供 `NewLoopDetectorDisabled()`）。
- GroupChat 路径保留 LoopDetector（模式语义本就需要防循环）。
- 在 `LoopDetector.ShouldBreak` 入口加注释说明 mode-aware 决策由 scheduler 层做，detector 自身不感知 mode。

### R3 [P0] MentionModeExclusive / DegradationMode=Minimal 与 Sequential 冲突

**风险描述**：Sequential 要求"无人 @ 也必须按序发言"。但 `MentionModeExclusive`（AutoChat 默认）会静默非 @ 者，
`DegradationMode=Minimal` 只回 @。如果 Sequential 误用 AutoChat 调度链，链路立刻断裂。

**缓解措施**：
- Sequential / Handoff **不创建** AutoChatScheduler，由 `resolveScheduler` 工厂直接路由到 OrchestrationScheduler。
- OrchestrationScheduler 中心化 loop 路径不读取 MentionMode / DegradationMode 配置。
- 工厂函数 `resolveScheduler` 写单测：`mode=sequential ∧ room.IsDirect()==false → schedulerOrchestration`。
- GroupChat 仍可用 MentionModeExclusive（语义一致：@ 即定向）；Concurrent 不读 MentionMode（全员必言）。

### R4 [P1] Sequential 严格按序 vs 事件驱动扇出根本冲突

**风险描述**：AutoChat / EventDriven 是 `onMessage` 扇出 N 个 goroutine 并发评估，本质无法保证 A 后 B 后 C 的顺序。
若强行在扇出路径加 "turn=K 才发言" gate，需引入跨 goroutine 同步，复杂度爆炸且破坏扇出范式。

**缓解措施**：
- Sequential 走**独立中心化 loop**（参考 `RoomScheduler.loop` 范式），单 goroutine 顺序 invoke。
- 不订阅 `EventRoomMessage`（避免自我消息触发扇出），改为 loop 主动拉取最近消息作为 trigger。
- 用户发新消息时通过 `EventRoomMessage` 上的轻量 listener（仅更新 lastTriggerMsg 引用）通知 loop，loop 在下一轮检查。

### R5 [P1] scheduler 启动判断点散落 3-4 处

**风险描述**：现状"启动哪个 scheduler"的 if/else 散落在 `CreateRoom` handler、`StartGroupChat`、
`StartAutoGroupChat`、`restartScheduler`，每加一个模式都要改 N 处，极易遗漏。

**缓解措施**：
- 抽取 `Engine.resolveScheduler(ctx, roomID) schedulerKind` 单一决策点。
- 抽取 `Engine.startSchedulerForRoom(ctx, roomID) error` 单一启动入口。
- 所有原 if/else 点改为调用 `startSchedulerForRoom`。
- 评审清单：grep `StartAutoConversation\|StartEventDrivenConversation\|StartOrchestrationScheduler` 在 engine/handlers 之外的直接调用点必须为 0（除工厂自身）。

### R6 [P1] DM 房间必须豁免 mode

**风险描述**：DM 是 1:1，sequential / concurrent / handoff / groupchat 语义全部无意义。
若用户错误地为 DM 设了 mode，会触发 OrchestrationScheduler 创建失败（candidates 不足）或行为异常。

**缓解措施**：
- `resolveScheduler`：`room.IsDirect() → schedulerAutoChat`，硬编码豁免，不读 mode。
- `CreateRoom` handler：`purpose` 前缀 `direct:` 时强制 `req.OrchestrationMode = "freeform"` 并告警日志。
- DB 层不加 CHECK 约束（SQLite ALTER 能力有限），靠应用层保证。
- 单测：DM 房间 + mode=sequential → 实际启动 AutoChat，行为等同当前 freeform DM。

### R7 [P2] Sequential 跨轮重启时用户消息丢失

**风险描述**：Sequential loop 在 A→B→C 链运行中，用户突然发新消息。若 loop 不感知，链会基于旧 trigger 继续；
若 loop 立即重启从 A 开始，B、C 的中间产出会被截断。

**缓解措施**：
- Loop 每轮检查 `lastUserMsgID`：若变化则中断当前链，从 order[0] 重启，并在房间发系统消息
  `"Sequential chain restarted due to new user input"`。
- 提供 `OrchestrationConfig.InterruptPolicy` 字段（一期固定 "restart"，二期可配 "queue" / "ignore"）。

### R8 [P2] OrchestrationScheduler 与 AutoChat 同时存在的 goroutine 泄漏

**风险描述**：房间切换 scheduler（如 freeform → sequential，一期不做但 DB 数据可能被外部修改）
会导致 AutoChat 和 Orchestration 同时持有 roomID 并订阅事件，双重发言。

**缓解措施**：
- 一期：创建房间时按 mode 启动一次，不支持运行中切换。`IsSchedulerRunning` 已有判断避免重复启动。
- 启动 OrchestrationScheduler 前断言 `e.acSchedulers[roomID] == nil && e.orchSchedulers[roomID] == nil`。
- Stop 实现严格 close(done) + wait，单测断言 `runtime.NumGoroutine()` Stop 前后差值 == 0。

---

## 7. 测试策略

### 7.1 共享测试矩阵（5 模式 × 5 不变式 = 25 组合）

每个非 freeform 模式必须通过下表全部不变式测试。freeform 作为回归基线。

| 模式 \ 不变式 | 终止保证 | 错误不泄漏 | Stop 后 Done 关闭 | MaxTurns 生效 | DecisionRecord 写入 |
|--------------|---------|-----------|------------------|--------------|-------------------|
| freeform | ✓（已有） | ✓（已有） | ✓（已有） | ✓（已有） | ✓（已有） |
| sequential | 新 | 新 | 新 | 新 | 新 |
| concurrent | 新 | 新 | 新 | 新 | 新 |
| handoff | 新 | 新 | 新 | 新 | 新 |
| groupchat | 新 | 新 | 新 | 新 | 新 |

**不变式定义**：
- **终止保证**：Mock 所有 agent 持续返回非空 reply，scheduler 必须在 MaxTurns 内自动停止并 close(done)。
- **错误不泄漏**：Mock 一个 agent.Chat 返回 error，scheduler 不得 panic、不得死循环、其他 agent 继续正常调度。
- **Stop 后 Done 关闭**：调用 Stop() 后 `<-done` 必须在 1s 内返回。
- **MaxTurns 生效**：设 MaxTurns=3，scheduler 必须在 turnCount==3 时停止。
- **DecisionRecord 写入**：每次发言或 [PASS] 都必须有对应的 DecisionRecord，且 Reason / SelectedBy 字段非空（新模式）。

### 7.2 单元测试（engine 包内）

- `speaker_selector_test.go`：3 个 selector 实现各自 ≥3 用例（空候选 / 单候选 / 多候选）。
- `termination_policy_test.go`：4 个 policy 实现 + CompositePolicy 组合测试。
- `orchestration_scheduler_test.go`：每种 mode 中心化/扇出路径的核心流程，使用 mock registry / chatMgr。
- `orchestration_test.go`：`ParseMode` 校验、`OrchestrationConfig` 序列化、`resolveScheduler` 决策矩阵。
- `chatroom_orchestration_test.go`：DM 豁免、mode 持久化读写、config JSON round-trip。

### 7.3 集成测试

- 端到端 sequential：3 个真实 agent profile（mock provider 返回固定 reply），验证消息序列严格 A→B→C→A→B→C。
- 端到端 handoff：A 发 "@B ..."，验证 B 接下来发言且 C 静默；连续 2 轮无 @ 后 scheduler 停止。
- 端到端 concurrent：4 agent 并发，验证 4 条 reply 全部落库（无 MaxPerTrigger 截断）。

### 7.4 回归套件（零修改通过）

以下测试文件**必须**零修改通过，作为 freeform 不受影响的硬证据：
- `internal/engine/auto_chat_scheduler_test.go`
- `internal/engine/event_scheduler_test.go`
- `internal/engine/speaking_coordinator_test.go`
- `internal/engine/scheduler_test.go`
- `internal/engine/chatroom_test.go`

### 7.5 goroutine 泄漏测试

```go
func TestOrchestrationScheduler_NoGoroutineLeak(t *testing.T) {
    before := runtime.NumGoroutine()
    sched := NewOrchestrationScheduler(...)
    sched.Start(ctx)
    sched.Stop()
    // 等待 GC
    time.Sleep(100 * time.Millisecond)
    runtime.GC()
    after := runtime.NumGoroutine()
    require.Equal(t, before, after, "goroutine leaked")
}
```

每种 mode 都跑一次。

### 7.6 覆盖率要求

- 新增代码总覆盖率 ≥ 80%（`go test -cover`）。
- 模式状态机关键路径（中心化 loop / 扇出入口 / TerminationPolicy 组合 / resolveScheduler）≥ 90%。
- 旧代码（AutoChat / EventDriven / SpeakingCoordinator）覆盖率不下降。

---

## 8. 验收标准

- [ ] **模式可枚举**：`ChatOrchestrationMode` 5 个值，`ParseMode` 拒绝未知值。
- [ ] **持久化**：chatrooms 加 2 列，DecisionRecord 加 2 列，迁移在干净库 + 含数据库上都能跑通。
- [ ] **API 可选**：`POST /rooms` 接受 `orchestration_mode` + `orchestration_config`，非法 mode 返回 400。
- [ ] **前端可选**：CreateRoomDialog 显示 5 种模式 + 模式相关配置面板。
- [ ] **每种模式 ≥3 个不变式测试通过**（共享矩阵 25 组合全绿）。
- [ ] **回归套件零修改通过**（7.4 列表）。
- [ ] **DM 房间豁免**：DM + 任意 mode → 行为等同当前 freeform DM。
- [ ] **审计落盘**：`audit_log` 有 `orchestration_mode_set` 记录；DecisionRecord 新字段非空（新模式下）。
- [ ] **DecisionRecord Reason/SelectedBy**：每条 record 可读出选择理由（如 `"sequential_order idx=1"`）。
- [ ] **resolveScheduler 单一入口**：grep 验证无散落 if/else。
- [ ] **覆盖率**：新增 ≥ 80%，状态机关键路径 ≥ 90%。
- [ ] **goroutine 泄漏**：5 种 mode Stop 前后 NumGoroutine 差值 == 0。
- [ ] **现有 agent 兼容**：CEO / 架构师 / 产品 / 工程师 profile 零改动，能在 5 种模式下各自产出至少 1 条 reply。

---

## 9. 实施路线图

建议 Engineer 分 5 个阶段，每阶段独立可验证、可回滚。

### Phase 1：后端骨架与数据模型（不改行为）
- 新建 `orchestration.go`（mode 类型 + ParseMode + Config）
- 新建 `speaker_selector.go`（接口 + 3 实现 stub）
- 新建 `termination_policy.go`（接口 + 4 实现 stub）
- migration `ddlCorpV11` / `ddlCorpV12`
- ChatRoom / DecisionRecord 结构体加字段 + SQL/Scan 同步
- roomDTO 加字段（默认 freeform，向后兼容）
- **验收**：现有所有测试零修改通过；新加字段读写得通。

### Phase 2：OrchestrationScheduler 中心化 loop 路径（sequential + handoff）
- 实现 `orchestration_scheduler.go::startCentralLoop`
- 实现 SequentialRoundPolicy / HandoffNoTargetPolicy / MaxIterationsPolicy / CompositePolicy
- Sequential / Handoff 各自的 buildContextPrompt 改造
- **验收**：sequential + handoff 各自通过共享矩阵 5 不变式。

### Phase 3：OrchestrationScheduler 事件扇出路径（concurrent + groupchat）
- 实现 `startEventFanout` + ConcurrentSelector / PerceptionSelector / RoundRobinSelector
- 专用 coordinator（MaxPerTrigger=∞ / LoopDetector disabled for concurrent）
- **验收**：concurrent + groupchat 通过共享矩阵 5 不变式。

### Phase 4：resolveScheduler 工厂 + handler 改造
- 抽取 `resolveScheduler` / `startSchedulerForRoom`
- 改造 CreateRoom handler、StartGroupChat、StartAutoGroupChat、restartScheduler
- audit_log 写入
- **验收**：grep 验证无散落 if/else；DM 豁免单测通过。

### Phase 5：前端 + 集成测试 + e2e
- CreateRoomDialog 模式选择 UI + sequential 顺序编辑 + groupchat 策略下拉
- types/index.ts + stores/rooms.ts 扩展
- 集成测试（端到端 sequential / handoff / concurrent）
- goroutine 泄漏测试
- 覆盖率达标
- **验收**：全部验收标准通过。

---

## 10. 二期扩展点（一期留接口，不实现）

### 10.1 Magentic 模式

`ChatOrchestrationMode = "magentic"`。预留：
- `OrchestrationConfig.ManagerAgentID string`
- `OrchestrationConfig.ProgressLedger bool`
- manager agent + 进度账本 + 计划评审三件套。

**理由（不做一期）**：与 Corpit"日常运作、社交化人格"哲学冲突；manager agent 会强制每个回合多一次 LLM 调用，
成本爆炸；多数场景可由 `groupchat + selection_func=perception` 替代。

### 10.2 房间运行中热切换 mode

一期仅创建时选定。二期支持：
- API `PATCH /rooms/:id/orchestration` 修改 mode + config。
- 引擎层优雅 Stop 旧 scheduler → drain in-flight → Start 新 scheduler。
- 需要解决 Sequential 链中途切换的状态保留（建议直接 restart）。

### 10.3 显式 `corpit_handoff_to` MCP 工具

一期用 @mention 表达 handoff。二期若 @mention 不够精准（agent 名冲突、自然语言解析噪声），
在 `internal/mcp/tools_chat.go` 新增 `corpit_handoff_to(target_agent_id)`，handoff 模式专用。
工具调用比文本解析可靠，但增加工具表面积与 prompt 改造负担。

### 10.4 自定义 selection_func 注册

开放 `selectorRegistry.Register(name, impl)` 让插件包注册自定义选人策略，
groupchat 模式的 `selection_func` 字段引用注册名。一期仅内置 perception / round_robin。

### 10.5 InterruptPolicy

Sequential 中断策略：当前固定 "restart"。二期支持 "queue"（用户消息排队等当前链跑完）/
"ignore"（用户消息在 sequential 中被忽略，仅 handoff 接受新消息）。

---

## 附录 A：与现有 DSN 的关系

- **DSN_17 群聊编排前置**：定义了 ChatRoomManager / Phase / RoomType，本设计在其上叠加 OrchestrationMode 维度。
- **DSN_18 自动群聊**：定义了 AutoChatScheduler / 感知层 / SpeakingCoordinator，本设计**不动**该路径，作为 freeform 保留。
- **DSN_3 / DSN_4 架构规范**：遵循 handler → service → repository 分层；OrchestrationScheduler 属于 engine 领域，
  handler 只做参数校验和 mode 校验。

## 附录 B：ADR（Architecture Decision Record）

**ADR-001：新建独立 OrchestrationScheduler，不扩展 AutoChatScheduler**

- **Context**：5 种模式中 sequential / handoff 的"严格按序 / 独占控制权"与 AutoChat 的"事件驱动扇出 + 感知评分"
  在哲学上对立。若强行在 AutoChat 内加 `mode` 字段，该字段会贯穿 onMessage / evaluateAgent / coordinator 每条分支，
  测试矩阵爆炸（5×现有用例），且 AutoChat 是生产稳定路径，重构风险高。
- **Decision**：新建 `OrchestrationScheduler`，与 AutoChat 在 engine 层并列注册。内部用 SpeakerSelector +
  TerminationPolicy 抽象策略。AutoChat 一行代码不动。
- **Alternatives Considered**：
  1. 在 AutoChat 内加 mode 字段——拒绝，理由如上。
  2. 用 RoomScheduler（legacy 中心化 loop）扩展——拒绝，其状态机过于简化，没有 SpeakingCoordinator 集成。
  3. 用 EventDrivenScheduler 扩展——拒绝，其与 phase 强耦合，sequential/handoff 不需要 phase 概念。
- **Consequences**：
  - 正面：模式可单独测试、单独回滚；AutoChat 测试零修改。
  - 负面：增加一个 scheduler 类型，engine 层 schedMaps 多一个 map；resolveScheduler 工厂是必要补丁。
