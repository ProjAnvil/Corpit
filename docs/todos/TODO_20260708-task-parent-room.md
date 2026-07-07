# TODO: Task 在父 Room 语境下编排（取消一对一 orchestration-room）

- **status**: review
- **created**: 2026-07-08
- **owner**: engineer
- **source**: 用户反馈 "task 是在 room 的 context 语境下生成的。task 面板点击应该跳转到对应 room。数据库应该有 room 对应 task 的关系。"

## 背景

`internal/engine/task_orchestrator.go:186-199`（旧版）每个 task（无 RoomID）被编排时
**自动建一个 `orchestration-<taskID>` room**（一对一），邀请 CEO 进去编排。导致 room 膨胀
（用户一个项目拆 10 个 task → 10 个 room），且这些 room 与用户协作 room 割裂
（task 不在生成它的 room context 里）。

同时 `internal/engine/task.go` 的 `TaskManager.CreateTask` 也有 `autoRoom` 参数，
为每个 task 建独立的 `task-<id>` room —— 同样的一对一 room 膨胀问题。

## 产品方向

- **room 是 task 的 context**：task 在某个 room 里产生/编排，不另建 room
- **task.room_id 是跳转依据**：task 面板点击 → 跳转到 task 所属的 room
- DB 已有 `task.room_id` 字段，关系本就在，只是旧模型「无 room 时建新 room」导致割裂

## 验收标准

- [x] 创建 task 必须绑定 room（无 room 报错，不建 orchestration- room）
- [x] task 编排在 task.RoomID（父 room）进行，**不再产生 orchestration- 新 room**
- [x] task 面板点击 task → 跳转到 task.room_id 对应 room
- [x] task DTO 含 room_id + room_name
- [x] 现有有 room_id 的 task 不破坏
- [x] `go build/vet/test` exit 0；`go test -race` 无 race；vitest 全绿（除 1 个预先存在的 router 失败）

## 红线

- task 无 RoomID 时绝不建新 room（报错/跳过）
- 不改 task 表 schema（room_id 已存在）
- 不改 ~/.claude/settings.json / DB 数据

---

## 实施记录

### 1. task_orchestrator.go（核心）

**删除** line 186-199 的"task 无 RoomID 时建 orchestration-room"逻辑。

新行为：
- `task.RoomID == ""` → `slog.Warn("task has no room_id, cannot orchestrate")` + `return`
  （跳过编排，不建 state，绝不建新 room）
- `task.RoomID != ""` → 直接用 task.RoomID（父 room），CEO `JoinRoom` 进去
  （幂等 —— CEO 可能已在里面）

### 2. TaskManager.CreateTask 签名变更（`internal/engine/task.go`）

**旧签名**：`CreateTask(ctx, title, description, createdBy string, priority int, autoRoom bool)`
**新签名**：`CreateTask(ctx, title, description, createdBy string, priority int, roomID string)`

- 移除 `autoRoom` 自动建 `task-<id>` room 的逻辑
- `roomID` 直接赋给 `task.RoomID`（DB 写入时用）
- `roomID` 可为空（TaskManager 不报错；调用方负责校验）—— 保留容错，避免内部调用链炸

**【待 lead 确认】** 是否改为强制非空（return error when roomID == ""）。当前选择保守
（调用方校验），如果产品后续要锁死，可在 TaskManager 层加校验。

### 3. MCP 工具 corpit_create_task（`internal/mcp/tools_task.go`）

- 移除 `auto_room` 参数，新增 `room_id` 参数（optional）
- tool description 改为说明 "task 在当前 room context 下创建"
- 用 `s.resolveRoomID(sess, args)` 三层 fallback 解析 room_id：
  1. 显式 room_id 参数
  2. agent 的 currentRoom（resolveCurrentRoom）
  3. agent 最近创建的 room（last_created_room，TTL 内）
- 三层都解析不出来 → 报错 `"task requires a room context: %w"`

### 4. HTTP API（`internal/api/handlers/handlers.go`）

- `createTaskReq.AutoRoom` → `RoomID string`
- RoomID 必填校验：空 → 400 `"task requires a room context (room_id)"`
- **taskDTO 新增 `RoomName string` 字段**（json `room_name,omitempty`）
- 新增 helper `h.roomName(ctx, roomID)` 单查 + `h.roomNameMap(ctx)` 批量查
- `toTaskDTO` 签名加 `roomName string` 参数，三个调用点同步更新
  （CreateTask / ListTasks 批量 enrich / GetTask）
