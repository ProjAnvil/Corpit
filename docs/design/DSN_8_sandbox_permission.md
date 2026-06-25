## 8. 沙箱权限系统（Sandbox Permission System）

> **设计理念**："在信任区域内自由操作，越界时拦截升级"
> **参考系统**：Claude Code（确认过多）× OpenClaw（完全不管）→ Zone-Based Auto Approve
> **实现**：详见 [PLAN_22_sandbox_permission.md](PLAN_22_sandbox_permission.md)

### 8.1 核心概念

| 概念 | 说明 |
|------|------|
| **Trusted Zone** | Agent 可自由操作的目录区域，在区域内的文件操作自动批准 |
| **Command Classification** | 将 Shell 命令分为 Safe / Moderate / Dangerous 三级 |
| **Zone Permission** | 区域内允许的操作位掩码（Read/Write/Delete/Execute） |
| **Command Policy** | 控制 Agent 可执行的命令级别和黑白名单 |
| **Network Policy** | 控制 Agent 的出站网络访问（主机白名单/黑名单） |

### 8.2 评估流程

```
Agent 请求操作 (文件/命令/网络)
    │
    ▼
SandboxManager.Evaluate(agentID, operation)
    │
    ├── 文件操作 → 匹配 TrustedZones
    │       ├── 在信任区域 + 有权限 → ✅ Allow
    │       └── 不在信任区域 → ❌ Deny
    │
    ├── 命令操作 → CommandClassifier 分级
    │       ├── 黑名单命令 → ❌ Always Deny
    │       ├── 白名单命令 → ✅ Always Allow
    │       ├── Safe 命令 → ✅ Allow
    │       ├── Moderate 命令 + 信任区域内 → ✅ Allow
    │       ├── Dangerous 命令 → ❌ Deny (除非显式允许)
    │       └── Unknown 命令 → ⚠️ Audit (视为 Moderate)
    │
    └── 网络操作 → NetworkPolicy
            ├── 出站禁用 → ❌ Deny
            ├── 目标在黑名单 → ❌ Deny
            ├── 白名单非空且目标在白名单 → ✅ Allow
            └── 无限制 → ✅ Allow
```

### 8.3 命令风险分级

| 级别 | 命令示例 | 默认策略 |
|------|---------|---------|
| **Safe** | `ls`, `cat`, `grep`, `go test`, `npm run build`, `make` | ✅ 所有角色允许 |
| **Moderate** | `mkdir`, `cp`, `mv`, `git commit`, `npm install` | ✅ 在信任区域内允许 |
| **Dangerous** | `rm`, `sudo`, `git push --force`, `curl`, `chmod` | ❌ 默认拒绝 |
| **Unknown** | 不在分类数据库中的命令 | ⚠️ 审计记录，视为 Moderate |

**链式命令处理**：对 `|`、`&&`、`;` 连接的命令取最高风险级。

### 8.4 默认策略矩阵

每个 Agent 创建时自动获得默认沙箱策略：

| 角色 | 默认信任区域 | Safe | Moderate | Dangerous | 出站网络 |
|------|-------------|------|----------|-----------|---------|
| CEO | workspace(全权) | ✅ | ✅ | ❌ (可覆盖) | ✅ |
| VP | workspace(全权) | ✅ | ✅ | ❌ | ✅ |
| Manager | workspace(全权) | ✅ | ✅ | ❌ | ❌ |
| IC | workspace(全权) | ✅ | ✅ | ❌ | ❌ |

### 8.5 数据结构

```go
// SandboxManager — 沙箱评估引擎
type SandboxManager struct {
    repo     *SandboxPolicyRepo    // 持久化
    eventBus *EventBus             // 审计事件
    cache    map[string]*cachedPolicy // 内存缓存
}

// TrustedZone — 信任区域
type SandboxZone struct {
    AgentID     string
    ZonePath    string         // 绝对路径
    Permissions int            // 位掩码 (Read=1, Write=2, Delete=4, Execute=8)
    Recursive   bool           // 是否包含子目录
}

// CommandPolicy — 命令执行策略
type CommandPolicy struct {
    AgentID         string
    AllowSafe       bool       // 是否允许 Safe 级别
    AllowModerate   bool       // 是否允许 Moderate 级别
    AllowDangerous  bool       // 是否允许 Dangerous 级别
    DeniedCommands  string     // 逗号分隔黑名单
    AllowedCommands string     // 逗号分隔白名单（优先于风险分级）
    AllowOutbound   bool       // 出站网络
    AllowedHosts    string     // 逗号分隔白名单
    DeniedHosts     string     // 逗号分隔黑名单
}

// 评估结果三态
SandboxAllow  // 自动批准
SandboxDeny   // 自动拒绝
SandboxAudit  // 允许但记录告警
```

### 8.6 安全保障

