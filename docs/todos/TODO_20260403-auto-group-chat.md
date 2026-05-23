# Corpit TODO — 2026-04-03 — Auto Group Chat（自动群聊）

> **如何使用本模板**
> 1. 本文件为 PLAN 14 的 TODO 跟踪文档。
> 2. 按 P0/P1/P2/P3 优先级填写每条 TODO 条目，"背景"和"实测基准"已填写。
> 3. **写之前先扫描源码**（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 4. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: SocialGraph + DB 迁移 V6 (social_edges/topic_snapshots/decision_records)]
    task_p0_2[P0-2: Perception 三路无 LLM 评分层]
    task_p0_3[P0-3: SpeakingCoordinator + LoopDetector 仲裁]
```

**列定义**：

| 列 | 对应状态 | 何时移入 |
|----|---------|---------|
| 待办 | `[ ]` | 创建 TODO 条目时 |
| 进行中 | `[~]` | Agent 开始实现时 |
| 待验证 | `[v]` | 实现完成，等待验证验收标准 |
| 阻塞 | `[!]` | 发现阻塞且无法自行解决时 |
| 已完成 | `[x]` | 验收标准全部通过时 |

---

## 背景

Corpit 多 Agent 群聊系统需要从 round-robin 调度升级为感知型调度，让 Agent 像真人一样判断是否参与群聊。基于社交关系、技能匹配和话题相关度三维评分实现三层过滤（Perception → InnerMonologue → Generation），目标 70%+ 消息在零 LLM 开销下被过滤。

设计详见 DESIGN.md §17「多 Agent 自动群聊系统」与研究报告 `research/多Agent自动群聊系统设计文档.md`。
依赖完成: PLAN 10 (EventDrivenScheduler), PLAN 11 (群聊编排)。

**实测基准**（成本预估）：

| 场景 | LLM 调用 | 成本/消息 | Corpit 当前 (round-robin) | Corpit 目标 (auto-chat) |
|------|---------|----------|--------------------------|------------------------|
| P < 0.40 (SILENCE, ~70%) | 0 | $0 | ~$0.003/Agent | $0 |
| 0.40 ≤ P < 0.75 (CONSIDER, ~20%) | 1 (inner monologue) | ~$0.003 | ~$0.003/Agent | ~$0.003 |
| P ≥ 0.75 (REPLY_NOW, ~10%) | 1 (generation) | ~$0.002 | ~$0.003/Agent | ~$0.002 |
| TopicTracker (每 5 条) | 0.2 | ~$0.0005 | N/A | ~$0.0005 |
| **加权平均** | **~0.3** | **~$0.001** | **~$0.003** | **≥$0.001 (降低 70%+)** |

**现有基础**：

| 能力 | 状态 | 模块 |
|------|------|------|
| ChatRoom CRUD / 成员管理 | ✅ | `internal/engine/chatroom.go` |
| EventBus pub/sub | ✅ | `internal/engine/eventbus.go` |
| EventDrivenScheduler (阶段制) | ✅ | `internal/engine/event_scheduler.go` |
| RoomScheduler + StrategyRegistry | ✅ | `internal/engine/scheduler.go`, `strategy.go` |
| Agent Runtime (Chat, WorkOnTask) | ✅ | `internal/agent/runtime.go` |
| Agent Profile (Skills, Personality) | ✅ | `internal/agent/profile.go` |
| Memory Manager (store, search, decay) | ✅ | `internal/memory/manager.go`, `decay.go` |
| SQLite per-corp 隔离 + migrations V1-V5 | ✅ | `internal/storage/migrations.go` |
| Audit logging | ✅ | `internal/engine/audit.go` |
| Engine.StartGroupChat() | ✅ | `internal/engine/engine.go` |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/ -name "*.go" | xargs grep -l "SocialGraph\|Perception\|InnerMonologue\|SpeakingCoordinator\|TopicTracker\|AutoChatScheduler" | grep -v vendor

# 2. 确认现有模块代码量
wc -l internal/engine/engine.go internal/engine/eventbus.go internal/engine/chatroom.go internal/engine/scheduler.go internal/agent/runtime.go internal/agent/profile.go internal/memory/manager.go internal/storage/migrations.go

# 3. 确认 stub 标记
grep -rn "TODO\|FIXME\|stub\|panic(\"not implemented\")\|t.Skip" internal/ --include="*.go" | head -30

# 4. 确认测试覆盖
grep -rn "func Test" internal/engine/*_test.go internal/agent/*_test.go internal/storage/*_test.go 2>/dev/null | wc -l

# 5. 确认 migration 版本
grep -n "ddlCorpV\|Version" internal/storage/migrations.go | tail -10

# 6. 确认 EventBus 事件类型
grep -n "Event.*=" internal/engine/eventbus.go | head -20
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 核心数据模型和基础设施缺失，阻塞所有后续阶段（P2-P8 均依赖 P0）。

### [x] P0-1: SocialGraph + DB 迁移 V6 (social_edges / topic_snapshots / decision_records)

- **实际现状**（源码核实）：
  - 文件：`internal/storage/migrations.go`（当前 V1-V5 已注册，V6 不存在）
  - 关键证据：无 `ddlCorpV6`，无 `social_edges` 表定义
  - stub 标记：无 — 完全未实现
- **影响**：社交图谱、话题追踪、决策记录持久化均依赖 V6 迁移，不建表则后续所有模块无法启动
- **目标**：
  1. 新增 `internal/storage/repository/social_edge_repo.go`：`SocialEdgeRepo`（Upsert / GetEdge / ListByAgent / DecayAll / DeleteByAgent）
  2. 新增 `internal/storage/repository/topic_snapshot_repo.go`：`TopicSnapshotRepo`（Upsert / GetByRoomID）
  3. 新增 `internal/storage/repository/decision_record_repo.go`：`DecisionRecordRepo`（Insert / ListByRoom / ListByAgent）
  4. 在 `internal/storage/migrations.go` 末尾新增 `ddlCorpV6`，包含三张表 DDL：
     ```sql
     CREATE TABLE IF NOT EXISTS social_edges (
         id          TEXT PRIMARY KEY,
         from_id     TEXT NOT NULL,
         to_id       TEXT NOT NULL,
         edge_type   TEXT NOT NULL,
         weight      REAL NOT NULL DEFAULT 0,
         event_count INTEGER NOT NULL DEFAULT 1,
         last_update TEXT NOT NULL,
         created_at  TEXT NOT NULL DEFAULT (datetime('now')),
         UNIQUE(from_id, to_id, edge_type)
     );
     CREATE INDEX IF NOT EXISTS idx_social_edges_from ON social_edges(from_id);
     CREATE INDEX IF NOT EXISTS idx_social_edges_to   ON social_edges(to_id);

     CREATE TABLE IF NOT EXISTS topic_snapshots (
         id          TEXT PRIMARY KEY,
         room_id     TEXT NOT NULL,
         summary     TEXT NOT NULL DEFAULT '',
         keywords    TEXT NOT NULL DEFAULT '[]',
         msg_count   INTEGER NOT NULL DEFAULT 0,
         created_at  TEXT NOT NULL DEFAULT (datetime('now')),
         updated_at  TEXT NOT NULL DEFAULT (datetime('now'))
     );
     CREATE INDEX IF NOT EXISTS idx_topic_snapshots_room ON topic_snapshots(room_id);

     CREATE TABLE IF NOT EXISTS decision_records (
         id               TEXT PRIMARY KEY,
         event_id         TEXT NOT NULL,
         agent_id         TEXT NOT NULL,
         room_id          TEXT NOT NULL,
         graph_score      REAL NOT NULL DEFAULT 0,
         semantic_score   REAL NOT NULL DEFAULT 0,
         topic_score      REAL NOT NULL DEFAULT 0,
         composite_score  REAL NOT NULL DEFAULT 0,
         decision         TEXT NOT NULL,
         monologue_action TEXT NOT NULL DEFAULT '',
         final_action     TEXT NOT NULL,
         reasoning        TEXT NOT NULL DEFAULT '',
         created_at       TEXT NOT NULL DEFAULT (datetime('now'))
     );
     CREATE INDEX IF NOT EXISTS idx_decision_records_agent ON decision_records(agent_id);
     CREATE INDEX IF NOT EXISTS idx_decision_records_room  ON decision_records(room_id);
     CREATE INDEX IF NOT EXISTS idx_decision_records_event ON decision_records(event_id);
     ```
  5. 注册到 `corpMigrations` (Version 6) 和 `migrations` (Version 5)
  6. 新增 `internal/engine/social_graph.go`：`SocialGraph` 核心逻辑
     ```go
     type SocialGraph struct {
         repo      *repository.SocialEdgeRepo
         decayRate float64 // λ, default 0.02 per day
         mu        sync.RWMutex
     }
     func NewSocialGraph(repo *repository.SocialEdgeRepo, decayRate float64) *SocialGraph
     func (g *SocialGraph) RecordInteraction(ctx context.Context, fromID, toID, edgeType string) error
     func (g *SocialGraph) GetRelationScore(ctx context.Context, senderID, agentID string) (float64, error)
     func (g *SocialGraph) GetGroupEngagement(ctx context.Context, agentID string, senders []string) (float64, error)
     func (g *SocialGraph) DecayAll(ctx context.Context) (int, error)
     ```
  7. 边类型与权重增量：
     ```go
     var EdgeWeights = map[string]float64{
         "INVITED":      0.80,
         "INVITED_BY":   0.50,
         "MENTIONED":    0.60,
         "REPLIED_TO":   0.40,
         "CO_DISCUSSED": 0.30,
         "REACTED":      0.20,
         "IGNORED":     -0.10,
     }
     const MaxEdgeWeight = 5.0
     ```
- **验收标准**：
  - `go test ./internal/storage/... -run SocialEdge` 全部通过
  - `go test ./internal/engine/ -run SocialGraph` 全部通过（8 个测试用例）
  - 内存 SQLite 迁移到 V6 无错误
  - `GetRelationScore` < 1ms，`DecayAll` < 50ms

### [x] P0-2: Perception 三路无 LLM 评分层

- **实际现状**（源码核实）：
  - 文件：`internal/agent/perception.go`（不存在）
  - 关键证据：`agent.Runtime` 无 `Perceive` 方法
  - stub 标记：无 — 完全未实现
- **影响**：三层过滤的第一层缺失，无法实现零 LLM 的初步过滤，所有消息将被迫走 LLM 推理
- **目标**：
  1. 新增 `internal/agent/participation_config.go`：`ParticipationConfig` 结构体
     ```go
     type ParticipationConfig struct {
         ReplyNowThreshold   float64 `json:"reply_now_threshold"`    // default 0.75
         ConsiderThreshold   float64 `json:"consider_threshold"`     // default 0.40
         MentionOverride     bool    `json:"mention_override"`       // default true
         GraphWeight         float64 `json:"graph_weight"`           // default 0.45
         SemanticWeight      float64 `json:"semantic_weight"`        // default 0.35
         TopicWeight         float64 `json:"topic_weight"`           // default 0.20
         MaxRepliesPerMinute int     `json:"max_replies_per_minute"` // default 3
         ProactiveEnabled    bool    `json:"proactive_enabled"`      // default true
         SilenceTriggerMins  int     `json:"silence_trigger_mins"`   // default 30
     }
     ```
  2. 嵌入到 `agent.Profile`：新增 `Participation ParticipationConfig` 字段
  3. 新增 `internal/agent/perception.go`：`Perceive()` 方法 + `skillMatch()` 函数
     ```go
     type PerceptionResult struct {
         GraphScore     float64
         SemanticScore  float64
         TopicScore     float64
         CompositeScore float64
         Decision       string // "REPLY_NOW" | "CONSIDER" | "SILENCE"
         WasMentioned   bool
     }
     func (r *Runtime) Perceive(graphScore, semanticScore, topicScore float64, mentioned bool) *PerceptionResult
     func skillMatch(content string, skills []string) float64
     ```
  4. 加权公式: `P = cfg.GraphWeight*g + cfg.SemanticWeight*s + cfg.TopicWeight*t`
  5. @mention 覆盖: `if mentioned { P = max(P, 0.85) }`
  6. 判定: P ≥ 0.75 → REPLY_NOW / P ≥ 0.40 → CONSIDER / P < 0.40 → SILENCE
- **验收标准**：
  - `go test ./internal/agent/ -run Perceive` 全部通过（7 个测试用例）
  - `go test ./internal/agent/ -run SkillMatch` 通过
  - 权重总和 = 1.0 验证通过
  - `skillMatch` < 50μs，`Perceive` < 100μs

### [x] P0-3: SpeakingCoordinator + LoopDetector 仲裁

- **实际现状**（源码核实）：
  - 文件：`internal/engine/speaking_coordinator.go`（不存在）
  - 关键证据：Engine 中无发言仲裁逻辑，当前群聊无防刷屏机制
  - stub 标记：无 — 完全未实现
- **影响**：多 Agent 并发发言时无法防止刷屏、去重和循环检测，群聊体验不可用
- **目标**：
  1. 新增 `internal/engine/speaking_coordinator.go`：`SpeakingCoordinator` + `LoopDetector`
     ```go
     type SpeakRequest struct {
         AgentID   string
         RoomID    string
         TriggerID string
         Content   string
         Score     float64
         Timestamp time.Time
     }
     type SpeakingCoordinator struct {
         pending        chan *SpeakRequest
         batchWindow    time.Duration  // 300ms 收集窗口
         maxPerTrigger  int            // 每条触发消息最多几个 Agent 回复 (default 2)
         recentSpeakers []string       // 最近 N 个发言者 (circular buffer, N=10)
         loopDetector   *LoopDetector
         chatMgr        *ChatRoomManager
         eventBus       *EventBus
         mu             sync.Mutex
     }
     type LoopDetector struct {
         windowSize int // 最近 N 条消息 (default 10)
         threshold  int // A↔B 互回次数阈值 (default 6)
     }
     func jaccardSimilarity(a, b string) float64
     ```
  2. 仲裁流程：Submit → batchWindow 收集 → 按 TriggerID 分组 → LoopDetector 检查 → 分数排序 + 随机扰动 → 频繁发言者降权 0.3 → Jaccard > 85% 去重 → 取 top-N 发布
  3. LoopDetector：遍历最近 windowSize 条消息，统计每对 (senderA, senderB) 双向交替出现次数，超过 threshold → 返回 true
  4. Jaccard 相似度：中文按 rune 2-gram 分词，英文按空格分词
- **验收标准**：
  - `go test ./internal/engine/ -run Coordinator\|LoopDetector\|Jaccard` 全部通过（7 个测试用例）
  - 批量窗口内多请求按分数排序取 top-N 验证通过
  - 相似内容去重验证通过
  - 循环检测阈值触发验证通过

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现（"Agent 像真人一样参与群聊" 的感知决策链条断裂）。

### [x] P1-1: TopicTracker 话题追踪器

- **实际现状**（源码核实）：
  - 文件：`internal/engine/topic_tracker.go`（不存在）
  - 关键证据：无 `RoomTopic` 数据结构，无话题演化追踪
  - stub 标记：无 — 完全未实现
- **与竞品差距**：
  - Corpit 当前：无话题追踪，Agent 无法感知群内话题变化
  - Corpit 目标：每 5 条消息触发话题重评估，Jaccard < 0.4 检测话题漂移
- **目标**：
  1. 新增 `internal/engine/topic_tracker.go`：`TopicTracker` 实现
     ```go
     type RoomTopic struct {
         Summary   string
         Keywords  []string
         UpdatedAt time.Time
         MsgCount  int
     }
     type TopicTracker struct {
         roomTopics     map[string]*RoomTopic
         shiftThreshold int                 // 每 N 条消息触发重评估 (default 5)
         provider       provider.AIProvider // 用于 keyword 提取 + 摘要
         snapshotRepo   *repository.TopicSnapshotRepo
         mu             sync.RWMutex
     }
     func (t *TopicTracker) OnMessage(ctx context.Context, roomID string, msg *repository.Message) (shifted bool, err error)
     func (t *TopicTracker) GetRelevance(roomID string, profile *agent.Profile) float64
     ```
  2. OnMessage 流程：msgCount++ → 达阈值时收集最近 N 条消息 → LLM 提取关键词+摘要 → Jaccard < 0.4 判定 shift → 发布 `EventTopicShifted`
  3. GetRelevance 公式: `|profile.Skills ∩ topicKeywords| / max(|profile.Skills|, 1)`
- **验收标准**：
  - `go test ./internal/engine/ -run TopicTracker` 全部通过（6 个测试用例）
  - 话题漂移检测准确
  - Agent 技能与话题相关度评分范围 [0, 1]

### [x] P1-2: InnerMonologue + WorkingMemory + 记忆集成

- **实际现状**（源码核实）：
  - 文件：`internal/agent/inner_monologue.go`（不存在），`internal/agent/working_memory.go`（不存在）
  - 关键证据：`memory.Manager` 已有 store/search/decay 能力，但 Agent 层无 LLM 推理决策机制
  - stub 标记：无 — 完全未实现
- **与竞品差距**：
  - Corpit 当前：CONSIDER 区间消息无决策机制
  - Corpit 目标：通过 LLM 自我推理 + 记忆检索决定是否回复
- **目标**：
  1. 新增 `internal/agent/working_memory.go`：`WorkingMemory`（会话级内存结构）
     ```go
     type WorkingMemory struct {
         CurrentTopicSummary string
         OpenThreads         []string
         LastSpokeAt         time.Time
         PendingReplyTo      string
         RecentSpeakers      []string // 最近 10 个发言者
         TokenCount          int
     }
     ```
  2. 新增 `internal/agent/inner_monologue.go`：`InnerMonologue` LLM 推理 + 记忆检索集成
     ```go
     type MonologueInput struct {
         Agent         *Profile
         Message       *repository.Message
         ContextMsgs   []*repository.Message
         GraphScore    float64
         EpisodicHits  []memory.SearchResult
         SemanticHits  []memory.SearchResult
         WorkingMemory *WorkingMemory
         TopicSummary  string
         SenderName    string
         SenderRole    string
     }
     type MonologueResult struct {
         Thinking string `json:"thinking"`
         Action   string `json:"action"`  // "REPLY" | "SILENCE"
         Reason   string `json:"reason"`
         Content  string `json:"content"`
     }
     func (im *InnerMonologue) RetrieveMemories(ctx context.Context, agentID, senderName, msgContent string) (episodic, semantic []memory.SearchResult, err error)
     func (im *InnerMonologue) Deliberate(ctx context.Context, input *MonologueInput) (*MonologueResult, error)
     ```
  3. Prompt 模板包含：角色设定 + 群聊上下文(最近10条) + 当前话题 + 发送者画像 + 情节记忆(L3) + 语义记忆(L4) + 新消息
  4. JSON 解析策略：直接 json.Unmarshal → 正则提取 `{...}` → fallback SILENCE
  5. `WorkingMemory` 挂在 `agent.Runtime` 上：`workingMems map[string]*WorkingMemory` (per-room)
- **验收标准**：
  - `go test ./internal/agent/ -run InnerMonologue\|WorkingMemory` 全部通过（7 个测试用例）
  - Mock provider 返回 REPLY/SILENCE JSON 正确解析
  - 非法 JSON fallback SILENCE + warning 日志
  - EpisodicHits/SemanticHits 正确传入 prompt

### [x] P1-3: AutoChatScheduler 完整调度器

- **实际现状**（源码核实）：
  - 文件：`internal/engine/auto_chat_scheduler.go`（不存在）
  - 关键证据：`Engine.StartGroupChat()` 使用 round-robin 调度
  - stub 标记：无 — 完全未实现
- **与竞品差距**：
  - Corpit 当前：round-robin，每 Agent 每条消息都调 LLM
  - Corpit 目标：感知型调度，70%+ 消息零 LLM，成本降低 70%+
- **目标**：
  1. 新增 `internal/engine/auto_chat_scheduler.go`：`AutoChatScheduler`
     ```go
     type AutoChatConfig struct {
         MaxTurns             int
         ThinkTimeout         time.Duration  // default 120s
         IdleTimeout          time.Duration  // default 30m
         BatchWindow          time.Duration  // default 300ms
         MaxRepliesPerTrigger int            // default 2
         DegradationMode      string         // "FULL" | "REDUCED" | "MINIMAL"
     }
     type AutoChatScheduler struct { /* ... */ }
     ```
  2. 事件订阅：`EventRoomMessage` / `EventAgentJoinedRoom` / `EventTopicShifted` / `EventGroupSilence`
  3. 核心消息处理流：TopicTracker 更新 → 提取 @mentions → 更新社交图谱 → 并发 evaluateAgent → 感知层(零LLM) → 决策分支(SILENCE/REPLY_NOW/CONSIDER) → DecisionRecord 持久化
  4. CONSIDER 分支：RetrieveMemories → Deliberate → 按结果回复或沉默
  5. 沉默检测：定期检查群是否沉默，选择高关系得分 Agent 主动发言
  6. 降级策略：FULL(完整三层) / REDUCED(跳过语义得分) / MINIMAL(仅响应 @mention)
  7. 回复后记忆更新：`postReplyMemoryUpdate` 更新社交图谱 + 存储情节记忆
- **验收标准**：
  - `go test ./internal/engine/ -run AutoChat` 全部通过（13 个测试用例）
  - 低分消息被过滤，高分消息直接回复
  - @mention 强制触发验证通过
  - 社交图谱和话题追踪在消息处理后更新
  - Agent 循环被 LoopDetector 打断
  - 每次感知决策产生 DecisionRecord
  - 回复后情节记忆正确存储
  - MINIMAL 模式只响应 @mention，REDUCED 模式跳过语义评分

---

## P2 — 完整性与体验

> P2 = Engine 集成和前端联通，使自动群聊功能对用户可用。

### [x] P2-1: Engine 集成 — StartAutoGroupChat + 入群初始化

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine.go`（已有 `StartGroupChat()`，无 Auto 版本）
  - 缺失：`SocialGraph` / `TopicTracker` 字段、`acSchedulers` 管理、入群初始化流程
