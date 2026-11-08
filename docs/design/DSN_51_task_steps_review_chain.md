# DSN_51 任务步骤、验收链与活动流

> 状态：已实施（2026-11-08，未提交）
> 前置：[DSN_50](DSN_50_background_task_execution.md)（P0 修订含 §10）；产品决策见 [docs/research/20261108-kanban-todo-fusion-model.md](../research/20261108-kanban-todo-fusion-model.md) 与 [docs/research/20261108-room-visibility-kanban-ux.md](../research/20261108-room-visibility-kanban-ux.md)。
> 老板拍板（2026-11-08）：① agent 保持 ReAct，不做规划-逐步执行（否决 PM 方案 A）；待办=循环内一次工具调用，调用即落库。② 自派放开（含向下级），不可派平级。③ 新增"待验证"栏，由上一级主管（ReportsTo）验证。④ 看板任务名=详情入口，右侧房间跳转图标。

## 1. 决策

1. **ReAct 不变，同步靠"调用即落库"**：待办是 agent 工作循环内的一次工具调用（`corpit_update_plan`），这次调用本身写库并广播事件——不存在第二次"同步看板"的调用，也就不存在"agent 忘了同步"的失败模式。不引入规划阶段、不逐步驱动（每步一次 LLM 调用的 CoT 方案被否决）。
2. **完成 = 待验证**：agent 的完成声明（过交付物闸门后）一律进 `in_review`；`in_review → completed` 只能由验收人执行。验收人 = 承接人的 `ReportsTo`（CEO 的验收人是人类老板）。`in_review → assigned` = 退回重做（重新入队）。
3. **活动流来自审计日志**：不侵入 provider。`GET /tasks/:id/activity` 返回最近一次 run 开始以来承接人的 MCP 工具调用（audit_logs 已有，action=`mcp:<tool>`）；时间过滤在 Go 侧做（created_at 是秒级 UTC，SQL 比较会切错窗口）。
4. **F1 修复**：编排的根任务在子任务全部结算后从 created 交给 CEO（AssignTask）——CEO 的工作循环带着子任务结果做总结并声明完成，同样进待验证。不再直接写 completed（created→completed 是非法跳变）。

## 2. 数据模型

`task_steps`（corp V23 / 单库 V27）：

| 列 | 说明 |
|---|---|
| id / task_id (FK CASCADE) / run_id | 归属任务与写入时的 run |
| idx / title / status | 顺序 / 标题 / pending·in_progress·done（CHECK） |
| created_at / updated_at | |

整表替换语义（`ReplaceSteps` 事务内先删后插）；空列表不允许（清空不是计划）。

## 3. 引擎（engine/task_steps.go）

- `UpdateSteps(ctx, task, agent, steps)`：仅承接人可发布；1..10 步；标题必填；最多一个 in_progress；写入归属当前 running run；发 `task.steps_updated`（SSE 转发）。
- `ClaimCompletion(ctx, taskID, agentID)`：完成声明 → `in_review`（FSM 补 `assigned → in_review`；`assigned → completed` 保留给 HTTP 人工直通）。
- `ReviewTask(ctx, taskID, decision, actor, note)`：approve→completed / reject→assigned；验收人校验：human 恒可；agent 必须是承接人的 `ReportsTo`；承接人不能验收自己。房间收 `reviewed` 消息（task meta）。
- `TaskManager.SetAgentRepo`：验收链解析依赖（懒接线，缺省仅 human 可验收）。

## 4. 调度器与编排

- `settleCompletion`：交付物齐全也不再直写 completed——任务进 `in_review`，房间发 `run_awaiting_review`。缺交付物分支不变（同样 in_review，消息不同）。
- `onSubtaskCompleted`（F1）：全部子任务结算 → created 父任务 AssignTask 给 CEO（CEO 循环带 subtaskNotes 总结→声明→待验证）；已有承接人的父任务交给 `task.dependency_resolved` 路径，编排器只推进 stage。

## 5. 接口

**MCP**
- `corpit_update_plan(task_id, steps[{title,status?}])`：整表替换；调用即落库；响应回显发布后的清单。
- `corpit_review_task(task_id, decision, note?)`：主管验收（引擎侧链路校验）。
- `corpit_update_task_status`：completed 分支改为 `ClaimCompletion`（响应 status=in_review + note）。blocked 不变。
- `corpit_get_task_result`：返回 `steps`；hint 补 in_review（"Awaiting review…"）与 in_progress-无 run 分支。
- prompt：工具清单 +2；原则 16（主管验收）；WorkOnTask 提示词加"多步先发计划、持续更新"指引。

**HTTP**
- `POST /tasks/:id/review` {decision, note?, actor?}（actor 默认 human）。
- `GET /tasks/:id/activity`。
- `GET /tasks`、`GET /tasks/:id` 带 `steps`。

**SSE**：白名单 + `task.steps_updated`。

## 6. 前端（本轮由前端 agent 实施）

卡片：任务名=详情抽屉入口（整卡点击不再跳房），右侧房间图标按钮；步骤进度行（2/5 · 当前：xxx）；run 结果块移入抽屉；「审核中」列改名「待验证」，卡上「通过/退回」；blocked 保留「重试」。新组件 TaskDetailDrawer（步骤/runs/活动/操作）。房间页顶部"进行中"实时条（running 任务 + 步骤 + 跳转看板）。

## 7. 行为变更

- agent 自报完成不再直接 completed——一律待验证。测试断言全部随之更新（engine 9 处、eval K2）。
- 编排根任务不再卡死在 created（F1），但终点是"CEO 总结→待验证→人类验收"，不是自动 completed。
- eval：K2 终态改 in_review；新增 S1（发计划）、S2（更新进度）、S3（完成→待验证→approve→completed）；K1 已于 P0 删除。

## 8. 验证

- go test -race ./... 全仓（见提交说明）；make test-eval-harness 全绿（含 S1–S3）。
- 前端 type-check / 单测 / E2E 见前端实施报告。
- 注意：agent 包 prompt 格式化计数（%s 与 t() 配对）由编译保证，改文案必须同步两端。

## 9. 遗留

- 步骤级续跑（P1b）：从首个未完成步骤继续，需把每步结果也落库（当前 task_steps 只有状态）；「继续/重新开始」按钮与确认。
- 归档（archived_at 软隐藏，仅人类）未做——P1b。
- 活动流按 run 时间窗取最近 20 条，无节流合流（UIUX 的 ≥2s 节流留给前端消费侧）。
- 撤销验收（completed→in_review 回退）未提供。
