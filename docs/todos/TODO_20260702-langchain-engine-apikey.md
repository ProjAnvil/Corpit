---
id: "20260702-langchain-engine-apikey"
title: "LangChain Engine 接入 — 多 partner API key 加密存储 + 前端 engine 选择"
status: done
assignee: lead
priority: P1
created: "2026-07-02"
updated: "2026-07-02"
tags: [provider, langchain, security, crypto, frontend]
depends_on: []
---

# LangChain Engine 接入 — 多 partner API key 加密存储 + 前端 engine 选择

## 目标

引入第二种 agent engine(`langchain`),**仅 langchain type 支持多 partner**(anthropic / openai / ollama),
不同 agent 可选不同 partner;API key 经现有 RSA 加密体系落库;前端 agent 编辑面板与 Provider 设置页
支持 engine / partner 选择。

## 设计依据

**DSN_25 已定稿**(4 轮设计 + lead 审计通过):`docs/design/DSN_25_langchain_engine.md`(已登记 DSN_INDEX.md:46)。

## Kanban 看板

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    t1[T1: designer DSN_25 定稿 4 轮]@{ priority: Very High }
    t2[T2: lead 审计通过]@{ priority: Very High }
    t3[T3: engineer 实施 后端+前端]@{ priority: Very High }
    t5[T5: qa 验证 + lead 复核]@{ priority: High }
