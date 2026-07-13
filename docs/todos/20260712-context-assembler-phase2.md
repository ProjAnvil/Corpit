---
id: "20260712-context-assembler-phase2"
title: "DSN_36 Phase 2: 其他 3 个 scheduler 接入 ContextAssembler（B3.0 前置 + 2.1/2.2/2.3 并行）"
status: done
assignee: lead
priority: P1
created: "2026-07-12"
updated: "2026-07-12"
closed: "2026-07-12"
tags: [context-assembler, dsn-36, phase-2]
depends_on: ["20260712-context-assembler-phase1"]
---

# DSN_36 Phase 2: 其他 3 个 scheduler 接入 ContextAssembler

参考：
- 设计：[DSN_36_context_assembler.md](../design/DSN_36_context_assembler.md)（§2.1.2-2.1.7 现状、§4.6 SceneSpec 预设、§6.2 步骤 2.1-2.3）
- Phase 1 模式：[20260712-context-assembler-phase1.md](20260712-context-assembler-phase1.md)（1.3 RoomScheduler byte-equal 接入，已 commit 3a3efdb）

## 目标

把 EventDrivenScheduler / AutoChatScheduler / OrchestrationScheduler 共 7 处 prompt 拼装接入 ContextAssembler，
复用 1.3 RoomScheduler 已建立的 byte-equal 接入模式：
- `budget.History = math.MaxInt32`（永不触发 compaction）
- `nilMemorySelector`（不注入 memory）
- feature flag `context_assembler_enabled` 控制，flag OFF 时走旧逻辑零变化

**顺序调整**（Lead 决策 + 用户认可 2026-07-12）：先做 2.1-2.3 结构接入（byte-equal，不需要 eval），
把 1.5（compaction 启用）+ 2.4（MemorySelector）合并到最后统一 live eval。

## 编排方案（Lead 决策：1 前置 + 3 并行）

- **B3.0 前置骨架**（engineer，串行）：engine.go 注入骨架 + scene byte-equal 预验证
- **2.1 / 2.2 / 2.3**（三个 engineer，并行，depends_on B3.0）：各 scheduler 委托 + byte-equal 测试
- **收尾**（Lead + qa）：三 commit 进 main 后统一回归

不裸 3 并行的理由：engine.go 注入是三方合并雷区（1.3 已在同一段 flag ON 分支注入 RoomScheduler）；
scene 渲染对 EventDriven/Orchestration/AutoChat 格式尚无 byte-equal 断言（1.3 只验 RoomScheduler）。
B3.0 一次性消化这两个共同前置依赖，让 2.1-2.3 变成纯机械接入、零文件冲突。

---

## B3.0 前置骨架（engineer，串行）

### B3.0.A scene byte-equal 预验证
- [v] `scene_test.go` 补 byte-equal 断言，逐字符匹配现有 buildContextPrompt/generateReply 输出：
  - EventDriven：`Phase="execution"` → 标签 `[Chat Room Conversation — Phase: execution]\n`；group footer（PASS 指令）
  - Orchestration：`[Orchestration Mode: {mode}]\n` header + 四模式 modeInstruction（sequential/handoff/concurrent/groupchat）；`Recent conversation:\n` prefix
  - AutoChat：`IncludeTimestamp=true` + raw senderID 消息格式 `[HH:MM] {senderID}: {content}\n`；group footer `Respond naturally...`；DM footer `Do NOT use [PASS]`
- [v] 确认 scene.go 覆盖完整（1.2 已实现维度，此处补 byte-equal 断言锁死格式）

### B3.0.B 三 scheduler 加 SetContextAssembler 方法（不改委托逻辑）
- [v] `event_scheduler.go`：EventDrivenScheduler 加 `contextAssembler *ctxasm.ContextAssemblerImpl` + `sceneSpec ctxasm.SceneSpec` 字段 + `SetContextAssembler(assembler, sceneSpec)` 方法（仿 RoomScheduler scheduler.go 1.3.D）
- [v] `auto_chat_scheduler.go`：同上
- [v] `orchestration_scheduler.go`：同上
- [v] **严格边界**：只加字段+方法，不改 buildContextPrompt/generateReply 的 prompt 拼装（委托留给 2.1-2.3）

### B3.0.C engine.go 注入分发
- [v] `engine.go`：扩展 flag ON 分支，构造 EventDriven/AutoChat/Orchestration scheduler 后注入 contextAssembler（仿 1.3.E RoomScheduler 注入）
- [v] sceneSpec 预设（DSN §4.6 L698-725）：
  - EventDriven：`ResolveSenderNames=true, IncludeTimestamp=false, IncludeRoomPurpose=true, RoomType=""（由 room.IsDirect() 推导）, Phase=""（per-call 从 room phase 填）`
  - AutoChat：`ResolveSenderNames=false, IncludeTimestamp=true, IncludeRoomPurpose=true, RoomType=""（reply 走 group / direct 走 DM，由 room.IsDirect() 推导）`
  - Orchestration：`ResolveSenderNames=false, IncludeTimestamp=true, IncludeRoomPurpose=true, OrchestrationMode=string(s.mode)`
- [v] **设计注意点**：SceneSpec 是构造时固定的，但 EventDriven 的 Phase / AutoChat 的 RoomType(group vs DM) / Orchestration 的 mode 是 per-call 变化的。
      策略：scheduler 持有基础 sceneSpec，在 buildContextPrompt/generateReply 委托时于 AssembleRequest.Scene 里 per-call 覆盖（参考 AssembleRequest 设计）。
      此点在 B3.0 确立模式，2.1-2.3 各自落实。
