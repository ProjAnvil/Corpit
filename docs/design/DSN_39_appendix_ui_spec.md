# DSN_39 附录：技能装配台 UI/UX 设计规范 v1.0

> 来源：UIUX 设计师产出（2026-10-01），DSN_39 前端实施的组件级契约。置信度标注：【已验证惯例】= 库内先例；【行业趋势】= 主流做法；【我的推断】= 经验判断。

## 0. 决策速览

| # | 决策 | 结论 |
|---|------|------|
| D1 | 入口位置 | 升级 `/settings/skills` 为「技能中心」，页内双 tab（装配台 + 扫描），不新增路由 |
| D2 | 布局 | 左 agent 列表 / 中 已装配区（drop target）/ 右 技能库（palette） |
| D3 | 拆卸交互 | 仅 X 按钮 + 键盘，**不做"拖出即拆"** |
| D4 | 操作反馈 | 乐观更新 + pending 卡片 + toast（成功/失败/重复三分支） |
| D5 | AgentsView 技能 tab | 改只读展示 + 前往装配台链接 |
| D6 | 总览矩阵视图 | 不做（YAGNI） |

## 1. 用户流程

**装配（主流程）**：设置 → 技能 →（默认装配台 tab）→ 左栏点选 agent → 右栏技能库拖卡片入中部 / 键盘 Tab 聚焦卡片后 Enter → 卡片以 pending 态落入 → API 成功转正式卡 + success toast；失败移除卡片 + error toast。

**拆卸**：中部已装配卡 hover → X 按钮（pinned 卡无 X、显示 Lock）→ 卡片即时移除（乐观）→ success toast；失败则卡片回原位 + error toast。

**发现新技能**：装配台 tab 右上「扫描」入口 / 技能库空态链接 → 切扫描 tab → 扫描完成 → 库自动刷新。

**从 Agent 详情进入**：AgentsView → 某成员「技能」tab（只读）→「前往装配台」→ `/settings/skills?agent=:id` 预选该成员。

## 2. 信息架构

- `/settings/skills` 升级为技能中心：`SettingsView.vue` 菜单零改动；`<main>` 容器在 skills 路由时放宽为 `w-full max-w-[1400px] px-6 py-6`（其余路由维持 `max-w-2xl mx-auto px-8 py-6`）。页面 h2 改「技能中心」。
- Deep link：装配台选中态用 query param `?agent=:id` 承载（不增子路由）。
- AgentsView「外部技能」tab：更名「技能」，图标 `FolderSearch`→`Puzzle`；内容改只读列表 + 「前往装配台」按钮；移除 `selectedExternalSkills` 编辑逻辑与 `handleSave` 中 `external_skills` 提交（后端保持兼容）。
- 总览矩阵视图不做：操作界面而非审计视图；左栏数量徽标已给概览；审计诉求由 `/audit` 承接。
- 契约：`GET /agents` DTO 需含 `skills_count`（后端已在 DSN_39 §6 提供）。

## 3. 页面线框

```
┌─────────────────────────────────────────────────────────────────────────┐
│ SettingsView 左侧菜单（不变）           │ 技能中心                        │
│ ┌─ 菜单 ─┐ ┌──────────────┬──────────────────────────┬────────────────┐ │
│ │        │ │ 成员      🔍 │ 已装配 · 李雷 产品经理  6 │ 技能库      🔍  │ │
│ │        │ │ ┌──────────┐ │ ──────────────────────── │ ─ 内置软技能 ─ │ │
│ │        │ │ │● 李雷 PM 6│ │ ┌─────────────────────┐ │ ┌──────────┐  │ │
│ │        │ │ │○ 韩梅 ENG4│ │ │◆ divergent-think 🔒 │ │ │◆ xxx  [+]│  │ │
│ │        │ │ │○ Bob CEO 3│ │ │  角色默认 · 不可拆卸  │ │ │  desc     │  │ │
│ │        │ │ │           │ │ └─────────────────────┘ │ └──────────┘  │ │
│ │        │ │ │           │ │ ┌─────────────────────┐ │ ─ Claude ──── │ │
│ │        │ │ │           │ │ │◆ web-search      ✕ │ │ ┌──────────┐  │ │
│ │        │ │ │           │ │ │  手动装配            │ │ │◆ yyy ✓已装│  │ │
│ │        │ │ │           │ │ └─────────────────────┘ │ └──────────┘  │ │
│ │        │ │ │           │ │ ┌─────────────────────┐ │ ─ 工作区 ──── │ │
│ │        │ │ │           │ │ │◆ pdf-export ⏳      │ │ ┌──────────┐  │ │
│ │        │ │ │           │ │ │  装配中…             │ │ │◆ zzz  [+]│  │ │
│ │        │ │ │           │ │ └─────────────────────┘ │ └──────────┘  │ │
│ │        │ │ └──────────┘ │ (虚线高亮 = drop target)  │ (palette,滚动) │ │
│ │        │ └──────────────┴──────────────────────────┴────────────────┘ │
│ └────────┘  [装配台 | 技能库扫描]  ← 页内 tab                            │
└─────────────────────────────────────────────────────────────────────────┘
```

