# 调研：看板任务 / 待办 / 后台作业——概念边界与 DSN_50 修订（2026-11-08）

> 起因：老板问"为什么 CreateTaskTools 没有任何调用？看板能不能让 agent 自己管理放到后台的任务？"并指出：agent 认为自己要做的几件事（待办）和后台跑的命令（后台作业）是两回事，必须区分。
> 前置：[DSN_50](../design/DSN_50_background_task_execution.md)、[20261107 调研](20261107-background-execution-polling-research.md)。本文只做分析和建议，不改代码和其他文档。
> 标注：**【事实】**= 已读代码确认（附 file:line）；**【推断】**= 由代码路径推出，未跑用例复现；**【假设】**= 需要数据验证。

## 0. 结论

1. **"没有调用"的原因**：`CreateTaskTools` 是 Claude 时代的进程内回退工具集。生产环境在 `eng.Start` 之前总会接上 MCP bridge（cmd/corpit/commands.go:296-299），所以只有单测会走到它【事实】。agent 实际用的是 MCP 的 `corpit_*` 任务工具，看板一直在被 agent 使用。另外，20261107 调研的 G2 把回退工具集当成了 MCP 工具集来引用，也是误解来源之一（见 F2）。
2. **这里有四个概念**：看板任务（组织对老板的承诺）、执行尝试 run（DSN_50 新增，系统对已分派任务的一次执行，**隶属于看板任务**）、待办（agent 自己的步骤清单）、后台作业（agent 发起的进程）。老板的判断成立：待办和后台作业都不是看板任务。
3. **看板不承载待办，也不承载后台作业。** 卡片可以只读展示待办进度（P1），不展示作业。
4. **"给自己建任务再分派给自己"不能当作后台化手段。** 只有一种情况允许：把一项有交付物、有人验收的工作登记到看板，由自己承接。
5. **DSN_50 主体保留。** 提交前有 3 处必须改：措辞诱导自派、原则 11/12 与自动执行冲突产生没有 run 的孤儿任务、子任务被当待办导致父任务永久等待。另有 4 处建议改。
6. **待办 P1，后台作业 P2。** 待办能直接产生价值，也没有前置依赖；后台作业现在没有可以放到后台的东西（没有 shell 工具），等触发条件出现再做。

## 1. 概念模型

### 1.1 判定规则（给 agent 和 prompt 用）

| 你要处理的是…… | 用 | 不要用 |
|---|---|---|
| 要别人做，或老板/同事要验收的交付 | 看板任务（建任务/子任务并分派） | 待办 |
| 自己接下来要做的几步 | 待办（上线前：直接做） | 子任务、分派给自己 |
| 要让机器跑一会儿、不想干等的命令 | 后台作业（上线前：同步跑） | 看板任务 |
| 都不是 | 直接做 | — |

### 1.2 对照表

