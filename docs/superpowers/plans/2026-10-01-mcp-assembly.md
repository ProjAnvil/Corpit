# DSN_40 MCP 服务管理与装配 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用户可添加/管理外部 MCP 服务（stdio/SSE/HTTP），按 agent 装配；「允许使用全部 MCP」默认开且勾选时禁用逐个装配；装配中心拆分技能/MCP 两区。

**Architecture:** corp 级 `mcp_services` 表（密钥 blob 加密）+ agent config 字段 `mcp_services`/`allow_all_mcp`（nil=true 默认全量）；bootAgent 解析生效集合注入 `QueryOptions.MCPServers`，仅 claude provider 消费（SDK MCPServers + restricted 允许清单 `mcp__<name>`）；CRUD/test API；前端 `/settings/skills` 升级装配中心三 tab。

**Tech Stack:** Go (Fiber v3, SQLite, claude-agent-sdk-golang v0.2.143) / Vue 3 + DaisyUI 5 / Vitest + Playwright。

**Spec:** `docs/design/DSN_40_mcp_service_assembly.md` + `docs/design/DSN_40_appendix_ui_spec.md`。

## Global Constraints

- 全量 `make test` 绿（真网络 provider 集成测试偶发抖动单独复跑确认）；`vue-tsc` 0 错；vitest 全绿；Playwright 全绿。
- `mcp_services.name` 约束 `^[a-z0-9][a-z0-9-]*$` ≤64（前后端双校验）；DTO 永不回传 env/headers 明文。
- `allow_all_mcp` 缺省语义 = true（`*bool`，nil 视为 true）。
- 新前端组件全走 vue-i18n（`mcp.*` + 附录 §6 全量 key，zh/en 双份）。
- 迁移双注册：corpMigrations Version 18 / migrations Version 19，常量名 `ddlCorpV17`（沿用 const 名滞后于序列号的现状）。
- 每 Task 一 commit，TDD。

---

### Task 1: 迁移 ddlCorpV17 — mcp_services 表

**Files:** Modify `internal/storage/migrations.go`（常量+双注册）；Test `internal/storage/migrations_corp_v17_test.go`

**Interfaces:** Produces: `mcp_services(id, corp_id, name UNIQUE(corp_id,name), transport CHECK IN ('stdio','sse','http'), command, args JSON default '[]', env TEXT NULL, url, headers TEXT NULL, enabled, created_at, updated_at)`。Task 3/5 消费。

- [ ] Step 1 失败测试：

```go
func TestCorpV17McpServices(t *testing.T) {
	db, err := OpenMemory()
	if err != nil { t.Fatal(err) }
	defer db.Close()
	if err := MigrateCorp(db.DB); err != nil { t.Fatal(err) }
	mustExec(t, db, `INSERT INTO mcp_services (id, corp_id, name, transport, command, url)
		VALUES ('m1','c1','github','stdio','npx','')`)
	if _, err := db.Exec(`INSERT INTO mcp_services (id, corp_id, name, transport) VALUES ('m2','c1','g2','bogus')`); err == nil {
		t.Fatal("transport CHECK should reject bogus")
	}
	if _, err := db.Exec(`INSERT INTO mcp_services (id, corp_id, name, transport) VALUES ('m3','c1','github','http')`); err == nil {
		t.Fatal("UNIQUE(corp_id,name) should reject duplicate name")
	}
}
```

- [ ] Step 2 RED → Step 3 实现常量+注册 → Step 4 GREEN（`go test ./internal/storage/`）→ Step 5 Commit `feat(storage): ddlCorpV17 mcp_services 表`

### Task 2: provider 层 — MCPServerSpec + claude 注入

**Files:** Modify `internal/provider/provider.go`（QueryOptions 加字段+类型）、`internal/provider/claude.go`；Test `internal/provider/mcp_injection_test.go`

**Interfaces:**
- Produces: `type MCPServerSpec struct { Name, Transport, Command string; Args []string; Env, Headers map[string]string; URL string }`；`QueryOptions.MCPServers []MCPServerSpec`；claude provider 将 spec 按 Transport 映射为 `MCPStdioServerConfig{Command,Args,Env}` / `MCPSSEServerConfig{URL,Headers}` / `MCPHTTPServerConfig{URL,Headers}` 并在 restricted 模式把 `mcp__<Name>` 追加进允许清单。

