# DSN_46: 直连 provider 合并到 LangChain 单一引擎

状态：已确认（2026-10-15）
前置：DSN_45（Claude Agent SDK 退役，langchain 成为唯一 agent backend）

## 1. 背景与动机

任务「agent 架构选型」的结论：**SDK react agent 做主循环，langgraph StateGraph 做编排，不自建 model↔tools 循环**。

现状与目标的差距：

| 位置 | 现状 | 问题 |
|---|---|---|
| `internal/provider/langchain.go` | `agents.CreateAgent` + summarization 中间件 | 符合目标 |
| `internal/provider/langchain_graph.go` | decide→answer 的 `StateGraph` 编排 | 符合目标 |
| `internal/provider/openai.go`（266 行） | 手写 model↔tools 循环 ×2 | 偏离目标 |
| `internal/provider/gemini.go`（326 行） | 手写 model↔tools 循环 ×2 | 偏离目标 |
| `internal/provider/ollama.go`（341 行） | 手写 model↔tools 循环 ×2 | 偏离目标 |
| `internal/agent/inner_monologue.go`（250 行） | 遗留 decide 阶段，仅直连 provider 使用 | decide 编排分裂为两条路径 |

langchain-golang SDK 的 partner 层已覆盖 anthropic / openai / ollama / **gemini**，
且 `buildPartnerChatModel` + `newLangChainAgent` 已是参数化构造器（model / baseURL /
apiKey 经 `modelconfig` 统一传递）。直连 provider 的差异化能力（BaseURL、环境变量
兜底、工具执行）全部被 SDK 路径覆盖，三份手写循环约 930 行成为纯维护负担。

## 2. 决策

用户于 2026-10-15 确认两項：

1. **方案 B（彻底合并）**：registry 只留 langchain；openai / gemini / ollama
   降级为 langchain 的 partner 配置值。
2. **一并统一 decide 路径**：删除 InnerMonologue，所有 agent 走
   `Runtime.DecideReply` → `LangChainReplyGraph`（StateGraph）。

替代方案 A（直连 provider 内部换 SDK、保留 registry 四入口）被否决：A 完成后三个
直连入口与 langchain 实质同构，合并只是时间问题；一次到位避免中间态。

## 3. 目标架构

```
agent（provider=langchain, config JSON 带 partner）
  └─► ProviderRegistry.Create("langchain", tools, opts)
        ├─ buildPartnerChatModel(partner)     ← anthropic|openai|ollama|gemini
        └─ newLangChainAgent                  ← agents.CreateAgent + middleware
              ├─ 主回答：QuerySync / QueryStream（StreamEvents）
              └─ decide→answer：langgraph StateGraph（ReplyDecider）
```

- registry 单一入口：`langchain`
- 单一 agent 循环：SDK `agents.CreateAgent`
- 单一 decide 编排：`LangChainReplyGraph`（StateGraph），SILENCE 降级契约不变

## 4. 非目标

- `EmbeddingProvider`（hashing/openai/ollama）、`LadyMLLMProvider`、
  `SystemOneBackend`（ollama/typesafe）不动——它们是记忆/决策子系统的 provider
  概念，与 agent provider 无关。
- `resolveProviderCredentials(ctx, "typesafe", ...)` 的 typesafe 决策引擎凭据不动。
- DSN_45 设计文档回填另行处理。

## 5. 迁移设计

### 5.1 存量数据：Go heal（无 DDL）

partner 只能从旧类型名派生（openai 类型 → partner "openai"），先改列再补 JSON 会
丢失信号，因此整个迁移放在幂等 Go heal，沿用 DSN_45 的 `backend_heal.go` 模式：

`healDirectEraConfigs(ctx)`（每次 corp 启动运行，幂等）：

1. **provider_configs**：`type ∈ {openai, gemini, ollama}` 的行 →
   `type='langchain'` + config JSON 写入 `partner=<旧 type>`；密钥
   （`api_key_encrypted`）与 `base_url` 原样保留。重定向后
   `resolveProviderCredentials("langchain", partner)` 直接命中。
