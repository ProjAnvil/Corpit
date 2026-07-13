# Corpit - AI 公司框架设计方案

> **项目名称**：Corpit (Corp It Up)
> **理念**：用上帝视角创建一个完全由 AI Agents 主导运营的虚拟公司
> **日期**：2026-04-03
> **版本**：v0.6.0 (synced with implementation as of 2026-05-23)

---

## 目录

### 核心设计（章节 1-13）

| 章节 | 文件 | 内容概要 |
|------|------|---------|
| 1 | [DSN_1_project_vision.md](DSN_1_project_vision.md) | 项目愿景、核心概念、关键特性、用户场景 |
| 2 | [DSN_2_memory_research.md](DSN_2_memory_research.md) | 外置 Memory 调研（Mem0、Letta、CAMEL-AI、AutoGen） |
| 3 | [DSN_3_system_architecture.md](DSN_3_system_architecture.md) | 系统架构设计、高层架构图、核心组件职责、消息流转、调度模型 |
| 4 | [DSN_4_core_modules.md](DSN_4_core_modules.md) | 核心模块详细设计（Agent、Memory、ChatRoom、Task、EventBus） |
| 4a | [DSN_4a_memory_system.md](DSN_4a_memory_system.md) | Memory 系统详细设计（多层记忆、衰减、蒸馏、FTS5 检索） |
| 5 | [DSN_5_cli_and_web_ui.md](DSN_5_cli_and_web_ui.md) | CLI 命令与 Web UI（Cobra 命令、Vue SPA 前端） |
| 6 | [DSN_6_agent_workspace.md](DSN_6_agent_workspace.md) | Agent Workspace 与技能系统（目录结构、技能文件、外部技能扫描） |
| 7 | [DSN_7_permission_system.md](DSN_7_permission_system.md) | 权限系统设计（RBAC + ABAC 混合模型、角色权限矩阵） |
| 8 | [DSN_8_sandbox_permission.md](DSN_8_sandbox_permission.md) | 沙箱权限系统（Trusted Zone、命令分级、网络策略） |
| 9 | [DSN_9_provider_abstraction.md](DSN_9_provider_abstraction.md) | Provider 抽象层设计（AIProvider 接口、Claude/Claude-API/OpenAI/Gemini/Ollama） |
| 10 | [DSN_10_data_model.md](DSN_10_data_model.md) | 数据模型设计（SQLite ER 图、DDL） |
| 11 | [DSN_11_api_design.md](DSN_11_api_design.md) | API 接口设计（REST API、SSE 实时推送、MCP 端点） |
| 12 | [DSN_12_implementation_roadmap.md](DSN_12_implementation_roadmap.md) | 实施路线图（Phase 1-6） |
| 13 | [DSN_13_tech_stack.md](DSN_13_tech_stack.md) | 技术选型（Go/Fiber/SQLite/Vue Vapor、目录结构、配置示例） |

### 扩展设计（章节 14-20）

