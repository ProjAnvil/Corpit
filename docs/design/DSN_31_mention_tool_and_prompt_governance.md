# DSN_31 — @mention 触发机制 + System Prompt / Corpit Tool 防膨胀治理（含 tool 定义 DB 化评估）

> 状态：review（待 Lead 审计）
> 起草：designer
> 日期：2026-07-07
> 关联：DSN_17（群聊编排）、DSN_18（自动群聊）、DSN_26（@ 排他语义 §17）、DSN_27（orchestration 模式）

---

## 1. 背景

### 1.1 三条用户原话

> **方向 1（@mention 该不该 tool 化）**："本身 @ 别人这件事情，也要成为一个 tool，给 agent 进行调用。并且在 system prompt 里指出。因为如果叫 bob 就能唤起的话，我不确定这个唤起会不会有问题。"

> **方向 2（防膨胀）**："随着 tools 的增多，system prompt 的维护可能会成为一个问题，希望借此契机增加一些 system prompt 或 corpit tool 的防止膨胀的机制。"

> **方向 3（tool 定义 DB 化）**："corpit 本身软件内置工具的定义，本身是不是可以放置在 corpit 最外层的数据库。每个 corp 可以访问到，通过 system prompt 进行加载。"

Lead 指出方向 3 是统一架构的**基石**候选：DB 一条记录 = 一个 @mention tool（方向 1）+ 按场景过滤（方向 2 防膨胀）+ prompt 数据驱动（方向 2 防膨胀）。

### 1.2 现状根因（实测代码，非印象）

#### 1.2.1 mention 触发逻辑分散在 4 处，且彼此不一致

| 文件 | 位置 | 解析方式 | 名字匹配 | 兜底 |
|------|------|---------|---------|------|
| `internal/engine/auto_chat_scheduler.go` | `extractMentions` L1049 / `containsName` L1090 | `@` 前缀 + `Trim` 标点 | `EqualFold(全名)` | `Contains(ToLower, 全名)` |
| `internal/engine/event_scheduler.go` | `extractMentions` L882 | 正则 `@(\w+)` | `EqualFold(全名)` | **无** |
| `internal/engine/orchestration_scheduler.go` | `resolveHandoffTarget` L421 | `Contains(ToLower, "@"+全名)` | 子串包含 | 无（仅 handoff 模式） |
| `internal/engine/scheduler.go` | `PriorityRoundRobin.NextSpeaker` L614 | 正则 `@(\w+)` | `EqualFold(全名)` | 无 |

**四个实现三种解析口径**。最关键的副作用：
- agent 叫 first name（"Bob"）**唤不起** "Bob Wu"——4 处全部基于全名精确/包含匹配。
- auto_chat 多一层 `containsName`，所以**只有 auto_chat 路径**对 "Bob" 子串敏感，导致同一个 @ 在不同 scheduler 下行为不一致。
- `containsName` 用 `Contains`，会**误伤**：消息提到 "Bob Smith" 时 "Bob Wu" 也被匹配（auto_chat 路径独有 bug）。

#### 1.2.2 21 个 MCP tool，prompt 双重硬编码

`internal/mcp/` 共注册 21 个 tool（`registerAllTools` @ server.go L454）：

```
identity(3):  whoami, list_colleagues, get_agent_status
chat(9):      create_room, list_rooms, send_message, get_messages,
              invite_agent, leave_room, remove_member, list_members,
              direct_message, transition_phase
task(5):      create_task, create_subtask, update_task_status,
              assign_task, list_my_tasks
memory(3):    store_memory, search_memory, recall_memory
```

`internal/agent/prompt.go`（333 行）的 Guidelines 层**两次**手写全部工具名：
- `Available Tools` 段：列 21 个工具（L243–263）
- `Work Principles` 段：13 条规则里又引用了 13 个工具名（L276–288 的 `t(...)` 实参）

每新增一个 tool 必须改 `prompt.go` 至少两处，且 `Work Principles` 是自然语言 prose，无法机械校验"引用的工具是否存在"。这就是用户说的"维护爆炸"。

#### 1.2.3 EventAgentMentioned 事件定义了但无人发布

`eventbus.go:37` 定义了 `EventAgentMentioned = "agent.mentioned"`，但全代码库 grep **无任何 `Publish(Event{Type: EventAgentMentioned, ...})`**。这是一处遗留 dead-code，可作为新机制的接入点。

#### 1.2.4 handler 与 tool 元数据耦合在代码里

当前 21 个 tool 的 (name, description, input_schema, handler) **四元组写死在 `tools_*.go`**：

```go
s.tools.Register(ToolSchema{Name, Description, InputSchema}, handlerFunc)
```

无 scene/category/enabled/version 元数据。所有 corp 共享同一份 tool 集，无 per-corp 差异化能力。这是方向 3 想突破的现状。

---

