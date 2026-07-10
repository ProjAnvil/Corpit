# DSN_33 — Corp 级技能注册表、跨 Provider 渐进式披露与 Workspace 清理迁移

> | 字段 | 值 |
> |---|---|
> | 类型 | 系统设计 (DSN) |
> | 状态 | 已实施并通过 qa 三档验收（2026-07-10）→ [todo](../todos/20260709-corp-skill-registry-dsn.md) |
> | 日期 | 2026-07-09 |
> | 设计者 | Lead 代笔（`corpit-designer` 连续 4 次因基础设施网络故障 `net::ERR_CONNECTION_CLOSED` 无法完成 dispatch，短连通性测试均秒成功，判定为环境问题而非任务问题，故由 Lead 直接撰写本稿；用户后续可要求 `corpit-designer` 复核/精修） |
> | 前置 DSN | DSN_6（Agent Workspace 与技能系统）、DSN_24（Skill 系统注册化与注入管控，本 DSN 是其**实施落地**）、DSN_32（uv Python 桥接，本 DSN 复用其"MCP 工具 + Skill 文件"架构范式）、DSN_7（权限系统）、DSN_15（Corp 隔离） |
> | 参考 | agentskills.io 开放标准（Anthropic 原创，Claude Code/Gemini CLI/Cursor/OpenAI Codex 等采用）、NousResearch/hermes-agent 渐进式披露实现 |

---

## 0. TL;DR

1. **本 DSN 不是从零设计，而是三份已有设计的一次性收敛落地**：
   - 把 [DSN_24](DSN_24_skill_registry.md) 已经画好但从未实施的 `skills`/`agent_skills`/`skill_role_defaults` 三表 + 授权校验管线**原样实施**（不重新设计数据模型）；
   - 用 [DSN_32](DSN_32_uv_python_bridge.md) 验证过的"新增 Go MCP 工具 + 配套 Skill 文件"架构模式，把技能注入方式从"全量拼进 system prompt"改造成"渐进式披露"（对齐 agentskills.io 标准三层：discovery/activation/execution）；
   - 一次性清理 [DSN_6](DSN_6_agent_workspace.md) 描述的、目前散落在每个 agent workspace 里的 `skills/*.md` 文件，迁入 corp 级共享注册表，避免新旧两套并存。
2. **跨 provider 靠工具，不靠 provider 原生特性**：新增 `corpit_skills_list`（Level 0）+ `corpit_skill_view`（Level 1/2）两个 MCP 工具，经现有 `ToolRegistry` 统一注入 Claude/OpenAI/Gemini/Ollama/LangChain 五个 provider，不依赖任何 provider 特有的技能挂载能力（明确排除该路线，见 §3 非目标）。
3. **多 agent 协同**：新增技能"授予"（grant）与"提升"（promote）两个 MCP 工具，让技能可以在已注册的前提下于 agent 之间/向角色层级分发，复用 `PermissionManager` 现有 RBAC，不新造权限模型。
4. **清理必须安全可回滚**：迁移前逐 agent 校验内容哈希一致性、有冲突（同名不同内容）就保留原文件不删除、成功迁移的文件先备份到 corp 级归档目录再删除、全程审计、用标记文件防止重复触发。**不做无备份的硬删除**。
5. **非目标**：agent 自主撰写新技能内容（Hermes `skill_manage` 那类"自我进化"）、provider 原生技能目录挂载、外部技能 Hub 生态对接（GitHub tap/skills.sh 等）、技能包 Bundle——均不在本期范围，见 §3。

---

## 1. 背景与演进关系

Corpit 当前的技能机制有三层历史遗留，彼此脱节：

| 文档 | 状态 | 遗留问题 |
|---|---|---|
| DSN_6 §6.4/§6.5 | 已实施 | Skill 是"每个 agent workspace 里的私有 Markdown 文件"，`internal/agent/prompt.go` `buildSkillsLayer` **全量拼进 system prompt**——技能越多，system prompt 越臃肿，且没有任何授权/审计 |
| DSN_24 | **设计完成但从未实施**（状态"待 Lead 审计"三个字在文档里停了两周） | 已经画好 `skills`/`agent_skills`/`skill_role_defaults` 三表和 `SkillRegistry.AuthorizeAndFilter` 校验管线，解决"谁能用什么技能"，但完全没碰"技能内容如何按需加载"（渐进式披露）这件事，也没有涉及多 agent 之间如何共享/分发 |
| DSN_32 | 已实施并通过验收 | 验证了"新增 Go MCP 工具 + 配套 Skill 文件"这套桥接架构本身是可靠的，但只服务于单个具体能力（Python 脚本执行），没有把这个模式反过来用在"技能系统本身"上 |

