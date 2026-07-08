---
id: "20260708-think-timeout-retryable"
title: "think-timeout 超时不再静默，归类为可重试的 timeout"
status: done
assignee: qa
priority: P0
created: "2026-07-08"
updated: "2026-07-08"
tags: [bug, provider, error-classification, frontend]
depends_on: []
---

# think-timeout 超时不再静默，归类为可重试的 timeout

## 背景

2026-07-08 11:29，用户在 "java hello world" room 发"继续"，agent（Alice Chen）
实际已开始 streaming 并调用工具，但整体响应耗时超过 `ThinkTimeout=120s`，
[event_scheduler.go:580](../../internal/engine/event_scheduler.go#L580) 的 chatCtx 到期，
返回 `context deadline exceeded`。

该错误在 [errors.go:54](../../internal/provider/errors.go#L54) 被归入 `ErrCatCancelled`，
导致 [event_scheduler.go:758 handleAgentFailure](../../internal/engine/event_scheduler.go#L758)
走**静默分支**：只发空 `stream.end` 清理 streaming 气泡，**不发 `agent.failed`、无失败提示、无重试按钮**。

用户感知：**"没反应"**。

**根因矛盾**：系统自己设的 120s think 上限触发的超时，被当作"用户主动取消"静默处理。

## 目标

把 think-timeout（`context.DeadlineExceeded`）从 `ErrCatCancelled` 拆出，归为独立的
`ErrCatTimeout`（retryable=true），使其走和 rate_limited/unknown 一样的失败路径：
**前端渲染失败气泡 + 手动重试按钮**（复用 DSN_30 已有的重试 UX）。

用户原话："超时没反应了的话，就跟之前 agent 报错一样，允许用户重试。"

## 方案（路径：新增 ErrCatTimeout 类别）

3 个 scheduler（event / orchestration / auto_chat）的 failure dispatcher 都只判断
`info.Category == ErrCatCancelled` 来决定静默。只要 DeadlineExceeded 不再等于 cancelled，
它们会**自动**走 `agent.failed` 分支——**无需改动 scheduler 逻辑**。

前端 [StreamingBubble.vue:43-44](../../web/src/components/StreamingBubble.vue#L43-L44) 用动态
i18n key `t('chat.error.${category}')`，非 exhaustive switch——补 i18n key 即可渲染。

## 子任务

- [x] P0-1: errors.go 新增 `ErrCatTimeout`，拆分 ClassifyError 的 DeadlineExceeded 分支
- [x] P0-2: errors_test.go 更新分类测试（Canceled→cancelled 保持；DeadlineExceeded→timeout）
- [x] P0-3: 前端 AgentErrorCategory 类型 + 中英文 i18n 补 timeout 类别

## 验收标准

- [x] `go build ./...` 通过
- [x] `go test ./internal/provider/` 通过，含 DeadlineExceeded→timeout 用例
- [x] 前端 `npm run typecheck`（或等价）+ `vitest` 通过（注：router/index.spec.ts 有 1 个 pre-existing 失败，与本改动无关，已 stash 验证）
- [x] **行为验证**：构造 `context.DeadlineExceeded` 经 `ClassifyError` 后 `Category==timeout && Retryable==true`；3 个 scheduler 的 handleXxxFailure 对该错误走 agent.failed 分支（非静默）
- [x] 不破坏现有 cancelled（用户主动取消）的静默行为

## 验证结果（QA 复核 2026-07-08）

- [x] A 范围核对 — 5 个目标文件 diff 内容**仅**含 think-timeout 相关改动（errors.go 拆分支、test 更新、types 加 'timeout'、i18n 加 timeout key）。**范围警示**：工作区另有 DSN_29 dashboard redesign 的大量未 commit 改动（handlers.go / DashboardView.vue / CreateRoomDialog.vue / RoomCard.vue / dashboard/ / composables/ / utils/ 等）及 i18n 文件里混入的 DSN_29 hero/kpi/viz/cta/sidebar 子命名空间——属工作区遗留**非本次任务混入**，但 commit 时须用 `git add` 精确指定这 5 个文件（或 `git add -p` 仅挑 timeout 行），避免把 DSN_29 改动裹进 think-timeout commit。
- [x] B 后端正确性 — `go build ./...` EXIT=0；`go test ./internal/provider/ -run TestClassifyError -v` 19 passed；全包 `go test ./internal/provider/` 208 passed。DeadlineExceeded（plain/wrapped/double-wrapped）→ ErrCatTimeout + Retryable=true；Canceled（plain/wrapped/double-wrapped）→ ErrCatCancelled + Retryable=false。errors.go 确认：常量 `ErrCatTimeout = "timeout"`；两个分支分开且先于 Claude-specific 分支；ErrCatCancelled 注释已更新（不再说 "or think timeout"）。
- [x] C 同族隐患扫描 — 3 个 scheduler 的 handleXxxFailure 全部**只**对 `ErrCatCancelled` 静默：event_scheduler.go:760、orchestration_scheduler.go:873、auto_chat_scheduler.go:894。DeadlineExceeded 现归 timeout，必走 agent.failed 分支。`claude.go:475` / `langchain.go:66` 是 provider 自动重试层（把 DeadlineExceeded 当 false 不自动重试，ctx 已死合理），与 UX 分类无关，无吞错隐患。grep 全仓无别处把 timeout/DeadlineExceeded 当 cancelled 静默处理。
- [x] D 前端 — `vue-tsc --noEmit` EXIT=0；vitest 全量 numTotalTests=341, numPassedTests=340, numFailedTests=1。**唯一失败**为 `router has a root chat route`（expected '/' actual '/chat'，src/router/__tests__/index.spec.ts:8）——**stash 验证**：stash 这 5 个目标文件后该测试仍以相同错误失败（numFailedTests=1），pop 后恢复，确属 pre-existing。types/index.ts:253 AgentErrorCategory 含 'timeout'；zh-CN.ts:114 / en-US.ts:113 chat.error.timeout 存在。
- [x] E 行为闭环 — think-timeout → ClassifyError → ErrCatTimeout(retryable=true) → 3 scheduler 非 cancelled 分支 → publish agent.failed（category=timeout, retryable=true）→ StreamingBubble.vue:44 动态 i18n key `t('chat.error.${category}')` 渲染"响应超时，请重试" + retryable=true 使 retryDisabled=false，重试按钮可点。闭环完整。

**最终结论：验收通过。** 功能正确，测试充分，无回归。commit 时注意精确 staged 这 5 个文件。

## 备注

- 不改 3 个 scheduler 的判断逻辑（只认 cancelled）
- 不改 ThinkTimeout 时长（120s 保持）——本次只解决"超时静默无反馈"，不解决"为什么慢"
- 慢响应根因（智谱端点 / prompt 膨胀）留作后续，不在本 todo 范围

## 关键文件索引

| 文件 | 改动 |
|------|------|
| `internal/provider/errors.go` | 新增 ErrCatTimeout + 拆分 ClassifyError |
| `internal/provider/errors_test.go` | 更新分类期望 |
| `web/src/types/index.ts` | AgentErrorCategory 加 'timeout' |
| `web/src/i18n/zh-CN.ts` | chat.error.timeout |
| `web/src/i18n/en-US.ts` | chat.error.timeout |
