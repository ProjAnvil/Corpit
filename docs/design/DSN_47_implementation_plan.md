# DSN_47 实施计划 — P0 数据治理 + P2 语义修正

> 依据：`docs/design/DSN_47_management_entry_consolidation.md`（Accepted v3）
> 排期决策 §9.6：P0+P2 先行。P1（聊天面板降级）/P3（结构收敛）/P4（加固）不在本计划内。
> 分支：`dsn47-entry-consolidation`
> 纪律：后端任务严格先写会失败的测试（RED）→ 最少实现（GREEN）→ 提交。**前端 UI 任务豁免强制 RED**（以 type-check + 既有 vitest 套件 + 构建为验证），涉及纯逻辑可测时仍应补测试。禁止实现计划外内容（YAGNI）。
> 审计记录：本计划已经独立审计（有条件通过），C-1/M-1~M-4/m-1~m-7 修订已落实；基线核实 seed.go 实为 **16** 处模板硬编码（spec 早期写 18 处系笔误）。
>
> ⚠️ 编号警示：代码内注释（provider_handlers.go / handlers.go / AgentSettingsPanel.vue）中的 "DSN_47 §3.1/§3.2" 实为 **DSN_48** 的 api_style/temperature 改动，与本 DSN 无关，**不要改动那些注释**。

## 现状基线（写计划时已核实，行号为 2026-10-16 HEAD）

- 迁移机制：`schema_version` 表只记版本号、无 checksum；改历史迁移 SQL 对已升级 DB 安全（版本号跳过）。当前版本：单库 `migrations` 最新 V21、`corpMigrations` 最新 V20、`globalMigrations` 最新 V4（`internal/storage/migrations.go:16/41/47`）。
- `provider_configs` 表在**单库（ddlV1，migrations.go:293）与全局库（ddlGlobalV1，migrations.go:392）**，corp 库没有。
- `role_templates` 在单库（ddlV3:332）与全局库（ddlGlobalV1:376）；`agents` 在单库（ddlV1:153）与 corp 库（ddlCorpV1:426）。
- 凭证解析：`resolveProviderCredentials(ctx, providerType, partner)`（engine.go:960，返回 apiKey/baseURL/apiStyle），按 type+partner 匹配。调用方：bootAgent(:827)、ResolveTypeSafeAPIKey(:956)、memory KeyResolver(:1650)。
- `IsValidPartner`（internal/provider/backend.go:81-89）不含 gemini；`UpdateAgentSettings` 校验（handlers.go:1622）已含 gemini；`HireAgent` 校验（org.go:105-109）不含 gemini。
- seed.go 16 个模板 `DefaultModel: "claude-sonnet-4-5"`（351-528 行，等宽缩进）。
- `providerDefaultModel`（provider_handlers.go:461-481）per-partner 默认表（anthropic→claude-sonnet-4-5, openai→gpt-4o, gemini→gemini-2.5-flash, ollama→llama3）。
- 驱动 modernc.org/sqlite v1.60.1：JSON1 内建，`json_remove` 可用。
- 测试命令：Go `make test`；前端 `cd web && bun run test:unit`（vitest）、`bun run type-check`、`bun run build`。

---

## P0-A 默认模型常量统一（消灭 6 类硬编码）

### 任务 1：新增 provider.DefaultModelFor（单一常量表）

- 文件：`internal/provider/backend.go`（追加在 IsValidPartner 之后）
- 要做的：

```go
// DefaultModels maps a langchain partner to the fallback model used when
// neither the agent nor its role template pins one (DSN_47 §5.2). This is the
// single source of truth for default model IDs — seed data, ping fallbacks
// and frontend hints must all derive from it.
var DefaultModels = map[string]string{
	PartnerAnthropic: "claude-sonnet-4-5",
	PartnerOpenAI:    "gpt-4o",
	PartnerGemini:    "gemini-2.5-flash",
	PartnerOllama:    "llama3",
}

// DefaultModelFor returns the default model for a langchain partner, or ""
// when the partner is unknown.
func DefaultModelFor(partner string) string {
	return DefaultModels[partner]
}
```

- 先写测试：`internal/provider/defaults_test.go` —— 表驱动：四个 partner 返回上表值、未知 partner 返回 ""。（注意常量 PartnerAnthropic 等定义在 `langchain.go`，同包可用。）
- 验证：`go test ./internal/provider/` 新测试先红后绿。

### 任务 2：seed.go 16 处模板默认值改用常量

- 文件：`internal/engine/seed.go`（351/363/375/387/399/411/423/435/447/459/471/483/494/505/517/528 行）
- 要做的：每处 `DefaultModel:    "claude-sonnet-4-5",` 改为 `DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),`（文件已 import internal/provider，确认即可；未 import 则补）。
- 验证：`grep -c 'claude-sonnet' internal/engine/seed.go` 输出 0（注释行 337 不含字面量）；`make test` 中 engine 相关测试全绿。

### 任务 3：ping 回退改用常量

- 文件：`internal/api/handlers/provider_handlers.go:461-481`
- 要做的：`providerDefaultModel` 函数体改为：

```go
func providerDefaultModel(providerType, partner string) string {
	if providerType != "langchain" {
		return ""
	}
	return provider.DefaultModelFor(partner)
}
```

（保持函数名与签名不变——两处调用 :429 与 :532 不动。）
- 验证：`go test ./internal/api/...` 全绿；若原有测试断言旧映射，值未变应继续通过。

### 任务 4：历史迁移 DDL 默认值对齐 + 守护测试

- 文件：`internal/storage/migrations.go`
- 要做的（只影响新建 DB，已升级 DB 按版本号跳过，安全）：
  - ddlV1:153 与 ddlCorpV1:426：`provider TEXT NOT NULL DEFAULT 'claude'` → `DEFAULT 'langchain'`
  - ddlV3:338 与 ddlGlobalV1:382：`default_provider TEXT NOT NULL DEFAULT 'claude'` → `DEFAULT 'langchain'`
  - ddlV3:339 与 ddlGlobalV1:383：`default_model TEXT NOT NULL DEFAULT 'claude-sonnet-4-20250514'` → `DEFAULT 'claude-sonnet-4-5'`
- 先写测试：`internal/storage/migrations_defaults_test.go` —— 断言 `strings.Contains(ddlV1, "provider      TEXT NOT NULL DEFAULT 'langchain'")`、ddlCorpV1 同理；断言 ddlV3/ddlGlobalV1 含 `DEFAULT 'langchain'` 与 `DEFAULT 'claude-sonnet-4-5'`；并断言 `provider.DefaultModelFor(provider.PartnerAnthropic) == "claude-sonnet-4-5"`（跨包一致性守护——storage 测试 import provider，无环：provider 不 import storage）。
- 验证：`go test ./internal/storage/...` 全绿。

### 任务 5：前端默认模型提示收敛到单一常量文件

- 文件：新建 `web/src/constants/models.ts`：

