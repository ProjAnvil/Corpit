# DSN_47 功能管理入口收敛（单一归属原则）

> 状态：**Accepted**（v3，2026-10-16 业务方已拍板全部 §9 决策；v2 曾按独立审计修订 14 项）
> 作者：产品经理专家 + Superpowers 调研流水线
> 日期：2026-10-16
> 调研方式：3 个并行 Explore 子代理对前后端代码全量扫描，证据均带文件路径:行号

---

## 0. 一句话结论

Corpit 当前存在 **6 个确凿的「同一功能多处编辑」案例**，根因不是 UI 复制粘贴，而是**数据模型层没有为每个实体指定唯一事实来源（Source of Truth）与唯一属主页面**。本 spec 为所有可编辑实体建立「归属决策表」：每个实体只保留一个可写入口，其余位置一律降级为只读展示 + 跳转。

---

## 1. 背景与问题陈述

用户反馈（原话摘要）：

> 一个功能，在很多个页面都可以进行编辑……比如模型配置，团队成员按"一个成员一个模型"配置，但模型配置页面增加模型时（似乎）可以一键应用到所有成员，而团队成员页面默认模型又是 sonnet，造成很多错误。装配中心里有古早的 c4alpha 技能，但所有技能页面里没有这个技能。

调研结论对用户两个案例的修正与扩展：

1. **「一键应用到所有成员」功能并不存在**（全代码库无 `apply to all` 类端点；`PUT /settings/ai` 不触碰 agents 表、不触发 reboot）。用户感知到的"错乱"来自更真实的问题：**Provider 页的"默认模型"是死配置**（运行时解析完全不读它），以及**默认模型值在 4 处硬编码且互不一致**（详见 §3.2）。
2. **c4alpha 是数据库幽灵行**：历史上扫描过 `c4alpha/MindForge/skills`、`~/.cc-switch/skills` 等路径，技能 Sync 只 upsert 不删除，源目录消失后 DB 行永久残留；装配中心技能库读 DB 全量（含幽灵行），而「技能库扫描」面板实时扫磁盘（无 c4alpha）→ 同一页面两个 tab 数据域不同，必然不一致（详见 §3.5）。

---

## 2. 术语

| 术语 | 定义 |
|---|---|
| **实体（Entity）** | 一个可独立管理的产品概念：Agent、Provider 配置、技能、技能绑定、审批规则、组织设置等 |
| **唯一写入口（Write Entry）** | 允许用户修改该实体的唯一页面 + API 端点组合 |
| **属主页面（Owner Page）** | 承担唯一写入口的页面 |
| **幽灵行（Ghost Row）** | 数据源已消失但因同步无删除逻辑而残留在 DB 中的行 |
| **权限档位（permission tier）** | DSN_26 §3.1 的 permission_mode 三档（restricted/open/supervised），为避免与 DSN_26 §9.1 三层记忆模型（L1 当次询问 / L2 SessionRule / L3 TrustedZone）的编号混淆，本文不使用 L1/L2/L3 指代档位。涉及后者时全文使用：**审批规则（SessionRule）**、**信任区（TrustedZone）** |

---

## 3. 现状盘点（证据链）

### 3.1 【A1·最严重】Agent 设置：两套几乎复制的编辑 UI，行为分叉

- **入口 1**：`AgentsView.vue`（`/agents/:id` 详情页）→ `PUT /agents/:id/settings`
- **入口 2**：`ChatView.vue:286-291` → `AgentSettingsPanel.vue:272-289` → **同一端点**
- 9 个字段完全重叠：persona、temperament、allowed_tools、max_turns、provider、model、partner、tool_mode、disabled_builtin_tools
- **四处行为分叉**（同字段不同语义，比重复更危险）：
  1. `permission_mode` 只有入口 2 能编辑（`AgentSettingsPanel.vue:459-491`），入口 1 完全缺失；
  2. model：入口 1 自由文本（`AgentsView.vue:792-795`），入口 2 只读继承 provider config（`AgentSettingsPanel.vue:565-574`）；
  3. provider 旧枚举标签残留：入口 1 的 providerLabel 仍含 openai/gemini/ollama 映射（`AgentsView.vue:99-105`），入口 2 按 DSN_46 只认 langchain（`AgentSettingsPanel.vue:109-117`）——注：入口 1 实际下拉选项来自后端 `available_types`（仅 langchain），旧枚举属死代码残留而非用户可达分叉，应随收敛一并清理；
  4. 默认工具锁定：入口 1 有 **15 个**不可取消 defaultTools（`AgentsView.vue:125-131`：whoami/list_colleagues/get_agent_status/send_message/get_messages/list_rooms/list_members/invite_agent/direct_message/leave_room/store_memory/search_memory/recall_memory/list_my_tasks/update_task_status），入口 2 无锁定（`AgentSettingsPanel.vue:199-206`），可在聊天页关掉全部协作工具。

