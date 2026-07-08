# RESEARCH — @mention tool 化 / tool 治理 / tool DB 化（产品视角论证）

> **类型**：产品论证文档（research，不定接口、不定实现）
> **日期**：2026-07-07
> **受众**：lead / designer / engineer（决策输入）
> **上游事实来源**（已读源码）：
> - mention 解析：`internal/engine/auto_chat_scheduler.go:1073-1092`（`extractMentions` 全名 `EqualFold` 精确匹配；`containsName` 全名子串 `strings.Contains`）
> - 系统提示：`internal/agent/prompt.go:236-326`（5 层结构 + 22 tool 列表 + Group Protocol 7 条 + Work Principles 13 条）
> - tool 注册：`internal/mcp/server.go:454-459`（`registerAllTools` 全量注册，无 scene 过滤）；`internal/mcp/tool_permissions.go`（permission map 但无 scene/category 字段）
> - 已有 @ 决策：`docs/design/PROD_at_mention_and_agent_perm_behavior.md`（@ = 定向呼叫，默认 exclusive 排他）
> **本文档不包含**：接口定义、数据结构、代码实现。只从产品/UX 维度论证"应该怎样"。

---

## TL;DR（一句话推荐）

| 方向 | 产品推荐 | 一句话理由 |
|---|---|---|
| **1. @mention tool 化** | **反对纯 tool 化；推荐"显式 @ 语法 + 别名字典精确解析"（Slack/Discord 模式），tool 仅作辅通道** | 对话自然感是 Corpit 的产品本体；纯 tool 化破坏对话流且 LLM 工具使用率不可靠。误触的根因是裸名字子串匹配，用"@ 前缀 + 别名字典"即可零成本消除。 |
| **2. tool/prompt 防膨胀** | **场景化动态注入 + tool 数量预算 + prompt 规则去重** | 当前 22 tool 全量注册、Work Principles 13 条且规则间反复引用 tool 名；按 room 类型裁剪可立即减半。 |
| **3. tool 定义 DB 化** | **反对系统核心 tool 全 DB 化（过度）；推荐"轻量 admin（enabled/scene 可配）+ corp 扩展走 MCP 协议"** | Corpit 管理员是"模拟公司的观察者"而非开发者，改 schema = 不会用/会写错；业界（MCP / CrewAI / ChatGPT）内置 tool 都是 code-defined，DB 化的是"用户扩展层"。 |

三方向**自洽**：方向 1 不增加 tool（@ 走文本语法不占 tool 名额）→ 方向 2 在 code 层加 scene 过滤即可防膨胀 → 方向 3 把"用户可配"限制在 enabled/scene，扩展层走 MCP。**不需要系统级 DB**。

---

## 现状事实（先对齐"我们到底在解决什么"）

### F1. 当前 mention 机制对 first-name 是"宁可不可"，不是"误触"
- `extractMentions`（`auto_chat_scheduler.go:1073`）：只识别 `@` 前缀词，且用 `strings.EqualFold(rt.Profile.Name, name)` 做**全名精确匹配**。
- `containsName`（`auto_chat_scheduler.go:1114`）：`strings.Contains(lower(content), lower(name))`，**全名子串**。
- Profile.Name 存的是全名（如 "Bob Wu"）。
- **实际行为**：agent 自然叫 first name "Bob" 时，**两条路径都不触发**（"Bob" 既不是 "@Bob Wu"，也不是 "Bob Wu" 的子串）。
- 用户原话"因为叫 bob 就唤起不确定有没有问题"是对**未来放开 first-name 匹配**的担忧，不是现状。**现状是 first-name 完全不唤起**（agent A 想 @ Bob 但叫了 first name，意图落空）。

> 产品意涵：用户的真实诉求不是"消除误触"（现状无误触），而是"**既要支持 first-name 自然唤起，又要消除误触**"。这两者在裸名字子串匹配下是对立的，但"@ 前缀 + 别名字典"可同时满足。tool 化不是唯一解，甚至不是最优解。

### F2. 22 个 tool 全量注册，无场景过滤
- `registerAllTools`（`server.go:454`）一次性注册 chat/agent/task/memory 四组共 22 个 tool，所有 agent 在所有 room 都看到全部 tool。
- `ratelimit.go` 已有 category（message/room_create/dm/memory/default），但**只用于限流，不用于注册过滤**。
- prompt.go 的 `buildGuidelinesLayer` 把 22 个 tool 全列进系统提示，每个 agent 每条消息都带这 22 条定义。

