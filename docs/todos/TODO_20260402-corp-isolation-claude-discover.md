# Corpit TODO — 2026-04-02 — Corp Isolation Claude Discover（企业隔离+Claude 发现）

> **如何使用本模板**
> 1. 按 TODO_TEMPLATE.md 规范填写"背景"和"实测基准"（如有），然后按优先级填写每条 TODO 条目。
> 2. **写之前先扫描源码**（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 3. 状态标记规则见末尾"状态约定"。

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
    task_p0_1[P0-1: 公司文件夹隔离 — CorpsDir/CorpDir/AgentDir 路径体系]@{ priority: Very High }
    task_p0_2[P0-2: Claude 配置自动发现 — DiscoverClaudeConfig]@{ priority: Very High }
    task_p1_1[P1-1: Init TUI 流程增强 — Claude 自动发现选项+InitResult]@{ priority: High }
    task_p1_2[P1-2: WorkspaceManager 改造 — corpName+agentName 目录结构]@{ priority: High }
    task_p2_1[P2-1: Provider 配置入库 — ClaudeConfig 写入 provider_configs]@{ priority: Medium }
    task_p3_1[P3-1: 单元测试补齐 — paths/claude_discover/workspace/onboarding]@{ priority: Low }
    task_p3_2[P3-2: 设计文档更新 — docs/DESIGN.md]@{ priority: Low }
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

Phase 8 的核心目标是实现**公司级文件夹隔离**和 **Claude 配置自动发现**，使 Corpit 从单一 workspace 升级为多公司、多 Agent 的企业级架构。触发因素是 Corpit 需要支持在同一台机器上为不同公司创建隔离的 Agent 工作空间，同时降低 Claude API 的配置门槛——用户如果已经在本地配置了 `~/.claude/settings.json`，Corpit 应能自动发现并复用。

**目录布局目标**：

```
~/.corpit/
├── corpit.db              # 全局数据库
├── corp.yaml              # 全局基础配置
└── corps/                 # 公司文件夹根目录
    ├── Corpit IT/         # 公司名即文件夹名
    │   ├── Alice Chen/    # Agent 名即文件夹名
    │   │   ├── .agent.yaml
    │   │   ├── skills/
    │   │   ├── memory/
    │   │   ├── output/
    │   │   └── inbox/
    │   ├── Bob Wu/
    │   ├── Diana Zhang/
    │   └── Charlie Li/
    └── My Startup/
        ├── Eve/
        └── Frank/
```

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认路径相关函数是否已实现
grep -n "CorpsDir\|CorpDir\|AgentDir" internal/config/paths.go

# 2. 确认 Claude 发现模块是否存在
find . -name "claude_discover*" -type f | grep -v vendor
wc -l internal/config/claude_discover.go

# 3. 确认 WorkspaceManager 签名
grep -n "func.*WorkspaceManager\|func.*CreateWorkspace" internal/engine/workspace.go

# 4. 确认 seed 流程中的公司名参数
grep -n "corpName\|CorpName\|ClaudeConfig" internal/engine/seed.go

# 5. 确认 onboarding 流程
grep -n "Provider\|Claude\|provider" internal/engine/onboarding.go | head -20

# 6. 确认 stub/TODO 标记
grep -rn "stub\|TODO\|unimplemented\|Phase [0-9]" internal/config/ internal/engine/workspace.go internal/engine/onboarding.go internal/engine/seed.go | grep -v _test.go | head -20

# 7. 确认测试覆盖
find . -name "*_test.go" -path "*/config/*" -o -name "*_test.go" -path "*/engine/workspace*" -o -name "*_test.go" -path "*/engine/onboarding*" | xargs wc -l

# 8. 确认 cmd 入口调用
grep -n "CorpsDir\|ClaudeConfig\|ClaudeDiscover\|SeedCorp" cmd/corpit/commands.go
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时错误、路径混乱、或阻塞核心产出（如 Agent workspace 无法正确创建）。

