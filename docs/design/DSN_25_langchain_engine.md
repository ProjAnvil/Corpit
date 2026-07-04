# LangChain Agent Engine — 可切换的底层 Agent 后端

## 概述

引入第二种 agent engine:除现有的 `claude-agent-sdk-golang`,员工 agent 可选用基于 **langchain-golang**(`github.com/projanvil/langchain-golang`)的 `CreateAgent` 作为底层执行引擎。让用户能按员工切换 agent 所用的 engine,且 Corpit 上层(组织架构 / 群聊 / 记忆 / 任务 / MCP server / skill)不动。

### 核心原则:engine 可切换 + 功能分层保留

- `AIProvider` 接口(DSN_9)是天然的 engine 抽象点。Claude provider(`claude-agent-sdk`)与新增的 `LangChainProvider` 并列实现同一接口,Corpit agent runtime 调用方式不变。
- 业务层(runtime / engine / mcp / skill / api)与 engine 无关 —— 它们活在 `AIProvider` 之上。
- engine 各自保留擅长能力:Claude engine 保留内置工具(Read/Write/Edit/Bash)+ 沙箱 + 审批 + CLI 集成;langchain engine 提供 model-agnostic 抽象(OpenAI/Anthropic/Ollama 同一套 agent loop)+ middleware 生态 + 自定义 state/context。

## 背景

### 现状

`internal/provider/claude.go` 用 `claude-agent-sdk-golang` 跑 agent,享受 SDK 提供的:内置工具(Read/Write/Edit/Bash)、文件沙箱(`SandboxEnforcer`)、工具审批(`PermissionMode: supervised`)、in-process MCP 包装(`CreateSdkMcpServer`,工具暴露为 `mcp__corp__<tool>`)。这些能力 **只有 Claude engine 有**;`openai.go`/`gemini.go`/`ollama.go` 本身就没有(它们不是 Claude CLI)。

### 诉求

- 底层 agent 不再仅绑定 `claude-agent-sdk-golang`。
- 用户能切换每个员工 agent 使用的 engine。
- 保留功能(skill / 业务 tools / 多轮 / 组织协作)。

## 核心设计

### 接入点

新增 `internal/provider/langchain.go`,实现 `AIProvider` + `StreamingProvider`,与 `claude.go`/`openai.go` 并列。`internal/provider/registry.go` 注册 `"langchain"` engine,agent profile 按名选用。

### `LangChainProvider` 结构

- 构造时持有 langchain `language.ChatModel`(由 profile 决定用 anthropic / openai / ollama 哪个 partner 构造)。
- 业务 tools(chat/memory/task)通过 `core/tools.Tool` 注入 `langchain.CreateAgent`,由 `ToolNode` 自动 dispatch。
- skill content 作为 `WithAgentSystemPrompt` 注入(带变量时用 `WithAgentSystemPromptTemplate`)。

### 类型转换层(`internal/provider/langchain_convert.go`)

| Corpit 类型 | langchain-golang 类型 | 说明 |
|---|---|---|
| `ToolDefinition{Name,Description,InputSchema,Handler}` | `core/tools.Tool` | name/desc/schema 直传;Handler 包一层(`(ctx, map[string]any)->(map[string]any,error)` 适配 Tool 调用签名) |
| `ProviderMessage{Role,[]ContentBlock}` | `messages.Message` | text/tool_use/tool_result 三类 block 双向转换 |
| `QueryOptions.SystemPrompt` + skill content | `WithAgentSystemPrompt` / `WithAgentSystemPromptTemplate` | skill 作为 system prompt 注入 |
| `QueryOptions.MaxTurns` | `WithAgentRecursionLimit` | 工具循环上限 |

### 接口实现

- `QuerySync`:转 messages → `CreateAgent(...).InvokeWithState` → 结果转回 `[]ProviderMessage`。
- `QueryStream`:见下方"流式决策"。
- `Name()="langchain"`;`SupportsTools()=true`;`Ping`:底层 ChatModel 轻量调用;`Close`:no-op。

## 流式决策(分阶段)

Corpit 所有 provider 都实现 `StreamingProvider`(Web UI SSE 强依赖逐 token 输出)。但 langchain-golang 的 `CreateAgent` 当前 **只有 `Invoke`,没有 `Stream`** —— `agentruntime/graph` 注释明确写 "No streaming"。

- **Phase 1(本 DSN 范围)**:`QueryStream` 内部调 `Invoke`,完成后整体(或分段伪流式)经 `StreamCallback` 回调。Web UI 对 langchain engine 显示"一次性返回"。功能完整,体验降级。
- **Phase 2(独立立项)**:给 langchain-golang 补 streaming layer(`CreateAgent.Stream` / `StreamEvents`),实现真·逐 token 流式。研究见 `langchain_port/migration_plan/` 的 streaming 设计。完成后 Corpit 这边只需把 `LangChainProvider.QueryStream` 切换到真流式,上层零改动。

## 范围

### Phase 1(本设计)

- ✅ `LangChainProvider` 实现 `AIProvider` / `StreamingProvider`
- ✅ 类型转换层(`langchain_convert.go`)
- ✅ anthropic / openai / ollama 三个 ChatModel 来源
- ✅ skill 注入 + 业务 tools 通过 ToolNode dispatch
- ✅ registry 注册 "langchain";profile 选 engine
- ✅ **前端 agent provider/engine 选择 UI**(`AgentSettingsPanel.vue` + `AgentsView.vue` provider 文本框 → `<select>`,选项来自 `listProviders().available_types`)—— 见 §「前端:agent provider/engine 选择 UI」
- ✅ **`ProvidersSettings.vue` langchain 多 partner 配置**(允许为 langchain 创建多条 config,每条带一个 partner + key,name 互不相同)
- ✅ **provider 配置状态引导**(下拉标注 `has_api_key`,未配 key 的 partner 提示跳转 Provider 设置页)
- ✅ **langchain 的 agent 级 partner(仅 langchain 生效)** —— agent 选 langchain 时,额外选 partner(anthropic/openai/ollama),partner 存进 `agent.config` JSON,运行时按 (langchain, partner) 解密对应 config 的 key。详见 §「partner 选择机制」与 §「前端:agent provider/engine 选择 UI」。
- ✅ **`provider_configs` langchain 允许多条记录**(每条 = 一个 partner 的 config,name 互不相同,如 `langchain-anthropic` / `langchain-openai` / `langchain-ollama`)。表 DDL 仅 `name` 上有 UNIQUE,`type` 无 UNIQUE(`internal/storage/migrations.go:371-378`),天然支持同 type 多条,**不改表结构**。
- ✅ **`providerConfigDTO` 加 `Partner` 字段** + 前端 agent 面板 partner 下拉(选项来自 langchain configs 的 partner 值,去重)—— 见 §「handler / UI 影响」与 §「前端:agent provider/engine 选择 UI」。