## 2. 目标（SMART）

1. **统一 mention 解析**：4 处 scheduler 的 `@` 解析收敛到一个 helper，行为一致；"Bob" / "Bob Wu" / "@{agent_id}" 三种写法在所有 scheduler 下产生相同 mentioned 集合（M1）。
2. **消除误伤**：`containsName` 的子串误伤（"Bob Smith" 触发 "Bob Wu"）归零（M2）。
3. **决策可审计**：每条消息解析出的 mentioned agent 集合写入 DecisionRecord 的 `reasoning` 字段（M3）。
4. **prompt 维护收敛**：新增 tool 时 `prompt.go` 改动点 ≤ 1（仅 Work Principles 的行为引导，工具列表自动生成）（M4）。
5. **tool 元数据层与 handler 解耦**：tool 的暴露参数（name/description/scene/category/enabled）有统一存储，handler 代码改动 ≠ tool 暴露层改动（M5）。
6. **不默认 Lead 倾向**：对 tool 化 vs 名字匹配、DB 化 vs 代码元数据，给出**独立**推荐，若有硬伤需明说（M6，质量约束）。

---

## 3. 论证 1：@mention 该不该 tool 化

### 3.1 三个方向客观对比

| 维度 | A. tool 化 | B. 名字匹配（增强） | C. 混合 |
|------|-----------|-------------------|--------|
| 无歧义性 | 高（agent_id 显式 / agent_name 模糊匹配有"多匹配"错误返回） | 中（需消歧逻辑） | 高（tool 优先） |
| **可审计** | 高（tool call 进 mcp.log） | **中（@文本本身就是审计证据，消息表已有）** | 高 |
| 可限流/权限 | 高（可入 toolPermissionMap） | 低（文本无法 gate） | 中 |
| **agent 行为可预测** | 低（**见 3.2 硬伤**） | 高（自然语言 100% 触发） | 中 |
| 自然对话感 | 低（@ 变成 RPC 而非语言） | 高 | 中 |
| **LLM 工具使用率** | **低（见 3.2 硬伤）** | 100% | 不确定 |
| 误触风险 | 低 | 中（消歧可控） | 中 |
| 实现复杂度 | 高（4 处 scheduler 改造 + 双路径去重） | 低（统一 helper） | 最高 |
| 跨 scheduler 一致性 | 需逐个改造 | 自动统一 | 需逐个改造 |
| 解决用户痛点（"Bob"唤不起） | 间接（LLM 可能仍写文本@） | **直接** | 直接 |
| **与方向 3 DB 化的契合** | 完美（DB 一条记录） | 不需要 DB | 部分 |

最后一行是 Lead 关切的"DB 化是方向 1 的基石"——确实，如果走 A，DB 化很自然（一条记录就是一个 mention tool）。但这是"以架构倒推需求"——**不能因为 DB 化能容纳 tool 化，就推 tool 化**。需求方向应该是反的：先论证 tool 化是否合理，再看合理方案怎么落地。

### 3.2 A 方向的硬伤（必须明说）

**硬伤 1：LLM 工具使用率不可控**。
现状 `corpit_send_message` 已经是 tool。tool 化 mention 意味着 agent 想精确 @ 某人时，理想路径是：

```
agent → corpit_mention_agent(target=Bob) → 系统记录 intent
agent → corpit_send_message(content="...", room_id=...) → 消息发出
```

但 LLM 的实际倾向是：**直接调 `send_message("...@Bob 你怎么看...")`**，因为 @ 在训练语料里就是文本符号。一旦 LLM 跳过 mention tool，scheduler 若**只**看 tool call 元数据，会**完全看不到** mention，比现状（文本解析，至少能匹配全名）**更差**。

这是工程无法根治的——只能靠 system prompt 引导，而引导本身又增加 prompt 长度（与论证 2 的目标冲突），且 LLM 不保证 100% 遵守。

**硬伤 2：双路径问题**。
为了兜底硬伤 1，必须保留"文本 @ 解析"作为 fallback。那么：
- 保留 fallback → tool 化没解决问题，反而多一个触发源（去重逻辑、谁优先、冲突怎么办）
- 不保留 fallback → 硬伤 1 致命

**硬伤 3：4 处 scheduler 全要改**。
当前 4 处触发逻辑全读 `msg.Content` 文本。tool 化意味着要读"消息关联的 tool call 元数据"，但 `repository.Message` 模型**没有 tool_call_id 字段**，需要：
- 数据库 schema 改动（messages 表加列）
- ChatRoomManager.SendMessage 改签名
- 所有 scheduler 的触发路径改为"先查 tool call 元数据，再 fallback 文本"

这是 P0 级改造，收益却不确定（硬伤 1）。