### 3.2 【A2·用户案例 1】模型配置：三级三层页面，无权威入口，含死配置

| 层级 | 页面 | 端点 | 管什么 | 运行时是否生效 |
|---|---|---|---|---|
| Corp 默认 | `settings/AISettings.vue` | `PUT /settings/ai` | agent_backend、langchain_partner | 仅对 `agents.provider` 为空的旧数据生效（`backend_resolve.go:85-101`）；UI 创建的 agent 恒有 provider='langchain'，故实际**几乎不生效**，且保存后不 reboot |
| Provider 实例 | `settings/ProvidersSettings.vue:459-467` | `POST/PUT /providers` | 凭证 + "默认模型" | **死配置**：运行时 `resolveProviderCredentials`（`engine.go:942-990`）只读 api_key/base_url，不读 model |
| Agent 实例 | `AgentsView.vue:768-806` + `AgentSettingsPanel.vue` | `PUT /agents/:id/settings` | provider/model/partner | **唯一生效**，保存即 reboot |

已发现的具体缺陷：
- 默认模型值 6 类位置硬编码且不一致：前端表单 `claude-sonnet-4-5`（`AgentsView.vue:261/341/397`）、DB 模板 `claude-sonnet-4-20250514`（`migrations.go:339/383`）、AgentsView placeholder `claude-sonnet-4-20250514`（`AgentsView.vue:794`）、AgentSettingsPanel placeholder `claude-sonnet-4-5`（`AgentSettingsPanel.vue:125`）、ping 回退 `claude-sonnet-4-5`（`provider_handlers.go:422`）、**角色模板种子数据 16 处 `claude-sonnet-4-5`**（`internal/engine/seed.go:351-528`，会持续写入每个新 corp 的 role_templates）；
- gemini partner 四处支持（ProvidersSettings 可建、AISettings 可选、`langchain.go:269-271` 可用、ping 表含）但 `IsValidPartner` 不认（`backend.go:81-89`）→ 成员页选 gemini 一保存就 400。注：DSN_46 §5.3 已决策支持 gemini，但代码中 `SupportedLangChainPartners` 标识符根本不存在，属 DSN_46 落地缺口；
- `AISettings.vue:241` 文案"单个 Agent 可覆盖此处引擎"描述的优先级链只存在于后端，前端任何页面都不展示；
- model 无法清空（`handlers.go:1604-1606` 的 `if req.Model != ""` 语义）；
- `agents.provider` 列默认值 `'claude'` 是已退役引擎名（`migrations.go:153/426`），靠运行时兜底翻译。

### 3.3 【A3】技能绑定：双端点双存储语义，写同一张表

- **轨道 1**：`PUT /agents/:id/settings` 的 `external_skills` 字段 → `agents.config` JSON → `ReauthorizeAgentSkills` 删全部 system grants 再重建（`skill_migration.go:142-206`，granted_by='system'）。**当前无任何 UI 编辑此字段，属后门字段。**
- **轨道 2**：DSN_39 装配端点 `POST/DELETE /agents/:id/skills/:skill`（granted_by='human'，pinned 拒删）。
- 冲突：同一张 `agent_skills` 表存在 system/human 两种授予路径并行（`granted_by='system'` vs `'human'`），语义混乱。注：轨道 1 只删 system 行重建（`skill_migration.go:161`），human/builtin 行天然幸存，不会直接覆盖轨道 2 的授权——但两轨并存使授权来源不可归因。**本条 5.3.4 的废弃决策取代 DSN_39 §9「后端 settings API 保持兼容」的承诺。**

