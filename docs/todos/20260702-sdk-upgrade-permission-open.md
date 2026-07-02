# Corpit TODO — 2026-07-02 — SDK 升级 v0.2.110 + 沙箱边界驱动权限模型

> **如何使用本 TODO**：按"源码核实清单"确认实际状态后再填写条目；状态标记规则见末尾"状态约定"。
> **设计依据**：[DSN_26_sandbox_boundary_permission.md](../design/DSN_26_sandbox_boundary_permission.md)（Lead 审计通过 2026-07-03）

## Kanban 看板

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0[P0: SDK 升级 v0.2.110]@{ priority: Very High }
    task_spike1[Spike-1: 验证 bypass下hook触发+deny]@{ priority: Very High }
    task_spike2[Spike-2: 验证 hook Timeout 可调5min30s]@{ priority: Very High }
    task_i1[I1: config 三档常量+alias]@{ priority: High }
    task_i2[I2: absolute_blacklist+单测]@{ priority: High }
    task_i3[I3: SessionRule.BoundaryKey+matchBoundaryRule]@{ priority: High }
    task_i4[I4: SandboxEnforcer 状态机改造]@{ priority: Very High }
    task_i5[I5: claude.go 映射+hook Timeout]@{ priority: High }
    task_i6[I6: engine.go bootAgent 接线]@{ priority: High }
    task_i7[I7: API handler boundary 扩展]@{ priority: Medium }
    task_i8[I8: 前端 档位选择器+TrustedZone可视化+i18n]@{ priority: Medium }
    task_i9[I9: 端到端集成测试]@{ priority: High }
    task_qa[QA: 三档行为矩阵验证+回归]@{ priority: High }
