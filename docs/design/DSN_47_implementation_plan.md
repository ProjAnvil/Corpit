# DSN_47 实施计划

前置：`docs/design/DSN_47_provider_api_style_and_agent_temperature.md`（已吸收
对抗审计）。在 main 上直接实施（小改动面，不开 worktree；每任务独立 commit，
出问题可逐个 revert）。

每个任务严格 RED → GREEN。验收标准编号（#1-#9）对应设计文档 §7。

---

## 阶段 1：provider 层

### 任务 1：QueryOptions.APIStyle + resolveAPIStyle 三级解析（TDD）

- 文件：`internal/provider/provider.go`、`internal/provider/langchain.go`、
  `internal/provider/langchain_test.go`
- **RED-A（纯函数表驱动）**：`langchain.go` 提取纯函数
  `resolveAPIStyle(opts *QueryOptions) string`（返回 "responses" 或
  "chat_completions"；三级：显式 chat_completions > 显式 responses >
  BaseURL 非空 → chat_completions > 默认 responses）。测试表驱动覆盖 5 组：
  1. `APIStyle:"responses"` + BaseURL → "responses"（显式压启发式，验收 #1）
  2. `APIStyle:"chat_completions"` 无 BaseURL → "chat_completions"
  3. 无 APIStyle + BaseURL → "chat_completions"（现状，验收 #2）
  4. 无 APIStyle 无 BaseURL → "responses"（现状，验收 #3——此前零覆盖）
  5. 空 APIStyle + BaseURL → "chat_completions"（空串=自动）
- **RED-B（黑盒路径断言，唯一有区分度的）**：复用既有 httptest 模式
  （langchain_test.go:852）：BaseURL 指向 mock + `APIStyle:"responses"` →
  Invoke → 断言 `gotPath == "/responses"`（mock 返回 Responses 形状）。
  **不要写「无 BaseURL 显式 CC」的路径断言测试**——无法指向 mock 会打真实
  OpenAI 端点（审计 MAJOR-1）。
- **RED-C（构造期校验）**：`TestNewLangChainProvider_InvalidAPIStyle_ReturnsError`
  ——`APIStyle:"bogus"` 构造返回错误（与 partner 校验测试同模式，
  langchain_test.go:108/:114 附近）。
- GREEN：
  - `provider.go` QueryOptions 加 `APIStyle string`（注释："" = 自动；
    "responses"|"chat_completions" 仅 openai partner 消费）
  - `langchain.go`：`resolveAPIStyle` 纯函数 + openai 分支消费
    （`resolveAPIStyle(opts) == "chat_completions"` → `WithChatCompletions()`）；
    `NewLangChainProvider` 对非法 APIStyle 构造期报错
- 验证：`go test ./internal/provider/ -run 'TestBuildPartnerChatModel|TestResolveAPIStyle|TestNewLangChainProvider' -count=1` 绿
  （既有自动分支测试仅 :852 一个路径断言，RED-A #3/#4 补齐其缺口）

### 任务 2：temperature 接线（TDD）

- 文件：`internal/provider/langchain.go`、`internal/provider/langchain_test.go`
- RED：新增 `TestBuildPartnerChatModel_TemperatureForwarded`：mock 记录请求
  body；`QueryOptions{Temperature: 0.7, ...}` → 断言请求 JSON 含
  `"temperature":0.7`；`Temperature: 0` → 断言请求体无 temperature 键
- GREEN：`buildModelOptions` 加：
  `if opts.Temperature > 0 { o = append(o, modelconfig.WithTemperature(opts.Temperature)) }`
- 验证：同上测试命令绿；全包 `go test ./internal/provider/ -count=1` 绿

## 阶段 2：engine 层

### 任务 3：resolveProviderCredentials 扩展 + bootAgent 接线（TDD）

- 文件：`internal/engine/engine.go`、`internal/engine/provider_apikey_partner_internal_test.go`、
  `internal/engine/core_cov2_test.go`、`internal/engine/bootagent_*_test.go`
- RED：`provider_apikey_partner_internal_test.go` 加用例：langchain+openai
  配置带 `api_style: responses` → `resolveProviderCredentials(ctx, "langchain", "openai")`
  第三返回值为 "responses"；无键 → ""
