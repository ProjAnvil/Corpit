# 调研：看板 × 待办融合模型与同步保证（2026-11-08）

> 起因：老板推翻了上一轮的两条结论，并追加了三条约束：
> ① 后台执行（即 DSN_50 的 run）要能在聊天室看到，并能看出归属；
> ② 待办要能在聊天室看到：待办是什么、谁在做什么；
> ③ run 就是子代理，看板给人看"agent 在做什么"，不一定展示执行记录；
> ④ 待办是看板任务的一部分（步骤），看板和待办要融合；
> ⑤ **【最高优先级】步骤和状态必须由执行框架确定性地同步到看板，不能依赖 LLM 自觉调用工具**；
> ⑥ 应用重启后步骤能否恢复；
> ⑦ 看板任务要能归档，倾向由人来做。
>
> 前置文档：[DSN_50](../design/DSN_50_background_task_execution.md)（已实施，未提交）、[20261108-task-todo-background-job-model.md](20261108-task-todo-background-job-model.md)（下称"上一轮"）。本文只做调研和规格，不改代码。交互和视觉由 UI/UX 那边并行调研，本文只定义产品语义和接口契约。
>
> 标注约定：【事实】= 已读代码确认，file:line 以当前未提交的工作区为准；【推断】= 由代码路径推出，没有跑用例复现；【假设】= 需要数据验证。

## 0. 结论

1. **怎么融合**：待办就是看板任务的**步骤清单**，存在新表 `task_steps`，挂在任务上。它不是独立功能，也不复用子任务。卡片上显示"2/5 · 正在：xxx"，聊天室里显示计划和实时进度。
2. **怎么保证同步（硬约束）**：推荐 **A 为主、D 为辅**。
   - A：每次执行先由框架发一次不带工具的规划调用，拿到步骤 JSON；解析失败就降级为 1 个步骤。然后框架逐步驱动执行，每步一次调用，步骤状态在调用前后由框架写库。
   - D：用 langchain 的 `WrapToolCall` 观察每次工具调用，提供"此刻在调什么工具"的实时活动。
   - C（给 agent 一个写步骤的工具）**不做**；B 不单独采用，只作为 A 解析失败时的降级。
   - 能保证的是一条下限：不管 LLM 有没有调用任何 corpit 工具，每次执行都**必有** ≥1 个步骤、完整的状态流转和房间里程碑消息。LLM 只影响步骤拆得粗还是细。
3. **任务状态只有一个写入方**：状态只由框架（调度器认领、结算）和人写。agent 不能再把自己的任务改成进行中或已完成，只能声明受阻；任务创建者可以验收。聊天回合只负责确认、登记和分派，执行一律走 run。
4. **run 就是子代理**：分派一项任务就是调用承接人的执行代理，不需要新增 dispatch 工具。给 `create_task` / `create_subtask` 加 `assignee` 参数，让"建任务并分派"一步完成。卡片上不再突出 run，run 的报告、错误和历史收进任务详情。
5. **聊天室里能看到什么**：只有里程碑写成消息（开始执行并附计划、报告和结局、失败、中断），消息带 task_id / run_id / agent_id，点击可跳到看板。步骤变化和工具活动只在实时条里显示（走 SSE），不写成消息刷屏。
6. **重启恢复**：在 A 方案下每一步的结果都会落库，所以**可以按步骤续跑**：从第一个没完成的步骤继续；被中断的那一步重跑，步骤内部的中间状态无法恢复。续跑由人在看板上点"继续"触发，启动时不自动续跑；"重新开始"作为显式选项保留。
7. **归档**：只由人做。归档是一个可见性标记（`archived_at`），不是新的任务状态，也不删数据。completed / cancelled 可以直接归档；其他状态用"放弃并归档"一步完成。支持批量和撤销。默认不自动归档，只给提示。
8. **上一轮 M1–M8 的处理**：M2、M3、M7、M8 保留并升级，其中 M8 升到 P0；M1 部分被取代（现在允许自派）；M4 撤销；M5、M6 不变。另外新增"状态单写者""取消即停止""房间里程碑"等 P0 项。
9. **排期**：
   - P0：契约和正确性，共 6 项，DSN_50 提交前完成，不需要数据库迁移。
   - P1a：步骤融合、观察钩子、房间实时条、归档、eval。
   - P1b：续跑、详情抽屉。
   - P2：自动归档和自动续跑的开关、聊天回合的副作用治理、后台命令作业。

## 1. 哪些上一轮结论被取代

| 上一轮结论 | 本文 | 处理 |
|---|---|---|
| §0.3、§2 Q1：看板不承载待办 | 看板以"步骤"形态承载待办（卡片进度、任务详情、房间），步骤不会变成独立卡片 | **取代** |
| §1.2、§4：待办挂在 run 下（`corpit_update_plan` 工具 + `task_runs.plan` 列，run 结束即冻结） | 步骤挂在任务下（`task_steps`），由框架写入，跨 run 延续（续跑要用） | **取代** |
| §1.2：卡片显示 run 的徽标和结果文本 | run 收进任务详情；卡片改为显示步骤进度和当前活动 | **取代** |
| §2 Q3、M1：不允许"为了放到后台而派给自己" | 允许 `create_task(assignee=自己)`，含义是调用自己的执行代理，需老板确认并设上限；仍然不允许为步骤建任务或子任务 | **部分取代** |
| M4："后台"一词只留给作业 | 老板就把 run 叫"后台作业"，沿用他的说法；将来如果有 OS 进程类作业，叫"后台命令" | **撤销** |
| M2、M3、M7、M8 | 保留，理由和范围有更新，见 §8 | 修订 |
| §6 术语表里的"待办 / 计划 plan" | 改叫"步骤 step"；"待办"只指任务的步骤清单 | 修订 |
| §4 后台作业放 P2 及其立项条件；M5；M6；§5 F1–F4；DSN_50 主体（上一轮 §3.1） | 不变 | 保留 |

## 2. 融合后的概念模型

### 2.1 三个层次

| | 看板任务 task | 步骤 step（= 待办） | 执行 run（= 一次子代理调用） |
|---|---|---|---|
| 是什么 | 对老板的承诺：谁做、交付什么、谁验收 | 承接人完成这项承诺的计划，每步一行 | 承接人的执行代理做的一次尝试 |
| 谁创建 | 老板、agent（create_task / create_subtask）、编排器 | **只有框架**，内容来自规划调用的输出；解析失败降级为 1 步 | 只有调度器 |
| 谁能改 | 状态由框架和人改；agent 只能声明受阻，创建者可以验收 | 只有框架（逐步推进，或根据步骤尾注修订计划） | 只有调度器 |
| 老板在哪看 | 看板卡片 | 卡片进度、房间实时条、任务详情 | 任务详情（报告、错误、历史） |
| 存在哪 | `tasks` | `task_steps`（新增） | `task_runs`（DSN_50） |
| 重启后 | 不受影响 | 已完成的步骤保留，可以续跑 | 运行中的 run 标为 interrupted |

后台命令作业（上一轮 §4，P2）立项后挂在步骤下面，在房间实时条里显示归属。

run 和步骤的关系：每个步骤记录最近一次执行它的 run（`run_id`）；run 的报告由框架用各步结论拼装，不再依赖 agent 自己总结。一次 run 可能只执行了部分步骤（因为挂起或中断），之后续跑的 run 接着执行剩下的步骤。

### 2.2 步骤用什么数据形态

