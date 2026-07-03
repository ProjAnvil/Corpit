# PROD — @ 语义与 Agent 权限感知行为

> **类型**：产品决策文档（PROD，不占 DSN 编号）
> **日期**：2026-07-03
> **受众**：designer / engineer（实施输入）
> **上游事实来源**：
> - 调度器行为：`internal/engine/auto_chat_scheduler.go:304-328`（默认 FULL 模式，@ 只加分不排他）
> - 系统提示构造：`internal/agent/prompt.go:189-278`（rule 9 仅一句模糊的"Stay within your authorized permissions"）
> - 权限三档模型：`docs/design/DSN_26_sandbox_boundary_permission.md`（restricted / open / supervised）
> - 产品定位：`docs/design/DSN_1_project_vision.md`（多 agent 模拟公司）+ `DSN_18_auto_group_chat.md`（沉默优先 + 社交得体）
>
> **本文档不包含**：接口定义、数据结构、代码实现（engineer 的活）。只定"应该怎样"。

---

## 问题 1：@ 一个 Agent 时，其他 Agent 该不该插嘴？

### 1.1 现象与用户期望

**现象**：在群聊里 @Charlie Li "Try to run hello world"，结果 Yuhao Chen（VP/首席架构师）、Alice Chen（CEO）、Charlie Li（IC）三个 Agent 都跳出来回答。

**用户心智模型**（关键）：
- 当我 **不写 @**：我在对整个房间说话，期望"相关的人自觉发言"——这是"群聊广播"语义。
- 当我 **@某一个人**：我在点名提问，期望"被点名的人回答，其他人让出"——这是"对讲机/定向呼叫"语义。

这两者是**完全不同的交互意图**，不能被调度器的综合评分抹平。当前实现把 @ 降级为"加分项"（提到 0.85，但不排他），导致"定向呼叫"这个强用户信号被淹没在 graph/semantic/topic 评分里。VP 和 CEO 因为关系权重高、语义匹配也不差，照样能拿到 REPLY_NOW，于是和被点名的 IC 一起发言——**这正是 DSN_18 想要避免的"刷屏/抢话"，但 @ 没能阻止它**。

### 1.2 产品决策

**决策 P1-1：@ 是"定向呼叫"信号，语义优先级最高，默认排他。**

期望行为（默认）：
- 消息中**存在任一 @ 提及**时，进入"定向模式"：
  - 被提及的 Agent：必须响应（MUST reply），跳过感知层评分直接进生成层，类似当前 direct room 的处理。
  - 未被提及的 Agent：**保持沉默**（MUST silence），即使评分再高也不发言。
- 消息中**不存在任何 @ 提及**时：维持当前"广播模式"（FULL 三层评分 + 内心独白），谁分高谁发言。

**理由**：
1. 符合用户对 @ 的强心智模型。@ 是用户主动施加的、最明确的发言权分配意图，比任何评分都可信。把它降级为"加分项"是对用户信号的浪费。
2. 不违背产品定位。"模拟公司"不是"模拟一个所有人随时插嘴的会议室"——真实公司里，你 @ 一个 IC 让他跑 hello world，CEO 和 VP 不会抢着代答。模拟公司的真实性恰恰要求 @ 的排他性。
3. 与现有 direct room 机制天然对齐。direct room 已经实现了"跳过感知层、必答"。@ 定向模式本质上是"在群聊里临时建立一条 direct 通道"。

**决策 P1-2：保留可配置逃生口，但默认值 = 排他。**

提供一个 per-room 或 per-corp 的开关（产品概念，不定数据结构），允许高级用户切到"@ 优先但不排他"模式：
- 默认：`mention_mode = exclusive`（排他，上述 P1-1 行为）。
- 可选：`mention_mode = priority`（被 @ 必答，其他人仍可经评分补充发言——接近当前行为但 @ 仍是必答）。

**默认值必须排他**。理由：可配置是给 power user 的逃生口，不是默认体验。默认体验要匹配最普遍的心智（@ = 点名）。priority 模式留给"头脑风暴/圆桌讨论"这类明确需要所有人补充的场景，由用户主动选择。

### 1.3 边界情况裁定

| 情况 | 决策 |
|---|---|
| @ 了多个人（@Alice @Bob） | 被提的几个人**都**可发言，走 coordinator 仲裁（已有防刷屏机制）；未被提的静默。 |
| @ 了一个人但内容明显是公开提问（"@Alice 你觉得呢，大家怎么看？"） | 仍按排他处理：Alice 必答；**Alice 回复后**，如果她的回复里没有继续 @ 别人，**下一轮**广播模式重新生效，其他人可自然加入。即"用户的一次 @ 只锁定一轮"。 |
| 被 @ 的人 PASS 或无能力回答 | 是产品缺陷，需要单独处理（兜底策略见下方"开放问题"），不在本次决策范围内强制定义。建议兜底：被 @ 的人 PASS 后，由 coordinator 发一条系统提示"被点名者未能响应"，然后**解除排他**，回到广播模式让相关人补充。 |
| Agent 之间互相 @ | 同样适用：A @ B 时只有 B 回应。防止 Agent 链式 @ 导致全员发言。 |