**本 DSN 的定位**：把 DSN_24 的治理层（谁能用）、DSN_32 的工具化架构（怎么按需加载）、以及一个全新的多 agent 分发机制（怎么在团队内流转）拼成一个闭环，同时解决用户明确提出的"新旧两套技能存储不能同时存在"的清理要求。

### 1.1 现状代码证据（已核实，非文档推测）

`internal/engine/workspace.go`：
```go
type SkillFile struct {
    Name        string   `yaml:"name"`
    Description string   `yaml:"description"`
    Version     string   `yaml:"version"`
    Depends     []string `yaml:"depends"`
    Content     string   `yaml:"-"`
    FilePath    string   `yaml:"-"`
}

func (wm *WorkspaceManager) LoadSkills(wsPath string) ([]SkillFile, error) {
    skillsDir := filepath.Join(wsPath, "skills")
    // 读取 skillsDir 下所有 .md 文件，parseSkillFile 解析 frontmatter，
    // topoSortSkills 按 Depends 拓扑排序后返回
}

func (wm *WorkspaceManager) GetWorkspacePath(corpName, agentName string) string {
    return filepath.Join(wm.baseDir, corpName, "agents", agentName)
}
```
真实磁盘路径是 `~/.corpit/corps/{corpName}/agents/{agentName}/skills/*.md`（与 DSN_15 §「文件系统布局」一致）。

`internal/agent/prompt.go`（注入汇聚点，无渐进披露）：
```go
func (b *PromptBuilder) buildSkillsLayer() string {
    if len(b.skills) == 0 { return "" }
    var sb strings.Builder
    sb.WriteString("# Skills & Expertise\n\n")
    for _, s := range b.skills {
        sb.WriteString(fmt.Sprintf("## Skill: %s\n\n%s\n\n", s.Name, s.Content))
    }
    return sb.String()
}
```

`internal/engine/engine.go` `bootAgent`（当前加载+注入全流程）：
```go
var sc []agent.SkillContent
if agentRec.WorkspaceDir != "" {
    skillFiles, err := e.WorkspaceManager.LoadSkills(agentRec.WorkspaceDir)
    if err == nil {
        for _, sf := range skillFiles {
            sc = append(sc, agent.SkillContent{Name: sf.Name, Content: sf.Content})
        }
    }
}
if len(agentCfg.ExternalSkills) > 0 && e.ExternalSkillScanner != nil {
    for _, skillName := range agentCfg.ExternalSkills {
        content, err := e.ExternalSkillScanner.GetSkillContent(skillName, config.SourceClaude)
        if err == nil && content != "" {
            sc = append(sc, agent.SkillContent{Name: skillName, Content: content})
        }
    }
}
if len(sc) > 0 {
    builder.WithSkills(sc)
}
```

`internal/provider/*.go`（claude.go / claude_api.go / openai.go / gemini.go / ollama.go / langchain.go）：grep 确认**零 skill 相关代码**，所有 provider 只收到拼好的纯文本 `QueryOptions.SystemPrompt`，无原生技能挂载能力。这是本 DSN 选择"工具化"而非"provider 原生挂载"的直接依据。

---

## 2. 调研结论回顾（供设计依据引用，细节见 Lead 此前的调研消息，此处不重复展开）

agentskills.io 开放标准（Anthropic 原创，30+ agent 产品采用）定义的渐进式披露三层，是本 DSN 的核心参照：

| 层级 | 内容 | 触发时机 | 对应 Corpit 新工具 |
|---|---|---|---|
| Level 0 Discovery | 仅 `name` + `description` | 启动时全量加载进 system prompt | `corpit_skills_list` |
| Level 1 Activation | 完整 `SKILL.md` 正文 | 任务匹配 description 时按需读取 | `corpit_skill_view(name)` |
| Level 2 Execution | `references/`、`scripts/`、`assets/` 子文件 | 执行阶段按需读取 | `corpit_skill_view(name, path)` |

---

## 3. 非目标（明确排除）