```ts
// DSN_47 §5.2: single frontend source for per-partner default model hints.
// Must stay in sync with internal/provider DefaultModels (guarded by
// internal/storage/migrations_defaults_test.go on the Go side).
export const PARTNER_MODEL_HINTS: Record<string, string> = {
  anthropic: 'claude-sonnet-4-5',
  openai: 'gpt-4o',
  gemini: 'gemini-2.5-flash',
  ollama: 'llama3',
}
```

- 改动：
  - `web/src/components/AgentSettingsPanel.vue` modelPlaceholder（约 122-135 行）：switch 表改读 `PARTNER_MODEL_HINTS[partner.value] ?? '先选择 partner'`，删除字面量。
  - `web/src/views/AgentsView.vue:794` placeholder 改 `:placeholder="PARTNER_MODEL_HINTS['anthropic']"`。
  - `web/src/views/AgentsView.vue` 三处表单默认（261/341/397）：`model: 'claude-sonnet-4-5'` → `model: ''`；handleCreate 的 `model: newAgent.value.model || 'claude-sonnet-4-5'` → `model: newAgent.value.model || roleTemplates.value.find((t) => t.name === newAgent.value.templateName)?.default_model || ''`（模板预填兜底，最终空串由运行时回退 partner SDK 默认——`buildModelOptions` 仅在非空时 WithModel，已核实）。
- 验证：`grep -rn "claude-sonnet" web/src --include='*.vue' --include='*.ts' | grep -v constants/models.ts | grep -v __tests__` 输出为空；`cd web && bun run type-check && bun run test:unit` 全绿。注：openai placeholder 将从 'gpt-4.1' 统一为常量 'gpt-4o'（预期行为变化，写入提交说明）；运行时空 model 回退语义依据 `internal/provider/langchain.go:321-322`（opts.Model 非空才 WithModel）。

---

## P0-B provider 默认值数据迁移（存量 DB）

### 任务 6：新增迁移 V22(单库)/V5(global)——仅 role_templates

> ⚠️ 审计修正（C-1）：**corp 库没有 role_templates 表**（该表仅存在于单库 ddlV3:332 与全局库 ddlGlobalV1:376），向 corp 注册含 `UPDATE role_templates` 的迁移会因 `no such table` 使**所有 corp 库迁移失败、无法启动**。且 `agents.provider` 的存量修复已由现有迁移完成（corp V20 = ddlCorpV19:959、单库 V21，均为 `UPDATE agents SET provider='langchain' WHERE provider IN ('claude','claude-api')`）——**corp 库不需要任何新迁移**。

- 文件：`internal/storage/migrations.go`
- 要做的：
  1. 新增两个常量（命名遵循现有「SQL 常量名 = 该 SQL 首次落地版本减一」的习惯，参照 ddlCorpV19 注册为 corp V20）：

```go
// ddlV21b retires the legacy "claude"/"claude-api" default_provider values in
// role_templates (DSN_47 §5.2.6). agents.provider was already fixed by
// ddlCorpV19 (corp V20 / single V21). Registered as single V22 and global V5 —
// the corp DB has no role_templates table and needs no migration.
const ddlV21b = `
UPDATE role_templates SET default_provider='langchain' WHERE default_provider IN ('claude','claude-api');
`
```

  2. 注册：`migrations`（单库）追加 `{Version: 22, SQL: ddlV21b}`；`globalMigrations` 追加 `{Version: 5, SQL: ddlV21b}`。**corpMigrations 不动。**
- 先写测试：仿照 `internal/storage/migrations_corp_v16_test.go` / `migrations_corp_v17_test.go` 现有模式新建迁移测试：临时 DB → 手工 INSERT default_provider='claude' 的 role_template → 跑 Migrate（单库与 global 两套列表各测一次）→ 断言值变 'langchain'。
- 验证：`go test ./internal/storage/...` 全绿。

---

## P0-C 幽灵技能行一次性清理（§9.3：硬删 + 审计日志）

### 任务 7：CLI 子命令 `corpit prune-skills`

- 文件：`cmd/corpit/commands.go`（新增）+ `cmd/corpit/main.go:29` 注册
- 要做的：
  1. 核心函数（可测、与引擎解耦，直接用 database/sql）：

```go
// pruneStats reports what pruneGhostSkills did.
type pruneStats struct {
	Scanned   int
	Deleted   int
	GrantsGone int
	DryRun    bool
}

// pruneGhostSkills hard-deletes source='claude' skill rows whose file_path no
// longer exists on disk, cascading their agent_skills grants, and writes one
// audit_logs row per deleted skill (DSN_47 §5.3.5, decision 9.3).
func pruneGhostSkills(db *sql.DB, corpID string, dryRun bool) (pruneStats, error)
```

  逻辑：`SELECT id, name, file_path FROM skills WHERE source='claude'` → 逐行 `os.Stat(file_path)`（file_path 为空也判缺失）→ 缺失者：非 dry-run 时 `DELETE FROM skills WHERE id=?` + `DELETE FROM agent_skills WHERE skill_id=?` + `INSERT INTO audit_logs (id, corp_id, agent_id, action, detail)`（列名与 `internal/storage/repository/audit_log_repo.go:31-42` 的 Create 完全一致——**不含 created_at**，由 DEFAULT CURRENT_TIMESTAMP 填充；id 生成方式照抄该 repo）。
  2. cobra 子命令：`corpit prune-skills --corp <名称> [--dry-run]`；开库参照 startCmd（`cmd/corpit/commands.go:241-270`：Load cfg → global DB → MigrateGlobal → corpRepo.List → 按 name find（**注意 startCmd 取 corps[0]，prune 必须按 --corp 名称精确匹配**）→ CorpDBPath → storage.Open → MigrateCorp）；corp 库不存在则报错。输出统计到 stdout。
  3. main.go:30 `rootCmd.AddCommand(...)` 列表追加 `pruneSkillsCmd`。
- 先写测试：`cmd/corpit/prune_skills_test.go` —— 临时 sqlite 建表（复制 skills/agent_skills/audit_logs 最小 DDL；**注意 `internal/storage/sqlite.go:34/57` 开启 `foreign_keys=ON`**：最小 DDL 去掉 FK 子句或先建父表插父行）→ 插入 1 行存在 + 1 行缺失 → prune → 断言删 1 留 1、audit_logs 多 1 行、dry-run 不删。
- 验证：`go test ./cmd/corpit/`；`make build` 通过；手动 `./bin/corpit prune-skills --corp "Corpit IT" --dry-run` 应列出 6 行 c4 幽灵（可选，若本机有该库）。

---

## P0-D 死代码清理

### 任务 8：删除孤儿组件 SettingsDialog.vue

- 文件：删除 `web/src/components/SettingsDialog.vue`
- 要做的：`git rm web/src/components/SettingsDialog.vue`；确认 `grep -rn 'SettingsDialog' web/src` 无引用（已核实无 import）。
- 验证：`cd web && bun run type-check && bun run test:unit` 全绿。

---

## P2-A 删除 Provider "model" 字段（§9.2：直接删除）

