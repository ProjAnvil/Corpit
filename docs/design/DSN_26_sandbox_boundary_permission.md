# DSN_26 — 沙箱边界驱动的权限模型

> | 字段 | 值 |
> |---|---|
> | 类型 | 系统设计 (DSN) |
> | 状态 | **待 Lead 审计** |
> | 日期 | 2026-07-03 |
> | 设计者 | corpit-designer |
> | 产品输入 | `docs/design/DSN_PERM_product_sandbox_boundary.md`（产品分析，采信） |
> | 前置 DSN | DSN_8（沙箱权限基础）/ DSN_23（沙箱通电，本 DSN 是其演进） |
> | 参考 | `docs/design/DSN_appendix_b_adr.md` |
> | 关联 TODO | TODO_20260411-supervised-permission、TODO_20260702-sdk-upgrade-permission-open |

> **实现状态（2026-12-08）**：本 DSN 的判定器 `SandboxEnforcer` 已随 Claude CLI provider 一起删除——langchain 引擎从不读取它，等于一个不会执行的沙箱。可复用的部分（`SandboxManager.Evaluate`、`IsAbsoluteCommandBlacklist`、`ToolApprovalManager`）保留，供 `corpit_run_shell` 使用。现状见 `docs/research/20261208-agent-shell-tool-research.md`。

---

## 0. TL;DR（给 Lead 审计的核心结论）

1. **三档体系落地**：新增 `open` 档（沙箱内 bypass + 越界 hook 拦截询问），`restricted` 取代 `default`（alias 兼容），`supervised` 语义收紧但向后兼容。
2. **核心改造一处**：`SandboxEnforcer.EvaluateTool` 从「deny 即止」改为「deny → 分类（绝对禁区 / 工作成果级 / 普通越界）→ 绝对禁区和工作成果级硬 Deny，普通越界抛给 ToolApprovalManager 询问 → 按用户决策写 L2 SessionRule + L3 TrustedZone」。
3. **三档 → SDK 映射表**：见 §4（restricted=`AcceptEdits`+全档 hook / open=`BypassPermissions`+hook / supervised=`Default`+CanUseTool+hook）。
4. **关键前置假设（最高风险，必做 spike）**：`bypassPermissions` 模式下 PreToolUse hook 是否仍被 CLI 调用。产品方案依赖此假设成立。已通过官方文档与社区来源初步证实（见 §7），但 claude-agent-sdk-python Issue #213 报告存在 hook 不触发的 corner case——**engineer 实施前必须跑最小 spike 验证 Go SDK 在我们用的版本下的实际行为**。备选方案已备好（open 档改用 `AcceptEdits` + 命令分级放行，见 §7.3）。
5. **实施增量（2026-07-03 补录，见 §17）**：方案落地后修复了三块原 DSN 未设计的增量——(1) open 档扩展覆盖 RBAC 角色权限层（`permission.go` 加 open-bypass，commit `dea0a40`）；(2) 接线修复——bootAgent 漏传 `PermissionMode` + `EnableSandboxEnforcement` 从未置 true，导致生产静默降级（commit `04ad9ac` + `4e07561`）；(3) prompt 注入权限档位 + 反编造准则 + @ 排他群聊语义（commit `f26471f` + `50d9922`）。新增风险 R9（接线验收）。

---

## 1. 背景

### 1.1 现状

Corpit 当前权限模型（DSN_8 + DSN_23）由两个积木拼成：

- **SandboxManager**（`internal/engine/sandbox.go`）：维护每 agent 的 TrustedZone 列表 + CommandPolicy（allow/deny/risk），boot 时通过 `engine.go:541-548` 把 TrustedZone 注入 Claude CLI 的 `AddDirs`。
- **SandboxEnforcer**（`internal/engine/sandbox_enforcer.go`）：作为 PreToolUse hook 挂在 Claude CLI 上（`claude.go:140-165`），在 CLI 的 permission mode **之前**执行。**当前逻辑是「deny 即止」**——返回非空 `denyReason` 即阻断工具调用，没有任何"询问后放行"通路。
- **ToolApprovalManager**（`internal/engine/tool_approval.go`）：仅挂在 `supervised` 档的 CanUseTool 回调上（`engine.go:523-536`），提供 `RequestApproval` 阻塞询问 + `SessionRule`（L2，always_allow/always_deny）。

### 1.2 痛点（产品输入 §1.2，已核实采信）

| # | 痛点 | 根因 |
|---|---|---|
| P1 | `supervised` 档吵，每个工具逐个问 | CLI 走 `PermissionModeDefault`，粒度是工具维度 |
| P2 | agent 一碰授权区外目录就被**硬挡**，用户只能改配置重启 | SandboxEnforcer 是"deny 即止"，没有"询问后放行"通路 |
| P3 | "执行命令被拦"的真凶两层混淆（CLI 权限询问 vs sandbox hook deny） | 没有统一心智模型 |
| P4 | 没有档位能表达"沙箱内放手干、越界才问我" | `default`(acceptEdits) 沙箱内仍被 hook 拦 rm；`supervised` 问太多 |

### 1.3 设计动机

把 SandboxEnforcer 从一堵「硬墙」改造为一道「半透膜」：**沙箱内自由、越界必问、问过即记忆**。新增 `open` 档作为主推，同时把询问回路（ToolApprovalManager）从 supervised-only 解放出来，成为所有档位共用的越界处理机制。

---

## 2. 目标（SMART）

| # | 目标 | 验收方式 |
|---|---|---|
| G1 | 三档 `restricted`/`open`/`supervised` 在 config 层可配，老 `default`/`""` alias 为 `restricted` 行为不变 | 单测：`resolvePermissionMode("default") == "restricted"` 且日志含 deprecation |
| G2 | SandboxEnforcer 越界（非绝对禁区、非工作成果级危险）时走 ToolApprovalManager 询问，不再硬 Deny | 单测：mock ToolApproval 返回 allow，enforcer 返回空 denyReason |
| G3 | 用户点"允许并记住"时，L2 SessionRule 与 L3 TrustedZone **原子双写**（同 agent + 同路径） | 单测：双写成功/失败回滚 |
| G4 | open 档下，沙箱内命令（含 rm）放行，越界操作仍被 hook 拦下询问 | 集成测（依赖 spike 验证 hook 在 bypass 下触发） |
| G5 | 绝对禁区（sudo / rm -rf / / curl|sh / 凭证目录写入）三档一律 Deny 不可被规则覆盖 | 单测：blacklist hit → Deny，无视档位与 SessionRule |
| G6 | boot 时 L3 TrustedZone 注入 AddDirs 复用现有路径（`engine.go:541-548`），无需新增注入点 | code review 确认无新增 boot hook |
| G7 | 前端 Agent 设置页档位选择器 + TrustedZone/SessionRule 可视化 | 前端组件测试 |

非目标（本 DSN 不做）：
- 不重构 RBAC/ABAC（DSN_7 范畴）。
- 不改命令分级规则库（沿用 DSN_23 的 `builtinRiskMap` + `ClassifyCommand`）。
- 不引入新的持久化表结构（复用 `sandbox_zones` + 内存 SessionRule）。

---

## 3. 三档定义与行为矩阵

### 3.1 三档定义

