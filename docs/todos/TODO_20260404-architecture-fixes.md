# Corpit TODO — 2026-04-04 — Architecture Fixes（架构修复）

> **来源**：2026-04-04 架构审查（DESIGN.md vs 代码实现对比）
> **目标**：修复设计与实现之间的偏差，消除并发安全隐患，补全缺失特性

---

## Kanban 看板

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: Agent Status 并发安全]@{ priority: Very High }
    task_p1_2[P1-2: bootAgent 注入 Colleagues 到 System Prompt]@{ priority: High }
    task_p1_3[P1-3: TopicTracker 传入 AI Provider]@{ priority: High }
    task_p2_4[P2-4: Memory Tools 去重（MCP bridge 存在时跳过内置 memTools）]
    task_p2_5[P2-5: 补全 IGNORED 社交边检测逻辑]
    task_p2_6[P2-6: 补全 INVITED_BY 反向边]
    task_p3_7[P3-7: L3→L4 情节→语义记忆蠃馏管线]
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

2026-04-04 对 Corpit 进行了一次 DESIGN.md 与代码实现的系统性对比审查。审查发现 7 处偏差，按风险从高到低排列：并发数据竞争（P0）、System Prompt 层缺失（P1）、Provider 注入遗漏（P1）、工具重复注册（P2）、社交图谱负反馈缺失（P2）、反向边缺失（P2）、L3→L4 记忆蒸馏管线缺失（P3）。

**涉及模块概览**：

| 模块 | 涉及文件 | 问题数 |
|------|----------|--------|
| agent | `runtime.go`, `agent_test.go` | 1 |
| engine | `engine.go`, `auto_chat_scheduler.go`, `auto_chat_scheduler_test.go`, `chatroom.go` | 5 |
| memory | `distill.go`(新), `distill_test.go`(新) | 1 |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标文件是否存在及关键词
find internal/agent internal/engine internal/memory -name "*.go" | xargs grep -l "Status\|SetStatus\|GetStatus" | grep -v vendor

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/agent/runtime.go internal/engine/engine.go internal/engine/auto_chat_scheduler.go

# 3. 确认 stub / TODO 标记
grep -rn "stub\|TODO\|FIXME\|HACK\|todo!" internal/agent/ internal/engine/ internal/memory/ | head -30

# 4. 确认测试覆盖
grep -rn "func Test" internal/agent/ internal/engine/ internal/memory/ | wc -l

# 5. 确认并发安全相关标记
grep -rn "atomic\|sync\.Mutex\|sync\.RWMutex\|go test -race" internal/agent/ internal/engine/ | head -20

# 6. 确认社交图谱边类型定义
grep -rn "IGNORED\|INVITED_BY\|INVITED\|EdgeWeight" internal/engine/ internal/social/ | head -20
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时错误、data race、并发安全隐患，或阻塞核心产出。

### [x] P0-1: Agent Status 并发安全

- **实际现状**（源码核实）：
  - 文件：`internal/agent/runtime.go`（约 N 行）
  - 关键证据：`Status AgentStatus` 为裸字段，在 `Chat()`、`ChatWithDetails()`、`WorkOnTask()`、`SetStatus()` 中直接赋值
  - 并发矛盾：`toolMsgSent` 已使用 `atomic.Int32`，说明并发意识存在，但 Status 遗漏了
- **影响**：`AutoChatScheduler` 在多个 goroutine 中并发调用 `evaluateAgent()`，可能同时操作同一个 Runtime 的 Status，造成 data race。生产环境可能导致状态不一致、panic 或无法预测的调度行为
- **根因**：`Status` 作为公开字符串字段暴露，调用方直接赋值绕过了并发保护
- **目标**：
  1. 将 `Status AgentStatus` 改为私有字段 `status atomic.Value`
  2. 通过 `GetStatus()` / `SetStatus()` 方法统一访问，内部使用 `atomic.Value.Store/Load`
  3. `NewRuntime` 中初始化 `rt.status.Store(StatusIdle)`
  4. 将 `ChatWithDetails()` / `WorkOnTask()` 中所有 `r.Status = X` 替换为 `r.SetStatus(X)`
- **验收标准**：`go test -race ./internal/agent/...` 无 data race 报告；所有现有测试通过

**修改文件**：

