---
id: "20260702-langchain-credential-silent-swallow"
title: "修复 bootAgent 静默吞掉 provider 凭证解析错误的 bug"
status: done
assignee: lead
priority: P1
created: "2026-07-02"
updated: "2026-07-02"
tags: [provider, langchain, engine, bug, observability]
depends_on: ["20260702-langchain-baseurl-bug"]
---

# 修复 bootAgent 静默吞掉 provider 凭证解析错误的 bug

## 目标

`Engine.bootAgent` 在调用 `resolveProviderCredentials` 时用 `if err == nil` 守卫，
**把解析错误（含 API key 解密失败、DB 错）整个吞掉**，导致 agent 带空 key 去 boot，
最终在上游报一个毫无线索的 `401 invalid x-api-key`。要让这类失败**可见且可读**——
要么 boot 失败给出明确原因，要么至少打 error 级日志让排查有抓手。

## 背景与根因

### 触发现场（2026-07-02 真实故障）

用户跑 langchain/anthropic agent，日志报：
```
langchain stream: anthropic /messages returned 401: invalid x-api-key
```

lead 实测定位到的链路（旧二进制 + agent 缺 partner）：
1. agent 的 config JSON 没有 `"partner"` 键 → engine 读出 `partner=""`
2. `resolveProviderCredentials("langchain","")` 跳过 glm 配置行（partner 不匹配）→ 返回 `("","",nil)`
3. `opts.APIKey=""` 且 `opts.BaseURL=""`（两个都被吞）
4. langchain anthropic client 用默认 `api.anthropic.com` + 空 key 发请求 → `401 invalid x-api-key`
   （请求压根没到用户配的智谱代理 `open.bigmodel.cn`）

### 静默吞错的代码位置

`internal/engine/engine.go:579` 附近（修复前）：

```go
opts.Partner = partner
if apiKey, baseURL, err := e.resolveProviderCredentials(context.Background(), agentRec.Provider, partner); err == nil {
    if apiKey != "" {
        opts.APIKey = apiKey
    }
    if baseURL != "" {
        opts.BaseURL = baseURL
    }
}
// err != nil 时：什么也不发生，opts.APIKey 留空，没有任何日志
```

`resolveProviderCredentials` 在解密失败时会 `return "", "", err`（见 `engine.go:669-672`），
这个 err 在调用处被 `err == nil` 直接丢弃。

### 为什么这是真 bug（不止是旧二进制问题）

今天的现场是"agent 缺 partner"（旧二进制创建的），但**即使在新源码下**，
只要 agent 的 partner 正确、而 `api_key_encrypted` 解密失败（例如 encryption key 与密文不配对），
同样会走到：err 被吞 → opts.APIKey 空 → agent 正常 boot（partner 非空，NewLangChainProvider 不报错）
→ 流式调用时空 key 打上游 → `401 invalid x-api-key`。**症状与今天一模一样，且完全无日志**。

## Kanban 看板

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    t1[T1: engineer 修复吞错，让凭证解析失败可见]@{ priority: Very High }
    t2[T2: qa 验证 + lead 亲自复核]@{ priority: High }