| 方案 | 优点 | 致命问题 | 结论 |
|---|---|---|---|
| 复用 `tasks` 表，加 `kind='step'` | 能复用状态机、事件、列表接口 | ① 父任务完成门按 parent_id 统计（task_repo.go:235-247），步骤会被当成子任务；调度器在步骤做完之前判定父任务"未就绪"（work_cycle_scheduler.go:291、322-329），任务会被自己的步骤卡死【推断】。② 每建一步都会发 `task.created`（task.go:111-115），触发编排器和看板刷新。③ 所有列表查询都要补 kind 过滤，回归面大。④ 7 个状态的状态机对步骤是多余负担 | 不采用 |
| 在 `tasks` 上加一个 JSON 列 | 最省事 | 每次改动都要整行重写；无法按步骤查询；活动记录和续跑证据没有地方挂 | 不采用 |
| **新表 `task_steps`** | 和任务表隔离；状态集简单（pending / in_progress / done / skipped / failed / interrupted）；能按步骤挂结果和活动 | 多一张表和一个仓储 | **采用** |

### 2.3 步骤和子任务的关系

| | 子任务 subtask | 步骤 step |
|---|---|---|
| 定义 | **委派单元**：把一部分工作交给另一位同事 | 承接人自己要做的步骤 |
| 承接人 | 父任务承接人在执行中创建子任务时，必须指定别人（P0-4）；CEO 编排拆出来的子任务先不指定，由编排器在老板审批后分派 | 没有单独的承接人，就是父任务的承接人 |
| 有没有自己的 run 和卡片 | 有 | 没有 |
| 和父任务完成的关系 | 子任务全部完成才放行 | 参与结算，规则见 §2.5 |
| 从哪来 | agent 在某个步骤里调用 `create_subtask(assignee=…)` | 框架根据规划输出写入 |
| 两者怎么配合 | 一个步骤里可以创建子任务。创建了子任务的步骤做完后，本次执行挂起；子任务全部完成后，从下一步续跑（§10.2） | |

不把两者合并的原因：状态机、父任务完成门、编排器、调度器都是围绕 `tasks` 表建的【事实】。步骤一旦并进去，这些机制都得区分两类行。

### 2.4 谁能读写什么

| 角色 | 步骤 | 任务状态 |
|---|---|---|
| 框架（调度器 / 逐步驱动器 StepDriver） | 唯一的写入方 | 认领为 in_progress；结算为 completed / in_review / blocked |
| 承接人 agent | 只能通过规划输出和步骤尾注间接影响，没有写步骤的工具 | 只能声明 blocked，并写明原因 |
| 创建者 agent | 只读（`get_task_result`） | 可以把 in_review 的任务验收为 completed，或用 assign 退回返工 |
| 其他 agent（同房间成员） | 只读 | 无权限 |
| 老板（UI） | 只读 | 任意合法跳转，只有 in_progress 例外（开始执行要通过分派，P0-2）；取消、归档、继续、重新开始 |

### 2.5 任务怎样算完成（框架结算，按顺序判断）

1. 任务已经不在 in_progress（比如被取消，或已声明受阻）→ 保持现状态。
2. 步骤尾注声明了 blocked → 转 blocked，附上原因。
3. 还有没完成的子任务 → 保持 in_progress 等待。最后一个子任务完成时会触发续跑，沿用 DSN_50 已有的 `task.dependency_resolved` 路径。
4. 还有没完成的步骤（正常情况下只会因为执行预算用完）→ 转 blocked。
5. 声明的交付物缺失 → 转 in_review（沿用现有逻辑，work_cycle_scheduler.go:553-565）。
6. 以上都不满足 → 转 completed。

"所有步骤完成"是必要条件，交付物闸门是硬校验，两者都由框架判断；agent 自己报完成不再是一条有效路径。需要注意：没有声明交付物的任务，闸门会直接放行（harness.go:56-58）【事实】，也就是说只要执行成功跑完，任务就算完成。目前唯一能把这种任务结算为"没完成"的信号，是步骤尾注里的 blocked（见 F7）。

## 3. 同步保证

### 3.1 现状：哪些环节已经确定，哪些靠 LLM

| 环节 | 现状 | 确定性 |
|---|---|---|
| 认领：assigned → in_progress | 调度器用 CAS 认领（work_cycle_scheduler.go:433-440） | 确定 |
| 结算：completed / in_review / blocked | 由调度器结算（:497-569）；重启时由恢复扫描处理（task_run.go:83-119） | 确定 |
| agent 改状态 | MCP `update_task_status` 允许改成 in_progress / in_review / completed / blocked，而且不校验调用者和任务的关系（tools_task.go:116-156）；WorkOnTask 的提示词还要求 agent 自己改成 in_progress 和 completed（runtime.go:591-596） | 靠 LLM，并且和框架双写 |
| 聊天回合里推进任务 | 原则 11/12 要求 agent 在聊天里查看板、改成 in_progress（prompt.go:372-373）；聊天回合抢先认领后，调度器会让出（work_cycle_scheduler.go:435-439），这个任务就没有 run | 靠 LLM，会产生孤儿任务 |
| 步骤 / 待办 | 不存在 | — |
| 执行过程中做了什么 | 只有最终报告。只有 corpit 自己的工具会写审计（mcp/server.go:276、642、442-451），而且审计表没有 run_id（migrations.go:279-288）。外部 MCP 工具不经过 Corpit 的包装（langchain_mcp.go:45-83，langchain.go:395） | 没有记录 |

### 3.2 关键技术事实

- **每次调用都是无状态的**：`QuerySync` 每次都新建一个 agent（langchain.go:448），输入只有一条 Human 消息（langchain.go:452、langchain_convert.go:78-79）。`ChatWithDetails` 只取文本块和思考块，工具调用轨迹直接丢弃（runtime.go:162-186），也没有配置 checkpointer【事实】。所以多次调用之间要共享的上下文，必须由框架显式拼进提示词。
- **有一个统一的观察点**：langchain-golang v0.12.4 支持 `WrapToolCall` 中间件（langchain/agents/functional.go:101、147-148），ToolNode 用调用方传入的 ctx 执行工具（langchain/tools/tool_node.go:397）。corpit 工具（经 bridgeHandler，mcp/server.go:617）和外部 MCP 工具在同一个 ToolNode 里执行，所以在 `newLangChainAgent`（langchain.go:404-410）挂一个中间件就能覆盖所有工具【事实】。中间件能否从 ctx 里读到 run 和 step 的上下文属于【推断】，需要先写单测确认 ctx 确实一路透传。
- **已有不带工具的调用先例**：`DecideReply` 就是一次不带工具的决策调用（langchain.go:419-428）【事实】。规划调用照这个方式实现，规划阶段就不会产生副作用。
- **已有 JSON 提取函数**：`provider.ExtractAllJSONObjects`（json_extract.go:26）【事实】。

### 3.3 四个方案的对比

| | A 框架逐步驱动 | B 单次调用，事后解析 | C 工具优先，框架对账 | D 观察工具调用 |
|---|---|---|---|---|
| 步骤从哪来 | 规划调用输出的 JSON，解析失败降级为 1 步 | 最终回答里附带的清单 | agent 调用 `update_task_steps` 上报 | 不产生步骤，只记录活动 |
| 确定性 | 步骤一定存在；状态流转和结果写入全由框架完成 | 只在执行结束后确定 | 实时部分靠 LLM，结束时才确定 | 确定 |
| 实时进度 | 有，步骤级 | 没有 | 靠 LLM 是否上报 | 有，工具调用级 |
| LLM 调用次数 | 1 次规划（不带工具）+ N 次步骤 | 不变 | 不变 | 不变 |
| 能否按步骤续跑 | 能，每步结果都已落库 | 不能 | 部分能，取决于 agent 有没有上报 | 不能，但能提供"之前执行过什么"的证据 |
| 主要风险 | 成本上升；步骤之间损失上下文；计划可能僵化 | 没有进度；计划可能是事后编出来的 | 两个写入方会冲突；agent 不调用就什么都没有 | 噪音多；记录的是活动，不是计划 |
| 实现量【假设】 | 约 6 人日 | 约 1 人日 | 约 2 人日 | 约 2 人日 |