- `ws.go` 的 SSE `normalizeEventData` 传空 roomName（事件无 room 上下文，前端用 roomMap 兜底）

### 5. 前端（`web/src/`）

**已就绪**：`web/src/views/TasksView.vue` 之前已实现：
- `gotoRoom(task)` → `router.push('/chat/${task.room_id}')`（router 实际路径 `/chat/:id`）
- task 卡片 `@click="gotoRoom(task)"`
- room name 显示（通过 `roomMap` 解析）
- type `Task` 新增 `room_name?: string` 字段对齐后端 DTO（兜底，TasksView 仍用 roomMap 优先）

**【待 lead 确认】** 任务描述原话写 `/room/`，但 router 实际是 `/chat/:id`。保持现状（`/chat/:id`）。

### 6. 测试同步

- `setupTaskTest`（task_test.go）改为返回第 5 个值 `roomID`（在 setup 里建真实 room）
- 所有 `CreateTask(..., false)` → `CreateTask(..., "")`
- 所有 `CreateTask(..., true)` → `CreateTask(..., roomID)`（用真实 room）
- `TestTaskManager_CreateTaskWithAutoRoom` → `TestTaskManager_CreateTaskWithRoomID`
- `TestTaskOrchestrator_OnTaskCreated_CreatesRoom` → 拆为两个：
  - `TestTaskOrchestrator_OnTaskCreated_SkipsWithoutRoomID`（验证无 RoomID 跳过）
  - `TestTaskOrchestrator_OnTaskCreated_UsesParentRoom`（验证用父 room）
- `TestTaskOrchestrator_OnTaskCreated_FindsCEO` 给 task 加 RoomID（新逻辑下无 RoomID 会被跳过）
- `handlers_test.go` 新增 `TestCreateTask_RequiresRoomID`（验证 400 拒绝）
- 受影响文件：task_test.go / artifact_test.go / event_scheduler_test.go /
  work_cycle_scheduler_test.go / handlers_test.go / task_orchestrator_test.go / e2e_test.go

---

## 验证输出（原始命令）

```
go build ./...           → Success
go vet ./...             → No issues found
go test ./...            → 1432 passed in 13 packages
go test -race ./internal/engine/... ./internal/api/handlers/... ./internal/mcp/...
                         → 815 passed in 3 packages
vitest run               → 340 passed, 1 failed（预先存在的 router 测试，与本改造无关）
```

**预先存在的失败**：`web/src/router/__tests__/index.spec.ts` 的 "router has a root chat route"
期望 `chat` 路由 path = `/`，但代码实际是 `/chat`。`git status` 确认 router 文件未在本改造
改动范围内，是历史遗留。

---

## 改动文件清单

后端：
- `internal/engine/task_orchestrator.go`（删 orchestration-room 创建逻辑）
- `internal/engine/task.go`（CreateTask 签名 autoRoom → roomID）
- `internal/mcp/tools_task.go`（corpit_create_task 用 resolveRoomID）
- `internal/api/handlers/handlers.go`（CreateTask RoomID 必填 + taskDTO + RoomName + helpers）
- `internal/api/handlers/ws.go`（toTaskDTO 适配新签名）

后端测试：
- `internal/engine/task_test.go`（setupTaskTest + CreateTask 调用全量改造）
- `internal/engine/task_orchestrator_test.go`（拆分 + 加 RoomID）
- `internal/engine/artifact_test.go`
- `internal/engine/event_scheduler_test.go`
- `internal/engine/work_cycle_scheduler_test.go`
- `internal/api/handlers/handlers_test.go`（+ TestCreateTask_RequiresRoomID）
- `tests/e2e/e2e_test.go`

前端：
- `web/src/types/index.ts`（Task 加 room_name）

## 设计两难（待 lead 确认）

1. **TaskManager.CreateTask 是否强制 roomID 非空**：当前保守（可空，调用方校验）。
   若要锁死，在 TaskManager 层加 `if roomID == "" return error`。
2. **前端跳转路径 `/chat/:id` vs 任务原话 `/room/`**：保持 router 实际路径 `/chat/:id`。
