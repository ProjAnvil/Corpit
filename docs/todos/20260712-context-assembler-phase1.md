---
id: "20260712-context-assembler-phase1"
title: "DSN_36 Phase 1: ContextAssembler 包骨架（步骤 1.1 + 1.2 + 1.4）+ 步骤 1.3 RoomScheduler 接入"
status: review
assignee: engineer
priority: P1
created: "2026-07-12"
updated: "2026-07-12"
tags: [context-assembler, dsn-36, phase-1]
depends_on: []
---

# DSN_36 Phase 1: ContextAssembler 包骨架（步骤 1.1 + 1.2 + 1.4）+ 步骤 1.3 RoomScheduler 接入

参考设计：[DSN_36_context_assembler.md](../design/DSN_36_context_assembler.md)

## 目标

在 `internal/agent/context/` 新建包（包名 `ctxasm`，避开与标准库 `context` 冲突），
完成 Phase 1 的纯新建部分：

- **1.1** TokenEstimator + TokenBudget（§4.3）
- **1.2** ContextAssemblerImpl + SceneSpec（§4.2 + §4.6.1），MemorySelector 返回 nil
- **1.3** RoomScheduler 接入 ContextAssembler（feature flag 控制，byte-equal 保证）
- **1.4** ConversationCompactor 同步路径（§4.4）

**严格边界**：只接入 RoomScheduler；不碰 EventDrivenScheduler /
AutoChatScheduler / OrchestrationScheduler（Phase 2，DSN §6.2）；不启用
compaction 的行为变更（1.5 才真正启用 token 截断 + 摘要）——本期 compaction
只"在场但不触发"；不实现 MemorySelector（Phase 2）；不改 system prompt /
PromptBuilder；不碰 `internal/engine/scheduler_registry.go`（§3.2 已完成）。

## 子任务

### 1.1 Token 预算模型
- [x] 1.1.1 `estimator.go`：TokenEstimator 接口 + tiktokenEstimator（cl100k_base）+ charsEstimator fallback + NewDefaultEstimator 工厂
- [x] 1.1.2 `estimator_test.go`：已知文本估算误差 < 20%、空串 0、超长不 panic、calibration 生效、tiktoken 不可用时 fallback
- [x] 1.1.3 `budget.go`：TokenBudget struct + BudgetRatio + DefaultBudgetRatio + BuildBudget
- [x] 1.1.4 `budget_test.go`：各段之和 ≤ Total、DefaultBudgetRatio 比例正确、BuildBudget 边界条件

### 1.2 SceneSpec + Assembler
- [x] 1.2.1 `scene.go`：SceneSpec struct + renderScene 函数（RoomType/Phase/OrchestrationMode × ResolveSenderNames × IncludeTimestamp × InstructionOverride）
- [x] 1.2.2 `scene_test.go`：各 SceneSpec 组合（DM/group × phase × mode × resolveNames × timestamp）输出格式符合 DSN §2.1
- [x] 1.2.3 `assembler.go`：ContextAssembler 接口 + AssembleRequest + ContextResult + MemorySelector 接口 + nilMemorySelector + ContextAssemblerImpl（流程：GetMessages → Compact → MemorySelect → buildScene → render → tokenEstimate）
- [x] 1.2.4 `assembler_test.go`：各 SceneSpec 组装成功、compaction 失败 fallback、memory select 返回 nil 时不阻塞

### 1.3 RoomScheduler 接入 ContextAssembler（DSN §6.2 步骤 1.3 + §6.3 byte-equal）
- [x] 1.3.A QA 跟踪项 1 —— SceneSpec 补 `IncludeRoomPurpose` 维度
  - [x] `scene.go`：SceneSpec 加 `IncludeRoomPurpose bool` 字段（godoc 解释 DM suppress vs group print 语义）
  - [x] `roomHeader(scene, room)`：仅当 `IncludeRoomPurpose=true && room.Purpose != ""` 时打印 Purpose；否则跳过
  - [x] `scene_test.go`：DM scene + Purpose 非空 + `IncludeRoomPurpose=false` → 不含 Purpose；group scene + `IncludeRoomPurpose=true` → 含 Purpose；空 Purpose 时即便 `IncludeRoomPurpose=true` 也跳过
- [x] 1.3.B QA 跟踪项 2 —— compactor summary 超 budget 加固
  - [x] `compactor.go`：当 LLM 返回的 `summaryTokens > budget` 时，丢弃 summary、fallback 到 `fallbackCountTruncate(msgs, MessageCountFallback)`、`Compacted=false`（保证 `summary + recent ≤ budget` 对 `Compacted=true` 永远成立）
  - [x] `compactor_test.go`：构造 `summaryTokens=75, budget=50` 的场景，验证 `Compacted=false` + `RecentMsgs == last N`
- [x] 1.3.C config 加 feature flag `context_assembler_enabled`
  - [x] `internal/config/config.go`：`FeaturesConfig{ ContextAssemblerEnabled bool }`（默认 false；mapstructure tag `features.context_assembler_enabled`）
