# Corpit TODO — 2026-04-05 — Frontend Message Types（前端消息类型）

> **如何使用本模板**
> 1. 复制为 `docs/todos/PLAN_XX_{topic}.md`，删除本提示块。
> 2. 填写"背景"和"实测基准"（如有），然后按优先级填写每条 TODO 条目。
> 3. **写之前先扫描源码**（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 4. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_1[P0-1: types/index.ts 添加 MessageType 联合类型与 metadata 接口]@{ priority: Very High }
    task_p0_2[P0-2: messageHelpers.ts 实现 metadata 解析与类型守卫]@{ priority: Very High }
    task_p1_1[P1-1: MessageBubble.vue 新增 task/decision/artifact 渲染样式]@{ priority: High }
    task_p2_1[P2-1: messageHelpers.spec.ts 解析函数单元测试]@{ priority: Medium }
    task_p2_2[P2-2: MessageBubble.spec.ts 新消息类型渲染测试]@{ priority: Medium }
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

PLAN 15-19 后端重构引入了以下变化：

1. **消息类型扩展** (PLAN 18): 消息 `type` 新增 `task`、`decision`、`artifact` 三种类型
2. **结构化 metadata**: 每种消息类型携带独立的 JSON metadata 结构
3. **Agent 入群问候** (PLAN 17): 入群时可能发送 greeting 消息 (type: text)

前端需要适配这些后端变化，确保新消息类型能正确解析和渲染。

**实测基准**（当前前端状态）：

| 组件/文件 | 现状 | 需改动 |
|-----------|------|--------|
| `types/index.ts` | `Message.type: string` | 需添加 `MessageType` 联合类型 + metadata 类型定义 |
| `MessageBubble.vue` | 仅处理 `system`/`user`/`agent`, metadata 仅提取 thinking | 需新增 task/decision/artifact 渲染样式 |
| `api/client.ts` | 无变化 | 无需改动 |
| `stores/rooms.ts` | SSE 消息处理正常 | 无需改动 |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认前端类型定义文件中的 MessageType 和 metadata 接口
find web/src -name "*.ts" -o -name "*.vue" | xargs grep -l "MessageType\|TaskMessageMeta\|DecisionMessageMeta\|ArtifactMessageMeta"

# 2. 确认 messageHelpers 是否存在及代码量（是真实实现还是 stub）
wc -l web/src/utils/messageHelpers.ts

# 3. 确认 MessageBubble 是否已处理新消息类型
grep -n "isTask\|isDecision\|isArtifact\|taskMeta\|decisionMeta\|artifactMeta" web/src/components/MessageBubble.vue | head -20

# 4. 确认后端 Go 消息类型定义
grep -rn "MessageType\|message_type" internal/ --include="*.go" | head -20

# 5. 确认测试覆盖
find web/src -name "*.spec.ts" -o -name "*.test.ts" | xargs grep -l "messageHelpers\|MessageBubble\|MessageType" 2>/dev/null
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 前端类型定义与后端 DTO 不一致，或缺少核心类型守卫，导致运行时解析失败。

### [x] P0-1: types/index.ts 添加 MessageType 联合类型与 metadata 接口

- **实际现状**（源码核实）：
  - 文件：`web/src/types/index.ts`（237 行）
  - 已实现 `MessageType` 联合类型：`'text' | 'system' | 'task' | 'decision' | 'artifact'`（L58）
  - 已实现 `TaskMessageMeta` 接口（L60-65）：`task_id`, `action`, `priority?`, `status?`
  - 已实现 `DecisionMessageMeta` 接口（L67-72）：`decision_id`, `action`, `voters?`, `outcome?`
  - 已实现 `ArtifactMessageMeta` 接口（L74-80）：`artifact_id`, `task_id`, `type`, `name`, `version?`
  - `Message.type` 已改为 `MessageType`（L87）
- **影响**：缺少类型定义会导致 TypeScript 编译错误，metadata 解析无法获得类型安全
- **目标**：
  1. 定义 `MessageType` 联合类型覆盖所有后端消息类型
  2. 为每种结构化消息定义独立的 metadata 接口
  3. `Message.type` 使用 `MessageType` 替代 `string`
