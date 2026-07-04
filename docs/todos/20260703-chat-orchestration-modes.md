# TODO: 多 Agent 群聊 Orchestration 模式增强

- **状态**：done（Lead 最终验收通过 2026-07-03）
- **负责人**：Lead（调度 designer / engineer / qa）
- **关联 DSN**：DSN_27_chat_orchestration_modes.md
- **创建日期**：2026-07-03

## 背景与目标

仿造微软 Agent Framework 的 `orchestrations` 包，增强 Corpit 多 agent 群聊的 orchestration 能力。
让用户能在前端选择 orchestration 方式，现有 agent（CEO/架构师/产品/工程师）兼容。

参考实现：`/Users/yuhaochen/Github/agent-framework/python/packages/orchestrations`（5 种 builder）。
Corpit 现状：仅"自由涌现式"编排（AutoChatScheduler + 感知层 + [PASS] 自主决策）。

## Lead 综合裁决（基于 designer/engineer/qa 三方意见）

| 议题 | 决策 | 理由 |
|------|------|------|
| 扩展点 | **新建 OrchestrationScheduler**（与 AutoChat 并列），内部用 SpeakerSelector 接口 | AutoChat 是生产稳定路径不动它；Sequential 与感知评分哲学对立，独立隔离风险 |
| 一期模式 | **Sequential / Concurrent / Handoff / GroupChat + 现有 freeform**，共 5 种 | Concurrent 几乎是 AutoChat 子集成本低；Magentic 与"日常运作"哲学冲突且成本爆炸，二期 |
| Handoff | **复用 @mention 强化语义**，不新建 MCP 工具 | agent 是社交化人格；减少工具表面积与 prompt 改造 |
| 粒度 | **房间级，创建时选定**，一期不支持热切换 | 热切换涉及 scheduler 优雅 Stop/状态保留，二期扩展点 |
| 数据模型 | `chatrooms` 加 `orchestration_mode` + `orchestration_config(JSON)` 列，不建新表 | 模式是房间固有属性，与 room_type 同级 |
| 命名 | **`ChatOrchestrationMode`**，禁用 `OrchestrationStage` | 后者已被 `task_orchestrator.go` 占用 |

## 任务分解与状态

### 设计阶段（已完成 2026-07-03）
- [x] Lead 调研参考实现 + Corpit 现状
- [x] 征询 designer/engineer/qa 三方专业意见
- [x] Lead 综合裁决（见上）
- [x] 派 corpit-designer 写 DSN_27 → `docs/design/DSN_27_chat_orchestration_modes.md`
- [x] Lead 审计 DSN 大方向（7 条清单全通过）
- [x] 登记 DSN_INDEX.md（编号 27）

### 实施阶段（DSN 通过后）
- [x] 派 corpit-engineer 实施后端（OrchestrationScheduler + TerminationPolicy + SpeakerSelector）— Phase 1-4 全部完成，81 个新单测全绿
- [x] 派 corpit-engineer 实施前端（CreateRoomDialog 模式选择 + 类型扩展）— DSN §4.9 全量落地，自测通过
- [x] 派 corpit-engineer 实施数据库迁移（ddlCorpV11 chatrooms + ddlCorpV12 decision_records）
- [x] 派 corpit-qa 验证（共享测试矩阵 + 回归套件 + Phase 5 goroutine 泄漏 + 覆盖率）— Phase 5 完成，补 12 个不变式/构造校验用例，5×5 矩阵补全
- [x] Lead 最终验收 — 后端 730 测试全绿（engine 601 + storage 57 + api 69 + cmd 3）、前端 vitest 212 passed（router 1 失败为预存非本次引入）、type-check 本次 0 新增错误、覆盖率 87.8%、AutoChat 零改动 + 回归套件零修改硬证据通过。P2 遗留：补 §7.3 完整 e2e 顺序断言、关键路径覆盖率错误分支推到 ≥90%（均非阻塞，可后续 polish）。

## 关键风险（必须写进 DSN 风险章节）

1. 🔴 `MaxRepliesPerTrigger`（默认 2）会截断 Sequential 链/Concurrent 并发——新模式必须 bypass 或重新解释
2. 🔴 `LoopDetector` 在 Handoff 下误判 A→B→A 合法往返为循环——需 mode-aware loop 判定
3. 🔴 `MentionModeExclusive` / `DegradationMode=Minimal` 与 Sequential（无人 @ 也必须按序）冲突
4. ⚠️ Sequential 严格按序 vs 事件驱动扇出根本冲突——须走中心化 loop，不用 onMessage 扇出
5. ⚠️ scheduler 启动判断点散落 3-4 处（handlers/engine/SendMessage）——必须统一 `resolveScheduler(roomID)` 工厂
6. ⚠️ DM 房间必须豁免 mode（DM 是 1:1，mode 应被忽略或强制 freeform）

## 验收标准要点（DSN 应包含）

- 4 种新模式 + freeform 共 5 种可通过 API/前端切换，每种 ≥3 个不变式测试通过
- 共享测试矩阵：5 种模式 × {终止保证、错误不泄漏、Stop 后 Done 关闭、MaxTurns 生效、DecisionRecord 写入}
- 现有 `auto_chat_scheduler_test.go` / `event_scheduler_test.go` / `speaking_coordinator_test.go` 零修改通过
- DM 房间任意模式下行为等同当前
- 模式切换有审计（EventOrchestrationModeChanged + audit_log）
- 新增代码覆盖率 ≥80%

## 三方意见归档位置

完整专业意见已沉淀进本会话上下文，designer 写 DSN 时 Lead 会通过 brief 传递关键结论。
