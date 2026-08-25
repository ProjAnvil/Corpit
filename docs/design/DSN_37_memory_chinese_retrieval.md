# DSN 37: Memory 子系统中文检索修复（Trigram Tokenizer）

## 1. 背景

### 1.1 问题发现

DSN_36 §2.4 MemorySelector 实施完成（commit 6cafd00），wiring 正确（memorySelectorImpl 双路检索 + budget 贪心），但 Batch E live eval 的 **TC-M1 FAIL**：

- `reply_contains:Alice:Kafka` 仅 2/5 (40%) < 60% threshold，且 2 个 PASS 是假阳性（Alice 猜测选项提到 Kafka，非 memory 回忆）
- 实际 memory 命中：0/5

### 1.2 影响面

中文检索失效影响以下**所有调用路径**（调用链全覆盖确认）：

| 路径 | 调用链 |
|------|--------|
| DSN_36 §2.4 MemorySelector | `memorySelectorImpl.Select` → `memory.Manager.Search` → `FTS5Engine.Search` → `MemoryRepo.Search` → `memories_fts MATCH` |
| MCP `corpit_search_memory` | `tools_memory.go` handler → `Manager.Search` → 同上 |
| MCP `corpit_recall_memory` | `tools_memory.go` handler → `Manager.Reflect` → `MemoryRepo.Search` → 同上 |
| `Manager.SearchHierarchical` | `Manager.SearchHierarchical` → `FTS5Engine.SearchHierarchical` → `MemoryRepo.Search` → 同上 |

### 1.3 既有设计局限

DSN_28（memory engine 可插拔架构）设计了 FTS5/Chromem/Hybrid 三引擎可插拔体系，但**未考虑 CJK 分词问题**。FTS5Engine 直接复用了 DSN_4a 时期的 `unicode61` 默认 tokenizer，对中文无词间空格的语言特性存在固有缺陷。

---

## 2. 目标

| # | 目标 | 验收标准 |
|---|------|----------|
| G1 | 中文 memory 检索 recall 从 0% 提升到可用水平 | `memory.Manager.Search` 对中文 query 命中已存储的中文 content |
| G2 | 不破坏现有英文检索 | 现有英文 search 单测全部通过（回归零退化） |
| G3 | 既有 corp DB 安全迁移 | migration 对已有数据的 corp DB 幂等、不丢数据 |
| G4 | TC-M1 eval 通过 | `reply_contains:Alice:Kafka` >= 60%（5 repeats，deepseek-v4-pro） |
| G5 | 短查询不静默失效 | <3 字符查询走 LIKE fallback 返回结果（非空集） |

---

## 3. 根因

**FTS5 `unicode61` tokenizer 对 CJK 的固有局限**——存储成功但子串检索 0 命中。

- `memories_fts`（`internal/storage/migrations.go` L233 单库 / L505 per-corp）用默认 `unicode61` tokenizer
- SQLite `unicode61` 把 CJK 字符归为 "token character"，但中文无词间空格 → **整段连续中文成一个巨型 token**
- 示例：存储 `"团队决定采用 Kafka 作为消息队列"` 时，中文部分 `"团队决定采用"` 和 `"作为消息队列"` 各成单个不可分割的巨型 token；查询 `"消息队列"` 是另一个 token → 精确不匹配 → 0 命中
- 业界共识（dev.to / Zenn / Stack Overflow / SQLite Forum 多源验证）：`unicode61` 对 CJK 子串查询静默返回 0 结果，不报错

**向量路径为次要问题**：eval corp 用默认 fts5 engine（config 空 → FTS5），向量路径未启用。即便启用 hybrid，tokenizer 修复仍是 P0——FTS5 是 HybridEngine 的关键词腿，也是 FTS5Engine 的唯一腿。

---

## 4. 方案设计

### 4.1 Trigram Tokenizer 选型论证

#### 4.1.1 主方案：trigram tokenizer