**硬伤 4：mention 不是危险操作**。
"可审计/可限流"是 tool 化的经典优势。但：
- mention 本身没有副作用（不像 invite/kick 改成员关系、不像 send_message 改消息表）。被 @ 的人**只是被触发回复**，回复内容仍受 perception layer + monologue + [PASS] 三层过滤。
- 审计证据已经在消息表里（@文本 + mentioned_ids 写入 DecisionRecord.reasoning）。
- "mention 限流"（防 spam @）目前没有需求；即便有，在文本解析层加"单消息 @ 数量上限"即可。

把 mention 升级为 tool，是用 RPC 风格解决一个**自然语言解析**问题，得不偿失。

### 3.3 B 方向的弱点 + 缓解

| 弱点 | 缓解 |
|------|------|
| 歧义（两个 Bob） | 全名 > agent_id > alias > first-name 四级优先；多匹配时记入 DecisionRecord 但不触发（让 sender 重新精确表述） |
| 不可限流 | 不需要（见 3.2 硬伤 4） |
| 不可审计 | mentioned_ids 写入 DecisionRecord.reasoning，已在持久化路径上 |
| first-name 误伤 | first-name 仅在"无全名匹配且唯一"时触发，多匹配则不触发 |

### 3.4 推荐：**B（统一 + 增强名字匹配）**，并补一条"高保真可选路径"

**推荐 B 的核心理由**：
1. 用户原话的担忧（"叫 bob 就能唤起会有问题"）方向是反的——**现状是叫 bob 根本唤不起**。B 直接解决真实痛点。
2. A 有两条工程无法根治的硬伤（LLM 工具使用率 + 双路径），且改造代价是 B 的 5–10 倍。
3. 4 处 scheduler 不一致是**已存在的 bug**，B 顺手修复，A 反而要逐个改造。
4. mention 不是危险操作，tool 化的"可审计/可限流"收益在此场景被高估。

**关于 Lead "DB 化是方向 1 基石"的视角**：本 DSN 在 §4 论证后给出统一架构——DB 化对 B 方案**无价值**（B 不引入新 tool），对 A 方案**有契合**但 A 因硬伤 1/2 不推荐。**不能为成全 DB 化架构而推 A**。

**但不全盘否定 tool 思路**——补一条"高保美可选路径"：
- system prompt 里告诉 agent：**想精确 @ 时，先 `corpit_list_colleagues` 拿到 agent_id，再在消息里写 `@{agent_id}` 或 `@{full_name}`**。
- mention helper 优先匹配 `@{agent_id}` 字面量（精确），其次全名，最后 first-name/alias（消歧）。
- 这把 A 的"无歧义"优点以**零新 tool** 的方式拿到手。

### 3.5 B 方案具体设计

#### 3.5.1 统一 helper：`internal/engine/mention.go`（新建）

```go
// Package engine
package engine

// MentionMatch holds a resolved @mention.
type MentionMatch struct {
    AgentID  string
    MatchedBy string // "agent_id_literal" | "full_name" | "alias" | "first_name"
}

// ExtractMentions parses @-prefixed tokens from content and resolves them
// against the registry. Resolution order (first match wins, no fallback
// across levels to avoid false positives):
//   1. @{agent_id} literal — exact match on Profile.ID
//   2. @{full_name}       — EqualFold on Profile.Name
//   3. @{alias}           — EqualFold on Profile.Aliases (new field)
//   4. @{first_name}      — EqualFold on first token of Profile.Name;
//      ONLY triggers when the first-name resolves uniquely across the corp.
//      Multi-match → not mentioned (sender must be more specific).
//
// First-name matching is suppressed entirely if any @{full_name} or
// @{agent_id} hit exists in the same message — this prevents
// "Bob Smith is wrong" from firing "Bob Wu".
func ExtractMentions(content string, registry *AgentRegistry) []MentionMatch

// ContainsNameFallback is the legacy "name anywhere in message" check.
// Kept ONLY for the IGNORED-edge detector in auto_chat_scheduler, and
// tightened: case-insensitive word-boundary match instead of substring
// Contains (fixes the "Bob Smith" → "Bob Wu" false positive).
func ContainsNameFallback(content, name string) bool
```

解析规则：`@(\w[\w.-]*)`（兼容 `.` `-` 以支持 agent_id 形态如 `agent_01`、`01J...` ULID）。

#### 3.5.2 Profile 扩展：Aliases 字段

```go
// internal/agent/profile.go
type Profile struct {
    // ... existing fields ...
    Aliases []string `json:"aliases,omitempty"` // e.g. ["Bob", "Bobby"] for "Bob Wu"
}
```

Seed/配置侧：agent profile JSON 可选 `aliases`，缺省空。DSN 不强制所有 agent 都配 alias——agent 是否支持 first-name 唤起由数据声明，不在代码里硬编码。

#### 3.5.3 4 处 scheduler 改造

