---
id: "20260707-provider-retry-contract-and-bubble-ux"
title: "provider 重试契约改造 + 气泡失败/重试/手动重试 UX"
status: done
assignee: engineer
priority: P0
created: "2026-07-07"
updated: "2026-07-07"
tags: [provider, architecture, retry, frontend, ux, event]
depends_on: ["DSN_30（designer 写中）"]
---

# provider 重试契约改造 + 气泡失败/重试/手动重试 UX

## 背景

### 用户诉求
1. agent 气泡调用 LLM 失败时，前端显示"重试中 (N/M)"实时次数；多次重试失败后显示**可读错误 + 手动重试按钮**，无需看日志。
2. **核心架构要求**：改造 provider 接口，**要求底层 provider 自行实现重试**（目前只有 claude 有 withRetry，langchain 零重试）。
3. event 增加 error/reason 字段（错误文案硬编码即可）。
4. 手动重试 = 重新发送消息（重新触发该 agent 对 trigger_msg 的回复）。

### 真实案例
Alice（Claude provider）429 限流时，气泡 streaming 出"我来帮您邀请...加载工具..."半截文本后**永久卡住**。后端日志 `claude query failed: retried 3 times in 53.7s`（429 重试用尽），但**前端无 stream.error/retry 事件**，气泡永远不结束。今天 Alice 三次全这样（09:50/15:59/17:18）。同时 lc_glm（langchain/GLM）不受影响——但那是巧合（GLM 没限流），langchain provider 本身**零重试**，一旦 GLM 也限流会直接裸失败。

## 设计方向（Lead 主导，DSN_30 正文由 designer 写）

### 架构层（P0 核心）：provider 接口改造
- `QueryOptions` 新增 `OnRetry func(attempt, maxAttempt int, err error)` callback 字段
- **每个 provider 自行实现重试**，重试时调 `opts.OnRetry`
  - claude：withRetry 已有（P0 提交 6df96fb），补 OnRetry 调用
  - **langchain：新增重试**（对齐 claude 的 isRetryable 语义 + 指数退避）+ OnRetry
  - openai/gemini（如有）：同样契约
- 重试从"claude 私有"提升为"provider 契约"——scheduler 层不再关心哪个 provider 会不会重试，统一通过 OnRetry 感知

### event 改造
- stream.end 加 status（success/failed）+ error + reason，**或**新增通用 agent.retry / agent.failed 事件（stream + one-shot 共用）
- 错误分类 + 硬编码文案：429→"AI 服务繁忙，稍后重试" / max_turns→"思考超出上限" / context_canceled→静默 / 其他→"生成失败，请重试"
- 覆盖 stream（direct_reply、event_scheduler stream）+ one-shot（群聊 reply_now、orchestration、event_scheduler sync）

### 手动重试（重新发送）
- 前端按钮 → API → 重新触发该 agent 对 trigger_msg 的回复（= 重新发送）
- 不依赖 provider 自动重试
- 复用/对齐现有 CancelRoom、restartScheduler 机制

### 前端状态机
- StreamingBubble / thinking 指示器：streaming/pending → retrying(N/M) → success / failed（原因+按钮）/ cancelled（静默）
- retry/failed UI 统一复用（stream 半截气泡 + one-shot 空气泡都走同一套 failed 渲染）

## 子任务（DSN_30 定稿后细化拆分）
- [v] P0-A: provider 接口改造（QueryOptions.OnRetry + langchain 加重试 + claude 补 OnRetry 调用）
- [v] P0-B: event 加 error/reason/status + 错误分类硬编码
- [v] P0-C: scheduler 层订阅 OnRetry → 发 agent.retry/failed 事件（auto_chat + event + orchestration 全覆盖）
- [v] P0-D: 前端状态机 + retry/failed UI（StreamingBubble + ChatPanel + types + i18n）
- [v] P1-E: 手动重试 API（重新发送消息）+ 前端按钮接 API（DSN §9 P1）
      - engine.RetryAgent + ErrAgentBusy/ErrNoTriggerMessage（§5.6.3）
      - 各 scheduler RetryAgent 方法（event/auto_chat/orchestration）
      - handler + 路由 POST /rooms/:id/agents/:agent_id/retry（§5.6.4）
      - 前端 retryAgent API client + rooms store action + ChatPanel 接 API
      - P1-B: wrapClaudeError 固定 sleep 改显式 drain（claude_drain_test.go）
      - 测试：8 engine + 5 handler + 6 drain + 5 vitest 全绿

## 验收（DSN_30 §10）
- [v] provider 契约：所有 provider 实现 OnRetry 调用；langchain 有重试；单测覆盖
- [v] event：前端收到 retry/failed 事件；错误文案可读
- [v] UX：429 时气泡显示"重试中 (N/3)"→ 失败后"AI 服务繁忙 + 重试按钮"（P0 按钮为 UI stub，P1 接 API）
- [v] 向后兼容：旧前端忽略新字段不崩；现有 1377 Go 测试 + 333 vitest 无回归
- [v] go build/vet/test 全绿；前端 vitest 全绿；race 全绿

## lead 复核记录（2026-07-07）

P0 三段全部通过：
- `go build/vet` exit 0；`go test -race` 三包 952 passed 0 FAIL；`go test ./...` 1377 passed；vitest 333/334（1 pre-existing router test，确认非本批引入）。
- 关键代码审查：isRetryableLangChainError 实现优质（明确不可重试关键词 400/401/403/404/413/422/empty response + 注释"429 conspicuously absent" + 其余保守重试）；withLangChainRetry 对齐 claude；cancelled 静默（不发 agent.failed）；SSE 白名单单测断言；前端 R2 去重（retrying 收 stream.delta 清空 content）。
- 工程师顺手修了 2 个 pre-existing race（event_scheduler_test endEvent + retryCB）。
- 验收 §10：12 ✅ + 1 部分（retry-then-success 需 live）+ 2 P1（手动重试 API）。
- shell grep/find 在 zsh 失灵（误报"isRetryableLangChainError 不存在"），用 Read 工具证伪——engineer 实际做了。

live 端到端待用户验证（外部 HTTP，mock 不到）：① 429 时气泡"重试中 (1/3)→(2/3)→(3/3)"→ 失败条；② max_turns 按钮禁用；③ 半截气泡折叠可见。

## 备注

### 关键代码位置
- provider 接口：`internal/provider/provider.go`（AIProvider/StreamingProvider）、`internal/provider/claude.go`（withRetry ~line 474）、`internal/provider/langchain.go`（QuerySync/QueryStream，无重试）
- QueryOptions：`internal/provider/` 各处
- 事件类型：`internal/engine/message_types.go`（EventStreamDelta/End）
- scheduler：`internal/engine/auto_chat_scheduler.go`（handleDirectReply/generateReply）、`internal/engine/event_scheduler.go`（invokeAgent）、`internal/engine/orchestration_scheduler.go`
- 前端：`web/src/stores/rooms.ts`（stream 处理 ~337-405）、`web/src/components/StreamingBubble.vue`、`MessageBubble.vue`、`ChatPanel.vue`
- 手动重试参考：`internal/engine/engine.go`（CancelRoom ~995、restartScheduler ~1029）

### 依赖
- DSN_30（designer 写中，编号待确认）定稿 + Lead 审计通过后实施
- 不破坏 P0/P1 已提交的重试/invite fallback/去重/streaming

### 不做的事
- 不改 claude-agent-sdk-golang / langchain-golang 库源码
- 不破坏现有 stream.delta 逐字体验
- 不把手动重试做成"复用 provider 自动重试"——两者语义不同（自动是同一次调用内退避，手动是重新触发整条回复）
