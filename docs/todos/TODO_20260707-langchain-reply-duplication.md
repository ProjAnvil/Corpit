---
id: "20260707-langchain-reply-duplication"
title: "langchain agent 单条回复内容重复（fromLangChainMessage Content/ContentBlocks 去重）"
status: done
assignee: lead
priority: P0
created: "2026-07-07"
updated: "2026-07-07"
tags: [provider, langchain, bugfix]
depends_on: []
---

# langchain agent 单条回复内容重复

## 背景

用户报告 langchain agent（lc_glm，GLM partner）的**单条回复气泡里文本完整重复 2 次**。

DB 证据（`~/.corpit/corps/Corpit IT/corp.db`，room `01KWHHSQVJ2A009MGRWXSD4ZBG`）：
lc_glm 2026-07-07 01:48:05 的回复（175 字符）是同一段自我介绍 **完整重复 2 次**：
```
你好！👋 我是 **lc_glm**，Corpit IT 的产品经理...随时聊！😊
你好！👋 我是 **lc_glm**，Corpit IT 的产品经理...随时聊！😊
```

影响所有 langchain agent（任何 partner 返回 AI message 同时填 Content + ContentBlocks 的都会重复）。

## 根因

`fromLangChainMessage`（`internal/provider/langchain_convert.go:122-164`）对 AI message 的文本转换**没有去重**：

- line 139-141：`m.Content`（flat string）→ append 一个 ContentText block
- line 145-152：`m.ContentBlocks`（结构化）→ 又 append 一遍

langchain-golang 的 `messages.Message`（`core/messages/messages.go:38-41`）有独立的 `Content string` 和 `ContentBlocks []ContentBlock` 两个字段。GLM partner 返回的 AI message **两者都填且内容相同**（Content = 聚合文本，ContentBlocks = 同内容的 `[{type:text,text:...}]`），导致同一段文本被转成 **2 个 ContentText block**。

下游放大：
- `QueryStream`（`langchain.go:202-209`）遍历每个 text block 调一次 `cb` → 前端收到 2 段相同 delta
- `runtime.go` ChatStream 把 2 个 block 用 `\n` 拼接成 `response` → 存库的 reply 就是重复内容

注释（langchain_convert.go:143）假设 partner "二选一"填充，但实际 GLM 两个都填，假设不成立。

## 修复方向

`fromLangChainMessage` 对文本去重：**ContentBlocks 含 text block 时优先用 ContentBlocks，不再 emit flat Content；二者不重复**。

参考策略（engineer 评估最简洁正确的）：
- **A（推荐）**：先收集 ContentBlocks 里的 text block；如果 ContentBlocks 有任何 text block，就用它们，**跳过** flat Content；只有 ContentBlocks 完全没有 text 时才 fallback 到 flat Content。
- B：检测 flat Content 是否等于某个 ContentBlock.text，相等则去重。
- C：按 text 值 dedup。

A 最简洁。注意保留 ContentBlocks 里**多个不同** text block 的情况（理论上可能，都要保留），只去重 flat Content 与 ContentBlocks 的重复。

## 验收标准

- [v] 单测：构造 `Content="X"` 且 `ContentBlocks=[{type:text,text:"X"}]` 的 AI message → `fromLangChainMessage` 只产 **1 个** ContentText（断言 `len(pm.Content)==1` 且 Text=="X"）。（`TestFromLangChainMessage_DedupesContentAndContentBlocks/content_equals_contentblock_text`）
- [v] 单测：只有 flat `Content="X"`（ContentBlocks 空）→ 1 个 ContentText。（`TestFromLangChainMessage_DedupesContentAndContentBlocks/flat_content_only`）
- [v] 单测：只有 `ContentBlocks=[{text:"A"},{text:"B"}]`（Content 空）→ 2 个 ContentText（A、B，不重复）。（`TestFromLangChainMessage_DedupesContentAndContentBlocks/two_distinct_contentblocks`）
- [v] 单测：`ContentBlocks=[{type:text,text:"A"},{type:text,text:"B"}]` 且 `Content="A"`（Content 只重复其中一个）→ 产 2 个（A、B），flat Content 不额外 emit。（`TestFromLangChainMessage_DedupesContentAndContentBlocks/content_duplicates_one_of_contentblocks`）
- [v] 回归：现有 `fromLangChainMessages` 过滤 input role 的测试（TestFromLangChainMessages_FiltersInputRoles 等）全过。
- [v] `go build ./...` / `go vet ./...` exit 0；`go test ./internal/provider/ -count=1` 全绿。
- [v] **用原始命令 exit code + 测试 JSON 权威数字**，不信 IDE/harness。
- [ ] （可选）端到端：lc_glm 实跑，DB content 不再重复。

## lead 复核记录（2026-07-07）

代码审查通过：`fromLangChainMessage` 去重逻辑正确（ContentBlocks 含 text block 时优先用它并跳过 flat Content；保留多个不同 text block；非 text block 如 image_url 不触发该路径，正确 fallback 到 flat Content）。RoleTool / ToolCalls / input role 过滤未动，红线遵守。

原始命令验证：`go build ./...` exit 0；`go vet ./internal/provider/` exit 0；`go test -count=1 ./internal/provider/` exit 0 / 132 passed；目标测试（去重 4 子场景 + 边界 2 + 回归 3）11 passed。

**live 端到端待用户验证**：单测 mock 不到 GLM partner 真实返回格式（外部 HTTP），需实跑 lc_glm 确认 DB 回复不再重复。

## 备注

### 关键代码位置
- bug 点：`internal/provider/langchain_convert.go:122-164`（fromLangChainMessage）
- 下游放大（不改）：`internal/provider/langchain.go:202-209`（QueryStream cb 遍历）、`internal/agent/runtime.go:255-272`（ChatStream 拼接 response）
- Message 结构：`~/go/pkg/mod/github.com/projanvil/langchain-golang@v0.1.0/core/messages/messages.go:38-41`

### 不做的事
- 不改 langchain-golang 库（第三方）。
- 不改 QueryStream / runtime.go（根因在 convert 层，改那里一举两得）。
- 不破坏 tool_use / tool_result / 过滤 input role 的现有行为。
