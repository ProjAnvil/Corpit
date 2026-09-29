# OPC 产品差距调研与实现决策（2026-09-28）

> 调研方法：Tavily 外部检索（OMC 官网/GitHub/arXiv 论文、2026 agent observability 市场分析、Vibe Kanban/Heym agentic kanban、多 agent 可靠性研究）+ Corpit 代码盘点（HEAD `48b1a7a`，go build/vet 干净）。承接 2026-09-12 全景调研（OneManCompany/OWL/ChatDev/MetaGPT/TheAgentCompany）。

## 1. 竞品现状速览

**OneManCompany（OMC）** 已从 Demo 演进为论文级框架（arXiv:2604.22446，PRDBench 84.67%，较此前 SOTA +15.5pt）：

- 任务流：EA 路由 → COO 分解子任务 → 团队执行 → **质量门（review/迭代/checkpoint）→ CEO 批准**。
- E2R（Explore-Execute-Review）树搜索：review 通过则质量信号**向上传播**解锁依赖节点；拒绝则重新分解。完成判定是确定性的 review 动作，不是 LLM 自述。
- 组织机制：Talent Market 招聘、绩效评估管线（每 3 项目自动 review，3 连败进 PIP）、1-on-1 coaching 永久塑形。

**行业数据（2026 observability 市场分析，guptadeepak.com）**：多 agent 系统 14 种失败模式中——系统设计 44.2%、**agent 间错位 32.3%、任务验证问题 23.5%**。monday.com 的 agent 治理模式（simulation mode + approval workflow + 全量 audit trail）成为商业标杆。

**看板（kanban）**：Vibe Kanban 2026 年 24k★，Heym 提出"board 即编排层"——看板已被验证为**监督自主 agent 的成熟交互面**，而非单纯任务列表。

**工程路线共识**："LLM + 状态机"——状态机的确定性/可审计/可恢复正是 LLM 所缺；任务状态流转应由确定性代码持有，LLM 只请求流转。

## 2. Corpit 四维度差距

| 维度 | Corpit 现状 | 差距结论 |
|---|---|---|
| Kanban | 后端 7 态 FSM 完整（`task_repo.go`），前端 4 列看板**只读**；**无任何 HTTP 端点可改状态/指派/取消**（`server.go:113-116` 仅 create/list） | 人类 CEO 无监督入口——OMC 的 "You Approve" 环节 Corpit 缺失 |
| 审计 | harness（产物验收/落点审计/压缩重注入）+ MCP 全量 + 生命周期事件，**领先多数开源竞品** | 盲区：task.updated/completed 事件不带主体（审计行 agent_id 为空，**无法回答"谁改的状态"**）；EventTaskAssigned 未订阅；配置变更不审计 |
| Agent 关系 | 双模型（org 层级 + social graph 衰减边）+ 关系图页面均已实现，比 OMC 丰富 | 两模型互不关联、orchestrator 组队不看关系——研究性工作，非瓶颈 |
| 更新稳定性 | 三写方（LLM 工具 / WorkCycleScheduler / orchestrator）并发；repo `UpdateStatus` 无条件 UPDATE，**FSM 校验存在 TOCTOU**；双写者冲突（LLM 已置 completed 后 scheduler 再写被拒）；WorkOnTask 失败任务**卡 in_progress 无重试无 blocked**；scheduler 置 completed **不检查 ExpectedArtifacts** | **最大缺口**，正对应行业 23.5% 任务验证失败 + 32.3% agent 间错位类别 |

## 3. RICE 评估与决策

| 候选 | Reach | Impact | Confidence | Effort | 决策 |
|---|---|---|---|---|---|
| A. 状态更新稳定性加固（CAS + 幂等 + 失败→blocked + 完成前验收） | 高（每次任务执行） | 高 | 高（代码路径明确） | 中 | **本轮实现** |
| B. 任务 HTTP 写 API + actor 审计主体 + 审计补盲 | 高（人类监督入口） | 高（CEO 审批工作流前提） | 高 | 低-中 | **本轮实现** |
| C. 看板前端交互（拖拽/创建/详情） | 中 | 中 | 中 | 中 | 延后（依赖 B 的 API，单独迭代） |
| D. orchestrator 智能组队（社交图/技能选人） | 低 | 中 | 低 | 高 | 不做（研究性） |
| E. 配置变更/agent 间消息审计 | 低 | 中 | 高 | 低 | 不做（记入后续） |

