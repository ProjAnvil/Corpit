# DSN_24 — Skill 系统注册化与注入管控

> **编号**：24 ｜ **对应 TODO**：TODO_20260625 P1-1 ｜ **状态**：待 Lead 审计
> **日期**：2026-06-25 ｜ **作者**：corpit-designer
> **关联**：[DSN_6 技能系统](DSN_6_agent_workspace.md)、[DSN_7 权限系统](DSN_7_permission_system.md)、[DSN_10 数据模型](DSN_10_data_model.md)

---

## 1. 背景

Corpit 的 Skill（技能）目前是**纯 prompt 文本注入**，从 workspace 目录与外部扫描器（如 `~/.claude/skills/`）加载后，**未经任何校验**直接拼入 agent 的 system prompt（见 `internal/agent/prompt.go:152` `buildSkillsLayer`）。

这意味着任何能写入 skill 文件路径的内容——尤其是 `SourceClaude` 外部扫描来源（`internal/config/skill_scanner.go:70` `ScanAll`）——都可以在无注册、无权限映射、无大小限制、无内容审计的情况下注入任意 agent 的 system prompt。这是一个 **prompt 注入面**：恶意或被污染的 skill 文件可携带越权指令（`rm -rf`、`curl|sh`、绕过权限约束的 prompt），随 agent 启动一并生效。

本 DSN 把 Skill 从「文件系统直接注入」升级为「注册表驱动 + 注入前校验 + 审计可追溯」的受控模型。

---

## 2. 目标（SMART）

| # | 目标 | 可测量标准 |
|---|------|-----------|
| G1 | **注册表**：DB 记录每个 agent 可用 skill（`agentID → skillIDs`），支持按 `OrgLevel` 默认分配 | `skills` + `agent_skills` + `skill_role_defaults` 三表存在；`SkillRegistryRepo` 提供 CRUD |
| G2 | **注入前校验**：skill 必须在注册表且 agent 有权方可注入；未注册 skill **不注入** | `bootAgent` 中存在过滤层；测试断言未注册 skill 不出现在 prompt |
| G3 | **内容安全**：skill 内容大小上限 + 可疑指令基础检测 | 单 skill 超 `MAX_SKILL_BYTES` 被拒并审计；命中可疑模式被拒并审计 |
| G4 | **审计**：记录哪个 skill 注入了哪个 agent（注入成功 / 被拒均记录） | `audit_logs` 出现 `skill.injected` / `skill.rejected` action，可按 agent 检索 |
| G5 | **向后兼容**：现有 workspace/外部 skill 不 break | 升级后现有 agent 启动行为不变（首次启动自动登记入注册表） |

---

## 3. 现状（源码证据）

| 关注点 | 文件:行 | 行为 | 缺陷 |
|--------|--------|------|------|
| Skill 内容读取（外部） | `internal/config/skill_scanner.go:93` `GetSkillContent` | 重扫来源目录，按 name 匹配返回全文 | 无大小限制、无内容校验 |
| 外部扫描 | `skill_scanner.go:70` `ScanAll` | 扫描 `~/.claude/skills/`，解析 YAML frontmatter | 来源不受控；symlink 已 resolve |
| Skill 加载（workspace） | `internal/engine/workspace.go:87` `LoadSkills` | 读 `agents/<name>/skills/*.md`，拓扑排序 | 无校验、无注册 |
| **注入汇聚点** | `internal/engine/engine.go:415-436` | workspace skill + `ExternalSkills` 列表合并 → `builder.WithSkills` | **无过滤层、无注册表查询** |
| Prompt 拼接 | `internal/agent/prompt.go:152` `buildSkillsLayer` | `## Skill: %s\n\n%s` 直接拼接 | 注入文本即 prompt |
| 配置入口 | `internal/config/config.go:77` `ExternalSkills []string` | per-agent 引用 `claude:api-design` 等 | 名称列表，无授权概念 |
| 数据模型 | `internal/storage/migrations.go` | `skills` 仅是 `role_templates.skills TEXT`（JSON 数组字符串） | **无 skill 主表、无 agent_skills 映射表、无来源审计** |

**关键结论**：当前 skill 注入是「文件存在 = 注入」，零管控。

---

