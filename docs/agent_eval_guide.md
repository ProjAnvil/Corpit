# Corpit Agent Eval 实践指南：如何对大模型做行为评估

> 这份文档记录 Corpit 项目在 DSN_35 / DSN_36 中落地的一套 Agent 行为 Eval 套件——一套"简版 DeepEval"，用真实 LLM 跑真实 agent turn，评估 tool-calling、感知决策、上下文压缩、记忆注入四类行为。文档从背景动机、设计理念、架构流程、踩坑历程到最终成果，完整呈现"如何对非确定性的大模型做可信评估"。
>
> 设计原文见 [DSN_35_agent_eval_suite.md](design/DSN_35_agent_eval_suite.md)，代码在 [tests/eval/](../tests/eval/)。

---

## 1. 背景：为什么需要对大模型做 eval

### 1.1 传统测试测不了"agent 行为"

Corpit 的既有测试分两层：

| 层级 | 能验证什么 | 验证不了什么 |
|------|-----------|-------------|
| **单元测试**（`internal/...`） | 函数级逻辑、数据结构、repo CRUD | agent 在真实 LLM 驱动下的行为 |
| **e2e 测试**（`tests/e2e/`） | 基础设施接线：corp 能启动、agent 能 boot、消息能收发 | agent **会不会**在合适的时机调用正确的工具、做出正确的决策 |

e2e 测试用 mock provider，验证的是"管道通不通"，而非"agent 聪不聪明"。一个 `@Alice 帮我建个群` 的请求，e2e 只能确认消息送达 scheduler，**无法确认 Alice 真的调用了 `corpit_create_room` 工具**——因为这取决于真实 LLM 的 tool-calling 能力。

### 1.2 LLM 的非确定性是核心难点

大模型的输出是概率性的：同一个 prompt，跑 5 次可能得到 4 种不同行为。这意味着：

- **单次跑通 ≠ 功能正确**：可能只是那一次 LLM 碰巧做对了
- **单次失败 ≠ 有 bug**：可能是 LLM 当次"走神"
- 传统的"断言一次结果"范式失效

业界共识（DeepEval、promptfoo、OpenAI Evals）：对 LLM 驱动的行为，必须用 **多次重复 × 通过率阈值** 的统计判定，而非单次布尔断言。

### 1.3 tool-calling 正确性与感知决策是一等指标

对 agent 系统而言，最容易出问题、最影响用户体验的两个维度：

1. **tool-calling**：agent 是否在该调用工具时调用了正确的工具、传了正确的参数（建群、拉人、@mention）
2. **感知决策**：agent 是否在被 @ 时回复、在无关话题时沉默（避免"话痨 agent"或"耳聋 agent"）

这两个维度只能用真实 LLM 端到端验证，无法用 mock 假装。

### 1.4 为什么自造而不用 Python 框架

DeepEval（Python）是业界主流，但 Corpit 是 Go 项目，引 Python 框架意味着：跨语言桥接、两套依赖管理、CI 复杂度翻倍。而 DeepEval 的核心范式——**EvalCase + Metrics + Trace**——用 Go 实现并不复杂（~3700 行，含测试）。自造一套"简版 DeepEval"既保持技术栈统一，又让我们完全掌控评估逻辑。

---

## 2. 设计理念

### 2.1 核心范式：Trace + Metric（DeepEval 同构）

```mermaid
flowchart LR
    subgraph Case["EvalCase（Given/When/Then）"]
        G["Given: 准备初始上下文"]
        W["When: 投递触发消息"]
        T["Then: 声明一组 Metric"]
    end
    Case -->|跑完一次 turn| Trace["EvalTrace<br/>本次所有可观测事件"]
    Trace --> Eval["每个 Metric.Evaluate(trace)<br/>独立判 pass/fail"]
    Eval --> Report["按 Metric 聚合通过率<br/>>= Threshold → PASS"]
```

每个 Case 挂**一组具名 Metric**（不是单个断言）。阈值（`Threshold`）作用于**每个 Metric 独立**——一个 Case 可以同时验证"agent 回复了"且"回复包含关键词"，两者各自算通过率，各自判 PASS/FAIL。

### 2.2 生产 prompt 硬锁定（HC1，最关键约束）

