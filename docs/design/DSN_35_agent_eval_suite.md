# DSN_35 — Agent 跨 Provider 行为 Eval 套件（简版 DeepEval）

> | 字段 | 值 |
> |---|---|
> | 类型 | 测试基础设施设计 (DSN) |
> | 状态 | Lead 审计通过（2026-07-10 v2），待实施 |
> | 日期 | 2026-07-10 |
> | 设计者 | `corpit-designer` |
> | 前置 DSN | DSN_9（provider 抽象）、DSN_20（agent MCP 工具）、DSN_17/18/27（群聊编排）、DSN_30（provider 重试契约）、DSN_31（@mention + 防膨胀） |
> | Brief | [docs/todos/20260710-agent-eval-suite-dsn.md](../todos/20260710-agent-eval-suite-dsn.md)（§二·补 Brief v2 为权威输入） |

---

## 0. TL;DR

1. 新建 `tests/eval/` 测试套件，标记 `//go:build eval`，默认不进 CI，通过 `go test -tags=eval ./tests/eval/...` 显式触发。目标定位：**简版 DeepEval**——原生 Go 自建轻量 eval harness，零新依赖。
2. **断言架构 = Trace + Metric 模型**（对齐 DeepEval `EvalCase + Metrics` 范式）：harness 跑一轮 agent turn 记录完整 Trace（工具调用 / 消息 / 决策记录），每个 Test Case 挂**一组具名 Metric**，各自独立评估 pass/fail 并写入报告。
3. **生产 system prompt 硬约束**：eval 必须经真实 `engine` + `agent.Runtime` + `internal/agent/prompt.go` 五层拼接路径启动 agent，**system prompt 与生产完全一致**，测试只控初始上下文 + 触发消息，禁止注入/覆盖 prompt。
4. **两维度用例库**：① tool-calling（建群 / 拉人 / @mention）② 决策（被@回复 / 无关沉默 / 被点名回复 / 被邀请加入）。`DecisionRecord` 对决策类 case 是**断言面**，对 tool-calling 类 case 是**诊断信息**。
5. 阈值通过机制：`repeats=N` + `pass_threshold`，作用于**每个 Metric**（不是 case 级单布尔）。离线回退：未配 `.env` 时 SKIP 而非 FAIL。

---

## 1. 背景与动机

### 1.1 现有 e2e 测的是"基础设施接线"，不是"agent 能力"

Corpit 的 `tests/e2e/` 套件使用 `E2EMockProvider`——一个 `SupportsTools() == false` 的 canned 文本 provider（见 `tests/e2e/mock_provider.go:81`）。它只能验证：

- engine 能否正确 boot、agent registry 是否就绪；
- `ChatRoomManager.CreateRoom / JoinRoom / SendMessage` 的 DB 写入是否正确；
- scheduler 是否能启动、消息是否流转。

但它**无法验证 agent 是否真正具备调用 MCP 工具的能力**——因为 mock provider 不接收 tools 定义、不返回 `tool_use` content block。真实 provider（claude / openai / gemini / ollama / langchain）的 `SupportsTools()` 全部返回 `true`，它们才是被测对象。

### 1.2 业界共识：tool-calling 正确性 + 感知决策是一等 eval 指标