| # | 排除项 | 理由 |
|---|---|---|
| N1 | Agent 自主创建/编辑/删除技能内容（借鉴 Hermes `skill_manage`，agent 把自己摸索的工作法写成新技能） | 多 agent 系统里技能污染的风险面比单 agent 产品大得多（一个 agent 学坏的技能可能被同事误用），本期先把"读+分发"路径做稳，"写"路径留待独立 DSN 评估审批门槛 |
| N2 | Provider 原生技能目录挂载（如探查 `claude-agent-sdk-golang` 是否原生支持 skills 目录） | 只能覆盖 Claude 一个 provider，OpenAI/Gemini/Ollama/LangChain 四个 provider 无此能力，与"跨 provider 一致"的目标矛盾；工具化方案（§7）已经能覆盖全部 provider，无需额外投入 |
| N3 | 外部技能 Hub 生态对接（GitHub tap、skills.sh、well-known 端点等第三方安装源） | DSN_6 §6.5 的 `~/.claude/skills/` 扫描兼容维持现状即可，本期不扩展新的外部来源 |
| N4 | 技能包 Bundle（多技能打包一条命令加载） | 现有 `skill_role_defaults` 按 OrgLevel 批量授权已经覆盖"一组技能打包分发"的核心需求，Bundle 是锦上添花，非本期必须 |
| N5 | 修改 `role_templates.skills` 既有 JSON 列 | 与 DSN_24 §8.3 约束一致，不动既有表，只加独立新表 |

---

## 4. 目标（SMART）

| # | 目标 | 验收方式 |
|---|---|---|
| G1 | 落地 DSN_24 的 `skills`/`agent_skills`/`skill_role_defaults` 三表 + `SkillRegistry.AuthorizeAndFilter` 校验管线，状态从"待审计"变为"已实施" | `go test ./internal/engine/... -run Skill` 全绿；`grep` 确认三表 DDL 存在 |
| G2 | 新增 MCP 工具 `corpit_skills_list` + `corpit_skill_view`，实现三层渐进式披露；`buildSkillsLayer` 只保留 Level 0 索引 | 单测：正文/子文件不出现在 system prompt 里，只有 name+description 出现；调用工具能取到完整内容 |
| G3 | 新增 MCP 工具 `corpit_grant_skill`（个体间授予）+ `corpit_promote_skill`（提升为角色默认），复用 `PermissionManager` | 单测：越权授予/提升被拒绝并审计；合规操作写入 `agent_skills`/`skill_role_defaults` |
| G4 | 一次性、安全可回滚地把现存 `~/.corpit/corps/{corp}/agents/{name}/skills/*.md` 迁入注册表并清理原文件 | 迁移脚本单测覆盖：正常迁移+删除、内容冲突不删除、迁移失败不删除、幂等（重复触发不二次执行/不产生重复行） |
| G5 | 向后兼容：升级当天所有现存 agent 的技能可见性不变 | 迁移后回归测试 `TestBootAgent_*` 显示注入内容与升级前一致（对比 Level 0 索引名单） |

---

## 5. 架构设计

### 5.1 整体架构图

```mermaid
graph TB
    subgraph "启动期（一次性）"
        MIG["migrateSkillRegistry\n(corp 启动前，幂等)"]
        SYNC["SkillRegistry.Sync\n(DSN_24 已设计)"]
        CLEAN["清理旧 workspace 文件\n(本 DSN 新增)"]
        MIG --> SYNC --> CLEAN
    end

    subgraph "Agent 启动期（bootAgent）"
        BOOT["bootAgent"]
        FILTER["SkillRegistry.AuthorizeAndFilter\n(DSN_24 已设计)"]
        L0["Level 0 索引\n拼进 system prompt\n(本 DSN 改造 buildSkillsLayer)"]
        BOOT --> FILTER --> L0
    end

    subgraph "运行期（Agent 对话中）"
        AGENT["Agent (任意 provider)"]
        LIST["corpit_skills_list\n(本 DSN 新增 MCP 工具)"]
        VIEW["corpit_skill_view\n(本 DSN 新增 MCP 工具)"]
        GRANT["corpit_grant_skill\n corpit_promote_skill\n(本 DSN 新增 MCP 工具)"]
        AGENT -->|按需调用| LIST
        AGENT -->|按需调用| VIEW
        AGENT -->|需要分发技能时调用| GRANT
    end

    subgraph "数据层"
        SKILLS[("skills 表\nDSN_24")]
        AS[("agent_skills 表\nDSN_24")]
        SRD[("skill_role_defaults 表\nDSN_24")]
    end

    SYNC --> SKILLS
    FILTER --> SKILLS
    FILTER --> AS
    FILTER --> SRD
    LIST --> AS
    LIST --> SRD
    VIEW --> SKILLS
    GRANT --> AS
    GRANT --> SRD
    GRANT -->|权限检查| PM["PermissionManager\n(DSN_7 既有)"]
```

### 5.2 与 DSN_24 的接口保持一致

本 DSN **不重复定义** `SkillRegistry`、`SkillCandidate`、`AuthorizeAndFilter`、`SkillSource` 等类型，直接复用 DSN_24 §4.2/§5 的定义。本 DSN 在其基础上新增：