- **目标**：
  1. Engine 新增字段：`SocialGraph *SocialGraph`、`TopicTracker *TopicTracker`、`acSchedulers map[string]*AutoChatScheduler`
  2. 新增 `Engine.StartAutoGroupChat()`：
     - 创建房间 (复用 ChatRoomManager.CreateRoom)
     - 加入 Agent (复用 ChatRoomManager.JoinRoom)
     - Agent 入群初始化六步流程：
       a. 社交图谱初始化: INVITED + INVITED_BY 双向边 + CO_DISCUSSED 初始边
       b. 工作记忆初始化: 加载最近 10 条消息 + 设置 TopicSummary
       c. 跨群记忆检查: memory.Manager.Search() 检索跨群历史
     - 入群欢迎消息（邀请者关系权重 > 0.5 时生成）
  3. EventBus 新增事件类型：
     ```go
     const (
         EventTopicShifted   EventType = "room.topic_shifted"
         EventGroupSilence   EventType = "room.group_silence"
         EventAgentMentioned EventType = "agent.mentioned"
         EventParticipation  EventType = "agent.participation"
     )
     ```
  4. `internal/agent/profile.go` 新增 `Participation ParticipationConfig` 字段
  5. `internal/agent/runtime.go` 新增 `workingMems map[string]*WorkingMemory` + `Perceive` 方法
  6. V6 迁移中 `ALTER TABLE agents ADD COLUMN participation_config TEXT NOT NULL DEFAULT '{}'`