### 3.4 【A4】审批规则（L2）：两个页面删同一全局池

- 入口 1：`AgentsView.vue:204-230, 809-867`「权限审批」tab（前端按 agent 过滤，删除作用于全局池）
- 入口 2：`settings/PermissionBoundarySettings.vue` → `SessionRulesPanel.vue:23-46`
- 同一组 API：`GET /tool-approvals/rules` + `DELETE /tool-approvals/rules/:id`。
- 附带发现：Agent 权限三套机制散落 3 个页面——权限档位（permission_mode）在 ChatView 的面板、审批规则（SessionRule）在 AgentsView 和 PermissionBoundarySettings 双入口、信任区（TrustedZone）在 PermissionBoundarySettings。

### 3.5 【A5·用户案例 2】技能列表：同页两 tab、两个数据域

- 装配中心技能库列：`GET /skills` → DB `skills` 表**全量**（三源 upsert 汇聚 + 幽灵行，`skill_registry_repo.go:378-396`）
- 「技能库扫描」tab：`GET /settings/skills` → **实时扫磁盘**（`skill_scanner.go:70-80`，默认 `~/.claude/skills`，不查 DB）
- 根因三连：① 读路径分裂（`server.go:97` vs `:172`）；② Sync 只 upsert 不 delete（`skill_registry.go:145-227`）；③ `SetSource` 内存级可变（`skill_scanner.go:65-67`，默认路径定义于构造函数 `skill_scanner.go:45-51`），engine 重启即回默认路径，历史扫描行永存。
- c4alpha = DB 中 8 行 source='claude' 的 c4 系技能，其中 **6 行为幽灵行**（源目录 `c4alpha/MindForge/skills` 已删除）、2 行（c4a.analyze、c4alpha-common）指向仍存在的 `~/.cc-switch/skills`。`agent_skills` 无任何 c4 授权，无 agent 实际使用。
- 附带：`POST /settings/skills/scan` 带 path 会静默改写 scanner 源路径（`handlers.go:1669-1671`），影响后续 Sync 采集范围。

### 3.6 【A6】MCP 绑定：一个端点承载 3 个 UI 的字段切片

`PUT /agents/:id/settings` 的调用方：`AgentsView`（agent 字段）、`AgentSettingsPanel`（agent 字段）、`McpBench`（mcp_services 整组覆盖式写入，`useMcpAssembly.ts:29-35`）。任一 UI 打开期间的 GetAgentSettings 快照会被另一 UI 的写入弄陈旧，McpBench 的整组覆盖尤其危险。

### 3.7 弱案例（后端层面，一并收口）

| # | 问题 | 证据 |
|---|---|---|
| B1 | memory_engine 双写端点：`POST /corps` 与 `PATCH /corps/:id/memory-engine` | `handlers.go:1172-1188`；前端只用后者 |
| B2 | `POST /agents` 与 `PUT /agents/:id/settings` 可写同一批 agent 字段（创建 vs 编辑，语义可接受但需声明） | `handlers.go:427-439` vs `:1500-1513` |
| B3 | `PATCH /agents/:id`（role/level/dept）后端有、前端无调用 → 调整部门/级别无 UI 入口 | `server.go:89`、`handlers.go:521-546` |
| B4 | 决策引擎 api_key 与 Provider 加密存储共享底层，SecuritySettings 的加密计数会互相影响 | `decision_engine_handlers.go:181` |
| B5 | `POST /departments`（`server.go:80`）后端有写端点、前端零调用（client.ts 仅有 listDepartments）——与 B3 同类的后门端点 | `server.go:80` |
| B6 | `POST /tasks`（`server.go:127`，CreateTask）后端有写端点、前端零调用——同上 | `server.go:127` |
| B7 | 孤儿组件 `web/src/components/SettingsDialog.vue`：技能扫描的第二个 UI 实现（第 5/31/45 行调用 `listExternalSkills` + `scanExternalSkills`，与 ScanPanel 重复），全前端无 import 引用（死代码，但会干扰 AC-1 式全库搜索验收，应清理） | `SettingsDialog.vue:5,31,45` |