### 任务 9：后端删除 model 字段

- 文件：`internal/api/handlers/provider_handlers.go`
- 要做的：
  1. `createProviderRequest`（:30-38）删除 `Model string` 字段；CreateProvider 中 `if req.Model != "" { configData["model"] = req.Model }`（:175-177）删除。
  2. `updateProviderRequest`（:40-47）删除 `Model *string` 字段；UpdateProvider 中 model 分支（:266-272）删除。
  3. provider DTO（:21 `Model string json:"model,omitempty"`）与解析（:76-79 `dto.Model = configMap["model"]`）删除——响应不再含 model。
  4. PingProvider（:427-429）：`model := configData["model"]; if model == "" { model = providerDefaultModel(...) }` → `model := providerDefaultModel(existing.Type, configData["partner"])`。
  5. PingTestProvider（:530-535）不动（请求体自带 model，与 config 无关）。
- 先写测试：改造/新增 handler 测试——createProvider 带 `model` 字段请求 → 响应与 config JSON 均无 model 键；ping 不再读 config model（可沿用现有 ping 测试，断言回退值来自 partner 默认表）。先红（现状会写 model）后绿。
- 验证：`go test ./internal/api/...` 全绿。

### 任务 10：迁移清除存量 config JSON 的 model 键

- 文件：`internal/storage/migrations.go`
- 要做的：

```go
// ddlGlobalV6 strips the retired "model" key from provider_configs.config
// (DSN_47 §5.2.1, decision 9.2: provider profiles carry credentials only).
const ddlGlobalV6 = `
UPDATE provider_configs
SET config = json_remove(config, '$.model')
WHERE json_valid(config) AND json_type(config, '$.model') IS NOT NULL;
`
```

  注册到 `globalMigrations`（V6）与单库 `migrations`（V23——单库也有 provider_configs 表，ddlV1:293）。
- 先写测试：临时 DB 插入含 `{"model":"x","partner":"anthropic"}` 的行 → Migrate → 断言 config 变 `{"partner":"anthropic"}`；不含 model 的行不变。
- 验证：`go test ./internal/storage/...` 全绿。

### 任务 11：前端删除 Provider model 表单字段与全部类型引用

- 文件：`web/src/views/settings/ProvidersSettings.vue`、`web/src/api/client.ts`、`web/src/types/index.ts`、`web/src/views/AgentsView.vue`、`web/src/components/AgentSettingsPanel.vue`
- 要做的：
  1. ProvidersSettings.vue：删除「模型」输入块（**实际位置 :493-496**，placeholder「默认模型，可选」在 :496）；`form.model` 声明、reset(:124)、回填(:139)、**三处发送点 :166（createProvider payload）、:179（updateProvider payload）、:254（ping）** 全部删除。
  2. client.ts：`createProvider`（:407-423）参数删除 `model?: string`；`updateProvider`（:425-440）删除 `model?: string`。
  3. types/index.ts：`ProviderConfig` 接口的 `model?: string` 删除。
  4. **连锁清理（审计 M-1，必须在本任务内完成，否则 type-check 不过）**：`AgentsView.vue:95`（onProviderConfigChange 的 `cfg.model ?? ''`）与 `AgentSettingsPanel.vue:108`（同类 `cfg.model` 引用）删除 model 取值（partner/type 引用保留）。
  5. `web/src/views/settings/__tests__/ProvidersSettings.spec.ts:36` 的 `model: 'gpt-4o'` fixture 等 __tests__ 引用同步更新。
- 验证：`cd web && bun run type-check && bun run test:unit && bun run build` 全绿；`grep -rn 'form.model\|cfg\.model' web/src --include='*.vue' --include='*.ts' | grep -v __tests__` 输出为空。

### 任务 12：创建弹窗继承链改造（模型预填走模板）

- 文件：`web/src/views/AgentsView.vue`
- 要做的：
  1. `applyTemplate`（:345-376）：:362 的 `match.model ?? tmpl.default_model` → `tmpl.default_model`（else 分支 :367 已是 tmpl.default_model，不动）。
  2. 创建弹窗模板中 model 输入框的 readonly 锁定（:1102-1108，:1107 `readonly`）删除，改为可编辑。
  3. onProviderConfigChange 已在任务 11 中清掉 cfg.model（改为只继承 type/partner，model 置空由模板预填），本任务不重复改。
- 验证：`bun run type-check && bun run test:unit`；若 AgentsView `__tests__` 覆盖创建弹窗，更新断言（选 config 不再带出 model）。

---

## P2-B 凭证解析按 profile 名称精确匹配（§9.2 核心）

### 任务 13：agent config 增加 provider_profile 字段（后端 DTO）

- 文件：`internal/api/handlers/handlers.go`
- 要做的：
  1. `agentConfigJSON`（:1501-1523）加 `ProviderProfile string json:"provider_profile,omitempty"`。
  2. `updateAgentSettingsReq`（:1533-1550）加 `ProviderProfile *string json:"provider_profile,omitempty"`。
  3. UpdateAgentSettings（partner 校验块 :1615 附近后）加：

```go
	if req.ProviderProfile != nil {
		profile := strings.TrimSpace(*req.ProviderProfile)
		if profile != "" {
			configs, err := h.eng.ProviderRegistry.ListConfigs(c.Context())
			if err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "list provider configs: "+err.Error())
			}
			found := false
			for _, pc := range configs {
				if pc.Name == profile && pc.Enabled {
					found = true
					break
				}
			}
			if !found {
				return fiber.NewError(fiber.StatusBadRequest, "provider_profile not found or disabled: "+profile)
			}
		}
		cfg.ProviderProfile = profile
	}
```

（实现前确认 handler 对 `h.eng.ProviderRegistry` 的可见性——engine.go:965 有 `e.ProviderRegistry.ListConfigs` 用法，Handler 持有 eng，字段导出即可。）
  4. GetAgentSettings 响应 DTO（`agentSettingsDTO` handlers.go:1430-1448，GET handler :1467-1499）加 `ProviderProfile: cfg.ProviderProfile`。
- 先写测试：handler 测试——PUT provider_profile="存在且启用的名称" 成功且回读一致；PUT 不存在名称 → 400；PUT "" 清空；nil 不变。
- 验证：`go test ./internal/api/...` 全绿。

### 任务 14：engine 按 profile 解析凭证 + boot 接线（统一入口，避免双分支复制）

- 文件：`internal/engine/engine.go`
- 要做的（审计 M-2 修订：不做双分支复制，改为统一入口替换单一调用点）：
  1. 新增统一入口（放 resolveProviderCredentials 后）：

