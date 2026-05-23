## 6. Agent Workspace 与技能系统

### 6.1 目录结构

每个 Corp 拥有统一的目录结构，Agent 配置存放在 `agents/` 下，共享沙箱工作目录为 `workspace/`：

```
~/.corpit/corps/{CorpName}/
├── corp.db
├── logs/
├── agents/                          # Agent 配置与资料目录
│   ├── Alice Chen/
│   │   ├── .agent.yaml              # Agent 个人配置 (只读，系统生成)
│   │   ├── skills/                  # 技能文件目录
│   │   │   ├── leadership.md        # 领导力技能提示词
│   │   │   ├── strategy.md          # 战略规划技能
│   │   │   └── delegation.md        # 任务委派技能
│   │   ├── memory/                  # 本地记忆缓存
│   │   │   └── memories.md          # Agent 记忆 Markdown（与 DB 同步）
│   │   ├── output/                  # 工作产出物
│   │   └── inbox/                   # 待处理文件
│   │
│   ├── Bob Wu/
│   │   ├── .agent.yaml
│   │   ├── skills/
│   │   │   ├── architecture.md
│   │   │   ├── code-review.md
│   │   │   └── golang.md
│   │   ├── memory/
│   │   ├── output/
│   │   └── inbox/
│   │
│   └── Charlie Li/
│       ├── .agent.yaml
│       ├── skills/
│       │   ├── golang.md
│       │   ├── database.md
│       │   └── testing.md
│       ├── memory/
│       ├── output/
│       └── inbox/
│
└── workspace/                       # Corp 共享沙箱工作目录
    ├── project-alpha/               # Agent 创建的工程目录
    │   ├── main.go
    │   └── ...
    └── analysis-report/             # Agent 创建的分析目录
        └── ...
```

### 6.2 技能文件格式

技能文件是 Markdown 文件，Agent 启动时自动加载到 system prompt：

```markdown
<!-- skills/golang.md -->
---
name: golang-expert
description: Go 语言开发专家技能
version: 1.0
---

# Go 语言专家

你精通 Go 语言开发，遵循以下原则：

## 代码风格
- 遵循 Effective Go 规范
- 使用 gofmt 格式化
- 错误处理不使用 panic，始终返回 error

## 架构偏好
- 标准库优先
- 接口设计遵循最小接口原则
- 使用 context 传递请求范围数据

## 测试
- 表驱动测试
- 使用 testify 断言
- 覆盖率 > 80%
```

### 6.3 Workspace Manager

```go
type WorkspaceManager struct {
    baseDir  string          // ~/.corpit/corps/
    db       *sql.DB
}

type AgentWorkspace struct {
    AgentID   string
    Path      string         // 绝对路径
    Skills    []SkillFile    // 已加载的技能
    Config    AgentLocalConfig
}

type SkillFile struct {
    Name        string
    Description string
    Version     string
    Content     string       // Markdown 内容（将注入 system prompt）
    FilePath    string
}

// 创建 Agent 时同步创建 Workspace
func (wm *WorkspaceManager) CreateWorkspace(agentID, name, role string) (*AgentWorkspace, error)

// 加载 Agent 的所有技能文件
func (wm *WorkspaceManager) LoadSkills(agentID string) ([]SkillFile, error)

// 获取 Agent 的 CWD (Claude SDK 的工作目录 = Corp workspace)
func (wm *WorkspaceManager) GetCWD(agentID string) string

// 获取 Corp 共享沙箱工作目录
func (wm *WorkspaceManager) GetCorpWorkspacePath(corpName string) string

// 确保 Corp workspace 目录存在
func (wm *WorkspaceManager) EnsureCorpWorkspace(corpName string) error
```

### 6.4 技能注入流程