| 维度 | 看板任务 Task | 执行尝试 Run（DSN_50） | 待办 Plan/Todo | 后台作业 Background Job |
|---|---|---|---|---|
| 本质 | 组织对老板的一项承诺：谁做、交付什么、谁验收 | 系统对已分派任务的一次执行（一次 `WorkOnTask` 循环） | agent 对"接下来怎么做"的自我清单 | agent 在回合内发起、不等它返回的进程或命令 |
| 谁创建 | 老板（UI）、agent（`corpit_create_task/subtask`）、编排器（CEO 拆解） | 系统（WorkCycleScheduler），agent 不能直接创建 | 只有 agent 自己 | agent（执行类工具的 background 模式） |
| 归属 | 创建者（委托方）+ 承接人（执行方），老板有最终处置权 | 隶属某个任务，执行者是承接人 | 当前执行上下文（一次 run） | 发起它的 agent，以及发起时所在的 run/回合 |
| 粒度 | 一项可验收交付（小时到天），能写出完成标准 | 一次 LLM 工作循环（不超过 ThinkTimeout，10 分钟） | 步骤（分钟级），3–10 条 | 一条命令或一个脚本（秒到小时） |
| 老板可见 | 看板卡片，可重试/取消/审批 | 卡片徽标和结果文本 | 只读：running 卡片上的进度（P1） | 不上看板；P2 起可在 run 详情里看到 |
| 同事可见 | 创建者、承接人、房间成员可读 | 同左（`corpit_get_task_result`） | 经 get_task_result 看摘要，不能改 | 默认不可见 |
| 生命周期 | created→assigned→in_progress→in_review/completed/blocked/cancelled；重新分派即重试 | running→succeeded/failed/interrupted；每次重试产生新 run | 在 run 内整表替换，run 结束时冻结 | running→exited(code)/killed/lost；不跨宿主进程 |
| 持久化 | 是（`tasks`） | 是（`task_runs`） | 建议随 run 持久化，供复盘和重试 | 元数据和输出文件落盘；进程本身不能跨重启 |
| 结果形态 | 状态 + 交付物文件（`expected_artifacts`）+ 最近一次 run 的报告 | report 或 error 文本 | 没有结果，只有勾选状态 | 退出码 + stdout/stderr 文件 |
| agent 怎么读 | `corpit_get_task_result`、`corpit_list_my_tasks`、房间消息 | `corpit_get_task_result`（latest_run/history） | 就在自己的上下文里；重试时可注入上次的清单（P2） | 按 job_id 查状态、读输出文件；完成通知注入下一回合 |
| 与其他概念的关系 | 一个任务对应多个 run；子任务是委派单元 | 任务的子记录，也是待办和作业的挂载点 | 挂在 run 下：不分派、不执行、不发事件 | 挂在 run/回合下；作业失败不等于任务失败，由 agent 判断 |
| Corpit 现状 | 已有 | 已有（DSN_50，未提交） | 没有（agent 只能拿子任务凑合） | 没有（无原生 shell；python 脚本同步执行，白名单只有 2 个短脚本） |
| 业界对照 | Linear issue、Devin/Jules session | GitHub Actions run、Devin session 执行 | Claude Code TodoWrite、Codex update_plan | Claude Code Bash `run_in_background` + `/tasks` + TaskStop；Gemini CLI `is_background` |

**Run 属于哪一类**：属于看板任务。它是任务的执行记录，不是后台作业。两者的区别在于谁发起、绑定什么：run 由"分派"这个组织动作触发，绑定一次 LLM 工作循环；作业由 agent 在回合内触发，绑定一个 OS 进程。以后作业落地了，run 里发起的作业就挂在这个 run 下。

## 2. 四个问题的回答

| 问题 | 结论 | 理由 |
|---|---|---|
| 看板能不能、该不该承载待办？ | 能，但不该 | ① 看板是老板的承诺台账，而且是扁平的，不显示父子关系（TasksView.vue 没有用到 `parent_id`）【事实】，微步骤会淹没真正的交付。② 代价不对称：每张卡就是一次完整的工作循环，提示词里只有任务 ID、标题和描述，没有聊天记录（agent/runtime.go:582-600）【事实】；根任务还会触发 CEO 拆解、全员入房、等老板审批（task_orchestrator.go:39-46、165-224、300-307）【事实】。③ 把子任务当待办会让父任务永久等待（见 M3）【事实】。 |
| 能不能、该不该承载后台作业？ | 不该 | 作业没有承接人、没有验收、没有交付物，粒度是一条命令。放上看板，老板会看到 `npm install` 这样的卡片。作业应挂在发起它的 run 下。 |
| agent 给自己建任务并分派给自己来"后台化"，允不允许？ | 不能当后台化手段用；只允许"登记 + 自己承接" | **允许**：老板在聊天里交代一项有交付物的工作，agent 把它登记到看板并自己承接（后台执行是结果，不是目的）。**不允许**：为自己的步骤建子任务派给自己（这是待办化）；为了等一个命令建任务（这是作业化）；高频轮询自己的任务。原因：后台那份执行没有聊天上下文【事实】；聊天回合和工作循环共用运行时状态（见 M7）【事实 + 推断】；Manager 及以上可以给自己分派（permission.go:63-80），IC 不能（permission.go:81-88）【事实】。落地手段是 prompt 和工具描述（M1）加子任务规则（M3），不做一刀切的自派禁令，否则会误伤"登记"这种正当用法。 |
| 卡片要不要只读展示待办进度、运行中的作业？ | 待办要，只读；作业不要 | 老板看 running 卡片时最想知道"做到哪了"，可现在最长 10 分钟里只有一个转圈（TasksView 只显示 latest_run 的状态和结果）【事实】。作业是实现细节，老板关心的是结果；P2 起最多在 run 详情里显示"N 个作业"。 |

## 3. DSN_50 评估