| 档位 | config 值 | 产品定位 | 一句话 |
|---|---|---|---|
| 受限（默认） | `restricted` | 安全默认 | 沙箱内按命令分级（rm 仍被拦）；越界走询问 |
| 边界开放（主推） | `open` | 新增 | 沙箱内命令全放行；越界读降级为审计、越界写/执行走询问 |
| 完全托管 | `supervised` | 高安保 niche | CLI 工具级人审 + 沙箱 hook 兜底；越界走询问 |

### 3.2 行为矩阵（档 × 操作 → 系统行为）

行为取值：**Pass**（静默放行）/ **Audit**（放行+审计）/ **Ask**（阻塞询问）/ **Deny**（硬拒，给模型返回拒绝原因）。

| 操作类别 | `restricted` | `open` | `supervised` |
|---|---|---|---|
| 沙箱内 · 安全命令（ls/cat/go test） | Pass | Pass | Ask¹ |
| 沙箱内 · 中危命令（mkdir/git commit） | Pass | Pass | Ask¹ |
| 沙箱内 · 文件读 | Pass | Pass | Pass |
| 沙箱内 · 文件写/改 | Pass | Pass | Ask¹ |
| **沙箱内 · 工作成果级危险**（`rm -rf` 区内、`git push --force` 区内、`chmod` 区内） | **Ask**² | **Ask**³ | Ask¹ |
| 越界 · 读（区外只读） | Ask | **Audit**⁴（只审计不问，Q2 决议） | Ask |
| 越界 · 写/改/删 | Ask | Ask | Ask |
| 越界 · 任意命令执行 | Ask | Ask | Ask |
| **绝对禁区**（sudo / rm -rf / / curl|sh / 写 ~/.ssh ~/.aws） | **Deny**（不可覆盖） | **Deny**（不可覆盖） | **Deny**（不可覆盖） |

脚注：
1. `supervised` 工具级人审沿用 ToolApprovalManager 的 CanUseTool 回调。
2. `restricted` 沙箱内危险命令：默认 Ask，用户"允许并记住"后等效升档（DSN_8 的 `AllowDangerous` 位保留作为角色策略覆盖入口）。
3. **Q1 决议落地**：open 档**不放行**沙箱内 `rm -rf`。详见 §5.2 "工作成果级危险"分类——这是本 DSN 对 Q1 的回答。
4. **Q2 决议落地**：open 档越界读降级为 Audit（不弹询问，留审计痕迹）。restricted/supervised 越界读仍 Ask。

> **实施增量提示**：本矩阵描述的是沙箱层（②）与 SDK 层（③）的行为。open 档在实施后还覆盖了 RBAC 角色权限层（①），VP/Manager/IC 的 `file`/`execute` 不再被 `defaultPermissions` 拦截。三层完整语义见 §17.1。另外，open 档在生产是否真正生效取决于接线（bootAgent 传参 + 沙箱开关），见 §17.2。

---

## 4. 三档 → SDK PermissionMode 映射表（Lead 审计必答点 #1）

| 档位 | Claude CLI PermissionMode | CanUseTool 回调 | PreToolUse hook | 理由 |
|---|---|---|---|---|
| `restricted` | `AcceptEdits` | 不挂 | **挂**（全段生效） | 老的 `default` 体感。CLI 自动批 file edits，hook 按命令分级兜底拦危险命令。 |
| `open` | `BypassPermissions` | 不挂 | **挂**（沙箱内 bypass，越界由 hook 拦+询问） | 让 CLI 完全不问，沙箱内自由；越界靠 hook 在 permission mode 之前拦截并走询问回路。**产品红线 I3 的落地形式：bypassPermissions 的作用域仅限"已判定为沙箱内"的工具调用，越界由 hook 兜回。** |
| `supervised` | `Default` | **挂**（每工具人审） | **挂**（兜底） | CLI 逐工具问（工具维度），hook 提供边界维度兜底。双层询问去重：hook allow 时 CLI 仍可能问；hook deny 时直接阻断，CLI 不会再问。 |

**关键设计点**：
- `open` 档**不**用 `Auto` 模式。`Auto` 是 CLI 自己决定哪些问哪些不问，不可控；我们要的是"CLI 完全不问 + 我们自己的 hook 全权决定"，只有 `BypassPermissions` 能让 CLI 彻底闭嘴，把决策权完全交给 hook。
- 三档**全部挂 PreToolUse hook**。这是 DSN_23 已落地的链路，本 DSN 不改挂载逻辑，只改 hook 内部的 `EvaluateTool` 决策回路（见 §6）。

> **实施增量提示（接线验收）**：本表的 SDK 映射仅在 bootAgent 正确传递 `opts.PermissionMode` 且 `Engine.EnableSandboxEnforcement == true` 时才生效。原 DSN 漏设计了两处接线点，导致生产运行时 open 档静默降级为 `AcceptEdits`、沙箱 hook 从未挂载。修复与验收方法见 §17.2。

---

## 5. 操作分类与判定流程（Lead 审计必答点 #3、#4）

### 5.1 越界判定复用 SandboxManager.Evaluate（审计必答点 #4）

**不另造路径解析**。SandboxEnforcer 的 `toSandboxRequest` 已经把工具调用映射成 `SandboxRequest`，调用 `sm.Evaluate(ctx, req)` 得到 `SandboxResult{Decision, Reason, Zone, Risk}`。

- `Decision == SandboxAllow`：在边界内（`Zone` 非空）。
- `Decision == SandboxDeny` 且 `Reason == "path not in any trusted zone"`：**越界**（这是要改造的分支）。
- `Decision == SandboxDeny` 且 `Reason` 含 "deny list"/"dangerous command blocked"：**命令策略拒绝**（不越界，但命令被策略 ban）。

判定流程新增一步：在拿到 `SandboxResult` 后，SandboxEnforcer 根据 `Reason` 字段区分"越界"与"策略拒绝"，并交给不同的处理分支。

### 5.2 操作分类（回答 Q1：open 档怎么拦 rm -rf）

本 DSN 把"危险"拆成两层：

| 类别 | 判定方式 | 处理 | 例子 |
|---|---|---|---|
| **绝对禁区**（系统级） | 命令模式黑名单 + 凭证目录路径黑名单（见 §5.3） | **三档一律 Deny，不可被任何规则/记忆覆盖** | `sudo`、`rm -rf /`、`curl ...\|sh`、写 `~/.ssh`、写 `~/.aws` |
| **工作成果级危险**（项目级） | 沙箱内（`Zone` 非空）+ 命令风险为 `RiskDangerous`（复用 `ClassifyCommand`） | **三档一律 Ask**（不因 open 档放行） | 沙箱内 `rm -rf`、`git push --force`、`chmod -R`、`git reset --hard` |

**Q1 回答**：open 档**不放行**沙箱内 `rm -rf`。理由：
1. 复用现有的 `ClassifyCommand` 已经把 `rm`/`rmdir`/`git push --force`/`chmod` 等标为 `RiskDangerous`，判定零成本。
2. 用户"允许并记住"后写 L3，下次该命令在沙箱内不再问——体验上仍是"几乎不问"。
3. 避免 agent 误删自己工作成果（用户原话虽是"沙箱内允许所有命令"，但删光工作成果是不可逆灾难，产品上设一道护栏更稳妥）。

> **与产品输入 §3.1 的差异说明**：产品输入 D1 建议 open 档放行沙箱内 rm -rf。Lead 与用户拍板改为不放行（任务指令 Q1 决议）。本 DSN 采信后者。落地方式即本节"工作成果级危险"分类。

