# DSN_48: Provider API 风格高级选项 + Agent 级模型参数（temperature）

> 重编号说明：本 DSN 起草时编号为 DSN_47；实施期间另一并行会话产出《DSN_47
> 功能管理入口收敛》spec（Draft），为避免撞号本套让位为 DSN_48。实施 commit
> 信息中的 "DSN_47 T1-T9" 字样即指本 DSN。

状态：已修订（吸收对抗审计 3 MAJOR + 10 MINOR，2026-10-16）
前置：DSN_46（langchain 单引擎 + partner 架构）、DSN_46 erratum `6e62742`（openai
partner 带 BaseURL 自动切 Chat Completions 的启发式）

## 1. 背景与动机

对 cc-switch（farion1231/cc-switch）「Upstream Format」高级设置的调研结论：
其核心是让用户显式选择上游 API 协议（OpenAI Chat Completions / OpenAI
Responses / Gemini Native / Anthropic Messages）。

Corpit 现状的对应面与缺口：

1. **API 风格无显式选择**。openai partner 的 Responses vs Chat Completions 由
   「是否配 BaseURL」启发式决定（`6e62742`）：配了自定义端点一律走
   `/chat/completions`。想对支持 Responses 的自定义网关（新版 vLLM、OpenAI
   代理）显式用 `/responses` 做不到。anthropic/gemini/ollama partner 各只有
   一种原生协议，无需选择。
2. **Temperature 断链**。boot 时 `engine.go:707` 已把
   `profile.Personality.Temperament.Temperature()`（steady=0.3 / balanced=0.6 /
   lively=0.9）填进 `opts.Temperature`，但 langchain 路径的
   `buildModelOptions` 从不传 `modelconfig.WithTemperature`——DSN_46 迁移后
   该参数静默失效（旧直连 provider 是 `>0` 才传的语义）。
3. **temperature 无用户控制面**。当前值完全由性格系统推导，用户无法按 agent
   微调。

## 2. 用户裁决（2026-10-16）

1. **api_style 作为 provider 高级选项接入**：
   - openai partner 无 BaseURL（OpenAI 原生）→ 默认 `responses`
   - openai partner 有 BaseURL（第三方兼容端点）→ 默认 `chat_completions`
   - 显式选择覆盖默认
   - anthropic partner 恒为 Anthropic Messages 协议（无此选项）
2. **temperature 作为 agent 级模型参数**：每个 agent 有自己的 provider 指向
   （N:1，DSN_25 已有）和自己的 temperature 设置（后台以 agent 模型自定义参
   数对象 `model_params` 包装，同为 N:1）。

## 3. 设计

### 3.1 api_style

**存储**：`provider_configs.config` JSON 新可选键：

```json
{"partner": "openai", "api_style": "responses", "api_key_encrypted": "...", "base_url": "..."}
```

合法值：`"responses"` | `"chat_completions"` | 缺省（自动）。

**保存校验**（CreateProvider / UpdateProvider，400）：
- 非 langchain 类型或 partner ≠ openai 的配置带非空 `api_style` → 400
  `"api_style is only valid for the openai partner"`（Create 用请求体 partner；
  **Update 请求体无 partner 字段，校验取存量配置的 partner**）
- 非法枚举值 → 400 `"api_style must be \"responses\" or \"chat_completions\""`

**provider 侧 DTO（MAJOR-1 吸收）**：
- `providerConfigDTO`（provider_handlers.go:16-27）加 `APIStyle string \`json:"api_style,omitempty"\``——List/Get 回显
- `createProviderRequest`（:29-37）加 `APIStyle *string \`json:"api_style,omitempty"\``
- `updateProviderRequest`（:39-44）加 `APIStyle *string \`json:"api_style,omitempty"\``
- **清除语义**（对齐现有 base_url/model 的 `*req.X == "" → delete` 模式，
  provider_handlers.go:233-246）：下拉选「默认（自动）」时前端发送空串
  `api_style: ""`，后端删除该键；nil（键缺省）= 不动
- config JSON 写入沿用既有 Map[String]string 序列化路径

**PingTestProvider 校验位置（MINOR-8 吸收）**：api_style 非法枚举与非
  openai partner → 400（与 type 缺失/非法同一错误形状）；合法则透传 opts，
  位置在 `Registry.Has` 校验之后、`Registry.Create` 之前。

**多行同 (type, partner) 语义（MINOR-6 注明）**：first-match-wins，api_style
跟随被解析的那一行——与 key/baseURL 现语义一致。

**解析优先级**（`buildPartnerChatModel` openai 分支）：
1. `opts.APIStyle` 显式非空 → 采用（`responses`→保持 Responses API；
   `chat_completions`→`WithChatCompletions()`）
2. `opts.BaseURL != ""` → `chat_completions`（现行启发式，保留为兜底）
3. 否则 → `responses`（官方端点）

