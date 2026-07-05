---
id: "20260705-runtime-currentroom-race-tech-debt"
title: "技术债：agent.Runtime.CurrentRoom 裸字段并发写根治（多 scheduler 同族 race）"
status: done
assignee: lead
priority: P3
created: "2026-07-05"
updated: "2026-07-05"
tags: [tech-debt, concurrency, data-race, runtime, scheduler]
depends_on: []
---

# 技术债：agent.Runtime.CurrentRoom 裸字段并发写根治（多 scheduler 同族 race）

## 背景

[[20260704-scheduler-fanout-turnid-race]] 验收期间，corpit-qa 做防御性同族扫描发现：
`agent.Runtime.CurrentRoom` 是裸 string 字段，`rt.WithCurrentRoom(roomID)` 直接赋值无锁。
orchestration_scheduler 已在本次通过 "pre-fanout 单次赋值 + 移除 per-call 写" 绕开
（修复在 `orchestration_scheduler.go` 内，未越界到 `agent/runtime.go`），但**根因未根治**。
QA 扫描 5 个 scheduler，其余并发路径仍存在同族 race 暴露面：

| 文件 | 并发路径 | 风险 |
|------|---------|------|
| `internal/engine/event_scheduler.go:480` (invokeAgent) | per-member fanout goroutine + StatusThinking check-then-set 非原子 | **中等** |
| `internal/engine/auto_chat_scheduler.go:657/689/717` | per-event goroutine + evaluateAgents per-member goroutine | **中等偏高** |
| `internal/engine/scheduler.go:385` / `internal/engine/onboarding.go:242` | 单 goroutine 顺序 | 低 |

并发消息事件下，两个 goroutine 可能对同一 agent Runtime 同时调 `WithCurrentRoom`
→ write-write / write-read race，与已修的 orchestration_scheduler 修复前**同构**。

## 目标

在 `internal/agent/runtime.go` 给 `CurrentRoom` 加并发保护（`sync.RWMutex` 或 `atomic.Value`），
根治裸字段写，使所有 scheduler 的 `WithCurrentRoom` 调用天然安全。

## 子任务

- [x] 评估根治方案：`sync.RWMutex`（读多写少、兼容性好）vs `atomic.Value`（无锁但 interface 装箱）—— designer 给倾向
- [x] `agent/runtime.go`：CurrentRoom 字段加锁或改 atomic，`WithCurrentRoom` + 所有读路径同步改造
- [x] 回归三个并发 scheduler（orchestration / event / auto_chat）`-race -count=3`
- [x] 评估能否回滚 orchestration_scheduler 的 `pinRoomContextOnMembers` 绕开（根治后可能不再需要）

## 验收标准

- [x] `agent/runtime.go` CurrentRoom 并发安全（读路径 + 写路径）
- [x] 三个并发 scheduler（orchestration / event / auto_chat）`-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`
- [x] 非 `-race` 全套回归通过

## 方案决策（designer 评估）

> 评估时间 2026-07-05；本节为聚焦方案评估（非完整 DSN），engineer 拿到可直接照改。
> 所有"实测"均经 LSP findReferences + `rg -F` fixed-string grep 交叉验证。

### 实测前置事实（决策依据）

| 维度 | 实测结果 | 验证手段 |
|------|---------|---------|
| `*agent.Runtime` 构造路径 | **全部经 NewRuntime 工厂**；裸字面量 `&Runtime{}`/`agent.Runtime{}` 在 internal/ 下**零处**（仅 runtime.go:44 工厂内部、docs/design/ 文档各一处） | `rg -F '&Runtime{'` / `rg -F 'agent.Runtime{'` |
| NewRuntime 生产调用点 | `internal/engine/engine.go:523`（tempRT，不进 registry、不读 CurrentRoom）+ `engine.go:698`（rt 进 registry） | LSP findReferences(NewRuntime) |
| CurrentRoom 字段读点 | 生产代码共 7 处：runtime.go:134/147/191/227/243/285（6 处日志）+ mcp/server.go:454（跨包字段读） | LSP findReferences(CurrentRoom field) |
| WithCurrentRoom 调用点 | 8 处生产代码：orchestration_scheduler.go:433/583、event_scheduler.go:480、auto_chat_scheduler.go:657/689/717、scheduler.go:385、onboarding.go:242 | LSP findReferences(WithCurrentRoom) |
| event_scheduler 并发路径 | invokeAgent 被 **6 个 `go func`** 调用（lines 341/381/409/421/446/457），其内 line 480 `rt.WithCurrentRoom` 为真实并发 race | `rg -n 'go func\|invokeAgent' event_scheduler.go` |
| auto_chat 并发路径 | `go s.onMessage` (line 161) → generateReply/Direct/Stream per-call 写（lines 657/689/717），真实并发 race | 同上 |
| scheduler / onboarding | invokeAgentWithPass 无 goroutine 调用方；onboarding.go:242 顺序调用 —— 低风险（与 lead 标注一致） | `rg -n 'invokeAgentWithPass\|go func' scheduler.go` |
| 同结构体既有原语 | `status atomic.Value`（runtime.go:24）、`toolMsgSent atomic.Int32`（line 39），均经 getter/setter 访问 | runtime.go 直读 |

