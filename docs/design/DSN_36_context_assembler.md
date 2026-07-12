# DSN_36 — Context 层重构：ContextAssembler 接口与策略

> | 字段 | 值 |
> |---|---|
> | 类型 | 架构设计 (DSN) |
> | 状态 | 待 Lead 审计 |
> | 日期 | 2026-07-12 |
> | 设计者 | `corpit-designer` |
> | 前置 DSN | DSN_9（provider 抽象）、DSN_28（memory 引擎可插拔）、DSN_31（mention）、DSN_35（eval） |
> | 后续 DSN | P2 技术债：engine.go 上帝对象 / prompt 拼装结构去重（依赖本 DSN 的接口定义） |

---

## 0. TL;DR

1. 新建 `internal/agent/context/` 包，引入 **ContextAssembler** —— 一个统一的上文组装器，替代 5 个 scheduler 各自的 `buildContextPrompt` / `generateReply` / `generateDirectReply`。
2. **token 预算模型**：按 system / history / memory / response 四段分配 token 预算，组装时用 tiktoken-go 离线估算（4/3 近似），组装后用 provider 回传的实际 usage 做校准。不依赖 provider 做预检（provider usage 是精确但滞后的）。
3. **compaction 策略**：SummaryBuffer —— token 预算内保留原文，超限时触发滚动摘要。新建 `ConversationCompactor`（不复用 Distiller，理由见 §4.3），异步执行，不阻塞热路径。
4. **memory 接入**：组装时按当前消息做 hybrid 检索 Select 相关 memory（复用 `InnerMonologue.RetrieveMemories` 模式），替代 boot-time 硬编码 top-5 注入。
5. **scheduler 参数化**：ContextAssembler 通过 `SceneSpec` 参数吸收 5 个 scheduler 的差异（DM/group/orchestration mode/phase），单一接口统一输出。
6. **不重写** memory 子系统（DSN_28 已成熟）、**不拆** engine.go 上帝对象（P2 技术债负责）。本 DSN 只定义 **接口与策略**，P2 负责把它接入时的结构重构。

---

## 1. 背景

### 1.1 Context 层是架构最薄弱的一环

Corpit 的 Memory 子系统经过 DSN_28 的迭代已具备 FTS5/Chromem 可插拔引擎、hierarchical 检索、distillation 等能力。然而 Memory 的消费者 —— **Context 组装层** —— 仍然停留在 LangChain 里最原始的 BufferWindow 模式，与之形成了最大落差。

### 1.2 现状问题（架构审计确认）

| # | 问题 | 影响 |
|---|------|------|
| P1 | **无 token 计数** | context 组装完全不感知 token 体积，长对话必然 prompt 爆炸（provider 返回 context_length_exceeded）或信息丢失（被 provider 截断） |
| P2 | **固定条数截断** | 5 个 scheduler 各自硬编码取最近 N 条历史（10 或 20），不感知实际 token 体积。一条 3000 字的决策消息和一条 10 字的确认消息被同等对待 |
| P3 | **无 compaction/摘要回灌** | 旧上下文直接丢弃，没有滚动摘要。长对话中早期的重要决策和结论永久丢失。而 Corpit 已有 Distiller 能力（episodic→semantic 蒸馏）未被用于对话压缩 |
| P4 | **prompt 拼装散落** | 5 个 scheduler 各自实现 prompt 拼装（buildContextPrompt / generateReply / generateDirectReply / buildCentralLoopPrompt），大量复制粘贴，差异点隐式散落 |

### 1.3 为什么现在做

- DSN_28 memory 引擎已成熟，但 Context 层不感知它，Memory 的价值被截断策略抵消。
- DSN_35 eval 套件即将实施，需要一个稳定的 Context 层才能评估 compaction 对 agent 质量的影响。
- P2 技术债（engine.go god object / prompt 拼装结构去重）的 TODO 正在规划，它的"抽 ContextBuilder"落地需要本 DSN 的接口先定下来。

---

## 2. 现状分析

### 2.1 五个 scheduler 的 prompt 拼装现状

以下是对每个 scheduler 的 context 拼装函数的逐一行级分析。

#### 2.1.1 RoomScheduler.buildContextPrompt

**文件**：`internal/engine/scheduler.go:555-605`

```
contextLimit 默认值 = 20（DefaultConversationConfig，scheduler.go:86）
GetMessages 调用：scheduler.go:556  → s.chatMgr.GetMessages(ctx, s.roomID, s.contextLimit)
```

结构：`[Room Header]` → `[Scene Label: Direct/Group]` → `[Message List w/ name resolution]` → `[PASS Instructions]`

特点：
- 唯一一个做了 sender name 解析的 scheduler 之一（通过 `agentRepo.GetByID` 把 senderID → agent.Name）
- 区分 DM vs group room（`room.IsDirect()`）
- PASS 指令：group room 有完整 PASS 规则，DM 有 "Do NOT use [PASS]"

#### 2.1.2 EventDrivenScheduler.buildContextPrompt

**文件**：`internal/engine/event_scheduler.go:830-881`

```
ContextLimit 默认值 = 20（DefaultEventDrivenConfig，event_scheduler.go:68）
GetMessages 调用：event_scheduler.go:831  → s.chatMgr.GetMessages(ctx, s.roomID, s.contextLimit)
```

结构：与 RoomScheduler 几乎完全一致，唯一差异是 group room 标签包含 phase 信息：

```
[Chat Room Conversation — Phase: execution]
```

vs RoomScheduler 的：

```
[Chat Room Conversation]
```

**复制粘贴度**：~90%。这两个函数的差异仅在于 phase 字符串和 PASS 指令措辞。

#### 2.1.3 AutoChatScheduler.generateReply

**文件**：`internal/engine/auto_chat_scheduler.go:764-791`

```
硬编码 limit = 10
GetMessages 调用：auto_chat_scheduler.go:767  → s.chatMgr.GetMessages(ctx, s.roomID, 10)
```

结构：`[Room Header]` → `"Recent conversation:\n"` → `[Message List, format: [{time}] {senderID}: {content}]` → `"Respond naturally..."`

特点：
- **不做 sender name 解析**——直接用 raw senderID
- 消息格式包含时间戳 `[15:04]`
- 无 PASS 指令（PASS 在 perception 层处理）
- 被调用点：reply-now path (L483)、agent joined introduction (L970)

#### 2.1.4 AutoChatScheduler.generateDirectReply

**文件**：`internal/engine/auto_chat_scheduler.go:796-819`

```
硬编码 limit = 10
GetMessages 调用：auto_chat_scheduler.go:798  → s.chatMgr.GetMessages(ctx, s.roomID, 10)
```

结构与 generateReply 类似但：
- 标签改为 `[Direct Conversation]`
- 尾部指令改为 `"This is a private 1-on-1 conversation. Respond directly... Do NOT use [PASS]."`

#### 2.1.5 AutoChatScheduler.generateDirectReplyStream

**文件**：`internal/engine/auto_chat_scheduler.go:824-860`

与 generateDirectReply **完全相同**的 prompt 拼装，唯一差异是使用 `ChatStream` 而非 `Chat`，附带 delta callback。

**三份完全相同的 prompt 字符串**在 auto_chat_scheduler.go 内存在（generateReply / generateDirectReply / generateDirectReplyStream 的 prompt 部分复制粘贴）。

#### 2.1.6 OrchestrationScheduler.buildCentralLoopPrompt

**文件**：`internal/engine/orchestration_scheduler.go:515-536`

```
硬编码 limit = 10
GetMessages 调用：orchestration_scheduler.go:520  → s.chatMgr.GetMessages(ctx, s.roomID, 10)
```