- [v] **fetchLimit per-ssembler 缓存**：getOrCreateContextAssembler 改为 map[int] 缓存（按 fetchLimit key），RoomScheduler/EventDriven 用 20，AutoChat/Orchestration 用 10，各自独立实例保证 byte-equal。

### B3.0 验收（engineer 自测 + qa 复核）
- [v] `go build ./...` exit 0
- [v] `go vet ./...` 通过
- [v] `go test ./internal/agent/context/...` 全绿（84 passed，含新 scene byte-equal）
- [v] `go test -race ./internal/engine/...` 零 DATA RACE（751 passed）
- [v] feature flag OFF 时全部 scheduler 行为零变化
- [v] flag ON 时三 scheduler 行为仍零变化（SetContextAssembler 注入了但 buildContextPrompt 未委托 → 走旧路径）
- [v] `go test ./...` 全量回归零 FAIL（1728 passed）

---

## 2.1 EventDrivenScheduler 接入（engineer，并行，depends_on B3.0）

- [ ] `event_scheduler.go:830` buildContextPrompt 加 flag 分支委托（`s.contextAssembler == nil` → 旧逻辑；非 nil → `assembler.Assemble(ctx, AssembleRequest{...}).Message`）
- [ ] `fetchLimit = s.contextLimit`（默认 20，byte-equal 匹配现有 GetMessages）
- [ ] Phase per-call 从 room phase 填入 AssembleRequest.Scene
- [ ] byte-equal 测试（仿 1.3.F scheduler_context_asm_test.go）：覆盖 group+phase 标签 / DM / sender-name 解析 / PASS 指令 / contextLimit 截断
- [ ] 验收：go build/vet/test 全过；flag OFF 零变化；flag ON byte-equal 8+ 分支

---

## 2.2 AutoChatScheduler 接入（engineer，并行，depends_on B3.0）

- [ ] `auto_chat_scheduler.go` 三函数加 flag 分支委托：
  - generateReply:764（group，`Respond naturally` footer）
  - generateDirectReply:796（DM，`Do NOT use [PASS]` footer）
  - generateDirectReplyStream:824（DM stream，prompt 与 generateDirectReply 完全一致）
- [ ] `fetchLimit = 10`（硬编码，byte-equal 匹配现有）
- [ ] RoomType per-call：reply 路径 group / direct 路径 DM（由 room.IsDirect() 推导或显式设）
- [ ] **注意 generateDirectReplyStream**：用 ChatStream，prompt 拼装与 generateDirectReply 完全相同，委托后两者 prompt 来源统一
- [ ] byte-equal 测试：覆盖 group reply / DM direct / DM stream / `[HH:MM] senderID: content` 格式 / raw senderID / DM suppress Purpose
- [ ] 验收：同 2.1

---

## 2.3 OrchestrationScheduler 接入（engineer，并行，depends_on B3.0）

- [ ] `orchestration_scheduler.go` 两处加 flag 分支委托：
  - buildCentralLoopPrompt:515
  - generateFanoutReply:759 / generateFanoutReplyWithMsgID:765（共享 prompt 拼装，委托后统一）
- [ ] `fetchLimit = 10`（硬编码，byte-equal）
- [ ] OrchestrationMode per-call 从 s.mode
- [ ] byte-equal 测试：覆盖 sequential/handoff/concurrent/groupchat 四模式 modeInstruction + fanout 路径 + `[Orchestration Mode: {mode}]` header
- [ ] 验收：同 2.1

---

## 收尾（Lead + qa）

- [ ] 2.1/2.2/2.3 各自 commit 进 main（各自 byte-equal + 自测通过）
- [ ] qa 统一回归：`go test ./...` 全量 + `go test -race ./internal/engine/...` 零 race
- [ ] Lead 汇总，更新 DSN_INDEX 状态、关闭本 todo

## 备注

- **scene.go 已就绪**：1.2 实现 Phase/OrchestrationMode/IncludeTimestamp/IncludeRoomPurpose 全维度（scene.go:24-75, 198-304），roomHeader 注释引用全 4 scheduler 行号，无需改 scene.go，只需补 byte-equal 断言。
- **byte-equal 保证四要素**（沿用 1.3）：fetchLimit 匹配现有 / budget.History=MaxInt32 / nilMemorySelector / flag OFF 走旧路径。
- **不做**：compaction 行为启用（1.5）、MemorySelector 实现（2.4）、feature flag 移除（2.5）——留给最后统一 live eval 批次。

---

## 完成总结（2026-07-12 关闭）

**全量回归**：`go test ./...` exit 0 / `go test -race ./internal/engine/...` exit 0（合并后 640c849）。

**main commits**：6109a06 (B3.0) / 799bbf8 (§2.1 EventDriven) / 84f2c9c (§2.2 AutoChat) / 640c849 (§2.3 Orchestration)。共 32 个新 byte-equal 测试 + 6 个 scene 预验证，6 处 flag 分支委托（scheduler.go:605 / event:886 / auto_chat:817,871,927 / orch:581）。

**qa 复核**：通过，无 blocker。两个低优先级观察供后续参考：
1. Orchestration flag-ON 双重 err 包装（`build prompt: context assembler:`）——与 invokeAgentSequentialWithMsgID:541 既有模式一致，后续统一时处理。
2. **测试用 NewCharsEstimator vs 生产 NewDefaultEstimator**——byte-equal 不受影响（estimator 不参与渲染），但 **1.5 启用 compaction 时是关键**：estimator 决定 compaction 触发阈值，测试/生产必须对齐，否则单测过的 compaction 在生产行为偏移。

**剩余步骤**：1.5 compaction 启用 + 2.4 MemorySelector（改变行为，需 live eval，卡 EVAL_PROVIDER）+ 2.5 移除 flag。