1. `SkillContent` 增加一个可选的 `ResourcePath`（技能所在目录，供 Level 2 定位子文件；单文件技能为空）；
2. 在 `AuthorizeAndFilter` 通过后，`builder.WithSkills` 之前，**只保留 name+description 进 Level 0 索引**，完整 `Content` 不再直接拼进 prompt，而是缓存在 engine 侧供 `corpit_skill_view` 按需读取（见 §6.2）。

---

## 6. MCP 工具设计（跨 Provider 渐进式披露，方案 B）

### 6.1 `corpit_skills_list`（Level 0 Discovery）

```go
s.tools.Register(ToolSchema{
    Name:        "corpit_skills_list",
    Description: "List all skills available to you (name + short description only). Call corpit_skill_view to load full instructions for a specific skill when your current task needs it.",
    InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
    approved, err := s.engine.SkillRegistry.ListGranted(ctx, sess.AgentID)
    if err != nil {
        return nil, err
    }
    out := make([]map[string]any, 0, len(approved))
    for _, sk := range approved {
        out = append(out, map[string]any{
            "name":        sk.Name,
            "description": sk.Description,
        })
    }
    return map[string]any{"skills": out}, nil
})
```

`SkillRegistry.ListGranted(ctx, agentID)` 是在 DSN_24 `SkillRegistryRepo` 基础上新增的一个只读查询方法（`IsGranted` 的批量枚举版本，不是新表，不改 DDL）。

### 6.2 `corpit_skill_view`（Level 1/2 Activation & Execution）

```go
s.tools.Register(ToolSchema{
    Name:        "corpit_skill_view",
    Description: "Load the full instructions of a skill you have access to. Optionally pass a sub-path to read a specific reference/script/asset file bundled with the skill.",
    InputSchema: map[string]any{
        "type": "object",
        "properties": map[string]any{
            "name": map[string]any{"type": "string", "description": "Skill name, as returned by corpit_skills_list"},
            "path": map[string]any{"type": "string", "description": "Optional relative path to a bundled reference/script/asset file (Level 2). Omit to get the skill's main SKILL.md content (Level 1)."},
        },
        "required": []string{"name"},
    },
}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
    name, _ := args["name"].(string)
    if name == "" {
        return nil, fmt.Errorf("name is required")
    }
    subPath, _ := args["path"].(string)

    granted, err := s.engine.SkillRegistry.IsGranted(ctx, sess.AgentID, name)
    if err != nil || !granted {
        return nil, fmt.Errorf("skill not found or not authorized: %s", name)
    }
    content, err := s.engine.SkillRegistry.ReadContent(ctx, name, subPath)
    if err != nil {
        return nil, err
    }
    return map[string]any{"name": name, "content": content}, nil
})
```

**Level 2 路径安全**：`SkillRegistry.ReadContent` 内部对 `subPath` 做 `filepath.Clean` + 前缀校验，确保解析结果仍在该 skill 的 `ResourcePath` 目录之内，拒绝 `../` 逃逸（与 DSN_6 §6.5 外部扫描器已有的 symlink/路径安全模式一致）。单文件技能（`ResourcePath` 为空）传入非空 `path` 直接报错，不静默降级。

### 6.3 System Prompt 改造：`buildSkillsLayer` 只保留 Level 0 索引

```go
// internal/agent/prompt.go —— 改造后
func (b *PromptBuilder) buildSkillsLayer() string {
    if len(b.skills) == 0 { return "" }
    var sb strings.Builder
    sb.WriteString("# Skills & Expertise\n\n")
    sb.WriteString("You have the following skills available. Call `corpit_skills_list` for the live list, ")
    sb.WriteString("or `corpit_skill_view(name)` to load full instructions when a task matches one below.\n\n")
    for _, s := range b.skills {
        sb.WriteString(fmt.Sprintf("- **%s** — %s\n", s.Name, s.Description))
    }
    return sb.String()
}
```

`SkillContent` 结构体新增 `Description` 字段（目前只有 `Name`/`Content`，frontmatter 里的 `description` 现在被丢弃，本 DSN 需要把它带过去——这是 `agent.SkillContent` 的一个字段新增，非破坏性变更）。**这一层不再拼接 `Content` 正文**，正文改由 `corpit_skill_view` 按需返回，从根本上解决"技能越多 system prompt 越臃肿"的问题，与 DSN_31 的防膨胀治理理念一致。

### 6.4 五个 provider 的一致性保证

`corpit_skills_list`/`corpit_skill_view` 经 `internal/mcp/tools_skill.go`（新文件，风格对齐 `tools_agent.go`）注册到 `ToolRegistry`，再经 `AsProviderTools` 转换为 `provider.ToolDefinition`，通过 `QueryOptions.Tools` 统一注入 Claude/OpenAI/Gemini/Ollama/LangChain 五个 provider——这条链路是 Corpit 现有的、已被 DSN_32 验证过的标准路径，本 DSN 不需要对 provider 层做任何改动。

