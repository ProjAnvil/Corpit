# 多 Agent 自动群聊系统

> 基于社交关系图谱、多层记忆、内心独白与分层过滤的 Agent 自主群聊参与机制。
> 参考研究报告：[多Agent自动群聊系统设计文档](research/多Agent自动群聊系统设计文档.md)

## 设计哲学

> **Agent 不是一个被轮询的聊天机器人，而是一个有自己社交圈、记忆、性格和判断力的"群成员"。**

当前 Corpit 的 EventDrivenScheduler 已实现基于阶段（Planning/Execution/Review）的事件驱动调度，
但 Agent 的参与决策仍然较为机械（round-robin / skill-match / @mention 触发）。
本设计引入**选择性参与**机制，让 Agent 像真人一样：

- **沉默优先**：默认不发言，只有达到阈值才参与，避免 Agent 刷屏
- **关系加权**：对关系近的人更敏感，对陌生人保持礼貌距离
- **记忆连续**：记得之前聊过什么，不会每次都像第一次见面
- **话题感知**：知道当前群在聊什么，判断自己是否应该加入
- **社交得体**：不刷屏、不抢话、不在不相关的话题里强行插嘴

### 六大原则

| 原则 | 说明 |
|------|------|
| **沉默优先** | 默认不发言，只有达到阈值才参与 |
| **关系加权** | 所有决策都受社交关系图谱权重影响 |
| **分层过滤** | 廉价操作在前，昂贵 LLM 调用在后，80% 消息在第一层被过滤 |
| **记忆分层** | 感觉记忆→工作记忆→情节记忆→语义记忆，各层职责清晰 |
| **异步解耦** | 所有 Agent 通过 EventBus 通信，互不直接调用 |
| **可观测性** | 每个参与决策都有完整推理链路可追溯 |

## 系统架构总览

```
┌─────────────────────────────────────────────────────────────────────┐
│                    接入层（Web UI / REST API / SSE）                    │
└──────────────────────────────┬──────────────────────────────────────┘
                               │ 用户/Agent 消息
                               ▼
┌─────────────────────────────────────────────────────────────────────┐
│                  EventBus (engine.EventBus)                         │
│   消息规范化 → 事件分类 → 广播给所有订阅的 Agent                        │
│   扩展事件: TOPIC_SHIFT | GROUP_SILENCE | AGENT_MENTIONED            │
└──────┬──────────────────────────────────────────────────────────────┘
       │ 广播
       ├──────────────────────────────────────────────┐
       ▼                                              ▼
┌─────────────────┐                         ┌─────────────────┐
│   Agent Alpha   │         ...             │   Agent Beta    │
│  ┌───────────┐  │                         │  ┌───────────┐  │
│  │  感知层   │  │                         │  │  感知层   │  │
│  │Perception │──│── 三路评分（无 LLM） ── │──│Perception │  │
│  └─────┬─────┘  │                         │  └─────┬─────┘  │
│        │        │                         │        │        │
│  ┌─────▼─────┐  │                         │  ┌─────▼─────┐  │
│  │  决策层   │  │                         │  │  决策层   │  │
│  │ Decision  │──│── 内心独白（LLM 调用）──│──│ Decision  │  │
│  └─────┬─────┘  │                         │  └─────┬─────┘  │
│        │        │                         │        │        │
│  ┌─────▼─────┐  │                         │  ┌─────▼─────┐  │
│  │  生成层   │  │                         │  │  生成层   │  │
│  │Generation │  │                         │  │Generation │  │
│  └─────┬─────┘  │                         │  └─────┬─────┘  │
└────────┼────────┘                         └────────┼────────┘
         │                                           │
         └──────────────────┬────────────────────────┘
                            │ 发言竞争仲裁
                            ▼
┌─────────────────────────────────────────────────────────────────────┐
│               SpeakingCoordinator (engine 新模块)                     │
│    发言权仲裁 | 防刷屏限流 | 顺序排队 | 内容去重                        │
└──────────────────────────────┬──────────────────────────────────────┘
                               │ 最终消息
                               ▼
                    ChatRoomManager.SendMessage()

┌─────────────────────────────────────────────────────────────────────┐
│                        共享基础设施层                                  │
│  ┌──────────────────┐  ┌──────────────────┐  ┌──────────────────┐  │
│  │  SocialGraph      │  │  多层记忆系统     │  │  TopicTracker    │  │
│  │  (SQLite 边表)    │  │  (扩展 Memory)   │  │  (关键词+摘要)   │  │
│  └──────────────────┘  └──────────────────┘  └──────────────────┘  │
└─────────────────────────────────────────────────────────────────────┘
```

