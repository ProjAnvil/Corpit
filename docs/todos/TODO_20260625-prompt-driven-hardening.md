---
id: "20260625-prompt-driven-hardening"
title: "Prompt 软约束硬化：沙箱接入 / Skill 注册化 / 行为 guard"
status: in-progress
assignee: lead
priority: P0
created: "2026-06-25"
updated: "2026-06-25"
tags: [security, sandbox, permission, skill, enforcement, prompt-driven]
depends_on: []
---

# Corpit TODO — 2026-06-25 — Prompt 软约束硬化（Prompt-Driven Hardening）

> **如何使用本模板**
> 1. 本文档基于 2026-06-25 的全量源码审计，将仍依赖 Prompt / CLI 软约束的安全机制提升到代码硬逻辑。
> 2. 写之前已扫描源码（见下方"源码核实清单"），所有"现状"均带 `文件:行号` 证据，非凭印象。
> 3. 状态标记规则见末尾"状态约定"。
> 4. **继承关系**：本 TODO 接续 [[TODO_20260410-deterministic-enforcement]] —— 04-10 的 P0-1(MCP 权限)、P1-1(ResourceFile 映射) 已在源码中落地，但其 **P0-2(沙箱接入) 实际未完成**（退化为 zone→CLI allowed-dirs 折中），由本 TODO 的 P0-1 接续；Skill 注入问题为本次新发现，04-10 未覆盖。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。

```mermaid
kanban
  todo[待办]
    task_p1_2[P1-2: 行为约束 code 兜底（invite 部门/限流）]@{ priority: High }
    task_p2_1[P2-1: prompt.go 安全约束与行为规范分离]@{ priority: Medium }
  inprogress[进行中]
    task_p1_1[P1-1: Skill 系统注册化与注入管控（DSN 通过，排队 P0-1 后实施）]@{ priority: High }
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: 沙箱通电 ✅ AC1-18 全达成（真实 curl|sh deny）]@{ priority: Very High }
    task_p2_2[P2-2: 同步 04-10 TODO 状态 + 更新 DESIGN.md ✅]@{ priority: Medium }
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

2026-06-25 用户发起审计：盘点 Corpit 中哪些机制（沙箱、权限、skill、MCP、tool 调用）是 prompt 驱动的、本应硬编码。审计结论按 enforcement layer 三档分类：

**实测基准（2026-06-25 源码核实）**：

| 机制 | 性质 | 证据 |
|------|------|------|
| 权限 RBAC（resource/action） | ✅ code-enforced | `permission.go:105` Check() deny-first；`checkToolPermission` 真实调用 `server.go:228,490`；`WithPermission` 包裹 `task_tools.go:29,57,83,168` |
| MCP 工具暴露与管控 | ✅ code-enforced | `tool_permissions.go:18` toolPermissionMap 映射 18 工具 |
| 危险工具人工审批（supervised） | ✅ code-enforced（仅 supervised） | `claude.go:121-123` CanUseTool 回调；`engine.go:518` RequestApproval |
| ResourceFile → CLI 工具禁用 | 🟡 半硬编码（粗粒度） | `engine.go:606` computeDisabledBuiltins 只能整体禁 Bash/Edit/Write |
| 沙箱策略引擎 | ❌ **死代码** | `sandbox.go:162` Evaluate() 574 行完整实现，**零生产调用点**；仅 `InitAgentPolicy` + `ListTrustedZones`(engine.go:533) 被调用 |
| Skill 系统 | ❌ 纯 prompt 注入 | `skill_scanner.go:93` GetSkillContent → `prompt.go:152` buildSkillsLayer 直接拼 system prompt，无注册/无校验/无审计 |
| 协作行为规则 | ❌ 纯 prompt | `prompt.go:218-240` [PASS]/不主动 invite/任务生命周期，无 code 兜底 |

**核心问题**：沙箱层（P0）是"写了引擎却没通电"的伪硬编码——这是最危险的；Skill（P1）是彻底的 prompt-driven；二者共同构成 prompt 注入与越权面。

---

## 源码核实清单（填条目前必做）

本审计已执行的核实命令，可在条目开工前复跑确认状态未退化：

```bash
# 1. 确认 SandboxManager.Evaluate 的真实调用点（应为 0 生产调用）
grep -rn "\.Evaluate(\|SandboxManager\." --include="*.go" internal/ | grep -vE "_test|sandbox.go:"