- `auto_chat_scheduler.go` L275：`mentionedIDs := ExtractMentions(msg.Content, s.registry)`；L352：`mentioned := contains(mentionedIDs, agentID) || ContainsNameFallback(msg.Content, rt.Profile.Name)`（fallback 仅用于 IGNORED 检测路径，不参与 exclusive gate）。
- `event_scheduler.go` L882：删除本地 `extractMentions`，改调 `ExtractMentions`。
- `orchestration_scheduler.go` L421：`resolveHandoffTarget` 改调 `ExtractMentions`（仅取最新非系统消息）。
- `scheduler.go` L614：`PriorityRoundRobin` 改调 `ExtractMentions`。

**所有路径行为一致**，是 B 方案最大的可验证收益。

#### 3.5.4 EventAgentMentioned 复活

`ExtractMentions` 在 scheduler 触发时**发布** `EventAgentMentioned`（每个被 @ 的 agent 一条），用于：
- 前端高亮被 @ 的 agent（可选 UI 增强）
- 审计日志（corp log 一行）

#### 3.5.5 system prompt 调整（在论证 2 的框架下）

`Work Principles` 增一条：

> **To address a specific colleague, write `@{full_name}` (or `@{agent_id}` for precision) inline in your message.** First-name alias works only if unambiguous. Do NOT call a separate tool to mention someone — it is handled by the @ sign in your message text.

这一条**同时**回应了用户"system prompt 里指出"的诉求——告诉 agent 用 `@` 而非 tool，并给出无歧义写法。

---

## 4. 论证 2：防膨胀机制（含方向 3 DB 化评估）

### 4.1 六个方向全谱

| # | 方向 | 收益 | 代价/复杂度 | 回归风险 | 评分 |
|---|------|------|-----------|---------|------|
| 1 | tool 场景化注入（群聊/DM/任务不同 tool 集） | 每场景减 30–50% tool | MCP `tools/list` 需按 session 返回不同集合；测试矩阵爆炸 | 高（漏注入 tool 会硬故障） | ★★ |
| 2 | prompt 模块化拼装（场景+角色裁剪 Work Principles） | DM 不再收到"Group Conversation Protocol" | prompt.go 改 builder pattern；需"场景"信号 | 中 | ★★★★ |
| 3 | tool 元数据驱动 prompt（Available Tools 段自动生成） | 新增 tool 零改 prompt.go；消除双重硬编码 | description 质量必须提升；Work Principles 仍手写 | 低 | ★★★★★ |
| 4 | prompt 预算（token 上限）+ 优先级 + lint | 硬约束防膨胀 | token 计数/优先级/lint 规则基础设施重；当前 333 行未达瓶颈 | 低（但 ROI 低） | ★★ |
| 5 | tool 分层（ToolSchema 加 Category/Scene tag） | 支撑 1、2、3 的基础 | ToolSchema 加字段；零值兼容 | 低-中 | ★★★★ |
| **6** | **tool 定义 DB 化（系统级 DB，跨 corp，prompt 加载）** | 见 §4.2 深度评估 | 见 §4.2 | 见 §4.2 | **见 §4.4** |

### 4.2 方向 6（DB 化）深度评估

#### 4.2.1 用户原话边界与 Lead 模型

Lead 边界："这是 tool **暴露层数据化**，不是 tool **逻辑数据化**。handler 逻辑还是代码（改 handler 要重编译），但暴露给 agent 什么 tool + prompt 怎么引导 DB 化。"

此边界决定了 DB 化的价值天花板——下文逐项验证。

#### 4.2.2 Tool 的四个组成分拆

| 组成 | 是否可 DB 化 | 理由 |
|------|-----------|------|
| **元数据**（name / description / input_schema / category / scene / one_liner） | ✅ 完全可 DB 化 | 纯声明性数据 |
| **暴露控制**（enabled / per-corp override / version / 灰度比例） | ✅ 完全可 DB 化 | 配置数据 |
| **权限映射**（tool → resource/action，见 tool_permissions.go） | ✅ 可 DB 化（但收益低） | 现状代码 21 行 map，改完本来就要重编译 |
| **handler 函数** | ❌ **不可 DB 化** | Go 无安全热加载（plugin 包限 linux/darwin + CGO，与 pure-Go SQLite 路线冲突） |

**关键事实**：handler 不能 DB 化 → **新增 tool 必须重编译**。"tool 增删改不需重编译"这个看似核心的收益，在 Lead 边界下**只对"调现有 tool 的暴露参数"成立**，对"新 tool 上线"**不成立**。

#### 4.2.3 收益清单（客观）