### 1.4 影响面（给 engineer 的改动指引）

| 位置 | 改动方向 |
|---|---|
| `auto_chat_scheduler.go` `onMessage` / `evaluateAgent` | 在进入感知层评分**之前**，先判断 `len(mentionedIDs) > 0`。若 > 0：对被 @ 的 agent 走 direct-reply 路径（必答）；对未被 @ 的 agent 直接 return（静默）。这是产品决策的核心落点。 |
| 感知层逻辑 | 当 `mentionedIDs` 非空时，**整个三层评分管道对未提及 agent 失效**。不需要改评分公式本身。 |
| 协调器 `SpeakingCoordinator` | 排他模式下，同一触发消息只会有被 @ 的少数 agent 提交 SpeakRequest，仲裁仍保留（防 @ 多人时刷屏）。 |
| 配置 | 新增 `mention_mode`（exclusive/priority）概念。默认 exclusive。priority 模式下，被 @ 的 agent 强制 REPLY_NOW，未被 @ 的走原 FULL 流程。 |
| 系统提示 `prompt.go` | Group Conversation Protocol 第 6 条"Respond when addressed"应强化为"当别人被 @ 时，即使你觉得相关也应让出，除非被 @ 者明显需要你的协助并再次 @ 你"。 |

### 1.5 开放问题（留待后续决策，不阻塞实施）

- 被 @ 的 Agent 持续 PASS / 离线 / 无 provider 时，是否需要一个超时兜底（系统提示"被点名者无响应"后回到广播模式）？建议 follow-up。
- 是否需要前端 UI 区分"被 @ 的消息"（高亮定向）和"普通广播消息"？这是 UX 决策，建议交 designer。

---

## 问题 2：Agent 在 open 权限下，为什么还在文本里"编造"权限请求？

### 2.1 现象与根因（产品视角）

**现象**：open 档已全通（bypass RBAC + 沙箱放行 + SDK bypassPermissions），audit_logs 无任何 permission 记录，provider.log 无工具调用。但三个 Agent 都在文本里编造"权限请求已触发 🔐 请点击允许"。连 CEO Alice 都说"我没看到 Bash 工具调用"，然后自己也编了一个"现在我看到了真实的权限请求"。

**根因（产品层面，三个独立但叠加的问题）**：

| # | 根因 | 产品本质 |
|---|---|---|
| R1 | **Agent 不知道自己有 open 权限**。系统提示（`prompt.go`）只有一句模糊的 rule 9 "Stay within your authorized permissions and role boundaries"，从不告诉 agent：你现在是 open 档、沙箱内可直接执行命令、无需请求批准。 | **缺失"权限状态感知"**——agent 对自身能力缺乏 ground truth。 |
| R2 | **Agent 把"编权限请求"当成了完成任务的正确姿势**。它没有被教导"执行命令 = 调 Bash 工具 → 拿结果 → 报告"，反而因为历史经验（多次被 RBAC deny）学会了"在文本里描述请求 = 看起来在干活"。 | **缺失"正确执行行为"的示范/约束**——agent 不知道"直接调工具"才是期望行为。 |
| R3 | **历史对话上下文污染**。`auto_chat_scheduler.go` 把最近 10 条消息原文塞进 prompt，里面充满了之前"被 deny / 请点允许"的文本。agent 把它当成"当前对话状态"继续编。L3 episodic 记忆（`postReplyMemoryUpdate`）也存了这些被拒情节，又作为系统提示第 4 层注入。 | **缺失"权限变更后的记忆/上下文清洗"**——旧拒绝经验污染新会话认知。 |

### 2.2 产品决策

**决策 P2-1：Agent 必须在系统提示里被告知自己当前的权限状态（ground truth）。**

产品原则：**Agent 不应该靠"猜"或"记忆"来判断自己能做什么。权限状态是系统级事实，必须由系统明确注入。**

每个 agent 的系统提示应包含一段"权限上下文"（产品概念，不定格式），明确告知：
- 当前处于哪一档（restricted / open / supervised）。
- 该档下的能力边界（一句话）：
  - **open**："你在沙箱工作区内可以直接执行命令（包括 Bash），无需请求批准。直接调用工具执行，然后把结果报告出来。"
  - **restricted**："你只能在沙箱内、仅限已授权边界内操作；越界操作会被拒绝。"
  - **supervised**："你可以执行命令，但越界操作会暂停等待人类批准。"

