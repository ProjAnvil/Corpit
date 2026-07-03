# DSN_PERM (产品分析) — 沙箱边界驱动的权限模型

> **文档定位**：这是给 designer 的**产品输入**，不是正式 DSN。本文定义产品逻辑、用户行为矩阵、UX 流程、档位语义与记忆分层策略；**不**包含数据库表结构、Go 接口签名、API 路由（那是后续正式 DSN 的正文）。
>
> | 字段 | 值 |
> |---|---|
> | 类型 | 产品分析（Pre-DSN） |
> | 状态 | 待 Lead 产品方向审计 |
> | 日期 | 2026-07-03 |
> | 关联 | DSN_8 沙箱权限、DSN_23 沙箱通电、TODO_20260411-supervised-permission、TODO_20260702-sdk-upgrade-permission-open |

---

## 0. TL;DR（给 Lead 的核心结论）

1. **权限判定维度从「工具类型」转向「是否在已授权边界内」**。一句话产品原则：**沙箱内自由、越界必问、问过即记忆**。
2. **三档体系**：`restricted`（受限）/ `open`（边界开放，本项目要主打的新档）/ `supervised`（完全托管，逐工具人审）。现有 `default` 演进为 `restricted`，`supervised` 保留但重新定位为"高安保" niche。
3. **关键澄清**：用户原话的"开放档"≠ `bypassPermissions` 砸开一切。**`open` 档 = 沙箱内放行 + 越界必问 + 询问结果记忆**。SDK 的 `bypassPermissions` 在产品上**不直接暴露给用户**（仅作为 open 档在沙箱内段落的内部实现细节）。
4. **记忆三层**（解 `AddDirs` boot-time 约束）：
   - **L1 当前调用**：SandboxEnforcer 越界 → 走 ToolApprovalManager 询问。
   - **L2 session 内**：用户选"允许并记住此目录"→ 写 SessionRule（同 agent 同类越界本 session 自动放行）。
   - **L3 跨 session**：同时落 TrustedZone 表（持久化），下次 boot 自动注入 `AddDirs`，从此该目录"永久"在边界内。
5. **当前 session 的体验预期**：用户授权新目录后**立刻在 session 内生效**（靠 L2 兜底，无需重启）；**下次起彻底干净**（L3 已注入 AddDirs，连询问都不会再有）。这是给用户的明确契约。

---

## 1. 问题空间（先讲清楚要解决什么）

### 1.1 用户的产品理念（原话精神）

> 沙箱的作用是让 agent 只在 workspace 下工作。沙箱能看到的外部内容，应当是用户主动放行的；需要访问沙箱以外内容时，要有一个询问，用户允许了就把这个允许的目录记录下来——不然沙箱就没用了。"开放档位"的正确含义应该是：**在沙箱内允许所有命令执行；所有跳出沙箱以外的操作必须用户手动允许**。

提炼为三条不变量（产品红线，后续所有设计不得违反）：

- **I1 边界即权限**：判定维度是"操作目标是否在已授权边界内"，不是"用的什么工具"。
- **I2 内自由**：边界内的操作不打扰用户。
- **I3 外必问且记忆**：边界外的操作必须询问；用户一旦放行，该边界扩张被记忆，不再二次打扰。

### 1.2 当前痛点（已逐项核实，采信）

| # | 痛点 | 根因（产品视角） |
|---|---|---|
| P1 | `supervised` 档吵，每个危险工具逐个问 | CLI 走 `PermissionModeDefault`，粒度是**工具维度**（凡 Bash 都问），与沙箱**边界维度**割裂 |
| P2 | agent 一碰授权区外目录就被**硬挡**，用户只能改配置重启 | SandboxEnforcer 当前回路是"deny 即止"，**没有"询问后放行"通路**，违反 I3 |
| P3 | "执行命令被拦"的真凶两层混淆：CLI 权限询问 vs sandbox hook deny | 产品上没有统一心智模型，用户不知道是哪堵墙挡的 |
| P4 | 没有一个档位能表达"沙箱内放手干、越界才问我"这个最常见诉求 | 现有 `default`(acceptEdits) 对沙箱内命令也会因 hook 拦截 `rm` 之类；`supervised` 又问得太多 |