# 2. 确认权限检查是否接通执行路径（应有 server.go + task_tools 调用点）
grep -rn "checkToolPermission\|WithPermission" --include="*.go" internal/ | grep -v _test

# 3. 确认 Skill 是否纯 prompt 注入（应只见 prompt builder 拼接）
grep -rn "SkillContent\|WithSkills\|buildSkillsLayer\|GetSkillContent" --include="*.go" internal/ | grep -v _test

# 4. 确认审批回调仅在 supervised 模式挂载
grep -rn "PermissionMode\|CanUseTool\|ToolApprovalCallback" --include="*.go" internal/ | grep -v _test

# 5. 确认核心 enforcement 文件规模（判断真实实现 vs stub）
wc -l internal/engine/sandbox.go internal/engine/permission.go internal/mcp/server.go internal/agent/prompt.go

# 6. 确认默认权限模式（应为 acceptEdits，CLI 自动批准 CWD 编辑）
grep -n "PermissionModeDefault\|PermissionModeAcceptEdits\|acceptEdits" internal/config/config.go internal/provider/claude.go
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时安全洞：安全机制已实现但因未接入执行路径而形同虚设，Agent 可执行超出策略的操作。

### [x] P0-1: SandboxManager.Evaluate() 接入执行路径（沙箱引擎通电） ✅ FIXED (2026-06-25)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/sandbox.go`（574 行，完整实现）
  - 已实现部分：`Evaluate()`(`sandbox.go:162`) 完整覆盖文件读/写/删、命令风险分级(`ClassifyCommand:467`，含 rm/sudo/curl 等危险命令)、网络主机白/黑名单(`evaluateNetwork:341`)；`InitAgentPolicy`(`:103`) 按角色建默认 zone
  - **缺失部分**：`Evaluate()` 在全项目 **零生产调用点**（核实命令 #1 仅返回 `InitAgentPolicy` 与 `ListTrustedZones`）
  - 当前替代：`engine.go:533` 把 TrustedZones 转 Claude CLI `allowed-dirs` 下发；`engine.go:606` computeDisabledBuiltins 按 ResourceFile 权限整体禁用 Bash/Edit/Write（粗粒度）
- **影响**：
  1. 默认权限模式 `PermissionModeAcceptEdits`（`config.go:59`）下，未禁 Bash 的角色（Manager/VP/CEO）执行 `rm -rf /`、`curl | sh`、`git push --force` 等命令**无任何风险拦截**——ClassifyCommand 该拦的全部放行
  2. 网络出站策略（`AllowOutbound`、主机白名单）完全不起作用
  3. 文件越界仅靠 CLI allowed-dirs，无 Corpit 自有校验
- **根因**：`sandbox.go` 随 [[TODO_20260407-sandbox-permission]] 实现到 P0-2（评估引擎）后止步；[[TODO_20260410-deterministic-enforcement]] 的 P0-2 计划接入但未真正完成，退化为 CLI 折中
- **目标**：
  1. 在 tool 执行路径接入 `Evaluate()`，按 `SandboxDecision` 执行 allow / deny / audit
  2. **覆盖两种权限模式**：不能仅依赖 supervised 的 CanUseTool 回调（`claude.go:121` 仅 supervised 挂载），默认模式也必须拦截 Bash 命令、文件写、网络
  3. 命令链拦截：`ClassifyCommand` 已支持管道/&&/; 取最高风险，接入后对 Bash 工具的 `command` 入参强制分级
  4. 拦截点设计需评估（**本条需先出 DSN**）：
     - 方案 A：provider 层在所有模式挂统一 pre-exec hook（不依赖 CanUseTool）
     - 方案 B：MCP 层拦截（但 Bash/Read/Write 是 CLI 内置工具，不经 MCP bridge，需另寻接入点）
