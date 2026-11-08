# 调研：agent 后台执行 + 轮询读取结果（2026-11-07）

> **后续**：2026-11-08 已按本调研实施，设计与实施记录见 [DSN_50](../design/DSN_50_background_task_execution.md)。实施中额外发现：分派的任务在 AutoChat 房间里无人执行、完成声明绕过交付物闸门、WorkCycleScheduler 自身三处缺陷——均已在 DSN_50 中修复。

问题：OPC 的多个 agent 能否把一个任务放进后台、用轮询机制读取执行结果？流行 harness 都这么做，我们缺什么、要不要做。

## 结论（TL;DR）

1. **前提不成立**：DSN_45/46 之后 Corpit 已无任何 CLI harness agent。所有 agent = 进程内 langchain-golang `Invoke()`（HTTP 调 LLM API），uvbridge 只是 uv/Python 桥。所以「把 harness 放后台」翻译成 Corpit 语境 = 「agent 执行可分离 + 按任务 ID 拿终态结果」。
2. **业界正在撤离「阻塞轮询」**：Claude Code v2.1.277 直接删除了 `TaskOutput(block=true)` 工具，后台任务输出改落文件 + `Read` 读；子代理默认后台 + 完成通知注入后续 turn。方向是「状态机 + 产物落盘 + 事件通知」，不是长轮询。
3. **Corpit 已有 ~60% 基础设施**：任务 FSM（CAS 写）+ EventBus + SSE + artifact 表 + agent 间委托链（assign → event → 对方跑 → 结果回房间）。缺的是结果落任务、崩溃恢复、前端消费、以及一段写了没接线的轮询调度器。
4. **要做，但不是建新子系统**：四个小块（见 §5）。真正的「分离执行」（作业表 + 独立 worker）推迟到 IM 桥/多进程需求出现。

## 1. 业界机制三种形态

### A. 状态机轮询 API（云端异步 agent 标准）
- **Devin**：`POST /sessions` 拿 session_id → 官方推荐 `sleep(10)` + `GET /sessions/{id}` 轮 status，终态 `exit/error/suspended`；产物走 attachments API。
- **Google Jules**：session state 9 值枚举（QUEUED/PLANNING/AWAITING_PLAN_APPROVAL/…/FAILED/COMPLETED）+ activities 增量拉取 + PR 产物。
- **OpenAI Responses background mode**：`background:true` 启动 → `GET /v1/responses/{id}` 轮 `queued/in_progress`；`background+stream` 可用 `sequence_number` 游标断点续传。Assistants API 的 run.status 轮询已于 2026-08-26 sunset。
- **GitHub Copilot coding agent**：无公开轮询 API；完成信号 = 把你加为 PR reviewer 触发通知，结果 = draft PR。

### B. 事件通知（本地 harness 新主流）
- **Claude Code**：子代理默认后台（fork 模式），结果「作为完成通知注入后续 turn」而非轮询；hooks 有 `Stop`/`SubagentStop`/`TaskCompleted`。
- **Codex CLI**：`notify = ["脚本"]` turn 完成回调；app-server JSON-RPC 推 `turn/completed`。
- **Gemini CLI**：`backgroundCompletionBehavior` 可配 `silent/inject/notify`。
- **OpenAI webhooks**：`response.completed` 推送 + 72h 指数退避重试 + `webhook-id` 幂等键。

### C. 产物落盘 + 读文件（社区与官方趋同）
- **Claude Code v2.1.277**：后台任务输出写文件，agent 用 `Read` 读 —— 官方机制与社区 tmux/nohup + tail 招数同构。
- **Codex** `-o/--output-last-message` 最终消息写文件；**OpenHands** `--json > output.jsonl` 事件流落盘；社区标准做法「never stream raw output，落日志按需 tail/grep」。
- **Amp**：thread 服务端持久（CLI 退出不死），`amp threads markdown` 导出结果。

### D. 会话持久化 / resume（分离执行的前提）
- Claude Code `claude -p --output-format json` 拿 session_id + `--resume`；Codex rollout 文件 + `codex exec resume <SESSION_ID>`；Gemini checkpoint + `--resume`；Goose sessions SQLite；Claude Agent SDK 子代理也能带 agentId 再 resume。

## 2. Corpit 现状（file:line 实测）

