# Corpit TODO — 2026-04-07 — Sandbox Permission（沙箱权限）

> **如何使用本模板**
> 1. 本文档由 PLAN 22 转化而来，遵循 TODO 模板格式。
> 2. 写之前先扫描源码（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 3. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: Sandbox 核心模型与数据结构]@{ priority: Very High }
    task_p0_2[P0-2: Sandbox 评估引擎]@{ priority: Very High }
    task_p1_1[P1-1: 存储层 SandboxPolicyRepo]@{ priority: High }
    task_p1_2[P1-2: 与 PermissionManager 集成]@{ priority: High }
    task_p1_3[P1-3: Engine 集成 bootAgent 与生命周期]@{ priority: High }
    task_p2_1[P2-1: 单元测试覆盖]@{ priority: Medium }
    task_p2_2[P2-2: 更新 DESIGN.md]@{ priority: Medium }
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

Agent 沙箱权限系统（Sandbox Permission System）的设计需求来源于 2026-04-07 的用户需求——Agent 工作目录/命令权限管理。目标是设计并实现 Zone-Based 沙箱权限系统，在安全与效率之间取得平衡。

**设计哲学**：

| 系统 | 模式 | 问题 |
|------|------|------|
| Claude Code | 每步确认 | 效率低，用户疲劳 |
| OpenClaw | 完全自治 | 不可控，存在安全风险 |
| GitHub Copilot | Session-level auto approve | 较好的中间点但缺乏精细控制 |
| **Corpit (本设计)** | **Zone-Based Auto Approve** | 在划定的"信任区域"内免打扰，越界拦截 |

**核心原则**：
1. **Zone Trust（区域信任）**：每个 Agent 拥有一组 "Trusted Zones"（目录路径列表），在这些目录内的文件操作自动批准
2. **Command Classification（命令分级）**：将可执行命令分为 Safe / Moderate / Dangerous 三级
3. **Auto-Approve Rules（自动批准规则）**：Safe 命令 + 信任区域 = 自动批准，无需确认
4. **Escalation（升级机制）**：危险命令或越界操作通过审计日志记录，可配置为阻断或告警
5. **Audit Everything（全量审计）**：无论是否批准，所有操作都记录到审计日志

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/ cmd/ -name "*.go" | xargs grep -l "sandbox\|Sandbox\|SandboxPolicy" | grep -v vendor

# 2. 确认现有权限管理器结构
find internal/ cmd/ -name "permission*.go" | head -10