### 1.3 不做什么（范围圈定）

- 不重构 RBAC/ABAC 角色权限矩阵（DSN_7 范畴）。
- 不改命令分级规则库（Safe/Moderate/Dangerous 分级逻辑沿用 DSN_8）。
- 不设计表结构、接口签名、API 路由（designer DSN 正文）。

---

## 2. 三档体系（档位语义重新定义）

### 2.1 档位总览

| 档位（产品名） | config 值（建议） | 产品定位 | 一句话 | 目标用户/场景 |
|---|---|---|---|---|
| **受限** | `restricted` | 安全默认 | 沙箱内只放行安全操作，命令分级仍生效；越界即问 | 不信任的 agent / 首次跑 / 共享 corp 工作区 |
| **边界开放** | `open` | **主推**，对应用户原话的"开放档" | 沙箱内命令全放行；越界读/写必问且记忆 | 日常开发主力档，信任 agent 但要守住边界 |
| **完全托管** | `supervised` | 高安保 niche | 关键操作逐工具人审，沙箱内也不放过 | 安全审查 / 演示 / 高风险 corp |

### 2.2 与现有 `default` / `supervised` 的关系（兼容策略）

**演进路线：替换 + 平滑映射，不做三档并存的老配置破碎。**

| 老配置值 | 新映射 | 迁移策略 |
|---|---|---|
| `default`（或空） | `restricted` | 配置加载层做一次 alias：读到 `default`/`""` 自动当作 `restricted`，并在日志打一条 deprecation 提示。**用户无需改配置**。 |
| `supervised` | `supervised`（语义**收紧**重定义） | 名称不变，但产品语义从"CLI 逐工具问"演进为"沙箱内关键操作也人审"。老用户感知是"问得更合理了"，不会变吵（见 §3 矩阵）。 |
| —（新） | `open` | 新增。**不**映射到 SDK `bypassPermissions` 的"裸开放"——open 档内部对沙箱内段落才用 bypass，越界段落仍走询问回路。 |

**为什么不直接把 `default` 改名成 `open`？** 因为 `default` 当前的实际体感是"acceptEdits + sandbox hook 仍按命令分级 deny"，这恰好是 `restricted` 的体感，不是 `open`。直接换名会让老用户在升级后突然发现 `rm` 不再被拦，是安全事故。**`default→restricted` 是行为不变的改名；`open` 是明确的新增档**，需要用户主动选择。

### 2.3 SDK 映射（产品语义 → SDK 落地，仅供 designer 参考，不属于本文档正文）

> 此节只澄清"open 档不是 bypassPermissions 的别名"这一点，不给完整映射表。

- `restricted` → SDK `acceptEdits` + PreToolUse hook 全段生效（沙箱内按命令分级，越界走询问）。
- `open` → **沙箱内**段：SDK `bypassPermissions`（让 CLI 完全不问，沙箱内自由）；**越界**段：仍由 SandboxEnforcer 拦下并走询问回路。**关键**：bypassPermissions 下 hook 依然执行（官方文档明示），所以越界拦截不会失效。
- `supervised` → SDK `default` + CanUseTool 人审 + hook 兜底。

> **给 designer 的明确产品约束**：open 档下，bypassPermissions 的作用域**仅限于"已判定为沙箱内"的工具调用**。绝不允许出现"open 档 = 整个 session bypass = 越界也能跑"的实现。这是产品红线 I3 的落地形式。

---

## 3. 行为矩阵（每个档位 × 每类操作 → 系统行为）

行为取值集合：**Pass**（静默放行）/ **Audit**（放行但记审计日志）/ **Ask**（阻塞询问用户）/ **Deny**（硬拒绝，给模型返回拒绝原因）。

### 3.1 主矩阵

