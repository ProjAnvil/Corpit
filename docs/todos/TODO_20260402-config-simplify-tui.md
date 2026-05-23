# Corpit TODO — 2026-04-02 — Config Simplify TUI（配置简化+TUI）

---

## Kanban 看板

```mermaid
kanban
  todo[待办]
    task_p0_1[P0-1: Config 极简化 — 删除功能性配置类型，重写 Load 容错]
    task_p0_2[P0-2: 数据库 V3 迁移 — role_templates + scheduler_configs 表]
    task_p0_3[P0-3: Engine 去除 config 功能性引用，改为 DB 读取]
    task_p1_1[P1-1: 新增 RoleTemplateRepo + SchedulerConfigRepo]
    task_p1_2[P1-2: 默认 IT 公司 Seed（SeedDefaultCorp）]
    task_p1_3[P1-3: initCmd 接入 TUI 向导，其他命令容错加载]
    task_p2_1[P2-1: BubbleTea 依赖引入 + tui_styles 统一样式]
    task_p2_2[P2-2: Init 引导向导 TUI（tui_init.go）]
    task_p2_3[P2-3: Shell TUI 主界面 + 菜单选择（tui_shell / tui_menu）]
    task_p2_4[P2-4: Agent 招聘向导 TUI（tui_hire.go）]
    task_p2_5[P2-5: Shell 集成 — 接入 BubbleTea 模型 + TUI 补全]
    task_p3_1[P3-1: 更新现有测试用例适配新 Config 结构]
    task_p3_2[P3-2: 新增 seed / TUI 组件单元测试]
    task_p3_3[P3-3: 端到端验证 — corpit init → corpit shell 全流程]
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

Corpit 当前 `corpit.yaml` 承担了过多职责（基础设施 + 业务配置混合），导致用户首次使用必须手写复杂 YAML。同时 CLI Shell 基于 `bufio.Scanner` 的纯文本 REPL 不支持上下左右选择、Tab 补全和实时重绘，体验较差。

本 TODO 目标：
1. **Config 极简化** — `corpit.yaml` 仅保留 server/storage/logging/frontend 四块基础设施配置。
2. **功能配置数据库化** — 公司、部门、角色模板、Provider、权限、调度参数全部迁入 SQLite。
3. **默认 IT 公司模板** — `init` 时自动 seed 四角色 IT 公司，零 YAML 即可使用。
4. **TUI 交互升级** — 引入 BubbleTea，CLI 改造为引导式 MUD 风格 TUI。

---

## 源码核实清单（填条目前必做）

```bash
# 1. 确认当前 Config struct 及功能性配置字段
grep -n "type Config struct\|type CorpConfig\|type ProvidersConfig\|type PermissionsConfig\|type SchedulerConfig" internal/config/config.go

# 2. 确认 Engine 对 config 功能性字段的引用
grep -rn "e\.Config\.Corp\|e\.Config\.Providers\|e\.Config\.Permissions\|e\.Config\.Scheduler" internal/engine/ internal/cli/ cmd/

# 3. 确认现有数据库迁移版本
grep -n "migrateV\|const migrations" internal/storage/migrations.go

# 4. 确认已有 repository 文件
find internal/storage/repository -name "*.go" | sort

# 5. 确认 Shell 当前实现
wc -l internal/cli/shell.go internal/cli/completer.go

# 6. 确认已有测试覆盖
grep -rn "func Test" internal/config/ internal/storage/ internal/engine/ internal/cli/ | wc -l

# 7. 确认 BubbleTea 是否已引入
grep -rn "bubbletea\|charmbracelet" go.mod go.sum 2>/dev/null || echo "未引入"
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 移除功能性配置后，若不完成将导致编译失败或运行时崩溃。

### [ ] P0-1: Config 极简化 — 删除功能性配置类型，重写 Load 容错

- **实际现状**（源码核实）：
  - 文件：`internal/config/config.go`
  - `Config` struct 包含 7 大块：`Corp`、`Providers`、`Permissions`（功能性）+ `Server`、`Storage`、`Logging`（基础设施）+ `Scheduler`（功能性）
  - `Load()` 函数要求 config file 必须存在，否则报错