结构：`[Room Header + Mode]` → `"Recent conversation:\n"` → `[Message List]` → `[modeSpecificInstruction()]`

特点：
- **不做 sender name 解析**——直接用 raw senderID
- 无 PASS 指令（由 `modeSpecificInstruction()` 控制，sequential/concurrent 禁 PASS，handoff 用 @ 替代）
- 消息格式与 AutoChatScheduler 一致：`[{time}] {senderID}: {content}`

#### 2.1.7 OrchestrationScheduler.generateFanoutReply

**文件**：`internal/engine/orchestration_scheduler.go:759-803`

与 buildCentralLoopPrompt **完全相同**的 prompt 拼装逻辑（内联在函数体内，未提取为共享方法）。

#### 2.1.8 额外调用点：perception 层

`auto_chat_scheduler.go:536` — consider-path 内的 monologue context 也取 `GetMessages(ctx, s.roomID, 10)`，传入 `MonologueInput.ContextMsgs`。

### 2.2 GetMessages 调用统计

| 文件 | 调用点 | limit 值 |
|------|--------|---------|
| scheduler.go:556 | RoomScheduler.buildContextPrompt | `s.contextLimit` (默认 20) |
| event_scheduler.go:831 | EventDrivenScheduler.buildContextPrompt | `s.contextLimit` (默认 20) |
| auto_chat_scheduler.go:536 | consider-path monologue context | `10` (硬编码) |
| auto_chat_scheduler.go:767 | AutoChatScheduler.generateReply | `10` (硬编码) |
| auto_chat_scheduler.go:798 | AutoChatScheduler.generateDirectReply | `10` (硬编码) |
| auto_chat_scheduler.go:826 | AutoChatScheduler.generateDirectReplyStream | `10` (硬编码) |
| auto_chat_scheduler.go:1001 | silenceMonitor (检查最后消息时间) | `1` (特殊用途) |
| auto_chat_scheduler.go:1046 | detectIgnored (5-msg 窗口) | `6` (特殊用途) |
| orchestration_scheduler.go:520 | buildCentralLoopPrompt | `10` (硬编码) |
| orchestration_scheduler.go:602 | refreshLastUserMsgFromHistory | `5` (特殊用途) |
| orchestration_scheduler.go:775 | generateFanoutReply | `10` (硬编码) |

**context 拼装相关（排除特殊用途）**：共 7 处，分布在 4 个文件内。其中 5 处硬编码 limit=10，2 处使用配置项（默认 20）。

### 2.3 token 管理现状

**完全不存在。** provider 层的 `ProviderMetrics`（`internal/provider/metrics.go:19-20`）跟踪 `TotalTokensIn` / `TotalTokensOut`，但这是聚合级 metrics，不是 per-call 预估。`QueryOptions` 不携带 token 预算信息。没有任何 tokenizer 依赖。

### 2.4 差异矩阵

以下参数化维度足以吸收全部 5 个 scheduler 的差异：

| 维度 | RoomScheduler | EventDrivenScheduler | AutoChat (reply) | AutoChat (direct) | Orchestration (central) | Orchestration (fanout) |
|------|------|------|------|------|------|------|
| **limit** | config (20) | config (20) | hardcode (10) | hardcode (10) | hardcode (10) | hardcode (10) |
| **sender name 解析** | yes | yes | no | no | no | no |
| **时间戳** | no | no | yes | yes | yes | yes |
| **phase 标签** | no | yes | no | no | no | no |
| **mode 标签** | no | no | no | no | yes | yes |
| **PASS 指令** | group only | group only | no | explicit forbid | mode-dependent | mode-dependent |
| **DM 区分** | yes | yes | implicit | explicit | no | no |
| **streaming** | no | yes | yes | yes | no | no |

**结论**：差异可以通过一个 `SceneSpec` 参数 struct 完全吸收。

### 2.5 Memory 接入现状

两条路径，互不复用：

1. **Boot-time 静态注入**（`engine.go:557-568`）：`bootAgent` 时 `Search(ctx, agentID, scope, "", 5)` 取 top-5 高重要性 memory 注入 `PromptBuilder.WithMemories`，进入 system prompt Layer 4。这是 **静态** 的——一旦 boot 完成，system prompt 中的 memory 不再更新。

2. **Runtime 动态检索**（`inner_monologue.go:95-117`）：`InnerMonologue.RetrieveMemories` 在 consider-path 做 episodic + semantic 双路检索（各 top-5），注入 monologue prompt。这是 **动态** 的但只在 AutoChatScheduler 的 consider-path 使用。

**gap**：reply-now path 和 direct-reply path **完全没有 memory 注入**——agent 回复时看不到任何相关记忆。EventDrivenScheduler / RoomScheduler / OrchestrationScheduler 也都没有 memory 注入。

---

## 3. 目标与非目标

### 3.1 目标 (SMART)

| # | 目标 | 衡量标准 |
|---|------|---------|
| G1 | 定义 `ContextAssembler` 接口，统一 5 个 scheduler 的 context 拼装 | 接口定义完成，`SceneSpec` 参数吸收全部差异维度 |
| G2 | 实现 token 预算模型：按 system/history/memory/response 分配预算 | 组装时能输出 token 估算值，超预算时自动触发 compaction |
| G3 | 实现 SummaryBuffer compaction 策略 | `ConversationCompactor` 能对超限 history 生成滚动摘要并回灌 |
| G4 | Memory 动态接入：组装时 Select 相关 memory（替代硬编码 top-5） | 所有 scheduler 路径都能获得 query-relevant memory |
| G5 | 分阶段迁移路径：5 个 scheduler 平滑切换到 ContextAssembler | 迁移不改变现有行为（feature flag 控制），eval 套件验证零降质 |
| G6 | 可测试性：compaction 可单元测试，token 计数可验证 | 纯函数化的 compaction / token-estimation 可被单测覆盖 |

### 3.2 非目标（明确排除）

- **不重写** memory 子系统（DSN_28 已成熟，只接入不重写）
- **不拆** engine.go 上帝对象 / 不做 prompt 拼装的结构去重——那是 P2 技术债的职责。本 DSN 只定义 ContextAssembler **接口与策略**，P2 负责把它接入时的结构重构。
- **不引入** 新的 provider 耦合（遵守 DSN_9 provider 抽象）
- **不改变** system prompt 的生成路径（PromptBuilder 五层体系不在本 DSN 范围内——system prompt 是 boot-time 静态的，ContextAssembler 管的是 per-turn 动态 context）
- **不引入** Letta 式 memory blocks 抽象（Phase 2 演进方向，§7.4 讨论）

### 3.3 硬约束

| # | 约束 | 说明 |
|---|------|------|
| HC1 | 技术栈一致 | Go / Fiber / SQLite；不引入新语言/框架 |
| HC2 | 向后兼容 | 现有 5 个 scheduler 分阶段迁移，不能一刀切；feature flag 控制 |
| HC3 | 不破坏 DSN_9 | provider 抽象——ContextAssembler 不直接依赖具体 provider 实现 |
| HC4 | 不破坏 DSN_28 | memory 引擎可插拔——ContextAssembler 通过 `*memory.Manager` 接口访问 |
| HC5 | 不破坏 DSN_31 | mention——ExtractMentions 纯函数不受影响 |
| HC6 | 不破坏 DSN_35 | eval——compaction 不降低 agent 质量，eval 套件可验证 |
| HC7 | compaction 可测可观测 | compaction 决策可日志化，eval 套件可验证不降质 |

---

## 4. 方案设计

