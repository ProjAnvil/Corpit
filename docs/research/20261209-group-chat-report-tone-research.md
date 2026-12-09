# 20261209 群聊汇报感研究

状态：研究完成，未改代码。
范围：Corpit 群聊回复形态的成因与机制层解法。
方法：代码链路核查 + 线上数据库实测 + 中英文资料对照。

---

## 0. 结论

**没有返回模板声明。** 全仓检索未找到「agent 返回必须按汇报模板」的代码。

汇报感来自输入形态，不来自输出约束。模型每轮收到的是一份文档，不是一段对话。

五个机制因素按影响力排序：

1. 整段 transcript 压成单条 HumanMessage。
2. 历史消息没有消息角色，没有收件人，`reply_to` 全表未用。
3. 场景标签是流程语义：Phase、Room Purpose、SYSTEM 事件。
4. 系统提示是组织文档。每轮还追加管理岗边界提醒。
5. 历史格式自增强。压缩器默认关闭。

可解决。解法在 harness 数据结构层，不在 prompt 文案层。

**关键前提：观测房间是任务房，不是闲聊房。** 该房间用于交付 Golang 工程。交付物汇报在此房间是合理行为。产品若想要「聊天」，先要区分房间类型。

---

## 1. 用户问题与约束

原始问题：

> 群聊的内容，看上去不像是在聊天，而是每一个人进行一个汇报的感觉，尽管每个 agent 都声称，自己不是在汇报。agent 的返回，我们难道有声明一定要返回什么模板吗？我不太希望再在 prompt 里声明，「agent 的回答要贴近生活化」这种。我们有办法解决类似的问题吗？这个问题属于开放性问题，你先研究，不用直接写代码。

约束三条：

- 不加风格类 prompt 文案。
- 不写生产代码。
- 先给研究结论。

本报告遵守以上三条。全部结论可由代码位置与线上数据复核。

---

## 2. 检索范围

### 2.1 代码链路

| 层 | 文件 | 作用 |
|---|---|---|
| 群聊主路径 | `internal/engine/event_scheduler.go` | decide 门 + `rt.Chat` + 上下文组装 |
| 上下文组装 | `internal/agent/context/assembler.go` | 取历史、压缩、渲染 |
| 场景渲染 | `internal/agent/context/scene.go` | 房间头、Phase、消息行、footer |
| 系统提示 | `internal/agent/prompt.go` | 十层组织文档 |
| 提示文案 | `internal/agent/promptstrings.go` | 中英双语字面量 |
| 每轮边界 | `internal/engine/capability.go` | `RoleBoundaryReminder`（2026-12-09 已删除，见 §5.4 更正） |
| provider 入口 | `internal/provider/langchain.go` | `QuerySync` |
| 消息转换 | `internal/provider/langchain_convert.go` | `toLangChainMessages` |
| decide 图 | `internal/provider/langchain_graph.go` | `buildDecidePrompt` / `answerNode` |
| decide 上下文 | `internal/engine/reply_decide.go` | `buildReplyDecideContext` |
| 编排调度 | `internal/engine/orchestration_scheduler.go` | mode 指令 |
| 自由群聊 | `internal/engine/auto_chat_scheduler.go` | `generateReply` |
| 启动装配 | `internal/engine/engine.go` | `bootAgent` / 预算 |
| 消息存储 | `internal/storage/repository/message_repo.go` | `reply_to` 字段 |

### 2.2 线上数据

- 全局库：`~/.corpit/corpit.db`。只有配置表，无消息。
- 公司库：`~/.corpit/corps/Corpit IT/corp.db`。含 `messages`、`chatrooms`、`decision_records`。
- 观测房间：`01KXDBTQGV4EQR82YVQDEX85JP`，`Golang Hello World 项目`。
- 时间窗：2026-07-13 建房间，2026-10-15 至 2026-12-08 有 agent 发言。

### 2.3 外部资料

