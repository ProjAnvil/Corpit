# Corpit TODO — 2026-04-05 — Concurrency Interfaces（并发接口）

> **如何使用本模板**
> 1. 本文档由 PLAN 16 推迟项生成，聚焦并发安全加固 + Manager Interface 解耦。
> 2. 写之前先扫描源码（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 3. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
    task_p1_2[P1-2: AutoChatScheduler 构造参数改为接口]
    task_p2_1[P2-1: 补充 mock 实现用于单元测试]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: Engine scheduler map 并发安全 — 加 RWMutex 保护]
    task_p1_1[P1-1: 提取核心 Manager 接口定义 (interfaces.go)]
    task_p1_3[P1-3: AgentOnboarder 改用接口而非 struct]
    task_p2_2[P2-2: 并发安全测试 — race detector 验证]
    task_p2_3[P2-3: 接口兼容性编译时检查测试]
```

**列定义**：

| 列 | 对应状态 | 何时移入 |
|----|---------|---------|
| 待办 | `[ ]` | 创建 TODO 条目时 |
| 进行中 | `[~]` | Agent 开始实现时 |
| 待验证 | `[v]` | 实现完成，等待验证验收标准 |
| 阻塞 | `[!]` | 发现阻塞且无法自行解决时 |
| 已完成 | `[x]` | 验收标准全部通过时 |

---

## 背景

**触发因素**：PLAN 16 Phase 4 完成后，代码审查发现 Engine 中三个 scheduler map（`schedulers`、`edSchedulers`、`acSchedulers`）在无锁保护下被读写。当前是单协程调用低风险，但 API handler 可能并发触发 `StartGroupChat` / `StopConversation`，存在 data race 隐患。同时 Manager 层紧耦合具体 struct 实现，导致测试必须依赖真实 DB，可测试性和可扩展性不足。

**目标**：
1. 消除 scheduler map 并发安全隐患
2. 提取核心 Manager 接口，使 handler/mcp 层依赖接口而非具体 struct
3. 测试可使用 mock 实现，无需真实 DB

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标文件是否存在
find internal/engine -name "*.go" | xargs grep -l "schedulers\|edSchedulers\|acSchedulers" | grep -v vendor

# 2. 确认 scheduler map 读写位置
grep -n "schedulers\[" internal/engine/engine.go | head -20
grep -n "edSchedulers\[" internal/engine/engine.go | head -20
grep -n "acSchedulers\[" internal/engine/engine.go | head -20

# 3. 确认是否已有 schedMu 或其他并发保护
grep -n "schedMu\|sync.RWMutex\|sync.Mutex" internal/engine/engine.go

# 4. 确认现有接口文件是否已存在
find internal/engine -name "interfaces.go" -o -name "interface*.go"

# 5. 确认 AutoChatScheduler 和 Onboarder 的构造函数签名
grep -n "func New.*Scheduler\|func New.*Onboarder" internal/engine/*.go

# 6. 确认现有测试覆盖
grep -rn "func Test" internal/engine/*_test.go | grep -i "concurrent\|scheduler\|interface\|implement" | head -20
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时错误、data race、或阻塞核心产出。

### [x] P0-1: Engine scheduler map 并发安全 — 加 RWMutex 保护

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine.go`
  - 三个 scheduler map 在无锁保护下读写：
    ```go
    e.schedulers[roomID] = sched        // engine.go:459 — 写
    e.edSchedulers[roomID] = sched      // engine.go:509 — 写
    e.acSchedulers[roomID] = sched      // engine.go:761 — 写
    if sched, ok := e.schedulers[roomID] // engine.go:492 — 读
    if sched, ok := e.edSchedulers[roomID] // engine.go:496 — 读
    if sched, ok := e.acSchedulers[roomID] // engine.go:500 — 读
    ```
  - 当前无 `schedMu` 或任何 mutex 保护（grep 确认）
- **影响**：API handler 并发触发 `StartGroupChat` / `StopConversation` 时产生 data race，可能导致 scheduler 丢失或 panic
- **目标**：
  1. 在 Engine struct 中新增 `schedMu sync.RWMutex`
  2. 所有写操作加 `Lock()`/`Unlock()`
  3. 所有读操作加 `RLock()`/`RUnlock()`
  4. 通过 `go test -race` 验证无 data race
- **验收标准**：
  - `go test -race ./internal/engine/...` 全部通过
  - `TestEngine_ConcurrentSchedulerAccess` 测试通过
  - 并发 Start/Stop scheduler 不触发 race detector

**实现方案**：