### 4.1 包结构

```
internal/agent/context/
├── assembler.go       # ContextAssembler 接口 + 实现
├── budget.go          # TokenBudget 模型 + 分配策略
├── estimator.go       # TokenEstimator（tiktoken-go 离线估算）
├── compactor.go       # ConversationCompactor（SummaryBuffer）
├── memory_selector.go # MemorySelector（query-relevant memory 检索）
├── scene.go           # SceneSpec 参数 struct
└── assembler_test.go  # 单元测试
```

### 4.2 ContextAssembler 接口定义

```go
// Package context provides unified context assembly for agent LLM calls.
// It replaces the per-scheduler buildContextPrompt / generateReply pattern
// with a single token-aware assembler that handles budget management,
// compaction, and memory selection.
package context

// ContextAssembler is the unified interface for assembling the per-turn
// context message passed to rt.Chat / rt.ChatStream.
//
// It does NOT manage the system prompt — that remains PromptBuilder's
// responsibility (boot-time static). ContextAssembler owns the dynamic
// per-turn message: room context + history + memory + scene instructions.
type ContextAssembler interface {
    // Assemble builds the complete context message for a single agent turn.
    //
    // The returned ContextResult contains:
    //   - Message: the assembled prompt string (passed to rt.Chat)
    //   - TokenEstimate: estimated token count of the assembled message
    //   - CompactionTriggered: whether compaction was triggered for this assembly
    //   - MemoryHits: memory items selected for injection (for observability)
    Assemble(ctx context.Context, req AssembleRequest) (*ContextResult, error)
}

// AssembleRequest holds all inputs needed to assemble context for one turn.
type AssembleRequest struct {
    AgentID   string
    RoomID    string
    Scene     SceneSpec        // scene-specific parameters (DM/group/mode/phase)
    Trigger   *repository.Message // the message that triggered this turn (may be nil for monologue)
}

// SceneSpec parameterizes the differences between scheduler paths.
// This is the single point where 5 schedulers' divergent behaviors are absorbed.
type SceneSpec struct {
    // RoomType controls the conversation scene label and PASS instructions.
    //   "direct"  → DM scene: "Do NOT use [PASS]"
    //   "group"   → group scene: full PASS instructions
    RoomType string

    // Phase is the current room phase (planning/execution/review).
    // Empty for schedulers that don't track phase. Rendered as
    // "[Chat Room Conversation — Phase: {phase}]" when non-empty.
    Phase string

    // OrchestrationMode is the orchestration mode (sequential/handoff/concurrent/groupchat).
    // Empty for non-orchestration schedulers. Rendered as
    // "[Orchestration Mode: {mode}]" and selects the mode-specific instruction.
    OrchestrationMode string

    // ResolveSenderNames controls whether senderID is resolved to agent.Name.
    // true = RoomScheduler/EventDrivenScheduler behavior (resolve via agentRepo)
    // false = AutoChat/Orchestration behavior (use raw senderID)
    ResolveSenderNames bool

    // IncludeTimestamp controls whether messages include a timestamp prefix.
    IncludeTimestamp bool

    // InstructionOverride replaces the auto-generated instruction footer.
    // When empty, the instruction is derived from RoomType + OrchestrationMode.
    // When set, it is used verbatim (e.g. for custom orchestration instructions).
    InstructionOverride string
}

// ContextResult is the output of Assemble.
type ContextResult struct {
    Message            string
    TokenEstimate      int
    CompactionTriggered bool
    MemoryHits         []memory.SearchResult
}
```

**设计要点**：

- `Assemble` 返回的是 **per-turn user message**（传给 `rt.Chat(ctx, message)` 的 `message` 参数），不是 system prompt。System prompt 仍由 PromptBuilder 在 boot 时生成。
- `SceneSpec` 是一个 plain struct（不是 interface），因为差异是数据性的（参数值不同），不是行为性的（算法不同）。
- `InstructionOverride` 留作 escape hatch，让 P2 重构时可以渐进迁移：先 `InstructionOverride` 保持原样，再逐步统一到 SceneSpec 驱动的自动生成。

### 4.3 Token 预算模型

#### 4.3.1 选型结论：tiktoken-go 离线估算 + provider usage 回传统计

| 方案 | 精度 | 延迟 | 耦合 | 选型 |
|------|------|------|------|------|
| tiktoken-go 离线估算 | 中（±15%，跨模型 tokenizer 差异） | 零（纯计算） | 无 provider 耦合 | **Phase 1 采用** |
| provider usage 回传 | 精确 | 滞后（post-call 才知道） | 需要 provider 支持 | **Phase 1 用于校准** |
| provider pre-count API | 精确 | 额外 RPC | 需要 provider 支持 | 不采用（非标准，非所有 provider 支持） |

**选型理由**：

1. tiktoken-go 是离线 BPE tokenizer，零网络开销，不依赖 provider。对 context budgeting 来说，±15% 的估算误差完全可以接受——预算本身就是软约束。
2. provider usage 回传（`ProviderMetrics.TotalTokensIn`）是精确的 post-call 数据。ContextAssembler 在 `Assemble` 返回后不直接拿到 usage（那是 provider 的事），但 scheduler 层可以在 `rt.Chat` 返回后把实际 usage 反馈给 ContextAssembler 做校准（更新 tokenizer 的模型系数）。
3. 不引入 provider pre-count API（如 OpenAI 的 `count_tokens` 端点）——非标准、非所有 provider 支持、额外 RPC 开销。
4. tiktoken 的 cl100k_base 编码器覆盖 GPT-4/4o 系列；对 Claude 模型有 ~10% 偏差（Claude 用自己的 tokenizer），对 Gemini 也有偏差。但这个偏差对 budgeting 足够安全——我们用一个保守系数（4/3 chars-per-token 近似作为 fallback，tiktoken 作为主估算器）来兜底。

#### 4.3.2 TokenEstimator 接口

```go
// TokenEstimator provides offline token count estimation for budget management.
// Implementations need not be exact — a ±15% estimate is sufficient for
// deciding whether compaction should be triggered.
type TokenEstimator interface {
    // Estimate returns an approximate token count for the given text.
    Estimate(text string) int
}

// tiktokenEstimator wraps tiktoken-go's cl100k_base encoding.
// For non-OpenAI models (Claude, Gemini), the estimate has ~10-15% bias,
// which is acceptable for budget management. A calibration coefficient
// can be applied via SetCalibration based on observed provider usage.
type tiktokenEstimator struct {
    encoding   *tiktoken.Tiktoken
    // calibration is multiplied to the raw tiktoken count to correct
    // for cross-model tokenizer differences. Default 1.0.
    // Updated by feedback from actual provider usage.
    calibration float64
}

// charsEstimator is the zero-dependency fallback: tokens ≈ len(text) / 4.
// Used when tiktoken-go is not available or for quick upper-bound checks.
type charsEstimator struct{}
```

**校准机制**：scheduler 在 `rt.Chat` 返回后，如果 provider 返回了 usage 信息（通过 metrics 回路），可以调用 `estimator.SetCalibration(observedTokens / estimatedTokens)` 来修正系数。这是 best-effort 的，不需要精确。

#### 4.3.3 TokenBudget 分配策略

