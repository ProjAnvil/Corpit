## 4a. 记忆系统详细设计

> 本章描述 Corpit 记忆系统的完整实现，包括数据模型、核心组件、集成方式和生命周期管理。
>
> **架构演进说明**：本章描述的 `Manager` + SQLite/FTS5 实现是当前默认（也是唯一）的记忆引擎。
> [DSN_28_memory_engine_pluggability.md](DSN_28_memory_engine_pluggability.md) 在此基础上引入了可插拔的
> `MemoryEngine` Strategy 接口，将本章的实现重新定位为 `FTS5Engine`（默认引擎），并新增 chromem-go
> 语义检索引擎与混合检索能力。本章内容（数据模型、DecayManager、Distiller）保持有效，是 DSN_28
> 中"衰减/蒸馏统一作用于 SQLite 权威层"这一设计的基础。

---

### 架构总览

```
┌───────────────────────────────────────────────────────────────────────┐
│  SQLite Corp DB                                                       │
│  ┌─────────────┐  ┌─────────────────┐                                │
│  │ memories     │──│ memories_fts    │  FTS5 content-sync             │
│  └─────┬───────┘  └─────────────────┘                                │
│        │  ← 3 个触发器保持同步 (INSERT/DELETE/UPDATE)                  │
│  MemoryRepo (CRUD + FTS5 search)                                     │
└────────┼──────────────────────────────────────────────────────────────┘
         │
   ┌─────▼─────┐
   │  Manager   │── Store / Search / Reflect / SearchHierarchical / SyncToFile
   └─────┬─────┘
         │
    ┌────┼──────────────────────┬─────────────────────┐
    │    │                      │                     │
    ▼    ▼                      ▼                     ▼
 Engine.bootAgent          MCP Server            AutoChatScheduler
 ├─ Top-5 记忆 →           ├─ corpit_store_     ├─ postReplyMemoryUpdate
 │  System Prompt L4       │   memory            │   → 情节记忆存储
 ├─ Tool 注册              ├─ corpit_search_    │   → 每 20 条触发蒸馏
 │  (MCP 或 fallback)      │   memory           ├─ InnerMonologue
 └─ DecayManager           └─ corpit_recall_    │   → RetrieveMemories
    → 1h 后台循环              memory             │     (情节 + 语义)
    → DecayAll + CleanExpired                    └─ WorkingMemory
                                                     (易失性, per-room)
```

---

### 1. 数据模型

#### Memory 结构体 (`repository.Memory`)

| 字段 | 类型 | 说明 |
|------|------|------|
| `ID` | `string` | 主键，自动生成 |
| `Scope` | `string` | `agent` / `room` / `department` / `corp` |
| `OwnerID` | `string` | 所属实体 ID |
| `Category` | `string` | `general` / `episodic` / `semantic` / `decision` 等 |
| `Content` | `string` | 自由文本内容 |
| `Importance` | `float64` | 0.0~1.0，用于排序和衰减 |
| `Tags` | `[]string` | 标签，DB 中 JSON 序列化存储 |
| `CreatedAt` | `time.Time` | 创建时间 |
| `AccessedAt` | `time.Time` | 最后访问时间（检索时自动更新） |
| `ExpiresAt` | `*time.Time` | 可选 TTL |

#### DDL

```sql
CREATE TABLE memories (
    id          TEXT PRIMARY KEY,
    scope       TEXT NOT NULL CHECK(scope IN ('agent','room','department','corp')),
    owner_id    TEXT NOT NULL,
    category    TEXT NOT NULL,
    content     TEXT NOT NULL,
    importance  REAL DEFAULT 0.5 CHECK(importance BETWEEN 0.0 AND 1.0),
    tags        TEXT,                     -- JSON array
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    accessed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    expires_at  DATETIME
);
CREATE INDEX idx_memories_owner ON memories(owner_id, scope);
CREATE INDEX idx_memories_importance ON memories(importance DESC);

-- FTS5 全文检索虚拟表（content-sync 模式）
CREATE VIRTUAL TABLE memories_fts USING fts5(
    content, category, tags,
    content=memories, content_rowid=rowid
);

-- 同步触发器
CREATE TRIGGER memories_ai AFTER INSERT ON memories BEGIN
    INSERT INTO memories_fts(rowid, content, category, tags)
    VALUES (new.rowid, new.content, new.category, new.tags);
END;
CREATE TRIGGER memories_ad AFTER DELETE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, content, category, tags)
    VALUES('delete', old.rowid, old.content, old.category, old.tags);
END;
CREATE TRIGGER memories_au AFTER UPDATE ON memories BEGIN
    INSERT INTO memories_fts(memories_fts, rowid, content, category, tags)
    VALUES('delete', old.rowid, old.content, old.category, old.tags);
    INSERT INTO memories_fts(rowid, content, category, tags)
    VALUES (new.rowid, new.content, new.category, new.tags);
END;
```

