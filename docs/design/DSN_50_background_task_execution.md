# DSN_50 后台任务执行与结果轮询

> 状态：已实施（2026-11-08，未提交）
> 前置调研：[docs/research/20261107-background-execution-polling-research.md](../research/20261107-background-execution-polling-research.md)

## 1. 问题

调研结论：Corpit 的 agent 是进程内 langchain agent，不是 CLI harness；“把 agent 放后台再轮询结果”在这里的含义是**执行与发起方解耦，并能按任务 ID 读到终态结果**。调研时的缺口：

| # | 缺口 | 实施前现状 |
|---|---|---|
| G1 | 结果不落任务 | 执行报告只作为房间消息发出，任务上查不到 |
| G2 | agent 无法按 ID 查结果 | MCP 任务工具没有读结果的工具 |
| G3 | 不可分离、无崩溃恢复 | 进程重启后任务永久卡在 in_progress |
| G4 | 前端不消费任务事件 | 看板只在打开时拉一次 |

实施中又发现三处问题：

- 只有 EventDriven 房间、且处于 execution 阶段时，分派任务才会被执行；默认的 AutoChat 房间里分派的任务没人执行。
- 交付物闸门实际失效：agent 通过 `corpit_update_task_status` 自报 completed 时不检查交付物；WorkCycle 事后尝试 completed → in_review，但这是非法跳转。
- 未接线的 WorkCycleScheduler 自身有缺陷：活跃计数双减、空闲判断先查后占有竞态、成功后 agent 状态停在 reporting。

## 2. 决策

1. **分派即执行请求**：任务被分派给 agent，就由后台执行器认领执行，与房间类型、房间阶段无关。
2. **WorkCycleScheduler 是全引擎唯一的后台执行器**：EventDriven 中的执行路径（`triggerAgentWork` / `triggerAllAssignedAgents` / `onTaskAssigned` / `onDependencyResolved`）删除，避免同一任务被两条路径执行。
3. **每次尝试记录为一条 run**：新表 `task_runs` 是轮询面和崩溃恢复的锚点。
4. **不照搬阻塞式 TaskOutput**：采用“状态机 + 结果落库 + 事件通知”。Claude Code v2.1.277 已删除 TaskOutput 阻塞轮询，业界方向与此一致。
5. **分离执行（独立 worker 进程 / 作业表）不做**：单进程 OPC 用不上，推迟到 IM 桥落地时再评估。

## 3. 数据模型

`task_runs`（corp V22 / 单库 V26）：

| 列 | 说明 |
|---|---|
| `id` | ULID |
| `task_id` | FK → tasks(id) ON DELETE CASCADE |
| `agent_id` | 执行者 |
| `status` | running / succeeded / failed / interrupted（CHECK 约束） |
| `report` / `error` | 成功报告 / 失败或中断原因 |
| `started_at` / `finished_at` | 时间戳 |

部分唯一索引 `idx_task_runs_one_running ON task_runs(task_id) WHERE status='running'`：同一任务最多一条 running。`TaskRunRepo.Start` 用 `INSERT … WHERE NOT EXISTS` 实现认领；同一任务已有 running 时返回 `ErrTaskRunActive`，唯一索引作为最后一道防线。`Finish` 只关闭仍为 running 的行，被恢复扫描关掉的 run 不会被迟到的结果覆盖。

任务状态机新增 `blocked → assigned`（重试）和 `in_review → assigned`（返工）：重新分派就是重新入队。

## 4. 执行语义（`work_cycle_scheduler.go`）

**触发**（三种）：
- `task.assigned`
- `task.dependency_resolved`：父任务的最后一个子任务完成时触发
- 每 5s 轮询 assigned 任务（兜底：前两种触发时 agent 正忙的情况）

`AutoAssign`（把未分派任务自动分给最空闲的 agent）**默认关闭**，分派权归 TaskOrchestrator、委派方 agent 和人类。

**派发条件**：
- 有承接人，状态为 assigned（或 in_progress 的父任务被重新触发）
- runtime 存在，且不是 offline / working
- 没有未完成的子任务
- 运行槽：`active[agent] < MaxConcurrentPerAgent`，在持锁状态下占位，并检查 running 标志，保证 Stop 之后不会再起新周期

