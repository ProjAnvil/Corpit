# Agent MCP Server — Agent 自主操控聊天能力

详见 [PLAN_13_agent_mcp_server.md](PLAN_13_agent_mcp_server.md)

## 概述

为 Agent 提供标准 MCP (Model Context Protocol) Server，将聊天、任务、记忆等后端能力以受控方式暴露给 Agent，使其从"被动 tool 执行者"升级为"自主操控 Corpit 社交功能的一等公民"。

### 核心原则：自治 + 可观测

Agent 拥有行动自由，但**对人类完全透明**。Agent 自主创建的聊天室、自己安排的任务、互相私聊的 DM——全部在 Web UI 中实时可见。人类通过侧边栏的任务列表可以看到每个 Agent 自己给自己安排的工作；通过群聊列表可以看到 Agent 之间自建的讨论室。Agent 是有自主权的员工，人类是坐在透明办公室里的上帝。

## 核心设计

### 为什么是 MCP

- Agent 当前通过 in-process Go 函数调用 Corpit 功能（`CreateChatRoomTools`），耦合度高。
- MCP 是标准协议，松耦合、可扩展，未来 Claude Desktop / Cursor 等外部客户端也可连入同一 Server。
- 协议层天然隔离，统一鉴权与审计入口。

### 传输层

- 通过 SSE 复用现有 Fiber HTTP Server：`POST /mcp/v1/message` + `GET /mcp/v1/sse`。
- 内部 Agent 走简化身份路径（Engine 直接签发 session），外部客户端走 token 认证。

### 暴露的能力（✅ 允许）

| 类别 | 工具 | 说明 |
|------|------|------|
| Agent | `corpit_whoami` | 查询自身身份 |
| Agent | `corpit_list_colleagues` | 列出所有同事（name/role/status） |
| Agent | `corpit_get_agent_status` | 查询指定 Agent 状态 |
| 聊天 | `corpit_create_room` | 创建群聊 |
| 聊天 | `corpit_list_rooms` | 列出自己所在的聊天室 |
| 聊天 | `corpit_send_message` | 发送消息（支持 room_id 省略回退当前房间） |
| 聊天 | `corpit_get_messages` | 获取消息历史 |
| 聊天 | `corpit_invite_agent` | 邀请 Agent 进房间（支持 agent_name 模糊匹配） |
| 聊天 | `corpit_leave_room` | 离开聊天室 |
| 聊天 | `corpit_remove_member` | 移除成员（需权限） |
| 聊天 | `corpit_list_members` | 列出房间成员 |
| 聊天 | `corpit_direct_message` | 与另一个 Agent 私聊（自动建 DM room） |
| 聊天 | `corpit_transition_phase` | 转换房间 Phase |
| 任务 | `corpit_create_task` | 创建任务（支持 auto_room） |
| 任务 | `corpit_create_subtask` | 拆解子任务 |
| 任务 | `corpit_update_task_status` | 更新任务状态 |
| 任务 | `corpit_assign_task` | 分配任务 |
| 任务 | `corpit_list_my_tasks` | 列出分配给自己的任务 |
| 记忆 | `corpit_store_memory` | 存储**自己的**记忆 |
| 记忆 | `corpit_search_memory` | 搜索**自己的**记忆 |
| 记忆 | `corpit_recall_memory` | AI 辅助回忆（反思某主题） |

### 禁止的能力（❌ 不允许）

- Agent 不能修改其他 Agent 的 Profile、权限、记忆。
- Agent 不能招聘/解雇 Agent（God 权限）。
- Agent 不能修改权限策略、Provider 配置、公司/部门设置。

### Agent 间私聊

- `corpit_direct_message` 是核心工具，Agent 可自由与任意同事发起 DM。
- 自动创建 `direct:` 前缀的 DM room，EventDrivenScheduler 唤醒目标 Agent 回复。
- 让 Agent 之间形成真正的信息交换网络。

### 三层权限模型

1. **Tool Visibility** — 按角色过滤可见工具。
2. **Permission Gate** — 调用时检查房间成员资格、操作权限。
3. **Resource Scope** — Memory 强制 owner=caller，Agent info 只返回公开字段。

### 渐进迁移

- Phase 1（本 PLAN）：MCP Server 与 in-process tools 并行，不破坏现有功能。
- Phase 2：内部 Agent 也走 MCP Client，统一协议。
- Phase 3：支持外部 MCP Client 接入。