### 3.1 保留（不改）

以下保留：分派即执行请求；WorkCycleScheduler 作为唯一执行器；`task_runs` 执行账本和"同一任务只有一条 running"的认领机制；状态机里的重新入队（blocked/in_review→assigned）；启动时的恢复扫描；完成声明的交付物闸门；SSE 实时看板、结果展示和重试按钮；`corpit_get_task_result` 工具本身（只改描述）；聊天与工作循环的并发本身（见 M7）。

### 3.2 修改清单

| # | 标记 | 改什么 | 理由（依据） |
|---|---|---|---|
| M1 | **必须改** | prompt 原则 15 和 `corpit_get_task_result` 的描述里去掉 "runs in the background / you do not need to wait"，改为：分派就是移交一项交付，承接人会自动开工，结果会回到任务房间和任务记录里；需要时去查，不要反复轮询。再补上边界：不要为自己的步骤建任务或子任务；不要为了等结果把任务分派给自己。 | 现在的措辞把"分派"说成"丢进后台"（prompt.go:376、tools_task.go:215）【事实】，加上 Manager 及以上可以给自己分派，会诱导"自己建、自己派、再轮询"【推断】。"后台"一词也和老板要区分的后台作业撞了。 |
| M2 | **必须改** | ① MCP `corpit_update_task_status` 的 enum 去掉 `in_progress`，开工统一交给调度器；② 原则 11/12 改为"被分派的任务系统会自动执行，聊天里只确认、不开工"；③ `WorkOnTask` 提示词删掉"查看板、改 in_progress"这两步，以及 `list_my_tasks` 等旧工具名；④ 任务处于 in_progress、却没有 running 的 run、也不在等子任务时，`get_task_result` 要给出提示。eval 用例 K1/M2（tests/eval/cases_opc.go:58-87）按新前提重新定标，DSN_50 §9 已经列出这一项。 | 原则 11/12 仍要求 agent 在聊天中查看板、手动改成 in_progress（prompt.go:372-373）【事实】。如果聊天回合抢先认领了任务，WorkCycle 会让出（work_cycle_scheduler.go:435-439）【事实】，这个任务就没有 run，也没有超时。恢复扫描只处理 running 的 run（task_run.go:83-96）【事实】，hint 也没有对应分支（tools_task.go:305-317）【事实】，所以任务可能永远停在 in_progress【推断】。这违背了 DSN_50 G3"不再卡死在 in_progress"的承诺。 |
| M3 | **必须改** | 把子任务定义为委派单元。① **源头**：父任务承接人在执行过程中建子任务时，必须指定承接人且不能是自己，否则拒绝并提示"自己的步骤直接做"。IC 没有分派权会被拒，提示"在房间里请上级分派"。`corpit_create_subtask` 增加可选参数 `assignee`，建和派一步完成。② **兜底可见**：结算时如果还有没人承接的未完成子任务，在房间 @ 任务创建者；`get_task_result` 的 hint 显示"等待 N 个子任务（其中 M 个无人承接）"；卡片标出"等待子任务"。提交前至少做完 ① 和 hint。③ **不做**：把子任务自动派给父任务承接人，这会把待办化固化成多次工作循环。 | IC 有 ActionCreate，没有 ActionAssign（permission.go:81-88）【事实】；子任务建出来是 created、没有承接人（task.go:86-117）【事实】；编排器只管根任务（task_orchestrator.go:170-173），AutoAssign 默认关闭【事实】；父任务会一直停在 in_progress 等待（work_cycle_scheduler.go:546-551）【事实】。所以 IC 一旦拆自己的任务，父任务必然永久等待，而看板上看不出原因。 |
| M4 | 建议改 | 用词：DSN_50 标题、CHANGELOG、DSN_INDEX 和代码注释里的"后台任务执行 / Background task execution / background executor"改为"任务自动执行 / Automatic execution on assignment"，"后台"只留给后台作业。代码标识符（`task_runs`、`WorkCycleScheduler`）不用动。 | 还没提交，现在改成本最低；提交后这个说法会扩散到 API 文档和对外说明里。 |
| M5 | 建议改 | 删除 `CreateTaskTools`，以及 engine.go 无 bridge 分支里的任务工具；core_cov1_test.go 里 7 处用例迁到 MCP 测试。CEO 拆解提示词里的旧名 `create_subtask` 改为 `corpit_create_subtask`（task_orchestrator.go:243）。DSN_50 §9 "生产代码已无调用方"改为"生产路径不可达（只有无 bridge 回退和单测会走到）"。 | 两套工具已经分叉：回退版不记 actor、没有交付物闸门、也没有 create_task 和 get_task_result（task_tools.go）【事实】。留着只会误导人，老板这次的提问就是例子。可以单独提交，不阻塞 DSN_50。 |
| M6 | 不改 | `report_progress`、`create_artifact` 不移植到 MCP。 | report_progress 是往房间里贴非结构化的进度，待办进度（P1）加 run 报告能覆盖得更好；再移植一个，进度就会出现在三个地方。create_artifact 写的是 artifact 表，而 DSN_50 闸门认的是工作目录里的文件，前端也没有任何 artifact 展示（web/src 下没有 artifacts 视图）【事实】，现在移植对老板没有价值。遗留一个决策：交付物以文件为准还是以 artifact 表为准（P2）。 |
| M7 | 并发本身不改；共享状态建议改（P1） | 保留"后台干活时还能回消息"。需要改两点：① 老板能看到"正在执行任务 X"，并且和聊天状态分开显示；② 工作循环用任务房间作为工具调用和审批的上下文，不借用聊天回合的房间。 | 并发是 OPC 体验需要的：如果串行化，分派之后员工最长 10 分钟联系不上。但问题也是真实的：`WorkOnTask` 设置的 working 会立刻被 `ChatWithDetails` 覆盖为 thinking/speaking，结束时又被置回 idle（runtime.go:583→132/157/189）【事实】，所以派发时排除 working 的判断基本不起作用，真正兜底的是 MaxConcurrentPerAgent=1 的槽位【推断】。EventDriven 房间用 CAS(idle→thinking) 判断能否接话，工作期间被 @ 可能直接跳过（event_scheduler.go:546-550）【推断】。房间解析读取的是运行时共享的 CurrentRoom（mcp/server.go:537-541）【事实】；审批回调是运行时级的单槽，在查询开始时拷贝（runtime.go:425、439）【事实】。因此工作循环里不带 room_id 的工具调用、监督模式下的审批，可能落到聊天房间或者没有房间【推断，需要并发用例验证】。 |
| M8 | 建议改 | DSN_50 补一条编排规则：创建时已指定承接人的根任务不进入 CEO 拆解（`corpit_create_task` 增加可选参数 `assignee`，原子分派），只有没有承接人的根任务才走编排。 | 编排器在生产中是启用的，默认 AutoDecompose + RequireApproval（engine.go:461-462、task_orchestrator.go:39-46）【事实】。agent 登记一项交付并马上分派给自己时，WorkCycle 可能先开工，CEO 随后建的子任务又让父任务进入"等子任务 + 等老板审批"【推断，与时序有关】。已经有承接人就说明已有执行意图，再拆一遍是重复决策，还会给老板制造审批噪音。 |

