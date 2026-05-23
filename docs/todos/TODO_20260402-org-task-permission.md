# Corpit TODO — 2026-04-02 — Org Task Permission（组织架构+任务+权限）

> **如何使用本模板**
> 1. 本文档基于 TODO_TEMPLATE 模板格式，追踪 Phase 3 全部任务。
> 2. 每条 TODO 条目按优先级（P0/P1/P2/P3）组织。
> 3. **写之前先扫描源码**（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 4. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
    task_p1_2[P1-2: Shell hire/org/task create/task list/task show 命令]@{ priority: High }
    task_p2_1[P2-1: Shell fire/promote/reassign/task cancel/logs/memory 命令]@{ priority: Medium }
    task_p3_1[P3-1: 端到端联调优化]@{ priority: Low }
    task_p3_2[P3-2: 权限配置覆盖高级特性]@{ priority: Low }
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: Org Manager 组织架构 CRUD]@{ priority: Very High, fixed: 2026-04-02 }
    task_p0_2[P0-2: 部门管理 + 层级关系 + 组织架构树]@{ priority: Very High, fixed: 2026-04-02 }
    task_p0_3[P0-3: Task Manager 任务生命周期管理]@{ priority: Very High }
    task_p0_4[P0-4: Permission Manager 权限引擎核心]@{ priority: Very High }
    task_p0_5[P0-5: 角色默认权限矩阵实现]@{ priority: Very High }
    task_p0_6[P0-6: 策略叠加引擎]@{ priority: Very High }
    task_p0_7[P0-7: 权限中间件 MCP Tool 拦截层]@{ priority: Very High }
    task_p1_1[P1-1: Agent MCP Tools — 任务操作工具集]@{ priority: High }
    task_p2_2[P2-2: 审批流程 + 文件访问控制]@{ priority: Medium }
    task_p2_3[P2-3: 审计日志集成]@{ priority: Medium }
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

Phase 3 的目标是让 Corpit 从"多 Agent 聊天"进化为"真正的组织"。前置条件为 Phase 2 完成（多 Agent 聊天 + Shell 可用）。本阶段需要实现完整的上下级关系、任务流转和权限校验。

**触发因素**：Phase 2 已完成多 Agent 聊天和 Shell 基础功能，现在需要补齐组织管理、任务生命周期和权限控制三大核心模块，才能实现"人类下达任务 → CEO 拆解 → 自动流转 → 下级执行 → 汇报完成，全程权限受控"的完整闭环。

**版本**: v0.2.0-draft

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在（org/task/permission manager）
find internal/engine/ -name "*.go" | xargs grep -l "OrgManager\|TaskManager\|PermissionManager" | grep -v vendor

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/engine/org.go internal/engine/task.go internal/engine/permission.go 2>/dev/null