| 操作类别 | `restricted` | `open` | `supervised` |
|---|---|---|---|
| **沙箱内 · 安全命令**（ls/cat/grep/go test） | Pass | Pass | Ask¹ |
| **沙箱内 · 中危命令**（mkdir/cp/mv/git commit/npm install） | Pass（区内允许） | Pass | Ask¹ |
| **沙箱内 · 危险命令**（rm -rf 区内/git push --force 区内） | **Ask**²（默认 Deny，可被规则覆盖） | **Pass**（这是 open 档的核心让步） | Ask¹ |
| **沙箱内 · 文件读** | Pass | Pass | Pass（读通常放行）³ |
| **沙箱内 · 文件写/改** | Pass | Pass | Ask¹ |
| **越界 · 读**（区外只读） | **Ask** | **Ask** | **Ask** |
| **越界 · 写/改/删** | **Ask**（默认倾向拒绝，需用户明确） | **Ask** | **Ask** |
| **越界 · 任意命令执行**（含安全命令） | **Ask**（命令在区外执行，视为越界） | **Ask** | **Ask** |
| **绝对禁区**（黑名单：`sudo`、`rm -rf /`、`curl ... \| sh`、`~/.ssh`、`~/.aws`） | **Deny**（不可被规则覆盖） | **Deny**（不可被规则覆盖） | **Deny** |

¹ `supervised` 档的工具级人审粒度沿用现有 ToolApprovalManager；矩阵中统一标 Ask 表示"会暂停问用户"。
² `restricted` 档对沙箱内危险命令默认 Deny 但允许角色策略覆盖（DSN_8 已有 AllowDangerous 位）；产品上呈现为先 Ask，用户拒绝即 Deny，用户"允许并记住"后等效 open。
³ 读操作在 supervised 档通常放行，因为读不改变状态；产品上保留"连读都问"的选项给极端安保场景，默认 off。

### 3.2 矩阵的几条关键产品决策（要 Lead 拍板）

- **D1：open 档放行沙箱内 `rm -rf`**。这是用户理念"沙箱内允许所有命令执行"的直接落地。**风险**：agent 在沙箱内误删自己工作成果。**缓解**：沙箱本身是隔离边界，删的只是自己的 workspace；审计全留痕；用户主动选了 open 档即视为接受这个 trade-off。**若 Lead 不接受**：退化为"open 档对沙箱内危险命令仍 Ask，但 Ask 一次记住整类"，这样体验上仍是"几乎不问"。
- **D2：越界读也 Ask**。表面苛刻，但这是 I3 的直接体现——用户主动放行才是边界扩张的正道。**缓解**：用户一旦"允许并记住"，该目录后续读不再问。
- **D3：绝对禁区不可被规则覆盖**。即便用户选了 open 档、即便用户对某目录选了"允许并记住"，`sudo`/`rm -rf /`/写入凭证目录这类**永远 Deny**。这是产品对"沙箱有意义"的最低承诺。

---

## 4. 越界询问的 UX 流程（用户看到什么、怎么决策）

### 4.1 触发时机

agent 调用的工具目标路径/命令被 SandboxEnforcer 判定为"不在任何已授权边界内"（且非绝对禁区）时，hook 不直接 deny，而是把决策权抛给 ToolApprovalManager（现有询问通道，已交付）。

### 4.2 用户看到的审批卡片（聊天气泡，复用现有 SSE 推送）

卡片要素（产品要求，视觉细节留给 designer）：

- **谁**：哪个 agent（头像 + 名字 + 角色）。
- **要做什么**：工具名 + 一句话人类可读摘要（例："`git pull` 在 `/corp/external/repo`"）。命令原文折叠，可展开。
- **为什么越界**：标红一行"⚠ 该目录不在授权边界内"。
- **操作目标**：受影响的路径/命令，高亮越界路径。

### 4.3 用户决策选项（四个按钮，对应记忆分层）

| 按钮 | 产品语义 | 系统行为 |
|---|---|---|
| **允许本次** | 只放行这一次 | 当前工具调用放行；**不写任何记忆**；下次同类越界再问。 |
| **允许并记住此目录**（主推） | 边界扩张 | 当前放行 + **写 L2 SessionRule**（本 session 同 agent 同目录越界不再问）+ **写 L3 TrustedZone**（持久化，下次 boot 注入 AddDirs）。 |
| **拒绝本次** | 这次不行 | 当前工具调用 deny；不写记忆。 |
| **始终拒绝此目录** | 这条路永久堵死 | 当前 deny + 写 L2 deny SessionRule（本 session 不再问，直接拒）。注：不写 L3，避免持久化"误拒"。 |