- [ ] Step 1 失败测试（package provider，白盒）：构造 `NewClaudeProvider(nil, &QueryOptions{ToolMode:"restricted", AllowedTools:[]string{}, MCPServers:[]MCPServerSpec{{Name:"github",Transport:"stdio",Command:"npx",Args:[]string{"-y","x"},Env:map[string]string{"T":"1"}},{Name:"hub",Transport:"http",URL:"https://mcp.example",Headers:map[string]string{"Authorization":"Bearer t"}}}})`；断言（提取 claude.go 构建逻辑为可测函数或直接读 provider 内部 opts）：MCPServers map 含 "corp"(sdk)+"github"(stdio, command/args/env 齐)+"hub"(http, url/headers)；allowlist 含 `mcp__github`、`mcp__hub`；open 模式不含。若 claude.go 内部不可观测，先小重构：把 `mcpServers/allowed` 构建抽成 `buildClaudeToolConfig(sdkTools []claude.Tool, opts *QueryOptions) (map[string]claude.MCPServerConfig, []string)` 纯函数再测。
- [ ] Step 2 RED → Step 3 实现（provider.go 加类型/字段；claude.go 抽函数+注入 spec）→ Step 4 `go test ./internal/provider/ -run Mcp` GREEN → Step 5 Commit `feat(provider): MCPServerSpec + claude MCPServers 注入与允许清单`

### Task 3: repo — McpServiceRepo（含密钥加密往返）

**Files:** Create `internal/storage/repository/mcp_service_repo.go`；Test `internal/storage/repository/mcp_service_repo_test.go`

**Interfaces:**
- `type McpService struct { ID, CorpID, Name, Transport, Command, URL string; Args []string; Env, Headers map[string]string; EnvSet, HeadersSet bool; Enabled bool; CreatedAt, UpdatedAt time.Time }`（EnvSet/HeadersSet 区分"未配置"与"空 map"；repo 层存明文结构，加解密在 engine/handler 层做——简化：repo 只管 JSON 序列化 args/env/headers blob，密钥加密由 Task 5 的 engine 侧封装）——**修正**：加密属持久化关切，放 repo 内：`Create/Update` 接收已序列化 blob 字段 `EnvBlob/HeadersBlob string`（调用方决定是否密文），`Get/List/GetByName` 原样返回 blob。即 repo 存 `McpServiceRow{ID,CorpID,Name,Transport,Command,ArgsJSON,EnvBlob,URL,HeadersBlob,Enabled,...}`。
- 方法：`Create(ctx, *McpServiceRow) error`（UNIQUE 冲突返回 error）、`Update`、`Delete`、`GetByID`、`GetByName`、`ListByCorpID(enabledOnly bool)`。

- [ ] Step 1 失败测试：CRUD 全流程 + name 唯一冲突 + ListByCorpID 过滤 enabled + blob 原样往返（写入 "ENC:BLOB" 读回相同）。
- [ ] Step 2 RED → Step 3 实现 → Step 4 GREEN → Step 5 Commit `feat(repo): McpServiceRepo`

### Task 4: 探测 — internal/mcp/probe.go（stdio/HTTP initialize 握手）

**Files:** Create `internal/mcp/probe.go`；Test `internal/mcp/probe_test.go`

**Interfaces:** `func ProbeService(ctx context.Context, transport, command string, args []string, env map[string]string, url string, headers map[string]string) ProbeResult`；`type ProbeResult struct { OK bool; Message string }`。stdio：exec + stdin 写 `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"corpit-probe","version":"1.0"}}}` + stdout 读一行解析 `result.serverInfo.name`；HTTP：POST 同体（`Content-Type: application/json`、`Accept: application/json, text/event-stream` + headers），2xx 且响应体含 `"serverInfo"`（JSON 或 SSE data: 行）即 OK；SSE transport：`{OK:false, Message:"SSE 传输暂不支持自动测试"}`；全部 5s 超时（context deadline）。