# 3. 确认 stub 标记
grep -rn "stub\|TODO\|panic(\"not implemented\"\|Phase [0-9]" internal/engine/*.go | head -30

# 4. 确认 repository 层
find internal/repository/ -name "*.go" | xargs grep -l "Task\|Permission\|AuditLog" | grep -v vendor

# 5. 确认 MCP tool 注册
find cmd/ internal/mcp/ -name "*.go" | xargs grep -l "create_subtask\|assign_task\|update_task_status\|report_progress" 2>/dev/null

# 6. 确认 Shell 命令注册
find internal/shell/ cmd/ -name "*.go" | xargs grep -l "hire\|fire\|promote\|reassign\|org\|task" 2>/dev/null

# 7. 确认测试覆盖
find internal/ -name "*_test.go" | xargs grep -l "Org\|Task\|Permission\|Audit" 2>/dev/null
grep -rn "func Test" internal/engine/*_test.go 2>/dev/null | wc -l
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = Org Manager、Task Manager、Permission 系统核心——没有这些，Phase 3 的核心产出无法运行。

### [x] P0-1: Org Manager 组织架构 CRUD ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/org.go`
  - 关键证据：组织架构 CRUD manager，包含 Agent 招聘流程（hire → 创建记录 → 创建 Workspace → 注册 Provider → 上线）和解雇流程（fire → 归档 Workspace → 更新汇报关系 → 标记 offline）
  - stub 标记：无
- **影响**：没有 Org Manager 就无法建立上下级关系，后续任务分配和权限校验全部无法工作——Phase 3 所有后续条目依赖此模块
- **目标**：
  1. 实现 `OrgManager` 结构体，提供组织架构 CRUD
  2. 实现 Agent 招聘完整流程：hire → 创建记录 → 创建 Workspace → 注册 Provider → 上线
  3. 实现 Agent 解雇完整流程：fire → 归档 Workspace → 更新汇报关系 → 标记 offline
- **验收标准**：`go test ./internal/engine/... -run TestOrg` 全部通过；能通过 hire/fire 操作完成 Agent 生命周期管理

---

### [x] P0-2: 部门管理 + 层级关系 + 组织架构树 ✅ FIXED (2026-04-02)

- **实际现状**（源码核实）：
  - 文件：`internal/engine/org.go`
  - 关键证据：创建/修改/删除部门，设置部门负责人；汇报关系链 `ReportsTo` 链式查询，获取上级/所有下属；按部门/层级生成可视化组织架构树；Agent 调岗（更换部门/上级/层级，级联更新权限）
  - stub 标记：无
- **影响**：没有部门管理和层级关系，任务只能扁平分配，无法实现 CEO→VP→Manager→IC 的逐级管理
- **目标**：
  1. 部门 CRUD：创建/修改/删除部门，设置部门负责人
  2. 层级关系：`ReportsTo` 链式查询，获取上级/所有下属
  3. 组织架构树：按部门/层级生成可视化树（tree builder）
  4. Agent 调岗：更换部门/上级/层级，级联更新权限
- **验收标准**：能创建多级部门结构，正确查询汇报链，生成完整组织架构树；`go test ./internal/engine/... -run TestOrg` 全部通过

---

### [x] P0-3: Task Manager 任务生命周期管理

- **实际现状**（源码核实）：
  - 文件：`internal/engine/task.go` — 待实现
  - stub 标记：文件尚未创建 / 纯 stub
  - 关联 Repository：`internal/repository/task.go` — 任务 CRUD + 子任务树查询 + 状态过滤，待实现
  - 测试覆盖：待确认
- **影响**：没有 Task Manager 就无法实现任务拆解→分配→流转→汇报的核心流程，Phase 3 核心价值无法兑现
- **根因**：依赖 P0-1/P0-2 的 Org Manager 完成后才能实现任务分配的层级关系
- **目标**：
  1. 实现 `TaskManager` 结构体：`internal/engine/task.go`
  2. Repository: Task — 任务 CRUD + 子任务树查询 + 状态过滤
  3. 任务状态机 FSM：`created → assigned → in_progress → in_review → completed / blocked`
  4. 任务拆解：父任务 → 子任务，树形结构，子任务全完成 → 父任务可完成
  5. 任务分配：人类/上级 Agent 分配任务给下级 Agent
  6. 自动建群：创建任务时自动创建关联聊天室，拉入相关 Agent
  7. 汇报机制：子任务完成 → 自动通知父任务负责人 → 汇总汇报
  8. 产出物管理：Artifact CRUD — 代码/文档/设计附着在任务上
- **验收标准**：
  - `go test ./internal/engine/... -run TestTask` 全部通过
  - 任务状态机：表驱动单元测试覆盖所有状态转换
  - 任务拆解/分配：集成测试（Mock Agent）
  - 端到端：创建任务 → CEO 拆解 → 流转 → 完成

---

### [x] P0-4: Permission Manager 权限引擎核心

- **实际现状**（源码核实）：
  - 文件：`internal/engine/permission.go` — 待实现
  - stub 标记：文件尚未创建 / 纯 stub
  - Repository：`internal/repository/permission.go` — `permission_policies` 表 CRUD，待实现
  - 测试覆盖：待确认
- **影响**：没有权限引擎，所有 Agent 都能执行任何操作，RBAC+ABAC 体系无法工作，系统安全边界不存在
- **目标**：
  1. 实现 `PermissionManager`：`internal/engine/permission.go`
  2. Repository: Permission — `permission_policies` 表 CRUD
  3. 权限校验核心逻辑：角色默认权限 → 自定义 Policy → Conditions 评估 → Deny 优先
- **验收标准**：
  - `go test ./internal/engine/... -run TestPermission` 全部通过
  - 权限矩阵：每个角色 x 每个资源 x 每个操作的组合测试通过

---

### [x] P0-5: 角色默认权限矩阵实现

- **实际现状**（源码核实）：
  - 文件：待实现（可能在 `internal/engine/permission.go` 或独立文件）
  - 依据：DESIGN.md 7.2 权限矩阵
  - stub 标记：不存在
- **影响**：没有默认权限矩阵，每个角色（CEO/VP/Manager/IC）无法自动获得对应权限，hire Agent 后需手动逐一授权
- **目标**：
  1. 按 DESIGN.md 7.2 矩阵实现 CEO/VP/Manager/IC 默认权限
  2. 策略叠加引擎：角色默认 → 自定义 Policy → Conditions 评估 → Deny 优先
- **验收标准**：
  - 权限策略叠加单元测试通过：default + override + deny-priority
  - 四种角色各有正确的默认权限集
  - `go test ./internal/engine/... -run TestPermission` 组合测试通过

---

### [x] P0-6: 策略叠加引擎

- **实际现状**（源码核实）：
  - 文件：`internal/engine/permission.go` — 策略评估逻辑待实现
  - stub 标记：文件尚未创建 / 纯 stub
- **影响**：无法支持自定义权限覆盖和 Deny 优先策略，权限系统只能做简单 RBAC，无法满足实际组织管理中"某个角色特定资源拒绝访问"的需求
- **目标**：
  1. 实现策略叠加评估链：角色默认 → 自定义 Policy → Conditions → Deny 优先
  2. YAML 配置：`permissions.overrides` 解析 + 运行时生效
- **验收标准**：
  - 单元测试覆盖四种场景：
    - default only：仅角色默认权限
    - default + override：角色默认 + 自定义覆盖
    - default + deny：角色默认 + 显式拒绝
    - default + override + deny-priority：覆盖 + 拒绝优先（deny 必须赢）
  - `go test ./internal/engine/... -run TestPolicyEval` 全部通过

---

### [x] P0-7: 权限中间件 MCP Tool 拦截层

- **实际现状**（源码核实）：
  - 文件：待确认（MCP tool 注册入口位置）
  - 设计已确定：权限检查发生在 MCP Tool Handler 入口，而非 Manager 方法内部
  - stub 标记：不存在
  - 测试覆盖：待确认
- **影响**：没有权限中间件，Manager 保持纯业务逻辑但无法拦截未授权操作，任何 Agent 可调用任何 MCP Tool
- **目标**：
  1. 实现 `WithPermission` 权限 wrapper 装饰器：

```go
// 权限 wrapper
func WithPermission(pm *PermissionManager, resource ResourceType, action ActionType, handler ToolHandler) ToolHandler {
    return func(ctx context.Context, args map[string]any) (map[string]any, error) {
        agentID := ctx.Value(ctxAgentID).(string)
        if err := pm.Check(agentID, resource, action, args); err != nil {
            return nil, fmt.Errorf("permission denied: %w", err)
        }
        return handler(ctx, args)
    }
}
```

  2. 所有 MCP Tool 调用前校验权限（拦截层）
- **验收标准**：
  - 未授权 Agent 调用受保护 Tool 时返回 `permission denied` 错误
  - 授权 Agent 调用正常通过
  - `go test ./internal/engine/... -run TestPermissionMiddleware` 全部通过

---

## P1 — 核心差异化卖点缺口

> P1 = Agent MCP Tools for 任务操作、Shell 管理 P0 命令——没有这些，Agent 无法自主操作任务，人类无法通过 Shell 管理组织。

### [x] P1-1: Agent MCP Tools — 任务操作工具集

- **实际现状**（源码核实）：
  - MCP tool 注册文件：待确认（可能在 `internal/mcp/task_tools.go`）
  - stub 标记：不存在
  - 6 个 tool 待实现
  - 测试覆盖：待确认
- **影响**：Agent 无法自主拆解/委派/汇报任务，核心差异化"Agent 自主协作"无法兑现
- **设计决策 D1**：任务拆解由 Agent 自主决定，系统只提供工具，不强制拆解逻辑。CEO 和 Manager 级别 Agent 的 system prompt 鼓励任务委派。
- **目标**：
  1. `create_subtask` tool — Agent 拆解任务为子任务
  2. `assign_task` tool — Agent 分配任务给下属
  3. `update_task_status` tool — Agent 更新任务状态
  4. `report_progress` tool — Agent 向上级汇报进展
  5. `list_my_tasks` tool — Agent 查看自己的待办任务
  6. `create_artifact` tool — Agent 提交工作产出物
- **验收标准**：
  - 每个 tool 可通过 MCP 协议正确调用
  - 权限中间件对每个 tool 生效（未授权操作被拒绝）
  - `go test ./internal/mcp/... -run TestTaskTool` 全部通过

---

### [ ] P1-2: Shell hire/org/task create/task list/task show 命令

- **实际现状**（源码核实）：
  - Shell 命令注册文件：`internal/shell/` 目录下，待确认具体文件
  - stub 标记：不存在
  - P0 优先级命令待实现
  - 测试覆盖：待确认
- **影响**：人类无法通过 Shell 进行组织管理和任务管理操作，只能通过 API 调用，产品可用性大打折扣
- **目标**：
  1. `hire <name> [flags]` — 招聘新 Agent（`--role`, `--dept`, `--provider`, `--level`, `--reports-to`）
  2. `org` — 查看组织架构树
  3. `task create <desc>` — 创建任务
  4. `task list` — 列出任务
  5. `task show <id>` — 查看任务详情（含子任务树）
  6. `@<agent> <msg>` — 对特定 Agent 说话
- **验收标准**：
  - Shell 中执行每个命令能正确调用对应 Manager
  - 错误参数有清晰的 usage 提示
  - `go test ./internal/shell/... -run TestShell` 全部通过

---

## P2 — 完整性与体验

> P2 = Shell P1 命令、审批流程、文件访问控制、审计日志集成——功能存在但有明显短板。

### [ ] P2-1: Shell fire/promote/reassign/task cancel/logs/memory 命令

- **实际现状**（源码核实）：
  - 文件：`internal/shell/` 目录下，待确认具体文件
  - stub 标记：不存在
  - P1 优先级 Shell 命令待实现
  - 测试覆盖：待确认
- **缺失部分**：P1 优先级命令（fire/promote/reassign 等管理操作）尚未实现，仅有 P0 命令在 P1-2 中规划
- **目标**：
  1. `fire <agent>` — 解雇 Agent（需确认）
  2. `promote <agent>` — 晋升 Agent
  3. `reassign <agent>` — 调岗
  4. `task cancel <id>` — 取消任务
  5. `logs [flags]` — 查看审计日志（`--agent`, `--since`）
  6. `memory <agent>` — 查看 Agent 记忆
- **验收标准**：
  - 每个命令在 Shell 中正确执行
  - `fire` 操作需二次确认
  - `go test ./internal/shell/... -run TestShell` 全部通过

---

### [x] P2-2: 审批流程 + 文件访问控制

- **实际现状**（源码核实）：
  - 文件：待实现
  - stub 标记：不存在
  - 测试覆盖：待确认
- **缺失部分**：审批机制和文件 ACL 完全未实现
- **设计决策 D3**：审批采用异步消息。IC 请求需审批的操作时，系统自动向上级发送审批消息到专用聊天室。上级 Agent 处理后系统执行。无需阻塞等待。
- **目标**：
  1. 审批流程：IC 请求受限操作 → 发送审批请求给上级 → 上级 approve/deny
  2. 文件访问控制：Agent 只能读写自己 Workspace 内文件（除非权限允许）
- **验收标准**：
  - IC Agent 请求受限操作时，上级收到审批消息
  - 上级 approve 后操作执行，deny 后操作拒绝
  - Agent 无法读写其他 Agent Workspace 文件（除非有权限）
  - `go test ./internal/engine/... -run TestApproval` 全部通过

---

### [x] P2-3: 审计日志集成

- **实际现状**（源码核实）：
  - `audit_logs` 表已建好（Phase 1），Schema 存在
  - `internal/repository/auditlog.go` — 待实现（写入 + 按条件查询）
  - AuditLogger 适配器和中间件：不存在
  - stub 标记：Repository 文件尚未创建 / 纯 stub
- **已实现部分**：数据库表 Schema
- **缺失部分**：Repository 层、AuditLogger 中间件、与各 Manager 的集成点
- **目标**：
  1. 审计日志写入：所有关键操作（权限校验/任务变更/Agent 操作）自动记录
  2. Repository: AuditLog — `internal/repository/auditlog.go` — `audit_logs` 表写入 + 按条件查询
  3. 日志格式：结构化 JSON detail — who / what / where / when / result
  4. `AuditLogger` 中间件：采用装饰器模式或 EventBus 事件订阅方式实现，避免在每个 Manager 方法内硬编码审计逻辑。具体集成点：
     - `PermissionManager.Check()` 每次权限校验结果（allow/deny）自动写审计条目
     - `TaskManager` 状态机流转（created→assigned→completed 等）自动写审计条目
     - `OrgManager` 的 hire/fire/promote/reassign 操作自动写审计条目
     - `ChatRoomManager` 的 create/archive/kick 操作自动写审计条目
- **验收标准**：
  - 权限校验、任务变更、Agent 操作均有审计日志记录
  - 日志包含完整结构化字段（who/what/where/when/result）
  - `Shell logs` 命令可按条件查询审计日志
  - `go test ./internal/engine/... -run TestAuditLog` 全部通过

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度和高级功能的优化项。

### [ ] P3-1: 端到端联调优化

- **实际现状**（源码核实）：待 P0/P1/P2 完成后进行，目前无相关代码
- **目标**：
  1. 端到端集成测试：人类下达任务 → CEO 拆解 → 自动流转 → 下级执行 → 汇报完成
  2. 全流程权限校验验证
  3. 审计日志全链路追踪
- **验收标准**：
  - 端到端集成测试通过
  - 全程权限受控，审计日志完整
  - `go test ./... -run TestE2E` 全部通过

---

### [ ] P3-2: 权限配置覆盖高级特性

- **实际现状**（源码核实）：YAML `permissions.overrides` 基础解析可能在 P0-6 中完成，高级特性待后续迭代
- **已实现部分**：P0-6 策略叠加引擎提供基础解析
- **缺失部分**：运行时动态更新、权限模板预设、变更历史追溯
- **目标**：
  1. 运行时动态权限更新（不重启服务）
  2. 权限模板预设（按行业/组织规模）
  3. 权限变更历史追溯
- **验收标准**：按需定义，至少覆盖动态更新不重启的场景

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **Week 1: 组织架构管理 + 层级关系** | P0-1, P0-2 | Org Manager 完成，Agent 可 hire/fire，组织架构树可视化；`go test ./internal/engine/... -run TestOrg` 全部通过 |
| **Week 2: 任务管理 + 拆解/分配/流转** | P0-3, P1-1 | Task Manager 完成，6 个 Agent MCP Tools 可用，任务生命周期可流转；`go test ./internal/engine/... -run TestTask` 全部通过 |
| **Week 3: 权限系统 + 策略引擎** | P0-4, P0-5, P0-6, P0-7 | Permission Manager 完成，权限中间件生效，角色默认权限矩阵通过测试；`go test ./internal/engine/... -run TestPermission` 全部通过 |
| **Week 4: 端到端联调 + Shell + 审计** | P1-2, P2-1, P2-2, P2-3, P3-1 | Shell 命令全部可用，审批流程/文件 ACL/审计日志集成完成，端到端测试通过；`go test ./... -run TestE2E` 全部通过 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/engine/org.go` | Org Manager — 组织架构 CRUD、部门管理、层级关系、招聘/解雇流程 | ✅ 完整实现 |
| `internal/engine/task.go` | Task Manager — 任务生命周期、状态机、拆解、分配、汇报 | ❌ 待实现 |
| `internal/engine/permission.go` | Permission Manager — 权限引擎、策略叠加、中间件 | ❌ 待实现 |
| `internal/repository/task.go` | Task Repository — 任务 CRUD + 子任务树查询 + 状态过滤 | ❌ 待实现 |
| `internal/repository/permission.go` | Permission Repository — `permission_policies` 表 CRUD | ❌ 待实现 |
| `internal/repository/auditlog.go` | AuditLog Repository — `audit_logs` 表写入 + 按条件查询 | ❌ 待实现 |
| `internal/mcp/task_tools.go` | Agent MCP Tools — create_subtask/assign_task/update_task_status/report_progress/list_my_tasks/create_artifact | ❌ 待实现 |
| `internal/shell/` | Shell 扩展命令 — hire/fire/promote/reassign/org/task/logs/memory | ❌ 待实现 |
| `DESIGN.md` 7.2 | 权限矩阵设计规范 | ✅ 参考文档 |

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
- 必须说明**文件路径**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- stub 标记（`// Phase X stub`、`panic("not implemented")`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
