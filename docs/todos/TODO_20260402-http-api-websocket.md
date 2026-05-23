# Corpit TODO — 2026-04-02 — HTTP API WebSocket（HTTP API + WebSocket 实时通信）

> **如何使用本文件**
> 1. 本文件跟踪 Phase 4（HTTP API + WebSocket 实时通信）的所有任务。
> 2. 每条 TODO 条目已按优先级分级，状态标记见末尾"状态约定"。
> 3. **写之前先扫描源码**（见下方"源码核实清单"），确认条目状态不是凭印象填写。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
    task_p2_2[P2-2: 排序支持 (?sort=&order=)]
    task_p3_1[P3-1: API 认证中间件]
    task_p3_2[P3-2: API 文档生成]
  inprogress[进行中]
  verify[待验证]
  done[已完成]
    task_p0_1[P0-1: Fiber HTTP Server 基础 + 中间件]
    task_p0_2[P0-2: corpit serve 命令]
    task_p1_1[P1-1: REST API — 公司与组织端点]
    task_p1_2[P1-2: REST API — 聊天室与消息端点]
    task_p1_3[P1-3: WebSocket 实时推送 + EventBus 桥接]
    task_p2_1[P2-1: 游标分页 + 多维度过滤通用机制]
    task_p2_3[P2-3: 任务 REST API 端点]
    task_p2_4[P2-4: 记忆与日志 REST API 端点]
    task_p2_5[P2-5: API 控制操作端点]
    task_p2_6[P2-6: API 控制操作 — 暂停/恢复公司运行]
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

Phase 4 目标是为 Corpit 提供 HTTP API + WebSocket 实时通信层，使前端 Dashboard 可接入并实时观察公司运行状态。前置条件为 Phase 3（组织架构 + 任务 + 权限）已完成。核心产出：REST API（公司/Agent/聊天室/任务/记忆/日志）+ WebSocket 实时事件流 + 游标分页。

