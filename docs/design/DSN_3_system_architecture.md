## 3. 系统架构设计

### 3.1 高层架构图

```
┌──────────────────────────────────────────────────────────────────────┐
│                        Corpit System                               │
├──────────────────────────────────────────────────────────────────────┤
│                                                                      │
│  ┌───────────────┐  ┌────────────────────────────────────────────┐  │
│  │  HTTP/SSE API │  │   Embedded Web UI (Vue Vapor SPA)          │  │
│  │   (Fiber v3)  │◄►│   Chat / Agents / Tasks / Settings        │  │
│  └──────┬────────┘  └────────────────────────────────────────────┘  │
│         │                                                            │
│  ┌──────┴───────────────────┐                                       │
│  │  MCP Server              │  JSON-RPC over HTTP+SSE               │
│  │  (Agent/Chat/Memory/Task)│  Protocol v2024-11-05                 │
│  │  + Session / RateLimit   │                                       │
│  │  + ToolPermissions       │                                       │
│  └──────┬───────────────────┘                                       │
│         │                                                            │
│  ┌──────▼──────────────────────────────────────────────────────────┐│
│  │                    Corp Engine (核心引擎)                         ││
│  │  ┌────────────┐ ┌────────────┐ ┌─────────────┐ ┌────────────┐  ││
│  │  │ Org Manager│ │Task Manager│ │ChatRoom Mgr │ │ Permission │  ││
│  │  │ (组织管理) │ │ (任务管理) │ │ (聊天室管理) │ │  Manager   │  ││
│  │  └────────────┘ └────────────┘ └─────────────┘ └────────────┘  ││
│  │  ┌────────────┐ ┌────────────┐ ┌─────────────┐ ┌────────────┐  ││
│  │  │  Agent     │ │  Memory    │ │  Event Bus  │ │ Workspace  │  ││
│  │  │  Registry  │ │  Manager   │ │  (事件总线)  │ │  Manager   │  ││
│  │  └────────────┘ └────────────┘ └─────────────┘ └────────────┘  ││
│  │  ┌────────────┐ ┌────────────┐ ┌─────────────┐ ┌────────────┐  ││
│  │  │  Social    │ │  Topic     │ │  Sandbox    │ │ Artifact   │  ││
│  │  │  Graph     │ │  Tracker   │ │  Manager    │ │  Manager   │  ││
│  │  └────────────┘ └────────────┘ └─────────────┘ └────────────┘  ││
│  │  ┌────────────┐ ┌────────────┐ ┌─────────────┐ ┌────────────┐  ││
│  │  │  Onboarder │ │  Strategy  │ │ Audit       │ │ Corp       │  ││
│  │  │ (入职引导) │ │  Registry  │ │  Logger     │ │  Manager   │  ││
│  │  └────────────┘ └────────────┘ └─────────────┘ └────────────┘  ││
│  │  ┌────────────┐ ┌────────────┐ ┌─────────────┐ ┌────────────┐  ││
│  │  │ Speaking   │ │  Decay     │ │  3 种调度器  │ │ Tool       │  ││
│  │  │ Coordinator│ │  Manager   │ │ Room/ED/Auto │ │ Approval   │  ││
│  │  │ +LoopDetect│ │  Distiller │ │             │ │ Manager    │  ││
│  │  └────────────┘ └────────────┘ └─────────────┘ └────────────┘  ││
│  └──────────────────────────┬──────────────────────────────────────┘│
│                             │                                       │
│  ┌──────────────────────────▼──────────────────────────────────────┐│
│  │                    Agent Runtime Layer                           ││
│  │                                                                  ││
│  │  ┌──────────────┐  ┌──────────────┐  ┌──────────────┐          ││
│  │  │   Agent 1    │  │   Agent 2    │  │   Agent N    │          ││
│  │  │   (CEO)      │  │  (Architect) │  │  (Engineer)  │          ││
│  │  │ ┌──────────┐ │  │ ┌──────────┐ │  │ ┌──────────┐ │          ││
│  │  │ │Workspace │ │  │ │Workspace │ │  │ │Workspace │ │          ││
│  │  │ │ /skills  │ │  │ │ /skills  │ │  │ │ /skills  │ │          ││
│  │  │ │ /memory  │ │  │ │ /memory  │ │  │ │ /memory  │ │          ││
│  │  │ │ /output  │ │  │ │ /output  │ │  │ │ /output  │ │          ││
│  │  │ └──────────┘ │  │ └──────────┘ │  │ └──────────┘ │          ││
│  │  └──────┬───────┘  └──────┬───────┘  └──────┬───────┘          ││
│  │         │                 │                  │                   ││
│  │  ┌──────▼─────────────────▼──────────────────▼────────────────┐ ││
│  │  │              Provider Abstraction Layer                     │ ││
│  │  │  ┌──────────┐  ┌──────────┐  ┌──────────┐  ┌──────────┐  │ ││
│  │  │  │  Claude   │  │  OpenAI  │  │  Gemini  │  │  Ollama  │  │ ││
│  │  │  │ Provider  │  │ Provider │  │ Provider │  │ Provider │  │ ││
│  │  │  │(CLI+API) │  │(HTTP API)│  │(genai)   │  │ (Local)  │  │ ││
│  │  │  │+Streaming│  │          │  │          │  │          │  │ ││
│  │  │  └──────────┘  └──────────┘  └──────────┘  └──────────┘  │ ││
│  │  └────────────────────────────────────────────────────────────┘ ││
│  └─────────────────────────────────────────────────────────────────┘│
│                                                                      │
│  ┌──────────────────────────────────────────────────────────────────┐│
│  │              Storage Layer (SQLite — 双库架构)                    ││
│  │                                                                   ││
│  │  Global DB (~/.corpit/corpit.db)                                 ││
│  │  ┌──────────┐ ┌──────────────┐ ┌───────────────────┐           ││
│  │  │ Corps    │ │ RoleTemplates│ │ ProviderConfigs   │           ││
│  │  └──────────┘ └──────────────┘ └───────────────────┘           ││
│  │  ┌──────────────────┐                                           ││
│  │  │ EncryptionKeys   │                                           ││
│  │  └──────────────────┘                                           ││
│  │                                                                   ││
│  │  Per-Corp DB (~/.corpit/corps/{name}/corp.db)                    ││
│  │  ┌──────────┐ ┌──────────┐ ┌──────────┐ ┌───────────────────┐  ││
│  │  │ Messages │ │ Tasks    │ │ Memories │ │   Artifacts       │  ││
│  │  └──────────┘ └──────────┘ └──────────┘ └───────────────────┘  ││
│  │  ┌──────────┐ ┌──────────┐ ┌──────────┐ ┌───────────────────┐  ││
│  │  │ Agents   │ │ Rooms    │ │ AuditLogs│ │ Permissions       │  ││
│  │  └──────────┘ └──────────┘ └──────────┘ └───────────────────┘  ││
│  │  ┌──────────┐ ┌──────────┐ ┌──────────┐ ┌───────────────────┐  ││
│  │  │ Depts    │ │ Sandbox  │ │ Social   │ │SchedulerConfigs   │  ││
│  │  │          │ │ Policies │ │ Edges    │ │                   │  ││
│  │  └──────────┘ └──────────┘ └──────────┘ └───────────────────┘  ││
│  │  ┌──────────┐ ┌──────────┐ ┌──────────┐                       ││
│  │  │ TopicSnap│ │Decision  │ │ Encryption│                      ││
│  │  │ shots    │ │ Records  │ │ Keys(Gl) │                      ││
│  │  └──────────┘ └──────────┘ └──────────┘                       ││
│  └──────────────────────────────────────────────────────────────────┘│
│                                                                      │
│  ┌──────────────────────────────────────────────────────────────────┐│
│  │                    File System (Corp → Agent Workspaces)          ││
│  │  ~/.corpit/corps/                                               ││
│  │    └── Acme AI/              (公司名 = 文件夹名)                ││
│  │        ├── corp.db             (Per-Corp 数据库)                  ││
│  │        ├── logs/               (引擎/Agent/调度日志)              ││
│  │        │   ├── provider.log    (Provider交互日志)                 ││
│  │        │   ├── agent.log       (Agent活动日志)                    ││
│  │        │   └── scheduler.log   (调度器活动日志)                   ││
│  │        ├── Alice Chen/         (Agent名 = 文件夹名)               ││
│  │        │   ├── .agent.yaml                                        ││
│  │        │   ├── skills/                                            ││
│  │        │   ├── memory/                                            ││
│  │        │   ├── output/                                            ││
│  │        │   └── inbox/                                             ││
│  │        ├── Bob Wu/                                                ││
│  │        └── Diana Zhang/                                           ││
│  └──────────────────────────────────────────────────────────────────┘│
└──────────────────────────────────────────────────────────────────────┘
```

