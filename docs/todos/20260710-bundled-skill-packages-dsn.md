---
id: "20260710-bundled-skill-packages-dsn"
title: "DSN_34 内置技能打包与首次落地分发机制（设计）"
status: review
assignee: lead
priority: P2
created: "2026-07-10"
updated: "2026-07-10"
tags: [skill-system, dsn-34, bundled-skills, python-bridge, cli-init]
depends_on: ["DSN_6", "DSN_24", "DSN_32", "DSN_33"]
---

# DSN_34 内置技能打包与首次落地分发机制（设计）

## 背景

DSN_33（corp 级技能注册表 + 渐进披露）已实施完成。用户提出新需求：Corpit 应该在**二进制里内置一批"开箱即用"的技能**（3-5 个，参考现代 agent 框架的内置技能范式），在 `corpit init` 时（或用户勾选 python bridging 后）把这些技能落地到 `~/.corpit/skills`，供 workspace/external scanner/corp registry 复用。

用户原话的核心疑问：**"skill 是 md 文档 + scripts，这种内置到二进制里再落地到 `~/.corpit/skills` 的方式对不对？"**

## Lead 调研结论（用 Brave Search 交叉验证，非拍脑袋）

调研了用户提到的两个现代 agent 框架——**它们都是真实存在的 2026 年产品，且都验证了用户的设想基本正确**：

### 1. Hermes Agent（NousResearch，MIT 开源）
- 来源：https://hermes-agent.nousresearch.com/docs/user-guide/features/skills 、 https://github.com/NousResearch/hermes-agent
- **每个 profile 默认预置内置技能目录**（bundled skill catalog），`hermes update` 时增量补充新内置技能
- 安装/更新时把仓库内 `skills/` 拷贝到 `~/.hermes/skills/`（唯一数据源，agent 也可读写这里）
- **关键机制：`.bundled_manifest` 内容哈希清单** —— 记录每个内置技能落地时的 origin hash；下次同步时重算本地哈希：
  - 未变 → 安全覆盖为最新内置版本
  - 变了（用户编辑过）→ 判定为 user-modified，**永久跳过，绝不覆盖**
- 提供 `.no-bundled-skills` marker 支持全局/单 profile 完全不预置内置技能（`--no-skills`），以及 `hermes skills opt-out/opt-in` 运行时开关
- 技能目录结构：`SKILL.md`（必需）+ `references/` + `templates/` + `scripts/`（可调用的辅助脚本）+ `assets/`
- 遵循 agentskills.io 开放规范，渐进披露三层（Level 0 list / Level 1 view / Level 2 file）—— 与 DSN_33 已实现的机制完全一致
- 内置技能样例：`mlops/axolotl`、`devops/deploy-k8s`（agent 创建）、`github-code-review`、`github-pr-workflow`、`test-driven-development`、`plan`（纯 md，产出实施计划到 `.hermes/plans/`）、`duckduckgo-search`（fallback，仅当无付费 web 工具时才出现，用 `fallback_for_toolsets` 条件门控）

### 2. OpenClaw（开源，clawhub.ai 生态）
- 来源：https://docs.openclaw.ai/tools/skills 、 https://docs.openclaw.ai/tools/creating-skills
- **6 级技能加载优先级**（同名技能取最高优先级来源）：
  1. Workspace skills（`<workspace>/skills`）
  2. Project agent skills（`<workspace>/.agents/skills`）
  3. Personal agent skills（`~/.agents/skills`）
  4. Managed/local skills（`~/.openclaw/skills`）
  5. **Bundled skills（随安装包一起分发）**
  6. Extra dirs / plugin skills（最低）
- Bundled 技能默认是**最低优先级**，任何本地/受管技能同名即可覆盖它 —— 这是关键设计原则：内置技能只是兜底默认值，不应该抢占用户/团队自定义技能
- 技能同样是"目录 + SKILL.md + YAML frontmatter + scripts/references/templates/assets"，`{baseDir}` 占位符引用技能自身目录路径（脚本路径不写死）
- `metadata.openclaw.requires`（bins/env/config/os）做**条件门控**：技能声明依赖的二进制/环境变量/配置项，缺失就在加载时自动隐藏，而不是加载后报错
- 内置技能通过 `skills.entries.<name>.enabled` 显式开关（部分内置技能默认 opt-in，例如 `coding-agent` 需要显式 enable + 探测到 claude/codex/opencode 等 CLI 才生效）
- 安全边界：把技能当**不可信代码**对待，路径穿越防护（realpath 必须仍在技能根目录内）、`exec` 类技能提示防注入