中英文资料用于框架佐证，不用于证明本项目因果。详见第 6 节。

---

## 3. 直接回答：有没有返回模板

### 3.1 全仓检索结果

检索词：`汇报|报告模板|输出格式|按以下|请按|固定格式|模板输出|status report|report template|output format|respond with a|format your|structure your|must include|用以下格式`。

命中 16 行。分类如下：

| 类别 | 行数 | 例子 |
|---|---|---|
| 测试断言与英文失败文案 | 9 | `must include` 出现在 assert 字符串 |
| 组织语义字面量 | 3 | `# 汇报关系`、`汇报对象`、`**汇报链**` |
| 集成测试提示词 | 2 | `审查输出格式：` 位于 `tests/integration/` |
| 注释 | 2 | `status reports initialized` |

运行时 answer 路径没有模板声明。

### 3.2 运行时仅有两处输出协议

协议一：`[PASS]`。`scene.go:282-286` 与 `event_scheduler.go:1000-1007`。

```
Respond to the conversation above as yourself. Keep your response focused and relevant.
If you have nothing new or meaningful to add ... respond with exactly: [PASS]
Do NOT repeat what others already said. Do NOT add filler like "I agree" unless you have a substantive point.
```

协议二：decide 阶段 JSON。`langchain_graph.go:296-298`。

```
{"thinking":"...","action":"REPLY或SILENCE","reason":"..."}
```

协议二只作用于决策门。它不进入回复正文。

### 3.3 「汇报」一词确实存在，但语义不同

`promptstrings.go:84/93/98` 与 `promptstrings.go:118`：

```
汇报对象
# 汇报关系
**汇报链**
你负责决策、拆解与验收。
```

这些是组织树元数据，用于抑制角色漂移。它们描述「谁向谁汇报」，不描述「回复怎么写」。

模型仍会接收该词。词汇 priming 属于第 5.4 节因素，不属于输出模板。

### 3.4 结论

**没有声明返回模板。** 用户猜测不成立。

系统也没有规定「必须生活化」。9 条行为准则里，3 条管发言，9 条管工具、成员、权限、任务、验收。发言层规则是「有话才说」「不重复」「简洁」。这些规则鼓励实质贡献，反而推远闲聊。

---

## 4. 线上数据：汇报感的量化

### 4.1 房间语义

```
name    = Golang Hello World 项目
purpose = 协作开发一个 Golang Hello World 程序，包含项目搭建、代码实现和质量保障
phase   = execution
room_type = group
```

SYSTEM 消息 6 条：

```
Alice Chen joined the room
Bob Wu was invited by Alice Chen
Charlie Li was invited by Alice Chen
Eve Wang was invited by Alice Chen
Yuhao Chen was invited by Alice Chen
Room phase changed: planning → execution
```

任务启动消息也进入历史：

```
Starting work on '验证 golang-hello-world 工程质量门禁并出具测试报告'.
```

该房间的输入语义是项目执行会。不是闲聊。

### 4.2 44 条 agent 消息的统计

`messages` 表共 58 条。其中 44 条由在册 agent 发出。

| 指标 | 数值 |
|---|---|
| 消息长度 min / 中位数 / 均值 / max | 48 / 1240 / 1104 / 3006 字符 |
| 带 Markdown 标题 `##` | 26/44 = 59% |
| 带代码围栏 ``` | 22/44 = 50% |
| 带表格 `|---|` | 16/44 = 36% |
| 带「## 一、」编号小节 | 11/44 = 25% |
| 含交付物声明（已保存/已改签/复核/实测/签字） | 35/44 = 80% |
| 含 `@某人` | 34/44 = 77% |
| 明确否认「听汇报」 | 12/44 = 27% |

### 4.3 首条消息即为结构化文档

2026-07-13 09:10:12，Alice Chen 第一条发言：

```
大家好！

我们即将启动一个新的迷你项目：**Golang Hello World**。

## 项目目标
...

