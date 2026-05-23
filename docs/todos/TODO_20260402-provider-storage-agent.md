# Corpit TODO — 2026-04-02 — Provider Storage Agent（基础骨架）

> **如何使用本 TODO**
> 1. 本文件跟踪 Phase 1（基础骨架）全部任务，按优先级组织。
> 2. 每个 TODO 条目对应 Kanban 看板中的一张卡片，状态变更时同步移动。
> 3. **写之前先扫描源码**（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 4. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: SQLite 连接管理 + WAL 模式]@{ priority: Critical }
    task_p0_2[P0-2: Schema 迁移框架 + 全量 12 张表 DDL]@{ priority: Critical }
    task_p0_3[P0-3: Repository CRUD（Corp/Agent/Memory/ProviderConfig）]@{ priority: Critical }
    task_p0_4[P0-4: Corp Engine 核心编排器结构体 + 初始化流程]@{ priority: Critical }
    task_p1_1[P1-1: Go Module 初始化 + 目录结构 + 依赖引入]@{ priority: Very High }
    task_p1_2[P1-2: 配置系统（corp.yaml 全段解析）]@{ priority: Very High }
    task_p1_3[P1-3: AIProvider 接口 + ClaudeProvider 实现]@{ priority: Very High }
    task_p1_4[P1-4: AgentRuntime 骨架 + System Prompt Builder]@{ priority: Very High }
    task_p1_5[P1-5: MemoryManager 服务层（FTS5 + 四层 Scope）]@{ priority: Very High }
    task_p1_6[P1-6: WorkspaceManager + SkillFile 加载器]@{ priority: Very High }
    task_p1_7[P1-7: Agent Registry（注册/状态/能力发现）]@{ priority: Very High }
    task_p2_1[P2-1: CLI 入口 — corpit init / run / status]@{ priority: High }
    task_p2_2[P2-2: Repository 单元测试]@{ priority: High }
    task_p2_3[P2-3: MemoryManager 单元测试]@{ priority: High }
    task_p2_4[P2-4: AgentRegistry 单元测试]@{ priority: High }
    task_p2_5[P2-5: Provider 集成测试（Mock + 真 Claude API）]@{ priority: High }
    task_p2_6[P2-6: Agent 单对话闭环集成测试]@{ priority: High }
    task_p3_1[P3-1: Makefile / taskfile]@{ priority: Medium }
    task_p3_2[P3-2: 默认技能模板]@{ priority: Medium }
    task_p3_3[P3-3: 日志初始化 slog handler]@{ priority: Medium }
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

Phase 1 是 Corpit 项目的首个可运行里程碑（v0.2.0-draft），目标是建立完整的**基础骨架**：单个 Agent 通过 Provider 抽象层运行，SQLite 持久化，Workspace 创建。

**最终验收标准**：1 个 Claude Agent 在独立 Workspace 中运行，能对话，记录存入 SQLite。

**时间线**：

```
Week 1-2: 项目框架 + 存储层
Week 3:   Provider 抽象 + Claude 实现
Week 4:   Agent Runtime + Workspace + CLI 入口
```

---

## 源码核实清单（填条目前必做）