- **验收标准**：TypeScript 编译通过，`Message.type` 类型为 `MessageType`，metadata 接口字段与后端 Go DTO 一致

---

### [x] P0-2: messageHelpers.ts 实现 metadata 解析与类型守卫

- **实际现状**（源码核实）：
  - 文件：`web/src/utils/messageHelpers.ts`（61 行）
  - 已实现 `parseMessageMeta(msg)` — 安全解析 JSON metadata，返回 `null` 失败时（L4-11）
  - 已实现 `parseTaskMeta(msg)` — task 类型守卫 + 解析（L14-19）
  - 已实现 `parseDecisionMeta(msg)` — decision 类型守卫 + 解析（L22-27）
  - 已实现 `parseArtifactMeta(msg)` — artifact 类型守卫 + 解析（L30-35）
  - 已实现标签映射：`TASK_ACTION_LABELS`（L38-44）、`DECISION_ACTION_LABELS`（L47-51）
  - 已实现 `taskActionLabel()`（L54-56）和 `decisionActionLabel()`（L59-61）
- **影响**：缺少类型守卫导致 MessageBubble 无法安全区分消息类型，metadata 解析可能抛异常
- **目标**：
  1. `parseMessageMeta()` — 安全解析 metadata JSON，失败返回 null
  2. `parseTaskMeta()` / `parseDecisionMeta()` / `parseArtifactMeta()` — 类型守卫 + 结构化解析
  3. 辅助函数：`taskActionLabel()` / `decisionActionLabel()` — 操作码转中文标签
- **验收标准**：所有解析函数对 null/undefined/空字符串输入不抛异常，返回 null

---

## P1 — 核心差异化卖点缺口

> P1 = 新消息类型无法在前端可视化展示，用户看不到任务/决策/产物信息。

### [x] P1-1: MessageBubble.vue 新增 task/decision/artifact 渲染样式

- **实际现状**（源码核实）：
  - 文件：`web/src/components/MessageBubble.vue`（148 行）
  - 已实现 `isTask` / `isDecision` / `isArtifact` / `isTyped` 计算属性（L22-25）
  - 已实现 computed：`taskMeta` / `decisionMeta` / `artifactMeta`（L39-41）
  - 已实现类型标签徽章（L117-130）：
    - task: 紫色徽章 `bg-purple-500/15 text-purple-500`，ClipboardList 图标，显示 `taskActionLabel()`
    - decision: 蓝色徽章 `bg-blue-500/15 text-blue-500`，Vote 图标，显示 `decisionActionLabel()`
    - artifact: 绿色徽章 `bg-green-500/15 text-green-500`，Package 图标，显示 `artifactMeta.name`
  - 已实现气泡背景色区分（L135-139）：
    - task: `bg-purple-500/5 border border-purple-500/20`
    - decision: `bg-blue-500/5 border border-blue-500/20`
    - artifact: `bg-green-500/5 border border-green-500/20`
  - 使用 lucide-vue-next 图标组件：`ClipboardList`, `Vote`, `Package`
- **影响**：用户无法区分普通文本消息与任务/决策/产物消息，丢失结构化信息展示
- **目标**：
  1. task 消息：紫色左上标签，显示 action 和 taskID
  2. decision 消息：蓝色左上标签，显示 outcome
  3. artifact 消息：绿色左上标签，显示 type/name
  4. 气泡背景色按消息类型差异化
- **验收标准**：三种新消息类型在浏览器中各自渲染出对应颜色的标签徽章和气泡背景

---

## P2 — 完整性与体验

> P2 = 功能主体已实现，但缺少单元测试覆盖，影响长期维护信心。

### [ ] P2-1: messageHelpers.spec.ts 解析函数单元测试