#### 分层模型

```
Corp Memory (scope="corp")  ─── 公司级全局共享知识
    │
    ├── Department Memory (scope="department") ─── 部门内共享
    │
    ├── Room Memory (scope="room") ─── 聊天室/任务上下文
    │
    └── Agent Memory (scope="agent") ─── 个人级
            ├── category="general"  (通用记忆，Agent 主动存储)
            ├── category="episodic" (情节记忆，系统自动生成)
            ├── category="semantic" (语义记忆，LLM 蒸馏提炼)
            └── category="decision" (决策记录)
```

---

### 2. 核心组件

#### 2.1 Manager (`internal/memory/manager.go`)

记忆系统的中央 API，封装 `MemoryRepo`，提供线程安全的读写操作。

```go
type Manager struct {
    repo *repository.MemoryRepo
    db   *sql.DB
    mu   sync.RWMutex
}
```

| 方法 | 签名 | 说明 |
|------|------|------|
| `Store` | `(ctx, ownerID, scope, category, content, importance, tags) → *StoreResult` | 持久化一条记忆 |
| `Search` | `(ctx, ownerID, scope, query, limit) → []SearchResult` | FTS5 全文检索，失败时回退到 `ListByOwner` |
| `SearchHierarchical` | `(ctx, agentID, deptID, corpID, query, limit) → []SearchResult` | 多层级搜索：agent→dept→corp，按层分配配额，结果去重 |
| `Reflect` | `(ctx, ownerID, scope, topic) → string` | 基于 topic 搜索 Top-20 记忆，生成编号列表式文本摘要 |
| `ListByOwner` | `(ctx, ownerID, scope, limit) → []*Memory` | 按 importance DESC 排序列出 |
| `Delete` | `(ctx, id) → error` | 删除指定记忆 |
| `SyncToFile` | `(ctx, ownerID, scope, memDir) → error` | 将所有记忆写入 `memories.md`（人类可读） |

**关键行为**：
- `Search` 返回结果时，后台异步更新 `accessed_at` 时间戳（best-effort，不阻塞调用方）
- `SearchHierarchical` 按层级分配每层配额 `perScope = limit / len(scopes)`，避免某一层独占结果

#### 2.2 DecayManager (`internal/memory/decay.go`)

处理记忆重要性的时间衰减和容量管理。

```go
type DecayConfig struct {
    HalfLife        time.Duration  // 默认 7 天
    FloorImportance float64        // 默认 0.05
    MaxCapacity     int            // 默认 500（per-owner）
}

type DecayManager struct {
    db     *sql.DB
    cfg    DecayConfig
    logger *slog.Logger
}
```

| 方法 | 说明 |
|------|------|
| `DecayAll(ctx) → (int, error)` | 对所有超过 HalfLife 未访问的记忆执行 `importance *= 0.5`，不低于 FloorImportance |
| `Evict(ctx, ownerID, scope) → (int, error)` | 当 owner 记忆数超过 MaxCapacity 时，删除最低 importance 的记忆 |
| `CleanExpired(ctx) → (int, error)` | 清理所有 `expires_at < NOW` 的过期记忆 |
| `TouchAccessed(ctx, memoryID)` | 更新 `accessed_at`，用于外部精确控制 |

**衰减公式**：

$$importance_{new} = \max(floor, \; importance \times 0.5^{t / t_{half}})$$

其中 $t_{half} = 7$ 天（默认），$floor = 0.05$。实际 SQL 实现简化为：对超过 HalfLife 的记忆统一乘以 0.5。

