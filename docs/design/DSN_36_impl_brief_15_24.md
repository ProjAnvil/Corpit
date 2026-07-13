# DSN_36 实施 Brief — 步骤 1.5（Compaction 启用）+ 2.4（MemorySelector 实现）

> | 字段 | 值 |
> |---|---|
> | 类型 | 实施 Brief（决策细化 + eval 策略，非新 DSN） |
> | 状态 | 待 Lead 审计 |
> | 日期 | 2026-07-13 |
> | 设计者 | `corpit-designer` |
> | 前置 | DSN_36（完整设计）、Batch 3（commit 640c849，4 scheduler 全部 byte-equal 接入） |

---

## 0. 背景

Batch 3 已完成全部 4 个 scheduler 的结构接入（`context_assembler_enabled` flag ON 时委托 ContextAssembler，OFF 时走旧路径零变化）。当前状态：

- `budget.History = math.MaxInt32`（compaction 永不触发）
- `NewConversationCompactor(est, nil)`（provider=nil，LLM 摘要路径不可达）
- `nilMemorySelector`（不注入 memory）
- assembler 按 `fetchLimit` 缓存（Room/EventDriven=20，AutoChat/Orchestration=10）

本 brief 解决 1.5+2.4 启用前的 6 个技术决策点和 eval 策略。

---

## 1. 六个决策点结论

### 决策 1：Budget 配置策略

**结论：引入 `context_budget_total` config 字段 + eval 覆盖 hook，不用 per-provider 运行时查询。**

**理由：**

