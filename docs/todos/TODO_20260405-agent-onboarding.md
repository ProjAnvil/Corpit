# Corpit TODO — 2026-04-05 — Agent Onboarding（Agent 入职流程）

> **如何使用本模板**
> 1. 复制为 `docs/todos/TODO_YYMMDD_{topic}.md`，删除本提示块。
> 2. 填写"背景"和"实测基准"（如有），然后按优先级填写每条 TODO 条目。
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
    task_p0_1[P0-1: 创建 AgentOnboarder 核心结构体与 6 步编排流程]
    task_p0_2[P0-2: 实现社交图谱初始化（INVITED / INVITED_BY / CO_DISCUSSED 边）]
    task_p0_3[P0-3: 实现记忆上下文加载（最近消息 + 情节记忆检索）]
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

> **来源**: PLAN 15 推迟项 — Agent 入群 6 步初始化流程
> **目标**: 实现 DESIGN.md 定义的完整入群初始化流程，确保 Agent 入群时具备完整上下文
> **依赖**: PLAN 15（社交图谱、TopicTracker、记忆蒸馏已完成）

DESIGN.md 定义了 Agent 入群的 6 步初始化流程（CreateRoom/JoinRoom 触发 → 社交图谱初始化 → 记忆上下文加载 → 话题同步 → 入群问候 → 正常监听）。当前实现中 Step 1 已存在但 Step 2–5 基本缺失，导致 Agent 入群后没有社交关系、不知道当前话题、也没有历史上下文，影响群聊质量。

**当前实现差距**：

