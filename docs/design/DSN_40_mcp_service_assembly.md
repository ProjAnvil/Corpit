> **勘注(2026-10-13,DSN_42 W1)**:本文「langchain/direct-API 无 MCP 客户端,v1 不支持」的边界声明已由 DSN_42 解除——langchain provider 现经 langchain-golang `partners/mcp` 适配器装配外部 MCP 服务(stdio/http),前端 Lock 标仅保留给真正无 MCP 能力的引擎。direct-API 路径(openai/gemini/ollama 裸 HTTP)仍不支持。

# DSN_40 MCP 服务管理与 Agent 装配机制

> 状态：已实施（本 DSN 与实施同批落地）。
> 依赖：DSN_20（内置 MCP server/bridge）、DSN_39（装配台/装配语义先例）、DSN_26（权限分层，外部 MCP 工具按现状放行）、DSN_25（langchain 无 MCP 客户端——本设计的边界依据）。
> 前端设计规范：《DSN_40 MCP 装配设计规范》见附录 `DSN_40_appendix_ui_spec.md`。

## 1. 背景与需求

Corpit 的工具体系目前只有内置 `corpit_*` MCP 工具（DSN_20 的 server/bridge）。用户希望：

1. **添加/管理外部 MCP 服务**（stdio 命令 / SSE / HTTP 三种传输，启用开关，连接测试）。
2. **MCP 装配给 agent**，与技能装配（DSN_39）并列但有不同语义：
   - 每个 agent 有**「允许使用全部 MCP 服务」**开关，**默认开启**（MCP 默认全员可用）；
   - **勾选时禁用逐个装配**（装配 UI 置灰）；
   - 关闭后按白名单装配。
3. 装配页面**分技能装配与 MCP 装配两区**；技能侧语义不变（系统默认 pinned 不可拆卸）。

## 2. 现状核实（设计前结论）

- **外部 MCP 在 Corpit 完全缺失**（无表/无 API/无 UI/无配置面）。
- **claude provider（默认）近零成本可支持**：vendored SDK `claude-agent-sdk-golang v0.2.143` 的 `ClaudeAgentOptions.MCPServers map[string]MCPServerConfig` 原生接受 `MCPStdioServerConfig{Command,Args,Env}` / `MCPSSEServerConfig{URL,Headers}` / `MCPHTTPServerConfig{URL,Headers}`；注入点在 `internal/provider/claude.go` 的 `mcpServers` 构建处。restricted 模式允许清单需追加 `mcp__<key>`（CLI 服务器级授权格式）。
- **langchain / direct-API provider 无 MCP 客户端**（DSN_25 明确排除）——为其自建 Go MCP 客户端桥接是独立大工程，列为非目标。
- 权限层现状：DSN_26 §17 已裁定 MCP 工具不受沙盒钩子影响；supervised 权限模式的 CLI `CanUseTool` 会拦截外部 MCP 调用（天然可用）；内置 RBAC/rate-limit 只作用于 bridge 内的工具（外部 MCP 由 CLI 直接执行，不经 bridge）。
- 沙盒注意：stdio 服务的 env 可能含密钥；`provider_configs` 已有加密先例（`crypto.Encrypt` + 全局 `encryption_keys`）。

## 3. 目标与非目标

**目标**：mcp_services 注册表（corp 级）+ CRUD API + 连接探测；agent 级 `allow_all_mcp`（默认 true）/`mcp_services` 白名单（存 agent config JSON，走现有 settings API）；claude provider 装配注入 + 允许清单；装配中心三 tab（技能装配 | MCP 装配 | 扫描）。

**非目标**：langchain/direct-API 的 MCP 桥接（v1 仅 claude，UI 明示能力边界）；SSE 传输的自动连接测试（握手协议复杂，返回"暂不支持"提示；stdio/HTTP 做 initialize 握手探测）；外部 MCP 工具进 RBAC 矩阵/rate-limit/bridge 审计（CLI 直连，PostToolUse 审计留 follow-up）；`StrictMCPConfig` 隔离 `~/.claude` 环境配置（不改变现有行为）。

