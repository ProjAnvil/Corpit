# Corpit TODO — 2026-04-06 — Claude Skill Compat（Claude 技能兼容）

> **如何使用本模板**
> 1. 按 Corpit 项目规范填写"背景"和每条 TODO 条目。
> 2. **写之前先扫描源码**（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 3. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
    task_p2_1[P2-1: 前端 SettingsDialog 扫描路径可配置化]
    task_p3_1[P3-1: 支持多来源技能发现（Copilot/Cursor）]
    task_p3_2[P3-2: 技能热更新与缓存失效机制]
  inprogress[进行中]
  verify[待验证]
  done[已完成]
    task_p0_1[P0-1: 后端技能扫描与 YAML frontmatter 解析]
    task_p1_1[P1-1: API 端点与 Agent 配置集成]
    task_p1_2[P1-2: bootAgent 加载外部技能注入 system prompt]
    task_p1_3[P1-3: 前端 Agent 设置技能勾选 UI]
    task_p2_2[P2-2: 单元测试覆盖全部边界场景]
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

Corpit 需要加载和使用 Claude Code 的 skill 文件（`~/.claude/skills/` 中的 `SKILL.md`），让用户在 Corpit Agent 中复用已有的 Claude Code 技能。触发因素：用户在 Corpit 中配置 Agent 时，希望直接引用 `~/.claude/skills/` 下已有的技能，避免重复维护。

**核心需求**：
1. 后端扫描 Claude skill 目录（含软链接），解析 `SKILL.md` 提取 name/description/content
2. 系统设置 API 触发扫描、配置 skill 目录路径
3. Agent 个人设置支持多选已扫描的 Claude skill
4. bootAgent 阶段将选中的 Claude skill 加载为 SkillContent 注入 system prompt
5. 前端系统设置加入 skill 目录扫描，Agent 设置加入 skill 勾选

**Claude Skill 目录结构**：

```
~/.claude/skills/
├── api-design/             # 普通目录
│   ├── SKILL.md -> 软链接   # SKILL.md 可能是软链接
│   └── references -> 软链接
├── find-skills -> ../../.agents/skills/find-skills  # 整个目录是软链接
│   └── SKILL.md
└── ...
```

**SKILL.md 格式**：

```markdown
---
name: skill-name
description: 技能描述
---

# Skill Title

Skill 正文内容（注入到 agent system prompt）...
```

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标文件是否存在
find internal/config -name "skill_scanner*.go" -o -name "claude_discover*.go"
find internal/api -name "*.go" | xargs grep -l "ExternalSkill\|skill_scanner" 2>/dev/null
find internal/engine -name "*.go" | xargs grep -l "ExternalSkill\|bootAgent" 2>/dev/null

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/config/skill_scanner.go internal/config/skill_scanner_test.go
wc -l internal/api/handlers/handlers.go internal/engine/engine.go

# 3. 确认 stub 标记
grep -n "stub\|TODO\|FIXME\|unimplemented\|todo!" internal/config/skill_scanner.go internal/engine/engine.go

# 4. 确认测试覆盖
grep -rn "func Test" internal/config/skill_scanner_test.go | wc -l

# 5. 确认前端集成
grep -n "external_skills\|ExternalSkill\|listExternalSkills" web/src/components/AgentSettingsPanel.vue
grep -n "skillsScanning\|scanExternalSkills\|SettingsDialog" web/src/components/SettingsDialog.vue

# 6. 确认 API 路由
grep -n "settings/skills" internal/api/server.go
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时错误、panic、安全问题，或阻塞核心产出。

### [x] P0-1: 后端技能扫描与 YAML frontmatter 解析 ✅ FIXED (2026-04-06)

- **实际现状**（源码核实）：
  - 文件：`internal/config/skill_scanner.go`（212 行）——完整实现
  - 文件：`internal/config/claude_discover.go`（59 行）——Claude 目录自动发现
  - 文件：`internal/config/claude_discover_test.go`（90 行）
  - 关键类型：`ExternalSkillSource`（string）、`ExternalSkill`（Name/Description/Source/Content/FilePath）、`ExternalSkillScanner`（sources map）
  - 核心方法：`ScanAll()`、`ScanSource()`、`GetSkillContent()`、`scanDir()`、`parseExternalSkillFile()`
  - 软链接支持：`os.Readlink` + `filepath.EvalSymlinks` 完整处理目录和文件均为软链接的情况
  - stub 标记：无
- **影响**：无阻塞，功能已完整实现
- **目标**：
  1. 扫描指定目录（默认 `~/.claude/skills/`）
  2. 支持目录和文件都是软链接
  3. 解析 YAML frontmatter 提取 name/description，content 为 frontmatter 之后的正文
- **验收标准**：`go test ./internal/config/...` 全部通过，覆盖正常目录、软链接目录、软链接文件、空目录、无 frontmatter 等场景

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现（"复用外部技能"的某个环节断裂）。

### [x] P1-1: API 端点与 Agent 配置集成 ✅ FIXED (2026-04-06)