| Step | 当前状态 | 差距 |
|------|---------|------|
| Step 1 | ✅ JoinRoom/InviteToRoom 存在 | — |
| Step 2 | ⚠️ 仅在 StartAutoGroupChat 中处理 | JoinRoom/InviteToRoom 不触发社交边 |
| Step 3 | ❌ 完全缺失 | 入群时不加载任何历史上下文 |
| Step 4 | ❌ 完全缺失 | 不同步当前话题 |
| Step 5 | ❌ 完全缺失 | 无入群问候逻辑 |
| Step 6 | ⚠️ 隐式完成 | 无显式状态转换 |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/engine -name "*.go" | xargs grep -l "onboard\|Onboard\|JoinRoom\|InviteToRoom" | grep -v vendor

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/engine/*.go

# 3. 确认 stub / TODO 标记
grep -rn "TODO\|FIXME\|stub\|panic(\"not implemented\")\|// Phase" internal/engine/*.go | head -20

# 4. 确认测试覆盖
grep -rn "func Test" internal/engine/*_test.go | wc -l

# 5. 确认社交图谱与 TopicTracker 现有实现
find internal/ -name "*.go" | xargs grep -l "SocialGraph\|TopicTracker" | grep -v vendor
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = Agent 入群核心流程断裂，缺少关键组件导致 Agent 入群后无法正常工作。

### [x] P0-1: 创建 AgentOnboarder 核心结构体与 6 步编排流程

- **实际现状**（源码核实）：
  - 文件：不存在 `internal/engine/onboarding.go`
  - 关键证据：Agent 入群逻辑散落在 `auto_chat_scheduler.go` 和 `engine.go` 中，无统一编排
  - stub 标记：无（完全未实现统一入口）
- **影响**：Agent 入群时缺乏统一初始化流程，各步骤无法保证执行顺序和完整性
- **目标**：
  1. 新建 `internal/engine/onboarding.go`，实现 `AgentOnboarder` 结构体
  2. 实现 `Onboard(ctx, roomID, agentID, inviterID)` 方法作为 6 步编排入口
  3. 定义 `OnboardResult` 结构体返回各步骤结果
- **验收标准**：`go test ./internal/engine/ -run TestOnboard_FullFlow` 通过，6 步顺序执行且结果正确
- **核心设计**：

```go
// AgentOnboarder handles the 6-step initialization when an agent joins a room.
type AgentOnboarder struct {
    chatMgr      *ChatRoomManager
    socialGraph  *SocialGraph
    topicTracker *TopicTracker
    registry     *AgentRegistry
    memManager   *memory.Manager
    eventBus     *EventBus
    logger       *slog.Logger
}

// OnboardResult holds the outcome of the onboarding process.
type OnboardResult struct {
    AgentID        string
    RoomID         string
    SocialEdges    int     // number of social edges created
    ContextMsgs    int     // number of context messages loaded
    TopicRelevance float64 // agent's relevance to current topic
    GreetingSent   bool    // whether a greeting was sent
}

func (o *AgentOnboarder) Onboard(ctx context.Context, roomID, agentID, inviterID string) (*OnboardResult, error)
```

---

### [x] P0-2: 实现社交图谱初始化（INVITED / INVITED_BY / CO_DISCUSSED 边）

- **实际现状**（源码核实）：
  - 已实现部分：`StartAutoGroupChat` 中有部分社交边创建逻辑
  - 缺失部分：`JoinRoom` / `InviteToRoom` 路径不触发社交边创建
  - 测试覆盖：无针对社交边创建的独立测试
- **影响**：Agent 入群后与群成员无社交关系，影响后续推荐、话题关联等社交图谱功能
- **目标**：
  1. 实现 `initSocialEdges(ctx, roomID, agentID, inviterID)` 方法
  2. 创建 INVITED（w=0.8）、INVITED_BY（w=0.5）边
  3. 创建与现有成员的 CO_DISCUSSED（低权重）双向边
- **验收标准**：`go test ./internal/engine/ -run TestOnboard_SocialEdges` 通过，验证边类型和数量正确
- **核心设计**：

```go
func (o *AgentOnboarder) initSocialEdges(ctx context.Context, roomID, agentID, inviterID string) (int, error) {
    edgeCount := 0

    // 1. Inviter->Agent: INVITED (w=0.8)
    if inviterID != "" {
        _ = o.socialGraph.RecordInteraction(ctx, inviterID, agentID, "INVITED")
        edgeCount++
        // 2. Agent->Inviter: INVITED_BY (w=0.5)
        _ = o.socialGraph.RecordInteraction(ctx, agentID, inviterID, "INVITED_BY")
        edgeCount++
    }

    // 3. Low-weight CO_DISCUSSED edges with existing members
    members, err := o.chatMgr.ListMembers(ctx, roomID)
    if err == nil {
        for _, m := range members {
            if m.AgentID != agentID && m.AgentID != inviterID {
                _ = o.socialGraph.RecordInteraction(ctx, agentID, m.AgentID, "CO_DISCUSSED")
                _ = o.socialGraph.RecordInteraction(ctx, m.AgentID, agentID, "CO_DISCUSSED")
                edgeCount += 2
            }
        }
    }
    return edgeCount, nil
}
```

---

### [x] P0-3: 实现记忆上下文加载（最近消息 + 情节记忆检索）

- **实际现状**（源码核实）：
  - 文件：完全缺失
  - 关键证据：Agent 入群时无任何历史消息或记忆加载逻辑
- **影响**：Agent 入群后对之前对话一无所知，无法给出有上下文意识的回复
- **目标**：
  1. 实现 `loadContext(ctx, roomID, agentID)` 方法
  2. L1：加载最近 20 条消息
  3. L3：检索与群成员相关的情节记忆（每个成员 5 条）
- **验收标准**：`go test ./internal/engine/ -run TestOnboard_ContextLoading` 通过，验证消息加载数量和记忆检索调用
- **核心设计**：

```go
func (o *AgentOnboarder) loadContext(ctx context.Context, roomID, agentID string) (int, error) {
    // L1: 加载最近 20 条消息
    msgs, _ := o.chatMgr.GetMessages(ctx, roomID, 20)

    // L2: 初始化 WorkingMemory
    // (AutoChatScheduler will pick this up when it creates WorkingMemory)

    // L3: 检索与群成员相关的情节记忆
    members, _ := o.chatMgr.ListMembers(ctx, roomID)
    if o.memManager != nil {
        for _, m := range members {
            if m.AgentID != agentID {
                rt, ok := o.registry.Get(m.AgentID)
                if ok {
                    _, _ = o.memManager.Search(ctx, agentID, memory.ScopeAgent, rt.Profile.Name, 5)
                }
            }
        }
    }
    return len(msgs), nil
}
```

---

## P1 — 核心差异化卖点缺口

> P1 = Agent 入群后的智能行为缺失，影响群聊体验质量。

### [x] P1-1: 实现话题同步与入群问候

- **实际现状**（源码核实）：
  - 已实现部分：`TopicTracker` 已存在（PLAN 15 完成），可计算话题相关度
  - 缺失部分：入群时不调用 TopicTracker，无问候触发逻辑
  - 测试覆盖：TopicTracker 自身有测试，但无与 onboarding 集成的测试
- **影响**：Agent 入群后不知道当前话题，无法做出有针对性的问候或回应
- **目标**：
  1. 实现 `syncTopic(ctx, roomID, agentID)` 调用 TopicTracker 获取相关度
  2. 实现 `shouldGreet(inviterScore, topicRelevance)` 条件判断（inviter relation > 0.5 AND topic relevance > 0.3）
  3. 条件满足时触发入群问候消息
- **验收标准**：
  - `go test ./internal/engine/ -run TestOnboard_TopicSync` 通过
  - `go test ./internal/engine/ -run TestOnboard_GreetingConditions` 通过
  - `go test ./internal/engine/ -run TestOnboard_NoGreetingWhenLowRelevance` 通过（反面测试）
- **核心设计**：

```go
func (o *AgentOnboarder) syncTopic(ctx context.Context, roomID, agentID string) float64 {
    if o.topicTracker == nil {
        return 0
    }
    rt, ok := o.registry.Get(agentID)
    if !ok {
        return 0
    }
    return o.topicTracker.GetRelevance(roomID, &rt.Profile)
}

// shouldGreet checks if the agent should send a greeting.
// Conditions: inviter relation > 0.5 AND topic relevance > 0.3
func (o *AgentOnboarder) shouldGreet(inviterScore, topicRelevance float64) bool {
    return inviterScore > 0.5 && topicRelevance > 0.3
}
```

---

### [x] P1-2: 集成 AgentOnboarder 到现有入群触发点

- **实际现状**（源码核实）：
  - 已实现部分：`AutoChatScheduler`、`Engine.StartAutoGroupChat`、`Engine.StartGroupChat` 存在
  - 缺失部分：这些入口点不调用 AgentOnboarder
- **影响**：即使 AgentOnboarder 实现完毕，也无法被自动触发
- **目标**：
  1. `AutoChatScheduler.onAgentJoined()` — 新增事件订阅 `EventAgentJoinedRoom`，Agent 入群时执行 `Onboard`
  2. `Engine.StartAutoGroupChat()` — 简化现有内联 onboarding 逻辑，委托给 AgentOnboarder
  3. `Engine.StartGroupChat()` — 同上
- **验收标准**：`go test ./internal/engine/ -run TestOnboard_FullFlow` 通过，端到端验证入群触发 → 6 步完成

---

## P2 — 完整性与体验

> P2 = 实现存在但需加固（Nil 安全、显式状态转换、测试覆盖）。

### [x] P2-1: Nil 依赖安全与显式状态转换

- **实际现状**（源码核实）：
  - 缺失：SocialGraph / TopicTracker 为 nil 时的降级处理不明确
  - 缺失：Step 6（进入正常监听状态）无显式状态转换机制
- **目标**：
  1. 确保所有 step 在依赖为 nil 时优雅降级（不 panic）
  2. 添加显式的状态转换标记（入群完成 → 正常监听）
- **验收标准**：`go test ./internal/engine/ -run TestOnboard_NilDependencies` 通过，无 panic

---

### [x] P2-2: 完整测试覆盖

- **实际现状**（源码核实）：
  - 不存在 `internal/engine/onboarding_test.go`
- **缺失**：以下测试用例全部缺失
  - `TestOnboard_SocialEdges` — 验证 INVITED/INVITED_BY/CO_DISCUSSED 边正确创建
  - `TestOnboard_ContextLoading` — 验证历史消息加载数量
  - `TestOnboard_TopicSync` — 验证话题相关度计算结果
  - `TestOnboard_GreetingConditions` — 验证问候条件
  - `TestOnboard_NoGreetingWhenLowRelevance` — 反面测试
  - `TestOnboard_FullFlow` — 端到端 6 步完整流程
  - `TestOnboard_NilDependencies` — 依赖为 nil 时不 panic
- **目标**：新建 `internal/engine/onboarding_test.go`，包含以上全部 7 个测试
- **验收标准**：`go test ./internal/engine/ -v` 全部通过，覆盖率 > 80%

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（可观测性、配置化等）。

### [ ] P3-1: Onboarding 可观测性与指标

- **实际现状**（源码核实）：不存在
- **目标**：
  1. 为 `OnboardResult` 添加结构化日志输出
  2. 添加 metrics 埋点（onboarding 耗时、各步骤成功率）
  3. 支持配置化阈值（问候条件中的 inviterScore/topicRelevance 阈值可配置）

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 核心流程贯通** | P0-1, P0-2, P0-3 | Agent 入群 6 步流程可执行，社交边创建、上下文加载正常 |
| **M1: 智能行为上线** | P1-1, P1-2 | 话题同步、条件问候、自动触发集成全部完成 |
| **M2: 质量加固** | P2-1, P2-2 | Nil 安全、7 个测试用例全部通过 |

---

## 附：关键文件索引

| 文件 | 说明 | 操作 | 状态 |
|------|------|------|------|
| `internal/engine/onboarding.go` | AgentOnboarder 核心逻辑 | 新建 | ❌ 不存在 |
| `internal/engine/onboarding_test.go` | 6 步初始化完整测试 | 新建 | ❌ 不存在 |
| `internal/engine/auto_chat_scheduler.go` | 订阅 EventAgentJoinedRoom，触发 Onboard | 修改 | ⚠️ 需新增事件订阅 |
| `internal/engine/engine.go` | 在 StartAutoGroupChat/StartGroupChat 中使用 AgentOnboarder | 修改 | ⚠️ 需替换内联逻辑 |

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
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