## 团队分工
- **@Bob Wu**（架构师）— 负责项目结构设计和技术规范
...
```

首条消息带 `##` 标题与分工清单。后续每一轮 prompt 都把这条消息放进历史。历史成为 few-shot 样本。

### 4.4 否认句本身是模式的一部分

用户观察到「每个 agent 都声称自己不是在汇报」。数据支持：27% 的消息含否认句。

样例：

```
不是听汇报——确认成立，而且我把补丁写好并验证过了，但不落盘。
我读了磁盘上的两份文件（不是读汇报）。
我这条通道也没有 shell——别再等我们三个中的任何一个了。
```

否认句被后续轮次复制。否认不改变回复结构。结构仍是标题、表格、代码围栏、交付清单。

### 4.5 小结

汇报感有可测量形态：长文本、Markdown 骨架、交付物主张、对群体陈述。

`@某人` 占 77%。agent 确实点名。但点名之后仍交付一份文档。

---

## 5. 机制归因

### 5.1 整段 transcript 压成单条 HumanMessage

这是最大因素。

`langchain_convert.go:89-91`：

```go
func toLangChainMessages(prompt string) []messages.Message {
	return []messages.Message{messages.Human(prompt)}
}
```

`langchain.go:451`：

```go
out, err := agent.Invoke(ctx, toLangChainMessages(prompt))
```

`event_scheduler.go:928-1009` 把全部内容拼进一个字符串：

```
[Current Room: "Golang Hello World 项目" (ID: ...)]
[Room Purpose: 协作开发一个 Golang Hello World 程序...]

[Chat Room Conversation — Phase: execution]

[SYSTEM] Alice Chen joined the room
[Alice Chen] 大家好！ ... ## 项目目标 ... ## 团队分工 ...
[Bob Wu] 收到。分工按 Alice 的安排 ... ## 项目结构 ...
...

---
Respond to the conversation above as yourself. Keep your response focused and relevant.
If you have nothing new or meaningful to add ... respond with exactly: [PASS]
Do NOT repeat ...
```

模型看到一条 Human 消息。消息内容是一份带标题的会议纪要。模型任务是「对上文作出回应」，不是「在对话里接下一句」。

对话任务变成文档续写任务。文档续写自然产出文档。

补充：该 agent 自己以前说过的话，也以 `[Alice Chen] ...` 出现在本轮 Human 消息里。模型没有「我上轮说过 X」的 assistant 记忆。身份每轮从 system prompt 重建。重建后的第一句话倾向正式陈述。

### 5.2 没有消息角色，没有收件人，`reply_to` 全表未用

`scene.go:229-253` 把每条历史渲染成：

```go
return fmt.Sprintf("[%s] %s\n", sender, msg.Content)
```

方括号是纯文本前缀。不是消息角色。

`messages` 表有 `reply_to` 列。迁移、repo、DTO、前端类型都已接通。实测 58 条消息里 `reply_to`  populated = 0。

```
reply_to populated: 0 / 58
```

footer 只说 `Respond to the conversation above`。没有指明最后一句来自谁。没有指明本轮要回给谁。

decide 阶段有触发消息与发送者。`buildDecidePrompt` 用 `=== 新消息 ===` 与 `=== 发送者画像 ===`。但这些信息不进入 answer prompt。

结果：模型对「房间」发言，不对「人」发言。对群体发言的体裁是简报。

### 5.3 场景标签是流程语义

`scene.go:198-216` 与 `event_scheduler.go:983`：

```
[Chat Room Conversation — Phase: execution]
[Room Purpose: 协作开发一个 Golang Hello World 程序...]
[Orchestration Mode: sequential]
Recent conversation:
```

`scene.go:292-303` 的 mode 指令：

```
You are in a strict sequential turn chain (A→B→C). Speak directly to the topic.
This is a concurrent round. All members speak in parallel. Provide your independent perspective.
This is an orchestrated group chat. The orchestrator decides who speaks next.
```