**`internal/agent/runtime.go`**:

1. 将 `Status AgentStatus` 改为 `status atomic.Value`：

```go
type Runtime struct {
    Profile  Profile
    status   atomic.Value   // stores AgentStatus
    provider provider.AIProvider
    ...
}
```

2. `NewRuntime` 中初始化：

```go
func NewRuntime(profile Profile, prov provider.AIProvider, memMgr *memory.Manager) *Runtime {
    rt := &Runtime{
        Profile:  profile,
        provider: prov,
        memMgr:   memMgr,
        logger:   slog.With("agent", profile.Name, "agent_id", profile.ID),
        Inbox:    make(chan InboxMessage, 64),
    }
    rt.status.Store(StatusIdle)
    return rt
}
```

3. `GetStatus()` / `SetStatus()` 读写 atomic：

```go
func (r *Runtime) GetStatus() AgentStatus {
    return r.status.Load().(AgentStatus)
}

func (r *Runtime) SetStatus(s AgentStatus) {
    r.status.Store(s)
}
```

4. 将 `ChatWithDetails()` / `WorkOnTask()` 中所有 `r.Status = X` 替换为 `r.SetStatus(X)`：

```go
func (r *Runtime) ChatWithDetails(ctx context.Context, message string, cb StatusCallback) (*ChatResult, error) {
    r.SetStatus(StatusThinking)
    ...
    r.SetStatus(StatusSpeaking)
    ...
    r.SetStatus(StatusIdle)
    ...
}
```

**`internal/agent/agent_test.go`**:

- 将所有 `rt.Status` 直接访问改为 `rt.GetStatus()`
- 将所有 `rt.Status = X` 赋值改为 `rt.SetStatus(X)`

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现（DESIGN.md 定义的 Agent 智能行为某个环节断裂）。

### [x] P1-2: bootAgent 注入 Colleagues 到 System Prompt

- **实际现状**（源码核实）：
  - 已实现部分：`agent/prompt.go` 中 `PromptBuilder.WithColleagues()` 方法已存在
  - 缺失部分：`engine.go#bootAgent()` 从未调用 `.WithColleagues()`，Agent 启动后不知道有哪些同事
  - 关键证据：`builder := agent.NewPromptBuilder(profile).WithCorp(e.corpName, e.corpMission)` 缺少 `.WithColleagues(...)` 调用
- **影响**：DESIGN.md 定义 System Prompt 共 5 层，Layer 2（同事列表）永远为空。Agent 无法感知同事存在，无法发起跨 Agent 协作，群聊场景严重受限
- **目标**：
  1. 在 `bootAgent()` 中，查询当前 corp 所有 agent 记录，构建 `ColleagueInfo` 列表（排除自身）
  2. 确认 `agent.ColleagueInfo` 结构体已定义，若缺少则补充
  3. 在 `WithCorp` 之后、`WithSkills` 之前插入 `.WithColleagues(colleagues)` 调用
- **验收标准**：`go build ./... && go test ./internal/engine/... ./internal/agent/...` 通过；Agent 启动日志中可见同事列表注入

**修改文件**：

**`internal/engine/engine.go`** — `bootAgent()` 方法，在 `WithCorp` 之后插入：

```go
builder := agent.NewPromptBuilder(profile).
    WithCorp(e.corpName, e.corpMission)

// Inject colleagues list into system prompt (Layer 2)
allAgents, err := e.AgentRepo.ListByCorpID(ctx, e.corpID)
if err == nil {
    var colleagues []agent.ColleagueInfo
    for _, a := range allAgents {
        if a.ID == agentRec.ID {
            continue // 排除自身
        }
        colleagues = append(colleagues, agent.ColleagueInfo{
            Name:       a.Name,
            Role:       a.Role,
            Department: a.DeptID,
            Level:      agent.OrgLevel(a.Level),
        })
    }
    builder.WithColleagues(colleagues)
}
```

确认 `agent.ColleagueInfo` 结构体已定义。检查 `prompt.go`，若缺少则补充：

```go
// ColleagueInfo holds basic info about a colleague for prompt injection.
type ColleagueInfo struct {
    Name       string
    Role       string
    Department string
    Level      OrgLevel
}
```

---

