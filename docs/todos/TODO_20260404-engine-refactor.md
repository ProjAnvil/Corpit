# Corpit TODO — 2026-04-04 — Engine Refactor（引擎重构）

> **如何使用本 TODO**
> 1. 每个 Phase 按 P0-P3 优先级组织，优先完成高优先级条目。
> 2. **写之前先扫描源码**（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 3. 状态标记规则见末尾"状态约定"。
> 4. 来源：PLAN 15 推迟项 — Engine God Object（40+ 字段，16 公开 Repo，违反 SRP）
> 5. 原则：分 4 个 Phase 渐进式重构，每个 Phase 独立可编译可测试，不做大爆炸式替换

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
    task_p1_1[P1-1: 移除零外部访问的 7 个 Repo 公开字段]@{ priority: High }
    task_p1_2[P1-2: OrgManager 扩展 — 收敛 AgentRepo + DeptRepo]@{ priority: High }
    task_p2_1[P2-1: 收敛 CorpRepo、MemoryRepo、TaskRepo]@{ priority: Medium }
    task_p3_1[P3-1: 收敛剩余 Repo + Seed 重构 + 最终清理]@{ priority: Low }
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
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

Engine struct 存在 God Object 问题：40+ 字段，包含 16 个公开 Repo 直接暴露给 handlers/mcp/seed 层。这违反单一职责原则，导致 Engine 成为所有数据访问的中心瓶颈。重构目标是将 Repo 收敛进 Manager 内部，Engine 只持有 Manager 引用，不再暴露存储细节。

**现状 — Engine struct 字段统计**：

| 类别 | 数量 | 列表 |
|------|------|------|
| Manager/基础设施 | 15 | MemoryManager, DecayManager, WorkspaceManager, AgentRegistry, ProviderRegistry, ChatRoomManager, EventBus, OrgManager, TaskManager, PermissionManager, AuditLogger, ArtifactManager, CorpManager, StrategyRegistry, SocialGraph, TopicTracker |
| 公开 Repo | 16 | CorpRepo, AgentRepo, DeptRepo, MemoryRepo, ProviderRepo, RoomRepo, MessageRepo, TaskRepo, ArtifactRepo, AuditLogRepo, PermPolicyRepo, RoleTemplateRepo, SchedulerConfigRepo, SocialEdgeRepo, TopicSnapshotRepo, DecisionRecordRepo |
| 私有状态 | ~10 | schedulers, edSchedulers, acSchedulers, corpID/Name/Mission, status, logger, providerLogger, logFile, decayCancel, mcpBridge |

**外部直接 Repo 访问热力图**：

```
AgentRepo      ████████████ 11+ 处（handlers.go 6, mcp/ 5, engine.go 3, seed.go 1）
CorpRepo       █████        5 处 （handlers.go 3, seed.go 2）
DeptRepo       ████         4 处 （handlers.go 2, seed.go 1, engine.go 1）
MemoryRepo     ██           2 处 （handlers.go 2）
TaskRepo       █            1 处 （mcp/tools_task.go 1）
ProviderRepo   █            1 处 （seed.go 1）
RoleTemplateRepo █          1 处 （seed.go 1）
SchedulerConfigRepo ███     3 处 （engine.go 3 — XxxConfigFromSettings）
DecisionRecordRepo █        1 处 （engine.go 1 — StartAutoConversation）
RoomRepo       ∅            0 处 — 仅传给 ChatRoomManager
MessageRepo    ∅            0 处 — 仅传给 ChatRoomManager
ArtifactRepo   ∅            0 处 — 仅传给 TaskManager
AuditLogRepo   ∅            0 处 — 仅传给 AuditLogger
PermPolicyRepo ∅            0 处 — 仅传给 PermissionManager
SocialEdgeRepo ∅            0 处 — 仅传给 SocialGraph
TopicSnapshotRepo ∅         0 处 — 仅传给 TopicTracker
```

**跨 Manager 依赖图**：

```
Engine.bootAgent ──▶ ProviderRegistry, MemoryManager, WorkspaceManager,
                     AgentRegistry, ChatRoomManager, TaskManager, PermissionManager
TaskManager     ──▶ ChatRoomManager（createTask 可自动建房间）
ArtifactManager ──▶ TaskManager
EventDrivenSched──▶ ChatRoomManager + TaskManager + AgentRegistry
AutoChatSched   ──▶ ChatRoomManager + AgentRegistry + SocialGraph + TopicTracker + MemoryManager
SpeakingCoord   ──▶ ChatRoomManager
```

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认 Engine struct 中的 Repo 字段
grep -n "Repo\s" internal/engine/engine.go | head -30