## 4. 数据模型

### 4.1 `mcp_services` 表（ddlCorpV17，corp 序列 Version 18 / 单库序列 Version 19）

```sql
CREATE TABLE IF NOT EXISTS mcp_services (
    id         TEXT PRIMARY KEY,
    corp_id    TEXT NOT NULL,
    name       TEXT NOT NULL,          -- 同时是 MCP server key：^[a-z0-9][a-z0-9-]*$，UNIQUE(corp_id, name)
    transport  TEXT NOT NULL CHECK(transport IN ('stdio','sse','http')),
    command    TEXT NOT NULL DEFAULT '',   -- stdio
    args       TEXT NOT NULL DEFAULT '[]', -- stdio：JSON 数组，每元素一个参数（不做 shell 分词）
    env        TEXT,                       -- stdio：JSON map，加密 blob（含密钥），可 NULL
    url        TEXT NOT NULL DEFAULT '',   -- sse|http
    headers    TEXT,                       -- sse|http：JSON map，加密 blob，可 NULL
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id, name)
);
```

`name` 即工具前缀 `mcp__<name>__<tool>` 中的 key（约束同技能名规范，前后端双校验）。**密钥加密**：`env`/`headers` 两个 blob 非空时用 `crypto.Encrypt`（全局 `encryption_keys`，与 provider_configs 的 api_key 同机制）加密存储；全局密钥不存在时降级明文 + warn 日志（不阻断创建）。DTO 永不回传明文，只回 `env_configured`/`headers_configured` 布尔。

### 4.2 Agent config（复用 `agents.config` JSON，不建 grant 表）

```go
MCPServices []string `json:"mcp_services,omitempty"` // 白名单（服务 name）
AllowAllMCP *bool    `json:"allow_all_mcp,omitempty"` // nil = true（默认全员）
```

不沿用 skills 的 grant 表原因：MCP 装配无 provenance/pinned/agent 互授需求，纯人类编辑、默认全量语义，config 字段（`external_skills` 先例）足够且天然走 settings 读写+reboot 通道。

**生效集合**：`AllowAllMCP==nil || *AllowAllMCP` → 全部 `enabled=1` 服务；否则 → 白名单中存在且启用的服务。

## 5. 引擎与 Provider

- `provider.QueryOptions` 增 `MCPServers []MCPServerSpec`；`MCPServerSpec{Name, Transport, Command string; Args []string; Env, Headers map[string]string; URL string}`（provider 包导出）。
- `bootAgent`：解析 mcp_services（解密 env/headers）+ agent 生效集合 → 填 `opts.MCPServers`。非 claude provider 忽略（debug 日志）。
- `claude.go`：每个 spec 映射为对应 `MCPServerConfig` 加入 `claudeOpts.MCPServers[spec.Name]`；restricted 模式允许清单追加 `mcp__<name>`（服务器级）。
- **服务 CRUD 后的重启**：新增 `Engine.RebootAgentsAffectedByMcpChange(ctx)`——重启全部 claude provider 且（allow_all 生效 或 白名单含该服务）的 agent。删服务时同步从所有 agent 白名单剪除该 name（防悬挂引用）。

## 6. HTTP API

| 方法 | 路径 | 语义 |
|------|------|------|
| GET | `/mcp/services` | `{services:[{id,name,transport,command,args,url,env_configured,headers_configured,enabled,used_by_count,created_at}]}` |
| POST | `/mcp/services` | 创建；400 校验（name 字符集/必填字段/URL 合法）；409 重名 |
| PATCH | `/mcp/services/:id` | 部分更新；`env`/`headers` 为 **merge 语义**（提供的 key 增/改），`remove_env`/`remove_headers` 显式删；transport 变更时校验组合完整性；404 |
| DELETE | `/mcp/services/:id` | 删除 + 剪除白名单引用 + 重启受影响 agent |
| POST | `/mcp/services/:id/test` | 连接探测 `{ok, message}`；stdio/HTTP 做 JSON-RPC initialize 握手（5s 超时）；SSE 返回 ok=false + "暂不支持自动测试"提示（HTTP 200） |

