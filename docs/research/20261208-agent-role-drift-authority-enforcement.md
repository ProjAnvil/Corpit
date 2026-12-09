# Agent 角色漂移与越权约束调研

日期：2026-12-08
范围：Corpit 多 agent 角色边界、harness 层授权、职级模型是否成立

---

## 1. 结论

三句话：

1. **漂移不是模型不听话，是 harness 没有边界。** Corpit 的"职级"目前只存在于提示词文本和一个从未被读取的 `AllowedTools` 字段里。一个只靠提示词表达的边界，在 6–8 轮后开始失效。
2. **职级可以保留，但不能作为权限单位。** 权限单位应该是「能力（capability）」+「本次调用的具体参数」，不是「这个 agent 叫什么」。把两件事拆开：职级管**汇报关系与决策权**，能力管**能调什么工具**。
3. **模拟人类社会本身不是错误方向，"用身份标签代替机制"才是。** MetaGPT 的贡献恰恰不是角色扮演，而是用 SOP + 结构化交付物把角色固定住。三家大厂不用 role-play，用 orchestrator-worker + 显式状态文件。

---

## 2. Corpit 现状：四处漏口

### 2.1 职级只是一个字符串

`internal/agent/prompt.go:176` 把 `Role` / `Level` 渲染进 `# Role Definition`。这是模型看到的全部约束。没有任何代码在其他地方使用这个 `Role`。

`internal/engine/permission.go` 的 `defaultPermissions` 是真正的 RBAC，但它的粒度是 `(level, resource, action)`。CEO 行：

```
ResourceFile: {ActionCreate: true, ActionRead: true, ActionUpdate: true, ActionDelete: true, ActionAssign: true, ActionExecute: true}
```

`corpit_run_shell` 映射到 `{ResourceFile, ActionExecute}`（`internal/mcp/tool_permissions.go:54`）。**所以 CEO 拥有 shell 是矩阵里明文写着的授权**，不是漏洞。

这是设计错误，不是实现错误：矩阵把"管理权"和"执行权"放在同一个维度上。CEO 需要 `task.assign`、`agent.update`、`room.create`，但不需要 `file.execute`。矩阵把前者给对了，把后者顺手给了。

### 2.2 按职级的工具白名单是死代码

`internal/engine/seed.go:40 toolsForLevel` 为每个级别生成不同的工具清单，写进 `AgentConfig.AllowedTools`。
`internal/provider/provider.go:63` 定义了 `QueryOptions.AllowedTools`。
`internal/provider/` 全目录没有第二处引用。

`internal/mcp/server.go:665 AsProviderTools` 无过滤地导出全部工具：

```go
schemas := s.tools.List()   // all tools, no agent filter
for _, schema := range schemas { ... }
```

**结果：CEO 的模型上下文里有 `corpit_run_shell`，和 IC 完全一样。** 上一轮清理掉的 `DisabledBuiltinTools` 是同一个 bug 的另一个副本——声明了裁剪，没人执行。

### 2.3 唯一生效的门是调用时 RBAC，而它只判身份不判参数

`bridgeHandler`（`server.go:678`）做 `checkToolPermission`。它回答"这个 agent 能不能用这个工具"，不回答"这次调用、这些参数，能不能执行"。

安全文献把这个区分叫 **capability gating vs per-call authorization**：

> All three frameworks provide capability gating by default, but none provides a deterministic fail-closed per-call value authorization gate.
> — *Capability Gates Are Not Authorization*, arXiv 2606.28679

Corpit 落在同一侧。`cwd` 路径校验、黑名单判定在 `engine.RunShell` 里做了，但"CEO 该不该执行命令"这个判断在 parameter 层不存在。

### 2.4 "汇报"倾向来自场景结构，不来自模型

群里每个 agent 都看到同一段对话历史，历史里全是 `[Agent] 汇报内容` 形状的消息。few-shot 的局部上下文强于 turn-0 system prompt，这是有量化结论的：

> 到 Turn 8（约 7,700 tokens 技术日志 + 通用对话）时，DeepSeek V4 Pro 在 prose 系统规则下 adherence 降到 31.2%；注入一条 ≤20 token 的 inline reminder 后回到 100%。
> — AgentTune, *Persona Half-Life across 10,000 tokens*