### 3.4 推荐：A 为主，D 为辅，B 作降级，C 不做

- **A** 回答"待办是什么、做到第几步"。在不依赖工具调用的前提下，只有它能给出步骤级的实时进度，并支持续跑。
- **D** 回答"此刻正在做什么"。它不增加 LLM 成本；同时能为续跑提供证据：中断之前已经执行过哪些工具调用（§6.3）。
- **B** 不单独采用。在 A 中，如果规划结果解析失败，就降级为 1 个步骤"完成任务：{标题}"，这一步的结果就是最终回答。
- **C 不做**。写步骤的工具会成为第二个写入方，状态冲突就得对账；而且硬约束本来就要求不依赖工具调用。

**能保证到什么程度**：框架保证一条下限——至少 1 个步骤、完整的状态流转、房间里程碑消息；LLM 只影响步骤的粒度和质量。这条下限要写成验收用例：一个从不调用任何 corpit 工具的 agent，执行完后看板也必须完整（用例 S1，见 §10.8）。

### 3.5 A 方案的成本和风险

| 项 | 分析 | 缓解办法 |
|---|---|---|
| 调用次数 | 每次执行 = 1 次规划 + N 次步骤（N≤8）。每次步骤调用都要重发系统提示词（静态模板约 5.5k 字符，prompt.go）和 32 个 corpit 工具的 schema，固定开销大约变成原来的 N+1 倍【推断】 | 规划调用不带工具；步数上限 8；只有 1 步的任务只多 1 次不带工具的调用 |
| 总 token | 工具循环里每一轮模型调用都会重发累积的历史。拆成步骤后，每步都从较短的上下文开始，长任务的总 token 可能持平甚至下降【推断】 | P1 上线前用真实模型的 eval 对比每次执行的 token 和耗时。`provider/metrics.go:88-105` 有按 provider 统计 token 的接口，但是否已接线需要核实【假设】 |
| 步骤之间的上下文 | 调用无状态，下一步只能看到前面各步的结论摘要和工作目录里的文件 | 步骤提示词带上完整计划、已完成步骤的结论（每步 ≤2000 字符）和工作目录说明；要求每步结束时写结论 |
| 计划僵化 | 执行中途发现计划不对 | 步骤尾注可以增删后续步骤，总数不超过 10；尾注解析失败时按"本步已完成"处理 |
| 计划质量 | 把简单任务拆得过细 | 允许只有 1 步；真实模型 eval 统计步数分布和解析成功率（目标 ≥95%【假设】） |
| 时长 | ThinkTimeout 的含义从"每次执行"变成"每步"，需要新增一个单次执行的总预算 | 每步沿用 10 分钟，总预算 30 分钟【假设】，都做成可配置 |

### 3.6 聊天回合怎么保证同步

| 问题 | 方案 | 优先级 |
|---|---|---|
| 聊天里推进任务 | **执行一律走 run**。聊天只负责确认、登记（`create_task` 带 assignee）和分派；任务状态和步骤只在 run 里由框架写 | P0（契约） |
| M2 孤儿任务，以及其他"in_progress 但没有 run"的情况 | ① MCP 去掉 in_progress（P0-2）。② HTTP `PATCH /tasks/:id/status` 拒绝 in_progress，开始执行只能通过分派（P0-2）。③ 轮询兜底扩大范围：除了 assigned，还派发"in_progress、没有 running run、子任务都已完成、且不在执行中集合里"的任务，认领由 run 行完成。这同时覆盖三种情况：进程在认领（:435）和 StartRun（:447）之间崩溃；依赖完成时承接人正忙（F12）；人工误改出来的孤儿（P0-3）。④ hint 增加对应分支（P0-3） | P0 |
| agent 在聊天里直接动手做了事，没有登记任务 | 无法确定性地进看板。P2：观察钩子在聊天回合也生效，有副作用的工具调用在房间里留一行活动。更强的做法是聊天回合不提供有副作用的工具，这需要老板决定 | P2 |
| 老板在聊天里交代工作 | 确定性的路径是老板自己建任务。现在前端没有新建任务的入口（client.ts 里没有 createTask）【事实】，P1b 补上 | P1b |

### 3.7 对 eval 的影响

scripted 用例目前在聊天回合里通过工具调用驱动任务状态（cases_opc.go：K1 在 54-94 行、K2 在 96-149 行、M2 在 278-333 行），并且 harness 把 WorkCycle 停掉了（scripted_eval_test.go:81-88）【事实】。新机制下状态由 run 驱动，这些用例要改成在 run 上执行。脚本规则是按提示词子串匹配的（scripted_provider.go:49-63），所以规划和步骤的提示词必须带固定的标记。具体改法见 §10.8。

## 4. run 就是子代理

| 问题 | 建议 | 理由 |
|---|---|---|
| 看板上要不要显示 run | 卡片去掉 run 徽标和结果文本，改为显示步骤进度、当前步骤和实时活动。run 的报告、错误和历史放进任务详情抽屉（P1b）。P0 期间先不动，因为步骤上线之前，徽标是卡片上唯一的"执行中"标识 | 老板说看板是给人看 agent 在做什么的；而且"执行完成"徽标和"已完成"列表达的是同一件事 |
| 要不要加一个显式调用的工具（如 `corpit_dispatch_task`） | **不加**。分派本身就是调用子代理；给 `create_task` / `create_subtask` 加 `assignee` 参数，"建任务并分派"一步完成 | 再加一条触发路径会带来重复触发和更多边界情况；assign 已经覆盖了首次分派和重新入队 |
| 子代理的结果怎么回到调用方 | 报告以承接人的名义发到任务房间（调用方一般就在这个房间里），同时写入 run；调用方用 `get_task_result` 查询 | 沿用现有机制 |
| 自派 | 所有层级都可以 `create_task(assignee=自己)`，含义是登记一项交付并交给自己的执行代理去做；每人同时未结束的自派任务最多 3 个；`create_subtask` 仍然不能派给自己 | 老板说 agent 应该能调用子代理执行任务。IC 目前没有 ActionAssign 权限（permission.go:81-82），所以工具里要对"派给自己"单独放行【需老板确认】 |

## 5. 聊天室里的可见性（产品语义）

### 5.1 哪些事件进房间

| 事件 | 写成消息吗 | 发送者 | 内容 | 优先级 |
|---|---|---|---|---|
| 开始执行（P1 起附带计划） | 是 | system | "{承接人} 开始执行「{任务}」"；P1 起改为"…，计划 4 步：①…" | P0 / P1 |
| 续跑 | 是 | system | "{承接人} 从第 k 步继续「{任务}」（由 {触发人} 发起）" | P1b |
| 计划调整 | 是 | system | "{承接人} 调整了计划：新增 1 步 / 去掉 1 步" | P1 |
| 步骤开始、完成 | **否**，只在实时条和卡片上显示 | — | — | P1 |
| 工具活动 | **否**，只在实时条上显示，有节流 | — | "正在：write_file hello.py" | P1 |
| 执行完成 | 是 | **承接人** | 报告正文 + 结局（已完成 / 待审核：缺少 xx / 等待 N 个子任务 / 受阻：原因） | P0 |
| 执行失败 | 是 | system | "{承接人} 执行「{任务}」失败：{错误}。任务已受阻，可以在看板上重试" | P0 |
| 执行中断（重启、停止或取消） | 是 | system | "…执行被中断（{原因}）" | P0 |
| 归档 | 否 | — | 这是看板上的操作，不进房间 | — |
| 后台命令作业（将来） | 开始和结束时写 | system | "{承接人} 启动了后台命令…（属于「任务」第 k 步）" | P2 |