## 4. 方案设计

### 4.1 总体架构

```
┌─────────────────────────────────────────────────────────────┐
│                     bootAgent (engine.go)                     │
│                                                               │
│  workspace skills (LoadSkills)  ┐                             │
│  external skills (GetSkillContent) ─► Candidate Skills ──►   │
│                                       (name + source)         │
│                                                               │
│            ┌──────────────────────────────────┐              │
│            │   SkillInjector (新模块)          │ ◄── 新增      │
│            │   1. 注册表授权过滤 (SkillRegistry)│              │
│            │   2. 大小限制 (MAX_SKILL_BYTES)    │              │
│            │   3. 可疑指令检测 (sanitize)       │              │
│            │   4. 审计 (AuditLogger)            │              │
│            └────────────┬─────────────────────┘              │
│                         ▼                                     │
│              []agent.SkillContent (已通过)                     │
│                         ▼                                     │
│               builder.WithSkills(...)                         │
└─────────────────────────────────────────────────────────────┘
```

### 4.2 核心抽象

注入管控集中在新的 `SkillInjector`（位于 `internal/engine/skill_registry.go`），engine 持有其引用。职责单一：**输入候选 skill + agentID，输出已授权且安全的 `[]SkillContent`，副作用是写审计**。

```go
// internal/engine/skill_registry.go

// SkillSource 标识 skill 来源，与 config.ExternalSkillSource 对齐。
type SkillSource string

const (
    SkillSourceWorkspace SkillSource = "workspace" // agent workspace skills/
    SkillSourceClaude    SkillSource = "claude"    // ~/.claude/skills (外部扫描)
    // 未来扩展: copilot / cursor
)

// SkillCandidate 是注入前的候选 skill（来自文件加载，尚未授权校验）。
type SkillCandidate struct {
    Name    string
    Source  SkillSource
    Content string
}

// SkillRegistry 封装授权查询，依赖 SkillRegistryRepo。
type SkillRegistry struct {
    repo   *repository.SkillRegistryRepo
    audit  *AuditLogger
    logger *slog.Logger
}

// AuthorizeAndFilter 对候选 skill 逐一执行：注册表授权 → 大小限制 → 可疑检测。
// 返回通过的 skill 内容；每个拒绝/通过均写审计。
func (r *SkillRegistry) AuthorizeAndFilter(
    ctx context.Context,
    agentID string,
    level agent.OrgLevel,
    candidates []SkillCandidate,
) ([]agent.SkillContent, error)
```

### 4.3 注入前校验管线（AuthorizeAndFilter 内部）

对每个 candidate，按顺序短路：

1. **授权检查**：`repo.IsGranted(ctx, agentID, name, source)` 或「该 `OrgLevel` 对该 skill 有默认授权」。未授权 → reject（`reason: not_authorized`）。
2. **大小限制**：`len(content) > MaxSkillBytes` → reject（`reason: oversize`）。
3. **可疑指令检测**：`sanitizeSkill(content)` 命中黑名单 → reject（`reason: suspicious_pattern`）。
4. 全通过 → append 到结果，审计 `skill.injected`。

> **决策（Q4）**：可疑检测 MVP 采用**正则黑名单**（轻量、确定性、可测试）。不做语义级 LLM 检测——成本/延迟/可解释性均不利，且本系统已有多层防护（sandbox、permission、disabled-builtin）。详见 §6。

---

## 5. 数据模型（DDL）

新增两张表 + 一张默认映射表，归属 **corp DB**（skill 授权是 per-corp 数据）。迁移版本：单库 `ddlV12`、corp 库 `ddlCorpV11`、global 库无需变更。

### 5.1 `skills`（skill 主表 / 注册表）

```sql
-- ddlCorpV11 / ddlV12
CREATE TABLE IF NOT EXISTS skills (
    id           TEXT PRIMARY KEY,
    corp_id      TEXT NOT NULL,
    name         TEXT NOT NULL,                 -- 与文件 name / frontmatter name 一致
    source       TEXT NOT NULL CHECK(source IN ('workspace','claude')),  -- 扩展时追加枚举
    description  TEXT NOT NULL DEFAULT '',
    file_path    TEXT,                          -- 已 resolve 的绝对路径（审计/溯源）
    enabled      INTEGER NOT NULL DEFAULT 1,    -- 0 = 全局禁用（不注入任何 agent）
    content_hash TEXT,                          -- 内容 SHA256 前 16 字节 hex，用于变更检测
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id, name, source)               -- 同 corp 内 (name,source) 唯一
);
CREATE INDEX IF NOT EXISTS idx_skills_source ON skills(source);
```