- **验收标准**：
  - `go build ./...` 编译通过
  - `go test ./internal/engine/ -run StartAutoGroupChat` 全部通过（6 个测试用例）
  - 新事件类型可发布/订阅
  - 入群初始化双向社交边正确创建
  - 入群工作记忆加载历史消息正确

### [ ] P2-2: 前端联通 + API

- **实际现状**（源码核实）：
  - 文件：`internal/api/handlers/room_handler.go`（现有创建房间 API，无 scheduler_type 参数）
  - 缺失：前端调度模式选择 UI
- **目标**：
  1. `POST /api/rooms` 请求体新增可选字段 `"scheduler_type": "auto-chat" | "event-driven"`
  2. `internal/api/handlers/room_handler.go` 解析 scheduler_type 参数
  3. `web/src/components/CreateRoomDialog.vue` 新增调度模式选择 UI
  4. `web/src/api/rooms.ts` 请求参数扩展
- **验收标准**：
  - `go test ./internal/api/...` 通过
  - `cd web && npx vue-tsc --noEmit` 无类型错误

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度。

### [ ] P3-1: 性能基准测试

- **实际现状**（源码核实）：无 Benchmark 测试
- **目标**：
  ```go
  func BenchmarkPerceive(b *testing.B)
  func BenchmarkGetRelationScore(b *testing.B)
  func BenchmarkSkillMatch(b *testing.B)
  ```