规则：

- 写成消息的里程碑统一用现有的 `MessageTypeTask` 加 metadata，发送接口是 `SendTaskMessage`（message_types.go:82，元数据结构在 :12-17）。这套机制目前只有一个调用方，就是生产环境走不到的回退工具集（task_tools.go:120）【事实】；前端已经能渲染 task 类型的消息（MessageBubble.vue:33、218）。
- **system 发的里程碑不会触发 agent 回复**：两个调度器都会跳过发送者是 system 的消息（event_scheduler.go:277-280、auto_chat_scheduler.go:336-339）【事实】。报告仍以承接人的名义发送，保持现在"同事能看到报告并回应"的行为。
- 正常情况下每次执行最多写 2 条消息（开始 + 计划一条，结束一条）；失败或中断时同样是 2 条。

### 5.2 怎么标归属

metadata 里固定带 `agent_id`。消息正文由服务端用 `AgentDisplayName`（chatroom.go:272-277）填入显示名，这样 agent 改名或离职后，历史消息仍然看得懂。前端按 `metadata.agent_id` 显示头像和名字，发送者是 system 的消息也一样。

### 5.3 从房间跳到看板

metadata 里带 `task_id`。点击消息打开 `/tasks?task=<id>`，看板定位并高亮这张卡片（P1b 起直接打开详情）；已归档的任务也要能打开详情，链接不会失效。目前只能从看板跳到房间（TasksView.vue:123、220），看板不读路由参数【事实】。

### 5.4 实时条（P1）

房间顶部显示"进行中 (n)"，列出本房间里三类任务，每行带承接人的显示名，点击跳到看板：

- assigned：排队中；
- in_progress：第 k/n 步、当前步骤、最近一次工具活动；
- blocked：受阻原因。

数据来源：首屏用 `GET /rooms/:id/active-work`，之后靠 SSE 增量更新。实时条和现有的"思考中"指示（stores/thinking.ts）分开显示，这也回应了上一轮 M7① 提的"执行状态和聊天状态要分开"。

## 6. 重启恢复

### 6.1 现状【事实】

- 启动时 `RecoverInterruptedRuns` 把仍是 running 的 run 标为 interrupted，把 in_progress 的任务转为 blocked，并在房间发系统消息（task_run.go:83-119）。
- 重试就是重新分派（blocked → assigned，task_repo.go:35），新 run 从头开始执行。WorkOnTask 的提示词只有任务 ID、标题和描述（runtime.go:586-598），不包含上一次的报告。
- 执行轨迹没有持久化：调用是无状态的，工具轨迹被丢弃，也没有 checkpointer（§3.2）。审计只记录 corpit 自己的工具，而且不关联 run。房间消息是持久化的，但那是聊天记录，不是执行上下文。
- 结论：**目前做不到恢复**，只能从头重跑。

### 6.2 按步骤续跑（前提是采用 A）

| 维度 | 设计 |
|---|---|
| 能恢复到什么粒度 | 步骤。已经完成的步骤（结论已落库）不会重跑；被中断的那一步从头重跑；步骤内部的状态（推理过程、还没写盘的中间结果）无法恢复 |
| 续跑时的上下文 | 新开一个 run（mode=resume），加载当前版本的计划、已完成步骤的结论和子任务的结果，从第一个不是 done / skipped 的步骤开始。拼装上下文的方式和正常逐步执行完全一样，不需要额外机制 |
| 由谁触发 | 分两种情况。**计划内的续跑**——某步创建了子任务、子任务全部完成后接着做下一步——由系统自动进行，沿用 DSN_50 已有的 `task.dependency_resolved` 触发；此时没有任何执行被打断。**中断后的续跑**由人触发：看板上的"继续"按钮（P1b）；agent 用 `assign_task` 把受阻任务重新入队时，也按续跑执行。**启动时不自动续跑**；P2 可以加一个开关，默认关闭 |
| 和"从头重试"的关系 | 默认续跑；"重新开始"是一个显式操作：计划版本号加 1，旧步骤保留为历史，下一次执行重新规划。有了步骤之后，从头重跑会把所有已完成步骤的副作用再做一遍，而续跑只会重复中断的那一步，所以续跑作为默认更安全 |
| 不适用的情况 | 计划本身就是错的（这时用"重新开始"）；一个步骤都还没完成（续跑等同于从头开始） |

### 6.3 被中断的那一步：怎么约束重复副作用

| 风险 | 约束 |
|---|---|
| 重复写文件 | 续跑的提示词注明："这一步上次被中断了，先检查工作目录里已有的结果再继续；写文件用覆盖，不要追加" |
| 重复发消息、重复建子任务 | 把观察钩子记下的"中断前已执行的工具调用"（工具名、参数摘要、是否成功）原样放进提示词，要求不要重复已经成功的调用。另外 `create_subtask` 对"同一父任务下同名、且未取消的子任务"做去重（P0-4），从机制上避免重复建子任务 |
| 外部 MCP 工具做了不可逆的操作 | 无法回滚，只能让它可见：老板点"继续"之前，确认框列出将要重跑的步骤，以及这一步上次已经执行过的调用 |
| 将来的后台命令作业 | run 结束时终止，续跑时不会重新接上（上一轮 §4 已定） |

## 7. 归档

| 维度 | 设计 | 理由 |
|---|---|---|
| 定义 | 从看板的活跃视图中隐藏，不删除；步骤、run、活动记录、审计和房间消息全部保留 | 老板要的是看板清爽，不是删掉记录 |
| 数据 | 在 `tasks` 上加 `archived_at` 和 `archived_by`，**不新增状态** | 状态机、子任务完成门和各种列表查询都是按状态工作的（task_repo.go:30-36、151、238），新增状态就得改所有跳转和查询。归档和状态是两个独立维度，例如"已完成且已归档" |
| 哪些状态能直接归档 | completed、cancelled | 都是终态 |
| 其他状态 | 用"放弃并归档"一步完成：先取消（会级联取消子任务，task.go:329-361），再归档。in_progress 的任务要等 P0-5"取消即停止"落地后才能这样做 | 如果先取消再归档要点两次，老板更可能直接放着不管 |
| 父子任务 | 归档父任务时连同整棵子树一起归档；子树里有未结束的任务时，只能用"放弃并归档" | 避免子任务变成看不见、但还在执行的任务 |
| 谁来做 | **只由人做**。不给 agent 归档工具，也不做"agent 建议归档" | 归档决定的是老板台账里能看到什么；让 agent 归档，等于允许它把没完成或失败的承诺从老板眼前移走。需要提醒的话由系统按规则提醒（见"自动归档"一行），不需要 LLM 参与 |
| 批量 | 支持多选、"归档本列全部"、"归档 N 天前完成的" | 看板的列会无限增长，现在"已完成"列里混放着 completed 和 cancelled（TasksView.vue:22） |
| 自动归档 | 默认关闭。P1 只提示，比如"有 12 个任务完成超过 7 天了，要归档吗？"；P2 可以加"完成 N 天后自动归档"的设置 | 老板倾向人工掌控 |
| 取消归档 | 支持，任务状态不变 | 误操作可以撤回 |
| 对 agent 的影响 | `list_my_tasks` 本来就不返回终态任务（task_repo.go:151），再显式排除已归档的；`get_task_result` 仍然可以读，返回里带 `archived: true`；对已归档的任务调用 `assign_task` 或 `create_subtask` 一律拒绝，提示"任务已归档，需要老板先取消归档"；调度器跳过已归档任务 | 历史仍可查，但 agent 不能把归档的任务重新激活 |
| 和房间归档的关系 | 不联动，只做提示：归档房间（`DELETE /rooms/:id`，chatroom.go:77-91，房间归档没有撤销）时，如果房间里还有没结束的任务，提示老板逐个处理 | 房间是对话，任务是台账；房间归档又撤销不了，不能把任务一起带走 |
| 事件 | 新增 `task.archived` / `task.unarchived`，用于刷新看板；审计里记录是谁操作的 | |