### [x] P0-1: 公司文件夹隔离 — CorpsDir/CorpDir/AgentDir 路径体系 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/config/paths.go`（3.5K / ~100 行）
  - 关键函数：`CorpsDir()`、`CorpDir(corpName)`、`AgentDir(corpName, agentName)` — 已实现
  - 配置层：`internal/config/config.go`（4.7K）中 `StorageConfig.WorkspaceDir` 已替换为 `CorpsDir` 逻辑
- **影响**：没有此路径体系，多公司 Agent workspace 会互相冲突，所有 Agent 共享同一目录
- **目标**：
  1. 在 `paths.go` 新增 `CorpsDir()` 返回 `~/.corpit/corps/`
  2. 新增 `CorpDir(corpName)` 返回 `~/.corpit/corps/{corpName}/`
  3. 新增 `AgentDir(corpName, agentName)` 返回 `~/.corpit/corps/{corpName}/{agentName}/`
  4. 更新 `config.go` 移除旧的 `WorkspaceDir` 逻辑
- **验收标准**：
  - `go test ./internal/config/... -run TestPaths` 全部通过
  - `CorpsDir()` 返回 `${HomeDir}/.corpit/corps/`
  - `CorpDir("My Startup")` 返回 `${HomeDir}/.corpit/corps/My Startup/`
  - `AgentDir("My Startup", "Eve")` 返回 `${HomeDir}/.corpit/corps/My Startup/Eve/`

### [x] P0-2: Claude 配置自动发现 — DiscoverClaudeConfig ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/config/claude_discover.go`（1.4K）
  - 测试：`internal/config/claude_discover_test.go`（2.7K）
  - 已实现 `DiscoverClaudeConfig()` 函数，读取 `~/.claude/settings.json` 提取 `ANTHROPIC_API_KEY`、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_BASE_URL`
- **影响**：无此功能，用户需手动输入 Claude API Key，降低首次使用体验
- **发现逻辑**：
  ```go
  // DiscoverClaudeConfig 读取 ~/.claude/settings.json 的 env 字段
  // 返回 *ClaudeConfig（包含 APIKey 和 BaseURL）
  func DiscoverClaudeConfig() *ClaudeConfig
  ```
- **目标**：
  1. 新增 `internal/config/claude_discover.go`
  2. 定义 `ClaudeConfig` 结构体（APIKey, BaseURL）
  3. 实现 `DiscoverClaudeConfig()` 读取 `~/.claude/settings.json`
  4. 处理文件不存在、JSON 格式错误、字段缺失等边界情况
- **验收标准**：
  - `go test ./internal/config/... -run TestClaudeDiscover` 全部通过
  - 当 `~/.claude/settings.json` 存在且含有效 `ANTHROPIC_API_KEY` 时，返回非 nil 的 `*ClaudeConfig`
  - 当文件不存在或不含有效 Key 时，返回 nil（不报错）

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现（多公司隔离 + 零配置 AI 接入的某个环节断裂）。

### [x] P1-1: Init TUI 流程增强 — Claude 自动发现选项+InitResult ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/onboarding.go`（8.1K）
  - 测试：`internal/engine/onboarding_test.go`（9.7K）
  - 已实现 onboarding 流程，包含公司名输入、使命输入、Provider 选择
  - `cmd/corpit/commands.go`（16.7K）中 init 命令已传递 ClaudeConfig
- **影响**：无此增强，用户无法在 Init 时看到 "Claude (已检测到本地配置)" 选项，需手动配置
- **新流程设计**：

  ```
  stepChooseMode (快速/自定义)
      ↓ 选择"自定义"
  stepCorpName (输入公司名)
      ↓
  stepCorpMission (输入公司使命)
      ↓
  stepProvider (选择 AI Provider — 含 Claude 自动发现)
      ↓
  stepConfirm (确认创建)
      ↓
  stepDone
  ```

  Provider 选项中，若检测到 `~/.claude/settings.json`，显示：
  ```
  ▸ Claude (已检测到本地配置)    ← 自动发现
    Claude (手动配置)
    OpenAI
    Ollama (本地)
  ```