**关键设计约束**：
- 基于 Fiber v3 HTTP 框架
- 游标分页（Cursor-based Pagination），利用 ULID 天然有序特性，避免 OFFSET 性能问题
- WebSocket 事件桥接复用 Phase 2 已实现的 EventBus
- Phase 4 暂不实现认证（本地运行、单用户场景），预留中间件位置

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/api -name "*.go" | head -20
find cmd/corpit -name "*.go" | head -10

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/api/*.go internal/api/handlers/*.go

# 3. 确认 stub 标记
grep -rn "stub\|TODO\|unimplemented\|panic\|// Phase" internal/api/ | head -20

# 4. 确认测试覆盖
grep -rn "func Test\|func TestMain\|_test.go" internal/api/ | wc -l

# 5. 确认 WebSocket 实现状态
grep -rn "websocket\|ws\|gorilla" internal/ | head -10

# 6. 确认 EventBus 订阅机制
grep -rn "Subscribe\|EventBus\|Publish" internal/engine/ | head -10
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时错误、panic，或阻塞核心产出（如 HTTP Server 无法启动）。

### [x] P0-1: Fiber HTTP Server 基础 + 中间件 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/api/server.go`（~200 行）
  - 文件：`internal/api/handlers/handlers.go`（~1000 行）
  - 关键实现：Fiber app 初始化、路由注册、Logging 中间件（slog）、Recovery 中间件、CORS 中间件
  - 错误响应格式：统一 `{"error": {"code": "...", "message": "..."}}`
- **影响**：无 Server 基础则所有 API 和 WebSocket 均无法工作
- **目标**：
  1. Fiber app 初始化 + 路由注册 — `internal/api/server.go`
  2. 中间件: Logging（slog — method, path, status, latency）
  3. 中间件: Recovery（panic 恢复 + 错误响应格式化）
  4. 中间件: CORS（前端跨域支持）
  5. 统一错误响应格式 `{"error": {"code": "...", "message": "..."}}`
- **验收标准**：`go test ./internal/api/...` 通过；`corpit serve` 可启动 HTTP Server

---

### [x] P0-2: corpit serve 命令 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`cmd/corpit/main.go`
  - 已实现：`corpit serve` 命令（启动 HTTP Server），支持 `--port`、`--host` 参数
  - 已实现：`corpit run` 增强（同时启动 Engine + API Server）
- **影响**：无 CLI 命令则无法启动 API Server
- **目标**：
  1. `corpit serve` — 启动 HTTP Server 命令（`--port`、`--host`）
  2. `corpit run` 增强 — 同时启动 Engine + API Server
- **验收标准**：`corpit serve --port 8080` 启动后 `curl localhost:8080/api/v1/` 返回正常响应

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现（前端无法接入观察公司运行）。

### [x] P1-1: REST API — 公司与组织端点 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/api/handlers/handlers.go`（~1000 行）
  - 文件：`internal/api/handlers/handlers_test.go`（~700 行）
  - 已实现端点：
    - `GET /api/v1/corps/:corpId` — 获取公司详情
    - `GET /api/v1/corps/:corpId/org-chart` — 组织架构树（JSON）
    - `GET /api/v1/corps/:corpId/departments` — 列出部门
    - `GET /api/v1/corps/:corpId/agents` — 列出 Agent + 状态
    - `GET /api/v1/agents/:agentId` — Agent 详情（含当前房间/任务）
    - `GET /api/v1/agents/:agentId/status` — Agent 实时状态
- **影响**：前端无法获取公司与组织信息
- **目标**：
  1. 公司详情、组织架构树、部门列表
  2. Agent 列表（含状态）、Agent 详情（含当前房间/任务）、Agent 实时状态
- **验收标准**：`go test ./internal/api/handlers/ -run TestCorp -v` 通过；每个端点 httptest 返回正确 JSON

---

### [x] P1-2: REST API — 聊天室与消息端点 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/api/handlers/handlers.go`
  - 已实现端点：
    - `GET /api/v1/corps/:corpId/rooms` — 列出活跃聊天室
    - `GET /api/v1/rooms/:roomId` — 聊天室详情（含成员列表）
    - `GET /api/v1/rooms/:roomId/messages` — 聊天记录（分页）
    - `GET /api/v1/rooms/:roomId/members` — 当前成员
- **影响**：前端无法查询聊天记录，可观测性核心断裂
- **目标**：
  1. 聊天室列表、聊天室详情（含成员）
  2. 聊天记录分页查询
- **验收标准**：`go test ./internal/api/handlers/ -run TestRoom -v` 通过；消息分页正确返回 next_cursor

---

### [x] P1-3: WebSocket 实时推送 + EventBus 桥接 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/api/handlers/ws.go`（~100 行）
  - 已实现：WebSocket Handler（`/ws/corps/:corpId/stream`）
  - 已实现：连接管理（Client 注册/注销，心跳检测）
  - 已实现：EventBus → WS 桥接（订阅 EventBus 事件 → JSON 序列化 → 推送）
  - 已实现：事件过滤（客户端可指定 `?events=room.message,task.update`）
  - 已实现：消息格式 `{"event": "room.message", "timestamp": "...", "data": {...}}`
  - 已实现：房间级订阅（`?room_id=xxx`）
- **影响**：无 WebSocket 则前端无法实时观察 Agent 行为，只能轮询
- **目标**：
  1. WebSocket Handler — `/ws/corps/:corpId/stream`
  2. 连接管理 — Client 注册/注销，心跳检测
  3. EventBus → WS 桥接 — 订阅 EventBus 事件 → JSON 序列化 → 推送
  4. 事件过滤 — `?events=room.message,task.update`
  5. 消息格式 — `{"event": "...", "timestamp": "...", "data": {...}}`
  6. 房间级订阅 — `?room_id=xxx`
- **验收标准**：集成测试通过 — gorilla/websocket 客户端连接后收到事件；事件过滤正确

**关键设计决策 — D2: WebSocket 事件桥接**：

EventBus 已在 Phase 2 实现。Phase 4 增加一个 WebSocket 订阅者，将事件序列化推送：

```go
func (h *WSHandler) bridgeEvents(conn *websocket.Conn, corpID string, filters []EventType) {
    ch := h.eventBus.Subscribe(filters...)
    defer h.eventBus.Unsubscribe(ch)

    for event := range ch {
        if event.CorpID != corpID { continue }
        data, _ := json.Marshal(event)
        conn.WriteMessage(websocket.TextMessage, data)
    }
}
```

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（分页机制、控制操作、日志查询等），影响日常开发体验。

### [x] P2-1: 游标分页 + 多维度过滤通用机制

- **实际现状**（源码核实）：
  - 文件：`internal/api/handlers/pagination.go`（~40 行）
  - 已实现部分：`PageRequest` / `PageResponse` 基础结构体
  - 缺失部分：通用 query param → filter struct 映射（不同端点需重复实现过滤解析）
  - 游标分页基于 ULID/created_at，避免 OFFSET
- **影响**：每个 handler 需要手写过滤逻辑，重复代码多
- **目标**：
  1. 通用分页 struct — `PageRequest{Cursor, Limit}` + `PageResponse{Items, NextCursor, HasMore}`
  2. 游标分页实现 — 基于 ULID/created_at 的游标分页（避免 OFFSET）
  3. 过滤参数解析 — 通用 query param → filter struct 映射
- **验收标准**：单元测试通过（插入 N 条 → 分页取出 → 验证顺序和游标）

**关键设计决策 — D1: 游标分页**：

```go
type PageRequest struct {
    Cursor string `query:"cursor"`  // 上一页最后一条的 ID
    Limit  int    `query:"limit"`   // 默认 20，最大 100
}

// SQL: WHERE id < ? ORDER BY id DESC LIMIT ?
```

---

### [ ] P2-2: 排序支持 (?sort=&order=)

- **实际现状**（源码核实）：
  - 尚未实现通用排序参数支持
  - 各端点默认按 created_at DESC 排序
- **影响**：前端无法按其他字段排序（如按名称、按状态等）
- **目标**：
  1. 支持 `?sort=created_at&order=desc` 通用排序参数
  2. 白名单校验可排序字段（防止 SQL 注入）
- **验收标准**：`?sort=name&order=asc` 返回正确排序结果

---

### [x] P2-3: 任务 REST API 端点

- **实际现状**（源码核实）：
  - 部分实现于 `internal/api/handlers/handlers.go`
  - 缺失端点：
    - `POST /api/v1/corps/:corpId/tasks` — 创建任务（人类下达）
    - `GET /api/v1/corps/:corpId/tasks` — 列出任务（支持 `?status=&assigned_to=`）
    - `GET /api/v1/tasks/:taskId` — 任务详情（含子任务树）
    - `GET /api/v1/tasks/:taskId/artifacts` — 任务产出物
- **影响**：前端无法查询和管理任务
- **目标**：实现完整的任务 CRUD 端点
- **验收标准**：httptest 覆盖所有 4 个端点；`?status=in_progress` 过滤正确

---

### [x] P2-4: 记忆与日志 REST API 端点

- **实际现状**（源码核实）：
  - 尚未实现记忆和日志查询端点
  - 缺失端点：
    - `GET /api/v1/agents/:agentId/memories` — Agent 记忆（分页 + `?category=` + `?q=`）
    - `GET /api/v1/corps/:corpId/memories` — 公司级记忆
    - `GET /api/v1/corps/:corpId/logs` — 审计日志（分页 + `?agent_id=` + `?since=` + `?action=`）
- **影响**：前端无法查询 Agent 记忆和审计日志，可观测性不完整
- **目标**：实现记忆和日志查询端点，支持多维度过滤
- **验收标准**：httptest 覆盖所有 3 个端点；分页和过滤参数正确工作

---

### [x] P2-5: API 控制操作端点

- **实际现状**（源码核实）：
  - 文件：`internal/api/handlers/handlers.go`
  - 部分实现：
    - `POST /api/v1/corps/:corpId/agents` — 创建 Agent（招聘）
    - `PATCH /api/v1/agents/:agentId` — 更新 Agent 配置
    - `POST /api/v1/rooms/:roomId/messages` — 人类发送消息到聊天室
  - 缺失：
    - `POST /api/v1/corps/:corpId/control/pause` — 暂停公司运行
    - `POST /api/v1/corps/:corpId/control/resume` — 恢复公司运行
- **影响**：前端无法通过 API 控制公司运行状态
- **目标**：完成所有控制操作端点
- **验收标准**：httptest 覆盖所有 5 个端点

---

### [x] P2-6: API 控制操作 — 暂停/恢复公司运行

- **实际现状**（源码核实）：
  - 缺失端点：
    - `POST /api/v1/corps/:corpId/control/pause`
    - `POST /api/v1/corps/:corpId/control/resume`
  - Engine 层可能需要支持 pause/resume 信号
- **影响**：用户无法通过 API 动态暂停/恢复公司运行
- **目标**：
  1. 实现 pause/resume 端点
  2. 确认 Engine 层支持暂停/恢复信号
- **验收标准**：暂停后 Agent 停止执行任务；恢复后继续

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（认证、文档、性能优化等）。

### [ ] P3-1: API 认证中间件

- **实际现状**（源码核实）：不存在，仅预留了中间件位置
- **影响**：本地开发无影响，但生产部署时需认证
- **目标**：
  1. 实现 API Key / JWT 认证中间件
  2. 可选配置：`config.yaml` 中 `auth.enabled: true/false`
- **验收标准**：`auth.enabled: true` 时，未携带认证信息的请求返回 401

**关键设计决策 — D3: API 认证**：

Phase 4 暂不实现认证（本地运行，单用户场景）。预留中间件位置，后续可加 API Key / JWT。

---

### [ ] P3-2: API 文档生成

- **实际现状**（源码核实）：不存在
- **影响**：前端开发者无法快速了解 API 规格
- **目标**：
  1. 基于 Fiber 路由自动生成 OpenAPI/Swagger 文档
  2. 或使用 swaggo/swag 注释生成
- **验收标准**：`/docs` 或 `/swagger` 端点可访问 API 文档

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: Server 启动** | P0-1, P0-2 | `corpit serve` 可启动；基本端点响应正常 |
| **M1: 核心 API 可用** | P1-1, P1-2 | 公司/Agent/聊天室 REST API 全部可用，httptest 通过 |
| **M2: 实时通信** | P1-3 | WebSocket 推送工作，EventBus 事件桥接正确 |
| **M3: 完整查询** | P2-1 ~ P2-4 | 游标分页 + 任务 + 记忆 + 日志 API 全部可用 |
| **M4: 控制与文档** | P2-5, P2-6, P3-1, P3-2 | 控制端点 + 认证 + API 文档 |

---

## 附：关键文件索引

| 文件 | 说明 | 行数 | 状态 |
|------|------|-----:|------|
| `internal/api/server.go` | Fiber Server 初始化 + 路由注册 | ~200 | ✅ 完整 |
| `internal/api/handlers/handlers.go` | REST API handlers（公司/Agent/聊天室/任务） | ~1000 | ⚠️ 部分（任务端点缺失） |
| `internal/api/handlers/handlers_test.go` | Handler 测试 | ~700 | ⚠️ 部分 |
| `internal/api/handlers/pagination.go` | 游标分页结构体 | ~40 | ⚠️ 部分（通用过滤缺失） |
| `internal/api/handlers/ws.go` | WebSocket 实时推送 | ~100 | ✅ 完整 |
| `internal/api/handlers/approval_handlers.go` | 审批 handler | ~70 | ✅ 完整 |
| `internal/api/handlers/provider_handlers.go` | Provider handler | ~300 | ✅ 完整 |
| `cmd/corpit/main.go` | CLI 入口（serve/run 命令） | N/A | ✅ 完整 |

---

## 测试策略

| 场景 | 方法 |
|------|------|
| REST Handler | httptest + Fiber Test() 方法 |
| 分页逻辑 | 单元测试（插入 N 条 → 分页取出 → 验证顺序和游标） |
| WebSocket 推送 | gorilla/websocket 客户端 + 集成测试 |
| 端到端 | 启动 Server → HTTP 创建任务 → WS 接收事件 |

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
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- stub 标记（`// Phase X stub`、`TODO`、`unimplemented`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