## 8. 重新评估上一轮的 M1–M8

| # | 上一轮的结论 | 新方向下的处理 | 对应新编号 |
|---|---|---|---|
| M1 | 去掉"后台执行、不用等"的措辞；不要为步骤建任务；不要为了等结果把任务派给自己 | 措辞改成"分派就是交给执行代理"；**允许**登记后派给自己（需老板确认）；"不要为步骤建任务或子任务"保留，并给出替代方案——步骤由系统规划 | P0-1 |
| M2 | MCP 去掉 in_progress；改原则 11/12；改 WorkOnTask 提示词；补 hint | 保留，并扩展成"状态单写者"：MCP 只保留 completed（创建者验收）和 blocked（承接人声明）；HTTP 拒绝 in_progress；轮询兜底扩大范围 | P0-1、P0-2、P0-3 |
| M3 | 子任务定义为委派单元；在源头校验；兜底让问题可见 | 保留，而且理由更充分（自己的步骤现在有了正当的去处）；新增同名去重；修复 F5（取消的子任务会让父任务卡死） | P0-4、P1-5 |
| M4 | "后台"一词只留给作业 | **撤销** | — |
| M5 | 删除回退工具集 | 保留，放 P2（和本文无关） | P2 |
| M6 | 不移植 report_progress / create_artifact | 保留。步骤加活动记录已经完全覆盖 report_progress 的用途 | — |
| M7 | 保留并发；执行状态和聊天状态分开显示；工作循环用任务房间作为上下文 | 升为 P1 必做，因为 A 方案依赖它：新增 `Runtime.Execute`，不覆盖聊天状态；ctx 携带 RunContext，工具调用和审批都落在任务房间 | P1-1、P1-4 |
| M8 | `create_task` 加 assignee；已有承接人的根任务不进 CEO 拆解 | **升为 P0**。新原则 12 会让"登记并指定承接人"成为常态，编排器的竞态会频繁出现 | P0-4 |

## 9. 实施清单

打分用 RICE：R = 受影响的任务或执行所占比例（%），I = 影响程度（0.5–3），C = 信心，E = 人日。**所有数值都是估计。**

### P0：DSN_50 提交前完成（约 7 人日，不需要迁移）

| # | 内容 | RICE | 取舍理由 | 依赖 |
|---|---|---|---|---|
| P0-1 | 提示词和工具描述的契约：改写原则 11/12/15；WorkOnTask 删掉"查看板、改状态"两步；父任务在子任务完成后续跑时，在提示词里注入子任务的结果，并写明"不要重新创建这些子任务"（F11）；更新 get_task_result 的描述 | 100×2×1.0/1=200 | 行为契约写错了，越晚改越难 | 无 |
| P0-2 | 状态单写者：MCP enum 改为 [completed, blocked]，并加 reason 参数；校验调用者：承接人只能设 blocked，创建者只能在自己不是承接人时把 in_review 的任务验收为 completed；HTTP PATCH 拒绝 in_progress | 100×2×1.0/1.5=133 | 这是"状态不依赖 LLM"的最小实现 | P0-1 |
| P0-6 | 房间里程碑：开始、报告（附结局）、失败、中断都改用 task 类型消息；前端补上动作文案和归属显示 | 100×1×0.8/1=80 | 老板的第一诉求，成本也最低 | 无 |
| P0-4 | 分派入口：`create_task` 和 `create_subtask` 加 assignee 参数（父任务承接人建子任务时必填，且不能是自己；CEO 编排拆解不受影响）；已有承接人的根任务不进编排；同一父任务下同名子任务去重；放开自派，上限 3 | 50×2×0.8/1.5=53 | 新原则 12 会放大编排竞态（即 M8） | P0-1；自派需老板确认 |
| P0-5 | 取消即停止：调度器按任务保存执行中的 cancel 函数；任务被取消后，run 以 cancelled 为原因记为中断，不发报告 | 10×3×1.0/1=30 | 分派即执行之后，"取消"必须真的能停下来（F6） | 无 |
| P0-3 | 轮询兜底扩大范围（"in_progress、没有 run、子任务已完成"的任务也会被派发，配合"执行中集合"防止重复执行）；hint 增加两个分支：进行中但没有执行尝试；等待 N 个子任务（其中 M 个无人承接） | 5×3×0.8/1=12 | 分数低，但这是 DSN_50 承诺"不再卡在 in_progress"（G3）的缺口，F12 还会让父任务永远卡住，必须随提交一起修 | P0-2 |

### P1：本迭代（约 23 人日；排不下时先做 P1a）

| # | 内容 | RICE | 取舍理由 | 依赖 |
|---|---|---|---|---|
| P1-3（P1a） | 结果面：get_task_result 返回 steps / progress / archived；GET /tasks 返回 steps_summary；卡片显示"k/n · 当前步骤 · 最近活动" | 100×2×0.8/2=80 | 这是"看板与待办融合"在看板上能被看到的部分 | P1-1 |
| P1-4（P1a） | 房间：开始执行的消息附带计划；实时条；`GET /rooms/:id/active-work`；消息和实时条都能跳到看板 | 100×2×0.8/3=53 | 对应老板诉求 ① 和 ② | P1-1、P1-2、P0-6 |
| P1-1（P1a） | 步骤（方案 A）：新增 task_steps 表；实现 StepDriver：不带工具的规划调用、解析失败降级、逐步执行、步骤尾注、委派后挂起、框架拼装报告、结算规则；新增 Runtime.Execute 和 RunContext（即 M7） | 100×3×0.8/6=40 | 硬约束的主体 | P0 全部 |
| P1-2（P1a） | 观察钩子（方案 D）：WrapToolCall 中间件、task_activities 表、`task.activity` SSE（节流） | 100×1×0.8/2=40 | 提供实时活动，也是续跑时的证据来源 | P1-1 |
| P1-5（P1a） | 归档：新增字段；单个、批量、放弃并归档、取消归档；默认隐藏；agent 侧规则；提示条；修复 F5 | 100×1×1.0/2.5=40 | 老板明确提出，成本低 | P0-5（放弃并归档 in_progress 的任务时需要） |
| P1-6（P1a） | eval：新建能跑 run 的 scripted 环境，加用例 S1–S4；改写 K1 / K2 / M2；真实模型 eval 加三项指标：规划解析成功率、步数、每次执行的 token | 100×1×1.0/3=33 | 质量门槛。没有它就无法评估 A 的成本 | P1-1 |
| P1-8（P1b） | 看板详情抽屉（步骤、run 历史、交付物）；in_review 卡片加"验收 / 退回"；新建任务（选择承接人）；取消、放弃并归档按钮 | 100×1×0.8/3=27 | 前端目前没有新建、取消、验收的入口【事实】 | P1-3、P1-5 |
| P1-7（P1b） | 续跑：重新入队默认续跑；新增 `POST /tasks/:id/restart`；注入中断证据；看板加"继续 / 重新开始"按钮 | 15×2×0.8/2=12 | 覆盖面小，但有了步骤之后，从头重跑会重复副作用，所以和 A 放在同一迭代 | P1-1、P1-2 |

