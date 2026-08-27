# PROD: 记忆系统 2026 H2 路线图 — 跨聊天记忆接入 + 现状审计

> | 字段 | 值 |
> |---|---|
> | 类型 | 产品分析（PROD） |
> | 状态 | 待产品负责人裁决 |
> | 日期 | 2026-08-27 |
> | 作者 | `corpit-pm` |
> | 输入 | DSN_38（LadyM 接入，P0 已完成）、DSN_4a（记忆系统设计）、DSN_36（ContextAssembler）、LadyM v0.5.x 调研结论 |
> | 决策权 | 本文档只给建议与理由，最终取舍由产品负责人裁决 |

---

## 1. 执行摘要

**一句话结论：LadyM 接入（DSN_38 P0）完成了"引擎替换"，但 Corpit 的记忆消费面（写入归因、读取覆盖、蒸馏管线、遗忘策略）还停留在为 FTS5 时代设计的状态——其中一处是 bug 级回归；跨聊天记忆能力可以在这个地基上以"纯增量 tag 建模"的最小代价拿到 MVP。**

三个核心判断（标注置信档位）：

1. **【事实】Distiller 的输入选择在 LadyM 引擎下已失效**：`internal/memory/distill.go:50` 用字面量 `"category:episodic"` 作为语义查询串。FTS5 时代它命中 `memories_fts` 的 category 列；现在 `LadyMEngine.Search` 把它当作普通文本做 embedding 相似度召回（`internal/memory/engine_ladym.go:280-295`），不再有 category 过滤语义。蒸馏输入退化为"碰巧召回的东西"。这是引擎切换留下的语义回归，修复成本极低。
2. **【事实】记忆写入面只有一个 scheduler、且零归因**：全代码库只有 `AutoChatScheduler.postReplyMemoryUpdate`（`internal/engine/auto_chat_scheduler.go:877`）写 episodic 记忆，importance 固定 0.6、tags=nil——没有 roomID、没有说话者身份。RoomScheduler / EventDrivenScheduler / OrchestrationScheduler 完全不写记忆。
3. **【推断】跨聊天记忆不需要动 LadyM 侧任何建模**：workspace=corpID 不变，会话维度用 `chat:{roomID}` tag + 复用 SQLite 既有 `scope="room"`（`internal/memory/manager.go:18` 已定义、DDL CHECK 约束已允许，但全库零使用）。P1 MVP 是纯增量改动。

Top 3 加强建议（详见 §3.6 优先级矩阵）：
1. ~~修复 Distiller 输入选择 + Reflect 的 FTS5 旁路（bug 级，半天内）~~ **✅ 已修复（2026-08-27）**：`MemoryRepo.ListByCategory`（created_at DESC 类别过滤）+ `Manager.ListByCategory` 透传，`distill.go` 输入选择改走该关系查询；`Manager.Reflect` 非空 topic 改走 `engine.Search`（LadyM 召回），空 topic/引擎失败回退 SQLite 列表。回归测试 `TestDistill_InputSelectsByCategoryNotQuery` / `TestManager_Reflect_WithoutEngineFallsBackToList` 锁定行为。
2. 接通 LLM 到 LadyM（DSN_38 P1 承诺项），解锁 consolidate/proceduralize/L5/L6 全部认知演化能力
3. 写入覆盖面 + 归因 tags（全 scheduler 写入 + chat/speaker 归因）——同时是任务 A 的地基

---

## 2. 任务 A：跨聊天（cross-chat / group chat）记忆能力

### 2.1 现状与差距（证据）