### F3. Work Principles 已显疲劳
- 13 条 Work Principles 中，rule 1+2 都在纠正 invite 行为（禁止 Bash invite / invite 进当前房间），rule 11+12 都在纠正 task lifecycle，rule 3+5 都在引导"用 list_colleagues 查身份"。
- 13 条规则累计在 fmt.Sprintf 里引用 tool 名 **14 次**（见 `prompt.go:312-324`），同几个 tool 被反复点名。
- 这正是用户说的"system prompt 维护成问题"的实感来源：**规则之间已经在互相纠正、互相引用**，再加新规则边际收益递减。

### F4. PROD_at_mention 已定 @ 的语义层（exclusive 排他），但未定"agent 如何产生 @"
- 已有产品决策（PROD P1-1）：@ 是定向呼叫，被 @ 必答、未被 @ 静默。这覆盖了**人类 @ agent** 和 **agent A 文本里 @ agent B** 的语义层。
- 但**没有覆盖发生学**：agent A 在回复里怎么"发出"这个 @ 信号，让系统确定性识别？当前唯一通道是"回复文本含 @全名"。本任务的产品论证聚焦这一层。

---

## 方向 1：@mention 该不该 tool 化（产品/UX 论证）

### 1.1 用户诉求拆解
用户原话："@ 别人做成 tool 给 agent 调用 + system prompt 引导。因为叫 bob 就唤起不确定有没有问题。"

拆成三个子问题：
- **Q1 自然感**：agent 自然叫名字 vs 显式调 mention tool，哪个更像真实群聊、哪个观察者更易理解？
- **Q2 误触**：first-name 模糊匹配会不会误触？tool 化能否避免？
- **Q3 可靠性**：tool 化后 LLM 会不会还是自然叫名字而不调 tool？产品上怎么应对？

### 1.2 Q1 自然感 — tool 化对"模拟公司群聊"的产品本体是破坏

Corpit 的产品定位（DSN_1）是**多 agent 模拟公司，给观察者看群聊**。对话的自然感是产品本体，不是 nice-to-have。

| 方案 | 观察者看到什么 | 自然感 |
|---|---|---|
| **文本 @ 语法**（"Bob 你觉得呢"） | 一句自然的话 | 高，和真实群聊一致 |
| **纯 tool 化**（agent 调 `mention_agent("Bob")` 再说话） | 若 UI 不展示 tool call：观察者只看到一句"Bob 你觉得呢"，但系统靠 tool call 唤起 Bob（双轨）；若 UI 展示：观察者看到元操作，对话流被打断 | 中-低（双轨的认知不一致 / 元操作打断） |

**关键洞察**：纯 tool 化要么"对观察者不可见"（那它和文本解析没区别，只是更脆弱），要么"对观察者可见"（那它破坏对话自然感）。两者都不如"文本 @ 语法 + 系统确定性解析"。

**反对意见预判**："tool 调用可以既不可见又确定性"。是的，但那时 tool 的唯一价值是"确定性解析"，而确定性解析用别名字典就能做到（见 1.4 推荐），不需要付出 tool 化的代价（1.3 的可靠性风险）。

### 1.3 Q3 可靠性 — LLM 工具使用率是 tool 化的致命软肋

这是纯 tool 化方案最大的产品风险，必须直说：

- LLM 的本能是**自然语言输出**。让它每次想 @ 人时**先调 tool 再说话**，是反本能的。
- 现状 13 条 Work Principles 已经在反复纠正 agent 行为（不要用 Bash invite、不要编权限请求、要主动查身份、要管 task lifecycle……）。PROD_at_mention 问题 2 的根因 R2 明确指出：**agent 已经学会了"在文本里描述动作 = 看起来在干活"的错误模式**。再加一条"想 @ 必须先调 mention tool"，执行率不可能 100%。
- 失败模式：agent A 想让 Bob 回应，文本里写了"Bob 你觉得呢"，但**忘了调 mention tool**。这时：
  - 若系统 fallback 到名字匹配 → 误触风险回来了，tool 化白做。
  - 若系统不 fallback → Bob 不被唤起，agent A 的意图落空，观察者看到"alice 问了 bob，bob 沉默"，体验更差。