### 4.4 决策后的系统行为时序（产品视角）

```
agent 越界访问 /outside/path
        │
        ▼
SandboxEnforcer 判定：不在边界内 + 非绝对禁区
        │
        ▼
调 ToolApprovalManager.RequestApproval（阻塞当前工具调用）
        │
        ├─ 用户选"允许本次"
        │     → 当前放行，不记忆
        │
        ├─ 用户选"允许并记住此目录"
        │     → 当前放行
        │     → 写 SessionRule（L2）：本 session 同 agent 访问 /outside/path 自动放行
        │     → 写 TrustedZone（L3）：持久化，下次 boot 注入 AddDirs
        │
        ├─ 用户选"拒绝本次"
        │     → 当前 deny，模型收到拒绝原因
        │
        └─ 用户选"始终拒绝此目录"
              → 当前 deny
              → 写 deny SessionRule（L2）：本 session 不再问
        │
        ▼
（继续 agent 推理循环）
```

### 4.5 超时与降级

- 询问默认超时 **5 分钟**（沿用现有 ToolApprovalManager 配置）。
- 超时行为：**视为"拒绝本次"**（保守默认），不写任何记忆。**不**自动升级为"始终拒绝"，避免用户离开一会回来发现边界被莫名其妙收紧。
- Engine 关闭：所有等待中的询问立即以"拒绝本次"结束。

### 4.6 UX 不变量（产品红线）

- **U1 永不静默扩张边界**：任何边界扩张必须由用户**显式点击"允许并记住"**触发。"允许本次"绝不写 L3。
- **U2 拒绝可逆、放行可撤销**：用户在 Agent 设置页能看到本 agent 当前的 TrustedZone 列表（L3）和 SessionRule 列表（L2），并能手动移除。移除后立即生效。
- **U3 询问不打断其他 agent**：单个 agent 阻塞等待不影响其他 agent goroutine（现有机制已保证，产品上重申）。

---

## 5. 记忆分层（解 `AddDirs` boot-time 约束）

### 5.1 约束重述

Claude CLI 的 `AddDirs` 是 **boot 时启动参数**。agent session 运行中用户新授权的目录，**当前 session 的 SDK 不会自动感知**——也就是说，即便我们写了 TrustedZone，当前 session 内 CLI 层面仍不认这个目录是"可访问"的。产品上必须讲清楚怎么兜底。

### 5.2 三层记忆模型

| 层 | 存储介质 | 生命周期 | 覆盖范围 | 兜的对象 |
|---|---|---|---|---|
| **L1 当次询问** | 内存（ToolApprovalManager PendingApproval） | 单次工具调用 | 仅本次决策 | 把决策权抛给用户 |
| **L2 SessionRule** | 内存（engine 进程内） | 当前 engine 进程 | 本 session 内同 agent 的同类越界 | **AddDirs 不能热更新的兜底** |
| **L3 TrustedZone** | 持久化（sandbox_repo，已存在） | 跨 session 永久 | 所有未来 session（boot 时注入 AddDirs） | 跨 session 的边界扩张 |

### 5.3 为什么 L2 能兜住 AddDirs 不能热更新

关键洞察：**L2 的 SessionRule 是挂在我们自己的 SandboxEnforcer hook 上的，不是挂在 CLI 的 AddDirs 上的。**

- CLI 的 AddDirs 决定"CLI 层是否让这个工具调用发出来"。
- 我们的 SandboxEnforcer hook 在 CLI 的 permission mode **之前**执行（DSN_23 §4.1 已核实官方链：hooks → deny rules → permission mode → allow rules → canUseTool）。
- 所以即便 CLI 的 AddDirs 没更新，只要我们的 hook 在 L2 命中了"已记住的越界目录"，hook 直接返回 allow，CLI 层的后续判定就会被跳过（hook allow = 不阻断）。

> **产品契约**：用户授权新目录后，**当前 session 立刻生效**（L2 兜底，无需重启）；**下次起彻底干净**（L3 已注入 AddDirs，连 L2 命中都不需要，CLI 层一开始就认这个目录）。

