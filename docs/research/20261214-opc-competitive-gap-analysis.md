# OPC 外部竞品与 Corpit 差距调研（2026-12-14）

> 组织方式：产品专家团、技术专家团、生态与评测小组并行调研。
> 事实口径：GitHub REST API `api.github.com/repos/<owner>/<repo>` 于 2026-12-14 实抓，star 为当日快照。能力描述取官方 README、官方文档、arXiv 论文与本地源码。二手来源已标注。推断已标注。
> 承接 [20260928-opc-product-gap-analysis.md](20260928-opc-product-gap-analysis.md)。本稿不重复其已落地结论。
> 基线版本：Corpit v0.3.1（`fe377a9`，2026-12-12）。

## 1. 结论

**差距不在功能，在运行时基础设施与对外可信度。**

Corpit 的确定性状态机、产物验收门、审计切面属于开源 OPC 第一梯队。它缺的是五类运行时能力：checkpoint 恢复、协议版本、标准 trace、成本归因、可强制的隔离边界。产品侧缺三样东西：钱、人、外部世界。

**竞品格局已变。** 2026-03 创建的 `paperclipai/paperclip` 达 121,825 星。它把「AI 公司」变成产品品类，并定义治理层门槛。历史文档以 OMC 为主要参照，现已过时。

**Corpit 护城河仍在协作运行时。** room 群聊、@mention 路由、发言协调、六步入职、social graph、长期记忆衰减与蒸馏、单 Go 二进制，Paperclip 与 OMC 都不完整具备。【推断】定位应为「自带协作与社会性记忆的 OPC 运行时」，不是通用多 agent 框架。

## 2. 竞品格局（2026-12-14 快照）

### 2.1 直接同类：AI 公司 / control plane

| 项目 | stars | 状态 | 关键能力 |
|---|---|---|---|
| `paperclipai/paperclip` | 121,825 | 12-14 活跃，MIT | org chart、company/agent/project 三级预算与 hard stop、审批门与配置回滚、不可篡改活动日志、heartbeat 队列、atomic task checkout、多组织隔离、公司模板导入导出、MCP tool gateway、接 10+ 外部 runtime |
| `dataelement/Clawith` | 4,197 | 12-03 push | 持久身份 `soul.md`、6 类 trigger、multi-tenant RBAC、usage quotas、每 agent 独立 IM bot |
| `jnMetaCode/agency-orchestrator` | 2,558 | 12-03 push | 276 中文角色、YAML DAG、`acceptance` 验收与机械 `assert`、老板签字闸门、70 模板、token 账本 |
| `1mancompany/OneManCompany` (OMC) | 490 | 最后 push 2026-08-26 | Talent-Container、Talent Market、E²R 树搜索、CEO 质量门、HR 绩效/PIP、1-on-1、复盘→SOP |

**两处事实纠正**：OMC 不是大型开源项目，只有 490 星。PRDBench 出自 AGI-Eval（arXiv:2510.24358），OMC 论文（arXiv:2604.22446）只是用它评测并报 84.67%（+15.48pt，约 $6.91/任务）。OMC 属论文先行、仓库滞后。

### 2.2 大型通用多 agent 框架（生态位参照）

| 项目 | stars | 状态 |
|---|---|---|
| `OpenHands/OpenHands` | 95,539 | 12-14 活跃，event-sourced replay |
| `msitarzewski/agency-agents` | 175,400 | 230+ 角色模板库，非框架 |
| `FoundationAgents/MetaGPT` | 71,715 | 最后 push 2026-01-21，已停滞，转 MGX/atoms.dev |
| `microsoft/autogen` | 62,002 | **archived**，转 `microsoft/agent-framework` |
| `crewAIInc/crewAI` | 61,869 | 12-14 活跃，Flows + Checkpointing |
| `langchain-ai/langgraph` | 46,314 | 12-14 活跃，durable execution 事实标准 |
| `agentscope-ai/agentscope` | 37,549 | 12-14 活跃，2.0 加 Workspace/A2A/OTel |
| `OpenBMB/ChatDev` | 34,964 | 2.0 已转型零代码多 agent 平台 |
| `BloopAI/vibe-kanban` | 28,990 | README 宣布 sunsetting，worktree 隔离范式仍有效 |
| `camel-ai/owl` / `camel-ai/camel` | 20,201 / 18,113 | 12-14 活跃，Workforce + GAIA 69.09 |
| `TheAgentCompany/TheAgentCompany` | 837 | benchmark 环境，最后 push 2025-11-17 |