- **InitResult 增强**：
  ```go
  type InitResult struct {
      CorpName     string
      Mission      string
      Provider     string
      Quick        bool
      UseClaudeEnv bool                // 是否使用 ~/.claude 的配置
      ClaudeConfig *config.ClaudeConfig // 自动发现的配置
  }
  ```

- **涉及改动**：

  | 文件 | 改动 |
  |------|------|
  | `internal/engine/onboarding.go` | 更新 `InitResult`、Provider 选择步骤添加 Claude 发现项 |
  | `cmd/corpit/commands.go` | init 后传递 ClaudeConfig 到 seed |
  | `internal/engine/seed.go` | `SeedCorpFromWizard` 接收 provider 信息并写入 DB |

- **验收标准**：
  - `go test ./internal/engine/... -run TestOnboarding` 全部通过
  - 当 `~/.claude/settings.json` 含有效配置时，Provider 列表首项显示 "Claude (已检测到本地配置)"
  - 选择自动发现选项后，`InitResult.UseClaudeEnv == true` 且 `ClaudeConfig` 非 nil

### [x] P1-2: WorkspaceManager 改造 — corpName+agentName 目录结构 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/workspace.go`（5.6K）
  - 测试：`internal/engine/workspace_test.go`（4.9K）
  - `CreateWorkspace` 签名已改为 `(corpName, agentName, ...)`，路径使用 `corps/{corpName}/{agentName}/`
  - `internal/engine/engine.go`（37.3K）中 `NewEngine` 已使用 `CorpsDir()` 初始化 WorkspaceManager
- **影响**：无此改造，所有 Agent 共享扁平 workspace 目录，无法按公司隔离
- **签名变更**：
  ```go
  // NewWorkspaceManager 接收 corps 根目录
  func NewWorkspaceManager(corpsDir string) *WorkspaceManager

  // CreateWorkspace 基于公司名+Agent名创建
  func (wm *WorkspaceManager) CreateWorkspace(corpName, agentName, role, dept, providerName, model string, skills []string) (*AgentWorkspace, error)
  ```

- **涉及改动**：

  | 文件 | 改动 |
  |------|------|
  | `internal/engine/workspace.go` | `CreateWorkspace` 签名改为 `(corpName, agentName, ...)`，路径改为 `corps/{corpName}/{agentName}/` |
  | `internal/engine/engine.go` | `NewEngine` 使用 `CorpsDir()` 初始化 WorkspaceManager |
  | `internal/engine/seed.go` | 调用 `CreateWorkspace` 时传入公司名 |
  | `cmd/corpit/commands.go` | 确保 `CorpsDir()` 目录创建 |

- **验收标准**：
  - `go test ./internal/engine/... -run TestWorkspace` 全部通过
  - `CreateWorkspace("Corpit IT", "Alice Chen", ...)` 创建目录 `~/.corpit/corps/Corpit IT/Alice Chen/`
  - 目录下包含 `.agent.yaml`、`skills/`、`memory/`、`output/`、`inbox/`

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（配置未持久化、边界处理不足），影响日常使用体验。

### [x] P2-1: Provider 配置入库 — ClaudeConfig 写入 provider_configs ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/seed.go`（23.1K）
  - 测试：`internal/engine/seed_test.go`（13.7K）
  - 已实现 `seedITCorp` 根据 `ClaudeConfig` 写入 `provider_configs` 表
- **影响**：无此步骤，每次启动 Agent 都需重新发现配置，且无法在管理界面查看/编辑已配置的 Provider
- **目标**：
  1. 当用户选择 Claude 自动发现配置时，将 API Key 和 Base URL 写入 `provider_configs` 表
  2. 后续 Agent 运行时从 DB 读取 Provider 配置，无需再次发现