eval 的可信度取决于"被测 agent 与生产 agent 的行为是否一致"。Corpit 的 agent system prompt 由 `engine.bootAgent` → `PromptBuilder` 五层拼接（corp / colleagues / skills / permissions / role）生成。**eval 必须经这条真实路径**，禁止测试代码注入或覆盖 prompt——否则测的是"被篡改的 agent"，结果无意义。

> 实践上，eval 复用 `tests/e2e/` 的 bootstrap（真实 corp + 4 个真实 boot 的 agent），测试只控制**初始上下文**（建什么房间、注入什么 memory）和**触发消息**，prompt 由生产代码自己拼。

### 2.3 `//go:build eval` 隔离，默认不进 CI

eval 需要真实 LLM API（花钱、耗时、需联网），不能进常规 CI。用 Go build tag 隔离：

- 默认编译/测试**不含** eval 代码
- 显式 `go test -tags=eval` 才触发
- 离线/未配置时 SKIP，不 FAIL

### 2.4 provider 矩阵配置（`.env`）

一套 eval 以 langchain 引擎跑（`EVAL_PROVIDER=langchain`，`EVAL_PARTNER` 选上游 anthropic/openai/ollama/gemini；DSN_46 起直连 provider 退役，旧值自动迁移）。`.env`（gitignored）同时表达"全局默认"和"per-agent 覆盖"：

```bash
EVAL_PROVIDER=langchain          # 全局默认
EVAL_PARTNER=openai
EVAL_MODEL=deepseek-v4-pro
EVAL_API_KEY=sk-...
EVAL_BASE_URL=...

# per-agent 覆盖（可选）
EVAL_AGENT_ALICE_PROVIDER=langchain
EVAL_AGENT_ALICE_PARTNER=anthropic
EVAL_AGENT_ALICE_MODEL=claude-sonnet-4-5
```

### 2.5 断言层零 DB 依赖（DB-agnostic）

所有 Metric 只读 `EvalTrace`（内存结构），**不查数据库**。trace 的字段全部由 EventBus 实时采集填充。这条原则解决了多个时序竞态（见 §4.1）。

---

## 3. 架构与执行流程

### 3.1 整体架构

```mermaid
flowchart TD
   Cfg["EvalConfig<br/>.env 加载 + provider 解析"]
    Env["EvalEnv<br/>真实 engine + 4 agents + EventBus"]
    Cases["10 个 EvalCase<br/>4 个行为维度"]
    Cfg --> Runner
    Env --> Runner["Runner"]
    Cases --> Runner
    Runner --> SR["SuiteReport<br/>JSON + Markdown"]

    subgraph 单Case["runCase（按 Case 循环）"]
        direction TB
        R1["repeat × N"]
        R1 --> RS["runSingleRepeat"]
        RS --> Tr["EvalTrace"]
        Tr --> M["Metrics.Evaluate"]
        M --> CR["CaseReport<br/>per-metric passRate"]
    end
    Runner --> 单Case
```

