# DSN_53 能力授权模型（Capability Authorization）

- 状态：已实现（2026-12-08）
- 关联：DSN_26（沙箱边界，已随 Claude provider 退役）、`docs/research/20261208-agent-role-drift-authority-enforcement.md`
- 关联代码：`internal/engine/capability.go`、`internal/engine/permission.go`、`internal/engine/harness.go`、`internal/mcp/server.go`、`internal/agent/prompt.go`

## 1. 问题

职级在执行期发生漂移：CEO 变成执行者，其他 agent 把自己当成汇报者。

根因不是模型不听话，是授权模型把两件事混在一个维度上：

```go
// 修正前 permission.go
agent.LevelCEO: {
    ResourceFile: {ActionCreate: true, ActionRead: true, ActionUpdate: true,
                   ActionDelete: true, ActionAssign: true, ActionExecute: true},
}
```

"管理权"和"执行权"写在同一个信封里。CEO 需要前者，顺手拿到了后者。

同一个缺陷还有两处副本：

- `toolsForLevel` 生成的 `AllowedTools` 写进配置，但 provider 从不读取，`AsProviderTools` 无过滤导出全部工具——CEO 与 IC 的工具面完全相同。
- 职级只出现在系统提示词文本里（`prompt.go` 的 `# Role Definition`），而文本约束在 6–8 轮后衰减。

## 2. 决定

**职级不是权限单位，能力才是。**

| 层 | 承担什么 | 不承担什么 |
|---|---|---|
| 职级（CEO/VP/Manager/IC） | 汇报关系、决策权归属、能力的默认预设 | 直接决定能调什么工具 |
| 能力（capability） | 授权单位；工具由能力推导 | 表达组织地位 |

理由见调研文档：把职级当权限单位，必然写出多余授权（组织概念无法精确映射资源概念）；把职级当人格，必然因提示词衰减而失效。

## 3. 四层结构

### L0 能力 → 工具面（机制，硬）

`toolCapabilities` 是 37 个工具到 12 个能力的映射。查找失败即不授予（fail-closed）：
新增工具在有人为它指定归属能力之前，对所有 agent 都不可见。

`AsProviderTools(agentID, name, corpID, allowed)` 按 `allowed` 过滤。模型上下文里看不到
`corpit_run_shell`，越权从"执行失败"变成"无法生成"。

职级默认集：

| 能力 | CEO | VP | Manager | IC |
|---|---|---|---|---|
| core | ✓ | ✓ | ✓ | ✓ |
| task.create / subtask.create | ✓ | ✓ | ✓ | ✓ |
| task.assign / task.review | ✓ | ✓ | ✓ | — |
| room.create / room.members | ✓ | ✓ | — | — |
| phase.transition | ✓ | ✓ | ✓ | — |
| file.write | ✓ | ✓ | ✓ | ✓ |
| **exec.shell / exec.python** | — | — | — | **✓** |
| skill.assign / skill.promote | ✓ | ✓ | assign | — |

规则一句话：**执行只属于产出层。** 高管要代码被执行，就指派任务。

### L1 每次调用判参数（机制，硬）

`PermissionManager.CheckCall(ctx, agentID, tool, args)` 四步，全部 fail-closed：

1. 工具必须有能力归属；
2. agent 的授予集必须包含该能力；
3. 组织矩阵（自定义 deny/allow、open 层、职级默认）必须放行；
4. 参数守卫：空命令、绝对黑名单（`sudo`、`rm -rf /`、`curl | sh`）。

与 L0 的分工：L0 决定"看不看得见"，L1 决定"这一次、这些参数，能不能执行"。
只做 L0 是 capability gating，挡不住参数级滥用（参考 arXiv 2606.28679 的 ScopeGate）。

### L2 产出类型契约（机制，硬）

`CheckArtifactType`：CEO / VP 不得产出代码文件（`.go` `.py` `.ts` 等）。
`file.write` 仍授予——高管需要写决策记录——但扩展名决定它写什么。

拒绝时返回可执行的指令（"把实现拆成任务指派给执行层"），并写审计
`role.boundary_violation`。降级为警告等于保留漂移，只是多一行日志。

### L2.5 汇报关系与组织树（提示词 + 工具）

`ReportingLineFor` 解析上级、直接下属、汇报链、部门目标，注入 `# 汇报关系` 层。
同类信息可通过 `corpit_org_tree` 随时查询（返回自身位置 + 全公司树）。

理由：标题不告诉模型"谁向我汇报"。无法点名下属的高管只剩一条路——自己做。
这是漂移的结构性原因，不是措辞问题。

### L3 轮次边界重注入（提示词，软）

系统提示词新增 `# 你的职权（capabilities）`：列出授予项，并显式列出**未授予**项。

原设计另有一层 `Provider.QueryOptions.BoundaryReminder`，意图在每次调用时把
角色契约附在 human turn 末尾。该层**从未生效**：`bootAgent` 把提醒写进构造期
options，`Runtime.buildQueryOptions` 只返回重试与审批回调，调用期字段恒为空，
`withBoundaryReminder` 原样返回 prompt。2026-12-09 已整体删除。

角色、授予、禁止三项由系统提示的 `# 角色定义`、`# 你的执行权限`、
`# 你的职权` 承担。约束力来自工具面过滤与 `CheckCall`，不来自文本复述。

```
# 你的职权

职权由能力集合定义，不由职级名称决定。你被授予：
- `core` — 身份/消息/只读查看/记忆
- ...

你没有以下职权，不得以任何理由（包括「我是负责人」「时间紧」）自行执行：
- `exec.shell` (执行 shell 命令)

需要这些动作时，把工作指派给拥有对应职权的同事。你负责决策、拆解与验收。
```

## 4. 模板接入

`role_templates.capabilities`（JSON 数组）是岗位授权的可评审来源：

- YAML `roles[].capabilities` 可选，省略即继承职级默认；
- `SyncRoleTemplates` 每次启动把模板写回数据库（始终落具体集合，不留空）；
- `PatchAgentDefaults` 从模板/职级补全 agent 的 `capabilities`，并**每次重算**
  `allowed_tools`——该字段是派生值，历史上从未被执行，正好用来清理存量脏数据。

例外在 YAML 里显式声明：纯产出型岗位（设计师、文案、剪辑）去掉 `exec.*`。

## 5. 存量数据迁移

- 迁移 `global V8` / `full V29`：`ALTER TABLE role_templates ADD COLUMN capabilities`。
- 首次启动：模板补能力 → agent 补能力 → 重算工具面。
- 已验证：`~/.corpit` 下 9 个 agent，4 个高管/管理岗的 `allowed_tools` 不再含
  `corpit_run_shell`；2 个 IC 保留。

## 5.5 本地化（locale）

`agent.Locale` 与 `promptstrings.go` 字符串表。单语言是要求，不是偏好：中英混排的系统提示词会让少数语言块被当背景，指令遵从率下降。

解析顺序：`agents.config.locale` > 配置 `locale` > `zh-CN`。所有层（角色、组织、汇报、权限、职权、工作区、准则）、每轮边界契约、压缩后约束都用同一 locale。

## 6. 不做什么

- 不在 persona 里堆"禁止"：提示词长度不提升鲁棒性，覆盖场景才提升。
- 不用 agent 自述判定角色：审计只认 `(agent_id, tool, args)`。
- 不为"更像公司"加层级：层级越多交接越多，交接本身是主要失败源（MAST 36.9%）。