### 5.4 三层的边界与一致性

- **L2 和 L3 的写入时机**：仅在用户点"允许并记住此目录"时**同时**写入。**不**允许出现"L2 记了但 L3 没记"或反之（避免一致性裂缝）。
- **L2 消失但 L3 还在**（session 重启后）：正常。boot 时 L3 → AddDirs，本来就该 CLI 层接管，不需要 L2。
- **L3 被移除但 L2 还在**（用户在设置页删了 TrustedZone）：当前 session 内 L2 仍生效到 session 结束。这是**有意的产品行为**——"我这次允许你用，但你下次别想"的语义。若 Lead 认为"删 L3 应立即清 L2"，可在设置页提供"应用并重启 session"按钮。

### 5.5 给用户的记忆心智模型（产品话术）

> "你允许的目录，这次立刻能用；以后也都能用，直到你在设置里手动移除。你拒绝的目录，这次不行；下次还会问你，除非你选了'始终拒绝'。"

不向用户暴露 L1/L2/L3 的术语。用户视角只有两个开关："本次"和"记住"。

---

## 6. open 档的风险提示与定位

### 6.1 适用场景（建议在 UI 里用这些例子引导）

- **日常开发主力**：你信任这个 agent（比如自己调教过的 IC），让它在 workspace 里放手干，不想被 `git commit`/`npm install` 这类问烦。
- **探索性任务**：agent 需要在沙箱内频繁试错（跑测试、改代码、重建目录），越界才需要找你。
- **agent 自主工作循环**（auto group chat / work cycle）：长时间运行的 agent，沙箱内自治、越界找人。

### 6.2 误用场景与后果（UI 必须提示）

| 误用 | 后果 | UI 提示话术 |
|---|---|---|
| 对**不信任的 agent**（陌生 skill、第三方注入）开 open 档 | 沙箱内被 `rm -rf` 清空工作成果、被植入后门文件 | "open 档允许 agent 在工作区内执行任意命令，包括删除。仅对你信任的 agent 使用。" |
| 把**敏感目录**放在 workspace 内 | agent 可读到并外泄（沙箱内自由 = 可读） | "不要把密钥、凭证、私人数据放在 agent 的工作区内。" |
| 误以为 open 档 = 无边界 | 越界写操作仍会被拦，用户困惑"为什么开了还问" | "open 档保护的是**工作区以外**的内容；越界访问仍需你确认。" |
| 在**共享 corp** 工作区给所有 agent 默认开 open | 一个 agent 误操作影响其他 agent 的产出 | 建议共享场景默认 restricted，open 按 agent 显式开启。 |

### 6.3 UI 上的档位选择器（产品要求）

- 档位选择放在 **Agent 设置页**（per-agent），不是全局。每个 agent 独立。
- 默认值：**新建 agent 默认 `restricted`**。用户主动改成 `open` 或 `supervised`。
- 改档位需要**二次确认**（模态框，列出该档位的行为差异），避免误操作。
- 档位切换**下次 session 生效**（因为涉及 SDK PermissionMode，是 boot 参数）。**当前 session 不变**。UI 要明确告知"将在下次启动 agent 时生效"。

---

## 7. 与现有 supervised 档的兼容（细化）

### 7.1 supervised 档的新定位

老 supervised = "CLI 逐工具问"。新 supervised = "**高安保**：连沙箱内的关键操作也要人审"。

**变化点**：
- 老 supervised 档的"问"是 CLI 触发的、工具维度的（凡 Bash 问）。
- 新 supervised 档的"问"是 **CLI 人审 + 沙箱 hook 兜底** 双层。沙箱内安全命令 CLI 仍可能问（取决于 CLI 策略），但我们的 hook 会先判定——如果 hook allow，至少我们这一层不重复打扰。

### 7.2 老用户感知

| 场景 | 老 supervised 体感 | 新 supervised 体感 | 是否变吵 |
|---|---|---|---|
| 沙箱内 `git commit` | CLI 问 | CLI 可能问 + 我们不拦 | 持平 |
| 沙箱内 `rm` | CLI 问 | CLI 问 + 我们也判定 | 持平 |
| 越界读 | 不发生（被硬挡） | 询问（新能力） | **变好**（从硬挡到可问） |
| 越界写 | 不发生（被硬挡） | 询问（新能力） | **变好** |

