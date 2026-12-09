# DSN_54 任务的自主流转：认领、自动审核、去人工闸门

> 状态：已实施（2026-12-09，随 v0.2.0 发布）
> 前置：[DSN_50](DSN_50_background_task_execution.md) 后台执行、[DSN_51](DSN_51_task_steps_review_chain.md) 步骤与验收链、[DSN_53](DSN_53_capability_authorization.md) 能力授权。
> 产品判断：Corpit 是 OPC（one person company）。人类下订单，agent 组织、执行、验收。人只在三处出现：下单、顶层验收、异常裁决。

## 0. 结论

Task 模块现有两处死锁、三处人工闸门。改造后：

1. **看板是任务池**：无主任务由 agent 认领，不再由编排器轮询派发。
2. **审核自动落到主管**：进入 `in_review` 即唤醒 `ReportsTo`，主管自己 approve/reject。
3. **删除计划审批**：`await_approval` 无前端入口，是死锁。
4. **blocked 自愈**：失败自动重排队一次，超限才叫人。

不新增数据表，不新增阶段机。新增 2 个工具、1 个事件、1 个提示词分支。

## 1. 现状（代码为准）

| 环节 | 代码位置 | 现状 | 问题 |
|---|---|---|---|
| 建卡 | `handlers.go:1044` `POST /tasks`；`mcp/tools_task.go:18` `corpit_create_task` | 人建卡必须带 `room_id` | 人必须选房间 |
| 拆解 | `task_orchestrator.go:233` `decomposeTask` | 根任务无主 → 提示 CEO 拆子任务 | 合理，保留 |
| 组队 | `task_orchestrator.go:289` `assembleTeam` | 把**全部非 CEO** agent 拉进房间 | 与任务无关的人被拉入 |
| 审批 | `task_orchestrator.go:316`：`RequireApproval` 默认 true → `StageAwaitApproval` | 只能 `POST /tasks/:id/approve`，前端无调用 | **死锁：任务永久停在 await_approval** |
| 派发 | `task_orchestrator.go:327` `assignSubtasks` | 轮询取模分配，与职能无关 | 拆解结果乱派 |
| 执行 | `work_cycle_scheduler.go:479` `executeWorkCycle` | assigned → in_progress → `WorkOnTask` → 交付物闸门 | 合理，保留 |
| 验收 | `task_steps.go:95` `ReviewTask` | 人点「通过/退回」；agent 只有主动调 `corpit_review_task` 才能验收 | **无人通知主管 → 实际全部由人验收** |
| 恢复 | `task_p1b.go:17` `humanOnly` | blocked 只能人点「继续/重新开始」 | 人成了重试按钮 |
| 授权 | `capability.go:139` IC 无 `task.assign` | IC 不能认领，只能被派 | 与「池 + 认领」冲突 |

第二处死锁：`work_cycle_scheduler.go:668` 完成后一律进 `in_review`，而没有任何代码通知验收人。任务停在「待验证」，等人点按钮。

结论：现在的「human in the loop」不是设计选择，是两处遗漏——审批无入口、验收无通知。

## 2. 目标形态

```
人类下单（房间/看板）
   └─ 根任务无主 ──► CEO 拆解（子任务带 assignee）
                          ├─ 有 assignee ──► assigned ──► 执行 ──► in_review ──► 主管审核
                          └─ 无 assignee ──► 池 ──► agent 认领 ──► 同上
                                                                    └─ 退回 ──► assigned（自动重跑）
                                                                    └─ 通过 ──► completed
CEO 自己的任务：审核人 = 人类。全链收敛到人一次。
```

职责重划：

- **人类**：下单、CEO 任务验收、blocked 超限裁决、归档。不再逐卡验收。
- **管理层（CEO/VP/Manager）**：拆解、指派、审核下属、退回。
- **IC**：认领、执行、发计划、自报完成。

## 3. 改动

### 3.1 删除计划审批（P0）

- 删 `OrchestrationStage` 的 `await_approval`，删 `ApprovePlan` / `RejectPlan`。
- 删路由 `api.Post("/tasks/:id/approve"|"/reject")` 与 `OrchestrationConfig.RequireApproval`。
- 流程改为：`decompose → assigning → executing`。
- 理由：计划已经物化为看板上的子任务卡。人改卡、删卡、改承接人，比批准一个抽象计划更直接，也更少一层状态。

### 3.2 拆解即指派，不组队（P0）

- 删 `assembleTeam`（全量入房）与 `assignSubtasks`（取模轮询）。
- 拆解提示改为：每个子任务必须给 `assignee`；给不出人的子任务留空，进池。
- 房间成员由 `AssignTask` 自然增长（`task.go:192` 已把承接人加入任务房）。
- 一个任务需要谁，就是它的承接人；其余人不进房。

### 3.3 池与认领（P1）

新工具（`mcp/tools_task.go`）：