- **产品结论**：tool 化把"系统是否能正确识别 @"这件事，从"代码解析（确定性）"转移到了"LLM 是否遵守 prompt（概率性）"。这是把确定性问题变成概率问题，是产品上的倒退。

### 1.4 Q2 误触 — 根因是"裸名字子串匹配"，不是"没有 tool"

误触的真正根因是 `containsName` 用 `strings.Contains` 做裸名字子串匹配（任何位置出现名字都命中）。Slack/Discord/Teams 全部用"**显式 @ 标记 + ID 解析**"避免这个问题（见第 4 节竞品）。Corpit 只需要：

1. **@ 必须有显式前缀**（`@Bob`，不是裸 `Bob`）。
2. **@ 后的名字用别名字典精确解析**（不是子串匹配）。

这两个约束同时满足"first-name 自然唤起 + 零误触"，且**完全不需要 tool 化**。

### 1.5 产品决策 P1：显式 @ 语法 + 别名字典精确解析；tool 化仅作辅通道

**主通道（Must）**：agent 在回复文本里写 `@<别名>` 触发定向唤起。系统解析规则：
- `@` 前缀词视为 mention token（`@Bob`、`@bob`、`@Bobby`）。
- 每个 agent profile 增加 `Aliases []string` 字段（产品概念，engineer 定结构），如 Bob Wu 的 aliases = `["Bob", "Bobby", "Bob Wu"]`。
- 解析时用**别名字典精确匹配**（`EqualFold` on alias set），**禁用裸名字子串匹配**（删掉 `containsName` 在 mention 判定里的角色，或仅保留作 IGNORED 社交图边的弱信号，不作 mention 判定）。
- 这样 `@Bob` 精确命中 Bob Wu；"Bob 这个 bug"（无 @）完全不触发。

**辅通道（Could，可选，下一迭代）**：提供一个 `corpit_mention_agent(agent_name)` tool，给 agent 一个**显式**的唤起方式，用于"文本里不方便写 @ 但想唤起"的场景（比如"让工程那边看看"指代不明）。**主通道仍是文本 @**，tool 是逃生口不是主路径。

**反方案的明确否决**：
- 否决"纯 tool 化"：见 1.2（破坏自然感）+ 1.3（可靠性软肋）。
- 否决"放开 first-name 裸名字子串匹配"：见 1.4（误触）。
- 否决"维持现状全名匹配"：first-name 永远唤不起，agent 自然语言被忽视，产品体验差。

### 1.6 验收标准（Gherkin）

```gherkin
Scenario: agent 用 first-name 别名 @ 同事，确定性唤起
  Given Agent "Bob Wu" 的 Aliases = ["Bob", "Bobby", "Bob Wu"]
  And mention 解析规则为 "@ 前缀 + 别名字典精确匹配"
  When Agent "Alice" 回复 "@Bob 你怎么看这个方案"
  Then mention 解析应返回 ["bob_wu_id"]
  And Bob Wu 应进入 REPLY_NOW（PROD P1-1 exclusive 排他）
  And 其他未被 @ 的 agent 应静默

Scenario: 文本讨论某人但不 @ ，不误触
  Given Agent "Bob Wu" 的 Aliases = ["Bob"]
  When Agent "Alice" 回复 "Bob 那个 bug 我之前看过，是空指针"
  Then mention 解析应返回 []（无 @ 前缀，不触发）
  And Bob Wu 不应被强制 REPLY_NOW（走正常广播评分管道）

Scenario: agent 自由使用 first-name 不依赖 LLM 调 tool
  Given 系统未注入任何"想 @ 必须调 mention tool"的指令
  When Agent "Alice" 回复 "@Bob 你觉得呢"
  Then Bob Wu 应被唤起（解析发生在系统层，不依赖 Alice 是否调 tool）
```

---

## 方向 2：tool / system prompt 治理的产品原则

### 2.1 产品原则 P2-A：tool 分层（MoSCoW × 场景），核心 always-on 设硬上限

按"是否任何场景都需要"分三层：

| 层级 | 场景 | tool | 数量预算 |
|---|---|---|---|
| **核心 always-on**（Must） | 任何对话都要 | send_message / get_messages / whoami / list_colleagues | **≤ 6 个** |
| **群聊场景**（Should） | 仅 group room 暴露 | create_room / list_rooms / invite_agent / leave_room / remove_member / list_members / direct_message / transition_phase | 场景化注入 |
| **任务场景**（Should） | 仅 task mode / 任务 room | create_task / create_subtask / update_task_status / assign_task / list_my_tasks | 场景化注入 |
| **记忆场景**（Should） | 默认开但可关 | store_memory / search_memory / recall_memory | 场景化注入 |