### 5.3 绝对禁区黑名单（Lead 审计必答点 #3 子项）

新增 `internal/engine/absolute_blacklist.go`，提供两个纯函数判定器（无副作用，易测）：

```go
// IsAbsoluteCommandBlacklist 匹配绝对禁止的命令模式（三档一律 Deny）。
// 命中即返回非空 reason。
func IsAbsoluteCommandBlacklist(command string) (reason string, hit bool)

// IsAbsolutePathBlacklist 匹配绝对禁止的写目标路径（凭证目录等）。
// 仅对写/删操作调用；读不调用（读 ~/.ssh 不拦，但写 ~/.ssh/authorized_keys 拦）。
func IsAbsolutePathBlacklist(targetPath string, op OperationType) (reason string, hit bool)
```

黑名单内容（初始集合，可后续扩展，**不在本 DSN 暴露为用户可配**——这是产品对"沙箱有意义"的最低承诺）：

- **命令模式**（前缀/正则匹配 `command` 字段）：
  - `sudo` 开头
  - `rm -rf /` 或 `rm -rf /*` 或 `rm -rf ~` 或 `rm -rf $HOME`（删根/家目录）
  - `curl ... | sh` / `curl ... | bash` / `wget ... | sh`（远程脚本执行）
  - `mkfs` 开头
  - `dd if=... of=/dev/...`（写块设备）
- **凭证目录写入**（`OpFileWrite`/`OpFileDelete` 且路径在这些目录下）：
  - `~/.ssh`
  - `~/.aws`
  - `~/.config/gcloud`
  - `~/.gnupg`

**判定时机**：在 SandboxEnforcer 拿到 `SandboxResult` 后、分类分支前，**先**过绝对禁区检查。命中即直接 Deny，不走询问、不查 SessionRule、不查 TrustedZone。

---

## 6. SandboxEnforcer hook 改造方案（Lead 审计必答点 #3 核心）

### 6.1 改造前后的对比

| 维度 | 改造前（DSN_23） | 改造后（DSN_26） |
|---|---|---|
| 决策回路 | deny 即止 | deny → 分类 → 绝对禁区 Deny / 工作成果级 Ask / 普通越界 Ask |
| 询问通路 | 无 | 接入 ToolApprovalManager |
| 记忆写入 | 无 | L2 SessionRule + L3 TrustedZone 双写 |
| hook 返回 | allow 或 deny | allow / deny / **ask**（阻塞等用户决策后转 allow 或 deny） |

### 6.2 改造后的 EvaluateTool 状态机（伪代码）

```
EvaluateTool(ctx, toolName, toolInput) → (denyReason string, audited bool):
  defer recover() → fail-open allow

  req, ok := toSandboxRequest(toolName, toolInput)
  if !ok: return "", false   // 非沙箱覆盖工具（MCP 工具），放行

  // ── 步骤 0：绝对禁区检查（最高优先级，三档一致）──
  if reason, hit := IsAbsoluteCommandBlacklist(req.Command); hit && req.Operation == OpCommand:
      return "absolute blacklist: " + reason, false   // 硬 Deny，不询问
  if reason, hit := IsAbsolutePathBlacklist(req.Path, req.Operation); hit:
      return "absolute blacklist: " + reason, false   // 硬 Deny，不询问

  // ── 步骤 1：调用 SandboxManager.Evaluate（复用，审计必答点 #4）──
  result := sm.Evaluate(ctx, req)

  // ── 步骤 2：按 Decision 分支 ──
  switch result.Decision:

  case SandboxAllow:
      // 在边界内。open 档此时 CLI 已 bypass 不会问；restricted/supervised 的 CLI 层
      // 可能再问（CanUseTool），与我们无冲突。
      return "", false

  case SandboxAudit:
      recordAudit(...)   // 沿用 DSN_23
      return "", true

  case SandboxDeny:
      // 细分 Deny 原因
      reason := result.Reason

      // ── 分支 2a：工作成果级危险（沙箱内 RiskDangerous）──
      //   判据：Zone 非空（说明在边界内）但命令被 CommandPolicy 拒
      //         （reason 含 "dangerous command blocked"）
      if result.Zone != "" && isDangerousCommandDenial(reason):
          return e.handleAsk(ctx, req, result, scope=zone)   // 见 6.3

      // ── 分支 2b：越界（Zone 为空，path not in any trusted zone）──
      if isOutOfBoundsDenial(reason):
          // Q2 决议：open 档越界读降级为 Audit
          if e.permissionTier == "open" && req.Operation == OpFileRead:
              recordAudit(ctx, ..., note="open-tier out-of-bounds read (audit-only)")
              return "", true   // 放行但审计
          return e.handleAsk(ctx, req, result, scope=outOfBounds)   // 见 6.3

      // ── 分支 2c：其他 Deny（命令 deny list / unknown command / network）──
      //   不走询问，直接 Deny（保留 DSN_23 行为）
      publishDenied(...)
      return reason, false
```

### 6.3 handleAsk：询问回路（新增方法）

```
handleAsk(ctx, req, result, scope) → (denyReason string, audited bool):
  // 1. 先查 L2 SessionRule（fast path，不阻塞）
  //    复用 ToolApprovalManager.matchRule，但 SessionRule 当前按 toolName 匹配，
  //    越界场景需要按 (toolName + path/command) 匹配——见 §8 数据模型扩展。
  if rule := approvalMgr.matchBoundaryRule(e.agentID, req, scope); rule != nil:
      if rule.Decision == DecisionAlwaysAllow:
          // L2 命中 allow。但此时 CLI 的 AddDirs 没更新（L3 还没注入或被删了），
          // hook 返回 allow 会让 CLI 跳过后续 permission 判定（hook allow = 不阻断）。
          return "", false
      else: // always_deny
          return "denied by session rule: " + rule.reason, false

  // 2. L2 未命中，抛给 ToolApprovalManager 询问（阻塞）
  //    RequestApproval 已有超时机制（5min，超时视为 deny）。
  resp := approvalMgr.RequestApproval(
      e.agentID, e.agentName, toolNameForApproval(req), approvalInput(req, result, scope),
  )

  // 3. 按用户决策回写
  switch resp.Decision:

  case DecisionAllow:
      // L1 only，不写记忆
      return "", false

  case DecisionAlwaysAllow:
      // 双写 L2 + L3（原子，见 §8.2）
      e.writeMemory(ctx, req, scope, allow=true)
      return "", false

  case DecisionDeny:
      return "denied by user: " + resp.Message, false

  case DecisionAlwaysDeny:
      // 仅写 L2（Q3 决议：始终拒绝不持久化 L3，避免误拒固化）
      approvalMgr.addSessionRule(e.agentID, ruleKey(req, scope), DecisionAlwaysDeny)
      return "denied by user (always): " + resp.Message, false
```

### 6.4 hook output 如何回写 CLI（审计必答点 #3 子项）

现有 `claude.go:146-160` 的 hook callback 把 `enforcer.EvaluateTool` 的返回值翻译成 `HookOutput`：

- `denyReason == ""` → `HookOutput{}`（空 = allow，CLI 继续）
- `denyReason != ""` → `HookOutput{ hookSpecificOutput: { permissionDecision: "deny", permissionDecisionReason: "sandbox: " + reason } }`