### 3.2 核心组件职责

#### 3.2.1 Corp Engine (核心引擎)

公司运行的中枢神经系统：

| 子模块 | 职责 |
|--------|------|
| **Org Manager** | 管理组织架构：部门、层级、汇报关系、Agent 招聘/解雇 |
| **Task Manager** | 任务生命周期：创建 → 拆解 → 分配 → 追踪 → 完成，支持子任务和自动创建聊天室 |
| **ChatRoom Manager** | 聊天室生命周期：创建 → 邀请 Agent → 消息路由 → 归档，支持 Group/Direct 类型 |
| **Permission Manager** | 权限控制：资源类型(工具/文件/房间/任务/Agent/记忆/网络) × 操作类型(读写执行删管) |
| **Sandbox Manager** | 沙箱策略：Trusted Zone 管理、命令分级(Safe/Moderate/Dangerous) |
| **Agent Registry** | Agent 注册表：运行时实例管理、状态查询、能力发现 |
| **Memory Manager** | 多层级记忆的 CRUD、FTS5 全文检索、文件同步 |
| **Decay Manager** | 记忆衰减：按时间和访问频率衰减 importance，驱逐过量记忆，清理过期条目 |
| **Distiller** | LLM 驱动的记忆提炼：每 20 条情节记忆触发一次 L3→L4 语义知识提炼 |
| **Event Bus** | 组件间同步/异步事件通信，支持 Subscribe/Publish/Unsubscribe |
| **Workspace Manager** | Agent 工作目录管理、技能文件加载、外部技能扫描 |
| **Social Graph** | Agent 社交图谱：7 种互动边类型(INVITED/MENTIONED/REPLIED_TO/CO_DISCUSSED/REACTED/IGNORED 等)、Sigmoid 归一化、时间衰减 |
| **Topic Tracker** | 话题追踪：LLM 驱动的话题摘要、关键词提取、话题变化检测 |
| **Agent Onboarder** | 入职引导：新 Agent 加入聊天室时注入社交边、加载上下文、生成问候 |
| **Speaking Coordinator** | 发言协调：批量窗口聚合发言请求、按分数排序、去重、循环检测 |
| **LoopDetector** | 对话循环检测：基于滑动窗口内 Agent 交替发言频率判断循环 |
| **Strategy Registry** | 调度策略注册中心：PriorityRoundRobin 等 |
| **Artifact Manager** | 产出物管理：代码/文档等文件关联到任务 |
| **Audit Logger** | 审计日志：记录所有关键操作痕迹到 DB + 事件总线 |
| **Corp Manager** | 多公司管理：CRUD 公司记录、存储在 Global DB |
| **Tool Approval Manager** | 工具审批：Supervised 模式下等待人工审批危险工具调用 |
| **RoomScheduler** | 基础轮次调度器：PriorityRoundRobin 策略、@mention 优先级、PASS 信号检测、连续 Pass 终止 |
| **EventDrivenScheduler** | 事件驱动调度器：按事件触发 Agent，支持 Phase 自动流转 |
| **AutoChatScheduler** | 自动群聊调度器：三层感知管线(Perception→Decision→Generation)、社交图谱+话题+语义评分、内心独白、工作记忆 |

