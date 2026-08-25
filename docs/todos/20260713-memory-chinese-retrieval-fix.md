---
id: "20260713-memory-chinese-retrieval-fix"
title: "memory 子系统中文检索修复（DSN_36 §2.4 阻塞项）"
status: done
assignee: lead
priority: P2
created: "2026-07-13"
updated: "2026-07-13"
completed: "2026-07-13"
status_note: "已完成。QA 6 项验收全 PASS，TC-M1 80%"
tags: [memory, retrieval, chinese, dsn-36, fts5, tokenizer, trigram]
depends_on: []
---

# memory 子系统中文检索修复（DSN_36 §2.4 阻塞项）

## 背景（DSN_36 Batch E live eval 发现）

DSN_36 §2.4 MemorySelector 实施完成（commit 6cafd00），wiring 正确（memorySelectorImpl 双路检索 + budget 贪心），但 **Batch E live eval 的 TC-M1 FAIL**：
- `reply_contains:Alice:Kafka` 仅 2/5 (40%) < 60% threshold，且 2 个 PASS 是假阳性（Alice 猜测选项提到 Kafka，非 memory 回忆）
- 实际 memory 命中：0/5

## 根因（Lead 调研确认，2026-07-13）

**FTS5 `unicode61` tokenizer 对 CJK 的固有局限**——存储成功但检索 0 命中：

- `memories_fts`（[internal/storage/migrations.go:233](../../internal/storage/migrations.go#L233) 单库 / [L505](../../internal/storage/migrations.go#L505) per-corp）用默认 `unicode61` tokenizer
- SQLite 把 CJK 字符归为 "token character"，但中文无词间空格 → **整段连续中文成一个巨型 token**（如存 "作为消息队列" 成单 token，查 "消息队列" 是另一 token → 精确不匹配 → 0 命中）
- 调用链全覆盖确认：MemorySelector → `memory.Manager.Search` → engine.Search → FTS5Engine/HybridEngine fts5 腿 → `MemoryRepo.Search` → `memories_fts MATCH`；MCP `corpit_search_memory` 同链
- 业界共识（dev.to / Zenn / Stack Overflow / SQLite Forum 多源）：unicode61 对 CJK 子串查询静默返回 0 结果

## 选型决策（Lead）

**主方案：trigram tokenizer**（`tokenize='trigram'`）—— 纯 schema migration，modernc.org/sqlite v1.48（SQLite 3.49+）支持，3 字符滑窗天然支持 CJK 子串。备选 bigram/jieba/ICU（ICU 需 CGO 排除）。详见 `docs/design/DSN_37_memory_chinese_retrieval.md`。

## 子任务

- [x] **设计（DSN_37）**：corpit-designer 写 `docs/design/DSN_37_memory_chinese_retrieval.md`
- [x] **实施**：corpit-engineer 按通过审计的 DSN_37 编码（Lead 审计修正 backfill 列顺序 bug）
- [x] **验证**：corpit-qa 验收（单测 + 回归 + live eval TC-M1 重跑）

## 验收（全部 PASS）

- [x] **TC-M1 重跑**：`reply_contains:Alice:Kafka` **4/5 = 80%** ≥ 60%（5 repeats，deepseek-v4-pro）；run 1/2/3/5 真阳性（Alice 明确引用 stored memory），对比修复前 40% 假阳性
- [x] **中文 recall 单测**：`TestFTS5Engine_ChineseSearch` `-json` 铁证——query="消息队列" 命中含 "Kafka" 的中文 content（真实 modernc SQLite + trigram，修复前 0 命中）
- [x] **英文回归**：`EnglishSearch_NotRegressed` + 40 个 FTS5Engine/Manager/Hybrid 回归测试全过，不退化
- [x] **DSN_37 通过 Lead 大方向审计**：7 项全过（审计修正 backfill 列顺序）

附加：`go build ./...` exit 0；storage+memory 260 passed、下游 agent/context+mcp 160 passed；vet/gofmt 全绿；改动范围零 scope creep（messages_fts 保持 unicode61 未改，符合 DSN §8 follow-up）。

## 完成记录（2026-07-13）

| 阶段 | 产出 |
|------|------|
| 调研 | Lead 定位根因（FTS5 unicode61 CJK 粘 token，多源验证）+ 选型 trigram |
| 设计 | DSN_37（corpit-designer）：trigram + schema 双轨 migration + repo 层 LIKE fallback |
| 审计 | Lead 大方向通过，修正 backfill SQL 列顺序 bug（category/tags 曾互换，对照 trigger 权威顺序纠正） |
| 实施 | corpit-engineer：migrations.go（trigram DDL + rebuild V15/V14）+ memory_repo.go（rune 判断 + searchLike）+ 8 单测 |
| 验证 | corpit-qa：6 项验收全 PASS（含 TC-M1 live 80%） |

**改动文件**：
- `internal/storage/migrations.go`（+98：trigram 建表 + `ddlMemoriesFTSTrigramRebuild` + V15/V14 注册）
- `internal/storage/repository/memory_repo.go`（+31：`searchLike` + rune 判断）
- `internal/memory/engine_chinese_search_test.go`（新，5 case）
- `internal/storage/repository/memory_repo_chinese_test.go`（新，3 case）
- `docs/design/DSN_37_memory_chinese_retrieval.md`（新）+ DSN_INDEX 登记

## 后续（非本 todo 范围）

- **DSN_36 §2.4 启用**：本修复解除 memory 中文检索阻塞，`memory_enabled` 可从 false 改 true（DSN_36 §2.5 移除 flag 时统一处理）。memory-chinese-retrieval-weak 记忆已更新为已修复。
- **messages_fts 同族**：`messages_fts`（[migrations.go:611](../../internal/storage/migrations.go#L611)）仍是 unicode61，待 message 中文检索需求出现时按 DSN_37 同模式修（DSN §8 follow-up）。
- **commit**：改动未提交，待用户指示（本会话不自动 commit）。

## 看板

```kanban
memory-chinese-retrieval-fix:
  待办:
  进行中:
  待验证:
  阻塞:
  已完成:
    - 设计 DSN_37（trigram tokenizer 选型 + migration + reindex + 查询适配） @designer
    - Lead 大方向审计 DSN_37（通过，修正 backfill 列顺序 bug） @lead
    - 实施 DSN_37（schema migration + repo 查询适配 + 单测） @engineer
    - QA 验证 6 项全 PASS（含 TC-M1 live 80%） @qa
```