```

## 子任务

- [v] **T1 [engineer]** 修复 engine.go:579 吞错 + 新增可观测单测
- [v] **T2 [qa + lead]** 验证错误路径可见 + 回归 + lead 亲自复核

## 修复方案（实际实施）

`bootAgent` 凭证解析段从「`if err == nil` 静默守卫」改为：

1. **langchain + 空 partner → Warn**（resolver 调用前）：`e.logger.Warn` 字段含
   `agent_id`/`agent_name`/`provider`，文案点明"可能是旧版本二进制创建的 agent 缺 partner 键"。
2. **resolver 返回非 nil err → Error + fail fast**：`e.logger.Error`（字段齐全：
   `agent_id`/`agent_name`/`provider`/`partner`/`error`），然后
   `return fmt.Errorf("boot agent %q: resolve provider credentials for provider=%q partner=%q: %w", ...)`
   用 `%w` 包装传播，agent 不注册。
3. **合法空解析（`("", "", nil)`，如 ollama keyless / env 兜底）不受影响**：
   credErr 为 nil 时走原逻辑赋值 `opts.APIKey`/`opts.BaseURL`，不进 fail-fast 分支。

### 设计判断（fail fast 取舍）

只在 `resolveProviderCredentials` 返回非 nil err 时 fail fast；合法空解析（err=nil 的空 key）保持降级。
理由：解密失败是确定性硬故障，无降级余地；合法空解析走 err=nil 路径，天然不进 fail-fast。
slog 捕获用 `slog.NewJSONHandler` 写 buffer（与 `internal/provider/provider_test.go` 现有模式一致），无新依赖。

## 验收标准

- [x] resolver 返回 err 时，有 `slog.Error` 级日志且字段齐全（agent_id/provider/partner/error）
- [x] langchain agent 缺 partner 时，boot 有清晰 warning 日志
- [x] 合法的空解析（keyless / env 兜底）不误报、不 panic
- [x] 新增单测覆盖 err 路径 + 空 partner 路径，且可断言日志/错误传播
- [x] `go build ./...` / `go vet ./...` 全绿
- [x] `go test ./internal/engine/ ./internal/provider/` 不新增 FAIL（预存的 artifact schema 失败可忽略，但不得新增）
- [x] 现有 `TestResolveProviderCredentials_*` 8 个全过（回归守护）

## 验证结果 (qa + lead 复核, 2026-07-02)

qa 亲自跑 + lead 复跑原始命令（绝对路径 `/opt/homebrew/bin/go`，不信 LSP/harness 汇总）：

| 命令 | exit | 结果 |
|------|------|------|
| `go build ./...` | 0 | 通过 |
| `go vet ./internal/engine/ ./internal/provider/` | 0 | 通过 |
| `go test ./internal/engine/ -run 'TestBootAgent_|TestResolveProviderCredentials_' -v` | 0 | **11/11 PASS**（3 新增 + 8 回归） |

目标测试明细（lead 亲见 `PASS` / `ok internal/engine 0.894s`）：
- `TestBootAgent_CredentialResolutionError_IsLoggedAndFailsFast` ✅
- `TestBootAgent_LangchainEmptyPartner_LogsWarning` ✅
- `TestBootAgent_KeylessLangchain_NoSpuriousErrorOrWarning` ✅（降级守护，双向负向断言）
- `TestResolveProviderCredentials_*` ×8 ✅

**FAIL 明细（与本次无关，预存）：** engine 包 `TestArtifactReview`（`no such table: artifact_versions`，artifact schema 旧问题），本次 diff 未碰 schema 也未碰 artifact 代码，非本次回归。

### Code review 结论（qa）

- 吞错真修了：原 `if err == nil` 守卫删除，改为 `credErr != nil` 分支 Error + `%w` 包装传播。
- fail fast 边界正确：解密失败（非 nil err）fast；合法空解析（err=nil）跳过 fail-fast 不误伤。
- 测试断言硬且非恒真：fail-fast 测试 6 字段精确相等 + error 非空 + 注册表未注册；keyless 守护测试双向负向断言。
- 红线遵守：`resolveProviderCredentials` 签名未改（本 TODO 只改 `bootAgent` 调用方，签名/函数体是上一 TODO `langchain-baseurl-bug` 引入的）；加密体系/表 schema 未动；无新依赖（go.mod 的 `langchain-golang` 是上一批 langchain 落地引入的，本 TODO 改的两个文件零引用它）。
- LSP `SplitSeq` 建议（新测试文件:31）：判断不值得顺手改（测试辅助、非热路径、改了引入无关 diff 噪声、与现有模式一致），跳过。

**验收通过，status → done。**

## 红线

- 不动 `resolveProviderCredentials` 签名
- 不动加密体系与表 schema
- 不引入新依赖
- 不破坏 keyless / env 兜底的合法降级路径

## 备注

- 与今天的运行时故障同源但独立：用户自行 `make build` 重建二进制解决现场；
  本 TODO 修的是**源码层面的可观测性缺陷**，避免下次再花一小时排查一个被吞掉的 err。
- 残留（待用户侧处理）：两个旧 langchain agent 的 config 仍缺 `"partner"` 键，
  重建二进制后 boot 会明确报 `partner field required`（现在有 warn 日志抓手），用户需重建这两个 agent。
- 参考：`docs/todos/20260702-langchain-baseurl-bug.md`（引入 `resolveProviderCredentials` 的那个 TODO）