### 结论：用户的设想架构上是对的，且已被验证

- **go:embed 打包 + 落地到 `~/.corpit/skills`** 完全对应 Hermes/OpenClaw 的 "bundled skills shipped with the install" 层——这是主流做法，不是错误方向
- 但两个关键点必须补齐，否则会踩坑（这也是 Lead 认为 designer 必须重点设计的地方）：
  1. **内容哈希清单去重复写**（Hermes `.bundled_manifest` 模式）—— 落地后用户/agent 可能编辑或 `corpit_promote_skill`/`corpit_grant_skill` 已经把它注册进 corp registry，下次 `corpit init` 或版本升级重新落地时**绝不能无脑覆盖**，必须按内容哈希判断"未改 → 覆盖，改过 → 跳过并保留"（可直接复用 T8 `cleanupLegacySkillFiles` 已经验证过的哈希比对与备份思路，DSN_33 §8）
  2. **内置技能是最低优先级**（OpenClaw 六级模型）—— 落地到 `~/.corpit/skills` 后，必须在 `SkillRegistry.Sync`/`ExternalSkillScanner` 的合并顺序里排在 workspace skills 和外部 CLI 扫描技能（DSN_6 §6.5）**之后**，避免内置技能覆盖用户自定义同名技能

## 设计 Brief（交给 corpit-designer）

### 目标

设计 DSN_34：内置技能的打包、首次落地分发、与现有三源技能体系（workspace / external CLI scanner / corp registry）的合并优先级机制。

### 范围

**做什么：**
1. 用 `go:embed` 把 3-5 个内置技能包（`SKILL.md` + 可选 `scripts/*.py` + `references/`）打包进 corpit 二进制（新增目录如 `internal/skills/bundled/<name>/`）
2. 落地时机与触发条件：
   - `corpit init`（`cmd/corpit`）执行时，默认落地**不依赖 python 的内置技能**到 `~/.corpit/skills/<name>/`
   - 用户勾选/启用 python bridging（复用 DSN_32 已有的 uv 环境配置开关）后，才落地**依赖 python 脚本**的内置技能
   - 需要设计 `corpit init` 的幂等行为：二次执行/版本升级时如何安全重新同步（采用 Hermes `.bundled_manifest` 内容哈希模式，而不是每次无脑覆盖或每次跳过）
3. 落地后的 `~/.corpit/skills/` 目录必须能被现有机制发现和消费——需要设计它在三源体系里的位置：
   - 现状三源：workspace（`agents/{name}/skills/*.md`，已被 DSN_33 迁移进 registry）、外部 CLI 扫描（`~/.claude/skills`，DSN_6 §6.5 `ExternalSkillScanner`）、corp registry（DSN_24/33 三表）
   - 内置技能应作为**第四个最低优先级来源**接入 `SkillRegistry.Sync`（可比照 OpenClaw 六级模型：workspace > 外部 CLI > 内置 bundled，同名冲突以优先级高者为准，不是简单去重报错）
4. 依赖 python 脚本的内置技能，其脚本执行**必须走 DSN_32 已有的 `corpit_run_python_script` 白名单机制**，不得引入新的任意执行通道——需要设计"内置技能新增脚本如何注册进白名单"这一接线细节（是否要求脚本必须落在 `internal/mcp/pyscripts/` 才能进白名单？还是白名单机制本身要扩展为可感知 `~/.corpit/skills/<name>/scripts/`？这是本 DSN 需要拍板的关键决策点，不要回避）
5. 挑选 3-5 个具体内置技能作为落地样例，建议覆盖"纯 md 无脚本"与"md+python 脚本"两类，例如（designer 可调整但需给出选型理由）：
   - `plan`（纯 md，仿 Hermes：产出实施计划文档而非直接执行，任何角色可用，零依赖，适合默认必带）
   - `doc-extract`（md + python 脚本，用 uv 跑 pypdf/python-docx 之类的库提取 PDF/Office 文档文本，仿 Anthropic 官方 skills 仓库 pdf/docx 技能与 Hermes 的 `ocr-and-documents`）
   - `data-analysis`（md + python 脚本，pandas 做报表/KPI 统计，契合 Corpit"虚拟公司"场景）
   - `code-review-checklist`（纯 md，仿 Hermes `github-code-review`，工程师角色默认技能）
   - 视情况可选：`web-research-fallback`（md，仿 Hermes `duckduckgo-search` 的 fallback_for_toolsets 条件门控思路，无付费搜索 API 时的兜底）