## 与现有组件的映射关系

| 研究设计概念 | Corpit 映射 | 新增/扩展 |
|---|---|---|
| ChatEvent | `repository.Message` + 扩展 metadata | 扩展 |
| AgentProfile.Thresholds | `agent.Profile` + `ParticipationConfig` | 扩展 |
| SocialGraph | 新 `engine.SocialGraph`（SQLite `social_edges` 表） | **新增** |
| 感觉记忆 L1 | 调度器已有的 context window（`contextLimit` 条最近消息） | 复用 |
| 工作记忆 L2 | 新 `agent.WorkingMemory`（内存结构，会话级） | **新增** |
| 情节记忆 L3 | `memory.Manager` scope=`agent`, category=`episode` | 扩展 |
| 语义记忆 L4 | `memory.Manager` scope=`agent`, category=`semantic` | 扩展 |
| EventBus | `engine.EventBus`（扩展事件类型） | 扩展 |
| TopicDAG | 新 `engine.TopicTracker`（简化为关键词 + LLM 摘要） | **新增** |
| Coordinator | 新 `engine.SpeakingCoordinator` | **新增** |
| Inner Monologue | 新 `agent.InnerMonologue`（LLM 调用 + 结构化输出） | **新增** |
| Loop Detector | 新 `engine.LoopDetector` | **新增** |
| DecisionRecord | `audit_logs` 表（category=`participation_decision`） | 扩展 |

## 核心数据模型

### 社交关系边 (`social_edges` 表)

```sql
CREATE TABLE social_edges (
    id          TEXT PRIMARY KEY,
    corp_id     TEXT NOT NULL,
    from_id     TEXT NOT NULL,          -- 发起者 agent/user ID
    to_id       TEXT NOT NULL,          -- 目标者 agent/user ID
    edge_type   TEXT NOT NULL,          -- INVITED | MENTIONED | REPLIED_TO | CO_DISCUSSED | REACTED | IGNORED
    weight      REAL NOT NULL DEFAULT 0,
    event_count INTEGER NOT NULL DEFAULT 1,
    last_update TEXT NOT NULL,          -- RFC3339 timestamp
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE(corp_id, from_id, to_id, edge_type)
);
CREATE INDEX idx_social_edges_to ON social_edges(to_id);
CREATE INDEX idx_social_edges_from ON social_edges(from_id);
```

### Agent 参与配置 (扩展 `agent.Profile`)

```go
// ParticipationConfig controls how an agent decides to participate in group chat.
type ParticipationConfig struct {
    // Thresholds (0.0 ~ 1.0)
    ReplyNowThreshold  float64 // >= this: immediate reply (default 0.75)
    ConsiderThreshold  float64 // >= this: enter LLM reasoning (default 0.40)
    // below ConsiderThreshold: silence

    MentionOverride    bool    // @mention forces score to max(score, 0.85) (default true)

    // Score weights (must sum to 1.0)
    GraphWeight        float64 // social graph score weight (default 0.45)
    SemanticWeight     float64 // skill/expertise match weight (default 0.35)
    TopicWeight        float64 // topic relevance weight (default 0.20)

    // Rate limiting
    MaxRepliesPerMinute int    // anti-spam: max replies in 60s window (default 3)

    // Proactive speaking
    ProactiveEnabled       bool    // allow proactive speaking on silence (default true)
    SilenceTriggerMinutes  int     // group silence duration before considering (default 30)
}
```