- **验收标准**：
  - 默认模式（非 supervised）下，CEO/Manager agent 执行 `rm -rf` 类危险命令被 `Evaluate()` 拦截并返回 deny（核实命令 #1 出现 ≥1 个 `.Evaluate(` 生产调用点）
  - `curl`/`wget` 等危险网络命令默认 deny，除非 `AllowOutbound=true` 且主机在白名单
  - 越界文件写入（zone 外路径）被 deny
  - `go test ./internal/engine/... ./internal/provider/...` 新增测试覆盖默认模式拦截，全部通过
  - 拦截事件记入审计日志（复用 `engine/audit.go`）
- **文件变更**（预估，以 DSN 为准）：
  - `internal/engine/engine.go`：bootAgent / CreateAgentRuntime 接入 Evaluate 调用
  - `internal/provider/claude.go` 或 `provider.go`：pre-exec 拦截 hook（默认模式生效）
  - 可能新增 `internal/engine/sandbox_enforcer.go` 统一调用点
- **前置**：⚠️ 需先出 **DSN_{N}_sandbox_enforcement.md**（涉及跨包执行路径改动 + 默认模式行为变更，影响面大）

---

## P1 — 核心差异化功能缺口

> P1 = 安全机制缺失或仅 prompt 驱动，导致核心安全边界无法由代码兑现，存在 prompt 注入面。

### [~] P1-1: Skill 系统注册化与注入管控

- **实际现状**（源码核实）：
  - 文件：`internal/config/skill_scanner.go`（212 行）、`internal/agent/prompt.go`（285 行）
  - 已实现部分：`ExternalSkillScanner.GetSkillContent`(`skill_scanner.go:93`) 读 skill 文件内容；`WorkspaceManager.LoadSkills`(`workspace.go:87`) 加载 workspace skill
  - **缺失部分**：skill 内容经 `engine.go:415-435` → `builder.WithSkills` → `prompt.go:152` `buildSkillsLayer` **直接拼接进 system prompt 文本**，**无注册表、无权限映射、无内容校验、无大小限制、无来源审计**
- **影响**：
  1. 任何 skill 文件内容（含外部 `SourceClaude` 扫描来的）可无校验注入任意 agent 的 system prompt = prompt 注入面
  2. skill 是"知识文本"而非"可调用能力"——agent 无法真正执行 skill，只能"被告知"，与"硬编码能力"目标不符
  3. 无法按角色限制哪些 skill 可见
- **根因**：Skill 从设计之初即定位为 prompt 注入（Layer 3），未建立注册与管控层
- **目标**：
  1. Skill 注册表：记录每个 agent 可用的 skill 列表（agentID → skillIDs），支持按角色默认分配
  2. 注入前校验：skill 必须在注册表中且 agent 有权，方可注入；未注册 skill 不注入
  3. 内容安全：skill 内容大小上限、可疑指令检测（基础）
  4. 审计：记录哪个 skill 注入了哪个 agent 的 prompt
  5. （可选）将部分 skill 从"纯知识注入"升级为"可触发的代码能力"——需评估必要性
- **验收标准**：
  - 未在注册表中的 skill 文件不会被注入 system prompt
  - IC 角色 agent 无法看到仅限 CEO 的 skill
  - skill 内容超过阈值被拒绝注入并记录
  - `go test ./internal/config/... ./internal/engine/...` 覆盖注册/权限/大小校验
- **文件变更**（预估）：
  - `internal/storage/repository/`：新增 skill 注册表 repo（可能含 `agent_skills` 表）
  - `internal/config/skill_scanner.go`：注入前查询注册表
  - `internal/engine/engine.go:415-435`：按注册表过滤
  - DB 迁移：`internal/storage/migrations.go`
- **前置**：⚠️ 需先出 **DSN_{N}_skill_registry.md**（数据模型变更 + 注入流程改造）

---

### [ ] P1-2: 行为约束 code 兜底（关键写操作限流）