在确认"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/ cmd/ -name "*.go" | head -40

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/storage/*.go internal/storage/repository/*.go 2>/dev/null
wc -l internal/provider/*.go internal/agent/*.go internal/engine/*.go 2>/dev/null
wc -l internal/memory/*.go 2>/dev/null

# 3. 确认 stub 标记
grep -rn "stub\|TODO\|panic\(\"\|unimplemented" internal/ cmd/ --include="*.go" | head -20

# 4. 确认测试覆盖
grep -rn "func Test" internal/ cmd/ --include="*_test.go" | wc -l

# 5. 确认 go.mod 依赖
cat go.mod | grep -E "claude-agent-sdk|go-sqlite3|cobra|viper|ulid|testify"

# 6. 确认 DDL 完整性
grep -c "CREATE TABLE" internal/storage/migrations.go 2>/dev/null || echo "migrations.go not found"
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 阻塞核心产出的基础设施（存储、Schema、核心引擎）。无这些组件，项目无法编译运行。

### [x] P0-1: SQLite 连接管理 + WAL 模式 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/storage/sqlite.go`
  - 关键功能：打开/关闭数据库连接，启用 WAL 模式
- **影响**：所有持久化功能的基础依赖。无 SQLite 连接，无法存储任何数据（Agent 配置、对话记忆、Workspace 元数据）。
- **目标**：
  1. 实现 `internal/storage/sqlite.go` — DB wrapper
  2. 打开/关闭连接，启用 WAL 模式以支持并发读写
- **验收标准**：`go test ./internal/storage/...` 通过，SQLite 文件创建成功，WAL 模式已启用

---

### [x] P0-2: Schema 迁移框架 + 全量 12 张表 DDL ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/storage/migrations.go` — 版本化 DDL 执行
  - Schema 覆盖：全部 12 张核心表（见下）
- **影响**：所有 Repository 层的数据表基础。缺少任何一张表都会导致对应 Repository 的 CRUD 操作失败。
- **设计决策（D2: 迁移策略）**：使用版本号递增迁移，不引入 goose/migrate 外部依赖。Phase 1 在版本 1 中创建全部 12 张表，后续 Phase 新增表结构变更时只需追加新版本号：

```go
var migrations = []Migration{
    {Version: 1, SQL: ddlV1},  // Phase 1: 全部 12 张核心表 + FTS5 + 索引
    // Phase 2/3/... 如有 ALTER TABLE 或新索引，在此追加
    // {Version: 2, SQL: ddlV2},
}
```

  迁移器记录当前已执行版本到 `schema_version` 元数据表，启动时自动执行未应用的迁移，保证幂等性。
- **目标**：
  1. 实现 `internal/storage/migrations.go` — Migrator
  2. 支持递增版本号迁移，记录版本到 `schema_version` 表
  3. 按 DESIGN.md §9.2 创建全部 12 张表：`corps` / `departments` / `agents` / `memories` / `memories_fts` / `tasks` / `chatrooms` / `messages` / `room_members` / `artifacts` / `audit_logs` / `permission_policies` / `provider_configs`
- **验收标准**：迁移执行后 SQLite 中存在全部 12 张表 + FTS5 虚拟表 + 索引；重复执行不报错（幂等）

---

### [x] P0-3: Repository CRUD（Corp/Agent/Memory/ProviderConfig）✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：
    - `internal/storage/repository/corp_repo.go` — Corp CRUD
    - `internal/storage/repository/agent_repo.go` — Agent CRUD
    - `internal/storage/repository/memory_repo.go` — Memory CRUD + FTS5 全文检索
    - `internal/storage/repository/provider_config_repo.go` — Provider 配置持久化 CRUD
- **影响**：所有业务逻辑层（Agent Runtime、Memory Manager、Engine）的数据访问通道。缺少任何 Repository，对应功能无法操作数据库。
- **目标**：
  1. 实现 CorpRepo — `internal/storage/repository/corp_repo.go`
  2. 实现 AgentRepo — `internal/storage/repository/agent_repo.go`
  3. 实现 MemoryRepo + FTS5 检索 — `internal/storage/repository/memory_repo.go`
  4. 实现 ProviderConfigRepo — `internal/storage/repository/provider_config_repo.go`
- **验收标准**：每个 Repository 的 CRUD 操作均可通过内存 SQLite (`:memory:`) 测试通过

---

### [x] P0-4: Corp Engine 核心编排器结构体 + 初始化流程 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine.go`
  - 功能：中央编排器，持有所有 Manager 引用
- **影响**：整个 Corpit 运行时的入口点和协调中枢。无 Engine，各子系统无法组装和启动。
- **目标**：
  1. 按 DESIGN.md §3.1/§3.2.1 创建 Corp Engine 结构体，持有所有 Manager 引用：OrgManager、TaskManager、ChatRoomManager、PermissionManager、AgentRegistry、MemoryManager、EventBus、WorkspaceManager
  2. Phase 1 仅初始化 MemoryManager + WorkspaceManager + AgentRegistry + ProviderRegistry，其余 Manager 字段预留为 nil，后续 Phase 逐步填充
  3. 实现 `NewCorpEngine(cfg Config, db *sql.DB)` — 按顺序初始化各子模块，注入依赖
  4. 实现 `Start()` / `Stop()` / `Status()` 生命周期方法
- **验收标准**：`NewCorpEngine()` 成功初始化并返回 Engine 实例；`Start()` / `Stop()` 生命周期正常流转；未初始化的 Manager 字段为 nil 不报错

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现（"让 AI Agent 像员工一样在公司中协作" 的某个环节断裂）。

### [x] P1-1: Go Module 初始化 + 目录结构 + 依赖引入 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`go.mod`, `go.sum`
  - 目录结构：按 DESIGN.md §12.2 创建所有包目录
- **影响**：项目无法编译运行，所有后续工作被阻塞。
- **目标**：
  1. `go mod init github.com/ProjAnvil/Corpit`
  2. 按 DESIGN.md §12.2 创建所有包目录
  3. 引入核心依赖：claude-agent-sdk-golang, go-sqlite3, cobra, viper, ulid, testify
- **验收标准**：`go build ./...` 编译通过；目录结构包含 `internal/agent/`, `internal/storage/`, `internal/provider/`, `internal/engine/`, `internal/memory/`, `cmd/corpit/`

---

### [x] P1-2: 配置系统（corp.yaml 全段解析）✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/config/config.go`
  - 功能：使用 Viper 绑定 + 结构体映射
- **影响**：无法从 YAML 声明式定义公司结构，所有配置只能硬编码。
- **目标**：
  1. 按 DESIGN.md §12.3 完整解析 `corp.yaml`，包括：
     - 顶层 `corp`（name/mission）
     - `departments` 列表 -> 嵌套 `agents` 列表（含 provider/model/personality/skills）
     - `providers` 配置（claude/openai/ollama）
     - `permissions`（defaults + roles + overrides）
     - `server` / `storage` / `logging` / `scheduler` 配置段
  2. 使用 Viper 绑定 + 结构体映射
- **验收标准**：Config struct 可完整解析 corp.yaml 所有配置段，嵌套结构正确映射

---

### [x] P1-3: AIProvider 接口 + ClaudeProvider 实现 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：
    - `internal/provider/provider.go` — AIProvider 核心接口
    - `internal/provider/registry.go` — ProviderRegistry 工厂注册中心
    - `internal/provider/claude.go` — ClaudeProvider 实现
    - 通用数据类型：QueryOptions / ProviderMessage
- **影响**：无法接入任何 AI 提供商，Agent 无法生成回复。
- **设计决策（D1: Provider 接口最小化）**：Phase 1 只实现 `QuerySync`，流式 `Query` 延后到 Phase 2。

```go
// Phase 1 最小 AIProvider
type AIProvider interface {
    Name() string
    QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error)
    SupportsTools() bool
    Close() error
}
```

- **目标**：
  1. 定义 AIProvider 接口 — `internal/provider/provider.go`
  2. 定义 QueryOptions / ProviderMessage 通用数据类型
  3. 实现 ProviderRegistry 工厂注册中心 — `internal/provider/registry.go`
  4. 实现 ClaudeProvider — `internal/provider/claude.go`（包装 claude-agent-sdk-golang）
- **验收标准**：ClaudeProvider 可通过 AIProvider 接口调用；ProviderRegistry 可按名称注册和获取 Provider

---

### [x] P1-4: AgentRuntime 骨架 + System Prompt Builder ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：
    - `internal/agent/profile.go` — AgentProfile 类型定义（角色/性格/技能 struct）
    - `internal/agent/runtime.go` — AgentRuntime 生命周期管理
- **影响**：Agent 无法运行、无法组装系统提示词、无法与 Provider 交互。
- **目标**：
  1. 实现 AgentProfile 定义 — `internal/agent/profile.go`
  2. 实现 AgentRuntime 骨架 — `internal/agent/runtime.go`（生命周期管理）
  3. 实现 System Prompt Builder — 按 DESIGN.md §6.4 五步分层组装：
     - 第 1 层：基础角色定义（姓名/职位/性格/技能）
     - 第 2 层：组织上下文（同事/汇报关系/部门信息）
     - 第 3 层：Skill 文件内容（从 Workspace 加载）
     - 第 4 层：行为准则（权限约束/工具说明）
     - 第 5 层：最终合并输出
     - 每层独立生成，最后按顺序拼接
  4. 实现 MCP Tools: Memory — remember / recall / forget / reflect（通过 MemoryManager 服务层操作，支持 agent scope）
  5. 实现 Agent 单对话闭环 — 创建 Agent -> 注入提示词 -> 收到消息 -> 回复
- **验收标准**：AgentRuntime 可创建、接收消息、调用 Provider 回复；System Prompt 五层分层组装输出完整

---

### [x] P1-5: MemoryManager 服务层（FTS5 + 四层 Scope）✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：
    - `internal/memory/manager.go` — MemoryManager struct，持有 `*sql.DB` + `sync.RWMutex`
    - `internal/memory/search.go` — FTS5 全文检索封装
- **影响**：Agent 无法记忆对话内容、无法按 scope 检索记忆、无法实现跨对话的上下文延续。
- **目标**：
  1. 按 DESIGN.md §4.2 实现 MemoryManager struct — `internal/memory/manager.go`
     - 持有 `*sql.DB` + `sync.RWMutex`
     - 提供 `Store()` / `Search()` / `Delete()` / `Reflect()` 方法
  2. 实现 FTS5 检索封装 — `internal/memory/search.go`
     - 支持按 scope / owner_id / category / tags 过滤 + 关键词匹配
     - 返回按 importance + 相关度排序的结果
  3. 实现四层 scope：`agent` / `room` / `department` / `corp`
     - Phase 1 主要使用 agent scope
     - 接口和存储层需完整支持所有 scope，为后续 Phase 预留
- **验收标准**：MemoryManager 的 Store/Search/Delete/Reflect 全覆盖，FTS5 关键词检索返回正确结果，四层 scope 均可存储和检索

---

### [x] P1-6: WorkspaceManager + SkillFile 加载器 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/workspace.go` — WorkspaceManager
- **影响**：Agent 没有独立的工作空间，无法加载技能文件、无法持久化 Agent 的输出和收件箱。
- **设计决策（D3: Workspace 路径约定）**：

```
~/.corpit/workspaces/{agent_id}_{slugified_name}/
```

  agent_id 保证唯一性，slugified_name 提升可读性。

- **目标**：
  1. 实现 WorkspaceManager — `internal/engine/workspace.go`（创建/加载 Workspace）
  2. 目录结构生成：创建 Agent 时自动生成 `skills/` `memory/` `output/` `inbox/`
  3. `.agent.yaml` 生成：系统生成的 Agent 本地配置文件
  4. SkillFile 加载器：扫描 `skills/` 目录，解析 frontmatter，按依赖顺序加载（解析 frontmatter 中的 `depends` 字段，拓扑排序后按序注入 system prompt）。参考 DESIGN.md §6.4「按依赖顺序加载」
- **验收标准**：Workspace 创建后目录结构完整；`.agent.yaml` 格式正确；SkillFile 加载器能按依赖拓扑排序加载技能文件

---

### [x] P1-7: Agent Registry（注册/状态/能力发现）✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/registry.go`
- **影响**：Engine 无法管理多个 Agent 实例，无法按角色/部门查找 Agent，无法追踪 Agent 运行状态。
- **目标**：
  1. 按 DESIGN.md §3.2.1 实现 Agent 注册中心 — `internal/engine/registry.go`
     - 维护所有 Agent 的运行时实例映射 (`map[string]*AgentRuntime`)
     - 提供 Register / Unregister / Get / List / FindByRole / FindByDepartment 方法
  2. Agent 状态追踪（idle/thinking/speaking/offline），状态变更时触发 EventBus 事件
  3. 能力发现：按 Agent 技能标签和角色查询匹配的 Agent，为后续智能调度预留
- **验收标准**：Register/Unregister/Get/List/FindByRole/FindByDepartment 方法均可正常工作；状态变更事件可触发

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（CLI 命令缺失、测试覆盖不足），影响日常开发体验和代码质量保障。

### [x] P2-1: CLI 入口 — corpit init / run / status ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`cmd/corpit/main.go` + Cobra root command
- **目标**：
  1. `main.go` + root cmd — Cobra root command 初始化
  2. `corpit init` — 从 YAML 创建公司 -> 通过 Corp Engine 初始化 -> 建表 -> 创建 Workspace
  3. `corpit run` — 启动 Corp Engine -> 单个 Agent 运行（Phase 1 简化版）
  4. `corpit status` — 通过 Corp Engine 查看当前公司/Agent 状态
- **验收标准**：三个命令均可执行；`corpit init` 可创建数据库和 Workspace；`corpit run` 可启动 Agent 对话；`corpit status` 可输出公司和 Agent 状态

---

### [x] P2-2: Repository 单元测试 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/storage/repository/*_test.go`
- **目标**：每个 repo 用内存 SQLite (`:memory:`) 测试 CRUD 全覆盖
- **验收标准**：`go test ./internal/storage/repository/...` 全部通过，覆盖 Corp/Agent/Memory/ProviderConfig 四个 repo

---

### [x] P2-3: MemoryManager 单元测试 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/memory/*_test.go`
- **目标**：MemoryManager 的 Store / Search / Delete / Reflect 全覆盖测试，含多 scope 场景
- **验收标准**：`go test ./internal/memory/...` 全部通过；四层 scope 均有测试用例覆盖

---

### [x] P2-4: AgentRegistry 单元测试 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/registry_test.go`（推断）
- **目标**：Register / Unregister / Get / FindByRole 全覆盖
- **验收标准**：`go test ./internal/engine/...` 中 Registry 相关测试全部通过

---

### [x] P2-5: Provider 集成测试（Mock + 真 Claude API）✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/provider/*_test.go`
- **目标**：
  - Mock AIProvider 接口测试（使用 testify/mock）
  - ClaudeProvider 实际调用测试（需 API Key，标记为集成测试）
- **验收标准**：Mock 测试全部通过；ClaudeProvider 集成测试在设置 `CLAUDE_API_KEY` 环境变量后可通过

---

### [x] P2-6: Agent 单对话闭环集成测试 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/agent/*_test.go`
- **目标**：Mock Provider + 真 SQLite 集成测试，验证创建 Agent -> 注入提示词 -> 收到消息 -> 回复的完整流程
- **验收标准**：Agent 可完成单次对话闭环；消息正确存入 SQLite

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响工程效率和可维护性。

### [x] P3-1: Makefile / taskfile ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：Makefile 提供 build / test / lint / run 命令
- **目标**：提供标准化构建和开发命令
- **验收标准**：`make build` / `make test` / `make lint` / `make run` 均可执行

---

### [x] P3-2: 默认技能模板 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：按角色预置基础技能文件（md files）
- **目标**：为常见角色提供预置技能模板，降低配置门槛
- **验收标准**：创建 Agent 时可自动注入对应角色的默认技能文件

---

### [x] P3-3: 日志初始化 slog handler ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：slog handler 设置（JSON/Text, Level）
- **目标**：标准化日志输出，支持 JSON 和 Text 两种格式，可配置日志级别
- **验收标准**：启动后日志可按配置的格式和级别输出

---

## 测试策略

| 层次 | 方法 | 工具 |
|------|------|------|
| Repository | 内存 SQLite (`:memory:`) 单元测试 | testing + testify |
| MemoryManager | Store/Search/Delete/Reflect 全覆盖，测试多 scope 场景 | testing + testify |
| AgentRegistry | Register/Unregister/Get/FindByRole 单元测试 | testing + testify |
| Provider | Mock AIProvider 接口测试 | testify/mock |
| Agent Runtime | 集成测试 (Mock Provider + 真 SQLite) | testing |
| Corp Engine | 初始化流程 + 生命周期集成测试 | testing |
| CLI | 命令输出断言 | cobra test helpers |

---

## 依赖列表

```
github.com/ProjAnvil/claude-agent-sdk-golang  v0.1.52+
github.com/mattn/go-sqlite3                   latest
github.com/spf13/cobra                        v1.8+
github.com/spf13/viper                        v1.19+
github.com/oklog/ulid/v2                      v2.1+
github.com/stretchr/testify                   v1.9+
```

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **Week 1-2: 项目框架 + 存储层** | P1-1, P0-1, P0-2, P0-3, P1-2, P3-1, P3-3 | `go build ./...` 通过；12 张表 DDL 迁移成功；所有 Repository CRUD 测试通过；Config struct 解析完整 |
| **Week 3: Provider 抽象 + Claude 实现** | P1-3, P1-5, P2-5 | AIProvider 接口 + ClaudeProvider 可调用 Claude API；MemoryManager + FTS5 检索正常工作；Provider 集成测试通过 |
| **Week 4: Agent Runtime + Workspace + CLI** | P1-4, P1-6, P1-7, P0-4, P2-1, P2-6, P3-2 | Agent 单对话闭环通过；Workspace 创建 + 技能加载正常；CLI 三个命令可用；Engine 初始化和生命周期正常 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `go.mod` / `go.sum` | Go Module 定义 + 依赖锁定 | ✅ |
| `internal/storage/sqlite.go` | SQLite 连接管理 + WAL 模式 | ✅ |
| `internal/storage/migrations.go` | Schema 迁移框架 + 全量 DDL | ✅ |
| `internal/storage/repository/corp_repo.go` | Corp Repository CRUD | ✅ |
| `internal/storage/repository/agent_repo.go` | Agent Repository CRUD | ✅ |
| `internal/storage/repository/memory_repo.go` | Memory Repository CRUD + FTS5 | ✅ |
| `internal/storage/repository/provider_config_repo.go` | ProviderConfig Repository CRUD | ✅ |
| `internal/config/config.go` | corp.yaml 全段解析 (Viper) | ✅ |
| `internal/provider/provider.go` | AIProvider 核心接口定义 | ✅ |
| `internal/provider/registry.go` | ProviderRegistry 工厂注册中心 | ✅ |
| `internal/provider/claude.go` | ClaudeProvider 实现 | ✅ |
| `internal/agent/profile.go` | AgentProfile 类型定义 | ✅ |
| `internal/agent/runtime.go` | AgentRuntime 生命周期管理 | ✅ |
| `internal/memory/manager.go` | MemoryManager (Store/Search/Delete/Reflect) | ✅ |
| `internal/memory/search.go` | FTS5 全文检索封装 | ✅ |
| `internal/engine/engine.go` | Corp Engine 核心编排器 | ✅ |
| `internal/engine/registry.go` | Agent Registry (注册/状态/能力发现) | ✅ |
| `internal/engine/workspace.go` | WorkspaceManager + SkillFile 加载器 | ✅ |
| `cmd/corpit/main.go` | CLI 入口 (init/run/status) | ✅ |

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
- 必须说明**文件路径**和**功能描述**
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