### 参与决策记录 (复用 `audit_logs` 表)

```go
// DecisionRecord is stored as an audit log entry with category "participation_decision".
type DecisionRecord struct {
    EventID        string  `json:"event_id"`         // trigger message ID
    AgentID        string  `json:"agent_id"`
    GraphScore     float64 `json:"graph_score"`
    SemanticScore  float64 `json:"semantic_score"`
    TopicScore     float64 `json:"topic_score"`
    CompositeScore float64 `json:"composite_score"`
    Decision       string  `json:"decision"`          // REPLY_NOW | CONSIDER | SILENCE
    Monologue      string  `json:"monologue,omitempty"` // inner monologue (CONSIDER only)
    FinalAction    string  `json:"final_action"`      // REPLY | REACT | SILENCE
    Reason         string  `json:"reason"`
}
```

## 社交关系图谱层 (`engine.SocialGraph`)

### 核心职责

社交关系图谱是整个系统的**第一道过滤器**，所有参与决策的首要信号。
它回答一个核心问题：**"发送者和我的关系有多近？"**

### 边类型与权重

| 事件类型 | 边类型 | 基础权重 δ | 触发条件 |
|---------|--------|-----------|---------|
| 邀请入群 | `INVITED` | +0.80 | 一次性，永久底座 |
| @提及 | `MENTIONED` | +0.60 | 每次@累加，上限 3.0 |
| 直接回复 | `REPLIED_TO` | +0.40 | 每次回复累加 |
| 话题共现 | `CO_DISCUSSED` | +0.30 | 同一话题窗口发言 3+ 次 |
| 表情回应 | `REACTED` | +0.20 | 轻量互动 |
| 无视 | `IGNORED` | -0.10 | Agent 发言后对方未在 5 条内回应 |

### 权重计算公式

$$W_{ij}(t) = \left(\sum_{k} \delta_k \cdot \text{count}_k(i \to j)\right) \cdot e^{-\lambda(t - t_{last})}$$

- $\lambda = 0.02$（默认，每天衰减 2%，适合长期工作群）
- 配置可调：临时活动群 $\lambda = 0.1$

### 参与度得分

$$P_{graph}(sender \to agent) = \sigma\left(\frac{W_{sender,agent}(t)}{\sum_{k \in members} W_{k,agent}(t)} \cdot \gamma\right)$$

- $\gamma = 5.0$ 放大系数
- $\sigma$ = Sigmoid 函数

### Go 接口设计

```go
// SocialGraph manages agent-to-agent relationship weights within a corp.
type SocialGraph struct {
    repo   *repository.SocialEdgeRepo
    corpID string
    decay  float64 // λ decay rate per day
    mu     sync.RWMutex
}

// RecordInteraction records a social event between two entities.
func (g *SocialGraph) RecordInteraction(ctx context.Context, fromID, toID, edgeType string) error

// GetRelationScore returns the normalized relation score from sender to agent (0.0~1.0).
func (g *SocialGraph) GetRelationScore(ctx context.Context, senderID, agentID string) (float64, error)

// GetGroupEngagement returns the average relation score from active senders to an agent.
func (g *SocialGraph) GetGroupEngagement(ctx context.Context, agentID string, activeSenders []string) (float64, error)

// DecayAll applies time-based decay to all edges (called periodically by Engine).
func (g *SocialGraph) DecayAll(ctx context.Context) (int, error)
```

### 图谱事件触发点

| 用户行为 | 触发的图谱更新 | 位置 |
|---------|--------------|------|
| 用户创建群聊并邀请 Agent | `INVITED` 边 | `ChatRoomManager.JoinRoom()` |
| Agent @提及另一个 Agent | `MENTIONED` 边 | `EventDrivenScheduler.extractMentions()` |
| Agent 回复某条消息 | `REPLIED_TO` 边 | `ChatRoomManager.SendMessage()` (when reply_to != "") |
| 同一话题窗口多次发言 | `CO_DISCUSSED` 边 | `TopicTracker.OnMessage()` |
| Agent 发言后无人回应 | `IGNORED` 边 | `SpeakingCoordinator` 检测 |