**核心 always-on 硬上限 ≤ 6** 是产品纪律：超出意味着"这个 tool 不是任何场景都需要"，应该场景化。

### 2.2 产品原则 P2-B：场景化动态注入（防膨胀的真正落点）

当前 `registerAllTools` 全量注册（F2）。产品决策：

- **boot 时不全量注册**，改为按当前 room 类型动态决定 tool 集：
  - DM room：核心 always-on（无 invite/remove/transition，DM 里没意义）。
  - group room：核心 + 群聊场景。
  - task room：核心 + 任务场景 + 群聊场景。
- 记忆工具默认 always-on（任何场景都可能回忆），但可由 corp 配置关闭。
- 这要求在 code 层给每个 tool 加 `Scene` 元数据（产品概念；现有 `ratelimit.go` 的 category 已是雏形，扩展为 scene 即可）。**这是方向 2 的核心落点，也是方向 3 的轻量替代**。

### 2.3 产品原则 P2-C：Work Principles 去重 + tool 引用收敛

F3 指出 13 条规则互相纠正、累计引用 tool 名 14 次。产品决策：

- **合并同主题规则**：rule 1+2（invite 行为）合并为一条；rule 11+12（task lifecycle）合并为一条；rule 3+5（查身份）合并为一条。**目标：Work Principles 从 13 条压到 ≤ 8 条**。
- **tool 引用收敛**：guidelines 层的 tool 列表（L240-263）已经是"一行一 tool"的清单，Work Principles 里不必再次点名每个 tool，改为引用分类（"用 Collaboration Tools 查身份"、"用 Task Tools 管 lifecycle"）。
- **反膨胀预算**：Work Principles 上限 10 条；新增一条必须删一条（或合并），否则规则之间会冲突（已经看到 rule 1 "禁止主动 invite" 和 rule 3 "be proactive 查身份" 在表达上需要小心区分）。

### 2.4 产品原则 P2-D：膨胀的代价（产品影响，非技术）

| 代价 | 产品影响 |
|---|---|
| **响应质量** | tool 多 → prompt 长 → LLM 注意力分散 → instruction following 下降（"lost in the middle"现象）。这会直接削弱方向 1 里"agent 遵守 @ 语法"和 PROD_at_mention 里"agent 不编权限请求"的可靠性——和方向 1、PROD 问题 2 的目标负相关。 |
| **token 成本** | 每条消息带 22 tool 定义 + 13 规则，token 开销线性累计。场景化后 DM 只带 ~6 tool，成本下降可观。 |
| **维护成本** | 规则越多越容易互相冲突，新增规则的边际收益递减（F3 已显疲劳）。 |

### 2.5 用户可控性 P2-E：admin 可看不可改，提供预设档位

- **可看**：admin UI 展示当前 agent 的 tool 集 + 生成的 system prompt（透明度，便于调试 agent 行为）。
- **可改（轻量）**：admin 可切换"预设档位"（精简 / 标准 / 完整），档位映射到 scene 过滤策略。
- **不可改（防破坏）**：admin 不能编辑单个 tool 的 description / input_schema（理由见方向 3 的 1.2）。

---

## 方向 3：tool 定义 DB 化（产品视角论证）

### 3.1 用户诉求
"tool 元数据（name/description/input_schema/category/scene/enabled/version）存系统级 DB（所有 corp 共享）；handler 代码不变；boot 读 DB → 过滤 → 注册 + 生成 system prompt。"

### 3.2 产品结论：反对系统核心 tool 全 DB 化；推荐"轻量 admin + corp 扩展走 MCP"

四个独立的产品论证：

#### 3.2.1 管理员能力假设错位（最关键）
- Corpit 的 corp 管理员是**"模拟公司的观察者 / 产品使用者"**，不是开发者（DSN_1 产品定位）。
- 让他改 description / 调 input_schema = 让他写半结构化 JSON / 理解 LLM 工具选择行为。**这不是他的能力栈，也不是他的诉求**。
- 他的真实诉求是"我希望 agent 别那么话多 / 别主动 invite / 多用 task"——这些靠**预设档位 + 行为规则**就能满足，不需要让他编辑 tool schema。
- **产品意涵**：DB 化打开的"可配置"是给一个**假设的高级用户**的能力，实际用户画像不需要。这是典型的"为选项而选项"产品陷阱。