所以"其他 agent 以为自己在汇报"是**上下文模仿**，不是人格设定问题。同一份研究给出的修复不是在系统提示词里加重语气，而是在轮次边界重注入一条短契约。

---

## 3. 外部资料：三种做法，一种共识

### 3.1 提示词加固：有效但半衰

代表做法（中文实践总结 + AgentTune 数据）：

| 手段 | 效果 | 代价 |
|---|---|---|
| 结构化 `<identity>` 段与指令段分离 | 提供可强化面 | 无 |
| 轮次边界周期重注入（≤20 token） | 8 轮后 31% → 100% | 每轮少量 token |
| 角色检查点摘要（>10k token 会话） | 长会话不衰减 | 额外一次 LLM 调用 |
| 对抗探测集（角色漂移/权威压迫/假设置换） | 可度量 | 需要评测流程 |

关键结论：**提示词能抬高上限，不能提供保证。** 一份中文红队数据：直接提示注入在裸提示词下 65% 概率妥协，加围栏后 0%。

### 3.2 组织 SOP：MetaGPT 的真正贡献

> 角色扮演给 Agent 一个身份，SOP 给 Agent 一套工序。前者让模型知道"我是谁"，后者让模型知道"我该交付什么"。
> 第三条路线（角色扮演式开发团队）的缺陷是：如果没有结构化交付物和严格流程，角色只是提示词里的身份标签。

MetaGPT 用 `PRD → Design → API Spec → Code → Test` 的强制产物链约束角色。消融实验：仅 Engineer 角色时可执行性得分 1.0，人工修订 10 次。

同时，MAST（NeurIPS 2025）标注 7 个主流框架 1,600+ 条轨迹，**41.8% 的失败死于任务拆分与角色边界不当**，36.9% 死于跨 agent 交接丢上下文。合计约 79%。

也就是说：角色边界确实是最主要的失败源——但解法是**结构化交付物 + 流程**，不是更厚的 persona。

### 3.3 关于"职级是否错误"的对立观点

批评方（中文社区"三省六部幻觉"）：

- 人类分工的前提（注意力有限、专业壁垒、需要接口对齐）在 LLM 上不成立。
- 角色标签制造**假边界**：被框在"测试工程师"里的 agent 看到架构问题会跳过，因为"不在职责范围内"。
- 文档交接传递结论不传递推理，每次传递累积误差。
- Anthropic / OpenAI / Google 都用 orchestrator-worker，不用 role-play。

反向证据：

- 这些批评针对的是**用角色标签替代机制**，不是针对"存在不同职责"。
- 同一批判文本自己给出的替代方案是"显式外部状态 + 检查点"，这仍然是角色分工，只是把角色边界从 prompt 挪到文件和流程。
- 组织社会学里的职级承担两个职能：**决策权归属**（谁拍板）和**信息路由**（谁该知道）。这两个职能对 agent 系统依然必要——只是不该被塞进 persona 文本。

**判断：职级作为"决策权 + 路由"模型成立；职级作为"权限单位 + 人格"不成立。**

### 3.4 安全侧：跨 agent 授权不是自动继承

> Sub-agents should not automatically inherit the authority of their orchestrator; each authority transfer in a multi-agent workflow should be an explicit grant, logged, and revocable. Agent-to-agent messages should be signed by the sending agent's identity, allowing receiving agents to verify the chain of authority.
> — CSA, *Confused Deputy Attacks on Autonomous AI Agents*, 2026-03

对应到 Corpit：CEO 委派任务给 IC 时，IC 拿到的是**任务范围内的能力**，不是 CEO 的全部权限。当前实现里每个 agent 独立 bootAgent，天然不继承——这点是对的，但没有"委派即授权"的记录，也没有"任务结束即收回"。

---

## 4. 建议的约束结构

分四层，从硬到软。前两层是机制，后两层是提示词。

### L0 工具面：按能力裁剪，不按职级名

把 `AllowedTools` 真正接上：

- `AsProviderTools` 增加 `allowed []string` 参数，`bridgeHandler` 仍然保留 RBAC（双保险）。
- 能力集合定义在 `agent.Level` 之外，例如 `capabilities: ["task.assign", "artifact.write", "shell.exec"]`。
- 职级只是能力的**默认预设**，可覆盖。CEO 默认预设去掉 `shell.exec` / `file.write`。