### [x] P1-3: TopicTracker 传入 AI Provider

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine.go`（`StartWithCorpID()` 方法）
  - 关键证据：`e.TopicTracker = NewTopicTracker(5, nil, e.TopicSnapshotRepo, e.EventBus)` — `prov` 参数固定为 `nil`
  - 影响：TopicTracker 永远使用纯关键词提取（fallback 路径），无法利用 LLM 生成话题摘要
- **影响**：DESIGN.md 明确描述"每 5 条消息由 LLM 重新提取关键词和摘要"，但实际永远走关键词 fallback。话题提取质量远低于设计预期，影响群聊话题追踪准确性
- **目标**：
  1. 引入 `topicProvider` 方法，从已注册的 provider 中取一个低成本模型用于话题提取
  2. 将 TopicTracker 初始化移到 agent boot 循环之后，选取第一个可用 provider
- **验收标准**：`go build ./... && go test ./internal/engine/...` 通过；TopicTracker 使用非 nil provider 初始化

**修改文件**：

**`internal/engine/engine.go`** — `StartWithCorpID()`:

```go
// 移动到 agent boot 循环之后
// 选取一个可用的 provider 用于 TopicTracker
var topicProv provider.AIProvider
if agents := e.AgentRegistry.List(); len(agents) > 0 {
    topicProv = agents[0].GetProvider()
}
e.TopicTracker = NewTopicTracker(5, topicProv, e.TopicSnapshotRepo, e.EventBus)
```

注意：这意味着 TopicTracker 的初始化需要从当前位置（agent boot 之前）移到 agent boot 之后。需要确保 `AutoChatScheduler` 创建时 TopicTracker 已就绪（当前 AutoChatScheduler 仅在 `StartAutoGroupChat` 时创建，此时 boot 已完成，没问题）。

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（设计文档定义的行为未实现、关键逻辑缺失），影响系统完整性。

### [x] P2-4: Memory Tools 去重（MCP bridge 存在时跳过内置 memTools）

- **实际现状**（源码核实）：
  - 已实现：`bootAgent()` 中无条件加入 `memTools`（`remember, recall, forget, reflect`）
  - 缺失：未判断 MCP bridge 是否存在。当 MCP bridge 可用时，其 `corpit_store_memory, corpit_search_memory, corpit_recall_memory` 与内置 memTools 功能重叠
  - 关键证据：`tools = append(tools, memTools...)` 总是执行，随后 `tools = append(tools, e.mcpBridge.AsProviderTools(...)...)` 再添加 MCP 版本
- **影响**：Agent 拥有两套功能重叠的记忆工具，增加 prompt token 消耗，可能造成 LLM 选择困难。MCP 版本有审计和限流，是超集，应优先使用
- **目标**：
  1. 当 MCP bridge 可用时，跳过内置 memTools
  2. 仅在无 MCP bridge 时 fallback 到内置 memTools
- **验收标准**：`go build ./... && go test ./internal/engine/...` 通过；有 MCP bridge 时 Agent 工具列表不含内置 `remember/recall/forget/reflect`

**修改文件**：

**`internal/engine/engine.go`** — `bootAgent()`:

```go
var tools []provider.ToolDefinition

