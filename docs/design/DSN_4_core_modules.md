## 4. 核心模块详细设计

### 4.1 Agent 定义与注册

```go
type Profile struct {
    ID            string
    Name          string
    Role          string
    Department    string
    Level         OrgLevel         // CEO/VP/Manager/IC
    ReportsTo     string           // 上级 Agent ID
    Provider      string           // "claude" | "openai" | "ollama" | "gemini"
    Model         string           // e.g. "claude-sonnet-4-20250514"
    Personality   PersonalityConfig
    AllowedTools  []string         // 可用工具白名单
    MaxTurns      int              // 单次对话最大轮次 (默认 10)
    Participation ParticipationConfig
}

type PersonalityConfig struct {
    Persona     string       // 自由文本角色描述，注入 system prompt
    Temperament Temperament  // "steady"(0.3) | "balanced"(0.6) | "lively"(0.9)
}

type Temperament string

const (
    TemperamentSteady   Temperament = "steady"    // temperature 0.3
    TemperamentBalanced Temperament = "balanced"   // temperature 0.6
    TemperamentLively   Temperament = "lively"     // temperature 0.9
)

type OrgLevel string

const (
    LevelCEO     OrgLevel = "CEO"
    LevelVP      OrgLevel = "VP"
    LevelManager OrgLevel = "Manager"
    LevelIC      OrgLevel = "IC"
)

type AgentStatus string

const (
    StatusIdle      AgentStatus = "idle"
    StatusThinking  AgentStatus = "thinking"
    StatusSpeaking  AgentStatus = "speaking"
    StatusWorking   AgentStatus = "working"
    StatusReporting AgentStatus = "reporting"
    StatusOffline   AgentStatus = "offline"
)
```

#### 4.1.1 ParticipationConfig (参与决策配置)

```go
type ParticipationConfig struct {
    ReplyNowThreshold   float64 `json:"reply_now_threshold"`    // 默认 0.75
    ConsiderThreshold   float64 `json:"consider_threshold"`     // 默认 0.40
    MentionOverride     bool    `json:"mention_override"`       // 默认 true (@提及强制提升)
    GraphWeight         float64 `json:"graph_weight"`           // 默认 0.45
    SemanticWeight      float64 `json:"semantic_weight"`        // 默认 0.35
    TopicWeight         float64 `json:"topic_weight"`           // 默认 0.20
    MaxRepliesPerMinute int     `json:"max_replies_per_minute"` // 默认 3
    ProactiveEnabled    bool    `json:"proactive_enabled"`      // 默认 true
    SilenceTriggerMins  int     `json:"silence_trigger_mins"`   // 默认 30
}
```

#### 4.1.2 Agent 存储模型

```go
type Agent struct {  // repository.Agent
    ID           string
    CorpID       string
    DeptID       string
    Name         string
    Role         string
    Level        string
    ReportsTo    string
    Provider     string
    Model        string
    WorkspaceDir string
    Config       string    // JSON: AgentConfig (personality, allowed_tools, external_skills, etc.)
    Permissions  string    // JSON
    Status       string
    CreatedAt    time.Time
    UpdatedAt    time.Time
}
```

### 4.2 Memory Manager 设计

> 完整的记忆系统设计请参阅 [04a_memory_system.md](04a_memory_system.md)。以下为核心概要。

记忆系统由以下组件构成：

| 组件 | 包路径 | 职责 |
|------|--------|------|
| `Manager` | `internal/memory` | 记忆 CRUD、FTS5 检索、多层级搜索、文件同步 |
| `DecayManager` | `internal/memory` | 重要性衰减、容量驱逐、过期清理 |
| `Distiller` | `internal/memory` | LLM 驱动的情节→语义记忆提炼 (L3→L4) |
| `Manager.Search` | `internal/memory` | 带分类/标签过滤的 FTS5 全文搜索 |
| `MemoryRepo` | `internal/storage/repository` | SQLite 持久层（含 FTS5 虚拟表） |

**记忆暴露给 Agent 的方式**：

- **主路径**：MCP Server 注册 `corpit_store_memory`、`corpit_search_memory`、`corpit_recall_memory` 工具，强制 `ownerID = 调用者 AgentID`
- **回退路径**：当 MCP Bridge 不可用时，`agent.Runtime.CreateMemoryTools()` 提供内置 `remember`/`recall`/`forget`/`reflect` 工具

**系统提示词注入**：Agent 启动时，Engine 从 DB 取 Top-5 高重要性记忆，通过 `PromptBuilder.WithMemories()` 注入到 System Prompt 第 4 层。