---

### 决策点 1 —— 根治原语选型：`atomic.Value`（推荐）

**倾向：`atomic.Value`**（与 `status` 字段同型）

理由：

1. **模式一致性（首要）**：同结构体 `status` 已是 `atomic.Value`、`toolMsgSent` 已是 `atomic.Int32`，再加一个 `atomic.Value` 零认知负担；引入 `sync.RWMutex` 会给 Runtime 带来前所未有的新原语类型。

2. **编译期根治（关键）**：atomic.Value 字段必须 unexport（`currentRoom atomic.Value`），则 mcp/server.go:454 的 `rt.CurrentRoom` 裸字段读**编译期即失败**，强制走 getter —— 编译器帮你找全所有外部读点。RWMutex 若保留 exported 字段则外部裸读仍编译通过（隐患）；若同样 unexport，则读路径改造量与 atomic 持平但 getter 更啰嗦（RLock/defer/RUnlock vs 单行 Load+assert）。

3. **零值 Load panic 风险已排除**：实测 grep 确认所有 `*Runtime` 经 NewRuntime 构造，可在工厂内 `rt.currentRoom.Store("")` 强制初始化；无裸字面量、无第二条构造路径。

4. **API 对称**：新增 `CurrentRoom() string` getter 与既有 `GetStatus() AgentStatus`、`GetProvider()` 命名风格一致。

5. **性能无关**：CurrentRoom 是日志/上下文字段，低频访问，interface 装箱/类型断言开销可忽略。

**诚实给出 atomic.Value 弱于 RWMutex 的场景**：若未来需要把 CurrentRoom + 其他上下文字段（如 RoomName、Topic）作为**多字段原子快照**读取，单字段 atomic.Value 不够（要么打包成 struct 存一次 atomic.Value，要么 RWMutex）。当前无此需求，YAGNI。

#### 读路径改造清单（决策点 1 落地）

字段定义（runtime.go:34）：
```
CurrentRoom  string
```
改为 unexport：
```
currentRoom atomic.Value // stores string
```

写路径（runtime.go:67-70 `WithCurrentRoom`）：
```
r.CurrentRoom = roomID
```
改为：
```
r.currentRoom.Store(roomID)
```

NewRuntime（runtime.go:43-53）在 `rt.status.Store(StatusIdle)` 之后追加一行：
```
rt.currentRoom.Store("") // 初始化，避免零值 Load panic
```

新增 getter（建议放在 SetStatus 附近，与 GetStatus 对称）：
```
// CurrentRoom returns the agent's current room ID (concurrency-safe).
func (r *Runtime) CurrentRoom() string {
	return r.currentRoom.Load().(string)
}
```

7 处读点替换（字段读 → getter 调用）：

| 文件:行 | 现 | 改为 |
|---------|----|------|
| internal/agent/runtime.go:134 | `"room", r.CurrentRoom` | `"room", r.CurrentRoom()` |
| internal/agent/runtime.go:147 | `"room", r.CurrentRoom` | `"room", r.CurrentRoom()` |
| internal/agent/runtime.go:191 | `"room", r.CurrentRoom` | `"room", r.CurrentRoom()` |
| internal/agent/runtime.go:227 | `"room", r.CurrentRoom` | `"room", r.CurrentRoom()` |
| internal/agent/runtime.go:243 | `"room", r.CurrentRoom` | `"room", r.CurrentRoom()` |
| internal/agent/runtime.go:285 | `"room", r.CurrentRoom` | `"room", r.CurrentRoom()` |
| internal/mcp/server.go:454 | `return rt.CurrentRoom` | `return rt.CurrentRoom()` |

注意：字段名 `currentRoom`（unexport）与方法名 `CurrentRoom`（exported）不冲突，gofmt 接受。

---

### 决策点 2 —— `pinRoomContextOnMembers` 绕开：**保留，仅更新注释**（不回滚）

**结论：根治后不要恢复 generateFanoutReply 的 per-call `rt.WithCurrentRoom`。保留 pinRoomContextOnMembers，把"避 race"的过期注释改为"语义覆盖"理由。**

