---
id: "20260712-engine-god-object-prompt-refactor"
title: "技术债：engine.go 上帝对象拆分 + scheduler prompt 拼装去重"
status: review
assignee: engineer
priority: P1
created: "2026-07-12"
updated: "2026-07-12"
tags: [tech-debt, structural-refactor, god-object, prompt-builder, engine, scheduler, context-builder]
depends_on: []
---

# 技术债：engine.go 上帝对象拆分 + scheduler prompt 拼装去重

> **本 TODO 仅含调查结论 + 重构建议，不含实施方案。**
> Lead 核对范围后决定是否 dispatch 实施 DSN。
> **重要边界**：本 TODO 只覆盖**结构性重构**（上帝对象拆分、prompt 拼装去重/统一抽象）。
> **Context 组装策略**（token 预算管理、摘要回灌、token 计数）**不属本 TODO 范围**——
> 那是 P1 的 DSN_36 Context 层重构在做（注：截至 2026-07-12 DSN_36 文件尚未创建，
> 见 `docs/design/DSN_INDEX.md` 截至 DSN_35；本 TODO 的依赖标记以 DSN_36 实际编号为准）。
> 若重构 ContextBuilder 时发现必须触碰 context 策略，**在实施 DSN 里标注「依赖 DSN_36 落地」**，
> 不要自行设计策略。

```mermaid
kanban
  column 待办
  column 进行中
  column 待验证
    card 20260712-engine-god-object-prompt-refactor [review]
  column 待验证
  column 阻塞
  column 已完成
```

---

## 1. 问题概述

### 1.1 上帝对象：`internal/engine/engine.go`

| 指标 | 实测值 |
|---|---|
| 文件行数 | **1949** (`wc -l internal/engine/engine.go`) |
| `*Engine` 方法数 | **50** (`grep -cE "func \\([^)]+\\) \\w+" engine.go`) |
| `Engine struct` 字段总数 | **66** (`type Engine struct` 块内非注释、非空行) |
| 其中独立 Manager / Registry 指针字段 | 22（ChatRoomManager / OrgManager / TaskManager / PermissionManager / SandboxManager / AuditLogger / ArtifactManager / CorpManager / SkillRegistry / WorkspaceManager / AgentRegistry / ProviderRegistry / MemoryManager / DecayManager / StrategyRegistry / ToolApproval / PhaseEvaluator / TaskOrchestrator / SocialGraph / TopicTracker / Onboarder / MetricsCollector） |
| 其中裸 repository 指针字段 | **14**（agentRepo / deptRepo / taskRepo / roomRepo / messageRepo / artifactRepo / auditLogRepo / permPolicyRepo / sandboxRepo / skillRegistryRepo / schedulerConfigRepo / EncryptionKeyRepo / AppSettingsRepo / socialEdgeRepo / topicSnapshotRepo / decisionRecordRepo） |
| 其中 scheduler map 字段 | 4（schedulers / edSchedulers / acSchedulers / orchSchedulers，统一由 `schedMu sync.RWMutex` 守护） |
| engine 子包非测试 .go 文件数 | 42（最大子包） |

**审计背景描述为「25+ 字段」，实测全字段 66 个**。25+ 这个口径大约对应「独立 Manager / Registry / Infra 指针」一档；本 TODO 采用准确的 66 字段口径。

### 1.2 Prompt 拼装散落 + 复制粘贴

5 个 scheduler 中实际**有 prompt 拼装**的只有 4 个（**审计描述的 "5 个 scheduler" 是高估**——WorkCycleScheduler 经核实**不拼装任何 prompt**：`grep -nE "GetMessages|Prompt|prompt|buildContext" internal/engine/work_cycle_scheduler.go` 零命中）。

真正的 4 个 scheduler 共 **7 个 prompt 拼装函数**，散落 4 个文件：
- `RoomScheduler.buildContextPrompt` — scheduler.go:555
- `EventDrivenScheduler.buildContextPrompt` — event_scheduler.go:830
- `AutoChatScheduler.generateReply` — auto_chat_scheduler.go:764
- `AutoChatScheduler.generateDirectReply` — auto_chat_scheduler.go:796
- `AutoChatScheduler.generateDirectReplyStream` — auto_chat_scheduler.go:824
- `OrchestrationScheduler.buildCentralLoopPrompt` — orchestration_scheduler.go:515
- `OrchestrationScheduler.generateFanoutReplyWithMsgID` — orchestration_scheduler.go:765

