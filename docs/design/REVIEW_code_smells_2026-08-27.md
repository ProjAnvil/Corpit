# Corpit Go 代码坏味道审查报告（2026-08-27）

> 范围：`cmd/` + `internal/` 全部 Go 代码（12,644 条语句，不含 tests/、web/）。
> 工具：`go vet`（0 问题）、`staticcheck`（修复后 0 问题）、人工/agent 双重审查。
> 覆盖率：**69.3% → 96.3%**（语句级，`-coverpkg=./cmd/...,./internal/...` 合并口径）。
> 全量测试：除 2 个改动前即失败的环境依赖 Spike 测试（需真实 Claude CLI）外全部通过。

## 一、已修复（本次提交）

| # | 位置 | 问题 | 修复 |
|---|------|------|------|
| 1 | `internal/engine/engine.go:281` | 死代码：`createAgentFromConfig` 无调用点（U1000） | 删除 |
| 2 | `internal/engine/workspace.go:194-216` | 死代码：`writeDefaultSkill`/`slugify`/`nonAlphaNum` 无调用点 | 删除 |
| 3 | `internal/memory/embedding.go:234` | 死代码：`asChromemEmbeddingFunc` 无调用点 | 删除 |
| 4 | `internal/agent/inner_monologue.go:137,164` | 无参数 `fmt.Sprintf`（S1039） | 改 `WriteString` |
| 5 | `internal/agent/inner_monologue.go:236-243` | **恒为 no-op 的死分支**：`merged.Action = last.Action` 赋回自身，与"最后一块 action 生效"测试契约矛盾 | 删除分支，保留注释 |
| 6 | `internal/engine/event_scheduler.go:465,506` 等 8 处 | **发送者 ID 双标准**：web 前端发人类消息用 `"user"`（web/src/stores/rooms.ts:188），engine 大部分子系统只认 `"human"`——execution/review 阶段路由对 web 人类消息失效、strategy 记错 lastSpoke、prompt 标签显示原始 ID | 新增 `engine.IsHumanSender()`（兼容两种 ID）统一替换 event_scheduler/strategy/scheduler/reply_decide/auto_chat 共 8 处判断；前端后续应统一为 `"human"` 并在 API 层归一 |
| 7 | `internal/engine/scheduler.go` Stop() | **Stop-before-Start 永久阻塞**：`done` 仅由 loop 协程关闭，未 Start 即 Stop 会卡死 `StopAll` | 新增 `loopStarted` 标志 + Stop 与 Start 用 `startMu` 串行化，未启动直接返回 |
| 8 | `internal/engine/orchestration_scheduler.go:818-825` | 无操作 if：两分支都赋 `"SILENCE"` | 删除分支 |
| 9 | `internal/config/paths_test.go`、`config_test.go` | **测试不封闭**：路径断言假设外部未设 `CORPIT_HOME`，CI/本地导出该变量即 12 个测试失败 | 各测试 `t.Setenv("CORPIT_HOME","")` 固定；补 `TestHomeDir_EnvOverride` 覆盖环境变量分支 |

## 二、高严重度（建议尽快处理，未修复）

### H1. 四个 scheduler 平行复制体系（估算 400+ 行纯重复）
- `logCorp` 相同 switch 三份：`scheduler.go:188`、`event_scheduler.go:164`、`auto_chat_scheduler.go:183`（可用 `slog.Logger.Log()` 一行替代）
- Retry callback 构造器三份逐字相同：`event_scheduler.go:813`、`auto_chat_scheduler.go:1101`、`orchestration_scheduler.go:930`
- 失败分发器三份近似：`event_scheduler.go:842` / `auto_chat_scheduler.go:1126` / `orchestration_scheduler.go:954`
- legacy prompt 构建器两份 ~50 行逐字节相同：`scheduler.go:666-714` vs `event_scheduler.go:946-995`
- `WithCorpLogger`/`SetContextAssembler`/生命周期骨架各四份
- `engine.go:1115/1352/1691` 三个 `*ConfigFromSettings` 约 25 行 ×3 重复；`StartGroupChat`/`StartAutoGroupChat`（engine.go:1550-1629）约 40 行重复
- 建议：提取 `corpLogAdapter`、包级 `buildRetryCallback`/`publishAgentFailure`、`applySchedulerSettings` 共享解析、`startGroupChat(kind)`。