| # | 现状 | 证据 | 差距 |
|---|------|------|------|
| W1 | 记忆 owner 只有 agent，scope 实际只用 agent | `auto_chat_scheduler.go:886`：`Store(ctx, agentID, ScopeAgent, "episodic", ...)` | 同一 agent 跨房间共享一个记忆池，但内容里不携带房间/会话信息——agent 无法区分"这件事发生在哪个聊天里" |
| W2 | `ScopeRoom = "room"` 已定义但全库零使用 | `manager.go:18`；grep 全 internal 无非测试调用 | 房间级共享记忆在 schema 层存在、在读写层不存在 |
| W3 | 分层检索不含 room 层 | `engine_ladym.go:352-367` SearchHierarchical 只有 agent→department→corp | 即便写入 room 记忆，当前也没有读取路径能召回它 |
| W4 | 人类在消息里是魔法字符串 `"human"` | `auto_chat_scheduler.go:1324`：`if senderID == "human" \|\| senderID == "system"` | 群聊里多个人类用户坍缩成同一个身份；"interaction with human" 的 episodic 检索把所有人类混为一谈 |
| W5 | MemorySelector 请求里有 RoomID 字段但未用于过滤 | `internal/agent/context/memory_selector.go:88-117`（Select 全程未读 req.RoomID） | per-turn 检索不感知会话上下文 |
| W6 | per-room 易失性 WorkingMemory 已存在 | `internal/agent/working_memory.go`（topic summary / open threads / pending reply） | 短期上下文有、长期跨会话记忆无——中间缺"会话沉淀"这一跳 |

**定位**：跨聊天记忆不是新引擎问题，而是**归因（attribution）+ 可见性（visibility）**两个产品语义问题。

### 2.2 建模方案（复用 LadyM 原生概念）

原则：**不动 LadyM 侧任何概念，全部用既有 tag/metadata 编码扩展**（与 DSN_38 §3.3 的 owner/scope/category tag 方案同构）。

| 概念 | SQLite 权威层（memories 表） | LadyM 层 | 说明 |
|------|------|------|------|
| corp 隔离边界 | 每 corp 独立 DB | `workspace = corpID`（不变） | 硬边界，见 §2.4 |
| 聊天会话（chat/session） | `scope="room"`, `owner_id=roomID` | tag `chat:{roomID}` | 复用既有 CHECK 约束值，零 DDL 变更 |
| 说话者归属 | `tags` JSON 增加 `speaker:{senderID}` | 同 tag 双写 | 群聊里"谁说的"可检索、可过滤 |
| 对谁可见（可见性） | `scope` 字段即可见性：agent=私有 / room=会话内共享 / corp=全局 | 同一 tag 体系（scope tag 已存在） | 可见性 = scope，不引入新概念 |
| 谁记住（归属） | owner_id = 记忆主体 | `owner:` tag（已有） | 每个 agent 存自己的视角；room 共享记忆 owner=roomID |
| 会话归档固化 | 归档时 room→corp/agent 的 semantic 写入 | `Consolidate(since=room.CreatedAt)`（v0.5.2 有界扫描 + consolidated_at 戳） | 聊天结束后把会话级记忆固化为组织级事实 |
| 时间锚点 | `created_at`（已有） | metadata 增加 `room_archived_at` 等 | 支持"这个聊天之后发生了什么"式检索 |

**群聊归属三问的产品答案**：

1. **谁说的**：`speaker:` tag。人类消息当前标 `speaker:human`（P1 妥协），P2 引入真实用户 ID 后无缝升级——tag 是自由字符串，不需要迁移。
2. **对谁可见**：默认所有 room 成员可见的内容走 `scope=room`（每人各自记忆是 `scope=agent` 私有视角，永远只有 owner 自己召回）。私聊/敏感内容不出 scope=agent。**不引入 per-agent ACL**——那是 P2 之后的过度设计。
3. **谁记住**：双轨——(a) 每个 agent 的第一人称 episodic（现状保留，补归因 tag）；(b) 可选的 room 共享记忆（决策/结论类，由触发回复的 agent 或 scheduler 写一条 `scope=room`），全房间成员经 room 层召回共享。

**跨会话共享与隔离的边界**：
- agent 私有记忆天然跨会话（这是现状，也是价值——"上次在另一个群里聊过这件事"）；
- room 记忆会话内共享、跨会话隔离（roomID 唯一）；
- 会话价值沉淀靠**归档固化**（room→corp/agent semantic），而不是让 room 记忆永久全局可见。

### 2.3 跨 corp 边界治理

**结论【建议】：P1/P2 均禁止跨 corp 记忆直接共享。**