- [x] 1.3.D RoomScheduler 持有 `contextAssembler` + 预设 `SceneSpec`
  - [x] `scheduler.go`：RoomScheduler struct 加 `contextAssembler *ctxasm.ContextAssemblerImpl` + `sceneSpec ctxasm.SceneSpec` 字段（godoc 解释 byte-equal 保证 + 字段只读语义）
  - [x] `SetContextAssembler(assembler, sceneSpec)` 方法
  - [x] `buildContextPrompt` 加 flag 分支：`s.contextAssembler == nil` → 走原逻辑零变化；非 nil → 委托 `assembler.Assemble(ctx, AssembleRequest{AgentID, RoomID, Scene: s.sceneSpec}).Message`
  - [x] RoomScheduler 的 SceneSpec：`ResolveSenderNames=true`、`IncludeTimestamp=false`、`IncludeRoomPurpose=true`（RoomScheduler 在 DM/group 均打印 Purpose）、`RoomType=""`（由 Assembler 从 `room.IsDirect()` 推导）
- [x] 1.3.E Engine.StartConversation 注入 ContextAssembler
  - [x] `engine.go`：`Engine` 加 `contextAssembler *ctxasm.ContextAssemblerImpl` 字段（lazy 构造）+ `contextAssemblerMu sync.Mutex`
  - [x] flag ON 时调 `getOrCreateContextAssembler(cfg.ContextLimit)` 构造并 `SetContextAssembler` 注入；flag OFF 时 `s.contextAssembler == nil` → 走原逻辑
  - [x] `getOrCreateContextAssembler` helper：`fetchLimit=cfg.ContextLimit`、`budget.History=math.MaxInt32`（永不触发 compaction）、`compactor=NewConversationCompactor(est, nil)`（nil provider，offline fallback）、`Resolver=NewAgentResolver(e.agentRepo)`
- [x] 1.3.F byte-equal 测试（命脉）
  - [x] `scheduler_export_test.go`：导出 `BuildContextPromptForTest` / `SetContextAssemblerForTest` / `ContextAssemblerFieldForTest`
  - [x] `scheduler_context_asm_test.go`：8 个 byte-equal 测试，覆盖 group room / DM room / 含引号的 room name / sender-name 解析（known agent + "human" magic fallback + unknown id） / PASS 指令 / 单 system 消息 / 空 room / `ContextLimit` 截断
  - [x] `TestRoomScheduler_ContextAssembler_FeatureFlagOFF_Default`：freshly-constructed scheduler 的 `contextAssembler` 为 nil（默认 flag OFF）

### 1.4 ConversationCompactor
- [x] 1.4.1 `compactor.go`：ConversationCompactor 接口 + SummaryBufferResult + summaryBufferCompactor 实现（token 阈值 + 消息条数兜底触发，附录 B prompt 模板）
- [x] 1.4.2 `compactor_test.go`：超限触发 Compacted=true、summary 非空、recentMsgs 在预算内、未超限 Compacted=false、LLM 调用可 mock

## 验收标准

1. `go build ./...` exit 0  → 实测 exit 0
2. `go vet ./...` 通过  → 实测 "No issues found"，exit 0
3. `go test ./internal/agent/context/...` 全绿  → 实测 73 passed，exit 0（含块 A / 块 B 新测试）
4. `go test -race ./internal/engine/...` 零 DATA RACE  → 实测 exit 0，零 race
5. **byte-equal 测试通过**（块 C 第 5 点，覆盖 DM/group/含引号/sender-name/PASS/system/空 room/截断 8 个分支）  → 8 个 byte-equal test 全过，exit 0
6. feature flag OFF 时 RoomScheduler 行为零变化（`TestRoomScheduler_ContextAssembler_FeatureFlagOFF_Default` + 现有 RoomScheduler 测试全绿）  → 全绿
7. `go test ./...` 全量回归  → 13 个包全过，零 FAIL，exit 0

回归：`go test ./...` 全过，无破坏。

## 备注

- **包名 `ctxasm`**（非 `context`）—— 路径按 DSN §4.1 为 `internal/agent/context`，但包名避开与标准库 `context` 冲突，使用方无需 import 别名。
- **依赖接口**：在 `ctxasm` 包内定义 `ChatManager` / `AgentResolver` 接口（依赖倒置，由 engine.ChatRoomManager / repository.AgentRepo 满足），避免循环导入 engine。
- **tiktoken-go** (`github.com/pkoukk/tiktoken-go`)：构造失败时 fallback 到 charsEstimator；NewDefaultEstimator 工厂封装此逻辑。
- **MemorySelector**：本期不实现，提供 `nilMemorySelector` 占位（返回 nil, nil），ContextAssemblerImpl 默认注入它。
- **feature flag 位置**：放在 `FeaturesConfig`（顶层 yaml 配置），不放 SchedulerConfig DB 表——feature flag 是开发期 toggle，最终会移除（DSN §6.2 step 2.5），加 yaml 配置避免 DB migration，类似 `SandboxConfig.EnforcementDisabled` 的 pattern。
- **byte-equal 保证的关键设计**：
  - `fetchLimit = cfg.ContextLimit`（默认 20，匹配 RoomScheduler 的 GetMessages）
  - `budget.History = math.MaxInt32`（永不触发 compaction）
  - `MemorySelector = nilMemorySelector`（不注入 memory）
  - `RoomType = ""`（由 Assembler 从 `room.IsDirect()` 推导，匹配 legacy `isDirect` 分支）
- **不做**：异步 compaction cache（步骤 1.5）、EventDrivenScheduler/AutoChatScheduler/OrchestrationScheduler 接入（Phase 2）、MemorySelector 实现（Phase 2）。