- **影响**：功能性配置删除后，所有引用 `e.Config.Corp.*` 等字段的代码将编译失败
- **目标**：
  1. `Config` struct 仅保留 `Server`、`Storage`、`Logging`，新增 `FrontendConfig`
  2. 删除 `CorpConfig`、`ProvidersConfig`、`PermissionsConfig`、`SchedulerConfig` 及其所有子类型
  3. 重写 `Load()` — config file 不存在时使用纯默认值，不报错
  4. 新增 `DefaultConfig()` 返回纯默认配置

  ```go
  // 目标 Config struct
  type Config struct {
      Server   ServerConfig   `mapstructure:"server"`
      Storage  StorageConfig  `mapstructure:"storage"`
      Logging  LoggingConfig  `mapstructure:"logging"`
      Frontend FrontendConfig `mapstructure:"frontend"`
  }

  type FrontendConfig struct {
      APIURL string `mapstructure:"api_url"`
  }

  // Load 容错逻辑
  func Load(path string) (*Config, error) {
      v := viper.New()
      v.SetDefault("server.host", "0.0.0.0")
      v.SetDefault("server.port", 8080)
      v.SetDefault("storage.db_path", DefaultDBPath())
      v.SetDefault("storage.workspace_dir", DefaultWorkspaceDir())
      v.SetDefault("logging.level", "info")
      v.SetDefault("logging.format", "json")
      v.SetDefault("frontend.api_url", "http://localhost:5173")

      v.SetEnvPrefix("CORPIT")
      v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
      v.AutomaticEnv()

      if path != "" {
          v.SetConfigFile(path)
          _ = v.ReadInConfig() // ignore error — defaults suffice
      }

      var cfg Config
      if err := v.Unmarshal(&cfg); err != nil {
          return nil, fmt.Errorf("unmarshal config: %w", err)
      }
      return &cfg, nil
  }
  ```

- **验收标准**：`go build ./...` 编译通过；`config.Load("")` 返回有效默认配置不报错
- **涉及文件**：
  - `internal/config/config.go` — 删除功能性类型，新增 `FrontendConfig`，重写 `Load()`
  - `configs/example.yaml` — 极简化为仅 server + storage + logging + frontend

---

### [ ] P0-2: 数据库 V3 迁移 — role_templates + scheduler_configs 表

- **实际现状**（源码核实）：
  - 文件：`internal/storage/migrations.go`
  - 已有 V1 迁移创建 `corps`、`departments`、`agents`、`provider_configs`、`permission_policies` 等表
  - 无 `role_templates` 和 `scheduler_configs` 表
- **影响**：缺少这两张表，角色模板和调度配置无处存放，Engine 无法从 DB 读取
- **目标**：
  1. 新增 V3 迁移，创建 `role_templates` 和 `scheduler_configs` 表

  ```go
  var migrateV3 = `
  CREATE TABLE IF NOT EXISTS role_templates (
      id            TEXT PRIMARY KEY,
      corp_id       TEXT NOT NULL REFERENCES corps(id),
      name          TEXT NOT NULL,
      display_name  TEXT NOT NULL,
      level         TEXT NOT NULL,
      default_provider TEXT NOT NULL DEFAULT 'claude',
      default_model    TEXT NOT NULL DEFAULT 'claude-sonnet-4-20250514',
      personality   TEXT,
      skills        TEXT,
      system_prompt_template TEXT,
      created_at    DATETIME DEFAULT CURRENT_TIMESTAMP,
      UNIQUE(corp_id, name)
  );

  CREATE TABLE IF NOT EXISTS scheduler_configs (
      id                  TEXT PRIMARY KEY,
      corp_id             TEXT NOT NULL REFERENCES corps(id),
      max_turns_per_room  INTEGER NOT NULL DEFAULT 50,
      agent_think_timeout TEXT NOT NULL DEFAULT '120s',
      idle_room_timeout   TEXT NOT NULL DEFAULT '30m',
      default_strategy    TEXT NOT NULL DEFAULT 'round-robin',
      created_at          DATETIME DEFAULT CURRENT_TIMESTAMP,
      UNIQUE(corp_id)
  );
  `
  ```

- **验收标准**：`go test ./internal/storage/...` 通过；新 DB 执行 `Migrate()` 后 `role_templates` 和 `scheduler_configs` 表存在