**改造后新增第三种返回：ask**。由于 Claude CLI 的 PreToolUse hook 协议**只支持 allow / deny / block**（没有 ask），"ask" 在 hook 层面是**阻塞调用**——`EvaluateTool` 内部同步调用 `RequestApproval` 阻塞等待用户决策，决策结果翻译成 allow 或 deny 后再返回。对 CLI 而言，hook 只是"花了很久才返回"，CLI 不感知中间发生了人机交互。

**关键约束**：
- hook 的 CLI 侧 Timeout 当前是 5s（`claude.go:161`），询问默认 5min（`tool_approval.go:71`）。**必须把 hook 的 CLI 侧 Timeout 调大到 ≥ 询问超时 + buffer**，否则 CLI 会先超时杀掉 hook。本 DSN 要求：`open`/`supervised` 档下 PreToolUse hook 的 CLI 侧 Timeout 调到 `5min30s`（询问 5min + 30s buffer）。`restricted` 档保持 5s（restricted 越界走询问也用 5min30s）。
- 实际上**三档都要走询问**（restricted/supervised 越界也 Ask），所以**三档统一调到 5min30s**。

---

## 7. 前置假设与 Spike（Lead 审计必答点 #2）

### 7.1 前置假设（风险等级：**高**）

> **假设 H1**：Claude CLI 在 `permissionMode: bypassPermissions` 下，PreToolUse hook **仍被调用**，且 hook 返回 `permissionDecision: "deny"` 时**仍能阻断**工具调用。

这是整个 `open` 档方案成立的前提：open 档沙箱内走 bypass（让 CLI 不问）、越界靠 hook 拦+问。**若 bypass 下 hook 不触发，则 open 档越界拦截失效，方案崩**。

### 7.2 初步证据（已查证，但不替代 spike）