```go
// TokenBudget defines the token allocation across context segments.
//
// The budget is informed by:
//   - Provider model's max context window (queried at boot from provider capabilities)
//   - System prompt size (measured once at boot via TokenEstimator)
//   - Reserved space for response generation
type TokenBudget struct {
    // Total is the model's context window minus system prompt tokens.
    // This is what ContextAssembler can spend on per-turn context.
    Total int

    // Allocations (sum ≤ Total):
    History int // recent conversation messages (raw or compacted)
    Memory  int // query-relevant memory injection
    Scene   int // room header, scene label, instructions
    // Response is reserved for the model's reply (not assembled by ContextAssembler,
    // but subtracted from Total to prevent overflow).
    Response int
}

// DefaultBudgetRatio returns the default allocation ratios.
// These are derived from Anthropic's "minimum high-signal token" principle:
// prioritize recent history (highest signal density), then memory, then scene.
//
// Ref: https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents
func DefaultBudgetRatio() BudgetRatio {
    return BudgetRatio{
        History: 0.50, // 50% of available budget
        Memory:  0.15, // 15%
        Scene:   0.10, // 10% (room header + instructions)
        Response: 0.25, // 25% reserved for model response
    }
}
```

**分配逻辑**：

1. Boot 时测量 system prompt token 数，从模型 context window 中扣除 → 得到 `Total`。
2. 按 `DefaultBudgetRatio` 分配各段预算。
3. 组装时按预算填充：Scene（固定开销）→ History（从最近向最远填充，超限触发 compaction）→ Memory（在剩余预算内 Select）。
4. Response 预留是硬约束——如果 History + Memory + Scene 超过了 `Total - Response`，先压缩 History，再减少 Memory。

### 4.4 Compaction 策略（SummaryBuffer）

#### 4.4.1 策略概述