```go
type Engine struct {
    // ...
    schedMu      sync.RWMutex
    schedulers   map[string]*RoomScheduler
    edSchedulers map[string]*EventDrivenScheduler
    acSchedulers map[string]*AutoChatScheduler
}
```

**写操作加锁**：
```go
e.schedMu.Lock()
e.schedulers[roomID] = sched
e.schedMu.Unlock()
```

**读操作加读锁**：
```go
e.schedMu.RLock()
sched, ok := e.schedulers[roomID]
e.schedMu.RUnlock()
```

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现（可测试性、可扩展性断裂）。

### [x] P1-1: 提取核心 Manager 接口定义 (interfaces.go)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/interfaces.go`（待创建）
  - 当前 handler/mcp/scheduler 层直接依赖具体 struct（如 `ChatRoomManager`、`AgentRegistry`）
  - 测试无法使用 mock，必须依赖真实 DB
- **影响**：无法为 scheduler 和 handler 编写快速单元测试；无法替换实现（如内存中实现用于集成测试）
- **目标**：
  1. 新建 `internal/engine/interfaces.go`，定义四个核心接口：
     - `RoomManager` — 聊天房间操作
     - `AgentStore` — Agent 查找操作
     - `SocialGrapher` — Agent 关系评分
     - `TopicTrackable` — 话题追踪操作
  2. 接口只包含**被跨包引用**的方法（engine 内部 struct 保持不变）
- **验收标准**：`go build ./internal/engine/...` 编译通过，接口定义完整

**接口定义**：

```go
// internal/engine/interfaces.go

// RoomManager defines chat room operations used by schedulers and handlers.
type RoomManager interface {
    CreateRoom(ctx context.Context, name, purpose, createdBy string) (*repository.ChatRoom, error)
    JoinRoom(ctx context.Context, roomID, agentID string) error
    LeaveRoom(ctx context.Context, roomID, agentID string) error
    InviteToRoom(ctx context.Context, roomID, agentID, invitedBy string) error
    SendMessage(ctx context.Context, roomID, senderID, content string, msgType repository.MessageType) (*repository.Message, error)
    GetMessages(ctx context.Context, roomID string, limit int) ([]*repository.Message, error)
    ListMembers(ctx context.Context, roomID string) ([]*repository.RoomMember, error)
    ListRoomsByAgent(ctx context.Context, agentID string) ([]*repository.ChatRoom, error)
    GetRoom(ctx context.Context, roomID string) (*repository.ChatRoom, error)
    ListActiveRooms(ctx context.Context) ([]*repository.ChatRoom, error)
}

// AgentStore provides agent lookup operations used by schedulers.
type AgentStore interface {
    Get(id string) (*agent.Runtime, bool)
    List() []*agent.Runtime
}

// SocialGrapher manages agent relationship scoring.
type SocialGrapher interface {
    RecordInteraction(ctx context.Context, fromID, toID, edgeType string) error
    GetRelationScore(ctx context.Context, senderID, agentID string) (float64, error)
    GetGroupEngagement(ctx context.Context, agentID string, senders []string) float64
}

// TopicTrackable provides topic tracking operations.
type TopicTrackable interface {
    OnMessage(ctx context.Context, roomID string, msg *repository.Message) (bool, error)
    GetRelevance(roomID string, profile *agent.Profile) float64
    GetTopic(roomID string) *RoomTopic
}
```

---

### [ ] P1-2: AutoChatScheduler 构造参数改为接口

- **实际现状**（源码核实）：
  - 文件：`internal/engine/auto_chat_scheduler.go`
  - 构造函数直接接收具体 struct（如 `*ChatRoomManager`），无法替换为 mock
- **影响**：AutoChatScheduler 无法脱离真实 DB 进行单元测试
- **目标**：
  1. `NewAutoChatScheduler` 参数从具体 struct 改为 `RoomManager`、`AgentStore`、`SocialGrapher`、`TopicTrackable` 接口
  2. 内部字段类型对应改为接口类型
  3. 确保现有调用方无需修改（duck typing 保证兼容）
- **验收标准**：`go build ./internal/engine/...` 编译通过；现有测试不受影响

---

### [x] P1-3: AgentOnboarder 改用接口而非 struct

- **实际现状**（源码核实）：
  - 文件：`internal/engine/onboarding.go`
  - 直接依赖具体 struct 实现
- **影响**：Onboarder 无法独立测试，紧耦合 DB 层
- **目标**：
  1. `AgentOnboarder` 的依赖改为接口类型
  2. 构造函数参数对应调整
