---
id: "20260707-langchain-streaming-and-invite-prompt"
title: "langchain 真 streaming（0.3.1 StreamEvents）+ invite prompt 强化禁用 Bash 拉人"
status: done
assignee: lead
priority: P0
created: "2026-07-07"
updated: "2026-07-07"
tags: [provider, langchain, streaming, prompt, bugfix]
depends_on: []
---

# langchain 真 streaming + invite prompt 强化

## 背景（两个用户报告的问题）

### 问题 1：langchain agent 无 streaming（整段输出）
用户已把 langchain-go 升级到 **v0.3.1**（支持 streaming），但 langchain agent（lc_glm）回复仍是整段输出，无逐字 streaming。

根因：
- `internal/provider/langchain.go` `QueryStream`（line 189-215）仍用 `agent.Invoke`（one-shot），没用 0.3.1 的 `agent.StreamEvents`
- 0.3.1 的 streaming 入口：`langchain/agents/stream.go:135` `Agent.StreamEvents(ctx, msgs) (runnables.Stream[StreamEvent], error)`
- 配置链路半断：`AutoChatConfigFromSettings` **读了** `sc.StreamOutput`（engine.go ~line 1520 区域）✅，但 `ConversationConfigFromSettings`（event_scheduler 用，line 945-968）**没读** StreamOutput → event_scheduler 走的 room 永远用默认值

### 问题 2：Alice 拉人用 Bash 而非 corpit_invite_agent
用户让 Alice 拉人，Alice 用 Bash（被 sandbox 标记 "unknown command risk"）而非 invite tool。今天 mcp.log 无任何 Alice tool 调用，印证她没用 corpit_invite_agent。

根因：
- `internal/agent/prompt.go:276` 已说 "Do NOT proactively invite... Only use corpit_invite_agent when a human user **explicitly asks**"——逻辑对，但**没禁止用 Bash** 做 member 管理
- Claude agent 的 `defaultBuiltinTools` 含 Bash（provider/claude.go:32），LLM 在 prompt 引导不够强时天然倾向 Bash
- P1 加的 invite room fallback 在这种情况下完全不触发（agent 压根没调 invite tool）

## 子任务

### P0-A：langchain QueryStream 改用 StreamEvents（真 streaming）

`internal/provider/langchain.go` `QueryStream`（line 189-215）：

1. **先读 0.3.1 API**：`langchain/agents/stream.go`（StreamEvent 类型 + StreamEvents 实现）、`core/runnables`（Stream 接口的 `Next(ctx) (T, bool, error)` / `Close()`）。关键事件类型（stream.go:41-68）：
   - `StreamModelDelta`（"model_delta"）：`Text` 字段是 text delta 字符串 → 调 `cb(event.Text)`
   - `StreamEnd`（"end"）：terminal，`Message` 是最终 assembled AI message → 用 `fromLangChainMessages` 转成 `[]ProviderMessage` 返回
   - `StreamModelEnd`（"model_end"）：单次 model call 的完整 message（中间事件）
2. 改 QueryStream：`stream, err := agent.StreamEvents(ctx, toLangChainMessages(prompt))`，循环 `stream.Next(ctx)`，对 model_delta 发 cb，end 时从 event.Message 收集最终 result。
3. 保留 `isEmptyProviderMessages` 检查 + `emptyResponseError`。
4. ctx 取消时 `stream.Close()` 释放。
5. **去重保护**：StreamEvents 的 model_end / end 都带 assembled message，注意只从 end 事件取最终 result（不要把 delta + end message 都转成 ProviderMessage，否则又会重复——参见上批 fromLangChainMessage 去重修复）。

### P0-B：ConversationConfigFromSettings 读 StreamOutput

`internal/engine/engine.go` `ConversationConfigFromSettings`（line 945-968）：
- 加 `cfg.StreamOutput = sc.StreamOutput`（对齐 AutoChatConfigFromSettings）
- 确认 `RoomConversationConfig` 有 `StreamOutput` 字段（没有则补，并在 event_scheduler.go 里用它选 stream vs sync 路径，对齐 auto_chat_scheduler.handleDirectReply 的 if StreamOutput 分支）
- 注意：event_scheduler 调用 agent 的路径可能和 auto_chat_scheduler 不同，确认 stream 路径接 `rt.ChatStream`（发 delta 事件）、sync 路径接 `rt.Chat`

### P0-C：invite prompt 强化禁用 Bash 拉人