采用 LangChain 的 **SummaryBuffer** 模式（参考 [Pinecone LangChain Memory](https://www.pinecone.io/learn/series/langchain/langchain-conversational-memory/)）：

```
┌─────────────────────────────────────────────────────┐
│  Token Budget (History segment)                      │
│                                                      │
│  ┌──────────────────────────┐  ┌─────────────────┐  │
│  │  Summary (compacted)     │  │  Recent (raw)   │  │
│  │  - older conversation    │  │  - last N msgs  │  │
│  │  - key decisions         │  │  - full fidelity│  │
│  │  - token-aware compressed│  │  - within budget│  │
│  └──────────────────────────┘  └─────────────────┘  │
│                                                      │
│  Summary grows as more messages are compacted;       │
│  Recent window keeps the last messages that fit      │
│  within (History budget - Summary tokens).           │
└─────────────────────────────────────────────────────┘
```

**为什么选 SummaryBuffer 而非纯 Summary 或纯 BufferWindow**：

- 纯 BufferWindow（当前现状）：丢失早期上下文，长对话中重要决策永久消失。
- 纯 Summary：丢失近期细节（决策的精确措辞、@mention 的精确内容），影响回复质量。
- SummaryBuffer：保留近期高保真 + 压缩早期关键信息。这是 Anthropic 推荐的 compaction 范式（[Anthropic Context Engineering](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)：保留架构决策、未解决 bug、实现细节；丢弃冗余工具输出和消息）。

#### 4.4.2 ConversationCompactor 接口

```go
// ConversationCompactor implements the SummaryBuffer compaction strategy.
// It maintains a rolling summary of older conversation messages and
// a window of recent raw messages, fitting within a token budget.
type ConversationCompactor interface {
    // Compact takes the full message history and a token budget,
    // and returns a SummaryBufferResult containing:
    //   - Summary: compressed text of older messages (or "" if none compacted)
    //   - RecentMsgs: raw messages that fit within the remaining budget
    //   - SummaryTokens: estimated tokens in the summary
    Compact(ctx context.Context, msgs []*repository.Message, budget int) (*SummaryBufferResult, error)
}

// SummaryBufferResult holds the output of a compaction pass.
type SummaryBufferResult struct {
    Summary      string                // compressed older messages; "" if no compaction needed
    RecentMsgs   []*repository.Message // raw messages kept within budget
    SummaryTokens int                  // estimated tokens in Summary
    Compacted    bool                  // true if compaction was triggered
}
```

#### 4.3.3 Distiller 复用可行性结论：不复用，新建 Compactor

**现有 Distiller 做的事**（`internal/memory/distill.go`）：
- 输入：episodic memories（"A said: X. I replied: Y" 格式）
- 输出：structured semantic facts（JSON 数组 `[{"content":"...","importance":0.7,"tags":[...]}]`）
- 目标：从交互记录中提取 **持久知识**（长期事实）

**Conversation Compactor 需要做的事**：
- 输入：对话消息序列（`[]*repository.Message`）
- 输出：自然语言摘要（"之前讨论了 X，A 提出了 Y 方案，B 同意，决定了 Z"）
- 目标：压缩对话历史，保留 **决策和上下文连贯性**（短期连贯）

**语义差异**：

| 维度 | Distiller | Compactor |
|------|-----------|-----------|
| 输入格式 | episodic memory 文本（已格式化） | raw Message 序列（含 senderID/时间戳/类型） |
| 输出格式 | JSON facts 数组（结构化） | 自然语言摘要（叙述性） |
| 生命周期 | 持久化到 semantic memory（跨 session） | per-turn context（session 内，随对话演进） |
| 信息密度 | 抽取离散事实 | 保留叙事连贯 |
| 触发频率 | 每 20 条 episodic memory（低频） | 每次 context 组装超限时（高频） |

**结论**：不复用 Distiller。新建 `ConversationCompactor` 作为独立组件。理由：

1. **语义不同**：distill 是 fact extraction（信息抽取），compact 是 narrative summarization（叙事压缩）。两者的 prompt 模板、输出格式、消费方都不同。
2. **共享基础设施**：两者都通过 `provider.AIProvider` 调用 LLM。这个共享在 provider 层面已经解决（都用 `QuerySync`），不需要在 Distiller/Compactor 层面耦合。
3. **如果强行复用**：要么 Distiller 的接口变胖（支持两种输出模式），要么 Compactor 变成 Distiller 的特例——两者都增加复杂度且违反接口最小化原则。

**但可以共享 LLM 调用的 pattern**：Compactor 的 LLM 调用方式与 Distiller.Distill 相同（`prov.QuerySync(ctx, prompt, nil)` → 提取 text → 解析）。这个 pattern 可以在后续重构中提取为一个 `llmSummarizer` 工具，但 Phase 1 不做。

#### 4.4.4 Compaction 触发策略

**触发条件**：混合策略（token 阈值为主，消息条数为兜底）。

```go
type CompactionTrigger struct {
    // TokenThreshold: when estimated tokens of full history > this value,
    // trigger compaction. Default: History budget * 0.9 (leave 10% headroom).
    TokenThreshold int

    // MessageCountFallback: when message count > this value AND token
    // estimation is unavailable (estimator returned 0 or errored),
    // trigger compaction. Default: 30 (conservative; current max is 20).
    MessageCountFallback int
}
```

**为什么用 token 阈值而不是纯消息条数**：

Anthropic 的 context engineering 文章明确指出：compaction 的决策应基于 token 体积，而非消息条数。一条包含长引用的决策消息可能是 2000 tokens，而 10 条确认消息可能只有 200 tokens。固定条数截断（当前现状）是 LangChain 最原始的 BufferWindow，在 token 感知上是盲目的。

**消息条数兜底**：仅在 token 估算完全不可用时启用（defensive）。30 条作为保守上限——即使全是短消息，30 条也不会超过大多数模型的 context window。

#### 4.4.5 Compaction 时机：异步预计算 + 同步 fallback

```
                        ┌─────────────────┐
                        │  Assemble()     │
                        └───────┬─────────┘
                                │
                    ┌───────────▼───────────┐
                    │  估算 history tokens   │
                    └───────────┬───────────┘
                                │
                   ┌────────────▼────────────┐
                   │ tokens > threshold?     │
                   └────────────┬────────────┘
                      yes       │      no
               ┌────────────────┘      │
               ▼                        ▼
    ┌─────────────────────┐    ┌──────────────────┐
    │ 有缓存的 summary?    │    │ 直接用 raw msgs   │
    └────────┬────────────┘    └──────────────────┘
      yes    │     no
             ▼      │
    ┌──────────────┐│
    │ 用 cached    ││  ┌────────────────────────┐
    │ summary+recent││  │ 异步触发 compaction     │
    └──────────────┘│  │ (不阻塞当前 turn)       │
                    ▼  │  本次用 fallback:       │
              ┌────────────────┐  │ 按 MessageCountFallback │
              │ 本次用条数截断   │  │ 截断，下次 turn 有缓存  │
              │ (fallback)     │  └────────────────────────┘
              └────────────────┘
```

**设计要点**：

1. **正常路径**（tokens 在预算内）：零开销，直接用 raw messages。
2. **超限 + 有缓存**：用上次异步 compaction 产出的 summary + fit-within-budget 的 recent messages。
3. **超限 + 无缓存**（首次超限或缓存过期）：本次 turn 用保守的条数截断（fallback），同时异步触发 compaction。下一个 turn 就有缓存可用。
4. **异步 compaction** 不阻塞热路径——用 goroutine 执行，结果写入 per-room 的 compaction cache。
5. **compaction cache** 的 key 是 `(roomID, lastCompactedMsgID)`，value 是 summary text。当 room 有新消息时 cache 自动失效（lastCompactedMsgID 变化）。

### 4.5 Memory 接入策略

#### 4.5.1 MemorySelector 接口

```go
// MemorySelector retrieves query-relevant memories for context injection.
// It replaces the boot-time hardcoded top-5 injection (engine.go:557-568)
// with per-turn dynamic retrieval.
type MemorySelector interface {
    // Select retrieves memories relevant to the current message and agent.
    // The tokenBudget limits the total tokens of returned memories.
    // Returns memories ordered by relevance, fitting within the budget.
    Select(ctx context.Context, req MemorySelectRequest, tokenBudget int) ([]memory.SearchResult, error)
}

type MemorySelectRequest struct {
    AgentID      string
    Query        string // derived from trigger message content
    Trigger      *repository.Message
    RoomID       string
}
```

#### 4.5.2 检索策略

复用 `InnerMonologue.RetrieveMemories`（`inner_monologue.go:95-117`）的双路检索模式：

1. **Episodic**：以 "interaction with {senderName}" 为 query，检索与发送者的历史互动。
2. **Semantic**：以 trigger message content 为 query，检索相关知识。

但在此基础上增加 **token 预算约束**：在 Memory 预算内按 relevance 排序填充，超预算的 memory 不注入。

#### 4.5.3 与 boot-time memory injection 的关系

Boot-time 的 `PromptBuilder.WithMemories`（system prompt Layer 4）**保持不变**。它注入的是 agent 级别的高重要性 memory（跨房间、跨对话），是 agent 身份的一部分。

MemorySelector 做的是 **per-turn query-relevant retrieval**——针对当前对话的动态 memory 选择。两者互补：

- System prompt Layer 4（boot-time）：agent 的核心记忆（"我是谁，我知道什么"）
- ContextAssembler.MemorySelector（per-turn）：当前对话的相关记忆（"这个话题我之前怎么处理的"）

### 4.6 与 5 个 Scheduler 的集成方式

#### 4.6.1 ContextAssemblerImpl 组装流程

```go
func (a *ContextAssemblerImpl) Assemble(ctx context.Context, req AssembleRequest) (*ContextResult, error) {
    // 1. 读取消息历史（超过预算量，供 compactor 决策）
    rawMsgs, err := a.chatMgr.GetMessages(ctx, req.RoomID, a.fetchLimit)
    if err != nil {
        return nil, fmt.Errorf("get messages: %w", err)
    }

    // 2. Compaction：在 History 预算内做 SummaryBuffer
    historyBudget := a.budget.History
    compacted, err := a.compactor.Compact(ctx, rawMsgs, historyBudget)
    if err != nil {
        // compaction 失败不应阻塞组装——fallback 到条数截断
        a.logger.Warn("compaction failed, falling back to count-based truncation", "error", err)
        compacted = fallbackTruncate(rawMsgs, historyBudget, a.estimator)
    }

    // 3. Memory Select：在 Memory 预算内检索相关 memory
    memHits, err := a.memorySelector.Select(ctx, MemorySelectRequest{
        AgentID: req.AgentID,
        Query:   extractQuery(req.Trigger),
        Trigger: req.Trigger,
        RoomID:  req.RoomID,
    }, a.budget.Memory)
    if err != nil {
        a.logger.Warn("memory select failed, skipping memory injection", "error", err)
        memHits = nil
    }

    // 4. 组装 Scene segment
    sceneText := a.buildScene(ctx, req.Scene, req.RoomID)

    // 5. 拼装最终 message
    message := a.render(sceneText, compacted, memHits, req.Scene)

    // 6. Token 估算
    tokenEstimate := a.estimator.Estimate(message)

    return &ContextResult{
        Message:             message,
        TokenEstimate:       tokenEstimate,
        CompactionTriggered: compacted.Compacted,
        MemoryHits:          memHits,
    }, nil
}
```

#### 4.6.2 Scheduler 侧调用方式

每个 scheduler 的 `buildContextPrompt` / `generateReply` 等函数替换为：

```go
// Before (RoomScheduler.buildContextPrompt, scheduler.go:555-605):
func (s *RoomScheduler) buildContextPrompt(ctx context.Context, agentID string) (string, error) {
    msgs, err := s.chatMgr.GetMessages(ctx, s.roomID, s.contextLimit)
    // ... 50 lines of string building ...
}

// After:
func (s *RoomScheduler) buildContextPrompt(ctx context.Context, agentID string) (string, error) {
    result, err := s.contextAssembler.Assemble(ctx, context.AssembleRequest{
        AgentID: agentID,
        RoomID:  s.roomID,
        Scene:   s.sceneSpec, // pre-computed per scheduler
    })
    if err != nil {
        return "", err
    }
    return result.Message, nil
}
```

每个 scheduler 在构造时设置自己的 `SceneSpec`：

```go
// RoomScheduler:
sceneSpec := context.SceneSpec{
    ResolveSenderNames: true,
    IncludeTimestamp:   false,
    RoomType:           "group", // updated per-room at call time
}

// EventDrivenScheduler:
sceneSpec := context.SceneSpec{
    ResolveSenderNames: true,
    IncludeTimestamp:   false,
    RoomType:           "group",
    Phase:              "", // updated per-call from room phase
}

// AutoChatScheduler (reply path):
sceneSpec := context.SceneSpec{
    ResolveSenderNames: false,
    IncludeTimestamp:   true,
    RoomType:           "group",
}

// OrchestrationScheduler:
sceneSpec := context.SceneSpec{
    ResolveSenderNames: false,
    IncludeTimestamp:   true,
    OrchestrationMode:  string(s.mode),
}
```

---

## 5. 影响范围

### 5.1 新增文件

| 文件 | 职责 |
|------|------|
| `internal/agent/context/assembler.go` | ContextAssembler 接口 + ContextAssemblerImpl |
| `internal/agent/context/budget.go` | TokenBudget + BudgetRatio |
| `internal/agent/context/estimator.go` | TokenEstimator + tiktokenEstimator + charsEstimator |
| `internal/agent/context/compactor.go` | ConversationCompactor + SummaryBuffer 实现 |
| `internal/agent/context/memory_selector.go` | MemorySelector 实现 |
| `internal/agent/context/scene.go` | SceneSpec + scene rendering |
| `internal/agent/context/assembler_test.go` | 单元测试 |
| `internal/agent/context/compactor_test.go` | compaction 单元测试 |
| `internal/agent/context/estimator_test.go` | token 估算单测 |

### 5.2 修改文件

| 文件 | 修改类型 | 说明 |
|------|---------|------|
| `internal/engine/scheduler.go` | 接入 | RoomScheduler.buildContextPrompt 委托给 ContextAssembler（feature flag） |
| `internal/engine/event_scheduler.go` | 接入 | EventDrivenScheduler.buildContextPrompt 委托（feature flag） |
| `internal/engine/auto_chat_scheduler.go` | 接入 | generateReply / generateDirectReply / generateDirectReplyStream 委托（feature flag） |
| `internal/engine/orchestration_scheduler.go` | 接入 | buildCentralLoopPrompt / generateFanoutReply 委托（feature flag） |
| `internal/engine/engine.go` | 注入 | bootAgent 时构造 ContextAssembler 并注入各 scheduler |
| `go.mod` | 依赖 | 新增 tiktoken-go（或 tkkozer或等价 Go BPE tokenizer 库） |

### 5.3 不受影响

| 组件 | 原因 |
|------|------|
| `internal/agent/prompt.go` (PromptBuilder) | system prompt 生成不在范围内，ContextAssembler 只管 per-turn context |
| `internal/memory/*` | 只通过 `*memory.Manager` 接口调用，不修改 memory 子系统 |
| `internal/provider/*` | 不修改 provider 接口，不引入新的 provider 耦合 |
| `internal/engine/mention.go` | ExtractMentions 纯函数不受影响 |
| `tests/eval/*` (DSN_35) | eval 套件照常运行；Phase 2 增加 compaction 相关 eval case |

### 5.4 新增依赖

| 依赖 | 用途 | 选型理由 |
|------|------|---------|
| `github.com/tiktoken-go/tiktoken` 或 `github.com/pkoukk/tiktoken-go` | 离线 BPE tokenizer | 纯 Go 实现，零 CGO，覆盖 cl100k_base / p50k_base 编码 |

### 5.5 受影响的 DSN

| DSN | 影响 |
|-----|------|
| DSN_9 | 无破坏——ContextAssembler 不直接依赖 provider |
| DSN_28 | 无破坏——通过 memory.Manager 接口访问 |
| DSN_31 | 无破坏——ExtractMentions 不受影响 |
| DSN_35 | 增强——Phase 2 增加 compaction eval case |

---

## 6. 迁移路径

### 6.1 迁移原则

- **Feature flag 控制**：通过 corp config 的 `context_assembler_enabled` 布尔标志控制是否启用 ContextAssembler。默认 `false`，逐 scheduler 灰度。
- **行为等价优先**：Phase 1 的 ContextAssembler 必须产出与现有 `buildContextPrompt` **语义等价** 的 prompt（差异仅在 token 感知和 compaction），不改变 instruction 文本和消息格式。
- **逐 scheduler 迁移**：不一次性切换全部 5 个 scheduler，而是一个一个迁移、验证、固化。

### 6.2 分阶段计划

#### Phase 1：基础设施 + 单 scheduler 试点（本 DSN 范围）

| 步骤 | 内容 | 验证标准 |
|------|------|---------|
| 1.1 | 新建 `internal/agent/context/` 包，实现 TokenEstimator + TokenBudget | 单测：估算误差 < 20%，预算计算正确 |
| 1.2 | 实现 ContextAssemblerImpl + SceneSpec（不含 compaction 和 memory select） | 单测：各 SceneSpec 的输出与现有 buildContextPrompt 字符串等价 |
| 1.3 | 在 RoomScheduler 中接入（feature flag ON 时委托给 ContextAssembler） | E2E：RoomScheduler 行为不变；eval 套件零降质 |
| 1.4 | 实现 ConversationCompactor（SummaryBuffer） | 单测：超限时触发 compaction，摘要包含关键信息 |
| 1.5 | 在 RoomScheduler 中启用 compaction | eval：长对话场景 agent 质量不降质 |

#### Phase 2：全 scheduler 迁移 + Memory 动态接入

| 步骤 | 内容 | 验证标准 |
|------|------|---------|
| 2.1 | EventDrivenScheduler 接入 ContextAssembler | eval 零降质 |
| 2.2 | AutoChatScheduler 接入（3 个 generate 函数统一） | eval 零降质 |
| 2.3 | OrchestrationScheduler 接入（2 个 prompt 函数统一） | eval 零降质 |
| 2.4 | 实现 MemorySelector，全路径启用 per-turn memory retrieval | eval：memory-relevant 场景质量提升 |
| 2.5 | 移除 feature flag，ContextAssembler 成为唯一路径 | 回归测试全通过 |

#### Phase 3：交给 P2 技术债做结构重构

P2 技术债（engine.go god object / prompt 拼装结构去重）负责：
- 将 5 个 scheduler 中残留的 `buildContextPrompt` / `generateReply` 函数体替换为对 ContextAssembler 的一行委托。
- 移除各 scheduler 中重复的 room header 注入、PASS 指令生成等代码。
- 本 DSN 的 ContextAssembler 接口设计已为 P2 铺路：`SceneSpec` 参数化吸收了全部差异，P2 只需在每个 scheduler 的构造函数中设置 SceneSpec。

### 6.3 Phase 1 的行为等价保证

Phase 1（不含 compaction）的 ContextAssembler 输出必须与现有代码 **逐字符等价**。这意味着：

1. Scene rendering 的输出格式与现有 `buildContextPrompt` 完全一致（room header、message format、PASS instructions）。
2. Token 预算仅用于 **观测**（log token estimate），不影响组装结果（budget 足够大时组装全部 messages）。
3. Feature flag OFF 时，完全走旧路径，零行为变化。

只有 Phase 1.4-1.5 启用 compaction 后，输出才会与旧路径不同（旧路径截断，新路径摘要）。

---

## 7. 风险与缓解

### 7.1 compaction 丢细节（核心风险）

**风险**：Anthropic 的 context engineering 文章明确警告——朴素 summarization 会丢细节。过度压缩可能丢失关键决策的精确措辞、@mention 的上下文、以及 agent 回复中隐含的推理链。

**缓解**：

1. **保守的 compaction 阈值**：History budget 的 90% 才触发（留 10% headroom），避免频繁 compaction。
2. **保留近期原文**：SummaryBuffer 的 Recent window 保持最大 possible raw messages，只压缩确实超限的部分。
3. **结构化摘要 prompt**：compaction 的 LLM prompt 明确要求保留：决策及理由、@mention 目标、未解决问题、行动项。参考 Anthropic 的 compaction 最佳实践（保留 architectural decisions、unresolved bugs、implementation details）。
4. **eval 验证（DSN_35）**：Phase 2 增加 compaction-specific eval case——跑 30+ turn 长对话，验证 agent 在 compaction 后仍能正确引用早期决策。这是 HC6 约束的直接落地。
5. **compaction 可关闭**：如果 eval 发现 compaction 降质，可以通过 config 一键禁用，回退到 BufferWindow。

### 7.2 token 计数误差

**风险**：tiktoken-go 的 cl100k_base 对非 OpenAI 模型（Claude/Gemini/Ollama）有 10-15% 偏差，可能导致 budget 计算不准。

**缓解**：

1. **保守系数**：默认 calibration = 1.1（多估 10%），宁可少放也不要超出 context window。
2. **provider usage 校准**：scheduler 层在 Chat 返回后把实际 usage 反馈给 estimator，动态修正 calibration。
3. **chars-per-token fallback**：当 tiktoken 不可用时，用 `len(text)/4` 作为 upper-bound 估算。
4. **误差方向安全**：多估 → 少放 history → 不会超出 context window；少估 → 多放 history → provider 返回 context_length_exceeded（可观测的错误，非静默截断）。

### 7.3 异步 compaction 的 first-turn 问题

**风险**：首次超限时没有缓存 summary，需要用 fallback（条数截断），第一个 turn 的 context 质量下降。

**缓解**：

1. **fallback 只影响一个 turn**：异步 compaction 在后台完成后，下一个 turn 就有 summary 可用。
2. **warm-up**：可以在 room 的消息数接近阈值时（80%）提前触发 compaction，而不是等到超限才触发。这是 Phase 2 优化。
3. **可接受的 trade-off**：一个 turn 的 context 质量微降 vs 阻塞热路径做同步 LLM 调用——前者明显更优。

### 7.4 性能影响

**风险**：token 估算和 memory retrieval 增加了 per-turn 开销。

**缓解**：

1. **token 估算开销**：tiktoken-go 的 BPE 编码是纯计算，单次 < 1ms（测试验证）。在 ContextAssembler 中只对最终 assembled message 做一次估算，不对每条 message 逐一估算（除非在 compaction 的 budget fitting 循环中）。
2. **memory retrieval 开销**：已有 FTS5/Chromem 引擎支持，检索 latency < 10ms（DSN_28 已验证）。MemorySelector 的 budget fitting 是简单的贪心填充（按 importance 排序，逐条累加 token 直到预算耗尽）。
3. **compaction 开销**：异步执行，不阻塞热路径。LLM 调用 latency ~2-5s，但只在超限时触发（非每 turn 触发）。

### 7.5 与 P2 技术债的接口稳定性

**风险**：ContextAssembler 接口设计得不好，P2 重构时需要 breaking change。

**缓解**：

1. `SceneSpec` 是 plain struct，新增字段不破坏向后兼容（zero value = 不启用该维度）。
2. `InstructionOverride` 提供 escape hatch——P2 可以先用它保持现有行为，再逐步迁移到 SceneSpec 驱动。
3. `Assemble` 接口只返回 `*ContextResult`，scheduler 只消费 `.Message`——context 内部变化不泄漏到 scheduler。
4. P2 的 "抽 ContextBuilder" 可以直接用 ContextAssembler 的接口作为 target abstraction，不需要再设计一个。

### 7.6 多 provider compaction prompt 的兼容性

**风险**：compaction 使用 LLM 调用，不同 provider（Claude/OpenAI/Gemini/Ollama）的摘要质量差异可能影响 compaction 效果。

**缓解**：

1. compaction 的 prompt 是通用的文本摘要任务，所有主流 LLM 都能胜任。
2. compaction prompt 不含 tool_use / system prompt / MCP 交互——它是纯文本 in、纯文本 out。
3. 使用哪个 provider 做 compaction 由 engine 配置决定（复用 agent 的 provider 或用 dedicated compaction provider）。Phase 1 默认复用触发 compaction 的 agent 的 provider。

---

## 8. 调研结论（Designer 需要回答的 5 个问题）

### 8.1 Go token 计数方案选型

**结论：tiktoken-go 离线估算为主，provider usage 回传校准为辅。**

理由见 §4.3.1。核心 trade-off：

- tiktoken-go 提供 **零延迟、零网络** 的 token 估算，精度 ±15%（跨模型差异）。对 budgeting（软约束）完全够用。
- provider usage 是 **精确但滞后** 的——它只能在 LLM 调用完成后才知道实际 token 数，不能用于 pre-call budgeting。
- 不引入 provider pre-count API——非标准、非所有 provider 支持、额外 RPC。

校准机制（§4.3.2）用 provider usage 的 post-call 数据修正 tiktoken 的跨模型偏差，形成闭环。

### 8.2 Distiller 复用可行性

**结论：不复用，新建 ConversationCompactor。**

理由见 §4.3.3。核心差异：

- Distiller = fact extraction（episodic → structured semantic facts），低频触发，持久化存储。
- Compactor = narrative summarization（conversation → compressed summary），高频触发，session 内缓存。

两者共享 LLM 调用 pattern（`prov.QuerySync`），但接口、输出格式、生命周期、触发频率都不同。强行复用会增加 Distiller 接口的复杂度（违反接口最小化）。

### 8.3 5 个 scheduler 的 prompt 差异分析

**结论：全部差异可通过 SceneSpec 参数化吸收。**

差异矩阵见 §2.4。6 个维度（RoomType / Phase / OrchestrationMode / ResolveSenderNames / IncludeTimestamp / InstructionOverride）覆盖全部变化点。没有任何一个 scheduler 有无法参数化的 unique 逻辑。

复制粘贴度分析：
- RoomScheduler vs EventDrivenScheduler 的 buildContextPrompt：~90% 相同
- AutoChat 的 generateReply vs generateDirectReply vs generateDirectReplyStream：prompt 部分 ~85% 相同
- OrchestrationScheduler 的 buildCentralLoopPrompt vs generateFanoutReply：~95% 相同
- 跨 scheduler 的 room header 注入逻辑：100% 相同（5 处复制粘贴）

### 8.4 Letta 式 memory blocks 抽象

**结论：Phase 2 演进方向，Phase 1 不引入。**

Letta/MemGPT 的 memory blocks 抽象（system prompt 分层 + 可独立管理的 block）在理念上与 Corpit 的 PromptBuilder 五层体系已有重合。但 explicit block management（每个 block 可独立 evict/swap/summarize）在 Phase 1 过度设计：

- Corpit 的 system prompt 是 boot-time static 的（不随 turn 变化），不需要 per-block 管理。
- per-turn context（ContextAssembler 管的部分）已经通过 budget model 做了分段管理（History / Memory / Scene）。
- Letta 式 block eviction 的核心价值在于 **超长 context（200K+）** 的管理——Corpit 当前对话长度（MaxTurns 200，每 turn ~100-500 tokens）远未达到这个量级。

**Phase 2 演进方向**：当 ContextAssembler 的 budget model 需要更细粒度的 segment 管理（例如独立管理 system prompt 的 memory layer、skills layer）时，可以引入 block 抽象作为 budget model 的升级。但这是一个渐进演进，不需要 Phase 1 预埋。

### 8.5 compaction 触发策略

**结论：token 阈值为主，消息条数为兜底。compaction 时机为异步预计算 + 同步 fallback。**

理由见 §4.4.4 和 §4.4.5。核心决策：

- token 阈值 > 纯条数：Anthropic 明确指出 compaction 应基于 token 体积。
- 异步 compaction 不阻塞热路径——首次超限用 fallback（条数截断），后续 turn 用异步产出的 summary。
- 消息条数 30 作为保守兜底（当前最大 contextLimit = 20，30 给了 50% 余量）。

---

## 9. 可测试性与验收标准

### 9.1 单元测试

| 组件 | 测试要点 |
|------|---------|
| TokenEstimator | 已知文本的估算值在合理范围（±20%）；空字符串返回 0；超长文本不 panic |
| TokenBudget | 各段预算之和 ≤ Total；ratio 变化时预算重分配正确 |
| ConversationCompactor | 超限时触发 compaction；summary 非空；recentMsgs 在预算内；未超限时 Compacted=false |
| MemorySelector | 返回结果按 relevance 排序；总 token 不超过 Memory budget；空 query 返回空结果 |
| ContextAssemblerImpl | 各 SceneSpec 的输出格式正确；compaction 失败时 fallback 正常；memory 失败时不阻塞组装 |
| Scene rendering | DM scene 有 "Do NOT use [PASS]"；group scene 有完整 PASS 指令；orchestration scene 有 mode 标签 |

### 9.2 行为等价测试（Phase 1）

对每个 scheduler，在 feature flag ON/OFF 两种模式下运行相同的输入，比对输出 prompt 字符串：

```go
func TestContextAssembler_Equivalence_RoomScheduler(t *testing.T) {
    // Setup: same room, same messages, same agent
    oldPrompt := roomScheduler.buildContextPrompt(ctx, agentID) // flag OFF
    newResult, _ := contextAssembler.Assemble(ctx, req)         // flag ON
    assert.Equal(t, oldPrompt, newResult.Message)               // Phase 1: exact match
}
```

### 9.3 DSN_35 eval 套件验证（Phase 1.5+）

compaction 不降质的验证策略：

1. **长对话场景**：构造 30+ turn 的群聊场景（包含关键决策、@mention、行动项），eval 套件跑 agent 在 turn 25-30 的回复质量。
2. **Metric：ContextRetentionMetric**（新增）——验证 agent 在 compaction 后仍能正确引用 turn 1-10 的决策内容。
3. **阈值**：compaction ON 的 eval pass_rate 不低于 compaction OFF 的 pass_rate（允许 5% 波动由 repeats 机制吸收）。
4. **回归 baseline**：compaction OFF 的 eval 结果作为 baseline，每次变更后比对。

### 9.4 验收标准

| # | 标准 | 验证方式 |
|---|------|---------|
| AC1 | ContextAssembler 接口定义完成，SceneSpec 覆盖全部差异维度 | 代码审查 |
| AC2 | TokenEstimator 估算误差 < 20% | 单测 |
| AC3 | ConversationCompactor 在超限时触发，summary 包含关键信息 | 单测 |
| AC4 | Phase 1 RoomScheduler 接入后行为等价 | 行为等价测试 |
| AC5 | Feature flag OFF 时零行为变化 | 回归测试 |
| AC6 | compaction 不降低 agent 质量（eval） | DSN_35 eval 套件 |
| AC7 | 向后兼容：不破坏 DSN_9/28/31/35 | 回归测试 |
| AC8 | compaction 可一键禁用（config flag） | 集成测试 |

---

## 10. 分阶段实施计划

### Phase 1：基础设施 + RoomScheduler 试点

| 任务 | 预估 | 依赖 |
|------|------|------|
| 新建 `internal/agent/context/` 包骨架 | 0.5d | - |
| 实现 TokenEstimator（tiktoken-go + charsEstimator） | 1d | tiktoken-go 依赖 |
| 实现 TokenBudget + BudgetRatio | 0.5d | TokenEstimator |
| 实现 SceneSpec + scene rendering（行为等价） | 1.5d | - |
| 实现 ContextAssemblerImpl（不含 compaction/memory） | 1d | Scene, Budget, Estimator |
| RoomScheduler 接入 + feature flag | 1d | ContextAssemblerImpl |
| 行为等价测试 + eval baseline | 1d | RoomScheduler 接入 |
| 实现 ConversationCompactor（SummaryBuffer） | 2d | TokenEstimator |
| RoomScheduler 启用 compaction + eval 验证 | 1d | Compactor, eval 套件 |
| **Phase 1 小计** | **9.5d** | |

### Phase 2：全 scheduler 迁移 + Memory 动态接入

| 任务 | 预估 | 依赖 |
|------|------|------|
| EventDrivenScheduler 接入 | 1d | Phase 1 |
| AutoChatScheduler 接入（3 函数统一） | 1.5d | Phase 1 |
| OrchestrationScheduler 接入（2 函数统一） | 1d | Phase 1 |
| 实现 MemorySelector | 1.5d | memory.Manager |
| 全路径启用 memory retrieval + eval | 1d | MemorySelector |
| 移除 feature flag + 回归测试 | 1d | 全 scheduler 迁移 |
| **Phase 2 小计** | **7d** | |

### Phase 3：交给 P2 技术债

P2 负责：
- 清理 5 个 scheduler 中残留的 prompt 拼装代码
- 移除重复的 room header / PASS 指令逻辑
- 统一 scheduler 构造函数中的 SceneSpec 设置

本 DSN 的接口设计已为 P3 铺路——ContextAssembler + SceneSpec 是 P2 "抽 ContextBuilder" 的直接 target。

---

## 附录 A：业界参考要点摘录

### Anthropic Context Engineering（必读）

来源：https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents

核心原则对齐：

| Anthropic 原则 | 本 DSN 对应 |
|---------------|------------|
| "最小高信号 token 集" | TokenBudget 分配——History 50% 优先（最高信号密度） |
| Compaction 是第一杠杆 | ConversationCompactor（SummaryBuffer） |
| 保留架构决策/未解决 bug/实现细节 | Compaction prompt 明确要求保留 decisions/mentions/issues |
| 丢弃冗余工具输出和消息 | Compaction prompt 明确要求丢弃 redundant messages |
| Just-in-time retrieval | MemorySelector per-turn 动态检索 |
| Progressive disclosure | boot-time skills index（DSN_33 已实现）+ per-turn memory（本 DSN） |
| "做最简单的有效方案" | Phase 1 不引入 Letta blocks，不做 LLM-as-judge，不做 pre-count API |

### LangChain 四策略

来源：https://www.langchain.com/blog/context-engineering-for-agents

| LangChain 策略 | 本 DSN 覆盖 |
|---------------|------------|
| Write Context（scratchpad/memory persistence） | 已有：DSN_28 memory.Store + Distiller |
| Select Context（query-relevant retrieval） | 本 DSN：MemorySelector |
| Compress Context（summarization/trimming） | 本 DSN：ConversationCompactor |
| Isolate Context（multi-agent/sub-agent） | 已有：per-agent Runtime + per-room scheduler |

### LangChain Memory 类型谱系

来源：https://www.pinecone.io/learn/series/langchain/langchain-conversational-memory/

| 类型 | Corpit 现状 | 本 DSN 目标 |
|------|------------|------------|
| Buffer（全量保留） | 否 | 否 |
| BufferWindow（固定条数） | **是（当前）** | fallback only |
| Summary（全摘要） | 否 | 否 |
| **SummaryBuffer（摘要+近期原文）** | 否 | **是（目标）** |

---

## 附录 B：Compaction Prompt 模板（参考）

```
You are summarizing a conversation to fit within a context budget.
Read the messages below and produce a concise summary that preserves:

1. **Decisions and rationale**: What was decided, why, and by whom.
2. **@mentions**: Who was addressed and for what purpose.
3. **Unresolved issues**: Open questions, pending tasks, disagreements.
4. **Key facts**: Important information established during the discussion.
5. **Action items**: Tasks assigned, with assignee and deadline if mentioned.

DISCARD:
- Redundant or repeated messages
- filler responses ("I agree", "Good point")
- [PASS] signals
- System messages about room state changes

Format the summary as a brief narrative paragraph (3-5 sentences),
followed by a bullet list of action items if any.

=== Messages to summarize ===
{messages}

=== Summary ===
```

这个 prompt 模板体现了 Anthropic 的 compaction 最佳实践：高 recall → 高 precision（先尽量捕获所有相关信息，再去除冗余）。