#### 3.2.2 Agent Runtime Layer

每个 Agent 实例的运行环境：

```go
type Runtime struct {
    Profile  Profile             // 角色定义 (Name, Role, Level, Personality, Participation, ...)
    status   atomic.Value        // AgentStatus: idle/thinking/speaking/working/reporting/offline
    provider provider.AIProvider // AI Provider 接口 (Claude/OpenAI/Ollama/Gemini)
    memMgr   *memory.Manager     // 记忆管理器引用
    logger   *slog.Logger        // 结构化日志
    corpLogger *slog.Logger      // Corp 级持久化日志 (写入 agent.log)

    WorkspaceDir string              // 个人工作目录
    CurrentRoom  string              // 当前活跃聊天室
    Inbox        chan InboxMessage    // 异步消息收件箱 (缓冲 64)

    toolMsgSent  atomic.Int32        // 防止调度器重复投递
}
```

Agent 状态机：

```
                   assign_task / Chat()
     ┌──────┐  ───────────────→  ┌──────────┐
     │ idle │                    │ thinking │
     └──────┘  ←─────────────── └──────────┘
         ↑       response_done      │ provider response
         │                          ↓
     ┌──────┐                ┌──────────┐
     │ idle │ ←──────────── │ speaking │
     └──────┘                └──────────┘
         ↑
         │ WorkOnTask()
     ┌──────────┐               ┌──────────┐
     │reporting │ ←──────────── │ working  │
     │(汇报结果) │   work_done   │(独立工作) │
     └──────────┘               └──────────┘
```