```sql
CREATE VIRTUAL TABLE memories_fts USING fts5(
    content, category, tags,
    content=memories, content_rowid=rowid,
    tokenize='trigram'
);
```

**选型理由**：

| 维度 | trigram | 说明 |
|------|---------|------|
| CJK 支持 | 天然支持 | 3 字符滑窗不依赖词间空格，中文 3 汉字查询（如"消息队列"）产生 2 个 trigram，命中包含相同 3 字符序列的 content |
| 纯 Go 兼容 | 兼容 | trigram 自 SQLite 3.34 引入，modernc.org/sqlite v1.48.0（SQLite 3.49+）原生支持，无 CGO |
| 改动范围 | 最小 | 纯 schema migration + 查询层微调，不引入新依赖 |
| 英文影响 | 正面 | trigram 对英文提供子串匹配能力（"channel" 命中 "channels"），比 unicode61 的整词匹配更灵活 |
| 维护成本 | 零 | 无需词典、无需应用层分词逻辑 |

**trigram 工作原理**：对输入文本做 3 字符滑窗，每个 3 字符序列成为一个 FTS5 token。例如 `"消息队列"` 产生 `"消息队"` 和 `"息队列"` 两个 token。查询 `"消息队列"` 同样产生这两个 token，FTS5 implicit AND 匹配 → 命中包含 `"消息队列"` 子串的 content。

**FTS5 多词查询行为**：FTS5 先按空白拆分 query 为多个 term，再对每个 term 分别做 tokenizer 分词。因此 `"channels concurrency"` 被解析为两个独立 term，各自 trigram 化后 implicit AND——与 unicode61 下 `"channels" AND "concurrency"` 的匹配语义一致（文档需同时包含两个词的子串）。多词查询行为不退化。

#### 4.1.2 备选取舍

| 备选 | 结论 | 理由 |
|------|------|------|
| **bigram（应用层 N-gram）** | 不选 | 需在 Go 应用层实现 N-gram 分词器，对每次 Store/Search 做预处理；无 SQLite 原生支持，维护成本高；trigram 在 SQLite 层原生完成，零应用代码 |
| **jieba / gse 分词** | 不选 | 引入中文分词词典依赖（gse ~数 MB 词典），增加二进制体积；分词质量受词典覆盖度影响；对日韩文无效（trigram 语言无关）；CPU 开销高于 trigram 滑窗 |
| **ICU tokenizer** | 排除 | modernc.org/sqlite 不支持 ICU（ICU 需 CGO 编译），违反纯 Go 无 CGO 技术栈约束 |

### 4.2 Schema Migration 设计

#### 4.2.1 关键约束

`CREATE VIRTUAL TABLE IF NOT EXISTS` **不会修改既有表的 tokenizer**——这是本次设计的核心坑。既有 corp DB 的 `memories_fts` 已用 `unicode61` 创建，`IF NOT EXISTS` 跳过创建，tokenizer 不变。必须显式 `DROP TABLE` + `CREATE ... tokenize='trigram'` 重建。

#### 4.2.2 两处定义

`memories_fts` 在**两处** DDL 中定义，对应两种 DB 模式：

| 位置 | 常量 | 用途 | 当前行号 |
|------|------|------|----------|
| 单库（single-DB） | `ddlV1` | 测试 + 单库模式 | migrations.go L233-251 |
| per-corp | `ddlCorpV1` | 生产 per-corp DB | migrations.go L505-523 |

两者结构完全相同，均需修改。

#### 4.2.3 Migration 方案

**策略**：更新初始 DDL 常量 + 新增版本化 rebuild migration，双保险。

**A. 更新 ddlV1 / ddlCorpV1 的 FTS 建表语句**（影响新 DB）：

将 L233 和 L505 处的：
```sql
CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
    content, category, tags,
    content=memories, content_rowid=rowid
);
```
改为：
```sql
CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
    content, category, tags,
    content=memories, content_rowid=rowid,
    tokenize='trigram'
);
```