```go
// resolveAgentCredentials resolves the credentials for one agent boot. It
// first consults the agent's config "provider_profile" key (DSN_47 §5.2.2,
// decision 9.2): a non-empty profile resolves by exact provider-config name
// and returns the partner stored in that profile. An empty/absent profile
// falls back to legacy type+partner matching. A missing or disabled profile
// is an error — no silent env-var fallback (AC-11).
func (e *Engine) resolveAgentCredentials(ctx context.Context, configJSON, providerName, partner string) (apiKey, baseURL, apiStyle, effectivePartner string, err error)
```

  逻辑：`configProviderProfile(configJSON)`（新小函数：json.Unmarshal 到 `struct{ ProviderProfile string }`）非空 → ListConfigs 找 `pc.Name == profile && pc.Enabled`（无命中返回错误 `fmt.Errorf("provider profile %q not found or disabled", profile)`）→ 解析该行 config JSON 取 partner/base_url/api_key_encrypted（解密照抄 resolveProviderCredentials :988-1002）→ 四返回值；profile 为空 → 调现有 `resolveProviderCredentials(ctx, providerName, partner)`，effectivePartner 原样返回 partner。
  2. bootAgent：把 :827 的 `e.resolveProviderCredentials(context.Background(), providerName, partner)` 一行替换为 `e.resolveAgentCredentials(...)`，:825 的 `opts.Partner = partner` 改为用返回的 `effectivePartner`（**注意顺序**：先 resolve 再赋 Partner），后续 apiKey/baseURL/apiStyle 赋值块（:851-864）单一路径原样保留不动。
  3. `resolveProviderCredentials` 本体与另两个调用方（typesafe/memory）**不动**。
- 先写测试：仿 `internal/engine/provider_apikey_partner_internal_test.go` 现有模式——① profile 命中：key/baseURL/apiStyle 来自该行且 effectivePartner 为 profile 的 partner；② profile 不存在 → 返回错误含 profile 名；③ profile 为空 → 走 legacy 路径，effectivePartner 等于入参 partner。
- 验证：`go test ./internal/engine/...` 全绿。

### 任务 15：CreateAgent 支持 provider_profile

- 文件：`internal/api/handlers/handlers.go`（CreateAgent req 结构体，约 :400-444 区域）、`internal/engine/org.go`（HireAgent :68-144）、`web/src/api/client.ts`、`web/src/types/index.ts`、`web/src/views/AgentsView.vue`
- 要做的：
  1. createAgentReq 加 `ProviderProfile *string json:"provider_profile,omitempty"`；handler 透传给 HireAgentReq（或 engine 层入参结构，实现时确认现有传参结构）。
  2. org.go HireAgent：在 partner splice 块（:100-115）旁，同样把 `provider_profile` splice 进 config JSON（trim；非空时不校验存在性——创建路径宽容，boot 时强校验失败即明确报错；如需创建时校验也可复用 registry，实现者二选一并在测试注明）。
  3. client.ts `createAgent`（:103-121）参数加 `provider_profile?: string`；types AgentSettings 加 `provider_profile?: string`。
  4. AgentsView handleCreate（:386-419）：`providerConfigId` 选中时发送 `provider_profile: providerConfigs.value.find(c => c.id === newAgent.value.providerConfigId)?.name`。
- 先写测试：Go 端——CreateAgent 带 provider_profile → GET settings 回读一致；前端 type-check。
- 验证：`go test ./internal/...`；`bun run type-check`。

### 任务 16：成员模型 tab 改为 Profile 选择器

- 文件：`web/src/views/AgentsView.vue`（模型 tab :768-806）、`web/src/i18n/zh-CN.ts` 与 `en-US.ts`
- 要做的：
  1. Partner 下拉替换为「Provider Profile」下拉：options = `providerConfigs` 过滤 `type==='langchain' && enabled`（含无 key 但有 base_url 的，与后端 keyless 逻辑 :990-995 吻合），label = `name`（后缀显示 partner，如 `my-anthropic (anthropic)`）；外加空选项「未指定（按 partner 回退）」。注意现状 `providerConfigs`（loadSettings :142-150）加载全部、`configuredProviderConfigs`(:69-71) 只过滤 has_api_key——新建一个 computed（如 `selectableProfiles`）实现目标过滤。
  2. 状态：新增 `providerProfile` ref，加载 settings 时读 `settings.provider_profile`；选中 profile 时派生 `partner`（从该 config）并在旁只读展示。
  3. 凭证缺失告警（AC-11）：若已保存的 providerProfile 非空但不在当前可用列表 → 黄色警告「凭证缺失：profile X 不存在或已禁用，请重新选择」。
  4. **当前生效展示（AC-4，审计 M-4 补入）**：模型 tab 底部加一行「当前生效：profile=X, model=Y（来源：Z）」——Z 的判定：`model` 非空 → 「成员设置」；model 为空且当前角色模板 default_model 非空 → 「角色模板（default_model 值）」；否则 → 「引擎默认（partner SDK 内置）」。角色模板可从已加载的 `roleTemplates` 按 agent.role 匹配 display_name 获得。
  5. 保存：`provider_profile`（空串=清除）、`partner`（派生值）、`model` 一起发。
  6. i18n：新增 key 写入 `zh-CN.ts` 与 `en-US.ts`；**AgentsView 现状大量硬编码中文文案，新文案统一走 i18n，旧文案不在本任务范围内顺带迁移**（口径：新增走 i18n，存量不动）。
- 验证：`bun run type-check && bun run test:unit && bun run build`；手动验收路径写入提交信息。

---

## P2-C model 可清空（AC 5.2.5）

### 任务 17：Model 改指针语义

- 文件：`internal/api/handlers/handlers.go`
- 要做的：`updateAgentSettingsReq.Model string`（:1538）→ `Model *string json:"model,omitempty"`；写入处（:1657-1659）`if req.Model != ""` → `if req.Model != nil { a.Model = strings.TrimSpace(*req.Model) }`。
- 先写测试：PUT `{"model":""}` → GET 回读 model 为 ""；不传 model → 不变；非空 → 更新。
- 验证：`go test ./internal/api/...`。前端 AgentsView 保存已整表单提交，`model: ''` 会显式发送，语义自动成立，无需前端改动（type-check 确认）。

---

## P2-D gemini 补齐（§9.5）

### 任务 18：IsValidPartner / HireAgent 白名单加 gemini

- 文件：`internal/provider/backend.go:81-89`、`internal/engine/org.go:106`、`internal/api/handlers/handlers.go`（UpdateAISettings 错误消息 :1930 附近的 partner 列表）
- 要做的：
  1. IsValidPartner switch 加 `case PartnerGemini: return true`。
  2. org.go:106 `case "anthropic", "openai", "ollama":` 加 `"gemini"`；**org.go:108 错误文案** "partner must be one of: anthropic, openai, ollama" 同步加 gemini。
  3. UpdateAISettings 的错误消息（handlers.go:1931-1934，硬编码三伙伴文案）把 gemini 加进列表（它调 IsValidPartner，校验自动放行，只改文案）。
  4. `backend.go:47` 附近 ListBackends().Partners 若为硬编码三伙伴列表，同步加 gemini（先读现状再改）。
