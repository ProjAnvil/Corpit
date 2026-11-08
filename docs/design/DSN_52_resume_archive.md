# DSN_52 步骤级续跑、归档与撤销验收

> 状态：已实施（2026-11-08，未提交）
> 前置：[DSN_51](DSN_51_task_steps_review_chain.md)。P1b 范围按老板既定拍板：续跑人工触发、归档仅人类。

## 1. 决策

1. **续跑=保留进度重排队，重启=重置进度重排队**。ReAct 单循环下"从第 N 步继续"的实现是：步骤与已完成步骤的结果已落库（`task_steps.status/result`），`resume` 仅把 blocked 任务重新分派，下一次执行的工作提示词注入「已完成步骤及其结果（勿重做）」；`restart` 把步骤全部重置为 pending、清空 result 再分派。被中断的那一步自然重跑——副作用重复由「勿重做」提示与 agent 自理约束。
2. **归档是软隐藏**：`tasks.archived_at`，默认列表（看板、agent 的 list_my_tasks）排除已归档；步骤、执行记录、审计全部保留，`get_task_result` 仍可读。归档/取消归档/续跑/重启/撤销验收全部仅人类（`humanOnly` 守卫；agent 没有对应工具，HTTP 也只有人类前端在调）。
3. **放弃并归档一步完成**：非 completed/cancelled 状态归档必须 `abandon=true`，先走取消（停掉在途执行、级联子任务）再打归档标记。
4. **撤销验收**：`completed → in_review` 加入 FSM（仅人类入口；agent 工具 enum 不提供）。

## 2. 数据模型（corp V24 / 单库 V28）

- `task_steps.result TEXT NOT NULL DEFAULT ''`：done 步骤的结果文本（`corpit_update_plan` 的 steps[].result 可选字段）。
- `tasks.archived_at DATETIME NULL`。

## 3. 引擎（engine/task_p1b.go）

- `ResumeTask(ctx, id, actor)`：human only；blocked 且有承接人 → AssignTask（保留步骤与结果）。
- `RestartTask(ctx, id, actor)`：human only；步骤重置（标题保留、状态 pending、result 清空）后 resume。
- `ArchiveTask(ctx, id, actor, abandon)`：human only；幂等；非 settled 需 abandon（先 CancelTaskBy）。
- `UnarchiveTask` / `ReopenTask`（completed→in_review）：human only。
- `StepProgressNotes(ctx, taskID)`：渲染「Step progress so far (already done — do not redo)」段；executeWorkCycle 把它与 subtaskNotes 一起注入工作提示词。

## 4. 接口

- HTTP：`POST /tasks/:id/resume|restart|archive|unarchive`；`POST /tasks/:id/review` 增加 `decision:"reopen"`；`GET /tasks?archived=true` 只列已归档；Task DTO 加 `archived_at`。
- MCP：`corpit_update_plan` 的 steps 元素支持 `result`；无新增 agent 工具（P1b 动作全部仅人类）。

## 5. 前端（本轮前端实施）

看板头部「看板 / 已归档」切换（已归档只读 + 恢复按钮）；blocked 卡片「继续」（有步骤进度时）/「重新开始」（确认框）；completed 卡片「归档」、抽屉「放弃并归档」（非 settled）与「撤销验收」；列头「归档全部已完成」批量；抽屉展示步骤 result。

## 6. 验证

Go：`go test -race ./internal/...` 全绿（含 resume 注入 prompt、restart 重置、归档守卫、reopen 仅人类）；前端见实施报告。

## 7. 遗留

- 批量归档目前由前端循环单条调用（无批量端点）；任务量大时再加 `POST /tasks/archive-bulk`。
- 「继续」前列出中断步骤上次工具调用的确认（UIUX 提案）未做——数据已有（activity 接口），需要时前端补确认框。
- 步骤 result 无长度上限（注入 prompt 时截 200 字符，与子任务摘要一致）。