`scheduler_configs` 的 `default_strategy = round-robin`。

Phase、Purpose、Orchestration、turn chain 都是流程词。它们把场景框成会议或流水线。轮转策略让每人轮流交一份独立陈述。轮流交陈述读起来就是逐一汇报。

### 5.4 系统提示是组织文档，每轮还追加管理岗提醒

`prompt.go:143-157` 的十层顺序：

```
# 角色定义
# 组织上下文
# 汇报关系
# 你的技能
# 你的记忆
# 关系上下文
# 你的执行权限
# 你的职权
# 工作区
# 行为准则
```

层名全是 `#` 标题。输入是规格书。

#### 更正（2026-12-09）

初稿称 `engine.go:818-821` 每轮把边界提醒附到 Human 消息末尾。实测该路径**从未生效**。

- `bootAgent` 写入构造期 `opts`，存为 `p.opts`
- `Runtime.buildQueryOptions` 只填 `OnRetry` 与 `ToolApprovalCallback`
- `withBoundaryReminder(prompt, opts)` 读调用期 `opts`，字段恒为空，原样返回

只有 `p.opts.SystemPrompt` 进入模型。`RoleBoundaryReminder` 字符串从未到达模型。

该层已删除（`provider.QueryOptions.BoundaryReminder`、`RoleBoundaryReminder`、`withBoundaryReminder`）。
当前行为：角色、授予、禁止全在 system prompt。`# 你的职权` 的 `AuthorityDelegate` 仍写「你负责决策、拆解与验收」。

效力判断因此下调。管理岗语域来自 system prompt 的层标题与层内容，不来自每轮复述。
权重低于初稿估计，但方向不变：输入是组织规格书。

12 条行为准则里，规则 4 至 12 讲工具、成员、权限、委派、验收、任务状态。只有前 3 条讲发言。

### 5.5 历史格式自增强，压缩器默认关闭

`assembler.go:348-358` 有压缩路径。`engine.go:1370-1383`：

```
ContextBudgetTotal = 0 时，History = math.MaxInt32
```

注释明说：默认预算不触发压缩，输出与 legacy 路径字节等价。

于是每轮都把原始长消息喂回去。长消息带标题、表格、代码围栏。它们成为 in-context 示范。示范逐轮累加。

`formatMessage` 不做归一化。Markdown 原样保留。

这是自增强回路：结构化输出 → 进入历史 → 成为下一轮示范 → 更结构化的输出。

`decide` 门也参与。footer 要求 `substantive point`，禁止 `I agree` 类填充。闲聊里大量正常回复属于填充。系统把这些回复判为无价值。剩下的合法回复只剩「实质贡献」。在任务房，实质贡献就是交付物与验证结论。

### 5.6 因素汇总

| 序号 | 因素 | 位置 | 影响 |
|---|---|---|---|
| 1 | 单条 HumanMessage | `langchain_convert.go:89` | 对话变文档 |
| 2 | 无角色 / 无收件人 / `reply_to` 未用 | `scene.go:252`、`message_repo.go:37` | 对群体发言 |
| 3 | 流程场景标签 | `scene.go:198`、`orchestration_scheduler.go:650` | 会议语义 |
| 4 | 组织文档 + 职权层 | `prompt.go:143`、`promptstrings.go:115-118` | 汇报语域 |
| 5 | 历史自增强 + 压缩关闭 | `engine.go:1382`、`assembler.go:390` | 格式收敛 |

---

## 6. 外部资料佐证

资料只提供框架，不证明本项目因果。

**Conversation Flattening。** 英文资料把「多轮对话压成单条线性文本」定义为 conversation flattening。指出的后果：turn 边界消失、说话人归属变弱、指令层级变模糊。与本项目的 `toLangChainMessages` 形态一致。

