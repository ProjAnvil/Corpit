# Corpit TODO — 2026-04-08 — Integration Test Suite（集成测试套件）

> **背景**：Corpit 目前缺少集成测试，各子系统（config、storage、engine、workspace）之间的交互未被端到端验证。一旦修改 `HomeDir()` 或数据库 schema，可能导致运行时错误而无测试捕捉。本 TODO 旨在建立完整的集成测试框架，支持自定义 `CORPIT_HOME`、一次性测试数据注入和真实 Provider 回归测试。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。

```mermaid
kanban
  todo[待办]
    task_p0_1[P0-1: CORPIT_HOME 环境变量支持]
    task_p0_2[P0-2: 测试环境框架 TestEnv setup/teardown]
    task_p1_1[P1-1: 测试数据一次性注入 SeedTestData]
    task_p1_2[P1-2: Skill 回归测试]
    task_p1_3[P1-3: Memory 回归测试]
    task_p1_4[P1-4: Workspace 回归测试]
    task_p2_1[P2-1: Build Tag 策略与 CI 集成]
    task_p3_1[P3-1: 真实 Provider 回归测试]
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

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/config -name "*.go" | xargs grep -l "HomeDir\|CORPIT_HOME" | grep -v vendor

# 2. 确认集成测试目录是否存在
ls -la tests/integration/ 2>/dev/null || echo "tests/integration/ 不存在"

# 3. 确认现有测试覆盖
find internal/ -name "*_test.go" | xargs grep -c "func Test" 2>/dev/null | grep -v ":0$"

# 4. 确认 stub / TODO 标记
grep -rn "TODO\|FIXME\|stub\|panic(" internal/config/paths.go | head -20

# 5. 确认 storage 层接口
grep -rn "type DB struct\|func.*Open\|func.*Migrate" internal/storage/*.go | head -20

# 6. 确认 engine 层接口
grep -rn "type Engine struct\|func New\|func.*LoadSkill\|func.*Recall" internal/engine/*.go | head -20
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时错误、路径硬编码，或阻塞核心产出（集成测试框架无法初始化）。

### [ ] P0-1: CORPIT_HOME 环境变量支持

- **实际现状**（源码核实）：
  - 文件：`internal/config/paths.go`
  - 关键证据：`HomeDir()` 当前仅使用 `os.UserHomeDir()` + `appDirName`，无 `CORPIT_HOME` 环境变量覆盖
  - 影响：集成测试无法使用临时目录，所有路径硬编码到 `~/.corpit/`，测试数据污染用户环境
- **影响**：无法安全运行集成测试，任何路径相关的改动（如 schema migration）都无法被自动化验证
- **目标**：
  1. 修改 `HomeDir()` 优先读取 `CORPIT_HOME` 环境变量
  2. 未设置时回退 `~/.corpit/`
  3. 所有依赖路径函数（`CorpsDir`, `CorpDir`, `CorpDBPath` 等）自动继承

- **实现代码**：
  ```go
  func HomeDir() string {
      // 优先使用 CORPIT_HOME 环境变量
      if env := os.Getenv("CORPIT_HOME"); env != "" {
          return env
      }
      home, err := os.UserHomeDir()
      if err != nil {
          return appDirName
      }
      return filepath.Join(home, appDirName)
  }
  ```

- **验收标准**：
  - `go test ./internal/config/...` 通过
  - 设置 `CORPIT_HOME=/tmp/test-corpit` 后，`HomeDir()` 返回 `/tmp/test-corpit`
  - 不设置时，`HomeDir()` 返回 `~/.corpit/`

---

### [ ] P0-2: 测试环境框架 TestEnv setup/teardown

- **实际现状**（源码核实）：
  - 文件：`tests/integration/testenv.go` — 不存在，需要新建
  - 缺失：完整的测试环境管理（目录创建、数据库初始化、环境变量管理）
- **影响**：没有 TestEnv，所有后续测试（P1/P2/P3）都无法运行
- **目标**：
  1. 创建 `tests/integration/testenv.go`
  2. 实现 `TestEnv` 结构体和 `Setup()` / `Teardown()` 方法
  3. 实现 `TestMain` 统一初始化

- **TestEnv 结构体**：
  ```go
  type TestEnv struct {
      RootDir    string            // CORPIT_HOME 指向的目录
      GlobalDB   *storage.DB       // 全局数据库
      CorpDB     *storage.DB       // Corp 数据库
      Engine     *engine.Engine    // 引擎实例
      CorpID     string            // 测试 Corp ID
      AgentIDs   map[string]string // name → ID 映射
  }
  ```

- **Setup 流程**：
  1. 创建 `tests/integration/testdata/` 目录
  2. 设置 `CORPIT_HOME` 环境变量
  3. 创建目录结构（corps/、agents/、workspace/、logs/）
  4. 创建 SQLite 数据库（global + corp）并执行 migration
  5. 注入测试数据（详见 P1-1）
  6. 创建 Engine 实例
  7. 返回 TestEnv

- **Teardown 流程**：
  1. 关闭数据库连接
  2. 恢复 `CORPIT_HOME` 环境变量
  3. 可选：清理测试数据目录

- **验收标准**：
  - `go test -tags=integration ./tests/integration/ -run TestEnvSetup` 通过
  - Setup 后 `CORPIT_HOME` 指向临时目录
  - Teardown 后 `CORPIT_HOME` 恢复原值

---

## P1 — 核心功能验证

> P1 = 核心子系统（Skill、Memory、Workspace）的端到端测试缺失，无法验证真实使用场景。

### [ ] P1-1: 测试数据一次性注入 SeedTestData

- **实际现状**（源码核实）：
  - 文件：`tests/integration/testdata.go` — 不存在，需要新建
  - 缺失：测试公司、Agent、Skill 文件、Memory 记录的批量注入
- **目标**：
  1. 创建 `tests/integration/testdata.go`
  2. 实现 `SeedTestData(env *TestEnv)` 函数
  3. 定义完整测试数据（Corp、Agent、Skill、Memory）

- **测试公司定义**：

  | 实体 | 值 |
  |---|---|
  | **Corp** | Name: `"IntegrationTestCorp"`, Mission: `"验证 Corpit 系统集成能力的测试公司"` |
  | **Department** | Name: `"Engineering"`, Description: `"工程部"` |
  | **Provider** | Name: `"claude"`, Type: `"claude"`, Enabled: true |

- **测试 Agent 定义**：

  | Agent | Role | Level | Provider | Skills | Memories |
  |---|---|---|---|---|---|
  | Alice | Senior Engineer | IC | claude | code_review, testing | 3 条高重要性记忆 |
  | Bob | Junior Engineer | IC | claude | testing | 2 条中重要性记忆 |

- **测试 Skill 文件**：

  **`code_review.md`**：
  ```markdown
  ---
  name: code_review
  description: 代码审查技能，专注于代码质量和最佳实践
  version: "1.0"
  depends: []
  ---

  # Code Review Skill

  你是一位经验丰富的代码审查员。在审查代码时，请关注：
  - 代码可读性和命名规范
  - 错误处理是否完善
  - 性能和安全隐患
  - 测试覆盖率
  ```

  **`testing.md`** (depends on code_review)：
  ```markdown
  ---
  name: testing
  description: 软件测试技能，涵盖单元测试和集成测试
  version: "1.0"
  depends: [code_review]
  ---

  # Testing Skill

  你是一位测试工程师。编写测试时，请遵循：
  - 每个测试只验证一个行为
  - 使用有意义的测试名称
  - 确保测试可独立运行
  - 覆盖正常路径和边界情况
  ```

- **测试 Memory 数据**：

  | Agent | Category | Content | Importance | Tags |
  |---|---|---|---|---|
  | Alice | technical | "Go 项目中推荐使用 table-driven tests" | 0.9 | [go, testing] |
  | Alice | preference | "偏好使用 zerolog 作为日志库" | 0.7 | [logging, preference] |
  | Alice | experience | "处理过 SQLite WAL 模式下的并发写入问题" | 0.8 | [sqlite, concurrency] |
  | Bob | technical | "学习了 Go 的 context 包用法" | 0.6 | [go, context] |
  | Bob | experience | "第一次参与代码审查" | 0.5 | [review, learning] |

- **注入流程**：
  1. 创建 Corp 记录 → 获取 CorpID
  2. 创建 Department 记录
  3. 创建 Provider Config 记录
  4. 为每个 Agent：
     - 创建 Agent 记录（DB）
     - 创建 Workspace 目录结构
     - 写入 Skill 文件到 `{workspace}/skills/`
     - 写入 Memory 记录（DB）
  5. 创建共享 Workspace 目录

- **验收标准**：
  - `SeedTestData()` 执行后，数据库中有 1 Corp、1 Department、1 Provider、2 Agent、5 Memory 记录
  - 磁盘上有 2 个 Agent workspace 目录，各含对应的 `.agent.yaml` 和 skill 文件

---

### [ ] P1-2: Skill 回归测试

- **实际现状**（源码核实）：
  - 文件：`tests/integration/skill_test.go` — 不存在，需要新建
  - 缺失：Skill 加载、依赖排序、内容完整性、system prompt 注入的端到端验证
- **目标**：

  | 测试用例 | 验证内容 |
  |---|---|
  | `TestLoadSkills_ParsesCorrectly` | 从磁盘加载 skill 文件，验证 YAML 解析正确 |
  | `TestLoadSkills_DependencyOrder` | 验证 skill 按拓扑排序返回（code_review 在 testing 之前） |
  | `TestLoadSkills_EmptySkillsDir` | 空 skills 目录返回 nil |
  | `TestLoadSkills_ContentIntact` | 验证 markdown 内容完整保留 |
  | `TestSkillInjection_IntoSystemPrompt` | 使用 PromptBuilder 验证 skill 注入 system prompt |

- **验收标准**：
  - `go test -tags=integration ./tests/integration/ -run TestLoadSkills` 全部通过
  - `go test -tags=integration ./tests/integration/ -run TestSkillInjection` 通过

---

### [ ] P1-3: Memory 回归测试

- **实际现状**（源码核实）：
  - 文件：`tests/integration/memory_test.go` — 不存在，需要新建
  - 缺失：Memory 存取、搜索、反射、同步的端到端验证
- **目标**：

  | 测试用例 | 验证内容 |
  |---|---|
  | `TestMemory_Store` | 存储记忆，验证持久化 |
  | `TestMemory_SearchByKeyword` | 关键词搜索返回匹配结果 |
  | `TestMemory_SearchHierarchical` | 分层搜索（agent → corp）合并去重 |
  | `TestMemory_Reflect` | 反射总结功能 |
  | `TestMemory_SyncToFile` | 同步到文件系统验证 |
  | `TestMemory_ListByOwner` | 按 owner 列出记忆 |
  | `TestMemory_Delete` | 删除记忆验证 |

- **验收标准**：
  - `go test -tags=integration ./tests/integration/ -run TestMemory` 全部通过
  - 搜索结果包含注入的 5 条记忆中的匹配项

---

### [ ] P1-4: Workspace 回归测试

- **实际现状**（源码核实）：
  - 文件：`tests/integration/workspace_test.go` — 不存在，需要新建
  - 缺失：Workspace 目录结构、Agent 配置、多 Agent 隔离的端到端验证
- **目标**：

  | 测试用例 | 验证内容 |
  |---|---|
  | `TestWorkspace_CreateStructure` | 验证目录结构（skills/, memory/, output/, inbox/） |
  | `TestWorkspace_AgentYAML` | 验证 .agent.yaml 内容正确 |
  | `TestWorkspace_GetCorpWorkspacePath` | 验证共享 workspace 路径 |
  | `TestWorkspace_MultipleAgents` | 多 agent workspace 互不干扰 |
  | `TestWorkspace_SkillRoundTrip` | 写入 skill → 加载 → 验证一致性 |

- **验收标准**：
  - `go test -tags=integration ./tests/integration/ -run TestWorkspace` 全部通过
  - Alice 和 Bob 的 workspace 目录结构完整且互不干扰

---

## P2 — 完整性与体验

> P2 = Build Tag 策略和 `.gitignore` 配置，影响日常开发体验和 CI 流程。

### [ ] P2-1: Build Tag 策略与 CI 集成

- **实际现状**（源码核实）：
  - 缺失：集成测试缺少 build tag 隔离，`go test ./...` 可能误触发集成测试
  - 缺失：`tests/integration/testdata/` 未加入 `.gitignore`
- **目标**：
  1. 所有集成测试文件添加 `//go:build integration` build tag
  2. `.gitignore` 新增 `tests/integration/testdata/`
  3. 文档化运行命令