`GetMessages(roomID, 10)` 全局硬编码命中（非测试代码）：
- **prompt 拼装路径上的硬编码 10：5 处**（auto_chat_scheduler.go:767/798/826，orchestration_scheduler.go:520/775）
- **prompt 拼装路径上的硬编码 10（喂给 monologue）：1 处**（auto_chat_scheduler.go:536，进 `MonologueInput.ContextMsgs`）
- 审计描述的「auto_chat_scheduler.go 一个文件内就有 4 处 GetMessages(roomID, 10) 硬编码」**确认属实**：行 536、767、798、826。

其余 GetMessages 硬编码（非 prompt 拼装）：onboarding.go:140 (20)、engine.go:1185 (50)、auto_chat_scheduler.go:1001 (1) / 1046 (6)、orchestration_scheduler.go:424 (5) / 602 (5)、scheduler.go:356 (1)、speaking_coordinator.go:152 (10)。这些不在 prompt 路径上，但同样属于「magic number」家粪，本 TODO 在第 4 节给出处理建议。

---

## 2. 现状清单（文件 : 行号 + 简述）

### 2.1 上帝对象组：engine.go 体积来源

#### 2.1.1 Engine struct 字段（engine.go:65-194，66 个字段）

按职责分组：

| 分组 | 字段 | 数量 |
|---|---|---|
| 基础设施 | Config / DB / GlobalDB | 3 |
| 日志 | logger / providerLogger / agentLogger / schedulerLogger / logFile / agentLogFile / schedulerLogFile | 7 |
| 独立 Manager / Registry（已抽出） | MemoryManager / DecayManager / WorkspaceManager / AgentRegistry / ProviderRegistry / ChatRoomManager / EventBus / OrgManager / TaskManager / PermissionManager / SandboxManager / AuditLogger / SkillRegistry / ArtifactManager / CorpManager / StrategyRegistry / ToolApproval / PhaseEvaluator / TaskOrchestrator / SocialGraph / TopicTracker / Onboarder / MetricsCollector | 23 |
| 裸 repository 指针 | agentRepo / deptRepo / taskRepo / roomRepo / messageRepo / artifactRepo / auditLogRepo / permPolicyRepo / sandboxRepo / skillRegistryRepo / schedulerConfigRepo / EncryptionKeyRepo / AppSettingsRepo / socialEdgeRepo / topicSnapshotRepo / decisionRecordRepo | 16 |
| Sandbox 配置 | EnableSandboxEnforcement / SandboxReadMode | 2 |
| UvManager / ExternalSkillScanner | 2 |
| Scheduler 基础设施 | schedMu / schedulers / edSchedulers / acSchedulers / orchSchedulers | 5 |
| Corp 元数据 | corpID / corpName / corpMission / status / decayCancel / mcpBridge / reindexMu / reindexJob | 8 |
| **合计** | | **66** |

**结构性问题**：
1. **裸 repository 指针 ×16 与已抽出的 Manager 并存**——同样的 `agentRepo` 既被 `OrgManager` 持有（通过构造函数注入），又被 `Engine` 字段直接持有，并被 `bootAgent` 等方法直接调用（engine.go:1185 `e.messageRepo.GetByID`、engine.go:509 `e.OrgManager.ListAgents`），导致同字段两路访问。
2. **Scheduler 基础设施与 Engine 强耦合**：4 个 scheduler concrete-type map 全部是 Engine 字段，所有 map 操作（register / lookup / stop-all / is-running / running-kind）在 engine.go 内散布 **10 处**（见下表），重复模式严重。

#### 2.1.2 Scheduler map 操作点（engine.go 内）

| 行号 | 方法 | 操作 |
|---|---|---|
| 954-975 | `Stop` | 4 map 各 snapshot + delete（在锁内） |
| 1016-1018 | `StartConversation` | `e.schedulers[roomID] = sched` |
| 1058-1075 | `StopConversation` | 4 map 各 if-ok-delete（在锁内） |
| 1234-1249 | `lookupRetryScheduler` | 4 map 各 if-ok-return（在锁内） |
| 1264-1266 | `StartEventDrivenConversation` | `e.edSchedulers[roomID] = sched` |
| 1570-1572 | `StartAutoConversation` | `e.acSchedulers[roomID] = sched` |
| 1759-1774 | `SchedulerKindRunning` | 4 map 各 if-ok-return-kind（在锁内） |
| 1852-1854 | `startOrchestration` | `e.orchSchedulers[roomID] = sched` |
| 1887-1902 | `IsSchedulerRunning` | 4 map 各 if-ok-true（在锁内） |
| 1906-1922 | `PauseConversation` / `ResumeConversation` | `e.schedulers[roomID]` |

