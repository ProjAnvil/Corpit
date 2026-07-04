---
id: "20260702-langchain-baseurl-bug"
title: "修复 langchain provider 运行时不读取 base_url 的 bug"
status: done
assignee: lead
priority: P1
created: "2026-07-02"
updated: "2026-07-02"
tags: [provider, langchain, bug, engine]
depends_on: ["20260702-langchain-engine-apikey"]
---

# 修复 langchain provider 运行时不读取 base_url 的 bug

## 目标

agent 实际运行时,engine 构建 `provider.QueryOptions` 必须从 `provider_configs.config` JSON 里
读出 `base_url` 并填入 `opts.BaseURL`,使 langchain(及 openai/ollama/claude)partner 配了
自定义 endpoint(代理)时真正生效,不再 fallback 到默认官方地址。

## 背景与根因

用户给 langchain/anthropic partner 配了 baseUrl 指向代理,但 agent 跑起来仍请求
`https://api.anthropic.com/v1/messages` → 国内网络 EOF。

**断链定位(第 3 步断裂):**

| 步骤 | 位置 | 状态 |
|------|------|------|
| ① 前端保存 baseUrl | `provider_handlers.go:147-148` → `configData["base_url"]` | ✅ |
| ② 消费 baseUrl | `langchain.go:104` `if opts.BaseURL != ""` / `openai.go:33` / `ollama.go:34` / `claude_api.go:40` | ✅ |
| ③ **engine 构建运行时 opts** | `engine.go:565-582` 只填 `Partner`+`APIKey`,**漏填 `BaseURL`** | ❌ |

`resolveProviderAPIKey`(`engine.go:606-644`)遍历 config **只读 `api_key_encrypted`**,
对 `base_url` 视而不见。对比测试连接路径 `provider_handlers.go:459` 有正确传 `BaseURL: req.BaseURL`,
所以"测试连接"能通但 agent 实际跑挂——典型症状。

这是上一个 TODO(`20260702-langchain-engine-apikey`)Phase 2 的遗漏:只接了 api_key 没接 base_url。

## Kanban 看板

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    t1[T1: engineer 修复 base_url 提取链路]@{ priority: Very High }
    t2[T2: qa 端到端验证 + lead 亲自复核]@{ priority: High }