`internal/agent/prompt.go` Work Principles 第 1 条（line 276 附近）：
- 现有："Do NOT proactively invite... Only use corpit_invite_agent when a human user explicitly asks"
- **强化**：加一句明确禁用 Bash/shell 做 member 管理。建议措辞：
  > **NEVER use Bash, shell, or any built-in tool to invite/create/remove room members.** Membership operations MUST go through `corpit_invite_agent` / `corpit_create_room` / `corpit_remove_member`. Bash cannot manage members; using it will fail.
- 不破坏现有语义（仍"禁止主动 invite"，只强化工具选择）
- 评估：是否在 sandbox PreToolUse hook 对 member 管理相关 Bash 命令加额外拦截（额外保险，可选）

## 验收

- [v] P0-A：QueryStream 改用 StreamEvents；单测 mock StreamEvents 返回 model_delta 序列 → 断言 cb 被逐次调用 + 最终 ProviderMessages 正确（不重复）。
- [v] P0-A：isEmptyProviderMessages / emptyResponseError 逻辑保留。
- [v] P0-B：ConversationConfigFromSettings 读 sc.StreamOutput，单测覆盖。
- [v] P0-B：event_scheduler 根据 StreamOutput 选 stream/sync 路径（若原无分支，补齐）。
- [v] P0-C：prompt.go 强化措辞；Alice 新 system prompt（bootAgent 后）含明确禁用 Bash 拉人。
- [v] `go build ./...` / `go vet ./...` exit 0；`go test ./...` 全绿。
- [v] **用原始命令 exit code + 测试 JSON 权威数字**，不信 IDE/harness。
- [ ] （live，用户验证）lc_glm 回复逐字 streaming；Alice 拉人用 corpit_invite_agent 而非 Bash。

## 红线
- 不改 langchain-golang 库。
- 不破坏 0.3.1 兼容（StreamEvents 不可用时优雅处理）。
- 不破坏现有 invite prompt 语义（"禁止主动 invite"保留）。
- P0-A 务必注意去重（只从 StreamEnd 取最终 result，不要 delta + end 都转）。
- 不要自己 commit（lead 统一 commit）。

## lead 复核记录（2026-07-07）

代码审查通过：
- **P0-A** QueryStream 去重契约严格（model_end 显式 no-op，只从 StreamEnd.State["messages"] 取 result）—— 采纳 engineer 决策 1（State["messages"] 而非 ev.Message，与 QuerySync 一致 + 不丢多轮中间 message，去重仍满足）。isEmptyProviderMessages/emptyResponseError 保留。
- **P0-B** event_scheduler 加 stream/sync 分支（ChatStream 发 delta + publishStreamEnd，PASS 路径也发 stream.end 清理气泡）—— 采纳 engineer 决策 3（总发 stream.end 更稳健，不留孤儿气泡）。ConversationConfig + EventDrivenConfig 都读 StreamOutput。
- **P0-C** prompt 第 1 条强化明确禁用 Bash 管理 room 成员，保留"禁止主动 invite"语义。

engineer 决策 2（RoomConversationConfig.StreamOutput 当前装饰性，RoomScheduler 未实现 streaming）—— 接受为防御性补齐，未来 RoomScheduler 加 streaming 时即生效。

原始命令验证：`go build ./...` exit 0；`go vet` exit 0；`go test -race` 三包 exit 0；`go test ./... -count=1` 全绿（1304 passed，0 fail）。

**live 端到端待用户验证**（外部 HTTP，mock 不到）：① lc_glm 回复逐字 streaming；② Alice 拉人时用 corpit_invite_agent 而非 Bash。

## 备注

### 关键代码位置
- langchain QueryStream：`internal/provider/langchain.go:189-215`
- langchain 0.3.1 streaming：`~/go/pkg/mod/github.com/projanvil/langchain-golang@v0.3.1/langchain/agents/stream.go:135`
- StreamEvent 类型：stream.go:41-79（model_delta 的 Text 字段是逐字 delta）
- ConversationConfig：`internal/engine/engine.go:945-968`
- invite prompt：`internal/agent/prompt.go:276`
- Claude 内置 Bash：`internal/provider/claude.go:32`（defaultBuiltinTools）

### 不做的事
- 不改 langchain-golang 库源码。
- 不改 P0/P1 已提交的 429 重试 / invite room fallback / fromLangChainMessage 去重。