---

### [ ] P0-3: Engine 去除 config 功能性引用，改为 DB 读取

- **实际现状**（源码核实）：
  - `Engine.Init()` 从 YAML config 读取 Corp/Dept/Agent 定义写入 DB
  - `engine.go: bootAgent()` 用 `e.Config.Corp.Name/Mission` 注入 prompt
  - `engine.go: ConversationConfigFromSettings()` 用 `e.Config.Scheduler.*`
  - `cli/shell.go` 多处引用 `e.engine.Config.Corp.Name/Mission`
  - `cmd/corpit/commands.go` 中 `config.Load(cfgFile)` 必须成功
- **影响**：P0-1 删除功能性配置后，所有这些引用将编译失败
- **目标**：
  1. Engine struct 移除对 `Config.Corp/Providers/Permissions/Scheduler` 的引用
  2. 新增 Engine 方法从 DB 读取公司信息和调度配置：

  ```go
  func (e *Engine) Corp(ctx context.Context) (*repository.Corp, error)
  func (e *Engine) CorpName() string
  func (e *Engine) CorpMission() string
  func (e *Engine) SchedulerConfig(ctx context.Context) (*repository.SchedulerConfig, error)
  ```

  3. 替换所有引用点：

  | 引用位置 | 当前用途 | 替换方案 |
  |----------|----------|----------|
  | `engine.go: Init()` | 从 config 读取 Corp/Dept/Agent 写入 DB | 改为 seed 函数 |
  | `engine.go: bootAgent()` | `e.Config.Corp.Name/Mission` 注入 prompt | 从 `corps` 表读取 |
  | `engine.go: ConversationConfigFromSettings()` | `e.Config.Scheduler.*` | 从 `scheduler_configs` 表读取 |
  | `cli/shell.go: cmdStatus()` | `e.engine.Config.Corp.Name/Mission` | 调用 `CorpName()/CorpMission()` |
  | `cli/shell.go: cmdConfigShow()` | 显示 corp.name、provider 状态 | 从 DB 读取 |
  | `cli/shell.go: cmdConfigSet()` | 设置 corp.name、corp.mission | 更新 DB 记录 |
  | `cmd/corpit/commands.go` 各命令 | `config.Load(cfgFile)` 必须成功 | 改为容错加载 |
  | `cli/renderer.go: Banner()` | 接收 corpName | 不变，来源改为 DB |
  | `api/handlers/handlers.go` | 部分 handler 引用 Config | 从 DB 读取 |

- **验收标准**：`go build ./...` 编译通过；`go test ./internal/engine/...` 通过

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致 "零配置开箱即用" 和 "数据库驱动" 的核心价值主张无法兑现。

### [ ] P1-1: 新增 RoleTemplateRepo + SchedulerConfigRepo

- **实际现状**（源码核实）：
  - 已有 repository 文件在 `internal/storage/repository/` 目录
  - 缺少 `role_template_repo.go` 和 `scheduler_config_repo.go`
- **目标**：
  1. 新增 `internal/storage/repository/role_template_repo.go`：

  ```go
  type RoleTemplate struct {
      ID                   string
      CorpID               string
      Name                 string
      DisplayName          string
      Level                string
      DefaultProvider      string
      DefaultModel         string
      Personality          string // JSON
      Skills               string // JSON
      SystemPromptTemplate string
      CreatedAt            time.Time
  }

  type RoleTemplateRepo struct { db *sql.DB }

  func (r *RoleTemplateRepo) Create(ctx context.Context, tmpl *RoleTemplate) error
  func (r *RoleTemplateRepo) GetByID(ctx context.Context, id string) (*RoleTemplate, error)
  func (r *RoleTemplateRepo) ListByCorpID(ctx context.Context, corpID string) ([]*RoleTemplate, error)
  func (r *RoleTemplateRepo) FindByName(ctx context.Context, corpID, name string) (*RoleTemplate, error)
  func (r *RoleTemplateRepo) Update(ctx context.Context, tmpl *RoleTemplate) error
  func (r *RoleTemplateRepo) Delete(ctx context.Context, id string) error
  ```

  2. 新增 `internal/storage/repository/scheduler_config_repo.go`：

  ```go
  type SchedulerConfig struct {
      ID                string
      CorpID            string
      MaxTurnsPerRoom   int
      AgentThinkTimeout string
      IdleRoomTimeout   string
      DefaultStrategy   string
      CreatedAt         time.Time
  }

  type SchedulerConfigRepo struct { db *sql.DB }

  func (r *SchedulerConfigRepo) Create(ctx context.Context, cfg *SchedulerConfig) error
  func (r *SchedulerConfigRepo) GetByCorpID(ctx context.Context, corpID string) (*SchedulerConfig, error)
  func (r *SchedulerConfigRepo) Update(ctx context.Context, cfg *SchedulerConfig) error
  ```