| 收益 | 真实度 | 备注 |
|------|-------|------|
| 跨 corp 共享 tool 定义 | ✅ 真，但**当前 corp 间 tool 集已相同**（同进程全局注册） | 收益是"为未来 per-corp 差异化留口" |
| per-corp 差异化（A corp 关掉某 tool） | ✅ 真 | **DB 化的不可替代收益**——其他方向做不到 |
| 运行时调 tool 暴露层（不重启） | ✅ 真 | 不可替代，但**目前无此需求** |
| admin UI 管理 tool | ✅ 真 | 中等收益，但 enabled/disabled 也可代码 + config 实现 |
| system prompt 数据驱动 | ⚠️ **半真** | 方向 3（代码元数据）就能做到；DB 化的增量是"运行时可改" |
| 灰度/版本化 | ❌ **伪收益** | handler 改了必须重编译，DB version 与代码 handler 版本不一致反而增加复杂度 |
| 减少 prompt 双重硬编码 | ⚠️ 间接 | 由方向 3（代码元数据）达成，不需要 DB |
| 防膨胀 | ⚠️ 间接 | 由方向 3 + 5 达成，不需要 DB |

**结论**：DB 化的**唯一不可替代收益**是 **(a) per-corp tool 差异化** 和 **(b) 运行时调暴露层**。其他收益方向 3+5 已能达成。

#### 4.2.4 代价清单（客观）

| 代价 | 严重度 | 详情 |
|------|-------|------|
| **一致性漂移** | 高 | DB 说有 `corpit_xxx`，但 handler 代码没注册（或反之）。需要启动一致性校验 + 报错路径，是新增 bug 来源 |
| **boot 依赖 DB** | 高 | DB 不可用时 agent 起不来。fallback（代码内嵌默认 tool 集）等于维护**两份定义**——膨胀风险反而**增加** |
| **handler_ref 设计** | 中 | 选项：(A) 字符串 name + 代码侧 map[name]HandlerFunc；(B) reflect；(C) Go plugin。推荐 A，但 handler 仍要代码注册 |
| **安全** | 中 | 改 DB tool 定义 = 改 agent 能力。admin 能改 description 引导 agent 做原本不该做的事（prompt injection 通道）。DB 写权限要限定 + 审计 |
| **复杂度** | 高 | DB schema + 加载层 + 一致性校验 + admin UI + fallback —— 是方向 5（ToolSchema 加 tag）的 **5–10 倍**工作量 |
| **测试矩阵** | 中 | DB 元数据 × handler 代码 × corp 配置 三维组合 |
| **跨 corp 数据隔离** | 中 | "系统级 DB"是新的数据层，需明确与 corp DB 的关系、备份/迁移策略 |

#### 4.2.5 handler_ref 设计推荐

```
┌────────────────────────┐         ┌─────────────────────────┐
│  代码侧 (tools_*.go)    │         │  系统级 DB (tools 表)    │
│  RegisterHandler(       │         │  name (PK)              │
│    "corpit_send_message",│  ←─── join by name ────  handler_ref ("corpit_send_message")
│    handlerFunc          │         │  description            │
│  )                      │         │  input_schema (JSON)    │
│                         │         │  category / scene       │
│  —— 仅 handler，无元数据  │         │  enabled / version      │
└────────────────────────┘         └─────────────────────────┘
              ↓ boot 时
       代码 map[name]HandlerFunc  ⨝  DB 元数据  →  实际暴露的 tool 集
```

- 代码侧 `tools.RegisterHandler(name, fn)` —— 仅注册 handler，不再传 ToolSchema
- DB 侧 `tools` 表存所有元数据
- boot 时 join：DB 有但代码无 → 启动失败（一致性校验）；代码有但 DB 无 → 不暴露（按 DB 为准）

**问题**：现状 `tools.Register(ToolSchema, handler)` 是"先有代码 ToolSchema 再绑 handler"。迁移到 DB 化要**先建 DB 行，代码才能注册 handler**——初始化顺序倒置，且 DB 空表时全部 tool 失效。

### 4.3 关键判断：DB 化 vs 代码元数据驱动

| 维度 | 代码元数据（方向 3+5） | DB 化（方向 6） |
|------|---------------------|----------------|
| 解决 prompt 双重硬编码 | ✅ | ✅ |
| 解决 scene/category 治理 | ✅ | ✅ |
| 新增 tool 不改 prompt.go | ✅ | ✅ |
| per-corp 差异化 | ❌ | ✅ |
| 运行时调暴露层 | ❌（需重启） | ✅ |
| handler 改动免重编译 | ❌ | ❌（Lead 边界下） |
| 实施复杂度 | 低-中（5–10 人日） | 高（25–40 人日，含 admin UI） |
| 回归风险 | 低 | 中-高 |
| 一致性维护成本 | 低（编译期保证） | 高（运行期校验） |
| 当前是否有不可替代需求 | — | **否**（per-corp 差异化、运行时调均未提需求） |

### 4.4 推荐：**部分 DB 化（仅 per-corp override 表，未来）**；现状用方向 3+5+2

#### 4.4.1 不全盘 DB 化的理由