- [ ] Step 1 失败测试：① stdio OK — command `printf` args 为固定 initialize 响应 JSON 字符串；② stdio 失败 — command `false`；③ HTTP OK — httptest server 返回 `{"jsonrpc":"2.0","id":1,"result":{"serverInfo":{"name":"t"}}}`；④ HTTP 500 → 失败；⑤ SSE → 不支持文案；⑥ 超时 — stdio command `sleep` args `["10"]` + 1s ctx。
- [ ] Step 2 RED → Step 3 实现 → Step 4 GREEN → Step 5 Commit `feat(mcp): MCP 服务连接探测（stdio/HTTP initialize 握手）`

### Task 5: 引擎 — mcp_services 接线（生效集合 + 加密 + 受影响重启）

**Files:** Create `internal/engine/mcp_assembly.go`；Modify `internal/engine/engine.go`（repo 装配 + bootAgent 注入 + Engine 字段）、`internal/config/config.go`（AgentConfig 两字段）；Test `internal/engine/mcp_assembly_test.go`

**Interfaces:**
- `AgentConfig` += `MCPServices []string json:"mcp_services,omitempty"`、`AllowAllMCP *bool json:"allow_all_mcp,omitempty"`。
- `internal/engine/mcp_assembly.go`：
  - `type McpSecretsCodec struct{ keyRepo *repository.EncryptionKeyRepo }`；`(c) EncryptBlob(map[string]string) (string, error)`（空 map→""；有全局密钥→crypto.Encrypt；无密钥→明文 JSON+warn）；`(c) DecryptBlob(blob string) map[string]string`（明文 JSON 与密文均兼容：尝试 crypto.Decrypt 失败则按明文 JSON 解）。
  - `(e *Engine) ResolveAgentMcp(ctx, agentID string) ([]provider.MCPServerSpec, error)`：读 mcp_services + agent config → 生效集合（allow_all nil/true → 全部 enabled；否则白名单∩存在且 enabled）→ 解密 env/headers → spec。
  - `(e *Engine) RebootAgentsAffectedByMcpChange(ctx, serviceName string)`：遍历 agents，provider=="claude" 且（allow_all 生效或白名单含 serviceName）→ RebootAgent。
  - `(e *Engine) PruneMcpServiceFromAgents(ctx, name string)`：从所有 agent config 的 MCPServices 剪除 name 并 UpdateAgent。
  - bootAgent：`specs, _ := e.ResolveAgentMcp(ctx, agentRec.ID)`（失败 warn+空）→ `opts.MCPServers = specs`。
- Engine 持 `McpServiceRepo *repository.McpServiceRepo`（corp repo，StartWithCorpID 时装配——参照 skillRegistryRepo 的初始化位置）。

- [ ] Step 1 失败测试（ccSkillEnv 风格或 newTestEngine）：① 默认 agent（config 无 mcp 字段）+ 2 个 enabled 服务 + 1 disabled → ResolveAgentMcp 返回 2 个 spec；② allow_all=false 白名单 ["a","ghost"] → 只含 a（ghost 容忍）；③ 加解密往返（有 keyrepo 时密文、无 key 时明文均能解回）；④ Prune 后 config 不再含 name；⑤ bootAgent 白盒：注入的 opts.MCPServers 非空（若 bootAgent 内部不可断言，改为 ResolveAgentMcp 单测 + handlers 集成覆盖）。
- [ ] Step 2 RED → Step 3 实现 → Step 4 `go test ./internal/engine/ -run Mcp` GREEN → Step 5 Commit `feat(engine): MCP 生效集合解析 + 密钥加密 + 受影响重启 + bootAgent 注入`

### Task 6: HTTP API — CRUD(merge) + test + settings 扩展 + used_by_count

**Files:** Create `internal/api/handlers/mcp_handlers.go`；Modify `internal/api/server.go`（路由）、`internal/api/handlers/handlers_test.go`（脚手架路由）、`internal/api/handlers/handlers.go`（settings DTO 两字段）；Test `internal/api/handlers/mcp_handlers_test.go`