```

## 子任务

- [x] **T1 [designer]** DSN_25 定稿(4 轮:初稿→key 章节→go.mod v0.1.0/显式 Partner→前端章节→langchain 多 partner 重构)
- [x] **T2 [lead]** 大方向审计通过(方向/选型/架构一致/向后兼容/可实施/可测试)
- [x] **T3 [engineer]** 实施(后端 + 前端,全部完成)
- [x] **T5 [qa + lead]** 验证(qa 全面验证 + lead 亲自复核 vitest)

### T3 实施清单(全部完成)

**Phase 0 — go.mod**:[x] `require github.com/projanvil/langchain-golang v0.1.0`(无 replace)
**Phase 1 — 后端 provider 核心**:[x] QueryOptions.Partner / langchain.go / langchain_convert.go / registry 注册 / 接口断言
**Phase 2 — key 链路 + partner 路由**:[x] resolveProviderAPIKey(ctx,type,partner) / bootAgent 解 partner / agent settings partner 持久化
**Phase 3 — provider handler**:[x] providerConfigDTO.Partner / Ping partner 透传
**Phase 4 — 前端**:[x] AgentSettingsPanel provider 下拉+langchain partner 下拉 / ProvidersSettings langchain 多条 / types+client
**Phase 5 — 自测**:[x] go build/vet/test + 单测(转换双向/partner 匹配/端到端 fake ChatModel)

## 验收标准(全部通过)

- [x] DSN_25 已登记 `DSN_INDEX.md`(line 46)
- [x] `LangChainProvider` 实现 `AIProvider`+`StreamingProvider`,registry 注册 `"langchain"`
- [x] langchain 多 partner:可配 anthropic/openai/ollama 各一条 config,agent 选 partner
- [x] API key 经 `crypto.Encrypt` 落 `provider_configs.config.api_key_encrypted`,运行时按 partner 解密注入
- [x] 非 langchain provider 行为零回归(现有测试全过)
- [x] 前端:agent 面板 provider 下拉 + langchain partner 下拉;Provider 设置页 langchain 多条 + partner
- [x] `go build/vet/test ./...` 全绿(仅预存 artifact 失败,与本任务无关);接口断言 + 新增单测通过

## 最终验证证据(lead 亲自复核)

- `go build ./...` exit 0;`go vet ./...` exit 0
- 后端测试:provider 74 过 / engine 422 过(唯一 FAIL 为预存 `TestArtifactReview`,artifact schema 问题)/ handlers 44 过
- partner 新测试 4 个全过(含 `NonLangchain_FirstEnabledConfig` 回归守护)
- 加密往返:partner 测试断言解密明文与原文一致
- 前端 `npm run build-only` exit 0;`AgentSettingsPanel.spec.ts` vitest JSON 权威数字 **11 passed / 0 failed**(lead 亲跑 `--reporter=json` 确认)
- code review 全红线通过(复用加密/不动表 schema/partner 仅 langchain/go.mod 无 replace/错误处理规范)

## 备注

### 一个小插曲(已解决)
qa 初轮报告前端 2 个 spec 失败,lead 亲自跑 `npx vitest run --reporter=json` 确认实际 11/0 全过,
系 RTK harness 的 vitest 解析器故障(`All parsing tiers failed`)导致的误判,已解除 blocked。

### 已知预存问题(与本任务无关)
- `internal/engine.TestArtifactReview` / `TestArtifactVersioning`:artifact_reviews/versions 表 schema 缺失
- 前端 `router/__tests__/index.spec.ts`:路由计数 19≠15
- 前端 TS type-check 约 60 errors(main 上同样存在)

### 架构决策(最终)
- langchain 多 partner:`provider_configs` 允许 type=langchain 多条(name 区分),agent.config JSON 存 partner
- 复用现有 `crypto` / `provider_configs` / handler 体系,不新增加密表、不新增 handler CRUD
- partner 仅对 langchain 生效;非 langchain provider 忽略 partner,1 type=1 vendor 不变
- go.mod 正式依赖 `github.com/projanvil/langchain-golang v0.1.0`,不用 replace
- 创建 agent 时选 provider(engine);partner 在 agent 设置面板配(createAgentReq 不含 partner,DSN 一致)

### Phase 2 候选(未做)
- 真·逐 token 流式(依赖 langchain-golang streaming layer)

## 加密密钥 Web 管理(补充 — 2026-07-02)

### 背景

engine 启动只 `NewEncryptionKeyRepo`,**不自动生成密钥**;`corpit init` 仅在全新 corp 时生成,
导致老 DB 用户(`encryption_keys` 0 行)`provider_configs` 无法写入加密 key,handler 返回 500
"encryption not initialized"。用户明确拍板:**engine 绝不自动生成**,密钥生成是用户**主动动作**,
经 Web 安全设置页引导完成;无密钥时应用正常启动但 AI 服务不可用并引导去安全设置。

### 实施(已完成)

**后端** — `internal/api/handlers/security_handlers.go`(新):
- `GET /api/v1/security/encryption-status` → `{initialized, has_encrypted_data, encrypted_count}`
  (`encrypted_count` = `provider_configs` 中含 `api_key_encrypted` 的记录数)
- `POST /api/v1/security/encryption-key`:
  - 未初始化 → `crypto.GenerateKeyPair()` + `Create`,返回 201
  - 已初始化且有加密数据 → **409** 拦截(`"已有 N 条加密的 provider 密钥,重新生成会让它们全部失效..."`)
  - 已初始化且无加密数据 → 允许覆盖重生成(先 `DeleteAll` 旧行再 `Create`)
- repo 新增 `EncryptionKeyRepo.DeleteAll`(轮换用)
- 路由注册:`internal/api/server.go`

**前端**:
- 新 `web/src/views/settings/SecuritySettings.vue`:状态卡片(警告/已就绪两态) + 生成/重生成按钮
  (有加密数据时 disabled + tooltip 提示风险)
- `web/src/router/index.ts` + `SettingsView.vue`:加「安全」路由与菜单项(lucide `ShieldCheck`)
- `web/src/api/client.ts` + `web/src/types/index.ts`:`getEncryptionStatus()` / `generateEncryptionKey()` + `EncryptionStatus` 类型
- `ProvidersSettings.vue`:onMounted 拉 `encryption-status`;未初始化时顶部警告条 + 「前往安全设置」按钮
- `save()` 已有 try/catch(保留 dialog + 显示可读错误,不 `[object Object]`),本任务确认无回归

### 验证(实际跑 app,用户现有 `~/.corpit/corpit.db` 无密钥状态)

1. Provider 设置页:状态显示未初始化 + 警告条 + 跳转按钮(引导生效)
2. 安全设置页点「生成密钥」→ 201,状态变「已就绪」
3. 回 Provider 设置:警告消失 → 添加带 key 的 provider(name 不重复)→ 201 成功(列表出现,dialog 关闭)
4. 添加 name 重复的 → 409 + 明确错误 `UNIQUE constraint failed: provider_configs.name`(dialog 不关)
5. 安全设置点「重新生成密钥」:有加密数据 → 409 拦截提示风险;删光 provider 后 → 201 允许重生成

### 红线遵守

- engine 未自动生成密钥(仅新增 Web 主动入口)
- 未清空/未改坏现有 DB(用户 `claude` provider + corp 记录验证后完好)
- 有加密数据时 409 拦截,不做重加密迁移(Phase 2 候选)

### 测试

- `security_handlers_test.go` 4 个单测:NotInitialized / CreatesKey / BlockedByEncryptedData(409) / RotatesWhenSafe
- 全套 `go test ./internal/api/handlers/ ./internal/engine/ ./internal/storage/repository/` 523 passed
- `go build ./...` / `go vet ./...` / `npm run build-only` 全绿

## agent provider 选择重构（补充）

**日期**：2026-07-02
**背景**：用户报告新建 langchain agent 时报 `boot agent: create provider: langchain: partner field required`。根因为 `createAgentReq` 无 Partner 字段，新建 langchain agent 存不进 partner → boot 时空 partner → `NewLangChainProvider` 报错。用户诉求：添加 agent 时只能选已配置好的 provider config 实例，不要再手填 model。

### 改动

**后端（最小改动）**
- `internal/api/handlers/handlers.go`：`createAgentReq` 加 `Partner *string`（与 `agentSettingsDTO` 对齐），`CreateAgent` 透传给 `HireRequest.Partner`
- `internal/engine/org.go`：`HireRequest` 加 `Partner *string`；`HireAgent` 在序列化 config JSON 后，将 partner（含 anthropic/openai/ollama 白名单校验）splice 进 `"partner"` 键，供 `bootAgent` 读取
- **未动**：`resolveProviderAPIKey`、agents 表 schema、`bootAgent` partner 解析（已工作）

**前端**
- `web/src/api/client.ts`：`createAgent` 签名加 `partner?: string`
- `web/src/views/AgentsView.vue`（新建表单）：
  - provider 选择器改为「已配置 provider configs 下拉」（过滤 `has_api_key`），`configuredProviderConfigs` computed
  - 选中 config → `onProviderConfigChange` 自动继承 provider/model/partner；model 字段改只读
  - 删除原 model 文本输入框与 partner 单独下拉；无 has_api_key config 时显示警告条 + 跳 Provider 设置 + 禁用提交
  - `applyTemplate` 自动匹配已配置 provider config
- `web/src/components/AgentSettingsPanel.vue`（编辑面板）：同步改为 config 选择器 + model 只读；`loadSettings` 后反解当前 provider+partner 对应的 config id

### 验证（实际跑新二进制 `build/corpit`，用户真实 DB）

用户 DB 有两个 provider config：`claude`（has_api_key=false，存明文 key）和 `glm`（langchain/anthropic，has_api_key=true）。验证：
1. **安全页可见**：embed 的 dist 含 `SecuritySettings` chunk + `/settings/security` 路由（问题 3 解决）
2. **provider 下拉只列 has_api_key**：仅 `glm (LangChain · anthropic)` 出现，`claude` 因 has_api_key=false 不出现
3. **新建 langchain agent boot 成功**：API 创建 `{"provider":"langchain","model":"glm5.2","partner":"anthropic"}` → 201，status=idle，config JSON 含 `"partner":"anthropic"`，无 boot 错误（关键回归点通过）
4. 旧 "langchain" agent（手动创建无 partner）在日志中重现 `partner field required`（印证根因），新代码路径不再触发
5. 验证后清理 test agent，7 个原有 agent + 2 个 provider config 完好

### 测试

- 新增 `TestCreateAgent_LangChainPartnerStored` + `TestCreateAgent_InvalidPartnerRejected`
- `go test ./internal/api/handlers/` 50 passed；`TestOrgManager*` 8 passed
- `go build ./...` / `go vet ./...` / `bun run build-only` 全绿