- **验收标准**：`Perceive` < 100μs，`GetRelationScore` < 1ms，`skillMatch` < 50μs

### [ ] P3-2: Embedding-based 语义评分（未来增强）

- **实际现状**（源码核实）：`skillMatch()` 使用关键词匹配，无 Embedding 方案
- **目标**：将 `skillMatch()` 替换为 `EmbeddingMatch()`，仅需修改 Perception 层，接口已预留
- **验收标准**：不影响调度器和其他模块

### [ ] P3-3: Topic DAG 升级（未来增强）

- **实际现状**（源码核实）：`TopicTracker` 使用扁平关键词列表
- **目标**：从扁平关键词升级为 DAG 继承计算，`GetRelevance()` 内部可升级无需改接口
- **验收标准**：`GetRelevance()` 返回值语义不变

### [ ] P3-4: 独立向量数据库集成（未来增强）

- **实际现状**（源码核实）：`memory.Manager` 使用 SQLite 文本搜索
- **目标**：`memory.Manager` 的 `Search()` 接口透明切换后端为 Qdrant/ChromaDB
- **验收标准**：上层模块无需改动

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 数据基础** | P0-1 | V6 迁移通过 + SocialGraph 单元测试全绿 + Repo CRUD 通过 |
| **M1: 感知决策** | P0-2, P0-3 | Perception + SpeakingCoordinator 单元测试全绿 |
| **M2: 话题与推理** | P1-1, P1-2 | TopicTracker + InnerMonologue 单元测试全绿 |
| **M3: 完整调度** | P1-3 | AutoChatScheduler 13 个测试用例全绿 + 集成测试通过 |
| **M4: 用户可用** | P2-1, P2-2 | `go build ./...` + `go test ./...` 全绿 + 前端联通 |