#### 3.2.2 agent 行为不可控风险
- description 改一个字，LLM 的工具选择行为可能完全变（这是 prompt engineering 的常识）。
- code 定义时，description 变更有 git diff、code review、测试覆盖；DB 化后，DB 是**运行时可变**，admin 误改 = agent 行为漂移，且**难排查**（DB 状态不在 git 里，没有 diff）。
- 这和 PROD_at_mention 问题 2 的 R3（历史上下文污染）同构：**运行时可变的状态会污染 agent 行为的确定性**。Corpit 已经在为"agent 行为确定性"挣扎（13 条规则在纠正），不应该再引入一个运行时可变的工具定义层。

#### 3.2.3 竞品反证：内置 tool 都是 code-defined，DB 化的是"用户扩展层"
- **MCP**（modelcontextprotocol.io，已抓取 HTTP 200）："Each tool is uniquely identified by a name and includes metadata describing its schema." tool 由 **MCP server 代码定义**，client 通过协议发现。MCP server 本身是 code-defined 的进程，不是 DB 行。
- **CrewAI**（docs.crewai.com/concepts/tools，已抓取 HTTP 200）：tool 通过 **`@tool` 装饰器**（code-defined）注册。无 DB。
- **ChatGPT custom GPTs**：用户**配置 API endpoint + schema 来接入第三方 tool**（GPT Actions），这是"用户扩展层"DB 化，不是"系统内置 tool"DB 化。系统内置 tool（如 browsing、code interpreter）是 OpenAI 控制的，用户不能改 schema。
- **业界共识**：系统核心 tool = code-defined（保证一致性 + 可测试 + 版本控制）；用户/第三方扩展 = 配置/DB/MCP（灵活接入）。**把这两层混在一起全 DB 化，是错配**。

#### 3.2.4 跨 corp 共享 vs 隔离 — 混合模型才是对的
- **系统核心 tool（send_message 等）应跨 corp 共享**：所有 corp 用同一份定义，保证 Corpit 产品行为一致（这是产品本体，不应让个别 corp 改）。
- **corp 级自定义（接入第三方系统）应隔离**：corp A 接 Slack、corp B 接 GitHub，各自扩展。这才是"每 corp 不一样"的部分。
- 全 DB 化（系统级共享表）解决的是核心层，但核心层不需要 DB（code 已经跨 corp 共享——所有 corp 跑同一份 Corpit 代码）。**DB 化的真正价值在扩展层**。

### 3.3 产品决策 P3：分层 — 系统 tool 保持 code，扩展走 MCP，admin 只轻量可配

| 层 | 定义方式 | 存储 | admin 可配 | 灰度/版本 |
|---|---|---|---|---|
| **系统核心 tool**（send_message 等 22 个） | code（`tools_*.go` + `prompt.go`） | 不入 DB | 仅 enabled / scene（轻量 admin） | code feature flag |
| **corp 扩展 tool**（第三方接入） | MCP server 协议 | corp 级 DB（注册 MCP endpoint） | 可增删 MCP server | MCP server 自管版本 |
| **tool 元数据**（scene/category/enabled） | code 定义 + admin 覆盖位 | 配置层（非 schema 层） | 可改 enabled/scene | 配置版本 |

**关键否决**：description / input_schema / handler 不入 DB、不 admin 可改。这是 agent 行为确定性的底线。

### 3.4 产品决策 P3 的"不做什么"
- **不做** 系统 tool schema 的 admin UI 编辑器。
- **不做** 跨 corp 的系统级 tool 表（code 已经是这个角色）。
- **不做** tool version 字段的 DB 化灰度（用 code feature flag 更可控、有 git history）。
- **做** admin UI 只读展示 tool 集 + prompt（透明度）。
- **做** admin 可切换 enabled / scene（轻量 admin）。
- **做** corp 级 MCP server 注册（真正的扩展层，方向 3.5）。