**提交顺序建议**：M1–M3 和 DSN_50 一起提交，因为它们都在修改 agent 的行为契约；M4 顺手改；M5、M8 单独提交；M7 放进下一个迭代。

## 4. 待办和后台作业要不要现在做

| 能力 | 优先级 | 为什么 | 最小可行范围 | 前置条件 | 明确不做 |
|---|---|---|---|---|---|
| DSN_50 修订 M1–M3 | P0 | 行为契约写错了，越晚改越难改 | 见 §3.2 | 无 | — |
| 待办（run 内的计划） | P1 | ① 给 agent 一个记步骤的正当位置，从源头减少子任务滥用；② 老板看 running 卡片时能知道"做到哪了"；③ 成本低：1 个工具、1 个 JSON 列、卡片上一行 | `corpit_update_plan(items)` 整表替换；状态为 pending/in_progress/completed，同时最多 1 个 in_progress，最多 10 条；只在工作循环里可用，绑定当前 run；`task_runs` 增加 plan 列；卡片在 running 时只读显示"3/5 · 当前：xxx"；`get_task_result` 返回进度摘要；prompt 加一条：超过 3 步的任务先列计划 | M3 必须同时上线，否则 agent 还会用子任务记步骤 | 待办独立页面或看板列；把待办分派给别人；老板编辑待办；待办触发事件或通知；聊天回合里的待办；跨 run 自动续接（P2 再讨论） |
| 后台作业 | P2（暂不做） | 现在没有可以放到后台的东西：没有原生 shell/文件工具；唯一的原生执行工具是 python 脚本，白名单只有 2 个短脚本，其中 `fetch_url_text` 自带 httpx 超时（pyscripts/fetch_url_text.py:87-96）【事实】；外部 MCP 服务的进程不归 Corpit 管 | 立项时再做：执行工具增加 `background` 参数，立即返回 job_id；输出写到 agent 工作区的文件里；提供 `corpit_job_status`（或直接读文件）和 `corpit_job_stop`；完成通知注入发起上下文的下一回合，不提供阻塞等待；作业挂在发起它的 run 下，run 结束时还没完成的作业默认终止；启动时把上一个进程留下的作业标为 lost | 满足任一条件才立项：① 决定提供原生命令执行工具；② python 白名单加入耗时超过 1 分钟的脚本；③ 出现 run 因单个长工具调用而超时的证据。立项时还需要：沙箱决策落到作业启动点（hook 层的风险分级和黑名单生效、supervised 模式下启动前审批、OS 级沙箱随自主性等级触发），以及每个 agent 的作业并发上限和总时长上限 | 作业上看板；独立 worker 或跨重启续跑；定时/cron；阻塞式的 TaskOutput 轮询 |