### 不做(Phase 1 out of scope)

- ❌ **文件工具(Read/Write/Edit/Bash)+ 沙箱 + 审批** —— Claude engine 独有;需要文件操作的员工选 Claude engine。后续 Phase 可把这套抽成 engine 无关的工具集。
- ❌ **真·逐 token 流式** —— 见流式决策 Phase 2。
- ❌ **Gemini** —— langchain 无 google partner;Gemini 员工仍走现有 `gemini.go`(registry 层:engine=langchain 且 model=gemini → 报错或回退)。
- ❌ **外部 MCP client** —— langchain 无 MCP client;in-process 业务 tools 直接用 ToolNode(不经 MCP 包装,反而更简单)。Corpit MCP server 作为外部 MCP 时,langchain engine 暂不连。
- ❌ **非 langchain provider 的多 partner** —— `claude` / `claude-api` / `openai` / `gemini` / `ollama` 五个 provider 维持「1 type = 1 vendor」语义,不为它们引入 partner 概念(它们本就只有单一 vendor,多 partner 在这些 type 上无意义)。

## `go.mod` 集成

langchain-golang 已在 GitHub 发布 v0.1.0(`github.com/projanvil/langchain-golang`,
tag `v0.1.0` @ commit f4d7d95,首个 public release)。Corpit 直接正式依赖,不使用本地 replace:

	require github.com/projanvil/langchain-golang v0.1.0

实施第一步:`go get github.com/projanvil/langchain-golang@v0.1.0 && go mod tidy`。
若 module proxy 尚未缓存该版本导致拉取失败,fallback 用 `GOPROXY=direct` 走 git fetcher。

## 与现有 DSN 的关系

- **DSN_9(provider_abstraction)**:本设计在 DSN_9 的 `AIProvider` 接口上加第二个 engine 实现,接口不变。
- **DSN_appendix_a(claude_sdk)**:Claude engine 保持不变。
- **DSN_20(agent_mcp_server)**:MCP server 继续作为 Corpit 暴露能力的方式;langchain engine 的 in-process 业务 tools 走 `ToolNode`(不经 MCP 包装),但作为外部 MCP client 连接是 Phase 1 out of scope。
- **DSN_23(sandbox_enforcement)**:沙箱仍由 Claude engine 的 SDK 提供;langchain engine Phase 1 不享受沙箱(后续 Phase 抽象)。

## API key 接入与加密存储

### 背景

用户要求 langchain engine「支持 langchain 的 api key 的接入,并加密存进数据库里」。经 lead 核实:Corpit 现有的加密 / `provider_configs` / handler 体系是 **provider 无关** 的,langchain 直接复用即可 —— CRUD 链路(handler Create/Update/Delete/Get/GetAPIKey)一行都不用改。本节把复用关系、langchain 特有的 partner 选择机制,以及 key → ChatModel 的映射写清楚。

> 结论先行:与 `claude-agent-sdk-golang`(claude / claude-api provider)的 key 链路 **几乎完全一样**。`openai.go` / `claude_api.go` 怎么吃 key,`LangChainProvider` 就怎么吃 key,只是最后一步把 key 交给 `modelconfig.WithAPIKey` 而不是各家原生 SDK 的 `option.WithAPIKey`。

### 存储复用:落 `provider_configs`,走 `crypto.Encrypt`

langchain provider config 复用 `provider_configs` 表,与 openai / claude-api 完全同链路,**不新增加密表**。config JSON 的标准字段约定保持不变:

| 字段 | 含义 | langchain 用法 |
|---|---|---|
| `model` | 模型名 | 如 `claude-sonnet-4-5` / `gpt-4.1` / `llama3` |
| `base_url` | 自定义 endpoint | 可选;空则用 partner 默认 |
| `api_key_encrypted` | RSA-2048 OAEP-SHA256 加密后 base64 | 经 `crypto.Encrypt` 落库 |
| `partner` | **(langchain 专有)** 见下文 partner 选择机制 | `anthropic` / `openai` / `ollama` |

> `partner` 字段仅对 `type=langchain` 的 config 有意义;现有 5 个 provider(claude / claude-api / openai / gemini / ollama)的 config JSON 不含此字段,JSON 解析时缺键即零值,向后兼容。

#### langchain 多 partner:provider_configs 多条记录(不改表结构)

用户决策(Lead 拍板):**仅 langchain type 支持多 partner**,其余 5 个 provider 维持「1 type = 1 vendor」不变。落地方式是 **`provider_configs` 表中 `type="langchain"` 允许多条记录**,每条对应一个 partner:

| id | name | type | config JSON | enabled |
|---|---|---|---|---|
| ... | `langchain-anthropic` | langchain | `{"partner":"anthropic","model":"claude-sonnet-4-5","api_key_encrypted":"..."}` | true |
| ... | `langchain-openai` | langchain | `{"partner":"openai","model":"gpt-4.1","api_key_encrypted":"..."}` | true |
| ... | `langchain-ollama` | langchain | `{"partner":"ollama","model":"llama3","base_url":"http://localhost:11434","api_key_encrypted":""}` | true |

**关键事实**(已核实 `internal/storage/migrations.go:371-378`):`provider_configs` DDL 仅对 `name` 加 UNIQUE 约束,**`type` 列无 UNIQUE**。因此同 type 多条记录天然合法,name 互不相同即可(用户可用 `langchain-{partner}` 或自定义名),**无需任何 schema 变更**。

agent 侧:partner 存进 `agent.config` JSON(键名 `partner`),**不动 agents 表 schema**(`internal/storage/repository/agent_repo.go:22` 已有 `Config string // JSON` 列)。非 langchain agent 不写此键。

#### 录入 → 加密落库 → 运行时解密注入 全链路

langchain 因多 partner,链路分两段:**(A) Provider 设置页为每个 partner 创建一条 langchain config**;**(B) agent 选 langchain + partner,运行时按 partner 解密对应 config 的 key**。