# 3. 确认代码量（是真实实现还是 stub）
wc -l internal/engine/*.go

# 4. 确认 stub 标记
grep -rn "stub\|TODO\|todo\|unimplemented\|FIXME\|HACK" internal/engine/*.go | head -20

# 5. 确认测试覆盖
grep -rn "func Test\|t\.Run(" internal/engine/*_test.go | wc -l

# 6. 确认数据库迁移/建表
find internal/ -name "*.go" | xargs grep -l "CREATE TABLE" | head -10
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 沙箱权限系统的核心基础，缺少将导致整个权限模型无法运行。

### [x] P0-1: Sandbox 核心模型与数据结构

- **实际现状**（源码核实）：
  - 文件：`internal/engine/sandbox.go`（不存在，需新建）
  - 相关文件：`internal/engine/permission.go`（现有权限管理器）
- **影响**：没有核心模型，所有沙箱评估、命令分级、区域信任机制都无法实现。Agent 将无法区分安全操作与危险操作。
- **目标**：
  1. 定义 `SandboxPolicy` 结构体（AgentID, TrustedZones, CommandPolicy, NetworkPolicy）
  2. 定义 `TrustedZone` 结构体（Path, Permissions, Recursive, Description）
  3. 定义 `ZonePermission` 位掩码常量（ZoneRead, ZoneWrite, ZoneDelete, ZoneExecute）
  4. 定义 `CommandRisk` 枚举（RiskSafe, RiskModerate, RiskDangerous）
  5. 定义 `CommandPolicy` 结构体（AllowSafe/AllowModerate/AllowDangerous, Denied/AllowedCommands）
  6. 定义 `NetworkPolicy` 结构体（AllowOutbound, Allowed/DeniedHosts）
  7. 定义 `SandboxDecision` 和 `SandboxResult` 评估结果类型
- **数据结构设计**：

```go
// SandboxPolicy 定义 Agent 的沙箱策略
type SandboxPolicy struct {
    AgentID       string
    TrustedZones  []TrustedZone
    CommandPolicy CommandPolicy
    NetworkPolicy NetworkPolicy
}

// TrustedZone 表示一个信任目录区域
type TrustedZone struct {
    Path        string
    Permissions ZonePermission
    Recursive   bool
    Description string
}

// ZonePermission 区域内允许的操作位掩码
type ZonePermission uint8

const (
    ZoneRead    ZonePermission = 1 << iota
    ZoneWrite
    ZoneDelete
    ZoneExecute

    ZoneReadWrite = ZoneRead | ZoneWrite
    ZoneAll       = ZoneRead | ZoneWrite | ZoneDelete | ZoneExecute
)

// CommandRisk 命令风险等级
type CommandRisk int

const (
    RiskSafe     CommandRisk = iota
    RiskModerate
    RiskDangerous
)

// CommandPolicy 命令执行策略
type CommandPolicy struct {
    AllowSafe      bool
    AllowModerate  bool
    AllowDangerous bool
    DeniedCommands  []string
    AllowedCommands []string
}

// NetworkPolicy 网络策略
type NetworkPolicy struct {
    AllowOutbound bool
    AllowedHosts  []string
    DeniedHosts   []string
}

// SandboxDecision 沙箱评估结论
type SandboxDecision int

const (
    SandboxAllow SandboxDecision = iota
    SandboxDeny
    SandboxAudit
)

// SandboxResult 沙箱评估结果
type SandboxResult struct {
    Decision SandboxDecision
    Reason   string
    Zone     string
    Risk     CommandRisk
}
```

- **默认信任区域**：Agent 创建时自动获得：
  - `{workspace}/` — Agent 自己的工作区（ZoneAll）
  - `{workspace}/output/` — 输出目录（ZoneAll）
  - `{workspace}/memory/` — 记忆目录（ZoneReadWrite）

- **角色级默认命令策略**：

| 角色 | Safe | Moderate | Dangerous | 特殊权限 |
|------|------|----------|-----------|----------|
| CEO | 允许 | 允许 | 审计告警 | 全部信任区域 |
| VP | 允许 | 允许 | 拒绝 | 部门目录 |
| Manager | 允许 | 允许 | 拒绝 | 团队目录 |
| IC | 允许 | 允许（限信任区域） | 拒绝 | 仅自身工作区 |

- **验收标准**：
  - `sandbox.go` 文件存在且所有类型定义编译通过（`go build ./internal/engine/...`）
  - 位掩码运算正确（`ZoneReadWrite == ZoneRead | ZoneWrite`）
  - 角色默认策略工厂函数 `DefaultPolicyForRole(role Role) *SandboxPolicy` 可用

---

### [x] P0-2: Sandbox 评估引擎

- **实际现状**（源码核实）：
  - 文件：`internal/engine/sandbox.go`（不存在，随 P0-1 一起新建）
  - 依赖：P0-1 中定义的所有数据结构
- **影响**：没有评估引擎，SandboxPolicy 只是死数据，无法对操作做出 Allow/Deny/Audit 决策。
- **目标**：
  1. 实现 `SandboxManager` 结构体及初始化
  2. 实现 `Evaluate(agentID, operation)` 主评估方法
  3. 实现 `CommandClassifier`（命令风险分级器）
  4. 实现 `IsInTrustedZone()` 路径匹配方法
  5. 实现审计日志记录

- **SandboxManager 结构**：

```go
type SandboxManager struct {
    policies    map[string]*SandboxPolicy // agentID -> policy (缓存)
    policyRepo  SandboxPolicyStore        // 持久化接口
    classifier  *CommandClassifier        // 命令风险分类器
    permMgr     *PermissionManager        // 现有权限管理器
    eventBus    *EventBus                 // 事件总线
    logger      *slog.Logger
}
```

- **评估流程**：

```
Agent 请求操作 (文件/命令/网络)
    |
    v
SandboxManager.Evaluate(agentID, operation)
    |
    +-- 1. 提取操作类型 (file_read/file_write/command/network)
    +-- 2. 获取 Agent 的 SandboxPolicy
    |       +-- 缓存命中 -> 使用缓存
    |       +-- 缓存未命中 -> 从 DB 加载 + 合并角色默认值
    +-- 3. 路径操作 -> 匹配 TrustedZones
    |       +-- 匹配到 -> 检查 ZonePermission
    |       +-- 未匹配 -> 检查 CommandPolicy + PermissionManager
    +-- 4. 命令操作 -> CommandClassifier 分级
    |       +-- Safe + 信任区域内 -> Allow
    |       +-- Moderate + 信任区域内 -> Allow
    |       +-- Dangerous -> Deny (除非显式 AllowDangerous 或白名单)
    |       +-- 黑名单命令 -> Always Deny
    +-- 5. 网络操作 -> NetworkPolicy 检查
    |
    +-- Allow   -> 记录审计日志，执行
    +-- Audit   -> 记录告警级别审计日志，执行
    +-- Deny    -> 记录审计日志，拒绝
```

- **命令分类器内置映射**：

```go
var builtinRiskMap = map[string]CommandRisk{
    // Safe: 只读/无副作用
    "ls": RiskSafe, "cat": RiskSafe, "grep": RiskSafe, "find": RiskSafe,
    "head": RiskSafe, "tail": RiskSafe, "wc": RiskSafe, "echo": RiskSafe,
    "pwd": RiskSafe, "which": RiskSafe, "env": RiskSafe,
    "go build": RiskSafe, "go test": RiskSafe, "go vet": RiskSafe,
    "npm test": RiskSafe, "npm run lint": RiskSafe,

    // Moderate: 有写入副作用但可控
    "mkdir": RiskModerate, "cp": RiskModerate, "mv": RiskModerate, "touch": RiskModerate,
    "git add": RiskModerate, "git commit": RiskModerate, "git checkout": RiskModerate,
    "npm install": RiskModerate, "go mod tidy": RiskModerate,

    // Dangerous: 不可逆或安全敏感
    "rm": RiskDangerous, "rm -rf": RiskDangerous, "chmod": RiskDangerous,
    "chown": RiskDangerous, "sudo": RiskDangerous,
    "git push": RiskDangerous, "git push --force": RiskDangerous,
    "git reset --hard": RiskDangerous,
    "curl | sh": RiskDangerous, "wget | sh": RiskDangerous,
}
```

- **路径匹配逻辑**：

```go
// IsInTrustedZone 检查路径是否在信任区域内
func (sm *SandboxManager) IsInTrustedZone(agentID, targetPath string, requiredPerm ZonePermission) (bool, string)

// 匹配规则:
// 1. 将 targetPath 解析为绝对路径 (filepath.Clean + filepath.Abs)
// 2. 遍历 TrustedZones
// 3. 如果 Recursive: 检查是否是 zone.Path 的子路径 (strings.HasPrefix)
// 4. 如果 !Recursive: 检查是否在 zone.Path 同级目录
// 5. 检查 ZonePermission 是否包含 requiredPerm
```

- **验收标准**：
  - `SandboxManager.Evaluate()` 对 Safe 命令 + 信任区域路径返回 `SandboxAllow`
  - `SandboxManager.Evaluate()` 对 Dangerous 命令返回 `SandboxDeny`（默认策略下）
  - `SandboxManager.Evaluate()` 对越界路径返回 `SandboxDeny`
  - 黑名单命令无论风险等级都返回 `SandboxDeny`
  - 审计日志对所有三种决策都有记录
  - `go build ./internal/engine/...` 编译通过

---

## P1 — 核心差异化卖点缺口

> P1 = 持久化存储和系统集成，缺少将导致沙箱策略无法持久化、无法与现有系统协同工作。

### [x] P1-1: 存储层 SandboxPolicyRepo

- **实际现状**（源码核实）：
  - 文件：`internal/storage/repository/sandbox_repo.go`（不存在，需新建）
  - 参考现有：`internal/storage/repository/` 下的其他 repo 文件
- **影响**：没有持久化层，Agent 重启后沙箱策略丢失，无法记住用户自定义的信任区域覆盖。
- **目标**：
  1. 创建 `sandbox_policies` 表（TrustedZone 持久化）
  2. 创建 `command_policies` 表（CommandPolicy + NetworkPolicy 持久化）
  3. 实现 `SandboxPolicyRepo` CRUD 操作
  4. 添加数据库迁移

- **数据库表设计**：

```sql
CREATE TABLE IF NOT EXISTS sandbox_policies (
    id          TEXT PRIMARY KEY,
    agent_id    TEXT NOT NULL,
    zone_path   TEXT NOT NULL,
    permissions INTEGER NOT NULL DEFAULT 3,  -- ZonePermission 位掩码
    recursive   INTEGER NOT NULL DEFAULT 1,
    description TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(agent_id, zone_path)
);

CREATE TABLE IF NOT EXISTS command_policies (
    id              TEXT PRIMARY KEY,
    agent_id        TEXT NOT NULL UNIQUE,
    allow_safe      INTEGER NOT NULL DEFAULT 1,
    allow_moderate  INTEGER NOT NULL DEFAULT 1,
    allow_dangerous INTEGER NOT NULL DEFAULT 0,
    denied_commands TEXT DEFAULT '',
    allowed_commands TEXT DEFAULT '',
    allow_outbound  INTEGER NOT NULL DEFAULT 0,
    allowed_hosts   TEXT DEFAULT '',
    denied_hosts    TEXT DEFAULT '',
    created_at      DATETIME DEFAULT CURRENT_TIMESTAMP
);
```

- **验收标准**：
  - `SandboxPolicyRepo` 实现 `SandboxPolicyStore` 接口
  - CRUD 操作正常（Create/Read/Update/Delete）
  - 数据库迁移可重复执行不报错（`IF NOT EXISTS`）
  - `go test ./internal/storage/repository/... -run Sandbox` 通过

---

### [x] P1-2: 与 PermissionManager 集成

- **实际现状**（源码核实）：
  - 文件：`internal/engine/permission.go`（现有文件，需修改）
  - 关键：现有 `PermissionManager.Check()` 方法
- **影响**：不集成则 PermissionManager 和 SandboxManager 各自为政，无法形成统一的权限评估链路。
- **目标**：
  1. 在 `PermissionManager` 中新增 `SandboxManager` 字段
  2. 新增 `CheckWithSandbox()` 方法，当 resource == ResourceFile 时额外执行沙箱区域检查
  3. 保持 `Check()` 向后兼容

- **验收标准**：
  - `CheckWithSandbox()` 对信任区域内文件读取返回 Allow
  - `CheckWithSandbox()` 对越界文件写入返回 Deny
  - 原有 `Check()` 行为不受影响
  - `go build ./internal/engine/...` 编译通过

---

### [x] P1-3: Engine 集成 bootAgent 与生命周期

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine.go`（现有文件，需修改）
  - 关键：现有 `bootAgent()` 方法
- **影响**：不在 bootAgent 时初始化 SandboxPolicy，Agent 启动后将没有沙箱保护。
- **目标**：
  1. 在 `Engine` 结构体中注入 `SandboxManager`
  2. `bootAgent()` 时加载/创建 SandboxPolicy：检查 DB 是否已有 -> 无则基于角色创建默认策略 -> 缓存到 SandboxManager
  3. 将信任区域传递给 Provider（通过 `QueryOptions.AllowedTools`）
  4. 与 Provider 集成方式：`WorkingDir` -> Agent workspace 根目录，`AllowedTools` -> 基于 CommandPolicy 过滤，`PermissionMode` -> 保持 `DontAsk`（由 Corpit 沙箱接管）

- **验收标准**：
  - `bootAgent()` 成功创建默认 SandboxPolicy 并写入 DB
  - Agent 重启后能从 DB 加载已有策略（不重复创建）
  - `SandboxManager` 在 Engine 生命周期内正确初始化和清理
  - `go build ./internal/engine/...` 编译通过

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板，影响日常开发体验和系统可维护性。

### [x] P2-1: 单元测试覆盖

- **实际现状**（源码核实）：
  - 文件：`internal/engine/sandbox_test.go`（不存在，需新建）
  - 参考：`internal/engine/*_test.go` 现有测试模式
- **缺失**：无单元测试覆盖，沙箱权限系统属于安全关键路径，缺少测试将无法保证正确性。
- **目标**：
  1. 路径匹配测试：信任区域内/外、递归/非递归、ZonePermission 位掩码匹配
  2. 命令分级测试：Safe/Moderate/Dangerous 分级准确性、黑白名单优先级
  3. 综合评估测试：完整 Evaluate() 流程，覆盖 Allow/Deny/Audit 三种决策
  4. 角色默认值测试：CEO/VP/Manager/IC 各角色的默认策略正确性
  5. 缓存测试：策略缓存命中/未命中的行为
- **验收标准**：
  - `go test ./internal/engine/... -run Sandbox -v` 全部通过
  - 测试覆盖沙箱评估所有分支（Allow/Deny/Audit）
  - 至少 15 个测试用例

---

### [x] P2-2: 更新 DESIGN.md

- **实际现状**（源码核实）：
  - 文件：`docs/DESIGN.md`（现有文件，需更新）
- **缺失**：缺少沙箱权限系统的设计文档，新开发者无法理解权限模型。
- **目标**：
  1. 新增"沙箱权限系统"章节
  2. 更新"权限系统"章节，说明 PermissionManager 与 SandboxManager 的关系
  3. 包含 Zone-Based Auto Approve 设计理念说明
  4. 包含 YAML 配置接口说明

- **YAML 配置接口设计**（用于 `corp.yaml` 或 DB）：

```yaml
sandbox:
  defaults:
    trust_own_workspace: true
    ic_command_policy:
      allow_safe: true
      allow_moderate: true
      allow_dangerous: false

  overrides:
    - agent: "Charlie Li"
      trusted_zones:
        - path: "/shared/design-system"
          permissions: read_write
          description: "设计系统共享目录"
      command_policy:
        allowed_commands: ["npm run build"]
      network_policy:
        allow_outbound: true
        allowed_hosts: ["api.figma.com"]
```

- **验收标准**：
  - DESIGN.md 包含完整的沙箱权限章节
  - 包含数据模型图和评估流程图
  - YAML 配置示例完整且可参考

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度。

### [ ] P3-1: 沙箱策略热更新与运行时管理

- **实际现状**（源码核实）：不存在。当前设计中策略仅在 bootAgent 时加载。
- **目标**：
  1. 支持运行时修改 Agent 的 SandboxPolicy（无需重启 Agent）
  2. 提供 CLI/API 接口查看和修改策略
  3. 策略变更事件通知（通过 EventBus 广播）
  4. 审计日志查询接口

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 核心模型可用** | P0-1, P0-2 | `go build ./internal/engine/...` 通过，SandboxManager.Evaluate() 可执行 |
| **M1: 系统集成完成** | P1-1, P1-2, P1-3 | Agent 启动时自动加载沙箱策略，PermissionManager 与 SandboxManager 协同工作 |
| **M2: 质量保障** | P2-1, P2-2 | 单元测试全覆盖，DESIGN.md 文档完整 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/engine/sandbox.go` | Sandbox 核心模型与评估引擎（新建） | 需新建 |
| `internal/engine/sandbox_test.go` | 沙箱单元测试（新建） | 需新建 |
| `internal/engine/permission.go` | 现有权限管理器（需修改） | 现有 |
| `internal/engine/engine.go` | Engine 主文件，bootAgent 集成点（需修改） | 现有 |
| `internal/storage/repository/sandbox_repo.go` | 沙箱策略存储层（新建） | 需新建 |
| `docs/DESIGN.md` | 设计文档（需更新） | 现有 |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 FIXED (YYYY-MM-DD) |
| 存在代码，但质量/完整性不达标 | 有实现但不完整 |
| 未实现 | 完全未实现 |
| 完整实现 | 完整实现，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- 验收标准必须**可测量**（测试名、命令输出、编译结果），不写"功能正常"