- GREEN：
  - `resolveProviderCredentials` 签名改
    `(apiKey, baseURL, apiStyle string, err error)`；**循环内两个 return 点**
    （keyless+base_url 提前返回约 :975-977、带 key 返回约 :988）都带出
    `configData["api_style"]`
  - `bootAgent`（:819 调用点）：`opts.APIStyle = apiStyle`
  - `ResolveTypeSafeAPIKey`（:938）与 memory KeyResolver 闭包（:1631-1633）
    适配（`_, _, _, err` 或忽略）
  - 全部测试调用点机械适配（~25 处，编译器驱动）
- 验证：`go test ./internal/engine/ -run 'TestResolveProviderCredentials|TestHeal|TestBootAgent' -count=1` 绿

### 任务 4：AgentConfig.ModelParams + boot 合并（TDD）

- 文件：`internal/config/config.go`、`internal/engine/engine.go`、
  `internal/engine/bootagent_wiring_internal_test.go`
- RED：boot 合并表驱动测试（复用 bootagent wiring 测试环境）：
  1. agent config `{"model_params":{"temperature":0.85}}` → 构造出的
     provider opts `Temperature == 0.85`
  2. 无 model_params + temperament lively → `Temperature == 0.9`（现状）
  3. `{"model_params":{"temperature":0}}` → `Temperature == 0`（显式 0 =
     不传，走上游默认）
- GREEN：
  - `config.go`：`AgentConfig` 加
    `ModelParams *ModelParamsConfig \`json:"model_params,omitempty" yaml:"model_params,omitempty"\``
    与 `type ModelParamsConfig struct { Temperature *float64 \`json:"temperature,omitempty" yaml:"temperature,omitempty"\` }`
    （含注释：指针区分显式/未设）
  - `engine.go:707` 改：
    ```go
    temperature := profile.Personality.Temperament.Temperature()
    if agentCfg.ModelParams != nil && agentCfg.ModelParams.Temperature != nil {
        temperature = *agentCfg.ModelParams.Temperature
    }
    ```
    填入 `opts.Temperature`
- 验证：`go test ./internal/engine/ -run 'TestBootAgent' -count=1` 绿

## 阶段 3：handlers 层

### 任务 5：agent settings DTO + round-trip 守护（TDD）

- 文件：`internal/api/handlers/handlers.go`、`internal/api/handlers/handlers_test.go`
- RED：
  1. 守护测试：预置 agents.config 含 `workspace_scope` 与 `aliases` →
     PATCH `/api/v1/agents/:id/settings`（只改 max_turns）→ GET 回读 +
     直查 DB → 断言两键仍在（当前必红——MAJOR-2 latent bug）
  2. temperature 校验：PATCH `{"model_params":{"temperature":2.5}}` → 400
  3. 回显：PATCH `{"model_params":{"temperature":0.7}}` → GET 断言
     `model_params.temperature == 0.7` 且 `effective_temperature == 0.7`；
     无 model_params + steady → `effective_temperature == 0.3`
- GREEN（handlers.go）：
  - `agentConfigJSON` 加 `ModelParams *modelParamsJSON`、**补
    `WorkspaceScope string` 与 `Aliases []string`**（MAJOR-2 修复）
  - `type modelParamsJSON struct { Temperature *float64 \`json:"temperature,omitempty"\` }`
  - `agentSettingsDTO` 加 `ModelParams *modelParamsJSON` 与
    `EffectiveTemperature float64`（计算复用
    `agent.Temperament(cfg.Personality.Temperament).Temperature()`，禁内联映射）
  - `updateAgentSettingsReq` 加 `ModelParams *modelParamsJSON`（nil=不动，
    `{}`=清空）；UpdateAgentSettings round-trip 写回 model_params；
    校验 temperature ∈ [0,2] 否则 400
  - partner 白名单（:1584-1587 附近）补 `gemini`（MINOR-4）
- 验证：`go test ./internal/api/handlers/ -run 'AgentSettings' -count=1` 绿
  （放宽正则以覆盖 TestGetAgentSettings_* / TestHCUpdateAgentSettings_* 系列——
  审计 MINOR-3；注意新 RED 测试命名必须被该正则命中）

### 任务 6：provider handlers 的 api_style（TDD）

- 文件：`internal/api/handlers/provider_handlers.go`、
  `internal/api/handlers/handlers_test.go`