**三条格局变化**：老牌框架集体退场或转型；新兴流派复用既有 coding agent 作员工，不再自建 LLM 引擎；治理层成为品类门槛。

## 3. Corpit 已有且领先的能力

不重复造这些：

- 7 态任务 FSM + `UpdateStatusExpected` CAS 写 + 幂等 + actor 审计主体（`internal/storage/repository/task_repo.go:229`、`internal/engine/task.go`）。
- 产物验收门：`TaskArtifactCheck` 信任文件系统而非 agent 自述（`internal/engine/harness.go:115`）。
- 能力授权：12 个 capability 绑定工具面，`exec.shell`/`exec.python` 只给 IC（DSN_53、`internal/engine/capability.go`）。
- 看板池与领取、review 链、blocked 自愈、resume/restart/archive（DSN_51、DSN_52、`internal/engine/review_waker.go`）。
- 审批流、MCP 全量审计、tool-call 观察切面、LLM 指标、room 上下文边界（v0.3.1）。
- 自建 eval 套件：τ-bench 式终态断言、ScriptedProvider 确定性自检、deepeval 判官 rubric、`corpit.eval.trace/v1`（`docs/agent_eval_guide.md` §8）。
- 中文记忆检索：FTS5 trigram + LadyM（DSN_37、DSN_38）。

Paperclip 的 atomic checkout 与 review gates，以及 20260928 文档的 A+B 决策，与 Corpit 的 CAS 路线同构。方向正确，应加固而非换范式。

## 4. 缺哪些内容（产品能力）

标记：已有／部分／缺失。现状证据见 `README.md`、`internal/api/server.go`、`web/src/views/TasksView.vue`、`docs/research/20260928-opc-product-gap-analysis.md`。

| 维度 | 状态 | 最强参照 |
|---|---|---|
| 组织与角色建模 | 已有 | Paperclip org chart |
| 任务分解与生命周期 | 已有 | OMC E²R DAG |
| 人类监督与质量门 | 部分 | Paperclip review gates + rollback |
| 看板与可视化 | 部分（4 列只读） | Vibe Kanban（已退场） |
| 招聘与人才市场 | 部分（role templates + skill 装配） | OMC Talent Market、agency-agents 230+ personas |
| 多租户与多公司 | 部分（multi-corp，无账号/RBAC） | Clawith multi-tenant RBAC |
| 模板与 marketplace | 部分（无导出导入） | Paperclip Company Portability |
| 成本与额度 | **缺失** | Paperclip 六级成本归因 + hard stop |
| 绩效评估与反馈闭环 | **缺失** | OMC review/PIP/1-on-1 |
| 目标与 OKR 对齐 | **缺失** | Paperclip goal ancestry |
| 异构 agent runtime 接入 | **缺失** | Paperclip 10+ adapters |
| 协作与通知外联 | 部分（仅 Web UI 内） | Clawith 每 agent IM bot |
| 成果交付物管理 | 部分（只有产物门与列表） | Paperclip 文档修订与锚定评论 |
| 审计可追溯 | 部分（配置变更不审计） | Paperclip revisioned config |
| 文档与上手体验 | 部分（无 docs site／公开 demo） | CrewAI docs + 课程 |

### P0

1. **成本与额度：token/cost 记账 + 预算硬停。** 无花费归因与上限。参照 Paperclip 六级归因（company/agent/project/goal/issue/provider/model）、warning threshold、hard stop；OMC 用成本决定自适应分发。最小形态：`usage_records` + `budgets` 两表，`/metrics` 加 cost 面板，scheduler 唤醒前查预算，超限落审计并拒绝唤醒。风险：未上报 usage 的 provider 会漏记；硬停与 in-flight work 有竞争窗口。
2. **看板交互 + `in_review` 批准回流 UX。** 后端 `PATCH /tasks/:id/status`、`POST /tasks/:id/review`、`assign`、`cancel` 已就绪，前端 `TasksView.vue` 仍是 read-only board。最小形态：拖拽改状态、任务详情抽屉、`in_review` 卡片给 Approve/Reject 加理由回填。沿用 CAS 409 冲突语义。
3. **异构 agent runtime 接入。** Corpit 只能用自建 langchain-golang 引擎，无法把用户已有的 Claude Code／Codex／OpenClaw 当员工。最小形态：`AgentAdapter` 接口（`wake(task_context) → status/artifacts`），先做 1 个 HTTP/webhook adapter 与 1 个本地 CLI adapter，复用现有 permission mode 与 approval gate。代价高，会动摇单二进制叙事。