2. **agents**：`provider ∈ {openai, gemini, ollama}` 的行 →
   `provider='langchain'` + config JSON 写入 `partner=<旧 provider>`（已有
   partner 则跳过）。model 名不变（partner 命中同一上游 API）。

执行顺序：`healDirectEraConfigs` 在 `healClaudeEraConfigs` **之前**运行
（claude heal 的 `healAgentPartners` 会给空 partner 的 langchain agent 默认
anthropic，必须先让 direct-era agent 带上正确 partner）。

### 5.2 运行时 belt-and-braces

`resolveBackendForAgent`：`agentProvider ∈ {openai, gemini, ollama}` 时重定向为
`langchain` + `partner=<原名>`（与 claude/claude-api 的退役重定向同构，覆盖内存态、
跳过 heal 的旧库、旧写入方）。

### 5.3 provider 层

- `buildPartnerChatModel`：新增 `PartnerGemini` 分支（`geminipartner.NewChatModel`）。
- `SupportedLangChainPartners`：加入 `gemini`。
- `registry.go`：只注册 `langchain`。
- 删除 `openai.go` / `gemini.go` / `ollama.go` 及其测试。

### 5.4 decide 统一

- 删除 `internal/agent/inner_monologue.go`（及其测试）。
- `auto_chat_scheduler.go`：删除 `monologues` map、`getMonologue`、`Deliberate`
  分支，统一走 `rt.DecideReply`。
- `Runtime.DecideReply` 保留接口断言形态（防御非 langchain provider），但注释更新
  为「唯一引擎下恒 ok=true」。
- `ReplyDecider` 的 SILENCE 降级契约（decide 失败永不报错）不变。

### 5.5 API / CLI

- `provider_handlers.go` 的 `providerDefaultModel`：按 partner 返回默认模型
  （anthropic→claude-sonnet-4-5，openai→gpt-4o，gemini→gemini-2.5-flash，
  ollama→llama3）；ping-test 对 langchain 需 partner，缺失时由
  `NewLangChainProvider` 报错并以 `ok:false` 返回明确信息。
- `PingProvider`（存量配置 ping）：从 config JSON 提取 partner 传入 opts。
- `cmd/corpit/commands.go`：`setupProvider` 只支持 `langchain`（partner 进
  config JSON）；`--provider` flag 帮助文本更新。
- `tests/eval` 的 `SetProviderEnvVars` 收敛。

### 5.6 前端

- `types/index.ts`：`LangChainPartner = 'anthropic' | 'openai' | 'ollama' | 'gemini'`。
- `AgentSettingsPanel.vue`：删除 direct provider 分支（providerLabel、
  modelPlaceholder 改 per-partner，加 gemini）。
- `AgentsView.vue`：provider 下拉从 provider configs 派生（DSN_25），收敛后自然
  只剩 langchain 配置；默认模型表 per-partner。
- `AISettings.vue`：partner 选择区加 gemini 卡片。
- i18n 文案与 e2e fixtures 同步。

## 6. 风险与缓解

| 风险 | 缓解 |
|---|---|
| gemini partner 行为差异（function call 形态） | SDK partner 内部归一；TDD 补 langchain gemini 分支测试 |
| 旧库跳过 heal 的 openai 行 | resolveBackendForAgent 运行时重定向兜底 |
| ping-test 无 partner 报错体验 | 返回 ok:false + 「partner field required」原文，前端总是带 partner |
| ollama 无密钥配置 | resolveProviderCredentials 已支持 keyless+base_url 匹配，行为不变 |

## 7. 验收标准

1. `grep -rn 'NewOpenAIProvider\|NewGeminiProvider\|NewOllamaProvider'` 无生产代码引用。
2. registry 只有 langchain；`go test ./...` 除预存量失败外全绿。
3. 存量 openai/gemini/ollama 类型的 provider_configs 与 agents 经启动 heal 后
   provider='langchain' 且 partner 正确，凭据可解析。
4. InnerMonologue 删除后 auto_chat 决策路径唯一，SILENCE 降级契约有测试覆盖。
5. 前端 vitest 全绿、vue-tsc 通过。