### 3.8 已排除的怀疑项（无需处理）

组织信息（OrgOverview/Dashboard 均只读，后端无 org 更新端点）、记忆配置（MemorySettings 唯一入口，agent 级只读）、决策配置（corp 级唯一）、Python Bridge（管 uv 路径，与工具白名单无字段交集）、SecuritySettings（加密密钥独立实体）。

---

## 4. 设计原则

1. **每个实体只有一个属主页面**：唯一写入口 = 属主页面 + 唯一写端点。其他位置出现该实体信息时，只能：只读展示 + 「去管理」跳转链接。
2. **创建与编辑分离是允许的**：创建表单（如新增成员弹窗）可以写实体字段，但创建完成后，编辑只能回属主页面。属主页面在实体详情中声明。
3. **数据源唯一**：同一实体在所有读路径上必须来自同一个事实来源；「扫描动作」与「库内容」分离——扫描只是采集手段，库内容以 DB 为准。
4. **运行时生效的配置才有资格叫"默认"**：UI 上任何标注"默认"的字段必须参与运行时解析链，否则删除或改名。
5. **优先级链对用户可见**：存在 override/fallback 链的配置（模型），属主页面必须展示最终生效值的解析路径。

---

## 5. 归属决策表（核心输出）

> 状态列：✅=维持现状即合规；🔧=需改造；❓=待业务方拍板（见 §9）

| 实体 | 唯一属主页面 | 唯一写端点 | 其他页面动作 | 状态 |
|---|---|---|---|---|
| Agent 基础信息（persona/temperament/角色/部门/级别） | AgentsView 成员详情 | `PUT /agents/:id/settings`（+ `PATCH /agents/:id` 收编 role/level/dept） | ChatView 面板改只读+跳转，**不保留任何快捷编辑**（已决策 §9.1） | 🔧 已决策 |
| Agent 模型设置（provider/model/partner） | AgentsView 成员详情·模型 tab | `PUT /agents/:id/settings` | ChatView 面板中该区改只读+跳转；凭证解析按成员所选 provider profile 名称匹配（已决策 §9.2） | 🔧 已决策 |
| Agent 工具与权限（allowed_tools/tool_mode/disabled_builtin_tools/permission_mode） | AgentsView 成员详情 | `PUT /agents/:id/settings` | ChatView 面板改只读+跳转；defaultTools 锁定补齐 | 🔧 |
| Agent 技能绑定 | 装配中心（SkillsSettings·skills tab） | `POST/DELETE /agents/:id/skills/:skill` | 废弃 `external_skills` 后门字段 | 🔧 |
| Agent MCP 绑定 | 装配中心（SkillsSettings·mcp tab） | `PUT /agents/:id/settings`（仅 mcp_services/allow_all_mcp 切片） | AgentsView 已只读 ✅；补陈旧快照防护 | 🔧 |
| Provider 凭证（api_key/base_url/enabled） | ProvidersSettings | `POST/PUT/DELETE /providers` | — | ✅ |
| Provider "默认模型" | **删除该字段**（死配置，已决策 §9.2：不保留预填用途，新建成员的模型预填由角色模板 default_model 承担） | — | — | 🔧 已决策 |
| Corp 级引擎默认（agent_backend/langchain_partner） | AISettings | `PUT /settings/ai` | 属主页展示"对哪些成员生效"（当前 0 个则明示） | 🔧 |
| 全局默认模型 | **不作为新概念落地**（已决策 §9.2：运行时只认成员设置里填写的 profile 名称 + 模型；预填由角色模板承担） | — | — | 已决策 |
| 技能库内容（列表） | 装配中心技能库列 | `GET /skills`（DB 为唯一读源） | ScanPanel 降级为"采集动作"面板，不再展示独立技能列表 | 🔧 |
| 技能采集（扫描源路径） | ScanPanel（更名"技能来源管理"） | `POST /settings/skills/scan` + 新增持久化 | 增加幽灵行清理（Sync 补 delete） | 🔧 |
| 审批规则（SessionRule） | PermissionBoundarySettings | `GET/DELETE /tool-approvals/rules*` | AgentsView「权限审批」tab 改只读+跳转 | 🔧 |
| 权限档位（permission_mode） | AgentsView 成员详情·权限区（从 ChatView 面板迁入，与面板降级同批执行） | `PUT /agents/:id/settings` | ChatView 面板只读+跳转 | 🔧 |
| 信任区（TrustedZone） | PermissionBoundarySettings | 现有端点 | — | ✅ |
| 记忆配置 | MemorySettings | `PATCH /corps/:id/memory-engine` | 收编 `POST /corps` 的 memory_engine 参数为仅创建时可选 | 🔧 |
| 组织信息 | OrgOverview（当前只读；未来若提供编辑能力，必须且只能在此扩展） | 未来需新增 `PATCH /corps/:id`（当前无此端点，因此现状不产生混乱） | Dashboard 保持只读 | ✅（现状合规；新增编辑时受本行约束） |
| 决策引擎 | DecisionSettings | `GET/PATCH /corps/:id/decision-engine` | — | ✅ |
| 加密密钥 | SecuritySettings | 现有端点 | — | ✅ |

