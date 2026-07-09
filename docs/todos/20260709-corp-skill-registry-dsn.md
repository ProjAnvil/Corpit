---
id: "20260709-corp-skill-registry-dsn"
title: "DSN_33 Corp 级技能注册表 + 跨 Provider 渐进披露 + Workspace 清理迁移（实施）"
status: review
assignee: qa
priority: P1
created: "2026-07-09"
updated: "2026-07-10"
tags: [skill-system, dsn-33, multi-agent, provider-abstraction, migration, mcp]
depends_on: ["DSN_24", "DSN_32", "DSN_6", "DSN_7"]
---

# DSN_33 Corp 级技能注册表 + 跨 Provider 渐进披露 + Workspace 清理迁移

## 背景

DSN_33（`docs/design/DSN_33_corp_skill_registry.md`）已 **Lead 审计通过**（2026-07-09）。本 TODO 推进其实施。
DSN_33 是三份既有设计的**一次性收敛落地**：

- **DSN_24**：已设计但从未实施的 `skills`/`agent_skills`/`skill_role_defaults` 三表 + `AuthorizeAndFilter` 校验管线 → 本期**原样实施**；
- **DSN_32**：验证过的"新增 Go MCP 工具 + 配套 Skill 文件"架构范式 → 本期把它反过来用在"技能系统本身"，实现渐进式披露（对齐 agentskills.io 三层：discovery/activation/execution），替代 `buildSkillsLayer` 全量拼 system prompt 的旧方式；
- **DSN_6**：现存 `~/.corpit/corps/{corp}/agents/{name}/skills/*.md` 散落文件 → 本期一次性安全迁入注册表并清理（用户硬需求：不能新旧两套并存）。

跨 provider 一致性靠工具（经现有 `ToolRegistry`/`AsProviderTools` 注入五个 provider），**明确排除** provider 原生技能挂载、agent 自主写技能、外部 Hub 对接、技能包 Bundle（见 DSN_33 §3）。

## 设计依据

`docs/design/DSN_33_corp_skill_registry.md`（审计通过版）。关键约束：

- **数据模型零新增**：完全复用 DSN_24 §5 三表；仅 Go 结构体非破坏性加字段（`agent.SkillContent` 加 `Description`；`SkillCandidate` 加 `ResourcePath`）。
- **渐进披露**：system prompt 只保留 Level 0 索引（name+description），正文/子文件改由 `corpit_skill_view` 按需返回。
- **多 agent 分发复用 RBAC**：`corpit_grant_skill`（需调用者自己已持有）+ `corpit_promote_skill`（默认仅 VP/CEO）；不新造权限模型。
- **清理安全优先于彻底**：先比对 content_hash、不一致不删、先备份再删、marker 幂等、备份目录永久保留。

## ⚠️ Lead 审计更正项（engineer 必读，以现状代码为准，勿照抄 DSN 旧编号）

1. **迁移版本号冲突**：DSN_33 §10 / DSN_24 §5 写的"`ddlCorpV11`/`ddlV12`"是设计起草时的旧编号，现已被 DSN_27 占用。现状（已核实 `internal/storage/migrations.go`）：
   - 单库序列 `migrations` 当前最高 Version 12（= `ddlCorpV12`，DSN_27 decision_records）
   - corp 序列 `corpMigrations` 当前最高 Version 12（= `ddlCorpV12`）
   - **三表正确编号 = `ddlCorpV13`**（corp 数据，命名沿用 ddlCorp 前缀），按现有 `ddlCorpV11`/`ddlCorpV12` 的**双注册模式**同时挂到单库序列 Version 13 + corp 序列 Version 13。
2. **ActionType 无需新增**：`ActionAssign`/`ActionUpdate` 已存在于 `permission.go`（已核实）。§7.2 只需新增 `ResourceSkill = "skill"` 枚举值 + `defaultPermissions` 矩阵补一行，**不要重复定义** ActionType。
3. **`CorpManager.GetCorpName` 不存在**（DSN_32 §12.2 已踩过）：取 corp 名用 `CorpManager.GetCorp(ctx, corpID).Name`。

## Kanban 看板

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
    b2[P2-P5 Batch2: T5-T9 注入+工具+迁移+测试]@{ priority: High }
    qa[QA: 三档验收 A编译测试 B安全扫描 C回归 + live 端到端迁移]
  blocked[阻塞]
  done[已完成]
    b1[P0+P1 Batch1: T1-T4 数据层+权限+SkillRegistry 核心]@{ priority: Very High }