**10 处中有 5 处是同构的「4 map 顺序 if-ok」模式**——这是 SchedulerRegistry 抽象的直接目标。

#### 2.1.3 Engine 方法体逻辑重量分布（按估算行数排序）

| 方法 | 行号范围 | 估算行数 | 内含逻辑 |
|---|---|---|---|
| `bootAgent` | 480-780 | **~300** | system prompt 拼装 / skills 注入 / sandbox 策略 / provider 凭证解析 / runtime 创建（**含 PromptBuilder 调用、SandboxEnforcer 创建、ProviderRegistry.Create 等多重职责**） |
| `StartWithCorpID` | 309-478 | **~170** | corp 元数据 / 3 路 zerolog 文件日志初始化 / 全 Manager 构造 / SkillRegistry 接线 / PhaseEvaluator + TaskOrchestrator 启动 / agent 列表加载 + boot 循环 / TopicTracker 构造 |
| `resolveProviderCredentials` | 798-857 | ~60 | 凭证查询与解密 |
| `RetryAgent` | 1156-1229 | ~74 | 手动重试编排（room/agent 校验 / trigger 解析 / scheduler 路由） |
| `startOrchestration` | 1797-1855 | ~58 | orchestration scheduler 构造 |
| `Stop` | 930-1010 | ~80 | 关闭所有 scheduler + decayCancel + logFile closer |
| 其余 44 个方法 | — | 平均 ~15 行 | 访问器 + 薄包装 |

**结论**：`bootAgent` 单方法 300 行 + `StartWithCorpID` 单方法 170 行 = 占整个文件的 ~24%。这两块是「上帝方法」，抽出来 engine.go 立刻瘦 470 行。

#### 2.1.4 已抽出但被审计标为「候选」的 Manager（实际**不**需再抽）

审计背景把 ChatRoomManager / TaskManager / SandboxManager / OrgManager 列为「候选可下沉的职责」。**核实结论**：这 4 个都已经是独立 struct（chatroom.go 12.5K、task.go 9.0K、sandbox.go 20.2K、org.go 10.9K），Engine 只是持有指针，**已经下沉完毕**。本 TODO 不再重复抽它们；真正的债是 §2.1.3 里那些尚未下沉的方法体。

### 2.2 Prompt 拼装散落组：7 函数对照表

| # | 函数 | 文件:行号 | 历史获取 | 房间头 | 历史格式 | 直/群分叉 | 尾部指令 |
|---|---|---|---|---|---|---|---|
| 1 | `RoomScheduler.buildContextPrompt` | scheduler.go:555 | `s.contextLimit`（默认 20，**可配**） | `[Current Room: "X" (ID: Y)]` + `[Room Purpose: ...]` | `[senderName] content`（**解析 agent 名** via `agentRepo.GetByID`） | isDirect 分叉 | 直：no-PASS / 群：PASS 指令 |
| 2 | `EventDrivenScheduler.buildContextPrompt` | event_scheduler.go:830 | `s.contextLimit`（默认 20，**可配**） | 同上 | 同上（**与 #1 几乎逐字相同**，仅多打印 `[Chat Room Conversation — Phase: %s]`） | isDirect 分叉 | 与 #1 **逐字相同** |
| 3 | `AutoChatScheduler.generateReply` | auto_chat_scheduler.go:764 | **硬编码 10** | `[Current Room: ...]` + `[Room Purpose: ...]` | `[HH:MM] senderID: content`（**不解析名**，含时间戳，**格式与 #1/#2 不一致**） | 无（群聊路径） | `"Respond naturally... Be concise."` |
| 4 | `AutoChatScheduler.generateDirectReply` | auto_chat_scheduler.go:796 | **硬编码 10** | `[Current Room: "X" (ID: Y)]`（**无 Purpose**） | 同 #3 | 直模式 | no-PASS 指令 |
| 5 | `AutoChatScheduler.generateDirectReplyStream` | auto_chat_scheduler.go:824 | **硬编码 10** | 同 #4 | 同 #3 | 直模式 + 流式 delta | 与 #4 **逐字相同** + 流式回调 |
| 6 | `OrchestrationScheduler.buildCentralLoopPrompt` | orchestration_scheduler.go:515 | **硬编码 10** | 同 #3 + `[Orchestration Mode: %s]` | 同 #3 | 无（mode 驱动） | `modeSpecificInstruction()` 按 4 种 mode 分叉 |
| 7 | `OrchestrationScheduler.generateFanoutReplyWithMsgID` | orchestration_scheduler.go:765 | **硬编码 10** | **与 #6 逐字重复** | **与 #6 逐字重复** | 无 | **与 #6 逐字重复** + 直接调 `rt.Chat` |