### 5.1 Agent 编辑入口收敛方案（A1 的解法）

**决策（已拍板 §9.1，2026-10-16）**：AgentsView（团队页面）成员详情为 Agent 全部可编辑字段的**唯一**属主；`AgentSettingsPanel`（ChatView 右侧栏）降级为**只读名片 + 「前往成员详情」跳转**，**不保留任何快捷编辑**（含 max_turns 等白名单项一律不保留）。

理由（三选一比较后）：
- 方案 a（收敛到 AgentsView）：与"创建后编辑回属主页"原则一致；详情页已有 6 tab 结构，容纳权限档位编辑无压力；改动集中在 Panel 降级。✅ 已采纳
- 方案 b（收敛到 AgentSettingsPanel）：聊天场景近，但该面板是聊天页子组件，承载 6 tab 不现实。
- 方案 c（维持双入口但对齐行为）：治标不治本，4 处行为分叉仍需人肉同步，违背本 spec 初衷。

同时必须修复 4 处分叉：permission_mode 编辑器迁入 AgentsView；model 语义收敛（见 5.2）；provider 旧枚举标签清理为 DSN_46 后的 langchain-only；defaultTools 锁定逻辑在属主页强制。

### 5.2 模型配置语义重构（A2 的解法，§9.2 已拍板）

目标态（**已决策 2026-10-16**）：

```
运行时解析链（对用户可见，展示在 AgentsView 模型 tab）:
  凭证/供应商: 按成员模型设置里填写的 provider profile 名称精确匹配
              provider_configs（ProvidersSettings 属主，profile 仅含凭证信息，无 model 字段）
  模型: agent.model（属主页面设置）
    → 为空时: 角色模板 default_model（role_templates，只读参考，兼作新建成员预填）
    → 仍为空: langchain partner SDK 内置默认
引擎默认: AISettings 的 langchain_partner 仅作 provider 为空时的回退（页面上明示当前实际生效成员数）
```

具体动作：
1. **【已决策 §9.2】删除 ProvidersSettings 的 model 字段**：表单、`POST/PUT /providers` 请求体、`provider_configs.config` JSON 的 `"model"` 键全部移除（含新建成员弹窗从 config 继承 model 的逻辑——继承链改为只继承 type/partner，模型预填改用角色模板 default_model）。
2. **【已决策 §9.2】凭证解析改为按 profile 名称匹配**：`resolveProviderCredentials`（`engine.go:942-990`）从"按 type+partner 模糊匹配"改为"按成员设置里引用的 provider config 名称（provider_configs.name，UNIQUE）精确匹配"。成员模型 tab 的 Provider 下拉即 profile 名称列表；profile 被删除时成员设置给出明确的"凭证缺失"提示而非静默回退环境变量。
3. 统一默认模型值为单一常量（建议 `internal/provider` 包内 `DefaultModels` 表，前端经 API 获取；**改造范围必须覆盖 6 类位置**：AgentsView 表单/placeholder、AgentSettingsPanel placeholder、migrations 模板默认、`provider_handlers.go` ping 回退、**`internal/engine/seed.go:351-528` 的 16 处角色模板种子**——seed 不改则每个新 corp 持续产生不一致数据）。
4. **【已决策 §9.5】补齐 `IsValidPartner` 支持 gemini**：修复 DSN_46 §5.3 已决策但未落地的缺口（`SupportedLangChainPartners` 标识符在代码中不存在，IsValidPartner 未同步）。同步修复 `handlers.go:1585`、`org.go:105-109` 的请求校验。
5. model 字段支持清空（`req.Model` 增加显式 null 语义）。
6. `agents.provider` 列默认值迁移为 'langchain'。
7. AgentsView 模型 tab 展示"当前生效：profile=X, model=Y（来源：成员设置/模板/引擎默认）"。