理由：
- LadyM workspace 是物理隔离单位（`engine_ladym.go:134` `cfg.Workspace = corpID`），跨 workspace 查询没有原生支持，绕过意味着打破 DSN_15 的 corp 隔离模型；
- 记忆含人际/组织敏感信息（episodic 内容是第一人称交互记录），跨 corp 泄露的风险不对称——收益（复用）远小于风险（治理）；
- 真实需求（"两个 corp 是同一家公司"）用**人类中介的导出/导入**满足：`GET /corps/:id/memory/export?scope=corp` → 人工审查 → `POST /corps/:id/memory/import`，P2 提供 API，不做自动同步。

### 2.4 读写路径改动点（文件/函数级）

**写入路径**：

| 文件 / 函数 | 改动 | 分期 |
|---|---|---|
| `internal/engine/auto_chat_scheduler.go` → `postReplyMemoryUpdate` | tags 从 nil 改为 `["chat:"+roomID, "speaker:"+msg.SenderID]`；content 保持现状 | P1 |
| `internal/engine/scheduler.go` / `event_scheduler.go` / `orchestration_scheduler.go` | 复制 postReplyMemoryUpdate 模式（建议抽到 engine 层公共方法，避免四处粘贴——DSN_36 已证明 scheduler 间复制粘贴的代价） | P1（覆盖面）|
| `internal/memory/manager.go` → `Store` | 无签名变更（tags 透传即可）；可选：新增 `StoreScoped` 便捷方法统一 tag 构造 | P1 |
| `internal/engine/engine.go` → `bootAgent` | 不变（boot top-5 维持 agent 私有） | — |
| room 归档钩子（engine 或 API handler） | 归档时触发 room→corp 固化（调 Distiller 或 LadyM Consolidate(since)） | P2 |

**读取路径**：

| 文件 / 函数 | 改动 | 分期 |
|---|---|---|
| `internal/memory/engine_ladym.go` → `SearchHierarchical` | scopes 列表加入 `{ownerID: roomID, scope: ScopeRoom}`（需把 roomID 传进来——`Manager.SearchHierarchical` 签名要加参数） | P1 |
| `internal/memory/engine_ladym.go` → `recallFiltered` | 已支持 wantTags 变参，`chat:{roomID}` 作为可选 tag 传入即可，零结构改动 | P1 |
| `internal/agent/context/memory_selector.go` → `Select` | 消费 `req.RoomID`：episodic 路径追加 chat tag 过滤或加权 | P1 |
| `internal/mcp/tools_memory.go` | `corpit_search_memory` 增加可选 `room_id` 参数（默认仍限 scope=agent）；新增 room 记忆读工具 | P1/P2 |
| 人类身份（`getSenderInfo`，`auto_chat_scheduler.go:1320`） | "human" 魔法串 → 真实用户 ID（依赖前端用户体系，见开放问题 Q1） | P2 |

**不改**：LadyM 侧配置、workspace 映射、`buildLadyMTags` 编码格式（新 tag 走既有 `mem.Tags` 通道自动双写）。

### 2.5 MVP 切分

**P1（最小可用，预估 3-5 人日）**——"记忆知道自己发生在哪个聊天里"：

1. ~~postReplyMemoryUpdate 注入 `chat:` / `speaker:` tags（半天）~~ **✅（2026-08-27）** `memory.TagPrefixChat/TagPrefixSpeaker` 常量 + AutoChat 写入点接 tags
2. ~~全 scheduler 补 episodic 写入~~ **✅（2026-08-27）**：公共 hook `engine/memory_hook.go recordEpisodicReply`（含自触发不记录、错误不阻塞），接入 RoomScheduler / EventDrivenScheduler（工作汇报 + 对话回复两处）/ OrchestrationScheduler（central loop + retry）/ SpeakingCoordinator（concur/gc fanout），全部由 Engine 启动时注入 MemoryManager。WorkCycleScheduler 明确排除——其输出是任务报告而非对话回复，属 L3 procedural 记忆范畴（P2+）
3. ~~SearchHierarchical + MemorySelector 接入 room 维度（1 天）~~ **✅（2026-08-27）** `SearchHierarchical` 签名加 roomID（agent→room→dept→corp 四层，roomID 空则跳过 room 层）；MemorySelector 消费 `req.RoomID` 增加 room 共享记忆第三检索路径（merge 顺序 episodic→semantic→room）
4. ~~MCP/API 暴露 room 维度查询（半天）~~ **✅（2026-08-27）** `corpit_search_memory` 增加可选 `room_id` 参数（默认仍限本人 scope=agent；传 room_id 检索房间共享记忆池）
5. 人类沿用 "human" 串，文档记录限制——维持