### P1

模板导出导入与社区模板（导入前剔除 secret）；绩效 scorecard 与人类确认后回写 persona；outbound webhook 与三类事件订阅；交付物预览与 HTML 运行报告；corp goals 表 + `task.goal_id`；交互式 Quickstart 与可复现 demo 数据。

### P2

多租户 RBAC 与 membership；配置变更审计 + revision/rollback；模板内声明 phases 序列（不做通用 DAG 引擎）；人类编辑的 corp SOP 注入上下文；结构化事件导出端点。

## 5. 缺哪些机制（工程机制）

### 5.1 最硬的三处

**Checkpoint / durable execution。** LangGraph 有 super-step `StateSnapshot`、`checkpoint_writes` 的 pending writes、`interrupt()` + `Command(resume)`、time travel 与 fork、三档 durability。CrewAI 1.15 有 `CheckpointConfig`/`from_checkpoint`/`fork`。OpenHands V1 是 event-sourced deterministic replay。Corpit 只有 `internal/engine/task_run.go:88-116` 的 `RecoverInterruptedRuns`：中断后标记 interrupted、任务转 blocked、重排队。中间态不保存，已完成步骤结果不复用。失败模式：长任务崩在第 N 步，重跑从第 1 步开始，重复 LLM 花费与重复副作用。

**MCP 协议代差。** `internal/mcp/server.go:27` 是 `protocolVersion = "2024-11-05"`，`:44` 实现 HTTP+SSE，`:234` 仍有 `initialize` 握手。官方 2026-07-28 changelog【一手】已 stateless 化：移除 `initialize`/`notifications/initialized` 与 `Mcp-Session-Id`；每请求在 `_meta` 带 `io.modelcontextprotocol/protocolVersion` 与 `clientCapabilities`，版本不符返回 `UnsupportedProtocolVersionError`；新增 `server/discover`；所有结果必带 `resultType`；MRTR `InputRequiredResult`；`tasks` 扩展；移除 SSE resumability；**正式 Deprecate HTTP+SSE**；`_meta` 规定 OTel trace context（`traceparent`／`tracestate`／`baggage`，SEP-414）。新版客户端互通失败属【推断】，需实机验证。

**沙箱是策略层，不是隔离层。** `internal/engine/shell.go:18` 自述 "Scope confinement is a convenience boundary, not a security boundary"。文件 scope 靠 Go 侧路径校验，无容器、无网络隔离、无进程隔离。对照 OpenHands DockerRuntime/KubernetesRuntime、AgentScope Workspace（local/Docker/E2B）、Vibe Kanban git worktree。风险：`corpit_run_shell` 以宿主进程身份执行，可读 `$CORPIT_HOME` 全局库与加密密钥，可跨 agent 写。

### 5.2 机制对照矩阵