新 DB 从 V1 起即获得 trigram tokenizer。

**B. 新增 rebuild migration**（影响既有 DB）：

| Migration 集 | 新版本号 | DDL 常量 |
|-------------|---------|----------|
| `migrations[]`（单库） | Version 15 | `ddlMemoriesFTSTrigramRebuild` |
| `corpMigrations[]`（per-corp） | Version 14 | `ddlMemoriesFTSTrigramRebuild`（同一常量，SQL 相同） |

rebuild migration SQL（共享常量 `ddlMemoriesFTSTrigramRebuild`）：

```sql
-- DSN_37: Rebuild memories_fts with trigram tokenizer for CJK support.
-- SQLite FTS5 tokenizer is fixed at CREATE VIRTUAL TABLE time and cannot
-- be altered in place. This migration drops the old unicode61 table and
-- recreates it with tokenize='trigram', then backfills from the
-- authoritative memories table and restores sync triggers.
--
-- Idempotent: safe for fresh DBs (ddlV1/ddlCorpV1 already use trigram;
-- this rebuilds to the same tokenizer) and existing DBs (unicode61 →
-- trigram). The DROP IF EXISTS guards make it safe to re-run.

-- 1. Drop old triggers (they reference the old FTS table)
DROP TRIGGER IF EXISTS memories_ai;
DROP TRIGGER IF EXISTS memories_ad;
DROP TRIGGER IF EXISTS memories_au;

-- 2. Drop old FTS table (unicode61 tokenizer)
DROP TABLE IF EXISTS memories_fts;

-- 3. Create new FTS table with trigram tokenizer
CREATE VIRTUAL TABLE memories_fts USING fts5(
    content,
    category,
    tags,
    content=memories,
    content_rowid=rowid,
    tokenize='trigram'
);

-- 4. Recreate sync triggers (identical to ddlV1/ddlCorpV1 originals)
CREATE TRIGGER memories_ai AFTER INSERT ON memories BEGIN
    INSERT INTO memories_fts(rowid, content, category, tags)
    VALUES (new.rowid, new.content, new.category, new.tags);
END;
CREATE TRIGGER memories_ad AFTER DELETE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, content, category, tags)
    VALUES ('delete', old.rowid, old.content, old.category, old.tags);
END;
CREATE TRIGGER memories_au AFTER UPDATE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, content, category, tags)
    VALUES ('delete', old.rowid, old.content, old.category, old.tags);
    INSERT INTO memories_fts(rowid, content, category, tags)
    VALUES (new.rowid, new.content, new.category, new.tags);
END;

-- 5. Backfill FTS index from authoritative memories table.
-- Column order MUST match the INSERT column list and the sync triggers
-- (rowid, content, category, tags). An earlier draft swapped category and
-- tags here — FTS5 external-content backfill binds by position, so such a
-- swap silently corrupts the category/tags index columns.
INSERT INTO memories_fts(rowid, content, category, tags)
SELECT rowid, content, category, COALESCE(tags, '') FROM memories;
```

**注意**：backfill INSERT 中 `COALESCE(tags, '')` 处理可能的 NULL tags 列。FTS5 external-content 表的 backfill 必须为每个列提供值。

#### 4.2.4 Migration 安全性分析

| 场景 | 行为 | 安全性 |
|------|------|--------|
| **既有 corp DB（version 13/14）** | V14/V15 执行：DROP unicode61 → CREATE trigram → backfill 从 memories 回填既有数据 | 数据零丢失（memories 主表不动，FTS 表从主表重建） |
| **全新 DB（version 0）** | V1 创建 trigram 表 → V14/V15 再次 DROP+CREATE trigram（同 tokenizer）+ backfill 空 memories 表 | 冗余但无害（空表 rebuild） |
| **重复执行** | schema_version 记录 V14/V15 已应用，不会重复执行 | 幂等（即使强制重跑，DROP IF EXISTS 保护） |