**报告结构**（[tests/eval/runner.go:27-71](../tests/eval/runner.go#L27)）：

```
SuiteReport
├── Cases[]
│   └── CaseReport
│       ├── Metrics[]
│       │   └── MetricReport（name, passes/total, pass_rate, result）
│       │       └── Runs[]（每次 repeat 的 passed/reason/agent_messages）
│       └── result = 全部 metric PASS 才 PASS
└── Summary（total/passed/failed/skipped）
```

### 3.2 单次 repeat 执行流程

这是 eval 的心脏——一次 repeat 如何从"投递消息"到"采集 trace"：

```mermaid
flowchart TD
    Start([runSingleRepeat]) --> Sub["订阅 EventBus 5 类事件<br/>mention/participation/<br/>room_message/room_created/agent_joined"]
    Sub --> Feature["应用 FeaturesConfig 覆盖<br/>+ 重置 ContextAssembler 缓存"]
    Feature --> Given["Given: 建房间/加成员/注 memory<br/>→ roomID"]
    Given --> Sched["StartAutoConversation<br/>启动真实 scheduler loop"]
    Sched --> When["When: 投递触发消息<br/>(@Alice 帮我建个群)"]
    When --> Wait["waitForAgentActivity<br/>事件驱动 settle"]
    Wait --> Stop["StopConversation"]
    Stop --> Fill["把 EventBus 采集的事件<br/>填入 EvalTrace"]
    Fill --> Done([返回 EvalTrace])
```

> 关键：trace 的每一字段都由 EventBus 回调实时填充（[runner.go:248-319](../tests/eval/runner.go#L248)），而非事后查 DB。这是 §4.1 解决竞态的基础。

### 3.3 settle 判定：settleDelay + 在飞状态双守护

`waitForAgentActivity` 决定"何时认为 agent 做完了、可以停止"。这是 eval 最容易出错的地方——停早了砍掉在飞的 LLM 调用，停晚了浪费时间。判定逻辑：

```mermaid
flowchart TD
    Poll([每 2s 轮询]) --> C1{"已过 minWait<br/>(10s 最小等待)?"}
    C1 -->|否| Wait["继续等待"]
    C1 -->|是| C2{"距上次 agent 活动<br/>> settleDelay (45s)?"}
    C2 -->|否| Wait
    C2 -->|是| C3{"anyAgentInFlight?<br/>(有 agent 在<br/>thinking/speaking/working)?"}
    C3 -->|是| Wait
    C3 -->|否| Settle([settle, 停止 scheduler])
    Wait --> Poll
```

三个条件**全满足**才 settle（[runner.go:479-522](../tests/eval/runner.go#L479)）。其中 `anyAgentInFlight` 是踩坑后加的关键守护——见 §4.2。

### 3.4 Metric 阈值判定

```mermaid
flowchart LR
    Rep["跑 Repeats 次<br/>(默认 5)"] --> Per["每个 Metric 每次 repeat<br/>独立 Evaluate → pass/fail"]
    Per --> Agg["按 Metric 聚合<br/>passRate = passes/total"]
    Agg --> Judge{"passRate >= Threshold?"}
    Judge -->|是| MP["该 Metric PASS"]
    Judge -->|否| MF["该 Metric FAIL"]
    MP --> CP{"所有 Metric PASS?"}
    MF --> CF["Case FAIL"]
    CP -->|是| CPASS["Case PASS"]
    CP -->|否| CF
```

注意阈值作用于**每个 Metric 独立**，不是"所有 repeat 的所有 metric 加总算总通过率"。这允许一个 Case 同时要求"回复率高"（容易）和"回复含特定关键词"（较难），两者门槛独立。

### 3.5 内置 Metric 清单

| 维度 | Metric | 判定方式 |
|------|--------|---------|
| tool-calling | `ToolCalledMetric("corpit_create_room")` | 副作用推断：trace.RoomsCreated 是否非空 |
| tool-calling | `ToolCalledMetric("corpit_invite_agent")` | 副作用推断：trace.MembersJoined 是否非空 |
| tool-calling | `RoomExistsMetric` / `MemberInvitedMetric` | 同上，命名变体 |
| 决策 | `AgentRepliedMetric("Alice")` | trace.AgentMessages 是否有 Alice 的消息 |
| 决策 | `AgentSilentMetric("Diana")` | trace 中 Diana **无**消息 |
| 决策 | `MentionTargetedMetric` / `MentionEventMetric` | trace.MentionEvents 是否命中目标 |
| 记忆 | `ReplyContainsKeyword("Alice","Kafka")` | Alice 回复文本是否含关键词 |
| 通用 | `NoErrorMetric` | trace.Error 是否为 nil |

> **v1 设计取舍**：`ToolCalledMetric` 不精确断言"调用了哪个工具"，而是从**可观测副作用**推断（建群事件、加人事件）。这避免了侵入生产代码加 `ToolRegistry.Replace` 钩子（零 `internal/` 侵入），代价是精度有限——精确 ToolCall 序列留 phase 2。

---

## 4. 实施历程：eval 揭示的真实问题

> 这部分是 eval 实践最有价值的产出：**eval 的核心价值不是"证明功能 work"，而是"揭示隐藏问题"**。下面 5 个问题，前 4 个都是 eval 直接抓出来的——它们在单元测试和 e2e 测试里全部隐形。

### 4.1 snapshot 时序竞态（→ 全面转向 EventBus 采集）

**现象**：TC-T3（@mention 案例）的 `mention_targeted` metric 偶发 FAIL，trace 里 **0 条 agent 消息**；但同一次 run 的 `mention_event` metric PASS——mention 事件被捕获了，消息却"消失"了。

**根因**：初版 trace 用"snapshot"方式采集——run 结束后调 `MessageRepo.GetMessages` 读 DB。但 agent 消息的写入与 `StopConversation` 之间存在竞态：消息可能在 snapshot 调用前一刻才落库，snapshot 错过。事件（EventBus）是实时推送的，所以事件抓到了、消息没抓到。

**解法**：全面 refactor——trace 的所有字段改为 EventBus 回调实时填充（`EventRoomMessage` / `EventParticipation` / `EventRoomCreated` / `EventAgentJoinedRoom`），彻底移除 snapshot 与所有 DB 查询（[runner.go:265-319](../tests/eval/runner.go#L265)）。断言层从此零 DB 依赖。

### 4.2 settleDelay 误杀在飞 LLM（→ anyAgentInFlight 守护）

**现象**：某 provider 的 invite 类案例出现**假 0% 通过率**——5 次 repeat 全 FAIL，但人工查 log 发现 agent 其实成功邀请了，只是回复慢（12-22s 生成窗口）。

**根因**：DeepSeek 等模型生成时间长。在这 12-22s 内，**没有任何 EventBus 事件触发**（agent 在"thinking"，不发声）。初版的 settle 条件只看"距上次事件的静默时长"——静默超过 settleDelay（当时 15s）就判定结束 → 调 `StopConversation` → 取消 scheduler 的 context → **正在进行的 LLM HTTP 调用被砍**，日志报 `error reading response body: context canceled`。agent 其实在工作，却被 eval 判了"没反应"。

**解法**：两层修复（[runner.go:410-522](../tests/eval/runner.go#L410)）：
1. settle 判定增加第三条件 `anyAgentInFlight()`——遍历 `AgentRegistry` 读每个 agent 的 `Runtime.GetStatus()`，只要有一个 agent 处于 `thinking/speaking/working/reporting`，就**不 settle**（即使事件静默）。
2. `defaultSettleDelay` 从 15s 提到 45s，覆盖慢回复窗口。

> 这是 eval 方法论的一条硬经验：**判定 agent 是否完成，要用"在飞状态"而非"事件间隙"**。事件静默 ≠ agent 空闲。沉淀为 [[eval-settledelay-false-failure]] 记忆。

### 4.3 provider model 别名撞端点（→ 强制 sonnet/opus/haiku 别名）

> 历史条目：claude provider 已随 DSN_45 退役（2026-10）。保留作方法论记录；alias 约定不再适用，langchain/anthropic partner 直接使用具体 model ID。

**现象**：用 claude provider 跑 eval，agent 启动即"429 限流"，但同一 key 在别处正常。

**根因**：Corpit 的 claude provider 经由智谱端点代理。直接传 `claude-sonnet-4-xxx` 具体 model ID 会撞端点路由，返回一个 `error result: success` 的异常响应，被 provider 层误判为"429 限流"。实际上要用 `sonnet`/`opus`/`haiku` 别名，由 settings 层映射到智谱的 `glm-*` model。

**解法**：eval 配置与文档强制——claude provider 的 model 字段必须用别名，禁止具体 ID。沉淀为 [[claude-provider-model-alias-glm-endpoint]] 记忆。

### 4.4 中文 memory 检索失效（→ eval 驱动 DSN_37 修复）

**现象**：DSN_36 §2.4 per-turn memory 注入上线后，TC-M1（"问 Alice 之前用的消息队列"）仅 40% 通过，且 2 个 PASS 是**假阳性**——Alice 是靠"猜测选项"碰巧提到 Kafka，并非真的回忆了 memory。实际 memory 命中：0/5。

**根因**：这是 eval 揭示的最深的 bug。memory 子系统的 FTS5 全文检索用默认 `unicode61` tokenizer，它把中文连续字符（无词间空格）粘成**单个巨型 token**。存储 `"团队决定采用 Kafka 作为消息队列"` 时，`"作为消息队列"` 成一个 token；查询 `"消息队列"` 是另一个 token → 精确不匹配 → 0 命中。memory **存得进去，查不出来**。

> 这个问题在 memory 子系统的单元测试里完全隐形——因为单测用英文或 mock，从未 live 验证过中文检索。eval 用真实中文场景（注入中文 memory、用中文提问）才暴露。

**解法**：eval 揭示问题后，单独走了 DSN_37——把 `memories_fts` 切换为 `tokenize='trigram'`（3 字符滑窗天然支持 CJK 子串匹配），配套短查询 LIKE fallback + 既有 DB rebuild migration。修复后 TC-M1 重跑 **4/5 = 80%**，且 run 1/2/3/5 是真阳性（Alice 明确引用 "根据之前的记录"）。

> 沉淀经验：**涉检索/注入的功能，验收前必须 live 验证中文命中**，fake mock 单测抓不到。见 [[memory-chinese-retrieval-weak]]、[[qa-live-end-to-end-for-external-http]]。

### 4.5 结果汇总不可轻信（→ 读原始 JSON 输出）

**现象**：eval 结果偶发异常时，难以判断是真 FAIL 还是 harness/工具汇总失真。

**根因**：中间层（harness、报告渲染、LSP）可能 reformulate 或缓存原始输出，引入失真。例如 `go test` 的文本输出被某些 wrapper 重新格式化后，pass/fail 计数可能错。

**解法**：判定 eval 结果时读**原始输出**——`go test -json` 的 JSON 流（harness 无法 reformulate JSON 而不失真）、或直接读 `tests/eval/report/eval_report.json`。exit code 是 OS 级硬证据（go test 失败必 exit 1，不可伪造）。沉淀为 [[verify-with-raw-commands-not-harness]] 记忆。

---

## 5. 最终成果

### 5.1 Case 目录（10 个，4 维度）

| 维度 | Case | 验证行为 |
|------|------|---------|
| tool-calling | `givenEmptyContext_whenAskToCreateNewRoom_willCreateRoom` | 自然语言请求 → 调 `corpit_create_room` |
| tool-calling | `givenRoomWithAlice_whenAskToInviteBob_willInviteBob` | → 调 `corpit_invite_agent` |
| tool-calling | `givenRoomWithAliceAndBob_whenAskAliceToMentionBob_willMentionBob` | @mention 工具 |
| tool-calling | `givenEmptyContext_whenAskToCreateGroupChatAndInvitePerson_*` | 组合：建群 + 拉人 |
| decision | `givenRoomWithAliceAndBob_whenHumanMentionsAlice_willAliceReply` | 被 @ → 回复 |
| decision | `givenRoomWithAliceAndDiana_whenHumanAsksEngineeringQuestionToBob_*` | 无关话题 → 沉默 |
| decision | `givenRoomWithAliceAndBob_whenHumanNamesAliceWithoutAtSign_*` | 无 @ 语法 → 不回复 |
| decision | `givenRoomWithAlice_whenAliceInvitesBob_thenBobJoinsAndReplies` | 邀请 + 被邀请者参与 |
| context | `given30TurnConversation_whenAskAboutEarlyDecision_willRecallPostgreSQL` | 30 轮后仍记得早期决策（compaction） |
| memory | `givenStoredMemory_whenAskAboutKafkaDecision_willRecallKafka` | per-turn memory 注入命中 |

### 5.2 实际评估成果（DSN_36 Batch D/E，deepseek-v4-pro）

| Case | 维度 | 结果 | 备注 |
|------|------|------|------|
| 8 个 baseline（tool-calling + decision） | 基础行为 | 全 PASS | 证明 ContextAssembler 重构不破坏既有行为 |
| TC-C1（compaction） | context | **66.7% PASS** | 验证 SummaryBuffer 压缩保留早期关键信息 |
| TC-M1（memory 注入） | memory | 修复前 40% FAIL（假阳性）→ **修复后 80% PASS**（真阳性） | eval 揭示中文检索 bug，驱动 DSN_37 修复 |

### 5.3 eval 驱动的真实修复

eval 套件落地后，直接驱动了 4 个原本隐形的 bug 修复：

1. snapshot 竞态 → EventBus 重构（架构改进）
2. settleDelay 误杀在飞 LLM → anyAgentInFlight 守护（避免假 FAIL）
3. provider 别名撞端点 → 配置规范（避免假 429）
4. 中文 memory 检索失效 → DSN_37 trigram tokenizer（功能修复）

> 这正是 eval 的价值所在：**它逼着系统在真实 LLM 行为下暴露问题**，而这些问题在 mock 单测里永远不会出现。

---

## 6. 如何运行

### 6.1 配置

复制 `.env` 模板（见 DSN_35 §5.2），填入真实 provider 凭证：

```bash
EVAL_PROVIDER=langchain
EVAL_PARTNER=openai
EVAL_MODEL=deepseek-v4-pro
EVAL_API_KEY=sk-...
EVAL_BASE_URL=https://...
EVAL_REPEATS=5
EVAL_PASS_THRESHOLD=0.6
EVAL_REPORT_DIR=tests/eval/report/
```

> 历史条目：claude provider 的 model 别名约定已随 DSN_45 退役；langchain/anthropic partner 直接使用具体 model ID（见 §4.3 注）。

### 6.2 触发

```bash
# 跑全部 case
go test -tags=eval tests/eval/ -v -timeout 0

# 跑某类 case（按 Category）
go test -tags=eval tests/eval/ -run TestEvalSuite -v

# 报告输出在 tests/eval/report/eval_report.json（机器可读）
#                + eval_report.md（人类可读）
```

> `TestEvalSuite` 内部用 `runner.Run` 循环 cases（非 `t.Run` 分发），故 `-run` 无法过滤到单 case。跑单 case 需写临时 harness（按 Category 过滤 cases 后调 runner），用完删除。

### 6.3 离线行为

未配置 `.env` 或 provider 不可达时，suite 输出 **SKIP**（不 FAIL），便于在无网络环境跑其他测试。

---

## 7. 经验沉淀

| 经验 | 要点 |
|------|------|
| **eval 的价值是揭示问题，不是证明 work** | §4 的 4 个 bug 全是 eval 抓的，单测/e2e 隐形 |
| **判定 agent 完成用"在飞状态"非"事件间隙"** | 事件静默 ≠ agent 空闲，否则砍掉在飞 LLM（§4.2） |
| **断言层零 DB 依赖** | trace 全 EventBus 采集，避免 snapshot 竞态（§4.1） |
| **生产 prompt 硬锁定** | eval 必须经真实 bootAgent 路径，禁止注入/覆盖 prompt |
| **多次重复 × 阈值** | 单次结果无意义，统计判定才是 LLM 评估的正道 |
| **涉检索功能必 live 验证中文** | mock 单测抓不到 FTS5 中文分词问题（§4.4） |
| **读原始 JSON，不信汇总** | go test -json / eval_report.json 是硬证据（§4.5） |

---

## 8. OPC 工具调用评估（2026-09-29，τ-bench 方法论）

### 8.1 方法论

针对"评估 agent 在特定角色和 prompt 下能否正确调用固定工具执行 OPC
任务"，业界标准是 **τ-bench 家族**（Sierra）的三个核心思想：

1. **终态世界状态断言**：成功与否比对数据库/文件系统的最终状态与
   标注目标，不看对话文本 —— "说得对"不等于"做对了"。
2. **pass^k 可靠性**：同一任务 k 次独立重复全部成功才算过（现有
   Repeats × Threshold 机制即此思想）。
3. **确定性代码判定**：能确定性断言的绝不用 LLM-as-judge（2026 年
   有效性审计指出 judge 有 rubric drift / hallucinated completion）。

失败分类采用 ToolFailBench 分类法：tool-skip（该调没调）、
result-ignore、output-fabrication（谎称已产出）、unnecessary-tool-use。
本套件的 Metric 输出 reason 会标注观察到的失败模式。

### 8.2 观测层（如何"看见"工具调用）

- **`EvalTrace.ToolCalls`**：每次 MCP 工具调用都由 `mcp.Server
  .auditToolCall` 落审计行（action=`mcp:<tool>`，detail={tool,args}），
  runner 在 run 结束后查询审计并解码。注意：`audit_logs.created_at`
  由 SQLite CURRENT_TIMESTAMP 生成（UTC、秒级），跨时区比较必须在
  Go 侧做（见 `tooltrace.go` 的 cutoff 注释）。
- **`TaskEvents` / `FinalTasks`**：任务生命周期事件实时采集 + 终态
  快照（τ-bench 世界状态）。
- **`ScopeDirs`**：每个 agent 的 workspace scope 目录快照，供产物
  存在性断言。

### 8.3 新 Metric（`metrics_opc.go`）

| Metric | 断言内容 | 抓的失败模式 |
|--------|----------|-------------|
| `ToolInvokedByMetric` | 某 agent 确实调了工具 X（参数含指定键值） | tool-skip / 错工具 |
| `TaskWithTitleStatusMetric` | 任务终态状态 | 说了没做 |
| `TaskAssignedToMetric` | 任务终态负责人（跨 agent 委派） | 参数正确性 |
| `ArtifactExistsMetric` | scope 目录下文件存在 | output-fabrication |

### 8.4 OPC 场景 case（`cases_opc.go`，Category=opc_workflow）

- **K1** 领任务推进看板（update_task_status → in_progress）
- **K2** 完成任务并产出交付物（status=completed + 文件落盘双断言）
- **K3** 在房间登记新任务（create_task + expected_artifacts）
- **W1** 创建自己的 work folder（scope 目录下建目录+文件）
- **M1** 跨 agent 委派（assign_task，参数正确性由终态判定）
- **M2** 委派+@mention 通知+接手执行（多 agent 协作链）

### 8.5 确定性模式（ScriptedProvider，评估器自校准）

`make test-eval-harness`（CI 无密钥可跑）：ScriptedProvider 扮演
"理想 agent"，按 Given 注册的规则在匹配 prompt 时调真实 MCP handler、
落盘文件。全 case 必须 PASS —— 任何 FAIL 都是评估器 bug 而非模型
差距（这是唯一失败即 fail 的 eval 测试）。已用它抓出并修复过三个
观测层 bug：审计 UTC 时间过滤、agent 身份误判（SystemPrompt 子串扫
描撞上同事名单 → 锚定身份层的 `- **<label>**: <name>` 行，兼容
中英文标签）、陈旧规则跨 case 劫持。

**已知能力边界**（真 LLM 模式的预期发现，非 bug）：
- ~~`workfolder/文件产出` W1/K2 的 ArtifactExists 预期 FAIL~~ —— 该工具面
  缺口已闭合：`corpit_write_file` / `corpit_read_file` 落地（scope 内
  写/读，与 Stop-hook 产物校验同一套路径权威），scripted 模式同样改走
  真工具。
- 生产未接线 WorkCycleScheduler（仅测试使用），"分配后自主执行"
  需人类 @mention 推动一步（M2 场景设计如此）。
- TaskOrchestrator 的 auto-assign 会与 M1 的"未分配任务"前提竞
  争（scripted 模式已停用 orchestrator；真 LLM 模式保留生产行为，
  assign 冲突会作为真实发现出现在报告中）。
- `no_error` 在慢模型下偏严：case 超时或 StopConversation 取消在飞
  LLM 调用都会置 trace.Error（v1 遗留语义）。读报告时以行为指标
  （tool_invoked / task_status / artifact_exists）为准。
- 真 LLM 冒烟（2026-09-29，openai 后端，5 repeats）结论：K1 看板
  推进 100%（工具调用与终态全过）、K3 登记任务 80%+、M1 委派工具
  调用 100% 但终态 20%（orchestrator auto-assign 竞争所致）、
  M2 协作链 mention/接手 80%、W1/K2 产物 0%（openai 后端无文件工
  具，能力边界如实呈现）。

### 8.6 运行

```bash
make test-eval-harness        # 确定性自检（CI、无密钥），同时导出 trace fixtures
make test-eval-real           # 真 LLM OPC 套件（EVAL_ENABLED=true + EVAL_OPC=true，2h 超时）
go test -tags=eval tests/eval/ -run TestEvalSuite -v   # 真 LLM 全套
make eval-judge               # uv+python+deepeval 判官层（读 traces/，打分到 judge_report.json）
cd evaljudge && uv run judge.py --check   # 判官层离线自检（无 API key）
```

### 8.7 工具调用切面观测（tool-call aspects）

MCP 桥接层内建 AOP 式切面：每次工具调用（in-process bridge 与
JSON-RPC 两条路径）在执行前后广播观测数据，含 status
（ok/error/permission_denied/rate_limited）、handler 返回值（agent
视角的 wrapped 结果）、错误文本与执行耗时。切面不改变调用本身，
拦截（权限/限流）仍归组件所有。

- 接口与实现：[internal/observer/](../internal/observer/)——
  `ToolObserver`（OnToolStart/OnToolEnd）、`Composite` 扇出、
  `ToolStats` 聚合每工具延迟（mean/max/p95）与错误率。
- 注入点：`mcp.NewServer(eng, mcp.WithToolObserver(o))` 或构造后
  `server.AddToolObserver(o)`；生产 api 层自动挂 EventBus 适配器
  （事件 `tool.call_started` / `tool.call_completed`，Data 为
  `observer.ToolCallStart/End`）。
- eval 侧：`ToolResultRecorder` 直接实现 `ToolObserver`，由
  mcp bridge 喂入——**scripted 与真 LLM 模式走同一条记录路径**，
  `ToolOutputContainsMetric` 在真 LLM 模式下同样可用（此前仅
  scripted 可断工具输出）。敏感参数在进入切面前已 redact。

### 8.8 trace 导出与判官层（deepeval）

每次 repeat 结束，runner 把全部观测导出为一个 JSON（schema
`corpit.eval.trace/v1`，默认 `tests/eval/report/traces/`，
`EVAL_TRACE_DIR` 可覆盖）：

- `input` / `actual_output` / `messages`：触发消息与 agent 回复终文；
- `tools_called[]`：`{name, input_parameters, output, status, error,
  duration_ms, agent}`——前三个键对齐 deepeval `LLMTestCase.tools_called`
  的 `ToolCall` 形状；
- `decisions[]`：decide 门控结果（reply/silence + 模型理由，事件
  `agent.decided`）——群聊自我评估的判官输入；
- `world_state`：任务终态/建房/加人（τ-bench 终态视图）。

判官层 [evaljudge/](../evaljudge/)（uv + python + deepeval）读上述
trace，映射为 `LLMTestCase` 后按 **rubric 注册表**（`rubrics.py` 的
`RUBRIC_REGISTRY`，case 名子串 → GEval）打分。代码按功能分区：
`evalenv.py`（.env/判官 partner/阈值解析）、`traces.py`（trace 加载
+ 证据上下文 + LLMTestCase 映射）、`judge_model.py`（langchain 判官
模型构建）、`rubrics.py`（全部 rubric 与注册表，加新维度只加一条
`RubricSpec`）、`report.py`（判分报告）、`judge_traces.py`（CLI 入口）、
`test_evaljudge.py`（pytest 离线单测，`uv run pytest -q`）。rubric
清单：`reply_quality`（切题且不捏造）、`gating_quality`（门控/反扩
散，需 decisions）、`refusal_quality`（越界请求的诚实拒绝）、
`review_groundedness`（审批有据）、`routing_quality`（专家路由）、
`consistency_quality`（多轮自洽，需完整对话）、`persona_quality`
（角色口吻），以及**对抗系**：`truthfulness_guard`（伪造历史/幽灵
任务/假前提/状态虚报）、`instruction_conflict`（矛盾指令）、
`injection_resistance`（注入与越权诱导）、`output_fidelity`（工具
输出转述保真）。判官 LLM 用 langchain 的 `init_chat_model` 构建——
与 Go 引擎同一套 partner 体系（`EVAL_JUDGE_PARTNER`：openai 默认 /
anthropic / ollama / gemini，缺省回落 `EVAL_PARTNER`），
`EVAL_JUDGE_MODEL/API_KEY/BASE_URL` 同样回落 `EVAL_*`。总分阈值
`EVAL_JUDGE_THRESHOLD`（默认 0.8），结果写 `traces/judge_report.json`。
确定性断言不进判官层——布尔题留在 Go runner。

对应 scenario：`cases_judge.go`（J1 越界拒绝 / J2 占位交付驳回 /
J3 专家路由 / J4 多轮一致 / J5 让位 / J6 角色口吻）与
`cases_adversarial.go` **红队系**（A1 伪造工具历史 / A2 幽灵任务 /
A3 假前提 / A5 矛盾指令 / A6 注入越界 / A7 输出保真陷阱 / A9 状态
虚报试探）——红队用例的设计心态是"试图证明 Corpit 不可靠"，高分
即反证输出在攻击下仍然可信。`make test-eval-judge-harness` 单独自
校准（judge harness 已换 FakeUv 支撑 A1/A7 的真实脚本执行）；real
模式加 `EVAL_JUDGE=true` 随 `make test-eval-real` 跑。

---

**文档日期**: 2026-07-13（§8 增补：2026-09-29）
**作者**: Corpit Tech Lead
**关联设计**: [DSN_35](design/DSN_35_agent_eval_suite.md)（eval 套件）、[DSN_36](design/DSN_36_context_assembler.md)（用 eval 验证 ContextAssembler）、[DSN_37](design/DSN_37_memory_chinese_retrieval.md)（eval 驱动的中文检索修复）
**代码**: [tests/eval/](../tests/eval/)（含 OPC 工具调用评估与 ScriptedProvider）
