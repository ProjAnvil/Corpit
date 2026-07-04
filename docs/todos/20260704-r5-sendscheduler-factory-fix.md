---
id: "20260704-r5-sendscheduler-factory-fix"
title: "R5 遗漏修复：SendMessage 兜底走 resolveScheduler 工厂"
status: done
assignee: lead
priority: P1
created: "2026-07-04"
updated: "2026-07-04"
tags: [orchestration, scheduler, bugfix, DSN_27]
depends_on: []
---

# R5 遗漏修复：SendMessage 兜底走 resolveScheduler 工厂

## 背景

DSN_27 §4.7 / R5 要求所有 scheduler 启动判断收敛到 `resolveScheduler` 单一入口。
Lead 核实发现：CreateRoom handler 已正确接入工厂，但 **SendMessage handler 的兜底分支漏改**，
导致 orchestration mode 房间（sequential / concurrent / handoff / groupchat）在 scheduler 异常丢失时
会被错误启动为 `EventDrivenConversation`（freeform 扇出），链路断裂——正好踩中 R3/R4 花力气规避的坑。

关联：
- DSN：[DSN_27_chat_orchestration_modes.md](../design/DSN_27_chat_orchestration_modes.md) §4.7 / R5
- 源 todo：[20260703-chat-orchestration-modes.md](20260703-chat-orchestration-modes.md)（已 done，本次补漏）

## 目标

SendMessage 兜底逻辑对 orchestration mode 房间正确路由到 OrchestrationScheduler，
不再硬编码 EventDrivenConversation；同时把 CreateRoom 与 SendMessage 的启动判断抽成单一 helper，
让 DSN §4.7「单一入口」名副其实。

## 子任务

- [v] 抽取 `Engine.EnsureSchedulerForRoom(ctx, roomID, freeformHint)` helper：
      内部按 resolveScheduler 决策 —— orchestration mode → startOrchestration；
      DM → AutoChat；freeform → 按 hint 细分（"event_driven" / LegacyFreeformHint → EventDriven，
      "auto" / "" → AutoChat）
- [v] 改造 [handlers.go:741-749](../../internal/api/handlers/handlers.go#L741-L749) SendMessage 兜底：
      orchestration mode 房间走工厂；保留 DM → AutoChat、freeform → EventDriven 现有行为
- [v] 对齐 [handlers.go:647-658](../../internal/api/handlers/handlers.go#L647-L658) CreateRoom 复用同一 helper（消除两处重复分支）
- [v] 新增回归测试：sequential 房间 + `IsSchedulerRunning=false` + SendMessage → 断言启动 OrchestrationScheduler
- [v] 新增回归测试：DM 房间兜底仍走 AutoChat；freeform 房间兜底仍走 EventDriven（保已有行为）

## 验收标准

- [v] orchestration mode 房间（4 种）scheduler 丢失时，SendMessage 触发的兜底启动 OrchestrationScheduler（非 EventDriven）
- [v] DM 房间行为不变（AutoChat）
- [v] freeform event_driven 房间兜底行为不变（EventDriven）—— `scheduler_type` 未持久化是一期已知取舍，本次不解决
- [v] 现有回归套件零修改通过：
      `internal/engine/orchestration_scheduler_test.go`、`resolve_scheduler_test.go`、
      `auto_chat_scheduler_test.go`、`event_scheduler_test.go`、`speaking_coordinator_test.go`
- [v] `go build ./...` 退出码 0
- [v] `go test ./internal/engine/... ./internal/api/...` 全绿（注：baseline 已有 flaky
      `TestArtifactReview` / `TestArtifactVersioning` / `TestOrchSequential_RespectsConfiguredAgentOrder`
      与本任务无关，撤销 r5 修改同样 flaky；排除后 675/675 全绿）
- [v] CreateRoom 与 SendMessage 不再有重复的 mode/DM 分支（单一 helper 复用）

## 备注

- 触发条件：服务器重启 / scheduler 异常退出后，用户在 orchestration 房间发消息。
  生产路径，P1。
- 注意 freeform 的 `event_driven` 细分依赖请求时 `SchedulerType` 字段，未持久化；
  scheduler 挂掉后无法精确恢复——本次修复只保证 orchestration mode 房间正确，不触碰 freeform 细分恢复。
- 不改 AutoChat / EventDriven / OrchestrationScheduler 内部逻辑，只改启动判断的收敛。

## 验收结论（Lead 2026-07-04 关闭）

**修复落地**：抽取 `Engine.EnsureSchedulerForRoom(ctx, roomID, freeformHint)` 单一入口，
CreateRoom 与 SendMessage 兜底全部收敛；orchestration mode 房间 scheduler 丢失时
SendMessage 兜底正确路由到 OrchestrationScheduler，不再误启 EventDriven。
`LegacyFreeformHint` 哨兵把 freeform「兜底默认 EventDriven」这一期 tradeoff 显式钉进代码。
`SchedulerKindRunning` 内省方法仅供测试/运维，dispatch 逻辑零引用。

**Lead 亲自核实**（不信 LSP 缓存 / harness 汇总）：
- `go build ./...` exit 0（化解了 LSP 误报 `SchedKind*/SchedulerKindRunning undefined`——符号确实存在于 engine.go）
- 5 个回归套件全绿；4 个新增 SendMessage 测试全绿；TestOrchSequential_RespectsConfiguredAgentOrder 跑 3 次未复现 flaky

**QA 独立验收**：code review 通过（决策矩阵正确、幂等、godoc 齐全、无过度设计）；
红线无越界（AutoChat/EventDriven/OrchestrationScheduler 内部 + 5 个回归套件测试文件 0 行改动）；
全量回归 engine 600/601（唯一失败 `TestArtifactReview` 为 baseline flaky，单跑绿）、api 77/77。
todo 验收清单 7/7 ✅。

**遗留（非阻塞，P2）**：
1. baseline flaky 治理（`TestArtifactReview` / `TestArtifactVersioning` schema 迁移时序；
   `TestOrchSequential_RespectsConfiguredAgentOrder` ULID 顺序）——建议单开 todo。
2. `EnsureSchedulerForRoom` 第 1417 + 1421 行 DM 双判冗余，可在后续清理中简化。

**提交注意**：本次 R5 改动需与工作树中 `internal/engine/org.go`（Partner 字段，langchain 工作线）
**分开 commit**，避免混入。
