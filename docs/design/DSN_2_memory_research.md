## 2. 外置 Memory 调研

### 2.1 业界主流方案

#### 2.1.1 Mem0 (mem0ai/mem0) ⭐ 51.7k Stars

- **定位**：Universal Memory Layer for AI Agents
- **核心能力**：
  - 多级别记忆：User / Session / Agent 三层记忆
  - 自动提取和组织记忆（基于 LLM 做 fact extraction）
  - 支持 add / search / get / delete 操作
  - Vector Store 后端可选（Qdrant、Chroma、Pinecone…）
- **架构**：LLM 驱动的记忆提取 + 向量检索 + Graph 增强
- **适用性**：Python SDK 为主，无 Go SDK，但有 REST API 可调用
- **参考价值**：记忆分层模型（User/Session/Agent）可直接借鉴

#### 2.1.2 Letta (letta-ai/letta, 原 MemGPT) ⭐ 21.8k Stars

- **定位**：Build AI with advanced memory that can learn and self-improve
- **核心能力**：
  - Memory Blocks：将记忆组织为结构化的 Block（如 "human", "persona"）
  - Self-Editing Memory：Agent 可自主编辑自己的记忆
  - Stateful Agents：Agent 保持跨会话状态
  - 内置 Tools：`web_search`, `fetch_webpage` 等
- **架构**：基于 "Virtual Context Management" 概念，模拟操作系统的内存管理
- **适用性**：Python 实现，有 REST API
- **参考价值**：Memory Block 概念和 Agent 自编辑记忆能力

#### 2.1.3 CAMEL-AI (camel-ai/camel) ⭐ 16.6k Stars

- **定位**：First LLM Multi-Agent Framework
- **核心能力**：
  - Agent Societies：多 Agent 社会模拟
  - Role Playing：Agent 间角色扮演交互
  - Workforce：多 Agent 协作完成任务
  - Memory & Storage：Agent 记忆管理和持久化
- **适用性**：Python 实现
- **参考价值**：Agent Societies 和 Workforce 的组织模式

#### 2.1.4 Microsoft AutoGen ⭐ 56.6k Stars

- **定位**：Multi-Agent AI Application Framework
- **核心能力**：
  - AgentChat API：快速构建多 Agent 对话
  - Event-driven Runtime：事件驱动的 Agent 运行时
  - Multi-Agent Orchestration：Agent 编排
- **参考价值**：事件驱动的运行时设计和 Agent 编排模式

### 2.2 Corpit Memory 设计决策

综合以上调研，Corpit 采用 **自研轻量级 Memory 系统**，原因：

| 考量 | 决策 |
|------|------|
| 语言 | Go 原生实现，避免跨语言 RPC 开销 |
| 存储 | SQLite 为核心存储，满足可观测+可归类+有日志要求 |
| 向量检索 | 可选集成，初期用 SQLite FTS5 全文检索替代 |
| 记忆层级 | 三层：Agent Memory / Room Memory / Corp Memory |
| 记忆操作 | Agent 可通过 Tool 自主读写自己的记忆 |

**记忆分层模型**：

```
Corp Memory (公司级 — 全局共享知识)
    │
    ├── Department Memory (部门级 — 部门内共享)
    │
    ├── Room Memory (聊天室级 — 任务上下文)
    │
    └── Agent Memory (个人级)
            ├── Profile (角色、技能、性格)
            ├── Working Memory (当前任务上下文)
            ├── Long-term Memory (历史经验、学到的知识)
            └── Episodic Memory (关键事件记录)
```

---