**P1 全部完成（2026-08-27）。** 同批完成的 DSN_38 P1 项：openai 类 LLM 路由（`buildLadyMLLM` 经 KeyResolver 解密 key、langchain ChatModel 包装注入 ModelRouting 五个认知操作，前端设置页加 OpenAI 选项）与 IndexWorkspace 代码索引接线（异步 best-effort，CorpWorkspaceDir → `eng.IndexCode`）。

已落地验收证据：`TestRoomScheduler_RecordEpisodicMemory`（归因 tags 落库+可召回+自触发不记录）、`TestMemorySelector_Select_RoomIDAddsRoomSharedPath`、`TestLadyMEngine_SearchHierarchical`（四层贡献+无 roomID 不泄漏 room 记忆）。

验收：同一 agent 在房间 A 形成的记忆，在房间 B 的检索中可按 chat tag 区分来源；room 成员可召回 room 层共享记忆。

**P2（完整版，预估 2-3 周）**：

1. 人类用户身份模型（真实 user ID，speaker tag 升级）
2. room 共享记忆写入策略（哪些内容值得 scope=room——决策/结论类，由 scheduler 或 agent MCP 工具触发）
3. 会话归档固化管线（room→corp semantic，用 LadyM Consolidate(since) 或 Distiller 变体）
4. 选择性记忆（群聊中 agent 只对"感知层关注过"的消息形成记忆，控制记忆膨胀——联动 perception 层）
5. 跨 corp 导出/导入治理 API（人工中介）

### 2.6 风险与开放问题

| # | 风险/问题 | 档位 | 缓解 |
|---|---|---|---|
| R1 | episodic 写入量随 scheduler 覆盖面扩大而膨胀（4 个 scheduler 都写） | 推断 | LadyM attention gate 1h 去重窗口会拦截近重复内容（DSN_38 风险 #1 的意外收益）；配合 §3.4 的分类遗忘策略 |
| R2 | tag 过滤召回损耗：多一个 chat tag = 多一层 over-fetch 过滤 | 事实（机制） | fetchK 放大系数（`engine_ladym.go:306` 4x）需在 eval 中验证；必要时 room 检索走 LadyM workspace 子级（LadyM 后续版本） |
| R3 | 群聊共享记忆的写入时机没有自然锚点（谁决定"这条值得共享"？） | 假设 | P1 先不做共享写入，只做归因；观察 agent MCP 主动存储的行为再定策略 |
| R4 | "human" 身份坍缩在 P1 期间持续污染 speaker 归因 | 事实 | 接受为已知限制；speaker tag 是自由串，P2 升级零迁移 |

---

## 3. 任务 B：记忆系统现状审计

### 3.1 审计范围

写入路径（postReplyMemoryUpdate + Distiller）、读取路径（boot top-5 / MemorySelector / InnerMonologue / Reflect / MCP）、遗忘（DecayAll/Evict/CleanExpired）、LadyM 未接入能力（L3/L4/L5/L6/code indexing/consolidate 管线）。

### 3.2 写入路径

| # | 发现 | 档位 | 影响 |
|---|------|------|------|
| B1 | **Distiller 输入选择失效**：`distill.go:50` `Search(ctx, agentID, ScopeAgent, "category:episodic", limit)`——FTS5 列语法在 LadyM 语义召回下无意义，蒸馏输入不再保证是最新 episodic | 事实（机制）| 每 20 条触发一次的蒸馏管线输入端断裂，semantic 记忆产出质量不可控 |
| B2 | 只有 AutoChatScheduler 写 episodic；RoomScheduler（人类直接对话的主路径！）不写记忆 | 事实 | 人类与 agent 的 1-on-1 交互不进长期记忆 |
| B3 | 写入零归因：importance 固定 0.6、tags=nil | 事实 | 召回排序失去区分度；跨聊天维度缺失（任务 A 根因） |
| B4 | 蒸馏无幂等标记：Distill 不删除/标记已蒸馏的 episodic，依赖"最近 N 条"的模糊窗口 | 推断 | 同一批 episodic 可能被重复蒸馏出重复 semantic 事实 |
| B5 | 双轨蒸馏现状：Corpit Distiller 权威（SQLite semantic 经 Store 自动同步 LadyM L2）+ LadyM RecordEvent 喂 L1（`engine_ladym.go:239`）——但 LadyM 的 consolidate 需要 LLM，默认 `LLMProvider="none"`（`engine_ladym.go:137`）下 L1 是只写不演化 | 事实 | "双轨"实际是"单轨 + 死支"。**收敛建议**：短期不做合并——先把 LLM 接通（让 LadyM 管线活过来），观察两条管线产出质量后再裁决谁权威；在 LLM 接通前，RecordEvent 死支保留成本为零 |

