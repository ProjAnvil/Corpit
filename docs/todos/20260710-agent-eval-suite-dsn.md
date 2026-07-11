# DSN_35 — Agent 跨 Provider 行为 Eval 套件

- **类型**：设计（DSN）
- **状态**：in-progress（设计 brief 已就绪，待 corpit-designer 撰写）
- **负责人**：Lead（调度 + 审计）
- **日期**：2026-07-10
- **目标编号**：DSN_35（DSN_34 已被 bundled_skill_packages 占用）

## 一、需求（用户原话转译）

设计一套**集成测试 / eval suite**，用于在 agent 开发过程中评估 agent 的**真实行为输出**：

1. 通过 **`.env`（已 gitignored）** 配置 provider / model / apikey，可**指定不同 provider**。
2. 用**真实 provider** 驱动 agent，对其输出做评估（= agent 开发的 eval 过程）。
3. 必须能对以下**行为**做测试并拿到正确结果：
   - agent 是否**调用群聊**（create room）
   - agent 是否**添加群成员**（invite member）
   - 群成员之间是否**互相 @**（mention）
4. 用户要求 Lead 先用 WebSearch 调研业界做法，再产出新 DSN。

## 二、Lead 调研结论（已 WebSearch，见 DSN 正文「技术调研」段引用）