- 先写测试：`IsValidPartner("gemini")==true`；HireAgent partner=gemini 不再报错（现有 org_test 模式）。
- 验证：`go test ./internal/...`；AC-8 链路（成员页选 gemini 保存成功）随任务 16 的 profile 下拉自然成立。

---

## P2-E AISettings 生效说明（§5.2 目标态展示）

### 任务 19：GET /settings/ai 返回 legacy 生效计数

- 文件：`internal/engine/engine.go`（AISettings 结构 :2379-2398 + GetAISettings）、`web/src/views/settings/AISettings.vue`、i18n
- 要做的：
  1. AISettings 结构加 `LegacyDefaultAgents int json:"legacy_default_agents"`（计算字段，不持久化）；GetAISettings 中：`s.LegacyDefaultAgents = e.countLegacyDefaultAgents(ctx)` —— 新私有方法：`ListAgents` 过滤 `Provider == ""` 计数（engine 已持有 OrgManager；为 nil 时返回 0）。
  2. UpdateAISettings 的回读响应自动带上该字段。
  3. AISettings.vue：引擎区下方加说明行——计数>0：「当前有 N 个成员使用此默认引擎（未单独配置 provider 的旧成员）」；=0：「当前没有成员使用此默认——所有成员均已显式配置 provider」。i18n zh/en。
- 先写测试：engine 测试——有/无 provider 为空的 agent 时计数正确；handler 层 GET 响应含字段。
- 验证：`go test ./internal/engine/ ./internal/api/...`；`bun run type-check`。

---

## P2-F PATCH /agents/:id 前端收编（消除 B3 无入口）

### 任务 20：PATCH /agents/:id 后端语义修正 + 前端收编（消除 B3 无入口）

> ⚠️ 审计修正（M-3）：现有 `UpdateAgent`（handlers.go:521-546）只在 `req.Level != ""` 时才调 PromoteAgent（role 作为第二参数）——**只改 role 不传 level 是静默 no-op**；`req.DeptID != ""` 才 ReassignAgent——**dept 无法清空**。前端直接收编必踩坑，必须先修后端。

- 文件：`internal/api/handlers/handlers.go`（UpdateAgent :521-546）、`web/src/api/client.ts`、`web/src/views/AgentsView.vue`、i18n
- 要做的：
  1. **后端语义修正（先写测试再改）**：`updateAgentReq` 的 `Level`/`DeptID` 改为指针语义（`*string`，nil=不变、""=显式置空/清空）：role 单独变更且 level 为 nil 时，读当前 agent 的 level 回填后调用 PromoteAgent（保持既有 Promote 语义不变）；DeptID 为显式空串时支持解绑部门（调 ReassignAgent 的空 dept 路径，先读 org.go ReassignAgent 确认空字符串行为，若不支持解绑则在 handler 层置 NULL 并说明）。测试：① 只改 role → role 生效且 level 不变；② dept_id 传 "" → 解绑；③ 都不传 → no-op 不报错。
  2. client.ts 新增：

```ts
export function updateAgentBasic(
  id: string,
  data: { role?: string; level?: string; dept_id?: string },
): Promise<Agent> {
  return request<Agent>(`/agents/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  })
}
```

（字段名已核实为 role/level/dept_id，响应为 toAgentDTO；以实际为准。）
  3. AgentsView 成员详情（**「简介」tab :578-601 现状不展示 role/level/dept，本任务是新增区块**）加编辑表单：role 文本、level 下拉（CEO/VP/Manager/IC）、dept 下拉（复用现有 departments 数据，含「无部门」清空选项）+ 保存 → updateAgentBasic → 刷新列表。
  4. i18n zh-CN.ts / en-US.ts 新 key（口径同任务 16：新增走 i18n，存量不动）。
- 验证：`go test ./internal/api/...`；`bun run type-check && bun run test:unit && bun run build`。

---

## 收尾验证（对应 spec §8 验收标准）

### 任务 21：全量验证与 AC 抽查

- 命令序列：
  1. `make test`（Go 全量，-race）
  2. `cd web && bun run test:unit && bun run type-check && bun run build`
  3. AC 抽查（grep 断言，应全部为空或唯一）：
     - `grep -rn 'claude-sonnet' internal/ web/src --include='*.go' --include='*.ts' --include='*.vue' | grep -v _test | grep -v __tests__ | grep -v node_modules` → 仅 `internal/provider/backend.go`（常量定义）、`internal/storage/migrations.go`（DDL 字面量）、`web/src/constants/models.ts` 三处（AC-5，双语言各一常量 + DDL 字面量由任务 4 守护测试锁定一致性）
     - `grep -n 'configData\["model"\]' internal/api/handlers/provider_handlers.go` → 无残留；`grep -n '"model"' internal/api/handlers/provider_handlers.go` → 仅剩 PingTestProvider 请求体（:488）一处合法命中（AC-10）
     - `grep -n 'json_remove' internal/storage/migrations.go` → 存在（AC-10 下半）
  4. 分批提交已在各任务完成；最后 `git log --oneline` 复核提交信息以任务号开头（`DSN_47 T#`）。
- 验证：以上全绿后，本计划完成。

---

## 明确不做（防蔓延，仅适用于第一批 P0+P2）

- 不动 AgentSettingsPanel 的编辑能力（P1 处理），仅保证其在任务 11/15 的类型变更下编译通过。
- 不给 Sync 加 delete 分支、不持久化 SetSource（P3）。
- 不动 external_skills 字段（P3）。
- 不动审批规则双入口（P1）。
- 不改 DSN_48 的 api_style/temperature 逻辑及其注释。

---

# 第二批：技能删除功能 + P1 + P3 + P4 + memory engine bug（2026-10-16 追加）

> 依据：用户指示「允许在技能页面删除技能 + 把后续排期的内容一并完成」。任务号接续第一批。
> 基线：HEAD 3380df5（T1-T20 已合入）。本机 Corpit IT 库的 8 行幽灵技能已直接清理（带备份与审计，不走 CLI）。
> 行号基线已按 3380df5 重新核实（关键结论：useMcpAssembly **已经只发 mcp_services/allow_all_mcp 两键**，P4 仅剩防御性断言；技能库列表无启停/删除 UI；scheduler_configs 单列 upsert 是扫描源持久化范本）。

## 批次 A1：技能页面删除技能（用户功能需求）

### 任务 26：repo 层删除方法

- 文件：`internal/storage/repository/skill_registry_repo.go`
- 要做的：新增两个方法（照抄同文件 DeleteGrantsByAgentAndGrantedBy :147-155 的风格）：

```go
// DeleteGrantsBySkillID removes every agent_skills row referencing the skill
// (DSN_47: skill deletion cascades grants; pinned rows are removed too —
// a deleted skill cannot stay pinned).
func (r *SkillRegistryRepo) DeleteGrantsBySkillID(ctx context.Context, skillID string) (int64, error)

// DeleteSkill removes one skills row by id. Callers are responsible for
// cascading grants via DeleteGrantsBySkillID first.
func (r *SkillRegistryRepo) DeleteSkill(ctx context.Context, skillID string) error
```

  另核实结果（审计 M-3，**必做**）：`skill_role_defaults` 表存在且 `skill_id REFERENCES skills(id)` 无 CASCADE（migrations.go:837-842），配合 `foreign_keys=ON` 不清理会 FK violation。故必须新增第三个方法：