```

> Kanban 状态（2026-07-03 更新）：task_p0 / task_spike1 / task_spike2 / task_i1..i9 → **done**；task_qa → **todo**。详细 checklist 见下方"实施阶段"。

## 背景

### 现状（已核实）
- SDK 已升级 v0.2.110（remote，去 replace），`BypassPermissions` 可用；⚠️ `DontAsk` 语义反转
- 沙箱基础设施全部已存在：`SandboxEnforcer.EvaluateTool`（跨所有模式挂载）、`SandboxManager.AddTrustedZone`（运行时持久化）、`ToolApprovalManager`（含 SessionRule）、boot 时 TrustedZones→AddDirs

### 目标（DSN_26）
权限判定维度从「工具类型」转向「是否在已授权边界内」：沙箱内自由、越界必问且记忆。三档 `restricted`/`open`/`supervised`。

## 进度

### P0 — SDK 升级 ✅ 完成
- [x] 去 replace、v0.2.110、`go build ./...` 退出码 0、provider 79 / config 53 passed（engine 2 failed 为 pre-existing 与本任务无关）

### Spike 阶段 ✅ 完成（2026-07-03，R1/R2 高风险解除）
- [x] **Spike-1 H1 HOLDS**：`bypassPermissions` 下 PreToolUse hook 被调用且 deny 生效（证据 `ResultMessage.PermissionDenials≥1` + 模型收到拒绝原因回灌）。**open 档主方案成立，不切 §7.4 备选。** 代码 `internal/provider/spike_bypass_hook_test.go`
- [x] **Spike-2 H2 HOLDS**：CLI 尊重声明 `Timeout`，6s sleep 完整跑完未被杀；SDK 透传无截断，5min30s 原理可达。证据 `spike_dsn26_evidence.jsonl`
- **测试经验**：判断 hook 生效的权威信号是 `ResultMessage.PermissionDenials≥1` 或 assistant 文本回灌；**禁用 `ToolUseBlock` 存在性**判定（那是模型意图，永远出现）。

### 实施阶段（按 DSN §15 依赖顺序）
- [x] **I1** `internal/config/config.go`：新增 `PermissionModeOpen`/`PermissionModeRestricted` 常量 + `ResolvePermissionMode()` 做 `default`/`""`→`restricted` alias + deprecation 日志（无依赖） — 2026-07-03 完成，62 config 测全绿
- [x] **I2** 新增 `internal/engine/absolute_blacklist.go` + `_test.go`：绝对禁区命令/路径黑名单纯函数判定器（DSN §5.3）。无依赖 — 2026-07-03 完成，45 测全绿（token-aware 避免 rm -rf /tmp/x 误判）
- [x] **I3** `internal/engine/tool_approval.go`：`SessionRule` 加 `BoundaryKey` 可选字段（空值退化老行为）+ 新增 `matchBoundaryRule` + `addSessionRule` 支持 key。无依赖 — 2026-07-03 完成，10 新测 + 32 回归测全绿
- [x] **I4** `internal/engine/sandbox_enforcer.go` **核心**：`EvaluateTool` 改造为状态机（步骤0绝对禁区→步骤1 sm.Evaluate→步骤2分类分支）+ 新增 `handleAsk`/`writeMemory`；构造函数加 `approvalMgr`/`agentName`/`permissionTier` 参数。依赖 I2、I3 — 2026-07-03 完成，含 §3.2 决策矩阵 + 绝对禁区三档一致 + L2/L3 双写原子
- [x] **I5** `internal/provider/claude.go`：三档→SDK PermissionMode 映射（:74-77）；hook CLI 侧 Timeout 调到 5min30s（:161）。依赖 Spike-2 ✅ — 2026-07-03 完成，4 新测 + 91 provider 回归全绿
- [x] **I6** `internal/engine/engine.go` `bootAgent`：把 `permissionTier`/`approvalMgr`/`agentName` 传给 `NewSandboxEnforcer`（:559-561）。依赖 I4、I5 — 2026-07-03 完成（与 I4 合并 commit 以保持构建可过）
- [x] **I7** `internal/api/handlers/`：tool-approval endpoint 接受 boundary 扩展字段。依赖 I3 — 2026-07-03 完成，boundary_key JSON 契约锁定（3 新测）
- [x] **I8** 前端：`PermissionTier` 类型 + 档位选择器（二次确认+风险提示）+ TrustedZone/SessionRule 可视化 + 审批卡片四按钮（复用 supervised 气泡）+ i18n。依赖后端 API 定型 — 2026-07-03 完成，196 测全绿（唯一失败为 pre-existing router test），vue-tsc exit 0，vite build 成功。含后端 validation 修正（UpdateAgentSettings 接受三档）
- [x] **I9** 端到端集成测试：open 档越界写→审批→允许并记住→当前 session 不再问→重启后 AddDirs 注入不问 — 2026-07-03 完成，`internal/engine/sandbox_enforcer_dsn26_e2e_test.go` 单测串联验证四步链路（越界 Ask → 双写 L2+L3 → session 内 L2 fast path → 重启后 L3 持久化让 sm.Evaluate 返回 Allow 且 enforcer 不 Ask），engine+api 全量 565 run / 567 pass / 0 fail

### QA
- [ ] **QA** 三档 × 操作行为矩阵验证（DSN §3.2 每格）；绝对禁区三档一致 Deny；双写原子性；回归 supervised 老行为不变吵

## Lead 审计意见（engineer 实施注意）
1. §6.3 注释"hook allow 让 CLI 跳过后续 permission 判定"表述不精确——准确说是"open 档因 CLI 已 bypass 故 hook allow 后放行"。L2 兜底在 open 档最干净；restricted/supervised 档 CLI 层（acceptEdits/Default）可能仍有干扰，实施时验证。
2. hook Timeout 三档统一调到 5min30s，确认 SDK `HookMatcher.Timeout` 字段能吃此值（Spike-2 已验证可达）。
3. **测试铁律**：判 hook 生效用 `ResultMessage.PermissionDenials` 或 assistant 文本回灌，禁用 `ToolUseBlock` 存在性（Spike-1 经验）。

## 已知 pre-existing（不属本任务，勿被阻塞）
- engine 包 `TestArtifactVersioning`/`TestArtifactReview` 失败（`no such table: artifact_versions`，SQLite 迁移问题）。单独运行通过、不引用 SDK。若跑 `go test ./internal/engine/...` 见到这 2 个失败，确认是这俩即可放行。

## 状态约定
`[ ]` 待办 ｜ `[~]` 进行中 ｜ `[v]` 待验证 ｜ `[!]` 阻塞 ｜ `[x]` 已完成