| 主题 | 结论 | 来源 |
|------|------|------|
| Agent eval 主流指标 | Tool-calling 正确性已是 2026 一等指标（DeepEval "Tool Correctness"、Braintrust "actions/trajectory"） | [Confident AI](https://www.confident-ai.com/blog/llm-agent-evaluation-complete-guide)、[Braintrust](https://www.braintrust.dev/articles/ai-agent-evaluation-framework) |
| 集成测试焦点 | 验证**外部副作用**（API 调用、DB 写入、工具调用序列）正确执行 | [Openlayer](https://www.openlayer.com/blog/post/agent-evaluation-complete-guide-testing-ai-agents) |
| 评估范式 | instrument（trace/span/工具调用日志）与 eval（打分/断言）**分层**；指标归一化 0–1 + pass/fail 阈值 | [Arize](https://arize.com/blog/what-is-an-evaluation-harness/)、[harness/harness-evals](https://github.com/harness/harness-evals)、[DeepEval eval harness](https://deepeval.com/blog/what-is-an-eval-harness) |
| 关键启示 | 多步行为用**轨迹/副作用断言**而非文本比对；LLM 非确定性 → 用**多次运行 + 阈值** | 同上 + [Langfuse](https://langfuse.com/guides/cookbook/example_pydantic_ai_mcp_agent_evaluation) |

**选型决策（Lead 判定，写进 brief 给 designer）**：不引入 Python eval 框架（DeepEval 等是 pytest 原生，与本项目 Go 栈不符、依赖重）。**用原生 Go 自建轻量 eval harness**，复用 `tests/e2e/` 既有的「真实 engine + 内存 SQLite + corp + agents」bootstrap 模式，把 mock provider 换成**由 `.env` 配置的真实 provider**，叠加「场景驱动 + 副作用断言 + 阈值通过」层。理由：技术栈一致、零新依赖、复用现有基础设施、与 `//go:build` tag 惯例一致。

## 二·补、Brief v2 修订（用户二次澄清 2026-07-10，与下文§三冲突处以本节为准）

用户二次确认后，目标收敛为**做一个简单版 DeepEval**。DSN_35 需按以下 4 点修订：

1. **断言架构升级为 Trace + Metric 模型（核心）**：废弃 `Scenario.Assert → bool` 单布尔断言。
   - harness 跑一轮 agent，记录完整 **Trace**（工具调用序列、产生的消息、DecisionRecord 决策）。
   - 每个 case 挂**一组具名 Metric**，各自独立评估 pass/fail 并写入报告。
   - metric 举例：`ToolCalledMetric("corpit_create_room")` / `RoomExistsMetric("q3-planning")` / `MemberInvitedMetric("Bob")` / `MentionTargetedMetric("Bob")` / `AgentRepliedMetric` / `AgentSilentMetric`。
   - 一个 case 可挂多个 metric（如 invite 用例同时挂 `RoomExists` + `MemberInvited`），对应 BDD 名 `givenConfigAndContext_whenAskToInviteSomeoneToGroupChat_willCreateGroupChatAndInvitePerson`。

2. **生产 system prompt 锁定为硬约束**：eval 必须经真实 `engine` + `agent.Runtime` + `internal/agent/prompt.go` 的拼接路径启动 agent，**system prompt 与生产完全一致**。测试只允许控制 ① 初始上下文（房间/成员/关系）② 触发消息。**禁止注入合成/覆盖 system prompt**——这是 eval 有意义的前提。

3. **范围扩展到感知决策行为**：`DecisionRecord` 从"仅诊断"**升级为决策类用例的断言面**。
   - 新增"回复/沉默决策"维度：被直接 @ / 被点名 → 应回复（`AgentRepliedMetric`）；话题与己无关 → 应 pass/沉默（`AgentSilentMetric`）。
   - §三·3.4 调研点 1 的旧结论随之修订：DecisionRecord 对**决策类 case 是断言面**，对 tool-calling 类 case 仍是诊断。

4. **§三·3.x 三场景 → Test Case 目录**：交付覆盖两维度的用例库（不是 3 个样板）：
   - ① tool-calling 维度：建群 / 拉人 / @mention /（留扩展点）。
   - ② 决策维度：被 @ 回复 / 无关沉默 / 被点名回复 / 被邀请加入…
   - 每个 case 给 Given(初始上下文+config) / When(触发消息) / Then(挂的 metric 列表)。
   - 阈值机制（repeats + pass_threshold）保留，作用于每个 metric。

---

## 三、设计 brief（交给 corpit-designer）

### 3.1 设计目标（SMART）

- 产出 `//go:build eval` 标签的 Go 测试套件，位于 `tests/eval/`（与 `tests/e2e/`、`tests/integration/` 并列）。
- 默认**不进常规 CI**（需 API key + 产生费用），通过 `go test -tags=eval` 显式触发。
- 能对同一组**行为场景**，在**任意 `.env` 配置的 provider/model** 上运行，产出**结构化通过/失败报告**。

### 3.2 范围与边界

**做：**
- `.env` 驱动的 provider/model/apikey 配置约定（产出 `.env.example`，含字段说明）。
- 复用 `tests/e2e/testenv.go` 的 engine bootstrap（建议**抽取共享 bootstrap**，designer 评估是直接复用还是轻量重写——避免破坏现有 e2e）。
- 真实 provider 注入：从 `.env` 读配置 → 构造 `ProviderConfig` / `AgentConfig`（provider、model、key），走 `ProviderRegistry`。
- **三类行为场景** + **副作用断言**：
  1. 调用群聊 → 断言 `corpit_create_room` 被调用 / `room_repo` 出现新房间。
  2. 添加群成员 → 断言 `corpit_invite_member` 被调用 / 目标 agent 出现在房间成员表。
  3. 成员互相 @ → 断言消息内容经 `ExtractMentions` 解析命中目标 agent / `EventAgentMentioned` 触发。
- **阈值通过**机制（应对 LLM 非确定性）：场景可配 `repeats=N` + `pass_threshold`（如 10 次中 ≥8 次出现行为即 PASS）。
- 结构化报告：每场景每 provider 的 通过率 / 失败原因 / 耗时 / token（若可取）。

**不做（明确排除，防止过度设计）：**
- 不引入外部 Python eval 框架（DeepEval/Braintrust SDK）。
- 不做 LLM-as-judge 主观质量打分（二期可加；本期行为正确性是**确定性布尔断言**，不需要 judge）。
- 不做跨 provider 自动排行榜 UI（报告输出 Markdown/JSON 即可）。
- 不测非 chat 类 MCP 工具（任务、文件等）——聚焦群聊/成员/@ 三类。

### 3.3 约束（必须遵守）

- **技术栈一致**：Go + 既有 provider 抽象（`AIProvider` 接口、`ProviderRegistry`）；不引新框架。
- **架构一致**：遵循 Clean Architecture、既有 DSN_3/DSN_4 包结构；测试代码放 `tests/eval/`。
- **复用优先**：`ExtractMentions`（DSN_31）、`ProviderRegistry`、`tests/e2e` bootstrap；不重复造。
- **安全**：`.env` 已 gitignored（`.gitignore` 已含 `.env`/`.env.*` + `!.env.example`）；产出的 `.env.example` **只放字段名+占位符，绝不放真实 key**。
- **provider 别名**：claude provider 的 model 必须用 sonnet/opus/haiku 别名（settings 映射 glm-*），**不要直接传 `claude-*` 具体 ID**（撞智谱端点会被误判，见记忆 [[claude-provider-model-alias-glm-endpoint]]）。eval 配置需遵守同一约定。
- **live 端到端**：真实 provider 必须实跑（mock 抓不到 baseURL/路径 bug，见 [[qa-live-end-to-end-for-external-http]]）；但**离线回退**：未配置 `.env` 时 suite 给出 SKIP 而非 FAIL（designer 设计开关）。

### 3.4 需调研的点（designer 在 DSN 中给结论）

1. **观测面选型**：副作用断言挂在哪一层最干净？
   - 候选：(a) 直查 DB（room_repo / room_message_repo / 成员表）；(b) 订阅 `EventBus` 事件；(c) `DecisionRecord` 表；(d) MCP server 加 hook 记录工具调用。
   - Lead 倾向 (a)+(b) 组合：DB 查终态（最稳），EventBus 抓 @mention 事件。designer 论证。
2. **如何触发一次 agent turn**：现 e2e 用 mock，真实 provider 下如何投递消息并跑完 orchestration loop？（找 `ChatRoomManager` / scheduler 的入口；参考 `tests/e2e` 现有群聊测试的触发方式。）给出确切 API。
3. **场景如何可靠诱发行为**：LLM 不一定调工具。场景设计（prompt + 初始状态）要怎么写，才能让"建群/拉人/@"成为 agent 的自然动作？给出 3 个场景的 prompt 草案 + 诱发策略。
4. **bootstrap 复用 vs 重构**：`tests/e2e/testenv.go` 能否被 `tests/eval` 直接 import？跨包 build tag 复用的 Go 约束？要不要抽 `tests/share` 共享包？
5. **阈值/重试语义**：`repeats=N` + `pass_threshold` 的数据结构与报告格式；单次场景超时（agent 卡死）如何判定 FAIL 而非挂死。
6. **provider 矩阵配置**：`.env` 如何同时表达"全局默认 provider"与"per-agent provider"？参考 `AgentConfig.Provider`/`Model` 字段与 `ProviderConfig` 表。

### 3.5 参考资源

- 设计：[DSN_9](../design/DSN_9_provider_abstraction.md)（provider 抽象）、[DSN_20](../design/DSN_20_agent_mcp_server.md)（agent MCP 工具）、[DSN_17/18/27](../design/)（群聊编排）、[DSN_31](../design/DSN_31_mention_tool_and_prompt_governance.md)（@mention + 防膨胀）、[DSN_30](../design/DSN_30_bubble_retry_ux.md)（provider 重试契约）
- 代码：
  - provider 注册/接口：[internal/provider/registry.go](../../internal/provider/registry.go)、[internal/provider/provider.go](../../internal/provider/provider.go)
  - MCP chat 工具（被测对象）：[internal/mcp/tools_chat.go](../../internal/mcp/tools_chat.go)
  - @mention 解析（断言复用）：[internal/engine/mention.go](../../internal/engine/mention.go)
  - 既有 e2e harness（复用模板）：[tests/e2e/testenv.go](../../tests/e2e/testenv.go)、[tests/e2e/mock_provider.go](../../tests/e2e/mock_provider.go)、[tests/e2e/e2e_test.go](../../tests/e2e/e2e_test.go)
  - 观测面：[internal/engine/auto_chat_scheduler.go](../../internal/engine/auto_chat_scheduler.go)（DecisionRecord）、[internal/engine/engine.go](../../internal/engine/engine.go)（EventBus）
- 调研来源：见上方表格链接

### 3.6 验收标准（DSN 必须满足）

- [ ] 明确 `.env` 字段约定 + `.env.example` 设计
- [ ] 三类行为场景的完整定义（触发方式 + 断言 + 阈值）
- [ ] 观测面选型有论证（调研点 1–6 有结论）
- [ ] 不引入新框架依赖；与 Go 栈/`//go:build` 惯例一致
- [ ] engineer 拿到能直接实施；qa 能据以验收
- [ ] 明确不做项（边界）

## 四、备注

- 调研记忆：[[qa-live-end-to-end-for-external-http]]、[[claude-provider-model-alias-glm-endpoint]]
- 本 todo 兼作 designer 的 brief 入口