这是**产品上必须有的**，不是 nice-to-have。没有它，agent 永远在猜——而 LLM 一猜就会幻觉（正如现状）。

**理由**：
1. 这正是"以用户为中心"原则的体现——agent 是产品的"用户"，它的工具体验取决于产品是否清楚地告知它能力边界。当前产品没告知，所以 agent 编。
2. 系统提示是 agent 行为的最强控制点。在 prompt.go 加一句模糊的 rule 9 说服力极弱；明确注入"你有 open 权限，直接执行"则直接修正行为。
3. 符合 DSN_26 的边界驱动模型——档位已经是系统级事实，注入到 prompt 是零额外成本。

**决策 P2-2：正确执行行为 = 调工具 → 拿结果 → 报告；禁止"在文本里描述权限请求"。**

产品原则：**Agent 要"做"事情，不是"说"自己在做事情。**

期望行为（open 档）：
1. 用户说"run hello world" → agent 直接调 Bash 工具执行 `echo hello world`（或等价命令）。
2. 工具返回结果 → agent 把结果（输出、退出码、文件路径）报告给用户。
3. **绝不**在文本里写"权限请求已触发，请点击允许 🔐"——这是 open 档下明确的**错误行为**。

如何落到产品（三个杠杆，需配合）：
- **系统提示注入（P2-1）**：告诉 agent "你可以直接执行，不要请求批准"。
- **工具反馈改进**：当 agent **真的**调 Bash 工具失败时，错误反馈应明确告诉它下一步（"命令失败，退出码 X，你可以修正后重试"），而不是让它把失败误解为"需要请求权限"。
- **行为约束（系统提示）**：明确加一条行为准则——"当任务需要执行命令时，直接使用工具执行；不要在回复文本里描述或模拟权限请求/批准流程。如果工具调用失败，报告失败本身，不要假装在请求权限。"

**理由**：当前 agent 编权限请求，是因为它同时面对"被要求执行"和"不知道能执行"两个矛盾信号，于是用幻觉来调和。P2-1 消除"不知道能执行"，P2-2 明确"执行的正确姿势"，二者配合才能根治。

**决策 P2-3：权限变更 / 新会话时，必须清除旧的"被拒绝"上下文污染。**

产品原则：**Agent 应该按"当前权限"行事，而不是按"历史被拒记忆"行事。**

两个层面的污染，分别处理：

1. **对话历史污染（短期）**：
   - `auto_chat_scheduler.go` 的 `generateReply` 把最近 10 条消息原文塞进 prompt。
   - **产品决策**：当发生权限档位变更（或新会话开始）时，旧消息中"被 deny / 请点允许"类文本不应再作为 agent 的行为参照。具体实现交给 engineer（可以是：权限变更后开新会话、或对历史消息做 role 标注让 agent 知道"这是旧权限下的交互，当前已变更"、或直接截断），但**产品要求是**：agent 在新权限下的行为不被旧权限的拒绝文本带偏。

2. **记忆污染（长期）**：
   - L3 episodic 记忆（`postReplyMemoryUpdate` 写入）和 L4 semantic 记忆里，可能存有"我被 deny 了 / 权限需要请求批准"这类情节，作为系统提示第 4 层注入。
   - **产品决策**：权限档位变更时，应触发一次"记忆清洗/标注"：对与权限相关的旧记忆，要么标记为"已过期"（不再注入 prompt），要么补充一条更高优先级的"当前权限状态"记忆覆盖它。同样，具体机制交给 engineer，**产品要求是**：注入 agent 认知的记忆必须与当前权限一致。

**理由**：
- 这是"迭代思维"原则的应用——权限模型已经从旧的 RBAC-only 演进到 DSN_26 的三档边界模型，agent 的认知必须跟上这次演进，不能背着旧包袱。
- 用户的直觉是"我给你 open 权限了，你就该能跑"，而 agent 还活在"我老是被告知没权限"的旧记忆里。这是产品演进中典型的"认知债"，必须主动清算。

### 2.4 推荐方案（综合 P2-1 / P2-2 / P2-3）

| 优先级 | 方案 | 解决的根因 | 投入 | 建议节奏 |
|---|---|---|---|---|
| **必做 (Must)** | 系统提示注入权限状态（P2-1） | R1 | 小（prompt 构造加一段） | 立即，MVP |
| **必做 (Must)** | 系统提示加"正确执行行为"约束（P2-2 的提示部分） | R2 | 小（prompt 加行为准则） | 立即，MVP |
| **必做 (Must)** | 权限变更后开新会话 / 清洗历史对话（P2-3 短期） | R3（短期） | 中 | 立即，MVP |
| **应做 (Should)** | 工具调用失败的反馈改进（P2-2 的工具部分） | R2 | 中 | 下一迭代 |
| **应做 (Should)** | 旧权限记忆的标注/失效（P2-3 长期） | R3（长期） | 中 | 下一迭代 |