### 4.3 Reindex 策略

FTS5 external-content 表的 reindex 在 migration SQL 内完成（见 4.2.3 步骤 5）。

**为什么不需要 Go 层 Reindex 方法**：
- FTS5 索引由 SQLite triggers 自动维护（INSERT/DELETE/UPDATE on memories → 同步到 memories_fts）
- rebuild migration 一次性回填所有既有数据
- 运行时新写入的 memory 通过 trigger 自动索引
- Contrast：chromem-go 向量索引不在 SQLite trigger 管辖内，需要 Go 层 Reindex；FTS5 无此需求

### 4.4 查询层适配

#### 4.4.1 短查询 fallback（核心适配）

**问题**：trigram tokenizer 要求 >= 3 个**字符**才能产生 token。少于 3 字符的查询返回**空结果（非 error）**，现有 error-based fallback 不触发。

**受影响场景**：

| 查询类型 | 示例 | 字符数 | trigram 结果 |
|----------|------|--------|-------------|
| 英文短词 | `"go"`, `"db"`, `"K2"` | 2 | 0 token → 空集 |
| 中文短查询 | `"消息"`, `"团队"` | 2 | 0 token → 空集 |
| 单字符 | `"a"`, `"消"` | 1 | 0 token → 空集 |

**解决方案**：在 `MemoryRepo.Search` 中增加前置长度检查，短查询走 LIKE 子串匹配。

```go
// internal/storage/repository/memory_repo.go

func (r *MemoryRepo) Search(ctx context.Context, query, ownerID, scope string, limit int) ([]*Memory, error) {
    // Trigram tokenizer requires >= 3 characters (runes) to produce tokens.
    // Short queries silently return 0 results from FTS5 (not an error),
    // so we route them to a LIKE-based substring search.
    if utf8.RuneCountInString(query) < 3 {
        return r.searchLike(ctx, query, ownerID, scope, limit)
    }

    rows, err := r.db.QueryContext(ctx,
        `SELECT m.id, m.scope, m.owner_id, m.category, m.content, m.importance,
                COALESCE(m.tags,'[]'), m.created_at, m.accessed_at, m.expires_at
         FROM memories m
         JOIN memories_fts f ON m.rowid = f.rowid
         WHERE memories_fts MATCH ? AND m.owner_id = ? AND m.scope = ?
         ORDER BY m.importance DESC, rank
         LIMIT ?`,
        query, ownerID, scope, limit)
    if err != nil {
        return nil, fmt.Errorf("search memories: %w", err)
    }
    defer rows.Close()
    return scanMemories(rows)
}

// searchLike performs a parameterized LIKE substring search for queries too
// short for the FTS5 trigram tokenizer. LIKE wildcards in the query are
// escaped so the user input is treated as a literal substring.
func (r *MemoryRepo) searchLike(ctx context.Context, query, ownerID, scope string, limit int) ([]*Memory, error) {
    escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
    rows, err := r.db.QueryContext(ctx,
        `SELECT m.id, m.scope, m.owner_id, m.category, m.content, m.importance,
                COALESCE(m.tags,'[]'), m.created_at, m.accessed_at, m.expires_at
         FROM memories m
         WHERE m.owner_id = ? AND m.scope = ?
           AND m.content LIKE ? ESCAPE '\'
         ORDER BY m.importance DESC, m.created_at DESC
         LIMIT ?`,
        ownerID, scope, "%"+escaped+"%", limit)
    if err != nil {
        return nil, fmt.Errorf("search memories (like fallback): %w", err)
    }
    defer rows.Close()
    return scanMemories(rows)
}
```

**设计决策：将长度检查放在 MemoryRepo.Search 而非 FTS5Engine.Search**：