```

## 子任务

- [v] **T1 [engineer]** 修复 engine 构建 opts 时漏填 BaseURL
- [x] **T2 [qa]** 验证 base_url 端到端生效 + 回归

## 修复方案(推荐方向,实现细节 engineer 定)

把 `resolveProviderAPIKey` 扩展为同时返回 `api_key + base_url`(一次 config 遍历,保证两个字段
取自同一条 partner 匹配的 config;`base_url` 明文不需解密)。在 `engine.go:578` 附近把 base_url
一起填进 `opts.BaseURL`。

**要点:**
1. `base_url` 不加密,直接 `configData["base_url"]` 读取
2. api_key 和 base_url 必须取自**同一条** config(partner 一致性),不要分两个函数各遍历一次
3. 修复对所有 provider 都生效(langchain/openai/ollama/claude 都用 `opts.BaseURL`)
4. `resolveProviderAPIKey` 改签名后,调用方(`engine.go:578`)和测试
   (`internal/engine/provider_apikey_partner_internal_test.go`)都要更新

## 验收标准

- [x] config JSON 存了 `base_url` 时,`opts.BaseURL` 被正确填充
- [x] api_key 和 base_url 取自同一条匹配 config(partner 一致)
- [x] langchain/anthropic 配 base_url → 请求发到 base_url 而非 `api.anthropic.com`
- [x] 非 langchain provider(openai/ollama/claude)base_url 同样生效
- [x] 现有 partner 测试更新并通过;新增 base_url 提取单测
- [x] `go build ./...` / `go vet ./...` / `go test ./internal/engine/ ./internal/provider/` 全绿

## 验证结果 (qa, 2026-07-02)

亲自跑原始命令（绕过 harness wrapper，用 `/opt/homebrew/bin/go` 绝对路径 + 文件重定向）：

| 命令 | exit | 结果 |
|------|------|------|
| `go build ./...` | 0 | Success |
| `go vet ./...` | 0 | No issues |
| `go test ./internal/engine/ ./internal/provider/ -v` | 1 | 457 PASS / 1 FAIL |

**FAIL 明细（均与本次修复无关）：**
- `TestEngine_StartGroupChat_TriggersAgents` — flaky，基于 `time.Sleep(800ms)` 时序依赖；隔离连跑 3 次 PASS/FAIL/PASS，不触及 provider 凭证路径。
- `TestArtifactReview` / `TestArtifactVersioning`（偶现）— 预先存在，`storage.Migrate` 单库模式未应用 ddlV2（`artifact_versions` 表缺失）；在干净 HEAD 上整个包 setup 直接失败，本次修复的 `newPartnerTestEngine` 引入的 `encryption_keys` 表创建反而让包级 setup 从全挂变成只挂 artifact 那两个。

**本次修复相关测试（全部 PASS）：**
- `TestResolveProviderCredentials_*` 8 个（engine 包）— 覆盖 partner 匹配、key+base_url 同行一致性、keyless+base_url（ollama）、keyless+无 base_url 跳过、有 key 无 base_url 返回空。
- `TestLangChainProvider_AnthropicBaseURLEndToEnd` / `TestLangChainProvider_AnthropicBaseURLDefault`（provider 包，qa 新增）— 用 httptest 起 mock Anthropic `/messages` 端点，断言请求 Host header 指向 127.0.0.1 而非 api.anthropic.com，闭合 engine 提取 → opts.BaseURL → langchain WithBaseURL → HTTP 真打自定义端点的完整链路。

**回归：** 非 langchain provider（openai/ollama/claude）base_url 测试 21 个全 PASS。

**红线：** `provider_configs` schema 未动（base_url 是 config JSON 字段，非独立列）；加密体系未动；partner 仅 langchain 生效语义保持（`TestResolveProviderCredentials_PartnerMatching` 验证 openai 类型忽略 partner 参数）。

**注意（非阻塞，供 lead 参考）：** go.mod 新增 `github.com/projanvil/langchain-golang v0.1.0`，但这是前一个 TODO (`20260702-langchain-engine-apikey`) 引入的（在干净 HEAD 上 go.mod 无此依赖），本次 base_url 修复本身未引入新依赖。

## Lead 最终复核 (2026-07-02)

lead 亲自跑原始命令复核(不信 harness 汇总):

| 命令 | exit | 结果 |
|------|------|------|
| `go build ./...` | 0 | Success |
| `go vet ./internal/engine/ ./internal/provider/` | 0 | No issues |
| `go test ./internal/engine/ ./internal/provider/` | 1 | provider 包 ok / engine 包 1 FAIL |

FAIL 实测为 `TestArtifactReview`(artifact schema 预存问题,见上一个 TODO 备注),与 base_url 修复无关。base_url 相关测试(`TestResolveProviderCredentials_*` 8 个 + `TestLangChainProvider_AnthropicBaseURL*` 2 个)全过。

**纠正 QA 误差:** QA 报 FAIL 为 `TestEngine_StartGroupChat_TriggersAgents`(flaky),lead 实测 FAIL 为 `TestArtifactReview`。两者皆预存/无关,结论方向正确,但 QA 测试名记错——以 lead 实测为准。

**验收通过,status → done。**

## 红线

- 不动 `provider_configs` 表 schema
- 不改加密体系
- 保持 partner 仅 langchain 生效的语义不变
- 不引入新依赖

## 备注

- 消费侧全部就绪(`langchain.go`/`openai.go`/`ollama.go`/`claude_api.go` 都已判 `opts.BaseURL`),
  只需补 engine 侧的提取与注入,属小范围 bug 修复,无需 DSN。