1. **不可替代收益未对应真实需求**：per-corp 差异化和运行时调暴露层都是"未来可能"，不是当前需求。**用 5–10 倍工作量换未确认需求是过度工程**。
2. **handler 边界限制收益**：Lead 已明示 handler 不 DB 化。这意味着 tool 上线/下线/逻辑改都必须重编译。DB 化只省"暴露参数微调"——这部分需求很弱（一年改不了几次 description）。
3. **一致性/boot 依赖/fallback 三类复杂度**对系统稳定性是净负向。Corpit 的核心价值是 agent 交互的可靠性，不应为 admin 便利引入 DB-代码漂移风险。
4. **方向 3+5 已能解决用户原话的"维护爆炸"**——M4 达成不需要 DB。

#### 4.4.2 推荐组合（落地优先级）

```
P0  方向 5（ToolSchema 加 Category/Scene/OneLiner）  ← 基础设施
P1  方向 3（prompt Available Tools 段自动生成）        ← M4 达成
P2  方向 2（Work Principles 场景化分组）              ← 消除 DM 收到群聊协议的逻辑错误
P3  方向 6 部分（per-corp tool_overrides 表）          ← 仅当未来出现 per-corp 差异化需求时
```

不做：方向 1（全场景化注入 tool 集）、方向 4（prompt token 预算）、方向 6 全量（DB 全 tool 定义）。

#### 4.4.3 方向 6 部分落地设计（P3，按需）

仅当未来确认"不同 corp 需要不同 tool 集"时落地：

```sql
-- 系统级 DB（与 corp DB 同级，非 corp 内）
CREATE TABLE tool_overrides (
    corp_id     TEXT NOT NULL,
    tool_name   TEXT NOT NULL,           -- 引用代码注册的 tool name
    enabled     BOOLEAN DEFAULT TRUE,    -- 该 corp 是否启用
    scene_filter TEXT,                   -- 该 corp 限定的 scene，NULL = 全场景
    updated_at  TIMESTAMP,
    PRIMARY KEY (corp_id, tool_name)
);
```

- 代码侧 handler 全注册（不变）
- boot agent 时：代码 tool 列表 ⨝ `tool_overrides WHERE corp_id = ?` → 该 corp 实际暴露的 tool 集
- 一致性：`tool_overrides.tool_name` 必须存在于代码注册表，否则启动 warn + 忽略
- 不存 description/input_schema/handler_ref —— 这些保持代码定义

**收益**：拿到方向 6 唯一不可替代的 per-corp 差异化能力，**零**一致性/boot 依赖/fallback 复杂度（DB 空表 = 全启用，行为等价现状）。

### 4.5 三方向统一架构推荐

把方向 1（@mention）+ 方向 2（防膨胀）+ 方向 3（DB 化）合为一个**分层架构**：

```
┌──────────────────────────────────────────────────────────────────┐
│  Layer 3: per-corp 暴露控制（方向 6 部分，P3 按需）              │
│  ─ tool_overrides 表（corp_id, tool_name, enabled, scene_filter） │
│  ─ 仅差异化配置，不存全量定义                                     │
└──────────────────────────────────────────────────────────────────┘
                              ↓ 按 corp 过滤
┌──────────────────────────────────────────────────────────────────┐
│  Layer 2: tool 元数据 + prompt 自动生成（方向 3+5，P0–P2 落地）  │
│  ─ ToolSchema 加 Category/Scene/OneLiner                          │
│  ─ prompt.go Available Tools 段从 ToolSchema 自动拼装             │
│  ─ Work Principles 按 scene 分组注入                              │
│  ─ @mention 不走 DB、不走新 tool（方向 1 推 B，统一 helper）       │
└──────────────────────────────────────────────────────────────────┘
                              ↓ 引用
┌──────────────────────────────────────────────────────────────────┐
│  Layer 1: handler 代码 + tool 注册（现状，不变）                  │
│  ─ tools_*.go Register(schema, handler)                           │
│  ─ mention.go ExtractMentions（方向 1 推 B 新增）                 │
└──────────────────────────────────────────────────────────────────┘
```

**统一性**：
- @mention（方向 1）= Layer 1 的统一 helper，**不需要 DB**
- 防膨胀（方向 2）= Layer 2 的元数据驱动 prompt
- DB 化（方向 3）= Layer 3 的 per-corp override，**按需**，不全量 DB 化

**Lead "DB 是基石"视角的回应**：DB 不是三方向的**强制**基石——方向 1（B 方案）和方向 2（代码元数据）都不依赖 DB。DB 仅在方向 3 的 per-corp 差异化场景才有不可替代价值，且那是 P3 按需项，不阻塞 P0–P2。

### 4.6 Tool 合并/裁剪建议（防膨胀）

