# DSN_46 实施计划

前置：`docs/design/DSN_46_direct_provider_consolidation.md`（已确认）。
工作区：worktree `/Users/yuhaochen/Documents/codebase/projanvil/Corpit-dsn46`，分支
`dsn46-direct-provider-consolidation`。基线：`go build ./...` 绿，
provider/agent 包测试绿。

每个任务严格 RED → GREEN：先写失败测试并看到它红，再写实现看它绿。

---

## 阶段 1：provider 层

### 任务 1：接入 gemini partner（TDD）

- 文件：`internal/provider/langchain.go`、`internal/provider/langchain_test.go`
- RED：langchain_test.go 新增
  `TestBuildPartnerChatModel_Gemini`：`buildPartnerChatModel("gemini", &QueryOptions{Model: "gemini-2.5-flash"})`
  返回非 nil、无错误。先跑，看到编译失败（`PartnerGemini` 未定义）。
- GREEN：`langchain.go`
  - 常量块（现 38-43 行）加 `PartnerGemini = "gemini"`
  - import 加 `geminipartner "github.com/projanvil/langchain-golang/partners/gemini"`
  - `buildPartnerChatModel` switch 加 `case PartnerGemini: return geminipartner.NewChatModel(modelOpts...), nil`
  - `NewLangChainProvider` 的 partner 必填错误消息与 default 分支错误消息补 gemini
- 验证：`go test ./internal/provider/ -run 'TestBuildPartnerChatModel' -count=1` 绿。

### 任务 2：registry 收敛到 langchain 单入口（TDD）

- 文件：`internal/provider/registry.go`、`internal/provider/pv_registry_test.go`
- RED：`TestListProviders_Empty` 期望从 `>=4` 改为 `== 1`（只剩 langchain）。跑 → 红。
- GREEN：`registry.go` 删除 `r.Register("openai"|"gemini"|"ollama", ...)` 三行。
- 验证：`go test ./internal/provider/ -count=1`（此时直连实现文件仍在但不再注册）。

### 任务 3：删除直连 provider 实现与测试

- 文件（git rm）：
  - `internal/provider/openai.go`、`gemini.go`、`ollama.go`
  - `internal/provider/openai_test.go`、`ollama_test.go`、`pv_openai_test.go`、`pv_gemini_test.go`、`pv_ollama_test.go`
- 用 `go build ./...` 驱动修复残留引用（预期：无生产引用；tests/ 下可能有 fixture 引用）。
- 验证：`go build ./... && go test ./internal/... -count=1`（engine 的 MCP 测试
  60s 超时属正常，允许 `mcpReq` 相关长耗时）。

### 任务 4：provider ping 路径按 partner 默认模型

- 文件：`internal/api/handlers/provider_handlers.go`、`error_branches_cov_test.go`
- 改法：
  - `providerDefaultModel(providerType)` → `providerDefaultModel(providerType, partner)`：
    `langchain` 按 partner 返回默认模型（anthropic→`claude-sonnet-4-5`、
    openai→`gpt-4o`、gemini→`gemini-2.5-flash`、ollama→`llama3`）；
    旧 openai/gemini/ollama/claude-api case 删除，default 返回 `""`。
  - `PingProvider`（存量配置 ping）：从 config JSON 解出 `partner` 传入 opts
    （`json.Unmarshal` 到 `map[string]string`，取 `partner`）。
  - `PingTestProvider`：type=langchain 且无 partner 时直接返回
    `{"ok":false,"error":"partner field required (one of: anthropic, openai, ollama, gemini)"}`；
    type=openai/gemini/ollama 走既有 `Registry.Has` 400 分支（已自然成立）。
- 测试：`TestHCPingTestProvider_DefaultModelsPerType` 的类型列表
  `{"openai","gemini"}` 改为 langchain partner 维度两条（openai / gemini）。
- 验证：`go test ./internal/api/handlers/ -run 'TestHCPingTestProvider|TestPingProvider' -count=1` 绿。

## 阶段 2：engine 迁移

### 任务 5：healDirectEraConfigs（TDD）

- 文件：`internal/engine/backend_heal.go`（新增函数）、
  `internal/engine/backend_heal_test.go`（新增测试）、`internal/engine/engine.go`
- RED：新增 `TestHealDirectEraConfigs`：
  1. 造 `provider_configs` 行 `type=openai`，config JSON 含 `api_key_encrypted`；
     运行 heal → 断言 `type=langchain`、config JSON `partner=openai`、密钥原样。
  2. 造 `agents` 行 `provider=gemini`；运行 heal → 断言 `provider=langchain`、
     config JSON `partner=gemini`。
  3. 再跑一次 heal，断言无变化（幂等）。
- GREEN：`backend_heal.go` 新增 `healDirectEraConfigs(ctx)`：
  - `healDirectProviderConfigs`：type ∈ {openai, gemini, ollama} → 写入
    `partner=<旧type>` 后改 `type=langchain`（沿用 `healProviderConfigs` 的
    UpdateConfig 模式）
  - `healDirectAgentPartners`：provider ∈ {openai, gemini, ollama} →
    `provider=langchain` + config JSON `partner=<旧provider>`（已有 partner 跳过）
  - `engine.go` `StartWithCorpID`：在 `healClaudeEraConfigs(ctx)` **之前**调用
    `e.healDirectEraConfigs(ctx)`。
- 验证：`go test ./internal/engine/ -run 'TestHealDirectEra' -count=1` 绿。

### 任务 6：resolveBackendForAgent 运行时重定向（TDD）

