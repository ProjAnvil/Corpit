---
id: "20260713-memory-chinese-retrieval-fix"
title: "memory 子系统中文检索修复（DSN_36 §2.4 阻塞项）"
status: pending
assignee: lead
priority: P2
created: "2026-07-13"
updated: "2026-07-13"
tags: [memory, retrieval, chinese, dsn-36, blocked]
depends_on: []
---

# memory 子系统中文检索修复（DSN_36 §2.4 阻塞项）

## 背景（DSN_36 Batch E live eval 发现）

DSN_36 §2.4 MemorySelector 实施完成（commit 6cafd00），wiring 正确（memorySelectorImpl 双路检索 + budget 贪心），但 **Batch E live eval 的 TC-M1 FAIL**：
- `reply_contains:Alice:Kafka` 仅 2/5 (40%) < 60% threshold，且 2 个 PASS 是假阳性（Alice 猜测选项提到 Kafka，非 memory 回忆）
- 实际 memory 命中：0/5

## 根因（Lead 判断，非 2.4 wiring bug）

memory 存储**成功**（5/5 `injected memory` log，MemoryManager.Store OK），但**检索失败**：
- 2.4 的 MemorySelector 复用 `memory.Manager.Search`（双路：episodic + semantic）→ 返回空
- agent 主动调 MCP 工具 `corpit_search_memory("消息队列")` / `corpit_recall_memory("消息队列 决策")` → 也返回空
- FTS5 搜索 "消息队列" 没匹配到存储 content "团队在 Q2 决定采用 Kafka 作为消息队列"

→ 根因在 **memory engine 检索层**（chromem-go 向量检索 + FTS5 fallback，见 internal/memory/embedding.go:37），对**中文 query 匹配不到中文 content**。这是 memory 子系统的既有局限（DSN_28 实现），不在 DSN_36 §2.4 范围。2.4 的 MemorySelector wiring 无辜。

## 待调研的根因方向（派 designer）

1. **向量检索**：chromem-go 的 embedding 模型对中文的支持（默认 text-embedding-3-small？中文 embedding 质量如何？是否有 base_url 配的 embedding endpoint？）
2. **FTS5 fallback**：unicode61 tokenizer 对中文分词（"消息队列" 分成单字？查询匹配规则？是否需要 icu/jieba tokenizer？）
3. **scope/ownerID/category 过滤**：存储用 ScopeAgent + category="decision"，检索时 scope 匹配但 category/ownerID 过滤是否过严？
4. **索引时机**：Store 后索引是否立即可查（事务/异步索引延迟？）

## 目标

修复 memory 子系统对中文 content 的检索能力，使 MemorySelector（DSN_36 §2.4）和 MCP 工具（corpit_search_memory / corpit_recall_memory）能正确检索中文 memory。

## 验收

- TC-M1 重跑：`reply_contains:Alice:Kafka` ≥ 60%（5 repeats，deepseek-v4-pro，EVAL_PROVIDER）
- memory.Manager.Search 对中文 query 的 recall 显著提升（单测覆盖中文 content + 中文/英文 query）
- 不破坏现有英文 memory 检索（回归）

## 备注

- **DSN_36 §2.4 状态**：实施完成 + wiring 正确，但因本阻塞项**默认 memory_enabled=false**（不启用 memory 注入），待本 todo 修复后重跑 eval 再启用。
- **优先级 P2**：memory 注入是增量优化，非 DSN_36 主目标（主目标 ContextAssembler 统一 + compaction 已达成）。
- 涉及 memory 子系统（DSN_28），可能需要新 DSN 或 ADR（FTS5 tokenizer 选型 / embedding 模型选型）。
- 相关 eval 数据见 /tmp/eval-batch1.log（TC-M1 详细 log）。