### 5.3 技能体系数据源统一（A3+A5 的解法）

1. **读**：`GET /skills`（DB）为技能库唯一读源；ScanPanel 不再渲染独立技能列表，改为「来源管理」：显示当前扫描源路径 + 扫描动作 + 扫描结果 diff（新增/更新/将清理）。
2. **【已决策 §9.3】写/清理——硬删 + 审计日志**：`Sync()` 补 delete 分支，扫描源中已消失的行直接删除（DB 无外键依赖），删除前写审计日志记录被清理的技能名与原 file_path。
3. **【已决策 §9.4】扫描源持久化单路径**：`SetSource` 改为持久配置（corp 级或全局配置表），杜绝"重启即回默认路径但历史行永存"；多路径并列不支持，等有真实需求再做。
4. **绑定单轨化**：废弃 `PUT /agents/:id/settings` 的 `external_skills` 字段（当前无 UI 调用，属后门），`ReauthorizeAgentSkills` 仅保留内部迁移用途并标注 deprecated。
5. **幽灵行一次性清理**：上线时执行一次清理脚本（源目录不存在的 source='claude' 行，硬删 + 审计日志，§9.3 已决策），c4alpha 系中的 6 行幽灵即在此列（另 2 行指向仍存在的 `~/.cc-switch/skills`，属合法存活）。
6. **死代码清理**：删除孤儿组件 `SettingsDialog.vue`（技能扫描的第二个 UI 实现，无引用），避免干扰后续「全前端唯一调用方」验收。

### 5.4 审批规则与权限层收敛（A4 的解法）

- 审批规则（SessionRule）：唯一管理入口 = PermissionBoundarySettings；AgentsView「权限审批」tab 改只读列表 + 跳转。
- 权限档位（permission_mode）：编辑器迁入 AgentsView 成员详情（权限区），**必须与 AgentSettingsPanel 降级同批上线**（否则出现档位编辑空窗），ChatView 面板随 5.1 降级。
- 结果：权限三套机制入口统一为「成员详情管自己（档位）+ 权限边界页管全局（审批规则/信任区）」，心智模型为"个人的去个人页，全局的去设置"。

### 5.5 MCP 绑定与端点切片（A6 的解法）

- 保持装配中心为 MCP 绑定唯一入口（AgentsView 已只读 ✅）。
- 后端将 `PUT /agents/:id/settings` 按字段域拆分校验：McpBench 的覆盖式写入改为「读-合并-写」或引入 `PATCH` 语义/ETag 乐观锁，防止陈旧快照整组覆盖。
- AgentSettingsPanel 降级后（5.1），该端点的 UI 调用方剩 2 个（AgentsView 全字段、McpBench 仅 MCP 切片），冲突面大幅缩小。

---

## 6. 非目标

1. 不改任何运行时引擎行为（模型解析链本身保持现有优先级，只做展示与死配置清理）。**豁免声明**：① model 字段支持清空（5.2.4）会改变 API 语义并使解析走入回退分支；② partner 枚举补齐 gemini（5.2.3）会使此前被 400 拒绝的请求变为可成功运行——这两项改变的是"可选值的可达性"而非优先级链本身，特此豁免。
2. 不重做权限模型（DSN_26 的档位/审批规则/信任区架构不动，只收敛入口）。
3. 不引入新的全局配置项（"全局默认模型"明确不作为新概念落地）。
4. 不处理 CLI 与测试代码中的旧别名（`sonnet` 等），仅清理产品 UI 与 API 链路。
5. 组织信息编辑能力（OrgOverview 目前只读）是否补齐，超出本 spec 范围。

