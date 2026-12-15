# 实施计划：基于 WoCA engine 的 OPC 闭环（2026-12-15）

规格：[DSN_55](../design/DSN_55_opc_closure.md)。工作区：`/Users/yuhaochen/Documents/codebase/projanvil/Corpit-opc-closure`，分支 `feat/opc-closure-mcp-checkpoint-a2a`。基线：`go build ./...` 与 `go test ./internal/mcp/... ./internal/engine/... ./internal/api/... ./internal/provider/... -count=1` 全绿。

纪律：每个任务先写失败测试并看到 RED，再写最少实现看到 GREEN。测试名与断言消息用英文。禁止修改 `go.mod` / `go.sum`（除任务 1）。禁止跨任务改他人文件。

## 阶段 A：依赖与 saver（owner: checkpoint）

### 任务 1
- 文件：`go.mod`、`go.sum`
- 改：`github.com/projanvil/woca/engine` 升到 v0.4.2；`go mod tidy`。**不引入 `woca/partners`，LadyM 保持 v0.6.0**（partners 会把 LadyM 拉到 v0.11.0，移除 `IndexCode`，破坏 `internal/memory/engine_ladym.go:216`）。v0.4.2 内建 `WithCheckpointDir` 所需的 sqlite saver。
- 验证：`go build ./...` 通过；`go test ./internal/provider/... -count=1` 通过。若 v0.4.2 有 breaking change，先修 `internal/provider/woca.go` 再继续。

### 任务 2
- 文件：`internal/provider/woca.go`
- 改：`wocaEngineOptions` 增加 `wocaCheckpointOptions(opts)`：用 `lgcpsqlite.New(filepath.Join(dir,"checkpoints.db"), cpserde.NewSerializer())` 构造进程级单例 saver，返回 `engine.WithCheckpointSaver(saver)`、`engine.WithCheckpointDir(dir)`（仅 CLI/settings 标记）、`engine.WithThreadID(agentID)`、`engine.WithDeferredInterrupts()`。dir 从 `opts.ConfigRoot` 或 `$CORPIT_HOME/checkpoints` 解析。`WithDeferredInterrupts` 与 `WithInterruptHandler` 互斥，按 v0.4.2 契约只留前者。新增 direct require `github.com/projanvil/langchain-golang/langgraph/checkpoint/sqlite v0.3.9`。
- 验证：新增 `internal/provider/woca_checkpoint_test.go` 断言 options 含 Saver/ThreadID/Deferred/CheckpointDir；`go test ./internal/provider/... -count=1` 全绿。

### 任务 3
- 文件：`internal/provider/woca.go`、新增 `internal/provider/woca_checkpoint_test.go`
- 改：暴露 `WoCAProvider.PendingInterrupts()` 与 `ResumeFromCheckpoint(ctx, answers)` 的转发，保持 `AIProvider` 接口不变（用能力探测，参照 `Unwrap` 模式）。
- 验证：测试用 fake engine 断言转发调用；`go test ./internal/provider/... -race -count=1` 全绿。

## 阶段 B：MCP 2026-07-28 + 幂等（owner: mcp-idempotency）

### 任务 4
- 文件：`internal/mcp/server.go`、新增 `internal/mcp/server_stateless_test.go`
- 改：`protocolVersion` 升 `"2026-07-28"`；新增 `POST /mcp` stateless 端点（`RegisterRoutes` 内）；`jsonrpcRequest` 加 `Meta map[string]any` 字段。
- 验证：测试 POST stateless 请求返回 `resultType`；`go test ./internal/mcp/... -run TestStateless -count=1` 先 RED 后 GREEN。

### 任务 5
- 文件：`internal/mcp/server.go`、`internal/mcp/server_stateless_test.go`
- 改：`dispatch` 加 `server/discover`；从 `_meta` 读 `io.modelcontextprotocol/protocolVersion` 与 `clientCapabilities`；版本不符返回 `UnsupportedProtocolVersionError`。
- 验证：测试版本匹配/不匹配/缺失三条路径；legacy `initialize` 只在 `/mcp/v1/message` 响应。

### 任务 6
- 文件：`internal/mcp/server.go`、测试文件
- 改：所有 result 带 `resultType`；`_meta` 的 `traceparent` / `tracestate` / `baggage` 透传进 ctx（新增 `traceContextFromMeta`），不改被观察调用；`Mcp-Method` / `Mcp-Name` 头可选读取。
- 验证：测试 traceparent 进入 ctx 且 legacy 测试不回归。

### 任务 7
- 文件：`internal/mcp/server.go`、测试文件
- 改：legacy `/mcp/v1/message` + `/sse` 标注 deprecated 与移除条件（WoCA#5）；`handleInitialize` 保留但只服务 legacy 路由。
- 验证：`go test ./internal/mcp/... -count=1` 全绿（含现有 `mc_*_test.go`）。