- **验收标准**：`go test ./internal/storage/repository/...` 通过；CRUD 操作正确

---

### [ ] P1-2: 默认 IT 公司 Seed（SeedDefaultCorp）

- **实际现状**（源码核实）：
  - 无 `internal/engine/seed.go` 文件
  - 当前 `Engine.Init()` 从 YAML config 读取后写入 DB
- **目标**：
  1. 新增 `internal/engine/seed.go`，实现 `SeedDefaultCorp()`

  ```go
  // SeedDefaultCorp 在数据库中创建默认的 IT 公司、部门、角色模板和 4 个 Agent。
  // 仅在数据库无任何 corp 记录时执行。
  func (e *Engine) SeedDefaultCorp(ctx context.Context) error
  ```

  默认数据：

  **公司**：
  ```
  Name:    "Corpit IT"
  Mission: "以 AI 驱动的精英团队，高效交付卓越的软件产品"
  ```

  **部门**：
  | 部门 | 描述 |
  |------|------|
  | Executive | 战略决策与公司治理 |
  | Engineering | 架构设计与软件开发 |
  | Product | 产品设计与用户体验 |

  **角色模板（role_templates）**：
  | Name | DisplayName | Level | Skills | Personality |
  |------|-------------|-------|--------|-------------|
  | ceo | CEO | CEO | leadership, strategy, delegation | visionary, decisive; formal; data-driven |
  | architect | 架构师 | VP | architecture, system-design, golang, code-review | analytical, systematic; technical; data-driven |
  | product-designer | 产品设计 | Manager | product-management, user-research, ux-design, prd-writing | user-focused, creative; friendly; intuitive |
  | engineer | 工程师 | IC | golang, database, api-design, testing | detail-oriented, reliable; casual; pragmatic |

  **默认 Agent**：
  | Name | Role Template | Department | ReportsTo |
  |------|---------------|------------|-----------|
  | Alice Chen | ceo | Executive | — |
  | Bob Wu | architect | Engineering | Alice Chen |
  | Diana Zhang | product-designer | Product | Alice Chen |
  | Charlie Li | engineer | Engineering | Bob Wu |

  **默认 Provider**：
  ```
  name: claude, type: claude, config: {}, enabled: true
  ```

  **默认调度配置**：
  ```
  max_turns_per_room: 50, agent_think_timeout: 120s, idle_room_timeout: 30m, default_strategy: round-robin
  ```

- **验收标准**：空 DB 调用 `SeedDefaultCorp()` 后，`corps` 表有 1 条记录，`departments` 有 3 条，`role_templates` 有 4 条，`agents` 有 4 条；重复调用不报错（幂等）

---

### [ ] P1-3: initCmd 接入 TUI 向导，其他命令容错加载

- **实际现状**（源码核实）：
  - `cmd/corpit/commands.go` 中 `initCmd` 依赖 YAML config 加载
  - `runCmd`/`shellCmd`/`serveCmd`/`statusCmd` 中 `config.Load(cfgFile)` 失败则终止
  - `--config` flag 为必选
