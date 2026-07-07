---
id: "20260708-mention-aliases-and-tool-scene"
title: "@mention 别名字典统一 + tool 场景化注入 + prompt 自动生成（DSN_31 P0-P2）"
status: in-progress
assignee: lead
priority: P0
created: "2026-07-08"
updated: "2026-07-08"
tags: [mention, prompt, tool-governance, architecture]
depends_on: ["DSN_31"]
---

> **2026-07-08 engineer 进度**：P0 已实施完成（统一 helper + Aliases + 4 处 scheduler + EventAgentMentioned + prompt 引导 + 34 单测），等待 QA 验证。详见下方 P0 checklist（全部 `[v]`）。


# @mention 别名字典统一 + tool 场景化注入 + prompt 自动生成

## 背景

DSN_31 审计通过（Lead + 产品 + 架构三视角一致）。本 TODO 实施 DSN_31 P0-P2。

核心问题：
1. **@mention 失效**：agent 之间叫 First name（"Bob"）唤不起 mention——现状 `containsName`/`extractMentions` 全名匹配（"Bob Wu"），"Bob" 不是子串 → Bob 不被 mentioned → 走正常 scoring → SILENCE。4 处 scheduler（auto_chat/event/orchestration/scheduler）还各有本地实现，行为不一致。
2. **prompt 膨胀**：tool 增多（21+）→ system prompt 维护爆炸（Work Principles 13 条 + tool list 手写）。

## 设计依据

`docs/design/DSN_31_mention_tool_and_prompt_governance.md`（Lead 审计通过）：
- **论证 1 推 B 方案**（不 tool 化）：统一 `ExtractMentions` helper + `Profile.Aliases` + 4 处 scheduler 统一 + system prompt 引导用 `@{full_name}`/`@{agent_id}`（不调 mention tool）。A（tool 化）有硬伤（LLM 工具使用率 + 4 处 scheduler 改造 + Message schema）被否决。
- **论证 2 推方向 5+3+2**（不全 DB 化）：代码 ToolSchema 加 Scene 元数据 + boot 按场景过滤 + prompt 从 tool description 自动生成。全量 DB 化被否决（附录 A：DB 化是 per-corp 差异化专用工具，和防膨胀正交）。

## Kanban 看板

```mermaid
kanban
  todo[待办]
    p2[P2: prompt 自动生成 Available Tools 段]
  inprogress[进行中]
    p1[P1: ToolSchema 加 Scene 元数据 + 场景化注入]@{ priority: High }
  verify[待验证]
    p0[P0: mention.go 统一 helper + Aliases + 4 处 scheduler]@{ priority: Very High }
  blocked[阻塞]
  done[已完成]
```

## 子任务（DSN_31 §7 P0-P2）

### [v] P0：@mention 统一 helper + Aliases（DSN_31 §3.5）

- [v] **新建 `internal/engine/mention.go`**：
  - `ExtractMentions(content string, registry *AgentRegistry) []MentionMatch`——4 层解析（first match wins，不跨层 fallback 避免误触）：
    1. `@{agent_id}` literal → 精确匹配 Profile.ID
    2. `@{full_name}` → EqualFold Profile.Name
    3. `@{alias}` → EqualFold Profile.Aliases（新字段）
    4. `@{first_name}` → EqualFold Profile.Name 首 token；**仅当 first-name 在 corp 内唯一解析**才触发，多匹配则不 mentioned（要求发送者更具体）
  - **first-name 层在整个消息存在 `@{full_name}` 或 `@{agent_id}` 命中时完全抑制**（防止 "Bob Smith is wrong" 误触 "Bob Wu"）
  - `ContainsNameFallback(content, name)`——legacy "name anywhere" 检查，收紧为 case-insensitive **word-boundary** 匹配（修 "Bob Smith" → "Bob Wu" 子串误触），仅用于 IGNORED-edge 检测，不参与 exclusive gate
  - 解析正则 `@(\w[\w.-]*)`（兼容 `.` `-` 支持 agent_id 形态如 `01J...` ULID）
- [v] **`internal/agent/profile.go`**：`Profile.Aliases []string`（omitempty）
- [v] **4 处 scheduler 统一调 `ExtractMentions`**（DSN_31 §3.5.3）：
  - `auto_chat_scheduler.go`（~L275 extractMentions + ~L352 containsName）
  - `event_scheduler.go`（~L882 本地 extractMentions 删除）
  - `orchestration_scheduler.go`（~L421 resolveHandoffTarget）
  - `scheduler.go`（~L614 PriorityRoundRobin）