### 3.3 读取路径

| # | 发现 | 档位 | 影响 |
|---|------|------|------|
| B6 | `Manager.Reflect` 走 `repo.Search` = FTS5 MATCH（`manager.go:193`、`memory_repo.go:141`），MCP `corpit_recall_memory` 消费它——与 DSN_38 "所有召回路径走 LadyM" 的声明相悖 | 事实 | agent 主动反思拿到的是关键词匹配质量，不是语义召回；中文长查询在 FTS5 下质量存疑（需验证） |
| B7 | boot top-5 是 importance 排序列表而非召回（`engine.go:566` 空 query → ListByOwner），boot 后永不刷新 | 事实（设计如此，DSN_36 §4.5.3 保留它） | 可接受（身份记忆），但 agent 长期运行后 system prompt 记忆层陈旧 |
| B8 | MemorySelector 默认关闭（`config.go:57` `ContextMemoryEnabled` 默认 false，`engine.go:1083` 门控） | 事实 | 生产默认配置下 per-turn 记忆注入不存在；DSN_36 自己的 gap 分析（§2.5）指出 reply-now/direct-reply 路径无记忆注入 |
| B9 | episodic 检索 query 是 `"interaction with " + 原始 senderID`（`memory_selector.go:99`）——senderID 是内部 ID，对 hashing embedder 只有字面 token 重叠可命中 | 推断 | 召回质量依赖"内容里也出现同样 ID 字符串"这一巧合（postReplyMemoryUpdate 的 content 恰好以 senderID 开头，所以勉强工作）；换 senderName 或多人类即断 |
| B10 | Selector 把引擎返回结果按 corpit importance 重排（`memory_selector.go:127`），丢弃 LadyM ACT-R 激活排序 | 事实 | LadyM 的认知排序价值在消费端被覆盖；静态 importance 挤掉情境相关性 |
| B11 | 召回质量 eval（DSN_38 风险 #6 声明的 P1 验收门槛）尚未执行 | 事实 | 所有召回侧改动（含任务 A）当前无基线可对照 |

### 3.4 遗忘策略

| # | 发现 | 档位 | 影响 |
|---|------|------|------|
| B12 | `DecayManager.Evict` 是死代码：全库无非测试调用（`decay.go:73` 定义，零 caller）；MaxCapacity=500 配置无效 | 事实 | 容量治理不存在；记忆只增不减（除 TTL 外——而 TTL 字段 ExpiresAt 无写入方） |
| B13 | 小时级 DecayAll 本身不粗暴（幂等 SQL，成本可忽略）；粗暴的是**语义**：所有 category 同一衰减曲线，episodic 闲聊与 LLM 蒸馏的 semantic 事实同速衰减，7 天半衰期对组织级事实过快 | 事实（机制）+ 推断（影响） | 高价值 semantic 事实被与低价值 episodic 一起冲到 floor，最终一起被未来接上的 Evict 驱逐 |
| B14 | accessed_at 只在 Search 命中时更新（`manager.go:147`），boot 注入与 Selector 命中会刷新——抗衰减闭环存在 | 事实 | 无问题，记录为正向确认 |
| B15 | 双重衰减（corpit DecayAll 删行 + LadyM ACT-R 降激活）文档上正交（DSN_38 §3.3.4），Delete 时同步 Forget 已实现 | 事实 | 无问题；但 corpit 衰减删除后 LadyM 孤儿条目依赖检索时反向查 SQLite 跳过（`engine_ladym.go:330`），存在扫描浪费但不影响正确性 |