- **目标**：
  1. 改造 `initCmd`：不需要 YAML，启动 BubbleTea Init 向导

  ```go
  var initCmd = &cobra.Command{
      Use:   "init",
      Short: "Initialize Corpit (interactive setup wizard)",
      RunE: func(cmd *cobra.Command, args []string) error {
          config.EnsureHomeDir()
          cfg, _ := config.Load(cfgFile)
          db, _ := storage.Open(cfg.Storage.DBPath)
          defer db.Close()
          storage.Migrate(db.DB)

          corpRepo := repository.NewCorpRepo(db.DB)
          corps, _ := corpRepo.List(ctx)
          if len(corps) > 0 {
              // 提示已存在
          }

          result := cli.RunInitWizard()
          eng := engine.NewEngine(cfg, db.DB)
          if result.Quick {
              eng.SeedDefaultCorp(ctx)
          } else {
              eng.CreateCorpFromWizard(ctx, result)
          }
      },
  }
  ```

  2. 其他命令容错加载：

  ```go
  cfg, err := config.Load(cfgFile)
  if err != nil {
      cfg = config.DefaultConfig()
  }
  ```

  3. `--config` flag 改为可选

- **验收标准**：`corpit init` 无需 YAML 即可完成初始化；`corpit shell` 在无 config file 时使用默认值不报错

---

## P2 — 完整性与体验

> P2 = TUI 交互层，功能存在但体验有短板（纯文本 REPL 无选择、无补全），影响日常开发体验。

### [ ] P2-1: BubbleTea 依赖引入 + tui_styles 统一样式

- **实际现状**（源码核实）：
  - `go.mod` 中无 `charmbracelet` 相关依赖
  - 无 `internal/cli/tui_styles.go` 文件
- **目标**：
  1. 引入依赖：

  ```
  go get github.com/charmbracelet/bubbletea
  go get github.com/charmbracelet/lipgloss
  go get github.com/charmbracelet/bubbles
  ```

  2. 新增 `internal/cli/tui_styles.go`：Lip Gloss 样式定义（边框、颜色、高亮）

- **验收标准**：`go build ./...` 通过；`tui_styles.go` 定义统一样式常量

---

### [ ] P2-2: Init 引导向导 TUI（tui_init.go）

- **实际现状**（源码核实）：
  - 无 `internal/cli/tui_init.go` 文件
- **目标**：
  1. 新增 `internal/cli/tui_init.go`，定义 BubbleTea InitModel：

  ```go
  type InitModel struct {
      step        int              // 0: 选择模式, 1: 公司信息, 2: Provider, 3: 确认
      mode        string           // "quick" | "custom"
      cursor      int
      corpName    string
      corpMission string
      provider    string
      textInput   textinput.Model
      list        list.Model
      done        bool
      result      *InitResult
  }

  type InitResult struct {
      CorpName string
      Mission  string
      Provider string
      Quick    bool
  }
  ```

  2. 实现快速开始（直接 SeedDefaultCorp）和自定义创建（多步向导）两种模式

  引导式界面：
  ```
  ╔═══════════════════════════════════════════════════════╗
  ║            Welcome to Corpit!                        ║
  ╚═══════════════════════════════════════════════════════╝

  ? 选择初始化方式:

    ▸ 快速开始 (使用默认 IT 公司模板)
      自定义创建 (手动配置公司名、角色)

  ────────────────────────────────────────────────────────
    ↑/↓ 移动   Enter 确认   q 退出
  ```

- **验收标准**：`corpit init` 显示 TUI 界面；快速开始模式一键完成初始化；自定义模式可完成三步向导

---

### [ ] P2-3: Shell TUI 主界面 + 菜单选择（tui_shell / tui_menu）

- **实际现状**（源码核实）：
  - `internal/cli/shell.go` 基于 `bufio.Scanner` 纯文本 REPL
  - `internal/cli/completer.go` 存在但未接入键盘事件
  - 不支持上下左右选择、Tab 补全、实时重绘