- 执行链：`EventTaskAssigned` → `go triggerAgentWork`（event_scheduler.go:328）→ **同步阻塞** `rt.WorkOnTask`（:921）→ `QuerySync` → `agent.Invoke`（langchain.go:452），多轮工具循环跑完才返回。
- 结果回流 = **函数返回值 + 事件**，非轮询：report → `EventAgentWorkDone`（event_scheduler.go:930-935）→ 房间消息 → SSE 推前端。任务状态靠 agent 自调 `update_task_status` 工具 CAS 写（task.go:171-233）。
- 已有后台作业先例：memory reindex（reindex.go:72-136）= 立即返回 running 快照 + 后台 goroutine + 前端轮询（MemorySettings.vue:240-252）。
- **WorkCycleScheduler 完整实现但生产零接线**（work_cycle_scheduler.go，含 5s 轮询 pollLoop、产物完成门 taskArtifactGate、MaxConcurrentPerAgent=1）——正是用户想要的「轮询机制」，但是死代码。
- 旧 Claude CLI 时代的 Stop/PostTool 钩子（engine.go:824-832 装配）已无 provider 消费者。

## 3. 缺口（对照业界）

| # | 缺口 | 业界对照 | 现状证据 |
|---|------|---------|---------|
| G1 | **最终结果不落任务行**：report 只进房间消息，`GET /tasks/:id` 拿不到「这次执行的产出摘要」，要翻聊天记录 | Devin attachments / Claude 落文件+Read / Codex -o | event_scheduler.go:382 |
| G2 | **agent 之间无法按 ID 读结果**：生产 MCP 任务工具是 corpit_create_task/create_subtask/update_task_status/assign_task/list_my_tasks（tools_task.go），没有 `get_task_result`——委托方只能等房间消息撞进上下文。（更正 2026-11-08：初稿误引了 task_tools.go 的无 bridge 回退工具集） | Claude 子代理完成通知 / async_launched→completed 两段式 | internal/mcp/tools_task.go |
| G3 | **执行不可分离、崩溃无恢复**：goroutine 随进程死，重启后 in_progress 任务成孤儿，无启动扫描/超时回收 | Codex rollout + resume / Amp 服务端 thread / Jules state 机 | 无任何 in_progress 恢复逻辑 |
| G4 | **前端不消费任务事件**：`task.created/updated/completed` 在 SSE 白名单（ws.go:48-50）但前端零 handler；Tasks 页 onMounted 拉一次不刷新 | 所有 harness 的通知面板 | TasksView.vue:23-27 |

## 4. 要不要做：做小块，不建子系统

**不做**：照抄 TaskOutput 长轮询（官方已删）；分离执行架构（作业表 + 独立 worker 进程）——单进程 OPC 用不上，等 IM 桥（飞书 bot 长连接）落地时再评估。

**做**（按优先级）：

1. **P0 — 结果落任务**：`EventAgentWorkDone` 时把 report 摘要写到 task 行（新列或 artifact 类型 `final_report`）。一行数据让 `GET /tasks/:id` 立刻变成业界 A 类轮询端点。顺带 G2：加 MCP 工具 `get_task_result(task_id)`（带权限校验），委托方 agent 可主动查。
2. **P0 — 前端接线**：Tasks 页消费 `task.*` SSE（事件已在白名单里，白送的），替代一次性拉取。
3. **P1 — 崩溃恢复**：Engine 启动扫描 in_progress 孤儿 → 置 failed 或重新入队（任务 FSM 的 CAS 机制已备好）；`triggerAgentWork` 补执行超时（WorkCycle 的 120s ThinkTimeout 可抄）。
4. **P1 — WorkCycleScheduler 二选一**：接线（获得 5s 轮询工作循环 + 产物完成门 + 每 agent 并发上限）或删除死代码。倾向接线：artifact 完成门是「agent 自报 completed」之外唯一的客观验收闸，OPC 质量需要它。
5. **P2 — 推迟**：IM 桥落地时再上「分离执行」（作业表/通知推送），届时 G3 的升级版一起做。

## 5. 出处

- Claude Code: tools-reference / sub-agents / headless / hooks（code.claude.com/docs）
- Codex: developers.openai.com/codex/noninteractive、codex-rs/app-server README、config advanced
- Gemini CLI: geminicli.com/docs/cli/headless、session-management
- Cursor: cursor.com/docs/cli、/cloud-agent；Amp: ampcode.com/docs/threads、/cli/execute-mode
- Goose: block.github.io/goose/docs、deepwiki.com/block/goose；OpenHands: docs.openhands.dev headless
- Devin: docs.devin.ai/api-reference/common-flows；Jules: developers.google.com/jules/api
- OpenAI: background mode / webhooks / agents-api / assistants migration（developers.openai.com）
- Anthropic 多代理研究系统：anthropic.com/engineering/built-multi-agent-research-system（子代理输出写文件、只回传轻量引用）