### 3.5 tool 插件化是合理方向，但属于扩展层，不是核心层 DB 化
- "corp 安装第三方 tool"是合理产品方向（接 Slack / GitHub / Notion 等），**复杂度可控**（每个 MCP server 自管，Corpit 只做协议桥接）。
- 这不是"把 22 个内置 tool 搬进 DB"，是"在 22 个内置 tool 之外加 corp 扩展层"。Corpit 已有 MCP server 架构（`internal/mcp/server.go`），天然支持。
- **产品价值**：扩展层让 corp 差异化，核心层保证产品一致性。两者不混。

---

## 三方向关系：自洽，不需要系统级 DB

```
方向 1（@mention）
  ├─ 主通道：文本 @ 语法 + 别名字典解析（不占 tool 名额，不增加 prompt）
  └─ 辅通道：corpit_mention_agent tool（可选，下一迭代）
     │
     ▼ 不冲突
方向 2（防膨胀）
  ├─ P2-A：tool 分层 + 核心 always-on ≤ 6
  ├─ P2-B：场景化动态注入（code 加 scene 元数据）
  └─ P2-C：Work Principles 去重压到 ≤ 8
     │
     ▼ 落点是 code 层
方向 3（DB 化 → 改为轻量 admin）
  ├─ 系统 tool：保持 code 定义
  ├─ 元数据：code 加 scene/enabled，admin 可改 enabled/scene（不入 DB schema）
  ├─ 扩展层：corp 级 MCP server 注册（真正的 DB 化价值）
  └─ admin UI：只读展示 + 预设档位切换
```

**三方向产品上自洽**：
- 方向 1 不增加 tool（@ 走文本，不占名额），不加剧膨胀。
- 方向 2 在 code 层加 scene 过滤，是防膨胀的真正落点，不依赖 DB。
- 方向 3 把"用户可配"限制在 enabled/scene + MCP 扩展层，避免全 DB 化的复杂度与风险。
- **组合结论：不需要系统级 tool DB。** 三方向各自的诉求都有更轻量的实现路径。

---

## 4. 竞品/业界参考（一手抓取 + 公开知识）

### 4.1 聊天产品 @mention（产品级竞品）— 全部是"显式标记 + ID 解析"

| 产品 | @mention 格式 | 解析方式 | 裸名字是否触发 |
|---|---|---|---|
| **Slack** | `<@U012AB3CD>`（user ID） | 结构化 token，ID-based | 否（必须 @ 前缀 + 解析为 ID） |
| **Discord** | `<@user_id>` / `<@!user_id>` | 结构化 token，ID-based | 否（数字 ID，名字解析靠 client） |
| **Teams** | `<at>name</at>` + entityId | 结构化标签 + ID | 否 |

**抓取来源**：
- Slack：`https://api.slack.com/reference/surfaces/formatting`（HTTP 200，抓到 `<@U012AB3CD>` / `<@U024BE7LH>` 格式片段）
- Discord：`https://discord.com/developers/docs/resources/message`（HTTP 200，抓到 "user mention" / "role mention" 概念，格式为 `<@user_id>`）

**产品意涵**：所有主流聊天工具的 @ 都是**显式标记 + 确定性解析**，没有一家用裸名字子串匹配。这正面支持方向 1 的推荐（@ 前缀 + 别名字典），否决"放开 first-name 裸名字匹配"。

### 4.2 多 agent 框架（系统级竞品）— agent 间通信全用显式机制

| 框架 | agent 间通信机制 | 是否文本 @ 解析 |
|---|---|---|
| **AutoGen** | `initiate_chat` / `send` 方法（显式消息传递） | 否 |
| **CrewAI** | `delegate_work` tool / handoff（显式委派） | 否 |
| **LangGraph** | supervisor / swarm / handoff + Command + state 路由 | 否 |
| **MCP** | tool 由 server code 定义，client 发现（"name + schema metadata"） | 否（tool 是协议层，非文本） |

**抓取来源**：
- CrewAI：`https://docs.crewai.com/concepts/tools`（HTTP 200，确认 `@tool` 装饰器 code-defined）
- MCP：`https://modelcontextprotocol.io/docs/concepts/tools`（HTTP 200，抓到 "Each tool is uniquely identified by a name and includes metadata describing its schema"）
- LangGraph：`https://langchain-ai.github.io/langgraph/concepts/multi_agent/`（HTTP 200；页面 JS 渲染，机制描述基于公开文档知识）