| 机制 | 竞品参照 | Corpit | 现状证据 |
|---|---|---|---|
| 确定性状态机 | OMC E²R、MetaGPT SOP、LangGraph | ✅ | `task_repo.go:229`、`task.go:206-263` |
| 质量门 / 验收 | OMC review 传播、Paperclip Enforced Outcomes | ✅（弱：fail open） | `harness.go:46/115/141` |
| 中文记忆与上下文工程 | AgentScope Offloader、OpenHands Condenser | ✅ | `internal/agent/context/`、`DSN_37` |
| checkpoint / 恢复 | LangGraph super-step、CrewAI fork、OpenHands replay | ◐ | `task_run.go:88-116` |
| 消息总线与背压 | OpenHands EventStream + FileStore、MetaGPT `msg_buffer` | ◐ | `eventbus.go:168` 同步 Publish、`:184` 每 handler `go h(event)` 无界 |
| 幂等与重试 | LangGraph pending writes、MCP SEP-2575 | ◐ | 状态写幂等；**工具副作用无幂等键** |
| HITL interrupt | LangGraph `interrupt()`、OpenHands `confirmation_mode` | ◐ | `tool_approval.go:59/95/148`，`pending` 全在内存，5 分钟超时 |
| 沙箱隔离 | OpenHands Runtime、AgentScope Workspace | ◐（文件）/ ❌（网络、进程） | `scoped_path.go`、`shell.go:18` |
| 审计与 trace | OpenHands append-only + scrubbing、OTel GenAI | ◐ | `audit.go:106-118`、`observer/observer.go`；无 trace_id/span_id |
| 可观测 | AgentScope `TracingMiddleware`、OTel GenAI semconv | ◐ | `provider/metrics.go`、`observer/toolstats.go`；**tracing 缺失**，无 exporter |
| 限流 / 重试 / 成本 | OpenHands max cost、OMC $/任务 | ◐ | `mcp/ratelimit.go`；无货币成本与预算 |
| 评测与回归 | TheAgentCompany evaluator + leaderboard、τ²-bench | ◐ | `tests/eval/`、`evaljudge/`；无外部 benchmark |
| 协议兼容 | MCP 2026-07-28、A2A v1.0、OTel GenAI | ❌/◐ | 全仓 `grep -rni 'otel\|a2a\|traceparent' internal/ cmd/` 零命中 |
| 插件 / 扩展点 | MCP Extensions、AgentScope middleware | ◐ | 全是 Go 编译期注入，无动态注册 |
| 配置与多环境 | Paperclip revisioned config、AgentScope `create_app` | ◐ | 无 revision/回滚，配置变更不进审计 |
| 持久化与水平扩展 | LangGraph Postgres saver、AgentScope Redis、OpenHands S3/GCS | ❌ | `internal/storage/sqlite.go:34` 单文件 WAL；`multicorp.go` 是单进程多库 |

### P0 机制缺口

| 缺口 | 最小落地位置 |
|---|---|
| MCP 2024-11-05 → 2026-07-28 | `internal/mcp/server.go` 加 `server/discover`、`resultType`、每请求 `_meta`、SSE 断流重发；`session.go` 改 server-minted handle；`internal/api/server.go` 挂 Streamable HTTP。`tools*.go` handler 可不动 |
| checkpoint / durable execution | 新增 `internal/engine/checkpoint.go`，扩 `TaskRun` 为快照载体；`task_run_repo.go` + `migrations.go` 加 `checkpoints`/`checkpoint_writes`；`work_cycle_scheduler.go` 每步前后埋点 |
| EventBus 背压与持久化 | `internal/engine/eventbus.go` 改有界 channel + 每 subscriber 单 worker + 明确 overflow 策略；`audit.go:106` 改走队列并透传 ctx |
| 可强制的隔离边界 | `shell.go` 抽 `ExecBackend`（`LocalBackend` 保留 dev 默认 + `ContainerBackend`）；`workspace.go` 结果只作 mount 源；`tools_shell.go`/`tools_web.go`/`tools_python.go` 统一走后端 |
| 标准 tracing 与成本归因 | `internal/observer/` 加 `OTelObserver`；`provider/metrics.go` 加 token→cost 与预算计数器；`server.go` 在 `_meta` 注入/抽取 `traceparent` |

### P1 机制缺口

工具副作用幂等键与 outbox（`server.go:700-755` `bridgeHandler` 前拦截，按 `agent_id+tool+args_hash+turn_id`）；approval 持久化与无限期 interrupt（`tool_approval.go` 落 `approval_repo.go`，`decision chan` 改事件唤醒）；SQLite 之外存储与状态外置（`internal/storage/sqlite.go` 抽 `Store` 接口，事件与指标外置）；质量门 fail-open 改可配置 `fail_closed` 与三类 watchdog（`harness.go`、`termination_policy.go`）；判官有效性自检与外部 benchmark（`evaljudge/report.py` 输出 agreement，`tests/eval/runner.go` 加恢复类 case）；A2A（`/.well-known/agent-card.json` + `POST /message:send`，Task 与 Artifact 映射到 A2A 生命周期）。

### P2 机制缺口

配置 revision 与 ETag 乐观锁；组织进化与绩效闭环（复用 `decision_record_repo.go`/`audit_log_repo.go` 派生指标）；扩展点动态化与 AGENTS.md 兼容；`event_scheduler.go` 幂等 Start、任务依赖环检测、`task_run_repo.go` 显式 execution lock。

## 6. 标准、评测与生态