- **目标**：
  1. 新增 `internal/cli/tui_shell.go` — BubbleTea ShellModel：

  ```go
  type ShellModel struct {
      engine      *engine.Engine
      state       ShellState      // lobby, room, watching
      currentRoom string
      textInput   textinput.Model
      viewport    viewport.Model
      menuList    list.Model
      output      []string
      suggestions []string
      width       int
      height      int
      err         error
  }
  ```

  2. 新增 `internal/cli/tui_menu.go` — 通用上下选择菜单组件

  Shell 布局：
  ```
  ╔═══════════════════════════════════════════════════════╗
  ║  CORPIT v0.3 — Corpit IT [lobby]                     ║
  ╠═══════════════════════════════════════════════════════╣
  ║  Corp Status                                         ║
  ║    Agents: 4 online  Rooms: 0 active                 ║
  ║                                                       ║
  ║  > agents                                            ║
  ║  ┌─────────────────────────────────────────────────┐  ║
  ║  │ Name          Role         Level   Status       │  ║
  ║  │ Alice Chen    CEO          CEO     idle         │  ║
  ║  │ Bob Wu        架构师       VP      idle         │  ║
  ║  └─────────────────────────────────────────────────┘  ║
  ╠═══════════════════════════════════════════════════════╣
  ║ > █                                                   ║
  ╚═══════════════════════════════════════════════════════╝
    Tab: 补全  ↑/↓: 历史  Ctrl+C: 退出
  ```

  关键交互改进：

  | 功能 | 原实现 | 新实现 |
  |------|--------|--------|
  | 命令输入 | `bufio.Scanner` | `textinput.Model`（光标移动、历史） |
  | Tab 补全 | `Completer` 未接入 | 内置补全弹窗，上下选择 |
  | 列表选择 | 纯文本表格 | `list.Model` 上下高亮，Enter 操作 |
  | 聊天流 | `EventBus` 回调 + `fmt.Fprintf` | `viewport.Model` 自动滚动 |
  | 布局 | 无布局 | Lip Gloss border + 分区 |
  | Room 进入 | `enter room-name` 手动输入 | `rooms` 列表选择 + Enter 进入 |
  | Agent 选择 | `hire name --flags` 手动输入 | 引导式：角色模板 → 名字 → 确认 |

- **验收标准**：`corpit shell` 启动 TUI 界面；`rooms`/`agents` 显示可选择列表；Tab 显示补全建议

---

### [ ] P2-4: Agent 招聘向导 TUI（tui_hire.go）

- **实际现状**（源码核实）：
  - 当前 `hire` 命令为纯文本输入：`hire <name> --role <role> --dept <dept>`
  - 无 `internal/cli/tui_hire.go` 文件
- **目标**：
  1. 新增 `internal/cli/tui_hire.go`，实现引导式招聘向导：

  ```
  ? 选择角色模板:
    ▸ CEO
      架构师
      产品设计
      工程师
      [+ 自定义角色]

  ? Agent 名称: █

  ? 选择所属部门:
    ▸ Executive
      Engineering
      Product

  ? 汇报对象:
    ▸ Alice Chen (CEO)
      Bob Wu (架构师)
      [无上级]

  确认创建: Charlie Li — 工程师, Engineering, 汇报给 Bob Wu
     [确认] [取消]
  ```

- **验收标准**：在 TUI Shell 中输入 `hire` 触发引导向导；完成向导后新 Agent 出现在 `agents` 列表

---

### [ ] P2-5: Shell 集成 — 接入 BubbleTea 模型 + TUI 补全

- **实际现状**（源码核实）：
  - `internal/cli/shell.go`（~N 行）— 基于 `bufio.Scanner`
  - `internal/cli/completer.go`（~N 行）— `Completer` struct 未接入键盘事件
- **目标**：
  1. 改造 `internal/cli/shell.go`：接入 BubbleTea 模型，保持所有原有文本命令向后兼容
  2. 更新 `internal/cli/completer.go`：接入 TUI 补全弹窗
  3. 所有原有命令（status/rooms/enter/leave/watch/say/agents/history/inspect/hire/fire/org/task/logs/memory/artifacts/export/config/switch/help/quit）语法不变

- **验收标准**：原有所有文本命令功能不变；新增 TUI 增强交互（选择、补全）正常工作

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（测试覆盖、端到端验证）。

### [ ] P3-1: 更新现有测试用例适配新 Config 结构

- **实际现状**（源码核实）：
  - 现有 `internal/config/`、`internal/storage/`、`internal/engine/` 目录下的测试用例可能引用旧 Config 字段
- **目标**：
  1. 更新所有引用 `CorpConfig`/`ProvidersConfig`/`PermissionsConfig`/`SchedulerConfig` 的测试用例
  2. 确保使用新的 DB 驱动方式替代 config 字段引用
- **验收标准**：`go test ./...` 全部通过，无编译错误