**Recipient-relative projection。** 一篇日文技术文章给出群聊实现对照。同一份群聊日志，发给 A 时 A 的历史行映射为 assistant，发给 B 时 B 的历史行映射为 assistant。作者称这不是中性转换。Corpit 当前没有这层映射。全部历史都是 Human 文本。

**上下文污染导致格式退化。** 中文资料把该现象归因于 in-context learning。前几轮错误格式会污染后续上下文，模型模仿错误格式。建议做法：定期清理上下文、隔离格式示范。对应本项目的压缩器与 history 归一化。

**人格漂移 / 回归默认。** 中文资料描述自我参照锚定：模型适应自己先前输出的风格与长度，近期输出的连贯性压过远处 system prompt。另有基准类资料报告漂移模型回复长度膨胀，格式依从下降。对应本项目的 1240 字符中位数与 59% 标题率。

**注意。** 博客类资料权威性有限。数字不可直接移植到本项目。本项目结论以代码与数据库实测为准。

---

## 7. 机制层解法

全部方案不写「回答要贴近生活化」。

### 7.1 A 类：改输入结构

#### A1 原生消息角色（优先级最高）

机制：把 `Assemble` 产出的 transcript 拆成消息数组。

- 当前 agent 自己以前的输出 → `messages.AI`。
- 其他人的输出 → `messages.Human`，内容保留 `Name: ` 前缀。
- 系统事件 → 独立 `System` 或受控块，不与普通发言混排。
- room header / Phase / footer → 保留为一条 Human 指令，或移到 system prompt。

改动点：`internal/provider/langchain_convert.go`、`internal/agent/context/assembler.go`、`internal/provider/langchain.go`。

代价：langchain-golang 需支持多消息输入与 tool-call 历史。工具轨迹的历史消息要单独映射。`fromLangChainMessages` 的过滤逻辑要同步改。

风险：破坏现有 prompt 字节等价测试。`scene_test.go` 有逐字节断言。需要新测试基线。

收益：模型任务从「续写文档」回到「接下一句对话」。不需要任何风格文案。

#### A2 注入结构化收件人

机制：`AssembleRequest` 已有 `Trigger` 字段，为空未用。填入触发消息 ID、发送者、发送者角色。渲染成事实行：

```
The message you are answering is from Bob Wu. It says: ...
```

这是路由事实，不是风格指令。

改动点：`internal/agent/context/assembler.go`、`scene.go`、`event_scheduler.go`。

代价：`buildReplyDecideContext` 已在算触发消息。可复用，避免重复查询。

风险：事实行仍是 prompt 文本。要控制长度，避免变成新模板。

#### A3 历史归一化与压缩

机制：两条独立开关。

- 给 `formatMessage` 加 chat 模式：历史消息转纯文本，去 Markdown 标题、表格、代码围栏。
- 打开 `ContextBudgetTotal`，让 `ConversationCompactor` 生效。长历史压成摘要。

改动点：`scene.go`、`engine.go:1374`、`assembler.go:353`。

代价：摘要丢失原文细节。任务房复核类发言依赖原文数字。

风险：任务房不能归一化。需要按房间类型分档，见 B1。

### 7.2 B 类：改场景与数据模型

#### B1 房间类型：任务房 vs 聊天房

机制：`chatrooms` 增加会话类型，或用 `room_type` + `purpose` 判定。Assembler 按类型选 `SceneSpec`。

| 维度 | 任务房 | 聊天房 |
|---|---|---|
| Phase 头 | 保留 | 去掉 |
| Room Purpose | 保留 | 去掉 |
| SYSTEM 事件 | 保留 | 过滤 |
| 历史窗口 | 长 | 短 |
| 工具面 | 全 | 收紧任务工具 |
| 结构契约 | 允许标题 | 只允许连续文本 |

这是本报告中收益/成本比最高的一项。它不要求模型改变，只要求系统不再把闲聊房当项目会。

代价：`chatrooms` 加列，需要 corp 迁移。现有房间要定默认值。