---

## 7. 分阶段迁移计划（§9.6 已决策：P0+P2 先行，P1 次之，P3/P4 随迭代）

| 阶段 | 内容 | 风险 |
|---|---|---|
| P0 数据治理（可独立先行） | 幽灵技能行一次性清理；`agents.provider` 默认值迁移；默认模型常量统一（含 seed.go 16 处）；孤儿组件 SettingsDialog.vue 删除 | 低，纯数据/死代码修复 |
| P1 只读降级 + 档位迁移（同批，§9.1 已决策） | AgentSettingsPanel 降级为只读+跳转（**全量降级，无快捷编辑白名单**，含 permission_mode/model 只读化）；**permission_mode 编辑器同步迁入 AgentsView**；AgentsView 权限审批 tab 改只读+跳转 | 中，聊天场景编辑入口全部移除（业务方已确认接受） |
| P2 语义修正 + 入口补齐（§9.2 已决策） | **删除 ProvidersSettings model 字段（表单+API+DB config 键）**；**凭证解析改为按成员所选 profile 名称精确匹配**；新建弹窗继承链改造（只继承 type/partner，模型预填走角色模板）；AISettings 生效说明；model 可清空；partner 枚举统一；`PATCH /agents/:id` 的 role/level/dept 前端 UI 收编进 AgentsView（消除 B3 无入口问题） | 中，凭证解析链变更需兼容存量数据（provider 为空/旧 partner 值） |
| P3 结构收敛 | external_skills 字段废弃；Sync delete 分支；SetSource 持久化；`POST /departments`、`POST /tasks` 后门端点决策（补 UI 或文档化废弃） | 中 |
| P4 防御加固 | agents settings 端点拆片/乐观锁 | 中 |

---

## 8. 验收标准（每条可测）

1. **AC-1**：对每个 §5 表中实体，全前端（web/src，测试与已删除的死代码除外）搜索其写 API 调用，恰好只有属主页面命中。注：「Agent MCP 绑定」与「Agent 基础信息/模型/工具」共用 `PUT /agents/:id/settings`，静态搜索不可判定——该行验收改为**切片级断言**：AgentsView 与 McpBench 的请求体字段集不相交（前者不含 mcp_services/allow_all_mcp，后者仅含这两者）。
2. **AC-2**：`AgentSettingsPanel.vue` 中不存在任何对 `updateAgentSettings` 的调用；面板内每个原编辑区有「前往成员详情」链接且路由正确。
3. **AC-3**：`GET /skills` 返回的每一行，其 file_path 存在于磁盘或 source='bundled'（无幽灵行）；`GET /skills` 与 ScanPanel 扫描结果的差集为空（同一数据域）。
4. **AC-4**：运行一个 `agents.provider` 为空的旧成员，其模型解析结果与 AgentsView 模型 tab 展示的"当前生效"标注一致。
5. **AC-5**：全代码库（web/src + internal/，测试除外）搜索默认模型字面量 `claude-sonnet`，仅命中单一常量定义处及其引用——**含 `internal/engine/seed.go` 的 16 处与 AgentSettingsPanel.vue 的 placeholder**。
6. **AC-6**：`PUT /agents/:id/settings` 传 `external_skills` 字段时返回 400 或被忽略并在响应中标注 deprecated。
7. **AC-7**：AgentsView 权限审批 tab 无 `removeApprovalRule` 调用；删除审批规则的 UI 仅存在于 PermissionBoundarySettings。
8. **AC-8**：成员页选择 gemini partner 后保存，要么成功要么选项不出现——不存在"可选但保存 400"状态。
9. **AC-9**：AgentSettingsPanel 降级与 permission_mode 编辑器迁入 AgentsView 在同一次发布中上线（无档位编辑空窗）。
10. **AC-10**：ProvidersSettings 表单与 `POST/PUT /providers` 请求体中不存在 model 字段；`provider_configs.config` JSON 不再写入 `"model"` 键。
11. **AC-11**：运行时凭证解析按成员设置引用的 profile 名称（provider_configs.name）精确匹配；引用的 profile 被删除时，成员模型 tab 显示明确的"凭证缺失"告警，而非静默回退环境变量。