### 任务 8
- 文件：新增 `internal/mcp/idempotency.go`、`internal/mcp/idempotency_test.go`
- 改：`IdempotentCall` 包装器：键 `agent_id + tool + sha256(canonical_args) + turn_id`；查 `idempotency_records`，done 回放、in_flight 冲突、无记录登记后执行；失败不写 done。
- 验证：测试重复调用只执行一次、结果回放、in_flight 冲突、失败不缓存。

### 任务 9
- 文件：新增 `internal/storage/repository/idempotency_repo.go`、`internal/storage/migrations.go`
- 改：`idempotency_records` 表 + 版本化 DDL（单库 Version 34 / corp V28，按 `migrations.go` 现有编号递增）；repo 提供 `Get` / `InsertInFlight` / `Finish` / `DeleteExpired`。
- 验证：`go test ./internal/storage/... -count=1` 全绿；repo 单测覆盖 in_flight→done 与过期清理。

### 任务 10
- 文件：`internal/mcp/server.go`、`internal/mcp/idempotency_test.go`
- 改：`bridgeHandler` 与 `handleToolsCall` 调用 `IdempotentCall`；权限/限流/审计保持在包装器外层；`turn_id` 从 ctx 取，取不到降级为 `run_id` 并写审计。
- 验证：`go test ./internal/mcp/... -count=1` 全绿；现有 `server_observer_test.go` 不回归。

## 阶段 C：checkpoint / approval 持久化（owner: checkpoint）

### 任务 11
- 文件：`internal/engine/tool_approval.go`、新增 `internal/engine/tool_approval_persist_test.go`
- 改：`ToolApprovalManager` 增加 `ProviderResume` 接口注入；`ListPending` 合并内存 `pending` 与 provider `PendingInterrupts()`；`Resolve` 在批准时调用 `Resume` / `ResumeFromCheckpoint`。`CardAnswer` ↔ `ApprovalAnswer` 映射单独函数。
- 验证：测试跨进程重建的 pause 出现在 `ListPending`；批准触发 resume；现有 `approval_boundary_test.go` 全绿。

### 任务 12
- 文件：`internal/api/handlers/approval_handlers.go`、新增 `approval_resume_test.go`
- 改：`ResolveToolApproval` 保持请求体不变，内部走持久化路径；新增 `GET /tool-approvals/interrupts`（可选）暴露 checkpoint 暂停视图。
- 验证：`go test ./internal/api/handlers/... -count=1` 全绿。

### 任务 13
- 文件：`internal/engine/boot.go`、`internal/engine/tool_approval.go`
- 改：agent boot 完成后调 `PendingInterrupts()`，把跨进程暂停登记为可审批项并发布 SSE 事件（复用 `review_requested` 同族通道）。
- 验证：`boot_api_test.go` 与 `ws_task_runs_test.go` 不回归；新增测试断言重启后暂停可见。

### 任务 14
- 文件：`web/src/` 下审批卡相关组件（仅接线，不重造 UI）
- 改：持久化的暂停项沿用现有 `ToolApprovalCard` / `/tool-approvals` 通道显示；`in_review` 批准回流不改动。
- 验证：`npx vitest run` 与 `npx vue-tsc --build` 通过。

## 阶段 D：A2A Agent Card（owner: a2a-card）

### 任务 15
- 文件：新增 `internal/api/handlers/a2a_handlers.go`、`a2a_handlers_test.go`
- 改：`AgentCard` 结构（name/description/url/version/protocolVersion/capabilities/skills/securitySchemes）；skills 由 `internal/engine/capability.go` 与 `mcp.Server.ListTools()` 派生。
- 验证：测试 card 结构、skills 非空、capabilities 三项为 false。

### 任务 16
- 文件：`internal/api/server.go`
- 改：挂 `GET /.well-known/agent-card.json` 与 `GET /api/v1/agent-card`，只读，不做委派。
- 验证：`go test ./internal/api/... -count=1` 全绿；curl 本地起服务返回合法 JSON。

## 阶段 E：验证（owner: 主代理）

### 任务 17
- `go build ./...`、`go vet ./...`、`go test ./... -count=1`、`go test -race ./internal/... -count=1`。
- `make test-e2e`、`make test-eval-harness`、`npx vitest run`、`npx vue-tsc --build`。
- 对照计划做两段式评审（规格符合度、代码质量）。
- 验证：全部通过；Critical 级问题清零。

## 并行边界

| owner | 独占文件 |
|---|---|
| checkpoint | `go.mod`/`go.sum`、`internal/provider/woca.go`、`internal/engine/tool_approval.go`、`internal/engine/boot.go`、`internal/api/handlers/approval_handlers.go`、`web/src/` 审批卡 |
| mcp-idempotency | `internal/mcp/*`（全部）、`internal/storage/migrations.go`、新增 `internal/storage/repository/idempotency_repo.go` |
| a2a-card | 新增 `internal/api/handlers/a2a_handlers.go`、`internal/api/server.go`（仅加两行路由） |

共享文件只允许一处改：`internal/api/server.go` 归 a2a-card；`internal/storage/migrations.go` 归 mcp-idempotency。任一 owner 需要改他人文件时，先报告主代理。