#### 3.2.3 ChatRoom (聊天室)

```go
type ChatRoom struct {
    ID         string
    CorpID     string
    Name       string
    Purpose    string
    TaskID     string
    RoomType   RoomType   // "group" | "direct"
    Phase      RoomPhase  // "planning" | "execution" | "review"
    Status     string     // "active" | "archived"
    CreatedBy  string
    CreatedAt  time.Time
    ArchivedAt *time.Time
}

type RoomMember struct {
    RoomID   string
    AgentID  string
    JoinedAt time.Time
    LeftAt   *time.Time
}
```

**RoomType 区分**：
- `group`：多人群聊，支持三种调度器
- `direct`：1-on-1 私聊，自动创建，Agent 总是回复（不走感知层），禁用 PASS

### 3.3 消息流转机制

#### 场景：人类下达任务 → Agent 协作完成

```
[Human] ──"开发一个 Todo App"──→ [Task Manager]
                                      │
                                      ▼
                              创建 Task, 分配给 CEO
                                      │
                                      ▼
                              [CEO Agent] 收到任务
                                      │
                           CEO 创建聊天室 "todo-app-planning"
                           CEO 邀请 CTO, PM 加入
                                      │
                                      ▼
                              [ChatRoom: todo-app-planning]
                              ┌───────────────────────┐
                              │ CEO: 我们需要开发...    │
                              │ PM: 我来写需求文档...   │
                              │ CTO: 技术选型建议...    │
                              └───────────────────────┘
                                      │
                           CTO 创建子聊天室 "todo-app-dev"
                           CTO 邀请 Senior Dev, Junior Dev
                                      │
                                      ▼
                              [ChatRoom: todo-app-dev]
                              ┌───────────────────────┐
                              │ CTO: 根据需求文档...    │
                              │ Sr Dev: 我负责后端...   │
                              │ Jr Dev: 我负责前端...   │
                              └───────────────────────┘
                                      │
                              各 Agent 执行具体任务
                              （使用 Claude Code 能力）
                                      │
                                      ▼
                              结果汇总, 逐级上报
                              聊天室归档
```

### 3.4 Agent 交互协议

Agent 间通信遵循结构化消息格式：

