# Corpit TODO — 2026-04-10 — Deterministic Enforcement（确定性执行）

> **如何使用本模板**
> 1. 本文档基于审计发现，将 Corpit 关键安全约束从 Prompt 软约束提升到代码硬逻辑。
> 2. 写之前已扫描源码（见下方"源码核实清单"），确认条目状态非凭印象填写。
> 3. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
    task_p0_2[P0-2: SandboxManager 接入生产路径 — 转由 TODO_20260625 P0-1 接续]@{ priority: Very High }
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: MCP 工具角色权限检查]@{ priority: Very High }
    task_p1_1[P1-1: ResourceFile 权限激活]@{ priority: High }
    task_p1_2[P1-2: QuerySync 动态 opts 支持]@{ priority: High }
    task_p2_1[P2-1: 关键行为 Guard Code]@{ priority: Medium }
    task_p2_2[P2-2: Runtime.Permissions 空壳清理]@{ priority: Medium }
```

**列定义**：

| 列 | 对应状态 | 何时移入 |
|----|---------|---------|
| 待办 | `[ ]` | 创建 TODO 条目时 |
| 进行中 | `[~]` | Agent 开始实现时 |
| 待验证 | `[v]` | 实现完成，等待验证验收标准 |
| 阻塞 | `[!]` | 发现阻塞且无法自行解决时 |
| 已完成 | `[x]` | 验收标准全部通过时 |

---

## 背景

审计发现 Corpit 大量关键安全约束依赖 Prompt 软约束，而非代码硬逻辑。Agent 可以忽略 Prompt 指令，导致权限越界、文件沙箱逃逸、行为失控。本 TODO 将所有关键约束从 Prompt 层提升到代码层。

**审计发现汇总**：

| 问题 | 严重度 | 当前状态 |
|------|--------|---------|
| MCP 工具无角色权限检查 | P0 | IC 可执行管理操作（transition_phase, remove_member 等） |
| SandboxManager 已实现但未接入 | P0 | Evaluate() 只在测试中调用，生产路径未接入 |
| ResourceFile 权限是死代码 | P1 | 权限矩阵定义完整但无工具调用 WithPermission |
| QuerySync 忽略动态 opts | P1 | ClaudeProvider 固化 init-time opts，无法 per-query 调整 |
| 关键行为无 guard code | P2 | 邀请、创建房间等行为完全依赖 Prompt |
| Runtime.Permissions 空壳 | P2 | 字段存在但从未被读取判断 |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/ -name "*.go" | xargs grep -l "PermissionManager\|WithPermission" | head -20

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/mcp/*.go internal/engine/permission.go internal/agent/runtime.go

# 3. 确认 stub / TODO 标记
grep -rn "TODO\|FIXME\|HACK\|stub\|unimplemented" internal/mcp/*.go internal/engine/permission.go | head -20

# 4. 确认测试覆盖
grep -rn "func Test" internal/mcp/*_test.go internal/engine/*_test.go | wc -l

# 5. 确认 SandboxManager 调用点
grep -rn "Evaluate\|SandboxManager" internal/ --include="*.go" | grep -v "_test.go" | head -20

# 6. 确认 Permissions 字段引用
grep -rn "Permissions\|WithPermissions" internal/agent/runtime.go internal/engine/engine.go
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时安全问题、权限越界、Agent 可执行超出角色的操作，或核心安全机制未接入。

### [x] P0-1: MCP 工具角色权限检查 — 在 MCP bridge 层注入 RBAC ✅ FIXED (2026-06-25)

- **实际现状**（源码核实）：
  - `engine/task_tools.go` 已使用 `WithPermission()` 包裹 4 个工具（create_subtask:29, assign_task:57, update_task_status:83, create_artifact:168）
  - `internal/mcp/tool_permissions.go`（60 行）定义 `toolPermissionMap`（18 工具）与 `checkToolPermission()`(:46)
  - MCP Server `handleToolsCall`(`server.go:228`) 与 `bridgeHandler`(`server.go:490`) 真实调用 `checkToolPermission(ctx, s.engine.PermissionManager, session.AgentID, toolName)` — bridge 层统一拦截已接通
  - 调用点均有 `s.engine != nil && s.engine.PermissionManager != nil` 守卫（`server.go:227,489`）
- **影响**：IC 角色可直接执行 transition_phase、remove_member 等管理操作，破坏组织结构和安全边界
- **根因**：MCP 工具注册时未统一注入权限检查，仅在 engine 层部分工具使用了 WithPermission
- **目标**：
  1. 在 `handleToolsCall()` 的 bridge 层注入统一权限检查，而非在每个工具 handler 中单独加
  2. 新增 `toolPermissionMap`：`map[string]struct{Resource, Action}` 静态映射表
  3. 在 `bridgeHandler()` 中查表 → 调用 `PermissionManager.Check()` → 拒绝则返回 error
  4. 无需修改任何现有工具 handler
- **验收标准**：
  - IC 角色调用 `corpit_transition_phase` / `corpit_remove_member` / `corpit_create_room` 时返回权限拒绝错误
  - CEO/VP 角色可正常调用上述工具
  - 所有角色均可调用 `corpit_send_message` / `corpit_get_messages` 等基础工具
  - `go test ./internal/mcp/...` 全部通过

- **权限映射表**：

  | 工具 | Resource | Action | 说明 |
  |------|----------|--------|------|
  | `corpit_create_room` | room | create | IC 默认无此权限 |
  | `corpit_send_message` | room | update | 所有角色允许 |
  | `corpit_get_messages` | room | read | 所有角色允许 |
  | `corpit_invite_agent` | room | update | IC 默认无此权限 |
  | `corpit_leave_room` | room | read | 所有角色允许 |
  | `corpit_remove_member` | agent | delete | 仅 CEO/VP 允许 |
  | `corpit_list_members` | room | read | 所有角色允许 |
  | `corpit_direct_message` | room | update | 所有角色允许 |
  | `corpit_transition_phase` | room | update | 仅 CEO/VP/Manager |
  | `corpit_list_rooms` | room | read | 所有角色允许 |
  | `corpit_create_task` | task | create | 所有角色允许 |
  | `corpit_create_subtask` | task | create | 所有角色允许 |
  | `corpit_update_task_status` | task | update | 所有角色允许 |
  | `corpit_assign_task` | task | assign | 仅 CEO/VP/Manager |
  | `corpit_list_my_tasks` | task | read | 所有角色允许 |
  | `corpit_store_memory` | memory | create | 所有角色允许 |
  | `corpit_search_memory` | memory | read | 所有角色允许 |
  | `corpit_recall_memory` | memory | read | 所有角色允许 |
  | `corpit_whoami` | — | — | 不检查（身份信息） |
  | `corpit_list_colleagues` | agent | read | 所有角色允许 |
  | `corpit_get_agent_status` | agent | read | 所有角色允许 |

- **文件变更**：
  - `internal/mcp/server.go`：Server 新增 `permMgr` 字段；`NewServer()` 接收 `*engine.PermissionManager`
  - `internal/mcp/tool_permissions.go` (新文件)：定义 `toolPermissionMap` 和 `checkToolPermission()` 函数
  - `internal/mcp/server.go` 的 `bridgeHandler()`：在 rate limit 之后、tool call 之前插入权限检查
  - 调用 `NewServer(eng)` 的地方需要适配新签名

---

### [ ] P0-2: SandboxManager 接入生产路径

> ⚠️ 未完成 — 由 [[TODO_20260625-prompt-driven-hardening]] 的 **P0-1** 接续。

- **实际现状**（源码核实 2026-06-25）：
  - `engine/engine.go:462` 调用 `SandboxManager.InitAgentPolicy()`、`engine.go:533` 调用 `ListTrustedZones()` — 仅这两处被调用
  - `Evaluate()`(`sandbox.go:162`) 在全项目 **零生产调用点**（核实命令 `grep -rn "\.Evaluate(" --include="*.go" internal/ | grep -vE "_test|sandbox.go:"` 无匹配）
  - 当前退化为 CLI 折中：`engine.go:533` 把 TrustedZones 转 Claude CLI `allowed-dirs`；`computeDisabledBuiltins` 按 ResourceFile 权限整体禁 Bash/Edit/Write（粗粒度）
  - `ToolMode` 仍为 `open`，未按本条目标切到 `restricted`
- **影响**：Agent 可读写任意路径文件、执行任意命令，文件沙箱形同虚设
- **根因**：SandboxManager 设计完整但从未接入实际工具执行链；Claude CLI 内置工具绕过 MCP 层
- **目标**：
  1. 在 `engine.go CreateAgentRuntime()` 中将 `ToolMode: "open"` 替换为 `"restricted"`（默认），确保 Claude CLI 层执行 allowlist 限制
  2. 在 `provider.QueryOptions` 和 `claude.go` 中支持传递 disallowed patterns 给 Claude CLI
  3. 确保 CWD 限制 + PermissionMode 非 BypassPermissions
- **验收标准**：
  - Agent 的 CWD 设为 corp workspace（已实现，验证不退化）
  - PermissionMode 为 `restricted` 而非 `open`
  - `--disallowed-write` 参数正确传递给 Claude CLI
  - `go test ./internal/engine/... ./internal/provider/...` 全部通过
- **文件变更**：
  - `internal/provider/provider.go`：QueryOptions 新增 `DisallowedWritePatterns []string`
  - `internal/provider/claude.go`：在 `NewClaudeProvider()` 中将 `DisallowedWritePatterns` 转换为 Claude CLI `--disallowed-write` 参数
  - `internal/engine/engine.go`：`CreateAgentRuntime()` 中查询 SandboxManager zones → 生成 disallowed 模式，ToolMode 改为 `"restricted"`

---

## P1 — 核心差异化功能缺口

> P1 = 安全机制已定义但未激活，或核心 provider 能力不完整，导致安全约束无法兑现。

### [x] P1-1: ResourceFile 权限激活 ✅ FIXED (2026-06-25)

- **实际现状**（源码核实）：
  - `internal/engine/engine.go:606` `computeDisabledBuiltins()` 完整实现：按 `PermissionManager.Check(agentID, ResourceFile, action)` 结果将 Write/Edit/Bash/Read 映射进 `DisabledBuiltinTools`
  - 调用点 `engine.go:498`（`computeDisabledBuiltins(agentRec.ID, agentCfg.DisabledBuiltinTools)` → `:509` 写入 runtime）
  - 粒度说明：仅做到「整体禁用某内置工具」（如 IC 无 Execute 权限则禁 Bash），非按路径细粒度拦截（细粒度仍属 P0-2 范畴）
- **影响**：IC 角色理论上可执行 Bash 命令、修改任意文件，与权限设计意图矛盾
- **根因**：Claude CLI 内置工具不经过 MCP，无法直接使用 WithPermission 拦截
- **目标**：
  1. 将 ResourceFile 权限转化为 `DisabledBuiltinTools` — 在 `CreateAgentRuntime()` 中根据 PermissionManager.Check 结果填充禁用列表
  2. 权限缺失 → 禁用对应内置工具的映射：

     | 权限缺失 | 禁用的内置工具 |
     |----------|--------------|
     | File.Create (无) 且 File.Update (无) | Write, Edit |
     | File.Execute (无) | Bash |
     | File.Read (无) | Read |

- **验收标准**：
  - IC 角色 Agent 的 `DisabledBuiltinTools` 包含 Bash（无 Execute 权限）
  - Manager 角色可使用所有内置工具
  - `go test ./internal/engine/...` 中有新增测试覆盖 `computeDisabledBuiltins()`
- **文件变更**：
  - `internal/engine/engine.go`：`CreateAgentRuntime()` 中新增 `computeDisabledBuiltins()` 调用

---

### [x] P1-2: QuerySync 动态 opts 支持 ✅ FIXED (2026-06-25)

- **实际现状**（源码核实）：
  - `internal/provider/claude.go:154` `mergeSafeOpts(dst, opts)` 实现：仅合并 `SystemPrompt`(:158) 与 `MaxTurns`(:161)，安全敏感字段（AllowedTools/CWD/PermissionMode）明确排除（注释 :150-153）
  - `QuerySync`(:179 → :184-185) 与 `QueryStream`(:221 → :222-223) 均执行 `queryOpts := *p.opts; mergeSafeOpts(&queryOpts, opts)` — 已 merge 传入 opts，不再忽略
  - 注：`QueryOptions` 无 `Temperature` 字段，故 Temperature 合并项未实现（不影响主目标）
- **影响**：不同 phase/场景无法使用定制化的 prompt 参数，所有 query 被迫使用同一套配置
- **目标**：
  1. 在 shallow copy 后 merge 传入的 opts 到 query opts
  2. 只合并安全字段（SystemPrompt, MaxTurns, Temperature），不允许通过 per-query 放宽安全约束
  ```go
  queryOpts := *p.opts
  if opts != nil {
      if opts.SystemPrompt != "" { queryOpts.SystemPrompt = opts.SystemPrompt }
      if opts.MaxTurns > 0 { queryOpts.MaxTurns = opts.MaxTurns }
      if opts.Temperature > 0 { queryOpts.Temperature = opts.Temperature }
      // 注意：AllowedTools / WorkingDir / PermissionMode 不允许被动态覆盖（安全考虑）
  }
  ```
- **验收标准**：
  - 调用 `QuerySync(ctx, prompt, &QueryOptions{SystemPrompt: "custom"})` 时使用 custom prompt
  - 调用 `QuerySync(ctx, prompt, nil)` 时使用默认 opts，不 panic
  - AllowedTools / WorkingDir / PermissionMode 不允许被 per-query opts 覆盖
  - `go test ./internal/provider/...` 全部通过
- **文件变更**：
  - `internal/provider/claude.go`：`QuerySync()` 和 `QueryStream()` 中添加 opts merge 逻辑

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（行为无 guard、空壳字段未清理），影响安全可靠性和代码可维护性。

### [x] P2-1: 关键行为 Guard Code ✅ FIXED (2026-06-25)

- **实际现状**（源码核实）：
  - 权限映射 guard：由 P0-1 的 `toolPermissionMap` 覆盖（create_room→room:create、transition_phase→room:update、remove_member→agent:delete、invite→room:update）
  - **同部门邀请检查已落地**：`internal/mcp/tools_chat.go:183-189`，IC 角色邀请跨部门 agent 返回 `error: "IC-level agents can only invite agents from the same department"`
  - 限流（invite/create_room 滥用）未做 — 属增量需求，已转由 [[TODO_20260625-prompt-driven-hardening]] 的 **P1-2** 接续
- **目标**：
  1. 通过 Fix 1 的权限映射实现主要 guard：
     - `corpit_create_room` 需要 `room:create` 权限 → IC 角色默认无
     - `corpit_invite_agent` 需要 `room:update` 权限 → 结合 membership 检查
     - `corpit_transition_phase` 需要 `room:update` 权限 → IC 默认无
     - `corpit_remove_member` 需要 `agent:delete` 权限 → 仅 CEO 有
  2. 为 `corpit_invite_agent` 增加部门检查 — IC 只能邀请同部门 agent
- **验收标准**：
  - IC 调用 `corpit_invite_agent` 邀请其他部门 agent 时返回权限拒绝
  - IC 调用 `corpit_create_room` 返回权限拒绝
  - `go test ./internal/mcp/...` 覆盖上述场景
- **文件变更**：
  - 已在 P0-1 中通过权限映射覆盖主要行为
  - `internal/mcp/tools_chat.go`：`corpit_invite_agent` handler 中增加同部门检查

---

### [x] P2-2: Runtime.Permissions 空壳清理 ✅ FIXED (2026-06-25)

- **实际现状**（源码核实 2026-06-25）：
  - ✅ `internal/agent/runtime.go` 的 `Permissions` 字段与 `WithPermissions()` 方法 **已删除**（`grep -n "Permissions\|WithPermissions" internal/agent/runtime.go` 零匹配）
  - ✅ `engine.go bootAgent()` 中 `WithPermissions()` 调用已移除
  - ✅ `internal/mcp/session.go` 的 `Session.Permissions []string` 死字段已删除（2026-06-25 收尾清理）
  - ✅ 验收 grep `grep -rn "WithPermissions\|Permissions \[\]string" internal/` 返回零匹配；`go build ./...` 通过
  - 注：`internal/storage/repository/agent_repo.go` 中的 `a.Permissions` 是 DB Agent 表的独立列，与已删的 runtime/session 空壳字段不同，不在本条范围内
- **缺失**：字段和 setter 应移除，避免新代码误以为权限检查已实现
- **目标**：
  1. 删除 `Runtime.Permissions` 字段和 `WithPermissions()` 方法
  2. 清理 `bootAgent()` 中的 `WithPermissions()` 调用
- **验收标准**：
  - `grep -rn "WithPermissions\|Permissions \[\]string" internal/` 无结果
  - `go build ./...` 编译通过
  - `go test ./...` 全部通过
- **文件变更**：
  - `internal/agent/runtime.go`：删除 `Permissions` 字段和 `WithPermissions()` 方法
  - `internal/engine/engine.go`：删除 `bootAgent()` 中的 `WithPermissions()` 调用

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 核心权限防线** | P0-1, P0-2 | MCP 工具全部经过 RBAC 检查；SandboxManager 接入生产路径；`go test ./internal/mcp/... ./internal/engine/... ./internal/provider/...` 通过 |
| **M1: 权限矩阵生效** | P1-1, P1-2 | ResourceFile 权限映射到 DisabledBuiltinTools；QuerySync 支持动态 opts；`go test ./internal/engine/... ./internal/provider/...` 通过 |
| **M2: 完整性与清理** | P2-1, P2-2 | 关键行为有代码 guard；空壳 Permissions 字段移除；`go test ./...` 全部通过；Design 文档更新 |

---

## 实施顺序

```
P0-1 (MCP 权限) ──→ P2-1 (Guard code, 依赖 P0-1)
      ↓