### H2. EventDrivenScheduler.Start/Stop 无锁读写共享字段（数据竞态）
`event_scheduler.go:182-210` 直接写 `s.cancel`、append `s.subs`，Stop 无锁遍历。同类竞态在 auto_chat/orchestration 已修复（见各自注释），唯独 event_scheduler 落后。Start 非幂等：重复调用重复订阅、泄漏 idleMonitor。建议照搬 AutoChatScheduler 的锁模式 + 幂等保护。

### H3. AutoChatScheduler 并发触发无 CAS 占位（TOCTOU 双重回复）
`auto_chat_scheduler.go:376` 直接 `SetStatus(Thinking)`；`event_scheduler.go:577` 已用 `CompareAndSwapStatus` 根治同类问题。两条消息并发到达时同一 agent 可能被并发 evaluate、重复回复。

### H4. 错误静默吞掉（无日志）
- `engine.go:1579,1621` 欢迎消息 SendMessage 返回值完全丢弃
- `engine.go:492,1498` `json.Unmarshal(agentRec.Config)` 错误忽略（损坏配置静默零值启动）
- `multicorp.go:200,206` `_ = err` 吞删表错误
- `orchestration_scheduler.go:663,987` `_ = s.decisionRepo.Create(...)`
- `auto_chat_scheduler.go` 十余处 `_, _ =`（social graph / memory 写入）
- `agent/runtime.go:430,488` `go r.memMgr.SyncToFile(context.Background(),...)` 失败完全静默
- `api/handlers/provider_handlers.go:377` `json.Unmarshal(existing.Config)` 错误忽略
- `api/handlers/handlers.go:376,379,457` `templates, _ :=` / `agents, _ :=` DB 错误丢弃（**配额检查被绕过**）

### H5. provider 包级可变全局状态（测试并行数据竞争）
`claude.go:73,82,86` `retryBackoffScale`、`claudeQuerySyncFn`、`claudeQueryFn`；`langchain.go:56` `langchainRetryBackoffScale`。建议改为结构体字段注入。

### H6. uvbridge 错误链无上下文
`uv_manager.go` 15 处裸 `return err`（download/verify/extract 调用链失败无法定位环节）。建议逐层 `fmt.Errorf("...: %w", err)` 包装。

### H7. memory/manager.go Search 的 N+1 fire-and-forget 写库
`manager.go:163-170` 每条搜索结果一个裸 goroutine 逐条 UPDATE accessed_at，错误全丢。建议合并为单条 `UPDATE ... WHERE id IN (...)` + 失败 `slog.Warn`。

## 三、中严重度（摘要）

- **巨型函数**：`engine.go bootAgent` 283 行、`auto_chat_scheduler.go evaluateAgent` 281 行、`event_scheduler.go invokeAgentWithMsgID` 229 行、`mcp/tools_chat.go registerChatTools` 374 行、`api/server.go setupRoutes` 165 行、`handlers.go UpdateAgentSettings` 124 行、`memory/engine_ladym.go NewLadyMEngine` 122 行等
- **深层嵌套**：`gemini.go:226` 7 层、`claude_api.go:169` / `engine_ladym.go:218` 6 层
- **handlers 重复样板**：limit 解析 6 处复制（上限还不一致）、`c.Bind().JSON` 三行样板 19 处、`SearchMessages`/`SearchAllMessages` 近逐行相同
- **context.Background() 滥用**：event_scheduler 6 处、orchestration 2 处、engine.go bootAgent 2 处——Stop 后 goroutine/DB 调用无法取消
- **锁内做 IO**：`orchestration_scheduler.go:676-689` 持锁 ListMembers；`scheduler_registry.go:115-134` StopRoom 持写锁调用阻塞的 Stop()（StopAll 已改为锁外 Stop，StopRoom 违反同一纪律）
- **重复查询**：`auto_chat_scheduler.go:307,346` 同一事件 ListMembers 两次
- **魔法数字**：轮询节奏（500ms/1s/50ms/200ms）、distill 阈值 20、considerThreshold 0.40、上下文条数 10 散布 6 处
- **越层访问**：`scheduler.go:696`、`event_scheduler.go:977` 穿透 ChatRoomManager 直取 agentRepo