**产品意涵**：多 agent 系统的 agent 间通信普遍用**显式机制**（message passing / delegation / routing）。但要注意**场景差异**：
- AutoGen / CrewAI / LangGraph 是**后台编排**，对话**不给人看**，确定性 > 自然感。
- Corpit 是**群聊展示**，对话**给人看**，自然感 + 确定性都要。
- 所以 Corpit 不能直接照搬"tool/message passing"模式（会破坏自然感，见方向 1.2），但可以借鉴"显式信号"的精神——落点就是"@ 前缀 + 字典解析"（既显式又自然）。

### 4.3 tool 管理机制（方向 3 竞品）— code-defined 是主流

| 产品/框架 | 内置 tool 定义方式 | 用户扩展方式 |
|---|---|---|
| **MCP** | server 代码定义（name + schema） | 用户接入新 MCP server（协议层扩展） |
| **CrewAI** | `@tool` 装饰器（code） | 用户写新 tool class（code） |
| **ChatGPT custom GPTs** | OpenAI 控制内置 tool（code） | 用户配 GPT Actions（API endpoint + schema，扩展层 DB/配置） |

**产品意涵**：业界共识是**"系统内置 tool = code-defined；用户扩展 = 配置/MCP/DB"**。没有任何主流产品把系统内置 tool 的 schema 放进运行时可改的 DB。这正面支持方向 3 的推荐（核心 tool 保持 code，扩展走 MCP）。

### 4.4 关于"用 WebSearch 查证"的诚实说明
- 本次研究**未使用 WebSearch**：该工具不在当前 agent 的函数接口中（本 agent 仅有 Read / Write / Bash 三个工具）。
- 所有竞品事实通过 **curl 抓取官方文档 HTML**（Slack / Discord / CrewAI / MCP / LangGraph 均返回 HTTP 200，已抓取本地缓存）+ **稳定的公开知识**（Teams mention 格式、AutoGen 消息传递、LangGraph 多 agent 模式为公开标准，文档 URL 稳定）。
- 引用链接均为官方文档稳定 URL，可由 lead/designer 复核。

---

## 5. 给 designer / engineer 的移交要点

### 5.1 方向 1 落点（@mention）
- 在 agent Profile 增加 `Aliases` 字段（产品概念，结构 engineer 定）。
- 重写 `extractMentions`：`@` 前缀 + 别名字典 `EqualFold` 精确匹配。
- 评估 `containsName` 在 mention 判定中的角色：建议降级为仅作 IGNORED 社交图弱信号，不作 mention 判定。
- 不需要新增 `corpit_mention_agent` tool 作为主通道（辅通道可选，下一迭代）。

### 5.2 方向 2 落点（防膨胀）
- 给 tool 定义加 `Scene` 元数据（扩展 `ratelimit.go` 的 category 思路）。
- `registerAllTools` 改为按 room 类型过滤注册（boot 时传 room context）。
- prompt.go Work Principles 去重合并（rule 1+2、11+12、3+5），目标压到 ≤ 8 条。

### 5.3 方向 3 落点（不做全 DB 化，做轻量 admin）
- 不建系统级 tool DB 表。
- tool schema/description 保持 code（`tools_*.go` + `prompt.go`）。
- admin UI：只读展示 tool 集 + prompt；可切换预设档位（精简/标准/完整，映射到 scene 过滤）。
- corp 扩展层：走 MCP server 注册（已有架构，方向 3.5）。

### 5.4 与已有 PROD_at_mention 的衔接
- 本文档**不推翻** PROD_at_mention 的 P1-1（@ exclusive 排他）。
- 本文档**补充** PROD_at_mention 未覆盖的发生学层：agent 如何"发出" @ 信号。
- 两文档组合：PROD_at_mention 定语义层（@ 是定向呼叫），本文档定发生学层（@ 靠显式前缀 + 别名字典，不靠 tool）。

---

## 附：产品决策一句话总结

- **方向 1**：@mention 不 tool 化。用"@ 前缀 + 别名字典精确解析"（Slack/Discord 模式），既支持 first-name 自然唤起又零误触，且不依赖 LLM 调 tool 的概率行为。
- **方向 2**：防膨胀靠"场景化动态注入 + Work Principles 去重"，核心 always-on ≤ 6，规则压到 ≤ 8 条。落点是 code 加 scene 元数据。
- **方向 3**：反对系统核心 tool 全 DB 化（过度 + 错配用户画像 + 竞品反证）。推荐"轻量 admin（enabled/scene 可配）+ corp 扩展走 MCP"。三方向自洽，不需要系统级 tool DB。
