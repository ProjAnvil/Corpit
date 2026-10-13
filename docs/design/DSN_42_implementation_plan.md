# DSN_42 实施计划:langchain v0.11.0 能力落地

> 依据:[DSN_42_langchain_v011_exploitation.md](DSN_42_langchain_v011_exploitation.md)(spec v2,审计后修订)
> 提交策略:四工作流各自独立提交(W2→W1→W3→W4 顺序;每阶段独立可绿),P5 收尾。
> 修订:v2 吸收 plan 审计 MAJOR×2/MINOR×7——**M1**:ClientGroup 全有全无 ⇒ 每服务单成员 group、mcpToolSource 持切片;**M2**:newLangChainAgent 是包级函数 ⇒ mcpTools 穿签名(含 LangChainReplyGraph 构造点);mcp-go 客户端实际构造(`client.NewStdioMCPClient` 自动 Start / `transport.NewStdio+NewClient`,双重 Start 已证幂等,调用侧勿自调 Initialize);go.mod tidy 列入 P2;DisableParallelToolCalls 生产者=bootAgent 从 agent config JSON 读入 provider opts;summarization 触发阈值=直赋导出字段(无 With* 方法);Engine.Stop 不 Unregister 的既有语义在测试断言中固化;P1 测试迁移含 withLangChainRetry 两个额外用例(:105/:170);P5 加 DSN_40 勘注;types/index.ts 锚点实为 :335。

---

## P1(W2):lcerrors 类型化重试与分类

1. `internal/provider/langchain.go`:`isRetryableLangChainError` 重写为 spec §5.1 判定表(`errors.Is` lcerrors sentinels;保留 `"empty response"` 与 GraphRecursionError 分支);import `core/lcerrors`。
2. `internal/provider/errors.go`:`ErrorCategory` 增 `auth/permission_denied/invalid_request/not_found/context_overflow`(不可重试);`ClassifyError` 增 langchain 分支(`errors.As(*lcerrors.ProviderError)` → Kind 映射 + `IsModelRetryable()` 兜底;`ErrModelServer/Connection`→unknown/retryable)。
3. 测试:`langchain_retry_test.go` 黑名单字符串用例改类型化(构造 `lcerrors.NewProviderError`);`errors` 分类表逐行;既有 DSN_30 事件断言核对(category 新值仅新增路径)。
4. 前端:`web/src/i18n/{zh-CN,en-US}.ts` 补 `chat.error.{auth,permission_denied,invalid_request,not_found,context_overflow}`;`types/index.ts:329 AgentErrorCategory` 联合类型扩充;`rooms_dsn30.spec.ts` 补断言。

**门**:`go test ./internal/provider/`、vitest 相关文件。

## P2(W1):MCP 适配器 + provider 生命周期

1. `internal/provider/langchain_mcp.go`(新):`buildMCPToolSource`——每 spec 建 mcp-go 客户端(stdio:`mcpclient.NewStdioTransport(command, args...)` + env;http:streamable HTTP transport + headers;sse:跳过+warn)→ `mcpadapter.NewClientGroup(ctx, clients, mcpadapter.WithoutElicitation())` → `LoadTools(CacheModeUse)` → **builtin 撞号检查**(名在 `builtinNames` 集即丢弃+warn);单服务失败跳过+warn。
2. `internal/provider/langchain.go`:`NewLangChainProvider` 构造时急切初始化(有 specs 才建);`newLangChainAgent` append 工具(内置在前);`Close()` 关闭 mcpSource(原 no-op 变实)。
3. engine teardown:`RebootAgent`(engine.go:1669-1678)与 `FireAndShutdown` 退场路径、引擎 shutdown 的 agent 下线循环——`Unregister` 前调 `rt.GetProvider().Close()`(幂等防御:provider 侧 once)。
4. `internal/engine/mcp_assembly.go:160-162`:reboot 条件扩 `|| ag.Provider == "langchain"`。
5. 前端:摘 `McpBench.vue:49-51` / `McpServiceCard.vue:100-102` / `McpAssignPanel.vue:19,58` 的 langchain Lock(`providerLock` i18n 清理)。
6. 测试:langchain_mcp 单测(mcp-go in-process 假 server / 手工 echo server:工具注入、撞号丢弃、失败隔离、Close 幂等);teardown 断言(Reboot/Fire 后 fake provider.Close 被调);mcp_assembly langchain reboot 条件用例。

