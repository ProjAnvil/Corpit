# DSN_34 内置技能打包与首次落地分发机制

> 状态：Lead 直笔撰写（`corpit-designer` 连续 2 次因基础设施网络故障 `net::ERR_CONNECTION_CLOSED` 无法完成 dispatch，穿插的极简连通性测试秒成功，判定为环境问题，按"连续失败不无脑重试"原则切换为 Lead 直笔；用户后续可要求 `corpit-designer` 复核/精修）。
> 依赖：DSN_6 §6.5、DSN_24、DSN_32、DSN_33（三者均已实施完成）。

## 1. 背景

DSN_33（corp 级技能注册表 + 渐进披露）已实施完成。当前 Corpit 的技能有且仅有两个**来源**会被 `SkillRegistry.Sync` 扫描并写入 `skills` 表：

- `workspace`：每个 agent 的 `agents/{name}/skills/*.md`（DSN_6 §6.1）
- `claude`：外部编程 CLI（当前仅 Claude Code）的 `~/.claude/skills/*/SKILL.md`（DSN_6 §6.5，`internal/config/skill_scanner.go`）

这两个来源都要求"已经有人手写了技能文件"。新用户装上 Corpit 之后，**没有任何开箱即用的技能**。用户希望内置一批（3-5 个）"随二进制分发"的默认技能，在 `corpit init` 时（或用户为某个 corp 启用 python bridging 之后）落地到 `~/.corpit/skills`，成为技能体系的**第三个来源**。

用户的核心疑问：**"技能是 md 文档 + scripts，这样内置进二进制再落地到磁盘的架构对不对？"**

## 2. 外部调研结论（Lead 用 Brave Search 交叉验证，2026-07-10）

用户提到的 "hermes"、"openclaw" 均为**真实存在的 2026 年开源 agent 框架**，而且都验证了用户设想的架构方向：

### 2.1 Hermes Agent（NousResearch，MIT）

- 来源：https://hermes-agent.nousresearch.com/docs/user-guide/features/skills
- 每个 profile 默认预置一套"内置技能目录"（bundled skill catalog），`hermes update` 增量补充新内置技能
- 落地方式：安装/更新时把仓库内 `skills/` **拷贝**到 `~/.hermes/skills/`（唯一数据源，用户与 agent 都可在此基础上编辑）
- **`.bundled_manifest` 内容哈希清单**：记录每个内置技能落地时的 origin hash。下次同步重算本地哈希：
  - 未变 → 判定用户未改，安全覆盖为最新内置版本
  - 变了 → 判定 user-modified，**永久跳过，绝不覆盖**（`hermes skills reset` 提供手动escape hatch）