- 左栏 `AgentPickList`（w-56~60）：头像色块 + 名字 + role 小字 + `badge badge-sm` 已装数量。选中态 `bg-primary/10 text-primary`。
- 中栏 `InstalledSkillPanel`（flex-1，主 drop target）：标题 = agent 名 + 角色副行 + 计数；卡片单列堆叠；drop 态 `border-2 border-dashed border-primary bg-primary/5`。
- 右栏 `SkillLibraryPanel`（w-[360px] 固定，内滚动）：搜索框 + 按来源三组。
- 拖拽方向右→中（Fitts 定律）。
- 响应式 `<lg`：顶部 agent 横向滚动/select + 上下堆叠（已装在上、库在下）；触屏靠"+"点击装配覆盖。

## 4. 组件清单

新增目录 `web/src/components/skills/`：

| 组件 | 职责 | props / emits |
|---|---|---|
| `views/settings/SkillsSettings.vue`（改造） | 技能中心壳：页头 + 页内 tab + 扫描面板 | 状态 `activeTab: 'assembly' \| 'scan'` |
| `components/skills/AssemblyBench.vue` | 三栏编排 + 数据加载 + 选中 agent + `?agent=` query 同步 | props: `preselectAgentId?`；提供 `refreshLibrary()` |
| `components/skills/AgentPickList.vue` | 左栏列表、数量徽标、空/骨架/错误态 | props: `agents, selectedId, counts?`；emits: `select(id)` |
| `components/skills/InstalledSkillPanel.vue` | 中栏 drop target、pending/回滚、空态 | props: `agent, skills, pendingSkills, draggingSkill?`；emits: `detach(skillName)` |
| `components/skills/InstalledSkillCard.vue` | 单张已装卡 | props: `skill, pending?`；emits: `detach` |
| `components/skills/SkillLibraryPanel.vue` | 右栏搜索 + 分组 + 空/错误态 + 拖拽源管理 | props: `skills, installedNames, agentId?`；emits: `attach(skillName)`、`scan-request()` |
| `components/skills/LibrarySkillCard.vue` | 单张库卡：draggable、已装态、禁用态、Enter 装配 | props: `skill, installed, disabled`；emits: `attach` |
| `components/skills/AgentSkillsReadonly.vue` | AgentsView 只读 tab | props: `agentId`；内含前往装配台 link |
| `components/skills/ScanPanel.vue` | 现扫描 UI 迁出 | emits: `scanned()` |
| `composables/useSkillAssembly.ts` | attach/detach 封装：乐观插入→落定/回滚 + toast | 单测友好，不依赖组件 |

不建全局 Pinia store（装配状态生命周期=页面会话）。

## 5. 交互规格

### 5.1 DnD（原生 HTML5，CreateRoomDialog 先例）

| 元素 | 触发 | 反馈 |
|---|---|---|
| 库卡（源） | `dragstart` | `opacity-40 ring-1 ring-primary/40`；`dataTransfer.setData('text/plain', name)`、`effectAllowed='copy'`；组件层记录 `draggingSkill` |
| 库卡（源） | `dragend`/`drop` | 恢复、清空 `draggingSkill`（150ms ease-out） |
| 已装区（目标） | `dragenter`/`dragover`（`draggingSkill` 非空且未装配） | 虚线高亮 + 空态中央「拖到此处装配给 {agent}」（120ms） |
| 已装区 | `dragleave`/`drop` | 移除高亮 |
| 已装区 | `drop` 且已装配 | 目标区 `shake`（水平 ±4px，300ms 单次）+ toast info，**不发请求** |
| 新装卡 | drop 接收 | pending 卡 → 落定 `scale .96→1 + fade`（150ms） |
| pinned 库卡 | 尝试拖拽 | `draggable=false`、`cursor-default`、Lock + 「默认」badge，tooltip「角色默认技能，已随角色装配」 |
| 未启用库卡 | 拖/点 | 禁用态 + 「未启用」badge（badge-ghost） |

### 5.2 拆卸（仅 X 按钮）

- 已装卡 hover 时 X 显现（`opacity-0 group-hover:opacity-100`，键盘聚焦同显）。
- click → 乐观移除 + toast success；失败卡片回原位 + toast error。
- pinned 卡不渲染 X，渲染 Lock（`text-base-content/25`）+ badge「默认」+ tooltip。
- 409 防御：卡片回原位 + toast「默认技能不可拆卸」+ refetch。
- 无确认弹窗（可逆操作，可撤销优于确认）。

### 5.3 乐观更新

- 装配：pending 卡立即插入（`opacity-60` + `loading loading-spinner loading-xs` 右上角）；成功转正式；失败移除 + toast error 透传后端 reason。
- pending 期间该技能库卡 `+` 禁用；其他技能操作不阻塞。
- 切换 agent：直接 fetch 目标 agent；pending 不本地续传。

### 5.4 已装配标记（防重复）

视觉（`bg-secondary/10` + Check + badge「已装配」）+ 交互（`aria-disabled`、`draggable=false`）+ drop 时二次校验（shake + info toast）。

### 5.5 origin 展示