**流转链**：
- `resolveProviderCredentials` 返回值扩展为
  `(apiKey, baseURL, apiStyle string, err error)`——匹配行时从同一 config JSON
  读 `api_style`（与 key/baseURL 同行原则一致）。**循环内两个 return 点都
  必须带出 apiStyle**（keyless 带 base_url 的提前返回 engine.go:975-977、
  带 key 的返回 :988），防实现只改一处
- `bootAgent`：`opts.APIStyle = apiStyle`
- `QueryOptions` 新增 `APIStyle string`（`""` = 自动）
- `PingProvider`（存量配置 ping）：从 config JSON 读 `api_style` 传入
- `PingTestProvider`：请求体新增可选 `api_style` 字段，校验规则同保存校验
  （type=langchain + partner=openai 才允许；非法枚举 400）

### 3.2 temperature（agent 级 model_params）

**存储**：`agents.config` JSON 新可选对象：

```json
{"model_params": {"temperature": 0.7}, "partner": "openai", ...}
```

**结构**：

```go
// internal/config/config.go
type AgentConfig struct {
    ...
    ModelParams *ModelParamsConfig `json:"model_params,omitempty" yaml:"model_params,omitempty"`
}

// ModelParamsConfig wraps per-agent model sampling overrides. Pointer fields
// distinguish "explicitly set" from "absent"; clearing the UI field removes
// the key, restoring the temperament-derived default. The struct itself is
// a pointer so omitempty works (encoding/json omitempty never fires on a
// bare struct value).
type ModelParamsConfig struct {
    Temperature *float64 `json:"temperature,omitempty" yaml:"temperature,omitempty"`
}
```

**config.AgentConfig ↔ agentConfigJSON 不变量（MAJOR-2 吸收）**：
`config.AgentConfig` 的每个持久化键必须镜像进 handlers 的
`agentConfigJSON`（handlers.go:1484-1498）——漏 agentConfigJSON 一侧 =
UpdateAgentSettings 的 unmarshal→改→marshal→写回 round-trip 静默丢键；漏
AgentConfig 一侧 = boot 读不到。审计发现现存违例：`workspace_scope` 与
`aliases` 已存于 agents.config 但不在 agentConfigJSON 中，**保存 agent 设置
即丢失**（latent bug）。本 DSN 一并修复：把 `WorkspaceScope string` 与
`Aliases []string` 补进 agentConfigJSON（round-trip 保留），并加一条守护
测试（写入含两键的 config → 走一次 UpdateAgentSettings → 断言两键仍在）。

**partner 白名单顺手修复（MINOR-4 吸收）**：handlers.go:1584-1587 的
partner 白名单缺 `gemini`（与本 DSN 改动同函数），一并补上。

**boot 合并规则**（`engine.go` bootAgent，替换现 707 行）：
1. `agentCfg.ModelParams.Temperature != nil` → `opts.Temperature = *该值`（含显式 0）
2. 否则 → `profile.Personality.Temperament.Temperature()`（现状不变）

**接线取舍（显式 0 的传递语义）**：`QueryOptions.Temperature` 保持 `float64`，
`buildModelOptions` 沿用「`>0` 才传 `WithTemperature`」——显式 0.0 与未设等效
（不传该字段，走上游默认）。理由：与旧直连 provider 语义一致；上游对「不传」
与「0」的差异普遍不敏感；避免为极端 case 扩 QueryOptions 面。指针语义仅存在
于存储层（区分「用户清空」与「未设置」）。

**API DTO**（handlers.go）：
- `agentConfigJSON` 加 `ModelParams *modelParamsJSON \`json:"model_params,omitempty"\``
- `agentSettingsDTO` 加 `ModelParams *modelParamsJSON`（回显）与
  `EffectiveTemperature float64`（计算值：显式 > temperament 推导；
  **必须复用 `agent.Temperament(cfg.Personality.Temperament).Temperature()`，
  禁止在 handlers 内联第三份 0.3/0.6/0.9 映射**——MINOR-10 吸收）
- `updateAgentSettingsReq` 加 `ModelParams *modelParamsJSON`（nil = 不动；
  **非 nil 空对象 `{}` = 清空全部模型参数**——MINOR-3/MAJOR-3 吸收）
- 校验：`temperature` 存在时 ∈ [0, 2]，越界 400。范围提示（MINOR-3）：
  anthropic 上游实际限 0–1，UI 在 anthropic partner 下显示提示文案；后端
  校验保持全局 [0,2] 不按 partner 分化（避免 partner 切换后校验语义漂移）

**decide 与 summarization 的外溢面（MINOR-5 记录）**：decide graph 与
summarization middleware 复用同一 chatModel 实例，都继承 temperature——
lively agent（0.9）的历史压缩摘要会带高温，可能劣化摘要质量。这是有意识
接受的决定（同一 agent 人格一致；避免为中间件单独构造低温模型实例的复杂度）。