agent 侧不新增端点：`GET/PUT /agents/:id/settings` DTO 增 `mcp_services: []string`、`allow_all_mcp?: boolean`（PUT 后既有 RebootAgent 通道生效）。`used_by_count` = 生效集合含该服务的 agent 数（allow_all 者计入，引擎侧解析 config 计算）。

探测实现（新文件 `internal/mcp/probe.go`）：stdio = `exec.Command(command, args...)` + stdin 写 initialize + stdout 读一行 JSON-RPC；HTTP = POST initialize（`Accept: application/json, text/event-stream`），两者共用请求体，5s 超时，返回服务器名或错误。

## 7. 前端（摘要，细节见附录）

- `/settings/skills` 升级**装配中心**（alias `/settings/assembly`，菜单 label「技能」→「装配中心」）：页内三 tab `技能装配 | MCP 装配 | 技能库扫描`，tab↔`?tab=` 双向同步（legacy `assembly`→skills），`?agent=` 双 tab 共享深链。
- MCP tab 复用三栏：左成员（非 claude agent 行尾 Lock 预标）/ 中 `McpAssignPanel`（**allow_all 开关条**置顶，开启时白名单**置灰不隐藏**；非 claude 时 banner+全禁用）/ 右 `McpServicePanel`（服务卡片：transport badge、启停、装配、测试/编辑/删除 + 新建 modal 表单）。
- 装配交互：**点击装配，不做 DnD**（服务数少 + 卡片多操作冲突）；乐观更新（settings 整包快照回滚）；allow_all 切换无确认弹窗（可逆 + 预防性文案实时预告后果）。
- AgentsView 工具 tab 增「外部 MCP 服务」只读摘要 + 深链（对标 AgentSkillsReadonly）；原「MCP 工具」label 改「内置 MCP 工具」消歧。
- 技能装配 tab 语义不变（pinned 不可拆卸）。

## 8. 测试与验收

- 迁移单测（V18 建表 + CHECK）。
- repo CRUD + name 唯一 + 加密往返（有/无全局密钥两分支）。
- 引擎生效集合：默认 allow_all 全量；白名单模式过滤已停用/已删服务；bootAgent 传递 spec（白盒断言 opts）。
- claude provider：MCPServers 注入 + restricted 允许清单含 `mcp__<name>`（open 模式不加）。
- 探测：stdio（printf 假 responder）/HTTP（httptest 假 endpoint）/超时/SSE 不支持分支。
- handlers：CRUD + merge/remove 语义 + 409/404 + test 端点 + settings 往返 + 删除剪白名单。
- 前端：useMcpAssembly（快照回滚/allowAll）、组件渲染与禁用态矩阵、i18n 双语、E2E（服务 CRUD mock、装配流、allow_all 禁用装配、非 claude banner、只读摘要深链）。
- 全量 `make test`、`vue-tsc`、vitest、Playwright 全绿。

## 9. 风险

| 风险 | 缓解 |
|------|------|
| 外部服务执行任意命令 = 攻击面 | 与 `~/.claude` 直配 MCP 等价（用户本机显式添加）；文档明示；密钥加密存储 |
| CLI 对 `mcp__<name>` 服务器级授权格式假设错误 | 实现时以 claude CLI 实测校准；单测固化格式 |
| 服务删除/停用后 agent 白名单悬挂 | 删除即剪白名单；停用保留装配关系（启用即恢复），UI 显 badge |
| 全局密钥缺失时明文降级 | warn 日志 + DSN 记录；生成密钥后新写入自动加密（旧明文读取兼容） |
| allow_all 下新增服务需重启才生效 | 服务 CRUD 后自动重启受影响 agent |