### 3.5 LadyM 未接入能力清单与产品价值判断

| 能力 | 现状 | 产品价值 | 成本 | 判断 |
|---|---|---|---|---|
| **consolidate（L1→L2 固化，supersedes 演化链）** | 死支：RecordEvent 已喂 L1，但 LLM=none 下 System 2 不跑 | 高——记忆从"堆积"变"演化"（新事实 supersede 旧事实），直接提升召回时效性 | 中（DSN_38 P1 的 ModelRouting openai 接线） | **必做，Top 2** |
| **proceduralize（L3 playbook）** | 未接 | 中高——agent 角色/流程沉淀（"这类任务我们这么处理"），多 agent 组织模拟的核心差异化 | 低（接通 LLM 后是调用面问题） | 跟随 LLM 接线 |
| **link / L4 associative** | 未接 | 中——联想边提升召回多样性（提到 A 时带出关联的 B） | 低 | P2 观察项 |
| **L5/L6 mental model / forward intent** | 未接 | 低中——实验性；boot 注入 corp 级 mental model（DSN_38 P2 已列）有价值但依赖前面全部就绪 | 中 | 不排期，跟 eval 数据走 |
| **code indexing（IndexWorkspace）** | 配置存在但 P0 明确忽略（`engine_ladym.go:177` 警告） | 中（条件性）——取决于 agent workspace 实际使用度；当前 agent 是否大量产出代码 artifact 需验证 | 中 | **需要验证**：先统计 workspace 文件分布再决定 |
| **v0.5.1 原生 CJK 分词** | Corpit 自研 CJK bigram embedder（`ladym_cjk_embedding.go`） | 维护性收益（删自研代码）而非用户可见收益 | 低 | 跟随 LadyM 升级顺手做 |
| **v0.5.2 Consolidate(since) 有界扫描** | 未接 | 高（对任务 A）——room 归档固化的增量管线基础 | 低 | 任务 A P2 |
| reasoning_effort / JSON mode | 未接 | 低——infra 细节 | 低 | 顺手 |

### 3.6 优先级矩阵（按 value/effort 排序）

评分口径：Value 1-5（对"agent 记忆质量"的产品影响），Effort 1-5（人日量级），Ratio = Value/Effort。**排序不接受"都重要"。**

| # | 建议 | Value | Effort | Ratio | 改动面 | 一句取舍理由 |
|---|---|---|---|---|---|---|
| **1** | **修复 Distiller 输入选择（B1）+ Reflect FTS5 旁路（B6）** | 4.5 | 0.5 | **9.0** | `distill.go:50` 改为 repo 层 category 过滤查询；`manager.go:193` Reflect 改走 engine.Search | bug 级修复，不做则整条蒸馏管线产出不可信，其他一切优化建立在坏地基上 |
| **2** | **接通 LLM 到 LadyM（ModelRouting openai 类 + ollama 已通）** | 5 | 3 | **1.7** | `factory.go` / `engine_ladym.go:150-161` LLM 分支、KeyResolver 复用（DSN_38 P1 既定范围） | 一次投入解锁 consolidate/proceduralize/link/L5/L6 全部认知演化，是 LadyM 从"向量索引"变"记忆系统"的开关 |
| **3** | **写入覆盖面 + 归因 tags（B2+B3，任务 A P1 前半）** | 4.5 | 3 | **1.5** | 4 个 scheduler 的 postReplyMemoryUpdate 公共化 + tags 注入 | 没有"写了什么"，一切读取优化无米下锅；同时是跨聊天能力的地基 |
| 4 | 召回 eval 落地（B11，TC-M1：LadyM vs 基线、hashing vs 真 embedding、含 chat tag 档位） | 4 | 3 | 1.3 | tests/eval 新增 case，复用 DSN_35 框架 | DSN_38 自己声明的验收门槛；没有它，#2/#3 的效果无法证明，MemorySelector 默认开启（B8）不敢开 |
| 5 | 遗忘策略分类化（B13+B12）：episodic TTL、semantic 减速衰减、Evict 接线 + distill-before-evict | 3 | 2 | 1.5 | `decay.go` 加 category 曲线；`Store` 后接 Evict 调用 | 半天接 Evict + 曲线分类即可，防止高价值事实被冲走 |
| 6 | MemorySelector 默认开启（B8）+ 恢复 LadyM 排序（B10） | 3.5 | 1 | 3.5（但被 #4 阻塞） | config 默认值翻转 + `memory_selector.go:127` 保留引擎序 | 代码已写完只差开关，但必须排在 eval 之后——无基线的默认开启是赌博 |
| 7 | 任务 A P1 其余部分（room scope 进检索链 + MCP 暴露） | 3.5 | 2 | 1.75 | 见 §2.4 读取路径表 | 依赖 #3 的 tag 地基，之后是纯增量 |
| 8 | Distiller ↔ consolidate 收敛裁决 | 3 | 2 | 1.5 | 评估性工作 + 可能删 Distiller | 必须排在 #2 之后——两条管线都活着才谈得上合并 |
| 9 | 蒸馏幂等标记（B4） | 2 | 1 | 2.0 | episodic 行加 distilled_at 或蒸馏后降 importance | 顺手修，防重复事实 |
| 10 | boot top-5 刷新（B7） | 1.5 | 2 | 0.75 | bootAgent 周期化或事件触发 | 低 urgency——eval 证明 system prompt 记忆层影响显著前不动 |
| 11 | 原生 CJK 分词替换自研 embedder | 1 | 1 | 1.0 | 删 `ladym_cjk_embedding.go`，回归测试 | 维护性，跟随升级窗口 |
| 12 | IndexWorkspace 代码记忆 | 2.5 | 3 | 0.8 | `engine_ladym.go` 接 IndexCode + reindex 钩子 | **先验证**（workspace 文件分布统计）再排期 |