**自动化生命周期**：
- Engine 启动 1 小时周期的后台 goroutine 执行 `DecayAll()` + `CleanExpired()`
- AutoChatScheduler 每 20 条情节记忆触发一次 `Distiller.Distill()` 异步提炼语义知识

### 4.3 ChatRoom Manager 设计

```go
type ChatRoomManager struct {
    roomRepo    *repository.RoomRepo
    messageRepo *repository.MessageRepo
    agentRepo   *repository.AgentRepo
    eventBus    *EventBus
    corpID      string
}

// ChatRoom 的生命周期
// 1. Create → Human 或 Agent 发起创建请求
// 2. Join/Invite → Agent 加入（系统邀请或自主加入）
// 3. Active → Agent 在其中交互（调度器驱动）
// 4. Archive → 任务完成后归档

// RoomManager 接口
type RoomManager interface {
    CreateRoom(ctx, name, purpose, createdBy) (*ChatRoom, error)
    JoinRoom(ctx, roomID, agentID) error
    LeaveRoom(ctx, roomID, agentID) error
    InviteToRoom(ctx, roomID, agentID, invitedBy) error
    SendMessage(ctx, roomID, senderID, content, msgType) (*Message, error)
    GetMessages(ctx, roomID, limit) ([]*Message, error)
    GetMessageCount(ctx, roomID) (int, error)
    ListMembers(ctx, roomID) ([]*RoomMember, error)
    ListRoomsByAgent(ctx, agentID) ([]*ChatRoom, error)
    GetRoom(ctx, roomID) (*ChatRoom, error)
    ListActiveRooms(ctx) ([]*ChatRoom, error)
    FindOrCreateDM(ctx, agentID, agentName) (*ChatRoom, error)
    ArchiveRoom(ctx, roomID) error
    KickMember(ctx, roomID, agentID, kickedBy) error
    TransitionPhase(ctx, roomID, phase) error
    IsDirectRoom(ctx, roomID) bool
}

// 额外的类型化消息方法
func (m *ChatRoomManager) SendTaskMessage(ctx, roomID, senderID, content, TaskMessageMeta) (*Message, error)
func (m *ChatRoomManager) SendDecisionMessage(ctx, roomID, senderID, content, DecisionMessageMeta) (*Message, error)
func (m *ChatRoomManager) SendArtifactMessage(ctx, roomID, senderID, content, ArtifactMessageMeta) (*Message, error)
```

### 4.4 Perception Layer (感知层)

感知层是 AutoChatScheduler 的核心——零 LLM 调用决定 Agent 是否参与：

```go
type PerceptionResult struct {
    GraphScore     float64  // 社交图谱得分
    SemanticScore  float64  // 角色匹配得分
    TopicScore     float64  // 话题相关性得分
    CompositeScore float64  // 加权总分
    Decision       string   // REPLY_NOW | CONSIDER | SILENCE
    WasMentioned   bool
}

func (r *Runtime) Perceive(graphScore, semanticScore, topicScore float64, mentioned bool) *PerceptionResult
```

**评分函数**：

| 得分 | 计算方式 | 范围 |
|------|---------|------|
| GraphScore | Sigmoid(配对权重/总权重 × 5.0) | 0.05 ~ 1.0 |
| SemanticScore | 关键词重叠率 (Role+Persona vs 消息) | 0.0 ~ 1.0 |
| TopicScore | TopicTracker 计算 | 0.0 ~ 1.0 |
| Composite | 0.45×Graph + 0.35×Semantic + 0.20×Topic | 0.0 ~ 1.0 |
| MentionBoost | @提及时 composite 提升至 min(composite, 0.85) | - |
| TypeBoost | 任务/决策/产出物消息额外加成 | 0.0 ~ 0.3 |

### 4.5 Inner Monologue (内心独白)

CONSIDER 区 Agent 的二次推理，一次 LLM 调用：

```go
type InnerMonologue struct {
    prov   provider.AIProvider
    memMgr *memory.Manager
    logger *slog.Logger
}

type MonologueInput struct {
    Agent         *Profile
    Message       *repository.Message
    ContextMsgs   []*repository.Message
    GraphScore    float64
    EpisodicHits  []memory.SearchResult  // L3 情节记忆
    SemanticHits  []memory.SearchResult  // L4 语义记忆
    WorkingMemory *WorkingMemory
    TopicSummary  string
    SenderName    string
    SenderRole    string
}

type MonologueResult struct {
    Thinking string `json:"thinking"`
    Action   string `json:"action"`   // "REPLY" | "SILENCE"
    Reason   string `json:"reason"`
    Content  string `json:"content"`
}

func (im *InnerMonologue) Deliberate(ctx, input) (*MonologueResult, error)
func (im *InnerMonologue) RetrieveMemories(ctx, agentID, senderName, msgContent) (episodic, semantic []SearchResult, err error)
```

