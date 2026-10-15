# DSN_44: 发言判断决策引擎可插拔（Jev 式 System One 模型接入）

> **状态:已实施(实施计划见 [DSN_44_implementation_plan.md](DSN_44_implementation_plan.md))**
> **关联:DSN_17(群聊编排)、DSN_18(自动群聊与感知层)、DSN_27(编排模式)、DSN_28(引擎可插拔先例)、DSN_35(agent eval)、DSN_36(context assembler)**
> **上游事实:TypeSafe Jev(2026-09 发布,System One 决策模型,闭源云 API);Ollama ≥0.40.3 提供 `/v1/systemone` 端点,线格式与 TypeSafe 兼容**

---

## 1. 背景与需求

### 1.1 决策链路现状

群聊参与决策三段式(auto_chat_scheduler.go):

1. **感知层(零 LLM)**:graphScore(vectra GetRelationScore)×0.45 + semanticScore(关键词 RoleMatch)×0.35 + topicScore×0.20 → 阈值 0.75/0.40 → REPLY_NOW / CONSIDER / SILENCE,约 70% 消息在 SILENCE 截止;
2. **CONSIDER 区(主模型判断)**:LangChain 后端显式 decide 节点 / Claude SDK [PASS] 协议 / 直连 API InnerMonologue——全部用 agent 的主生成模型做"是否回复"判断,贵且慢;
3. REPLY_NOW 与 decide 通过者走全功能 agent 生成回复。

provider/decide.go 的设计注释已明确意图:"decision-making wants a cheap, no-tools, JSON-only call"——本设计把这个意图推到终点:判断引擎可插拔,默认现有机制,可切换为专职决策模型。

### 1.2 Jev 式决策模型调研结论

- TypeSafe Jev:非自回归、不生成文本;输入结构化 state + 类型化问题(choice/noul/score),输出带校准概率的类型化答案;宣称分类任务上快/便宜两个数量级(厂商最优值);闭源云 API。
- **Ollama ≥0.40.3 官方支持同一线格式**(`/v1/systemone`),决策模型本地免费;模型:`nimble`(9B,Bespoke)、`tev1:4b`/`tev1:0.8b`(Together AI,Qwen3.5 底座)。**两种后端线格式相同 → 一个客户端实现覆盖双后端。**
- 关键约束:决策模型**喂过多上下文反而降准**(tev1 有效上下文 ~2000 token,state 必须精选);不输出理由(只有概率);置信度是概率集中度而非正确率。
- **本机实测(2026-10-15,Ollama 0.40.4 + tev1:0.8b,中文)**:角色相关消息 noul=0.97 / 边界消息 0.37 / 无关消息 0.14,热延迟 44-59ms——判别力与校准曲线可用,支持默认阈值 0.6。

### 1.3 用户决策(设计输入)

1. **影子模式进第一期**:Jev 判定先只记录不生效,积累对比数据后再放开;
2. **双后端都要**:TypeSafe 云端与 Ollama 本地均接入,**页面上都要能测试连接**;
3. **低置信不降级**:低于回复阈值 → agent pass,聊天页显示"pass · 低置信";**不做升级主模型的降级方案**。

## 2. 现状核实(设计前结论)