- RED：
  1. Create：`{type:langchain, partner:anthropic, api_style:"responses"}` → 400
  2. Create：`{type:langchain, partner:openai, api_style:"bogus"}` → 400
  3. Create 合法 → List/Get 回显 `api_style`
  4. Update：`{api_style:""}` → 键删除（回读无 api_style）
  5. PingTestProvider 请求体 `api_style` 透传（bogus → 400）
- GREEN：
  - `providerConfigDTO` 加 `APIStyle string \`json:"api_style,omitempty"\``
  - `createProviderRequest` / `updateProviderRequest` 加 `APIStyle *string`
  - Create 校验：partner ≠ openai 且 api_style 非空 → 400；非法枚举 → 400；
    合法写入 config JSON
  - Update 校验：**取存量配置的 partner** 判定；`*req.APIStyle == ""` →
    删键（对齐 base_url 模式）；nil → 不动
  - List/Get 回显（从 config JSON 读）
  - `PingProvider`：config JSON 的 api_style 传入 opts
  - `PingTestProvider`：请求体 `api_style`，`Registry.Has` 之后校验
    （非 openai partner → 400；非法枚举 → 400），合法透传 opts
- 验证：`go test ./internal/api/handlers/ -run 'Provider|HCPing' -count=1` 绿
  （放宽正则覆盖 TestHCCreateProvider_* / TestHCUpdateProvider_TableDriven——审计 MINOR-3）

## 阶段 4：前端

### 任务 7：ProvidersSettings 的 API 风格下拉

- 文件：`web/src/views/settings/ProvidersSettings.vue`、
  `web/src/api/client.ts`（**审计 MINOR-1**：createProvider :407 /
  updateProvider :423 / pingTestProvider :455 形参类型加 `api_style?: string`）、
  `web/src/types/index.ts`（ProviderConfig 加 `api_style?: string`）、
  `web/src/views/settings/__tests__/`（无现成 spec 则新建）
- 改法：表单加 `apiStyle` 状态；partner === 'openai' 时渲染下拉
  （默认（按 BaseURL 自动）= '' / Responses API = 'responses' /
  Chat Completions = 'chat_completions'）；编辑回显 `cfg.api_style ?? ''`；
  **提交时裸传 `api_style: form.apiStyle`——严禁 `form.apiStyle || undefined`**
  （undefined 会被 JSON.stringify 省略 → 后端 nil → 永远无法清空回「默认」；
  审计 MINOR-4）；**doDialogPingTest 的 payload 加
  `api_style: form.partner === 'openai' ? form.apiStyle : undefined`**
  （否则「测试连接」不透传选中的风格，出现保存成功但测试失败的矛盾 UX；
  审计 MINOR-2）
- 验证：`cd web && npx vue-tsc --build && npx vitest run --pool=threads --maxWorkers=2` 绿

### 任务 8：AgentSettingsPanel 的 temperature 输入

- 文件：`web/src/components/AgentSettingsPanel.vue`、其 spec、i18n
- 改法：「模型参数」区加 temperature number 输入（0–2 step 0.1）；
  placeholder `跟随性格（当前 {effective_temperature}）`；**空输入提交
  `model_params: {}`，非空提交 `model_params: {temperature: v}`**；
  partner === 'anthropic' 时附提示「Anthropic 上游建议 0–1」；AgentSettings
  TS 类型加 `model_params?: { temperature?: number }` 与
  `effective_temperature?: number`；i18n zh/en 文案
- 验证：同上 + 相关组件 spec 更新/新增

## 阶段 5：收尾

### 任务 9：全量验证 + 文档 + 汇总提交

- `go build ./... && go test ./... -count=1`（允许且仅允许预存量失败
  `TestUpdateCorpMemoryEngine_RemovedEngineTypeFailsFast`）
- `cd web && npx vue-tsc --build && npx vitest run --pool=threads --maxWorkers=2`
- 验收 #1-#9 逐条核对（设计文档 §7）
- `docs/design/DSN_INDEX.md` 加 DSN_47 行；gofmt 本 DSN 触及文件
- work log 记录（审计 MINOR-6）：`seed.go PatchAgentDefaults`（:94-134）是
  agents.config 的第三个写入方，走 config.AgentConfig round-trip——它会丢
  `partner` 键（AgentConfig 无该字段，pre-existing，范围外）；**未来任何
  agents.config 新键必须同时进 config.AgentConfig 与 agentConfigJSON 两侧**
- 更新 work log；汇报