| 建议 | 合并 | 省几个 | 兼容方案 |
|------|------|--------|---------|
| `list_rooms` + `list_members` | → `corpit_list_room_members(room_id?)`，无 room_id 列己方 rooms，有则列成员 | 1 | 旧名 alias 60 天 |
| `get_agent_status` | 被覆盖（`list_colleagues` 已返回 status 字段），**裁剪** | 1 | alias 60 天 |
| `search_memory` + `recall_memory` | → `corpit_query_memory(query, mode="search"\|"reflect")` | 1 | alias 60 天 |
| `create_subtask` + `create_task` | → `create_task(title, parent_task_id?)`，有 parent 即子任务 | 1 | alias 60 天 |

合计 **21 → 17**，约 19% 缩减。**不强制本 DSN 落地**——作为论证 2 的可选实施项，由 Lead 决定优先级。

---

## 5. 影响范围

### 5.1 论证 1（B 方案）

| 文件 | 改动 |
|------|------|
| `internal/engine/mention.go` | **新建** — `ExtractMentions` / `ContainsNameFallback` 统一 helper |
| `internal/engine/auto_chat_scheduler.go` | L275/L352/L1028/L1049/L1090 — 改调统一 helper |
| `internal/engine/event_scheduler.go` | L433/L469/L882 — 改调统一 helper，删除本地 extractMentions |
| `internal/engine/orchestration_scheduler.go` | L421 resolveHandoffTarget — 改调统一 helper |
| `internal/engine/scheduler.go` | L614–660 PriorityRoundRobin — 改调统一 helper |
| `internal/agent/profile.go` | Profile 加 `Aliases []string` 字段 |
| `internal/engine/eventbus.go` | `EventAgentMentioned` 接入 Publish（已有定义，补发布点） |
| `internal/agent/prompt.go` | Work Principles 增 1 条 @ 用法指引 |
| seed/config | agent profile JSON 支持 `aliases`（可选） |
| 测试 | 4 处 scheduler 的 mention 测试归一到 mention_test.go；加 first-name 唯一性 + 多匹配消歧用例 |

### 5.2 论证 2（方向 5+3+2）

| 文件 | 改动 |
|------|------|
| `internal/mcp/tools.go` | `ToolSchema` 加 `Category` / `Scenes` / `OneLiner` 字段 |
| `internal/mcp/tools_chat.go` 等 | 各注册点补元数据 |
| `internal/agent/prompt.go` | `WithRegisteredTools` + `WithScene`；`buildToolListLayer` 自动生成；Work Principles 分组 |
| `internal/engine/...bootagent...` | 调用方注入 tools + scene |
| 可选 | 4 处 tool 合并/裁剪（独立 PR，60 天 alias 期） |

### 5.3 论证 3（方向 6 部分，P3 按需）

| 文件 | 改动 |
|------|------|
| `internal/db/migrations/` | 新增 `tool_overrides` 表（系统级 DB） |
| `internal/mcp/server.go` | boot agent 时按 corp_id 过滤 tool 集 |
| admin API（可选） | CRUD `tool_overrides` |

---

## 6. 风险和缓解

| 风险 | 严重度 | 缓解 |
|------|-------|------|
| B 方案 first-name 歧义（两个 Bob 都被 @） | 中 | 多匹配时**不触发** mentioned，记入 DecisionRecord；sender 自然会用全名重试 |
| B 方案 `containsName` 子串误伤回归 | 中 | 改 word-boundary 匹配 + 用例覆盖；现有 auto_chat_scheduler_test 已有 Bob/Alice 用例做回归基线 |
| 现有 4 处行为不一致的隐式契约被打破 | 中-高 | 统一 helper 后跑全量 scheduler 测试（`event_scheduler_test.go` 58K、`auto_chat_scheduler_test.go` 37K 已有覆盖） |
| ToolSchema 加字段破坏序列化 | 低 | 字段 omitempty；MCP JSON-RPC 对额外字段容忍 |
| prompt 模块化后某场景漏注入关键 rule | 中 | 加单测：`buildGuidelinesLayer(scene)` 必须 always 段非空；rule 列表 snapshot 测试 |
| tool 合并的 alias 期过期未清理 | 低 | alias 加 deprecation 日志；CI grep 提醒 |
| Lead 倾向 A（tool 化）/ 全量 DB 化但本 DSN 推 B / 部分 DB 化 | 流程 | 本 DSN 已明说硬伤与代价差异；最终决策权在 Lead，但工程代价与硬伤是客观事实 |
| 未来真需要 per-corp 差异化时 Layer 3 未就绪 | 低 | Layer 3 设计已给出（§4.4.3），按需 1–2 人日落地，不阻塞现状 |

---

## 7. 可实施性 / 分阶段