通过官方文档与社区来源初步证实 H1 成立：
- [Morphllm – claude-code-dangerously-skip-permissions](https://www.morphllm.com/claude-code-dangerously-skip-permissions) 明确指出："Hooks also still fire: a PreToolUse hook that exits with code 2 blocks the tool call regardless of permission mode."
- [GoPenAI – Claude Developer Guide Agent SDK Reference](https://blog.gopenai.com/the-claude-developer-guide-agent-sdk-reference-guides-92c0c2f3b3ef)："Hooks can always control tool use, even in bypassPermissions mode."
- [Claude Code Docs – Hooks reference](https://code.claude.com/docs/en/hooks) 官方 hooks 文档。

**但有反例**：[claude-agent-sdk-python Issue #213](https://github.com/anthropics/claude-agent-sdk/issues/213) 报告在某些场景下 hook 不触发。这可能是 Python SDK 特有问题，也可能是 CLI 版本相关。**Go SDK + 我们用的 CLI 版本必须实测**。

### 7.3 Engineer Spike 任务（实施前必做）

**Spike-1：验证 H1（阻塞 open 档实施）**

目标：在 Corpit 实际运行环境（Go SDK `github.com/ProjAnvil/claude-agent-sdk-golang` + 当前 CLI 版本）下，确认 `bypassPermissions` 模式下 PreToolUse hook 被调用且 deny 生效。

最小用例：
1. 构造一个 `ClaudeAgentOptions{ PermissionMode: BypassPermissions, Hooks: { PreToolUse: [{Matcher: "Bash", Hooks: [callback]}] } }`。
2. callback 永远返回 `permissionDecision: "deny"`。
3. 发一个会让 CLI 调 Bash 的 prompt（如 "run `ls`"）。
4. 断言：callback 被调用 ≥1 次；Bash 未实际执行（或模型收到 deny 反馈）。

**通过标准**：callback 被调用且 deny 生效 → H1 成立，open 档方案按本 DSN 实施。
**不通过**：callback 未被调用或 deny 无效 → 触发备选方案。

**Spike-2：验证 hook CLI 侧 Timeout 可调到 5min30s**

确认 CLI 不会因为 hook 运行超过 5s 就杀掉 hook 进程。若 CLI 有硬上限 < 5min，则询问超时必须下调或改用异步询问（见 §10 风险 R3）。

### 7.4 备选方案（H1 不成立时）

若 Spike-1 证明 bypass 下 hook 不触发，open 档改用 **`AcceptEdits` + 命令分级放行**方案：

| 维度 | 主方案（H1 成立） | 备选方案（H1 不成立） |
|---|---|---|
| open 档 SDK mode | `BypassPermissions` | `AcceptEdits` |
| 沙箱内命令 | CLI 完全不问，hook 也不拦（除绝对禁区+工作成果级） | CLI 自动批 file edits；Bash 命令仍会触发 CLI 询问（acceptEdits 不覆盖 Bash） |
| 体验差异 | 沙箱内彻底安静 | 沙箱内 Bash 仍可能被 CLI 问一次（取决于 CLI 内部规则） |
| 越界 | hook 拦+问（同主方案） | hook 拦+问（同主方案） |

备选方案的代价：open 档沙箱内体验不如主方案干净（Bash 偶尔被 CLI 问），但**越界保护不退化**（hook 在 acceptEdits 下肯定触发，这是 DSN_23 已验证的）。若备选也不可接受，则 open 档降级为"restricted + 默认 AllowDangerous"的包装。

---

## 8. 数据模型变更（Lead 审计必答点 #5）

### 8.1 原则：不改大架构，复用现有积木

- **L3 TrustedZone**：复用 `sandbox_zones` 表（`repository.SandboxZone`），无 schema 变更。`AddTrustedZone` / `RemoveTrustedZone` / `ListTrustedZones` 已存在。
- **L2 SessionRule**：复用 `ToolApprovalManager.sessionRules`（内存），但需扩展匹配维度（见 §8.2）。
- **L1 PendingApproval**：复用 `ToolApprovalManager.pending`，无变更。

### 8.2 必要的最小扩展

#### 8.2.1 SessionRule 扩展匹配维度（L2）

当前 `SessionRule` 只按 `ToolName` 匹配（`tool_approval.go:257-271`）。越界场景需要按 **(agentID + toolName + 路径/命令模式)** 匹配——否则用户对 `/outside/A` 选了"允许并记住"，agent 访问 `/outside/B` 也会被错误放行。

**方案**：扩展 `SessionRule` 增加可选的 `BoundaryKey` 字段，**不破坏现有 supervised 档的 tool-only 匹配**（`BoundaryKey` 为空时退化为旧行为）。

```go
// SessionRule is a session-scoped rule that auto-resolves future requests.
type SessionRule struct {
    ID          string           `json:"id"`
    ToolName    string           `json:"tool_name"`
    Decision    ApprovalDecision `json:"decision"`
    AgentID     string           `json:"agent_id"`
    // BoundaryKey 是越界场景的匹配键（DSN_26 新增）。
    // - 对越界路径：规范化后的目标路径前缀（如 "/outside/A"）
    // - 对越界命令：命令基（如 "git" / "npm"）
    // - 对工具级人审（supervised 老用法）：留空，退化为 ToolName 匹配
    BoundaryKey string `json:"boundary_key,omitempty"` // DSN_26
}
```

新增 `matchBoundaryRule(agentID, req, scope)` 方法（见 §6.3），在 `matchRule` 之上做更精细匹配。**向后兼容**：`BoundaryKey == ""` 的老规则仍按 `ToolName` 匹配。

#### 8.2.2 SandboxEnforcer 增加 approvalMgr 和 permissionTier 字段

```go
type SandboxEnforcer struct {
    sm             *SandboxManager
    approvalMgr    *ToolApprovalManager  // DSN_26 新增：询问回路
    agentID        string
    agentName      string                // DSN_26 新增：询问卡片显示用
    workingDir     string
    permissionTier string                // DSN_26 新增："restricted"/"open"/"supervised"
    audit          *AuditLogger
    readMode       SandboxReadMode
    logger         *slog.Logger
}
```

构造函数 `NewSandboxEnforcer` 增加 `approvalMgr`、`agentName`、`permissionTier` 参数。`engine.go:559-561` 的调用点相应更新。

#### 8.2.3 不新增表

- 不新增 `absolute_blacklist` 表（黑名单是代码内常量，不可配，见 §5.3）。
- 不新增 `permission_tiers` 表（档位是 config 值，不是实体）。
- `sandbox_zones` 表无 schema 变更（TrustedZone 复用）。

---

## 9. 记忆三层与触发点（落地产品输入 §5）

### 9.1 三层模型

| 层 | 存储 | 生命周期 | 写入时机 | 读取时机 |
|---|---|---|---|---|
| **L1 当次询问** | `ToolApprovalManager.pending`（内存） | 单次工具调用 | `handleAsk` 调 `RequestApproval` | `Resolve` 回调 |
| **L2 SessionRule** | `ToolApprovalManager.sessionRules`（内存） | engine 进程 | 用户选"允许并记住"/"始终拒绝" | `handleAsk` fast path `matchBoundaryRule` |
| **L3 TrustedZone** | `sandbox_zones` 表（持久化） | 跨 session 永久 | 用户选"允许并记住"时双写 | boot 时 `engine.go:541-548` 注入 AddDirs |

### 9.2 双写原子性（审计必答点 #3 子项）

用户选"允许并记住"时，L2 和 L3 必须**同时成功或同时失败**：

```go
func (e *SandboxEnforcer) writeMemory(ctx context.Context, req SandboxRequest, scope string, allow bool) error {
    // 1. 先写 L3（持久化，可能失败）
    if allow {
        zonePath := deriveZonePath(req, scope)   // 越界路径取目标目录，命令取 workingDir
        perms := derivePerms(req.Operation)
        if err := e.sm.AddTrustedZone(ctx, e.agentID, zonePath, perms, true, "user-approved boundary"); err != nil {
            // L3 写失败 → L2 也不写，返回错误给用户（询问卡片显示"记忆失败，本次仍放行"）
            return err
        }
    }
    // 2. L3 成功后才写 L2（内存，几乎不会失败）
    decision := DecisionAlwaysAllow
    if !allow { decision = DecisionAlwaysDeny }
    e.approvalMgr.addSessionRule(e.agentID, ruleKey(req, scope), decision)
    return nil
}
```

**失败处理**：L3 写失败时，L2 不写，但**本次工具调用仍按用户决策放行**（L1 仍生效）。给用户反馈"已本次允许，但记住失败：<原因>"。这样不会因为 DB 故障把用户卡死。

### 9.3 L2 兜底 AddDirs 不能热更新的机制（产品输入 §5.3）

- CLI 的 `AddDirs` 决定"CLI 层是否让工具调用发出来"——这是 boot 时锁定的。
- 我们的 SandboxEnforcer hook 在 CLI 的 permission mode **之前**执行（DSN_23 §4.1 已核实官方链：hooks → deny rules → permission mode → allow rules → canUseTool）。
- 所以即便 CLI 的 AddDirs 没更新，只要 hook 在 L2 命中"已记住的越界目录"，hook 直接返回 allow，CLI 层后续判定被跳过。

**产品契约**：用户授权新目录后，**当前 session 立刻生效**（L2 兜底）；**下次起彻底干净**（L3 已注入 AddDirs）。

---

## 10. 影响范围（Lead 审计必答点 #6）

### 10.1 后端文件清单（预估）

| 文件 | 变更类型 | 说明 |
|---|---|---|
| `internal/config/config.go` | 修改 | 新增 `PermissionModeOpen`/`PermissionModeRestricted` 常量；新增 `ResolvePermissionMode()` 做 `default`/`""` → `restricted` alias + deprecation 日志 |
| `internal/engine/sandbox_enforcer.go` | **核心修改** | `EvaluateTool` 改造为状态机（§6）；新增 `handleAsk`/`writeMemory`；构造函数加参数 |
| `internal/engine/absolute_blacklist.go` | **新增** | 绝对禁区命令/路径黑名单判定器（§5.3） |
| `internal/engine/absolute_blacklist_test.go` | **新增** | 黑名单单测 |
| `internal/engine/tool_approval.go` | 修改 | `SessionRule` 加 `BoundaryKey`；新增 `matchBoundaryRule`；`addSessionRule` 支持带 key |
| `internal/engine/sandbox_enforcer_test.go` | 修改/新增 | 覆盖三档 × 各操作类别的决策矩阵 |
| `internal/engine/engine.go` | 修改 | `bootAgent` 传递 `permissionTier`/`approvalMgr`/`agentName` 给 `NewSandboxEnforcer`（约 `:559-561`） |
| `internal/provider/claude.go` | 修改 | 三档 → SDK PermissionMode 映射（`:74-77`）；hook CLI 侧 Timeout 调到 5min30s（`:161`） |
| `internal/api/handlers/` | 小改 | tool-approval endpoint 接受新的 decision 取值（`always_allow` 已有，可能需要 boundary 扩展字段） |

### 10.2 前端文件清单（预估）

| 文件 | 变更类型 | 说明 |
|---|---|---|
| `web/src/types/index.ts` | 修改 | 新增 `PermissionTier` 类型（`'restricted'\|'open'\|'supervised'`） |
| `web/src/components/AgentSettingsPanel.vue` | 修改 | 档位选择器（三选一 + 二次确认模态框 + 行为差异说明） |
| `web/src/views/settings/`（新建或复用） | 修改 | TrustedZone 列表（L3）+ SessionRule 列表（L2）可视化 + 手动移除按钮 |
| 审批卡片组件（现有） | 修改 | 四按钮（允许本次 / 允许并记住 / 拒绝本次 / 始终拒绝），主推"允许并记住"。**复用现有 supervised 档的审批气泡 UI**，open/restricted 越界询问共用同一组件 |
| i18n（`zh-CN.ts`/`en-US.ts`） | 修改 | 三档名称 + 风险提示话术 |

**前端是否要改**：**要改**。但审批 UI 已有（supervised 档已交付），open/restricted 越界询问**复用** supervised 的审批气泡，只是触发场景从"supervised 每工具"扩展到"任意档越界"。新增的主要是档位选择器 + TrustedZone 可视化。

### 10.3 数据库迁移

**无**。不新增表，不改 schema。`sandbox_zones` 表结构不变，`SessionRule` 是内存结构不涉及迁移。

---

## 11. 风险与缓解

| # | 风险 | 等级 | 缓解 |
|---|---|---|---|
| R1 | **H1 假设不成立**（bypass 下 hook 不触发） | **高** | Spike-1 实测（§7.3）；备选方案 acceptEdits+命令分级（§7.4）。**open 档实施阻塞于 Spike-1 通过**。 |
| R2 | hook CLI 侧 Timeout 不够（CLI 在 5s 后杀 hook，询问没完成） | 高 | Spike-2 验证；若 CLI 有硬上限，下调询问超时或改异步询问（R3）。 |
| R3 | 询问阻塞 hook 导致 CLI 卡死/超时连锁 | 中 | hook 内部用独立 goroutine + select 监听 ctx.Done；超时返回 deny（保守）。单 agent 阻塞不影响其他 agent（ToolApprovalManager 已保证）。 |
| R4 | L2/L3 双写不一致（L3 写成功 L2 写失败，或反之） | 中 | 双写顺序：L3 先（持久化易失败），L3 成功后才写 L2（内存几乎不会失败）。L3 失败时 L2 不写但本次仍放行（§9.2）。 |
| R5 | open 档被误用（对不信任 agent 开 open，沙箱内被 rm -rf 清空） | 中 | UI 二次确认 + 风险提示话术（产品输入 §6.2）；新建 agent 默认 restricted（不是 open）。**但工作成果级危险已设护栏**（§5.2），rm -rf 仍会 Ask。 |
| R6 | 绝对禁区黑名单漏判（新型危险命令未覆盖） | 中 | 黑名单是代码常量，迭代发版即可补；SandboxManager 的 `ClassifyCommand` 作为第二道防线（RiskDangerous 的会被工作成果级/越界分支处理）。 |
| R7 | Spike 发现 Go SDK 与 Python SDK 行为不一致 | 中 | 以 Go SDK 实测为准；若 Go SDK 也有 H1 问题，走备选方案。 |
| R8 | supervised 档双层询问（hook + CanUseTool）导致重复打扰 | 低 | hook allow 时不阻断，CLI 继续走 CanUseTool（supervised 老行为不变）；hook deny 时直接阻断，CLI 不会再问。**去重逻辑**：hook 询问只在"越界/工作成果级"触发，CanUseTool 询问在"工具级"触发，两者粒度不同，不会对同一操作重复问。 |
| R9 | **接线验收**——实施后未验证运行时实际值，导致权限模型静默失效 | **高** | DSN_26 原方案代码正确、单测通过，但两处接线缺陷（bootAgent 漏传 `opts.PermissionMode` + `EnableSandboxEnforcement` 从未置 true）叠加后整层权限在生产静默降级，无任何报错。**实施 DSN 后必须查 `serve.log` 验证**：(1) 运行时 `permission_mode` 与 DB 配置一致（open → `bypassPermissions`，不是 `acceptEdits`）；(2) 沙箱 hook 审计事件（`permission.allowed` / `publishDenied`）有打印。不能只看配置文件或代码路径。详见 §17.2（commit `04ad9ac` + `4e07561`）。 |

---

## 12. 可测试性

### 12.1 单元测试覆盖点

| 模块 | 测试场景 |
|---|---|
| `absolute_blacklist.go` | 命中 sudo/rm-rf-slash/curl-pipe-sh/凭证目录；不误判 `rm -rf ./build`（工作成果级，非绝对禁区） |
| `config.ResolvePermissionMode` | `default`/`""` → `restricted` + deprecation 日志；`open`/`supervised` 原样返回 |
| `SandboxEnforcer.EvaluateTool` | 三档 × 各操作类别 的决策矩阵（§3.2 每格一个 case）；绝对禁区三档一致 Deny；L2 命中 fast path；L2 miss → RequestApproval；双写成功/失败 |
| `handleAsk` | 四种用户决策（allow/always_allow/deny/always_deny）的回写；超时 → deny |
| `writeMemory` | L3 成功+L2 成功；L3 失败→L2 不写+本次仍 allow；L3 成功+L2 失败（模拟 panic）→ 回滚 L3 |
| `matchBoundaryRule` | BoundaryKey 精确匹配；BoundaryKey 为空退化为 ToolName 匹配（向后兼容） |
| 三档 → SDK 映射 | claude.go 构造出的 `PermissionMode` 正确 |

### 12.2 集成测试

- **Spike-1/2** 本身就是集成测试（真实 CLI + 真实 SDK）。
- 端到端：open 档 agent 越界写 → 审批卡片出现 → 用户点"允许并记住" → 当前 session 再访问同目录不问 → 重启 agent 后 AddDirs 已注入不问。

### 12.3 Mock 策略

- `SandboxManager` 通过 interface 或具体类型注入（已有）。
- `ToolApprovalManager` 注入 mock，控制 `RequestApproval` 返回值和 `matchRule` 命中。
- Claude CLI 不在单测范围内（Spike 覆盖）。

---

## 13. 审计检查清单（design-review skill）

- [x] **接口最小化**：`IsAbsoluteCommandBlacklist`/`IsAbsolutePathBlacklist` 是纯函数；`handleAsk`/`writeMemory` 是 SandboxEnforcer 内部方法；`matchBoundaryRule` 扩展不破坏老接口。
- [x] **向后兼容**：`default`/`""` alias 为 `restricted` 行为不变；`SessionRule.BoundaryKey` 可选，空值退化；`supervised` 名称不变语义收紧但老用户不变吵（产品输入 §7.2 已论证）。
- [x] **错误可观测**：绝对禁区 Deny 有审计日志（`publishDenied`）；询问走 `RequestApproval` 有 `EventToolApprovalNeeded/Resolved` 事件；双写失败有 error 日志。
- [x] **测试可验证**：§12 列出全部单测/集成测覆盖点。
- [x] **性能可接受**：黑名单匹配是 O(1) map lookup + O(n) 前缀匹配（n=黑名单条数，<20）；越界判定复用现有 `Evaluate`（已有缓存）；询问阻塞只在越界时触发，不影响沙箱内热路径。

---

## 14. Corpit 特定评审项

- **Agent 交互**：询问回路是阻塞式（`RequestApproval` 用 channel），但只在单 agent 的 hook goroutine 内阻塞，不影响其他 agent goroutine（`tool_approval.go:107` 注释已保证）。
- **MCP 工具**：不受影响。SandboxEnforcer 的 `toSandboxRequest` 对 MCP 工具返回 `ok=false` 放行（`sandbox_enforcer.go:139`），本 DSN 不改这一逻辑。
- **Memory 模块**：不涉及。
- **Provider 层**：`claude.go` 的 PermissionMode 映射和 hook Timeout 调整是本 DSN 的改动点，通过 `QueryOptions` 传参，不破坏 provider interface。
- **并发安全**：`SessionRule` 扩展字段 `BoundaryKey` 是 string（不可变），读写受 `ToolApprovalManager.mu` 保护；`SandboxEnforcer` 新增字段在构造时确定（`approvalMgr`/`permissionTier` 等），运行时只读。

---

## 15. 实施顺序建议（给 Engineer，非本 DSN 强制）

1. **Spike-1 + Spike-2**（阻塞，必须先做）→ 确认 H1 成立、hook Timeout 可调。
2. config 层三档常量 + alias（无依赖，可并行）。
3. `absolute_blacklist.go` + 单测（无依赖，可并行）。
4. `SandboxEnforcer` 改造 + `SessionRule` 扩展（依赖 3）。
5. `claude.go` PermissionMode 映射 + hook Timeout（依赖 Spike-2）。
6. `engine.go` bootAgent 接线（依赖 4、5）。
7. 前端档位选择器 + TrustedZone 可视化（依赖后端 API）。
8. 端到端集成测试。

---

## 16. 给 Lead 的呈报摘要

**核心方案三要点**：

1. **三档 → SDK 映射表**：

   | 档位 | SDK PermissionMode | hook | CanUseTool |
   |---|---|---|---|
   | restricted | AcceptEdits | 全段 | 无 |
   | open | **BypassPermissions** | 全段（越界拦+问） | 无 |
   | supervised | Default | 全段（兜底） | 有 |

2. **hook 改造流程**（`EvaluateTool` 状态机）：
   - 步骤 0：绝对禁区黑名单 → 三档一致硬 Deny（不询问）。
   - 步骤 1：`sm.Evaluate` 复用现有越界判定。
   - 步骤 2：按 Decision 分支——Allow 放行 / Audit 审计 / Deny 细分（工作成果级 Ask、越界 Ask[open 档越界读降级 Audit]、其他 Deny）。
   - Ask 分支：先查 L2 fast path → miss 则 `RequestApproval` 阻塞询问 → 按决策双写 L2+L3。
   - hook 返回 allow/deny 给 CLI（CLI 不感知中间人机交互）。

3. **前置假设（最高风险）**：H1 = bypassPermissions 下 PreToolUse hook 仍被调用。初步已查证成立（官方+社区来源），但 claude-agent-sdk-python Issue #213 有反例。**Engineer 实施前必须跑 Spike-1 实测 Go SDK 行为**。备选方案：open 档改用 AcceptEdits + 命令分级放行（沙箱内体验略差，越界保护不退化）。

**呈报**：本 DSN 路径 `docs/design/DSN_26_sandbox_boundary_permission.md`，请 Lead 审计。编号分配、DSN_INDEX 登记、Engineer 分派由 Lead 处理。

---

## 17. 实施增量与运行时修正（2026-07-03 补录）

> **本节性质**：原 DSN（§1–§16）是实施前的设计方案。本节记录方案落地后、在真实运行排查中发现并修复的三块**原 DSN 未设计**的增量。这些增量均已实施（有 commit），补录目的是让文档与实现一致，**不改动原 DSN 的方案主体**。读者请把本节视为 §3/§4/§11 的勘误与扩展。

### 17.1 增量1：open 档覆盖 RBAC 角色权限层（commit `dea0a40`）

**问题**。原 DSN_26 的三档体系只覆盖两层——**沙箱层**（SandboxEnforcer hook，边界判定）与 **SDK 层**（Claude CLI `PermissionMode`，工具级询问）。但 Corpit 还有第三层权限：`internal/engine/permission.go` 的 `PermissionManager.Check` 按 agent level（CEO/VP/Manager/IC）查 `defaultPermissions` 矩阵，决定 `file`/`execute` 等资源操作是否允许。该 RBAC 检查在调用链上**排在沙箱 hook 之前**。

后果：`file`/`execute` 资源操作按 `defaultPermissions` 只对 CEO 开放，VP/Manager/IC 一律 Deny。即便 agent 配了 `permission_mode=open`、SDK 走 `BypassPermissions`、沙箱 hook 也放行，RBAC 层在更前面就把 `file`/`execute` 拒了——**open 档对中低层 agent 形同虚设**。

**修复**（`internal/engine/permission.go:142-153`，`Check` 方法）。在原有四步判定中插入 Step 3 open-bypass：

| Step | 判定 | open 档行为 |
|---|---|---|
| 1 | custom deny（`permission_policies` 表 `effect=deny`） | **仍优先 Deny**（用户显式 deny 即使 open 也拦——targeted-prohibition 逃生口） |
| 2 | custom allow | 命中则 Allow |
| **3** | **open-tier bypass（新增）** | **解析 `ag.Config.permission_mode`，经 `config.ResolvePermissionMode` 归一化；若为 `open` 则对所有 resource/action 放行**，emit `permission.allowed` 审计事件（reason `"allowed: open-tier bypasses role default"`） |
| 4 | role defaults（原行为） | open 档已被 Step 3 短路，不会走到这里 |

辅助函数 `resolveAgentPermissionMode`（`permission.go:199-208`）对缺失/无法解析的 config JSON 回退到 `restricted`，**绝不会被当成 open**——防止脏数据意外提权。事件总线新增 `EventPermissionAllowed`（`"permission.allowed"`）并加入 `SubscribeAll`，供 AuditLogger 捕获 open-bypass 决策。

**对原 DSN 语义的影响**。open 档的产品语义从「两层覆盖」扩展为**三层覆盖**：

| 层 | open 档行为 | 仍生效的硬约束 |
|---|---|---|
| ① RBAC（`permission.go`） | bypass role-defaults（VP/Manager/IC 也能 `file`/`execute`） | custom deny policy（`permission_policies` 表 `effect=deny`） |
| ② 沙箱（`SandboxEnforcer` hook） | 沙箱内放行 | 绝对禁区（§5.3）+ 工作成果级危险（§5.2） |
| ③ SDK（Claude CLI `PermissionMode`） | `BypassPermissions` | 无（CLI 彻底闭嘴） |

原 DSN §3.2 行为矩阵和 §4 映射表描述的是 ②③ 两层；open 档现在还要穿透 ①。**读者注意**：open 档 agent 若仍被 `file`/`execute` 拒，先查 `permission_policies` 表是否有 `effect=deny`（Step 1 优先于 Step 3）。

### 17.2 增量2：接线修复——bootAgent 漏传 + 沙箱开关从未打开（commit `04ad9ac` + `4e07561`）

这是 DSN_26 落地后最关键的 bug：**原 DSN 代码正确、单测通过，但生产运行时整套权限模型静默失效**。两个独立接线缺陷叠加，导致即便 DB 配了 `permission_mode=open`，运行时既没走 `BypassPermissions`、沙箱 hook 也没挂载。

**Bug A：bootAgent 漏传 `opts.PermissionMode`**（commit `04ad9ac`）。

`internal/engine/engine.go` 的 `bootAgent` 构造 `*provider.QueryOptions` 时漏赋值 `PermissionMode` 字段。DB 配置的 `permission_mode=open` 到达 Claude provider 时退化为 Go 零值 `""`，provider 的 tier switch 不匹配任何 case，落默认 `AcceptEdits` 而非期望的 `BypassPermissions`。

**铁证**：`serve.log` 中实际打印 `permission_mode:acceptEdits`（而非 `bypassPermissions`）。后果是 CLI 对 Bash 命令仍要求审批，但 open 档没挂 `CanUseTool` 审批回调，`tool_use` 发出后 `tool_result` 永不回灌，agent 卡死并脑补"权限请求已触发"。

**修复**（`engine.go:531`）：`opts` 构造里加 `PermissionMode: config.ResolvePermissionMode(agentCfg.PermissionMode)`，把 DB 原始值归一化为三档标准值后写入。同时 `engine.go:470` 复用同一解析结果传给 prompt 构造（见 §17.3）。单测 `bootagent_wiring_internal_test.go` 用 capturing factory 拦截 provider 收到的 opts，对 6 种 DB 输入（`open`/`restricted`/`supervised`/`""`/`default`/`yolo`）断言归一化正确。

**Bug B：`EnableSandboxEnforcement` 从未被置 true**（commit `4e07561`）。

`Engine.EnableSandboxEnforcement` 字段在全仓库仅 4 处出现，全在 `engine.go` 内部（声明/注释/读取），`cmd/` 与 `internal/api/` **零外部赋值**。bool 零值 `false` 导致 `bootAgent` 的 PreToolUse hook 守卫 `if e.EnableSandboxEnforcement && e.SandboxManager != nil` 永不命中，`NewSandboxEnforcer` 从未构造——**DSN_23/26 整套沙箱（绝对禁区 sudo/rm-rf、open 放行、Ask loop、L2/L3 记忆）在生产从未生效**。即使 Bug A 修好让 open 走 `BypassPermissions`，沙箱 hook 仍空转，open 档下无任何护栏。

**修复**（`cmd/corpit/commands.go:648-658`）：新增 `applySandboxEnforcementFlag(eng, cfg)` helper，在 `cmd/corpit` 两个 `NewEngine` 调用点（init `:129` + start `:269`）后调用。默认置 `eng.EnableSandboxEnforcement = true`；新增 `config.SandboxConfig.EnforcementDisabled`（mapstructure `sandbox.enforcement_disabled`，`config.go:29-34`）作为紧急 kill-switch（默认 `false` = 启用）。单测 `sandbox_wiring_test.go` 覆盖默认启用/显式禁用/显式启用三种场景。

**教训（写入 §11 R9）**：DSN_26 代码正确、单测通过，但**接线没接到生产入口**——bootAgent 没传字段 + 没人开开关。两处缺陷单看都不算 bug（字段有默认值、开关有默认 false），叠加后整层权限静默失效，且没有任何报错。**实施 DSN 后必须验证运行时实际值**（查 `serve.log` 的 `permission_mode` 与沙箱 hook 是否打印审计事件），不能只看配置文件或代码路径。

### 17.3 增量3：prompt 权限注入 + @ 排他（commit `f26471f` + `50d9922`）

**问题 A：agent 不知道自己的权限档位，工具无结果时脑补"权限请求已触发"**。

原 `internal/agent/prompt.go` 只有模糊的一句"Stay within your authorized permissions"（rule 9）。agent 不知道自己是 open 还是 restricted，调工具后若因 Bug A（§17.2）导致 `tool_result` 永不回灌，agent 会在回复文本里**编造**"权限请求已触发，点击允许 🔐"之类的描述（回声室效应——模型把自己幻想的审批流程当真）。

**修复**（`internal/agent/prompt.go`，commit `50d9922`）：

- 新增 `PromptBuilder.WithPermissionTier(tier)`（`:81`）+ `buildPermissionLayer()`（`:210`），在系统 prompt 注入 `# Your Execution Permission` 段，按 tier 给出**明确**的权限说明：
  - `open`：沙箱内可直接执行命令（含 Bash），**无需请求用户批准**，直接调工具并报告结果。
  - `restricted`：沙箱内按命令风险分级，越界命令触发审批（由系统处理）。
  - `supervised`：工具调用需用户逐个批准，调工具后如实报告"等待审批"。
- Work Principles 新增 **rule 13 反编造准则**（`:288`）：*"Never fabricate permission requests or approval flows. When a task requires executing a command, call the appropriate tool directly and report the result. If a tool call does not return a result, do not assume it was approved or denied — truthfully report that you are waiting for a result."* 明确禁止编写描述/模拟权限审批流程的文本（如"permission request triggered, click to allow"）。
- rule 9 重写为指向 `Your Execution Permission` 段，删除模糊的"authorized permissions"措辞。
- `engine.go:470-471` bootAgent 复用已解析的 `permissionTier`（§17.2 Bug A 修复时引入的单一真相源）传给 prompt 构造，避免重复调用 `ResolvePermissionMode`。

**问题 B：@ 一个 agent 时其他人抢答**。

原 `internal/engine/auto_chat_scheduler.go` 默认模式下，消息含 `@mention` 时只是给被 @ 的 agent 提分，**不排除**其他人——用户 @ 一个 agent，其他 agent 仍会抢答，对话混乱。

**修复**（`internal/engine/auto_chat_scheduler.go`，commit `f26471f`）：

- `AutoChatConfig` 新增 `MentionMode` 字段（`:25`），常量 `MentionModeExclusive = "exclusive"`（`:43`，默认）/ `MentionModePriority = "priority"`（`:47`，逃生口）。
- `evaluateAgent` 在感知层前加排他门禁（`:339`）：消息含 `@mention` 且 `MentionMode == exclusive` 时，**未被 @ 的 agent 直接 return（静默）**，被 @ 的走必答路径（`REPLY_NOW`）。消息不含 `@` 时维持广播模式不变。
- 默认值兜底（`:109-110`）：`MentionMode == ""` 时回退到 `exclusive`。
- `priority` 模式保留为可选——不静默非 @ agent，仅提分（老行为），供需要多人头脑风暴的场景逃生。

**产品决策依据**：`docs/design/PROD_at_mention_and_agent_perm_behavior.md`。

**对原 DSN 语义的影响**。增量3 不改动 §3/§4 的权限判定逻辑，但补齐了原 DSN 的两个隐性缺口：(1) agent 需要知道自己的档位才能正确行为（原 DSN 只管系统侧判定，没管 agent 认知侧）；(2) 群聊 @ 语义需与权限档位配合（open 档 agent 被 @ 时必答，未被 @ 时即使有权限也不抢答）。这两点原 DSN 未设计，但在多 agent 群聊场景下是权限模型正确呈现的前提。

---

## 附录 A：与产品输入的差异说明

| 产品输入建议 | 本 DSN 决策 | 理由 |
|---|---|---|
| §3.1 D1：open 档放行沙箱内 rm -rf | **不放行**（Q1 决议） | Lead 与用户拍板；工作成果级危险设护栏，复用 `ClassifyCommand` 的 RiskDangerous 判定 |
| §3.1 D2：越界读 Ask | open 档越界读降级为 **Audit**（Q2 决议） | Lead 拍板；减少 open 档打扰，留审计痕迹 |
| §8 Q3："始终拒绝"是否写 L3 | 仅写 L2（不持久化） | 避免误拒固化；用户下次 session 还能重新决策 |
| §8 Q4：删 L3 是否立即清 L2 | 不立即清（本 session 仍生效） | 产品行为"我这次允许你用，但你下次别想"；提供"重启 session"按钮 |

---

## 附录 B：参考来源

- [Claude Code Docs – Hooks reference](https://code.claude.com/docs/en/hooks)
- [Claude Code Docs – Permission modes](https://code.claude.com/docs/en/permission-modes)
- [Morphllm – claude-code-dangerously-skip-permissions](https://www.morphllm.com/claude-code-dangerously-skip-permissions)（确认 hook 在 bypass 下仍触发）
- [GoPenAI – Claude Developer Guide Agent SDK Reference](https://blog.gopenai.com/the-claude-developer-guide-agent-sdk-reference-guides-92c0c2f3b3ef)（hook 在 bypass 下可 override permission）
- [claude-agent-sdk-python Issue #213](https://github.com/anthropics/claude-agent-sdk/issues/213)（hook 在某些场景不触发的反例）
- [claude-agent-sdk-typescript Issue #117](https://github.com/anthropics/claude-agent-sdk-typescript/issues/117)（bypassPermissions 不继承到 subagent 的限制）