```
=========== (A) Provider 设置页:为每个 partner 创建一条 langchain config ===========
[Web UI: ProvidersSettings.vue,用户为 langchain 配 3 个 partner,各创建一条]
    │  POST /api/providers  {name:"langchain-anthropic", type:"langchain",
    │                         partner:"anthropic", model:"claude-sonnet-4-5",
    │                         api_key:"sk-ant-..."}
    │  POST /api/providers  {name:"langchain-openai",    type:"langchain",
    │                         partner:"openai",    model:"gpt-4.1",
    │                         api_key:"sk-..."}
    │  POST /api/providers  {name:"langchain-ollama",    type:"langchain",
    │                         partner:"ollama",    model:"llama3"}
    ▼
[provider_handlers.go CreateProvider]           ← handler 把 config JSON 当 map 透传
    │  config JSON = {"partner":"anthropic", "model":"...",
    │                  "api_key_encrypted": <crypto.Encrypt(...)>}
    │  ProviderConfigRepo.Create(ctx, pc)   → provider_configs 表
    │   (DDL 仅 name UNIQUE,type 无 UNIQUE → 同 type 多条合法)
    ▼
[provider_configs 表]   3 行 type=langchain,name 互不相同,各带各的 partner + key

=========== (B) agent 配置 + 运行时解密注入 =====================================
[Web UI: AgentSettingsPanel.vue,创建/编辑 langchain agent]
    │  选 provider=langchain → partner 下拉出现(选项 = listProviders().providers
    │   里 type=langchain 的那些 config 的 partner 值,去重)
    │  存 agent.config JSON = {"partner":"openai"}   ← agent 级,非 langchain 无此键
    ▼
[Engine.buildAgentRuntime(ctx, agentRec)]       ← engine.go:565 附近
    │  partner := json.Unmarshal(agentRec.Config)["partner"]   ← 仅 langchain 有值
    │  opts.Partner = partner
    │  apiKey, err := e.resolveProviderAPIKey(ctx, agentRec.Provider, partner)  ← 扩展签名
    │  opts.APIKey = apiKey
    ▼
[Engine.resolveProviderAPIKey(ctx, "langchain", "openai")]   ← engine.go:591-618,扩展
    │  if providerType != "langchain":  ← 其他 provider:忽略 partner,取该 type 第一条 enabled config(行为完全不变)
    │  else (langchain):                ← 遍历 type=langchain 的 configs
    │      匹配 configData["partner"] == "openai" && pc.Enabled
    │      crypto.Decrypt(encKey.PrivateKey, configData["api_key_encrypted"]) → "sk-..."
    │      return "sk-..."
    ▼
[Registry.Create("langchain", tools, opts)]
    │  factory := NewLangChainProvider
    │  opts.APIKey 已是明文(来自 openai partner 的那条 config);opts.Partner="openai"
    ▼
[LangChainProvider 构造]   ← 新增,本 DSN 范围
    │  switch opts.Partner {                                  ← 见 §「partner 字段传递」
    │    case "anthropic":  anthropicpartner.NewChatModel(...)
    │    case "openai":     openaipartner.NewChatModel(...)
    │    case "ollama":     ollamapartner.NewChatModel(...)
    │    default: return error "langchain: partner field required"
    │  }
    │  modelconfig.WithAPIKey(opts.APIKey) + WithBaseURL(opts.BaseURL)
    │  + WithModel(opts.Model) → 选定 partner 的 ChatModel
```

关键点:
- `LangChainProvider` **不自己读 DB、不自己解密**。明文 key 由 `Engine.resolveProviderAPIKey` 按 partner 选对应 config 解密注入 `opts.APIKey`,与 `openai.go` / `claude_api.go` 的吃 key 模式一致。
- **非 langchain provider 行为零变化**:`resolveProviderAPIKey(ctx, "openai", "")` 走 `providerType != "langchain"` 分支,忽略 partner 参数,仍取该 type 第一条 enabled config。
- **agent 级 partner 仅对 langchain 生效**:非 langchain agent 的 `agent.config` 无 `partner` 键,`opts.Partner` 为空串,不影响这些 provider 的构造。

### 运行时注入:key 来源优先级

对齐 `internal/provider/openai.go:29-31` 的兜底逻辑,`LangChainProvider` 构造时:

```go
apiKey := opts.APIKey                       // 1) DB 解密注入(最高优先级)
if apiKey == "" {
    apiKey = os.Getenv("LANGCHAIN_API_KEY") // 2) 环境变量兜底(对齐 openai 的 OPENAI_API_KEY 兜底)
}
```

> 设计取舍:langchain 一个 type 对接 3 个 partner,环境变量名无法按 partner 细分(`ANTHROPIC_API_KEY` 还是 `OPENAI_API_KEY`?)。Phase 1 统一用 `LANGCHAIN_API_KEY` 作为最后兜底;partner 级别的环境变量 fallback 留到 Phase 2。**推荐生产用法**:key 走 DB,环境变量仅用于本地开发快速试通。

空 key 的处理:
- **anthropic / openai partner**:key 为空时,partner 的 HTTP client 不会设置 `x-api-key` / `Authorization` header(见 `partners/{anthropic,openai}/client.go` 的 `if cfg.APIKey != ""` 守卫),请求会因 401 失败 —— `Ping` 会如实返回该错误。
- **ollama partner**:本地 Ollama 通常无需 key;key 为空时同样跳过 header(ollama client 本身不读 `cfg.APIKey`),正常工作。设计兼容此场景。

### key → ChatModel 映射(三个 partner 的构造)

`LangChainProvider` 在构造时根据 partner 选择调用对应的 `NewChatModel`,把 `opts` 透传为 `modelconfig.Option`。以下均为已核实 API 签名(见 `partners/*/chatmodel.go` + `core/modelconfig/config.go`):

```go
// 公共 option 构造(三个 partner 共用)
func buildModelOptions(opts *QueryOptions) []modelconfig.Option {
    var o []modelconfig.Option
    if opts.Model != "" {
        o = append(o, modelconfig.WithModel(opts.Model))
    }
    if opts.APIKey != "" {
        o = append(o, modelconfig.WithAPIKey(opts.APIKey))
    }
    if opts.BaseURL != "" {
        o = append(o, modelconfig.WithBaseURL(opts.BaseURL))
    }
    if opts.MaxTurns > 0 { /* recursion limit 走 CreateAgent option,不在此 */ }
    return o
}
```

三个 partner 的差异化构造:

```go
// 1) anthropic partner —— 默认 model "claude-sonnet-4-5",默认 baseURL api.anthropic.com/v1
import anthropicpartner "github.com/projanvil/langchain-golang/partners/anthropic"
chatModel := anthropicpartner.NewChatModel(buildModelOptions(opts)...)

// 2) openai partner —— 默认 model "gpt-4.1",默认 baseURL api.openai.com/v1
import openaipartner "github.com/projanvil/langchain-golang/partners/openai"
chatModel := openaipartner.NewChatModel(buildModelOptions(opts)...)

// 3) ollama partner —— 默认 model "llama3",默认 baseURL http://localhost:11434;无需 key
import ollamapartner "github.com/projanvil/langchain-golang/partners/ollama"
chatModel := ollamapartner.NewChatModel(buildModelOptions(opts)...) // APIKey 为空时 ollama client 忽略,不报错
```

三个 partner 的 `NewChatModel` 都接受 `opts ...modelconfig.Option`,签名一致,差异仅在默认 model / baseURL。`modelconfig` 提供的可用 option(已核实):`WithModel` / `WithBaseURL` / `WithAPIKey` / `WithTemperature` / `WithMaxTokens` / `WithTimeout` / `WithMaxRetries` / `WithHeader` / `WithExtra` 等。

得到 `language.ChatModel` 后,交给 `langchain.CreateAgent`:

```go
import "github.com/projanvil/langchain-golang/langchain/agents"

agent, err := agents.CreateAgent(
    chatModel,                                   // language.ChatModel —— CreateAgent 第一个参数
    convertedTools,                              // []coretools.Tool —— 见类型转换层
    agents.WithAgentSystemPrompt(opts.SystemPrompt),
    agents.WithAgentRecursionLimit(opts.MaxTurns),
)
```

> `CreateAgent(model language.ChatModel, toolList []coretools.Tool, opts ...AgentOption)` —— model 是位置参数(非 option),三个 partner 的 ChatModel 都实现 `language.ChatModel` 接口,可直接传入。

### partner 选择机制(langchain 多 partner,agent 级)

**问题**:现有 5 个 provider 是「1 type = 1 vendor」,而 langchain 是「1 type = 3 partner(anthropic / openai / ollama)」。需要一个机制让 `LangChainProvider` 知道用哪个 partner 构造 ChatModel。

**用户决策(Lead 拍板)**:**仅 langchain type 支持多 partner(agent 级)**。不同 langchain agent 可用不同 partner;其余 5 个 provider 维持「1 type = 1 vendor」不变。

**候选方案对比**(聚焦 langchain 多 partner 如何落地):

| 方案 | 做法 | 优点 | 缺点 |
|---|---|---|---|
| **A. provider_configs 多条 langchain 记录 + agent.config 存 partner(推荐)** | langchain 允许多条 config(每条带一个 partner + key,name 互不相同);agent 选 langchain 时额外选 partner,存进 `agent.config` JSON | 数据模型扁平:1 config = 1 partner + 1 key,handler 对 config JSON 仍是 flat map 透传;provider_configs DDL 已支持同 type 多条(name UNIQUE,type 无 UNIQUE),**零 schema 改动**;agent 选 partner 与选 provider 是同一层决策,心智一致 | 需 `resolveProviderAPIKey` 扩展 partner 参数;需 `providerConfigDTO` 加 Partner 字段;需前端 agent 面板 partner 下拉(均在本 DSN 范围内) |
| B. 单条 config 嵌套多 key 池 | langchain 仍单条 config,但 config JSON 嵌套 `{"partners":{"anthropic":{key,model}, "openai":{...}}}` | agent 不用选 partner,model 推断或全局共用 | 破坏 handler 对 config JSON 的 flat map 透传(`map[string]string` 解析失败,需改 `map[string]any`);handler/CreateProvider 需认识嵌套结构 → 破坏「provider 无关」;DTO 加密/解密/ping 都要特判嵌套;agent 仍得从全局 config 找 partner,等于把 agent 级 partner 退化回全局 partner |

**推荐:方案 A**。理由:

1. **数据模型扁平,handler 零特判**——`provider_handlers.go` 的 `CreateProvider`(`provider_handlers.go:140-164`)把 config JSON 当 `map[string]string` 透传,只识别 `model`/`base_url`/`api_key_encrypted` 三个标准字段,`partner` 作为新键自动存入。每条 config = 一个 partner + 一把 key,扁平可预测,无需嵌套结构。方案 B 的嵌套会破坏这个 flat map 契约。
2. **零 schema 改动**——已核实 `internal/storage/migrations.go:371-378`,`provider_configs` 表仅 `name` 加 UNIQUE,`type` 无 UNIQUE,同 type 多条记录天然合法。方案 A 在 langchain 上利用这个已有能力,不改任何表。
3. **agent 级 partner 与 agent 级 provider 同层**——agent 选 partner 与选 provider 是同一决策(都在 agent 配置层完成),数据流单向清晰:agent.config.partner → opts.Partner → resolveProviderAPIKey(langchain, partner) → 对应 config 的 key。方案 B 把 partner 决策塞回全局 config,反而割裂了 agent 配置与 partner 的关联。
4. **向后兼容**——现有 5 个 provider 不受影响:它们的 config 不含 `partner` 键,`resolveProviderAPIKey` 对非 langchain type 忽略 partner 参数(行为完全不变);它们的 agent.config 也不写 `partner` 键。

#### partner 字段传递(实施细节)

partner 是 **agent 级(仅 langchain 生效)**。数据流:`agent.config.partner` → `opts.Partner` → `resolveProviderAPIKey(ctx, type, partner)` → 对应 config 的解密 key → `opts.APIKey` + `opts.Partner` → `LangChainProvider` 按 partner 选 ChatModel。

**Phase 1 即采用显式字段 `QueryOptions.Partner string`**(上一轮已定,保持):

- `internal/provider/provider.go` 的 `QueryOptions` 结构新增 `Partner string` 字段,零值 `""`。
- **`Engine.resolveProviderAPIKey` 扩展签名**为 `resolveProviderAPIKey(ctx, providerType, partner string)`(当前签名 `resolveProviderAPIKey(ctx, providerType string)`,engine.go:591-618):
  - `providerType != "langchain"`:**忽略 partner**,按原逻辑取该 type 第一条 enabled config 的 `api_key_encrypted` 解密返回(行为完全不变)。
  - `providerType == "langchain"`:遍历 `type=langchain && enabled` 的 configs,匹配 `configData["partner"] == partner`,取其 `api_key_encrypted` 解密返回。
