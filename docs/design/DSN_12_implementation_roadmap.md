## 11. 实施路线图

### ✅ Phase 1 — Provider + Storage + Agent 跑通

**目标**：单个 Agent 通过 Provider 抽象层运行，SQLite 持久化，Workspace 创建

> 详见 [PLAN_1_provider_storage_agent.md](../plan/PLAN_1_provider_storage_agent.md)

**已完成**：Claude/OpenAI/Ollama Provider、SQLite 双库架构、Agent Runtime。

### ✅ Phase 2 — 聊天室 + 调度 + CLI 命令

**目标**：多 Agent 在聊天室对话，CLI 可启动/停止/查看状态

> 详见 [PLAN_2_chatroom_scheduler_cli.md](../plan/PLAN_2_chatroom_scheduler_cli.md)

**已完成**：ChatRoom Manager、RoomScheduler、Cobra CLI (init/start/stop/restart/status)。

### ✅ Phase 3 — 组织架构 + 任务 + 权限

**目标**：完整的上下级关系、任务流转、权限校验

> 详见 [PLAN_3_org_task_permission.md](../plan/PLAN_3_org_task_permission.md)

**已完成**：Org Manager、Task Manager、Permission Manager、Sandbox Manager。

### ✅ Phase 4 — HTTP API + SSE 实时推送

**目标**：REST API + SSE 事件流，前端可接入

> 详见 [PLAN_4_http_api_websocket.md](../plan/PLAN_4_http_api_websocket.md)

**已完成**：Fiber v3 REST API、SSE 事件流、MCP Server 端点、嵌入式 Vue Web UI。

### ✅ Phase 5 — 多 Provider + 智能增强

**目标**：接入多种 AI Provider，记忆增强，产出物管理

> 详见 [PLAN_5_multi_provider_intelligence.md](../plan/PLAN_5_multi_provider_intelligence.md)

**已完成**：三个 Provider 全部实现、Memory Manager (衰减/蒸馏/FTS5)、Artifact Manager。

### ✅ Phase 6 — 配置极简化 + Web 前端 + 高级调度

**目标**：
- Config 极简化：仅保留 server/storage/logging/frontend
- 数据库化：所有业务配置迁入 DB，通过 Web UI 动态管理
- 默认 IT 公司 Seed：init 时自动创建 CEO/架构师/产品设计/工程师四角色
- Web 前端：Vue Vapor SPA，替代原计划的 TUI
- 高级调度：EventDrivenScheduler、AutoChatScheduler、社交图谱

> 详见 [PLAN_7_config_simplify_tui.md](../plan/PLAN_7_config_simplify_tui.md)

**已完成**：极简 YAML 配置、Web UI (Vue Vapor + Tailwind + daisyUI)、三种调度器、SocialGraph、TopicTracker、AgentOnboarder。

---