#### 2.3 Distiller (`internal/memory/distill.go`)

使用 LLM 从情节记忆中提炼语义知识，实现 L3→L4 的自动化知识蒸馏。

```go
type Distiller struct {
    memMgr *Manager
    prov   provider.AIProvider
    logger *slog.Logger
}
```

| 方法 | 说明 |
|------|------|
| `Distill(ctx, agentID, limit) → *DistillResult` | 读取最近 N 条情节记忆 → 构建 LLM Prompt → 解析 JSON → 逐条存为 `semantic` 类别 |

**蒸馏 Prompt 格式**：

```
Analyze the following episodic memories and extract structured knowledge facts.
For each distinct piece of knowledge, provide:
- A concise fact statement
- An importance score (0.0-1.0)
- Tags for categorization

Respond ONLY with valid JSON array:
[{"content":"...","importance":0.7,"tags":["tag1","tag2"]},...]

Episodic memories:
1. <episode 1>
2. <episode 2>
...
```

**输出解析**：从 LLM 响应中提取 JSON 数组 `[{content, importance, tags}]`，过滤空内容和越界 importance 后逐条写入 DB。

#### 2.4 Searcher (`internal/memory/search.go`)

提供带过滤条件的高级搜索，封装 FTS5 和 category/tags 过滤。

```go
type SearchOptions struct {
    OwnerID  string
    Scope    string
    Category string   // 可选分类过滤
    Tags     []string // 可选标签过滤
    Query    string   // FTS5 查询
    Limit    int
}
```

- 有 `Query` 时走 FTS5 路径
- 无 `Query` 时回退到 `ListByOwner` + 内存 category 过滤

---

### 3. Agent 层集成

#### 3.1 WorkingMemory (`internal/agent/working_memory.go`)

会话级、per-room 的易失性记忆（不持久化到 DB），跟踪当前会话上下文。

```go
type WorkingMemory struct {
    CurrentTopicSummary string     // LLM 压缩的话题摘要
    OpenThreads         []string   // 未完成的讨论线索
    LastSpokeAt         time.Time  // 上次发言时间
    PendingReplyTo      string     // 等待回复的消息 ID
    RecentSpeakers      []string   // 最近发言者列表（上限 10 人）
}
```

| 方法 | 说明 |
|------|------|
| `Update(msg)` | 跟踪最近发言者（bounded） |
| `SetTopicSummary(summary)` | 更新当前话题摘要 |
| `MarkSpoke()` | 记录本次发言时间 |

#### 3.2 System Prompt 注入 (`internal/agent/prompt.go`)

`PromptBuilder` 构建 5 层 System Prompt。**第 4 层（Memory Layer）**：

- Engine 在 `bootAgent` 时从 DB 取 Top-5 高权重记忆
- 通过 `builder.WithMemories([]MemorySnippet{...})` 传入
- 渲染为：

```
# Your Memories

1. [general] (importance: 0.8) 某条记忆内容
2. [semantic] (importance: 0.7) 某条提炼知识
...
```

#### 3.3 InnerMonologue 记忆检索 (`internal/agent/inner_monologue.go`)

CONSIDER 区间（感知层得分 0.40~0.75）触发的 LLM 自我推理过程中，会从两维度检索记忆：

```go
func (im *InnerMonologue) RetrieveMemories(ctx, agentID, senderName, msgContent)
    → (episodic, semantic []SearchResult, err)
```

- **情节记忆**：`Search(ctx, agentID, ScopeAgent, "interaction with "+senderName, 5)` → 检索与发送者的历史互动
- **语义记忆**：`Search(ctx, agentID, ScopeAgent, msgContent, 5)` → 检索与消息内容相关的提炼知识

两类记忆分别注入内心独白 Prompt：
- `"与此人的历史互动（情节记忆）"`
- `"相关知识（语义记忆）"`

---

### 4. MCP 工具暴露 (`internal/mcp/tools_memory.go`)

通过 MCP Server 注册的 3 个记忆工具：

| 工具名 | 参数 | 说明 |
|--------|------|------|
| `corpit_store_memory` | `content`, `category`(默认general), `importance`, `tags` | 存储记忆。**强制 ownerID = 调用者 AgentID**，Agent 不能为他人存储 |
| `corpit_search_memory` | `query`, `limit`(上限50) | 搜索自己的记忆，限定 scope=agent |
| `corpit_recall_memory` | `topic` | 反思某主题，调用 `Manager.Reflect()` 返回格式化摘要 |