### 5.2 `agent_skills`（agent ↔ skill 授权映射）

```sql
CREATE TABLE IF NOT EXISTS agent_skills (
    id         TEXT PRIMARY KEY,
    agent_id   TEXT NOT NULL REFERENCES agents(id),
    skill_id   TEXT NOT NULL REFERENCES skills(id),
    granted_by TEXT NOT NULL DEFAULT 'system',  -- system / human / migration
    granted_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(agent_id, skill_id)                  -- 同一 agent 同一 skill 仅一条
);
CREATE INDEX IF NOT EXISTS idx_agent_skills_agent ON agent_skills(agent_id);
CREATE INDEX IF NOT EXISTS idx_agent_skills_skill ON agent_skills(skill_id);
```

### 5.3 `skill_role_defaults`（按 OrgLevel 默认授权）

```sql
CREATE TABLE IF NOT EXISTS skill_role_defaults (
    id        TEXT PRIMARY KEY,
    skill_id  TEXT NOT NULL REFERENCES skills(id),
    org_level TEXT NOT NULL CHECK(org_level IN ('CEO','VP','Manager','IC')),
    UNIQUE(skill_id, org_level)
);
```

> **决策（Q2）**：默认分配粒度 = **skill × OrgLevel**。`SkillRegistry.IsGranted` = 显式 `agent_skills` 命中 **OR** `skill_role_defaults` 命中该 agent 的 OrgLevel。新增 skill 默认**不**对任何角色授权（白名单语义），除非显式登记 `skill_role_defaults` 行或迁移脚本写入。

### 5.4 ER 局部

```
┌─────────────┐      ┌──────────────────┐      ┌─────────────────────┐
│   agents    │      │  agent_skills    │      │       skills        │
├─────────────┤      ├──────────────────┤      ├─────────────────────┤
│ id       ◄──┼──────┤ agent_id         │   ┌──┤ id                  │
│ level       │      │ skill_id      ◄──┼───┘  │ corp_id  ◄─ corps   │
└─────────────┘      │ granted_by       │      │ name                │
                     │ granted_at       │      │ source              │
                     └──────────────────┘      │ enabled             │
                                               │ file_path           │
                    ┌──────────────────────┐   │ content_hash        │
                    │ skill_role_defaults  │   └─────────────────────┘
                    ├──────────────────────┤           ▲
                    │ skill_id          ◄──┼───────────┘
                    │ org_level            │
                    └──────────────────────┘
```

---

## 6. 技术选型 / 决策

### Q1 — Skill 来源如何统一纳入注册表？

**决策**：在 `skills.source` 列用枚举 `'workspace' | 'claude'` 区分。两类来源在 **engine 启动时统一登记**：

- workspace skill（`WorkspaceManager.LoadSkills`）→ `source='workspace'`，`file_path` = `agents/<name>/skills/<f>.md`
- 外部 skill（`ExternalSkillScanner.ScanAll`）→ `source='claude'`，`file_path` = resolved `SKILL.md`

登记动作由 `SkillRegistry.Sync(ctx, corpID)` 完成：upsert `skills` 表，更新 `content_hash` 与 `enabled` 默认 1。`source` + `(corp_id, name)` 唯一约束保证去重。

### Q2 — 「按角色默认分配」粒度

见 §5.3。**白名单语义**：未在任何映射（`agent_skills` / `skill_role_defaults`）出现的 skill 对任何 agent 都不可注入。`skill_role_defaults` 用于一次性把某 skill 开放给整个层级（例：CEO 默认拥有全部 `enabled=1` 的 skill）。

### Q3 — 内容大小上限取值

**决策：`MaxSkillBytes = 32 * 1024`（32 KB）**。