```
Agent 启动
    │
    ├── 1. 读取 .agent.yaml
    ├── 2. 扫描 skills/ 目录
    ├── 3. 解析每个 .md 文件的 frontmatter
    ├── 4. 按依赖顺序加载
    ├── 5. 拼接到 system prompt 尾部
    │
    └── system prompt 最终结构:
         ┌──────────────────────────┐
         │ 基础角色定义              │  ← Corp Engine 生成
         │ (姓名、职位、性格...)     │
         ├──────────────────────────┤
         │ 组织上下文               │  ← Corp Engine 生成
         │ (同事、汇报关系...)      │
         ├──────────────────────────┤
         │ Skill: golang.md        │  ← Workspace 加载
         │ Skill: architecture.md  │
         │ Skill: code-review.md   │
         ├──────────────────────────┤
         │ External: api-design    │  ← 外部技能（Claude 等）
         │ External: testing       │
         ├──────────────────────────┤
         │ 行为准则                 │  ← 系统固定
         │ (权限约束、工具说明...)   │
         └──────────────────────────┘
```

### 6.5 外部技能扫描系统（External Skill Scanner）

详见 [PLAN_21_claude_skill_compat.md](PLAN_21_claude_skill_compat.md)

Corpit 支持从外部编程 CLI 工具（如 Claude Code）的技能目录中扫描并复用技能文件，避免重复编写专业领域知识。

#### 6.5.1 设计目标

- **兼容 Claude Code 技能格式**：直接读取 `~/.claude/skills/<name>/SKILL.md` 文件
- **可扩展多来源**：通过 `ExternalSkillSource` 枚举，未来可支持 Copilot、Cursor 等
- **Per-Agent 配置**：每个 Agent 可独立选择需要的外部技能子集
- **软链接安全**：完整支持 skill 目录和 SKILL.md 文件为软链接的情况

#### 6.5.2 Claude 技能文件格式

Claude Code 的技能存储在 `~/.claude/skills/` 目录下，每个技能是一个子目录，包含 `SKILL.md` 文件：

```
~/.claude/skills/
├── api-design/          # 可能是软链接
│   └── SKILL.md         # YAML frontmatter + Markdown
├── testing/
│   └── SKILL.md
└── python-dev -> /path/to/shared/skills/python-dev/  # 软链接目录
    └── SKILL.md
```

SKILL.md 文件格式：

```markdown
---
name: api-design
description: 专业的 API 设计技能
---

# API 设计指南

具体的技能内容...
```

#### 6.5.3 ExternalSkillScanner

```go
type ExternalSkillSource string

const (
    SkillSourceClaude ExternalSkillSource = "claude"
    // 未来扩展：
    // SkillSourceCopilot ExternalSkillSource = "copilot"
    // SkillSourceCursor  ExternalSkillSource = "cursor"
)

type ExternalSkill struct {
    Name        string              // 技能名（目录名或 frontmatter name）
    Description string              // 技能描述
    Source      ExternalSkillSource // 来源标识
    Content     string              // Markdown 正文内容
    FilePath    string              // SKILL.md 绝对路径
}

type ExternalSkillScanner struct {
    sources map[ExternalSkillSource]string // source → 扫描目录
}

func NewExternalSkillScanner(claudeDir string) *ExternalSkillScanner
func (s *ExternalSkillScanner) ScanAll() ([]ExternalSkill, error)
func (s *ExternalSkillScanner) ScanSource(src ExternalSkillSource) ([]ExternalSkill, error)
func (s *ExternalSkillScanner) GetSkillContent(name string, src ExternalSkillSource) (string, error)
func (s *ExternalSkillScanner) SetSource(src ExternalSkillSource, dir string)
```

#### 6.5.4 Agent 配置集成

外部技能通过 `AgentConfig.ExternalSkills` 字段按名称引用：

```yaml
agents:
  - name: Alice
    external_skills:
      - "claude:api-design"
      - "claude:testing"
```

Engine 的 `bootAgent()` 流程中，先加载 workspace 技能，再根据 `ExternalSkills` 列表从 scanner 获取对应内容，合并后一起传入 `PromptBuilder.WithSkills()`。

#### 6.5.5 API 端点

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/v1/settings/skills` | 列出已扫描的外部技能 |
| POST | `/api/v1/settings/skills/scan` | 触发扫描（可选自定义路径） |

前端系统设置面板提供扫描入口，Agent 设置面板提供技能多选列表。

---

