1. 感知层（Perception） — internal/agent/perception.go
零 LLM 调用的打分层：用 GraphScore（社交图关系）、SemanticScore（语义相关度）、TopicScore（话题相关度）加权得到 composite score，判定 REPLY_NOW / CONSIDER / SILENCE 三档，@mention 会强制拉高分数。这是"要不要说话"的前置门槛，避免每条消息都触发 LLM。

2. 意图/决策层（Intent · Inner Monologue） — inner_monologue.go、dynamic_personality.go、monologue_parser.go
落在 CONSIDER 区间的消息交给 LLM 做结构化自我推理，产出 {thinking, action(REPLY/SILENCE), reason, content}。这里还结合动态人格（dynamic_personality）调整语气/立场，相当于"思考该不该回、怎么回"的意图规划层。

3. 上下文组装层（Context Assembly） — internal/agent/context/（assembler.go / scene.go / budget.go / compactor.go / estimator.go / memory_selector.go）
独立的 ctxasm 包，负责把"这一轮该给 LLM 看什么"拼装成 prompt：场景渲染（direct/group/phase/编排模式）、token 预算控制（budget/estimator）、超长上下文压缩（compactor）、记忆挑选（memory_selector）。这是 DSN_36 专门设计的一层，抽象出来是为了让不同调度器（Room/EventDriven/AutoChat）复用同一套拼装逻辑。

4. 记忆层（Memory） — internal/memory/
分层记忆系统：工作记忆（working_memory.go，短期）→ 语义/情景记忆检索（engine_hybrid.go 融合 chromem 向量库 + FTS5 全文，支持中文分词 engine_chinese_search）→ 衰减与蒸馏（decay.go / distill.go，旧记忆随时间衰减、定期归纳提炼）。对应 monologue 里的 L3(情景)/L4(语义) 记忆命中。

5. 工具使用层（Tool Usage） — internal/mcp/ + internal/engine/tools.go / task_tools.go
以 MCP（Model Context Protocol）为协议基础，把聊天室操作（create_room/join_room/send_message）、任务、技能（skill_registry）都包装成 ToolDefinition 注入到 Provider。上面还挂了 工具审批层（tool_approval.go）和 权限/沙箱层（permission.go、sandbox_enforcer.go、absolute_blacklist.go）控制 agent 能不能自主调用某个工具、能不能碰某个目录/命令。

6. 编排/调度层（Orchestration & Scheduling） — internal/engine/（scheduler.go、event_scheduler.go、work_cycle_scheduler.go、auto_chat_scheduler.go、speaking_coordinator.go、speaker_selector.go、phase_evaluator.go）
三种调度器（Room-based / Event-Driven / Auto-Chat Work-Cycle）决定"何时轮到哪个 agent 说话"，SpeakingCoordinator 做防复读/防死循环检测，phase_evaluator 追踪任务阶段（planning/execution/review）。这层是多 agent 协作特有的，单 agent 系统通常没有。

7. Provider 抽象层 + 持久化层 — internal/provider/、internal/storage/
屏蔽 Claude/OpenAI/Gemini/Ollama 差异，统一 Chat/ChatStream 接口，并负责 retry/审计日志落盘；底层是双库 SQLite（全局库 + per-corp 库）+ 文件系统 workspace（每个 agent 独立的 skills/memory/output/inbox 目录）。

一句话总结顺序：感知（要不要理）→ 意图/内心独白（怎么理）→ 上下文组装（喂什么给模型）→ 记忆（历史知识哪里来）→ 工具使用+权限沙箱（能做什么）→ 编排调度（轮到谁）→ Provider/存储（跑在哪、存哪）。这套设计比常见的 "intent-context-memory-tool" 四层多出了独立的感知打分层（省 LLM 调用）、编排调度层（多 agent 特有）和权限沙箱层（安全边界），是这个系统的特色所在。已梳理 Corpit 的 Agent 分层架构，共 7 层：感知层(perception.go 打分决定要不要回复)→意图/内心独白层(inner_monologue.go 结构化自我推理)→上下文组装层(internal/agent/context 独立ctxasm包，负责场景渲染/token预算/压缩/记忆挑选)→记忆层(internal/memory 工作记忆+向量/全文混合检索+衰减蒸馏)→工具使用层(internal/mcp + engine/tools.go，配合工具审批/权限沙箱)→编排调度层(engine 三种调度器+发言协调，多agent特有)→Provider抽象与持久化层(多模型适配+双库SQLite+文件workspace)。详情见上方回复。