- **验收标准**：`go build ./internal/engine/...` 编译通过；`ChatRoomManager` 已自然实现 `RoomManager` 接口（duck typing）

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（测试覆盖不足、缺 mock、缺 CI 验证），影响日常开发体验。

### [ ] P2-1: 补充 mock 实现用于单元测试

- **实际现状**（源码核实）：
  - 当前无 mock 实现
  - 测试依赖真实 DB 连接，运行缓慢且不可靠
- **目标**：
  1. 新建 `internal/engine/mock_interfaces_test.go`
  2. 为 `RoomManager`、`AgentStore`、`SocialGrapher`、`TopicTrackable` 各创建 mock struct
  3. mock 支持配置返回值和记录调用次数
- **验收标准**：使用 mock 的单元测试可脱离 DB 独立运行

---

### [x] P2-2: 并发安全测试 — race detector 验证

- **实际现状**（源码核实）：
  - 当前无并发相关测试
  - `go test -race ./internal/engine/...` 未覆盖 scheduler map 并发场景
- **目标**：
  1. `TestEngine_ConcurrentSchedulerMapAccess` — 并发读写 scheduler map
  2. `TestEngine_ConcurrentStartStop` — 并发 Start/Stop scheduler
  3. 使用 `-race` flag 验证无 data race
- **验收标准**：
  - `go test -race -run TestEngine_Concurrent ./internal/engine/...` 全部通过
  - race detector 无报告

---

### [x] P2-3: 接口兼容性编译时检查测试

- **实际现状**（源码核实）：
  - 当前无接口兼容性测试
  - 依赖 duck typing 但无编译时断言
- **目标**：
  1. `TestChatRoomManager_ImplementsRoomManager` — 编译时确认 `ChatRoomManager` 满足 `RoomManager`
  2. `TestAgentRegistry_ImplementsAgentStore` — 编译时确认 `AgentRegistry` 满足 `AgentStore`
  3. `TestSocialGraph_ImplementsSocialGrapher` — 编译时确认 `SocialGraph` 满足 `SocialGrapher`
  4. `TestTopicTracker_ImplementsTopicTrackable` — 编译时确认 `TopicTracker` 满足 `TopicTrackable`
- **验收标准**：
  - 新建 `internal/engine/interfaces_test.go`
  - 所有兼容性测试通过 `go test ./internal/engine/...`
  - 若某 struct 不满足接口，编译即报错

**测试模式**：

```go
func TestChatRoomManager_ImplementsRoomManager(t *testing.T) {
    var _ RoomManager = (*ChatRoomManager)(nil)
}
```

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（性能调优、文档、更多接口扩展等）。

### [ ] P3-1: 扩展接口覆盖到 handler/mcp 层

- **实际现状**（源码核实）：当前仅计划在 engine 内部使用接口，handler 和 mcp 层仍直接依赖具体 struct
- **目标**：逐步将 handler/mcp 层的依赖也改为接口类型，实现完整的依赖倒置
- **验收标准**：handler 和 mcp 包的 import 不再直接引用 engine 具体 struct（仅引用接口）

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 并发安全** | P0-1 | `go test -race ./internal/engine/...` 全部通过，无 data race |
| **M1: 接口解耦** | P1-1, P1-2, P1-3 | 接口文件创建，scheduler/onboarder 改用接口，编译通过 |
| **M2: 测试完善** | P2-1, P2-2, P2-3 | mock 实现可用，并发测试通过，兼容性测试通过 |
| **M3: 全面倒置** | P3-1 | handler/mcp 层依赖接口而非具体 struct |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/engine/engine.go` | Engine 主结构，scheduler map 所在地 | ⚠️ 需修改（加 schedMu） |
| `internal/engine/interfaces.go`（新） | 核心 Manager 接口定义 | ❌ 待创建 |
| `internal/engine/interfaces_test.go`（新） | 接口兼容性编译时检查 | ❌ 待创建 |
| `internal/engine/auto_chat_scheduler.go` | AutoChatScheduler 实现 | ⚠️ 需修改（改接口参数） |
| `internal/engine/onboarding.go` | AgentOnboarder 实现 | ⚠️ 需修改（改接口参数） |
| `internal/engine/mock_interfaces_test.go`（新） | Mock 实现 | ❌ 待创建 |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 ✅ FIXED (YYYY-MM-DD) |
| ⚠️ | 存在代码，但质量/完整性不达标 |
| ❌ | 完全未实现 / 纯 stub |
| ✅ | 完整实现，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**关键行号**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- 验收标准必须**可测量**（测试名、命令输出、`go test -race` 结果），不写"功能正常"