## 多层记忆系统（扩展现有 Memory）

基于 Tulving 认知记忆模型，在 Corpit 现有 `memory.Manager` 基础上扩展为四层：

```
┌─────────────────────────────────────────────────────────────┐
│  L1: 感觉记忆 (Sensory Buffer)  TTL: 当前调度周期              │
│  最近 N 条消息原文，用于填充 LLM 上下文窗口                     │
│  实现: 调度器已有的 contextLimit 机制（内存环形队列）            │
│  位置: EventDrivenScheduler / RoomScheduler                  │
├─────────────────────────────────────────────────────────────┤
│  L2: 工作记忆 (Working Memory)  TTL: 当前会话                 │
│  当前话题摘要、未完成讨论线索、Agent 当前状态                   │
│  实现: agent.WorkingMemory 结构体（内存，不持久化）             │
│  位置: agent.Runtime.workingMem                              │
├─────────────────────────────────────────────────────────────┤
│  L3: 情节记忆 (Episodic Memory)  TTL: 永久                   │
│  "我跟谁发生过什么事"的具体情节                               │
│  实现: memory.Manager, scope=agent, category=episode         │
│  检索: FTS5 全文检索 + importance 排序                        │
├─────────────────────────────────────────────────────────────┤
│  L4: 语义记忆 (Semantic Memory)  TTL: 永久                   │
│  从情节中提炼的抽象知识："Alice 擅长后端"                      │
│  实现: memory.Manager, scope=agent, category=semantic        │
│  提炼: 异步 LLM 调用，从 L3 情节批量提炼                      │
└─────────────────────────────────────────────────────────────┘

       ↑ 信息流向：L1 → L2 → L3 → L4（逐层提炼、压缩）
```

### L2 工作记忆

```go
// WorkingMemory holds session-scoped context for an agent within a room.
type WorkingMemory struct {
    CurrentTopicSummary string            // LLM-compressed topic summary
    OpenThreads         []string          // unresolved discussion points
    LastSpokeAt         time.Time         // when this agent last spoke in the room
    PendingReplyTo      string            // message ID awaiting reply
    RecentSpeakers      []string          // ordered list of recent speakers
    TokenCount          int               // estimated token count for compression trigger
}
```

### L3 情节记忆格式

```go
// Episode is stored via memory.Manager.Store() with category="episode".
// Content format (JSON):
type EpisodeContent struct {
    Participants []string `json:"participants"`
    TopicLabel   string   `json:"topic_label"`
    EventType    string   `json:"event_type"` // "问答" | "争论" | "协作" | "被忽视"
    Summary      string   `json:"summary"`
    Outcome      string   `json:"outcome"`    // "positive" | "negative" | "neutral"
}
```

### L3→L4 提炼流程

```
触发条件：每累积 5 条情节记忆，或每 30 分钟
    ↓
读取最新情节 → LLM Extract → 结构化知识条目
    ↓
示例提炼结果：
  - "Alice Chen 擅长数据库优化" (importance=0.8, tags=["expertise","database"])
  - "Bob Wu 偏好简洁的代码风格" (importance=0.6, tags=["preference","coding"])
  - "Charlie Li 在 code review 中很严格" (importance=0.7, tags=["behavior","review"])
    ↓
写入 memory.Manager, scope=agent, category=semantic
```

## 单 Agent 内部架构（三层处理流水线）

每条消息到达 Agent 时，依次经过 **感知层 → 决策层 → 生成层**：