**共性问题**：
- 房间头 `[Current Room: ...]` + 可选 `[Room Purpose: ...]` 在 **7 处全部重复**（约 6-8 行/处）。
- 历史遍历循环在 **7 处全部重复**，且存在**两套不兼容的渲染格式**（NameResolved vs Timestamped）。
- 直/群 PASS 指令文本在 **4 处**逐字重复。
- `modeSpecificInstruction()`（orchestration_scheduler.go:539）是干净的 mode-driven 变体，可作为参数化范例。

**差异点**（ContextBuilder 必须吸收的维度）：
1. **历史条数来源**：`s.contextLimit`（可配）vs 硬编码 10。
2. **历史渲染格式**：`[senderName] content`（解析名）vs `[HH:MM] senderID: content`（不解析名）——这是**潜在的不一致行为**，agent 看到的"说话人身份"在两种 scheduler 间粒度不同。
3. **房间头扩展**：基础（Name+ID）/ +Purpose / +Mode / +Phase 四种组合。
4. **尾部指令**：no-PASS / PASS / mode-specific 三类。
5. **直/群分叉**：4/5/6 号的直模式与群模式 prompt 不同。
6. **副作用**：5 号（流式）有 delta 回调；7 号直接调 `rt.Chat`，与 1/2/3/4（只返回 string 由 caller 调）不同。

### 2.3 GetMessages magic number 全清单（非测试代码）

| 文件:行号 | 硬编码值 | 用途 | 是否 prompt 拼装 |
|---|---|---|---|
| scheduler.go:356 | 1 | RoomScheduler 主循环取最新消息 | 否（轮询） |
| scheduler.go:556 | `s.contextLimit` | **可配**，#1 prompt 拼装 | 是 |
| event_scheduler.go:831 | `s.contextLimit` | **可配**，#2 prompt 拼装 | 是 |
| auto_chat_scheduler.go:536 | 10 | considerSpeaking → MonologueInput.ContextMsgs | 是（间接） |
| auto_chat_scheduler.go:767 | 10 | #3 prompt | 是 |
| auto_chat_scheduler.go:798 | 10 | #4 prompt | 是 |
| auto_chat_scheduler.go:826 | 10 | #5 prompt | 是 |
| auto_chat_scheduler.go:1001 | 1 | silenceMonitor 取最新消息 | 否（轮询） |
| auto_chat_scheduler.go:1046 | 6 | detectIgnored（"current + last 5"） | 否（社交图） |
| orchestration_scheduler.go:424 | 5 | resolveHandoffTarget 找 @mention | 否 |
| orchestration_scheduler.go:520 | 10 | #6 prompt | 是 |
| orchestration_scheduler.go:602 | 5 | refreshLastUserMsgFromHistory | 否 |
| orchestration_scheduler.go:775 | 10 | #7 prompt | 是 |
| speaking_coordinator.go:152 | 10 | loopDetector 输入 | 否（防环） |
| onboarding.go:140 | 20 | loadContext "L1: Load recent 20 messages" | 半（喂 onboard 流程） |
| engine.go:1185 | 50 | RetryAgent 找最后非 self 消息 | 否（路由） |

**Prompt 拼装路径上的硬编码 = 6 处**（536/767/798/826/520/775）。其中 5 处是 10，1 处是 20（onboarding，含注释）。

---

## 3. 重构建议

> 每条建议都标了：方案 / 影响范围 / 风险 / 工作量 / 优先级 / 是否依赖 DSN_36。

### 3.1 抽 `ContextBuilder` 统一 prompt 拼装（建议 A）

**方案**：在 `internal/engine/` 新增 `context_builder.go`，定义一个 interface + 默认实现，把 §2.2 的 7 处拼装函数改造为「准备参数 → 调 Builder → 拿回字符串」。**只做字符串拼装的去重与参数化，不改任何 prompt 文本内容**（保证 byte-equal 行为不变）。