# 2. 确认外部 Repo 访问（handlers 层）
grep -rn "\.AgentRepo\|\.CorpRepo\|\.DeptRepo\|\.MemoryRepo\|\.TaskRepo\|\.ProviderRepo" internal/api/ | grep -v _test.go

# 3. 确认外部 Repo 访问（MCP 层）
grep -rn "\.AgentRepo\|\.TaskRepo\|\.MemoryRepo" internal/mcp/ | grep -v _test.go

# 4. 确认 seed.go 中的 Repo 直接访问
grep -n "\.Repo\.\|Repo\." internal/engine/seed.go | head -20

# 5. 确认 Manager 已有方法覆盖
grep -n "func (.*) " internal/engine/org.go | head -20
grep -n "func (.*) " internal/engine/multicorp.go | head -20
grep -n "func (.*) " internal/memory/manager.go | head -20

# 6. 确认测试覆盖
grep -rn "func Test" internal/engine/*_test.go | wc -l
grep -rn "func Test" internal/api/handlers/*_test.go | wc -l
```

---

## P1 — 核心架构改善（Phase 1 & 2）

> P1 = 阻塞 Engine 架构整洁性的核心问题。Repo 公开暴露导致 Manager 层形同虚设，违反 SRP。

### [ ] P1-1: 移除零外部访问的 7 个 Repo 公开字段（Phase 1 — 安全清理）

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine.go`（Engine struct 含 16 个公开 Repo 字段）
  - 关键证据：RoomRepo、MessageRepo、ArtifactRepo、AuditLogRepo、PermPolicyRepo、SocialEdgeRepo、TopicSnapshotRepo 这 7 个 Repo 仅在 `NewEngine()` / `StartWithCorpID()` 中创建后传给 Manager 构造器，之后无外部访问
  - 外部访问统计：以上 7 个 Repo 的热力图均为 ∅（零外部访问）
- **影响**：Engine struct 膨胀至 40+ 字段，增加新开发者理解成本；公开 Repo 字段诱导外部代码绕过 Manager 直接操作数据
- **目标**：
  1. 将 7 个 Repo 从 Engine struct **公开字段**改为**私有字段**（首字母小写）
  2. `NewEngine()` / `StartWithCorpID()` 中的赋值和访问改用小写
  3. 测试中直接访问这些 Repo 的地方改用小写或通过 Manager 方法

  具体改动 — Engine struct 变更：

  ```go
  type Engine struct {
      // 仍公开的 Repo（Phase 2/3 处理）
      AgentRepo    *repository.AgentRepo
      CorpRepo     *repository.CorpRepo
      DeptRepo     *repository.DeptRepo
      MemoryRepo   *repository.MemoryRepo
      TaskRepo     *repository.TaskRepo
      ProviderRepo *repository.ProviderConfigRepo

      // 改为私有（仅用于 Manager 构造）
      roomRepo          *repository.RoomRepo
      messageRepo       *repository.MessageRepo
      artifactRepo      *repository.ArtifactRepo
      auditLogRepo      *repository.AuditLogRepo
      permPolicyRepo    *repository.PermissionPolicyRepo
      socialEdgeRepo    *repository.SocialEdgeRepo
      topicSnapshotRepo *repository.TopicSnapshotRepo
  }
  ```

- **验收标准**：`go build ./...` 和 `go test ./...` 均通过；`grep -rn "\.RoomRepo\|\.MessageRepo\|\.ArtifactRepo\|\.AuditLogRepo\|\.PermPolicyRepo\|\.SocialEdgeRepo\|\.TopicSnapshotRepo" internal/api/ internal/mcp/` 返回零结果

### [ ] P1-2: OrgManager 扩展 — 收敛 AgentRepo + DeptRepo（Phase 2 — 中风险）

- **实际现状**（源码核实）：
  - 已实现部分：`internal/engine/org.go` — OrgManager 已持有 `agentRepo` 和 `deptRepo`，但仅提供少量方法
  - 缺失部分：AgentRepo 外部泄漏 11+ 处（handlers.go 6处, mcp/ 5处, engine.go 3处, seed.go 1处），DeptRepo 泄漏 4 处
  - OrgManager 方法不足以覆盖外部所有 Repo 查询需求（缺 GetAgent、ListAgents、UpdateAgent、SearchAgentByName、CreateAgent、ListDepts、GetDept、CreateDept 等）
- **与当前架构差距**：
  - handlers.go 直接调用 `e.AgentRepo.GetByID()` 绕过 OrgManager
  - mcp/tools_agent.go、mcp/tools_chat.go 直接访问 AgentRepo
  - seed.go 在 OrgManager 初始化前直接操作 AgentRepo/DeptRepo
- **目标**：
  1. OrgManager 新增查询方法（thin wrapper）：

     ```go
     // internal/engine/org.go — 新增方法
     // Agent 查询
     func (m *OrgManager) GetAgent(ctx context.Context, agentID string) (*repository.Agent, error)
     func (m *OrgManager) ListAgents(ctx context.Context) ([]*repository.Agent, error)
     func (m *OrgManager) UpdateAgent(ctx context.Context, agent *repository.Agent) error
     func (m *OrgManager) SearchAgentByName(ctx context.Context, name string) ([]*repository.Agent, error)
     func (m *OrgManager) CreateAgent(ctx context.Context, agent *repository.Agent) error

     // Dept 查询
     func (m *OrgManager) ListDepts(ctx context.Context) ([]*repository.Department, error)
     func (m *OrgManager) GetDept(ctx context.Context, deptID string) (*repository.Department, error)
     func (m *OrgManager) CreateDept(ctx context.Context, dept *repository.Department) error
     ```

     示例实现：

     ```go
     func (m *OrgManager) GetAgent(ctx context.Context, agentID string) (*repository.Agent, error) {
         return m.agentRepo.GetByID(ctx, agentID)
     }

     func (m *OrgManager) ListAgents(ctx context.Context) ([]*repository.Agent, error) {
         return m.agentRepo.ListByCorpID(ctx, m.corpID)
     }
     ```

  2. 迁移 handlers.go 中的 AgentRepo/DeptRepo 访问：

     | 位置 | 原代码 | 新代码 |
     |------|--------|--------|
     | handlers.go ~258 | `h.eng.AgentRepo.ListByCorpID(ctx, h.eng.CorpID())` | `h.eng.OrgManager.ListAgents(ctx)` |
     | handlers.go ~274 | `h.eng.AgentRepo.GetByID(ctx, c.Params("id"))` | `h.eng.OrgManager.GetAgent(ctx, c.Params("id"))` |
     | handlers.go ~352 | `h.eng.AgentRepo.GetByID(ctx, id)` | `h.eng.OrgManager.GetAgent(ctx, id)` |
     | handlers.go ~932 | `h.eng.AgentRepo.GetByID(ctx, c.Params("id"))` | `h.eng.OrgManager.GetAgent(ctx, c.Params("id"))` |
     | handlers.go ~987 | `h.eng.AgentRepo.GetByID(ctx, c.Params("id"))` | `h.eng.OrgManager.GetAgent(ctx, c.Params("id"))` |
     | handlers.go ~1030 | `h.eng.AgentRepo.Update(ctx, a)` | `h.eng.OrgManager.UpdateAgent(ctx, a)` |
     | handlers.go ~237 | `h.eng.DeptRepo.ListByCorpID(ctx, h.eng.CorpID())` | `h.eng.OrgManager.ListDepts(ctx)` |

  3. 迁移 mcp/ 中的 AgentRepo 访问：

     | 文件 | 位置 | 原代码 | 新代码 |
     |------|------|--------|--------|
     | mcp/tools_agent.go ~14 | `s.engine.AgentRepo.GetByID(ctx, sess.AgentID)` | `s.engine.OrgManager.GetAgent(ctx, sess.AgentID)` |
     | mcp/tools_agent.go ~33 | `s.engine.AgentRepo.ListByCorpID(ctx, sess.CorpID)` | `s.engine.OrgManager.ListAgents(ctx)` |
     | mcp/tools_agent.go ~66 | `s.engine.AgentRepo.GetByID(ctx, agentID)` | `s.engine.OrgManager.GetAgent(ctx, agentID)` |
     | mcp/tools_chat.go ~295 | `s.engine.AgentRepo.GetByID(ctx, resolvedID)` | `s.engine.OrgManager.GetAgent(ctx, resolvedID)` |
     | mcp/tools_chat.go ~373 | `s.engine.AgentRepo.SearchByName(ctx, sess.CorpID, agentName)` | `s.engine.OrgManager.SearchAgentByName(ctx, agentName)` |

  4. 迁移 engine.go 内部访问：
     - `bootAgent()`: `e.AgentRepo.ListByCorpID()` → `e.OrgManager.ListAgents()`
     - `StartWithCorpID()`: `e.AgentRepo.ListByCorpID()` → `e.OrgManager.ListAgents()`（注意初始化顺序）
     - `HireAndBoot()`: `e.DeptRepo.GetByID()` → `e.OrgManager.GetDept()`
     - `createAgentFromConfig()`: `e.AgentRepo.Create()` → `e.OrgManager.CreateAgent()`

  5. 解决 Seed 初始化顺序问题 — 将 OrgManager 初始化提前到 `NewEngine()`：

     ```go
     func NewEngine(cfg *config.Config, globalDB, corpDB *sql.DB) *Engine {
         agentRepo := repository.NewAgentRepo(corpDB)
         deptRepo := repository.NewDeptRepo(corpDB)
         eventBus := NewEventBus()

         e := &Engine{
             // ...
             OrgManager: NewOrgManager(agentRepo, deptRepo, "", eventBus), // corpID later
             // ...
         }
         return e
     }

     func (e *Engine) StartWithCorpID(ctx context.Context, corpID string) error {
         e.OrgManager.SetCorpID(corpID) // 新增方法
         // ...
     }
     ```

     OrgManager 需新增 `SetCorpID(id string)` 方法。

  6. 将 AgentRepo 和 DeptRepo 从 Engine struct 公开字段改为私有字段：

     ```go
     // 改为私有（仅用于 bootAgent/seed 等内部方法，未来进一步收敛）
     agentRepo    *repository.AgentRepo
     deptRepo     *repository.DeptRepo
     ```

- **验收标准**：`go build ./...` 和 `go test ./...` 均通过；`grep -rn "\.AgentRepo\|\.DeptRepo" internal/api/ internal/mcp/` 返回零结果；OrgManager 包含上述 8+ 个查询方法

- **受影响文件**：

  | 文件 | 改动量 |
  |------|--------|
  | `engine/org.go` | 新增 ~8 个 thin wrapper 方法 + `SetCorpID()` |
  | `engine/engine.go` | struct 字段改私有，`NewEngine()` 提前创建 OrgManager，内部访问迁移 |
  | `engine/seed.go` | `e.AgentRepo/DeptRepo` → `e.OrgManager.Xxx()` |
  | `api/handlers/handlers.go` | 7 处 Repo 访问替换 |
  | `mcp/tools_agent.go` | 3 处替换 |
  | `mcp/tools_chat.go` | 2 处替换 |
  | `api/handlers/handlers_test.go` | ~17 处 `env.eng.AgentRepo/DeptRepo` 测试设置替换 |

---

## P2 — 完整性与收敛（Phase 3）

> P2 = 已有 Manager 覆盖但仍有 Repo 泄漏的领域，影响 Engine 的整洁性和可维护性。

### [ ] P2-1: 收敛 CorpRepo、MemoryRepo、TaskRepo（Phase 3）

- **实际现状**（源码核实）：
  - CorpRepo：`internal/engine/multicorp.go` 中 CorpManager 已内建 CorpRepo，方法覆盖 `CreateCorp/ListCorps/GetCorp/DeleteCorp/ExportCorp/ImportCorp`。handlers.go 中 3 处仍直接访问 `e.CorpRepo`（L189, L216, L720），seed.go 中 2 处
  - MemoryRepo：handlers.go 中 2 处直接访问 `e.MemoryRepo.ListByOwner()`（L617, L640）。`internal/memory/manager.go` 的 Manager 已持有 repo 但缺少 `ListByOwner()` 代理方法
  - TaskRepo：mcp/tools_task.go 中 1 处 `e.TaskRepo.ListByAssignee()`（L155-159）。TaskManager 已有 `ListTasksByAssignee()` 方法可直接替换
- **缺失**：Manager 方法签名不完全覆盖 handlers 调用需求；CorpManager 在 `StartWithCorpID()` 中创建导致 seed 阶段无法使用
- **目标**：
  1. **CorpRepo → CorpManager**：将 CorpManager 初始化提前到 `NewEngine()`（构造器只需 `*sql.DB`），删除 `CorpRepo *repository.CorpRepo` 公开字段，seed.go 改用 CorpManager

     ```go
     // internal/engine/engine.go
     func NewEngine(cfg *config.Config, globalDB, corpDB *sql.DB) *Engine {
         return &Engine{
             CorpManager: NewCorpManager(globalDB),  // 提前到这里
             // ...
         }
     }
     ```

     handlers.go 替换：
     - L189: `h.eng.CorpRepo.List(ctx)` → `h.eng.CorpManager.ListCorps(ctx)`
     - L216: `h.eng.CorpRepo.List(ctx)` → `h.eng.CorpManager.ListCorps(ctx)`
     - L720: `h.eng.CorpRepo.Create(ctx, corp)` → `h.eng.CorpManager.CreateCorp(ctx, ...)`

  2. **MemoryRepo → memory.Manager**：新增 `ListByOwner()` 代理方法

     ```go
     // internal/memory/manager.go — 新增方法
     func (m *Manager) ListByOwner(ctx context.Context, ownerID, scope string, limit int) ([]*repository.Memory, error) {
         return m.repo.ListByOwner(ctx, ownerID, scope, limit)
     }
     ```

     handlers.go 替换：
     - L617: `h.eng.MemoryRepo.ListByOwner(...)` → `h.eng.MemoryManager.ListByOwner(...)`
     - L640: `h.eng.MemoryRepo.ListByOwner(...)` → `h.eng.MemoryManager.ListByOwner(...)`

  3. **TaskRepo → TaskManager**：

     mcp/tools_task.go 替换：
     - L155-159: `s.engine.TaskRepo.ListByAssignee(ctx, sess.AgentID)` → `s.engine.TaskManager.ListTasksByAssignee(ctx, sess.AgentID)`

- **验收标准**：`go build ./...` 和 `go test ./...` 均通过；`grep -rn "\.CorpRepo\|\.MemoryRepo\|\.TaskRepo" internal/api/ internal/mcp/` 返回零结果

- **受影响文件**：

  | 文件 | 改动量 |
  |------|--------|
  | `engine/engine.go` | 删除 CorpRepo/MemoryRepo/TaskRepo 公开字段，CorpManager 提前初始化 |
  | `engine/seed.go` | `e.CorpRepo.Xxx()` → `e.CorpManager.Xxx()` (~3 处) |
  | `memory/manager.go` | 新增 `ListByOwner()` thin wrapper (1 方法) |
  | `api/handlers/handlers.go` | CorpRepo 3 处 + MemoryRepo 2 处替换 |
  | `mcp/tools_task.go` | 1 处替换 |

---

## P3 — 最终清理与 Seed 重构（Phase 4）

> P3 = 最后一公里清理，将所有剩余 Repo 收敛完成，重构 Seed 为纯 Manager API 调用。

### [ ] P3-1: 收敛剩余 Repo + Seed 重构 + 最终清理（Phase 4）

- **实际现状**（源码核实）：
  - ProviderRepo：仅在 seed.go 中 1 处使用 `e.ProviderRepo.Create(ctx, &repository.ProviderConfig{...})`
  - RoleTemplateRepo：仅在 seed.go 中 1 处使用
  - SchedulerConfigRepo：在 engine.go 中 3 处 `XxxConfigFromSettings()` 方法使用
  - DecisionRecordRepo：仅在 engine.go `StartAutoConversation()` 中传给 `NewAutoChatScheduler()`
  - seed.go 大量直接操作 Repo，未通过 Manager
- **目标**：
  1. **ProviderRepo → ProviderRegistry**：ProviderRegistry 新增 configRepo 参数和 `SaveConfig()` 方法

     ```go
     // internal/provider/registry.go
     func NewRegistry(configRepo *repository.ProviderConfigRepo) *Registry {
         return &Registry{
             providers:  make(map[string]ProviderFactory),
             configRepo: configRepo,
         }
     }

     func (r *Registry) SaveConfig(ctx context.Context, cfg *repository.ProviderConfig) error {
         return r.configRepo.Create(ctx, cfg)
     }
     ```

  2. **RoleTemplateRepo → CorpManager**：CorpManager 新增 `SeedRoleTemplates()` 方法

     ```go
     // internal/engine/multicorp.go
     func (m *CorpManager) SeedRoleTemplates(ctx context.Context, templates []repository.RoleTemplate) error
     ```

  3. **SchedulerConfigRepo → SchedulerConfigProvider**：新建 `internal/engine/scheduler_config.go`

     ```go
     // internal/engine/scheduler_config.go
     type SchedulerConfigProvider struct {
         repo   *repository.SchedulerConfigRepo
         corpID string
     }

     func (p *SchedulerConfigProvider) RoomConfig() RoomConversationConfig { ... }
     func (p *SchedulerConfigProvider) EventDrivenConfig() EventDrivenConfig { ... }
     func (p *SchedulerConfigProvider) AutoChatConfig() AutoChatConfig { ... }
     ```

     Engine 持有 `schedCfg *SchedulerConfigProvider`，`XxxConfigFromSettings()` 方法改为委托调用。

  4. **DecisionRecordRepo 私有化**：从公开字段改为 Engine 私有字段（仅传给 AutoChatScheduler）

  5. **Seed 全面重构**：seed.go 改为通过 Manager API 完成

     ```go
     func (e *Engine) SeedDefaultCorp(ctx context.Context) error {
         // 通过 CorpManager
         corps, _ := e.CorpManager.ListCorps(ctx)
         if len(corps) > 0 { return nil }
         corp := e.CorpManager.CreateCorp(ctx, name, mission)

         // 通过 OrgManager
         e.OrgManager.SetCorpID(corp.ID)
         for _, dept := range depts {
             e.OrgManager.CreateDept(ctx, &dept)
         }
         for _, agent := range agents {
             e.OrgManager.CreateAgent(ctx, &agent)
         }

         // 通过 ProviderRegistry
         e.ProviderRegistry.SaveConfig(ctx, &providerCfg)

         // 通过 CorpManager
         e.CorpManager.SeedRoleTemplates(ctx, templates)
     }
     ```

  6. **Engine struct 最终形态**：

     ```go
     type Engine struct {
         Config *config.Config

         // 核心 Manager（公开，供 handlers/mcp/cli 使用）
         MemoryManager    *memory.Manager
         DecayManager     *memory.DecayManager
         WorkspaceManager *WorkspaceManager
         AgentRegistry    *AgentRegistry
         ProviderRegistry *provider.Registry
         ChatRoomManager  *ChatRoomManager
         EventBus         *EventBus
         OrgManager       *OrgManager
         TaskManager      *TaskManager
         PermissionManager *PermissionManager
         AuditLogger      *AuditLogger
         ArtifactManager  *ArtifactManager
         CorpManager      *CorpManager
         StrategyRegistry *StrategyRegistry
         SocialGraph      *SocialGraph
         TopicTracker     *TopicTracker

         // 私有基础设施
         db             *sql.DB
         globalDB       *sql.DB
         schedCfg       *SchedulerConfigProvider
         schedulers     map[string]*RoomScheduler
         edSchedulers   map[string]*EventDrivenScheduler
         acSchedulers   map[string]*AutoChatScheduler
         corpID         string
         corpName       string
         corpMission    string
         status         EngineStatus
         logger         *slog.Logger
         providerLogger *slog.Logger
         logFile        io.Closer
         decayCancel    context.CancelFunc
         mcpBridge      MCPToolBridge
     }
     ```

     对比现在 40+ 字段，重构后：
     - **16 个公开 Manager**（不变，这是系统真正的模块）
     - **0 个公开 Repo**（全部收敛进 Manager 或改为私有）
     - **~12 个私有字段**（状态、调度器、日志）
     - **总计 ~28 字段**，减少约 30%

- **验收标准**：`go build ./...`、`go test ./...` 和 `go vet ./...` 均通过；`grep -rn "\.ProviderRepo\|\.RoleTemplateRepo\|\.SchedulerConfigRepo\|\.DecisionRecordRepo" internal/` 返回零结果；seed.go 中无直接 Repo 访问

- **受影响文件**：

  | 文件 | 改动量 |
  |------|--------|
  | `engine/engine.go` | struct 最终清理，删除所有公开 Repo |
  | `engine/seed.go` | 全面改用 Manager API |
  | `provider/registry.go` | 新增 configRepo + SaveConfig() |
  | `engine/multicorp.go` | 新增 SeedRoleTemplates() |
  | `engine/scheduler_config.go`（新） | SchedulerConfigProvider |
  | `engine/*_test.go` | 全部测试中直接 Repo 访问改用 Manager |

---

## 实施顺序与依赖

```
P1-1 / Phase 1 (安全清理 — 零风险):
  ├── 将 7 个零外部访问 Repo 从公开改私有
  └── 验证: go build ./... && go test ./...
  预计影响: engine.go struct 定义 + NewEngine() + StartWithCorpID()

P1-2 / Phase 2 (AgentRepo/DeptRepo 收敛 — 中风险, 最大工作量):
  ├── OrgManager 新增 8+ 查询方法
  ├── handlers.go 7 处替换
  ├── mcp/ 5 处替换
  ├── engine.go 内部迁移
  ├── Seed 初始化顺序调整（OrgManager 提前到 NewEngine）
  ├── AgentRepo/DeptRepo 改私有
  └── 验证: go build ./... && go test ./...
  依赖: P1-1

P2-1 / Phase 3 (CorpRepo/MemoryRepo/TaskRepo 收敛):
  ├── CorpManager 提前初始化 + handlers 迁移
  ├── memory.Manager 新增 ListByOwner() + handlers 迁移
  ├── TaskManager 替换 mcp/tools_task.go
  └── 验证: go build ./... && go test ./...
  依赖: P1-2 (seed 改造完成)

P3-1 / Phase 4 (最终清理):
  ├── ProviderRepo → ProviderRegistry
  ├── RoleTemplateRepo → CorpManager
  ├── SchedulerConfigRepo → SchedulerConfigProvider
  ├── DecisionRecordRepo 私有化
  ├── Seed 全面重构
  ├── Engine struct 最终形态
  └── 验证: go build ./... && go test ./... && go vet ./...
  依赖: P2-1
```

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: Engine 安全瘦身** | P1-1 | `go build ./...` 通过，7 个 Repo 不再公开暴露 |
| **M1: Agent/Dept 层收敛** | P1-2 | `go test ./...` 通过，handlers/mcp 不再直接访问 AgentRepo/DeptRepo |
| **M2: 全面 Repo 收敛** | P2-1 | CorpRepo/MemoryRepo/TaskRepo 公开字段全部删除 |
| **M3: Engine God Object 消除** | P3-1 | 0 个公开 Repo，seed.go 纯 Manager API，`go vet ./...` 无警告 |

---

## 不在本 PLAN 范围内

| 推迟项 | 原因 |
|--------|------|
| 引入 interface 解耦 Manager | 当前 Manager 是 struct，测试用真实 DB；接口化是更高级重构 |
| Engine 拆分为多个包 | 当前 `internal/engine` 是单包，拆包需改变 import 路径，影响面太大 |
| 并发安全加固（scheduler maps） | schedulers/edSchedulers/acSchedulers 无 mutex 保护，但当前单协程调用，风险低 |
| DB 连接池优化 | 属于性能调优，不属于架构重构 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/engine/engine.go` | Engine struct 定义 + NewEngine() + StartWithCorpID() | ⚠️ 40+ 字段 God Object |
| `internal/engine/org.go` | OrgManager — Agent/Dept 管理 | ⚠️ 方法不足以覆盖外部需求 |
| `internal/engine/multicorp.go` | CorpManager — 多租户 Corp 管理 | ⚠️ 初始化时机不正确 |
| `internal/engine/seed.go` | 数据种子初始化 | ⚠️ 大量直接 Repo 访问 |
| `internal/memory/manager.go` | Memory Manager | ⚠️ 缺 ListByOwner() |
| `internal/provider/registry.go` | Provider 注册表 | ⚠️ 无 config 持久化能力 |
| `internal/api/handlers/handlers.go` | HTTP handlers | ⚠️ 16+ 处直接 Repo 访问 |
| `internal/mcp/tools_agent.go` | MCP Agent 工具 | ⚠️ 3 处直接 Repo 访问 |
| `internal/mcp/tools_chat.go` | MCP Chat 工具 | ⚠️ 2 处直接 Repo 访问 |
| `internal/mcp/tools_task.go` | MCP Task 工具 | ⚠️ 1 处直接 Repo 访问 |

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
- 必须说明**文件路径**和**行数/改动量**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- 验收标准必须**可测量**（grep 命令输出、`go test` 通过、`go vet` 无警告），不写"功能正常"