### P2

| 内容 | RICE | 取舍理由 |
|---|---|---|
| 自动归档（完成 N 天后，默认关闭） | 100×0.5×0.8/1=40 | 分数高，但老板倾向人工处理，只做成设置项 |
| 规划输出里声明交付物，自动补全 expected_artifacts | 60×1×0.5/1=30 | 用来弥补 F7，但要先有计划质量的数据 |
| 聊天回合的副作用：在房间留活动记录；可选"聊天回合不提供有副作用的工具" | 30×2×0.5/2=15 | 需要老板决定是否接受体验上的代价 |
| 启动时自动续跑（默认关闭） | 15×1×0.5/1=7.5 | 老板倾向由人触发 |
| 后台命令作业（立项条件沿用上一轮 §4）；M5；房间归档时的任务提示 | — | 前两项目前不满足立项条件；房间归档提示是低优先级的体验补充 |

## 10. 实施规格

### 10.1 数据模型（corp V23 / 单库 V27，全部是加法迁移；版本号以实施时为准）

```sql
-- 步骤：框架是唯一的写入方
CREATE TABLE IF NOT EXISTS task_steps (
  id           TEXT PRIMARY KEY,                        -- ULID
  task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  plan_version INTEGER NOT NULL DEFAULT 1,              -- "重新开始"时 +1，旧版本只读保留
  seq          INTEGER NOT NULL,                        -- 1..n
  title        TEXT NOT NULL,                           -- ≤120 字符
  status       TEXT NOT NULL DEFAULT 'pending'
               CHECK(status IN ('pending','in_progress','done','skipped','failed','interrupted')),
  result       TEXT NOT NULL DEFAULT '',                -- 步骤结论，≤2000 字符
  source       TEXT NOT NULL DEFAULT 'plan' CHECK(source IN ('plan','fallback','revision')),
  run_id       TEXT REFERENCES task_runs(id),           -- 最近一次执行它的 run
  started_at   DATETIME,
  finished_at  DATETIME,
  created_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_task_steps_seq ON task_steps(task_id, plan_version, seq);
CREATE UNIQUE INDEX IF NOT EXISTS idx_task_steps_one_active ON task_steps(task_id) WHERE status = 'in_progress';

-- 工具活动：由观察钩子写入，用于实时条和续跑证据；每个 run 最多保留 200 行【假设】
CREATE TABLE IF NOT EXISTS task_activities (
  id          TEXT PRIMARY KEY,
  task_id     TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  run_id      TEXT NOT NULL REFERENCES task_runs(id) ON DELETE CASCADE,
  step_id     TEXT REFERENCES task_steps(id) ON DELETE CASCADE,
  tool        TEXT NOT NULL,
  summary     TEXT NOT NULL DEFAULT '',                 -- 脱敏后的参数摘要，≤200 字符
  ok          INTEGER NOT NULL DEFAULT 1,
  error       TEXT NOT NULL DEFAULT '',
  started_at  DATETIME NOT NULL,
  duration_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_task_activities_step ON task_activities(step_id, started_at);

ALTER TABLE task_runs ADD COLUMN mode TEXT NOT NULL DEFAULT 'fresh';   -- fresh / resume
ALTER TABLE tasks ADD COLUMN archived_at DATETIME;
ALTER TABLE tasks ADD COLUMN archived_by TEXT;
CREATE INDEX IF NOT EXISTS idx_tasks_corp_archived ON tasks(corp_id, archived_at);
```

### 10.2 引擎

**StepDriver**：替换 work_cycle_scheduler.go:471 处对 `rt.WorkOnTask` 的调用。认领逻辑和 StartRun 都不变，只是 StartRun 要带上 mode。

```
ctx = WithRunContext(ctx, {TaskID, RunID, RoomID, AgentID})      // M7②：工具解析房间、审批回调都用它
steps = 当前计划版本的步骤
if 没有步骤:
    out = rt.Plan(ctx, planPrompt)          // 不带工具；超时 2 分钟；provider 没实现就退回 QuerySync
    写入 parsePlan(out)，解析失败则写入 ["完成任务：{title}"]（source=fallback）
    发"开始执行 + 计划"消息
else:
    发"从第 k 步继续"消息（mode=resume）
for 每个不是 done/skipped 的步骤（按 seq）:
    检查总预算；检查任务仍是 in_progress（被取消或声明受阻就停）
    把步骤标为 in_progress（写 run_id），发 task.steps_updated
    out, err = rt.Execute(WithStep(ctx, step), stepPrompt)   // 不改聊天状态，保持 working
    if err: 步骤标为 failed 或 interrupted，然后走现有的 failCycle 或中断落账逻辑
    解析尾注；步骤标为 done，result 写结论；应用 revise（步骤总数 ≤10）
    if 尾注 outcome=blocked: 记下原因，跳出循环
    if 存在未完成的子任务: 挂起（跳出循环），等 dependency_resolved 触发续跑
report = 框架拼装（各步结论 + 最后一步的回答）
FinishRun → 按 §2.5 结算 → 以承接人名义发报告（metadata 带结局）
```

实现要点：

- `RunContext` 和工具观察者的类型放在一个没有依赖的叶子包里，engine、mcp、provider 三方都能引用，避免循环依赖。`resolveRoomID` 优先使用 RunContext 里的房间。审批回调通过 `Execute` 的参数逐次传入，不再借用 runtime 级共享的那个单槽（runtime.go:425、439）。
- `Runtime.Plan` 和 `Runtime.Execute` 都不调用 `SetStatus(thinking/speaking/idle)`，解决 runtime.go:583 → 132/157/189 状态被覆盖的问题（M7①）。
- 恢复扫描（task_run.go:83）：对被标为 interrupted 的 run，把它对应的 in_progress 步骤也标为 interrupted。
- **P0-5 取消即停止**：dispatch 时为每个任务派生 `WithCancelCause` 的 ctx，存进 `inflight[taskID]`；`CancelTaskBy` 之后调用调度器的 `CancelTask(taskID)`，cause 为 `errTaskCancelled`。中断分支要能区分"整个调度器停止"和"单个任务被取消"：被取消的 run 记为 interrupted，原因写"cancelled by {actor}"，不发报告，任务保持 cancelled。
- **P0-3 轮询兜底**：`pollAssignWork`（:258-266）在扫 assigned 之外，再扫"in_progress、没有 running run、子任务全部完成、不在 inflight 里"的任务；执行时沿用 executeWorkCycle 里 in_progress 分支"以 run 行作为认领"的逻辑（:441-442），由 `idx_task_runs_one_running` 做最后一道防线。
- **P0-6 消息改造的位置**：work_cycle_scheduler.go:504-506（失败）；:516-518（报告，改成结算之后再发，并带上结局）；:547-549 和 :560-563（这两条并入报告的结局）；task_run.go:114-117（中断）。

### 10.3 HTTP API