**待办 P1 需要验证的数据**【假设，目前没有数据】：
- 上线前：用本地 corp DB 统计"子任务创建者 = 父任务承接人"的子任务数量，以及其中从未被分派的比例，用来衡量待办化的真实规模。DSN_50 运行一段时间后，再看 `task_runs` 的时长分布（`finished_at - started_at`）：如果 P50 不到 1 分钟，进度展示的价值就低，可以降为 P2。
- 上线后：看自建子任务数是否下降、run 成功率，以及 running 卡片进度的展开率。

## 5. 顺带发现（不是 DSN_50 引入的）

| # | 发现 | 依据 |
|---|---|---|
| F1 | 编排出的根任务可能永远停在 created：所有子任务完成后，编排器尝试把它从 created 直接改为 completed，而状态机不允许这一跳。HTTP 建任务时不会分派（handlers.go `CreateTask`），所以老板建的根任务都会走到这条路径 | task_orchestrator.go:392-396、task_repo.go:31【推断：现有用例只覆盖了父任务已完成的分支（core_cov6_test.go:1059-1080），需要补一个用例】 |
| F2 | 20261107 调研的 G2 把回退工具集（task_tools.go）当成 MCP 工具集引用。实际上生产的 MCP 工具集里一直有 create_task，而没有 report_progress 和 create_artifact | tools_task.go:16-231 与 engine/task_tools.go 对比【事实】 |
| F3 | fetch_url_text.py 的注释说 RunScript 有自己的 context 超时，实际上 RunScript 只继承调用方的 ctx | pyscripts/fetch_url_text.py:38-39、uvbridge/uv_manager.go:388-393【事实】 |
| F4 | 看板第一列的内部 key 是 `todo`，文案是"待处理"。文案对老板没有问题，但文档里不要把这一列叫作"待办" | web/src/views/TasksView.vue:19【事实】 |

## 6. 术语表

| 中文 | 英文/代码 | 指什么 | 不指什么 |
|---|---|---|---|
| 看板任务 | task | 组织承诺，有承接人、有验收 | agent 自己的步骤 |
| 执行尝试 / 执行记录 | run（`task_runs`） | 系统对已分派任务的一次执行 | 后台作业 |
| 自动执行 | auto-execution on assignment | DSN_50 的"分派即执行" | "后台任务" |
| 待办 / 计划 | plan（todo） | agent 自己的步骤清单 | 看板的"待处理"列 |
| 后台作业 | background job | agent 发起、不等它返回的进程 | 任务执行 |

## 7. 需要老板决定

1. **子任务是否定义为委派单元**（M3）：定义后，父任务承接人不能给自己建子任务，IC 也不能再拆自己的任务，只能请上级分派。是否同意？
2. **自己承接的尺度**（M1）：是允许 Manager 及以上"登记 + 自己承接"，还是更严格，agent 一律不能给自己分派、只能由老板或上级分派？
3. **待办的排期**：直接排进下一个迭代（P1），还是等 `task_runs` 的时长数据出来再定？
4. **后台作业的立项触发条件**（§4）是否认可？