1. **CONSIDER 分支收口点**:auto_chat_scheduler.go 的 `case agent.DecisionConsider:` 处按后端三路 dispatch(decide.go 注释界定的 (a) LangChain decide (b) Claude SDK 自主 (c) InnerMonologue)。在 dispatch 之前插入决策引擎即可**一处覆盖全部三种后端**,原路径天然成为影子模式的对照与 builtin 语义。
2. **引擎配置先例**:memory.EngineConfig 持久化于 Corp.Config 的 `memory_engine` key;`PATCH/GET /corps/:id/memory-engine`;API key 不进 config——运行时经加密 provider_configs 解析(memory/config.go 明示此治理)。
3. **⚠️ Config 整体替换缺陷**:CorpManager.UpdateCorpMemoryEngine 将 Corp.Config **整体替换**为仅含 memory_engine 的 JSON——当前只有一个段所以无害;引入 `decision_engine` 段后两处 PATCH 会互相清除对方。本设计引入分段合并写入并回补 memory-engine 路径。
4. **DecisionRecord**:决策记录表已有 Reason/SelectedBy 编排审计字段(向后兼容空值先例),扩展引擎字段顺理成章;corp 迁移最新 V17(mcp_services),V18 可用。
5. **消息通道**:MessageType 已有 `system` 类型,pass 提示可复用(带 metadata),无需新增消息类型枚举。
6. **Settings 前端**:路由扁平(`/settings/:id`),menuGroups 为纯展示层;AI 组已有 providers/memory/skills 等七子页;MemorySettings.vue 是"corp 级引擎选择"现行范式(corp picker + 单选卡 + 条件表单 + 保存热切换)。
7. **ThinkingFeed**:ThinkingFeedCard 已按 decision(CONSIDER=badge-warning)着色,引擎徽标有落点。

## 3. 目标与非目标

### 目标

- **G1 决策引擎抽象**:新包 `internal/decision`——`Engine` 接口 + `builtin`(空操作,走原路径)与 `systemone`(TypeSafe/Ollama 双后端共用客户端)两个实现;
- **G2 配置与热切换**:Corp.Config 新 `decision_engine` 段(corp 级);GET/PATCH 端点;引擎内存态 atomic 热切换,未配置=现状零改动;
- **G3 影子模式**:`mode:"shadow"` 只记录不生效,同一条 DecisionRecord 同时落 Jev 判定与原路径结果,天然对照;
- **G4 低置信 pass 语义**:active 模式下 noul < 阈值 → SILENCE + 聊天页轻量提示("agent pass · 低置信"),不升级主模型;
- **G5 测试连接**:POST `/corps/:id/decision-engine/test` 用**表单当前值**(未保存)发起真实 systemone 调用,返回 ok/延迟/样本判定,双后端同端点;
- **G6 可观测**:DecisionRecord 增 engine/engine_probability/engine_mode/engine_latency_ms;决策 API DTO 透出;ThinkingFeed 引擎徽标;
- **G7 前端设置页**:AI 组新子页「发言判断」(路由 /settings/decision),双后端配置 + 测试连接 + 影子开关 + 阈值(高级);
- **G8 迁移与合规**:ddlCorpV18;make test/vet 全绿。

### 非目标

- 不做通用"阶段扩展点"框架(第二个阶段引擎出现时再立项——Settings 分组重构同一触发条件);
- 不做 agent 级覆盖(schema 不预留嵌套,加覆盖时自然演进);
- 不做低置信升级主模型/任何回退到主模型判断的路径(用户决策 3);
- 不做 Jev 判定对比面板(shadow 数据用 SQL/ThinkingView 看,够用);
- 不改感知层与 REPLY_NOW/SILENCE 路径(只动 CONSIDER 区);
- 不做 per-agent 差异化 state 模板(统一模板,参数全部固定)。

## 4. 设计

### 4.1 internal/decision 包