**独白 Prompt 结构**：
1. 最近群聊上下文（最近 10 条消息）
2. 当前话题摘要
3. 发送者画像 + 关系强度
4. 与此人的历史互动（情节记忆 L3）
5. 相关知识（语义记忆 L4）
6. 新消息
7. 自我身份 + JSON 输出格式要求

### 4.6 Working Memory (工作记忆)

会话级短期记忆，每个 Agent 每个房间一个实例：

```go
type WorkingMemory struct {
    CurrentTopicSummary string
    OpenThreads         []string
    LastSpokeAt         time.Time
    PendingReplyTo      string
    RecentSpeakers      []string  // 最近 10 位发言者
}
```

### 4.7 PromptBuilder (系统提示词构建)

五层系统提示词架构：

```go
type PromptBuilder struct {
    profile     Profile
    colleagues  []ColleagueInfo
    skills      []SkillContent
    memories    []MemorySnippet
    corpName    string
    corpMission string
    toolPrefix  string  // e.g. "mcp__corp__"
}
```

**构建顺序**：
1. **Layer 1: Role Definition** — 身份、角色、部门、汇报关系、Persona
2. **Layer 2: Organizational Context** — 公司名、Mission、同事列表
3. **Layer 3: Skills & Expertise** — 工作目录下的 skill 文件 + 外部技能
4. **Layer 4: Persistent Memories** — Top-5 高重要性记忆
5. **Layer 5: Behavioral Guidelines** — 可用工具列表、群聊协议、工作原则

### 4.8 Task Manager 设计

```go
type Task struct {
    ID          string
    ParentID    string       // 父任务 ID（支持拆解）
    CorpID      string
    Title       string
    Description string
    AssignedTo  string       // Agent ID
    CreatedBy   string       // "human" 或 Agent ID
    Status      TaskStatus
    Priority    int          // 1-5
    RoomID      string       // 关联聊天室（auto_room=true 时自动创建）
    CreatedAt   time.Time
    UpdatedAt   time.Time
    CompletedAt *time.Time
}

type TaskStatus string

const (
    TaskCreated    TaskStatus = "created"
    TaskAssigned   TaskStatus = "assigned"
    TaskInProgress TaskStatus = "in_progress"
    TaskReview     TaskStatus = "in_review"
    TaskCompleted  TaskStatus = "completed"
    TaskBlocked    TaskStatus = "blocked"
)
```

### 4.9 Social Graph (社交图谱)

```go
type SocialGraph struct {
    repo      *SocialEdgeRepo
    decayRate float64  // λ per day (默认 0.02)
}

// 边类型权重
var EdgeWeights = map[string]float64{
    "INVITED":      0.80,
    "INVITED_BY":   0.50,
    "MENTIONED":    0.60,
    "REPLIED_TO":   0.40,
    "CO_DISCUSSED": 0.30,
    "REACTED":      0.20,
    "IGNORED":     -0.10,
}

// 关系得分：Sigmoid(W_pair / max(W_total, 1) * 5.0)
func (g *SocialGraph) GetRelationScore(ctx, senderID, agentID) (float64, error)
func (g *SocialGraph) GetGroupEngagement(ctx, agentID, senders) (float64, error)
func (g *SocialGraph) RecordInteraction(ctx, fromID, toID, edgeType) error
func (g *SocialGraph) DecayAll(ctx) (int, error)  // 指数时间衰减
```

**存储**：

```go
type SocialEdge struct {
    FromID   string
    ToID     string
    EdgeType string
    Weight   float64
    UpdatedAt time.Time
}
```

### 4.10 Topic Tracker (话题追踪)

```go
type TopicTracker struct {
    maxTopics   int                    // 默认 5
    provider    provider.AIProvider    // 用于 LLM 话题摘要
    snapshotRepo *TopicSnapshotRepo
    eventBus    *EventBus
}

type RoomTopic struct {
    Summary  string
    Keywords []string
}

func (t *TopicTracker) OnMessage(ctx, roomID, msg) (shifted bool, err error)
func (t *TopicTracker) GetRelevance(roomID, profile) float64
func (t *TopicTracker) GetTopic(roomID) *RoomTopic
func (t *TopicTracker) SetTopic(roomID, summary, keywords)
```

### 4.11 Speaking Coordinator (发言协调)