if e.mcpBridge != nil {
    // MCP tools include memory operations with auditing & rate limiting (superset)
    tools = append(tools, e.mcpBridge.AsProviderTools(agentRec.ID, agentRec.Name, e.corpID)...)
} else {
    // Fallback: use built-in memory tools + legacy tools
    tempRT := agent.NewRuntime(profile, nil, e.MemoryManager)
    memTools := tempRT.CreateMemoryTools()
    tools = append(tools, memTools...)

    if e.ChatRoomManager != nil {
        tools = append(tools, CreateChatRoomTools(agentRec.ID, e.ChatRoomManager, e.AgentRegistry)...)
    }
    if e.TaskManager != nil && e.PermissionManager != nil {
        tools = append(tools, CreateTaskTools(agentRec.ID, e.TaskManager, e.PermissionManager)...)
    }
}
```

---

### [x] P2-5: 补全 IGNORED 社交边检测逻辑

- **实际现状**（源码核实）：
  - 已实现：`EdgeWeights` 中 `IGNORED` 权重已定义
  - 缺失：从未被任何代码触发。社交图谱只会单调增长，缺乏负反馈信号
  - DESIGN.md 定义："Agent 发言后对方未在 5 条内回应 → IGNORED 边 (-0.10)"
- **影响**：社交图谱只有正向边（INVITED、MENTIONED 等），没有负反馈衰减机制。Agent 关系权重只会单调递增，无法反映真实的社交冷漠或疏远，影响群聊话题匹配和协作推荐质量
- **目标**：
  1. 在 `AutoChatScheduler.onMessage()` 中新增 `detectIgnored()` 调用
  2. 实现 `detectIgnored` 方法：检查最近 5 条消息中是否有 Agent 发言但发送者未回应的情况
  3. 新增单元测试覆盖基本场景和反向场景
- **验收标准**：`go test -v ./internal/engine/ -run TestDetectIgnored` 通过

**修改文件**：

**`internal/engine/auto_chat_scheduler.go`** — 在 `onMessage()` 的社交图谱更新部分新增：

```go
// Detect IGNORED: check if sender ignored any recent speakers within the 5-msg window
if s.socialGraph != nil {
    s.detectIgnored(ctx, msg)
}
```

新增 `detectIgnored` 方法：

```go
// detectIgnored checks the last 5 messages before the current one.
// If an agent spoke but the current sender did not reply or mention them
// within those 5 messages, record an IGNORED edge.
func (s *AutoChatScheduler) detectIgnored(ctx context.Context, currentMsg *repository.Message) {
    msgs, err := s.chatMgr.GetMessages(ctx, s.roomID, 6)
    if err != nil || len(msgs) < 2 {
        return
    }

    senderID := currentMsg.SenderID
    // Find unique speakers in the window (excluding sender and system)
    spoken := make(map[string]bool)
    respondedTo := make(map[string]bool)

    for _, m := range msgs {
        if m.ID == currentMsg.ID || m.SenderID == "system" {
            continue
        }
        if m.SenderID == senderID {
            continue // sender's own messages don't count
        }
        spoken[m.SenderID] = true
    }

    // Check which speakers the sender responded to (via @mention in any msg within window)
    for _, m := range msgs {
        if m.SenderID != senderID {
            continue
        }
        mentioned := s.extractMentions(m.Content)
        for _, mid := range mentioned {
            respondedTo[mid] = true
        }
        // Also check if the message is a contextual reply (contains speaker's name)
        for speakerID := range spoken {
            if rt, ok := s.registry.Get(speakerID); ok {
                if containsName(m.Content, rt.Profile.Name) {
                    respondedTo[speakerID] = true
                }
            }
        }
    }

    // Record IGNORED for speakers not responded to
    for speakerID := range spoken {
        if !respondedTo[speakerID] {
            _ = s.socialGraph.RecordInteraction(ctx, senderID, speakerID, "IGNORED")
        }
    }
}
```

**`internal/engine/auto_chat_scheduler_test.go`** — 新增测试：

```go
func TestDetectIgnored_BasicCase(t *testing.T) {
    // 设置场景：Agent A 发言，Agent B 连续回复但从不提及 A → B IGNORED A
    ...
}