| 工具 | 能力 | 语义 |
|---|---|---|
| `corpit_list_open_tasks` | `core` | 列本 corp 无主 `created` 任务：id / title / priority / room / 申请条件。可选 room 过滤 |
| `corpit_claim_task` | `core` | 认领：校验 `status=created`、`assigned_to` 为空、认领人是本 corp agent；写 assignee + `assigned` |

认领复用 `AssignTask`，因此 `task.assigned → dispatch` 链路不变，执行侧零改动。

触发（`work_cycle_scheduler.go` 轮询内）：

- 每轮扫一次池。池版本 = 未认领任务数与最新 `updated_at` 的组合。
- 池版本变化时，对「空闲、有槽位、同版本未提示过」的 agent 发一次认领提示，内容含池快照与「不合适就回 none」。
- 池为空或版本未变不提示。`none` 不写库。
- 认领提示走 `rt.Chat`，占 agent 槽位，不写 task run（它不是执行尝试）。

替代方案（记录，不推荐）：打开现有 `WorkCycleConfig.AutoAssign`，用 `selectBestAgent` + `RoleMatch` 自动分配。零 token 成本，但派发判断回到系统侧，与「看板认领」的产品语义相反。

### 3.4 审核自动派发（P1）

- 新增 `EventTaskReviewRequested`，载荷 `task_id` / `reviewer` / `assignee`。
- 三处进入 `in_review` 的位置统一发事件：`task_steps.go:88` `ClaimCompletion`、`work_cycle_scheduler.go:656` 与 `:668`。
- 审核人解析：`assignee.ReportsTo`。为空（VP 直挂人类）或 assignee 是 CEO → `reviewer=human`，不派 agent。
- 派发方式复用人 mention 机制，不新建调度器：
  1. `JoinRoom(task.RoomID, reviewer)`（幂等）；
  2. 在任务房发一条系统消息：`@<reviewer> 任务「X」已提交，等待你验收。task_id=...`；
  3. 现有 mention 唤醒 `invokeAgent`，主管调 `corpit_get_task_result` 看 run 报告与步骤，再调 `corpit_review_task`。
- `checkReviewer`（`task_steps.go:134`）已是硬校验：承接人不能审自己，非主管不能审。提示词只负责让主管知道要审。
- 前端「通过/退回」保留为人工覆盖，卡片增加「审核人：X」。
- 拒收 → `assigned` → 现有 dispatch 自动重跑，报错/意见进 `subtaskNotes` 与 `StepProgressNotes`。

### 3.5 blocked 自愈（P2）

- `WorkCycleScheduler` 发现 `blocked` 任务时，读最近 runs：连续失败次数 < 1 则直接 `AssignTask(self)` 重排队，错误原因作为提示词上下文。
- 超过阈值：房间发消息 @ 主管，主管可 `corpit_assign_task` 换人或取消。`AssignTask` 已允许 `blocked → assigned`。
- 人工「继续/重新开始」保留（`task_p1b.go` 不改）。

### 3.6 前端

- `TasksView.vue`：「待处理」列内区分「待认领」（无 assignee）与「已指派」。
- 卡片显示审核人（`in_review` 时）。
- 「通过/退回」文案改为「人工覆盖」，保留功能。

## 4. 影响面

- 后端：`task_orchestrator.go`（-120 行左右：删 assembleTeam / assignSubtasks / await_approval）、`work_cycle_scheduler.go`（+ 池扫描、+ 审核请求、+ 重试判定）、`mcp/tools_task.go`（+2 工具）、`api/server.go`（-2 路由）、`eventbus.go`（+1 事件）。
- 数据：无迁移。
- 前端：`TasksView.vue` 文案与标识。
- prompt：`WorkOnTask` 第 3 条改为「完成后等主管验收」；拆解提示加强制 assignee。

## 5. 风险

1. **认领提示的 token 成本**。去抖收敛为「池版本变化 × 空闲 agent」，池空不提示。仍可能一天数十次短提示；相对人工盯板可接受。
2. **主管审核的质量**。主管只看 run 报告、步骤、交付物闸门结果。交付物存在性是硬校验，主管判断的是「做对没有」。低质量审核会退化为人情通过；缓解手段是退回理由必填（当前 note 可选，建议 reject 时必填）。
3. **审核环**。主管审下属；主管自己的任务由上级审；CEO 由人类审。链条有限，不成环。`checkReviewer` 阻断自审。
4. **认领抢单**。多人同时认领同一卡：`ClaimCompletion` 式的 CAS 写（`UpdateStatusExpected`）保证只有一人成功，失败者收到「已被认领」。

## 6. 不做

- 不加意图识别层或任务分类器。
- 不加优先级竞价、认领评分、新表。
- 不改执行引擎（ReAct + `WorkOnTask` 保持不变）。

## 7. 实施顺序

1. P0 删审批死锁 + 删组队/轮询派发（纯删除，行为可验证：根任务不再卡 await_approval）。
2. P1 审核请求事件 + mention 唤醒（验证：完成任务后主管 agent 自动验收）。
3. P2 池工具 + 认领 + 池扫描（验证：无主子任务被空闲 agent 认领并执行）。
4. P3 blocked 自动重试一次。
5. 前端标识与文案。