```go
// DeleteRoleDefaultsBySkillID removes skill_role_defaults rows referencing
// the skill (FK to skills(id) has no cascade).
func (r *SkillRegistryRepo) DeleteRoleDefaultsBySkillID(ctx context.Context, skillID string) error
```

- 先写测试：`internal/storage/repository/skill_registry_repo_delete_test.go`（或并入现有 repo 测试文件）——删行成功、级联授权计数返回、不存在 id 不报错、**带 role-default 引用的技能删除后引用行同步消失（FK 路径，审计 M-3 要求必测）**。
- 验证：`go test ./internal/storage/repository/`。

### 任务 27：SkillRegistry.DeleteSkill + bundled 保护

- 文件：`internal/engine/skill_registry.go`
- 要做的：

```go
// DeleteSkill removes a skill from the library, cascading its grants and
// role defaults, and writes an audit entry (user request via skills page).
// Bundled skills are rejected: they ship with the binary and the next Sync
// would re-upsert them anyway (DSN_47 §5.3, scan-resurrection note).
func (sr *SkillRegistry) DeleteSkill(ctx context.Context, skillID string) error
```

  逻辑：`GetSkillByID`（repo :108）→ 不存在 → 定义 `var ErrSkillNotFound = errors.New(...)`（若已有同类错误复用）；`source == "bundled"` → 定义 `ErrSkillBundled`（"bundled skills are managed by the binary"）；否则**固定删除顺序：DeleteGrantsBySkillID → DeleteRoleDefaultsBySkillID → DeleteSkill**（FK 约束顺序，见 T26）→ `auditSkill(ctx, "", "skill.deleted", name, "user_deleted")`。
- 先写测试：engine 侧仿现有 SkillRegistry 测试模式——claude 源可删（授权级联+审计断言）、bundled 拒绝、不存在 404 语义、**带 role-default 引用的删除不报 FK violation（端到端 FK 路径）**。
- 验证：`go test ./internal/engine/`。

### 任务 28：DELETE /skills/:id 端点

- 文件：`internal/api/server.go:97` 附近 + `internal/api/handlers/handlers.go`（GetSkillLibrary :1881 附近加 handler）
- 要做的：
  1. server.go 注册 `api.Delete("/skills/:id", h.DeleteSkillLibrary)`。
  2. handler：取 :id → `h.eng.SkillRegistry.DeleteSkill(c.Context(), id)` → `ErrSkillNotFound`→404、`ErrSkillBundled`→400（message 含 "managed by the binary"）、其他→500；成功→`{"ok": true}`。
- 先写测试：handlers 侧（仿 GetSkillLibrary 的测试环境）——成功 200、bundled 400、不存在 404。
- 验证：`go test ./internal/api/...`。

### 任务 29：技能库列表删除按钮

- 文件：`web/src/api/client.ts`、`web/src/components/skills/LibrarySkillCard.vue`、`web/src/components/skills/SkillLibraryPanel.vue`、`web/src/components/skills/AssemblyBench.vue`、`web/src/i18n/zh-CN.ts` + `en-US.ts`
- 要做的：
  1. client.ts 新增 `deleteSkill(id: string): Promise<{ ok: boolean }>` → `DELETE /skills/:id`。
  2. LibrarySkillCard.vue：**先做结构改造（审计 M-2）**——整卡当前是 `<button type="button">`（:42-109），HTML 不允许 button 嵌套 button；把外层卡片改为 `<div role="button" tabindex="0">`，保留现有点击行为并补 `@keydown.enter.prevent` + `@keydown.space.prevent` 触发 attach（a11y 等价）。然后右侧 icon 区加真实 `<button>` 删除按钮（Trash2，lucide 已有依赖）——**bundled 源不显示**；点击 `emit('delete', skill)`，`@click.stop` 防止触发 attach。
  3. SkillLibraryPanel.vue 透传 delete 事件；AssemblyBench.vue 处理：**Teleport confirm modal**（仓库惯例，参照 AgentSettingsPanel open 确认 modal :646-678 的模式，不用 window.confirm）——文案（i18n）**必须包含提示：若技能文件仍在扫描源目录或 agent 工作区中，下次扫描会重新导入**（两类来源都会被 Sync 复活：external 段 :180-201 与 workspace 段 :155-178）→ deleteSkill → loadLibrary() + loadInstalled() 刷新。
  4. i18n zh/en 新 key。
- 验证：`cd web && bun run type-check` + 逐文件 vitest（skills 组件两个 spec + useSkillAssembly）；AssemblyBench.spec.ts 补断言：**点击删除按钮不触发 attach**、确认后调 deleteSkill 并刷新（mock 成本过高可豁免后者，注明）。

## 批次 A2：P3 结构收敛 + memory engine bug

### 任务 30：external_skills 字段废弃（AC-6）

- 文件：`internal/api/handlers/handlers.go`
- 要做的：
  1. updateAgentSettingsReq 的 `ExternalSkills *[]string`（:1595）处理块（:1637-1639）改为：非 nil 时直接 `return fiber.NewError(fiber.StatusBadRequest, "external_skills is deprecated; use POST /agents/:id/skills/:skill (assembly center)")`（AC-6 选 400 方案；已核实无任何 UI/前端调用方发送该字段）。
  2. **移除 UpdateAgentSettings 中的 ReauthorizeAgentSkills 调用**（:1743-1750 整块）——该调用每次保存都全量 Sync + 重建 system grants，字段废弃后成为纯开销；存量 system grants 保持不变（人话：旧授权不受影响）。
  3. `internal/engine/skill_migration.go` 的 ReauthorizeAgentSkills（:142）加 doc 注释标注 `// Deprecated: DSN_47 §5.3.4 — retained for internal migration use only; do not call from request handlers.`
  4. 响应 DTO 的 `ExternalSkills` 字段（agentSettingsDTO :1483 与 GET/PUT 输出 :1537/:1767）保留（回显存量值），前端类型不动。
  5. **既有测试处置（审计 M-1，两个测试将被本改动打破，处理方式已定）**：`TestUpdateAgentSettings_ExternalSkills`（handlers_test.go:821-849，断言 PUT 写入+回显——前提被废弃，**删除**；存量回显断言如需保留改由 DB 种子 + GET）；`TestUpdateAgentSettings_ReauthorizesSkillsLive`（:856-922，双重依赖被删行为，**删除**——其「manual grant 幸存」语义已由 engine 层 TestReauthorizeAgentSkills_RebuildsFromLatestConfig（skill_migration_internal_test.go:324）覆盖，无保护缺口）。
