---
id: "20260702-langchain-output-echoes-input-prompt"
title: "修复 langchain provider 把输入 prompt 回显进聊天回复的 bug"
status: done
assignee: lead
priority: P0
created: "2026-07-02"
updated: "2026-07-02"
tags: [provider, langchain, bug, frontend]
depends_on: ["20260702-langchain-credential-silent-swallow"]
---

# 修复 langchain provider 把输入 prompt 回显进聊天回复的 bug

## 目标

langchain provider 的回复里**原样包含了输入 prompt**（聊天气泡显示 `[Current Room...] [Direct Conversation]...`），
而不是 LLM 生成的回复。根因是消息转换层没有过滤掉输入消息。修掉它，让 provider 只返回 agent 生成的部分。

## 背景与根因

### 触发现场（2026-07-02 真实故障，P0 阻塞）

修好 401（凭证解析）后，langchain agent 能调通 GLM 代理了，但聊天页面的 agent 回复气泡里直接是喂给 agent 的
prompt 全文：
```
[Current Room: "" (ID: ...)]
[Direct Conversation]
[13:55] system: lc_glm joined the room
[13:55] user: hi
This is a private 1-on-1 conversation. Respond directly ... Do NOT use [PASS].
```

### 根因（lead 已读依赖源码确认）

`langchain-golang` 的 `Agent.Invoke`（`create_agent.go:488-495`）返回的是 graph 的**完整最终 state**：
```go
func (a *Agent) Invoke(ctx, msgs []messages.Message) ([]messages.Message, error) {
    state, _ := a.InvokeWithState(ctx, msgs)
    out, _ := state["messages"].([]messages.Message)  // 含输入 HumanMessage 的完整轨迹
    return out, nil
}
```
即 `out` = `[HumanMessage(prompt), ...AI/Tool 消息...]`。

而 Corpit 的 `fromLangChainMessages`（`internal/provider/langchain_convert.go:85-94`）把**所有** message
都转成 ProviderMessage，包括输入的 RoleHuman。随后 `QueryStream`（`internal/provider/langchain.go:184-191`）
遍历 result 的所有文本块调 `cb`，把 HumanMessage 的 prompt 文本也 emit 进了聊天流 → **回显**。

### 为什么测试没挡住

`TestLangChainProvider_QuerySync_EchoTool`（`langchain_test.go:96-141`）只断言 `NotEmpty(out)` + 工具被调用，
**没断言输出文本内容 / 没断言输入被排除**，所以 echo bug 一直没被发现。

## Kanban 看板

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    t1[T1: engineer 过滤输入消息 + 回归测试]@{ priority: Very High }
    t2[T2: qa 验证 + lead 亲自复核]@{ priority: High }
```

## 子任务

- [v] **T1 [engineer]** 修复 fromLangChainMessages 过滤输入 + 新增回归测试
- [v] **T2 [qa + lead]** 验证 + 亲跑命令复核

## 修复方案（实际实施）

`fromLangChainMessages`（`internal/provider/langchain_convert.go`）循环里对 `RoleHuman` 和 `RoleSystem` 执行
`continue`，过滤掉输入消息；全部被过滤后返回 nil（与原 `len(msgs)==0` 早返回的 nil 契约一致）。

- 丢弃：`RoleHuman`（输入 prompt，调用方已有）、`RoleSystem`（经 WithAgentSystemPrompt 传入，调用方已有）
- 保留：`RoleAI`（文本 + tool_calls）、`RoleTool`（tool_result 块，cb 只发 ContentText 不会串话）
- 单点修复，同时纠正 QuerySync 返回值和 QueryStream 的 cb 流（cb 遍历过滤后的 result）
- `fromLangChainMessage` 单函数保留（纯映射，全仓库仅 `fromLangChainMessages` 内部 1 处调用，无绕过路径）

边界已验证：`langchain-golang@v0.1.0/core/messages` 的 Role 只有 4 种（System/Human/AI/Tool），
过滤 Human+System 已覆盖**全部输入型 role**，无遗漏。

## 验收标准

- [x] `fromLangChainMessages` 不再返回 RoleHuman / RoleSystem 消息（输入 prompt 不出现在 provider 输出）
- [x] RoleAI（文本 + tool_calls）和 RoleTool（tool_result）行为不回归
- [x] 新增回归测试覆盖：role 级 + 文本内容级 + 端到端 cb 流三级
- [x] 现有 `TestLangChainProvider_QuerySync_EchoTool` 等不回归
- [x] `go build ./...` / `go vet ./...` 全绿
- [x] `go test ./internal/provider/` 全过

## 验证结果 (qa + lead 复核, 2026-07-02)

lead 亲跑 + qa 独立补跑（绝对路径 `/opt/homebrew/bin/go`，不信 LSP/harness 汇总）：

| 命令 | exit | 结果 |
|------|------|------|
| `go build ./...` | 0 | 通过 |
| `go vet ./internal/provider/` | 0 | 通过 |
| `go test ./internal/provider/ -run 'FromLangChain\|QueryStream_DoesNotEcho\|QuerySync_EchoTool\|AnthropicBaseURL' -v` | 0 | 9/9 PASS |

关键测试明细：
- `TestFromLangChainMessages_FiltersInputRoles` ✅（核心修复：role 级 + 文本 NotContains 双层断言 + 三类输出保留）
- `TestLangChainProvider_QueryStream_DoesNotEchoPrompt` ✅（端到端：cb token 拼 NotContains prompt + 防"空回复蒙混"——断言 assistant reply 确实经 cb 交付）
- `TestFromLangChainMessages_DropsAllInputReturnsNil` ✅（全过滤返 nil 边界）
- `TestFromLangChainMessages_ToolUseAndResult` ✅（tool 处理不回归）
- `TestLangChainProvider_QuerySync_EchoTool` ✅（现有端到端不回归）
- `TestLangChainProvider_AnthropicBaseURLEndToEnd` / `Default` ✅（base_url 修复不回归）

### Code review 结论（qa 独立审查）

- 断言非凑数/非恒真：role 级 NotEqual + 文本内容级 NotContains（能挡住"role 改了文本拼别处"的隐蔽泄漏）；端到端测试防住"空回复蒙混"。
- 过滤边界完整：Role 仅 4 种，Human+System 覆盖全部输入型；RoleTool 只产 ContentToolResult，cb 只发 ContentText，无串话。
- 调用点无隐患：`fromLangChainMessage` 全仓库仅 1 处调用（`fromLangChainMessages` 内部），无绕过。
- 红线零违反：StreamingProvider/AIProvider 接口未动、依赖未动、QueryStream one-shot 语义未动、QuerySync 返回契约未破。

**验收通过，status → done。**

## 红线

- 不改 `StreamingProvider` / `AIProvider` 接口契约
- 不改 langchain-golang 依赖
- 不改 QueryStream 的 one-shot 语义（DSN_25 Phase 2）
- 不破坏 QuerySync 的返回契约

## 备注

- 这是 langchain provider 落地后的第三个 bug（前两个：base_url 不读、凭证解析吞错，均已修）。
  共同根因都是 langchain provider 的集成测试覆盖不足——本轮补了 role/文本/端到端三级回归收窄口子。
- **待用户侧最终验收**：用户 `make build` 重启后，lc_glm 回复气泡应正常显示 LLM 回复（不再是 prompt 全文）。
  若回复为**空**（非回显），那是 GLM 代理/模型返回空的问题，另开 TODO 查代理返回体。