badge（title 展开）：`builtin`→系统预置；`human`→手动装配；`system`→系统授予；agentID→「{agent 名} 装配」。

## 6. 状态矩阵

| 区域 | Loading | Empty | Error | 操作中 |
|---|---|---|---|---|
| Agent 列表 | 骨架 5 行灰条 | 空态 + 「前往团队」→/agents | 区内联 error + 重试 | — |
| 已装配区 | 骨架 3 卡 | 「从右侧技能库拖入技能…」 | 内联 + 重试 | pending 卡；X 单卡禁用 |
| 技能库 | 骨架 6 卡 | 「技能库为空」+「前往扫描」 | 内联 + 重试 | 被操作卡 spinner |
| 搜索空结果 | — | 「没有匹配的技能」+ 清除链接 | — | — |

tab 切换无 loading（常驻缓存 + 静默 revalidate）。错误文案自然语言，不暴露错误码。

## 7. 视觉规格（DaisyUI 5 语义 token）

| 用途 | 类名 |
|---|---|
| 三栏底 | 各 `bg-base-100`，外层 `bg-base-200` |
| 库卡默认 | `bg-base-200 rounded-xl p-3 border border-base-300/50 hover:bg-base-300` |
| 库卡 dragging | `opacity-40 ring-1 ring-primary/40` |
| 库卡已装 | `bg-secondary/10 border-secondary/20` |
| drop 高亮 | `border-2 border-dashed border-primary bg-primary/5 rounded-xl` |
| pending 卡 | `opacity-60` + `loading loading-spinner loading-xs text-primary` |
| 来源 badge | `badge badge-sm badge-outline`；bundled→`text-secondary`、claude→`text-info`、workspace→`text-accent` |
| pinned | `Lock w-3 h-3 text-base-content/25` + `badge badge-sm badge-primary badge-outline`「默认」 |
| 数量徽标 | `badge badge-sm badge-ghost` |
| X 按钮 | `btn btn-ghost btn-xs btn-square text-base-content/40 hover:text-error hover:bg-error/10` |
| 动画 | 入列 150ms ease-out；shake 300ms；高亮 120ms；全部 `motion-reduce:transition-none motion-reduce:transform-none` |
| 焦点态 | 可交互元素 `focus-visible:ring-2 ring-primary ring-offset-2 ring-offset-base-100` |
| 触控目标 | 库卡 ≈56px 高、X 32px 视觉 + 命中区 ≥44px |

## 8. 无障碍

1. WCAG 2.5.7：拖拽有双替代——库卡即 button（Enter/Space=装配）+ `+` 图标；X 是真 button。
2. 不用已废弃的 `aria-grabbed`/`aria-dropeffect`；原生 button 语义 + toast（`role="status"`）播报结果。
3. 库卡单一 focus stop；已装卡仅 X 可聚焦。
4. pinned/禁用用 `aria-disabled` + 文字 badge + tooltip 说明原因。
5. 键盘全流程：↑↓ 换 agent → Tab 到库 → ↑↓ 移动 → Enter 装配 → Tab 到 X → Enter 拆卸。

## 9. i18n key 清单（`skills.*`，zh-CN/en-US 双份）

```
skills.tabs.assembly / skills.tabs.scan
skills.assembly.title / subtitle / agentColumn / installedTitle / installedCount
skills.assembly.libraryTitle / librarySearchPlaceholder
skills.assembly.emptyAgentsTitle / emptyAgentsHint / emptyAgentsAction
skills.assembly.emptyInstalled / emptyLibraryTitle / emptyLibraryHint / emptyLibraryAction
skills.assembly.searchNoResult / searchClear
skills.assembly.installedBadge / defaultBadge / disabledBadge
skills.assembly.pinnedTooltip / disabledTooltip / dropHint / detach
skills.assembly.origin.builtin / origin.human / origin.system / origin.agent
skills.source.bundled / claude / workspace
skills.toast.attached / detached / duplicate / attachFailed / detachFailed / pinnedDenied
skills.error.loadAgents / loadLibrary / loadInstalled / retry
skills.agentsTab.hint / gotoBench / empty
```

## 10. 边缘场景

| 场景 | 处理 |
|---|---|
| name 跨 source 重名 | 库卡 key=`name::source`；attach 按名称经后端优先级解析（DSN_39 §5.4）；installed 判断按 name |
| enabled=false | 显示但禁用，不可拖不可点 |
| 128KB 聚合超限 | POST 失败乐观回滚 + reason 透传 toast |
| 并发 409 | 回滚 + toast + 静默 refetch |
| agent 被删除 | GET 404 → 中栏错误态 + 跳回列表第一项 + toast |
| 快速重复拖两次 | 前端 installed 集合校验，shake + info，不发请求 |
| 断网 | 失败回滚 + toast；重连手动重试 |
| 扫描期间装配 | 扫描另一 tab，完成 emit 后库静默刷新 |

（WAI-ARIA APG 已移除独立 DnD pattern；`aria-grabbed`/`aria-dropeffect` 自 ARIA 1.1 废弃——见 w3.org WAI-ARIA 1.2 与 WCAG 2.2 SC 2.5.7。）