- MemoryRepo.Search 是所有检索路径的汇聚点（FTS5Engine.Search、FTS5Engine.SearchHierarchical、Manager.Reflect 均调用它）
- 单点修改覆盖全部调用方，避免在多个 engine 方法中重复长度检查
- 不改变 Search 方法签名，向后兼容
- 行为变化是纯增益：短查询从"静默返回空集"变为"LIKE 子串匹配返回结果"

#### 4.4.2 英文检索行为评估

trigram 对英文文本同样做 3 字符滑窗。经分析，英文检索**不退化**，且部分场景**改善**：

| 查询 | unicode61 | trigram | 变化 |
|------|-----------|---------|------|
| `"Kafka"` | 整词匹配 ✓ | 子串匹配 ✓（trigrams: Kaf, aft, fka） | 无退化 |
| `"channels"` | 整词匹配 ✓ | 子串匹配 ✓ | 无退化 |
| `"channel"` (子串) | **不匹配** ✗（整词 "channels" ≠ "channel"） | **匹配** ✓（"channel" 的 trigrams 是 "channels" 的子集） | **改善** |
| `"machine code"` (多词) | AND: machine AND code ✓ | AND: machine-trigrams AND code-trigrams ✓ | 无退化 |
| `"go"` (2 字符) | 整词匹配 ✓ | **0 token → LIKE fallback** | 需 fallback 处理（已覆盖） |

结论：唯一需要特殊处理的是 <3 字符查询，已由 4.4.1 的 LIKE fallback 覆盖。多词查询和长子串查询行为不退化。

#### 4.4.3 现有 fallback 链保持不变

FTS5Engine.Search 已有的 error→ListByOwner fallback 继续作为最后防线：

```
query != ""
  → MemoryRepo.Search
    → len(query) < 3 runes → searchLike (LIKE 子串匹配)
    → len(query) >= 3     → FTS5 MATCH
      → error             → FTS5Engine fallback → ListByOwner (importance 排序)
      → success           → 返回结果
```

HybridEngine.SearchHierarchical 委托给 FTS5Engine.SearchHierarchical → MemoryRepo.Search，同样受益。

### 4.5 never-block-startup 契约

Migration 失败在当前架构下会阻断 corp 启动（`applyMigrations` 返回 error → `MigrateCorp` 返回 error → `start` 命令返回 error）。这是所有 migration 的既有契约，非本次引入。

**本次 migration 的安全保证**：

1. **DDL 操作幂等**：`DROP TRIGGER IF EXISTS` + `DROP TABLE IF EXISTS` 保证重复执行安全
2. **数据不丢失**：`memories` 主表不受影响，FTS 表从主表完全重建
3. **trigram 支持确定性**：modernc.org/sqlite v1.48.0（go.mod 固定）包含 SQLite 3.49+，trigram 自 3.34 引入，支持是确定的
4. **运行时降级**：即使 memories_fts 表因故缺失，FTS5Engine.Search 的 error→ListByOwner fallback 保证检索功能降级但不崩溃（返回 importance 排序结果而非 panic）

**不需要特殊处理**：trigram migration 的失败风险不高于其他任何 schema migration（如 ALTER TABLE）。在 go.mod 固定 v1.48.0 的前提下，trigram 不支持的情况不会发生。

---

## 5. 影响范围

### 5.1 修改文件

| 文件 | 改动内容 |
|------|----------|
| `internal/storage/migrations.go` | (1) ddlV1 L233: FTS 建表加 `tokenize='trigram'`; (2) ddlCorpV1 L505: 同; (3) 新增 `ddlMemoriesFTSTrigramRebuild` 常量; (4) `migrations[]` 加 V15; (5) `corpMigrations[]` 加 V14 |
| `internal/storage/repository/memory_repo.go` | Search 方法增加短查询 rune 计数判断 → `searchLike` LIKE fallback；新增 `searchLike` 私有方法 |