```
新消息到达
    ↓
┌─────────────────────────────────────────────────────────────────┐
│                    感知层 (Perception) — 无 LLM                  │
│                                                                 │
│  ① 社交图谱得分 = SocialGraph.GetRelationScore(sender, self)    │
│  ② 技能匹配得分 = skillMatch(msg.Content, self.Profile.Skills)  │
│  ③ 话题相关得分 = TopicTracker.GetRelevance(roomID, self)       │
│                                                                 │
│  综合得分 P = 0.45×① + 0.35×② + 0.20×③                        │
│                                                                 │
│  被@时：P = max(P, 0.85)（强信号，绕过阈值）                      │
└──────────────────────────────┬──────────────────────────────────┘
                               │
                  ┌────────────┼────────────┐
                  │            │            │
              P ≥ 0.75    0.40 ≤ P < 0.75  P < 0.40
                  │            │            │
                  ▼            ▼            ▼
            REPLY_NOW     CONSIDER       SILENCE
                  │            │            │
                  │     ┌──────▼──────┐    │
                  │     │  决策层      │    │
                  │     │ (LLM 调用)  │    │
                  │     │             │    │
                  │     │ 内心独白    │    │
                  │     │ = 检索记忆  │    │
                  │     │ + 关系画像  │    │
                  │     │ + 自我推理  │    │
                  │     └──────┬──────┘    │
                  │       REPLY/SILENCE    │
                  └──────┬─────┘           │
                         │                 │
                  ┌──────▼──────┐          │
                  │  生成层      │          │
                  │ 风格控制    │          │
                  │ 长度控制    │          │
                  │ 内容去重    │          │
                  └──────┬──────┘          │
                         │                 │
                    提交到协调器        更新图谱(IGNORED)
```

### 感知层 Go 实现

```go
// PerceptionResult holds the three-way scoring result.
type PerceptionResult struct {
    GraphScore     float64
    SemanticScore  float64
    TopicScore     float64
    CompositeScore float64
    Decision       string // "REPLY_NOW" | "CONSIDER" | "SILENCE"
    WasMentioned   bool
}

// Perceive evaluates whether the agent should participate. No LLM calls.
func (r *Runtime) Perceive(ctx context.Context, msg *repository.Message,
    graph *SocialGraph, tracker *TopicTracker) *PerceptionResult
```

### 内心独白 Prompt

```
SYSTEM:
你是 {agent.Name}，{agent.Role}，性格：{agent.Personality.Traits}。
你正在群聊 "{room.Name}" 中，需要判断是否要回复这条消息。
你的专长领域：{agent.Skills}

USER:
=== 最近群聊上下文（最近 10 条）===
{contextMessages}

=== 当前话题 ===
{workingMemory.CurrentTopicSummary}

=== 发送者画像 ===
姓名：{senderName}  角色：{senderRole}
与你的关系强度：{graphScore:.2f}
你们的历史互动：
{episodicMemories (limit=3)}

=== 你对此人的了解 ===
{semanticMemories (limit=3)}

=== 新消息 ===
[{timestamp}] {senderName}: {content}

=== 你的内心独白 ===
请用第一人称思考，输出 JSON：
{
  "thinking": "这条消息跟我有关吗？我现在回复合适吗？",
  "action": "REPLY" | "SILENCE",
  "reason": "一句话理由",
  "content": "如果 REPLY，给出回复内容"
}
```

### Go 接口

```go
// InnerMonologue performs LLM-based deliberation for CONSIDER-range messages.
type InnerMonologue struct {
    provider   provider.AIProvider
    memManager *memory.Manager
    logger     *slog.Logger
}

// Deliberate runs the inner monologue prompt and returns a structured decision.
func (im *InnerMonologue) Deliberate(ctx context.Context, input *MonologueInput) (*MonologueResult, error)

type MonologueInput struct {
    Agent          *agent.Profile
    Message        *repository.Message
    ContextMsgs    []*repository.Message
    GraphScore     float64
    EpisodicHits   []memory.SearchResult
    SemanticHits   []memory.SearchResult
    WorkingMemory  *agent.WorkingMemory
    TopicSummary   string
}

type MonologueResult struct {
    Thinking string // inner reasoning trace
    Action   string // "REPLY" | "SILENCE"
    Reason   string
    Content  string // reply content if Action == "REPLY"
}
```