**单次周期**：
1. 认领：assigned → in_progress（CAS，竞争中只有一个触发能赢）；in_progress 的父任务改由 run 行认领。
2. 记录 run：`StartRun`。无法记录的尝试不执行，任务交回 blocked。
3. 执行：`WorkOnTask`，超时 `ThinkTimeout`（默认 10 分钟），超时原因用 `WithTimeoutCause` 携带。
4. 收尾：在 `WithoutCancel` 派生的 context 上完成，保证被中断的尝试也能落账。
   - **成功**：run 记为 succeeded 并写入报告；报告发到任务房间；然后结算任务：
     - agent 已自行设置的状态（completed / blocked / in_review）保持不变
     - 仍为 in_progress 且有未完成子任务：保持 in_progress，房间提示“等待子任务”；最后一个子任务完成会重新触发
     - 交付物缺失：转 in_review
     - 交付物齐全：转 completed
   - **失败或超时**：run 记为 failed 并写入错误；房间告知；任务转 blocked。
   - **Stop 或引擎 context 结束**：run 记为 interrupted，原因取自 `context.Cause`；任务转 blocked。

**生命周期**：
- `Engine.StartWithCorpID` 先执行 `RecoverInterruptedRuns`（新进程没有活周期，所有 running 的 run 都是孤儿，统一标为 interrupted，对应 in_progress 任务转 blocked 并通知房间），再启动调度器。
- `Engine.Stop` 第一步停调度器，等所有在途尝试落账后再关闭审计和其他组件。
- Start/Stop 由 lifecycle 锁串行化；可重启，Done 通道每轮重建。

## 5. 接口

**HTTP**
- `GET /tasks`、`GET /tasks/:id`：返回体新增 `latest_run`，从未执行过的任务不含该字段。
- `GET /tasks/:id/runs?limit=N`：最新在前，默认 20，上限 100；limit 非法返回 400，任务不存在返回 404。
- `POST /tasks/:id/assign`：对 blocked / in_review 任务即为重新入队。

**SSE**：白名单新增 `task.assigned` 和 `task.run_updated`（data 字段：run_id / task_id / agent_id / status）。

**MCP `corpit_get_task_result`**（权限 ResourceTask / ActionRead）
- 读取权限：任务创建者、承接人、任务所在房间的成员。
- 返回：任务状态 + latest_run；`history` 参数可取历史，最多 10 条。
- 附带 `hint`：
  - 有 running 的 run：提示“稍后再查，不要高频轮询”
  - 未开始：提示“暂无承接人”或“等待承接人空闲”
  - blocked：提示“重新分派以重试”

**MCP `corpit_update_task_status`**
- 声明 completed 前检查交付物（承接人的工作目录；任务未分派时用声明者的）。缺失时返回错误给 agent，agent 继续工作。这一检查取代了 Claude CLI 时代的 Stop-hook 交付物闸门。
- 状态变更的 actor 记录为调用者。

**Prompt**：新增工作原则 15——委派的工作在后台执行，用 `corpit_get_task_result` 跟进，不要高频轮询。

## 6. 前端（TasksView）

- 复用 rooms store 的全局 SSE 连接，收到 5 类任务事件后 300ms 防抖重拉。
- 卡片显示最近一次执行：状态徽标（执行中 / 执行完成 / 执行失败 / 已中断）和结果文本（默认折叠，可展开）。
- blocked 且有承接人的卡片显示“重试”按钮，调用 `assignTask` 后刷新。

## 7. 行为变更与兼容

- **EventDriven 房间不再执行任务**，只负责对话；`onAgentWorkDone` 只计回合，不再重发报告（报告由 WorkCycle 发出）。原 `recordEpisodicReply` 调用实际是空操作：它读取的最后一条消息就是刚发出的报告。
- **分派即执行**：计划阶段或 AutoChat 房间里分派的任务也会立即执行。
- **eval scripted harness**：`setupScriptedEnv` 停止 WorkCycle，理由与已停止的 TaskOrchestrator 相同——用例通过聊天驱动任务，后台执行会抢先消费 Once 规则。真 LLM 模式保持生产行为。
- **probe 修复**：`probeStdio` 写请求遇到 EPIPE 时不再丢弃 stdout 上已有的响应。原先一次性响应的服务会被误报“写入请求失败”，这也是 `TestProbeStdioJSONRPCError` 偶发失败的原因。

## 8. 验证

- Go：`go test -race ./...`、`make test-eval-harness`、`go test -tags=e2e ./tests/e2e/` 全绿；`go vet -tags=eval|integration|e2e` 通过。
- 前端：type-check 0 错误；单测 707/707；E2E 41/41。首轮有一个与本改动无关的聊天用例偶发失败（单独跑 3/3 通过，全量重跑 41/41）。
- 覆盖率：同口径（coverpkg 跨 cmd+internal，`go tool cover -func` total）对照 HEAD 基线 93.9%，结果见 CHANGELOG / 提交说明。注意 2026-10-01 记录的 96.6% 在本改动之前已下滑到 93.9%。