---

## 7. 多 Agent 授权分发机制

### 7.1 两个新工具

| 工具 | 作用 | 权限要求 |
|---|---|---|
| `corpit_grant_skill` | 把**调用者自己已持有**的技能授予另一 agent（写 `agent_skills`，`granted_by=<调用者ID>`） | 调用者必须自己对该 skill 有效授权（`IsGranted` 为真），且经 `PermissionManager.Check(ctx, callerID, ResourceSkill, ActionAssign)` 通过 |
| `corpit_promote_skill` | 把一个已注册的技能提升为某 `OrgLevel` 的默认技能（写 `skill_role_defaults`） | 经 `PermissionManager.Check(ctx, callerID, ResourceSkill, ActionUpdate)` 通过，默认权限矩阵只对 VP/CEO 开放（见 §7.2），Manager 默认不可提升，避免团队自扩散 |

两者都**只操作已注册技能的可见范围**，不创建新技能内容——与 §3 N1（禁止 agent 自主撰写新技能）不冲突：能被 grant/promote 的技能必须已经在 `skills` 表里（来自 workspace/外部扫描/迁移），调用者无法凭空发明一个技能名字来绕过审计。

```go
s.tools.Register(ToolSchema{
    Name:        "corpit_grant_skill",
    Description: "Grant a skill you have to a colleague. You can only grant skills you yourself currently have access to.",
    InputSchema: map[string]any{
        "type": "object",
        "properties": map[string]any{
            "skill_name":     map[string]any{"type": "string"},
            "target_agent_id": map[string]any{"type": "string"},
        },
        "required": []string{"skill_name", "target_agent_id"},
    },
}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
    skillName, _ := args["skill_name"].(string)
    targetID, _ := args["target_agent_id"].(string)

    granted, err := s.engine.SkillRegistry.IsGranted(ctx, sess.AgentID, skillName)
    if err != nil || !granted {
        return nil, fmt.Errorf("you do not have access to skill %q, cannot grant it", skillName)
    }
    res := s.engine.PermissionManager.Check(ctx, sess.AgentID, engine.ResourceSkill, engine.ActionAssign)
    if !res.Allowed {
        return nil, fmt.Errorf("permission denied: %s", res.Reason)
    }
    if err := s.engine.SkillRegistry.Grant(ctx, targetID, skillName, sess.AgentID); err != nil {
        return nil, err
    }
    return map[string]any{"granted": true, "skill_name": skillName, "target_agent_id": targetID}, nil
})
```

### 7.2 权限模型扩展（复用 DSN_7，不新造）

在 `internal/engine/permission.go` 的 `ResourceType` 枚举新增一个值 `ResourceSkill = "skill"`，并在默认权限矩阵中补一行（**仅新增枚举值和默认矩阵行，不改动既有 `ResourceType`/`ActionType`/`PermissionResult` 类型定义**）：

| OrgLevel | `assign`（grant 给下属/同事） | `update`（promote 到角色默认） |
|---|---|---|
| CEO | ✅ 任意 agent | ✅ 任意 OrgLevel |
| VP | ✅ 本部门内 | ✅ 仅 Manager/IC 级别 |
| Manager | ✅ 仅直接下属 | ❌（默认不可，需显式 ALLOW 策略） |
| IC | ❌（默认不可 grant 给别人，只能被动接收） | ❌ |

`corpit_grant_skill` 的"本部门内/仅直接下属"范围校验复用 `OrgManager.GetSubordinates`/`GetReportingChain`（DSN_4 已有能力），不新增组织关系查询逻辑。

---

## 8. Workspace 遗留文件清理迁移方案（用户明确追加的硬需求）