**判断依据**：用户核心问题"是否每次都能稳定地进行更新"直指 A；OMC 的质量门/CEO 批准工作流对应 B；A+B 合起来把 Corpit 的任务闭环从"agent 自述完成"升级为"确定性验收 + 人类可裁决"，与 OMC E2R 的确定性 review 语义对齐。

## 4. 实现方案（TDD：先红后绿）

**A. 稳定性**
1. `TaskRepo.UpdateStatusExpected(ctx, id, from, to)`：`UPDATE … WHERE id=? AND status=?` CAS 写，0 行返回 false；`TaskManager.UpdateTaskStatus` 改用它，false → 并发冲突错误。
2. 幂等：目标状态 == 当前状态时 no-op 成功（多写方重复写不再报错）。
3. `UpdateTaskStatusBy(ctx, id, status, actor)`：actor 进入事件（Data.actor + Event.AgentID），原签名包装为 actor=""；审计行自此有主体。
4. WorkOnTask 失败 → 任务转 **blocked**（合法流转 in_progress→blocked；pollAssignWork 只扫 assigned，blocked 不会被无限重试，人工/LLM 可拉回 in_progress）。
5. 完成前验收：harness 增加任务级 `TaskArtifactCheck`；executeWorkCycle 置 completed 前检查 ExpectedArtifacts，缺失则转 **in_review**（质量门语义）+ room 消息 + 审计。

**B. API 与审计**
6. `PATCH /tasks/:id/status`（actor 默认 human）、`POST /tasks/:id/assign`、`DELETE /tasks/:id`（取消，级联子任务）。
7. `CancelTask` 补发事件（子任务取消不再绕过事件与审计）；audit.go 补订阅 `task.assigned`。

## 5. 后续路线（不在本轮）

看板前端交互（C）→ 配置变更审计（E）→ room 随任务完成归档策略 → OMC 式绩效评估管线（依托现有 DecisionRecord/审计数据）。

## 6. 实施结果（2026-09-28，TDD 红→绿完成）

第 4 节方案已全部落地，每项先写失败测试再实现：

| 项 | 实现位置 | 测试 |
|---|---|---|
| CAS 状态写 | `TaskRepo.UpdateStatusExpected`（task_repo.go） | task_status_cas_test.go ×3 |
| 幂等 + actor + 冲突 | `UpdateTaskStatusBy/FromBy`、`ErrTaskStatusConflict`（task.go） | task_status_stability_test.go ×4 |
| 任务级产物检查 | `TaskArtifactCheck`（harness.go，Stop-hook 校验同步复用） | task_artifact_check_test.go ×5 |
| scope 解析 | `Engine.ResolveAgentScopeDir`（engine.go，bootAgent 同规则） | internal ×2 |
| 失败→blocked / 缺产物→in_review | executeWorkCycle（work_cycle_scheduler.go）+ `taskArtifactGate` | internal ×3 |
| 取消级联发事件 | `CancelTaskBy`（task.go，子任务取消不再绕过事件/CAS） | 见上 |
| 审计补盲 | audit.go 订阅 `task.assigned` | audit_test.go ×1 |
| 人类监督 API | `PATCH /tasks/:id/status`（actor 默认 human，409 冲突）、`POST /tasks/:id/assign`、`DELETE /tasks/:id`（handlers.go + server.go） | task_write_api_test.go ×5 |
| 前端契约 | client.ts `updateTaskStatus/assignTask/cancelTask` | vue-tsc 通过 |

行为契约（多写方稳定性）：重复写同状态 = 幂等成功不发事件；状态被并发改走 = `ErrTaskStatusConflict`（API 层 409）；工作失败 = 任务落 blocked（poll 不再重拾，人工可拉回）；声称完成但交付物缺失 = 落 in_review + 审计 `task.artifact_missing`（stage=work_cycle）。验证：build/vet/gofmt 干净；repository、api、api/handlers、engine 全绿；全仓仅 provider Spike ×2 等存量失败（git worktree 对照 HEAD 确认）；web 380/381（唯一失败为已知 router spec 存量）。

**遗留（下一步）**：看板前端交互（拖拽/创建/详情，消费本次 API）；`in_review` 的人工批准回流 UX；配置变更审计；room 随任务族完成归档。