- **路径遍历防护**：使用 `filepath.Clean` + `filepath.Abs` 规范化路径，`../` 攻击无效
- **全量审计**：所有评估结果（Allow / Deny / Audit）均可通过 EventBus 记录
- **缓存失效**：修改策略时自动失效缓存，确保策略即时生效
- **默认拒绝**：无策略的 Agent 所有操作均被拒绝

### 8.7 生产环境集成

> ⚠️ **实现状态（2026-06-25 源码核实）**：本节描述的是**当前已生效**的集成路径。
> 注意：`SandboxManager.Evaluate()`（8.2-8.6 描述的评估流程）**已完整实现（`internal/engine/sandbox.go:162`）但尚未接入执行路径**——全项目零生产调用点（`grep -rn "\.Evaluate(" --include="*.go" internal/ | grep -vE "_test|sandbox.go:"` 无匹配）。当前仅 `InitAgentPolicy`(`engine.go:462`) 与 `ListTrustedZones`(`engine.go:533`) 被调用。因此：
> - **命令风险分级（8.3）、网络出站策略（8.5 NetworkPolicy）、8.6 的"默认拒绝/路径遍历防护"等自动评估保障，实际均未生效**——这些依赖 Evaluate 接入执行路径才会触发。
> - 当前生效的文件隔离仅靠下方 8.7.1（CWD+AcceptEdits）+ 8.7.2（TrustedZones→AddDirs）+ `computeDisabledBuiltins`(`engine.go:606`) 按 ResourceFile 权限整体禁 Bash/Edit/Write（粗粒度）。
> - Evaluate 接入由 [[TODO_20260625-prompt-driven-hardening]] 的 P0-1 / [DSN_23_sandbox_enforcement.md](DSN_23_sandbox_enforcement.md) 接续。

SandboxManager 通过以下路径与 Claude CLI Provider 集成，实现确定性的文件系统隔离：

#### 8.7.1 CWD + AcceptEdits

所有 Agent 的 Claude CLI 进程启动时，`CWD` 设为 Corp 工作空间路径，`PermissionMode` 固定为 `AcceptEdits`。AcceptEdits 模式下，Claude CLI **仅自动批准 CWD 及其子目录内的文件操作**，超出范围的操作会被拒绝。

> 不再使用 `BypassPermissions` 模式，即使是 `ToolMode=open` 的 Agent 也统一使用 `AcceptEdits`。

#### 8.7.2 TrustedZones → AddDirs

在 `CreateAgentRuntime()` 中，Engine 查询 `SandboxManager.ListTrustedZones()` 获取 Agent 的信任区域列表。所有不等于 CWD 的信任路径被注入为 `AddDirs`，扩展 Claude CLI 的可访问目录范围。

```
SandboxManager.ListTrustedZones(agentID)
    → ["/corp/workspace", "/home/agent/docs"]
    → AddDirs = ["/home/agent/docs"]  (CWD 已覆盖 /corp/workspace)
    → Claude CLI --add-dir /home/agent/docs
```

#### 8.7.3 不变量

| 保证 | 机制 | 状态 |
|------|------|------|
| Agent 无法访问 CWD 和 TrustedZones 以外的文件 | AcceptEdits + AddDirs | ✅ 已生效（8.7.1/8.7.2） |
| Agent 无法获得 BypassPermissions | 代码中已移除该选项 | ✅ 已生效 |
| 新增信任区域需通过 SandboxManager API | TrustedZones 持久化在 DB | ✅ 已生效 |
| 危险命令（rm/sudo/curl 等）被分级拦截 | Evaluate + ClassifyCommand | ❌ **未生效**（Evaluate 未接入，见上方实现状态） |
| 网络出站受主机白/黑名单约束 | evaluateNetwork | ❌ **未生效**（同上） |

### 8.8 Supervised 模式（人工审批）

> **设计理念**：在关键场景下，由人类用户实时审批 Agent 的工具调用请求，实现 Human-in-the-Loop 监督。
> **实现**：详见 [PLAN_27_supervised_permission.md](../plan/PLAN_27_supervised_permission.md)

#### 8.8.1 概述

Supervised 模式是一种 **per-Agent** 配置的权限模式。启用后，Agent 执行危险工具操作（如文件写入、Shell 命令等）时，Claude CLI 会触发 `can_use_tool` 协议请求，Corpit 将请求转发到 Web UI 由人类用户做出决策。

与 Zone-Based 沙箱的**自动**评估不同，Supervised 模式是**交互式**的：Agent 的工具调用会被阻塞，直到用户通过 Web UI 做出审批决策或超时。

#### 8.8.2 配置

在 Agent 配置中设置 `permission_mode`：

```yaml
agents:
  - name: "security-reviewer"
    permission_mode: "supervised"  # 启用人工审批
  - name: "code-writer"
    permission_mode: ""            # 默认：accept_edits（自动批准）
```

| 模式 | Claude CLI PermissionMode | 行为 |
|------|--------------------------|------|
| `""` / 未设置 | `accept_edits` | 自动批准 CWD 内操作，无人工干预 |
| `supervised` | `default` | CLI 对危险操作发送 `can_use_tool` 请求，需人工审批 |

