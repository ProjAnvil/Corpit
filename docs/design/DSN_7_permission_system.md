## 7. 权限系统设计

### 7.1 权限模型

采用 **RBAC (Role-Based) + ABAC (Attribute-Based) 混合模型**：

```go
type PermissionSet struct {
    AgentID     string
    Role        OrgLevel          // 基于角色的基础权限
    Policies    []PermissionPolicy // 额外策略
}

type PermissionPolicy struct {
    ID          string
    Resource    ResourceType       // 资源类型
    Action      ActionType         // 操作类型
    Effect      Effect             // allow / deny
    Conditions  map[string]any     // 条件约束
}

type ResourceType string

const (
    ResTools      ResourceType = "tools"       // CLI 工具 (Bash, Read, Write...)
    ResFiles      ResourceType = "files"       // 文件系统访问
    ResRooms      ResourceType = "rooms"       // 聊天室
    ResTasks      ResourceType = "tasks"       // 任务操作
    ResAgents     ResourceType = "agents"      // 管理其他 Agent
    ResMemory     ResourceType = "memory"      // 记忆范围
    ResNetwork    ResourceType = "network"     // 网络访问
)

type ActionType string

const (
    ActionRead    ActionType = "read"
    ActionWrite   ActionType = "write"
    ActionExecute ActionType = "execute"
    ActionCreate  ActionType = "create"
    ActionDelete  ActionType = "delete"
    ActionManage  ActionType = "manage"        // 管理级权限
)

type Effect string

const (
    EffectAllow Effect = "allow"
    EffectDeny  Effect = "deny"
)
```

### 7.2 默认角色权限矩阵

| 资源 \ 角色 | CEO | VP | Manager | IC |
|-------------|-----|----|---------|----|
| **Tools: Bash** | ✅ | ✅ | ✅ | ⚠️ 受限 |
| **Tools: Read/Write** | ✅ | ✅ | ✅ | ✅ 仅自己workspace |
| **Tools: Network** | ✅ | ✅ | ⚠️ 受限 | ❌ |
| **Files: 全局** | ✅ | ✅ 本部门 | ⚠️ 本部门 | ❌ |
| **Files: 自己workspace** | ✅ | ✅ | ✅ | ✅ |
| **Rooms: 创建** | ✅ | ✅ | ✅ | ❌ (需审批) |
| **Rooms: 跨部门邀请** | ✅ | ✅ | ❌ | ❌ |
| **Tasks: 分配** | ✅ 全公司 | ✅ 本部门 | ✅ 下属 | ❌ |
| **Tasks: 创建子任务** | ✅ | ✅ | ✅ | ✅ |
| **Agents: 管理** | ✅ | ✅ 本部门 | ✅ 下属 | ❌ |
| **Memory: 读取他人** | ✅ | ⚠️ 下属 | ⚠️ 下属 | ❌ |
| **Memory: Corp级写入** | ✅ | ❌ | ❌ | ❌ |

### 7.3 权限校验流程

```
Agent 请求执行操作
    │
    ▼
Permission Manager
    │
    ├── 1. 查找 Agent 的 Role 默认权限
    ├── 2. 叠加自定义 Policy (Allow/Deny)
    ├── 3. 评估 Conditions (如: 仅限本部门文件)
    ├── 4. Deny 优先原则
    │
    ├── ✅ Allow → 执行操作
    ├── ❌ Deny  → 返回权限不足
    └── ⚠️ 需审批 → 发送审批请求给上级
```

### 7.4 配置示例

```yaml
# 在 corp.yaml 中配置
permissions:
  # 全局默认策略
  defaults:
    ic_bash_allowed: false      # IC 默认不能用 Bash
    cross_dept_rooms: false     # 默认不能跨部门建群

  # 角色覆盖
  roles:
    CEO:
      tools: ["*"]              # 所有工具
      files: ["*"]              # 所有文件
    VP:
      tools: ["Bash", "Read", "Write", "WebSearch"]
      files: ["${dept}/**", "shared/**"]
    IC:
      tools: ["Read", "Write"]
      files: ["${workspace}/**"]

  # Agent 个性化覆盖（覆盖角色默认）
  overrides:
    - agent: "Charlie Li"
      grant:
        tools: ["Bash"]         # 特批给某个 IC Bash 权限
      deny:
        network: true           # 但禁止网络访问
```

### 7.5 MCP 工具层确定性权限执行

> 本节描述的是 **代码级硬约束**，不依赖 Prompt。

权限系统通过两个独立层级实施确定性执行：

#### 7.5.1 MCP Bridge 层拦截

所有 MCP 工具调用在到达业务逻辑前，统一经过 `checkToolPermission()` 检查。该函数根据静态的 `toolPermissionMap` 将工具名映射为 `{ResourceType, ActionType}` 对，再调用 `PermissionManager.Check()` 执行 RBAC 决策。

拦截点覆盖两条路径：
- **bridgeHandler()** — Agent 内部通过 provider bridge 调用 MCP 工具
- **handleToolsCall()** — 外部通过 HTTP/SSE 调用 MCP 工具

被拦截的工具调用会：
1. 返回 `permission_denied` 错误
2. 通过 EventBus 发布 `EventPermissionDenied` 审计事件
3. 写入结构化日志

免检工具（无权限约束）：`corpit_whoami`、`corpit_list_colleagues`、`corpit_get_agent_status`

#### 7.5.2 ResourceFile → DisabledBuiltinTools 映射

Claude CLI 内置工具（Read、Write、Edit、Bash）绕过 MCP 层，无法在 Corpit 代码中拦截。

解决方案：在 `CreateAgentRuntime()` 中，`computeDisabledBuiltins()` 根据 `PermissionManager.Check(ResourceFile, Action*)` 的结果，自动计算禁用的内置工具列表，通过 Claude CLI 的 `AllowedTools` 机制声明式地移除权限：

| ResourceFile 权限 | 禁用的内置工具 |
|-------------------|---------------|
| `file:create` 被拒绝 | `Write` |
| `file:update` 被拒绝 | `Edit` |
| `file:execute` 被拒绝 | `Bash` |
| `file:read` 被拒绝 | `Read` |

该映射与显式配置的 `DisabledBuiltinTools`（Web UI 设定）取并集。

#### 7.5.3 IC 邀请限制

IC 级别 Agent 调用 `corpit_invite_agent` 时，除了标准的房间成员检查外，还需通过部门同源检查——IC 只能邀请同部门的 Agent。此限制由代码强制执行。

---