> ### ⚠️ 开发阶段简化（2026-07-10，用户决策，取代下方 §8.1-8.5 原设计）
>
> 原 §8.1-8.5 是**生产级"安全可回滚迁移"**设计（content_hash 比对 + 备份目录 + marker 幂等 + 冲突审计 + §8.4 fallback）。开发阶段数据可随时重建，用户要求**降级为"全量同步"轻量模式**。下方原细节保留作设计演进记录，**实施以本说明为准**。
>
> **删除**：`.skills_migration_backup/` 备份目录、`.skills_workspace_cleaned` marker、`agent_skills.granted_by='migration'` 标记、`audit_logs` 的 `skill.migration_*` 审计、§8.4 冲突 fallback（含 bootAgent 残留文件兜底 + buildSkillsLayer 的 Content 内联分支）。
>
> **改为（全量同步，每次启动跑）**：
> 1. 扫描源（`~/.claude/skills/` 外部 + 各 agent workspace `skills/*.md`）→ upsert `skills` 表（`file_path` 指向源文件，正文不存表）；
> 2. 先删 `agent_skills` 中 `granted_by IN ('system','migration')` 的旧授权 → 按 source 为每个 agent 全量重新授权（`granted_by='system'`），保留运行时手动授权（`granted_by=<agentID>`，即 `corpit_grant_skill`/`promote_skill` 产生的）；
> 3. workspace 私有文件**保留作 source**（不删、不搬）——`file_path` 指向它，`corpit_skill_view` 按需从源文件读（用户当前 workspace 为空，实际 source 是 `~/.claude/skills/`）；
> 4. 冲突 last-write-wins，不审计、不保留；
> 5. 幂等靠 upsert，**不用 marker、不删文件**。
>
> **保留**：三表、`source` 字段、`schema_version` 迁移版本表（DB 建表基础设施，所有表靠它）。**无 DDL 变更**（不加 content 列——正文始终从 `file_path` 源文件读）。

### 8.1 设计原则

> **安全优先于彻底**：宁可有个别技能因内容冲突而暂时保留原文件、迁移不完全干净，也不做无备份的强制删除。这是本节所有细节设计的第一原则。

### 8.2 触发时机与幂等标记

在 `Engine.StartWithCorpID` 加载 agents **之前**（与 DSN_24 §8.2 `migrateSkillRegistry` 同一位置），新增迁移清理步骤，整体流程：

```
StartWithCorpID(corpID)
    │
    ├─ 1. migrateSkillRegistry(ctx, corpID)          [DSN_24 已设计：登记 + 默认授权]
    │
    ├─ 2. 检查 marker：~/.corpit/corps/{corp}/.skills_workspace_cleaned
    │      存在 → 跳过第 3/4 步（幂等，不重复触发）
    │      不存在 → 继续
    │
    ├─ 3. cleanupLegacySkillFiles(ctx, corpID)        [本 DSN 新增]
    │      对每个 agent 的 workspace skills/*.md：
    │      a. 计算 content_hash，与 skills 表里该 (corp_id, name, source='workspace') 行的
    │         content_hash 比对
    │      b. 一致 → 备份原文件到
    │         ~/.corpit/corps/{corp}/.skills_migration_backup/{agentName}/{file}
    │         → 删除原文件
    │      c. 不一致（同名不同内容的冲突）→ 不删除，写审计
    │         skill.migration_conflict，附带 agent 名+skill 名，留待人工处理
    │      d. 任何 I/O 错误 → 不删除该文件，写审计 skill.migration_error，继续处理下一个
    │
    ├─ 4. 写入 marker 文件 .skills_workspace_cleaned（记录清理时间戳 + 版本号）
    │
    └─ 5. 正常启动流程（agents 循环 → bootAgent）
```

Marker 用文件而非 DB 字段的原因：迁移清理是 workspace（文件系统）层面的操作，用同层的标记文件天然一致（参考 DSN_32/Hermes 的 `.bundled_manifest`/`.no-bundled-skills` 惯例），也不需要为此改 corp DB schema。

### 8.3 备份目录结构

```
~/.corpit/corps/{corp}/
├── .skills_workspace_cleaned          # marker，含 JSON: {"migrated_at": "...", "version": 1}
├── .skills_migration_backup/          # 备份归档（本 DSN 新增）
│   ├── Alice Chen/
│   │   └── golang.md                 # 迁移前的原始文件，原样备份
│   └── Bob Wu/
│       └── architecture.md
├── agents/
│   ├── Alice Chen/
│   │   └── skills/                   # 清理后为空（已迁移的文件被删除）
│   └── Bob Wu/
│       └── skills/
```

备份目录**永久保留，不自动清理**——这是本 DSN 提供的唯一回滚手段（人工需要时可以从这里手动恢复文件）。未来若做"环境健康检查"之类的运维功能，可以把这个目录纳入清单，但本期不做自动过期删除。

### 8.4 冲突处理细节

同一 `(corp_id, name, source='workspace')` 在 DSN_24 的 `UNIQUE` 约束下只能有一条 `skills` 记录。当两个 agent 的 workspace 里存在同名但内容不同的技能文件（例如 Alice 的 `golang.md` 和 Bob 的 `golang.md` 被各自手动改过）：