- 技能目录结构：`SKILL.md`（必需）+ `references/` + `templates/` + `scripts/`（辅助脚本）+ `assets/`
- 遵循 [agentskills.io](https://agentskills.io/specification) 开放规范，Level 0/1/2 渐进披露 —— 与 Corpit 现有机制（DSN_33）完全一致

### 2.2 OpenClaw

- 来源：https://docs.openclaw.ai/tools/skills 、 https://docs.openclaw.ai/tools/creating-skills
- **6 级加载优先级**（同名取最高优先级来源）：workspace skills > project-agent skills > personal-agent skills > managed/local skills(`~/.openclaw/skills`) > **bundled skills（随安装包分发）** > extra dirs/plugin skills
- **Bundled 技能是最低优先级** —— 任何本地/受管技能同名即可覆盖它。这是关键设计原则：内置技能只是兜底默认值，绝不应抢占用户/团队自定义技能
- 技能同样是"目录 + SKILL.md + scripts/references/templates/assets"，`{baseDir}` 占位符引用技能自身目录（脚本路径不写死）
- `metadata.openclaw.requires`（bins/env/config/os）做条件门控：依赖缺失时在加载阶段自动隐藏
- 内置技能部分默认 opt-in（`skills.entries.<name>.enabled`），例如 `coding-agent` 需要显式 enable + 探测到对应 CLI 才生效

### 2.3 结论

用户的设想——**go:embed 打包进二进制 + 落地到 `~/.corpit/skills`**——完全对应两个框架的 "bundled skills shipped with the install" 层，是主流、已验证的做法，**不是错误方向**。但要补齐两个关键点，否则会踩坑：

1. **内容哈希清单去重复写**（Hermes 模式）—— 用户/agent 编辑过的内置技能，下次落地不能被无脑覆盖
2. **内置技能是最低优先级**（OpenClaw 模式）—— 不能抢占 workspace / 外部 CLI 扫描技能

## 3. 目标

1. 设计一套 `go:embed` 打包 + 首次落地（materialize）机制，把 3-5 个内置技能包内置进 corpit 二进制，并在 `corpit init`/`corpit start` 时安全地落地到全局目录 `~/.corpit/skills/`
2. 落地必须**幂等且不覆盖用户编辑**（复用 Hermes 内容哈希清单思路，是独立于现有 `SkillRegistry.Sync` 的新机制）
3. 把 `~/.corpit/skills/` 接入现有技能发现体系，成为第三个 Sync 来源，并明确它在**优先级上最低**（不覆盖 workspace / claude 来源的同名技能）
4. 内置技能中依赖 python 脚本的部分，必须走 DSN_32 已有的 `corpit_run_python_script` 静态白名单，不新开任意执行通道
5. 挑选并设计 3-5 个具体内置技能（覆盖"纯 md"与"md+python 脚本"两类）

## 4. 非目标

- 不做技能市场/Hub 对接（ClawHub / skills.sh / GitHub tap 等）—— 沿用 DSN_33 已有边界
- 不做 agent 自主创建/编辑内置技能（Hermes 的 `skill_manage` 那一套）—— 留待未来 DSN
- 不做内置技能的运行时热更新检查（`hermes skills check/update`）—— 版本升级走 Corpit 自身发布流程即可，落地机制只需在**每次进程启动时**保证与当前二进制内嵌版本一致（见 §6）
- 不做逐技能的声明式环境门控系统（OpenClaw `metadata.openclaw.requires` 那一整套 bins/env/os 探测）—— 本期只做最小够用的"python 依赖型技能是否落地"二元判断（§7），完整门控系统留待未来技能数量增长后再设计
- 不改动现有 RBAC（`corpit_grant_skill`/`corpit_promote_skill` 原样复用）

## 5. 现状代码核实（写设计前先读的结论，避免和已实施的 DSN_33 冲突）

- `skills` 表 `source` 列有 **CHECK 约束**：`CHECK(source IN ('workspace','claude'))`（`internal/storage/migrations.go` `ddlCorpV13`）。新增 `'bundled'` 值**必须走表重建迁移**（SQLite 不支持直接 `ALTER TABLE ... ADD CHECK`／修改已有 CHECK，需要标准的"建新表 → 拷数据 → 删旧表 → 改名"12 步法）
- `GetSkillByName`（`internal/storage/repository/skill_registry_repo.go`）已经存在**同名跨来源优先级排序**：`ORDER BY CASE source WHEN 'workspace' THEN 0 ELSE 1 END LIMIT 1`。这正是本次要扩展的点（§8.2）
- 当前 `(corp_id, name, source)` 是**联合唯一键**，同名技能在不同 source 下是**不同的行**，彼此独立授权、独立 content_hash，不会自动去重合并——`GetSkillByName` 的排序只影响"查单个技能时选中哪一行"，不影响 `ListGranted`（会把同名的多行都列出来，如果多个来源都被授权）。本设计不改变这个底层模型，只是新增第三个 source 并确保它排在最后（§8.2）、且默认只授予"没有更高优先级同名技能"时才生效的语义由 `GetSkillByName`/`ReadContent` 的排序天然保证，**`ListGranted`/Level-0 索引的重名去重是已知的现有限制，本 DSN 不修复**（记为风险项，见 §11）
- DSN_33 落地时把原计划的"迁移哈希比对 + 备份目录 + marker 幂等"（T8 原计划）**简化为 dev-phase 模型**（`internal/engine/skill_migration.go` 注释明确写"This replaces the former production-grade backup/marker/migration-conflict design... unnecessary in the dev phase"）：现在 `syncSkillRegistry` 每次引擎启动都全量重扫 + 重建 grant，不做文件级哈希去重覆盖判断。**本 DSN 的哈希清单机制是独立的新概念**，只作用于"把内置技能从二进制解压到磁盘"这一步，与 `SkillRegistry.Sync`（DB 层）无关，不受这个简化决定的影响——因为这里要保护的是磁盘上的**用户可编辑文件**，而不是 DB 里可随时重建的 grant 关系
- `corpit init`（`cmd/corpit/commands.go`）第一步就调用 `config.EnsureHomeDir()`，这是**全局、与 corp 无关**的钩子点，天然适合挂载"落地内置技能"这一步（§6）
- 当前没有任何"全局 python bridging 已启用"开关；DSN_32 的 python 桥接是**per-corp** 的持久环境（`~/.corpit/corps/{corp}/uv-env/`），通过前端 `PythonBridgeSettings.vue` 配置。本 DSN 据此调整了用户原始设想的触发条件（§7.1 有说明和理由）

## 6. 落地时机与幂等机制

### 6.1 触发点

在 `EnsureHomeDir()` 调用之后，新增一次 `bundledskills.Materialize()` 调用，接入两处：

- `corpit init`（`initCmd.RunE`）
- `corpit start`（`startCmd.RunE`，同样先 `EnsureHomeDir()`）

两处都调用同一幂等函数，理由：`init` 覆盖"全新安装"场景，`start` 覆盖"用户直接升级二进制后重启，未重新 `init`"的场景——二进制内嵌的技能版本可能已经变化，需要在下次进程启动时补齐/更新，而不必强制用户重新 `init`。函数本身开销极小（几个技能、几十 KB 文本，纯本地文件比较），无需异步化。

### 6.2 内容哈希清单（借鉴 Hermes `.bundled_manifest`）

新增全局清单文件 `~/.corpit/skills/.bundled_manifest.json`：

```json
{
  "version": 1,
  "skills": {
    "plan":                  { "origin_hash": "sha256:ab12...", "materialized_at": "2026-07-10T10:00:00Z" },
    "code-review-checklist": { "origin_hash": "sha256:cd34...", "materialized_at": "2026-07-10T10:00:00Z" },
    "doc-extract":           { "origin_hash": "sha256:ef56...", "materialized_at": "2026-07-10T10:00:00Z" },
    "data-analysis":         { "origin_hash": "sha256:11ab...", "materialized_at": "2026-07-10T10:00:00Z" }
  }
}
```

`origin_hash` 的计算方式：对该技能目录下所有文件（`SKILL.md` + `scripts/*` + `references/*`，按相对路径字典序排序）依次做 `sha256(相对路径 + "\0" + 文件内容)`，再把所有单文件哈希拼接后再 sha256 一次（避免文件顺序或增删文件不被感知）。复用 `internal/engine/skill_registry.go` 里已有的 `computeContentHash` 风格（sha256 hex），新增一个 `computeDirHash` 辅助函数即可，无需引入新依赖。

**`Materialize()` 对每个内置技能的处理逻辑：**

```
for each embedded skill S:
    diskDir := ~/.corpit/skills/{S.Name}/
    embeddedHash := computeDirHash(embed.FS 中 S 的内容)

    case 1: diskDir 不存在
        → 全新落地：写入 diskDir，manifest[S.Name] = {origin_hash: embeddedHash, materialized_at: now}

    case 2: diskDir 存在，manifest 中有记录
        currentDiskHash := computeDirHash(diskDir)
        if currentDiskHash == manifest[S.Name].origin_hash:
            // 用户没改过，且二进制里的版本可能比上次新（升级场景）
            if embeddedHash != currentDiskHash:
                → 覆盖为新版本，更新 manifest 记录
            else:
                → 无需任何操作
        else:
            // 用户已编辑，永久跳过，只记录日志（不报错、不中断进程启动）
            → log.Warn("skill %s user-modified, skip re-materialize", S.Name)

    case 3: diskDir 存在，manifest 中无记录（例如从未走本机制、老版本残留的同名目录）
        → 视为潜在冲突，**不覆盖**，只记录 WARN 日志，与迁移安全原则（DSN_33 §8 的"不确定就不删不改"精神）保持一致
```

全程失败降级：单个技能落地失败（如磁盘写入错误）只记录日志，不阻断其余技能落地或进程启动——保持与 `SkillRegistry.Sync`（DSN_24 §8.3）一致的"局部失败不阻断整体"哲学。

### 6.3 不提供反向的"卸载/恢复出厂"命令

Hermes 提供 `hermes skills reset --restore`。本期不做（非目标），用户如需清除用户编辑、恢复内置版本，手动删除 `~/.corpit/skills/{name}/` 目录并删除 manifest 里对应条目，重启进程即可触发 case 1 重新落地——这个手动流程已经够用，暂不包装成 CLI 子命令。

## 7. 内置技能选型（3-5 个）

| 技能名 | 类型 | 说明 | 参考对标 |
|--------|------|------|---------|
| `plan` | 纯 md，无脚本 | 引导 agent 在执行复杂任务前先产出 markdown 实施计划而非直接动手，计划保存到 corp workspace 下 `.corpit/plans/`。零依赖，任何角色都能用，**默认必带** | Hermes 内置 `plan` 技能 |
| `code-review-checklist` | 纯 md，无脚本 | 结构化代码评审清单（架构一致性/测试覆盖/安全项），面向 IC/Manager 工程师角色 | Hermes `github-code-review` |
| `doc-extract` | md + python 脚本 | 用 `pypdf`/`python-docx` 提取 PDF/Word 文本，PEP723 声明依赖（与 DSN_32 demo 脚本风格一致），走 `corpit_run_python_script` 白名单调用 | Hermes `ocr-and-documents`、Anthropic 官方 `anthropics/skills` 仓库的 `pdf`/`docx` 技能 |
| `data-analysis` | md + python 脚本 | 用 `pandas` 对 corp workspace 内的 CSV/Excel 做基础统计（KPI 汇总、同比环比），契合 Corpit"虚拟公司"场景 | 类比通用 agent 框架的数据分析类内置技能 |

第 5 个候选 `web-research-fallback`（对标 Hermes 的 `duckduckgo-search` fallback 条件门控技能）**本期不纳入**：它依赖"探测当前是否有付费搜索工具"的声明式门控能力，而本 DSN §4 明确把完整门控系统列为非目标。先做 4 个，门控系统就绪后再补这一个更合适，避免为了凑数而做半成品。

每个技能包目录结构（对齐 agentskills.io + DSN_33 §9 的"目录技能"语义）：

```
internal/skills/bundled/
├── plan/
│   └── SKILL.md
├── code-review-checklist/
│   └── SKILL.md
├── doc-extract/
│   ├── SKILL.md
│   └── scripts/
│       └── extract_document.py     # 与 internal/mcp/pyscripts/ 中的正本一致，见 §9
└── data-analysis/
    ├── SKILL.md
    └── scripts/
        └── analyze_dataset.py
```

### 7.1 关于"用户勾选 python bridging 之后才落地"的设计调整（偏离用户原始设想，附理由）

用户原始设想是"python 依赖型技能只有在用户勾选 python bridging 后才落地"。经核实现状代码，**没有全局的 python bridging 开关**——DSN_32 的 uv 持久环境是 **per-corp** 配置（`PythonBridgeSettings.vue` 是某个 corp 的设置页）,而 `~/.corpit/skills` 是**全局**目录，二者作用域不匹配，如果拿 per-corp 状态去决定全局目录的落地行为，会导致"先建的 corp 没开 python bridging → doc-extract 不落地 → 但后建的 corp 开了 → 又要补落地"这类状态机复杂度，且价值不大。

**调整后的设计**：

- **落地阶段**（§6，全局，`~/.corpit/skills`）：4 个内置技能**全部**落地，包括 `doc-extract`/`data-analysis`。仅仅是把 `SKILL.md` 和 `.py` 文本文件写到磁盘，不执行任何代码，没有安全风险，没有必要因为"该 corp 没配 python"就不给它落地文件
- **授权/可见阶段**（每个 corp 的 `SkillRegistry.Sync`，§8）：`doc-extract`/`data-analysis` 这两个依赖 python 的技能，只有当**该 corp** 已经完成 uv 持久环境配置（`internal/uvbridge.UvManager` 能为该 corp 解析出可用的 uv 路径）时，才对该 corp 的 agent 授予 `skill_role_defaults`；未配置 python bridging 的 corp，这两个技能仍然会出现在 `skills` 表里（source=bundled, enabled=1），但不会被自动授权给任何 agent（agent 看不到，除非有人手动 `corpit_grant_skill`，这属于用户明确的例外操作，允许）
- 这个调整把用户原始设想的"python bridging 门控"从**文件系统层**移到了**授权层**，与 DSN_24/33 既有的"先注册、再授权"两阶段模型完全对齐（技能表里存在 ≠ agent 能用），不需要新引入"文件是否落地"这个额外状态维度，复杂度更低、心智模型更一致

## 8. 三源合并与优先级

### 8.1 结论：workspace > claude > bundled

理由对齐 OpenClaw 六级模型的核心原则——**越"贴近具体 agent/团队的主动配置"，优先级越高；越"系统级默认兜底"，优先级越低**：

1. `workspace`：某个 agent 专属的手写技能，最具体、最有意图，最高优先级
2. `claude`：用户主动在外部 CLI（Claude Code）里配置、并选择让 Corpit 扫描进来的技能，是一次主动选择，次高优先级
3. `bundled`：系统内置默认值，用户从未主动创建过，只是"开箱即用"的兜底，最低优先级——同名时，前两者的存在应该完全遮蔽它

### 8.2 具体改动点

- `SkillSource` 新增 `SkillSourceBundled SkillSource = "bundled"`（`internal/engine/skill_registry.go`）
- `GetSkillByName` 排序表达式从：
  ```sql
  ORDER BY CASE source WHEN 'workspace' THEN 0 ELSE 1 END
  ```
  改为：
  ```sql
  ORDER BY CASE source WHEN 'workspace' THEN 0 WHEN 'claude' THEN 1 WHEN 'bundled' THEN 2 ELSE 3 END
  ```
- `SkillRegistry.Sync` 新增第三步（在现有"1. workspace 2. external claude"之后）：扫描 `~/.corpit/skills/`（复用 `ExternalSkillScanner` 的目录扫描逻辑风格，或新增一个 `BundledSkillScanner`，二选一由 engineer 实施时按代码复用度决定，本 DSN 不强制），逐个 upsert `source='bundled'` 的行
- **默认授权**：与 workspace/claude 技能"谁的 workspace 就 grant 给谁"的模型不同，bundled 技能没有"归属 agent"概念，天然应该是**全角色默认可用**。Sync 完成 bundled 技能 upsert 后，额外为每个 bundled 技能调用 4 次 `SetRoleDefault(skillID, orgLevel)`（CEO/VP/Manager/IC 各一次），除非该技能因 §7.1 的 python 门控被排除

### 8.3 已知限制（不修复，记录为风险）

同名跨 source 的技能在 `ListGranted`（Level 0 索引）里**不会自动去重**——如果一个 agent 恰好同时被授予了 `workspace` 来源的 `plan` 和 `bundled` 来源的 `plan`（理论上可能，尽管实践中罕见），Level 0 列表会出现两条同名条目。`GetSkillByName`（Level 1 `corpit_skill_view` 实际读取时用）会正确选中 workspace 版本，只是 Level 0 展示层有轻微冗余。本 DSN 不修复（现状 DSN_33 就有这个限制，非本次引入），标注为已知的技术债，纳入 §11 风险清单。

## 9. Python 脚本白名单接线方案（明确选定，不留模糊）

**选定方案：脚本正本继续只放在 `internal/mcp/pyscripts/`，`corpit_run_python_script` 白名单继续是编译期静态常量列表；`~/.corpit/skills/{name}/scripts/*.py` 里的文件仅作为"技能包自带的可读参考副本"存在，Agent 的 SKILL.md 指令里从不引导 agent 去执行 `~/.corpit/skills` 路径下的脚本，而是始终调用 `corpit_run_python_script(script_id="extract_document")` 这种按白名单 ID 调用的方式。**

理由（决策依据）：

1. DSN_32 把白名单设计成**硬编码 Go 常量**，明确目的是"禁止 Agent 传任意代码"。`~/.corpit/skills/` 是全局目录，理论上 corp 操作员或未来的技能安装机制可能对它有写权限——如果白名单动态感知这个目录下的文件名/路径，相当于把"哪些脚本可执行"这个安全决策的一部分下放给了一个运行时可写目录，削弱了 DSN_32 建立的"仅编译期认可的脚本可执行"不变式
2. 两份文件是否会不同步（正本在 `internal/mcp/pyscripts/`，参考副本在 `~/.corpit/skills/{name}/scripts/`）？不会产生实际风险——因为参考副本从不被执行，只是给用户/agent 阅读方便（例如 agent 想理解"这个技能到底调了什么脚本"时可以直接读文件而不必去翻源码仓库）；工程实现上两份内容通过同一个 `go:embed` 源生成（技能包目录本身就 embed 自 `internal/mcp/pyscripts/` 里对应的 `.py` 文件，构建时保证一致，不是手工维护两份）
3. 代价：`internal/mcp/pyscripts/tools_python.go` 的静态白名单需要为 `doc-extract`/`data-analysis` 各新增一条常量条目（`extract_document.py`、`analyze_dataset.py`），这是 DSN_32 设计本就预期的"新增技能就新增白名单条目"的正常演进路径，不是绕过或例外

## 10. 数据模型变更

**唯一变更：`skills.source` CHECK 约束扩容**（无新表、无新列）。SQLite 不支持直接修改已有 CHECK 约束，需要标准表重建迁移：

```sql
-- ddlCorpV14（单库序列注册为 Version 15；corp 序列注册为 Version 14，
-- 沿用 ddlCorpV11/V12/V13 已验证的双注册模式）
ALTER TABLE skills RENAME TO skills_old_v13;

CREATE TABLE skills (
    id           TEXT PRIMARY KEY,
    corp_id      TEXT NOT NULL,
    name         TEXT NOT NULL,
    source       TEXT NOT NULL CHECK(source IN ('workspace','claude','bundled')),
    description  TEXT NOT NULL DEFAULT '',
    file_path    TEXT,
    enabled      INTEGER NOT NULL DEFAULT 1,
    content_hash TEXT,
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id, name, source)
);
CREATE INDEX IF NOT EXISTS idx_skills_source ON skills(source);

INSERT INTO skills SELECT * FROM skills_old_v13;
DROP TABLE skills_old_v13;
```

`agent_skills`/`skill_role_defaults` 外键引用 `skills.id`，表重建不影响它们（`id` 值原样保留，`INSERT INTO skills SELECT *` 保证主键不变）。engineer 实施时需在事务内执行整个重建，且注意 SQLite 默认可能不强制外键（`PRAGMA foreign_keys`），重建顺序本身对现有外键行不构成风险。

## 11. 风险与缓解

| 风险 | 缓解 |
|------|------|
| CHECK 约束表重建迁移写错导致数据丢失 | 迁移前后各加一条 `SELECT COUNT(*) FROM skills` 断言行数一致的单测；比照 DSN_33 T1 的迁移单测风格 |
| 内容哈希清单逻辑写反（该覆盖时跳过 / 该跳过时覆盖） | 单测覆盖 §6.2 的三种 case（全新落地、未改覆盖、已改跳过），比照 DSN_33 已有的哈希比对测试风格（尽管 DSN_33 最终简化掉了那部分，但测试写法可以复用） |
| 同名跨 source 技能 Level 0 列表冗余（§8.3） | 已知限制，不在本期修复，记录风险，不阻塞验收 |
| python 依赖技能在未配置 uv 的 corp 里"注册了但用不了"造成困惑 | SKILL.md 内容本身不需要改，`corpit_grant_skill` 手动授权路径仍然畅通；未来如需更友好的提示，可在 `corpit_skills_list` 返回里加一个 `available: bool` 字段（本期不做，非目标） |
| 内置技能未来数量增长后，`internal/skills/bundled/` 与 `internal/mcp/pyscripts/` 的双份 embed 源手工同步出错 | 用同一个 `go:embed` 变量生成技能包内的 scripts 子目录内容（构建时刻单一数据源），不是运行时或人工复制，见 §9 |

## 12. 影响范围

- `internal/storage/migrations.go`：新增 `ddlCorpV14`，双注册（单库 Version 15 / corp Version 14）
- `internal/engine/skill_registry.go`：新增 `SkillSourceBundled`，`Sync` 新增第三步扫描 + 默认 `SetRoleDefault` 授权
- `internal/storage/repository/skill_registry_repo.go`：`GetSkillByName` 排序表达式扩展
- 新增 `internal/skills/bundled/`：4 个技能包（`go:embed` 源）
- 新增落地机制代码（建议放在 `internal/config` 或新建 `internal/skills` 包，engineer 实施时二选一，本 DSN 不强制包名）：`Materialize()` + 哈希清单读写
- `cmd/corpit/commands.go`：`initCmd`/`startCmd` 各新增一行调用
- `internal/mcp/tools_python.go`：白名单新增 2 条常量（`extract_document.py`、`analyze_dataset.py`）
- 无前端改动、无新 API 路由

## 13. 验收标准

- [ ] `go build ./...` exit 0；`go vet ./...` 无警告；`go test ./...` 全绿
- [ ] 迁移单测：表重建前后行数一致，且新 CHECK 约束允许插入 `source='bundled'`，拒绝非法值
- [ ] `Materialize()` 单测覆盖 §6.2 三种 case + 局部失败不阻断
- [ ] `GetSkillByName` 单测覆盖三源同名时选中 workspace（新增 claude vs bundled 顺序的回归测试）
- [ ] 4 个内置技能包内容通过 `AuthorizeAndFilter` 的可疑指令检测与大小限制（复用 DSN_24 §6 Q3/Q4 现有校验，无需新校验逻辑）
- [ ] `doc-extract`/`data-analysis` 的脚本白名单条目已接入，且 `~/.corpit/skills/{name}/scripts/*.py` 与 `internal/mcp/pyscripts/*.py` 内容一致（同一 embed 源）
- [ ] 未配置 python bridging 的 corp：`doc-extract`/`data-analysis` 已注册但未被默认授权（无 `skill_role_defaults` 行）；已配置的 corp：已默认授权
