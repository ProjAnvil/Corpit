---
id: "20260712-context-assembler-phase1"
title: "DSN_36 Phase 1: ContextAssembler 包骨架（步骤 1.1 + 1.2 + 1.4）"
status: review
assignee: engineer
priority: P1
created: "2026-07-12"
updated: "2026-07-12"
tags: [context-assembler, dsn-36, phase-1]
depends_on: []
---

# DSN_36 Phase 1: ContextAssembler 包骨架（步骤 1.1 + 1.2 + 1.4）

参考设计：[DSN_36_context_assembler.md](../design/DSN_36_context_assembler.md)

## 目标

在 `internal/agent/context/` 新建包（包名 `ctxasm`，避开与标准库 `context` 冲突），
完成 Phase 1 的纯新建部分：

- **1.1** TokenEstimator + TokenBudget（§4.3）
- **1.2** ContextAssemblerImpl + SceneSpec（§4.2 + §4.6.1），MemorySelector 返回 nil
- **1.4** ConversationCompactor 同步路径（§4.4）

**严格边界**：不接入任何 scheduler、不碰 `internal/engine/`、不碰 `internal/agent/` 现有文件、
不实现真正的 MemorySelector（Phase 2）、不加 feature flag 接线、不做 Letta memory blocks。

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

### 1.4 ConversationCompactor
- [x] 1.4.1 `compactor.go`：ConversationCompactor 接口 + SummaryBufferResult + summaryBufferCompactor 实现（token 阈值 + 消息条数兜底触发，附录 B prompt 模板）
- [x] 1.4.2 `compactor_test.go`：超限触发 Compacted=true、summary 非空、recentMsgs 在预算内、未超限 Compacted=false、LLM 调用可 mock

## 验收标准

1. `go build ./...` exit 0  → 实测 exit 0
2. `go vet ./...` 通过  → 实测 "No issues found"，exit 0
3. `go test ./internal/agent/context/...` 全绿  → 实测 64 passed，exit 0
   - `-race` 重跑：64 passed，exit 0
4. TokenEstimator 单测：已知文本估算误差 < 20%、空串返回 0、超长文本不 panic、calibration 系数生效  → 8 个 estimator test 全过
5. TokenBudget 单测：各段之和 ≤ Total、`DefaultBudgetRatio` 比例正确  → 7 个 budget test 全过
6. Scene rendering 单测：各 SceneSpec 组合输出格式符合 DSN §2.1  → 13 个 scene/agentresolver test 全过
7. ConversationCompactor 单测：超限触发、summary 非空、recentMsgs 在预算内、未超限不触发、LLM 可 mock  → 12 个 compactor test 全过
8. ContextAssemblerImpl 单测：各 SceneSpec 组装成功、compaction 失败 fallback、memory select 返回 nil 时不阻塞  → 15 个 assembler test 全过

回归：`go test ./internal/engine/... ./internal/agent/... ./internal/memory/... ./internal/provider/...` 全过（1286 passed），无破坏。

## 备注

- **包名 `ctxasm`**（非 `context`）—— 路径按 DSN §4.1 为 `internal/agent/context`，但包名避开与标准库 `context` 冲突，使用方无需 import 别名。
- **依赖接口**：在 `ctxasm` 包内定义 `ChatManager` / `AgentResolver` 接口（依赖倒置，由 engine.ChatRoomManager / repository.AgentRepo 满足），避免循环导入 engine。
- **tiktoken-go** (`github.com/pkoukk/tiktoken-go`)：构造失败时 fallback 到 charsEstimator；NewDefaultEstimator 工厂封装此逻辑。
- **MemorySelector**：本期不实现，提供 `nilMemorySelector` 占位（返回 nil, nil），ContextAssemblerImpl 默认注入它。
- **不做**：异步 compaction cache（步骤 1.5）、feature flag 接线（1.3）、行为等价 byte-equal 测试（1.3）。