**Interfaces（前端契约，Task 7 消费）:**
- 路由：`api.Get("/mcp/services")`、`api.Post("/mcp/services")`、`api.Patch("/mcp/services/:id")`、`api.Delete("/mcp/services/:id")`、`api.Post("/mcp/services/:id/test")`。
- GET → `{"services":[{"id","name","transport","command","args":[],"url","env_configured":bool,"headers_configured":bool,"enabled","used_by_count","created_at"}]}`。
- POST body `{name,transport,command?,args?:[],env?:{},url?,headers?,enabled?}`：校验 name 字符集/transport 枚举/stdio 需 command/sse|http 需 http(s) url（拒 userinfo）；409 重名；成功后 `RebootAgentsAffectedByMcpChange(name)`（fire 异步或同步 warn——同步，失败仅日志）。
- PATCH body 同 POST 全 optional + `remove_env?:[]`、`remove_headers?:[]`（merge 语义：提供的 env/headers key 增/改，remove_* 删；transport/endpoint 字段直接替换）；改后重启受影响。
- DELETE：删行 + `PruneMcpServiceFromAgents` + 重启；`{"ok":true}`。
- test：解密后调 `mcp.ProbeService`，恒 200 `{"ok":bool,"message":"..."}`。
- settings DTO：`MCPServices []string json:"mcp_services"`、`AllowAllMCP *bool json:"allow_all_mcp,omitempty"`（GET 回填 config 值——nil 时回 true 还是 null？**回显存储值**：nil→省略字段（前端视为 true），显式 false→false；PUT 指针语义照旧）。
- `used_by_count`：engine 遍历 agents 解析 config（allow_all 生效 或 白名单含 name）计数。

- [ ] Step 1 失败测试（setupEnv）：CRUD 全流程（create stdio + http）/ name 校验 400 / 重名 409 / PATCH merge env（原 {"A":"1"} + {"B":"2"} → 两 key；remove_env ["A"] → 只剩 B）/ GET 脱敏（无 env 明文字样，headers_configured=true）/ DELETE 后 GET 404 且 agent settings 白名单被剪 / test 端点 stdio printf 假服务 ok=true、command false → ok=false / settings PUT mcp_services+allow_all_mcp 往返。
- [ ] Step 2 RED → Step 3 实现 → Step 4 `go test ./internal/api/...` GREEN → Step 5 Commit `feat(api): MCP 服务 CRUD(merge 密钥) + 连接测试端点 + settings mcp 字段 + used_by_count`

### Task 7: 前端数据层

**Files:** Modify `web/src/types/index.ts`（`McpService`/`McpServicePayload`/`McpTestResult` + AgentSettings 两字段）、`web/src/api/client.ts`（listMcpServices/createMcpService/updateMcpService/deleteMcpService/testMcpService）、`web/src/i18n/zh-CN.ts`+`en-US.ts`（附录 §6 全量 key + `settings.skills` 改名 + `skills.tabs` 重构 + `agents.tools.builtinMcp`）

**Interfaces:**

```ts
export interface McpService {
  id: string; name: string; transport: 'stdio'|'sse'|'http'
  command: string; args: string[]; url: string
  env_configured: boolean; headers_configured: boolean
  enabled: boolean; used_by_count: number; created_at: string
}
export interface McpServicePayload {
  name?: string; transport?: 'stdio'|'sse'|'http'
  command?: string; args?: string[]; env?: Record<string,string>; url?: string
  headers?: Record<string,string>; enabled?: boolean
  remove_env?: string[]; remove_headers?: string[]
}
export interface McpTestResult { ok: boolean; message: string }
// client: listMcpServices(): {services: McpService[]}
// createMcpService(p): McpService; updateMcpService(id,p): McpService
// deleteMcpService(id): {ok:boolean}; testMcpService(id): McpTestResult
// AgentSettings += mcp_services: string[]; allow_all_mcp?: boolean
```

- [ ] 实现三文件 → `bun run type-check` 0 错 → Commit `feat(web): MCP 数据层 types/client/i18n`

### Task 8: 装配中心壳 + AgentPickList/ConfirmDialog 改造

**Files:** Modify `web/src/views/settings/SkillsSettings.vue`（三 tab + `?tab=` 双向同步 + legacy 映射 + h2 装配中心 + subtitle 更新）、`web/src/router/index.ts`（settings-skills 加 alias '/settings/assembly'）、`web/src/components/skills/AgentPickList.vue`（lockedIds?/lockedReason? props → 行尾 Lock）、`web/src/components/ConfirmDialog.vue`（confirmVariant? prop）、`web/src/i18n`（settings.skills label 改「装配中心」）；Test `web/src/views/settings/__tests__/`（若该目录无既有测试则组件断言并入 Task 10 组件测试）