接口草图（仅示意，最终接口由实施 DSN 决定）：

```go
type HistoryFormat int
const (
    HistoryFormatNameResolved HistoryFormat = iota  // [senderName] content
    HistoryFormatTimestamped                        // [HH:MM] senderID: content
)

type ContextBuildRequest struct {
    RoomID         string
    AgentID        string
    HistoryLimit   int            // 显式；-1 = 用 package 级默认常量
    IncludePurpose bool
    ExtraHeader    string         // 例如 "[Orchestration Mode: X]" / "[Chat Room Conversation — Phase: Y]"
    HistoryFormat  HistoryFormat
    Footer         string         // 已渲染好的尾部指令（no-PASS / PASS / mode-specific）
}

type ContextBuilder interface {
    Build(ctx context.Context, req ContextBuildRequest) (string, error)
}
```

**5 个 scheduler 的差异化需求映射**：
| 差异维度 | 参数化方式 |
|---|---|
| 历史条数 | `HistoryLimit` 字段（消除所有硬编码 10） |
| 房间头扩展 | `IncludePurpose` + `ExtraHeader` |
| 历史渲染格式 | `HistoryFormat` 枚举（保留两套格式的语义不丢） |
| 尾部指令 | `Footer` 字段（caller 决定，Builder 不参与指令逻辑） |
| 直/群分叉 | caller 在 `Footer` 和 `ExtraHeader` 上参数化 |
| mode-specific | orchestration 保留 `modeSpecificInstruction()`，结果填入 `Footer` |
| 流式 delta | Builder 只产 prompt 字符串；流式回调仍在 caller（5 号 `generateDirectReplyStream`）的 `rt.ChatStream` 调用上 |

**影响范围**：
- 新增 `internal/engine/context_builder.go`（~150 行）
- 修改 4 个文件 7 处函数体：scheduler.go:555 / event_scheduler.go:830 / auto_chat_scheduler.go:764+796+824 / orchestration_scheduler.go:515+765
- 新增 `internal/engine/context_builder_test.go`（金标准测试，断言重构前后 prompt byte-equal）

**风险**：**LOW**。纯字符串拼装去重；只要金标准测试覆盖（重构前 snapshot 重构后 diff = 0），无行为风险。**两套历史格式的语义差异**（NameResolved vs Timestamped）**显式保留为参数**，不抹平。

**工作量**：1-1.5 工程日（含测试）。

**优先级**：**P0**（独立、收益清晰、无依赖）。

**是否依赖 DSN_36**：**否**。ContextBuilder 只做字符串拼装，不涉及 token 预算。DSN_36（Context 层重构）若引入 token 截断，会修改 ContextBuilder 的**内部实现**（在 Build 里加截断），但接口和调用点不变。

---

### 3.2 抽 `SchedulerRegistry`（建议 B）

**方案**：在 `internal/engine/` 新增 `scheduler_registry.go`，把 §2.1.2 的 4 个 map + schedMu + 10 处 map 操作搬过去。

接口草图：

```go
type SchedulerRegistry interface {
    Register(kind SchedulerKind, roomID string, sched lifecycleScheduler) error
    Unregister(roomID string) lifecycleScheduler
    Get(roomID string) lifecycleScheduler
    IsRunning(roomID string) bool
    KindRunning(roomID string) SchedulerKind
    LookupRetry(roomID string) retryCapableScheduler
    SnapshotAll() []lifecycleScheduler  // 给 Engine.Stop 用
    Pause(roomID string) / Resume(roomID string)  // 仅 legacy RoomScheduler
}
```

（`lifecycleScheduler` 是已有 Start/Stop/Done 的最小接口，或直接用 `any` + 类型断言保留现状。）

**影响范围**：
- 新增 `internal/engine/scheduler_registry.go`（~200 行）
- engine.go 删除 §2.1.2 的 10 处 map 操作（~120 行），替换为 `e.schedReg.Xxx(...)` 单行调用
- Engine struct 删除 5 个字段：schedMu / schedulers / edSchedulers / acSchedulers / orchSchedulers，替换为单字段 `schedReg *SchedulerRegistry`
- 现有并发测试（engine_stop_concurrency_test.go / engine_status_concurrency_internal_test.go 等）继续适用，因为锁语义不变

**风险**：**LOW-MEDIUM**。锁语义必须严格平移（4 map 一把锁）；测试套件已覆盖并发场景。**注意**：`PauseConversation`/`ResumeConversation` 只对 legacy `RoomScheduler` 生效，迁移后这两个方法可能直接 deprecated（其他 3 个 scheduler 没有暂停语义）。