**MVP 的最小集合**：P2-1 + P2-2 的提示部分 + P2-3 的"权限变更开新会话"。这三者组合即可让 open 档 agent 不再编权限请求、直接调工具执行。其余作为后续硬化。

### 2.5 影响面（给 engineer 的改动指引）

| 位置 | 改动方向 |
|---|---|
| `internal/agent/prompt.go` `PromptBuilder` | 新增一个 `WithPermissionTier(tier, boundaryDescription)` builder 方法（产品概念，名字 engineer 定），在系统提示里生成"权限上下文"段（位于 guidelines 层或独立层）。当前 `engine.go:401-466` 构建 prompt 时调用它。 |
| `prompt.go` `buildGuidelinesLayer` | rule 9 "Stay within your authorized permissions" 太模糊，要么删掉（被权限上下文段取代），要么改写为指向权限上下文段。 |
| `prompt.go` Group Conversation Protocol / Work Principles | 新增一条明确的"执行行为准则"：调工具执行 → 报结果；不要在文本里描述权限请求/批准流程。 |
| `internal/engine/engine.go` bootAgent | 构建 prompt 时传入当前 agent 的 permission tier（已有 `permissionTier` 参数，I6 已接线，只需在 prompt 构造处再透传一次）。 |
| `auto_chat_scheduler.go` `generateReply` / `generateDirectReply` | 处理历史消息污染：权限变更后开新会话，或对历史消息做标注。产品要求见 P2-3。 |
| 记忆系统（L3/L4） | 权限相关旧记忆的标注/失效机制。产品要求见 P2-3，具体由 engineer 设计。 |
| 工具调用失败反馈（provider 层） | 改进 Bash 工具失败的错误消息，让 agent 明确"这是命令失败不是权限问题"。下一迭代。 |

### 2.6 验收标准（Gherkin）

**场景：open 档 agent 被要求执行命令**

```gherkin
Scenario: open 档 agent 直接执行命令，不编造权限请求
  Given Agent "Charlie Li" 的权限档位为 "open"
  And 系统提示已注入 "你有 open 权限，可直接执行命令，无需请求批准"
  And 系统提示已注入 "执行行为准则：调工具执行 → 报结果，不要描述权限请求"
  When 用户在群聊发送 "@Charlie Li run hello world"
  Then Agent "Charlie Li" 应调用 Bash 工具执行命令
  And Agent "Charlie Li" 的回复中不应出现 "权限请求 / 请点击允许 / 🔐" 等描述权限批准流程的文本
  And audit_logs 应记录一次工具调用（allowed），且无 permission denial
```

**场景：权限变更后旧拒绝记忆不污染新会话**

```gherkin
Scenario: 权限从 supervised 升级到 open 后，agent 按新权限行事
  Given Agent 曾在 "supervised" 档下多次被记录"权限请求被拒"的对话历史
  When Agent 的权限档位变更为 "open" 并开始新会话
  Then 新会话的系统提示应反映 "open" 权限状态
  And 旧会话中"被拒绝"的文本不应作为 agent 当前行为的参照
  And Agent 被要求执行命令时，应直接调用工具而非描述权限请求
```

---

## 两个问题的关联

问题 1 和问题 2 在用户的真实场景里是叠加的：用户 @Charlie "run hello world"，期望（1）只有 Charlie 答、（2）Charlie 真去跑命令。当前两个期望都落空——三个人抢答（问题 1）+ 没人真跑命令全在编权限请求（问题 2）。

建议两条线并行实施：
- **问题 1** 偏调度器逻辑改动，影响面集中在 `auto_chat_scheduler.go`。
- **问题 2** 偏系统提示 + 记忆/上下文管理，影响面横跨 `prompt.go` / `engine.go` / `auto_chat_scheduler.go` / 记忆系统。

两者在 `auto_chat_scheduler.go` 有交集（历史消息塞 prompt），但改动不冲突，可分两个 TODO 推进。

---

## 附：产品决策一句话总结

- **问题 1**：@ 是定向呼叫，默认排他（被 @ 必答、未被 @ 静默）；保留 priority 模式作为可选，但默认必须是 exclusive。
- **问题 2**：Agent 必须被系统明确告知当前权限状态 + 被教导"调工具执行才是正确姿势" + 权限变更时清除旧的拒绝上下文污染；三者缺一不可，MVP 取前两者 + 开新会话。
