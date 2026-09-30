# DSN_40 附录：MCP 服务管理 + MCP 装配 UI/UX 设计规范

> 来源：UIUX 设计师产出（2026-10-01）。组件级契约，DSN_40 前端实施依据。

## 0. 决策速览

| # | 决策 | 结论 |
|---|------|------|
| D1 | 信息架构 | 方案 A：技能中心升级「装配中心」，tab = 技能装配 \| MCP 装配 \| 技能库扫描；MCP 管理+装配同 tab |
| D2 | 布局 | 复用三栏；allow_all = 中栏顶部开关条；开启时白名单**置灰禁用不隐藏**；claude-only = 左栏 Lock 预标 + 中栏 banner 双层 |
| D3 | 服务表单 | Modal（新建/编辑共用）；transport 三选一 radio tiles（stdio 默认 | HTTP「Streamable HTTP」| SSE「旧版协议」）；条件字段；headers/env 行编辑 + 脱敏 chips（值不回显，留空=保持不变） |
| D4 | 连接测试 | 卡片级 test 按钮，五态（idle/testing/ok/error+消息）；**失败不阻止保存**；enabled=false 允许测试不可装配 |
| D5 | 装配交互 | 只点击不 DnD（服务少+卡片多操作）；乐观更新整组快照回滚；allow_all 切换**无确认弹窗**（预防性文案实时预告：开=「可使用全部已启用服务（当前 n 个）」，关非空=「仅使用已装配 n 个」，关空=warning「将无法使用任何 MCP 服务」） |
| D6 | 状态矩阵 | 九态（加载中/agents 失败/services 失败/无 agent/无服务/allow_all on/白名单空/非 claude/test 中），见 §6 |
| D7 | 组件 | 新增 `components/mcp/` 6 件 + `useMcpAssembly.ts`；改造 SkillsSettings(→装配中心 3 tab+query 同步)/AgentPickList(lockedIds prop)/ConfirmDialog(confirmVariant prop)/AgentsView(工具 tab 挂只读摘要) |
| D8 | AgentsView | 工具 tab 增「外部 MCP 服务」只读摘要（allow_all 行 + 服务 chips + 深链 `?tab=mcp&agent=`）；「MCP 工具」→「内置 MCP 工具」 |

## 1. 信息架构

- 路由 `/settings/skills` 保留 + `alias: '/settings/assembly'`；菜单 label `settings.skills`「技能」→「装配中心」；页面 h2「装配中心」。
- tab↔query 双向同步 `?tab=skills|mcp|scan`（legacy `assembly`→`skills`）；`?agent=` 两个装配 tab 共享（各自持有 selectedId，切 tab 不丢）。

## 2. 线框（lg）

```
装配中心  /settings/skills?tab=mcp&agent=agt_7
┌─────────────┬──────────────────────────────┬──────────────────┐
│ 成员         │ ┌──────────────────────────┐ │ MCP 服务库 [新建] │
│ ● Ava CEO 5 │ │ 🔌 允许使用全部 MCP 服务  │ │ ┌────────────┐   │
│ ○ Bob🔒 2   │ │    [toggle ●] 开          │ │ │github [HTTP]│   │
│ ○ Cy  QA    │ │    可使用全部已启用(3)     │ │ │✓已装配 ●启用 │   │
│             │ └──────────────────────────┘ │ │[测试][编辑][🗑]│   │
│             │ 已装配服务 · 2 项             │ └────────────┘   │
│             │ ┌ github [HTTP]      卸下 ┐  │ ┌ fs [STDIO] ┐   │
│             │ └ filesystem [STDIO] 卸下┘  │ └────────────┘   │
│             │ (allow_all=on 时置灰+说明条) │                  │
└─────────────┴──────────────────────────────┴──────────────────┘
非 claude 选中：中栏 alert-info banner「仅对 Claude 引擎生效，{name} 使用 {provider}」+ 全区 disabled；
左栏非 claude 行尾 Lock（title「该 Agent 引擎不支持 MCP」）。
```

表单 modal：名称 / transport 三 tiles / stdio→command(mono)+args(textarea 每行一参数)+env 行编辑 / sse|http→url+headers 行编辑（chips「[Authorization] 已配置 n 项」+ 添加行 value=password 显隐；重复 key 行内标红）/ 后端错误 alert 顶部 / dirty 时 Esc→ConfirmDialog 放弃确认。

## 3. 组件契约

