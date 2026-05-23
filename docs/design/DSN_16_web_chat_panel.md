# Web 聊天面板

详见 [PLAN_9_chat_panel_tui.md](../plan/PLAN_9_chat_panel_tui.md)（原 TUI 计划已废弃，实际以 Web UI 方式实现）

## 概述

聊天面板是 Web UI 的核心交互界面（默认首页），用户通过浏览器访问 `http://localhost:8080` 即可进入。

## 页面布局

- **左侧边栏 (AppSidebar)**：房间列表，显示群聊室名称、未读消息计数和最后一条消息摘要。
- **右侧主区域 (ChatPanel)**：当前选中房间的消息流。
  - 消息按时间排列显示 (`MessageBubble`)。
  - Agent 正在输出时展示流式气泡 (`StreamingBubble`)，支持 Markdown 实时渲染 (`markstream-vue`)。
- **成员面板 (MembersPanel)**：当前房间的 Agent 成员列表及状态 (`StatusBadge`)。
- **底部输入框**：用户可发送消息（以 "God" 身份），触发 Agent 讨论。
- **创建群聊 (CreateRoomDialog)**：弹窗选择参与 Agent 和设定聊天主题。

## 实时更新

- 前端通过 SSE (`/api/v1/ws`) 订阅 `room.message`、`agent.status` 等事件。
- 新消息到达时自动追加到消息流底部并滚动。
- Agent 状态变更时实时更新 `StatusBadge`（🟢idle / 🟡thinking / 🔵speaking）。

## 路由

| 路由 | 行为 |
|------|------|
| `/` | 聊天首页，显示房间列表，未选中房间时显示欢迎页 |
| `/chat/:id` | 进入指定房间，右侧展示该房间消息 |
