# DSN_39 技能装配机制：内置软技能 + 角色默认不可拆卸 + 装配台

> 状态：已实施（本 DSN 与实施同批落地）。
> 依赖：DSN_24、DSN_33（已实施）、DSN_34（**部分取代**，见 §2）。
> 前端设计规范：UIUX 出品的《技能装配台设计规范 v1.0》已并入 §8 摘要，组件级细节以该规范为准。

## 1. 背景与需求

DSN_33 落地了 corp 级技能注册表与渐进披露，但技能只有两个来源（workspace / claude），且全部要求"有人手写了技能文件"——新用户开箱没有任何内置技能；`agent_skills` 只有授权语义，没有"默认/不可拆卸"语义；grant/revoke 完全没有 HTTP API，用户无法在前端把技能装配到 agent 身上。

本次需求（用户原话归纳）：

1. **内置软技能**：随二进制分发一批"软实力"技能（如发散思维），开箱即用。
2. **装配机制**：某些角色（如产品经理）自带默认技能且**不可拆卸**（pinned）；其他技能用户可在前端**拖拽装配**到任意 agent，也可拆卸。
3. **统一管理界面**（装配台）：一个地方管理全公司的技能→agent 装配关系。

## 2. 与 DSN_34 的关系（继承与偏离）

DSN_34 设计了 `bundled` 第三来源但未实施。本 DSN **继承**其三项核心决策：

- `skills.source` CHECK 扩容为 `('workspace','claude','bundled')`，走标准表重建迁移（SQLite 无法 ALTER CHECK），迁移 SQL 直接沿用 DSN_34 §10。
- 同名跨来源优先级 `workspace > claude > bundled`（`GetSkillByName` 排序扩展）。
- 技能包目录 `internal/skills/bundled/<name>/SKILL.md`，`go:embed` 打包。

**偏离**两点（均有明确理由）：

1. **不做磁盘落地（materialize），改为 embed 直读**。DSN_34 的 `~/.corpit/skills/` 落地 + 哈希清单机制服务于"用户可编辑内置技能"；但本期的内置技能定位是**系统管理的角色默认值（pinned，不可拆卸）**——运行时可被用户改写的文件与"系统管理的默认"语义直接冲突（用户改了磁盘文件，pinned 授权却仍指向它，心智模型破碎）。embed 直读保证 pinned 技能内容与二进制版本严格一致，且免除全局可变状态、测试无需隔离 `~/.corpit`（对照记忆：LadyM 测试曾因未隔离 CORPIT_HOME 写穿真实目录）。`ReadContent` 对 `source='bundled'` 分支读取 embed FS。未来若需要"可编辑的出厂技能副本"，按 DSN_34 §6 增量补落地机制即可，与本设计不冲突。
2. **默认授权从"全 OrgLevel 角色默认"改为"按角色模板 pinned 装配"**。DSN_34 §8.2 设想每个 bundled 技能 `SetRoleDefault` 给全部 4 个 OrgLevel——即人人都有。这与本次需求相反（产品经理有发散思维、干活工程师没有）。`skill_role_defaults`（按 OrgLevel）粒度太粗，改为消费**从未被读取过的** `role_templates.Skills` JSON 列（按角色模板），装配为 `agent_skills` 行（`granted_by='builtin'`, `pinned=1`）。

## 3. 内置技能选型与撰写标准（外部调研结论）