**清空的线格式钉死（MAJOR-3 吸收）**：前端 temperature 输入为空时**发送
`model_params: {}`（非 nil 空对象）而非省略键**——省略键 = nil = 后端不动 =
旧值永远残留。`{}` → Temperature nil → omitempty 删键 → 恢复性格推导默认。

### 3.3 前端

- **ProvidersSettings.vue**：partner=openai 时显示「API 风格」下拉
  （`默认（按 BaseURL 自动）` / `Responses API` / `Chat Completions`），
  保存进 config JSON `api_style`；其他 partner 隐藏该控件；编辑回显取
  providerConfigDTO 的 `api_style`；选「默认」时发送空串（后端删键）
- **AgentSettingsPanel.vue**：「模型参数」区新增 temperature 输入
  （number，0–2，step 0.1；placeholder 显示 `跟随性格（当前 X.X）`，
  X.X 取后端 `effective_temperature`）；**输入为空时发送 `model_params: {}`**
  （非省略键）；anthropic partner 下显示「Anthropic 上游建议 0–1」提示
- i18n（zh-CN / en-US）同步

### 3.4 CLI

不改。`setupProvider` 的 BaseURL 启发式兜底已覆盖 CLI 路径；api_style 显式
选择属 UI 高级选项（YAGNI）。

## 4. 非目标

- `modelconfig` 其余选项透传（WithHeader / WithTimeout / WithMaxRetries 等）——
  后续按需立项
- 本地路由协议互转（cc-switch routing）——partner×BaseURL 已覆盖「端点说
  什么协议选什么 partner」，无需翻译层
- 模型映射（sonnet/opus/haiku 层级映射）
- provider 级 temperature / max_tokens 等其他模型参数（保持 agent 级，需要时
  扩 ModelParamsConfig 即可）
- `EVAL_API_STYLE`（eval 配置加 api_style 覆盖）——单测已覆盖
  /responses+BaseURL 路径，记为后续可选项
- 修复 heal 的 map[string]string 解析脆弱性（config JSON 含非 string 值时
  unmarshal 失败 → 回写丢全部键，backend_heal.go:71-73）——pre-existing
  技术债，DSN_48 的 api_style 为 string 值不触发，另立 DSN 处理

## 5. 迁移与兼容

- 无 DDL。两个新键（`api_style` / `model_params`）全部可选，旧数据零迁移。
- `6e62742` 的 BaseURL⇒CC 启发式原样保留为兜底；显式 `api_style` 仅在其
  之上提供覆盖能力——已修好的 DeepSeek 场景行为不变。
- `resolveProviderCredentials` 签名变更属 engine 内部（含测试调用点）。

## 6. 测试策略

- **api_style 解析**（provider 包，表驱动 + mock 断言请求路径）：
  显式 responses + BaseURL → `/responses`；显式 chat_completions 无 BaseURL →
  `/chat/completions`；自动两分支（有/无 BaseURL）
- **api_style 校验与回显**（handlers 包）：非 openai partner 带 api_style → 400；
  非法枚举 → 400；合法保存后 List/Get 回显；Update 发空串删键
- **temperature boot 合并**（engine 包，表驱动）：显式 0.7 覆盖 temperament；
  未设 → temperament 推导
- **temperature 接线**（provider 包，mock 断言请求体）：`temperature=0.7` →
  请求体含 `"temperature":0.7`；`0` → 请求体无该字段
- **DTO 校验与回显**（handlers 包）：temperature 2.5 → 400；
  `model_params` 回显与 effective_temperature；`model_params: {}` 清空恢复默认
- **round-trip 守护测试**（MAJOR-2）：agents.config 预置
  `workspace_scope`/`aliases` → 走一次 UpdateAgentSettings → 断言两键仍在
- **前端**：ProvidersSettings 的 api_style 控件显隐、回显与「默认」清空；
  AgentSettingsPanel 的 temperature 输入、placeholder、空输入发送 `{}`

## 7. 验收标准

1. openai + BaseURL + `api_style=responses` → 请求打 `/responses`
2. openai + BaseURL（无 api_style）→ `/chat/completions`（现状不变）
3. openai 无 BaseURL 无 api_style → `/responses`（现状不变）
4. agent 显式 temperature 0.7 → 模型请求体 `temperature=0.7`
5. agent 未设 temperature → 请求体为 temperament 推导值（0.3/0.6/0.9）
6. 非 openai partner 存 api_style → 400；temperature 2.5 → 400
7. api_style 保存后 List/Get 回显；Update 空串删键
8. UpdateAgentSettings 不再丢失 `workspace_scope`/`aliases`
9. 全量 go test（预存量除外）与前端 vitest / vue-tsc --build 全绿