- **实际现状**（源码核实）：
  - 文件：`internal/agent/prompt.go:229`、`internal/mcp/tool_permissions.go`
  - 已实现部分：`corpit_invite_agent` 已有 RBAC（`toolPermissionMap` 映射 `room:update`，IC 默认无）——**"谁能 invite"已被 P0-1(04-10) 覆盖**
  - **缺失部分**（仍纯 prompt）：
    1. `prompt.go:229` "Do NOT proactively invite" —— 仅 prompt，无频率/触发限制
    2. ~~invite 的同部门约束~~ ✅ **已完成**（`tools_chat.go:183-189`，IC 跨部门 invite 返回 error；2026-06-25 P2-2 核实）
    3. create_room / transition_phase / invite 的滥用**无限流** ← 唯一剩余缺口
- **影响**：~~跨部门 invite~~（已封堵）；agent 忽略 prompt 仍可批量建房 / 超量 invite，耗尽资源
- **目标**：
  1. ~~`corpit_invite_agent` handler 增加同部门检查（IC 角色）~~ ✅ 已完成（`tools_chat.go:183-189`）
  2. 关键写操作（invite/create_room/transition_phase）增加限流（每 agent 每窗口次数上限）← **唯一剩余**
- **验收标准**：
  - ~~IC 邀请跨部门 agent 返回权限拒绝~~ ✅ 已达成（`tools_chat.go:189`）
  - 单 agent 短时间内超量 invite/create_room/transition_phase 被限流拒绝并审计
  - `go test ./internal/mcp/...` 覆盖限流场景
- **文件变更**：
  - `internal/mcp/tools_chat.go`（或对应 invite handler）：部门检查 + 限流
  - 可能复用 `internal/mcp/ratelimit.go`
- **前置**：无需独立 DSN（单点改动，验收清晰），但限流阈值需在 design-review 时定

---

## P2 — 完整性与体验

> P2 = 影响可维护性与文档准确性，不直接阻塞安全。

### [ ] P2-1: prompt.go 安全约束与行为规范分离

- **实际现状**（源码核实）：
  - 文件：`internal/agent/prompt.go:189-278` `buildGuidelinesLayer`
  - 问题：Layer 5 把"安全约束"（如 `:237` "Stay within your authorized permissions"）与"行为风格"（`[PASS]`、不主动 invite、任务生命周期）混写。前者已有 code 兜底（A 档），prompt 中属冗余；后者无 code 兜底，prompt 是唯一来源。混写易误导维护者以为所有约束都有 code 保证
- **目标**：
  1. 将 Layer 5 拆为「行为风格指南」（可留 prompt）与「安全边界声明」（标注：实际由代码强制，此处仅 UX 提示）
  2. 在 prompt 注释或 DESIGN.md 中明确：哪些约束 code-enforced、哪些 prompt-only
- **验收标准**：
  - `prompt.go` guidelines 结构清晰分层
  - DESIGN.md 含"约束执行层归属"对照表（code vs prompt）
- **文件变更**：`internal/agent/prompt.go`、`docs/DESIGN.md`

---

### [x] P2-2: 同步 04-10 TODO 状态 + 更新 DESIGN.md ✅ FIXED (2026-06-25)

- **实际现状**（源码核实）：
  - [[TODO_20260410-deterministic-enforcement]] 所有条目标记 `[ ]`，但 P0-1(MCP 权限)、P1-1(ResourceFile→computeDisabledBuiltins)、P2-2(Runtime.Permissions 清理) 实际**已在源码落地**
  - 状态滞后导致看板失真，易引发重复工作
- **目标**：
  1. 核实 04-10 每条实际状态，将已完成项标记 `[x]` 并附 FIXED 日期
  2. 未完成项（P0-2 沙箱、P1-2 QuerySync opts、P2-1 部分行为 guard）标注"由 TODO_20260625 接续"或保留
  3. 更新 `docs/DESIGN.md` 沙箱/权限章节，反映 Evaluate 未接入的真实状态（避免文档与代码不符）
- **验收标准**：
  - 04-10 TODO 状态与源码一致
  - DESIGN.md 不再声称沙箱 Evaluate 已生效
- **文件变更**：`docs/todos/TODO_20260410-deterministic-enforcement.md`、`docs/DESIGN.md`

---

## P3 — 长期生态与优化

> P3 = 不阻塞当前，但影响架构清晰度与扩展性。

### [ ] P3-1: 统一 tool-execution 拦截中间件

