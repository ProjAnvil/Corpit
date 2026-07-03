# Corpit TODO — 2026-07-02 — SDK 升级 v0.2.110 + 沙箱边界驱动权限模型

> **设计依据**：[DSN_26_sandbox_boundary_permission.md](../design/DSN_26_sandbox_boundary_permission.md)（Lead 审计通过 2026-07-03）
> **状态**：✅ **全部完成**（2026-07-03，最终 QA 通过，DSN_26 G1-G7 达标）

## Kanban 看板

```mermaid
kanban
  done[已完成]
    task_p0[P0: SDK 升级 v0.2.110]
    task_spike1[Spike-1: bypass下hook触发+deny H1]
    task_spike2[Spike-2: hook Timeout 5min30s H2]
    task_i1[I1: config 三档常量+alias]
    task_i2[I2: absolute_blacklist+单测]
    task_i3[I3: SessionRule.BoundaryKey+matchBoundaryRule]
    task_i4[I4: SandboxEnforcer 状态机改造]
    task_i5[I5: claude.go 映射+hook Timeout]
    task_i6[I6: engine.go bootAgent 接线]
    task_i7[I7: API handler boundary 扩展]
    task_i8[I8: 前端 档位选择器+TrustedZone可视化+i18n]
    task_i8b[I8b: TrustedZone HTTP endpoint+前端接线]
    task_i9[I9: 端到端集成测试]
    task_qa[QA: 最终整体验收]
```

> 全部卡片 → **done**。下方"遗留"段记录一个独立的 pre-existing 前端类型债（不属本 TODO）。

## 背景
- SDK 从本地 replace v0.1.55 升级到 remote v0.2.110（去 replace）
- 权限判定维度从「工具类型」转向「是否在已授权边界内」：沙箱内自由、越界必问且记忆。三档 `restricted`/`open`/`supervised`

## 完成情况

### P0 — SDK 升级 ✅
- [x] 去 replace、v0.2.110、`go build ./...` 退出码 0。`BypassPermissions` 可用；⚠️ `DontAsk` 语义反转（开放档用 BypassPermissions 而非 DontAsk）

### Spike ✅（R1/R2 高风险解除）
- [x] **Spike-1 H1 HOLDS**：bypassPermissions 下 PreToolUse hook 被调用且 deny 生效 → open 档主方案成立，不切备选
- [x] **Spike-2 H2 HOLDS**：CLI 尊重声明 Timeout，5min30s 可达
- 测试铁律：判 hook 生效用 `ResultMessage.PermissionDenials`/assistant 文本回灌，禁用 `ToolUseBlock` 存在性

### 实施 ✅（I1-I9，DSN §15）
- [x] **I1** config 三档常量 + `ResolvePermissionMode` alias + deprecation 日志
- [x] **I2** `absolute_blacklist.go` 绝对禁区命令/路径黑名单（token-aware 避免 rm -rf /tmp/x 误判）
- [x] **I3** `SessionRule.BoundaryKey` + `matchBoundaryRule` + `DeriveBoundaryKey`（空值退化兼容）
- [x] **I4** `SandboxEnforcer.EvaluateTool` 状态机：绝对禁区→sm.Evaluate→分类（工作成果级 Ask / 越界 Ask[open 越界读降 Audit] / 其他 Deny）+ `handleAsk`/`writeMemory` 双写
- [x] **I5** claude.go 三档→SDK 映射（restricted=AcceptEdits / open=BypassPermissions / supervised=Default）+ hook Timeout 5min30s
- [x] **I6** engine.go bootAgent 接线（传 permissionTier/approvalMgr/agentName）
- [x] **I7** tool-approval endpoint boundary 扩展 + `UpdateAgentSettings` validation 接受三档
- [x] **I8** 前端：PermissionTier 类型 + 三档选择器（open 二次确认）+ 四按钮审批卡 + SessionRulesPanel + i18n + 路由
- [x] **I8b** TrustedZone HTTP endpoint（`GET/DELETE /api/v1/agents/:id/trusted-zones`）+ TrustedZonesPanel 接线
- [x] **I9** 端到端集成测试：越界→询问→记忆→session 内 L2 不问→重启 L3 注入 AddDirs 不问（真实栈，非 mock）

### QA ✅ 最终整体验收通过
- [x] 三档 × 操作行为矩阵逐格验证（DSN §3.2）
- [x] 绝对禁区三档一致 Deny 不可被 SessionRule 覆盖
- [x] 双写原子（L3 失败→L2 不写但本次放行）
- [x] Q1（open 不放行沙箱内 rm-rf）/ Q2（open 越界读降 Audit）决议落地
- [x] 回归 supervised 老行为不变吵；G1-G7 全部达标

## 最终验收数据（Lead 亲自跑原始命令核实）
- `go build ./...` 退出码 0
- `go test ./... -skip pre-existing` → 906 passed / 0 failed（9 包）
- `cd web && npx vitest run` → 203 passed / 1 failed（pre-existing router）
- `cd web && npx vue-tsc --noEmit` → 0 错误（本任务文件）
- DSN_26 所有前端文件 grep 零 type error
- 本任务引入的唯一类型错误 P1（PermissionBoundarySettings.vue:32）已修复

## 关键 commit
- SDK 升级：go.mod/go.sum 去 replace + v0.2.110
- 后端 I1-I7：afe00ef / ffe54ee / a5d81cd / bf7fde1 / a0f3e13 / 26f71a0
- Spike：internal/provider/spike_bypass_hook_test.go + spike_dsn26_evidence.jsonl
- 前端 I8：7704334
- TrustedZone endpoint + I9：16f61d5 / 3206e58 / 9be9200
- P1 修复：PermissionBoundarySettings 类型守卫 + 注释更新

## 遗留（独立问题，不属本 TODO，建议单独处理）
- **main 分支 pre-existing 前端类型债**：`npm run build`（含 `vue-tsc --build`）因 12 个 pre-existing 类型错误失败，根因 `noUncheckedIndexedAccess: true`。报错文件：ChatPanel.vue / EmojiPicker.vue / MentionDropdown.vue / stores/settings.ts / utils/relationshipGraphLabels.ts / RoomDetailView.vue / CreateRoomDialog.spec.ts / EmojiPicker.spec.ts / MentionDropdown.spec.ts。经 `git stash` 验证与 DSN_26 无关（DSN_26 前即存在）。**不影响 DSN_26 交付**（`vite build-only` 产出 dist 正常、本任务文件零错误），但阻塞 `npm run build` 全量命令。建议另开 todo 清理。

## 已知 pre-existing（非本任务）
- engine 包 `TestArtifactVersioning`/`TestArtifactReview`（SQLite `no such table: artifact_versions`，迁移问题）
- `TestEngine_StartGroupChat_TriggersAgents`（flaky，`time.Sleep(800ms)` 异步等待）