**明确不做（非目标，写进 DSN）：**
- 不做技能市场/Hub 对接（ClawHub/skills.sh/GitHub tap 等）——沿用 DSN_33 既有的"非目标"边界
- 不做 agent 自主创建/编辑内置技能（`skill_manage` 类工具）——留待未来 DSN
- 不做内置技能的运行时热更新/自动检查更新（`hermes skills check/update` 那一套）——version bump 走 Corpit 自身版本升级流程即可
- 不重新设计权限/RBAC ——`corpit_grant_skill`/`corpit_promote_skill`（DSN_33 已有）原样复用

### 约束

- 必须遵循 Clean Architecture 与现有包结构（对照 DSN_3、DSN_4）
- 零破坏现有 DSN_24/33 三表结构；如需扩展 `skills` 表字段（例如标记 `source='bundled'`），走非破坏性加列，不改现有列语义
- 落地路径 `~/.corpit/skills` 是**全局**（非 per-corp），需明确它与 per-corp `agents/{name}/skills`、per-corp corp registry 三表之间的关系——是先落地到全局目录再由每个 corp 的 `SkillRegistry.Sync` 扫描进各自 corp 的 registry（多 corp 共享同一份内置技能源，但各 corp 各自决定是否 `Grant`/`Promote`），全局与 per-corp 边界必须讲清楚（可对照 DSN_15 corp 隔离原则）
- python 脚本执行安全边界完全复用 DSN_32（uv 懒下载、pin 版本、白名单），不得放松
- 内置技能落地是**幂等的、不可无脑覆盖用户改动的**（哈希清单机制是硬约束，不是可选项）

### 需要调研的点（designer 可视需要自行验证或沿用 Lead 已给结论）

- Go `embed.FS` 目录树 + 子目录/多文件（scripts/references）打包与解压到磁盘的标准写法及边界情况（符号链接、文件权限位 `chmod`、Windows 路径分隔符兼容）
- `corpit init` 现有实现（`cmd/corpit/commands.go`）目前做了什么，本次要接入到哪个环节

### 参考

- [docs/design/DSN_6_agent_workspace.md](../design/DSN_6_agent_workspace.md) §6.5 外部技能扫描系统
- [docs/design/DSN_24_skill_registry.md](../design/DSN_24_skill_registry.md)
- [docs/design/DSN_32_uv_python_bridge.md](../design/DSN_32_uv_python_bridge.md)（uv 白名单执行机制）
- [docs/design/DSN_33_corp_skill_registry.md](../design/DSN_33_corp_skill_registry.md)（注册表/渐进披露/迁移哈希比对范式，本次可直接复用其 `cleanupLegacySkillFiles` 的哈希/备份思路）
- `internal/config/skill_scanner.go` / `internal/engine/skill_registry.go` / `internal/engine/skill_migration.go`（现有代码，务必读过再设计）
- `cmd/corpit/commands.go`（`corpit init` 现状实现）
- 外部调研来源（Lead 已用 Brave Search 交叉验证，designer 若要复核可直接访问）：
  - https://hermes-agent.nousresearch.com/docs/user-guide/features/skills
  - https://docs.openclaw.ai/tools/skills
  - https://docs.openclaw.ai/tools/creating-skills
  - https://agentskills.io/specification

### 验收标准（Lead 审计会看这些）