理由：

1. **pin 有独立语义价值**：pinRoomContextOnMembers 在 fanout 启动时给**全部当前成员**预置 room 上下文，覆盖**不发言的成员**。这些成员可能经 MCP 工具间接触发 `resolveCurrentRoom`（mcp/server.go:451）—— 若回滚为 per-call 写，只有被选中发言的成员才被写入 CurrentRoom，其余成员读到空串或上一个 room 的残留值，是**行为退化**。

2. **per-call 写无增量价值**：注释（orchestration_scheduler.go:670）已明确"all goroutines use the same s.roomID"——pin 写与 per-call 写结果完全相同，per-call 写只是恢复"与其他 scheduler 对称"的审美收益，无功能收益。

3. **风险/收益不对等**：P3 技术债不值得为审美收益冒隐式行为退化风险（即便概率低）。

4. **根治后注释理由过期必须更新**：现有注释把"避免 race detector 报错"作为存在理由，根治后该理由失效，会误导未来维护者以为 race 是靠 pin 绕开的（实际已由 atomic 兜底）。注释必须更新为 pin 的真实价值。

#### 注释更新清单（决策点 2 落地，不回滚）

**orchestration_scheduler.go:553-560**（startEventFanout 内的绕开注释块）：
- 现文：`the per-call rt.WithCurrentRoom write that would otherwise race when multiple fanout goroutines invoke the same Runtime concurrently (WithCurrentRoom mutates rt.CurrentRoom without synchronization). ... keeping the race detector happy.`
- 改为：说明 CurrentRoom 已由 atomic 保护、race 不再是理由；pin 的目的是**为所有成员（含不发言成员）预置 room 上下文，供 MCP resolveCurrentRoom 等间接路径读取**。

**orchestration_scheduler.go:571-574**（pinRoomContextOnMembers docstring）：
- 删除：`after it returns, no fanout-path code writes rt.CurrentRoom, so concurrent reads in rt.Chat are race-free.`
- 改为：`为所有当前成员预置 room 上下文。即便不发言的成员也可能经 MCP 工具触发 resolveCurrentRoom 读取此字段，pin 保证其值正确。CurrentRoom 字段本身已 atomic 化，pin 不再是并发安全的必要条件。`

**orchestration_scheduler.go:664-670**（generateFanoutReply docstring）：
- 删除：`CurrentRoom is NOT set here: ... Setting it per-call would race with sibling fanout goroutines ... (rt.CurrentRoom is a plain string field, not atomic).`
- 改为：`CurrentRoom 已由 startEventFanout 的 pinRoomContextOnMembers 预置（见上），所有成员共享同一 s.roomID，无需 per-call 重写。`

---

### 给 Engineer 的实施要点

- **字段改造（runtime.go:34）**：`CurrentRoom string` → `currentRoom atomic.Value`（unexport）。无需新增 import（`sync/atomic` 已在 line 7）。
- **NewRuntime 初始化（runtime.go:43-53）**：`rt.status.Store(StatusIdle)` 之后追加 `rt.currentRoom.Store("")`，杜绝零值 Load panic。
- **WithCurrentRoom（runtime.go:67-70）**：`r.CurrentRoom = roomID` → `r.currentRoom.Store(roomID)`。
- **新增 getter `CurrentRoom() string`**：放 SetStatus 附近，返回 `r.currentRoom.Load().(string)`。
- **替换 7 处读点**：按上表"读路径改造清单"逐行改（runtime.go × 6 + mcp/server.go:454 × 1）。
- **不要回滚 pinRoomContextOnMembers**，只按"注释更新清单"改 3 处注释（orchestration_scheduler.go:553-560 / 571-574 / 664-670）。
- **回归**：`go test -race -count=3 ./internal/engine/ ./internal/agent/` 三大并发 scheduler 零 `WARNING: DATA RACE`；`go build ./...` + `go vet ./...` 确认无其他包残留 `rt.CurrentRoom` 字段访问。
- **风险提醒**：atomic.Value 要求所有 Store 类型一致，本方案全部 Store string，一致；测试中**禁止新增**裸 `&Runtime{}` 字面量（当前实测无）。

## 备注

- **优先级 P3**：生产并发场景偶发，非阻断；现有绕开已保护 orchestration 路径
- 发现于 [[20260704-scheduler-fanout-turnid-race]] QA 防御性同族扫描
- 涉及 `agent.Runtime` 公共结构改动 + 跨 5 个 scheduler 读路径，**实施前建议评估是否需要 DSN**（接口/字段变更，向后兼容风险）—— 实施时由 lead 判断