### 5.2 新增文件

| 文件 | 说明 |
|------|------|
| `internal/memory/engine_chinese_search_test.go` | 中文 recall 单测 + 英文回归 case + 短查询 case |
| `internal/storage/repository/memory_repo_chinese_test.go` | MemoryRepo 层中文检索 + LIKE fallback 单测 |

### 5.3 不改动文件

| 文件 | 理由 |
|------|------|
| `internal/memory/engine_fts5.go` | FTS5Engine.Search 调用 MemoryRepo.Search，短查询逻辑在 repo 层处理，engine 无需改动 |
| `internal/memory/engine_hybrid.go` | HybridEngine fts5 腿委托给 FTS5Engine，间接受益 |
| `internal/memory/factory.go` | 引擎选择逻辑不涉及 tokenizer |
| `internal/memory/manager.go` | Manager 调用 engine.Search，透明传递 |
| `internal/mcp/tools_memory.go` | MCP 工具调用 Manager.Search，透明传递 |
| `internal/agent/context/memory_selector.go` | MemorySelector 调用 memorySearcher.Search，透明传递 |

### 5.4 包级影响

```
internal/storage/migrations.go     ← schema 变更（DDL 常量 + migration 版本）
internal/storage/repository/        ← MemoryRepo.Search 查询层适配
    ↑ (所有调用方透明受益)
internal/memory/                    ← engine/manager 无改动
internal/mcp/                       ← 工具层无改动
internal/agent/context/             ← MemorySelector 无改动
```

---

## 6. 风险与缓解

| # | 风险 | 影响 | 概率 | 缓解措施 |
|---|------|------|------|----------|
| R1 | trigram 对英文 3-gram 导致索引膨胀 | FTS 索引体积增大，查询略慢 | 低 | trigram 索引体积通常比 unicode61 大 2-3x，但 memory 数据量典型在百条级，性能影响可忽略；如未来 memory 量级到万条+可做 benchmark |
| R2 | 短查询 LIKE 全表扫描性能 | 大量 memory 时 LIKE 查询慢 | 低 | LIKE 查询只在 <3 字符时触发（边缘场景）；memory 量级在百条级时无感知；未来可加 `collate nocase` 索引 |
| R3 | FTS5 query syntax 特殊字符 | 含 `*` `"` `(` 的查询可能触发 FTS5 query parse error | 中 | FTS5Engine.Search 已有 error→ListByOwner fallback；trigram 下此行为不变 |
| R4 | backfill 对大表耗时 | migration 执行时间长， corp 启动慢 | 低 | memory 表典型在百条级，backfill < 1ms；万条级约 100ms，可接受 |
| R5 | Searcher 类型（`internal/memory/search.go`）也用 FTS5 | Searcher 的 FTS5 查询同样受 trigram 影响 | 低 | Searcher 用于 memory listing API（非 agent 检索主链路），短查询边缘场景；如需修复，同样在 repo 层受益（Searcher 内部如调用 MemoryRepo.Search 则自动覆盖） |
| R6 | migration backfill INSERT 列顺序错误 | FTS 索引数据错乱 | 中 | backfill SQL 必须严格匹配 CREATE VIRTUAL TABLE 的列顺序（content, category, tags）；code review 核对 |

---

## 7. 验收标准

### 7.1 单元测试（engine 层）