- **`buildAgentRuntime` 调用处**(engine.go 约 565 行):从 `agentRec.Config` JSON 解出 `partner` → 填 `opts.Partner` → 再调 `resolveProviderAPIKey(ctx, agentRec.Provider, opts.Partner)`。
- `LangChainProvider` 构造时读 `opts.Partner`,据其分派到对应 partner 的 `NewChatModel`。
- **缺省错误**:若 `opts.Partner == ""` 且 type=langchain,构造时返回明确错误 `"langchain: partner field required (one of: anthropic, openai, ollama)"`,不静默回退。这保证可预测性。
- **向后兼容**:这个 `Partner` 字段仅对 `type=langchain` 有意义,其余 5 个 provider 构造时不读此字段,零值 `""` 不影响其行为;`resolveProviderAPIKey` 对非 langchain type 忽略 partner 参数。

> 设计取舍说明:不采用 `Extra map[string]string` 方案。理由——加一个 `string` 字段零成本(零值可用、编译期类型检查、不引入动态访问);而 `map` 是动态反模式(partner 拼错无编译期保护、违背项目「可预测 / Go 类型安全」规范)。"先用 map 再改字段" 是凭空造技术债,直接拍显式字段一步到位。

### handler / UI 影响

| 组件 | 是否需改 | 说明 |
|---|---|---|
| `providerConfigDTO`(`provider_handlers.go:16-26`) | **需加 `Partner string` 字段** | 从 config JSON 解出 `partner` 键,填进 DTO。前端 ListProviders 据此渲染 agent 面板的 partner 下拉(选项 = langchain configs 的 partner 值,去重)。修改:`toProviderDTO`(`provider_handlers.go:45-65`)在解 configMap 时加一行 `dto.Partner = configMap["partner"]`;DTO 结构加 `Partner string \`json:"partner,omitempty"\``。 |
| `provider_handlers.go`(Create/Update/Delete/Get/GetAPIKey) | **不改** | 全部 provider 无关:`CreateProvider`(`provider_handlers.go:140-164`)把 config JSON 当 `map[string]string` 透传(含 `partner` 键自动存入),`Update`/`Delete`/`Get`/`GetAPIKey` 同链路,partner 无需单独处理。langchain 允许多条 name 不同的 config——`provider_configs` 表 `type` 列无 UNIQUE,天然支持(`internal/storage/migrations.go:371-378`)。 |
| `provider_handlers.go`(Ping / PingTest) | **需小改(各 1-2 行)** | `PingProvider`(`provider_handlers.go:370-388`)当前构造 `opts` 时只塞 `Model`/`BaseURL`/`APIKey`,没塞 partner。langchain 的 Ping 会因 `opts.Partner==""` 在 `Registry.Create` → `NewLangChainProvider` 阶段直接报 `"langchain: partner field required"`。需补:从 config JSON 解出 `partner` 塞进 `opts.Partner`(与解 `api_key_encrypted` 同段位置,即 line 370-371 的 configMap 旁边一行 `opts.Partner = configMap["partner"]`)。`PingTestProvider`(`provider_handlers.go:418-449`)同理:在请求体 struct 加 `Partner string \`json:"partner"\`` 字段(与 `APIKey`/`Model`/`BaseURL` 并列),构造 opts 时 `opts.Partner = req.Partner`。**partner 来源是 config JSON / 请求体,与 §「partner 字段传递」一致。** |
| `providerDefaultModel(providerType)` | **维持返回空串结论不变** | 当前 switch 无 `case "langchain"`(见 `provider_handlers.go:402-415`),现有 `default: return ""` 已正确 —— langchain 的默认 model 由 partner ChatModel 各自提供(anthropic→`claude-sonnet-4-5`、openai→`gpt-4.1`、ollama→`llama3`)。`LangChainProvider` 不依赖 handler 层的默认值。**无需新增 case。** |
| 前端 Provider 配置 UI | **Phase 1 范围内** | 见 §「前端:agent provider/engine 选择 UI」:(1) `AgentSettingsPanel.vue` + `AgentsView.vue` 的 provider 字段由文本框改为 `<select>`,选 langchain 时显示 partner 下拉(选项来自 langchain configs 的 partner 值,去重);(2) `ProvidersSettings.vue` 允许为 langchain 创建多条 config(每条选一个 partner),列表展示每条的 partner,同一 partner 不重复创建(前端校验);(3) provider 下拉标注每个 type 是否已配 key(`has_api_key`),选中未配 key 的 partner 时给出跳转 Provider 设置页的引导。 |
| 前端 agent settings API | **需加 `partner?: string` 字段** | `AgentSettings` TS 类型(`web/src/types/index.ts:146-159`)新增 `partner?: string`(可选,仅 langchain 有意义);Go 端 agent settings handler 序列化时把 partner 写进 `agent.config` JSON 的 `partner` 键(agents 表 `Config` 列已存在,`internal/storage/repository/agent_repo.go:22`,**不动表 schema**)。非 langchain agent 此字段为 undefined/空,后端不写 partner 键。详见 §「前端:agent provider/engine 选择 UI」。 |

**`providerDefaultModel` 结论**:维持返回空串结论不变。无需新增 `case "langchain"`,现有 `default: return ""` 已正确。

**`PingProvider` / `PingTestProvider` 结论**:CRUD 链路确实不改;但 Ping / PingTest 必须补 partner 透传(各约 1-2 行),否则 Web UI 的「测试连接」按钮对 langchain provider 会直接报 `"partner field required"`。这与 §「partner 字段传递」的 `opts.Partner` 设计是同一笔账的两端:Engine 实例化 provider 时从 `agent.config` 解 partner 塞 `opts.Partner` 是一处;Ping handler 构造 opts 时从 config JSON / 请求体解 partner 塞 `opts.Partner` 是另一处。

**langchain 多条 config 结论**:`CreateProvider` 对 langchain 允许多次调用(name 互不同),handler 无需特判——它本就只校验 `req.Name`/`req.Type` + registry.Has(type),不限制同 type 的记录数。前端 `ProvidersSettings.vue` 需做「同一 partner 不重复创建」的校验(查 listProviders 已有 langchain configs 的 partner 集合)。

## 前端:agent provider/engine 选择 UI

### 背景

用户原话诉求:「DSN 应该还要拓展,要求前端也要提供 agent 实现(engine)的选择,并且支持不同的 agent 使用什么样的 provider。」

含义:创建/编辑 agent 时,前端要能**选择该 agent 用哪个 provider/engine**(claude / claude-api / openai / gemini / ollama / **langchain**),而不是手敲文本;不同 agent 可以用不同 provider。

### Phase 1 边界(Lead 已拍板,显式写出)