- 文件：`internal/engine/backend_resolve.go` 及其测试
- RED：table 测试加三行：`("openai",...)→("langchain","openai")`、
  `("gemini",...)→("langchain","gemini")`、`("ollama",...)→("langchain","ollama")`。
- GREEN：与 claude/claude-api 重定向同构：在 claude 分支后加
  `case "openai", "gemini", "ollama"`：`partner = agentProvider; agentProvider = "langchain"`
  （带 warn 日志）。
- 验证：`go test ./internal/engine/ -run 'TestResolveBackend' -count=1` 绿。

## 阶段 3：decide 统一

### 任务 7：删除 InnerMonologue，CONSIDER 分支唯一化（TDD）

- 文件：
  - 删：`internal/agent/inner_monologue.go`、`inner_monologue_test.go`、`monologue_parser_test.go`
  - 改：`internal/engine/auto_chat_scheduler.go`、`internal/agent/runtime.go`、
    `internal/provider/decide.go`、`internal/engine/reply_decide_test.go`、
    `internal/agent/agent_cov_test.go`
- RED：确认/新增测试「provider 不实现 ReplyDecider 时 CONSIDER 降级 SILENCE 且不
  panic」——若 reply_decide_test.go 现有 direct-provider 用例已覆盖该语义则改写
  断言，否则新增。
- 改法：
  - `auto_chat_scheduler.go`：删 `monologues` 字段（84 行）与初始化（181 行）、
    `getMonologue`（1415-1423 行）、CONSIDER 的 (b) 分支（612-685 行区域，
    含 `MonologueInput` 组装与 `Deliberate` 调用）；
    `rt.DecideReply` 返回 `!ok` 时：warn 日志 + `record.FinalAction="SILENCE"` +
    `persistDecisionRecord` + return（防御分支，正常不会走到）。
  - `runtime.go` `DecideReply` 注释更新：删除 Claude/direct-API 的过时描述，
    说明 ok=false 现在是纯防御分支。
  - `decide.go` 顶部注释：删除 direct-API providers 走 InnerMonologue 的段落。
  - `agent_cov_test.go` 删除 `NewInnerMonologue` 用例。
- 验证：`go test ./internal/agent/ ./internal/engine/ -count=1` 绿；
  `grep -rn 'InnerMonologue' internal/` 仅剩注释级历史引用（清零或改为历史说明）。

## 阶段 4：CLI / eval / 前端

### 任务 8：CLI setupProvider 收敛

- 文件：`cmd/corpit/commands.go`、`cmd/corpit/cm_helpers_test.go`
- 改法：`providerNames` map 只留 `"langchain": "LangChain"`；不支持错误消息
  `(supported: langchain)`；`--provider` flag help 改为
  `AI provider to configure (langchain)`；setup 流程把 partner 写进 config JSON
  （沿用现 langchain 分支逻辑，若已有 partner 交互则保留）。
- 测试：`TestCmSetupProvider_*` 期望更新。
- 验证：`go test ./cmd/corpit/ -count=1` 绿。

### 任务 9：eval 配置收敛

- 文件：`tests/eval/eval_config.go`
- 改法：`SetProviderEnvVars` 只服务 langchain：`prov=="langchain"` 时按 partner
  设 `LANGCHAIN_API_KEY`（openai partner 额外设 `OPENAI_API_KEY`/`OPENAI_BASE_URL`
  仅在 baseURL 非空时，与 buildPartnerChatModel 的 env 兜底一致）；
  其他 prov 值 no-op + 注释指向 DSN_46。`validateLangChainPartner` 已存在，无需动。
  检查 `tests/eval` 其余对 EVAL_PROVIDER 的消费点，统一 langchain。
- 验证：`go test ./tests/eval/ -count=1` 绿。

### 任务 10：前端收敛

- 文件：
  - `web/src/types/index.ts`：`LangChainPartner = 'anthropic' | 'openai' | 'ollama' | 'gemini'`
  - `web/src/components/AgentSettingsPanel.vue`：`providerLabel` 删 direct 三家；
    `modelPlaceholder` 删 provider 维度、partner 加 `gemini → 'gemini-2.5-flash'`
  - `web/src/views/settings/AISettings.vue`：partner 卡片区加 gemini（样式复制
    openai 卡片，模型提示 gemini-2.5-flash）
  - `web/src/views/settings/ProvidersSettings.vue`：`needsAPIKey` /
    `supportsBaseURL` 删 direct 分支（gemini partner 无需 key：与 ollama 同列
    keyless；`needsAPIKey` 判 `partner !== 'ollama' && partner !== 'gemini'`）
  - i18n `zh-CN.ts` / `en-US.ts`、e2e `fixtures.ts` 与 spec 检查更新
- 验证：`cd web && npx vue-tsc --noEmit` 通过；
  `npx vitest run --pool=threads --maxWorkers=2` 全绿。

## 阶段 5：收尾

### 任务 11：全量验证 + 文档 + 提交

- `go test ./... -count=1`（允许且仅允许预存量失败：
  `TestUpdateCorpMemoryEngine_RemovedEngineTypeFailsFast` 与
  `tests/integration` 的 `SearchHierarchical` 签名不匹配）。
- 验收标准核对（设计文档 §7）：grep `NewOpenAIProvider|NewGeminiProvider|NewOllamaProvider`
  无生产引用。
- `docs/design/DSN_INDEX.md` 加 DSN_46 条目；README / .env.example 复查直连 provider
  残留说明。
- 按任务粒度分 commit，最后请求代码评审。