- [ ] 实现 + type-check + 既有 vitest 全绿（skills-assembly E2E 依赖 tab 文案「装配台」——附录将 tab 改名「技能装配」，`web/e2e/skills-assembly.spec.ts` 与 fixtures 同步适配）→ Commit `feat(web): 技能中心升级装配中心 — 三 tab/query 同步/alias/锁定标记`

### Task 9: MCP bench 组件 + composable（vitest）

**Files:** Create `web/src/components/mcp/{McpBench,McpServicePanel,McpServiceCard,McpServiceFormModal,McpAssignPanel,AgentMcpReadonly}.vue`、`web/src/composables/useMcpAssembly.ts`；Test `web/src/composables/__tests__/useMcpAssembly.spec.ts`、`web/src/components/mcp/__tests__/McpBench.spec.ts`

**Interfaces:** 附录 §3 组件契约；`useMcpAssembly(agent, mcpServices, allowAll, t)` → `{pendingIds, attachService, detachService, setAllowAll}`（settings PUT 整组快照回滚）。

- [ ] Step 1 composable 失败测试：attach 乐观追加（settings PUT 带 mcp_services）/失败整组回滚/detach 同构/setAllowAll 乐观+回滚/duplicate info 不发请求。
- [ ] Step 2 RED → Step 3 实现 composable → GREEN。
- [ ] Step 4 McpBench 组件测试（mock client，i18n+pinia+router 插件，参照 AssemblyBench.spec）：三栏渲染；allow_all=on 时右栏装配入口 disabled+中栏置灰说明条；off 时点击服务卡装配乐观落定；非 claude agent 选中 → banner+全区禁用；新建按钮 emit；test 按钮态。
- [ ] Step 5 RED → Step 6 实现 6 组件 → GREEN + type-check → Commit `feat(web): MCP 装配台 — 服务管理卡/表单 modal/allow_all 开关条/能力边界`

### Task 10: AgentsView 只读摘要 + E2E + 全量验证

**Files:** Modify `web/src/views/AgentsView.vue`（工具 tab 挂 AgentMcpReadonly、「MCP 工具」→ i18n「内置 MCP 工具」）、`web/e2e/fixtures.ts`（/mcp/services* 路由 mock：CRUD+test 409/404 语义 + services seed）、Create `web/e2e/mcp-assembly.spec.ts`、适配 `web/e2e/skills-assembly.spec.ts`（tab 文案改名）

**E2E case：**
1. MCP tab：服务列表渲染（badge/used_by_count）+ 新建 modal 保存 → 卡片出现
2. allow_all 默认开：中栏说明条 + 右栏装配入口 disabled；关闭开关 → 白名单区激活 + toast
3. 点击装配/卸下：白名单行增减（settings PUT 断言 via world state）
4. 非 claude agent（fixtures 加一个 provider=langchain agent）：banner + 禁用
5. 服务删除确认弹窗 + 删除后列表移除
6. AgentsView 工具 tab「外部 MCP 服务」摘要 + 深链 `?tab=mcp&agent=`

- [ ] fixtures + spec 实现 → `bun run test:e2e` 全绿（存量+新）→ `make test` / type-check / vitest 全绿 → Commit `test(web): MCP 装配 E2E + 全量验证`

---

## Self-Review

- **Spec 覆盖**：DSN_40 §4 表→T1/T3；§4.2/§5 生效集合与注入→T2/T5；§6 API→T6（含 merge/test/settings/used_by_count/prune）；§7 前端→T7-T10（装配中心三 tab、allow_all 开关条、置灰不隐藏、claude-only 双层提示、只读摘要、内置工具改名）。
- **占位符**：探测请求体/断言全给；UI 组件以附录契约为准（附录含 props/emits/状态矩阵/i18n 全量 key）。
- **类型一致性**：`McpServiceRow`（repo）vs `McpService`（前端 DTO）分层明确；`MCPServerSpec`（provider）字段与 T5 解析一致；`allow_all_mcp *bool` nil=true 贯穿 engine/handler/前端。