| 章节 | 文件 | 内容概要 |
|------|------|---------|
| 14 | [DSN_14_config_simplification.md](DSN_14_config_simplification.md) | 配置极简化与可拓展性重构 |
| 15 | [DSN_15_corp_isolation.md](DSN_15_corp_isolation.md) | 公司文件夹隔离、Claude 配置自动发现、Per-Corp 数据库与 Memory 增强 |
| 16 | [DSN_16_web_chat_panel.md](DSN_16_web_chat_panel.md) | Web 聊天面板与公司选择 |
| 17 | [DSN_17_group_chat_orchestration.md](DSN_17_group_chat_orchestration.md) | 群聊编排与 Agent 互动（房间类型、调度器行为） |
| 18 | [DSN_18_auto_group_chat.md](DSN_18_auto_group_chat.md) | 多 Agent 自动群聊系统（社交图谱、多层记忆、内心独白、分层过滤） |
| 19 | [DSN_19_web_frontend.md](DSN_19_web_frontend.md) | Web 前端与后台服务模式（Vue 3 Vapor、SSE、页面结构） |
| 20 | [DSN_20_agent_mcp_server.md](DSN_20_agent_mcp_server.md) | Agent MCP Server — Agent 自主操控聊天能力 |
| 21 | [DSN_21_relationship_graph_page.md](DSN_21_relationship_graph_page.md) | 员工关系图谱页面设计（force-graph 可视化、社交图谱 API） |
| 22 | [DSN_22_thinking_process_page.md](DSN_22_thinking_process_page.md) | 员工思考过程查看页面设计（决策记录时间线、实时思考流） |
| 23 | [DSN_23_sandbox_enforcement.md](DSN_23_sandbox_enforcement.md) | 沙箱通电：SandboxManager.Evaluate 经 PreToolUse hook 接入执行路径（agentID 闭包绑定、与 CanUseTool/computeDisabledBuiltins 共存） |
| 24 | [DSN_24_skill_registry.md](DSN_24_skill_registry.md) | Skill 系统注册化与注入管控（注册表、授权过滤、内容校验、审计、迁移兼容） |
| 25 | [DSN_25_langchain_engine.md](DSN_25_langchain_engine.md) | LangChain Agent Engine 接入（可切换底层 engine、AIProvider 第二实现、类型转换层、API key 加密存储复用、partner 选择机制） |
| 26 | [DSN_26_sandbox_boundary_permission.md](DSN_26_sandbox_boundary_permission.md) | 沙箱边界驱动权限模型：三档体系(restricted/open/supervised)、SandboxEnforcer 从 deny即止改造为 deny→询问→记忆回路、绝对禁区护栏、记忆三层(L1当次/L2 SessionRule/L3 TrustedZone)、open档越界读降级审计。**含实施增量(§17)**：open 覆盖 RBAC 角色权限层 / 接线修复(bootAgent 漏传 PermissionMode + EnableSandboxEnforcement 从未置 true) / prompt 注入权限档位+反编造准则 / @ 排他群聊语义 |
| 27 | [DSN_27_chat_orchestration_modes.md](DSN_27_chat_orchestration_modes.md) | 多 Agent 群聊 Orchestration 模式增强：房间级 ChatOrchestrationMode(freeform/sequential/concurrent/handoff/groupchat)、新建独立 OrchestrationScheduler(中心化loop + 事件扇出双路径)、SpeakerSelector + TerminationPolicy 抽象、resolveScheduler 工厂统一启动判断、chatrooms 加 orchestration_mode/config 列、DecisionRecord 加 reason/selected_by 审计字段、CreateRoomDialog 模式选择 UI。Magentic/热切换/显式 handoff 工具留二期扩展点 |
| 28 | [DSN_28_memory_engine_pluggability.md](DSN_28_memory_engine_pluggability.md) | Memory 引擎可插拔架构：`MemoryEngine` Strategy 接口(Store/Search/SearchHierarchical/Delete/Close) + `NewMemoryEngine` Factory(按 `Corp.Config` JSON 选型)、FTS5Engine(默认/向后兼容)/ChromemEngine(chromem-go 语义检索,零CGO)/HybridEngine(RRF 融合)三种实现、EmbeddingProvider 抽象(OpenAI+Ollama)、衰减仍统一作用于 SQLite 权威层、`CreateCorpWithEngine` 新增方法保留原 `CreateCorp` 签名、引擎接线时机在 `StartWithCorpID`(而非 `NewEngine`) |
| 29 | [DSN_29_dashboard_overview_redesign.md](DSN_29_dashboard_overview_redesign.md) | 概览页面(Dashboard)重设计：从单栏扁平列表升级为「Hero 品牌锚点 + 驾驶舱主体」融合气质的两栏页面。Hero 渲染被浪费的 corp.name/mission/运行天数；4 张升级 KPI 卡含占比条；2 张手绘 SVG 图表(Agent 状态环图 + 部门/级别分布条，支持维度切换)；活动流复用 roomsStore.lastMessages；团队/房间双 tile 新形态入口；明暗主题全 daisyUI 语义 token；0 后端改动、0 新依赖；三档响应式断点(≥1280/768-1279/<768) |
| 30 | [DSN_30_bubble_retry_ux.md](DSN_30_bubble_retry_ux.md) | Provider 重试契约化 + LLM 气泡失败/重试/手动重试 UX。QueryOptions.OnRetry 契约(provider 自实现重试: Claude 补 OnRetry 调用、LangChain 从零加 withLangChainRetry)、ClassifyError 包级函数(4 档: rate_limited/max_turns/cancelled/unknown)、agent.retry/agent.failed 通用事件(stream+one-shot 共用，方向 C)、StreamingBubble 4 状态机(streaming/retrying/failed/cancelled)+半截气泡折叠、手动重试 API(POST /rooms/:id/agents/:agent_id/retry，resend 语义，不新建消息)。P0 拆 provider 契约/应用层/前端三段，P1 手动重试，P2 其他 provider+持久化+delta buffer |
| 31 | [DSN_31_mention_tool_and_prompt_governance.md](DSN_31_mention_tool_and_prompt_governance.md) | @mention 治理 + tool/prompt 防膨胀（三视角论证：Lead+产品+架构）。论证 1 推 **B 方案**（不 tool 化）：统一 `ExtractMentions` helper 4 层解析（agent_id > full_name > alias > first-name 消歧 + first-name 在 full_name/agent_id 命中时抑制）+ `Profile.Aliases` 字段 + 4 处 scheduler 统一 + prompt 引导用 `@{full_name}`/`@{agent_id}` 不调 tool；A（tool 化）因 LLM 工具使用率/双路径硬伤被否。论证 2 推 **方向 5+3+2**（代码 ToolSchema 加 Scene 元数据 + 场景化注入 + prompt 从 tool description 自动生成）；全量 DB 化被否（附录 A：DB 化是 per-corp 差异化专用工具，和防膨胀正交，非基石）。P5 per-corp override 表按需未来 |
| 32 | [DSN_32_uv_python_bridge.md](DSN_32_uv_python_bridge.md) | uv Python 桥接：验证"自建 MCP 工具 + Skill"扩展机制的首个试点，不做 OCR/Search/Screenshot/PDF 具体能力。**双面架构**：(1) Agent 执行面——`internal/uvbridge/uv_manager.go`(`UvManager` 管理 uv 二进制运行时懒下载/校验/复用，pin 固定版本 0.11.28，不打包进编译产物；**第四轮实施偏离**：从原设计的 `internal/mcp/uv_manager.go` 移到独立包 `internal/uvbridge` 避免 import cycle；`Engine.UvManager` 字段类型为 `engine.UvBridge` 接口便于 handler 注入 stub)+ `internal/mcp/tools_python.go`(新 MCP 工具 `corpit_run_python_script`，硬编码 `scriptWhitelist` 白名单，**禁止 Agent 传任意代码**，仅能调用预置 `.py` 脚本；复用 `s.engine.UvManager` 共享单例)+ 验证 demo 脚本 `internal/mcp/pyscripts/fetch_url_text.py`(PEP723 声明 httpx 依赖)+ 配套 skill 模板 `docs/skills/python-bridge.md`(DSN_24 registry 未实施，按 DSN_6 手动挂载)。(2) Corp 操作员管理面（第二轮追加）——前端设置页 `PythonBridgeSettings.vue`(uv 路径三档解析配置 + per-corp 持久环境 `~/.corpit/corps/{corp}/uv-env/` 的包 list/install/uninstall) + REST API 8 条路由 + UvManager 扩展(路径解析 explicit>system>corpit-managed、OS 探测 exec.LookPath、持久环境生命周期 uv venv、pip 子命令封装 + stdout 解析)。安全边界：执行面白名单强制 + 下载 checksum 校验 + 不 shell out 官方 curl\|sh；管理面属操作员运维行为(类比配 API key)，不经过 Agent sandbox、不暴露为 MCP 工具，有供应链风险提示+审计日志(经 `h.logger` 的 `logPipEvent` 辅助，因 engine.Logger 未导出)。uv 路径存全局 DB `app_settings` 表(全局资产)，持久环境 per-corp 存文件系统(遵循 DSN_15 隔离)。安装同步等待 300s + per-corp 互斥锁串行化。脚本消费持久环境标为 future；环境销毁 `DELETE /corps/:id/python-env` 标 future(UI 预留按钮但本期无端点)。**实施已完成并通过 Lead 验收**（`go build ./...` exit 0、`internal/uvbridge` 包测试全绿）；详见文档第四轮修订说明 |
| 33 | [DSN_33_corp_skill_registry.md](DSN_33_corp_skill_registry.md) | Corp 级技能注册表 + 跨 Provider 渐进式披露 + Workspace 清理迁移：**三份既有设计的收敛落地**——把 DSN_24 已设计但从未实施的 `skills`/`agent_skills`/`skill_role_defaults` 三表 + `AuthorizeAndFilter` 校验管线原样实施；复用 DSN_32 验证过的"MCP 工具 + Skill 文件"架构模式，新增 `corpit_skills_list`(Level 0 discovery，仅 name+description)+ `corpit_skill_view`(Level 1/2，按需返回正文/子文件) 两个 MCP 工具，对齐 agentskills.io 开放标准的渐进式披露三层，替代 `buildSkillsLayer` 全量拼接 system prompt 的旧方式；经现有 `ToolRegistry`/`AsProviderTools` 统一注入 Claude/OpenAI/Gemini/Ollama/LangChain 五个 provider，不依赖任何 provider 原生技能挂载（明确排除该路线）。**多 agent 协同**：新增 `corpit_grant_skill`(个体间授予，需自己已持有该技能)+ `corpit_promote_skill`(提升为角色默认，默认仅 VP/CEO 可用) 两个工具，复用 `PermissionManager` 现有 RBAC，新增 `ResourceSkill` 权限资源类型而非新造权限模型。**Workspace 一次性清理迁移**(用户明确追加需求)：现存 `~/.corpit/corps/{corp}/agents/{name}/skills/*.md` 按内容哈希去重迁入注册表，成功迁移的文件先备份到 `.skills_migration_backup/` 再删除，同名不同内容的冲突文件保留原地+保留旧的直接加载路径兜底(不强制删除)，用 `.skills_workspace_cleaned` marker 文件保证幂等，全程审计。数据模型零新增/零修改(完全复用 DSN_24 三表，仅 Go 结构体非破坏性加字段)。**非目标**：agent 自主创建新技能内容(留未来 DSN)、provider 原生技能目录挂载、外部技能 Hub 生态对接、技能包 Bundle。**状态：已 Lead 审计通过（2026-07-09），进入实施**（实施 todo：`docs/todos/20260709-corp-skill-registry-dsn.md`）。初稿因 `corpit-designer` 连续 4 次遭遇基础设施网络故障 `net::ERR_CONNECTION_CLOSED` 无法完成 dispatch，由 Lead 代笔撰写；Lead 审计更正项：迁移版本号 `ddlCorpV11`/`ddlV12`（DSN 旧编号已被 DSN_27 占用）实际应为 `ddlCorpV13` |
| 34 | [DSN_34_bundled_skill_packages.md](DSN_34_bundled_skill_packages.md) | 内置技能打包与首次落地分发机制：调研真实存在的现代 agent 框架 Hermes Agent(NousResearch) 与 OpenClaw 的"bundled skills"设计（`.bundled_manifest` 内容哈希清单防覆盖用户编辑 / bundled 是最低优先级来源），验证用户"go:embed 打包进二进制 + 落地到 `~/.corpit/skills`"的设想架构正确，据此设计：(1) 全局落地机制——`corpit init`/`corpit start` 均触发的幂等 `Materialize()`，用内容哈希清单区分"未改可覆盖/已改永久跳过"；(2) `skills.source` CHECK 约束扩容为 `bundled`（SQLite 表重建迁移，`ddlCorpV14`，单库 Version 15/corp Version 14）；(3) 三源优先级 `workspace > claude > bundled`（`GetSkillByName` 排序表达式扩展），bundled 技能通过 `SetRoleDefault` 全角色默认授权；(4) python 依赖型内置技能的门控从"文件是否落地"改为"该 corp 是否已配置 uv 持久环境才默认授权"（偏离用户原始设想并给出理由：全局目录与 per-corp python bridging 开关作用域不匹配）；(5) python 脚本白名单接线明确选定"正本仍只在 `internal/mcp/pyscripts/`，技能包内 scripts/ 只是同一 embed 源生成的只读参考副本，从不作为执行路径"，维持 DSN_32 的"仅编译期认可脚本可执行"不变式；(6) 选型 4 个内置技能：`plan`(纯md)/`code-review-checklist`(纯md)/`doc-extract`(md+python)/`data-analysis`(md+python)，`web-research-fallback` 因依赖完整声明式门控系统（非目标）本期不做。**状态：设计完成，待 Lead 审计**（设计 todo：`docs/todos/20260710-bundled-skill-packages-dsn.md`）。因 `corpit-designer` 连续 2 次遭遇基础设施网络故障无法完成 dispatch，由 Lead 直笔撰写 |
| 35 | [DSN_35_agent_eval_suite.md](DSN_35_agent_eval_suite.md) | Agent 跨 Provider 行为 Eval 套件——**简版 DeepEval**（agent 开发期 eval，不用跑 Corpit 即可验证 agent 行为）：`//go:build eval` 的 `tests/eval/`，默认不进 CI，`go test -tags=eval` 显式触发。**核心架构=Trace + Metric 模型**（借鉴 DeepEval `EvalCase+Metrics` 范式，零新依赖/不引 Python 框架）：harness 跑一轮 agent turn 记录完整 `EvalTrace`(工具调用/消息/DecisionRecord 决策/mention 事件/房间成员终态)，每个 Case 挂**一组具名 `Metric`**(各自独立 pass/fail 进报告)，阈值(`repeats`+`pass_threshold`)作用于**每 Metric**。内置 8 个 Metric：`ToolCalled`/`RoomExists`/`MemberInvited`/`MentionTargeted`/`MentionEvent`/`AgentReplied`/`AgentSilent`/`NoError`。**生产 system prompt 硬锁定**(HC1)：eval 经真实 `engine.bootAgent`→`agent.NewPromptBuilder().WithCorp().WithColleagues().WithSkills()...Build()`(engine.go:504-582)五层拼接路径，prompt 与生产零差异，测试只控初始上下文+触发消息，禁止注入/覆盖。**两维度 Test Case 目录**(8 个)：① tool-calling(TC-T1 建群/T2 拉人/T3 @mention/T4 建群+拉人组合) ② 决策(TC-D1 被@回复/D2 无关沉默/D3 被点名回复/D4 邀请+参与)。**DecisionRecord 升级为决策类 Case 断言面**(v2 关键修订)：`FinalAction`(REPLY/SILENCE) 在 perception 全 5 分支写入(auto_chat_scheduler.go:470/497/514/584/587)是 agent 最终行为决策；对 tool-calling 类仍是诊断。复用 `tests/e2e/` bootstrap(内存 SQLite+corp+4 agents)，抽 `tests/share/` 共享包解跨 build tag 导入；mock 换成 `.env` 配的真实 provider。**配置**：`.env`(gitignored) 全局 `EVAL_PROVIDER/MODEL/API_KEY/BASE_URL`+per-agent 覆盖，key set 为 env var 走 provider fallback 链；claude model 强制 sonnet/opus/haiku 别名；报告 stdout(Markdown)+文件(JSON, `EVAL_REPORT_DIR`)双输出。离线回退 SKIP。**Lead v2 裁决 5 项**：Q1 `tests/share/` 重构纳入且作第一步(+e2e 回归门)；Q2 **v1 不加 `ToolRegistry.Replace`、保持零 `internal/` 侵入**，`ToolCalledMetric` 用副作用推断，精确 ToolCall 序列留 phase 2；Q3 非@语法判 FAIL；Q4 多 provider 矩阵留二期；Q5 决策类 Case Threshold 允许 0.6。Lead 审计更正项：消息仓库实为 `message_repo.go`(`MessageRepo`)，非初稿 `room_message_repo`。**状态：已 Lead 审计通过（2026-07-10 v2），待实施**（todo：`docs/todos/20260710-agent-eval-suite-dsn.md`） |
| 36 | [DSN_36_context_assembler.md](DSN_36_context_assembler.md) | Context 层重构：ContextAssembler 接口与策略——统一 4 个 scheduler 散落的 prompt 拼装(RoomScheduler/EventDrivenScheduler/AutoChatScheduler/OrchestrationScheduler 共 7 处 buildContextPrompt/generateReply 函数；WorkCycleScheduler 经核实不拼 prompt)。**token 预算模型**：tiktoken-go 离线估算 + provider usage 回传校准，按 History(50%)/Memory(15%)/Scene(10%)/Response(25%) 四段分配。**SummaryBuffer compaction**：滚动摘要替代当前固定条数截断(BufferWindow K=10/20)，新建 `ConversationCompactor`(不复用 Distiller——fact extraction vs narrative summarization 语义不同)，异步执行+同步 fallback。**per-turn MemorySelector**：动态 hybrid 检索替代 boot-time 硬编码 top-5 memory 注入(复用 InnerMonologue.RetrieveMemories 双路模式+token 预算约束)。**SceneSpec 参数**(RoomType/Phase/OrchestrationMode/ResolveSenderNames/IncludeTimestamp/InstructionOverride)吸收全部 scheduler 差异，保留两套历史渲染格式语义(NameResolved/Timestamped)。ContextAssembler 只管 per-turn 动态 context，不碰 PromptBuilder 五层 system prompt(boot-time static)。feature flag `context_assembler_enabled` 灰度，Phase 1 逐字符行为等价。新建 `internal/agent/context/` 包 + tiktoken-go 依赖。为 P2 技术债(engine.go god object 拆分/prompt 拼装结构去重，见 `docs/todos/20260712-engine-god-object-prompt-refactor.md`)铺路——ContextAssembler+SceneSpec 是其 ContextBuilder 的 target abstraction。**状态：Phase 1 + Phase 2 (2.1-2.3) byte-equal 接入完成；1.5 compaction + 2.4 MemorySelector 实施完成（2026-07-13 6cafd00）+ eval case（7245c53）。Batch E live eval（deepseek-v4-pro）：1.5 compaction ✅ TC-C1 PASS 66.7% + 现有 8 case baseline 不破坏；2.4 memory ⚠️ TC-M1 FAIL 40%（根因 memory 子系统中文检索，非 2.4 wiring，见 docs/todos/20260713-memory-chinese-retrieval-fix.md）→ 默认 memory_enabled=false 待 memory 修复；2.5 移除 flag 待 2.4 修复后** |

### 附录


| 文件 | 内容概要 |
|------|---------|
| [DSN_appendix_a_claude_sdk.md](DSN_appendix_a_claude_sdk.md) | 与 Claude Agent SDK 的集成方式 |
| [DSN_appendix_b_adr.md](DSN_appendix_b_adr.md) | 架构决策记录（ADR-001 ~ ADR-003） |

### 相关文档

- 详细实施计划：[../plan/](../plan/) 目录
- 研究文档：[../research/](../research/) 目录