| 标准 / 基准 | 出处 | 对 Corpit 的意义 |
|---|---|---|
| MCP 2026-07-28 | `modelcontextprotocol.io/specification/2026-07-28/changelog`【一手】 | 版本落后已确认；`_meta` trace context 是低成本第一步 |
| A2A v1.0 | `a2aproject/A2A`，2026-03-12；2026-08 入 AAIF Growth Stage | 完全缺失。Agent Card 让 corp 可被发现与委派 |
| AGENTS.md | `agents.md`，AAIF 托管 | 仓库根缺失。补齐成本极低 |
| OTel GenAI semconv | `open-telemetry/semantic-conventions-genai`，v0.1.0（2026-11-21），Status: Development | `corpit.eval.trace/v1` 未映射。宜做适配层，不改 schema；规范明确无 cost 属性 |
| τ-bench / τ²-bench | arXiv:2406.12045 / 2506.07982；`sierra-research/tau2-bench` | 方法论已在用，缺官方 harness 对齐与公开成绩 |
| PRDBench | arXiv:2510.24358，AGI-Eval | 「PRD → criteria → 产物比对」与 `ArtifactExistsMetric` 同构，可移植 |
| TheAgentCompany | arXiv:2412.14161 | 175 任务 checkpoint evaluator + 公共 leaderboard；直接接入成本高 |
| MAST | arXiv:2503.13657（NeurIPS 2025） | 14 失败模式 / 3 类，可把 `Metric.reason` 从自由文本改枚举 |
| GAUGE | arXiv:2609.12191 | 57.5% 被判满意的对话实际任务失败。判官层必须自检 |
| ToolFailBench | arXiv:2607.04686 | 四类失败模式，§8.1 已采用；`Unnecessary-Tool-Use`／`Result-Ignore` 未落成 metric |

**生态可信度缺口（P0）**：无第三方基准成绩、无公开 leaderboard、无 `CONTRIBUTING.md`／`AGENTS.md`／`ROADMAP.md`、0 issues、无 discussions。Corpit 自身 2 星。自建 eval 的方法论已对齐业界，成绩只在内部报告（`docs/agent_eval_guide.md` §8.5：K1 100%、M1 终态 20%、W1/K2 产物 0%）。最小动作：写 `docs/benchmark_alignment.md` 声明 `corpit.eval.trace/v1` 到 τ²-bench `results.json`／MAST 标注的映射，公开一组带模型版本、trial 数、pass^k 的基线报告。

**判官层有效性未自检（P0）**：用 ScriptedProvider 造 `truthfulness_guard`／`output_fidelity` 已知负例，断言 judge 必须 FAIL；`judge_report.json` 同时输出 judge 分与确定性终态并统计一致率。布尔题继续留在 Go runner。

## 7. 建议路线

先做四件事，彼此可复用同一批数据：

1. MCP 2026-07-28 升级，含 `_meta` traceparent。它同时解开 A2A 与 OTel 的接入成本。
2. 成本记账 + 预算硬停。`usage_records` 同时喂 OTel cost 属性与 `/metrics` 面板。
3. checkpoint + 幂等副作用。配套把 approval 持久化与看板批准回流一次做完。
4. A2A Agent Card + 异构 runtime adapter。打通外部世界与已有订阅工具链。

随后补 EventBus 背压、沙箱隔离、判官有效性自检、治理文件与 issue 模板。

水平扩展与多租户 RBAC 排在最后。它们与「单 Go 二进制 + SQLite」定位冲突，需先明确是否改变产品形态。

## 8. 事实边界

- star 数、push 日期、archived、license 均为 2026-12-14 GitHub API 实抓，属【一手】。数值是快照，不是趋势。
- 能力清单取官方 README 与官方文档；OMC 机制描述部分来自二手解读（WisPaper／腾讯新闻／alphaXiv），已在上文标注。
- 【推断】项：Corpit 应定位为协作运行时；新版 MCP client 实际互通失败；多实例扩展下的具体故障表现；各项「用户价值／代价」评估。
- 未核实：各竞品 contributor 精确数、发版频率、融资与真实活跃用户数；`camel-ai/owl` 与 `AGI-Eval-Official/PRDBench` 的许可证（API 返回 `license=null`）；2026 年新出研究的同行评审状态（多数为预印本或 workshop）。
- 本次调研未修改任何源码，未写任何实现代码。