```go
type Message struct {
    ID        string            `json:"id"`
    RoomID    string            `json:"room_id"`
    SenderID  string            `json:"sender_id"`
    Type      MessageType       `json:"type"`       // text/task/decision/artifact/system
    Content   string            `json:"content"`
    Metadata  string            `json:"metadata"`   // JSON-encoded metadata
    CreatedAt time.Time         `json:"created_at"`
}

type MessageType string

const (
    MessageTypeText     MessageType = "text"       // 普通文本交流
    MessageTypeTask     MessageType = "task"       // 任务分配
    MessageTypeDecision MessageType = "decision"   // 决策/审批
    MessageTypeArtifact MessageType = "artifact"   // 产出物（代码、文档等）
    MessageTypeSystem   MessageType = "system"     // 系统消息（加入/退出等）
)
```

**结构化消息元数据**：

每种消息类型携带 JSON 序列化的 metadata：

```go
type TaskMessageMeta struct {
    TaskID   string `json:"task_id"`
    Action   string `json:"action"` // "created", "assigned", "progress", "completed", "status_changed"
    Priority int    `json:"priority,omitempty"`
    Status   string `json:"status,omitempty"`
}

type DecisionMessageMeta struct {
    DecisionID string   `json:"decision_id"`
    Action     string   `json:"action"` // "proposed", "approved", "rejected"
    Voters     []string `json:"voters,omitempty"`
    Outcome    string   `json:"outcome,omitempty"`
}

type ArtifactMessageMeta struct {
    ArtifactID string `json:"artifact_id"`
    TaskID     string `json:"task_id"`
    Type       string `json:"type"` // "code", "document", "design"
    Name       string `json:"name"`
    Version    int    `json:"version,omitempty"`
}
```

### 3.5 事件系统

#### 3.5.1 Event 结构

```go
type Event struct {
    Type    EventType
    CorpID  string
    RoomID  string
    AgentID string
    Data    any
}

type EventHandler func(Event)
```

#### 3.5.2 Event Types（完整列表）

| 类别 | 事件 | 说明 |
|------|------|------|
| **房间** | `room.created` | 聊天室创建 |
| | `room.archived` | 聊天室归档 |
| | `room.message` | 新消息 |
| | `room.phase_changed` | Phase 转换 |
| | `room.topic_shifted` | 话题变化 |
| | `room.group_silence` | 群聊静默超时 |
| | `room.cancelled` | 房间对话被取消 |
| **Agent** | `agent.joined_room` | Agent 加入房间 |
| | `agent.left_room` | Agent 离开房间 |
| | `agent.status_change` | Agent 状态变化 |
| | `agent.thinking` | Agent 开始思考 |
| | `agent.passed` | Agent 发出 PASS 信号 |
| | `agent.hired` | Agent 被招聘 |
| | `agent.fired` | Agent 被解雇 |
| | `agent.promoted` | Agent 升职 |
| | `agent.reassigned` | Agent 重新分配 |
| | `agent.work_completed` | Agent 完成独立工作 |
| | `agent.mentioned` | Agent 被 @提及 |
| | `agent.participation` | Agent 参与决策记录 |
| **调度** | `scheduler.tick` | 调度器每轮完成 |
| | `conversation.done` | 对话结束 |
| **任务** | `task.created` | 任务创建 |
| | `task.updated` | 任务更新 |
| | `task.completed` | 任务完成 |
| | `task.assigned` | 任务分配 |
| | `task.dependency_resolved` | 依赖解决 |
| **权限** | `permission.denied` | 权限拒绝 |
| **流式** | `stream.delta` | 流式输出增量 |
| | `stream.end` | 流式输出完成 |
| **审批** | `tool.approval_needed` | 需要人工审批工具 |
| | `tool.approval_resolved` | 工具审批结果 |

#### 3.5.3 EventBus 接口

```go
type EventBus struct {
    handlers map[EventType]map[uint64]EventHandler
    nextID   uint64
    mu       sync.RWMutex
}

func (eb *EventBus) Subscribe(eventType EventType, handler EventHandler) Subscription
func (eb *EventBus) Unsubscribe(sub Subscription)
func (eb *EventBus) Publish(event Event)        // 同步顺序执行
func (eb *EventBus) PublishAsync(event Event)   // 异步并发执行
func (eb *EventBus) SubscribeAll(handler EventHandler) []Subscription
```