- [ ] 产出 `docs/design/DSN_34_bundled_skill_packages.md`，含背景/目标/范围/非目标/数据模型变更（如有）/落地时机与幂等机制/四源优先级合并设计/python 脚本白名单接线方案/3-5 个内置技能选型与理由/风险与缓解/影响范围
- [ ] 哈希清单去重复写机制设计完整（覆盖：新装/未改覆盖/已改跳过/`corpit init` 重复执行三种场景）
- [ ] 四源优先级（workspace > 外部 CLI scanner > corp registry 现有授权 > 内置 bundled）明确排序且有依据，不是随手排的
- [ ] python 脚本白名单接线方案给出明确结论（选定路径 A 或 B，不能两边都说"可以"）
- [ ] 全局 `~/.corpit/skills` 与 per-corp registry 边界讲清楚，不产生 DSN_15 隔离原则冲突
- [ ] 完成后把 DSN 路径回报给 Lead 审计

## 备注

- Lead 已完成外部调研（Hermes Agent + OpenClaw，均为真实存在的 2026 年产品，非虚构），关键结论已写入上方"Lead 调研结论"，designer 不需要重新验证这两个框架是否存在，可直接引用，但技术细节的落地方案仍需 designer 自己设计判断，不能照抄 Hermes/OpenClaw 的实现（两者是 Node/Python 生态，Corpit 是 Go + go:embed，机制类比不等于代码照搬）

### 设计完成（2026-07-10，Lead 直笔）

- `corpit-designer` 两次 dispatch 均报 `net::ERR_CONNECTION_CLOSED`（穿插的极简连通性测试秒成功，判定为环境问题非任务问题），按记忆中"连续失败不无脑重试"原则切换为 Lead 直接撰写设计文档
- 产出：[docs/design/DSN_34_bundled_skill_packages.md](../design/DSN_34_bundled_skill_packages.md)，已登记进 DSN_INDEX.md
- 撰写前额外核实了实际代码现状（`internal/engine/skill_registry.go`、`skill_migration.go`、`skill_registry_repo.go`、`migrations.go`），发现 DSN_33 实施时把原计划的"迁移哈希比对+备份"简化成了 dev-phase 模型——本次设计的哈希清单机制是独立于此的新概念，只作用于"二进制内嵌技能落地到磁盘"这一步，两者不冲突
- 关键设计决策摘要：
  1. **落地机制**：借鉴 Hermes `.bundled_manifest` 内容哈希清单模式，`corpit init`/`corpit start` 均触发幂等 `Materialize()`——未改可覆盖升级、已改永久跳过、局部失败不阻断
  2. **三源优先级**：`workspace > claude > bundled`（对齐 OpenClaw 六级模型的"越贴近具体配置优先级越高"原则），改 `GetSkillByName` 排序表达式，`skills.source` CHECK 约束需要表重建迁移（`ddlCorpV14`，单库 Version 15/corp Version 14）加入 `'bundled'`
  3. **python 门控从文件层挪到授权层**（偏离用户原始设想，已在 DSN §7.1 写明理由）：全部 4 个内置技能文件都无条件落地（纯文本，无执行风险）；但 `doc-extract`/`data-analysis` 只有在**该 corp** 已配置 uv 持久环境（DSN_32 per-corp 概念）时才通过 `SetRoleDefault` 默认授权给该 corp 的 agent——因为 `~/.corpit/skills` 是全局目录，用 per-corp 开关门控全局落地行为会引入不必要的状态机复杂度
  4. **python 脚本白名单接线（明确选定）**：正本只放 `internal/mcp/pyscripts/`，`~/.corpit/skills/{name}/scripts/*.py` 只是同一 `go:embed` 源生成的只读参考副本，从不作为执行路径，静态白名单常量继续手工新增——维持 DSN_32"仅编译期认可脚本可执行"的安全不变式，不为动态目录放开任何执行权限
  5. **技能选型 4 个**：`plan`（纯 md）/`code-review-checklist`（纯 md）/`doc-extract`（md+python）/`data-analysis`（md+python）；`web-research-fallback` 因依赖完整声明式门控系统（本 DSN 非目标）本期不做
- 待办：Lead 需向用户汇报设计要点（尤其是 §7.1 的偏离与理由），确认后再决定是否创建实施 todo 并 dispatch `corpit-engineer`