- **实际现状**（源码核实）：权限/沙箱/审计拦截散落多处——`server.go:228`(handleToolsCall)、`server.go:490`(bridgeHandler)、`task_tools.go` WithPermission、`engine.go:606` computeDisabledBuiltins。P0-1 接入沙箱后将再加一处，分散加剧
- **目标**：抽取统一 tool-execution middleware，单一拦截链 `permission → sandbox → ratelimit → audit → execute`
- **验收标准**：所有 tool 调用经单一中间件，拦截逻辑集中可测
- **前置**：依赖 P0-1 完成后重构

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 沙箱通电** | P0-1 | `Evaluate()` 接入执行路径，默认模式危险命令被拦截；`go test ./internal/engine/... ./internal/provider/...` 通过 |
| **M1: 注入面收敛** | P1-1, P1-2 | Skill 注册化、行为约束有 code 兜底；`go test ./internal/config/... ./internal/mcp/...` 通过 |
| **M2: 文档与清理** | P2-1, P2-2 | prompt 分层清晰、04-10 状态同步、DESIGN.md 准确 |
| **M3: 架构优化** | P3-1 | 统一拦截中间件落地 |

---

## 实施顺序

```
P2-2(先同步 04-10 状态，避免重复) ──→ P0-1(沙箱通电，需先出 DSN)
                                      ↓
                                 P1-1(Skill 注册，需先出 DSN) ──┐
                                 P1-2(行为 guard) ──────────────┤
                                      ↓                         ↓
                                 P2-1(prompt 分层) ──→ P3-1(统一中间件)
```

---

## 不变量 (Invariants) — 修复后保证

修复完成后，以下约束将由代码硬逻辑保证，不依赖 Prompt：

1. **任意权限模式下，危险命令（rm -rf / curl|sh / git push --force 等）被拦截** — Evaluate 接入执行路径（P0-1）
2. **网络出站受主机白/黑名单约束** — evaluateNetwork 生效（P0-1）
3. **文件写入受信任区域限制**（Corpit 自有校验，不仅靠 CLI）（P0-1）
4. **未注册 skill 不注入 system prompt** — 注册表强制（P1-1）
5. **IC 无法邀请跨部门 agent** — 同部门检查（P1-2）
6. **关键写操作受限流** — invite/create_room（P1-2）
7. **prompt 与 code 约束归属清晰可查** — DESIGN 对照表（P2-1/P2-2）

---

## 附：关键文件索引

| 文件 | 行数 | 说明 | 状态 |
|------|-----:|------|------|
| `internal/engine/sandbox.go` | 574 | 沙箱策略引擎（Evaluate 完整但未接入） | ⚠️ 死代码（P0-1） |
| `internal/engine/permission.go` | 206 | 权限 RBAC（Check deny-first） | ✅ 已接通 |
| `internal/mcp/tool_permissions.go` | 60 | MCP 工具权限映射（18 工具） | ✅ 已接通 |
| `internal/mcp/server.go` | 537 | MCP Server + bridge（含权限检查调用） | ✅ 权限已接 |
| `internal/agent/prompt.go` | 285 | 五层 system prompt（含 skill 注入层） | ⚠️ Skill 注入无管控（P1-1）/ 分层混乱（P2-1） |
| `internal/config/skill_scanner.go` | 212 | Skill 扫描与内容读取 | ⚠️ 无注册/校验（P1-1） |
| `internal/engine/engine.go` | 1210 | Engine 主文件（bootAgent/computeDisabledBuiltins） | ⚠️ 沙箱仅转 allowed-dirs（P0-1） |
| `internal/provider/claude.go` | — | ClaudeProvider（CanUseTool 仅 supervised） | ⚠️ 默认模式无拦截 hook（P0-1） |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 ✅ FIXED (YYYY-MM-DD) |
| ⚠️ | 存在代码，但质量/完整性/接线不达标 |
| ❌ | 完全未实现 / 纯 stub / 死代码 |
| ✅ | 完整实现且接通执行路径，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- 验收标准必须**可测量**（测试名、`grep` 输出、`go test` 结果），不写"功能正常"
- 涉及跨包/数据模型/执行路径变更的条目，必须标注"需先出 DSN"