| 阶段 | 内容 | 工作量（engineer 估） | 依赖 |
|------|------|---------------------|------|
| P0 | 论证 1 — `mention.go` 统一 helper + 4 处 scheduler 改造 + Profile.Aliases + EventAgentMentioned 接入 | 1–1.5 天 | 无 |
| P1 | 论证 2 方向 5 — ToolSchema 加元数据 + 各注册点补 | 0.5 天 | 无 |
| P2 | 论证 2 方向 3 — prompt.go Available Tools 段自动生成（M4 达成） | 1 天 | P1 |
| P3 | 论证 2 方向 2 — Work Principles 场景化分组 | 1 天 | P2 |
| P4（可选） | tool 合并/裁剪（list_rooms+list_members 等 4 项） | 2 天 + 60 天 alias 期 | P1 |
| P5（按需，未来） | 论证 3 方向 6 部分 — per-corp `tool_overrides` 表 + admin API | 2–3 天 | 仅当 per-corp 差异化需求确认时 |

**建议 Lead 优先批 P0–P2**：P0 修真实 bug（first-name 唤不起），P1+P2 解决用户核心痛点（prompt 维护爆炸）。P3/P4 视 prompt 自然增长情况择期。P5 仅在真出现 per-corp 差异化需求时启动。

---

## 8. 自查清单（design-review skill）

- [x] 接口最小化：`ExtractMentions` 一个入口，参数仅 `content + registry`
- [x] 向后兼容：Profile.Aliases / ToolSchema 新字段全部 omitempty；旧调用路径保留
- [x] 错误可观测：mentioned_ids 进 DecisionRecord.reasoning + EventAgentMentioned
- [x] 测试可验证：4 处 scheduler 已有测试，统一 helper 后归一到 mention_test.go
- [x] 性能可接受：mention 解析 O(n_agents × n_tokens)，无 N²
- [x] 并发安全：helper 纯函数，无共享状态
- [x] 客观性（论证 1）：A 方案硬伤（LLM 工具使用率 + 双路径）已明说，未默认 Lead tool 化倾向
- [x] 客观性（论证 2）：方向 1（场景化注入）和方向 4（token 预算）明确不推荐
- [x] 客观性（论证 3）：方向 6 全量 DB 化的硬伤（一致性/boot 依赖/handler 边界）已明说，未默认 Lead DB 化倾向；给出"部分 DB 化（仅 per-corp override）"作为不可替代收益的最低成本路径
- [x] 防膨胀不过度设计：当前规模（21 tool / 333 行 prompt）未到必须 DB 化或 token 预算的阈值

---

## 9. 给 Lead 的决策点

1. **论证 1 大方向**：本 DSN 推 **B（增强名字匹配）**。是否接受？若坚持 A，请明示如何应对 §3.2 硬伤 1（LLM 工具使用率）+ 硬伤 3（4 处 scheduler 改造 + Message schema 改动）。
2. **Profile.Aliases 字段**：是否接受作为 first-name 唤起的数据声明机制？（vs 代码硬编码 first-token 拆分）
3. **论证 2/3 大方向**：本 DSN 推 **方向 5+3+2（代码元数据驱动 prompt）+ P5 按需的 per-corp override 表**，**不推全量 DB 化**。是否接受？若坚持全量 DB 化，请明示如何应对 §4.2.4 一致性/boot 依赖/handler 边界三类代价。
4. **handler_ref 设计**：若全量 DB 化，是否采用"代码 map[name]HandlerFunc + DB 引用 name"（§4.2.5）？还是其他方案？
5. **tool 合并/裁剪（P4）**：是否本批次落地？还是留作独立 PR？
6. **阶段切分**：P0–P2 一个 engineer 批次，还是拆三个？
7. **per-corp 差异化是否当前需求**：如果是，P5 升级为本批次；如果不是，留作按需。

---

## 附录 A：为什么"DB 化是基石"的视角不成立

Lead 在派单时提出"DB 化是 @mention tool 化（方向 1）+ 场景化注入 + prompt 数据驱动（方向 2）的基石"。本附录回应：

| 方向 | 是否需要 DB | 替代方案 |
|------|-----------|---------|
| 方向 1（@mention tool 化） | 不需要 | 本 DSN 推 B 方案，零新 tool、零 DB。即便走 A，tool 注册表（代码）已能容纳 |
| 方向 2（场景化注入） | 不需要 | 方向 5（ToolSchema 加 Scene tag）+ 方向 3（prompt 自动生成）已能按场景过滤 |
| 方向 2（prompt 数据驱动） | 不需要 | 代码元数据即可驱动；DB 化的增量是"运行时可改"，未对应需求 |

**DB 化的真正不可替代场景**只有一个：**per-corp tool 差异化**（不同 corp 启用不同 tool）。这是 §4.4.3 Layer 3 的设计目标，与方向 1/2 的防膨胀目标**正交**——不需要 DB 化也能防膨胀。

因此 DB 化不是基石，而是 per-corp 差异化的**专用工具**。把它当作防膨胀的基石，是用高复杂度方案解决低复杂度问题。