| 接口 | 变更 | 档 |
|---|---|---|
| `PATCH /tasks/:id/status` | 拒绝 in_progress，返回 400："开始执行请使用分派" | P0 |
| `GET /tasks` | 增加 `steps_summary{done,total,current_title}`，批量查询，做法参照 LatestRuns（handlers.go:1007-1015）；增加 `archived=false/true/all` 参数，默认 false | P1 |
| `GET /tasks/:id` | 增加 `steps`（当前版本）和 `archived_at` | P1 |
| `GET /tasks/:id/steps?plan_version=` | 步骤历史 | P1 |
| `GET /tasks/:id/activities?step_id=&limit=` | 活动记录，给详情抽屉和续跑确认框用 | P1 |
| `GET /rooms/:id/active-work` | 实时条的首屏数据 | P1 |
| `POST /tasks/:id/archive`、`/unarchive`、`/abandon-archive`；`POST /tasks/archive`（批量，传 ids，或传 status+before） | 归档。按时间批量归档时，completed 用 completed_at 判断，cancelled 用 updated_at | P1 |
| `POST /tasks/:id/restart` | 计划版本加 1，并重新入队 | P1b |
| `POST /tasks/:id/assign` | 对 blocked / in_review 任务：如果还有未完成步骤，就以续跑方式执行（mode=resume）；对已归档任务返回 409 | 续跑 P1b，归档拒绝 P1 |
| `POST /tasks` | 前端接入：新建任务并选择承接人 | P1b |

### 10.4 MCP 工具

| 工具 | 变更 | 档 |
|---|---|---|
| `corpit_create_task` | 新增可选参数 `assignee`：派给自己时任何层级都可以，派给别人需要 ActionAssign；建任务和分派原子完成；有承接人时编排器跳过；每人未结束的自派任务最多 3 个 | P0 |
| `corpit_create_subtask` | 新增参数 `assignee`。① 调用者是父任务承接人时**必填**，不能是自己，并且需要 ActionAssign——这是 M3 原来针对的场景：执行中把自己的任务拆给自己。② 调用者不是父任务承接人时可选，例如 CEO 拆解根任务：编排器的拆解提示词本来就不指定承接人，由编排器在审批后轮流分派（task_orchestrator.go:240-247、311-355）。③ 父任务还在编排、等待审批时，拒绝 assignee，否则"分派即执行"会绕过审批直接开工。另外：同一父任务下已有同名且未取消的子任务时，直接返回它的 ID；父任务已归档时拒绝 | P0（归档拒绝在 P1） |
| `corpit_update_task_status` | enum 改为 `completed` 和 `blocked`，新增 `reason`；承接人只能设 blocked；completed 只能由创建者设，且创建者不是承接人、任务处于 in_review，仍要通过交付物闸门 | P0 |
| `corpit_assign_task` | 对已归档任务拒绝；P1-7 之后，重新入队时按续跑执行 | P1 |
| `corpit_get_task_result` | P0：hint 增加两个分支——进行中但没有执行尝试；等待 N 个子任务（其中 M 个无人承接）。P1：返回 `steps`（seq / title / status / result，result 截到 300 字）、`progress{done,total,current}` 和 `archived`；执行中的 hint 改为"正在第 k/n 步：…" | P0 / P1 |
| `corpit_list_my_tasks` | 排除已归档任务；返回里加 `progress` | P1 |
| 明确不新增 | `corpit_update_task_steps`、`corpit_dispatch_task`、任何归档工具 | — |

### 10.5 事件和房间消息

SSE 白名单（ws.go:33-73）新增三类事件：

- `task.steps_updated`：task_id、run_id、plan_version、step_id、seq、status、done、total、current_title（P1）
- `task.activity`：task_id、run_id、step_id、agent_id、tool、summary、phase（start / end）、ok。每个 run 至少间隔 2 秒发一次，步骤结束时补发最后一条（P1）
- `task.archived` / `task.unarchived`：task_ids、actor（P1）

房间消息的 `TaskMessageMeta`（message_types.go:12-17）扩展以下字段，JSON 保持向后兼容：`run_id`、`agent_id`、`outcome`（completed / in_review / waiting_subtasks / blocked）、`reason`、`steps`（最多 10 个标题）、`from_seq`、`done`、`total`。`action` 新增 `run_started`、`run_resumed`、`run_report`、`run_failed`、`run_interrupted`、`plan_revised`。前端的 `TASK_ACTION_LABELS`（messageHelpers.ts:54-56）补上对应文案。

### 10.6 Prompt 改写要点（英文草案，直接替换 prompt.go:372-376 中的对应条目）

- **原则 11**：`The system tracks task status for you. When a task is assigned to you, your execution agent picks it up automatically: the system starts it, records your steps on the board and settles the result. Never set a task to in_progress or completed yourself. If you cannot proceed, say why — the task will be marked blocked.`
- **原则 12**：`Register deliverables, not steps. When the boss or a colleague hands you work that has a deliverable or needs sign-off, register it with %s and set assignee (yourself included) — it starts right away. Your own steps are planned and recorded by the system during execution; never create tasks or subtasks for them. Use subtasks only to hand part of the work to a colleague (assignee required).`
- **原则 15**：`Assigning hands the work over. Assigning a task hands it to the assignee's execution agent; its start, step progress and result appear in the task's room and on the board. To follow up, call %s once — do not poll it repeatedly.`
- **WorkOnTask，P0 版**（替换 runtime.go:591-596）：删除"查看板、改成 in_progress、改成 completed"三步，改为：`The system tracks this task's status and records your result. If you cannot finish, call corpit_update_task_status with status "blocked" and a reason. When done, reply with a short summary and where the deliverables are.` 父任务续跑时追加：`This is a continuation. Its subtasks have finished: - {title} ({status}, {agent}): {report ≤500 chars}. Do not create them again; integrate their results.`
- **规划提示词，P1**（必须带固定标记 `### Plan request`）：`Plan the work for task "{title}". Reply with JSON only: {"steps":[{"title":"..."}]} — 1 to 8 steps, each one verifiable action, in order. Handing part of the work to a colleague is its own step.`
- **步骤提示词，P1**（必须带固定标记 `### Step {k} of {n}`）：内容包括完整计划及每步状态、已完成步骤的结论、工作目录；如果是续跑，还要加上中断证据块。结尾要求：`Do only this step. End with 2–4 sentences on what it produced. Optionally append <step-report>{"outcome":"done or blocked","reason":"...","add":["..."],"remove":[3]}</step-report>.`
- `tool_permissions.go:32-37` 的权限映射不变；"派给自己可以不要求 ActionAssign"这一放行在工具的 handler 里判断。

### 10.7 前端语义需求（交给 UI/UX）

- **卡片**：显示 k/n 进度、当前步骤、实时活动（只在执行中显示）、受阻原因；P1 之后不再显示 run 徽标。
- **详情抽屉**：当前步骤和历史计划版本、run 历史、交付物、房间链接；操作按钮包括继续、重新开始、验收、退回、取消、放弃并归档、归档、取消归档。
- **房间**：task 类型的里程碑消息按 `metadata.agent_id` 显示归属；顶部实时条；点击跳到看板。
- **看板路由**：处理 `/tasks?task=<id>`；提供已归档视图、批量选择和归档提示条。

### 10.8 eval 用例的影响