```

## 子任务

> 依赖链：T1(DDL) → T2(repo) → T4(registry)；T3(permission) → T4；T4 → T5/T6(注入) / T7(工具) / T8(迁移)；T9(测试)伴随各 T。
> 全部改动在 `internal/`（后端），**无前端、无 API 路由**（DSN_33 §10 明确）。

### P0 — 数据层与权限（依赖根）

#### [x] T1：migrations.go 落地三表 DDL（DSN_24 §5 + 上方更正项 1）

- [x] 新增 `const ddlCorpV13`：`skills` / `agent_skills` / `skill_role_defaults` 三表（DDL 照 DSN_24 §5.1-5.3，含索引与 `UNIQUE` 约束：`UNIQUE(corp_id,name,source)` / `UNIQUE(agent_id,skill_id)` / `UNIQUE(skill_id,org_level)`）
- [x] 单库序列 `migrations` 末尾追加 `{Version: 14, SQL: ddlCorpV13}`（注释 `// skills registry (DSN_24/DSN_33)`）—— **偏离说明**：todo 原写 Version 13，但单库序列 Version 13 已被 `ddlGlobalV4` 占用（DSN_32），实际用 Version 14；corp 序列 Version 13 无冲突，照原计划。
- [x] corp 序列 `corpMigrations` 末尾追加 `{Version: 13, SQL: ddlCorpV13}`
- [x] `file_path` 列语义扩展（DSN_33 §9）：可以是 `.md` 文件（单文件技能）或目录（含 `SKILL.md` + 子文件）——仅文档/注释约定，不改 DDL

#### [x] T2：skill_registry_repo.go（DSN_24 §5 + DSN_33 §6.1 新增 `ListGranted`）

- [x] 新建 `internal/storage/repository/skill_registry_repo.go`：DSN_24 §4.2/§5 定义的 `SkillRegistryRepo`（upsert skill / 查 enabled / 写 agent_skills / 写 skill_role_defaults / IsGranted 等）
- [x] 新增 `ListGranted(ctx, agentID)`（DSN_33 §6.1）：`IsGranted` 的批量枚举版本，返回该 agent 全部已授权 skill 的 `{name, description, ...}`，**只读查询，不改 DDL**
- [x] `content_hash`（SHA256 前 16 字节 hex）读写

#### [x] T3：permission.go 新增 ResourceSkill（DSN_33 §7.2 + 上方更正项 2）

- [x] `ResourceType` 枚举追加 `ResourceSkill ResourceType = "skill"`（现有 Task/Room/Agent/Memory/Artifact/Permission/File 之后）
- [x] `defaultPermissions` 矩阵补 `ResourceSkill` 行（DSN_33 §7.2 表）：
  - CEO：assign ✅ / update ✅
  - VP：assign ✅（本部门）/ update ✅（仅 Manager/IC 级别）
  - Manager：assign ✅（仅直接下属）/ update ❌
  - IC：assign ❌ / update ❌
- [x] 「本部门/仅直接下属」范围校验复用 `OrgManager.GetSubordinates`/`GetReportingChain`（DSN_4 既有），不新增组织查询

### P1 — 引擎 SkillRegistry 核心（依赖 T1/T2/T3）

#### [x] T4：skill_registry.go（DSN_24 §4.2/§4.3/§7 + DSN_33 §5.2/§6/§7）

新建 `internal/engine/skill_registry.go`，含：

- [x] `SkillRegistry` 结构体（持有 `SkillRegistryRepo` + `PermissionManager` + `OrgManager`）
- [x] `Sync(ctx, corpID)`：扫描 workspace + 外部 skill，upsert `skills` 表、更新 `content_hash`（DSN_24 §6 Q1）
- [x] `AuthorizeAndFilter(ctx, agentID, candidates)`（DSN_24 §4.3 校验管线）：按 `agent_skills` + `skill_role_defaults` 过滤出该 agent 可用技能
- [x] `ListGranted(ctx, agentID)` → 委托 repo（Level 0 discovery 数据源）
- [x] `IsGranted(ctx, agentID, name)` → 委托 repo
- [x] `ReadContent(ctx, name, subPath)`（DSN_33 §6.2）：区分单文件技能 / 目录技能；**Level 2 路径安全**——`filepath.Clean` + 前缀校验确保解析结果仍在该 skill 的 `ResourcePath` 内，拒绝 `../` 逃逸；单文件技能传非空 `path` 直接报错
- [x] `Grant(ctx, targetID, skillName, callerID)`：写 `agent_skills`（`granted_by=callerID`）
- [x] `Promote(ctx, skillName, orgLevel, callerID)`：写 `skill_role_defaults`
- [x] 可疑指令检测 / 内容大小上限复用 DSN_24 §6 Q3/Q4 约定

