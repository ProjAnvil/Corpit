# 多 Agent 自动群聊系统设计

> 版本 v1.0 | 结合社交关系图谱、多层记忆系统、内心独白机制的完整设计

---

## 目录

1. [设计哲学与核心原则](#1-设计哲学与核心原则)
2. [系统总体架构](#2-系统总体架构)
3. [核心数据模型](#3-核心数据模型)
4. [社交关系图谱层](#4-社交关系图谱层)
5. [多层记忆系统](#5-多层记忆系统)
6. [单 Agent 内部架构](#6-单-agent-内部架构)
7. [多 Agent 协调机制](#7-多-agent-协调机制)
8. [群聊事件总线](#8-群聊事件总线)
9. [话题追踪器](#9-话题追踪器)
10. [Agent 入群与初始化流程](#10-agent-入群与初始化流程)
11. [完整消息处理时序](#11-完整消息处理时序)
12. [工程实现细节](#12-工程实现细节)
13. [技术选型建议](#13-技术选型建议)

---

## 1. 设计哲学与核心原则

### 1.1 核心隐喻

> **Agent 不是一个聊天机器人，而是一个有自己社交圈、记忆、性格和判断力的"群成员"。**

它的行为应该满足：
- **选择性参与**：不是每条消息都回复，像真人一样有选择地发言
- **关系驱动**：对关系近的人更敏感，对陌生人保持礼貌距离
- **记忆连续**：记得之前聊过什么，不会每次都像第一次见面
- **话题感知**：知道当前群在聊什么，判断自己是否应该加入
- **社交得体**：不刷屏、不抢话、不在不相关的话题里强行插嘴

### 1.2 六大设计原则

| 原则 | 说明 |
|------|------|
| **沉默优先** | 默认不发言，只有达到阈值才参与，避免 Agent 刷屏 |
| **关系加权** | 所有决策都受社交关系图谱权重影响，关系近 = 更容易触发参与 |
| **分层过滤** | 廉价操作在前，昂贵操作在后，80% 的消息在第一层就被过滤 |
| **记忆分层** | 感觉记忆→工作记忆→情节记忆→语义记忆，各层职责清晰 |
| **异步解耦** | 所有 Agent 通过事件总线通信，互不直接调用 |
| **可观测性** | 每个决策都有完整的推理链路可以追溯 |

---

## 2. 系统总体架构

```
┌─────────────────────────────────────────────────────────────────────┐
│                          群聊平台接入层                               │
│          (微信 / Telegram / Slack / 自研 IM / WebSocket)             │
└──────────────────────────────┬──────────────────────────────────────┘
                               │ 原始消息流
                               ▼
┌─────────────────────────────────────────────────────────────────────┐
│                        群聊事件总线 (Event Bus)                       │
│   消息规范化 → 事件分类 → 广播给所有订阅的 Agent                        │
│   事件类型: MSG / JOIN / LEAVE / TOPIC_SHIFT / MENTION / REACTION    │
└──────┬──────────────────────────────────────────────────────────────┘
       │ 广播
       ├──────────────────────────────────────────────┐
       ▼                                              ▼
┌─────────────────┐                         ┌─────────────────┐
│    Agent Alpha  │         ...             │    Agent Beta   │
│  ┌───────────┐  │                         │  ┌───────────┐  │
│  │  感知层   │  │                         │  │  感知层   │  │
│  │ Perception│  │                         │  │ Perception│  │
│  └─────┬─────┘  │                         │  └─────┬─────┘  │
│        │        │                         │        │        │
│  ┌─────▼─────┐  │                         │  ┌─────▼─────┐  │
│  │  决策层   │  │                         │  │  决策层   │  │
│  │ Decision  │  │                         │  │ Decision  │  │
│  └─────┬─────┘  │                         │  └─────┬─────┘  │
│        │        │                         │        │        │
│  ┌─────▼─────┐  │                         │  ┌─────▼─────┐  │
│  │  生成层   │  │                         │  │  生成层   │  │
│  │ Generation│  │                         │  │ Generation│  │
│  └─────┬─────┘  │                         │  └─────┬─────┘  │
└────────┼────────┘                         └────────┼────────┘
         │                                           │
         └──────────────────┬────────────────────────┘
                            │ 发言竞争仲裁
                            ▼
┌─────────────────────────────────────────────────────────────────────┐
│                      协调器 (Coordinator)                            │
│    发言权仲裁 | 防刷屏限流 | 顺序排队 | 冲突检测                        │
└──────────────────────────────┬──────────────────────────────────────┘
                               │ 最终消息
                               ▼
                        回写到群聊平台

┌─────────────────────────────────────────────────────────────────────┐
│                        共享基础设施层                                  │
│                                                                     │
│  ┌──────────────────┐  ┌──────────────────┐  ┌──────────────────┐  │
│  │  社交关系图谱     │  │   多层记忆系统    │  │   话题追踪器      │  │
│  │ Social Graph     │  │  Memory System   │  │ Topic Tracker    │  │
│  │ (Neo4j/NetworkX) │  │ (TKG+向量+情节)  │  │ (分层DAG)        │  │
│  └──────────────────┘  └──────────────────┘  └──────────────────┘  │
└─────────────────────────────────────────────────────────────────────┘
```

---

## 3. 核心数据模型

### 3.1 消息事件 (ChatEvent)

```python
@dataclass
class ChatEvent:
    # 基础信息
    event_id: str           # UUID
    event_type: EventType   # MSG | JOIN | LEAVE | MENTION | REACTION | TOPIC_SHIFT
    timestamp: datetime
    group_id: str

    # 消息内容
    sender_id: str
    sender_type: SenderType # HUMAN | AGENT
    content: str
    reply_to_id: Optional[str]   # 被回复的消息ID
    mentioned_ids: List[str]     # @了谁

    # 富媒体
    attachments: List[Attachment]

    # 运行时注入（事件总线填充）
    sender_relation_weights: Dict[str, float]  # {agent_id: weight}
    topic_embedding: Optional[np.ndarray]      # 消息的语义向量
    current_topic_node_id: Optional[str]       # 当前话题在DAG中的节点ID
```

### 3.2 Agent 配置 (AgentProfile)

```python
@dataclass
class AgentProfile:
    agent_id: str
    name: str
    persona: str            # 人设描述（性格、说话风格）
    expertise: List[str]    # 专长领域列表

    # 参与阈值配置
    thresholds: ParticipationThresholds

    # 主动发言配置
    proactive_config: ProactiveConfig

    # 记忆配置
    memory_config: MemoryConfig

@dataclass
class ParticipationThresholds:
    reply_now: float = 0.75      # 立即回复
    reply_consider: float = 0.40 # 进入LLM推理
    silence: float = 0.40        # 低于此值直接沉默
    mention_override: bool = True # 被@时强制进入推理

@dataclass
class ProactiveConfig:
    enabled: bool = True
    silence_trigger_minutes: int = 30  # 群沉默多久后考虑主动发言
    min_relation_weight: float = 0.5   # 主动发言需要至少一个高权重成员在线
```

### 3.3 决策记录 (DecisionRecord)

```python
@dataclass
class DecisionRecord:
    event_id: str
    agent_id: str
    timestamp: datetime

    # 各层得分
    graph_score: float           # 社交图谱层得分
    semantic_score: float        # 语义相关度得分
    topic_score: float           # 话题DAG得分
    composite_score: float       # 综合得分

    # 决策结果
    decision: Decision           # REPLY_NOW | CONSIDER | SILENCE
    inner_monologue: Optional[str]  # LLM内心独白（仅CONSIDER时有）
    final_action: Action         # REPLY | REACT | SILENCE

    # 生成内容
    reply_content: Optional[str]
    reasoning: str               # 决策理由（可观测性）
```

---

## 4. 社交关系图谱层

### 4.1 图结构定义

这是整个系统的**核心前置过滤器**，所有决策的第一道关卡。

```
节点类型：
┌─────────────┐    ┌─────────────┐    ┌─────────────┐
│ Person节点  │    │  Agent节点  │    │  Group节点  │
│ id, name    │    │ id, persona │    │ id, name    │
│ join_time   │    │ expertise[] │    │ created_at  │
└─────────────┘    └─────────────┘    └─────────────┘

边类型（有向、带权重、带时间戳）：
─[INVITED, w=0.8, t]──▶      # 邀请入群（强关系起点）
─[MENTIONED, w=0.6, t]──▶    # @提及
─[REPLIED_TO, w=0.4, t]──▶   # 直接回复
─[REACTED, w=0.2, t]──▶      # 表情回应
─[CO_DISCUSSED, w=0.3, t]──▶ # 共同讨论同一话题
─[IGNORED, w=-0.1, t]──▶     # 明确无视（负向信号）
```

### 4.2 权重计算公式

$$W_{ij}(t) = \left(\sum_{k} \alpha_k \cdot s_k(i \to j)\right) \cdot e^{-\lambda(t - t_{last})}$$

其中各信号权重 $$\alpha_k$$：

| 事件类型 | 权重 $$\alpha_k$$ | 触发条件 |
|---------|-----------------|---------|
| 邀请入群 | 0.80 | 一次性，永久保留底座 |
| @提及   | 0.60 | 每次@累加，上限 3.0 |
| 直接回复 | 0.40 | 每次回复累加 |
| 话题共现 | 0.30 | 同一话题发言3次以上 |
| 表情回应 | 0.20 | 轻量互动 |
| 明确无视 | -0.10 | Agent发言后对方未回应 |

时间衰减系数 $$\lambda$$：
- 临时活动群：$$\lambda = 0.1$$（每天衰减 10%）
- 长期工作群：$$\lambda = 0.01$$（每天衰减 1%）

### 4.3 参与度得分计算

当消息发送者为 $$i$$，Agent 为 $$j$$，计算**参与度得分** $$P$$：

$$P_{graph}(i \to j) = \sigma\left(\frac{W_{ij}(t)}{\sum_{k \in \text{members}} W_{kj}(t)} \cdot \gamma\right)$$

其中 $$\gamma$$ 为放大系数（默认 5.0），$$\sigma$$ 为 Sigmoid 函数。

### 4.4 图谱实现

```python
class SocialGraph:
    def __init__(self, group_id: str):
        self.G = nx.DiGraph()
        self.decay_lambda = 0.05

    def add_event(self, from_id: str, to_id: str,
                  event_type: str, timestamp: datetime):
        """记录一次互动事件，更新边权重"""
        weight_delta = EVENT_WEIGHTS[event_type]

        if self.G.has_edge(from_id, to_id):
            # 先对现有权重做时间衰减
            edge = self.G[from_id][to_id]
            elapsed = (timestamp - edge['last_update']).total_seconds() / 86400
            edge['weight'] *= math.exp(-self.decay_lambda * elapsed)
            # 再叠加新事件权重
            edge['weight'] = min(edge['weight'] + weight_delta, MAX_WEIGHT)
            edge['last_update'] = timestamp
            edge['event_count'] += 1
        else:
            self.G.add_edge(from_id, to_id,
                            weight=max(weight_delta, 0),
                            last_update=timestamp,
                            event_count=1,
                            edge_type=event_type)

    def get_relation_score(self, from_id: str, to_id: str) -> float:
        """查询 from → to 的关系强度，O(1)"""
        if not self.G.has_edge(from_id, to_id):
            return 0.0
        w = self.G[from_id][to_id]['weight']
        total = sum(d['weight'] for _, _, d in self.G.in_edges(to_id, data=True))
        if total == 0:
            return 0.0
        score = (w / total) * 5.0  # 放大系数
        return 1.0 / (1.0 + math.exp(-score))  # Sigmoid

    def get_group_engagement(self, agent_id: str,
                             active_senders: List[str]) -> float:
        """计算群整体对Agent的参与需求（用于主动发言判断）"""
        if not active_senders:
            return 0.0
        scores = [self.get_relation_score(s, agent_id) for s in active_senders]
        return sum(scores) / len(scores)
```

---

## 5. 多层记忆系统

参考 Tulving 认知记忆模型，设计四层记忆，各司其职：

```
┌─────────────────────────────────────────────────────────────┐
│  L1: 感觉记忆 (Sensory Buffer)  TTL: 60秒                    │
│  最近 N 条消息的原始内容，用于上下文窗口填充                    │
│  实现: 环形队列 (deque, maxlen=20)                           │
├─────────────────────────────────────────────────────────────┤
│  L2: 工作记忆 (Working Memory)  TTL: 当前会话                 │
│  当前话题的摘要、未完成的讨论线索、Agent当前状态               │
│  实现: 结构化字典 + 定期LLM压缩                               │
├─────────────────────────────────────────────────────────────┤
│  L3: 情节记忆 (Episodic Memory)  TTL: 永久                   │
│  "我跟谁发生过什么事"的具体情节，带时间戳                      │
│  实现: 情节图 (Episode Graph) + 向量索引                      │
├─────────────────────────────────────────────────────────────┤
│  L4: 语义记忆 (Semantic Memory)  TTL: 永久                   │
│  从情节中提炼的抽象知识："Alice 是后端工程师"                   │
│  实现: 时序知识图谱 (TKG) + 属性图                            │
└─────────────────────────────────────────────────────────────┘

       ↑ 信息流向：L1 → L2 → L3 → L4（逐层提炼、压缩）
```

### 5.1 L1 感觉记忆

```python
class SensoryBuffer:
    def __init__(self, maxlen: int = 20):
        self.buffer = deque(maxlen=maxlen)

    def push(self, event: ChatEvent):
        self.buffer.append(event)

    def get_context_window(self, n: int = 10) -> List[ChatEvent]:
        """获取最近n条消息，用于填充LLM上下文"""
        return list(self.buffer)[-n:]

    def format_for_prompt(self) -> str:
        """格式化为LLM可读的对话历史"""
        lines = []
        for e in self.buffer:
            lines.append(f"[{e.timestamp:%H:%M}] {e.sender_id}: {e.content}")
        return "\n".join(lines)
```

### 5.2 L2 工作记忆

```python
class WorkingMemory:
    def __init__(self):
        self.current_topic_summary: str = ""
        self.open_threads: List[OpenThread] = []  # 未完成的讨论线索
        self.agent_last_spoke: Optional[datetime] = None
        self.pending_reply_to: Optional[str] = None  # 待回复的消息ID
        self.context_token_count: int = 0

    def compress_if_needed(self, llm_client, max_tokens: int = 2000):
        """当工作记忆超过token限制时，调用LLM压缩"""
        if self.context_token_count > max_tokens:
            compressed = llm_client.summarize(self.current_topic_summary)
            self.current_topic_summary = compressed
            self.context_token_count = estimate_tokens(compressed)
```

### 5.3 L3 情节记忆

```python
@dataclass
class Episode:
    episode_id: str
    timestamp: datetime
    participants: List[str]
    topic_label: str
    event_type: str          # "提问/回答/争论/协作/被忽视"
    content_summary: str
    outcome: str             # "正向/负向/中性"
    importance: float        # 0-1，重要性评分
    embedding: np.ndarray    # 语义向量，用于相似检索

class EpisodicMemory:
    def __init__(self, vector_store):
        self.episodes: Dict[str, Episode] = {}
        self.vector_store = vector_store  # Qdrant / ChromaDB

    def store(self, episode: Episode):
        self.episodes[episode.episode_id] = episode
        self.vector_store.upsert(episode.episode_id, episode.embedding,
                                 metadata={"participant": episode.participants,
                                           "outcome": episode.outcome})

    def retrieve_by_person(self, person_id: str,
                           limit: int = 5) -> List[Episode]:
        """检索与某人相关的历史情节"""
        return sorted(
            [e for e in self.episodes.values() if person_id in e.participants],
            key=lambda e: (e.importance, e.timestamp), reverse=True
        )[:limit]

    def retrieve_by_semantic(self, query_embedding: np.ndarray,
                             limit: int = 3) -> List[Episode]:
        """语义检索相似情节"""
        results = self.vector_store.search(query_embedding, limit=limit)
        return [self.episodes[r.id] for r in results]
```

### 5.4 L4 时序知识图谱 (TKG)

```python
# 三元组 → 四元组（加时间维度）
# (Alice, is_expert_in, 数据库, since=2024-01-01)
# (Alice, works_at, 字节跳动, valid=2023-2025)
# (Alice, prefers, 简洁回答, confidence=0.85)

class TemporalKnowledgeGraph:
    def __init__(self):
        # 使用 NetworkX 属性图，或对接 Neo4j
        self.G = nx.MultiDiGraph()

    def add_fact(self, subject: str, predicate: str, obj: str,
                 timestamp: datetime, confidence: float = 1.0,
                 source_episode_id: str = None):
        """添加一条带时间戳的知识三元组"""
        self.G.add_edge(subject, obj,
                        predicate=predicate,
                        timestamp=timestamp,
                        confidence=confidence,
                        source=source_episode_id)

    def get_person_profile(self, person_id: str) -> Dict:
        """获取某人的知识画像（用于决策时的上下文）"""
        profile = {"expertise": [], "preferences": [], "role": None}
        for _, obj, data in self.G.out_edges(person_id, data=True):
            if data['predicate'] == 'is_expert_in':
                profile['expertise'].append(obj)
            elif data['predicate'] == 'prefers':
                profile['preferences'].append(obj)
            elif data['predicate'] == 'has_role':
                profile['role'] = obj
        return profile

    def extract_from_episode(self, episode: Episode, llm_client):
        """从情节中自动提炼知识三元组（L3→L4 的提炼过程）"""
        triples = llm_client.extract_triples(episode.content_summary)
        for s, p, o in triples:
            self.add_fact(s, p, o, episode.timestamp,
                          source_episode_id=episode.episode_id)
```

---

## 6. 单 Agent 内部架构

每个 Agent 是一个独立的状态机，处理流程分为三层：

```
┌─────────────────────────────────────────────────────────────────┐
│                        感知层 (Perception)                       │
│                                                                 │
│  事件接收 → 信号提取 → 三路评分 → 综合得分 → 阈值判断             │
│                                                                 │
│  ① 图谱得分  = social_graph.get_relation_score(sender, self)    │
│  ② 语义得分  = cosine(msg_embedding, self.expertise_embedding)  │
│  ③ 话题得分  = topic_dag.get_relevance(current_topic, self)     │
│                                                                 │
│  综合得分 P = 0.45×图谱 + 0.35×语义 + 0.20×话题                 │
│                                                                 │
│  被@时：P 强制 = max(P, 0.85)（@是强信号，绕过常规阈值）          │
└──────────────────────────────┬──────────────────────────────────┘
                               │
                  ┌────────────┼────────────┐
                  │            │            │
              P > 0.75    0.40<P≤0.75   P ≤ 0.40
                  │            │            │
                  ▼            ▼            ▼
            REPLY_NOW     CONSIDER       SILENCE
                  │            │            │
                  │     ┌──────▼──────┐    │
                  │     │  决策层      │    │
                  │     │  Decision   │    │
                  │     │             │    │
                  │     │ 内心独白    │    │
                  │     │ (LLM调用)   │    │
                  │     │             │    │
                  │     │ 检索记忆    │    │
                  │     │ 情节+知识   │    │
                  │     └──────┬──────┘    │
                  │            │           │
                  └────────────┘           │
                               │           │
                        ┌──────▼──────┐   │
                        │   生成层    │   │
                        │  Generation │   │
                        │             │   │
                        │ 风格控制    │   │
                        │ 长度控制    │   │
                        │ 防重复检查  │   │
                        └──────┬──────┘   │
                               │           │
                               ▼           ▼
                        提交协调器      更新图谱
```

### 6.1 内心独白 Prompt 设计

```
SYSTEM:
你是 {agent.name}，{agent.persona}。
你正在一个群聊中，需要判断是否要回复这条消息。

你的专长领域：{agent.expertise}

USER:
=== 当前群聊上下文（最近10条）===
{sensory_buffer.format_for_prompt()}

=== 当前话题 ===
{working_memory.current_topic_summary}

=== 发送者画像 ===
姓名：{sender_profile.name}
与你的关系强度：{graph_score:.2f}
你们的历史互动：
{episodic_memory.format_episodes(sender_id, limit=3)}

=== 新消息 ===
[{event.timestamp:%H:%M}] {sender_name}: {event.content}

=== 你的内心独白 ===
请用第一人称思考：
1. 这条消息跟我有关吗？为什么？
2. 我现在回复合适吗？（时机、话题、关系）
3. 如果回复，我想说什么？
4. 如果不回复，理由是什么？

最后给出决策：
ACTION: REPLY | REACT | SILENCE
REASON: （一句话理由）
CONTENT: （如果REPLY，给出回复内容）
```

### 6.2 完整 Agent 处理流程

```python
class GroupChatAgent:
    def __init__(self, profile: AgentProfile, group_id: str):
        self.profile = profile
        self.group_id = group_id

        # 记忆系统
        self.sensory_buffer = SensoryBuffer(maxlen=20)
        self.working_memory = WorkingMemory()
        self.episodic_memory = EpisodicMemory(vector_store)
        self.semantic_memory = TemporalKnowledgeGraph()

        # 状态
        self.last_reply_time: Optional[datetime] = None
        self.reply_count_window: deque = deque(maxlen=10)  # 防刷屏

    async def on_event(self, event: ChatEvent,
                       social_graph: SocialGraph,
                       topic_dag: TopicDAG) -> Optional[AgentResponse]:
        """主处理入口，异步非阻塞"""

        # === 第一层：感知层（无LLM，纯计算）===

        # 1. 更新感觉记忆
        self.sensory_buffer.push(event)

        # 2. 计算三路得分
        graph_score = social_graph.get_relation_score(
            event.sender_id, self.profile.agent_id)
        semantic_score = self._compute_semantic_score(event)
        topic_score = topic_dag.get_agent_relevance(
            event.current_topic_node_id, self.profile.agent_id)

        # 3. 综合得分
        composite = (0.45 * graph_score +
                     0.35 * semantic_score +
                     0.20 * topic_score)

        # 4. @强制触发
        if self.profile.agent_id in event.mentioned_ids:
            composite = max(composite, 0.85)

        # 5. 阈值判断
        thresholds = self.profile.thresholds
        if composite <= thresholds.silence:
            self._update_graph_on_silence(event, social_graph)
            return None  # 直接沉默，零LLM成本

        if composite > thresholds.reply_now:
            decision_mode = "FAST"   # 快速回复，简化推理
        else:
            decision_mode = "DEEP"   # 深度推理，完整内心独白

        # === 第二层：决策层（有LLM调用）===

        # 防刷屏检查
        if self._is_rate_limited():
            return None

        # 检索相关记忆
        relevant_episodes = self.episodic_memory.retrieve_by_person(
            event.sender_id, limit=3)
        sender_profile = self.semantic_memory.get_person_profile(
            event.sender_id)

        # 内心独白
        monologue_result = await self._inner_monologue(
            event, graph_score, relevant_episodes,
            sender_profile, decision_mode)

        if monologue_result.action == "SILENCE":
            return None

        # === 第三层：生成层 ===
        response = await self._generate_response(
            event, monologue_result, decision_mode)

        # === 事后更新 ===
        self._update_memories(event, response, social_graph)

        return response

    def _is_rate_limited(self) -> bool:
        """防刷屏：60秒内不超过3条"""
        now = datetime.now()
        self.reply_count_window.append(now)
        recent = [t for t in self.reply_count_window
                  if (now - t).seconds < 60]
        return len(recent) > 3

    def _update_memories(self, event: ChatEvent,
                         response: AgentResponse,
                         social_graph: SocialGraph):
        """回复后更新所有记忆层和图谱"""
        # 更新社交图谱
        social_graph.add_event(
            self.profile.agent_id, event.sender_id,
            "REPLIED_TO", datetime.now())

        # 创建情节记忆
        episode = Episode(
            episode_id=str(uuid4()),
            timestamp=datetime.now(),
            participants=[event.sender_id, self.profile.agent_id],
            topic_label=self.working_memory.current_topic_summary[:50],
            event_type="主动回复",
            content_summary=f"{event.sender_id}说：{event.content[:100]}，"
                            f"我回复：{response.content[:100]}",
            outcome="positive",
            importance=min(response.composite_score + 0.1, 1.0),
            embedding=self._embed(event.content + response.content)
        )
        self.episodic_memory.store(episode)

        # 异步提炼语义记忆（不阻塞主流程）
        asyncio.create_task(
            self.semantic_memory.extract_from_episode(episode, self.llm_client)
        )
```

---

## 7. 多 Agent 协调机制

### 7.1 发言权竞争问题

当一条消息触发了多个 Agent 的参与意愿时，需要避免：
- 多个 Agent 同时回复同一条消息（刷屏）
- 多个 Agent 说了几乎一样的话（冗余）
- Agent 之间形成无意义的互相回复循环

### 7.2 协调器设计

```python
class GroupCoordinator:
    def __init__(self, group_id: str):
        self.group_id = group_id
        self.pending_responses: asyncio.Queue = asyncio.Queue()
        self.recent_reply_agents: deque = deque(maxlen=5)  # 最近发言的Agent
        self.lock = asyncio.Lock()

    async def submit(self, agent_id: str, response: AgentResponse,
                     priority: float):
        """Agent提交发言申请"""
        await self.pending_responses.put(
            PendingResponse(agent_id, response, priority, datetime.now()))

    async def arbitrate(self):
        """仲裁循环，决定谁能发言"""
        while True:
            # 收集200ms内的所有申请（批量仲裁）
            await asyncio.sleep(0.2)
            batch = []
            while not self.pending_responses.empty():
                batch.append(await self.pending_responses.get())

            if not batch:
                continue

            async with self.lock:
                winners = self._select_winners(batch)
                for winner in winners:
                    await self._publish(winner)

    def _select_winners(self,
                        batch: List[PendingResponse]) -> List[PendingResponse]:
        """从竞争者中选出允许发言的Agent"""
        if not batch:
            return []

        # 规则1：同一条消息最多2个Agent回复
        by_trigger = defaultdict(list)
        for r in batch:
            by_trigger[r.response.trigger_event_id].append(r)

        winners = []
        for trigger_id, candidates in by_trigger.items():
            # 按优先级排序（综合得分 + 随机扰动，避免总是同一个Agent赢）
            candidates.sort(
                key=lambda x: x.priority + random.uniform(0, 0.1),
                reverse=True)
            # 最多取2个，且不能是同一个Agent连续发言超过3次
            selected = []
            for c in candidates:
                if len(selected) >= 2:
                    break
                if self.recent_reply_agents.count(c.agent_id) >= 3:
                    continue  # 该Agent最近说话太多，跳过
                # 相似度去重：如果已选的回复与当前回复语义相似，跳过
                if not self._is_duplicate(c, selected):
                    selected.append(c)
            winners.extend(selected)

        return winners

    def _is_duplicate(self, candidate: PendingResponse,
                      selected: List[PendingResponse]) -> bool:
        """检查是否与已选回复语义重复"""
        for s in selected:
            similarity = cosine_similarity(
                candidate.response.embedding,
                s.response.embedding)
            if similarity > 0.85:
                return True
        return False
```

### 7.3 Agent 间对话防循环

```python
class LoopDetector:
    """检测并打破 Agent 之间的对话循环"""

    def __init__(self, window: int = 10):
        self.recent_messages = deque(maxlen=window)

    def check_and_break(self, event: ChatEvent) -> bool:
        """
        返回 True 表示检测到循环，该 Agent 应该沉默
        循环判定：最近10条消息中，Agent之间的互相回复超过6条
        """
        self.recent_messages.append(event)
        agent_to_agent = sum(
            1 for e in self.recent_messages
            if e.sender_type == SenderType.AGENT
            and e.reply_to_id is not None
            and self._get_sender_type(e.reply_to_id) == SenderType.AGENT
        )
        return agent_to_agent >= 6
```

---

## 8. 群聊事件总线

### 8.1 事件类型定义

```python
class EventType(Enum):
    MSG          = "msg"           # 普通消息
    JOIN         = "join"          # 成员入群
    LEAVE        = "leave"         # 成员离群
    MENTION      = "mention"       # @提及
    REPLY        = "reply"         # 引用回复
    REACTION     = "reaction"      # 表情回应
    TOPIC_SHIFT  = "topic_shift"   # 话题转移（系统检测）
    SILENCE      = "silence"       # 群沉默超过N分钟（系统生成）
    MEDIA        = "media"         # 图片/文件/语音
```

### 8.2 事件总线实现

```python
class GroupEventBus:
    def __init__(self, group_id: str):
        self.group_id = group_id
        self.subscribers: Dict[str, GroupChatAgent] = {}  # agent_id → agent
        self.social_graph = SocialGraph(group_id)
        self.topic_dag = TopicDAG()
        self.topic_detector = TopicShiftDetector()
        self.loop_detector = LoopDetector()
        self.coordinator = GroupCoordinator(group_id)
        self.message_log: List[ChatEvent] = []

    def subscribe(self, agent: GroupChatAgent):
        self.subscribers[agent.profile.agent_id] = agent

    async def publish(self, raw_message: dict):
        """接收原始消息，规范化后广播给所有Agent"""

        # 1. 规范化
        event = self._normalize(raw_message)

        # 2. 特殊事件处理
        if event.event_type == EventType.JOIN:
            self._handle_join(event)
            return

        # 3. 话题检测（检查是否发生话题转移）
        topic_shift = self.topic_detector.detect(event, self.message_log)
        if topic_shift:
            shift_event = self._create_topic_shift_event(topic_shift)
            await self._broadcast(shift_event)

        # 4. 注入运行时信息
        event = self._enrich_event(event)

        # 5. 循环检测
        if self.loop_detector.check_and_break(event):
            # 检测到Agent间循环，注入打断事件
            await self._inject_loop_break()
            return

        # 6. 广播给所有Agent（并发）
        await self._broadcast(event)

        # 7. 记录消息日志
        self.message_log.append(event)

        # 8. 更新社交图谱（发送者的行为）
        self._update_social_graph(event)

    async def _broadcast(self, event: ChatEvent):
        """并发广播，所有Agent同时处理"""
        tasks = []
        for agent_id, agent in self.subscribers.items():
            task = asyncio.create_task(
                self._process_agent_response(agent, event))
            tasks.append(task)
        await asyncio.gather(*tasks, return_exceptions=True)

    async def _process_agent_response(self, agent: GroupChatAgent,
                                      event: ChatEvent):
        """处理单个Agent的响应，提交给协调器"""
        try:
            response = await asyncio.wait_for(
                agent.on_event(event, self.social_graph, self.topic_dag),
                timeout=10.0  # 10秒超时
            )
            if response:
                priority = response.composite_score
                await self.coordinator.submit(agent.profile.agent_id,
                                             response, priority)
        except asyncio.TimeoutError:
            logger.warning(f"Agent {agent.profile.agent_id} 处理超时")
        except Exception as e:
            logger.error(f"Agent {agent.profile.agent_id} 处理异常: {e}")

    def _handle_join(self, event: ChatEvent):
        """处理成员入群事件：更新社交图谱"""
        inviter_id = event.metadata.get("inviter_id")
        if inviter_id:
            # 邀请关系：邀请者 → 被邀请者，权重最高
            self.social_graph.add_event(
                inviter_id, event.sender_id,
                "INVITED", event.timestamp)
            # 反向也建立初始关系
            self.social_graph.add_event(
                event.sender_id, inviter_id,
                "INVITED_BY", event.timestamp)
```

---

## 9. 话题追踪器

### 9.1 话题 DAG 结构

```
根节点（群聊）
├── 技术讨论
│   ├── 后端架构
│   │   ├── 数据库选型      ← Agent_A 专长 (relevance=0.9)
│   │   │   ├── MySQL vs PG
│   │   │   └── 索引优化
│   │   └── 缓存策略        ← Agent_A 了解 (relevance=0.6)
│   └── 前端框架            ← Agent_A 不擅长 (relevance=0.2)
├── 产品讨论
│   ├── 需求分析            ← Agent_B 专长 (relevance=0.85)
│   └── 用户反馈
└── 闲聊                    ← 所有Agent低参与 (relevance=0.1)
    ├── 周末计划
    └── 吃什么
```

### 9.2 话题追踪实现

```python
class TopicDAG:
    def __init__(self):
        self.G = nx.DiGraph()
        self.current_topic_id: Optional[str] = None
        self._init_default_topics()

    def get_agent_relevance(self, topic_id: str, agent_id: str) -> float:
        """计算Agent对当前话题的相关度（考虑层级继承）"""
        if topic_id not in self.G:
            return 0.1  # 未知话题，默认低相关

        node = self.G.nodes[topic_id]
        # 直接相关度
        direct = node.get(f"relevance_{agent_id}", None)
        if direct is not None:
            return direct

        # 继承父节点相关度（衰减50%）
        parents = list(self.G.predecessors(topic_id))
        if parents:
            parent_relevance = self.get_agent_relevance(parents[0], agent_id)
            return parent_relevance * 0.5

        return 0.1

    def shift_topic(self, new_topic_label: str,
                    embedding: np.ndarray) -> str:
        """话题转移，返回新话题节点ID"""
        # 在现有DAG中查找最相似的节点
        best_match = self._find_similar_node(embedding)

        if best_match and best_match.similarity > 0.8:
            # 已有话题，激活它
            self.current_topic_id = best_match.node_id
        else:
            # 新话题，创建节点并挂载到最相似的父节点下
            new_id = str(uuid4())
            parent_id = best_match.node_id if best_match else "root"
            self.G.add_node(new_id, label=new_topic_label,
                            embedding=embedding, created_at=datetime.now())
            self.G.add_edge(parent_id, new_id)
            self.current_topic_id = new_id

        return self.current_topic_id

class TopicShiftDetector:
    """检测群聊话题是否发生了转移"""

    def __init__(self, window: int = 5, threshold: float = 0.4):
        self.window = window
        self.threshold = threshold

    def detect(self, event: ChatEvent,
               history: List[ChatEvent]) -> Optional[TopicShift]:
        if len(history) < self.window:
            return None

        # 计算最近N条消息的平均embedding
        recent_embeddings = [e.topic_embedding
                             for e in history[-self.window:]
                             if e.topic_embedding is not None]
        if not recent_embeddings:
            return None

        avg_embedding = np.mean(recent_embeddings, axis=0)
        current_embedding = event.topic_embedding

        # 余弦相似度
        similarity = cosine_similarity(avg_embedding, current_embedding)

        if similarity < self.threshold:
            return TopicShift(
                old_topic=history[-1].current_topic_node_id,
                new_topic_embedding=current_embedding,
                trigger_message=event.event_id,
                confidence=1.0 - similarity
            )
        return None
```

---

## 10. Agent 入群与初始化流程

```
触发条件：用户A 把 Agent 拉进群

Step 1: 事件总线接收 JOIN 事件
        ↓
Step 2: 社交图谱初始化
        - 创建 Agent 节点
        - 建立 A→Agent 边 (INVITED, w=0.8)
        - 建立 Agent→A 边 (INVITED_BY, w=0.5)
        - 扫描群历史消息，为已有成员建立初始低权重边
        ↓
Step 3: 记忆系统初始化
        - 加载群历史消息到感觉记忆（最近20条）
        - 从历史消息中提炼工作记忆（当前话题摘要）
        - 检查是否有与群成员的历史情节（跨群记忆）
        ↓
Step 4: 话题DAG同步
        - 分析群历史消息，识别当前活跃话题
        - 在DAG中定位或创建当前话题节点
        ↓
Step 5: Agent 发送入群问候（可选）
        - 仅当邀请者关系权重 > 0.5 时发送
        - 问候内容基于当前话题和邀请者画像生成
        - 示例："@Alice 谢谢邀请！看到大家在聊数据库选型，
                 这个我比较熟悉，有需要可以一起讨论～"
        ↓
Step 6: 进入正常监听状态
```

---

## 11. 完整消息处理时序

```
用户Alice          事件总线           Agent_A           Agent_B          协调器
    │                  │                 │                 │               │
    │──发送消息"数据库──▶│                 │                 │               │
    │  索引怎么优化？"   │                 │                 │               │
    │                  │──规范化事件──────▶│                 │               │
    │                  │──规范化事件───────────────────────▶│               │
    │                  │                 │                 │               │
    │                  │          [感知层：无LLM]    [感知层：无LLM]         │
    │                  │          图谱得分=0.82      图谱得分=0.31           │
    │                  │          语义得分=0.91      语义得分=0.45           │
    │                  │          话题得分=0.88      话题得分=0.20           │
    │                  │          综合P=0.87         综合P=0.33             │
    │                  │                 │                 │               │
    │                  │          P>0.75:REPLY_NOW   P<0.40:SILENCE        │
    │                  │                 │                 │               │
    │                  │          [决策层：LLM调用]   直接返回None           │
    │                  │          检索Alice的情节     │               │
    │                  │          内心独白推理         │               │
    │                  │          生成回复内容         │               │
    │                  │                 │                 │               │
    │                  │          ──提交发言申请──────────────────────────▶│
    │                  │                 │                 │               │
    │                  │                 │                 │    [仲裁]      │
    │                  │                 │                 │  检查防刷屏    │
    │                  │                 │                 │  检查重复性    │
    │                  │                 │                 │               │
    │◀─────────────────────────────────────────────────────────发布回复────│
    │                  │                 │                 │               │
    │                  │          [事后更新]             │               │
    │                  │          更新社交图谱            │               │
    │                  │          写入情节记忆            │               │
    │                  │          异步提炼语义记忆         │               │
```

---

## 12. 工程实现细节

### 12.1 成本控制策略

```
LLM 调用成本分析：

场景                    | 调用次数/消息 | 估算成本
─────────────────────────────────────────────────
P ≤ 0.40 (直接沉默)     |     0        |  $0
0.40 < P ≤ 0.75 (推理)  |     1-2      |  ~$0.003
P > 0.75 (快速回复)      |     1        |  ~$0.001
情节→语义提炼 (异步)     |     0.1      |  ~$0.0005

优化目标：让 70%+ 的消息在第一层被过滤
预期效果：平均每条消息的 LLM 调用成本 < $0.001
```

### 12.2 并发安全

```python
# 社交图谱的并发写保护
class ThreadSafeSocialGraph(SocialGraph):
    def __init__(self, group_id: str):
        super().__init__(group_id)
        self._lock = asyncio.Lock()

    async def add_event_async(self, from_id, to_id, event_type, timestamp):
        async with self._lock:
            self.add_event(from_id, to_id, event_type, timestamp)

# 协调器的原子性发言窗口
class AtomicReplyWindow:
    """保证同一条消息的回复在时间窗口内原子性处理"""
    def __init__(self, window_ms: int = 200):
        self.window_ms = window_ms
        self._pending: Dict[str, List] = defaultdict(list)
        self._timers: Dict[str, asyncio.TimerHandle] = {}
```

### 12.3 持久化策略

```
数据                  | 存储介质          | 刷新频率
─────────────────────────────────────────────────────
社交图谱权重           | Redis (热) + PG   | 实时写Redis，每5分钟刷PG
感觉记忆 (L1)         | 内存              | 不持久化
工作记忆 (L2)         | Redis             | 会话结束时持久化
情节记忆 (L3)         | PostgreSQL + Qdrant| 实时写入
语义记忆 TKG (L4)     | Neo4j / PG        | 异步批量写入
消息日志              | PostgreSQL        | 实时写入
决策记录              | PostgreSQL        | 实时写入（可观测性）
```

### 12.4 降级策略

```python
class DegradationPolicy:
    """当系统压力大时，自动降级"""

    @staticmethod
    def get_mode(system_load: float) -> str:
        if system_load < 0.6:
            return "FULL"      # 完整三层过滤 + 深度推理
        elif system_load < 0.8:
            return "REDUCED"   # 跳过语义得分，只用图谱+话题
        else:
            return "MINIMAL"   # 只响应@提及，其他全部沉默
```

---

## 13. 技术选型建议

| 组件 | 推荐选型 | 备选 | 说明 |
|------|---------|------|------|
| **社交图谱** | NetworkX (小规模) / Neo4j (大规模) | DGL | 小于1000人用NetworkX即可 |
| **向量索引** | Qdrant | ChromaDB / Weaviate | Qdrant 性能最好，支持过滤 |
| **时序知识图谱** | Graphiti / Neo4j | 自研 TKG | Graphiti 是专为Agent设计的TKG |
| **工作记忆缓存** | Redis | 内存字典 | 多进程部署时必须用Redis |
| **消息持久化** | PostgreSQL | SQLite (开发) | 生产必须PG |
| **LLM** | Claude 3.5 Sonnet | GPT-4o | 内心独白推理质量最好 |
| **Embedding** | text-embedding-3-small | BGE-M3 (本地) | 本地部署用BGE-M3 |
| **异步框架** | asyncio + FastAPI | — | Python 原生异步即可 |
| **消息队列** | asyncio.Queue (单机) / Redis Streams (分布式) | Kafka | 根据规模选择 |
| **可观测性** | LangSmith / 自研决策日志 | — | 必须有，方便调试 |

---

## 附录：系统关键指标

| 指标 | 目标值 | 说明 |
|------|--------|------|
| 第一层过滤率 | > 70% | 70%的消息不触发LLM |
| 平均响应延迟 | < 3s | 从消息到达到回复发出 |
| Agent刷屏率 | < 5% | 单Agent在群中的发言占比 |
| 决策准确率 | > 85% | 人工评估参与/沉默决策是否合理 |
| 记忆检索延迟 | < 100ms | 情节记忆向量检索 |
| 图谱查询延迟 | < 5ms | 社交图谱权重查询 |