| 用例 | 现状 | 改为 |
|---|---|---|
| K1 | 在聊天里被要求开工，调用 update_task_status(in_progress)（cases_opc.go:54-94） | 删除。它的前提已被"分派即执行"取代；分派后自动认领这一确定性行为由引擎单测覆盖 |
| K2 | 在聊天里完成任务并产出交付物，调用 completed（:96-149） | 改到 run 上：新增 harness `setupScriptedRunEnv`（WorkCycle 开启、轮询间隔短）。P0 版：规则匹配执行提示词，返回 FileWrites 和回复；断言任务由框架结算为 completed，且 agent 没有调用过 completed。P1 版：再加一条匹配规划提示词的规则，返回 JSON；断言步骤已落库 |
| M2 | 委派、@ 通知、对方接手并改成 in_progress（:278-333） | 去掉"Bob 改成 in_progress"这一步；改为断言 Bob 的 run 自动开始，房间里有"开始执行"的里程碑消息 |
| K3 / M1 | 登记任务 / 委派任务 | 各加一个使用 assignee 参数的变体 |
| 新增 S1 | — | 一个完全不调用 corpit 工具的 agent：执行后看板上仍有 ≥1 个步骤和完整的状态（硬约束的验收用例） |
| 新增 S2 | — | 规划输出不是 JSON：降级为 1 个步骤 |
| 新增 S3 | — | 步骤尾注声明 blocked：任务转为 blocked，原因出现在房间里 |
| 新增 S4 | — | 第 2 步执行中途取消 ctx，然后续跑：第 1 步的规则设为 Once，如果被重跑用例就会失败；同时断言第 2 步的提示词里有中断证据 |
| 真实模型 eval | — | 新增指标：规划解析成功率、步数分布、每次执行的 token 和耗时（与 DSN_50 的基线对比） |

原有的 `setupScriptedEnv`（会停掉 WorkCycle）保留，继续给聊天类用例使用。

### 10.9 验收标准

**P0**

1. MCP schema 里 `update_task_status` 只剩 completed / blocked。承接人对自己的任务调用 completed 会收到引导性的错误；创建者验收 in_review 任务能成功，且交付物闸门仍然生效。
2. HTTP PATCH 设置 in_progress 返回 400。
3. 构造"in_progress、没有 running run、子任务全部完成"的任务（包括 dependency_resolved 时承接人正忙的情况），它在一个轮询周期内被派发；`get_task_result` 返回对应的 hint。
4. 取消一个正在执行的任务：2 秒内 run 变为 interrupted，原因包含 cancelled；房间里没有报告；任务保持 cancelled。
5. 每次执行在任务房间产生两条消息："开始"和"结束（带结局）"，metadata 包含 task_id / run_id / agent_id；这些 system 消息不会触发任何 agent 回复（调度器调用次数为 0）。
6. `create_task(assignee=X)`：编排器不拆解，PollInterval 内开始执行。父任务承接人调用 `create_subtask` 时不带 assignee 或派给自己、IC 指定 assignee，都返回引导性错误；CEO 编排拆解（不带 assignee）照常工作，审批前不会开工；同一父任务下重复创建同名子任务，返回已有的 ID。
7. `go test -race ./...`、eval harness、e2e 全部通过；提示词里不再出现让 agent 改 in_progress 的指令。

**P1**

1. S1 通过：一个不调用任何 corpit 工具的 agent，执行后看板上有步骤和状态，房间里有里程碑消息。
2. 步骤状态变化在 1 秒内推送到看板和房间实时条；工具活动在 2 秒内推送（有节流）。
3. 规划解析失败时降级为 1 步；步骤尾注里的 revise 和 blocked 都能生效；步数上限生效。
4. 创建了子任务的步骤执行完后，本次执行挂起；子任务全部完成后从下一步续跑，不重做已完成的步骤。
5. 重启后对 blocked 任务点"继续"：从被中断的步骤开始，已完成的步骤不重跑，提示词里包含中断证据。"重新开始"生成新的计划版本，旧步骤仍可查看。
6. 归档：默认隐藏；支持批量归档和取消归档；agent 不能归档，也不能分派已归档的任务；`get_task_result` 能读到已归档任务并返回 archived；`list_my_tasks` 不包含已归档任务。
7. 点击房间消息能打开 `/tasks?task=<id>` 并定位到对应卡片。
8. 真实模型 eval 输出每次执行的 token 和耗时对比，提交老板复核 A 方案的成本。

### 10.10 风险

| 风险 | 级别 | 缓解办法 | 关联 |
|---|---|---|---|
| A 方案成本超出预期 | 中 | 步数上限；规划调用不带工具；eval 实测；交老板复核 | P1-1、P1-6 |
| 步骤之间丢失上下文，导致质量下降 | 中 | 带上结论摘要、工作目录和完整计划；与 DSN_50 基线对比成功率 | P1-1 |
| 续跑时重复执行副作用 | 中 | 注入中断证据；子任务去重；由人触发续跑 | P1-7 |
| 单写者改变 agent 的旧习惯（记忆里仍会去调 completed） | 低 | 工具返回的错误信息直接引导；同步更新提示词 | P0-2 |
| 观察钩子拿不到透传的 ctx | 低 | P1-2 第一步就写单测验证 | P1-2 |
| 房间消息噪音 | 低 | 只把里程碑写成消息，每次执行最多 2 条 | P0-6 |
| 数据库迁移 | 低 | 全部是加法迁移 | 10.1 |
| eval 改写的工作量 | 低 | K1 直接删除，其余只改 harness | P1-6 |

## 11. 顺带发现（与本文方案相关）

| # | 发现 | 依据 |
|---|---|---|
| F5 | 只要有一个子任务被取消，父任务就永远无法完成：完成门只统计 completed，调度器也会因此认为父任务一直没就绪 | task_repo.go:238；work_cycle_scheduler.go:291【事实 + 推断】 |
| F6 | 取消不会停止正在执行的 run：调度器只有一个全局的 cancel。任务被取消后，run 会继续跑完，被记为 succeeded，报告也照常发到房间 | task.go:329-361；work_cycle_scheduler.go:82、119-120、155-162、543-545【事实 + 推断】 |
| F7 | 没有声明交付物的任务，只要执行没有报错，就会被结算为 completed | harness.go:56-58；work_cycle_scheduler.go:553-568【事实】 |
| F8 | `update_task_status` 不校验调用者和任务的关系，而 IC 也有 ActionUpdate，所以任何 agent 都能改任何任务的状态 | tools_task.go:131-156；permission.go:81-82【事实】 |
| F9 | task 类型消息的基础设施是完整的，但生产环境没有用到 | message_types.go:82；task_tools.go:120；MessageBubble.vue:33、218【事实】 |
| F10 | 开始执行时不通知房间；执行失败和"缺交付物"都以承接人的名义作为普通文本发出，看起来像 agent 自己说的 | work_cycle_scheduler.go:447-471、504-506、560-563【事实】 |
| F11 | 父任务在子任务完成后续跑时，提示词和第一次完全一样，不包含子任务的结果，agent 可能再次创建同样的子任务，形成循环 | work_cycle_scheduler.go:441-442、471；runtime.go:586-598【事实 + 推断】 |
| F12 | 依赖完成触发派发时如果承接人正忙，父任务会永远停在 in_progress：轮询只扫 assigned 状态的任务 | work_cycle_scheduler.go:259、288-299【推断】 |
| F13 | 前端没有新建任务、取消、验收的入口；client 里有 cancelTask，但没有任何地方调用 | web/src/api/client.ts:588；TasksView.vue:4【事实】 |

## 12. 需要老板拍板

1. **同步机制**：是否采用 A？每次执行 = 1 次规划 + 最多 8 次步骤调用，LLM 调用次数会增加。建议接受，并在 P1 用 eval 数据复核成本。
2. **自派**：是否所有层级都可以 `create_task(assignee=自己)`，每人未结束的自派任务最多 3 个？子任务仍然必须派给别人。
3. **自报完成**：承接人不能再自己报完成，完成由系统结算（步骤全部完成 + 交付物闸门），验收由创建者或老板做。是否同意？
4. **归档**：只由人做；默认不自动归档，只提示；支持"放弃并归档"和取消归档。是否同意？
5. **恢复**：由人触发，默认从被中断的步骤续跑；启动时不自动续跑。是否同意？
6. **聊天回合的执行**（P2 之前定）：是否限制聊天回合使用有副作用的工具，让所有执行都走 run？