### P2 — 注入改造（依赖 T4）

#### [x] T5：prompt.go 改造 buildSkillsLayer + SkillContent 加字段（DSN_33 §6.3）

- [x] `agent.SkillContent` 新增 `Description string` 字段（现有 `Name`/`Content` 不变，非破坏性）
- [x] `buildSkillsLayer` 改为只输出 Level 0 索引：标题 + 引导文案（"call `corpit_skill_view(name)` when a task matches"）+ `**{name}** — {description}` 列表；**不再拼接 `Content` 正文**

#### [x] T6：engine.go bootAgent 改造（DSN_33 §5.2 + §8.4 兜底）

- [x] `LoadSkills` 后经 `SkillRegistry.AuthorizeAndFilter` 过滤
- [x] 只传 Level 0 索引（`WithSkills` 只给 name+description）；完整 `Content` 缓存在 engine 侧供 `corpit_skill_view` 按需读取（§6.2）
- [x] **冲突兜底兼容**（§8.4）：workspace `skills/` 目录清理后若仍有残留 `.md`（冲突未迁走的），走原始 `LoadSkills` 兜底加载，绕开注册表，保证 agent 能力不倒退，并 WARN 日志

### P3 — MCP 工具（依赖 T4）

#### [x] T7：tools_skill.go 新增 4 工具（DSN_33 §6.1/§6.2/§7.1）

新建 `internal/mcp/tools_skill.go`（风格对齐 `tools_agent.go` / DSN_32 的 `tools_python.go`），含：

- [x] `corpit_skills_list`（Level 0）：无参，返回 `{name, description}` 列表（不含正文）
- [x] `corpit_skill_view(name, path?)`（Level 1/2）：先 `IsGranted` 鉴权，未授权报错；`ReadContent` 返回正文/子文件
- [x] `corpit_grant_skill(skill_name, target_agent_id)`：先校验调用者自己 `IsGranted`，再 `PermissionManager.Check(ResourceSkill, ActionAssign)`，通过则 `Grant`
- [x] `corpit_promote_skill(skill_name, org_level)`：`PermissionManager.Check(ResourceSkill, ActionUpdate)`，通过则 `Promote`
- [x] 注册接入 `registerAllTools()`（确认 `registerSkillTools` 被调用）

### P4 — 迁移清理（依赖 T1/T2/T4）

#### [x] T8：skill_migration.go + StartWithCorpID 接入（DSN_33 §8）

新建 `internal/engine/skill_migration.go`：

- [x] `migrateSkillRegistry(ctx, corpID)`（DSN_24 §8.2）：登记 + 默认授权
- [x] `cleanupLegacySkillFiles(ctx, corpID)`（DSN_33 §8.2-8.5），对每个 agent workspace `skills/*.md`：
  - a. 计算 content_hash，与 `skills` 表 `(corp_id, name, source='workspace')` 行比对
  - b. 一致 → 备份到 `~/.corpit/corps/{corp}/.skills_migration_backup/{agentName}/{file}` → 删除原文件
  - c. 不一致（同名不同内容冲突）→ **不删除**，写审计 `skill.migration_conflict`（含双方 agent 名+skill 名）
  - d. I/O 错误 → **不删除**，写审计 `skill.migration_error`，继续下一个
- [x] marker 文件 `~/.corpit/corps/{corp}/.skills_workspace_cleaned`（JSON：migrated_at + version=1）保证幂等
- [x] `Engine.StartWithCorpID` 接入（agents 循环之前）：`migrateSkillRegistry` → 查 marker → 不存在则 `cleanupLegacySkillFiles` → 写 marker
- [x] 备份目录 `.skills_migration_backup/` **永久保留**（唯一回滚手段，不自动清理）

### P5 — 测试（伴随各 T）

#### [x] T9：单测覆盖（DSN_33 §11 重点清单）

- [x] `skill_registry_test.go`：`AuthorizeAndFilter` 过滤、`ReadContent` 路径安全、`Grant`/`Promote` 权限分支
- [x] `skill_migration_test.go`（**核心，迁移误删是高风险项**）：
  - `TestCleanupLegacySkillFiles_HashMatch_BackupAndDelete`
  - `TestCleanupLegacySkillFiles_HashConflict_KeepsOriginal`
  - `TestCleanupLegacySkillFiles_Idempotent_MarkerSkips`
  - I/O 错误不删除、备份内容原样