**结论**：supervised 档老用户**不会感觉变吵**，且越界场景从"死路"变成"可问"，是纯增量价值。

### 7.3 迁移清单（给 designer/engineer 的产品要求，非实施步骤）

- [ ] config 加载层：`default`/`""` → alias 为 `restricted`，日志一条 deprecation。
- [ ] config schema 文档：三档并列，标注 `open` 为推荐档位。
- [ ] 新建 agent 默认值改为 `restricted`（不是 `open`，避免老用户升级后行为突变）。
- [ ] Agent 设置页：档位选择器 + 二次确认 + 行为差异说明。
- [ ] 设置页：TrustedZone 列表（L3）+ SessionRule 列表（L2）的可视化与手动移除。
- [ ] 审批卡片：四按钮（允许本次 / 允许并记住 / 拒绝本次 / 始终拒绝），主推"允许并记住"。

---

## 8. 待 Lead 拍板的开放问题

| # | 问题 | 产品建议 | 风险 |
|---|---|---|---|
| Q1 | open 档是否放行沙箱内 `rm -rf`（决策 D1） | 建议放行（贯彻用户理念），用绝对禁区兜底 | agent 误删自己工作成果 |
| Q2 | 越界读是否也 Ask（决策 D2） | 建议 Ask（贯彻 I3） | 用户觉得"读也要问"烦；可考虑 open 档下越界读降级为 Audit（只记录不问） |
| Q3 | "始终拒绝"是否写 L3 持久化 | 建议不写，仅 L2 | 用户每次新 session 都要重新拒绝；若 Lead 觉得烦，可加"永久拒绝"第五按钮 |
| Q4 | 删除 L3 是否立即清 L2 | 建议不立即清（本 session 仍生效），提供"重启 session"按钮 | 用户预期不一致 |
| Q5 | 新建 agent 默认档 | 建议 `restricted` | 用户可能永远不知道有 `open` 档；需 onboarding 引导 |

---

## 9. 验收（产品层面，给 Lead 审计用）

本产品分析通过的标准：

- [ ] 三档语义清晰，无歧义（§2）。
- [ ] 行为矩阵覆盖所有操作类别 × 档位组合（§3）。
- [ ] 越界询问 UX 流程完整，四按钮决策与记忆分层一一对应（§4 + §5）。
- [ ] `AddDirs` boot-time 约束有明确兜底方案（L2 hook 兜底，§5.3）。
- [ ] open 档的风险与定位明确，UI 有引导（§6）。
- [ ] 与老配置 `default`/`supervised` 的兼容策略明确，无破坏性（§7）。
- [ ] 所有关键决策（D1/D2/D3、Q1-Q5）已识别并有产品建议。

---

## 10. 给 designer DSN 的接力棒

下一棒（designer 写正式 DSN）需要落地的产品要求清单：

1. **档位 config schema**：三档常量、alias 映射、默认值。
2. **SandboxEnforcer 越界回路改造**：从"deny 即止"改为"deny → 走 ToolApprovalManager 询问 → 按用户选择写 L2/L3"。
3. **记忆双写**：用户选"允许并记住"时，SessionRule（L2）与 TrustedZone（L3）原子双写。
4. **L3 → AddDirs 注入**：boot 时读取 TrustedZone 注入（engine.go:541-545 已有路径，designer 复用）。
5. **档位 → SDK PermissionMode 映射**：三档分别映射，注意 open 档的 bypassPermissions 仅限沙箱内段（产品红线 I3）。
6. **审批卡片四按钮**：UI + API endpoint（沿用现有 tool-approvals，扩展 decision 取值）。
7. **设置页可视化**：TrustedZone 列表 + SessionRule 列表 + 手动移除。
8. **绝对禁区规则库**：黑名单（sudo / rm -rf / / curl | sh / 凭证目录），不可被任何档位或规则覆盖。

> 以上 8 条是 designer 的 DSN 必须覆盖的产品要求。具体表结构、接口签名、API 路由由 designer 自行设计，本文不约束。