```go
// EngineConfig 持久化于 Corp.Config 的 decision_engine 段
type EngineConfig struct {
    Type    string        `json:"type"`              // "" | "builtin" | "systemone"(builtin 与空等价)
    Mode    string        `json:"mode,omitempty"`    // "active"(默认) | "shadow"
    SystemOne *SystemOneOptions `json:"systemone,omitempty"`
    Threshold float64     `json:"threshold,omitempty"` // 回复阈值,默认 0.6
}

type SystemOneOptions struct {
    Backend  string `json:"backend"`             // "ollama" | "typesafe"
    BaseURL  string `json:"base_url,omitempty"`  // typesafe 默认 https://api.typesafe.io;ollama 默认 http://localhost:11434
    Model    string `json:"model,omitempty"`     // 默认 tev1:0.8b(ollama)/ jev-latest(typesafe)
    APIKeyRef string `json:"api_key_ref,omitempty"` // provider_configs 引用名(仅 typesafe;key 永不落 config 段)
    TimeoutSec int  `json:"timeout_sec,omitempty"`  // 默认 8
}

// Request 是引擎的精选输入(合同:字段截断后总长受控,~2000 token 预算)
type Request struct {
    AgentName, AgentRole, Persona string
    SenderName, SenderRole        string
    Message                       string   // 截断 500 字符
    TopicSummary                  string   // 截断 100
    GraphScore                    float64
    RecentContext                 []string // ≤3 条,各截断 100
}

type Result struct {
    Reply       bool      // noul >= threshold
    Probability float64   // noul 原始值
    LatencyMs   int64
    Err         error     // 调用失败(语义见 4.5)
}

type Engine interface {
    Name() string                          // "builtin" | "systemone"
    Decide(ctx context.Context, req *Request) *Result
}
```

- **builtin 引擎**:无外部调用;`Decide` 返回 `nil`(调度器视 nil=不拦截,走原路径)。存在意义是配置语义显式化。
- **systemone 引擎**:构造 state 文本(中文模板,实测有效)+ 一个 `noul` 问题("这条消息是否与你的职责/专长直接相关,你应该参与回复?"),POST `{baseURL}/v1/systemone`,解析 `answers.reply.noul`。Ollama 与 TypeSafe 仅 baseURL/鉴权头差异(typesafe 带 `Authorization: Bearer <key>`)。
- **state 模板**(精选合同,超长截断):
  ```
  群聊新消息。发送者: {SenderName}({SenderRole})。
  消息: "{Message}"
  你的身份: {AgentName},{AgentRole}。{Persona}
  与发送者关系强度: {GraphScore}。当前话题: {TopicSummary}
  最近消息: {RecentContext...}
  ```
- 客户端用 net/http + 手写 JSON(依赖零新增);重试 1 次(连接级错误)。

### 4.2 配置读写与热切换

- CorpManager 增 `GetCorpDecisionEngine`(无段时返回 `{Type:"builtin"}`)与 `UpdateCorpDecisionEngine`;
- **分段合并写入**:`updateConfigSegment(key, value)` 通用私有方法——读 Corp.Config → unmarshal map → 置 key → marshal 回写;**memory-engine PATCH 同步改走此路径**(修复 §2.3 的整体替换缺陷,行为变化:PATCH memory-engine 不再清除其他段——原本也无人依赖被清除行为);
- Engine 增 `decisionCfg atomic.Pointer[decision.EngineConfig]` + `SetDecisionEngine(cfg)` + `DecisionEngine()`;启动时(StartWithCorpID 后)从 corp config 加载一次;PATCH handler 保存后调用 SetDecisionEngine 完成热切换(照 published 快照模式,读侧免锁);
- typesafe key 解析:KeyResolver 从 provider_configs 加密表读(复用 memory factory 的解析器;表内引用名 `decision-jev`);未配 key 时 typesafe 引擎 Decide 直接返回 Err(语义见 4.5)。

### 4.3 API(handlers + server.go 路由)

| 方法 | 路径 | 行为 |
|---|---|---|
| GET | `/corps/:id/decision-engine` | 返回 `{type, mode, threshold, systemone:{backend, base_url, model, api_key_configured, timeout_sec}}`;key 永不回传,只回 `api_key_configured` 布尔(DSN_40 密钥治理先例) |
| PATCH | `/corps/:id/decision-engine` | 保存配置段 + Engine.SetDecisionEngine 热切换;校验:type ∈ {builtin,systemone}、backend ∈ {ollama,typesafe}、threshold ∈ [0.1,0.9]、base_url 合法 URL |
| POST | `/corps/:id/decision-engine/test` | **用请求体里的临时配置**(不落库)构造引擎,发一次真实 Decide(样本 state:"测试连接"消息),返回 `{ok, latency_ms, probability, engine, error}` |

### 4.4 scheduler 拦截(auto_chat_scheduler.go CONSIDER 分支)