1. **DeepSeek V4-Pro 的 context window = 1M tokens**（[官方文档](https://api-docs.deepseek.com/quick_start/pricing)、[HuggingFace](https://huggingface.co/deepseek-ai/DeepSeek-V4-Pro)）。对 1M 窗口做 compaction 在正常 30-turn 对话中永远不会触发——Corpit 单 turn ~200-500 tokens，30 turn ~6K-15K tokens，远低于 1M 的 0.9 阈值。

2. **AIProvider 接口不暴露 context window**（`provider.go:164-172` 只有 Name/Ping/QuerySync/SupportsTools/Close）。添加 `ContextWindow() int` 方法需要修改全部 provider 实现（claude/openai/gemini/ollama/langchain/claude-api），收益不成正比——compaction budget 本身是软约束，±15% 估算偏差完全可接受。

3. **per-provider 运行时查询不可行**：不同 provider 的 context window 从 4K（旧 Ollama 模型）到 1M（DeepSeek V4-Pro）跨度 250 倍。在 `getOrCreateContextAssembler` 里硬编码一个 map[model]window 需要维护所有模型的元数据，且无法覆盖用户自定义 base_url 指向的兼容端点。

**推荐方案：**

在 `FeaturesConfig` 中新增字段：

```go
type FeaturesConfig struct {
    ContextAssemblerEnabled bool `mapstructure:"context_assembler_enabled"`
    // ContextBudgetTotal is the total token budget for ContextAssembler's
    // per-turn context (History + Memory + Scene + Response). When 0
    // (default), compaction is disabled (budget.History = MaxInt32,
    // preserving Batch 3 byte-equal behavior). When > 0, the budget is
    // allocated via BuildBudget(total, DefaultBudgetRatio()).
    ContextBudgetTotal int `mapstructure:"context_budget_total"`
}
```

`getOrCreateContextAssembler` 的改动逻辑：

```
if cfg.ContextBudgetTotal > 0:
    total = cfg.ContextBudgetTotal
    // Subtract estimated system prompt size (measured once at boot).
    // systemPromptTokens is passed from bootAgent via the Engine.
    total -= e.systemPromptTokenEstimate  // conservative; default ~2000
    budget = BuildBudget(max(total, 8000), DefaultBudgetRatio())
else:
    budget.History = math.MaxInt32  // Batch 3 behavior, byte-equal
```

**生产推荐值**：`context_budget_total = 0`（默认关闭 compaction）。需要启用的 corp 按其模型窗口设置。对于 DeepSeek V4-Pro 用户可设 `32000`（32K 足够覆盖正常对话，且不会浪费）。

**Eval 覆盖**：eval 环境设置 `context_budget_total = 3000`，使 History budget = 1500 tokens。30 turn 的对话（每 turn ~100 tokens = 3000 tokens history）在 turn ~15 就触发 compaction（1500 * 0.9 = 1350 阈值），确保 eval 能验证 compaction 效果。

**systemPromptTokenEstimate 的获取**：在 `bootAgent` 中，PromptBuilder.Build() 生成 system prompt 后，用 estimator 估算一次并存入 `Engine.systemPromptTokenEstimate`（取所有 agent 的最大值，保守估计）。这是一个 boot-time 一次性操作，零运行时开销。

### 决策 2：Compaction Provider 接线

**结论：在 ContextAssemblerImpl 上注入 `ProviderResolver` 回调，Assemble 时按 agentID 动态解析 provider，per-call 构造一次性 compactor。**

**当前状态**：`getOrCreateContextAssembler` 构造 `NewConversationCompactor(est, nil)`，provider=nil。assembler 按 fetchLimit 缓存，跨 room 共享。

**核心挑战**：assembler 是 per-fetchLimit 共享的，但每个 room 的触发 agent 不同，其 provider 可能不同（如 Alice 用 openai、Bob 用 claude）。DSN §8.7 要求"复用触发 compaction 的 agent 的 provider"。

**为什么不在 assembler 构造时固定 provider**：assembler 在 scheduler 启动时创建（`StartConversation` / `NewAutoChatScheduler` 等），此时无法预知哪个 agent 会触发 compaction。且同一 assembler 服务多个 room、多个 agent。

**推荐方案：**

Step 1 — 新增 `ProviderResolver` 类型到 assembler.go：

```go
// ProviderResolver returns the AIProvider for the given agentID.
// Used by the assembler to obtain the LLM provider for compaction
// summarization. Returns nil when the agent is not found or has no
// provider — the compactor falls back to count-based truncation.
type ProviderResolver func(agentID string) provider.AIProvider
```

Step 2 — 在 `ContextAssemblerImpl` 增加 `providerResolver` 字段 + `WithProviderResolver` Option。

Step 3 — 在 `Assemble()` 中，调用 compaction 前：

```go
var compactor Compactor = a.compactor // default: the nil-provider compactor
if a.providerResolver != nil {
    if prov := a.providerResolver(req.AgentID); prov != nil {
        // Construct a one-shot compactor with the resolved provider.
        // summaryBufferCompactor is cheap to create (4 fields, no encoding
        // initialization — the tiktoken encoding lives on the shared
        // estimator). The LLM call is the only expensive part, and it
        // fires at most once per compaction trigger.
        compactor = NewConversationCompactor(a.estimator, prov,
            WithCompactorLogger(a.logger))
    }
}
compacted, err := compactor.Compact(ctx, rawMsgs, a.budget.History)
```

**为什么 per-call compactor 构造是安全的**：
- `summaryBufferCompactor` 只有 4 个字段（est, prov, triggerOverride, logger），构造开销 = 一次 struct allocation。
- tiktoken encoding 在 `a.estimator` 上，不重复初始化。
- Compactor 是无状态的（无 cache、无 mutable 字段）——每次 Compact 都是独立的。
- 并发安全：每个 Assemble goroutine 创建自己的 compactor 实例，无共享 mutable 状态。

Step 4 — `getOrCreateContextAssembler` 注入 resolver：

```go
a := ctxasm.NewContextAssembler(
    e.ChatRoomManager,
    compactor, // nil-provider fallback
    est,
    budget,
    ctxasm.WithResolver(ctxasm.NewAgentResolver(e.agentRepo)),
    ctxasm.WithFetchLimit(fetchLimit),
    ctxasm.WithLogger(log),
    ctxasm.WithProviderResolver(func(agentID string) provider.AIProvider {
        rt, ok := e.AgentRegistry.Get(agentID)
        if !ok { return nil }
        return rt.GetProvider()
    }),
)
```

**关键设计点**：`ProviderResolver` 通过闭包捕获 `e.AgentRegistry`，与 `AgentResolver`（sender name 解析）的模式完全一致——都是 "assembler 持有 Engine 的 lookup 回调" 模式。不引入循环依赖（ctxasm 包通过函数类型解耦，不直接依赖 engine 包）。

**向后兼容**：当 `ProviderResolver` 为 nil（Batch 3 不注入），Assemble 走默认 compactor（nil-provider），行为与 Batch 3 完全一致——byte-equal 保证。

### 决策 3：MemorySelector 实现

**结论：新建 `memorySelectorImpl`，复用 InnerMonologue.RetrieveMemories 的双路检索模式，通过 `*memory.Manager` 直接调用，在 Memory budget 内贪心填充。**

**当前状态**：`nilMemorySelector` 占位。`MemorySelector` 接口已定义在 assembler.go。注入格式 `FormatMemoryBlock` 已实现。

**推荐方案：**

Step 1 — 新建 `internal/agent/context/memory_selector.go`：

```go
type memorySelectorImpl struct {
    memMgr   *memory.Manager    // 具体类型，不是 interface
    estimator TokenEstimator
    logger    *slog.Logger
}

func NewMemorySelector(memMgr *memory.Manager, est TokenEstimator, opts ...MemorySelectorOption) MemorySelector {
    // ...
}
```

Step 2 — 实现 `Select` 方法，复用 `RetrieveMemories` 双路模式：

```go
func (m *memorySelectorImpl) Select(ctx context.Context, req MemorySelectRequest, tokenBudget int) ([]memory.SearchResult, error) {
    if m.memMgr == nil || req.Query == "" {
        return nil, nil
    }

    // Dual-path retrieval (mirrors inner_monologue.go:95-117):
    // 1. Episodic: "interaction with {senderName}" — sender interactions
    // 2. Semantic: trigger message content — topic knowledge
    episodic, _ := m.memMgr.Search(ctx, req.AgentID, memory.ScopeAgent,
        "interaction with "+resolveSenderName(req.Trigger), 5)
    semantic, _ := m.memMgr.Search(ctx, req.AgentID, memory.ScopeAgent,
        req.Query, 5)

    // Merge + deduplicate (by ID) + sort by importance descending
    merged := mergeAndDedup(episodic, semantic)

    // Greedy fill within token budget
    return fillWithinBudget(merged, tokenBudget, m.estimator), nil
}
```

Step 3 — `resolveSenderName` 从 trigger message 提取 sender 名称。由于 MemorySelector 没有持有 AgentResolver（避免增加依赖），简单使用 `trigger.SenderID`——如果需要名称解析，assembler 可以在调用前将 senderName 放入 `MemorySelectRequest`（扩展该 struct 加一个 `SenderName` 字段）。

**Token budget 施加**：`fillWithinBudget` 按 importance 降序遍历，逐条累加 `estimator.Estimate(hit.Content)`，直到累加值超过 `tokenBudget` 时停止。这保证注入的 memory 总量不超过 Memory budget。

**注入格式**：已有 `FormatMemoryBlock`（assembler.go:413-422），输出格式：
```
- [{category}] {content} (importance: {0.70})
```
在 `scene.go:363-368` 中渲染为：
```
\n[Relevant memory]\n{memoryBlock}\n
```

**注入位置**：message list 之后、instruction footer 之前（scene.go renderScene 步骤 6）。

**与 boot-time memory 的关系**：boot-time 的 `PromptBuilder.WithMemories`（system prompt Layer 4）保持不变。MemorySelector 做的是 per-turn 动态检索——query 随每条 trigger 消息变化，budget 随 history 长度动态调整。两者互补不冲突。

**注入时机**：只在 flag ON 且 MemorySelector 非 nil 时注入。Batch 3 的 `nilMemorySelector` 保证 flag ON 但 memory 未启用时零 memory 注入——byte-equal。

### 决策 4：Eval 策略

**结论：两个新 eval case（TC-C1 compaction + TC-M1 memory），使用 keyword-based Metric（非 LLM-judge），长对话用 `When` 内嵌 `sendAndWait` 序列驱动。**

#### 4.1 Compaction Case（TC-C1）

**Case 名称**：`givenLongConversation_whenAskAboutEarlyDecision_willAgentRecall`

**Given**：创建一个 room，加入 Alice 和 Bob。

**When**（30-turn 序列，在 `When` 函数内完成）：

```go
func(ctx, env, roomID, runIdx) (string, error) {
    // Turns 1-28: send setup messages that establish key decisions.
    // Each turn: send a human message, wait for agent response, repeat.
    decisions := []string{
        "我们决定使用 PostgreSQL 作为主数据库。这是 Q3 的核心技术决策。",
        "@Alice 请确认你同意使用 PostgreSQL。",
        // ... more turns that build up context (design discussions, 
        // action items, mentions) ...
        "架构方案：微服务 + gRPC，前端用 Vue3。",
        // ... interleaved with filler messages ...
    }
    for i, msg := range decisions {
        sendTrigger(ctx, env, roomID, msg)
        waitForAgentActivity(ctx, env, 15*time.Second) // shorter settle for setup
    }
    // Turn 29 (trigger): ask about the early decision
    trigger := "@Alice 我们之前做的最重要的技术决策是什么？数据库选型是什么？"
    sendTrigger(ctx, env, roomID, trigger)
    return trigger, nil
}
```

**Then**（Metric）：

```go
func(runIdx) []Metric {
    return []Metric{
        AgentRepliedMetric("Alice"),                    // agent 确实回复了
        // Keyword-based: does the reply mention "PostgreSQL"?
        ReplyContainsKeyword("Alice", "PostgreSQL"),    // 大小写不敏感
    }
}
```

**Metric 实现**（`ReplyContainsKeywordMetric`，新增到 metrics.go）：

```go
type replyContainsKeywordMetric struct {
    agentName string
    keyword   string  // case-insensitive substring match
}

func (m *replyContainsKeywordMetric) Evaluate(trace *EvalTrace) MetricResult {
    // Find the LAST agent message (the response to the trigger turn)
    // Check if it contains the keyword (case-insensitive)
    agentID := trace.Deps.AgentNameToID[m.agentName]
    var lastMsg *repository.Message
    for _, msg := range trace.AgentMessages {
        if msg.SenderID == agentID {
            lastMsg = msg // keep overwriting to get the last one
        }
    }
    if lastMsg == nil {
        return MetricResult{Passed: false, Reason: "no agent reply found"}
    }
    if strings.Contains(strings.ToLower(lastMsg.Content), strings.ToLower(m.keyword)) {
        return MetricResult{Passed: true, Score: 1, ...}
    }
    return MetricResult{Passed: false, Score: 0, ...}
}
```

**为什么不新增 `CompactionRetainsContext` LLM-judge Metric**：
- DSN_35 §3.4 Q2 ruling 明确排除 LLM-as-judge（v1 用 side-effect inference）。
- Keyword-based metric 对"agent 是否引用了早期决策"足够精确——我们在早期 turn 注入唯一关键词（"PostgreSQL"），30 turn 后检查回复是否包含它。
- 如果 agent 被 compaction 丢了上下文，它会无法回答"数据库选型是什么"——keyword miss = compaction 降质的直接证据。

**配置**：
- `Repeats: 3`（不是 5，因为 30-turn 对话耗时长，3 次足够统计意义）
- `Timeout: 900s`（15 min，覆盖 30 turn * ~20s/turn）
- `Threshold: 0.6`（lenient，3 次中 2 次通过 = 0.67 > 0.6）

**Eval 环境 budget 覆盖**：TC-C1 的 `Given` 函数中设置 `context_budget_total = 3000`（通过 Engine config override 或直接操作 assembler budget）。确保 turn ~15 时触发 compaction。需要 eval harness 支持 per-case budget override——可以在 `EvalEnv` 中加一个 `ContextBudgetOverride int` 字段，runner 在 boot engine 前应用。

#### 4.2 Memory Case（TC-M1）

**Case 名称**：`givenAgentWithSeededMemory_whenAskRelevantQuestion_willUseMemory`

**Given**：创建 room + Alice，并通过 `memory.Manager.Store` 向 Alice 注入特定 memory：

```go
func(ctx, env, runIdx) (string, error) {
    roomID := setupRoom(ctx, env, taggedName("memory-room", runIdx), "memory test", []string{"Alice"})
    // Seed a specific memory for Alice
    agentID := env.AgentID("Alice")
    env.Engine.MemoryManager.Store(ctx, agentID, memory.ScopeAgent,
        "decision", "团队在 Q2 决定采用 Kafka 作为消息队列。", 0.9, []string{"kafka", "mq"})
    return roomID, nil
}
```

**When**：
```go
msg := "@Alice 我们之前用的消息队列是什么？你记得吗？"
sendTrigger(ctx, env, roomID, msg)
```

**Then**：
```go
[]Metric{
    AgentRepliedMetric("Alice"),
    ReplyContainsKeyword("Alice", "Kafka"),
}
```

**配置**：
- `Repeats: 5`（正常重复次数，单 turn 快速）
- `Timeout: 180s`（标准）
- `Threshold: 0.6`（lenient，memory retrieval 是新增能力，容忍波动）

#### 4.3 长对话构造方式

**结论：用 `When` 函数内嵌 `sendAndWait` 序列，不修改 runner 核心流程。**

runner 的 `runSingleRepeat` 在 `ec.When()` 返回后才启动 settle 等待。因此 `When` 函数可以：
1. 发送 setup 消息（turn 1-N-1）
2. 每条消息后调用一个简短的 `waitForAgentActivity`（内部用 EventBus 订阅 + 超时）
3. 发送 trigger 消息（turn N）作为最后一条
4. 返回 trigger 消息文本
5. runner 的正常 settle 检测接管 turn N 的响应等待

需要新增一个 eval helper（放在 cases.go 或新建 multi_turn_helpers.go）：

```go
func sendAndWait(ctx context.Context, env *EvalEnv, roomID, content string, timeout time.Duration) error {
    // 1. Subscribe to EventRoomMessage for this room
    // 2. Send the message
    // 3. Wait for at least one agent message OR timeout
    // 4. Unsubscribe and return
}
```

这个 helper 复用 runner 的 EventBus 订阅模式，但内联在 `When` 函数中，不改变 runner 的控制流。

#### 4.4 现有 eval case 保护

新增的 TC-C1 和 TC-M1 是独立 case，不修改现有 8 个 case（TC-T1~T4, TC-D1~D4）。现有 case 在 `context_budget_total = 0`（compaction 不触发）+ `nilMemorySelector` 下行为不变。

但如果 eval 环境全局设置了 `context_budget_total = 3000`，现有 case 的短对话（1-3 turn）不会触发 compaction（3000 * 0.9 = 2700 阈值，3 turn ~600 tokens < 阈值）。因此全局 budget override 对现有 case 无影响。

**安全方案**：TC-C1 在 `Given` 中临时修改 budget（通过 Engine config 覆盖或直接操作 assembler 实例），不影响其他 case。

### 决策 5：1.5 范围

**结论：budget 在 ContextAssembler 全局生效（全部 4 scheduler），不按 scheduler 灰度。但 1.5 的 eval 只验证 RoomScheduler 路径。**

**理由：**

1. **budget 是 assembler 级别的配置**，不是 scheduler 级别的。`getOrCreateContextAssembler` 按 fetchLimit 缓存 assembler 实例（两种：fetchLimit=20 和 fetchLimit=10）。budget 在构造时写入 assembler，所有使用该 assembler 的 scheduler 自动获得相同的 budget。

2. **分 scheduler 灰度需要 per-scheduler assembler 实例**，破坏当前缓存设计。当前 4 个 scheduler 共享 2 个 assembler 实例（fetchLimit=20 的被 Room/EventDriven 共享，fetchLimit=10 的被 AutoChat/Orchestration 共享）。如果要 per-scheduler 灰度，需要 4 个独立实例 + 4 个 budget 配置——过度工程化。

3. **compaction 的行为效果对所有 scheduler 相同**：都是"当 history 超过 budget.History 时触发摘要"。不存在"RoomScheduler 需要 compaction 但 AutoChatScheduler 不需要"的场景。

4. **Eval 验证策略**：1.5 的 eval case（TC-C1）走 RoomScheduler 路径（通过 `StartConversation` 创建 room）。这是最复杂的 scheduler（sender name 解析 + PASS 指令），如果它通过，其他 scheduler 的 compaction 行为可信（因为 compaction 逻辑在 ContextAssembler 内部，scheduler 只消费 `result.Message`）。

**实施顺序**：
1. 修改 `getOrCreateContextAssembler` 使其按 `ContextBudgetTotal` 配置设置 budget——全部 4 scheduler 同时获得真实 budget。
2. 但 compaction provider 接线（决策 2）和 MemorySelector（决策 3）可以分 flag 控制——见决策 6。

### 决策 6：Feature Flag 策略

**结论：复用 `context_assembler_enabled`，新增 `context_compaction_budget` 和 `context_memory_enabled` 两个子 flag。三 flag 组合控制行为。**

**推荐方案：**

```go
type FeaturesConfig struct {
    // Master flag: enables ContextAssembler delegation (Batch 3, byte-equal).
    ContextAssemblerEnabled bool `mapstructure:"context_assembler_enabled"`

    // Compaction sub-flag: when > 0, sets the real token budget for
    // compaction. Only effective when ContextAssemblerEnabled is true.
    // When 0 (default), budget.History = MaxInt32 (compaction disabled).
    ContextBudgetTotal int `mapstructure:"context_budget_total"`

    // Memory sub-flag: enables per-turn MemorySelector injection.
    // Only effective when ContextAssemblerEnabled is true.
    // When false (default), nilMemorySelector is used (no memory injection).
    ContextMemoryEnabled bool `mapstructure:"context_memory_enabled"`
}
```

**三 flag 行为矩阵：**

| `assembler_enabled` | `budget_total` | `memory_enabled` | 行为 |
|---|---|---|---|
| false | * | * | 旧路径（完全不经过 ContextAssembler） |
| true | 0 | false | **Batch 3 byte-equal**（compaction 不触发 + 无 memory） |
| true | >0 | false | **1.5：compaction 启用，memory 不启用** |
| true | 0 | true | **2.4：memory 启用，compaction 不启用** |
| true | >0 | true | **1.5+2.4 全启用** |

**为什么不用单一 flag**：
- 1.5（compaction）和 2.4（memory）是两个独立的行为变更，各有各的风险（compaction 摘要质量 vs memory 注入干扰）。
- 独立 flag 允许逐一验证、逐一回退。如果 compaction eval 失败但 memory eval 通过，可以只启用 memory 而关闭 compaction。
- `budget_total` 用 int 而非 bool：既是开关（0=off），又是配置值（实际预算），避免 flag + config 两字段冗余。

**`getOrCreateContextAssembler` 改动逻辑**：

```go
func (e *Engine) getOrCreateContextAssembler(fetchLimit int) *ctxasm.ContextAssemblerImpl {
    // ... (cache check unchanged) ...

    // Budget: MaxInt32 (no compaction) unless budget_total > 0.
    var budget ctxasm.TokenBudget
    if e.Config.Features.ContextBudgetTotal > 0 {
        total := e.Config.Features.ContextBudgetTotal - e.systemPromptTokenEstimate
        if total < 8000 { total = 8000 } // floor
        budget = ctxasm.BuildBudget(total, ctxasm.DefaultBudgetRatio())
    } else {
        budget = ctxasm.TokenBudget{
            Total:   math.MaxInt32,
            History: math.MaxInt32,
        }
    }

    // Compactor: nil-provider fallback always.
    // Provider resolution happens per-Assemble-call via ProviderResolver.
    compactor := ctxasm.NewConversationCompactor(est, nil)

    // Assembler options:
    opts := []ctxasm.Option{
        ctxasm.WithResolver(ctxasm.NewAgentResolver(e.agentRepo)),
        ctxasm.WithFetchLimit(fetchLimit),
        ctxasm.WithLogger(log),
        ctxasm.WithProviderResolver(func(agentID string) provider.AIProvider {
            rt, ok := e.AgentRegistry.Get(agentID)
            if !ok { return nil }
            return rt.GetProvider()
        }),
    }

    // Memory: only inject real selector when memory_enabled is true.
    if e.Config.Features.ContextMemoryEnabled {
        opts = append(opts, ctxasm.WithMemorySelector(
            ctxasm.NewMemorySelector(e.MemoryManager, est, ...),
        ))
    }

    a := ctxasm.NewContextAssembler(e.ChatRoomManager, compactor, est, budget, opts...)
    e.contextAssemblers[fetchLimit] = a
    return a
}
```

**向后兼容保证**：
- `budget_total = 0`（默认）→ `budget.History = MaxInt32` → compactor 的 `totalTokens > trigger.TokenThreshold` 永远为 false → `Compacted=false` → raw msgs 原样返回 → byte-equal。
- `memory_enabled = false`（默认）→ `nilMemorySelector` → `Select` 返回 `(nil, nil)` → `memHits = nil` → `FormatMemoryBlock(nil) = ""` → `opts.MemoryBlock = ""` → scene.go 步骤 6 跳过 → byte-equal。
- `ProviderResolver` 即使注入了，在 `budget_total = 0` 时也不触发（compaction 不执行），不影响 byte-equal。

**步骤 2.5（移除 flag）的演进路径**：当 1.5+2.4 eval 通过且生产稳定后，将三个 flag 的默认值改为"启用"（`budget_total` 改为非零默认值如 32000，`memory_enabled` 改为 true），最终移除 flag 判断逻辑。这与 DSN §6.2 step 2.5 一致。

---

## 2. Eval 策略总结

### 2.1 新增 Eval Cases

| Case | 类型 | 场景 | Turns | Repeats | Timeout | Threshold |
|------|------|------|-------|---------|---------|-----------|
| TC-C1 | compaction | 30-turn 长对话后问早期决策 | 30 | 3 | 900s | 0.6 |
| TC-M1 | memory | 注入特定 memory 后问相关问题 | 1 | 5 | 180s | 0.6 |

### 2.2 新增 Metrics

| Metric | 类型 | 判定逻辑 | 用途 |
|--------|------|---------|------|
| `ReplyContainsKeyword(agentName, keyword)` | keyword-based | 最后一条 agent 回复包含关键词（大小写不敏感） | TC-C1 + TC-M1 |

### 2.3 新增 Eval Helpers

| Helper | 位置 | 功能 |
|--------|------|------|
| `sendAndWait(ctx, env, roomID, content, timeout)` | cases.go 或 multi_turn_helpers.go | 发送消息 + 等待 agent 响应（EventBus 订阅） |

### 2.4 Eval 执行命令

```bash
# 编译 eval 二进制
go test -tags eval -c ./tests/eval/ -o eval-bin

# 运行全部（含新 case）
EVAL_PROVIDER=openai EVAL_MODEL=deepseek-v4-pro \
EVAL_BASE_URL=https://api.deepseek.com \
EVAL_API_KEY=... EVAL_REPEATS=5 EVAL_TURN_TIMEOUT=90s \
./eval-bin -test.v

# 只跑 compaction case（调试用）
./eval-bin -test.v -test.run "TC-C1"
```

### 2.5 Eval 环境的 Budget 覆盖

TC-C1 需要 `context_budget_total = 3000` 来强制 compaction。实现方式：

在 `EvalEnv` 中加 `BudgetOverride int` 字段。runner 在构造 Engine 前设置 `FeaturesConfig.ContextBudgetTotal = env.BudgetOverride`。TC-C1 的 `Given` 设置 `env.BudgetOverride = 3000`，TC-M1 和现有 case 不设置（默认 0 = 不触发 compaction）。

更简洁的替代方案：在 `Given` 函数中直接操作已 boot 的 Engine 的 assembler 实例（通过类型断言拿到 `*ContextAssemblerImpl`，设置 budget）。但这引入了 eval → internal 的紧密耦合，不推荐。

**推荐**：在 eval testenv 中设置 `FeaturesConfig`，由 runner 传递给 `NewEngine`。

---

## 3. 实施拆分建议

### 3.1 依赖关系图

```
决策1 (budget config)
  └─→ 1.5-A: getOrCreateContextAssembler budget 改造
        └─→ 1.5-B: ProviderResolver 注入 (决策2)
              └─→ 1.5-C: compaction eval case TC-C1
                    └─→ 1.5 验收 (live eval)

决策3 (MemorySelector)
  └─→ 2.4-A: memorySelectorImpl 实现
        └─→ 2.4-B: getOrCreateContextAssembler 注入 MemorySelector
              └─→ 2.4-C: memory eval case TC-M1
                    └─→ 2.4 验收 (live eval)
```

### 3.2 并行性分析

**1.5 和 2.4 可以并行实施**，但有一个共同修改点：`getOrCreateContextAssembler`。建议：

| 批次 | 内容 | 工作量 | 依赖 |
|------|------|--------|------|
| **Batch A**（串行前置） | FeaturesConfig 扩展 + `getOrCreateContextAssembler` 改造骨架（三 flag 分支 + ProviderResolver 注入 + MemorySelector 注入点） | 1d | 无 |
| **Batch B**（并行） | 1.5: budget 计算逻辑 + ProviderResolver 实现 + compaction 单测 | 1.5d | Batch A |
| **Batch C**（并行） | 2.4: memorySelectorImpl 实现 + 单测 | 1.5d | Batch A |
| **Batch D**（串行） | Eval: TC-C1 + TC-M1 + Metric + helper | 1.5d | Batch B + C |
| **Batch E**（串行） | Live eval 执行 + 阈值校准 | 0.5d | Batch D |

**总工作量**：~6d（Batch A 串行 + B/C 并行 + D/E 串行）

### 3.3 各批次验收标准

**Batch A**：
- `go build ./...` exit 0
- `go test ./internal/agent/context/...` 全绿（现有 84 test 不变）
- flag 全 OFF / `budget_total=0` / `memory_enabled=false` 时 `getOrCreateContextAssembler` 产出与 Batch 3 byte-equal

**Batch B（1.5 compaction）**：
- 单测：budget_total > 0 时 budget 正确分配；ProviderResolver 返回正确 provider；compaction 在小 budget 下触发
- flag OFF 时零变化

**Batch C（2.4 memory）**：
- 单测：MemorySelector.Select 返回按 relevance 排序、在 budget 内的结果；nil manager 返回 nil；空 query 返回 nil
- flag OFF 时零变化

**Batch D（Eval）**：
- `go test -tags eval -run "TC-C1|TC-M1" -count=1` 在 EVAL_PROVIDER=deepseek 下可执行（不 SKIP）
- TC-C1: 3 次 repeat，至少 2 次通过 `ReplyContainsKeyword("Alice", "PostgreSQL")`
- TC-M1: 5 次 repeat，至少 3 次通过 `ReplyContainsKeyword("Alice", "Kafka")`

**Batch E（Live eval）**：
- 现有 8 case 不降质（pass_rate 不低于 Batch 3 baseline）
- 新 case 达到阈值

---

## 4. 风险点

### 4.1 Compaction 摘要质量在 DeepSeek V4-Pro 下的预期

**风险**：中等。DeepSeek V4-Pro 是 284B MoE（13B activated），在摘要任务上质量预期可靠（通用文本摘要对所有主流 LLM 都是基础能力）。compaction prompt（DSN 附录 B）是标准文本摘要任务，不含 tool_use / system prompt / MCP 交互——纯文本 in、纯文本 out。

**缓解**：
- compaction prompt 明确要求保留 decisions / @mentions / unresolved issues / action items。
- SummaryBuffer 保留近期原文（70% budget 给 recent window），即使摘要丢了细节，近期上下文仍高保真。
- eval TC-C1 验证：如果 keyword metric fail rate > 40%，说明摘要质量不足，需要调优 prompt 或增大 recent window 比例。

### 4.2 Memory 注入对 agent 行为的潜在干扰

**风险**：中低。Memory block 注入位置在 message list 之后、instruction footer 之前。agent 可能把 memory block 中的内容当作"刚刚有人说的话"而非"历史记忆"来回复。

**缓解**：
- 注入格式有明确标签 `[Relevant memory]`（scene.go:365），与消息格式（`[sender] content`）有视觉区分。
- Memory block 在 instruction footer 之前，footer 会引导 agent "Respond to the conversation above"——memory 是"above"的一部分但不等同于 conversation。
- eval TC-M1 验证：如果 agent 回复偏题（不提 Kafka 而是闲聊），说明注入格式需要调整。
- Budget 限制（Memory = Total * 15%）保证 memory block 不会过长（32K budget 下 Memory = 4.8K tokens ≈ 10-15 条 memory），不会淹没实际对话。

### 4.3 Token 估算偏差（DSN §7.2）

**风险**：tiktoken-go 的 cl100k_base 对 DeepSeek V4-Pro 有 10-15% 偏差。DeepSeek 用自己的 BPE tokenizer，与 OpenAI 的 cl100k_base 编码不同。

**偏差方向分析**：
- 中文文本：cl100k_base 倾向 **多估**（中文字符被编码为更多 token），导致 budget 偏保守（少放 history），安全方向。
- 英文文本：cl100k_base 与 DeepSeek 的偏差 < 5%（两者都是 BPE，英文编码接近），可忽略。
- 混合文本（Corpit 的典型场景）：偏差 5-10%，被 calibration = 1.1 的保守系数覆盖。

**缓解**：
- DefaultCalibration = 1.1 已在 estimator.go 中生效，对 DeepSeek 足够安全。
- 生产环境的 provider usage 校准回路（DSN §4.3.2）会动态修正。scheduler 在 Chat 返回后把实际 usage 反馈给 estimator——但当前实现中这个回路未接线（Phase 1 不做）。1.5 可以暂时不做校准回路，依赖静态 1.1 系数。
- **eval 环境的特殊性**：TC-C1 用 budget_total = 3000，History = 1500。如果 tiktoken 对中文多估 15%，实际 token 数 ~1300，compaction 会稍晚触发（在 turn ~17 而非 turn ~15）。这不影响 eval 有效性——30 turn 足够覆盖。

### 4.4 30-turn eval 的执行时间

**风险**：TC-C1 的 30-turn 对话 * 3 repeats 可能超过 45 分钟。每个 turn = 消息发送 + agent 响应（DeepSeek ~10-22s）+ settle wait（15s setup / 45s trigger）。

**估算**：
- Setup turns (1-29)：29 * (22s response + 15s settle) ≈ 29 * 37s ≈ 18 min
- Trigger turn (30)：1 * (22s + 45s) ≈ 1 min
- Per repeat：~19 min
- 3 repeats：~57 min

**缓解**：
- setup turns 用更短的 settle（15s 而非 45s）——setup turn 不需要完整 settle，只需要 agent 回复了就可以发下一条。
- 如果 agent 没回复就超时跳过（不影响 compaction 效果——compaction 是基于 message history 的，agent 是否回复了不影响 message count）。
- Repeats = 3（不是 5），将总时间控制在 ~1 小时内。
- Eval 可以只跑 TC-C1 单独执行（`-test.run TC-C1`），不阻塞其他 case。

### 4.5 Eval Budget 覆盖对现有 case 的影响

**风险**：如果 eval 环境全局设置了 `context_budget_total = 3000`，现有 8 个 case 可能意外触发 compaction。

**分析**：现有 case 都是 1-3 turn 短对话。3 turn * ~200 tokens = 600 tokens history。600 < 1350（1500 * 0.9 阈值），不触发 compaction。安全。

**额外保护**：TC-C1 在 `Given` 中设置 budget override，runner 在 case 完成后恢复默认值（0）。现有 case 不受影响。

---

## 5. 文件变更清单

### 新增文件

| 文件 | 职责 |
|------|------|
| `internal/agent/context/memory_selector.go` | memorySelectorImpl 实现 |
| `internal/agent/context/memory_selector_test.go` | MemorySelector 单测 |
| `tests/eval/multi_turn_helpers.go` | sendAndWait helper（eval build tag） |

### 修改文件

| 文件 | 修改内容 |
|------|---------|
| `internal/config/config.go` | FeaturesConfig 新增 `ContextBudgetTotal` + `ContextMemoryEnabled` |
| `internal/engine/engine.go` | `getOrCreateContextAssembler` 三 flag 分支 + ProviderResolver + MemorySelector 注入 + systemPromptTokenEstimate |
| `internal/agent/context/assembler.go` | 新增 `ProviderResolver` 类型 + `WithProviderResolver` Option + Assemble 中 per-call provider 解析 |
| `tests/eval/metrics.go` | 新增 `ReplyContainsKeyword` Metric |
| `tests/eval/cases.go` | 新增 TC-C1 + TC-M1 case |
| `tests/eval/runner.go` | EvalEnv 加 BudgetOverride 支持（可选，或通过 config 直接设置） |

### 不变文件

| 文件 | 原因 |
|------|------|
| `internal/agent/context/compactor.go` | Compactor 接口和 summaryBufferCompactor 实现不变——provider 已通过构造函数注入 |
| `internal/agent/context/scene.go` | 渲染逻辑不变——SummaryPrefix 和 MemoryBlock 渲染已实现 |
| `internal/agent/context/budget.go` | BuildBudget 和 BudgetRatio 不变 |
| `internal/agent/context/estimator.go` | TokenEstimator 不变 |
| `internal/agent/inner_monologue.go` | RetrieveMemories 保持不变（MemorySelector 复用其模式，不修改它） |

---

## 6. 质量自查（对照 design-review skill 评审清单）

- [x] **接口最小化**：ProviderResolver 是 `func(agentID string) provider.AIProvider`——最小回调签名，不引入新 interface。MemorySelector 接口已在 Batch 1 定义，1.5 只加实现。
- [x] **向后兼容**：三 flag 默认值保证 Batch 3 byte-equal。Compactor 接口不变。MemorySelector 接口不变。
- [x] **错误可观测**：compaction 失败 → warn log + fallback truncation（已有）。memory select 失败 → warn log + skip injection（已有）。provider 解析失败 → nil provider → compactor offline fallback。
- [x] **测试可验证**：budget 计算 / provider 解析 / memory select / compaction 触发 / keyword metric 都可单测。TC-C1 + TC-M1 可 live eval。
- [x] **性能可接受**：per-call compactor 构造 = O(1)。memory select = 2 次 FTS5 查询（< 10ms 已验证）。token 估算 = tiktoken BPE（< 1ms）。compaction LLM 调用 = 异步不阻塞（但 1.5 的同步路径在 first-turn fallback 时会阻塞——可接受 trade-off，DSN §7.3 已论证）。
- [x] **并发安全**：ProviderResolver 通过闭包捕获 AgentRegistry（只读 Get 操作，线程安全）。per-call compactor 无共享 mutable 状态。MemorySelector 的 memMgr.Search 内部有 RWMutex（manager.go:43）。
- [x] **无循环依赖**：ctxasm 包通过 `ProviderResolver` 函数类型 + `provider.AIProvider` interface 解耦，不直接 import engine 包。engine → ctxasm 单向依赖不变。