## 四、低严重度（摘要）

- `auto_chat_scheduler.go:88,147` `done` 字段只写不读（构造后无人 close）
- `engine.go:1445-1452` 与 InitManagers 重复 wiring；Engine 结构体 40+ 导出字段（god object）
- `engine.go:1464` 孤立重复注释
- `workspace.go:151` yaml.Unmarshal 错误忽略
- `api/handlers/handlers.go:381-389` 配额检查全量拉取 agents O(n)（建议 SQL COUNT）
- 五个 provider 重复实现同构 agent-loop 骨架（建议提取通用 tool-loop 驱动器）
- SSE Flush 错误未检查（ws.go:113、mcp/server.go:349）
- 长提示词硬编码在函数体内（agent/prompt.go:264 92 行字符串拼接）

## 五、覆盖率：基线 → 最终（补测完成）

| 包 | 基线 | 最终 | 备注 |
|---|---|---|---|
| internal/storage/repository | 76.7% | **99.4%** | |
| internal/api | 0.0% | **98.7%** | |
| internal/config | 86.5% | **98.2%** | Windows 分支不可达 |
| internal/mcp | 33.1% | **97.6%** | SSE 断连分支不可控 |
| internal/provider | 62.9% | **97.4%** | 剩余为真实 CLI/HTTP 组合路径 |
| internal/memory | 80.5% | **96.5%** | OpenAIEmbedder.Embed 需真实 API |
| internal/api/handlers | 58.9% | **96.4%** | SSE keepalive/引擎级错误不可 fake |
| internal/engine | 78.5% | **96.1%** | 1h ticker 循环/死代码分支不可达 |
| internal/storage | 71.4% | **95.2%** | 2 条 sql.Open 错误分支不可达 |
| internal/agent/context | 91.7% | **94.7%** | |
| internal/crypto | 76.9% | **94.2%** | 3 条 rand 错误分支不可达 |
| internal/agent | 85.8% | **94.0%** | |
| internal/uvbridge | 49.4% | **92.5%** | GOOS/GOARCH 平台分支不可达 |
| cmd/corpit | 4.8% | **85.3%** | daemonize fork/TTY/main() 不可单测 |
| **全局** | **69.3%** | **96.3%** | 12,175/12,644 语句 |

新增测试文件 49 个（`*_cov*_test.go`、`pv_*`、`mc_*`、`hc_*`、`cm_*`、`rc_*`、`uv_*`、`sched_cov*`、`core_cov*` 等），全部只新建、未改动已有测试；所有涉及 LadyM/记忆引擎的测试显式使用 temp db_path 与 `t.Setenv("CORPIT_HOME", t.TempDir())`，不写真实 `~/.corpit`。

## 六、附注：gofmt 存量漂移

`gofmt -l` 在 HEAD 上即列出 40+ 个文件（如 `internal/engine/eventbus.go`、`internal/mcp/session.go`），主因是 Go 1.19+ 的 gofmt 会重排 doc 注释缩进，而仓库代码格式化于旧版规则。建议：单独一个提交执行全仓 `gofmt -w ./...`，并在 CI 加 `gofmt -l` 检查，避免新旧格式混杂。本次审查未顺手重排，防止与测试补充的大 diff 混淆。