---

### [ ] P3-2: 新增 seed / TUI 组件单元测试

- **实际现状**（源码核实）：
  - 无 seed 相关测试
  - 无 TUI 组件测试
- **目标**：
  1. 新增 `SeedDefaultCorp` 测试（幂等性、数据完整性）
  2. 新增 TUI Model 的 `Update` 逻辑单元测试（Init/Shell Model 状态转换）
- **验收标准**：新增测试全部通过；`SeedDefaultCorp` 测试覆盖幂等场景

---

### [ ] P3-3: 端到端验证 — corpit init → corpit shell 全流程

- **实际现状**（源码核实）：
  - 无端到端自动化测试
- **目标**：
  1. 验证完整流程：`corpit init` → 快速开始 → `corpit shell` → `agents` → `hire` → `rooms` → `enter` → `say`
  2. 验证自定义模式：`corpit init` → 自定义创建 → 三步向导 → 完成
  3. 验证无 YAML 场景：删除所有配置文件后，`corpit shell` 仍可正常启动
- **验收标准**：手动或自动化测试全流程无报错；功能符合验收标准

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: Config 极简化 + DB 迁移** | P0-1, P0-2 | `go build ./...` 通过；`role_templates`/`scheduler_configs` 表存在 |
| **M1: Engine 改造 + Repository** | P0-3, P1-1, P1-2 | Engine 全部从 DB 读取；`SeedDefaultCorp` 幂等执行 |
| **M2: 命令改造** | P1-3 | `corpit init` 无需 YAML；`corpit shell` 容错加载 |
| **M3: TUI 交互** | P2-1 ~ P2-5 | BubbleTea Shell/Init/Hire TUI 全部工作 |
| **M4: 测试 + 清理** | P3-1 ~ P3-3 | `go test ./...` 全部通过；端到端验证无报错 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/config/config.go` | Config struct + Load 函数 | 待重写 |
| `internal/storage/migrations.go` | 数据库迁移 | 待新增 V3 |
| `internal/storage/repository/role_template_repo.go` | 角色模板 Repository | 新增 |
| `internal/storage/repository/scheduler_config_repo.go` | 调度配置 Repository | 新增 |
| `internal/engine/engine.go` | Engine 核心逻辑 | 待改造 |
| `internal/engine/seed.go` | 默认 IT 公司 seed | 新增 |
| `internal/cli/shell.go` | CLI Shell REPL | 待改造 |
| `internal/cli/completer.go` | 补全逻辑 | 待改造 |
| `internal/cli/tui_init.go` | BubbleTea Init 向导 | 新增 |
| `internal/cli/tui_shell.go` | BubbleTea Shell 主界面 | 新增 |
| `internal/cli/tui_menu.go` | 通用选择菜单 | 新增 |
| `internal/cli/tui_styles.go` | Lip Gloss 样式 | 新增 |
| `internal/cli/tui_hire.go` | Agent 招聘向导 | 新增 |
| `cmd/corpit/commands.go` | Cobra 命令入口 | 待改造 |
| `configs/example.yaml` | 示例配置文件 | 待极简化 |

---

## 附：依赖及风险

| 风险 | 缓解方案 |
|------|----------|
| BubbleTea 引入增加二进制体积 | 可接受，Charm 生态体积 ~2MB |
| 原有 Shell 用户习惯打断 | 保持所有文本命令向后兼容 |
| Config 移除后旧 YAML 不可用 | 在 init 时检测旧 YAML 并给出迁移提示 |
| DB Seed 幂等性 | SeedDefaultCorp 检查 corps 表是否为空 |

---

## 附：极简化 configs/example.yaml 目标

```yaml
# corpit.yaml — 基础设施配置（所有业务配置存储在数据库中）
server:
  host: "0.0.0.0"
  port: 8080

storage:
  # db_path: ~/.corpit/corpit.db
  # workspace_dir: ~/.corpit/workspaces

logging:
  level: "info"
  format: "text"

frontend:
  api_url: "http://localhost:5173"
```

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成 |
| 待确认 | 存在代码，但质量/完整性不达标 |
| 缺失 | 完全未实现 |
| 完成 | 完整实现，已有测试覆盖 |