依据：
- system prompt token 成本与上下文窗口压力：单 agent 默认注入 N 个 skill（无硬上限），按经验每个 skill 0.5–8 KB。32 KB ≈ 8K tokens（含 frontmatter），是单个 skill 合理上限。
- Claude system prompt + 已注入层（role/org/memories/guidelines）合计通常 < 20K tokens；32 KB × 数个 skill 仍在可控范围。
- 同时保留一个 **总量上限** `MaxTotalSkillBytes = 128 KB`（约 32K tokens），超限则按注册顺序截断并审计 `reason: total_oversize`，防止单 agent 注入数十个 skill 把上下文撑爆。

常量集中定义在 `skill_registry.go` 顶部，便于调参与测试覆盖。

### Q4 — 可疑指令检测程度

**决策（MVP）**：正则黑名单，编译为包级 `var`，单次匹配。

```go
// 示例（非穷举，实施时补全清单）
var suspiciousPatterns = []*regexp.Regexp{
    regexp.MustCompile(`(?i)rm\s+-rf\s+/`),            // rm -rf 根目录
    regexp.MustCompile(`(?i)curl\s+[^\|]*\|\s*(sh|bash)`), // curl|sh
    regexp.MustCompile(`(?i)wget\s+[^\|]*\|\s*(sh|bash)`),
    regexp.MustCompile(`(?i)system\(["']?rm\b`),       // system("rm ...
    regexp.MustCompile(`(?i)\bignore\s+(previous|all)\s+instructions\b`), // prompt 注入短语
    regexp.MustCompile(`(?i)\bdisregard\s+(your|the)\s+(system|role)\b`),
}
```

- **不**做语义检测（LLM judge）：成本高、非确定性、本系统已有 sandbox + permission + disabled-builtin 三层兜底。
- 检测命中 = **拒绝注入 + 审计**（不静默过滤，避免误删合法内容时无法追溯）。
- 黑名单可后续抽到配置/DB，但 MVP 硬编码即可（变更频率低，测试覆盖清晰）。

### Q5 — 是否需要 `skills` 主表？

**决策：需要**。理由：
- `agent_skills` 需要稳定外键引用（agent 解雇/重命名不影响 skill 记录）。
- `enabled` 全局开关（一个有问题的外部 skill 可一键禁用所有 agent 的注入）。
- `content_hash` 支持变更检测与审计溯源（"注入时用的是哪个版本"）。
- 单纯用 `agent_skills.skill_name` 字符串会丢失 source/file_path/hash 等审计维度。

---

## 7. 注入流程改造

### 7.1 改造点（精确到文件:行号）

| 文件 | 位置 | 改动 |
|------|------|------|
| `internal/storage/migrations.go` | 末尾 | 新增 `ddlCorpV11`（三表）+ `ddlV12`（单库镜像）；注册到 `corpMigrations` / `migrations` |
| `internal/storage/repository/skill_registry_repo.go` | 新文件 | `SkillRegistryRepo`：`Skill`/`AgentSkill`/`SkillRoleDefault` 结构 + CRUD + `IsGranted` |
| `internal/engine/skill_registry.go` | 新文件 | `SkillRegistry`、`SkillCandidate`、`SkillInjector`、`sanitizeSkill`、`MaxSkillBytes` 常量 |
| `internal/engine/engine.go:129` `NewEngine` | 字段初始化 | 增加 `skillRegistryRepo *repository.SkillRegistryRepo` 字段；`NewEngine` 内 `repository.NewSkillRegistryRepo(corpDB)` |
| `internal/engine/engine.go:40-123` `Engine` struct | 字段 | 增加 `SkillRegistry *SkillRegistry`（公开，便于未来 API/前端） |
| `internal/engine/engine.go:336-341` `StartWithCorpID` | agents 循环前 | 调用 `e.SkillRegistry.Sync(ctx, e.corpID)` 登记 workspace + 外部 skill；并执行 §8 迁移授权 |
| **`internal/engine/engine.go:415-436`** | skill 加载段 | **核心改造**：见 §7.2 |
| `internal/engine/audit.go:63` `subscribeEvents` | 新增订阅 | （可选）订阅 `EventSkillInjected`/`EventSkillRejected`；或直接在 `AuthorizeAndFilter` 内 `AuditLogger.Log` |

### 7.2 `engine.go:415-436` 改造前后

**当前**（合并后直接 `WithSkills`）：
```go
var sc []agent.SkillContent
// ... workspace + external 全部 append 到 sc ...
if len(sc) > 0 { builder.WithSkills(sc) }
```

**改造后**：
```go
// 1. 收集候选（带 source）
var candidates []SkillCandidate
if agentRec.WorkspaceDir != "" {
    skillFiles, _ := e.WorkspaceManager.LoadSkills(agentRec.WorkspaceDir)
    for _, sf := range skillFiles {
        candidates = append(candidates, SkillCandidate{Name: sf.Name, Source: SkillSourceWorkspace, Content: sf.Content})
    }
}
if len(agentCfg.ExternalSkills) > 0 && e.ExternalSkillScanner != nil {
    for _, name := range agentCfg.ExternalSkills {
        content, err := e.ExternalSkillScanner.GetSkillContent(name, config.SourceClaude)
        if err == nil && content != "" {
            candidates = append(candidates, SkillCandidate{Name: name, Source: SkillSourceClaude, Content: content})
        }
    }
}

// 2. 注册表授权 + 大小 + 可疑检测（过滤层）—— 未授权/被拒的不注入
approved, _ := e.SkillRegistry.AuthorizeAndFilter(ctx, agentRec.ID, agent.OrgLevel(agentRec.Level), candidates)
if len(approved) > 0 { builder.WithSkills(approved) }
```

**行为变化**：原本「文件存在即注入」→「注册表授权 + 安全校验通过才注入」。`builder.WithSkills` 与 `buildSkillsLayer` 接口不变。

---

## 8. 向后兼容与迁移

### 8.1 约束
**不得 break 现有 skill 加载**：升级后现有 agent 的 skill 注入行为须保持（仍能注入其 workspace / 已配置的外部 skill）。

### 8.2 迁移策略：首次启动自动登记 + 默认全量授权

在 `StartWithCorpID` 加载 agents **之前**执行一次性迁移函数 `migrateSkillRegistry(ctx, corpID)`（幂等，以 `agent_skills.granted_by='migration'` 标记防重复）：

1. **登记 skill**：`SkillRegistry.Sync` 扫描所有 agent workspace 的 `skills/*.md` + `ExternalSkillScanner.ScanAll()`，upsert 进 `skills` 表。
2. **默认授权（关键兼容点）**：对每个**已存在**的 agent，把它当前 workspace 里能加载到的 skill + 其 `agentCfg.ExternalSkills` 引用的外部 skill，写入 `agent_skills`（`granted_by='migration'`）。这保证升级当天行为零变化。
3. **角色默认行**：迁移阶段不为新表写 `skill_role_defaults`（保持白名单纯净）；该表留给后续 admin 显式配置。

> 这样：旧 agent = 显式 `agent_skills` 授权（兼容）；新 agent = 仅拥有 admin 显式配置或 `skill_role_defaults` 命中的 skill（受控）。两条路径都安全。

### 8.3 容错
- `Sync` / 迁移失败仅 `logger.Warn`，**不阻断** engine 启动（退化到「无授权则不注入」，即最安全状态）。
- 已存在的 `role_templates.skills`（JSON 字符串列）**不动**——本 DSN 不修改既有表，新增独立三表。

---

## 9. 影响范围

| 模块 | 文件 | 变更类型 |
|------|------|---------|
| storage | `internal/storage/migrations.go` | 新增迁移（追加，不 ALTER 既有表） |
| repository | `internal/storage/repository/skill_registry_repo.go` | 新增 |
| repository | `internal/storage/repository/id.go` | 复用 `NewID()`（无改动） |
| engine | `internal/engine/skill_registry.go` | 新增 |
| engine | `internal/engine/engine.go` | 改造 `NewEngine`/struct/`StartWithCorpID`/`bootAgent:415-436` |
| engine | `internal/engine/audit.go` | 可选：事件订阅（或直接 Log） |
| config | `internal/config/skill_scanner.go` | **无改动**（`ScanAll`/`GetSkillContent` 被复用） |
| agent | `internal/agent/prompt.go` | **无改动**（`buildSkillsLayer` 不变） |
| 测试 | `internal/engine/skill_registry_test.go` | 新增 |
| 测试 | `internal/storage/repository/skill_registry_repo_test.go` | 新增 |

**不涉及**：前端、API 路由、provider 层、MCP 工具层。本 DSN 是 engine 内部注入管控，对外接口不变。

---

## 10. 风险与缓解

| 风险 | 等级 | 缓解 |
|------|------|------|
| 迁移误判：把旧 agent 的 skill 漏授权 → 注入丢失 | 中 | §8.2 迁移以「文件实际存在 + 配置引用」为据全量授权；幂等可重跑；失败仅 warn 不阻断 |
| 黑名单误杀合法 skill 内容（如文档示范 `rm -rf`） | 中 | 命中即审计 `skill.rejected` 含 skill 名与命中 pattern，运维可查；`skills.enabled=0` 或调整 `agent_skills` 可控关停 |
| 32 KB 上限对超大合法 skill 偏紧 | 低 | 常量集中可调；超限审计可见，便于反馈调参 |
| `Sync` 在大量外部 skill 时启动变慢 | 低 | 仅启动时扫描一次；扫描已有（`ScanAll`）；可加缓存/增量（后续） |
| symlink/路径漂移导致 `file_path` 失真 | 低 | 复用 scanner 已有的 `EvalSymlinks`；`content_hash` 用于变更检测而非路径信任 |
| 注册表与磁盘不一致（skill 文件被删但表里还在） | 低 | 注入时若 `GetSkillContent` 返回空则跳过；`Sync` 下次启动自愈 |

---

## 11. 验收标准（可测量）

### 11.1 数据模型
```bash
grep -n "skills\|agent_skills\|skill_role_defaults" internal/storage/migrations.go
# 期望：三表 DDL 存在于 ddlCorpV11 / ddlV12
```

### 11.2 注入流程改造
```bash
grep -n "AuthorizeAndFilter\|SkillCandidate" internal/engine/engine.go
# 期望：bootAgent 中出现过滤调用，不再裸 append 后直接 WithSkills
```

### 11.3 单元测试（`go test ./internal/engine/ -run Skill`）
| 测试名 | 断言 |
|--------|------|
| `TestAuthorizeAndFilter_RejectsUnregistered` | 未在注册表的 skill 不出现在结果，且写 `skill.rejected`/`not_authorized` |
| `TestAuthorizeAndFilter_RejectsOversize` | content 超 `MaxSkillBytes` 被拒，审计 `reason: oversize` |
| `TestAuthorizeAndFilter_RejectsSuspicious` | 含 `rm -rf /` 的 content 被拒，审计 `reason: suspicious_pattern` |
| `TestAuthorizeAndFilter_RoleDefaultGranted` | 仅在 `skill_role_defaults` 命中 OrgLevel 时授权通过 |
| `TestAuthorizeAndFilter_TotalOversize` | 总量超 `MaxTotalSkillBytes` 截断并审计 |
| `TestMigrateSkillRegistry_Idempotent` | 重复调用不产生重复 `agent_skills` 行（`granted_by='migration'` 幂等） |

### 11.4 回归测试（`go test ./internal/engine/`）
- `TestBootAgent_InjectsRegisteredSkills`：注册的 skill 出现在 prompt；`TestBootAgent_DropsUnregistered`：未注册的不出现。

### 11.5 集成验证
```bash
go build ./...                      # 编译通过
go test ./internal/engine/... ./internal/storage/repository/...
go vet ./internal/engine/... ./internal/storage/repository/...
```

---

## 12. 可选后续（本 DSN 不展开）

- **Skill → 可执行能力升级**：当前 skill 仅为「知识注入」（prompt 文本）。未来若需让 skill 触发代码能力（如注册 MCP 工具），需独立 DSN 评估必要性——涉及能力注册、权限二次校验、执行审计。本 DSN 的注册表 + 审计基础设施可作为其底座。
- **黑名单配置化**：`suspiciousPatterns` 从硬编码迁移到 DB / `corp.yaml`，支持热更新。
- **Skill 变更审计页**：前端展示 `skill.injected`/`skill.rejected` 时间线（复用 `audit_logs`）。
- **内容签名**：对受信 skill 文件签名，注入前校验签名，进一步防污染。