**langchain 的 partner(anthropic/openai/ollama)在 Phase 1 为 agent 级**:agent 选 langchain 时额外选 partner,不同 langchain agent 可用不同 partner;partner 存进 `agent.config` JSON,运行时按 (langchain, partner) 解密对应 config 的 key。其余 5 个 provider 不受影响,仍 1 type = 1 vendor。

由此推导:

- **agent settings API 加 `partner?: string` 字段**(可选,仅 langchain 有意义);`AgentSettings` TS 类型(`web/src/types/index.ts:146-159`)新增 `partner?: string`。Go 端 agent settings handler 序列化时把 partner 写进 `agent.config` JSON 的 `partner` 键。agents 表 `Config` 列已存在(`internal/storage/repository/agent_repo.go:22`),**不动表 schema**。
- **Provider 设置页(`ProvidersSettings.vue`)允许为 langchain 创建多条 config**(每条选一个 partner + 配一把 key,name 互不相同,如 `langchain-anthropic` / `langchain-openai` / `langchain-ollama`)。前端做「同一 partner 不重复创建」的校验。
- **`provider_configs` 表不改 schema**:已核实 `internal/storage/migrations.go:371-378`,`type` 列无 UNIQUE,同 type 多条记录天然合法。
- **agent 表 schema 不改**:partner 走既有 `Config string // JSON` 列。

### 现状(已核实)

1. **`web/src/components/AgentSettingsPanel.vue`**(agent 编辑面板):
   - 已有 `provider` / `model` / `maxTurns` 字段,走 `getAgentSettings` / `updateAgentSettings` API。
   - **Provider 当前是纯文本输入框**(`<input type="text" placeholder="claude">`,line 424-431)—— 这是核心要改的:文本框 → 下拉选择。
   - Model 也是文本框(line 433-440),保持不变(理由见下)。
2. **`web/src/views/AgentsView.vue`**(含「新建 agent」表单 + agent 详情编辑区):
   - **同样存在两处 provider 文本框**:line 737(详情编辑区,与 AgentSettingsPanel 是同一份逻辑的另一处 UI 入口)、line 1017(新建 agent 表单 `newAgent.provider`)。
   - 新建表单 line 309:`newAgent.value.provider = tmpl.default_provider`(从角色模板带出默认 provider),也要兼容下拉。
3. **`web/src/api/client.ts:269-271`**:`listProviders()` 返回 `{ providers: ProviderConfig[]; available_types: string[] }`—— `available_types` 就是所有已注册 provider 类型(langchain 注册后自动出现),直接喂给下拉,**无需硬编码、无需新增前端专属接口**。
4. **`web/src/views/settings/ProvidersSettings.vue`**(Provider 配置页,作下拉模式的对照):
   - 已用 `<select>` + `availableTypes` 做 type 下拉(line 286-293):`<option v-for="t in availableTypes" :key="t" :value="t">{{ typeLabel(t) }}</option>`。
   - `typeLabel(t)`(line 161-170)做类型标签:`openai→OpenAI`、`claude-api→Claude API`、`claude→Claude (Local)`、`gemini→Google Gemini`、`ollama→Ollama`(langchain 注册后需补一条 `langchain→LangChain`)。
   - 列表展示已用 `p.has_api_key` 做密钥状态徽标(line 220)—— 同字段复用到 agent provider 下拉做配置状态引导。
5. **`web/src/types/index.ts:191-201`**:`ProviderConfig` 已含 `has_api_key: boolean`,前端可直接读。

### 设计 A:provider 下拉 + langchain partner 下拉(AgentSettingsPanel + AgentsView)

把 AgentSettingsPanel 的 provider 文本框改为 `<select>`,选项来自 `listProviders().available_types`;**选 langchain 时额外显示 partner 下拉**(agent 级 partner,仅 langchain 生效)。Vue 伪代码(对照 ProvidersSettings 的 type 下拉模式):

```vue
<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { listProviders } from '@/api/client'
import type { ProviderConfig } from '@/types'

const provider = ref('')                          // 已有,v-model 绑定不变
const partner  = ref('')                          // 新增,仅 langchain 用;随 agent.config 持久化
const availableTypes = ref<string[]>([])
const providerConfigs = ref<ProviderConfig[]>([]) // 保留完整 DTO(含 partner 字段)

onMounted(async () => {
  const res = await listProviders()
  availableTypes.value = res.available_types ?? []
  providerConfigs.value = res.providers ?? []
})

// langchain 已配过的 partner 集合(去重)——选项来源
const langchainPartners = computed(() => {
  const set = providerConfigs.value
    .filter(p => p.type === 'langchain' && p.partner)
    .map(p => p.partner as string)
  return [...new Set(set)]
})

// 某 partner 是否已在 Provider 设置页配过 key
function partnerConfigured(p: string) {
  return providerConfigs.value.some(c => c.type === 'langchain' && c.partner === p && c.has_api_key)
}

// 复用 ProvidersSettings.typeLabel 的模式;langchain 注册后补一条
function providerLabel(t: string) {
  const labels: Record<string, string> = {
    openai: 'OpenAI', 'claude-api': 'Claude API', claude: 'Claude (Local)',
    gemini: 'Google Gemini', ollama: 'Ollama', langchain: 'LangChain',
  }
  return labels[t] ?? t
}

// 该 type 是否已在 Provider 设置页配过 key(任一 enabled config 有 key 即算配过)
function isConfigured(t: string) {
  return providerConfigs.value.some(p => p.type === t && p.has_api_key)
}
</script>

<template>
  <label class="text-[11px] text-base-content/40 mb-0.5 block">Provider</label>
  <select
    v-model="provider"
    class="select select-bordered input-sm w-full text-xs"
  >
    <option v-for="t in availableTypes" :key="t" :value="t">
      {{ providerLabel(t) }}{{ isConfigured(t) ? '' : ' (未配置)' }}
    </option>
  </select>

  <!-- 仅 langchain 显示 partner 下拉(agent 级 partner) -->
  <template v-if="provider === 'langchain'">
    <label class="text-[11px] text-base-content/40 mb-0.5 block mt-2">Partner</label>
    <select
      v-model="partner"
      class="select select-bordered input-sm w-full text-xs"
      :required="provider === 'langchain'"
    >
      <option value="" disabled>选择 partner…</option>
      <option v-for="p in langchainPartners" :key="p" :value="p">
        {{ p }}{{ partnerConfigured(p) ? '' : ' (未配置 key)' }}
      </option>
    </select>
    <p v-if="langchainPartners.length === 0" class="text-xs text-warning mt-1">
      尚未配置任何 langchain partner,请先到
      <router-link to="/settings/providers" class="link">Provider 设置页</router-link>
      为 anthropic/openai/ollama 各创建一条 langchain config。
    </p>
  </template>
</template>
```