1. 同名 skill 的权威版本以 **last-write-wins** 为准（`UpsertSkill` 的 `ON CONFLICT DO UPDATE` 写入 `skills.content_hash`）——多 agent 同名时，最终被 `Sync` 写入者成为权威版本（实现如此，与"首写入者为权威"的直觉不同；不影响安全：冲突方都不删不授权，走下方 fallback）；
2. 后续 agent 若发现自己文件的 `content_hash` 与权威版本不一致 → 判定为冲突：
   - 不删除该 agent 的原文件；
   - 不为该 agent 创建額外的 `agent_skills` 行指向权威版本（避免静默丢失该 agent 的自定义内容）；
   - 审计记录 `skill.migration_conflict`，`reason` 字段包含双方 agent 名 + skill 名，供运维手动决策（是接受权威版本、还是把冲突方的内容另存为新 skill 名如 `golang-bob-custom.md`）；
3. 冲突技能的原文件**继续按旧的"文件系统直接加载"路径工作**（即 `bootAgent` 里保留一小段兼容代码：如果 workspace skills 目录清理后仍有残留 `.md` 文件，走原始 `LoadSkills` 兜底加载，绕开注册表——保证冲突场景下 agent 的实际能力不倒退），并在日志里持续 WARN 提示"该 agent 有未迁移完成的技能文件，请人工处理"。

### 8.5 回滚安全性小结

| 场景 | 行为 |
|---|---|
| 内容哈希一致 | 备份 + 删除，视为迁移完成 |
| 内容哈希冲突 | 不删除，保留原始加载路径兜底，持续审计提示 |
| 迁移过程 I/O 错误 | 不删除该文件、写审计 `skill.migration_error`、继续处理下一个；**marker 仍写入**（整个 cleanup 视为已执行），故瞬时 I/O 错误的文件下次启动不会自动重试——但原文件保留、靠 §8.4 fallback 继续工作，需运维人工处理或删 marker 触发重跑（"安全优先于彻底"的可接受取舍） |
| marker 已存在 | 整个清理步骤直接跳过，不重复执行（避免对已清理环境反复扫描） |
| 需要人工回滚 | 从 `.skills_migration_backup/` 手动拷回原路径即可，无需专门的"回滚工具"（本期不做，属于低频运维操作） |

---

## 9. 数据模型（DDL）

**本 DSN 不新增/不修改任何表结构**，完整复用 DSN_24 §5 已设计的三张表：`skills`、`agent_skills`、`skill_role_defaults`（含其 DDL、索引、`UNIQUE` 约束）。仅在 Go 结构体层面做非破坏性字段新增：

- `agent.SkillContent` 新增 `Description string` 字段（现有 `Name`/`Content` 不变）；
- `engine.SkillCandidate`（DSN_24 已定义）新增 `ResourcePath string`（可选，指向技能资源目录，供 Level 2 使用，单文件技能留空）。

`skills.file_path` 列的语义在本 DSN 下扩展为**可以是文件也可以是目录**：
- 指向 `.md` 文件 → 单文件技能，只支持 Level 0/1，`corpit_skill_view` 传 `path` 参数会报错；
- 指向目录 → 该目录下必须有 `SKILL.md`（Level 1 内容），其余子文件通过 `path` 参数按 Level 2 访问。

这个语义扩展不需要改 DDL（`file_path` 本来就是 `TEXT`），只是 `SkillRegistry.ReadContent` 的解析逻辑需要区分这两种情况。

---

## 10. 影响范围

| 模块 | 文件 | 变更类型 |
|---|---|---|
| storage | `internal/storage/migrations.go` | 落地 DSN_24 的 `ddlCorpV11`/`ddlV12`（原设计未实施，本 DSN 实际执行） |
| repository | `internal/storage/repository/skill_registry_repo.go` | 新增（含 DSN_24 定义 + 本 DSN 新增的 `ListGranted`） |
| engine | `internal/engine/skill_registry.go` | 新增（`SkillRegistry`/`AuthorizeAndFilter`/`ReadContent`/`Grant`/`Promote`） |
| engine | `internal/engine/skill_migration.go` | 新增（`migrateSkillRegistry` + `cleanupLegacySkillFiles`） |
| engine | `internal/engine/permission.go` | 新增 `ResourceSkill` 枚举值 + 默认权限矩阵行 |
| engine | `internal/engine/engine.go` | `StartWithCorpID` 接入迁移清理步骤；`bootAgent` 改造为 `AuthorizeAndFilter` 过滤 + 只传 Level 0 索引 |
| agent | `internal/agent/prompt.go` | `buildSkillsLayer` 改为只输出 name+description；`SkillContent` 加 `Description` 字段 |
| mcp | `internal/mcp/tools_skill.go` | 新增（`corpit_skills_list`/`corpit_skill_view`/`corpit_grant_skill`/`corpit_promote_skill`） |
| config | `internal/config/skill_scanner.go` | 无改动（复用） |
| 测试 | `internal/engine/skill_registry_test.go`、`skill_migration_test.go`、`internal/mcp/tools_skill_test.go` | 新增 |