`case agent.DecisionConsider:` 开头、后端 dispatch 之前:

```
eng := s.engine.DecisionEngine()            // atomic 读,零配置时为 builtin
if eng.Name() != "builtin" {
    res := eng.Decide(ctx, buildDecisionRequest(rt, msg, ...))
    switch {
    case cfg.Mode == "shadow": 记录(shadow 或 shadow 错误注记) → 走原路径(不生效,错误也绝不改变行为)
    case res.Err != nil:       记录(engine_error)→ SILENCE + pass 指示(仅 active 模式)
    case res.Reply:            记录(active,jev 放行) → handleReplyNow
    default:                   记录(active,低置信 pass) → SILENCE + 聊天页 pass 指示
    }
}
```

- 记录统一走既有 DecisionRecord 通道(record.Engine/EngineProbability/EngineMode/Reasoning 补充);
- **影子模式**:同一条 record 内 Jev 侧字段 + 原路径的 MonologueAction/FinalAction 并存——单表即可做一致率对比;**影子检查在错误检查之前**——影子模式下引擎调用失败也只注记(engine_mode=error + Reason),原路径照常运行,影子的"绝不改变行为"承诺对错误同样成立;
- 影子/active 判定顺序:shadow 最先,错误次之。

### 4.5 错误与低置信语义(用户决策 3 的完整展开)

| 情形 | 行为 | 聊天页 |
|---|---|---|
| active + noul ≥ 阈值 | handleReplyNow(全功能 agent 生成) | 正常回复气泡 |
| active + noul < 阈值 | SILENCE,FinalAction="SILENCE",Reasoning="decision engine low confidence (p=0.xx)" | **轻量提示行**:"{agent} pass · 低置信"(variant=low_confidence) |
| shadow(任意结果,**含引擎错误**) | 只注记记录,照常走原路径 | 无(可观测在 ThinkingView/记录) |
| active + 调用错误/超时/key 未配 | SILENCE,Reasoning="decision engine error: ...",EngineMode="error" | 轻量提示行:"{agent} pass · 判断引擎不可用" |

**不降级原则**:任何 Jev 侧失败都不回退主模型判断——与既有 decide 契约一致(provider 错误 → SILENCE,decide.go:60 注释),错误可见性由提示行 + 记录承担,群聊若因引擎故障持续沉默,运营者从提示行一眼可见并切回 builtin。

### 4.6 决策记录扩展 + ddlCorpV18

```sql
ALTER TABLE decision_records ADD COLUMN engine TEXT NOT NULL DEFAULT '';
ALTER TABLE decision_records ADD COLUMN engine_probability REAL NOT NULL DEFAULT 0;
ALTER TABLE decision_records ADD COLUMN engine_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE decision_records ADD COLUMN engine_latency_ms INTEGER NOT NULL DEFAULT 0;
```

- 旧行零值=""(既有向后兼容先例);ListDecisions DTO 增同名字段。

### 4.7 聊天页 pass 指示

- 实施时改为**复用既有 [PASS] 瞬态通道**(优于原设计的落库 system 消息):`EventAgentPassed` 的 Data 扩展 `variant`("low_confidence"|"engine_error")/`engine`/`probability` 三键,前端 rooms.ts 以并行 `passMetaByRoom` Map 捕获,与既有 pass 指示同生命周期(3s 自动消散);
- ChatPanel 既有 pass 内联指示行按 variant 分支渲染:"pass · 低置信 (0.14)"(warning 色)/"pass · 判断引擎不可用"(error 色)/默认"选择跳过";
- 取消落库的理由:与 [PASS] 协议的既有语义完全一致(瞬态、不占历史流),避免多 agent 房间被持久 pass 行刷屏;历史可观测由 DecisionRecord(engine 四字段)+ ThinkingFeed 承担。

### 4.8 前端

**新子页 `web/src/views/settings/DecisionSettings.vue`**(AI 组,memory 之后):