### 3.6 Agent 调度模型

采用 **三种调度器 + 混合策略** 架构：

> **核心理念**：Agent 从"会议参与者"变为"团队成员"——有事才说，没事干活。

#### 3.6.1 三种调度器

| 调度器 | 触发方式 | 适用场景 |
|--------|---------|---------|
| **RoomScheduler** | 轮询循环 + PriorityRoundRobin | Planning 阶段、简单对话 |
| **EventDrivenScheduler** | EventBus 事件触发 | 任务驱动的 Phase 流转 |
| **AutoChatScheduler** | 事件驱动 + 感知管线 | 自然群聊、多人自由讨论 |

#### 3.6.2 RoomScheduler (基础轮次调度)

```
循环：GetRoom → ListMembers → GetLastMsg → NextSpeaker → invokeAgent
策略：PriorityRoundRobin（@mention > 下级响应 > 轮转）
特殊：[PASS] 信号检测、连续 Pass 终止、Mute/Unmute 控制
超时：thinkTimeout（单次思考）、idleTimeout（房间静默）
```

#### 3.6.3 AutoChatScheduler (自动群聊)

三层感知管线，每条消息触发：

```
消息到达 → 对每个非发送者 Agent 并发评估：
  Layer 1: Perception (零 LLM)
    ├─ GraphScore   (社交图谱：Sigmoid 归一化关系强度)
    ├─ SemanticScore (关键词匹配：Role+Persona vs 消息内容)
    ├─ TopicScore    (话题追踪：Agent 角色与当前话题相关性)
    └─ CompositeScore = 0.45*Graph + 0.35*Semantic + 0.20*Topic
       + MessageTypeBoost (任务/决策/产出物消息加成)

  Layer 2: Decision (零/一次 LLM)
    ├─ REPLY_NOW  (composite >= 0.75)：直接生成回复
    ├─ CONSIDER   (0.40 <= composite < 0.75)：内心独白 + 工作记忆
    └─ SILENCE    (composite < 0.40)：不回复 (~70% 消息在此停止)

  Layer 3: Generation (零/一次 LLM)
    ├─ REPLY_NOW：generateReply → SpeakingCoordinator.Submit
    └─ CONSIDER：InnerMonologue.Deliberate → 解析 JSON → Submit
```

**SpeakingCoordinator** 仲裁流程：
1. 批量窗口聚合（300ms）同一触发消息的发言请求
2. 按 CompositeScore 降序排序
3. Jaccard 相似度去重（阈值 0.85）
4. 循环检测（LoopDetector：10 消息窗口内同对 Agent 交替 6 次视为循环）
5. 取 Top-N 发送（默认 N=2）

**降级模式**：

| 模式 | Graph | Semantic | Topic | 说明 |
|------|-------|----------|-------|------|
| FULL | ✓ | ✓ | ✓ | 完整三层管线 |
| REDUCED | ✓ | ✗ | ✓ | 跳过语义评分 |
| MINIMAL | 仅@mention | ✗ | ✗ | 只响应@提及 |

#### 3.6.4 Room Phase 模型

每个任务聊天室分为三个阶段，支持 `corpit_transition_phase` 工具手动切换：

```
┌──────────────┐                     ┌──────────────┐                     ┌──────────────┐
│   Planning   │ ──────────────────→ │  Execution   │ ──────────────────→ │    Review    │
│  (规划阶段)   │                     │  (执行阶段)   │                     │  (评审阶段)   │
│              │                     │              │                     │              │
│ 讨论任务拆分  │  ← 评审不通过       │ Agent独立工作 │  ← 评审不通过        │ 检查产出物    │
│ 决定分工方案  │                     │ 完成后自动汇报 │                     │ 质量评审      │
└──────────────┘                     └──────────────┘                     └──────────────┘
```

---