## 9. 遗留

- eval 真模式 K1（要求开始已分派任务）和 M2（委派后接手并开始）的前提已被“分派即执行”取代，需要重新定标。
- `ThinkTimeout` 和 `PollInterval` 尚不可配置（目前写死在 `DefaultWorkCycleConfig`）。
- `CreateTaskTools`（engine/task_tools.go）不是死代码：`bootAgent` 在没接 MCP bridge 时用它作 fallback 工具集（engine.go:709-720）。生产 `corpit` 服务总在 Start 前接 bridge（cmd/corpit/commands.go:296-299），所以实际只有测试走到。两套工具不一致：fallback 独有 `report_progress`、`create_artifact`（生产 agent 因此无法向看板提交产物和结构化进度）；fallback 缺 `create_task`、`get_task_result`；其 `update_task_status` 不记 actor、不过交付物闸门。
- 分离执行（独立 worker / 跨进程恢复续跑）推迟到 IM 桥落地时再评估。
- 编排根任务在子任务全部完成后停在 created（created→completed 非法跳变，见 20261108-kanban-todo-fusion-model.md §5 F1）：修复属于步骤驱动执行改造。

## 10. P0 修订（2026-11-08，实施于 DSN_50 提交前）

依据 [docs/research/20261108-kanban-todo-fusion-model.md](../research/20261108-kanban-todo-fusion-model.md) 与 [docs/research/20261108-room-visibility-kanban-ux.md](../research/20261108-room-visibility-kanban-ux.md)（老板定向：看板×待办融合、run=子代理、房间可见、同步由框架保证）。以下与 §4–§5 冲突之处以本节为准。

**状态只有一个写入方**
- `corpit_update_task_status` 只接受 `completed` / `blocked`；`in_progress` 由执行器独占（聊天回合手工置 in_progress 会造成无 run、无超时、恢复扫描不可见的孤儿任务）。
- HTTP `PATCH /tasks/:id/status` 拒绝 `in_progress`（400，提示改为分派）。
- FSM 新增 `assigned → completed`：执行器尚未开工时接受聊天内的完成声明（仍过交付物闸门）。
- prompt 原则 11/12/15 与 `WorkOnTask` 提示词按此改写（去掉开工指引与旧工具名；新增“子任务只委派他人、自己步骤不建任务”）。

**分派语义**
- `corpit_create_task` / `corpit_create_subtask` 增加可选 `assignee`，创建即分派（`TaskManager.CreateTaskWithAssignee`：task.created 事件在分派后发布，编排器看到的就是已有承接人的交付，不再拆解）。
- 编排器双保险：`onTaskCreated` 跳过已有承接人的根任务；`decomposeTask` 发提示词前重读任务，已被分派则放弃（关闭 create-then-assign 微秒竞态窗口之外的主要路径）。
- 自派上限：agent 创建并分派给自己的未结任务最多 3 个（`CountSelfAssigned`）。
- 子任务=委派单元：父任务承接人建子任务必须指定他人（`assignee` ≠ 自己）；其他人（CEO 拆解流）可不指定。同名未结子任务去重（`ExistsOpenSubtaskTitle`）。

**执行生命周期补漏**
- 取消任务会停止在途执行：WorkCycleScheduler 订阅 `task.updated(cancelled)`，按 inflight 注册表取消该任务当前 run 的 context（cause=`errTaskCancelled`），run 记为 interrupted。
- 孤儿扫描：轮询除 assigned 外也扫 `in_progress` 且无 running run 的任务（跳过等子任务者）重新派发——补上“聊天抢先认领/触发丢失”造成的永久卡死。
- `get_task_result` 对 in_progress 无 run 的任务给出提示（等子任务 / 系统将自动重新执行）。
- 父任务执行提示词注入子任务标题、状态与最近一次 run 结果摘要（`subtaskNotes`，≤10 条、每条摘要 ≤200 字符）。
- `AllSubtasksCompleted` 把 cancelled 计为已结：一个被取消的子任务不再永久卡死父任务。
- 房间内 run 生命周期消息（started/succeeded/failed/interrupted/waiting_subtasks）改为 task 类型 + 结构化 meta（task_id/run_id/action），房间与看板可关联。

**遗留中的变化**
- eval：scripted 删除 K1（agent 手工开工已废止），K2 去掉 in_progress 工具步，M2 改为纯委派+确认断言。步骤驱动用例（S1–S4）属 P1a。