风险：现有 15 个房间默认成任务房会保留旧行为。需要显式提升为聊天房。

#### B2 组织语义改为按需加载

机制：`corpit_org_tree` 工具已存在。把 `# 汇报关系`、`汇报对象`、`汇报链` 从常驻 system prompt 移到该工具返回。system prompt 只留一行身份。

`AuthorityDelegate` 的「你负责决策、拆解与验收」作用于所有缺 `exec.*` 的 agent。这是管理岗语域。它抑制执行，同时抬高汇报语域。该项已在 system prompt，无需每轮复述。

改动点：`prompt.go`、`capability.go`、`engine.go:821`。

代价：组织事实不再每轮可见。委派判断可能变弱。需要 A/B 验证。

风险：与已完成的角色漂移抑制目标冲突。此方案要与第 3 节结论一起评估，不建议单独上。

#### B3 落地 `reply_to` 与轮次策略

机制：`messages.reply_to` 已端到端存在，值为空。调度器写消息时填入触发消息 ID。上下文渲染时带上「回复谁」。

轮次策略增加成对往来。当前 round-robin 让每人各交一份。改成「发言者 + 被点名者」连走两轮。

改动点：`event_scheduler.go` 的 `SendMessage` 调用、`internal/engine/mention.go`、`scene.go`。

代价：调度复杂度上升。要防死循环与自回复。

### 7.3 C 类：改输出契约与评测

#### C1 结构契约（慎用）

机制：在 harness 边界按房间类型做输出校验。聊天房拒绝带 `##` 标题、表格、代码围栏的回复，要求重生成或降级为纯文本。

这是硬约束，不是 prompt 文案。

代价：可能误伤合理的技术回答。重生成增加延迟与成本。

判断：优先级低。A1 与 B1 生效后，此项大概率不需要。

#### C2 可回归评测指标

先建指标，再谈「解决」。指标全部可从 `messages` 表算出：

| 指标 | 当前观测值 |
|---|---|
| 回复长度中位数 | 1240 字符 |
| 带 `##` 标题比例 | 59% |
| 带代码围栏比例 | 50% |
| 带表格比例 | 36% |
| 交付物声明比例 | 80% |
| `reply_to` 覆盖率 | 0% |
| 连续同一发送者比例 | 待测 |
| 相邻消息互指比例 | 待测 |
| 否认「汇报」比例 | 27% |

#### C3 实验设计

- 同一个触发消息，开两个新房间。
- 对照组用当前路径。实验组只改一个变量。
- 变量顺序：A1 → B1 → A2 → A3。
- 每房至少 20 轮。记录 C2 九项指标。
- 人工盲评「像聊天」与「像汇报」二选一。
- 同时测任务完成度，防止只优化语域、损失交付。

---

## 8. 优先级矩阵

| 方案 | 预期影响 | 改动成本 | 主要风险 | 需要迁移 |
|---|---|---|---|---|
| A1 原生消息角色 | 高 | 高 | 破坏字节等价测试、工具历史映射 | 否 |
| B1 房间类型 | 高 | 中 | 现有房间默认值、产品语义决策 | 是 |
| A2 结构化收件人 | 中 | 低 | 事实行变新模板 | 否 |
| A3 压缩与归一化 | 中 | 低 | 任务房丢细节 | 否 |
| B2 组织语义按需 | 中 | 中 | 与角色漂移抑制冲突 | 否 |
| B3 `reply_to` 与轮次 | 中 | 中 | 调度循环 | 否 |
| C1 结构契约 | 低 | 中 | 误伤技术回复 | 否 |
| C2 评测指标 | 前置 | 低 | 无 | 否 |

推荐顺序：先 C2 建基线，再 B1 定语义，再 A1 改结构。A1 单独做而不分房间类型，会把任务房也改成闲聊，损失交付。

---

## 9. 边界与不确定性