### 依赖关系

```
P0-1 ──→ P0-2 ──→ P1-2 ──→ P1-3 ──→ P2-1 ──→ P2-2
  │                   ↑         ↑
  └──→ P0-3 ─────────┘         │
  │                             │
  └──→ P1-1 ───────────────────┘
```

- P0-1 (SocialGraph) 和 P1-1 (TopicTracker) 可并行开发
- P0-3 (SpeakingCoordinator) 仅依赖 P0-1 的数据模型
- P1-2 (InnerMonologue) 依赖 P0-2 + P1-1
- P1-3 (AutoChatScheduler) 依赖 P0-2, P0-3, P1-1, P1-2
- P2-1 (Engine 集成) 依赖 P1-3
- P2-2 (前端联通) 依赖 P2-1

---

## 附：关键文件索引

| 文件 | 说明 | 行数 | 状态 |
|------|------|-----:|------|
| `internal/storage/migrations.go` | DB 迁移 V1-V6 | ~N | ⚠️ 需新增 V6 |
| `internal/storage/repository/social_edge_repo.go` | social_edges CRUD | 新增 | ❌ 未实现 |
| `internal/storage/repository/topic_snapshot_repo.go` | topic_snapshots CRUD | 新增 | ❌ 未实现 |
| `internal/storage/repository/decision_record_repo.go` | decision_records CRUD | 新增 | ❌ 未实现 |
| `internal/engine/social_graph.go` | SocialGraph 核心逻辑 | 新增 | ❌ 未实现 |
| `internal/engine/social_graph_test.go` | SocialGraph 测试 | 新增 | ❌ 未实现 |
| `internal/engine/topic_tracker.go` | TopicTracker 实现 | 新增 | ❌ 未实现 |
| `internal/engine/topic_tracker_test.go` | TopicTracker 测试 | 新增 | ❌ 未实现 |
| `internal/engine/speaking_coordinator.go` | SpeakingCoordinator + LoopDetector | 新增 | ❌ 未实现 |
| `internal/engine/speaking_coordinator_test.go` | Coordinator 测试 | 新增 | ❌ 未实现 |
| `internal/engine/auto_chat_scheduler.go` | AutoChatScheduler + DecisionRecord | 新增 | ❌ 未实现 |
| `internal/engine/auto_chat_scheduler_test.go` | AutoChat 测试 | 新增 | ❌ 未实现 |
| `internal/agent/participation_config.go` | ParticipationConfig 结构体 | 新增 | ❌ 未实现 |
| `internal/agent/perception.go` | Perceive() + skillMatch() | 新增 | ❌ 未实现 |
| `internal/agent/perception_test.go` | Perception 测试 | 新增 | ❌ 未实现 |
| `internal/agent/working_memory.go` | WorkingMemory | 新增 | ❌ 未实现 |
| `internal/agent/inner_monologue.go` | InnerMonologue + RetrieveMemories | 新增 | ❌ 未实现 |
| `internal/agent/inner_monologue_test.go` | InnerMonologue 测试 | 新增 | ❌ 未实现 |
| `internal/engine/engine.go` | Engine 字段扩展 + StartAutoGroupChat | ~N | ⚠️ 需修改 |
| `internal/engine/eventbus.go` | 新增事件类型常量 | ~N | ⚠️ 需修改 |
| `internal/agent/profile.go` | 新增 Participation 字段 | ~N | ⚠️ 需修改 |
| `internal/agent/runtime.go` | 新增 workingMems + Perceive | ~N | ⚠️ 需修改 |
| `internal/api/handlers/room_handler.go` | scheduler_type 参数 | ~N | ⚠️ 需修改 |

