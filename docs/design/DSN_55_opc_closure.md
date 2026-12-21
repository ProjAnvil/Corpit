# DSN_55：基于 WoCA engine 的 OPC 闭环（MCP 升级 / checkpoint / 幂等 / A2A Card）

**日期**：2026-12-15
**基线**：v0.3.1（`fe377a9`），`github.com/projanvil/woca/engine v0.4.1`
**关联**：[20261214 竞品差距调研](../research/20261214-opc-competitive-gap-analysis.md)、[WoCA issue #5](https://github.com/ProjAnvil/WoCA/issues/5)
**状态更新（2026-12-22, v0.3.2）**：WoCA#5 已随 `woca/engine v0.4.6` 落地，其 MCP client 升级为 2026-07-28 双 era。本文 §2/§3/§4 中「保留 legacy 端点直到上游升级」的过渡条件已达成，`/mcp/v1/message` + `/mcp/v1/sse` 与 `initialize` 握手已移除，仅保留 `POST /mcp`。

## 1. 目标

在 **WoCA engine 的 host plane 原语**上补齐 Corpit 的运行时基础设施。不引入第二个 agent 框架，不自建编排引擎。这是 ProjAnvil 自闭环的一步：WoCA 提供 session / checkpoint / interrupt / telemetry / cost 原语，Corpit 提供组织、任务与治理语义，langchain-golang 提供 checkpoint saver 实现。

## 2. 已确认决策

| 项 | 决策 |
|---|---|
| MCP 升级 | **向 WoCA 上游提 issue 请求升级 client**；Corpit 服务端升到 2026-07-28，legacy 端点只作过渡 |
| checkpoint / approval 持久化 | **接线 woca seam**：`WithCheckpointSaver` + `WithThreadID` + `WithDeferredInterrupts` + `PendingInterrupts` + `ResumeFromCheckpoint` |
| 幂等副作用 | **bridge 幂等键 + 结果缓存**，两条 MCP 路径共用 |
| A2A | **只读 Agent Card**，不做任务委派 |

用户已通过选项确认以上四项。MCP 过渡策略由「给 woca 的 repo 提 issue」推导：服务端以 2026-07-28 为主，保留 `/mcp/v1/message` + `/sse` 直到上游升级完成，之后移除。

## 3. 关键事实（已核实）

### 3.1 WoCA v0.4.1 已有原语

- `engine.WithCheckpointSaver(lgcheckpoint.Saver)`、`WithThreadID(id)`、`WithDeferredInterrupts()`。
- `Session.PendingInterrupts()`、`Session.Resume(ctx, CardAnswer...)`、`Session.ResumeFromCheckpoint(ctx, CardAnswer...)`。
- `rehydrate.go` 实现跨进程恢复：新 session 用同一 thread id 与 saver，可从 paused checkpoint 重建 pause cards。
- `engine.WithTelemetry(...TelemetrySink)`、`tracing/otlp`、`cost.Estimate`、`quota.Fetch`。
- `woca/engine v0.4.2` 的 go.mod 已直接依赖 `langgraph/checkpoint/sqlite v0.3.9`。但 `WithCheckpointDir(dir)` 在 host plane **不产生 durable saver**：`agent/agent.go:715-724` 明确「engine core links no database driver; CheckpointDir alone (no injected saver) keeps the in-process saver」，`agentbuild/build.go:340` 只用 `opts.CheckpointSaver`。Corpit 用 `lgcpsqlite.New(dir+"/checkpoints.db", cpserde.NewSerializer())` 构造 saver，经 `WithCheckpointSaver` 注入；这与 `woca/partners/sqlite.Saver` 等价，但不引入 partners 模块及其 LadyM v0.11.0 传导升级。

### 3.2 WoCA 的 MCP client 仍停在 2024-11-05

`mcp/client.go:18` `protocolVersion = "2024-11-05"`、`mcp/client.go:95` initialize、`mcp/streamable.go` `Mcp-Session-Id`、`mcp/sse.go:1` 已自述 deprecated。Corpit 的 `internal/engine/mcp_assembly.go` 经 `WithMCPServerSpecs` 走这条 client 路径。故 Corpit 不能单轨切除 legacy 端点，否则切断自家互连。已向 [ProjAnvil/WoCA#5](https://github.com/ProjAnvil/WoCA/issues/5) 提出升级请求。

### 3.3 看板批准已存在

`web/src/views/TasksView.vue` 的 `approveTask` / `rejectTask`、`TaskDetailDrawer.vue`、`POST /tasks/:id/review` 已实现 `in_review` 批准回流。本轮**不重造 UI**。要做的是把 checkpoint 暂停的 tool approval 接到现有 `/tool-approvals` 与审批卡，使审批跨重启可恢复。20261214 报告 §4 P0-2 中「看板只读、无批准回流」的描述已过时，以本设计为准。

## 4. 设计

### 4.1 MCP 升级（双轨过渡）

**新端点**：`POST /mcp`（Streamable HTTP，stateless，2026-07-28）。

- 每请求从 `_meta` 读 `io.modelcontextprotocol/protocolVersion` 与 `clientCapabilities`。版本不符返回 `UnsupportedProtocolVersionError`。
- 实现 `server/discover`。
- 所有 result 带 `resultType`（默认 `complete`）。
- `_meta` 支持 `traceparent` / `tracestate` / `baggage`（SEP-414）；Corpit 侧只透传进 trace context，不在本轮做全量 OTel exporter。
- 身份不再由 `Mcp-Session-Id` 决定。agent 身份从请求头/内部 session 解析，复用 `SessionManager`，但 session 只作身份缓存，不是协议握手状态。
- `tools/call` 结果保持 `content` 形状，加 `resultType`。

**Legacy 端点**：`/mcp/v1/message`、`/sse` 保留，代码标注 deprecated 与移除条件（WoCA#5 完成）。`initialize` 只在这条路径响应。

**内部 bridgeHandler 不动协议形态**：`AsProviderTools` → `bridgeHandler` 是 woca host plane 的进程内工具面，不走 JSON-RPC。幂等拦截挂在这里（§4.3）。

### 4.2 checkpoint seam 与 approval 持久化

**依赖**：`woca/engine` 升到 v0.4.2。不引入 `woca/partners`，LadyM 保持 v0.6.0。

**Saver**：Corpit 用 woca 的 `cpserde.NewSerializer()` 与 `langgraph/checkpoint/sqlite.New()` 构造 `lgcheckpoint.Saver`，落盘到 `{corp_home}/checkpoints/checkpoints.db`，经 `WithCheckpointSaver` 注入 woca seam。`WithCheckpointDir` 只作 CLI/settings 标记。目录按 corp 隔离可由 `ConfigRoot` 承担。

**Thread 身份**：`WithThreadID` 用稳定键 `agent_id`（每个 agent 一个 thread）。任务级恢复靠 `TaskRun` 与 thread 的关联记录，不把 thread 切成 per-run，避免 `WithStatelessTurns` 下会话语义冲突。

**Interrupt 路径**：`NewWoCAProvider` 从 `WithInterruptHandler(wocaInterruptHandler(...))` 改为 `WithDeferredInterrupts()`。`PendingInterrupts()` 成为 Corpit `ToolApprovalManager` 的权威来源之一；现有 `pending` map 只作进程内快速视图，重启后从 saver 重建。

**映射**：`engine.CardAnswer{Key, Value}` ↔ `ApprovalAnswer{Decisions[callID] = AskDecisionView{Outcome, Grant}}`。`POST /tool-approvals/:id` 解析批准后调用 `Session.Resume` 或 `ResumeFromCheckpoint`。

**看板批准**：`POST /tasks/:id/review` 不变。新增把 checkpoint 暂停事件发布到现有 SSE 审批卡通道（`review_requested` 同族），使暂停在 UI 可见。不新增前端页面。

**恢复**：`RecoverInterruptedRuns` 仍负责 task_runs 扫尾。新增：启动时对每个已 boot agent 调 `PendingInterrupts()`，把跨进程暂停登记为可审批项。两者分工明确，不互相替代。

### 4.3 幂等副作用

**键**：`agent_id + tool + sha256(canonical_args) + turn_id`。`turn_id` 由 woca 的 `WithTurnInterruptHandler` / turn 上下文取得；取不到时退化为 `run_id` 或时间窗键，并在审计标注降级。

**结果缓存**：`idempotency_records` 表（corp DB）存 status（in_flight / done / failed）、result JSON、error、created_at。`bridgeHandler` 执行前查表：done 直接回放；in_flight 返回明确冲突错误；无记录则登记后执行。

**共用**：`handleToolsCall`（外部 HTTP 路径）与 `bridgeHandler`（woca 内部路径）都调同一个 `IdempotentCall` 包装器。权限/限流/审计仍在包装器外层，避免缓存绕过治理。

**不做**：outbox 登记、跨进程分布式锁、幂等键自动过期策略（本轮只加 TTL 清理任务）。

### 4.4 A2A Agent Card

`GET /.well-known/agent-card.json`（及 `GET /api/v1/agent-card` 备用路径）返回只读 JSON：

- corp 身份、name、description、url、version、protocolVersion `1.0`。
- capabilities：streaming=false、pushNotifications=false、stateTransitionHistory=false（本轮无委派）。
- skills：由 `internal/engine/capability.go` 与 MCP 工具注册表派生，含 id / name / description / tags。
- securitySchemes 与 `/.well-known/agent-card.json` 的签名本轮不做。

**不做**：`message/send`、Task/Artifact 映射、signed Agent Card、多租户。

## 5. 测试策略（TDD）

每个功能先写失败测试，再写实现。测试用英文命名与英文断言消息。

- MCP：`server_test.go` 新增 stateless 请求、`server/discover`、`UnsupportedProtocolVersionError`、`resultType`、`_meta` traceparent 透传、legacy 端点不回归。
- checkpoint：provider 层测 saver 接线与 `WithThreadID`；engine 层测 `PendingInterrupts` 跨 session 重建与 `ResumeFromCheckpoint` 驱动；handler 层测审批 resolve 后恢复；`hostplane_rehydrate_test.go`（woca 上游）作为参照用例。
- 幂等：`idempotency_test.go` 测重复调用只执行一次、结果回放、权限/限流仍生效、失败不缓存成 done。
- A2A：handler 测 card 结构、skills 派生、capabilities 声明。

## 6. 侵入度与风险

| 风险 | 处理 |
|---|---|
| woca v0.4.2 升级带来 breaking change | 先跑 `go build ./...` 与 provider 单测；v0.4.2 与 v0.4.1 的 API diff 先核对 |
| `WithDeferredInterrupts` 改变现有同步 approval callback 语义 | 保留 `ToolApprovalManager` 对外 API，内部改异步/持久化；现有 `approval_boundary_test.go` 等必须全绿 |
| `WithStatelessTurns` 与 checkpoint saver 语义冲突 | 用稳定 `WithThreadID(agent_id)` 显式钉住 thread；用 woca 上游 rehydrate 测试作行为基准 |
| 幂等键含 `turn_id`，woca 未暴露时降级 | 降级路径写审计，不静默 |
| MCP 双轨期间两套身份解析 | legacy 用 session，stateless 用 `_meta` + 头；共用 `SessionManager`，不新建协议状态 |

## 7. 非目标

成本记账 / 预算硬停、EventBus 背压、OS 级沙箱、OTel GenAI 全量埋点、A2A 任务委派、水平扩展与多租户。这些留在 20261214 报告后续路线。