**partner 的来源与持久化**:partner 选项来自 `listProviders().providers` 里 `type==='langchain'` 的 config 的 `partner` 字段(后端 `providerConfigDTO` 已加 `Partner` 字段,见 §「handler / UI 影响」)。用户选中后,partner 值随 agent settings 一起 PUT,后端写入 `agent.config` JSON 的 `partner` 键(见设计 E)。

**一致性要求**:`AgentsView.vue` 两处 provider 文本框(line 737 详情编辑、line 1017 新建表单)同步改成同一套 `<select>` + langchain partner 下拉;新建表单的 `newAgent.provider = tmpl.default_provider` 不变,下拉会自动选中对应 option。

> 注:`typeLabel` / `providerLabel` 这类映射目前散落在 `ProvidersSettings.vue`,理想做法是抽到 `web/src/utils/` 共享(后续重构项),Phase 1 可先在 AgentSettingsPanel / AgentsView 各复制一份(量很小),保证不阻塞。

### 设计 B:provider / partner 配置状态引导

下拉选项里标注每个 type 是否已在 Provider 设置页配过 key,避免 agent 选了 langchain 某 partner 却因没 key 跑不起来:

- 选项文案(provider 下拉):`providerLabel(t) + (isConfigured(t) ? '' : ' (未配置)')` —— 已配 key 的 type 显示纯净名,未配的加 `(未配置)` 后缀。
- 选项文案(langchain partner 下拉):`partner + (partnerConfigured(p) ? '' : ' (未配置 key)')` —— 某个 partner 已有 enabled config 且带 key 才算配过。
- **选中未配 key 的 type/partner 时**:在 select 下方渲染只读提示条:
  - 文案:「该 engine(或 partner)尚未配置 API Key,前往 Provider 设置页配置。」
  - 链接:跳转 `/settings/providers`(用 `<router-link>` 或 `<a href>`)。
  - 这是**引导而非阻断**:允许用户先选 provider/partner、稍后再去配 key(对应 agent 启动时 `Ping`/`QuerySync` 会如实返回 401/缺 key 错误,错误处理不变)。
- **langchain 的特殊引导**:provider 选中 langchain 且 `langchainPartners.length === 0` 时,提示「尚未配置任何 langchain partner,请先到 Provider 设置页为 anthropic/openai/ollama 各创建一条 langchain config」—— 引导用户先做多 partner 配置(见设计 D)。

### 设计 C:Model 字段(保持文本输入)

Model 保持文本输入框不变,不做下拉。理由:

- 各 provider 的 model 名差异极大(`claude-sonnet-4-5` / `gpt-4.1` / `llama3` / 自定义 baseURL 代理下的任意名),下拉枚举不现实且会很快过期。
- **选 langchain + 某个 partner 时的 placeholder 增强**:动态根据「该 agent 选中的 partner」给 model 输入框合适的 placeholder:
  - partner=anthropic → placeholder 提示 `claude-*`(如 `claude-sonnet-4-5`)
  - partner=openai → placeholder 提示 `gpt-*`(如 `gpt-4.1`)
  - partner=ollama → placeholder 提示 `llama3` / `qwen` 等
  - 未选 partner → placeholder 提示「先选择 partner」
- 实现:从当前 agent 选中的 `partner` ref 取值(而非全局 config),据此切 placeholder。

### 设计 D:ProvidersSettings 的 langchain 多 partner 配置

`ProvidersSettings.vue` 创建/编辑 provider 时,若 `form.type === 'langchain'`,新增一个 partner 下拉(anthropic/openai/ollama),partner 值写入 config JSON(对应后端 §「partner 选择机制」的 `partner` 字段)。**允许为 langchain 创建多条 config**(每条选一个 partner,name 互不相同):

```vue
<label v-if="form.type === 'langchain'" class="form-control w-full">
  <div class="label"><span class="label-text">Partner</span></div>
  <select v-model="form.partner" class="select select-bordered w-full select-sm" required>
    <option value="anthropic">Anthropic (Claude)</option>
    <option value="openai">OpenAI (GPT)</option>
    <option value="ollama">Ollama (本地)</option>
  </select>
  <div class="label-text-alt text-xs text-base-content/50">
    每条 langchain config 对应一个 partner;为不同 partner 创建不同的 config(name 如 langchain-anthropic)。
  </div>
</label>
```

- `form.partner` 随 config JSON 一起 POST 到 `/api/providers`(handler 对 config JSON 当 map 透传,partner 自动存入,handler 不改 —— 见 §「handler / UI 影响」)。
- `typeLabel` 函数补一条 `langchain: 'LangChain'`。
- **同一 partner 不重复创建(前端校验)**:提交前查 `listProviders().providers` 里 type=langchain 的已有 partner 集合,若 form.partner 已存在,前端阻断并提示「该 partner 已有 langchain config(name=xxx),如需修改请编辑那条记录」。后端不做此校验(因 `name` 才是 UNIQUE,partner 重复不违反约束)。
- **列表展示**:langchain 类型行额外展示 partner 值(从 `providerConfigDTO.Partner` 取,见 §「handler / UI 影响」),让用户一眼看到「langchain-anthropic / partner=anthropic / has_key」。
- **name 默认填充建议**:选 partner 后自动填 `form.name = 'langchain-' + form.partner`(用户可改),降低重名概率。

### 设计 E:agent settings API 加 partner 字段

- `AgentSettings` TS 类型(`web/src/types/index.ts:146-159`)**新增 `partner?: string`**(可选,仅 langchain 有意义)。非 langchain agent 不写此字段(undefined → 后端 JSON 序列化时 `omitempty` 不出现)。
- Go 端 agent settings handler 序列化时把 partner 写进 `agent.config` JSON 的 `partner` 键(agents 表 `Config` 列已存在,`internal/storage/repository/agent_repo.go:22`,**不动表 schema**)。反序列化时读 `agent.config["partner"]`。
- agent 启动链路:`buildAgentRuntime` 从 `agentRec.Config` JSON 解出 partner → 填 `opts.Partner` → 调 `resolveProviderAPIKey(ctx, agentRec.Provider, opts.Partner)` 按 partner 匹配 langchain config 解密 key(见 §「partner 字段传递」)。
- **向后兼容**:已有 agent 的 `agent.config` JSON 没有 `partner` 键,反序列化时得到空串,对非 langchain agent 无影响;对 langchain agent 会触发「partner field required」错误(此时引导用户到 agent 面板补选 partner)。
- 这是 Phase 1 「agent 级 partner(仅 langchain)」决策在 API 契约上的直接体现:partner 是 agent 的一等属性,与 provider 同层,而非全局配置。