**不涉及**：provider 层任何文件、前端、API 路由（本期 corp 级技能管理无前端界面，暂时只通过 MCP 工具操作；若未来需要运营台管理界面，留作独立 DSN）。

---

## 11. 验证步骤

```bash
# 1. 数据模型落地
grep -n "skills\|agent_skills\|skill_role_defaults" internal/storage/migrations.go

# 2. 渐进式披露改造
grep -n "corpit_skills_list\|corpit_skill_view" internal/mcp/tools_skill.go
grep -n "Description" internal/agent/prompt.go   # buildSkillsLayer 不再拼 Content 正文

# 3. 授权分发
grep -n "corpit_grant_skill\|corpit_promote_skill" internal/mcp/tools_skill.go
grep -n "ResourceSkill" internal/engine/permission.go

# 4. 迁移清理
grep -n "cleanupLegacySkillFiles\|skills_workspace_cleaned" internal/engine/skill_migration.go

# 5. 全量验证
go build ./...
go vet ./...
go test ./internal/engine/... ./internal/mcp/... ./internal/storage/repository/... ./internal/agent/...
```

单测重点覆盖（新增于 DSN_24 已有测试清单之上）：
- `TestSkillsList_OnlyLevel0Fields`：`corpit_skills_list` 返回结果不含正文
- `TestSkillView_RequiresAuthorization`：未授权技能调用 `corpit_skill_view` 报错
- `TestSkillView_PathTraversalRejected`：Level 2 `path` 参数含 `../` 被拒绝
- `TestGrantSkill_RequiresOwnGrantFirst`：调用者自己未持有该技能则 grant 失败
- `TestGrantSkill_PermissionDenied`：IC 尝试 grant 被拒绝并审计
- `TestPromoteSkill_ManagerDeniedByDefault`：Manager 默认不能 promote（除非有显式 ALLOW 策略）
- `TestCleanupLegacySkillFiles_HashMatch_BackupAndDelete`
- `TestCleanupLegacySkillFiles_HashConflict_KeepsOriginal`
- `TestCleanupLegacySkillFiles_Idempotent_MarkerSkips`

---

## 12. 风险与缓解

| 风险 | 等级 | 缓解 |
|---|---|---|
| 迁移清理误删有效技能文件 | 高（一次性、不可逆操作） | §8 全流程强制"先比对哈希、不一致不删、先备份再删"；备份目录永久保留 |
| System prompt 只保留 Level 0 索引后，agent 因为"偷懒"不调用 `corpit_skill_view` 而错过技能正文 | 中 | Level 0 索引文案里显式引导（"call corpit_skill_view when a task matches"）；后续可观察实际调用率，必要时把高频技能标记为"总是 Level 1"（本期不做，留观察） |
| 技能授予/提升被滥用扩大攻击面（agent 互相授予危险技能） | 中 | 授予前提是调用者自己已持有（无法转手不属于自己的技能）；DSN_24 的可疑指令检测/大小限制在技能首次注册时已经过滤过一遍；promote 默认只对 VP/CEO 开放 |
| 冲突技能长期"技术负债"挂在原始加载路径不被清理 | 低 | 持续 WARN 审计足够可见，作为运维待办；不影响功能正确性，只是"不够干净" |
| 迁移在超大 corp（agent/技能数量多）时启动变慢 | 低 | 只在 marker 不存在时执行一次；后续可加并发/增量优化（本期不做） |

---

## 13. 未来扩展（本 DSN 不展开）

- Agent 自主技能创作与自我进化（对应 §3 N1）——独立 DSN，需要设计写入审批闸门与内容安全扫描升级
- Provider 原生技能挂载作为 Claude 场景下的"加分路径"（对应 §3 N2）——如果未来 `claude-agent-sdk-golang` 确认支持，可作为性能优化叠加，不替代本 DSN 的工具化主线
- 外部技能 Hub 生态对接（对应 §3 N3）——GitHub tap / skills.sh 等第三方来源接入
- 技能包 Bundle（对应 §3 N4）
- 冲突技能的半自动合并/重命名工具（对应 §8.4 遗留的人工处理项）
- 面向操作员的技能管理前端界面（当前全部走 MCP 工具，无 UI）
- Level 2 路径安全的 symlink 深度校验：当前 `ReadContent` 的 `isPathInside` 是 lexical 前缀检查（`filepath.Clean` + 前缀比对），不解析 symlink；若 skill 资源目录内被植入指向外部的 symlink，subPath 可跟随读取。利用前提是文件系统写权限（非纯 MCP 调用攻击面），与 DSN_6 §6.5 一致；未来可加 `filepath.EvalSymlinks` 深度校验（qa P2 建议）