- [x] `tools_skill_test.go`（DSN_33 §11）：
  - `TestSkillsList_OnlyLevel0Fields`（返回不含正文）
  - `TestSkillView_RequiresAuthorization`（未授权报错）
  - `TestSkillView_PathTraversalRejected`（Level 2 `../` 被拒绝）
  - `TestGrantSkill_RequiresOwnGrantFirst`（调用者未持有则失败）
  - `TestGrantSkill_PermissionDenied`（IC grant 被拒并审计）
  - `TestPromoteSkill_ManagerDeniedByDefault`

## 验收标准（QA）

### A. 编译与单测（DSN_33 §11）

- [ ] `go build ./...` exit 0；`go vet ./...` 无警告
- [ ] `go test ./internal/engine/... ./internal/mcp/... ./internal/storage/repository/... ./internal/agent/...` 全绿
- [ ] `go test -race ./internal/engine/... ./internal/mcp/...` 无 race（SkillRegistry 并发读写）
- [ ] §11 grep 验证全部命中（三表 DDL / 4 工具 / ResourceSkill / cleanupLegacySkillFiles）

### B. 同族安全扫描（DSN_32 经验，必扫）

- [ ] **路径穿越**：`corpit_skill_view` 的 `path` 参数含 `../` / 绝对路径 / symlink 逃逸全被拒（`ReadContent` 前缀校验）
- [ ] **注入面**：grant/promote 的 `skill_name`/`target_agent_id`/`org_level` 不存在 SQL 注入（用参数化查询）；skill_name 必须先在 `skills` 表注册，无法凭空发明名字绕过审计
- [ ] **越权**：IC 调 grant、Manager 调 promote 默认被拒并审计；grant 前校验调用者自己 `IsGranted`
- [ ] **迁移误删**：hash 冲突 / I/O 错误 / marker 已存在 三场景下原文件均在（单测断言 + 抽查备份目录）

### C. 回归（DSN_33 G5 向后兼容）

- [ ] `TestBootAgent_*` 回归：迁移后注入的 Level 0 索引名单与升级前 agent 可见技能集合一致（不丢技能）
- [ ] provider 层零改动（确认 `internal/provider/*.go` diff 为空）

## 派发策略（Lead 决策）

- **单 engineer 串行**（不并行多 engineer）：全部改动集中在 `internal/engine` + `internal/mcp`，同包并发改 `engine.go`/`skill_registry.go` 易冲突。
- **分两批次**（降低单次 dispatch 被截断的风险，DSN_32 经验）：
  - **Batch 1（P0+P1，T1-T4）**：数据层 + 权限 + SkillRegistry 核心 —— 所有依赖根，先稳。完成后 qa 快速验证核心可编译可测。
  - **Batch 2（P2-P5，T5-T9）**：注入改造 + MCP 工具 + 迁移清理 + 全套测试。
- Batch 1 通过后再开 Batch 2；若 Batch 1 暴露 DSN 设计缺陷，回到 designer/lead 修订而非硬推 Batch 2。
- 完成后派 `corpit-qa` 做完整验收（A+B+C），迁移清理建议 live 端到端抽查（参考 DSN_32 live 验收范式，用隔离 `CORPIT_HOME` 真实跑一遍迁移）。

## 备注

### 设计阶段记录（审计追溯，保留）

- DSN_33 初稿由 Lead 代笔撰写——`corpit-designer` 连续 4 次因基础设施网络故障（`net::ERR_CONNECTION_CLOSED`，期间 GitHub 同步故障）无法完成 dispatch，穿插的极简连通性测试均秒成功，判定为环境问题而非任务问题，按"连续失败不无脑重试"原则切换为 Lead 直笔。用户后续可要求 `corpit-designer` 复核/精修。
- 用户追加硬需求：做 corp 级共享注册表则 `.corpit` 下现存 workspace skill 文件**必须一次性清理干净**，不能新旧两套同时留着（DSN_33 §8 据此设计）。
- Lead 审计通过结论：方向（工具化渐进披露而非 provider 原生挂载）合理且与 DSN_32 范式一致；架构遵循 Clean Architecture；数据模型零新增复用 DSN_24；风险（迁移误删）缓解到位；唯一需更正的是迁移版本号旧编号（见上方「Lead 审计更正项」）。