```go
type SpeakingCoordinator struct {
    pending        chan *SpeakRequest
    batchWindow    time.Duration  // 默认 300ms
    maxPerTrigger  int            // 默认 2
    recentSpeakers *circularBuffer
    loopDetector   *LoopDetector
}

type SpeakRequest struct {
    AgentID   string
    RoomID    string
    TriggerID string     // 触发消息 ID
    Content   string
    Score     float64    // perception composite score
}
```

**处理流程**：
1. 收集 batchWindow 内所有请求
2. 按 TriggerID 分组
3. LoopDetector 检测循环
4. 添加随机噪声 (±0.1) + 最近发言惩罚 (≥3 次 -0.3)
5. 按 Score 降序排序
6. Jaccard 相似度去重 (>0.85)
7. 取 Top-N 发送

### 4.12 MCP 工具注册

MCP Server 通过 `ToolRegistry` 注册工具：

```go
type ToolSchema struct {
    Name        string         `json:"name"`
    Description string         `json:"description"`
    InputSchema map[string]any `json:"inputSchema"`
}

type ToolHandlerFunc func(ctx context.Context, session *Session, args map[string]any) (any, error)
```

**已注册的 MCP 工具**：

| 工具名 | 分类 | 说明 |
|--------|------|------|
| `corpit_whoami` | Agent | 查询自身身份 |
| `corpit_list_colleagues` | Agent | 列出所有同事 |
| `corpit_get_agent_status` | Agent | 查询指定 Agent 状态 |
| `corpit_create_room` | Chat | 创建聊天室 |
| `corpit_list_rooms` | Chat | 列出自己所在的聊天室 |
| `corpit_send_message` | Chat | 发送消息（支持 room_id 省略回退当前房间） |
| `corpit_get_messages` | Chat | 读取最近消息 |
| `corpit_invite_agent` | Chat | 邀请 Agent 加入房间（支持 agent_name 模糊匹配） |
| `corpit_leave_room` | Chat | 离开聊天室 |
| `corpit_remove_member` | Chat | 移除房间成员 |
| `corpit_list_members` | Chat | 列出房间成员 |
| `corpit_direct_message` | Chat | 发送私聊消息（自动创建/复用 DM 房间） |
| `corpit_transition_phase` | Chat | 转换房间 Phase |
| `corpit_create_task` | Task | 创建任务（支持 auto_room） |
| `corpit_create_subtask` | Task | 创建子任务 |
| `corpit_update_task_status` | Task | 更新任务状态 |
| `corpit_assign_task` | Task | 分配任务 |
| `corpit_list_my_tasks` | Task | 列出分配给自己的任务 |
| `corpit_store_memory` | Memory | 存储记忆（强制 owner=调用者） |
| `corpit_search_memory` | Memory | 搜索记忆 |
| `corpit_recall_memory` | Memory | AI 辅助回忆 |

**权限控制**：
- 所有 Chat 工具需验证 `requireMembership(roomID, agentID)`
- `corpit_invite_agent` 额外限制 IC 级别只能邀请同部门 Agent
- 发送消息时自动过滤 `[PASS]` 信号
- `corpit_send_message` 和 `corpit_direct_message` 发送后标记 `MarkToolMessageSent()` 防止调度器重复投递

### 4.13 Agent Onboarding (入职引导)

新 Agent 加入聊天室时自动执行：

```go
type AgentOnboarder struct {
    chatMgr    *ChatRoomManager
    socialGraph *SocialGraph
    topicTracker *TopicTracker
    registry   *AgentRegistry
    memManager *memory.Manager
    eventBus   *EventBus
}

func (o *AgentOnboarder) Onboard(ctx, roomID, agentID, invitedBy) (*repository.Message, error)
```

**Onboarding 流程**：
1. 建立双向社交边 (INVITED / INVITED_BY)
2. 加载房间上下文 (最近消息、当前话题)
3. 存储入职记忆
4. 生成问候消息
5. 发布 `agent.joined_room` 事件

### 4.14 Tool Approval (工具审批)

Supervised 权限模式下的人工审批机制：

```go
type ToolApprovalManager struct {
    eventBus *EventBus
    pending  map[string]*ApprovalRequest  // agentID → request
    mu       sync.Mutex
}

type Decision string
const (
    DecisionAllow      Decision = "allow"
    DecisionAlwaysAllow Decision = "always_allow"
    DecisionDeny       Decision = "deny"
)
```

**审批流程**：
1. Agent 的 Claude CLI 请求使用工具
2. `ToolApprovalCallback` 发送审批请求到 EventBus
3. 前端通过 WebSocket 推送给人类
4. 人类选择 Allow/AlwaysAllow/Deny
5. 结果通过 channel 返回给 Agent

---