- 菜单项:labelKey `settings.decision`(「发言判断/Decision」),图标 `Scale`,路由 `/settings/decision`;
- 页头「阶段 · 群聊参与决策(CONSIDER)」徽标行(未来管线分组视觉雏形);
- 结构:corp picker(自 MemorySettings 抽出或复制其模式)→ 状态条(当前生效引擎/可用性)→ 引擎单选卡×2(「内置 LLM 判断」[默认] / 「Jev 式决策模型」[需配置])→ 选中后者展开:
  - 后端单选:Ollama 本地 / TypeSafe 云端;
  - Ollama:Base URL(默认 http://localhost:11434)+ 模型名(默认 tev1:0.8b)+ 提示"需 Ollama ≥0.40.3 且已拉取决策模型";
  - TypeSafe:Base URL + API Key(留空保持已存,只回 configured 布尔);
  - 运行模式:生效(active)/ 影子(shadow,推荐先跑);
  - 高级折叠:回复阈值滑杆 0.1-0.9(默认 0.6)+ 超时;
  - **测试连接按钮**:POST test(表单当前值),显示 ✓ 连接成功 · {latency}ms · 样本判定 p={probability} 或自然语言错误;
- 保存按钮:Jev 未配 key(typesafe)时 disabled;保存后状态条动画换名 + 撤销链接。

**MessageBubble**:system+decision_pass 单行渲染(4.7);**ThinkingFeedCard**:CONSIDER 卡片加引擎徽标(`jev 0.97` / `jev·影子 0.37` / `内置` / `引擎错误`);i18n 中英双语同步。

## 5. 测试策略

- **decision 包**:state 构造截断(各字段超长)、JSON 解析(noul 缺失/畸形)、双后端 URL/鉴权头、超时;
- **httptest 假 systemone 服务**:ok 高置信/ok 低置信/500/超时四路径 × active/shadow 两模式;
- **scheduler 集成**:配置 systemone(active)后 CONSIDER 分支走向断言(mock engine 注入);低置信 pass 消息落库断言(metadata 正确);shadow 模式原路径不变断言;
- **API**:GET/PATCH/test 三端点(校验失败 400、key 不回传、test 不落库);
- **迁移**:V18 后旧零值行兼容;
- **前端 vitest**:DecisionSettings 表单显隐/测试连接状态机/保存校验;MessageBubble pass 渲染;ThinkingFeed 徽标。

## 6. 工程清单

后端:internal/decision/{config.go,engine.go,builtin.go,systemone.go,systemone_test.go,state.go};engine/multicorp.go(段读写);engine/engine.go(atomic 配置 + 启动加载);api/handlers/decision_engine_handlers.go;api/server.go 路由×3;storage/migrations.go(ddlCorpV18);storage/repository/decision_record_repo.go(字段);auto_chat_scheduler.go(拦截 + pass 消息)。
前端:views/settings/DecisionSettings.vue(+spec);SettingsView menuGroups;i18n zh/en;MessageBubble.vue;thinking/ThinkingFeedCard.vue;api 客户端方法;types。

## 7. 风险注记

- tev1 官方注明非英文未充分测试——本机中文实测可用,影子模式正是对冲;若英文消息表现差,后续在 state 模板加语言自适应(非目标,先观察);
- pass 提示在多 agent 房间可能密集——单行轻量渲染控制视觉噪音,聚合优化留待实测(§8);
- Ollama 决策编码兼容性:模型 requires 0.40.4,设置页 Ollama 后端提示最低版本;连接测试即时暴露不兼容错误。

## 8. 后续机会

- 感知打分器(semanticScore 关键词 → reranker/决策模型)成为第二个阶段引擎时:Settings 开「管线引擎」分组(记忆/决策/感知),路由扁平迁移成本≈一个数组;
- pass 提示聚合渲染;agent 级覆盖(inherit-first 模式);影子数据对比面板;Choice 问题一次判定多 agent(中心化 speaker selection);
- state 模板参数化(per-agent 定制精选字段)。