### 与 DSN_9 / DSN_19 的一致性

- **DSN_9 §9.6**(agent 配置中指定 provider):本设计沿用「agent 配置带 `provider` 字段」的契约,只是把前端从文本框升级为受控下拉;`provider` 字段语义、取值集合(由 registry 决定)不变。langchain 注册后,`available_types` 自动含 `langchain`,DSN_9 的 provider 取值集合自然扩展,**无契约冲突**。新增的 `partner` 字段只对 langchain agent 生效,存在 `agent.config` JSON 的既有 `Config` 列里(非新列),DSN_9 §9.6 的 agent provider 字段语义不变,partner 是 langchain 维度的附加配置,与 §9.6 不冲突。
- **DSN_19(web_frontend)**:本设计遵循 DSN_19 确立的 Vue 3 Composition API + DaisyUI 风格,复用 `listProviders` API(不新增前端专属接口),不改 agent 表结构。`<select select-bordered>` / `typeLabel` / `has_api_key` 徽标均沿用 ProvidersSettings 既有模式,与 DSN_19 的组件一致性要求相符。

### 与 DSN_25 既有章节的衔接

- **接入点**(本章上面):新增 `internal/provider/langchain.go` 实现同一套 `AIProvider`/`StreamingProvider` 接口,key 链路复用,不破坏既有 5 个 provider。
- **`LangChainProvider` 结构**:构造时持有 `language.ChatModel`(由 partner 选择决定具体是 anthropic/openai/ollama 哪个 partner 构造的)—— 本节细化了「由 partner 决定」的机制。
- **registry 注册**:`r.Register("langchain", NewLangChainProvider)` 加在 `NewRegistry` 里,与现有 5 个并列;`Registry.Has("langchain")` 返回 true,handler 的 type 校验自动放行。
- **Phase 1 不做清单**:本节的 partner 选择 / key 加密 **均在 Phase 1 范围内**(是 langchain engine 能跑的前提)。Phase 1 不做清单(文件工具 / 真流式 / Gemini / 外部 MCP)不受影响 —— 本节不扩张范围。

### 实施前置:go.mod 核实(2026-07-02)

**核实结论:Corpit `go.mod` 当前未引入 langchain-golang**(grep `langchain` 零命中)。

已在 §「`go.mod` 集成」中确定方案:正式依赖 GitHub 远端 v0.1.0,无需 `replace`。
此为 T3(engineer 实施)的硬前置条件。已在 T3 任务描述中标注:实施 `LangChainProvider`
前必须先执行 `go get github.com/projanvil/langchain-golang@v0.1.0 && go mod tidy`,
确认 v0.1.0 可被远端拉取并解析。

## 验证

- `go build ./... && go vet ./... && go test ./...` 全绿。
- 接口断言:`_ AIProvider = (*LangChainProvider)(nil)` + `_ StreamingProvider = (*LangChainProvider)(nil)`。
- 单测:tool/message 转换双向;一个端到端 `QuerySync` 用 fake ChatModel 跑通(调 echo tool 返回结果)。
- **partner 路径单测**:
  - `resolveProviderAPIKey(ctx, "langchain", "openai")` 在多条 langchain config 中精确匹配 partner=openai 的那条,返回其解密 key;`resolveProviderAPIKey(ctx, "openai", "anything")` 走非 langchain 分支忽略 partner,行为与旧签名一致。
  - `LangChainProvider` 在 `opts.Partner==""` 且 type=langchain 时返回 `"partner field required"`。
  - 非 langchain provider 构造时 `opts.Partner` 为空串不影响其行为(回归测试,保证向后兼容)。

## 状态

设计完成,待实现(Phase 1)。真·流式依赖 langchain-golang streaming layer(Phase 2,独立研究 —— 见 `langchain_port` 仓库的 streaming 设计文档)。

### 第 4 次全文一致性自检(partner 归属收口)

本轮把 partner 归属从上一轮的「全局单 partner」推翻为「**langchain 多 partner(agent 级);其余 5 个 provider 不变**」。自检结果:

| 检查项 | 结果 |
|---|---|
| 全文无「全局单 partner / 全局唯一 partner / agent settings 不加 partner / agent 级 partner = Phase 2」残留 | ✅ 通过(grep `全局唯一`/`不加 partner` 零命中;剩余 `全局` 命中均为 streaming 的 Phase 2、方案 B 对比描述、或「而非全局配置」的澄清措辞,均正确) |
| partner 归属全文统一为「langchain 多 partner(agent 级),其他 provider 不变」 | ✅ 通过(范围清单、partner 选择机制、partner 字段传递、流程图、handler/UI 表、前端 5 个设计小节、DSN_9 一致性 均统一) |
| `resolveProviderAPIKey` 扩展为 `(ctx, type, partner)` 且非 langchain 忽略 partner | ✅ 通过(partner 字段传递 + 流程图 + 验证单测均明确) |
| `agent.config` JSON 存 partner(不动 agents 表 schema) | ✅ 通过(Phase 1 边界 + 流程图 + 设计 E 均明确) |
| `provider_configs` langchain 多条(name UNIQUE,type 无 UNIQUE,不改表) | ✅ 通过(存储复用表 + 范围清单 + 设计 D + DDL 行号引用) |
| `providerConfigDTO` 加 Partner | ✅ 通过(handler/UI 影响表 + 设计 A 的 partner 选项来源) |
| 前端 agent 面板 partner 下拉(选项来自 langchain configs 的 partner) | ✅ 通过(设计 A) |
| 前端 ProvidersSettings 允许 langchain 多条 + 同 partner 不重复 | ✅ 通过(设计 D) |
| AgentSettings 加 `partner?: string` | ✅ 通过(Phase 1 边界 + 设计 E) |
| Ping partner 透传(partner 来源 config JSON / 请求体) | ✅ 通过(handler/UI 影响表) |
| 加密体系复用 / key 来源优先级(DB→环境变量)/ 三个 partner ChatModel 构造 / 类型转换层 / 流式决策 / go.mod v0.1.0 / Phase 1 不做清单(文件工具/真流式/Gemini/外部 MCP) | ✅ 全部保留未动 |
| 与 DSN_9 §9.6 / DSN_19 不冲突 | ✅ 通过(§「与 DSN_9 / DSN_19 的一致性」已显式声明) |