**门**:`go test ./internal/provider/ ./internal/engine/`;前端 type-check。

## P3(W3):corpit_read_url + 混合检索

1. `internal/mcp/tools_web.go`(新):`corpit_read_url`——自抓(15s 超时、1 MiB 上限、`truncated` 标记、仅 http/https),Content-Type 路由 HTML/PDF/原文 loader;注册第七组。
2. `internal/mcp/tool_permissions.go`:`corpit_read_url → {ResourceFile, ActionRead}`(外部读取就近归类,注释说明)。
3. `internal/memory/retriever.go`(新):`ladymRetriever`(**直连 `m.engine.Search`**)、`ftsRetriever`(包 `repo.Search`),两腿 error→空降级;`hybridSearch(ctx, owner, scope, query, limit)` = Ensemble(RRF)每腿 `max(2×limit,20)` → 截断 limit。
4. `internal/memory/manager.go`:`NewManager` 增 `WithHybridSearch(bool)` 选项(默认关);开启时 `Search` 走 hybridSearch 并对融合结果统一执行 accessed_at 异步刷新;`internal/engine/engine.go:249` 构造点透传 `cfg.Features.HybridMemorySearch`。
5. `internal/config/config.go`:`FeaturesConfig.HybridMemorySearch bool \`mapstructure:"hybrid_memory_search"\``;`configs/example.yaml` 注释。
6. 测试:工具(httptest HTML/PDF/超限/超时/scheme 拒绝/RBAC);检索(关=对拍等价、开=FTS 命中向量漏网、单腿故障、accessed_at)。

**门**:`go test ./internal/mcp/ ./internal/memory/ ./internal/config/`。

## P4(W4):中间件与小件

1. `internal/provider/langchain.go`:summarization——`NewSummarizationMiddleware(summarizer)` 挂 `WithAgentMiddleware`;Trigger Messages:20 / Keep Messages:8(按 v0.11 选项 API 设定,若构造期不可设则用其 With* 方法);summarizer:chatModel 单次调用,**overflow 错误原样透传 / 其余降级原文前 2000 字符**。
2. parallel_tool_calls:`QueryOptions.DisableParallelToolCalls *bool`;`newLangChainAgent` 非 nil 时挂 WrapModelCall 中间件 `middleware.WithModelSettings{"parallel_tool_calls": false}`(ollama 无 ToolBinder 自动降级)。
3. `configs/example.yaml`:LangSmith env 注释块。
4. 测试:summarizer 两分支(fakeChatModel 构造 overflow/普通错误)、触发/不触发、settings 注入断言、ollama 降级。

**门**:`go test ./internal/provider/`;`go vet ./...`。

## P5:收尾

1. `make test` 全绿(-race)、vet、覆盖率 ≥95.2%(同口径)、前端 type-check + vitest 全量。
2. spec 状态行更新;DSN_INDEX 登记 DSN_42。

## 风险预案

- **R-client**:mcp-go 客户端构造 API 与预期不符(Start 语义/构造签名)→ 退回 `mcpadapter.New` per-server + 接受 elicitation 中断语义(spec R3 降级,记录偏差)。
- **R-trigger**:summarization 选项 API 无 Trigger 设置位 → 以默认值落地并在 spec 标注「触发面=超长循环」,或按其 API 形态调整。
- **R-close**:teardown 引入未知回归(某 provider Close 有副作用)→ 逐 provider 审查 Close 实现,必要时 teardown 仅对 langchain provider 生效(类型断言)。