- **实际现状**（源码核实）：
  - 文件：`web/src/utils/messageHelpers.spec.ts` — 不存在
  - `messageHelpers.ts` 已有完整实现（61 行），但无测试覆盖
  - 需测试的函数：`parseMessageMeta`, `parseTaskMeta`, `parseDecisionMeta`, `parseArtifactMeta`, `taskActionLabel`, `decisionActionLabel`
- **目标**：
  1. 创建 `web/src/utils/messageHelpers.spec.ts`
  2. 测试 `parseMessageMeta()`：正常 JSON、空 metadata、无效 JSON、undefined 输入
  3. 测试 `parseTaskMeta()`：task 消息 + 有效 metadata、非 task 消息、缺失 `task_id`
  4. 测试 `parseDecisionMeta()` / `parseArtifactMeta()` 同理
  5. 测试 `taskActionLabel()` / `decisionActionLabel()`：已知操作码返回中文标签，未知操作码返回原文
- **验收标准**：`npx vitest run messageHelpers` 全部通过，覆盖 `parseMessageMeta`、`parseTaskMeta`、`parseDecisionMeta`、`parseArtifactMeta`、`taskActionLabel`、`decisionActionLabel`

---

### [ ] P2-2: MessageBubble.spec.ts 新消息类型渲染测试

- **实际现状**（源码核实）：
  - 文件：`web/src/components/MessageBubble.spec.ts` — 不存在
  - `MessageBubble.vue` 已实现三种新消息类型渲染（148 行），但无测试覆盖
- **目标**：
  1. 创建 `web/src/components/MessageBubble.spec.ts`
  2. 测试 task 消息渲染：包含 `ClipboardList` 图标、紫色徽章类名、action 标签文本
  3. 测试 decision 消息渲染：包含 `Vote` 图标、蓝色徽章类名、action 标签文本
  4. 测试 artifact 消息渲染：包含 `Package` 图标、绿色徽章类名、artifact name 文本
  5. 测试普通 text 消息不显示类型徽章
  6. 测试 system 消息居中显示样式
- **验收标准**：`npx vitest run MessageBubble` 全部通过，覆盖 task/decision/artifact/text/system 五种消息类型的渲染断言

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度。

### [ ] P3-1: api/client.ts 添加 Message 类型响应校验

- **实际现状**（源码核实）：
  - 文件：`web/src/api/client.ts` — 无变化，目前无需改动
  - 后端可能返回未知消息类型，前端无运行时校验
- **目标**：
  1. 在 API 响应层添加 `validateMessageType()` 运行时校验
  2. 对未知 `type` 值降级为 `text` 并记录 console.warn
  3. 确保前端不会因后端新增消息类型而崩溃

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 类型对齐** | P0-1, P0-2 | TypeScript 编译通过，metadata 类型定义与后端 Go DTO 一致 |
| **M1: 可视化渲染** | P1-1 | 三种新消息类型在浏览器中正确渲染 |
| **M2: 测试覆盖** | P2-1, P2-2 | `npx vitest run` 全部通过 |
| **M3: 防御性编程** | P3-1 | 未知消息类型降级处理不崩溃 |

---

## 附：关键文件索引

| 文件 | 说明 | 行数 | 状态 |
|------|------|-----:|------|
| `web/src/types/index.ts` | 前端类型定义，含 MessageType 和 metadata 接口 | 237 | ✅ 完整 |
| `web/src/utils/messageHelpers.ts` | metadata 解析与类型守卫工具函数 | 61 | ✅ 完整 |
| `web/src/components/MessageBubble.vue` | 消息气泡组件，含 task/decision/artifact 渲染 | 148 | ✅ 完整 |
| `web/src/api/client.ts` | API 客户端 | — | ✅ 无需改动 |
| `web/src/stores/rooms.ts` | SSE 消息处理 store | — | ✅ 无需改动 |
| `web/src/utils/messageHelpers.spec.ts` | 解析函数单元测试 | — | ❌ 未创建 |
| `web/src/components/MessageBubble.spec.ts` | 消息渲染组件测试 | — | ❌ 未创建 |
| `internal/agent/message.go` | 后端消息类型定义（Go） | — | ✅ 完整 |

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
- stub 标记需明确引用
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