```
File: internal/memory/engine_chinese_search_test.go

TestFTS5Engine_ChineseSearch
  - Store: content="团队决定采用 Kafka 作为消息队列", category="decision"
  - Search: query="消息队列"
  - Assert: len(hits)==1, hits[0].Content contains "Kafka"

TestFTS5Engine_ChineseSearch_PartialSubstring
  - Store: content="团队决定采用 Kafka 作为消息队列"
  - Search: query="采用 Kafka"
  - Assert: len(hits)>=1

TestFTS5Engine_EnglishSearch_NotRegressed
  - Store: content="Go channels enable concurrency"
  - Search: query="channels concurrency"
  - Assert: len(hits)==1 (验证多词 AND 查询不退化)

  - Store: content="SQLite FTS5 powers keyword search"
  - Search: query="keyword"
  - Assert: len(hits)==1 (验证英文整词查询不退化)

TestFTS5Engine_ShortQuery_LikeFallback
  - Store: content="Go programming language"
  - Search: query="go" (2 chars)
  - Assert: len(hits)>=1 (LIKE fallback 命中)

  - Store: content="数据库优化方案"
  - Search: query="数据" (2 Chinese chars)
  - Assert: len(hits)>=1 (LIKE fallback 命中中文)

TestFTS5Engine_SearchHierarchical_Chinese
  - Store at agent/dept/corp scopes with Chinese content
  - SearchHierarchical: query="消息队列"
  - Assert: hits from multiple scopes, no duplicates
```

### 7.2 单元测试（repo 层）

```
File: internal/storage/repository/memory_repo_chinese_test.go

TestMemoryRepo_Search_ChineseFTS
  - Create memory with Chinese content
  - Search with Chinese query (>=3 chars)
  - Assert: FTS5 MATCH path returns results

TestMemoryRepo_Search_ShortQuery_LikeFallback
  - Create memory with content containing short substring
  - Search with <3 char query
  - Assert: LIKE path returns results
  - Assert: LIKE wildcards in query are escaped (no unintended matching)

TestMemoryRepo_Search_LikeEscaping
  - Create memory with content containing literal "%" or "_"
  - Search with query containing "%" or "_"
  - Assert: only exact substring matches returned (escaped LIKE)
```

### 7.3 回归测试

- 现有 `internal/memory/search_test.go` 全部通过（英文 FTS5 检索不退化）
- 现有 `internal/memory/engine_phase1_test.go` 全部通过（engine 接口行为不变）
- `go build ./...` 编译通过
- `go test ./internal/storage/... ./internal/memory/... -count=1` 通过

### 7.4 Live Eval（TC-M1）

- DSN_36 Batch E TC-M1 重跑：`reply_contains:Alice:Kafka` >= 60%（5 repeats，deepseek-v4-pro，EVAL_PROVIDER）
- DSN_36 §2.4 memory_enabled 可从 false 改为 true（解除阻塞）

---

## 8. Follow-up: messages_fts 同族隐患

`messages_fts`（`internal/storage/migrations.go` L611-630，ddlCorpV5）使用相同的 `unicode61` 默认 tokenizer，对中文消息内容存在同样的检索缺陷。

**本次不修**（避免 scope creep）：
- messages_fts 用于聊天消息搜索（非 memory 检索主链路）
- 未有 eval case 验证其中文检索需求
- 修复方式与 memories_fts 完全相同（DROP+CREATE trigram + backfill），可在独立 DSN/DSP 中实施

**记录待办**：当 message 搜索出现中文检索需求时，应用相同的 trigram rebuild migration 模式到 `messages_fts`。届时在 `corpMigrations[]` 中新增一个版本即可。

---

## 9. 实施顺序建议

1. **Schema migration**（migrations.go）：更新 ddlV1/ddlCorpV1 + 新增 `ddlMemoriesFTSTrigramRebuild` + 注册 V15/V14
2. **查询层适配**（memory_repo.go）：Search 方法加 rune 计数 + searchLike 方法
3. **单测**：中文 recall + 英文回归 + 短查询 fallback
4. **自测**：`go test ./internal/storage/... ./internal/memory/... -count=1 -v`
5. **Live eval**：TC-M1 重跑（QA 阶段）

---

**设计文档日期**: 2026-07-13
**设计者**: corpit-designer
**状态**: 待 Lead 大方向审计
**依赖**: DSN_28（memory engine 架构）、DSN_36 §2.4（MemorySelector）