- 先写测试：PUT 带 `external_skills` → 400 且 message 含 "deprecated"（新测试先红：现状 200）；PUT 不带 external_skills 的正常路径 → 旧值保持 + **预置的 system grants 不被重建/清除**（观察面：PUT 无关字段后 agent_skills 的 granted_by='system' 行原样，审计 m-5）。
- 验证：`go test ./internal/api/... ./internal/engine/`。

### 任务 31：Sync 补 delete 分支（扫描源差集清理，§9.3 硬删+审计）

- 文件：`internal/engine/skill_registry.go`（Sync external 段 :180-201）
- 要做的：在 external 段 `ScanAll()` 成功分支内（else 块，:185-199 之后）追加差集清理：

```go
// Prune stale external rows: source='claude' skills no longer present in the
// scan result are hard-deleted with cascading grants + audit (DSN_47 §5.3.2,
// decision 9.3). Guarded twice: never runs when the scan failed, and never
// runs when the configured source directory itself is missing — ScanAll
// treats a missing dir as success with an empty set (skill_scanner.go:113-114),
// which would otherwise silently wipe the whole external library on a
// transient path problem (unmounted disk, typo).
```

  逻辑：**守卫 1**：ScanAll 返回 error → 跳过（现状已 Warn）；**守卫 2（审计 C-1，必须）**：清理前对配置的 claude 源目录 `os.Stat`，目录不存在 → 跳过清理并 Warn "skill sync prune skipped: scan source dir missing"（scanner 需暴露当前源路径——若 GetSource 不存在，给 ExternalSkillScanner 加只读 getter）。两守卫通过后：收集本次扫描的 claude-source skill name 集合 → `repo.ListAll(ctx)` 过滤 `source=="claude"` → 不在集合中的行 → DeleteGrantsBySkillID + DeleteRoleDefaultsBySkillID + DeleteSkill（任务 26 方法）→ `auditSkill(ctx, "", "skill.pruned", name, "file_missing")`（与 T7 CLI / 手工清理的 action 一致）。
- 先写测试（审计 m-2：现有 engine 测试全部不接 scanner，本任务是首次为 Sync 接真 scanner——临时目录 + SKILL.md frontmatter 脚手架，格式见 skill_scanner.go:106-156）：① 插入 2 行 claude 源（1 行在扫描目录、1 行不在）→ Sync → 在的保留、不在的被删 + agent_skills 级联 + 审计断言；② **源目录缺失时 Sync 不删除任何 claude 行（C-1 守卫必测）**；③ scanner 报错时不删（把源指向一个普通文件，ReadDir ENOTDIR 构造 error）。
- 验证：`go test ./internal/engine/`。

### 任务 32：扫描源路径持久化（§9.4 单路径）

- 文件：`internal/storage/migrations.go`、`internal/storage/repository/scheduler_config_repo.go`、`internal/engine/engine.go`、`internal/api/handlers/handlers.go`
- 要做的：
  1. 迁移：新 DDL 常量（命名遵循「常量名 = 首次落地版本减一」惯例，即 corp V21 对应 `ddlCorpV20` 系命名——corp 列表当前最高常量为 ddlCorpV19，实现时取名 ddlCorpV20b 或类似避免与 T6 的 ddlV21b 混淆）：`ALTER TABLE scheduler_configs ADD COLUMN skill_scan_source TEXT NOT NULL DEFAULT '';`——注册 **corp V21 与单库 V24**（scheduler_configs 在 ddlV3 单库 :352 与 ddlCorpV1 corp :570，global 无——不注册 global）。
  2. repo：照抄 UpdateAgentDefaults/GetAgentDefaults（:133-164）模式加 `UpdateSkillScanSource(ctx, corpID, path string) error` 与 `GetSkillScanSource(ctx, corpID string) (string, error)`（空串默认）。
  3. engine：`StartWithCorpID`（:424-428 附近 SetDeps 之前）读 GetSkillScanSource → 非空则 `e.ExternalSkillScanner.SetSource(config.SourceClaude, path)`。
  4. handler `ScanExternalSkills`（:1793-1821）：`SetSource` 之后调 `UpdateSkillScanSource` 持久化（仅 req.Path 非空时；**corpID 来源 = `h.eng.CorpID()`**，审计 m-1）。
- 先写测试：迁移测试（列存在且默认 ''）；repo 测试（upsert 往返）；engine 启动加载测试（非空路径注入 scanner）；**handler 测试（带 path 的 scan 请求后 GetSkillScanSource 返回该路径）**。
- 验证：`go test ./internal/storage/... ./internal/engine/ ./internal/api/...`。

### 任务 33：后门端点文档化废弃

- 文件：`internal/api/server.go:80/:127`
- 要做的：两行路由上方加注释 `// Deprecated (DSN_47 §3.7 B5/B6): backend-only endpoint, no UI caller. Retained for API compatibility; do not build new features on it.`——纯注释，不改行为。
- 验证：`go build ./...`。

### 任务 35：memory engine 预校验（存量 bug：先持久化后构造导致脏配置落库）

- 文件：`internal/memory/config.go`、`internal/api/handlers/memory_engine_handlers.go`
- 要做的：
  1. memory/config.go 新增 `func ValidType(t string) bool { return t == "" || t == string(EngineTypeLadyM) }`。
  2. UpdateCorpMemoryEngine（:32-67）在调 `CorpManager.UpdateCorpMemoryEngine`（:46）**之前**预校验：`if req.MemoryEngine != nil && !memory.ValidType(req.MemoryEngine.Type) { return fiber.NewError(fiber.StatusInternalServerError, fmt.Sprintf("memory engine type %q no longer exists: LadyM is the only engine (DSN_38). ...", ...)) }`——文案与 factory.go:80-84 一致（可抽公共常量或在 memory 包导出格式化函数，实现者选择，避免两处漂移）。
  3. **注意**：现有测试 TestUpdateCorpMemoryEngine_RemovedEngineTypeFailsFast（期望 500 + "no longer exists"）当前是**通过**的（靠 reload 报错）；本修复改变的是「脏配置不再落库」。
- 先写测试：新增回归测试——PATCH 非法 type 后，corp 配置（GetCorpMemoryEngine / corp.Config 的 memory_engine segment）**未被污染**（改动前该测试红：脏值已写入）。
- 验证：`go test ./internal/api/handlers/ -run MemoryEngine`；全量 `go test ./internal/...`。

## 批次 B：P1 入口收敛（§9.1 已拍板：全量降级，无快捷编辑）

### 任务 22：AgentsView 成员详情支持 ?tab= 深链

- 文件：`web/src/views/AgentsView.vue`
- 要做的：`activeSettingsTab`（:150-151）初始化改为读 `route.query.tab`（合法值校验，非法回落 'profile'）+ `watch(() => route.query.tab, ...)` 同步——使「前往成员详情」可直达指定 tab（如 `?tab=tools`、`?tab=permissions`）。tab key 集合见 :150。
- 验证：`bun run type-check`；ChatView.spec.ts / AgentsView.spec.ts 既有用例不回归。

### 任务 23：permission_mode 编辑器迁入 AgentsView（与 T24 同批上线，AC-9）