调研来源（2026-10-01，Tavily）：[Agent Skills 开放规范](https://agentskills.io/specification)、[Anthropic 官方技能撰写最佳实践](https://platform.claude.com/docs/en/agents-and-tools/agent-skills/best-practices)、[Anthropic 工程博客](https://www.anthropic.com/engineering/equipping-agents-for-the-real-world-with-agent-skills)、多篇第三方作者实践（atlan/hidekazu-konishi/mgechev 等）。

YAML 头规范（Corpit 内置技能强制遵循）：

| 字段 | 约束 | 说明 |
|------|------|------|
| `name` | 必填，≤64 字符，`[a-z0-9-]`，与目录名一致 | 开放规范字符集 |
| `description` | 必填，≤1024 字符 | **触发器**，见下 |
| `license` / `compatibility` / `metadata` / `allowed-tools` | 可选 | 本期不用；解析器忽略未知字段（规范要求的前向兼容） |

description 撰写铁律（多家来源收敛的结论——"技能不触发几乎总是 description 的锅"）：

1. 第三人称（第一/第二人称会降低模型匹配）。
2. 写明"做什么 + 何时用"（what + when），含用户会说的原话关键词。
3. 加负向触发（何时**不要**用），防劫持相邻任务。
4. 适度 pushy（模型偏保守，宁可多触发）。
5. 正文 <500 行 / <5K token；Corpit `AuthorizeAndFilter` 的 32KB/技能、128KB/agent 上限是硬约束。

选型（4 个纯 md 软技能，无 python 脚本——完全避开 DSN_32 白名单接线，缩小爆炸半径）：

| 技能 | 内容 | pinned 默认角色 |
|------|------|----------------|
| `divergent-thinking` | 发散思维：多方案发散、SCAMPER、避免过早收敛 | product-manager |
| `structured-breakdown` | MECE 结构化拆解：问题→维度→子项→可执行任务 | ceo、architect、project-manager |
| `five-whys` | 五问根因分析：表象→因果链→真因→对策 | 8 个工程类 IC（backend/frontend/fullstack/mobile/data/security/test/devops） |
| `stakeholder-perspective` | 换位思考沟通：干系人地图、各方诉求权衡 | user-researcher |

种子公司 4 个 agent 恰好各得其一：Alice(CEO)→structured-breakdown、Bob(首席架构师)→structured-breakdown、Diana(产品经理)→divergent-thinking、Charlie(后端工程师)→five-whys——直接演示"角色差异化默认"。

## 4. 数据模型（ddlCorpV16，corp 序列 Version 17 / 单库序列 Version 18）

```sql
-- skills 表重建：CHECK 扩容（DSN_34 §10 原文）
ALTER TABLE skills RENAME TO skills_old_v13;
CREATE TABLE skills ( ... CHECK(source IN ('workspace','claude','bundled')) ... );
INSERT INTO skills SELECT id, corp_id, name, source, description, file_path, enabled, content_hash, created_at, updated_at FROM skills_old_v13;
DROP TABLE skills_old_v13;

-- agent_skills 增加 pinned 列
ALTER TABLE agent_skills ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;
```

`pinned` 语义（**不可拆卸的唯一事实源**，`granted_by` 仅表来源出处）：

- `pinned=1`：角色默认技能。sync 永不删除；Detach API 拒绝（HTTP 409）。
- `pinned=0`：用户可拆卸（`granted_by='human'` 手动装配 / `'system'` 来源归属 / agentID 互授）。

注意 `INSERT INTO ... SELECT` 显式列名（不写 `SELECT *`），防御旧表列序变化。

## 5. 引擎侧机制

### 5.1 bundled 包（新包 `internal/skills`）

```
internal/skills/
├── bundled.go        // go:embed bundled/*/SKILL.md；List() 解析 frontmatter；Content(name)
└── bundled/
    ├── divergent-thinking/SKILL.md
    ├── structured-breakdown/SKILL.md
    ├── five-whys/SKILL.md
    └── stakeholder-perspective/SKILL.md
```

frontmatter 解析风格复用 `config.parseExternalSkillFile`（`---` 分隔 + name/description）。包级自检：所有内置技能必须通过 `sanitizeSkill` 可疑指令检测与大小限制（测试断言，防止未来新增技能踩线）。

### 5.2 Sync 扩展（`skill_registry.go` / `skill_migration.go`）

`SkillRegistry.Sync` 新增第 3 步：遍历 `internal/skills.List()`，upsert `source='bundled'`、`file_path='bundled/<name>/SKILL.md'`（虚拟路径，仅作展示）。

`syncSkillRegistry` 新增第 4 步 `applyRoleDefaultSkills`：对每个 agent，按 `DisplayName == agent.Role` 匹配角色模板（与 `CreateAgent` handler 的 MaxCount 匹配约定一致），解析 `template.Skills` JSON（`[]string`），逐个 `GrantAgentSkillPinned(agentID, skillID)`（`granted_by='builtin'`, `pinned=1`, `ON CONFLICT DO NOTHING`——已存在的行不升级不覆盖：用户手动装配过的技能保持可拆卸）。单个失败记日志不阻断（与 sync 整体哲学一致）。

`'builtin'` 不在 sync 的 wipe 名单里（`system`/`migration`），pinned 装配跨重启稳定。`ReauthorizeAgentSkills` 不需要变动（只清 `system` 行，builtin 行天然幸存）。

### 5.3 角色模板下发（`seed.go`）

`defaultRoleTemplates` 为 §3 表中的角色填 `Skills` 字段（如 product-manager → `["divergent-thinking"]`）。`SyncRoleTemplates` 每次启动 Upsert，老 corp 的模板自动补上该字段（Upsert 会更新 Skills 列）。

### 5.4 Attach / Detach（`SkillRegistry` 新方法，人类操作）

```
AttachSkill(ctx, agentID, skillName)：技能存在且 enabled → GrantAgentSkill(agentID, id, 'human')（幂等）→ 审计 skill.attached
DetachSkill(ctx, agentID, skillName)：
  - 无显式 agent_skills 行 → ErrSkillNotAttached（404）
  - pinned=1 → ErrSkillPinned（409，"角色默认技能不可拆卸"）
  - 否则删除该行（只删 explicit 行；role_defaults 授权不在此管）→ 审计 skill.detached
ListAttachments(ctx, agentID)：JOIN agent_skills × skills，返回 name/description/source/pinned/granted_by
```

跨来源重名：attach 按 `GetSkillByName` 优先级（workspace > claude > bundled）解析到唯一行；`ListGranted` 同名多行的展示冗余是 DSN_33 既有已知限制（DSN_34 §8.3），不修复。

### 5.5 前置 bug 修复：WorkspaceDir 持久化

`HireAndBoot`（engine.go）与 `seedITCorp`（seed.go）此前只在内存写 `WorkspaceDir` 不落库，导致 boot 时 sync 跳过这些 agent 的 workspace 技能（上上个 commit 已标记待修）。两处补 `UpdateAgent` 调用。

## 6. HTTP API（Fiber，`/api/v1`）

| 方法 | 路径 | 语义 |
|------|------|------|
| GET | `/skills` | 全公司技能库 `[{name, description, source, enabled}]`（含 bundled） |
| GET | `/agents/:id/skills` | `{skills: [{name, description, source, pinned, origin}]}` |
| POST | `/agents/:id/skills/:skill` | 装配（`granted_by='human'`），幂等；404 agent/技能不存在 |
| DELETE | `/agents/:id/skills/:skill` | 拆卸；409 pinned；404 未装配 |

- POST/DELETE 成功后 `RebootAgent(context.Background())` 重建运行时（复用 `UpdateAgentSettings` 模式：请求 ctx 可能被 Fiber 回收）。
- 人类操作不走 `PermissionManager` 层级门（人类高于 CEO，与 settings 更新同权）。
- `GET /agents` 列表 DTO 增加 `skills_count`（每页一次 `GROUP BY` 批量计数）——装配台左栏数量徽标的数据源。

## 7. 前端（摘要，细节见 UIUX 规范）

- `/settings/skills` 升级为**技能中心**：页内双 tab（装配台 / 技能库扫描）。设置壳对 skills 路由放宽容器宽度。
- **装配台**三栏：左 agent 列表（数量徽标）→ 中 已装配区（drop target，pinned 显 Lock + "默认"徽标，可卸卡 X 按钮）→ 右 技能库（bundled/claude/workspace 分组 + 搜索 + "+"点击回退）。原生 HTML5 DnD（CreateRoomDialog 先例）+ 键盘/点击回退（WCAG 2.5.7）。乐观更新 + 失败回滚 + toast。
- AgentsView「外部技能」tab 改为**只读**已装配列表 + 「前往装配台」（`/settings/skills?agent=:id` 预选）——编辑收敛到装配台一处，消除 external_skills 双写漂移。
- 新组件 `web/src/components/skills/`（8 个）+ `composables/useSkillAssembly.ts`；新组件全部走 vue-i18n（`skills.*` 命名空间，zh-CN/en-US 双份），不延续硬编码中文债。

## 8. 测试与验收

- 迁移单测：重建前后行数一致；CHECK 接受 `bundled` 拒绝非法值；`pinned` 默认 0。
- bundled 包单测：4 技能解析出 name/description；内容过 sanitize + 大小限制。
- Sync 单测：bundled upsert；模板匹配 agent 拿到 pinned 装配；重复 sync 幂等；builtin 行不被 wipe；冲突时既有 human 行不升级 pinned。
- Attach/Detach 单测 + handler 集成测试（含 409/404 分支）。
- HireAndBoot/seed 持久化回归。
- 前端 vitest（useSkillAssembly 乐观回滚、组件渲染）+ Playwright（装配台拖/点装配、pinned 锁定不可卸、agents.spec 适配新 tab 文案）。
- 全量 `make test`（go test -race）、`vue-tsc` type-check、vitest、Playwright 全绿。

## 9. 风险

| 风险 | 缓解 |
|------|------|
| 表重建迁移丢数据 | 显式列名 SELECT + 行数断言单测（DSN_34 §11 同款） |
| 模板 Skills 引用不存在的技能名 | applyRoleDefaultSkills 逐项记 warn 跳过；内置技能名单与模板同 PR 内联动评审 |
| AgentsView 移除 external_skills 编辑后旧用户困惑 | 只读 tab 保留展示 + 跳转引导；后端 settings API 保持兼容 |
| E2E 依赖旧 tab 文案 | agents.spec 同步改为「技能」 |
| 128KB 聚合上限在装配台不可见 | 拆装失败 toast 透传后端自然语言 reason（UIUX §10） |