- **Build Tag**：
  ```go
  //go:build integration

  package integration
  ```

- **运行方式**：
  - 普通测试: `go test ./...`（不含集成测试）
  - 集成测试: `go test -tags=integration ./tests/integration/`
  - 含 Provider 测试: `CORPIT_INTEGRATION_PROVIDER=1 go test -tags=integration ./tests/integration/ -v`

- **验收标准**：
  - `go test ./...` 不运行 `tests/integration/` 下的任何测试
  - `go test -tags=integration ./tests/integration/` 正常运行
  - `tests/integration/testdata/` 不被 git 跟踪

---

## P3 — 长期生态与优化

> P3 = 真实 Provider 回归测试，依赖外部 Claude Code CLI，CI 环境需额外配置。

### [ ] P3-1: 真实 Provider 回归测试

- **实际现状**（源码核实）：完全未实现，需要 P0-P1 全部完成后才能开始
- **目标**：
  1. 在 `skill_test.go` 中添加 `TestSkillWithRealProvider` — 需检查 `CORPIT_INTEGRATION_PROVIDER=1`
  2. 在 `memory_test.go` 中添加 `TestMemoryWithRealProvider` — 使用真实 provider 的 recall/reflect
  3. CI 环境配置文档

- **前置条件**：
  - P0-1、P0-2、P1-1、P1-2、P1-3 全部完成
  - Claude Code CLI 可用
  - 环境变量 `CORPIT_INTEGRATION_PROVIDER=1` 已设置