func TestDetectIgnored_NoIgnoreWhenMentioned(t *testing.T) {
    // 设置场景：Agent A 发言，Agent B 回复时提及了 A → 不触发 IGNORED
    ...
}
```

---

### [x] P2-6: 补全 INVITED_BY 反向边

- **实际现状**（源码核实）：
  - 已实现：`StartAutoGroupChat()` / `StartGroupChat()` 中记录 `INVITED` 单向边
  - 缺失：未记录 `INVITED_BY` 反向边
  - DESIGN.md 描述入群时应创建双向边：邀请者→Agent `INVITED` (w=0.8)；Agent→邀请者 `INVITED_BY` (w=0.5)
- **影响**：社交图谱中只有邀请者对被邀请者的单向关系，被邀请者对邀请者的关系权重缺失。影响后续关系对称性分析、协作推荐准确性
- **目标**：
  1. 在 `StartAutoGroupChat()` 和 `StartGroupChat()` 中，记录 `INVITED` 边的同时，记录 `INVITED_BY` 反向边
  2. 检查 `ChatRoomManager.InviteToRoom()` 中是否也需要补充反向边
- **验收标准**：`go test ./internal/engine/ -run TestStartAutoGroupChat` 和 `TestStartGroupChat` 通过；入群操作后社交图谱中存在双向边

**修改文件**：

**`internal/engine/engine.go`** — 在 `StartAutoGroupChat()` 和 `StartGroupChat()` 中，找到 `RecordInteraction(ctx, "system", agentID, "INVITED")` 或类似调用，在其后增加：

```go
// Record invite edges
_ = e.SocialGraph.RecordInteraction(ctx, inviterID, agentID, "INVITED")
_ = e.SocialGraph.RecordInteraction(ctx, agentID, inviterID, "INVITED_BY")
```

同理，在 `ChatRoomManager.InviteToRoom()` 中如果有社交图谱更新，也需要补充反向边。

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响系统长期智能水平（记忆蒸馏、自适应优化等）。

### [x] P3-7: L3→L4 情节→语义记忆蒸馏管线

- **实际现状**（源码核实）：
  - 已实现：`postReplyMemoryUpdate` 中写入 episodic 记忆
  - 缺失：从不蒸馏为 semantic 记忆。`internal/memory/` 下无 `distill.go` 文件
  - DESIGN.md 描述：四层记忆模型中 L3 (episodic) → L4 (semantic) 的异步蒸馏管线，触发条件为每累积 5 条情节记忆或每 30 分钟
- **影响**：Agent 的长期记忆只有原始对话片段（episodic），缺乏提炼后的结构化知识（semantic）。随着对话量增长，episodic 记忆膨胀导致检索效率下降，且无法形成跨会话的持久知识积累
- **目标**：
  1. 新增 `memory.Distiller` 组件，通过 LLM 从 episodic 记忆中提取结构化知识条目
  2. 集成到 `AutoChatScheduler`，在每 5 条 episodic 记忆后触发异步蒸馏
  3. 由 `silenceMonitor` 每 30 分钟对活跃 Agent 触发蒸馏
- **验收标准**：`go test ./internal/memory/ -run TestDistill` 和 `go test ./internal/engine/ -run TestAutoChat` 通过；蒸馏后可在 memory 中查询到 semantic 类型的记录

**新增文件**：

**`internal/memory/distill.go`**:

```go
package memory

import (
    "context"
    "fmt"
    "log/slog"

    "github.com/ProjAnvil/Corpit/internal/provider"
)

// Distiller extracts semantic knowledge from episodic memories via LLM.
type Distiller struct {
    memMgr *Manager
    prov   provider.AIProvider
    logger *slog.Logger
}

// NewDistiller creates a new Distiller.
func NewDistiller(memMgr *Manager, prov provider.AIProvider) *Distiller {
    return &Distiller{
        memMgr: memMgr,
        prov:   prov,
        logger: slog.With("component", "memory_distiller"),
    }
}

// DistillResult holds the output of a distillation run.
type DistillResult struct {
    ExtractedCount int
    AgentID        string
}

// Distill reads recent episodic memories for an agent and extracts semantic knowledge.
// limit controls how many episodic memories to process per run.
func (d *Distiller) Distill(ctx context.Context, agentID string, limit int) (*DistillResult, error) {
    // 1. 读取最近 N 条 episodic 记忆
    episodes, err := d.memMgr.Search(ctx, agentID, ScopeAgent, "category:episodic", limit)
    if err != nil {
        return nil, fmt.Errorf("search episodic: %w", err)
    }
    if len(episodes) == 0 {
        return &DistillResult{AgentID: agentID}, nil
    }

    // 2. 构建 LLM prompt，提取结构化知识
    prompt := buildDistillPrompt(episodes)

    // 3. 调用 LLM
    resp, err := d.prov.QuerySync(ctx, prompt, nil)
    if err != nil {
        return nil, fmt.Errorf("llm distill: %w", err)
    }

    // 4. 解析响应，提取知识条目
    facts := parseDistillResponse(resp)

    // 5. 逐条写入 semantic 记忆
    for _, fact := range facts {
        _, _ = d.memMgr.Store(ctx, agentID, ScopeAgent, "semantic", fact.Content, fact.Importance, fact.Tags)
    }

    d.logger.Info("distillation completed", "agent", agentID, "extracted", len(facts))
    return &DistillResult{ExtractedCount: len(facts), AgentID: agentID}, nil
}
```

**`internal/memory/distill_test.go`** — Mock provider 测试。

**集成到 AutoChatScheduler**：

**`internal/engine/auto_chat_scheduler.go`** — 新增字段：

```go
distiller        *memory.Distiller
episodicCounters map[string]int // agentID → episodic count since last distill
```

在 `postReplyMemoryUpdate` 末尾追加：

```go
// Check if distillation is needed (every 5 episodic memories)
s.mu.Lock()
s.episodicCounters[agentID]++
count := s.episodicCounters[agentID]
s.mu.Unlock()

