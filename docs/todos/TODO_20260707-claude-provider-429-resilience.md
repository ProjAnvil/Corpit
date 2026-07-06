---
id: "20260707-claude-provider-429-resilience"
title: "Claude provider 429 限流诊断与韧性增强（error result: success 根因修复）"
status: done
assignee: lead
priority: P0
created: "2026-07-07"
updated: "2026-07-07"
tags: [provider, claude, resilience, retry, observability, bugfix]
depends_on: []
---

# Claude provider 429 限流诊断与韧性增强

## 背景

用户报告"创建群聊失败"+"agent 拉不了人"。Lead 调查 `~/.corpit/corps/Corpit IT/logs/` 中 2026-07-06 23:34-23:36 日志还原出真相：

- **核心阻断错误**：`agent chat stream: claude stream: Claude Code returned an error result: success` 反复出现（Alice 在群聊 `reply_now` 路径 + 私聊 `direct_reply` stream 路径均中招，今晚 4 次失败）。
- **根因（Lead WebSearch 确认）**：Claude CLI 子进程收到 Anthropic API **429 限流** → CLI 发 `is_error=true, subtype=success`（errors[] 为空时 fallback 到 subtype 字段，而限流场景 subtype 恰为 "success"）的 ResultMessage 优雅退出 → `claude-agent-sdk-golang@v0.2.110/internal/query.go:530-534` 把 ProcessError 替换成 "Claude Code returned an error result: success"。
  - 来源：[claude-agent-sdk-python#1031](https://github.com/anthropics/claude-agent-sdk-python/issues/1031)、[watchdog#135](https://github.com/tomcardoso/watchdog/issues/135)、[foreman#383](https://github.com/jeffrichley/foreman/issues/383)
- **次要因素**：Alice 的 `model=""`（provider.log line 1324 证实）→ 可能让 CLI 发额外请求加速限流。
- **provider 层无重试**：grep 确认 `internal/provider/` 无 retry/backoff/429 处理；现有 `internal/mcp/ratelimit.go` 只管 MCP tool 调用频控，不管 API 429 → 429 直接上抛、agent 回复直接失败。
- **日志缺口**：result message 原始 JSON 未记、QueryStream 不收集 stderr、mcp.log 无 args/result → 无法从日志直接确认 429。

> 另一个 `context canceled`（23:36:16）是用户在前端点"取消"（POST /rooms/:id/cancel → CancelRoom）的正常行为，**非 bug**，本 TODO 不处理。

## Kanban 看板

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    p0[P0: provider 429 重试+诊断日志+model fallback ✅]@{ priority: Very High }
    p1[P1: invite room 上下文改进 ✅]@{ priority: Medium }
```

## 子任务

### [x] P0：provider 429 识别 + 退避重试 + 诊断日志 + model fallback（engineer 批次）

三块都在 `internal/provider/claude.go` 与相邻文件，一次性改完避免互踩。

#### P0-a：429 识别 + 指数退避重试 [x]

- **识别**：error 字符串含 `Claude Code returned an error result`，且 subtype 为 `success`/空/或无法明确归类为"真实业务错误"时，判定为**可重试的限流/瞬时错误**。
- **不重试**：subtype=`error_max_turns`（已达轮次上限，重试无意义）、`error_during_execution` 中含明确非瞬时错误。
- **两条路径都要加**：`QuerySync`（line 237-273）和 `QueryStream`（line 279-323）。
- **策略**：指数退避 + jitter，建议 3 次（如 1s/2s/4s ± 20% jitter）；每次重试记 warn 日志（含 attempt 号、elapsed）。
- **用尽仍失败**：上抛原错误（保留 error 语义，不吞错），但在 error 消息里附上"retried N times"便于诊断。
- 抽一个 `isRetryableClaudeError(err) bool` 与 `withRetry(ctx, op)` helper，避免两条路径重复。

#### P0-b：诊断日志（对齐 QuerySync / QueryStream） [x]

- **QueryStream 的 stderr 收集**：当前 line 282-284 只 `slog.Info` 不积累；改成 QuerySync（line 244-264）同款收集，stream 路径 error 消息也要带 `stderr: ...`。
- **result message 关键字段落盘**：错误路径把 `is_error`/`subtype`/`lastErrorResultText`/`errors[]` 写入 provider.log（level=error），下次能直接确认是不是 429。SDK 未导出这些字段的话，解析 error 字符串或在 transport 层加 hook 均可，engineer 评估最简方式。
- **mcp.log 增强**：`mcp_tool_call` 增记 args（脱敏，剔除 api_key 等）与 result 摘要（截断）。落点可选 `internal/mcp/server.go` 调度层（统一拦截，一次覆盖所有 tool）。

#### P0-c：model 字段空值 fallback [x]

- `internal/provider/claude.go` `NewClaudeProvider`：`opts.Model == ""` 时 fallback 到引擎默认 model（建议提取常量，值取 `internal/engine/seed.go` 的 `claude-sonnet-4-20250514`，或读 config）。
- fallback 发生时记 warn 日志。
- 核查 Alice（agent_id `01KN7DWNP5PNP6ETQ8ZBHSHTWC`）DB 里 model 字段为空的原因（`internal/storage/repository/agent_repo.go`）；如属历史数据遗漏，文档化"创建 agent 必填 model 或走 fallback"。
- **实施结论**：`agent_repo.go` Create/Update 直接读写 `Agent.Model` 列，无额外逻辑；seed.go 的 `defaultRoleTemplates` 对所有角色都有 `DefaultModel: "claude-sonnet-4-20250514"`。Alice model 为空属历史数据遗漏（可能在 model 字段引入前创建，或 config JSON 更新时 model 列未同步）。provider 层 `NewClaudeProvider` 已加 fallback（`opts.Model == ""` → `DefaultClaudeModel` 常量 + warn 日志），代码注释中已文档化。不改动 agents 表 schema。

### [x] P1：invite room 上下文改进（engineer 批次，P0 完成后开）

用户在私聊里让 agent "建群拉人"，agent 调 `corpit_create_room` 建群后，接着调 `corpit_invite_agent` 时常**不带 room_id** → `resolveCurrentRoom`（`internal/mcp/server.go:451-458`）仍返回原对话 room → invite 落到错误 room，触发 `not a member` 或 `room_id is required`。

候选方案（P0 完成后由 designer/engineer 评估，可能轻量到不需 DSN）：
- **A**：强化 `corpit_create_room` 的 tool description 与返回 message，明示"后续 invite/send_message 请显式带返回的 room_id"。
- **B**：引入 per-agent `last_created_room` 短时间窗状态（如 60s 内 invite 不带 room_id 时 fallback 到它）。
- **C**：仅 system prompt 引导（最轻，但最不可靠）。

#### P1 实施记录（engineer → 待 lead 复核）

**最终方案**：A + B 组合（C 不采用，可靠性最低）。

**改动文件**：
- `internal/mcp/server.go` — 新增 `lastCreatedRoomTTL` 常量（60s）、`lastRoomEntry` 类型、`Server.lastCreatedRoom`/`lastRoomMu` 字段、`NewServer` 初始化、`resolveRoomID(sess, args)` 三层 fallback、`setLastCreatedRoom`/`getLastCreatedRoom`（mutex 保护，过期 lazy 清理）。**未触碰** P0 的 `redactArgs`/`truncateString`/`handleToolsCall`/`bridgeHandler` 日志代码（约 line 220-290、463-497、540-590）。
- `internal/mcp/tools_chat.go` — `corpit_create_room` description 加引导句 + 成功 message 改写为 `"Room '<name>' created (id: <B>). You have joined. To invite others or send messages here, pass room_id=<B> explicitly."` + 成功后调 `s.setLastCreatedRoom(sess.AgentID, room.ID)`；`corpit_invite_agent` / `corpit_send_message` / `corpit_get_messages` 的 description 加引导句 + room 解析统一改走 `s.resolveRoomID(sess, args)`。
- `internal/mcp/resolve_room_test.go`（新）— 8 个用例：显式 room_id 优先、currentRoom 优先于 last_created_room、fallback 到 last_created_room（模拟 create→invite 路径）、无 room 报错、TTL 过期+lazy 清理、覆盖更新、per-agent 隔离、并发 8 agent×200 次 create+get 无 race（`-race` 验证）。

**fallback 优先级**：`显式 room_id` > `resolveCurrentRoom`（当前对话 room）> `last_created_room`（60s 内）。`resolveCurrentRoom` 仍优先于 last_created_room，因此 DM 私聊里 invite 不带 room_id 且无 create_room 历史时行为完全不变（向后兼容）。

**原始命令验证输出**：
- `go build ./...` → exit 0
- `go vet ./...` → No issues, exit 0
- `go test ./internal/mcp/ -count=1` → 33 passed, 0 failed, exit 0
- `go test -race ./internal/mcp/ -count=1` → 33 passed, exit 0（无 race）
- `go test ./internal/mcp/ ./internal/engine/ ./internal/agent/ -count=1` → 全绿, exit 0
- `go test -json ./... -count=1` → unique passed=1279, unique failed=0

**设计决策（保守选择，标出待 lead 确认）**：
1. **TTL=60s 硬编码常量**，未做成可配置（保守选择；如需可配待 lead 确认是否引入 config 项）。
2. **last_created_room 仅内存**，Server 重启后丢失（保守选择；agent 流程内通常 create→invite 紧接发生，无需持久化）。
3. **过期采用 lazy 清理**（`getLastCreatedRoom` 读时检测到过期就 delete），不做后台 janitor（保守选择；map 规模 = agent 数，即使全留也不过百级 entry）。
4. **显式 room_id 路径**完全不变（红线遵守：现有 invite/send_message/get_messages 在带 room_id 时语义一字未改）。

**待 lead 确认项**：
- TTL 是否需要做成 config 项（默认建议保持硬编码 60s）。
- 是否需要给 `lastCreatedRoom` 加 cap 或 janitor（默认建议不加）。

#### P1 QA 验证（2026-07-07）— PASS

5 个验收场景全通过（显式优先 / currentRoom 优先 / fallback 到 last_created_room / TTL 过期 / 并发无 race），1280 passed 全套无回归。同族隐患扫描：①create_room 失败不误记 lastCreatedRoom（tools_chat.go:32-42 调用顺序核实）②所有 lastCreatedRoom 读写持 lastRoomMu，无裸读写 ③显式 room_id 向后兼容语义不变（错误消息逐字一致）④leave_room/remove_member/list_members 仍用旧两层 fallback 是有意保留（破坏性操作不应猜 last_created_room）。端到端缺口可接受：room 解析已等价单测覆盖，invite 业务链路是改动前就有的原有状态。

## 验收标准（P0）

- [x] `isRetryableClaudeError` + 退避重试在 QuerySync/QueryStream 两条路径都生效，单测覆盖（mock 返回 "error result: success" 的 transport → 断言重试 N 次后成功 / 用尽后上抛带 "retried" 的错误）。
- [x] QueryStream error 消息含 stderr，与 QuerySync 对齐；单测覆盖。
- [x] result message 关键字段（is_error/subtype/errors）写入 provider.log 错误路径。
- [x] mcp_tool_call 日志含 args/result 摘要（脱敏）。
- [x] `model == ""` 时 fallback 生效（常量 `DefaultClaudeModel = "claude-sonnet-4-20250514"`），Alice 重启后 provider_request 日志的 model 字段非空。
- [x] `go build ./...` / `go vet ./...` exit 0；`go test ./internal/provider/ ./internal/mcp/ ./internal/engine/` 全绿，无回归。
- [x] **验收用原始命令的 exit code / 测试框架 JSON 权威数字**，不信 IDE 缓存或 harness 汇总。

## QA 验证记录（2026-07-07）

**总结论：PASS** —— 7 条验收标准全部通过，P0 收尾。

### 原始命令验证（lead + qa 双重确认，均 exit 0）
| 命令 | 结果 |
|------|------|
| `go build ./...` | Success |
| `go vet ./...` | No issues |
| `go test -count=1 ./...` | 1272 passed / 13 packages |
| `go test -race ./internal/provider/ ./internal/mcp/` | 149 passed，无 race |
| 新增 `claude_retry_test.go` | 26 用例全 PASS |
| 新增 `logging_test.go` | 8 用例全 PASS |

### 非阻断发现项（登记后续跟进，不在本批）
- **[P1-A] QueryStream mid-stream 失败的 delta 重复**：429 场景工程师论断成立（CLI 在 API 层即拒，无内容产出）；但 `error_during_execution` mid-stream 时 callback 可能已发 delta，重试致前端重复显示。现有测试无 mid-stream 用例。建议 stream 路径加 delta buffer 或对已发 delta 的 attempt 禁用重试。
- **[P1-B] `wrapClaudeError` 200ms sleep 在重试路径累积**（3 次 ~600ms + 退避 ~3s）：紧 ctx 可能撑爆致 DeadlineExceeded 优先触发。建议改 channel/WaitGroup 显式 drain。
- **[P2-A] `redactArgs` 不递归 slice 中的 map**：corpit 现有工具无暴露，通用 helper 应支持。
- **[P2-B] `sensitiveArgKeys` 补 `cookie`/`private_key`**：当前 12 个（文档误写 13）。
- **[P3-DOC] 文档计数 13 vs 实际 12**：`claude.go:462` 注释 + 本 TODO 实施记录待更正。
- **[P3-FYI] `claudeQuerySyncFn`/`claudeQueryFn` package-level 可变变量**：测试串行无 race；未来并行测试需改 `atomic.Pointer`。

## 备注

### 根因调研来源（Lead WebSearch）
- [claude-agent-sdk-python#1031](https://github.com/anthropics/claude-agent-sdk-python/issues/1031) — "error result: success" when errors[] empty
- [watchdog#135](https://github.com/tomcardoso/watchdog/issues/135) — CLI 429 → ResultMessage(is_error:true)
- [foreman#383](https://github.com/jeffrichley/foreman/issues/383) — recover from wrapped exception
- [claude-code-action#892](https://github.com/anthropics/claude-code-action/issues/892) — SDK 0.2.27+ crash

### 关键代码位置
- 错误字符串来源：`~/go/pkg/mod/github.com/!proj!anvil/claude-agent-sdk-golang@v0.2.110/internal/query.go:484-534`
- provider stream 错误包装：`internal/provider/claude.go:282-323`（QueryStream）、`237-264`（QuerySync）
- model 注入：`internal/provider/claude.go:107-110`（ClaudeAgentOptions.Model）
- agent model 字段：`internal/agent/profile.go:34`、`internal/storage/repository/agent_repo.go:20`
- invite room 解析：`internal/mcp/tools_chat.go:163-171`、`internal/mcp/server.go:451-458`
- 现有 RateLimiter（仅 MCP tool 频控）：`internal/mcp/ratelimit.go`

### 不做的事
- 不改 claude-agent-sdk-golang（第三方依赖，provider 层包装解决）。
- 不把 `context canceled` 当 bug 处理（用户主动取消的正常行为）。
- P1 暂不开工，等 P0 review。

### 实施记录（engineer → 待 lead 复核）

**改动文件**：
- `internal/provider/claude.go` — 新增 `DefaultClaudeModel` 常量、model fallback、`isRetryableClaudeError`/`parseClaudeErrorSubtype`/`withRetry[T]`/`wrapClaudeError` helper、QuerySync+QueryStream 均包 `withRetry`、QueryStream stderr 收集对齐、error 路径 result message 字段落盘（slog.Error）。SDK 调用通过 package-level 变量 `claudeQuerySyncFn`/`claudeQueryFn` 间接化（白盒测试可替换）。
- `internal/provider/claude_retry_test.go`（新）— 26 个用例：isRetryableClaudeError table-driven、parseClaudeErrorSubtype、withRetry 成功/用尽/非重试/ctx-cancel、QuerySync 重试成功/用尽/非重试、QueryStream 重试用尽+stderr+成功、model fallback。
- `internal/mcp/server.go` — `redactArgs`/`truncateString` helper、`bridgeHandler`+`handleToolsCall` 日志均增记脱敏 args + result_preview（200 字节截断）。
- `internal/mcp/logging_test.go`（新）— 8 个用例：脱敏已知 key/nested/不修改原始/truncate 边界。

**设计决策（保守选择，标出待 lead 确认）**：
1. `isRetryableClaudeError` 对 `error_during_execution` 默认**可重试**（TODO 说"含明确非瞬时错误"时不重试，但无法从 subtype 字符串判定，保守重试）。`error_max_turns` 不重试（明确无意义）。
2. result message 字段收集：SDK 已将 ProcessError 替换为纯字符串（`query.go:530-534` 的 `err = fmt.Errorf(...)`），无法再从 err chain 拿到结构体。采用**解析 error 字符串**提取 subtype（最简方式，TODO 允许 engineer 评估）。
3. 脱敏 key 清单（13 个）：api_key/apikey/key/token/password/passwd/secret/access_token/refresh_token/authorization/auth/credential。如需更窄/更宽清单待 lead 确认。
4. 重试退避参数：3 次（1 初始+2 重试），1s/2s/4s ±20% jitter，每次记 warn 日志。
5. QueryStream 重试：429 场景下 CLI 在 API 层即被拒（流式内容尚未产出），重试不会产生可观测的内容重复——已在代码注释中文档化。

**原始命令验证输出**：
- `go build ./...` → exit 0
- `go vet ./...` → exit 0
- `go test ./internal/provider/ ./internal/mcp/ ./internal/engine/ -count=1` → 776 passed, 0 failed, exit 0
- `go test -json ./internal/provider/ ./internal/mcp/` → 151 passed, 0 failed
- `go test -race ./internal/provider/ ./internal/mcp/` → 149 passed, exit 0
- `go test ./... -count=1` → 1272 passed in 13 packages, exit 0
