# 群聊编排与 Agent 互动

详见 [PLAN_11_group_chat_orchestration.md](../plan/PLAN_11_group_chat_orchestration.md)

- Web UI 支持创建群聊房间（CreateRoomDialog），指定初始参与 Agent 和讨论主题。
- 群聊创建后自动启动事件驱动调度器，Agent 立即围绕主题展开讨论。
- Agent 可通过 `invite_to_room` MCP 工具自主邀请其他 Agent 加入群聊。
- 新 Agent 加入时调度器自动触发其参与讨论（planning 阶段）。
- Web UI 实时展示 Agent 间的对话（通过 SSE 推送）、流式渲染思考过程和产出物。
- 用户可通过 API 控制调度器运行状态（pause/resume）。

## 房间类型（RoomType）

`ChatRoom` 通过 `room_type` 字段区分群聊 (`group`) 和私聊 (`direct`)：

| 特性 | 群聊 (`group`) | 私聊 (`direct`) |
|------|----------------|-----------------|
| **成员** | 多个 Agent + 人类观察者 | 1 个 Agent + 人类 |
| **感知层** | 三层过滤（Graph × Semantic × Topic） | 跳过，直接回复 |
| **内心独白** | CONSIDER 区触发 LLM 自我推理 | 不触发 |
| **[PASS] 行为** | 允许（~70% 消息被静默） | **禁止**，Agent 必须回复 |
| **SpeakingCoordinator** | 批处理窗口 + 排序 | 直接发送 |
| **社交图谱** | 记录 CO_DISCUSSED / REPLIED_TO | 仍记录（保留关系数据） |
| **记忆系统** | 情节记忆 + 语义蒸馏 | 相同（复用 memory 架构） |
| **Context Prompt** | 包含 `[PASS]` 指令 | 包含"不得使用 [PASS]"指令 |

### 数据模型

```sql
ALTER TABLE chatrooms ADD COLUMN room_type TEXT NOT NULL DEFAULT 'group';
-- room_type IN ('group', 'direct')
```

### 调度器行为

- **EventDrivenScheduler**: `buildContextPrompt()` 根据 `room.IsDirect()` 生成不同指令；`invokeAgent()` 在私聊时跳过 PASS 检测。
- **AutoChatScheduler**: `evaluateAgent()` 在私聊时跳过感知层，调用 `handleDirectReply()` 直接生成回复；使用独立的 `generateDirectReply()` 构建无 `[PASS]` 的 DM 专用 prompt。
- **RoomScheduler** (legacy): 同 EventDrivenScheduler 逻辑。

### API

`roomDTO` 新增 `room_type` 字段。`CreateRoom` handler 根据 `purpose` 前缀 `"direct:"` 自动标记 `room_type = "direct"`。`FindOrCreateDM` 创建时直接设置 `room_type = "direct"`。