**工作量**：1.5-2 工程日（含并发测试回归）。

**优先级**：**P0**（独立、是 §3.3/§3.4 的前置条件）。

**是否依赖 DSN_36**：**否**。

---

### 3.3 抽 `AgentBooter`（建议 C）

**方案**：把 engine.go 的 `bootAgent`（300 行）+ `resolveProviderCredentials` + `computeDisabledBuiltins` + `createAgentFromConfig` 抽成 `internal/engine/agent_booter.go` 的独立 struct。

```go
type AgentBooter struct {
    eng *Engine  // 或更窄的 BooterDeps interface
}
func (b *AgentBooter) Boot(ctx context.Context, agentRec *repository.Agent) error
func (b *AgentBooter) ResolveCredentials(ctx context.Context, providerType, partner string) (apiKey, baseURL string, err error)
```

**影响范围**：
- 新增 `internal/engine/agent_booter.go`（~350 行）
- engine.go 删除 bootAgent / resolveProviderCredentials / computeDisabledBuiltins / createAgentFromConfig（共 ~380 行）
- Engine 方法 `HireAndBoot` / `FireAndShutdown` / `RebootAgent` 改为 `e.booter.Boot(...)`
- 现有测试：`bootagent_wiring_internal_test.go` / `bootagent_credential_logging_internal_test.go` / `provider_apikey_partner_internal_test.go` 已是 internal_test，迁移阻力小

**风险**：**MEDIUM**。`bootAgent` 依赖 Engine 的 15+ 字段（MemoryManager / OrgManager / SkillRegistry / SandboxManager / ProviderRegistry / WorkspaceManager / AgentRegistry / ToolApproval / mcpBridge / providerLogger / agentLogger / corpID / corpName / corpMission / EnableSandboxEnforcement / SandboxReadMode），是耦合面最宽的方法。
- 缓解：先抽 `BooterDeps` interface（窄接口，只暴露 boot 需要的 getters），booter 不持有 `*Engine` 直接指针。
- 系统提示拼装路径（PromptBuilder，agent 包）已经独立，不动。

**工作量**：2-3 工程日（含 BooterDeps 抽离和测试迁移）。

**优先级**：**P1**（单方法 300 行的瘦身价值最大，但耦合面宽）。

**是否依赖 DSN_36**：**否**。bootAgent 拼 system prompt 时调用的是 `agent.NewPromptBuilder`（agent 包），不是 §3.1 的 ContextBuilder（那是 user prompt）。两者正交。

---

### 3.4 抽 `CorpLifecycle` / `EngineBooter`（建议 D）

**方案**：把 `StartWithCorpID`（170 行）+ `Init` + `InitManagers` + `startMemoryDecay` + `Stop` 抽成 `internal/engine/corp_lifecycle.go`。

**影响范围**：
- 新增 `internal/engine/corp_lifecycle.go`（~250 行）
- engine.go 删除上述方法（~250 行）
- 这是 Engine 启动序列的总入口，依赖 §3.3 的 AgentBooter（在循环里 boot 每个 agent）

**风险**：**MEDIUM**。StartWithCorpID 给 25+ Engine 字段赋值，启动顺序敏感（MemoryManager 必须早于 TopicTracker，ChatRoomManager 必须早于 TaskManager，PhaseEvaluator/TaskOrchestrator 启动必须在 AgentRegistry 列表加载后等）。若抽成独立 struct，要么持 `*Engine` 反向指针（不优雅），要么改造成"构造 Managers → 回填 Engine"模式（侵入面广）。
- 缓解：保留方法签名（仍是 `*Engine` 上的方法），仅把**函数体**搬到 corp_lifecycle.go 同包不同文件——这其实不是真正的"抽 struct"，只是**文件级拆分**。Lead 决策是否值得。

**工作量**：1-2 工程日（仅文件拆分） / 3-5 工程日（真正抽 struct + DI）。

**优先级**：**P1**（仅文件拆分）/ **P2**（真正抽 struct）。

**是否依赖 DSN_36**：**否**。

---

### 3.5 抽 `RoomLifecycle` / `ConversationService`（建议 E）

**方案**：把房间/会话编排方法（StartConversation / StopConversation / CancelRoom / PauseConversation / ResumeConversation / StartGroupChat / StartAutoGroupChat / PersistRoomOrchestration / RetryAgent / resolveScheduler / startSchedulerForRoom / EnsureSchedulerForRoom / startOrchestration）抽成独立 struct。