P1-1 (ResourceFile 激活, 依赖 PermMgr 在 MCP 层)
      ↓
P0-2 (Sandbox 接入)
      ↓
P1-2 (QuerySync opts)
      ↓
P2-2 (Permissions 清理)
      ↓
编译测试验证
      ↓
Design 文档更新
```

---

## 不变量 (Invariants) — 修复后保证

修复完成后，以下约束将由代码硬逻辑保证，不依赖 Prompt：

1. **IC agent 无法创建房间** — `room:create` 权限检查在 MCP bridge 层拦截
2. **IC agent 无法踢人** — `agent:delete` 权限检查拦截
3. **IC agent 无法切换房间阶段** — `room:update` 权限检查拦截
4. **IC agent 无法分配任务** — `task:assign` 权限检查拦截
5. **Memory 永远隔离** — owner_id 硬编码（已有）
6. **房间成员检查永远执行** — requireMembership（已有）
7. **文件写入受信任区域限制** — DisallowedWritePatterns 传递给 Claude CLI
8. **IC agent 无法执行 bash** — PermissionManager → DisabledBuiltinTools 映射
9. **Runtime.Permissions 不再存在** — 移除空壳代码消除误导

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/mcp/server.go` | MCP Server 定义及 bridge handler | ✅ bridge 层已注入权限检查（:228,:490） |
| `internal/mcp/tool_permissions.go` | 工具权限映射表 | ✅ 已创建（60 行，toolPermissionMap 18 工具） |
| `internal/mcp/tools_chat.go` | Chat 相关 MCP 工具（10 个） | ✅ invite 已加同部门检查（:183-189） |
| `internal/mcp/tools_task.go` | Task 相关 MCP 工具（5 个） | ✅ 经 bridge 层权限检查覆盖 |
| `internal/mcp/tools_memory.go` | Memory 相关 MCP 工具（3 个） | ✅ 经 bridge 层权限检查覆盖 |
| `internal/engine/permission.go` | PermissionManager 及 ResourceFile 权限矩阵 | ✅ Check deny-first，已被 MCP/engine 接通 |
| `internal/engine/engine.go` | Engine 核心（SandboxManager 初始化、bootAgent） | ⚠️ SandboxManager 未接入生产路径（P0-2） |
| `internal/engine/task_tools.go` | Task 工具 WithPermission 包裹 | ✅ 4 个工具已有权限检查 |
| `internal/provider/claude.go` | ClaudeProvider 实现 | ✅ QuerySync/QueryStream 已 mergeSafeOpts（:154,:184,:222） |
| `internal/provider/provider.go` | Provider 接口和 QueryOptions | ⚠️ 仍缺 DisallowedWritePatterns（P0-2 范畴） |
| `internal/agent/runtime.go` | Agent Runtime 定义 | ✅ Permissions 空壳字段已删除 |
| `internal/mcp/session.go` | MCP Session 定义 | ✅ Session.Permissions 死字段已删除（P2-2） |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 ✅ FIXED (YYYY-MM-DD) |
| ⚠️ | 存在代码，但质量/完整性不达标 |
| ❌ | 完全未实现 / 纯 stub |
| ✅ | 完整实现，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- stub 标记（`// TODO`、`// FIXME`、`// HACK`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出、`go test` 结果），不写"功能正常"