- **验收标准**：
  - `go test ./internal/engine/... -run TestSeed` 全部通过
  - Init 完成后 `provider_configs` 表中存在对应公司的 Claude Provider 记录
  - API Key 以加密形式存储

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（测试覆盖、文档等）。

### [x] P3-1: 单元测试补齐 — paths/claude_discover/workspace/onboarding ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - `internal/config/claude_discover_test.go`（2.7K）— Claude 配置发现、缺失/无效文件
  - `internal/config/paths_test.go`（3.4K）— `CorpsDir`、`CorpDir`、`AgentDir`
  - `internal/engine/workspace_test.go`（4.9K）— 新 workspace 路径验证
  - `internal/engine/onboarding_test.go`（9.7K）— 更新现有测试适配新流程
- **目标**：确保所有新增/改造的函数均有对应测试，覆盖正常路径和边界情况
- **验收标准**：
  - `go test ./internal/config/... ./internal/engine/... -v` 全部 PASS
  - 无 `// TODO` 或 `t.Skip()` 残留

### [x] P3-2: 设计文档更新 — docs/DESIGN.md ✅ FIXED (2026-04-02)

- **实际现状**：设计文档已更新，反映新的 corps 目录结构和 onboarding 流程
- **目标**：更新 `docs/DESIGN.md` 记录：
  1. 新的 `~/.corpit/corps/` 目录布局
  2. Claude 配置自动发现机制
  3. Init 流程的 Provider 选择步骤
  4. WorkspaceManager 签名变更
- **验收标准**：文档内容与代码实现一致，无过时引用

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 路径体系** | P0-1 | `CorpsDir`/`CorpDir`/`AgentDir` 函数正确返回路径，测试通过 |
| **M1: Claude 发现** | P0-2 | 自动检测 `~/.claude/settings.json` 并提取配置 |
| **M2: Init 流程** | P1-1, P1-2 | TUI 显示 Claude 自动发现选项，workspace 按公司/Agent 隔离创建 |
| **M3: 配置持久化** | P2-1 | Provider 配置写入 DB，后续可读取 |
| **M4: 质量保障** | P3-1, P3-2 | 全部测试通过，设计文档同步更新 |

---

## 附：关键文件索引

| 文件 | 说明 | 行数 | 状态 |
|------|------|-----:|------|
| `internal/config/paths.go` | CorpsDir/CorpDir/AgentDir 路径函数 | ~100 | ✅ 完整 |
| `internal/config/claude_discover.go` | Claude 配置自动发现 | ~40 | ✅ 完整 |
| `internal/config/config.go` | 全局配置，WorkspaceDir 已移除 | ~150 | ✅ 完整 |
| `internal/engine/workspace.go` | WorkspaceManager 改造 | ~170 | ✅ 完整 |
| `internal/engine/engine.go` | NewEngine 使用 CorpsDir | ~1100 | ✅ 完整 |
| `internal/engine/seed.go` | SeedCorp 传入公司名+ClaudeConfig | ~700 | ✅ 完整 |
| `internal/engine/onboarding.go` | Init TUI 流程增强 | ~250 | ✅ 完整 |
| `cmd/corpit/commands.go` | init 命令目录创建+ClaudeConfig 传递 | ~500 | ✅ 完整 |
| `internal/config/claude_discover_test.go` | Claude 发现测试 | ~80 | ✅ 完整 |
| `internal/config/paths_test.go` | 路径函数测试 | ~100 | ✅ 完整 |
| `internal/engine/workspace_test.go` | Workspace 测试 | ~150 | ✅ 完整 |
| `internal/engine/onboarding_test.go` | Onboarding 测试 | ~300 | ✅ 完整 |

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
- 必须说明**文件路径**和**行数/文件大小**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- 验收标准必须**可测量**（测试名、命令输出、目录结构），不写"功能正常"