---

## 9. 决策记录（全部已拍板，2026-10-16，业务方）

| # | 问题 | 决策 |
|---|---|---|
| 9.1 | AgentSettingsPanel 降级后，聊天场景是否保留任何快捷编辑？ | **不保留。所有成员相关更改必须在团队页面（AgentsView）进行。** |
| 9.2 | ProvidersSettings 的 model 字段去留 | **直接删除。** 凭证解析只匹配成员模型设置里填写的 provider profile 名称（provider_configs.name 精确匹配）；新建成员的模型预填由角色模板 default_model 承担。 |
| 9.3 | 幽灵技能行清理策略 | **硬删 + 审计日志**（源不存在即删，删除前记录技能名与原 file_path）。 |
| 9.4 | 扫描源路径是否支持多路径并列 | **持久化单路径即可**，多路径等有真实需求再做。 |
| 9.5 | gemini partner 补齐还是移除 | **补齐 IsValidPartner**（修复 DSN_46 落地缺口，不改 DSN_46）。 |
| 9.6 | P0-P4 排期优先级 | **P0+P2 先行（低风险高感知），P1 次之，P3/P4 随迭代。** |

---

## 附录 A：本次调研排除项与依据

见 §3.8。组织信息、记忆配置、决策配置、Python Bridge、SecuritySettings 均验证为单一入口或只读，不列入改造。

## 附录 B：关键证据文件索引

- Agent 双编辑 UI：`web/src/views/AgentsView.vue`、`web/src/views/ChatView.vue:286-291`、`web/src/components/AgentSettingsPanel.vue`
- 模型死配置：`internal/engine/engine.go:942-990`（resolveProviderCredentials 函数体）、`web/src/views/settings/ProvidersSettings.vue:459-467`
- 默认模型硬编码 6 类位置：`AgentsView.vue:261/341/397/794`、`AgentSettingsPanel.vue:125`、`migrations.go:339/383`、`provider_handlers.go:422`、`internal/engine/seed.go:351-528`（16 处，勘误：实施计划基线核实为 16 处，早期误计 18 处）
- 优先级链：`internal/engine/backend_resolve.go:32-102`
- 技能双数据源：`internal/api/server.go:97` vs `:172`、`internal/engine/skill_registry.go:145-227`、`internal/config/skill_scanner.go:45-80`
- 技能绑定双轨：`internal/api/handlers/handlers.go:1545-1547`、`internal/engine/skill_migration.go:142-206`
- 审批规则双删：`web/src/views/AgentsView.vue:204-230`、`web/src/components/SessionRulesPanel.vue:23-46`
- c4alpha：运行时库 `~/.corpit/corps/Corpit IT/corp.db` 的 `skills` 表（source='claude'，8 行 c4a 系：6 行幽灵 + 2 行指向仍存在的 `~/.cc-switch/skills`）

## 附录 C：审计与决策记录

本 spec 经独立审计子代理两段式审计（事实准确性 + 完整性/冲突），审计结论「有条件通过」，全部 14 项修改建议（2 Critical、7 Major、5 Minor）已于 v2 落实。审计发现的要点：defaultTools 实为 15 个、seed.go 存在 16 处默认模型硬编码（Critical，早期误计 18 处，实施计划基线勘误）、P1/P3 存在档位编辑空窗（Critical，已改为同批上线）、`external_skills` 不会覆盖 human 授权（表述已修正）、gemini 移除方案与 DSN_46 冲突（已标注）、DSN_26 术语编号误用（已改称权限档位）。

v3（2026-10-16）：落实业务方全部 §9 决策——9.1 聊天面板全量降级、无快捷编辑；9.2 删除 Provider model 字段、凭证按 profile 名称精确匹配；9.3 幽灵行硬删+审计日志；9.4 扫描源持久化单路径；9.5 补齐 IsValidPartner（修复 DSN_46 缺口）；9.6 排期 P0+P2 → P1 → P3/P4。新增 AC-10/AC-11，状态转 **Accepted**。