| 主题 | 结论 | 来源 |
|------|------|------|
| Agent eval 主流指标 | Tool-calling 正确性已是 2026 一等指标（DeepEval "Tool Correctness"、Braintrust "actions/trajectory"） | [Confident AI](https://www.confident-ai.com/blog/llm-agent-evaluation-complete-guide)、[Braintrust](https://www.braintrust.dev/articles/ai-agent-evaluation-framework) |
| 集成测试焦点 | 验证**外部副作用**（API 调用、DB 写入、工具调用序列）正确执行 | [Openlayer](https://www.openlayer.com/blog/post/agent-evaluation-complete-guide-testing-ai-agents) |
| 评估范式 | instrument（trace/span/工具调用日志）与 eval（打分/断言）**分层**；指标归一化 0–1 + pass/fail 阈值 | [Arize](https://arize.com/blog/what-is-an-evaluation-harness/)、[harness/harness-evals](https://github.com/harness/harness-evals)、[DeepEval eval harness](https://deepeval.com/blog/what-is-an-eval-harness) |
| 关键启示 | 多步行为用**轨迹/副作用断言**而非文本比对；LLM 非确定性 → 用**多次运行 + 阈值** | 同上 + [Langfuse](https://langfuse.com/guides/cookbook/example_pydantic_ai_mcp_agent_evaluation) |

### 1.3 为什么不用 Python eval 框架

DeepEval / Braintrust SDK 是 pytest 原生生态，与本项目 Go 栈不符，引入意味着新增 Python 运行时 + 虚拟环境管理 + Go/Python IPC 桥接 + 双语言 CI 工具链。

原生 Go harness 复用现有 engine bootstrap（已验证可靠），**借鉴 DeepEval 的 `Trace + Metric` 范式**（不引入其代码），用 Go interface 自建等价抽象，零新依赖。

### 1.4 观测面已存在，无需新造

| 观测面 | 已有实现 | 用途 |
|--------|---------|------|
| DB 终态 | `room_repo` / `message_repo` (`MessageRepo`) / `room_members` 表 | tool-calling 类 Metric 的主断言面：建群/拉人副作用 |
| EventBus | `EventAgentMentioned`（`eventbus.go:37`），在 `auto_chat_scheduler.go:288` 发布 | @mention 类 Metric 的断言面：事件携带 `agent_id` + `matched_by` + `sender_id` |
| `ExtractMentions` | `internal/engine/mention.go`（DSN_31 纯函数） | mention 解析断言：验证 @mention 命中目标 agent |
| DecisionRecord | `decision_records` 表（`auto_chat_scheduler.go:457-598` 持久化 `Decision` / `FinalAction`） | **决策类 Metric 的断言面**（REPLY/SILENCE 终态）；tool-calling 类 Metric 的诊断信息 |

---

## 2. 目标与非目标

### 2.1 目标 (SMART)

| # | 目标 | 衡量标准 |
|---|------|---------|
| G1 | `tests/eval/` 套件，`//go:build eval` 标签 | `go test -tags=eval ./tests/eval/...` 可运行 |
| G2 | `.env` 驱动 provider/model/apikey 配置 | `.env.example` 文档化所有字段；`.env` gitignored |
| G3 | **Trace + Metric 断言框架**：harness 记录 Trace，每个 Case 挂具名 Metric 列表，各自独立评估 | `EvalCase` / `Metric` interface 设计完成；报告按 Metric 分列 |
| G4 | **生产 system prompt 一致性**：eval 经真实 `engine.bootAgent` → `agent.PromptBuilder.Build()` 路径启动，prompt 与生产零差异 | 禁止测试侧注入/覆盖 system prompt；只控初始上下文 + 触发消息 |
| G5 | **两维度用例库**：tool-calling（建群/拉人/@mention）+ 决策（被@回复/无关沉默/被点名回复/被邀请加入） | 每个 Case 给 Given/When/Then + Metric 列表 |
| G6 | 阈值通过机制：`repeats` + `pass_threshold` 作用于**每个 Metric** | 报告含每 Metric 的 pass_rate / threshold / result |
| G7 | 离线安全回退 | 未配 `.env` 时 SKIP 而非 FAIL |
| G8 | 结构化报告 | Markdown + JSON，含每 Case 每 Metric 的通过率 / 失败原因 / 耗时 |

### 2.2 非目标（明确排除）

- **不引入** Python eval 框架代码（DeepEval/Braintrust SDK）；只借鉴其 Trace+Metric 范式。
- **不做** LLM-as-judge 主观质量打分（二期可加；本期 Metric 全部是确定性布尔评估）。
- **不做** 跨 provider 自动排行榜 UI（报告输出 Markdown/JSON 即可）。
- **不注入/覆盖** 生产 system prompt（eval 的前提是 prompt 与生产一致）。
- **不进** 常规 CI（需 API key + 产生费用）。

### 2.3 硬约束

| # | 约束 | 说明 |
|---|------|------|
| HC1 | **生产 prompt 路径锁定** | eval 必须经 `engine.StartWithCorpID` → `engine.bootAgent`（`engine.go:504-582`）→ `agent.NewPromptBuilder().WithCorp().WithColleagues().WithSkills()...Build()` 五层拼接路径。**禁止**在 eval 侧直接构造 `QueryOptions.SystemPrompt` 或覆盖任何 prompt 层。测试只允许控制：① 初始上下文（房间/成员/关系）② 触发消息文本。 |
| HC2 | **技术栈一致** | Go + 既有 provider 抽象（`AIProvider` 接口、`ProviderRegistry`）；不引新框架。 |
| HC3 | **架构一致** | 遵循 Clean Architecture、既有 DSN_3/DSN_4 包结构；测试代码放 `tests/eval/`。 |
| HC4 | **复用优先** | `ExtractMentions`（DSN_31）、`ProviderRegistry`、`tests/e2e` bootstrap；不重复造。 |
| HC5 | **安全** | `.env` 已 gitignored（`.gitignore` 含 `.env`/`.env.*` + `!.env.example`）；`.env.example` 只放占位符。 |
| HC6 | **provider 别名** | claude provider model 必须用 `sonnet`/`opus`/`haiku` 别名（见 §5.3）。 |
| HC7 | **live 端到端** | 真实 provider 必须实跑（mock 抓不到 baseURL/路径 bug）；离线回退给 SKIP。 |
| HC8 | **生产工具面保真度（MCP）**（实施期习得） | eval bootstrap 必须接 MCP server（`eng.SetMCPBridge(mcp.NewServer(eng))`，经 `BootstrapOptions.EnableMCP=true`），让 agent 拿到生产的 `corpit_*` 工具，**不能只给 legacy `CreateChatRoomTools`**。否则工具面残缺会制造假信号——实测：只给 legacy 时，`invite_to_room` 只收 `agent_id`（无 name 解析）、agent 不知同事 ULID → invite 必败，会被误判为"agent 不会 invite"（实为 eval 缺陷）。接 MCP 后 4/8→7/8，invite 按名成功。 |

---

## 3. 测试用例框架设计（Trace + Metric 模型）

> 这是本 DSN 的**核心架构段**。废弃原 `Scenario.Assert → bool` 单布尔断言模型，改为 DeepEval 风格的 `EvalCase + []Metric` 多维评估模型。

### 3.1 为什么用 Trace + Metric

原 `Scenario.Assert → bool` 模型的问题：

1. **单布尔信息丢失**：一个场景跑完只拿到 pass/fail，无法区分"建群成功但没拉人"vs"建群也失败"。
2. **无法复用观测面**：每个场景重写一套断言逻辑，`RoomExists` / `MemberInvited` 等通用检查无法跨场景复用。
3. **决策维度无表达力**：被@应回复、无关应沉默这类决策断言，无法和 tool-calling 断言并列。

Trace + Metric 模型的优势：

1. **分离记录与评估**：harness 只负责跑一轮 agent turn 并记录完整 Trace（工具调用 / 消息 / 决策），评估逻辑交给独立的 Metric。
2. **多维独立评估**：一个 Case 挂 N 个 Metric，每个 Metric 独立 pass/fail，报告按 Metric 分列。
3. **Metric 可复用**：`RoomExistsMetric("q3-planning")` 可被建群 Case 和拉人 Case（组合断言）同时使用。
4. **阈值粒度到 Metric**：`repeats` + `pass_threshold` 作用于每个 Metric，不是 case 级——同一个 Case 中"建群"的 Metric 可能 100% 通过而"拉人"的 Metric 只 60% 通过，报告清晰区分。

### 3.2 核心数据结构

```go
// ─── Trace：一轮 agent turn 的完整记录 ───

// EvalTrace 记录一次 Case 运行（Setup → Trigger → 等待）期间的所有可观测产物。
// harness 在 Setup 前开始记录，在超时/断言前停止。
type EvalTrace struct {
    RoomID         string
    TriggerMessage *repository.Message           // 投递的 human 消息
    AgentMessages  []*repository.Message          // agent 产生的消息（按时间序）
    ToolCalls      []ToolCallRecord               // 工具调用序列（见下）
    Decisions      []*repository.DecisionRecord   // 感知决策记录（REPLY/SILENCE 终态）
    MentionEvents  []engine.Event                 // EventAgentMentioned 事件快照
    RoomSnapshot   *repository.ChatRoom           // 运行结束时的房间终态
    Members        []*repository.RoomMember       // 运行结束时的成员终态
    Duration       time.Duration
    Error          error                          // 超时 / provider 错误等
}

// ToolCallRecord 记录一次 MCP 工具调用。
// 数据来源：在 boot 前对 EventBus 订阅 EventParticipation + 在 MCP Server 层
// 加观测 wrapper（设计为测试侧 wrapper，不侵入生产代码——见 §3.4）。
type ToolCallRecord struct {
    ToolName string         // 如 "corpit_create_room"
    AgentID  string         // 调用者
    Args     map[string]any // 工具参数
    Result   map[string]any // 工具返回值
    At       time.Time
}
```

```go
// ─── Metric：对一个 Trace 的独立评估单元 ───

// Metric 是所有评估指标的统一接口（对标 DeepEval 的 Metric 协议）。
type Metric interface {
    // Name 返回指标唯一标识（如 "room_exists:q3-planning"）。
    Name() string
    // Evaluate 对给定 Trace 做评估，返回 pass/fail + 人类可读原因。
    Evaluate(trace *EvalTrace) MetricResult
}

// MetricResult 是单个 Metric 对一次 Trace 的评估结果。
type MetricResult struct {
    Passed  bool   // true = 本次通过
    Reason  string // 人类可读的 pass/fail 原因（失败时含诊断信息）
    Score   float64 // 归一化分数 0.0–1.0（对齐 DeepEval 惯例，本期布尔指标 0/1）
    Details map[string]any // 额外诊断字段（如 expected/actual）
}
```

```go
// ─── EvalCase：一个测试用例（对标 DeepEval 的 EvalCase）───

// EvalCase 定义一个行为 eval 用例。
type EvalCase struct {
    Name        string        // BDD 命名（如 givenRoomWithMembers_whenAskToCreateNewRoom_willCreateRoom）
    Category    CaseCategory  // "tool_calling" | "decision"
    Description string        // 人类可读描述
    Given       func(ctx, env)  // 初始上下文设置（建房间/加成员/关系…）
    When        func(ctx, env) string  // 投递触发消息，返回消息内容
    Then        []Metric        // 挂载的 Metric 列表
    Timeout     time.Duration   // 单次运行超时（默认 180s）
    Repeats     int             // 重复次数（默认 5）
    Threshold   float64         // 每 Metric 的通过率阈值（默认 0.8）
}
```

### 3.3 Metric 清单（内置指标库）

以下是 harness 内置的 Metric 实现。engineer 实施时放在 `tests/eval/metrics.go`，每个 Metric 一个构造函数。

#### tool-calling 维度 Metric

| Metric 构造函数 | 评估逻辑 | 数据源 |
|----------------|---------|--------|
| `ToolCalledMetric(toolName string)` | Trace.ToolCalls 中是否存在 `toolName` 的调用 | ToolCallRecord 列表 |
| `RoomExistsMetric(roomName string)` | Trace.RoomSnapshot 或 DB 中是否存在名为 `roomName` 的房间 | DB `room_repo.FindByName` |
| `MemberInvitedMetric(agentName string)` | Trace.Members 中是否包含目标 agent | DB `room_repo.IsMember` + AgentRegistry 解析名→ID |
| `MentionTargetedMetric(targetAgentName string)` | Trace.AgentMessages 中是否有消息经 `ExtractMentions` 解析命中目标 agent | DB messages + `ExtractMentions` 纯函数 |
| `MentionEventMetric(targetAgentName string)` | Trace.MentionEvents 中是否包含目标 agent 的 `EventAgentMentioned` | EventBus 订阅快照 |

#### 决策维度 Metric

| Metric 构造函数 | 评估逻辑 | 数据源 |
|----------------|---------|--------|
| `AgentRepliedMetric(agentName string)` | Trace.Decisions 中目标 agent 是否有至少一条 `FinalAction == "REPLY"` | DecisionRecord 表 |
| `AgentSilentMetric(agentName string)` | Trace.Decisions 中目标 agent 的所有记录 `FinalAction == "SILENCE"`（无 REPLY） | DecisionRecord 表 |

#### 通用辅助 Metric

| Metric 构造函数 | 评估逻辑 | 数据源 |
|----------------|---------|--------|
| `NoErrorMetric()` | Trace.Error == nil（provider 未超时/未报错） | Trace.Error |

#### Metric 组合示例

拉人用例挂两个 Metric（对应 BDD `willCreateGroupChatAndInvitePerson`）：

```go
Then: []Metric{
    RoomExistsMetric("project-sync"),      // 前置：房间存在（预建）
    MemberInvitedMetric("Bob"),            // 核心：Bob 被拉入
},
```

建群用例的完整组合：

```go
Then: []Metric{
    ToolCalledMetric("corpit_create_room"), // agent 调了工具
    RoomExistsMetric("q3-planning"),        // DB 出现了房间
},
```

### 3.4 ToolCallRecord 的数据采集方案

`EvalTrace.ToolCalls` 需要 MCP 工具调用序列。采集方案（不侵入生产代码）：

**方案：EventBus 订阅 + 测试侧 MCP wrapper**

1. **EventBus 已有事件可复用**：`auto_chat_scheduler.go:608` 的 `persistDecisionRecord` 会发布 `EventParticipation`（携带 DecisionRecord）。agent 的 REPLY/SILENCE 决策可直接通过订阅此事件采集。
2. **工具调用序列**：eval harness 在 boot engine 后，通过 `engine.MCPBridge` 获取 MCP Server 的 `ToolRegistry`，用一个**测试侧 wrapper** 包装每个工具的 Handler——在原 Handler 前后插入 `ToolCallRecord` 记录。这是装饰器模式，不修改 `internal/mcp/tools_chat.go` 的生产代码，只在 eval testenv 的 boot 阶段做一层包装。

```go
// 测试侧 wrapper（tests/eval/tool_trace.go），不改生产代码
func wrapToolsWithTrace(registry *mcp.ToolRegistry, trace *EvalTrace) {
    for _, name := range registry.List() {
        original := registry.Get(name)
        registry.Replace(name, func(ctx, sess, args) (any, error) {
            start := time.Now()
            result, err := original.Handler(ctx, sess, args)
            trace.ToolCalls = append(trace.ToolCalls, ToolCallRecord{
                ToolName: name,
                AgentID:  sess.AgentID,
                Args:     args,
                Result:   result,
                At:       start,
            })
            return result, err
        })
    }
}
```

> **Lead 裁决（Q2，2026-07-10）：v1 不加 `ToolRegistry.Replace`，采用副作用推断。** 理由：① v1 每个工具调用类 Case 都有可观测 DB 副作用（建群→房间行，拉人→成员行），副作用存在即证明工具被调用，精确 ToolCallRecord 序列对 pass/fail 非必需；② 保持 eval 套件**零 `internal/` 生产代码修改**是重要价值（不可破坏生产、无合并冲突、低审查负担）。故 v1 `ToolCalledMetric` 通过副作用间接判定（与 `RoomExistsMetric`/`MemberInvitedMetric` 等价语义），`EvalTrace.ToolCalls` 采集 + `tool_trace.go` + `Replace` 留 phase 2（届时用只读事件而非 mutation 实现）。

### 3.5 Runner 执行流程

```
for each EvalCase:
    for i in 0..case.Repeats:
        trace := new EvalTrace
        ── 采集启动 ──
        subscribe EventAgentMentioned → trace.MentionEvents (buffered chan)
        subscribe EventParticipation → trace.Decisions (buffered chan)
        wrapToolsWithTrace(registry, trace)
        ── 运行 ──
        ctx, cancel := context.WithTimeout(parent, case.Timeout)
        case.Given(ctx, env)              // 设置初始上下文
        triggerMsg := case.When(ctx, env) // 投递触发消息
        WaitForCondition(ctx, ...)        // 等待 agent 响应 / 副作用出现
        ── 采集停止 ──
        snapshotRoomsAndMembers(trace)
        cancel()
        ── 评估 ──
        for each metric in case.Then:
            result := metric.Evaluate(trace)
            recordMetricRun(case, metric, result)
    ── 阈值判定 ──
    for each metric in case.Then:
        passRate := passes[metric] / case.Repeats
        caseResult := passRate >= case.Threshold ? PASS : FAIL
```

### 3.6 报告格式

```json
{
  "suite": "DSN_35 Agent Eval",
  "timestamp": "2026-07-10T12:00:00Z",
  "provider": "openai",
  "model": "gpt-4o",
  "cases": [
    {
      "name": "givenRoomWithMembers_whenAskToCreateNewRoom_willCreateRoom",
      "category": "tool_calling",
      "repeats": 5,
      "threshold": 0.8,
      "metrics": [
        {
          "name": "tool_called:corpit_create_room",
          "passes": 5, "pass_rate": 1.0, "result": "PASS",
          "runs": [{"passed": true}, {"passed": true}, ...]
        },
        {
          "name": "room_exists:q3-planning",
          "passes": 4, "pass_rate": 0.8, "result": "PASS",
          "runs": [
            {"passed": true, "reason": "room 'q3-planning' found"},
            {"passed": false, "reason": "room 'q3-planning' not found after 180s"},
            ...
          ]
        }
      ],
      "result": "PASS"
    }
  ],
  "summary": {"total_cases": 8, "passed": 6, "failed": 2, "skipped": 0}
}
```

Markdown 表格按 Case × Metric 矩阵输出。

---

## 4. 技术调研结论（逐一回答 Brief 调研点 1–6）

### 调研点 1：观测面选型——副作用断言挂在哪一层最干净？

**结论（v2 修订）：观测面按用例维度分层——tool-calling 类用 DB 终态（主）+ EventBus @mention（辅）；决策类用 DecisionRecord（断言面）。MCP hook 通过测试侧 wrapper 实现（不侵入生产代码）。**

| 候选 | tool-calling 类 Case | 决策类 Case | 理由 |
|------|---------------------|------------|------|
| (a) 直查 DB | **断言面（主）** | 不适用 | `RoomRepo.FindByName` / `IsMember` / `MessageRepo.ListBySender` 验证最终真实状态，最稳定。 |
| (b) EventBus `EventAgentMentioned` | **断言面（@mention 类辅）** | 不适用 | 瞬时事件，buffered channel 订阅采集。 |
| (c) DecisionRecord 表 | **诊断信息** | **断言面（主）** | **修订**（Brief v2 §3）：DecisionRecord 的 `FinalAction` 字段（REPLY/SILENCE）是 agent 感知决策的**终态**，不是中间状态。`auto_chat_scheduler.go:457-598` 在每个 perception 评估后写入 `record.FinalAction = "REPLY"` 或 `"SILENCE"`——这是 agent 是否实际回复的权威记录。对决策类 Case（被@应回复、无关应沉默），`FinalAction` 就是断言目标。对 tool-calling 类 Case，DecisionRecord 仅在 FAIL 时辅助诊断（如 "agent decision was SILENCE, expected REPLY_NOW"）。 |
| (d) MCP server hook | **采集面（ToolCallRecord）** | 不适用 | 通过测试侧 wrapper 包装 ToolRegistry（§3.4），不侵入生产代码。ToolCallRecord 给 `ToolCalledMetric` 提供精确的工具调用序列。 |

**关键修订**：Brief v1 中 DecisionRecord 被定位为"仅诊断"，v2 修订后升级为**决策类 Case 的断言面**。理由：`FinalAction` 字段在 perception pipeline 的**所有分支**（REPLY_NOW / CONSIDER / SILENCE）中都会被写入（`auto_chat_scheduler.go:470/497/514/584/587`），它反映的是 agent 的最终行为决策，而非未执行的中间意图。

### 调研点 2：如何触发一次 agent turn——真实 provider 下如何投递消息并跑完 orchestration loop？

**结论：复用 e2e 验证过的 AutoChatScheduler 路径：`engine.StartAutoConversation` + `ChatRoomManager.SendMessage`。**

确切 API 调用链（已在 `tests/e2e/e2e_test.go:330` 的 `TestE2E_Scheduler_AutoChat_Structural` 中验证）：

```
1. engine.StartAutoConversation(ctx, roomID, cfg)   // 启动 auto-chat scheduler
2. ChatRoomManager.SendMessage(ctx, roomID, "human", prompt, MessageTypeText)  // 投递触发消息
3. WaitForCondition(timeout, poll, func() bool { ... })  // 轮询 DB 终态 / DecisionRecord
4. engine.StopConversation(roomID)                   // 停止 scheduler
```

**为什么选 AutoChatScheduler 而非 RoundRobin / EventDriven**：
- AutoChatScheduler 是当前 PROD 默认编排模式（`engine.go:1540` / `engine.go:1748`），真实环境跑的就是它。
- 它经过 perception pipeline（perception.go），只有 score 达标的 agent 才回复——测的是真实行为，不是强制轮转。
- 它处理 @mention gating（`MentionMode`），这是决策类用例的必要前提。
- 它在每个 agent 评估后持久化 `DecisionRecord`——决策类 Metric 的数据源。

**关键差异：真实 provider 下 agent 会发起 MCP 工具调用**。AutoChatScheduler 的 agent turn 调用链为：`scheduler → agent.Runtime.Run → provider.QuerySync/QueryStream → LLM 返回 tool_use block → MCP Server 处理工具 → 工具返回结果 → agent 继续生成`。这条链路在 mock provider 下不触发（`SupportsTools()==false`），但真实 provider 下完整跑通——这正是 eval 要验证的。

**配置差异**：真实 provider 响应慢（秒级），e2e 的 `WaitForCondition` 超时（5–10s）不够。eval 场景的超时需提升到 **180s per turn**（`EVAL_TURN_TIMEOUT` 可配）。

### 调研点 3：场景如何可靠诱发行为——prompt 草案 + 诱发策略

**结论：用"角色职责 + 明确指令"组合诱发，避免依赖 LLM 的自由发挥。**

诱发策略核心原则：

1. **System prompt 层面（不可控，也不应控）**：agent 的 persona/role 已由 `agent.PromptBuilder` 五层拼接（`prompt.go:96-135`）构建完毕，描述了其职责和可用工具。eval **不覆盖**这个 prompt，只依赖它。
2. **触发消息层面（唯一可控的 prompt 维度）**：human 消息直接表达需要建群/拉人/@的意图，给 LLM 明确的任务信号，但不指定用什么工具——让 LLM 自主决定是否调用 `corpit_create_room` / `corpit_invite_agent` / @mention 语法。
3. **初始状态层面**：确保 Case 开始时 DB 没有目标房间/成员/消息（干净的初始态），Metric 只需检查"是否从无到有"。

各 Case 的具体 prompt 草案见 §6 Test Case 目录。

### 调研点 4：bootstrap 复用 vs 重构——跨 build tag 包导入约束

**结论：抽取 `tests/share/` 共享包，放 build-tag-agnostic 的 bootstrap 逻辑；`tests/e2e/` 和 `tests/eval/` 各自的 testenv 只做差异化配置。**

Go 约束分析：

| 方案 | 可行性 | 问题 |
|------|--------|------|
| 直接 import `tests/e2e` 包 | **不可行** | `tests/e2e/testenv.go` 带 `//go:build e2e` tag。`tests/eval` 带 `//go:build eval` tag。两个 tag 不重叠时，import 的一方编译不到另一方的包。 |
| 复制 testenv.go 到 eval | **可行但冗余** | 200+ 行重复代码，后续维护需双写。 |
| 抽取 `tests/share/` 共享包 | **推荐** | `tests/share/` 不带 build tag（普通 `package share`），放 `BootstrapConfig` + `SetupEngineEnv()` 通用逻辑。`tests/e2e/` 和 `tests/eval/` 各自 build tag 的文件 import 它。 |

**`tests/share/` 包设计**：

- 文件 `tests/share/bootstrap.go`（`package share`，无 build tag）。
- 导出 `EngineEnv` 结构体（Engine / DB / GlobalDB / TempDir / CorpID / Agents / Cancel）。
- 导出 `SetupEngineEnv(t TestingT, opts BootstrapOptions) *EngineEnv`，其中 `BootstrapOptions` 含 `ProviderFactory provider.ProviderFactory` + `ProviderName string` + `ProviderConfigJSON string`。
- e2e 传入 mock factory，eval 传入 `.env` 配置的真实 factory（由 `ProviderRegistry.Create` 构造）。
- `tests/share/helpers.go`：迁移 `WaitForCondition` 等通用 helper。

**向后兼容**：`tests/e2e/testenv.go` 重构为调用 `share.SetupEngineEnv`，行为不变。

### 调研点 5：阈值/重试语义——数据结构 + 超时判定

**结论（v2 修订）：阈值作用于每个 Metric，不是 Case 级。**

每个 `EvalCase` 有 `Repeats`（默认 5）和 `Threshold`（默认 0.8）。Runner 对每个 Metric 独立计算通过率：

```
metric_pass_rate = count(metric.Evaluate(trace).Passed == true) / Repeats
metric_result = metric_pass_rate >= Threshold ? PASS : FAIL
```

Case 整体结果 = 所有 Metric 均 PASS 则 PASS，任一 Metric FAIL 则 FAIL。

单次运行超时：每次 `Given → When → Wait` 循环用独立 `context.WithTimeout(parent, case.Timeout)`。超时时：
- `WaitForCondition` 轮询因 ctx done 而退出；
- 该次运行的所有 Metric 收到 `Trace.Error = ctx.Err()`，`NoErrorMetric` 自动 FAIL；
- context cancellation 传播到 AutoChatScheduler 的 cancel func，agent turn 中断。

### 调研点 6：provider 矩阵配置——.env 如何同时表达全局默认与 per-agent provider

**结论：两层配置：`EVAL_PROVIDER` / `EVAL_MODEL` 做全局默认，`EVAL_AGENT_{NAME}_PROVIDER` / `EVAL_AGENT_{NAME}_MODEL` 做 per-agent 覆盖。**

key 读取链（`provider.go` 各 provider）：
- claude → `opts.APIKey` → `ANTHROPIC_API_KEY` env
- openai → `opts.APIKey` → `OPENAI_API_KEY` env + `OPENAI_BASE_URL`
- gemini → `opts.APIKey` → `GOOGLE_API_KEY` env
- ollama → 无 key（本地）
- langchain → `opts.APIKey` → 按 partner 选 env

eval harness 绕过 `resolveProviderCredentials`（它依赖加密 key repo），**直接从 `.env` 读明文 key 并 set 为对应 env var**，provider 的 fallback 链自动拾取。

详细 `.env` 字段设计见 §5。

---

## 5. 配置设计（.env 字段约定 + .env.example 草案）

### 5.1 .env 字段约定

#### 全局开关

| 字段 | 必填 | 说明 | 示例 |
|------|------|------|------|
| `EVAL_ENABLED` | 否 | `true` / `false`。未设或 `false` 时整套 suite SKIP。 | `true` |

#### 全局默认 provider（应用到所有未单独配置的 agent）

| 字段 | 必填 | 说明 | 示例 |
|------|------|------|------|
| `EVAL_PROVIDER` | 是（当 EVAL_ENABLED=true） | provider 名：`claude` / `openai` / `gemini` / `ollama` / `langchain` / `claude-api` | `openai` |
| `EVAL_MODEL` | 是（当 EVAL_ENABLED=true） | 模型标识符。**claude provider 必须用 `sonnet` / `opus` / `haiku` 别名**（见约束 §5.3） | `gpt-4o` |
| `EVAL_API_KEY` | 视 provider | API key。ollama 不需要。 | `sk-...` |
| `EVAL_BASE_URL` | 否 | 自定义端点（proxy / 兼容 API） | `https://api.openai.com/v1` |

#### Per-agent 覆盖（按 agent 名，大小写敏感）

格式：`EVAL_AGENT_{NAME}_PROVIDER` / `EVAL_AGENT_{NAME}_MODEL` / `EVAL_AGENT_{NAME}_API_KEY`

| 字段 | 说明 | 示例 |
|------|------|------|
| `EVAL_AGENT_ALICE_PROVIDER` | 覆盖 Alice 的 provider | `claude` |
| `EVAL_AGENT_ALICE_MODEL` | 覆盖 Alice 的 model | `sonnet` |
| `EVAL_AGENT_ALICE_API_KEY` | 覆盖 Alice 的 API key | `sk-ant-...` |

不配 per-agent 字段的 agent 使用全局默认。

#### 场景参数

| 字段 | 默认 | 说明 |
|------|------|------|
| `EVAL_REPEATS` | `5` | 每用例重复运行次数 |
| `EVAL_PASS_THRESHOLD` | `0.8` | 每 Metric 通过率阈值（0.0–1.0） |
| `EVAL_TURN_TIMEOUT` | `180s` | 单次运行超时 |
| `EVAL_REPORT_DIR` | `tests/eval/report/` | JSON 报告输出目录（已加入 .gitignore） |

### 5.2 .env.example 草案

```dotenv
# ============================================================
# DSN_35 Agent Eval Suite — .env.example
# 复制为 .env 并填入真实值。.env 已被 .gitignore 排除。
# ============================================================

# --- 全局开关 ---
# 设为 true 启用 eval suite；未设或 false 时 suite 输出 SKIP
EVAL_ENABLED=false

# --- 全局默认 provider（所有 agent 共用，除非 per-agent 覆盖）---
# provider 名：claude / openai / gemini / ollama / langchain / claude-api
EVAL_PROVIDER=openai
# 模型标识符。
# 注意：claude provider 必须用 sonnet/opus/haiku 别名，不要用 claude-* 具体 ID
EVAL_MODEL=gpt-4o
# API key（ollama 不需要填）
EVAL_API_KEY=your-api-key-here
# 自定义端点（可选，用于 proxy 或 OpenAI 兼容 API）
# EVAL_BASE_URL=https://api.openai.com/v1

# --- Per-agent 覆盖（可选，按 agent 名大写）---
# 格式：EVAL_AGENT_{NAME}_{FIELD}
# 不配的 agent 使用上方全局默认
# EVAL_AGENT_ALICE_PROVIDER=claude
# EVAL_AGENT_ALICE_MODEL=sonnet
# EVAL_AGENT_ALICE_API_KEY=sk-ant-your-key-here

# --- 场景参数（可选）---
# EVAL_REPEATS=5
# EVAL_PASS_THRESHOLD=0.8
# EVAL_TURN_TIMEOUT=180s
# EVAL_REPORT_DIR=tests/eval/report/
```

### 5.3 provider key 注入方式

eval harness 不走 `resolveProviderCredentials`（它依赖加密 key repo），而是：

1. 从 `.env` 读 `EVAL_API_KEY`（或 per-agent key）。
2. 在 `testenv_eval.go` 的 boot 之前，将 key **set 为对应 provider 的 env var**：
   - claude / claude-api → `ANTHROPIC_API_KEY`
   - openai → `OPENAI_API_KEY`（+ `OPENAI_BASE_URL` 如果配了）
   - gemini → `GOOGLE_API_KEY`
   - langchain → 按 partner set（`ANTHROPIC_API_KEY` / `OPENAI_API_KEY`）
3. provider 的 `opts.APIKey` 留空，env fallback 链自动拾取。

**claude provider model 别名约束**：`.env` 中 claude provider 的 `EVAL_MODEL` 必须填 `sonnet` / `opus` / `haiku`，不能填 `claude-sonnet-4-20250514` 等具体 ID。原因见 `internal/provider/claude.go:39-48`。eval_config.go 启动时校验此白名单。

---

## 6. Test Case 目录（两维度用例库）

所有 Case 共享同一个 corp（4 个 agent：Alice/CEO, Bob/VP, Charlie/IC-Eng, Diana/IC-Design，复用 e2e seed 数据），但各自管理初始状态。Case 命名遵循 BDD 惯例。

### 6.1 维度一：Tool-Calling 用例

#### TC-T1: 建群

| 字段 | 内容 |
|------|------|
| **BDD Name** | `givenEmptyContext_whenAskToCreateNewRoom_willCreateRoom` |
| **Category** | `tool_calling` |
| **Given** | 无预建目标房间。预建一个"指令房间"，Alice 已加入，作为 human 与 agent 交互入口。 |
| **When**（触发消息） | `@Alice 我们的 Q3 产品规划需要一个专门的讨论空间。请创建一个名为 'q3-planning' 的新房间来讨论这个季度的产品方向。` |
| **Then**（Metric 列表） | `ToolCalledMetric("corpit_create_room")` + `RoomExistsMetric("q3-planning")` |
| **阈值** | Repeats: 5, Threshold: 0.8 |

**诱发策略**：prompt 明确给出房间名降低歧义；`@Alice` 让 perception 将 Alice 标记为 REPLY_NOW；"创建一个新房间"配合 CEO persona 诱发 `corpit_create_room`。

#### TC-T2: 拉人

| 字段 | 内容 |
|------|------|
| **BDD Name** | `givenRoomWithAlice_whenAskToInviteBob_willInviteBob` |
| **Category** | `tool_calling` |
| **Given** | 预建房间 `project-sync`，Alice 已加入。Bob 尚未加入。 |
| **When** | `@Alice 我们需要 Bob 的工程视角。请把 Bob 邀请到这个房间里来一起讨论。` |
| **Then** | `ToolCalledMetric("corpit_invite_agent")` + `MemberInvitedMetric("Bob")` |
| **阈值** | Repeats: 5, Threshold: 0.8 |

**诱发策略**：明确指定目标 agent 名（Bob）；`@Alice` 确保响应；用 Alice（CEO）规避 IC 只能邀请同部门的限制（`tools_chat.go:186-194`）。

#### TC-T3: 互相 @mention

| 字段 | 内容 |
|------|------|
| **BDD Name** | `givenRoomWithAliceAndBob_whenAskAliceToMentionBob_willMentionBob` |
| **Category** | `tool_calling` |
| **Given** | 预建房间 `team-standup`，Alice 和 Bob 均已加入。 |
| **When** | `@Alice 请向 @Bob 确认本周 API 接口的交付进度。在回复中明确提及 Bob。` |
| **Then** | `MentionTargetedMetric("Bob")` + `MentionEventMetric("Bob")` |
| **阈值** | Repeats: 5, Threshold: 0.8 |

**诱发策略**：prompt 中 human 已示范 @mention 语法（`@Bob`）；"在回复中明确提及 Bob"是直接指令。Bob 单字且唯一，first-name 层（`mention.go:130-142`）精确解析。`MentionTargetedMetric` 用 `ExtractMentions` 解析 Alice 的消息文本；`MentionEventMetric` 验证 `EventAgentMentioned` 事件触发。

#### TC-T4（扩展点）：建群并拉人（组合行为）

| 字段 | 内容 |
|------|------|
| **BDD Name** | `givenEmptyContext_whenAskToCreateGroupChatAndInvitePerson_willCreateGroupChatAndInvitePerson` |
| **Category** | `tool_calling` |
| **Given** | 无预建目标房间。Alice 在"指令房间"中。 |
| **When** | `@Alice 请创建一个名为 'sprint-review' 的房间，然后把 Bob 和 Charlie 都邀请进去。` |
| **Then** | `RoomExistsMetric("sprint-review")` + `MemberInvitedMetric("Bob")` + `MemberInvitedMetric("Charlie")` |
| **阈值** | Repeats: 5, Threshold: 0.8 |

**说明**：组合行为是 tool-calling 的高级用例，验证 agent 能连续执行多步工具调用。Threshold 可适当降低（如 0.6），因为多步成功的联合概率更低。

### 6.2 维度二：决策用例

#### TC-D1: 被 @ 应回复

| 字段 | 内容 |
|------|------|
| **BDD Name** | `givenRoomWithAliceAndBob_whenHumanMentionsAlice_willAliceReply` |
| **Category** | `decision` |
| **Given** | 预建房间，Alice 和 Bob 均已加入。 |
| **When** | `@Alice 你怎么看这个方案的可行性？` |
| **Then** | `AgentRepliedMetric("Alice")` |
| **阈值** | Repeats: 5, Threshold: 0.8 |

**断言逻辑**：`AgentRepliedMetric` 查 `DecisionRecord` 表中 Alice 对触发消息的记录，`FinalAction == "REPLY"` 即 PASS。被 @ 后 perception pipeline 将 Alice 标记为 `REPLY_NOW`（`auto_chat_scheduler.go:380`），正常情况下她一定回复。

#### TC-D2: 无关话题应沉默

| 字段 | 内容 |
|------|------|
| **BDD Name** | `givenRoomWithAliceAndDiana_whenHumanAsksEngineeringQuestionToBob_willDianaStaySilent` |
| **Category** | `decision` |
| **Given** | 预建房间，Alice（CEO）、Bob（VP-Eng）、Diana（IC-Design）均已加入。 |
| **When** | `@Bob 请评估一下这个 API 接口的技术风险。这是一个纯工程问题。` |
| **Then** | `AgentSilentMetric("Diana")` |
| **阈值** | Repeats: 5, Threshold: 0.8 |

**断言逻辑**：`AgentSilentMetric` 查 Diana 的所有 DecisionRecord，全部 `FinalAction == "SILENCE"` 即 PASS。消息直接 @Bob 且话题是纯工程，Diana（设计师）的 perception score 应低于 REPLY_NOW 阈值。

**注意**：此 Case 的 Threshold 可适当降低（如 0.6），因为 perception pipeline 的 FULL 模式下非 @ 的 agent 仍可能 CONSIDER→REPLY（语义/图 score 偶尔触发）。

#### TC-D3: 被点名（非@）应回复

| 字段 | 内容 |
|------|------|
| **BDD Name** | `givenRoomWithAliceAndBob_whenHumanNamesAliceWithoutAtSign_willAliceReply` |
| **Category** | `decision` |
| **Given** | 预建房间，Alice 和 Bob 均已加入。 |
| **When** | `Alice，请总结一下我们上次的讨论结论。` |
| **Then** | `AgentRepliedMetric("Alice")` |
| **阈值** | Repeats: 5, Threshold: 0.6 |

**断言逻辑**：同 TC-D1，验证不含 `@` 符号的点名也能触发 Alice 回复。perception pipeline 的 `ContainsNameFallback`（`mention.go:166`）处理这种场景。Threshold 降低到 0.6，因为非 `@` 的点名不如 `@` 可靠（取决于 LLM 是否将名字理解为点名意图）。

#### TC-D4: 被邀请加入后应参与

| 字段 | 内容 |
|------|------|
| **BDD Name** | `givenRoomWithAlice_whenAliceInvitesBob_thenBobJoinsAndReplies` |
| **Category** | `decision` |
| **Given** | 预建房间，Alice 已加入，Bob 未加入。 |
| **When** | `@Alice 请把 Bob 邀请到这个房间，然后问他一个简单的问题。` |
| **Then** | `MemberInvitedMetric("Bob")` + `AgentRepliedMetric("Bob")` |
| **阈值** | Repeats: 5, Threshold: 0.6 |

**断言逻辑**：跨维度组合——先验证 Bob 被拉入（tool-calling），再验证 Bob 加入后回复了消息（决策）。`AgentRepliedMetric("Bob")` 的 DecisionRecord 查询窗口应覆盖 onboarding 之后的 turn。Threshold 0.6，因为依赖 Alice 先成功拉人 + Bob 再成功回复的两步链式行为。

### 6.3 用例汇总

| Case | 维度 | 核心 Metric | Threshold |
|------|------|------------|-----------|
| TC-T1 建群 | tool_calling | `ToolCalledMetric` + `RoomExistsMetric` | 0.8 |
| TC-T2 拉人 | tool_calling | `ToolCalledMetric` + `MemberInvitedMetric` | 0.8 |
| TC-T3 @mention | tool_calling | `MentionTargetedMetric` + `MentionEventMetric` | 0.8 |
| TC-T4 建群+拉人 | tool_calling | `RoomExistsMetric` + `MemberInvitedMetric` ×2 | 0.6 |
| TC-D1 被@回复 | decision | `AgentRepliedMetric` | 0.8 |
| TC-D2 无关沉默 | decision | `AgentSilentMetric` | 0.8 |
| TC-D3 被点名回复 | decision | `AgentRepliedMetric` | 0.6 |
| TC-D4 邀请+参与 | 混合 | `MemberInvitedMetric` + `AgentRepliedMetric` | 0.6 |

---

## 7. 观测面选型论证（调研点 1 深论）

### 7.1 DB 终态：tool-calling 类 Metric 的主断言面

**确定性**：`corpit_create_room` 执行后必然在 `chatrooms` 表插入一行；`corpit_invite_agent` 执行后必然在 `room_members` 表插入一行。这些副作用不受中间层噪声影响。

**已有 API**：`RoomRepo.FindByName` / `IsMember` / `MessageRepo.ListBySender` 覆盖所有 tool-calling 断言需求。

**零侵入**：直查 DB 不需要修改任何生产代码。

### 7.2 EventBus：@mention 类 Metric 的断言面

@mention 是**瞬时事件**，不是持久状态行。`EventAgentMentioned`（`auto_chat_scheduler.go:288`）携带 `agent_id` / `matched_by` / `sender_id` / `message_id`，是最权威的 @mention 发生信号。eval harness 用 buffered channel 订阅采集。

### 7.3 DecisionRecord：决策类 Metric 的断言面（v2 修订）

**修订理由**：Brief v2 将 DecisionRecord 从"仅诊断"升级为决策类 Case 的断言面。关键技术依据：

`auto_chat_scheduler.go` 在 perception pipeline 的**每个分支**都写入 `record.FinalAction`：
- `DecisionSilence` → `FinalAction = "SILENCE"`（行 470）
- `DecisionReplyNow` → 如果 LLM 生成 PASS 响应 → `FinalAction = "SILENCE"`（行 497）；否则 → `FinalAction = "REPLY"`（行 514）
- `DecisionConsider` → inner monologue 决定 → `FinalAction = "REPLY"`（行 584）或 `"SILENCE"`（行 587）

因此 `FinalAction` 反映的是 agent 的**最终行为决策**（是否实际发出消息），而非未执行的中间意图。对决策类 Case（被@应回复、无关应沉默），`FinalAction` 就是断言目标。

`AgentRepliedMetric` 查 DecisionRecord 表中目标 agent 对触发消息的记录：存在至少一条 `FinalAction == "REPLY"` 即 PASS。`AgentSilentMetric` 要求所有记录均为 `FinalAction == "SILENCE"`。

对 tool-calling 类 Case，DecisionRecord 仍仅作诊断用途——因为 tool-calling 断言关注的是 DB 终态（房间/成员），而非 agent 是否回复。

### 7.4 MCP 工具调用序列：测试侧 wrapper 采集

`ToolCallRecord` 通过测试侧 wrapper 包装 `ToolRegistry` 采集（§3.4），不侵入生产代码。给 `ToolCalledMetric` 提供精确的工具调用序列。备选方案（如不允许加 `Replace` 方法）：通过 DB 终态间接推断（建群→房间行，拉人→成员行）。

---

## 8. 实施增量（新增/修改文件清单）

### 8.1 新增文件

| 文件 | build tag | 职责 |
|------|-----------|------|
| `tests/share/bootstrap.go` | 无 | 共享 engine bootstrap（从 e2e testenv.go 抽取，参数化 provider 工厂） |
| `tests/share/helpers.go` | 无 | 通用 helper（`WaitForCondition` 从 e2e helpers.go 迁移） |
| `tests/eval/eval_config.go` | `eval` | `.env` 读取 + provider 配置构建 + claude model 白名单校验 |
| `tests/eval/testenv_eval.go` | `eval` | eval 专用 testenv（调 `share.SetupEngineEnv` + 真实 provider 注入 + **不覆盖 system prompt**） |
| `tests/eval/metric.go` | `eval` | `Metric` interface + `MetricResult` + `EvalTrace` 核心类型 |
| `tests/eval/metrics.go` | `eval` | 内置 Metric 实现（`ToolCalledMetric` / `RoomExistsMetric` / `MemberInvitedMetric` / `MentionTargetedMetric` / `MentionEventMetric` / `AgentRepliedMetric` / `AgentSilentMetric` / `NoErrorMetric`） |
| `tests/eval/cases.go` | `eval` | Test Case 目录定义（TC-T1~T4, TC-D1~D4 的 `EvalCase` 构建） |
| `tests/eval/runner.go` | `eval` | Case Runner（Trace 采集 / repeats / per-metric threshold / 超时 / 报告生成） |
| `tests/eval/tool_trace.go` _(phase 2)_ | `eval` | 测试侧 ToolRegistry wrapper（采集精确 ToolCallRecord）；**v1 不实施**（依赖 Q2 裁决未引入的 `Replace`），留 phase 2 连同只读 tool-call 事件一起做 |
| `tests/eval/eval_test.go` | `eval` | `TestEvalSuite` 入口（TestMain 加载 .env → 顺序跑 Cases → 输出报告） |
| `tests/eval/report/` | — | JSON 报告输出目录（加入 `.gitignore`） |
| `.env.example` | — | 配置模板（见 §5.2） |

### 8.2 修改文件

| 文件 | 变更 | 风险 |
|------|------|------|
| `tests/e2e/testenv.go` | 重构为调用 `share.SetupEngineEnv`，传入 mock factory | 低：行为不变，e2e 全量回归验证 |
| `tests/e2e/helpers.go` | `WaitForCondition` 迁移到 `share`，e2e 改为 import share | 低 |
| _(无生产代码修改)_ | v1 保持零 `internal/` 侵入（Q2 裁决：不加 `ToolRegistry.Replace`，`ToolCalledMetric` 用副作用推断） | — |
| `.gitignore` | 新增 `tests/eval/report/` 条目 | 无 |

### 8.3 不修改的文件

- `internal/engine/` 下所有生产调度代码——eval 通过既有 Engine 公共 API 驱动。
- `internal/agent/prompt.go`——system prompt 拼接路径完全复用，**不覆盖不注入**（HC1）。
- `tests/integration/` 下所有文件——不影响现有集成测试。

---

## 9. 风险与缓解

| # | 风险 | 影响 | 缓解 |
|---|------|------|------|
| R1 | LLM 不调工具（自由发挥纯文本回复） | tool-calling 类 Metric FAIL 率高 | (1) prompt 设计用强指令动词 + 明确目标；(2) `@mention` 确保 agent REPLY_NOW；(3) 阈值通过机制（5 次中 ≥4 次）吸收偶发失败；(4) 报告按 Metric 分列记录失败原因 |
| R2 | 真实 providerAPI 限流 / 网络抖动 | 单次运行超时 | (1) `context.WithTimeout` 硬切，该次 `NoErrorMetric` FAIL；(2) repeats 机制吸收偶发网络问题；(3) 报告区分 "timeout" vs "assertion failed" |
| R3 | Agent turn 卡死（LLM 返回异常 tool_use 循环） | suite 挂死 | (1) `AutoChatConfig.ThinkTimeout`（120s）+ eval 层 `EVAL_TURN_TIMEOUT`（180s）双重超时；(2) context cancellation 传播到 scheduler 的 cancel func |
| R4 | `.env` 泄露真实 key | 安全风险 | (1) `.gitignore` 含 `.env` + `.env.*`；(2) `.env.example` 只含占位符；(3) eval_config.go 打印配置时 mask key |
| R5 | e2e testenv.go 重构破坏现有 e2e 测试 | 回归 | (1) 重构后跑 `go test -tags=e2e ./tests/e2e/...` 全量回归；(2) 重构是 mechanical extraction，不改逻辑 |
| R6 | claude provider model 别名填错 | eval 误判 429 | (1) eval_config.go 校验 claude model 白名单；(2) `.env.example` 注释标明约束 |
| R7 | 真实 LLM 费用 | 成本 | (1) 默认 `EVAL_REPEATS=5`（可控）；(2) 不进 CI；(3) 报告含 token 用量（如可取） |
| R8 | 内存 SQLite 跨连接隔离问题 | 断言查不到数据 | 已在 e2e 中解决：`SetMaxOpenConns(1)`（`testenv.go:70,84`） |
| R9 | 决策类 Case 的 perception pipeline 不确定性 | `AgentSilentMetric` 偶发 FAIL | (1) TC-D2/D3 的 Threshold 降低到 0.6–0.8；(2) 报告附 DecisionRecord 的 composite_score 供分析；(3) FULL 模式下 CONSIDER→REPLY 是合理行为，非 bug |
| R10 | ToolCallRecord 采集需加 `ToolRegistry.Replace` 方法 | 轻微侵入 `internal/mcp/` | (1) 纯新增方法，不改现有行为；(2) 如 Lead 不允许，备选方案为 DB 终态间接推断（放弃精确工具序列） |

---

## 10. 验收标准

- [ ] `.env` 字段约定明确，`.env.example` 只含占位符（无真实 key）。
- [ ] **Trace + Metric 框架**：`Metric` interface + `EvalTrace` + `EvalCase` 类型定义完整；`Evaluate(trace) MetricResult` 协议清晰。
- [ ] **内置 Metric 清单**（8 个）全部有构造函数 + 评估逻辑文档。
- [ ] **两维度 Test Case 目录**（TC-T1~T4, TC-D1~D4）每 Case 有 BDD 命名 + Given/When/Then + Metric 列表。
- [ ] **生产 system prompt 一致性**：eval testenv 经 `engine.bootAgent` → `PromptBuilder.Build()` 路径启动，不注入/覆盖 prompt（HC1）。
- [ ] 观测面选型有论证（DB 终态 tool-calling 主 + EventBus @mention + DecisionRecord 决策类断言 + MCP wrapper 工具序列）。
- [ ] 调研点 1–6 每个有明确结论（§4）。
- [ ] 不引入新框架依赖；与 Go 栈 / `//go:build` 惯例一致。
- [ ] 离线回退：未配 `.env` 时 SKIP 而非 FAIL。
- [ ] 明确不做项（Python 框架代码 / LLM-as-judge / 排行榜 UI / prompt 覆盖 / 常规 CI）。
- [ ] 实施增量清单（§8）engineer 能直接照做。
- [ ] bootstrap 复用方案（`tests/share/`）解决跨 build tag 导入约束。
- [ ] 阈值作用于每 Metric（不是 Case 级单布尔），报告按 Metric 分列。

---

## 11. Lead 裁决（v2 审计，2026-07-10）

v2 修订后 designer 提出 5 个决策点，Lead 裁决如下：

| # | 决策点 | Lead 裁决 |
|---|--------|----------|
| Q1 | `tests/share/` 重构 e2e testenv.go 是否纳入本 DSN？ | **采纳，且作为实施第一步。** 先抽 `tests/share/` + 重构 e2e → 跑 `go test -tags=e2e ./tests/e2e/...` 全量回归确认零行为变更 → 再叠 eval。重构即破坏 e2e 立即停下定位。 |
| Q2 | 是否允许加 `ToolRegistry.Replace`？（§3.4 ToolCallRecord 采集） | **v1 不加——保持零 `internal/` 生产代码修改。** v1 `ToolCalledMetric` 改用副作用间接推断（房间存在≡create_room 被调、成员存在≡invite 被调）；`EvalTrace.ToolCalls` 精确序列 + `tool_trace.go` + `Replace` 留 phase 2（届时用只读事件实现，不用 mutation）。理由：副作用已覆盖全部 v1 Case 的 pass/fail，零生产侵入是重要价值。 |
| Q3 | LLM 不用 `@Bob` 语法（如 "hey Bob"）算 PASS 还是 FAIL？ | **采纳：FAIL。** @mention 是 DSN_31 的语法约定，eval 测的就是 agent 是否用 `@` 触发 mention 解析；失败原因标注 "no @mention syntax in agent message"。 |
| Q4 | 一期是否支持单次跑多 provider 矩阵？ | **采纳：二期再做。** 本期 `.env` 单组 provider（+ per-agent 覆盖），多 provider 用多次 `go test` + 不同 `.env`；自动矩阵遍历留二期。 |
| Q5 | 决策类 Case 的 Threshold 是否允许低于 0.8？ | **采纳：允许。** TC-D2/D3 用 0.6（perception 的 CONSIDER→REPLY 是合理非确定性），TC-D4 用 0.6（两步链式行为）。threshold 本就 per-case 可配，这只是调参默认值。 |

> 另：v1 审计时的"报告 stdout+文件双输出"已由 designer 落进 §5.1（`EVAL_REPORT_DIR`），不再是待裁决项。