if count >= 5 && s.distiller != nil {
    go func() {
        if _, err := s.distiller.Distill(context.Background(), agentID, 5); err != nil {
            s.logger.Warn("distillation failed", "agent", agentID, "error", err)
        }
        s.mu.Lock()
        s.episodicCounters[agentID] = 0
        s.mu.Unlock()
    }()
}
```

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 安全修复** | P0-1 | `go test -race ./...` 无 data race |
| **M1: 设计对齐** | P1-2, P1-3 | `go build ./... && go test ./...` 全部通过；Agent 启动日志可见同事列表注入；TopicTracker 使用非 nil provider |
| **M2: 功能完善** | P2-4, P2-5, P2-6 | `go test ./...` 全部通过；社交图谱具备负反馈和双向边；工具列表无重复 |
| **M3: 智能补全** | P3-7 | `go test ./internal/memory/ -run TestDistill` 通过；蒸馏后可查询 semantic 记录 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/agent/runtime.go` | Agent 运行时，Status 字段并发不安全 | ⚠️ 需修复 |
| `internal/agent/agent_test.go` | Agent 测试，需适配 Get/SetStatus | ⚠️ 需修改 |
| `internal/engine/engine.go` | Engine 主逻辑，bootAgent 缺少同事注入、TopicTracker prov=nil、工具去重、INVITED_BY 缺失 | ⚠️ 多处需修复 |
| `internal/engine/auto_chat_scheduler.go` | 自动群聊调度器，缺 IGNORED 检测、缺蒸馏集成 | ⚠️ 需新增逻辑 |
| `internal/engine/auto_chat_scheduler_test.go` | 调度器测试，需新增 IGNORED 测试 | ⚠️ 需补充 |
| `internal/engine/chatroom.go` | 聊天室管理，可能需补 INVITED_BY | ⚠️ 待确认 |
| `internal/memory/distill.go` | 记忆蒸馏器（新文件） | ❌ 未创建 |
| `internal/memory/distill_test.go` | 蒸馏器测试（新文件） | ❌ 未创建 |

---

## 实施顺序

```
Phase 1 (安全修复):
  ├── P0-1 Agent Status 并发安全
  └── 验证: go test -race ./...

Phase 2 (设计对齐):
  ├── P1-2 bootAgent 注入 Colleagues
  ├── P1-3 TopicTracker 传入 Provider
  └── 验证: go build ./... && go test ./...

Phase 3 (功能完善):
  ├── P2-4 Memory Tools 去重
  ├── P2-5 IGNORED 社交边检测
  ├── P2-6 INVITED_BY 反向边
  └── 验证: go test ./...

Phase 4 (特性补全):
  ├── P3-7 L3→L4 记忆蒸馏管线
  └── 验证: go test ./... && go test -race ./...
```

---

## 不在本 PLAN 范围内

以下问题已识别但推迟到后续 PLAN：

| 问题 | 原因 |
|------|------|
| Engine God Object 重构（Repo 收敛到 Manager 内部） | 大规模重构，需要单独 PLAN，影响面广 |
| Agent 入群 6 步初始化流程 | 依赖 P2-5、P2-6 等基础设施先完善 |
| Message Type 扩展（task/decision/artifact） | 当前 text/system 够用，需结合实际使用场景再决定 |
| Event struct 补全（ID/Source/Target） | 当前广播模式够用，定向路由需求出现时再扩展 |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 FIXED (YYYY-MM-DD) |
| ⚠️ | 存在代码，但质量/完整性不达标 |
| ❌ | 完全未实现 |
| ✅ | 完整实现，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- stub 标记（`TODO`、`FIXME`、`HACK`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