**影响范围**：
- 新增 `internal/engine/room_lifecycle.go`（~400 行）
- 依赖 §3.2 的 SchedulerRegistry
- HTTP handler 层调用这些方法的地方全部改名（h.eng.StartGroupChat → h.eng.Rooms.StartGroupChat）

**风险**：**MEDIUM-HIGH**。这些是 HTTP handler 的入口，签名变更会扩散到 handler 层；测试面广（engine_group_chat_test.go / resolve_scheduler_test.go / multicorp_engine_test.go 等）。

**工作量**：3-4 工程日。

**优先级**：**P2**（依赖 §3.2 完成后再做；收益主要是 engine.go 进一步瘦身，但 handler 层侵入大）。

**是否依赖 DSN_36**：**否**。

---

### 3.6 裸 repository 指针收编（建议 F）

**方案**：Engine 持有 16 个裸 repository 指针，其中 13 个已经被对应 Manager 持有（agentRepo → OrgManager，roomRepo/messageRepo → ChatRoomManager，taskRepo/artifactRepo → TaskManager，auditLogRepo → AuditLogger，permPolicyRepo → PermissionManager，sandboxRepo → SandboxManager，skillRegistryRepo → SkillRegistry）。Engine 直接访问这些 repo 的方法（如 engine.go:1185 `e.messageRepo.GetByID`）应改为通过 Manager 访问（`e.ChatRoomManager.GetMessageByID`，需要补该方法）。

**影响范围**：
- engine.go 13 个字段删除
- 对应 Manager 补缺失的 access 方法
- 极少数直接 repo 访问点改名

**风险**：**LOW**。Manager 的方法已经覆盖大部分 case；剩余的直接访问（如 RetryAgent 的 `e.messageRepo.GetByID`）只需补一个 Manager 方法。

**工作量**：0.5-1 工程日。

**优先级**：**P2**。

**是否依赖 DSN_36**：**否**。

---

## 4. 建议的实施顺序

```
Phase 1（P0，独立可做，无 DSN_36 依赖）
  └─ §3.1 ContextBuilder             [1-1.5 工程日]
  └─ §3.2 SchedulerRegistry          [1.5-2 工程日]
       ↑ 两者完全独立，可并行

Phase 2（P1，依赖 Phase 1 的 SchedulerRegistry 完成）
  └─ §3.3 AgentBooter                [2-3 工程日]
  └─ §3.4 CorpLifecycle（仅文件拆分）[1-2 工程日]
       ↑ §3.4 依赖 §3.3 已抽出 bootAgent

Phase 3（P2，可选，进一步瘦身）
  └─ §3.5 RoomLifecycle              [3-4 工程日，依赖 §3.2]
  └─ §3.6 裸 repo 收编                [0.5-1 工程日]
  └─ §3.4 CorpLifecycle（真正抽 struct）[3-5 工程日]
```

**没有任何 Phase 依赖 DSN_36**。DSN_36（若落地）会改 ContextBuilder 的**内部实现**（加 token 截断），不破坏 §3.1 的接口。

**GetMessages magic number 的处理**：
- Prompt 拼装路径上的 5 处硬编码 10（536/767/798/826/520/775）→ §3.1 落地后变为 `HistoryLimit` 参数。
- 非 prompt 路径的 magic number（356/1001/1046/424/602/152/1185/140）→ 不在本 TODO 范围。建议每处在实施 DSN 里评估：要么提到一个 `engine.HistoryDefaultLimit` 包级常量，要么通过参数化下沉到对应 Manager。onboarding.go:140 的 20 已有注释「L1: Load recent 20 messages」，可保留为命名常量。

---

## 5. 验收标准

### 5.1 量化指标