- **验收标准**：
  - `CORPIT_INTEGRATION_PROVIDER=1 go test -tags=integration ./tests/integration/ -v` 全部通过
  - 真实 Provider 调用有超时保护（避免 CI 卡死）

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 测试框架可用** | P0-1, P0-2 | `TestEnv` 可 setup/teardown，`CORPIT_HOME` 可覆盖 |
| **M1: 核心测试覆盖** | P1-1, P1-2, P1-3, P1-4 | Skill/Memory/Workspace 回归测试全部通过 |
| **M2: 开发体验完善** | P2-1 | `go test ./...` 不触发集成测试，testdata 不被 git 跟踪 |
| **M3: 端到端验证** | P3-1 | 真实 Provider 回归测试在 CI 中通过 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/config/paths.go` | `HomeDir()` 路径计算，需新增 `CORPIT_HOME` 支持 | ⚠️ 需修改 |
| `.gitignore` | 需新增 `tests/integration/testdata/` | ⚠️ 需修改 |
| `tests/integration/testenv.go` | 测试环境管理（setup / teardown） | ❌ 新建 |
| `tests/integration/testdata.go` | 测试数据定义与注入 | ❌ 新建 |
| `tests/integration/main_test.go` | TestMain，统一初始化 | ❌ 新建 |
| `tests/integration/skill_test.go` | Skill 回归测试 | ❌ 新建 |
| `tests/integration/memory_test.go` | Memory 回归测试 | ❌ 新建 |
| `tests/integration/workspace_test.go` | Workspace 回归测试 | ❌ 新建 |

---

## 附：风险与注意事项

1. **环境变量污染**：TestMain 中 save/restore `CORPIT_HOME`，确保测试间不互相影响
2. **文件系统清理**：使用 `t.Cleanup` 确保测试后清理
3. **Provider 依赖**：真实 provider 测试依赖 Claude Code CLI，CI 环境需配置
4. **并发安全**：集成测试串行运行（不使用 `t.Parallel()`），避免数据库冲突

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
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