- 文件：`web/src/views/AgentsView.vue`（工具 tab :780-887）
- 要做的：
  1. loadSettings（:214-243）读 `permission_mode` 到新 ref `permissionTier`（**复用 AgentSettingsPanel 的 legacy "default"→"restricted" 归一化逻辑**，从 AgentSettingsPanel.vue 的实现抄同款）。
  2. 工具 tab 顶部加「权限档位」三档选择器（restricted/supervised/open，DSN_26 §3.1）——**整体迁移 AgentSettingsPanel 的三档 UI（:475-507）与 open 档风险确认 modal（:646-678）**，含 supervised 提示文案与 i18n（该 UI 在 Panel 中已走 i18n，迁移时同 key 复用）。**中间态机制沿用 Panel 现有实现（permissionTier ref + showOpenConfirm 队列语义），不要发明第二套 pending 机制**（审计 M-4）。
  3. handleSave（:255-286）payload 加 `permission_mode`（open 需确认后的最终值，语义同 Panel handleSave :296）。
- 验证：`bun run type-check`；把 AgentSettingsPanel.spec.ts 中三档相关用例（:255-363 共 9 个）移植为 AgentsView 的 spec——**审计 M-4 提示**：AgentsView mount 是重量级（corpStore、router/route stub、listRoleTemplates/listApprovalRules 等更多 mock），需新建 mount helper；用例可简化为「mount 后切到 tools tab 再执行断言」；`vm.permissionTier`/`vm.showOpenConfirm` 式内部状态断言在 script-setup 组件上可行（Panel spec 已证明），照搬该模式。

### 任务 24：AgentSettingsPanel 降级为只读名片 + 跳转（AC-2）

- 文件：`web/src/components/AgentSettingsPanel.vue`（691 行大改）、`web/src/components/__tests__/AgentSettingsPanel.spec.ts`（436 行重写）
- 要做的：
  1. **移除全部编辑能力**（§9.1 决策：不保留任何快捷编辑）：persona/temperament 编辑、toolMode radio、builtin 工具 checkbox、三档选择器（已迁 AgentsView）、协作工具 checkbox、temperature 输入、Provider select、open 确认 modal、Save bar、handleSave 及全部编辑 ref 与加载逻辑。
  2. **保留只读展示**：agent info 卡、toolMode 徽标、权限档位徽标（只读）、技能只读（AgentSkillsReadonly :540 保留）、模型信息只读（profile/partner/model/maxTurns 文本展示，数据仍从 getAgentSettings 读）。
  3. 每个原编辑区块标题右侧加「前往成员详情」链接（router-link 或 router.push）→ `/agents/:id?tab=对应tab`（persona→personality、工具→tools、模型→model、权限→tools），图标用外部跳转样式。
  4. `updateAgentSettings` import 移除（AC-2 验收点）。
  5. spec 重写：只测只读渲染 + 跳转链接（mock getAgentSettings/listTools/listProviders）；原 436 行编辑行为测试全部删除（三档用例已在 T23 移植）。
- 验证：`grep -c 'updateAgentSettings' web/src/components/AgentSettingsPanel.vue` = 0（AC-2）；`bun run type-check`；逐文件 vitest（AgentSettingsPanel + ChatView）。

### 任务 25：AgentsView 权限审批 tab 改只读 + 跳转（AC-7）

- 文件：`web/src/views/AgentsView.vue`（:192-194 refs、:302-314 handleRemoveRule、:950-1008 模板）
- 要做的：删除 `handleRemoveRule` 与行内删除按钮（:969-1001 的删除按钮部分）；保留列表展示与刷新；tab 顶部加跳转提示「审批规则在权限边界设置中统一管理」+ 链接 → `/settings/permissions`（先核实 PermissionBoundarySettings 的路由 path）；移除 removeApprovalRule import。
- 验证：`grep -c 'removeApprovalRule' web/src/views/AgentsView.vue` = 0（AC-7）；type-check + vitest。

## 批次 C：P4 防御断言 + 收尾

### 任务 34：MCP 切片断言（AC-1 切片级验收）

- 文件：`web/src/composables/__tests__/useMcpAssembly.spec.ts`、`web/src/views/__tests__/AgentsView.spec.ts`
- 要做的：
  1. useMcpAssembly.spec（现有 6 测试）补一条合并断言（审计 M-5）：`persist` 发出的 payload 的 `Object.keys()` **恰好等于** `['mcp_services', 'allow_all_mcp']` 两键集（一条断言同时锁定「仅含」与「不含其他」两个方向，锁定现状 useMcpAssembly.ts:30-33 的切片不变量）。
  2. **AgentsView 侧补 AC-1 另一方向**：AgentsView.spec 补一条「handleSave 的 payload 不含 mcp_services 与 allow_all_mcp」断言（现状静态满足 :261-277，但无护栏，防未来回归）。
- 验证：逐文件 vitest 两个 spec。

### 任务 36：第二批全量验证

- 命令序列：
  1. `make test > /tmp/mk-b2.log 2>&1`（含 memory engine 修复后应全绿，无已知基线失败）
  2. `cd web && bun run type-check && bun run build`；vitest 逐文件全量（53+ 文件）
  3. AC 抽查：`grep -c 'updateAgentSettings' web/src/components/AgentSettingsPanel.vue` = 0（AC-2）；`grep -c 'removeApprovalRule' web/src/views/AgentsView.vue` = 0（AC-7）；`grep -n 'external_skills' internal/api/handlers/handlers.go` 仅剩 DTO 回显与 400 分支（AC-6）；`git log --oneline` 复核 T22-T35 提交号。
- 验证：全绿后第二批完成。

## 第二批明确不做

- 不迁移 AgentsView 存量硬编码中文文案到 i18n（口径不变：新增走 i18n，存量不动）。
- 不实现 ETag/乐观锁（useMcpAssembly 已是切片语义，P4 目标由 T34 断言锁定达成）。
- 不给 POST /departments、POST /tasks 补 UI（文档化废弃，未来有需求另立 DSN）。
- bundled 技能不可删除（400）；删除 claude/workspace 源技能后若文件仍在扫描源或工作区，下次 Sync 会重新导入——UI confirm 文案明示此语义。
- 不动 DSN_48 的 api_style/temperature 逻辑（temperature 编辑 UI 随 T24 从 Panel 移除属入口收敛，engine 侧 model_params 机制保留）。
- **ScanPanel「来源管理」UI 降级（spec §5.3.1 的 diff 展示：新增/更新/将清理）不做**——T31 落地后 DB 与磁盘数据域自动趋同，AC-3 的差集条件已可满足；ScanPanel 界面优化留待有真实使用反馈再做（审计 m-7）。
- **POST /corps 的 memory_engine 参数收编（spec §5 记忆配置行/B1）不做**——创建路径的非法 type 落库已由启动 heal 兜底（engine.go:1703），且创建表单当前不暴露该字段；留待后续 DSN（审计 m-7）。