| 组件 | props | emits/expose |
|---|---|---|
| `McpBench.vue` | preselectAgentId? | expose refreshServices()；三栏容器，持 agents/services/settings 与 ?agent= 深链 |
| `McpServicePanel.vue` | services, installedIds, pendingIds, attachDisabledReason: 'allow-all'\|'provider'\|null, loading, error | attach/test/edit/request-delete/toggle-enabled/create/retry |
| `McpServiceCard.vue` | service, installed, pending, attachDisabled, testing, testResult, testMessage | 同上逐项 |
| `McpServiceFormModal.vue` | open, initial?, submitting, serverError? | submit(payload)/cancel |
| `McpAssignPanel.vue` | agent, allowAll, allowAllPending, assigned, pendingIds, providerBlocked, allEnabledCount, loading, error | toggle-allow-all/detach/create-request/retry |
| `AgentMcpReadonly.vue` | agentId | 内部深链 router-link |

`useMcpAssembly.ts`：attachService/detachService（mcp_services 整组快照回滚，PUT settings）、setAllowAll（布尔快照回滚）；toast 文案集中。

## 4. 视觉

transport badge：stdio=badge-ghost、http=badge-outline text-info、sse=badge-outline text-warning（mono 11px）。卡片容器/已装配态与 LibrarySkillCard 同构（bg-secondary/10 border-secondary/20）。图标：Plug（服务）、Radio（测试）、TriangleAlert、Lock。开关条 `bg-base-200 rounded-xl border p-3` + toggle-primary。置灰行 opacity-50 + 行级 disabled。banner=alert-info。全部 motion-reduce。

## 5. 状态矩阵（摘）

- 全载中：三栏 skeleton；agents 失败：左栏 error+重试，右栏正常；services 失败：右栏 error+重试，中栏开关条正常。
- 无服务：右栏空态+「新建服务」primary CTA；中栏 allow_all 可开（计数 0）+「还没有 MCP 服务」。
- allow_all=on：中栏说明条「已允许使用全部服务，个别装配已停用；关闭开关后恢复编辑」；右栏装配入口 disabled（Lock）。
- 非 claude：中栏 banner + 全禁用只读现值；右栏管理不受影响（装配按钮 disabled）。
- test 中：该卡全操作禁用+spinner；error：卡片底部内联错误行（aria-live=polite）。
- 深链 `?tab=mcp&agent=` 且非 claude：直接呈现 banner 态。

## 6. i18n（`mcp.*` 命名空间 + 改名 key）

`settings.skills`→「装配中心」；`skills.tabs.{skills,mcp,scan}`（assembly→skills 改名）；`mcp.assembly.*`（subtitle/allowAllLabel/allowAllHintOn/Off/OffEmpty/disabledByAllowAll/installedTitle/installedCount/emptyInstalled/emptyInstalledNoServices/createFirst/detach/providerBanner/providerLock/attachLockedByAllowAll）；`mcp.service.*`（newButton/formTitleNew/formTitleEdit/name*/transport*/command*/args*/env*/url*/headers*/headersConfigured/headersAdd/headerKeyPlaceholder/headerValuePlaceholder/headerKeepHint/headerDupKey/save/cancel/discardTitle/discardBody/deleteTitle/deleteBody/deleteConfirm/enabledLabel/notEnabledBadge/notEnabledTooltip/test/testing/testOk/testFailed/testNote）；`mcp.toast.*`（attached/detached/duplicate/attachFailed/detachFailed/allowAllOn/allowAllOff/allowAllOffEmpty/allowAllFailed/created/updated/deleted/saveFailed/deleteFailed/testOk/testFailed/enabledToggled）；`mcp.error.*`；`mcp.agentsTab.*`（title/allowAllOn/assignedCount/goto/empty/providerHint）；`agents.tools.builtinMcp`。

## 7. 无障碍

tab 补 aria-selected + tabpanel；transport=fieldset/legend+radio；headers 删除行 aria-label；test 结果 aria-live=polite；disabled 用属性级+文字 badge 非 pointer-events；ConfirmDialog 破坏性默认焦点=取消；modal 关闭焦点还原触发按钮；MCP 卡外层 div + 独立 button（避免 button 嵌套）。

## 8. 边缘场景

白名单空+off：warning 预防文案；装配后被停用：行显「未启用」badge 不移除；白名单含已删服务：「服务已不存在」占位+移除按钮；同名：409→modal alert 草稿保留；command 含空格：args 逐行明示；url 带 userinfo：校验拒绝提示改用 Header；test 挂起：30s 前端超时；并发删除/测试：404→静默刷新；`?tab=assembly` 旧链映射；<lg 纵排+操作收 dropdown。