#### 8.8.3 审批流程

```
Agent 调用工具 (e.g. Bash: rm -rf /tmp/data)
    │
    ▼
Claude CLI 判定为需审批操作
    │
    ▼
发送 can_use_tool 控制消息 → SDK CanUseTool 回调
    │
    ▼
ToolApprovalManager.RequestApproval()
    ├── 检查 SessionRules（已有的 always_allow / always_deny 规则）
    │       ├── 匹配 → 立即返回决策（不阻塞）
    │       └── 不匹配 → 继续
    ├── 创建 PendingApproval 记录
    ├── 通过 EventBus 发送 tool.approval_needed 事件 → SSE → Web UI
    └── 阻塞等待用户决策（channel，默认超时 5 分钟）
            │
            ▼
    用户在 Web UI 选择决策
    ├── allow       → 本次允许
    ├── deny        → 本次拒绝
    ├── always_allow → 允许 + 创建 SessionRule（同 Agent 同工具后续自动放行）
    └── always_deny  → 拒绝 + 创建 SessionRule（同 Agent 同工具后续自动拒绝）
            │
            ▼
    POST /api/v1/tool-approvals/:id → ToolApprovalManager.Resolve()
    → 通过 channel 传递结果 → SDK 返回 Allow/Deny → CLI 继续/终止操作
```

#### 8.8.4 SessionRule 机制

当用户选择 `always_allow` 或 `always_deny` 时，系统创建 SessionRule：

```go
type SessionRule struct {
    ID        string    // UUID
    AgentID   string    // 适用的 Agent
    ToolGlob  string    // 工具名 glob 模式 (e.g. "Bash", "Write*")
    Decision  string    // "always_allow" 或 "always_deny"
    CreatedAt time.Time
}
```

- **作用域**：规则按 AgentID 隔离，不同 Agent 的规则互不影响
- **匹配**：使用 `filepath.Match` 进行 glob 匹配（支持 `*`、`?` 等通配符）
- **生命周期**：仅在当前 Engine 运行期间有效（内存存储，重启清除）
- **优先级**：`always_deny` 优先于 `always_allow`（先检查 deny 规则）

#### 8.8.5 API 端点

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/v1/tool-approvals` | 列出所有待审批请求 |
| POST | `/api/v1/tool-approvals/:id` | 审批指定请求 |
| GET | `/api/v1/tool-approvals/rules` | 列出所有 SessionRule |
| DELETE | `/api/v1/tool-approvals/rules/:id` | 删除指定 SessionRule |

#### 8.8.6 SSE 事件

| 事件类型 | 触发时机 | 数据 |
|---------|---------|------|
| `tool.approval_needed` | 新增待审批请求 | `{id, agent_id, tool_name, sanitized_input, created_at}` |
| `tool.approval_resolved` | 审批完成 | `{id, decision}` |

**安全措施**：推送到前端的 `input` 字段会自动脱敏（redact），包含 `password`、`token`、`secret`、`key`、`credential` 等关键字的值被替换为 `[REDACTED]`。

#### 8.8.7 超时与容错

- **默认超时**：5 分钟（可配置）
- **超时行为**：视为 `deny`，记录日志
- **Engine 关闭**：所有等待中的请求立即以 `deny` 结束（通过 context cancellation）

#### 8.8.8 与 Zone-Based 沙箱的关系

Supervised 模式和 Zone-Based 沙箱是**互补**的两层防护：

| 维度 | Zone-Based 沙箱 (8.1-8.6) | Supervised 模式 (8.8) |
|------|--------------------------|----------------------|
| 评估方式 | 自动（规则引擎） | 交互式（人工审批） |
| 延迟 | 零延迟 | 阻塞等待人工决策 |
| 适用场景 | 日常开发任务 | 高安全要求、关键操作审查 |
| 配置粒度 | 全局 + 角色默认策略 | Per-Agent |
| 实施层 | Corpit SandboxManager | Claude CLI PermissionMode + CanUseTool |
| **实现状态（2026-06-25）** | ⚠️ **Evaluate 未接入执行路径**，仅 CLI allowed-dirs + DisabledBuiltinTools 生效 | ✅ 已接通（`claude.go:121` CanUseTool + `engine.go:518` RequestApproval） |

两者可以同时启用：Zone-Based 沙箱在 Corpit 层限制文件/命令/网络访问范围；Supervised 模式在 Claude CLI 层对危险操作要求人工确认。

> 注：当前 Zone-Based 沙箱的"自动评估"部分（命令分级/网络策略/默认拒绝）依赖 `Evaluate()` 接入执行路径才会生效，**截至 2026-06-25 此接入尚未完成**（见 8.7 实现状态说明）。文件路径隔离通过 8.7.1/8.7.2 的 CLI 机制已生效。

---

