## 10. API 接口设计

### 10.1 REST API

```
Base Path: /api/v1

# === 公司管理 ===
GET    /corp                           获取当前公司详情
GET    /corps                          列出所有公司
POST   /corps                          创建公司
GET    /corp/org-chart                 获取组织架构图

# === 部门管理 ===
GET    /departments                    列出所有部门
POST   /departments                    创建部门

# === Agent 管理 ===
GET    /agents                         列出所有 Agent
GET    /agents/:id                     获取 Agent 详情
GET    /agents/:id/status              获取 Agent 实时状态
GET    /agents/:id/settings            获取 Agent 设置
PUT    /agents/:id/settings            更新 Agent 设置
POST   /agents                         创建 Agent (招聘)
PATCH  /agents/:id                     更新 Agent 配置
DELETE /agents/:id                     删除 Agent
POST   /agents/batch-delete            批量删除 Agent

# === 角色模板 ===
GET    /role-templates                 列出角色模板

# === 聊天室 ===
GET    /rooms                          列出活跃聊天室 (含未读计数)
GET    /rooms/:id                      获取聊天室详情
GET    /rooms/:id/messages             获取聊天记录 (分页)
GET    /rooms/:id/messages/search      搜索房间内消息
GET    /rooms/:id/members              获取当前成员
POST   /rooms                          创建聊天室
POST   /rooms/:id/members              添加成员
POST   /rooms/:id/messages             发送消息 (人类发言)
POST   /rooms/:id/read                 标记房间已读
POST   /rooms/:id/cancel              取消房间中所有进行中的 Agent 工作
DELETE /rooms/:id                      归档聊天室

# === 全局消息搜索 ===
GET    /messages/search                跨房间搜索消息

# === 任务管理 ===
POST   /tasks                          创建任务 (人类下达)
GET    /tasks                          列出任务 (支持过滤)
GET    /tasks/:id                      获取任务详情

# === 产出物 ===
GET    /tasks/:id/artifacts            获取任务产出物

# === 记忆 ===
GET    /agents/:id/memories            获取 Agent 记忆 (分页+过滤)
GET    /corp/memories                  获取公司级记忆

# === 审计日志 ===
GET    /logs                           获取审计日志 (分页+过滤)

# === 控制 ===
POST   /corp/pause                     暂停公司运行
POST   /corp/resume                    恢复公司运行

# === Provider 管理 ===
GET    /providers                      列出所有已配置的 Provider
GET    /providers/:id                  获取单个 Provider 配置
POST   /providers                      创建 Provider 配置
PUT    /providers/:id                  更新 Provider 配置
DELETE /providers/:id                  删除 Provider 配置
GET    /providers/:id/api-key          获取 (脱敏) API Key
POST   /providers/:id/ping             测试已配置 Provider 的连通性
POST   /providers/ping-test            测试 Provider 配置 (不保存)

# === 工具审批 (Supervised 模式) ===
GET    /tool-approvals                 列出所有待审批请求
POST   /tool-approvals/:id             审批指定请求 (allow/deny/always_allow/always_deny)
GET    /tool-approvals/rules           列出所有 SessionRule
DELETE /tool-approvals/rules/:id       删除指定 SessionRule

# === 设置 ===
GET    /settings/skills                列出外部技能
POST   /settings/skills/scan           扫描外部技能
GET    /settings/ai                    获取 AI 设置
PUT    /settings/ai                    更新 AI 设置

# === 工具 ===
GET    /tools                          列出所有可用 MCP 工具
```

### 10.2 SSE 实时事件流

```
GET /api/v1/ws?types=room.message,agent.status

Content-Type: text/event-stream
```

通过 **Server-Sent Events (SSE)** 推送引擎事件到前端：

| 事件类型 | 描述 |
|---------|------|
| `room.message` | 聊天室新消息 |
| `room.created` | 新聊天室创建 |
| `room.archived` | 聊天室归档 |
| `room.phase_changed` | 房间 Phase 转换 |
| `room.topic_shifted` | 话题变化 |
| `room.group_silence` | 群聊静默超时 |
| `room.cancelled` | 房间对话被取消 |
| `agent.status_change` | Agent 状态变更 (idle/thinking/speaking/working/reporting/offline) |
| `agent.joined_room` | Agent 加入聊天室 |
| `agent.left_room` | Agent 离开聊天室 |
| `agent.thinking` | Agent 开始思考 |
| `agent.passed` | Agent 发出 PASS 信号 |
| `agent.hired` | Agent 被招聘 |
| `agent.fired` | Agent 被解雇 |
| `agent.promoted` | Agent 升职 |
| `agent.reassigned` | Agent 重新分配 |
| `agent.work_completed` | Agent 完成独立工作 |
| `agent.mentioned` | Agent 被 @提及 |
| `agent.participation` | Agent 参与决策记录 |
| `task.created` | 任务创建 |
| `task.updated` | 任务更新 |
| `task.completed` | 任务完成 |
| `task.assigned` | 任务分配 |
| `scheduler.tick` | 调度器每轮完成 |
| `conversation.done` | 对话结束 |
| `permission.denied` | 权限拒绝 |
| `stream.delta` | 流式输出增量 |
| `stream.end` | 流式输出完成 |
| `tool.approval_needed` | 需要人工审批工具 |
| `tool.approval_resolved` | 工具审批结果 |

查询参数 `types` 可按逗号分隔过滤订阅的事件类型，默认订阅全部。

事件推送格式：

```json
{
    "type": "room.message",
    "timestamp": "2026-04-01T10:30:00Z",
    "room_id": "room_abc123",
    "data": {
        "id": "msg_xyz789",
        "sender_id": "agent_ceo",
        "sender_name": "Alice Chen",
        "type": "text",
        "content": "我们需要先明确需求范围...",
        "created_at": "2026-04-01T10:30:00Z"
    }
}
```

### 10.3 MCP Server 端点

Agent 通过 MCP 协议 (JSON-RPC over HTTP+SSE) 与 Corpit Engine 交互：

```
POST /mcp/v1/message                  MCP JSON-RPC 请求
GET  /mcp/v1/sse                      MCP SSE 事件流
```

协议版本：`2024-11-05`

4 组工具集（共 22 个工具）：

| 工具组 | 工具 | 描述 |
|--------|------|------|
| **Agent** | `corpit_whoami`, `corpit_list_colleagues`, `corpit_get_agent_status` | 查询组织内 Agent 信息 |
| **Chat** | `corpit_create_room`, `corpit_list_rooms`, `corpit_send_message`, `corpit_get_messages`, `corpit_invite_agent`, `corpit_leave_room`, `corpit_remove_member`, `corpit_list_members`, `corpit_direct_message`, `corpit_transition_phase` | 聊天室交互 |
| **Memory** | `corpit_store_memory`, `corpit_search_memory`, `corpit_recall_memory` | 记忆读写 |
| **Task** | `corpit_create_task`, `corpit_create_subtask`, `corpit_update_task_status`, `corpit_assign_task`, `corpit_list_my_tasks` | 任务操作 |

支持速率限制 (`ratelimit.go`) 和会话管理 (`session.go`)。

---