**Top 3 = #1、#2、#3**（合计约 6.5 人日）。#1 是止血，#2 是解锁，#3 是地基——三者无依赖冲突可并行，且共同构成任务 A 与后续所有记忆演化的前置。

---

## 4. 附录：开放问题清单

| # | 问题 | 需要谁决策/验证 | 建议获取数据的方式 |
|---|---|---|---|
| Q1 | 人类用户身份模型：Corpit 是否已有/计划多人类用户体系？"human" 魔法串的生命周期终点 | 产品负责人 + 前端 | 查前端 chat 输入链路的 sender 生成逻辑；无则任务 A P2 需先立项 user ID |
| Q2 | Distiller 在 LadyM 下的实际召回结果（B1 的失效程度：是空集还是劣化集） | 工程 | 写一个单测：N 条混合 category 记忆 + query "category:episodic"，断言返回构成 |
| Q3 | 群聊共享记忆的写入策略（R3）：scheduler 规则触发 vs agent MCP 主动 vs 归档时统一固化 | 产品 | 任务 A P1 上线后观察 agent 主动调用 corpit_store_memory 的内容分布 |
| Q4 | Distiller 与 consolidate 的收敛方向（保留 Distiller / 切换 LadyM 权威 / 混合） | 产品 + 工程 | LLM 接通（#2）后跑 A/B：同批 episodic 双管线蒸馏，对比事实质量与重复率 |
| Q5 | agent workspace 的代码产出量是否值得 IndexWorkspace | 工程 | 统计现有 corp 的 workspace 目录文件类型分布 |
| Q6 | cross-corp 导出/导入是否有真实需求方 | 产品 | 无需求输入前默认不做（§2.3） |
| Q7 | episodic 记忆的隐私边界：agent 对人类用户说过的敏感内容，是否允许进入 corp/room 共享 scope | 产品 | 建议原则：第一人称 episodic 永远 scope=agent，共享的只有蒸馏后的 semantic——写进任务 A P2 的固化管线约束 |
| Q8 | hashing embedder 的召回质量是否达到产品可接受线（B11 eval 的一部分） | 工程 | TC-M1 eval 的 hashing vs ollama/openai embedding 档位对比 |

---

*证据文件索引：`internal/memory/{manager,engine_ladym,distill,decay,config}.go`、`internal/engine/{engine,auto_chat_scheduler}.go`、`internal/agent/context/memory_selector.go`、`internal/agent/inner_monologue.go`、`internal/storage/repository/{memory_repo,room_repo}.go`、`internal/mcp/tools_memory.go`、`docs/design/{DSN_38,DSN_4a,DSN_36}*.md`*