效果：模型连工具都看不见，越权从"执行失败"变成"不可能生成"。

### L1 每次调用判参数

`permission.go` 增加 `CheckCall(ctx, agentID, tool, args)`：

- 判的不是"能不能用 shell"，是"这个 agent 在什么路径、什么超时下可以执行什么命令"。
- 失败关闭（fail-closed），不 fail-open。
- ScopeGate 的五段式可作参考：scope → authorization → 上限 → 幂等 → 默认拒绝。

### L2 交付物契约：用产物形状约束角色

给每个 level 定义**允许的产出类型**，由 `taskArtifactGate`（已在 `harness.go`）校验：

| Level | 允许产出 | 禁止 |
|---|---|---|
| CEO | 决策记录、任务分派、目标定义 | 代码文件、测试结果 |
| Manager | 拆解计划、验收结论 | 直接改实现文件 |
| IC | 代码、测试、文档 | 组织决策 |

CEO 想"执行"时，harness 拒绝它的产出类型。这比提示词说"你是 CEO 不要写代码"强，因为校验发生在磁盘上。

### L3 轮次边界重注入

现在 `buildPermissionLayer` 只在 bootAgent 时拼一次。改成每轮（或每 N 轮 / 每次工具返回后）注入一条 ≤20 token 的短契约：

```
[边界] 你是 CEO。本轮只做决策与分派。不得调用 shell/file 写工具。
```

数据支持：Turn 8 场景下 31% → 100%。成本可忽略。

---

## 5. 不建议做的事

1. **不要在 persona 里堆"禁止"。** 提示词长度不提升鲁棒性，覆盖场景才提升。堆"禁止"只会让模型把注意力从任务上挪走。
2. **不要把职级当权限单位。** `(CEO, file, execute) = true` 这类条目永远会写出多余授权——因为职级是组织概念，不是资源概念。
3. **不要靠 agent 自述来判定角色。** 日志里 agent 说"我是 CEO，所以我来执行"是幻觉，不能作为审计依据。审计依据只能是 harness 记录的 `(agent_id, tool, args)`。
4. **不要为了"像公司"增加层级。** 层级越多，交接越多；MAST 数据显示交接本身就是主要失败源。够用就好。

---

## 6. 落地状态（2026-12-08 已实现）

设计见 `docs/design/DSN_53_capability_authorization.md`。

| 步骤 | 改动 | 状态 |
|---|---|---|
| 1 | `AsProviderTools` 接受允许清单，接上 `AllowedTools` | 完成 |
| 2 | 能力表 + 职级默认集，`exec.*` 只给 IC | 完成 |
| 3 | `CheckCall` 参数级授权（能力 + 矩阵 + 参数守卫） | 完成 |
| 4 | 产出类型契约（CEO/VP 不写代码文件） | 完成 |
| 5 | 轮次边界重注入（`BoundaryReminder` 每次调用附加） | 已删除，从未生效（见 2026-12-09 更正） |
| 6 | `role_templates.capabilities` + 模板 YAML 接入 | 完成 |
| 7 | 存量数据迁移（global V8 / full V29 + 启动补丁） | 完成，已在 `~/.corpit` 验证 |

前两步是修 bug（声明了没执行），后五步是新增机制。

---

## 7. 参考

- MAST: *Why Do Multi-Agent LLM Systems Fail?* NeurIPS 2025 — 1,600+ 轨迹，14 种失败模式，41.8% 角色边界 / 36.9% 交接
- *Capability Gates Are Not Authorization: Confused-Deputy Failures in LLM Agent Frameworks*, arXiv 2606.28679 — 能力门 ≠ 逐调用授权
- CSA, *Confused Deputy Attacks on Autonomous AI Agents*, 2026-03 — 子 agent 不继承 orchestrator 权限
- AgentTune, *Persona Half-Life across 10,000 tokens* — 8 轮后 adherence 31%，inline hook 恢复 100%
- MetaGPT, *MetaGPT: Meta Programming for A Multi-Agent Collaborative Framework* — SOP + 结构化产物
- 中文批评：〈三省六部幻觉：为什么"虚拟公司"式多 Agent 架构在工程上不成立〉— 角色标签制造假边界
- Anthropic, *Building effective agents* — orchestrator-worker 而非 role-play