- **实际现状**（源码核实）：
  - 路由：`internal/api/server.go` 第 132-133 行
    - `GET /api/v1/settings/skills` → `h.ListExternalSkills`
    - `POST /api/v1/settings/skills/scan` → `h.ScanExternalSkills`
  - Handler：`internal/api/handlers/handlers.go`（1316 行）
    - `ScanExternalSkills`（第 1242 行）——触发扫描，可选 `{ "path": "~/.claude/skills" }`
    - `ListExternalSkills`（第 1273 行）——返回已扫描的外部技能列表
  - Agent 配置：`internal/config/config.go` 第 77 行
    - `ExternalSkills []string` 字段（`json:"external_skills"`、`yaml:"external_skills"`）
  - 前端 API：`web/src/api/client.ts`
    - `listExternalSkills()` → `GET /settings/skills`
    - `scanExternalSkills(path)` → `POST /settings/skills/scan`
  - 类型定义：`web/src/types/index.ts`
    - `ExternalSkill` interface、`AgentSettings.external_skills: string[]`
  - stub 标记：无
- **目标**：
  1. API 端点暴露扫描和列表能力
  2. Agent 配置支持 `external_skills` 字段
  3. 前端 API client 和类型定义完备
- **验收标准**：`curl localhost:8080/api/v1/settings/skills/scan -X POST` 返回扫描结果，Agent 设置中可读写 `external_skills`

### [x] P1-2: bootAgent 加载外部技能注入 system prompt ✅ FIXED (2026-04-06)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine.go`（1175 行）
  - `Engine` struct 包含 `ExternalSkillScanner *config.ExternalSkillScanner`（第 112-113 行）
  - `bootAgent()` 方法（第 347 行）中：
    - 第 404 行：`if len(agentCfg.ExternalSkills) > 0 && e.ExternalSkillScanner != nil {`
    - 第 405-406 行：遍历 `agentCfg.ExternalSkills`，调用 `GetSkillContent(skillName, config.SourceClaude)`
    - 第 413 行：`builder.WithSkills(sc)` 将外部技能内容注入 system prompt
  - stub 标记：无
- **目标**：
  1. bootAgent 阶段读取 agent 配置的 `external_skills`
  2. 通过 `ExternalSkillScanner.GetSkillContent()` 获取内容
  3. 合并到 `PromptBuilder.WithSkills()` 注入 system prompt
- **验收标准**：Agent 启动后 system prompt 中包含选中外部技能的完整内容

### [x] P1-3: 前端 Agent 设置技能勾选 UI ✅ FIXED (2026-04-06)

- **实际现状**（源码核实）：
  - `web/src/components/AgentSettingsPanel.vue`（484 行）：
    - `availableExternalSkills` ref（第 45 行）——从 `listExternalSkills()` 加载
    - `selectedExternalSkills` ref（第 46 行）——从 agent 设置的 `external_skills` 初始化
    - `toggleExternalSkill(name)` 方法（第 87 行）——勾选/取消勾选
    - 保存时写入 `external_skills: selectedExternalSkills.value`（第 132 行）
    - 模板：checkbox 列表展示可用外部技能（第 385-406 行）
  - stub 标记：无
- **目标**：
  1. Agent 设置面板显示可用外部技能列表（checkbox 多选）
  2. 勾选后保存到 agent 的 `external_skills` 配置
- **验收标准**：打开 Agent 设置，勾选外部技能，保存后配置持久化；重启 Agent 时技能被加载

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（配置灵活性不足、边界测试需要补充），影响日常开发体验。

### [x] P2-2: 单元测试覆盖全部边界场景 ✅ FIXED (2026-04-06)

- **实际现状**（源码核实）：
  - 文件：`internal/config/skill_scanner_test.go`（471 行，16 个测试函数）
  - 测试列表：
    1. `TestScanDir_NormalSkills` ——正常目录扫描
    2. `TestScanDir_SymlinkDirectory` ——软链接目录
    3. `TestScanDir_SymlinkSKILLFile` ——软链接 SKILL.md 文件
    4. `TestScanDir_NestedSymlinks` ——嵌套软链接
    5. `TestScanDir_EmptyDirectory` ——空目录
    6. `TestScanDir_NonexistentDirectory` ——不存在目录
    7. `TestScanDir_NoFrontmatter` ——无 frontmatter 的 SKILL.md
    8. `TestScanDir_SkipHiddenEntries` ——跳过隐藏目录
    9. `TestScanDir_SkipNonDirectories` ——跳过非目录文件
    10. `TestScanDir_BrokenSymlink` ——损坏软链接
    11. `TestScanDir_DirectoryWithoutSKILLMD` ——无 SKILL.md 的目录
    12. `TestGetSkillContent` ——获取技能内容
    13. `TestGetSkillContent_NotFound` ——技能不存在
    14. `TestSetSource` ——动态设置来源
    15. `TestScanSource_Unconfigured` ——未配置来源
    16. `TestScanDir_SimulatesRealClaudeLayout` ——模拟真实 Claude 目录布局
  - stub 标记：无