- [v] **EventAgentMentioned 复活**：ExtractMentions 触发时 publish（每个被 @ 的 agent 一条），用于前端高亮 + 审计
- [v] **system prompt 引导**（prompt.go Work Principles 加一条）："想专门让某人回答，在消息里写 `@{full_name}`（或 `@{agent_id}` 精确）。First-name alias 仅在无歧义时生效。**不要调用单独的 mention tool**——@ 符号在消息文本里处理。"
- [v] **seed/配置**：agent profile JSON 可选 `aliases`，缺省空；生成 agent 时可从全名派生 First（DSN_31 不强制所有 agent 配 alias——first-name 唤起由数据声明，非代码硬编码）

### [ ] P1：ToolSchema 加 Scene 元数据（DSN_31 §4 方向 5）

- [ ] `ToolSchema` 加 `Scene []string` 字段（值：`core`/`dm`/`group`/`task`/`orchestration`）
- [ ] 各 tool 注册点补 Scene（`internal/mcp/tools_chat.go`/`tools_task.go`/`tools_memory.go`/`tools_agent.go`）：
  - **core**（always-on，≤6）：send_message / get_messages / whoami / list_colleagues
  - **group**：invite_agent / create_room / remove_member / leave_room / list_members
  - **dm**：direct_message
  - **task**：create_task / create_subtask / assign_task / update_task_status / list_my_tasks
- [ ] boot 时按 room 类型过滤 tool（DM room 不暴露 group tool 等）—— `AsProviderTools` / scheduler 注入处

### [ ] P2：prompt 自动生成 Available Tools 段（DSN_31 §4 方向 3）

- [ ] `prompt.go`：Available Tools 段从 tool 元数据（name + description + scene）自动生成，替代手写 tool list（line 289-320 区域）
- [ ] Work Principles 精简（13 → ≤8）：合并 rule 1+2（invite）、11+12（task lifecycle）、3+5（proactive + colleagues），累计 tool 名引用从 14 次降

## 验收（DSN_31 §10）

- [v] **P0（单测层）**：agent 叫 "Bob"（First）能唤起 Bob 回复（当 Bob 在 corp 内 first-name 唯一）；`@{agent_id}` 精确匹配；"Bob Smith" 不误触 "Bob Wu"（word-boundary + first-name 抑制）；4 处 scheduler 行为一致（归一到 mention_test.go，34 单测全绿）—— **live 端到端验收留给 QA**
- [ ] **P1**：DM room 不暴露 group tool；tool 数按场景减少；核心 always-on ≤6
- [ ] **P2**：prompt Available Tools 段自动生成（手写 tool list 删除）；Work Principles ≤8 条
- [v] `go build/vet/test` exit 0（原始命令）；`go test -race` 无 race（1430 测试全绿）；vitest 仅 1 个预存失败（router 测试，与 P0 无关——`b46fc79 feat(web): Dashboard 设为默认首页` 改了根路由但未更新测试）
- [ ] live：agent 自然叫名字能触发对方回复；@ 前缀精确触发

## 备注

### 关键代码位置
- mention（新建）：`internal/engine/mention.go`
- Profile：`internal/agent/profile.go`
- 4 处 scheduler：`auto_chat_scheduler.go` / `event_scheduler.go` / `orchestration_scheduler.go` / `scheduler.go`
- prompt：`internal/agent/prompt.go`（Available Tools 段 ~289-320 + Work Principles ~276-288）
- ToolSchema：`internal/mcp/server.go`（ToolSchema 定义）+ tools_*.go（注册点）

### 不做的事（本批）
- P3（Work Principles 场景化分组）、P4（tool 合并裁剪，需 60 天 alias 期）、P5（per-corp override DB 表）—— 按需，独立批次
- 全量 tool DB 化（DSN_31 附录 A 已否决）
- @mention tool 化（DSN_31 §3.2 已否决 A 方案）

### Lead 决策（DSN_31 §9 七点，全部接受 designer 推荐）
1. 接受 B 方案 2. 接受 Profile.Aliases 3. 接受方向 5+3+2 + 不全 DB 化 4. handler_ref 留 P5 5. tool 合并 P4 本批不做 6. P0-P2 一个批次 7. per-corp 差异化非当前需求