**回退机制**：当 MCP Bridge 不可用时，`agent.Runtime.CreateMemoryTools()` 提供等价的内置工具 `remember`/`recall`/`forget`。Engine 在 `bootAgent` 时根据 MCP 可用性选择路径，避免工具重复注册。

---

### 5. 引擎层集成 (`internal/engine/engine.go`)

#### 5.1 初始化

```go
Engine.MemoryManager = memory.NewManager(corpDB)
Engine.DecayManager  = memory.NewDecayManager(corpDB, DefaultDecayConfig())
```

#### 5.2 Agent 启动流程 (`bootAgent`)

```
1. 从 DB 取 Top-5 高 importance 记忆 → []MemorySnippet
2. PromptBuilder.WithMemories(snippets) → System Prompt Layer 4
3. 判断 MCP Bridge 是否可用：
   ├─ 可用 → 使用 MCP 工具（包含记忆操作）
   └─ 不可用 → 注册 Runtime.CreateMemoryTools() 回退工具
4. 构建 Agent Provider 实例并启动
```

#### 5.3 后台衰减循环 (`startMemoryDecay`)

```go
// 1 小时周期的后台 goroutine
ticker := time.NewTicker(1 * time.Hour)
for {
    select {
    case <-ticker.C:
        DecayManager.DecayAll(ctx)    // 衰减未访问的记忆
        DecayManager.CleanExpired(ctx) // 清理过期记忆
    case <-ctx.Done():
        return
    }
}
```

- 通过 `Engine.Stop()` 的 context 取消优雅退出

#### 5.4 AutoChatScheduler 中的记忆使用

**情节记忆自动生成**（`postReplyMemoryUpdate`）：

每次 Agent 回复后，自动存储情节记忆：

```go
content := fmt.Sprintf("%s said: %s\nI replied: %s", senderName, msg, reply)
memMgr.Store(ctx, agentID, ScopeAgent, "episodic", content, 0.6, tags)
```

**蒸馏触发**：

每个 Agent 维护一个情节计数器 `episodicCounters[agentID]`，每累积 20 条情节记忆时触发异步蒸馏：

```go
if counter >= 20 {
    go distiller.Distill(ctx, agentID, 20)
    episodicCounters[agentID] = 0
}
```

**CONSIDER 路径的记忆集成**：

当感知层得分落入 CONSIDER 区间时：
1. 获取 Agent 的 WorkingMemory（lazy 创建）
2. 调用 `InnerMonologue.RetrieveMemories()` 获取情节+语义记忆
3. 将两类记忆 + WorkingMemory 注入 `MonologueInput`
4. LLM 基于完整上下文做出 REPLY/SILENCE 决策

---

### 6. 文件同步

`Manager.SyncToFile()` 将 Agent 记忆导出到 workspace 的 `memory/memories.md`：

```markdown
# Agent Memories

> Auto-synced from database. Owner: agent_xxx, Scope: agent

## [general] importance=0.80

某条记忆内容

---

## [semantic] importance=0.70

提炼的知识内容

---
```

用途：人类可读调试 + Agent workspace 文件可被其他工具读取。

---

### 7. 完整生命周期

```
Agent 主动存储 (MCP corpit_store_memory)
    ↓
AutoChatScheduler 自动存储情节记忆 (每次回复)
    ↓
每 20 条情节 → Distiller.Distill() → 异步提炼为语义记忆
    ↓
Agent 启动时 → Top-5 记忆注入 System Prompt
    ↓
Agent 对话中 → MCP corpit_search_memory / corpit_recall_memory 主动检索
    ↓
InnerMonologue → RetrieveMemories() → 情节+语义记忆辅助决策
    ↓
Search 命中时 → accessed_at 自动更新 → 延缓衰减
    ↓
每 1 小时 → DecayAll() 衰减低活跃记忆 + CleanExpired() 清理过期
    ↓
Store 后 → Evict() 检查容量 → 超限驱逐最低重要性记忆
    ↓
SyncToFile() → memories.md 人类可读导出
```