| 指标 | 现状 | 目标 |
|---|---|---|
| `internal/engine/engine.go` 行数 | 1949 | **< 1000**（Phase 1+2 完成后） / **< 850**（Phase 3 完成后） |
| `*Engine` 方法数 | 50 | **< 25**（Phase 1+2 完成后） |
| `Engine struct` 字段总数 | 66 | **< 40**（Phase 1+2 后） / **< 30**（Phase 3 含 §3.6 后） |
| Scheduler map 字段数 | 4（schedulers/edSchedulers/acSchedulers/orchSchedulers） | **0**（迁入 SchedulerRegistry） |
| 裸 repository 指针字段数 | 16 | **< 5**（Phase 3 §3.6 后；剩余的是 EncryptionKeyRepo / AppSettingsRepo 等真正全局 repo） |
| Prompt 拼装函数数 | 7（散落 4 文件） | **1**（ContextBuilder.Build）+ 7 个薄参数准备函数 |
| Prompt 拼装路径上的 `GetMessages(.*, 10)` 硬编码处 | 5 | **0** |
| 全局 `GetMessages(.*, \d+)` magic number 处（非测试） | 16 | **≤ 6**（仅保留 1 条轮询 / 路由用途的 magic number；prompt 路径全部参数化） |

### 5.2 行为不变性

- [ ] ContextBuilder 重构前后，对同一 `(roomID, agentID, historyLimit, format)` 输入产出的 prompt 字符串 **byte-equal**（金标准测试覆盖 7 个原函数的所有分支：直/群、有/无 Purpose、4 种 mode）。
- [ ] SchedulerRegistry 迁移前后，并发测试 `go test -race -count=3 ./internal/engine/...` 零 `WARNING: DATA RACE`。
- [ ] AgentBooter / CorpLifecycle 抽离前后，启动序列行为一致：`tests/e2e/` + `tests/eval/`（`-tags=eval`）bootstrap 用例全部通过。
- [ ] 全量 `go test ./...` 通过。
- [ ] 全量 `go vet ./...` 通过。
- [ ] 前端无回归（`make test-web` 通过）——本次重构不动前端，但 handler 层签名若变需测。

### 5.3 边界守护

- [ ] 重构**未引入** token 计数 / 摘要回灌 / context 预算截断逻辑（那是 DSN_36 范围）。
- [ ] 重构**未改变**任何 prompt 文本内容（包括 PASS 指令、mode-specific 文本、room header 格式）。
- [ ] 重构**未改变**两套历史渲染格式的语义（NameResolved / Timestamped 仍是不同 caller 的选择，未强行统一）。

---

## 6. 备注

### 6.1 与在途/已完成 DSN 的关系

| DSN | 关系 |
|---|---|
| DSN_27 chat_orchestration_modes | 引入了 OrchestrationScheduler 和 4 map 体系；§3.2 是对其 scheduler 注册面的收敛 |
| DSN_30 bubble_retry_ux | 引入了 retryCapableScheduler 接口和 lookupRetryScheduler；§3.2 把它收编进 SchedulerRegistry |
| DSN_31 mention_tool_and_prompt_governance | 已统一 ExtractMentions；§3.1 的 ContextBuilder 与之正交（不碰 mention 解析） |
| DSN_33 corp_skill_registry | SkillRegistry 已抽出为独立 struct；§3.3 AgentBooter 只调用它，不改它 |
| DSN_34 / DSN_35 | 与本 TODO 正交（技能打包 / eval 套件） |
| DSN_36（未创建） | **本 TODO 显式不依赖**；DSN_36 落地时可在 ContextBuilder 内部加 token 截断，不破坏 §3.1 接口 |

### 6.2 调查方法学说明

- 所有行号基于 git HEAD（main 分支，commit `24859b0`）实测；如代码在实施前更新，行号需重新核对。
- 「方法数 / 字段数」用 `grep -cE` + `awk` 实测，非肉眼。
- GetMessages 全清单用 `grep -rn "GetMessages(" internal/engine/ --include="*.go" | grep -v _test.go` 实测。
- WorkCycleScheduler 是否有 prompt 拼装：用 `grep -nE "GetMessages\|Prompt\|prompt\|buildContext"` 在 work_cycle_scheduler.go 零命中证实。

### 6.3 待 Lead 决策点

1. **§3.4 CorpLifecycle 是否做真正的 struct 抽离**（P1 文件拆分 vs P2 struct 抽离），还是只做文件拆分。
2. **§3.5 RoomLifecycle 是否做**（handler 层侵入大，可只保留 §3.1-3.4 收益）。
3. **是否把 §3.1 ContextBuilder 和 §3.2 SchedulerRegistry 合并成同一个实施 DSN**（两者独立但都是 P0，合并批次可省一次 QA 路径）。
4. **GetMessages magic number 的非 prompt 路径（356/1001/1046/424/602/152/1185）**是否纳入本 TODO 范围，还是单独建一个 follow-up TODO。本 TODO 默认**不纳入**（避免范围膨胀）。