- **目标**：覆盖所有边界场景（软链接、空目录、无 frontmatter、嵌套链接等）
- **验收标准**：`go test ./internal/config/... -v` 全部 16 个测试通过

### [ ] P2-1: 前端 SettingsDialog 扫描路径可配置化

- **实际现状**（源码核实）：
  - 已实现：`web/src/components/SettingsDialog.vue`（202 行）
    - 第 19-23 行：`externalSkills`、`skillsLoading`、`skillsScanning`、`skillsError` 状态管理
    - 第 136 行：`<h4>` 标题 "外部技能"区域
    - 第 141 行：描述文字 "扫描 Claude Code 等工具的 skill 文件夹，发现可用技能"
    - 第 148 行：input placeholder `~/.claude/skills（留空使用默认路径）`
    - 第 155 行：刷新按钮触发扫描
  - 缺失：当前路径配置仅为前端 input，未持久化到后端配置；每次刷新页面需重新输入路径
- **目标**：
  1. 后端配置文件持久化 skill 目录路径（`skill_scan_path` 字段）
  2. 前端从后端加载已保存的路径
  3. 扫描按钮自动使用已保存路径
- **验收标准**：设置自定义 skill 目录路径后，刷新页面路径保持；使用自定义路径扫描成功

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（多来源支持、热更新、缓存机制等）。

### [ ] P3-1: 支持多来源技能发现（Copilot/Cursor）

- **实际现状**（源码核实）：
  - `internal/config/skill_scanner.go` 已预留 `ExternalSkillSource` 类型和 `sources map[ExternalSkillSource]string`
  - 当前仅注册 `SourceClaude`
  - `SetSource()` 方法已支持动态添加来源
- **目标**：
  1. 新增 `SourceCopilot`、`SourceCursor` 等来源常量
  2. 实现对应目录发现逻辑（如 GitHub Copilot 的 `.github/copilot/skills/`）
  3. 前端区分显示不同来源的技能
- **验收标准**：配置 Copilot skill 目录后，扫描结果包含 Copilot 来源的技能

### [ ] P3-2: 技能热更新与缓存失效机制

- **实际现状**（源码核实）：不存在
  - 当前每次 `ScanAll()` 都重新读取磁盘，无缓存
  - `GetSkillContent()` 每次都重新解析 SKILL.md
- **目标**：
  1. 添加内存缓存（基于文件 mtime 判断失效）
  2. 支持 fsnotify 监听 skill 目录变更，自动刷新缓存
  3. Agent 运行期间技能更新无需重启 Agent
- **验收标准**：连续两次 `ScanAll()` 第二次命中缓存（耗时 < 1ms）；目录文件变更后自动刷新

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 核心能力** | P0-1 | `go test ./internal/config/...` 全部通过 |
| **M1: 端到端集成** | P1-1, P1-2, P1-3 | API 端点可用 + Agent 启动时加载选中技能 + 前端可勾选 |
| **M2: 体验完善** | P2-1, P2-2 | 测试覆盖 16 个边界场景 + 扫描路径可持久化 |
| **M3: 生态扩展** | P3-1, P3-2 | 多来源技能 + 缓存热更新 |

---

## 附：关键文件索引

| 文件 | 说明 | 行数 | 状态 |
|------|------|-----:|------|
| `internal/config/skill_scanner.go` | 核心扫描器：目录遍历、软链接解析、frontmatter 解析 | 212 | ✅ 完整 |
| `internal/config/skill_scanner_test.go` | 16 个测试函数覆盖全部边界 | 471 | ✅ 完整 |
| `internal/config/claude_discover.go` | Claude 目录自动发现（`~/.claude/skills/`） | 59 | ✅ 完整 |
| `internal/config/claude_discover_test.go` | Claude 目录发现测试 | 90 | ✅ 完整 |
| `internal/config/config.go` | Agent 配置含 `ExternalSkills []string` | - | ✅ 完整 |
| `internal/api/server.go` | 路由：GET/POST `/settings/skills` | - | ✅ 完整 |
| `internal/api/handlers/handlers.go` | `ScanExternalSkills` + `ListExternalSkills` handlers | 1316 | ✅ 完整 |
| `internal/engine/engine.go` | bootAgent 加载外部技能并注入 prompt | 1175 | ✅ 完整 |
| `web/src/types/index.ts` | `ExternalSkill` interface + `AgentSettings.external_skills` | 236 | ✅ 完整 |
| `web/src/api/client.ts` | `listExternalSkills` + `scanExternalSkills` API | 423 | ✅ 完整 |
| `web/src/components/SettingsDialog.vue` | 系统设置中的技能扫描区域 | 202 | ⚠️ 路径未持久化 |
| `web/src/components/AgentSettingsPanel.vue` | Agent 设置中的外部技能多选 | 484 | ✅ 完整 |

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
- stub 标记需明确引用
- 验收标准必须**可测量**（测试名、命令输出、API 响应），不写"功能正常"