1. 本报告证明相关，不证明因果。要证明因果需第 7.3 节实验。
2. 模型、温度、采样会影响语域。`scheduler_configs` 未记录温度。当前二进制配置未核查。
3. `decision_records` 历史 171 条 `thinking_text` 为空。当时未采集。无法从思考文本反推模型意图。
4. 观测样本只有 1 个房间、44 条消息。用户看到的可能是别的房间。`闲聊群` 两个房间只有 join 事件，无 agent 发言，无法对照。
5. 任务房里出现交付物汇报是合理行为。第 4 节数据不能证明系统「坏了」，只能证明系统与「闲聊」意图不匹配。
6. 外部资料为博客与框架性材料。数字不可移植。
7. 本报告未改任何生产代码，未改数据库，未重启服务。

---

## 10. 下一步建议

第一步：确认产品意图。用户要的是「任务协作记录」还是「多人闲聊」。两者不该共用一套 `SceneSpec`。

第二步：落 C2 指标脚本。用现有 `corp.db` 跑一遍全房间，得到分类型基线。

第三步：选一个最小变量做 A/B。推荐先做 B1，成本中等，收益最高，且不触碰 provider 消息结构。

第四步：B1 验证后，再决定 A1。A1 是结构性改动，要单独评估工具轨迹与测试基线。

第五步：全程不加风格文案。评测用指标，不用主观感受。

---

## 附录 A 关键代码位置

| 结论 | 文件:行 |
|---|---|
| 单条 HumanMessage | `internal/provider/langchain_convert.go:89-91` |
| 边界提醒接入点 | `internal/provider/langchain.go:451` |
| 组织 / 职权层 | `internal/agent/prompt.go:143-157`、`promptstrings.go:87-118` |
| 提醒注入 opts | `internal/engine/engine.go:818-821` |
| 群聊 prompt 组装 | `internal/engine/event_scheduler.go:928-1009` |
| 场景标签与 footer | `internal/agent/context/scene.go:198-216`、`259-287` |
| 历史消息渲染 | `internal/agent/context/scene.go:229-253` |
| 压缩调用 | `internal/agent/context/assembler.go:348-358` |
| 默认预算关闭压缩 | `internal/engine/engine.go:1370-1383` |
| renderScene 调用 | `internal/agent/context/assembler.go:390` |
| 系统提示十层 | `internal/agent/prompt.go:143-157` |
| 「汇报」字面量 | `internal/agent/promptstrings.go:84,93,98,118` |
| 行为准则 12 条 | `internal/agent/promptstrings.go` `GuidelineRules` |
| decide 阶段 | `internal/engine/event_scheduler.go:613-661` |
| answer 调用 | `internal/engine/event_scheduler.go:696-728` |
| decide prompt | `internal/provider/langchain_graph.go:257-301` |
| decide 上下文 | `internal/engine/reply_decide.go:23-63` |
| `reply_to` 字段 | `internal/storage/repository/message_repo.go:37,59,83` |
| `reply_to` 前端类型 | `web/src/types/index.ts:165` |

---

## 附录 B 复现命令

数据库路径：`~/.corpit/corps/Corpit IT/corp.db`。

```sql
SELECT phase, room_type, purpose FROM chatrooms WHERE id='01KXDBTQGV4EQR82YVQDEX85JP';

SELECT COUNT(*), MIN(LENGTH(content)), MAX(LENGTH(content))
FROM messages WHERE room_id='01KXDBTQGV4EQR82YVQDEX85JP' AND sender_id IN (SELECT id FROM agents);

SELECT COUNT(*) FROM messages WHERE room_id='01KXDBTQGV4EQR82YVQDEX85JP' AND reply_to IS NOT NULL AND reply_to <> '';
```

代码检索：

```bash
grep -rn "toLangChainMessages" internal/provider/
grep -rn "汇报\|报告模板\|输出格式\|请按" internal/agent/ internal/mcp/ internal/engine/
grep -rn "ContextBudgetTotal\|MaxInt32" internal/engine/engine.go
```