## 多 Agent 协调机制 (`engine.SpeakingCoordinator`)

### 问题

当一条消息触发多个 Agent 的参与意愿时，需要防止：
1. 多个 Agent 同时回复同一条消息（刷屏）
2. 多个 Agent 说了内容相似的话（冗余）
3. Agent 之间形成无意义的互相回复循环

### 协调器设计

```go
// SpeakingCoordinator arbitrates when multiple agents want to speak.
type SpeakingCoordinator struct {
    pending        chan *SpeakRequest
    recentSpeakers []string        // circular buffer, last N speakers
    loopDetector   *LoopDetector
    roomID         string
    chatMgr        *ChatRoomManager
    mu             sync.Mutex
}

type SpeakRequest struct {
    AgentID   string
    RoomID    string
    TriggerID string  // the message that triggered this
    Content   string
    Score     float64 // composite perception score
    Timestamp time.Time
}
```

### 仲裁规则

```
1. 批量收集窗口：等待 300ms 收集同一条触发消息的所有 SpeakRequest
2. 同一触发消息最多 2 个 Agent 回复
3. 按 CompositeScore + 随机扰动 (0~0.1) 排序，避免总是同一 Agent 赢
4. 最近连续发言 3+ 次的 Agent 降权（recentSpeakers 检查）
5. 内容相似度 > 85%（基于关键词 Jaccard 相似度）的回复去重
6. LoopDetector：最近 10 条消息中 Agent↔Agent 互回超过 6 条则打断
```

### 循环检测器

```go
// LoopDetector detects and breaks agent-to-agent reply loops.
type LoopDetector struct {
    window     int // messages to examine (default 10)
    threshold  int // max agent-to-agent replies before breaking (default 6)
}

// ShouldBreak returns true if an agent-to-agent loop is detected.
func (ld *LoopDetector) ShouldBreak(recentMsgs []*repository.Message) bool
```

## 话题追踪器 (`engine.TopicTracker`)

### 简化设计

研究文档提出了完整的 TopicDAG + 向量检索方案。考虑 Corpit 当前使用 SQLite 且无向量引擎，
采用**简化方案**：关键词提取 + LLM 摘要 + 话题窗口。

```go
// TopicTracker monitors topic evolution in a room.
type TopicTracker struct {
    roomTopics     map[string]*RoomTopic // roomID → current topic state
    shiftThreshold int                   // messages before re-evaluating topic (default 5)
    mu             sync.RWMutex
}

type RoomTopic struct {
    Summary    string    // LLM-generated one-line topic summary
    Keywords   []string  // extracted keywords
    UpdatedAt  time.Time
    MsgCount   int       // messages since last update
}

// OnMessage processes a new message and checks for topic shift.
func (t *TopicTracker) OnMessage(ctx context.Context, roomID string, msg *repository.Message) (shifted bool, err error)

// GetRelevance returns how relevant an agent is to the current room topic (0.0~1.0).
func (t *TopicTracker) GetRelevance(roomID string, agentProfile *agent.Profile) float64
```

### 话题相关度计算

```
relevance = |agentSkills ∩ topicKeywords| / max(|agentSkills|, 1)
```

关键词每 5 条消息由 LLM 重新提取一次（或在话题明显转移时立即更新）。

## 完整消息处理时序