---

## 风险与缓解

| 风险 | 影响 | 缓解 |
|------|------|------|
| LLM 调用延迟导致 SpeakingCoordinator 超时 | Agent 回复丢失 | batchWindow 不等 LLM 完成，InnerMonologue 有独立超时 |
| TopicTracker LLM 调用频繁 | 成本过高 | 每 5 条消息才触发一次，摘要缓存复用 |
| Perceive 评分偏差导致 Agent 永远沉默 | 群聊冷场 | proactive speaking 兜底 + 可调阈值 |
| 数据库 V6 迁移与已有数据冲突 | 启动失败 | 所有 DDL 使用 `IF NOT EXISTS`，`ALTER TABLE ADD COLUMN` 幂等 |
| InnerMonologue JSON 解析失败 | crash | 多级 fallback (直接解析 → 正则提取 → 默认 SILENCE) |
| Agent↔Agent 循环打断后不收敛 | 群聊僵死 | LoopDetector + proactive silence monitor 双重保护 |
| SocialGraph 权重无限累加 | 评分失真 | MaxEdgeWeight 上限(5.0) + 时间衰减双重约束 |
| decision_records 表膨胀（高频消息） | 存储压力 | 仅持久化 CONSIDER/REPLY_NOW 决策；SILENCE 可选采样记录 |
| 系统压力导致所有 Agent 超时 | 群聊无响应 | DegradationMode 自动切换为 MINIMAL |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 ✅ FIXED (YYYY-MM-DD) |
| ⚠️ | 存在代码，但质量/完整性不达标 |
| ❌ | 完全未实现 / 纯 stub |
| ✅ | 完整实现，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- stub 标记需明确引用
- 验收标准必须**可测量**（测试名、命令输出、benchmark 数字），不写"功能正常"