```
用户Alice          EventBus         Agent_A(DBA)      Agent_B(PM)      Coordinator
    │                  │                 │                 │               │
    │──"数据库索引───▶│                 │                 │               │
    │  怎么优化？"     │                 │                 │               │
    │                  │──广播事件───────▶│                 │               │
    │                  │──广播事件────────────────────────▶│               │
    │                  │                 │                 │               │
    │                  │          [感知层：零 LLM]   [感知层：零 LLM]       │
    │                  │          图谱=0.82          图谱=0.31             │
    │                  │          技能=0.91          技能=0.15             │
    │                  │          话题=0.88          话题=0.20             │
    │                  │          P=0.87 (REPLY_NOW) P=0.23 (SILENCE)     │
    │                  │                 │                 │               │
    │                  │          [跳过决策层]        直接沉默              │
    │                  │          [生成层：LLM]       更新图谱(IGNORED)    │
    │                  │          生成回复内容         │               │
    │                  │                 │                 │               │
    │                  │          ──提交 SpeakRequest────────────────────▶│
    │                  │                 │                 │    [仲裁]      │
    │                  │                 │                 │  等 300ms      │
    │                  │                 │                 │  只有 A 申请   │
    │                  │                 │                 │  通过 ✓        │
    │                  │                 │                 │               │
    │◀──────────Agent_A 回复─────────────────────────────────发布消息─────│
    │                  │                 │                 │               │
    │                  │          [事后更新]                                │
    │                  │          社交图谱 +REPLIED_TO                      │
    │                  │          情节记忆写入 L3                           │
    │                  │          异步提炼语义 L4                           │
```

## 与 EventDrivenScheduler 的集成

### 渐进式集成策略

现有 `EventDrivenScheduler` 保持不变，新增 `AutoChatScheduler` 作为**并行可选调度器**：

```go
// AutoChatScheduler is an alternative to EventDrivenScheduler that uses
// social graph, multi-layer memory, and inner monologue for agent participation.
// It replaces round-robin with perception-based selective participation.
type AutoChatScheduler struct {
    roomID        string
    chatMgr       *ChatRoomManager
    registry      *AgentRegistry
    eventBus      *EventBus
    socialGraph   *SocialGraph
    topicTracker  *TopicTracker
    coordinator   *SpeakingCoordinator
    loopDetector  *LoopDetector
    memManager    *memory.Manager

    // Per-agent working memory (roomID:agentID → WorkingMemory)
    workingMems   map[string]*agent.WorkingMemory
    mu            sync.Mutex
}
```

### 调度器选择

```go
// SchedulerType determines which scheduler to use for a room.
type SchedulerType string

const (
    SchedulerEventDriven SchedulerType = "event-driven"  // 现有：阶段制 + round-robin
    SchedulerAutoChat    SchedulerType = "auto-chat"      // 新增：感知 + 内心独白
)
```

用户创建群聊时可选择调度模式：
- **event-driven**（默认）：适合任务导向型群聊（有明确的 Planning→Execution→Review 流程）
- **auto-chat**：适合开放式讨论群聊（Agent 自主判断是否参与，更接近真人群聊体验）

### 事件扩展

```go
// 新增事件类型
const (
    EventTopicShifted     EventType = "room.topic_shifted"     // 话题转移
    EventGroupSilence     EventType = "room.group_silence"     // 群沉默超时
    EventAgentMentioned   EventType = "agent.mentioned"        // @提及（细粒度）
    EventParticipation    EventType = "agent.participation"    // 参与决策（可观测性）
)
```

## Agent 入群与初始化流程

```
Step 1: CreateRoom / JoinRoom 触发
        ↓
Step 2: 社交图谱初始化
        - 创建 Agent 节点边: 邀请者→Agent (INVITED, w=0.8)
        - 反向边: Agent→邀请者 (INVITED, w=0.5)
        - 为已有成员建立初始低权重边 (w=0.1)
        ↓
Step 3: 记忆上下文加载
        - L1: 加载最近 20 条消息到 context window
        - L2: 初始化 WorkingMemory (topic summary from recent messages)
        - L3: 检索与群成员相关的历史情节记忆（跨房间）
        ↓
Step 4: 话题同步
        - TopicTracker 分析当前活跃话题关键词
        - 计算 Agent 与当前话题的相关度
        ↓
Step 5: 入群问候（可选）
        - 仅当邀请者关系权重 > 0.5 且话题相关度 > 0.3 时
        - 问候内容基于当前话题和邀请者画像生成
        ↓
Step 6: 进入正常监听状态
```

## 成本控制策略

```
场景                         | LLM 调用次数/消息 | 估算成本
─────────────────────────────────────────────────────
P < 0.40 (直接沉默)           |        0         |   $0
0.40 ≤ P < 0.75 (内心独白)    |        1         |  ~$0.003
P ≥ 0.75 (快速回复)           |        1         |  ~$0.002
情节→语义提炼 (异步)          |       0.2        |  ~$0.001
话题摘要更新 (每5条)           |       0.2        |  ~$0.0005

目标：70%+ 的消息在感知层被过滤（零 LLM 成本）
预期：平均每条消息的 LLM 调用成本 < $0.002
```

## 数据库变更

### 新增表

| 表名 | 说明 | 所属 DB |
|------|------|--------|
| `social_edges` | 社交关系图谱边 | Corp DB |
| `topic_snapshots` | 话题快照（关键词 + 摘要） | Corp DB |

### 扩展表

| 表名 | 变更 | 说明 |
|------|------|------|
| `agents` | 新增 `participation_config` TEXT 列 | JSON 存储参与配置 |
| `messages` | 新增 `mentioned_ids` TEXT 列 | JSON 数组存储被@的 Agent ID |
| `audit_logs` | 新增 `category` 值 `participation_decision` | 参与决策审计 |
| `scheduler_configs` | 新增 `type` 值 `auto-chat` | 调度器类型选择 |

## 新增文件清单

```
internal/
  engine/
    social_graph.go           # SocialGraph 实现
    social_graph_test.go
    topic_tracker.go          # TopicTracker 实现
    topic_tracker_test.go
    speaking_coordinator.go   # SpeakingCoordinator + LoopDetector
    speaking_coordinator_test.go
    auto_chat_scheduler.go    # AutoChatScheduler (新调度器)
    auto_chat_scheduler_test.go
  agent/
    working_memory.go         # WorkingMemory 结构
    inner_monologue.go        # InnerMonologue LLM 推理
    inner_monologue_test.go
    perception.go             # Perceive() 三路评分
    perception_test.go
    participation_config.go   # ParticipationConfig 定义
  storage/
    repository/
      social_edge_repo.go     # social_edges CRUD
      social_edge_repo_test.go
    migrations.go             # 新增 social_edges, topic_snapshots 迁移
```

## 关键指标

| 指标 | 目标值 | 测量方式 |
|------|--------|---------|
| 感知层过滤率 | > 70% | SILENCE 决策占比 |
| 平均响应延迟 | < 3s | 从消息到达到回复发出 |
| Agent 刷屏率 | < 10% | 单 Agent 在群中发言占比上限 |
| 决策可追溯率 | 100% | 所有 CONSIDER/REPLY 决策写入 audit_logs |
| 内心独白准确率 | > 80% | 人工评估参与/沉默决策合理性 |
| 循环检测率 | 100% | Agent↔Agent 循环被及时打断 |

## 实施路线

| 阶段 | 内容 | 依赖 |
|------|------|------|
| **P1: 基础设施** | SocialGraph + social_edges 表 + DB 迁移 | 无 |
| **P2: 感知层** | Perception 三路评分 + ParticipationConfig | P1 |
| **P3: 协调器** | SpeakingCoordinator + LoopDetector | P1 |
| **P4: 话题追踪** | TopicTracker (关键词 + LLM 摘要) | 无 |
| **P5: 决策层** | InnerMonologue + WorkingMemory | P2, P4 |
| **P6: 记忆提炼** | L3 情节←→L4 语义 异步提炼管线 | P5 |
| **P7: 调度器集成** | AutoChatScheduler + 调度器选择 | P2, P3, P4, P5 |
| **P8: 前端集成** | Web UI 群聊创建时选择调度模式 | P7 |

