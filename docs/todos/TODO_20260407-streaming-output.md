# Corpit TODO — 2026-04-07 — Streaming Output（流式输出）

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。

```mermaid
kanban
  todo[待办]
    task_p0_1[P0-1: ClaudeProvider 实现 StreamingProvider.QueryStream]
    task_p0_2[P0-2: Runtime 新增 ChatStream 方法 + 降级逻辑]
    task_p0_3[P0-3: EventBus 新增 stream.delta / stream.end 事件]
    task_p0_4[P0-4: Scheduler 集成 ChatStream 流式输出]
  inprogress[进行中]
  verify[待验证]
    task_p1_1[P1-1: SSE 层订阅新事件类型]
    task_p1_2[P1-2: 前端 markstream-vue + Mermaid 集成]
    task_p1_3[P1-3: StreamingBubble 流式消息组件]
    task_p1_4[P1-4: Rooms Store 流式状态管理]
  blocked[阻塞]
  done[已完成]
```

**列定义**：

| 列 | 对应状态 | 何时移入 |
|----|---------|---------|
| 待办 | `[ ]` | 创建 TODO 条目时 |
| 进行中 | `[~]` | Agent 开始实现时 |
| 待验证 | `[v]` | 实现完成，等待验证验收标准 |
| 阻塞 | `[!]` | 发现阻塞且无法自行解决时 |
| 已完成 | `[x]` | 验收标准全部通过时 |

---

## 背景

当前 Agent 回复流程：
1. `AutoChatScheduler` 触发 Agent 对话
2. `Runtime.Chat()` -> `provider.QuerySync()` (阻塞等待完整响应)
3. 完整响应写入 DB -> EventBus 发布 `room.message` -> SSE 推送给前端
4. 前端一次性渲染整条消息

**问题**：长回复时用户需等待数秒才能看到任何内容。

**目标**：实现 token 级流式输出，前端逐字渲染，支持 Mermaid 图表。

**SDK 验证**：Claude Agent SDK (`claude-agent-sdk-golang v0.1.55`) 确认支持流式输出：
- `Query()` 返回 `<-chan Message`，逐条推送 `StreamEvent` (含 `content_block_delta` + `text_delta`)
- `ClaudeSDKClient` 双向客户端的 `ReceiveResponse()` 返回 `<-chan Message`
- `StreamEvent` 结构: `{UUID, SessionID, Event: {type: "content_block_delta", delta: {type: "text_delta", text: "..."}}}`
- OpenAI provider 已有 `QueryStream()` 实现 (SSE chunks)

---

## 架构设计

### 层次变更

```
                     ┌────────────────────┐
                     │  Claude/OpenAI SDK  │  <- token-level streaming
                     └────────┬───────────┘
                              │ <-chan Message / StreamCallback
                     ┌────────▼───────────┐
                     │  provider.Query     │  <- 新增 QueryStream for Claude
                     │  StreamingProvider  │
                     └────────┬───────────┘
                              │ StreamCallback(token)
                     ┌────────▼───────────┐
                     │  Runtime.ChatStream │  <- 新增流式 Chat 方法
                     └────────┬───────────┘
                              │ StreamCallback -> EventBus
                     ┌────────▼───────────┐
                     │  EventBus           │  <- 新增 EventStreamDelta
                     └────────┬───────────┘
                              │ SSE push
                     ┌────────▼───────────┐
                     │  Frontend SSE       │  <- 追加 streaming buffer
                     └────────┬───────────┘
                              │ reactive content update
                     ┌────────▼───────────┐
                     │  markstream-vue     │  <- 流式 Markdown + Mermaid
                     └────────────────────┘
```

### 新增事件类型

```go
EventStreamDelta EventType = "stream.delta"    // token chunk
EventStreamEnd   EventType = "stream.end"      // stream 完成
```

#### stream.delta 数据格式
```json
{
  "type": "stream.delta",
  "room_id": "room-xxx",
  "agent_id": "agent-xxx",
  "data": {
    "message_id": "msg-xxx",
    "delta": "Hello",
    "block_type": "text"
  }
}
```

#### stream.end 数据格式
```json
{
  "type": "stream.end",
  "room_id": "room-xxx",
  "agent_id": "agent-xxx",
  "data": {
    "message_id": "msg-xxx",
    "content": "完整文本",
    "thinking": "完整思考过程"
  }
}
```

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认 provider 层是否已有 StreamCallback / QueryStream
find internal/provider -name "*.go" | xargs grep -l "StreamCallback\|QueryStream" 2>/dev/null

# 2. 确认 Claude SDK channel API 用法
find internal/provider -name "claude*.go" | xargs grep -n "claude.Query\|<-chan" 2>/dev/null

# 3. 确认 EventBus 现有事件类型定义
grep -n "EventType\|const (" internal/engine/eventbus.go | head -30

# 4. 确认 Scheduler 中 generateReply / generateDirectReply 的现有实现
grep -n "generateReply\|generateDirectReply\|handleDirectReply" internal/engine/auto_chat_scheduler.go | head -20

# 5. 确认 SSE ws.go 中 allTypes 列表
grep -n "allTypes\|EventStream" internal/api/handlers/ws.go | head -20

# 6. 确认前端 SSE 事件处理
find web/src -name "*.ts" -o -name "*.vue" | xargs grep -l "stream\|SSE\|EventSource" 2>/dev/null

# 7. 确认前端消息组件现状
find web/src/components -name "*Message*.*\|*Bubble*.*\|*Chat*.*" | head -20

# 8. 确认 Runtime.Chat 方法
grep -n "func.*Chat\b" internal/agent/runtime.go | head -10
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 后端流式核心链路，缺失则整个流式输出功能无法工作。

### [ ] P0-1: ClaudeProvider 实现 StreamingProvider.QueryStream

- **实际现状**（源码核实）：
  - 文件：`internal/provider/claude.go`
  - 关键证据：OpenAI provider 已有 `QueryStream()` 实现 (SSE chunks)；Claude provider 仅有 `QuerySync()`
  - Claude Agent SDK `claude-agent-sdk-golang v0.1.55` 的 `Query()` 返回 `<-chan Message`，支持 `StreamEvent` 逐条推送
- **影响**：Claude provider 作为核心 LLM 后端，不支持流式则整个流式输出链路断裂
- **目标**：
  1. 为 `ClaudeProvider` 实现 `StreamingProvider` 接口的 `QueryStream()` 方法
  2. 使用 SDK `Query()` channel API 消费 `StreamEvent`，提取 `text_delta` 调用 callback
  3. 处理 `AssistantMessage`、`ResultMessage`、错误 channel
- **实现方案**：

```go
func (p *ClaudeProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, callback StreamCallback) ([]ProviderMessage, error) {
    queryOpts := *p.opts
    messages, errs := claude.Query(ctx, prompt, &queryOpts)

    var result []ProviderMessage
    for {
        select {
        case msg, ok := <-messages:
            if !ok { goto Done }
            switch m := msg.(type) {
            case *claude.StreamEvent:
                if delta := extractTextDelta(m.Event); delta != "" {
                    callback(delta)
                }
            case *claude.AssistantMessage:
                if pm := convertFromClaudeMessage(msg); pm != nil {
                    result = append(result, *pm)
                }
            case *claude.ResultMessage:
                goto Done
            }
        case err := <-errs:
            if err != nil { return nil, err }
        case <-ctx.Done():
            return nil, ctx.Err()
        }
    }
Done:
    return result, nil
}
```

- **验收标准**：`go test ./internal/provider/...` 中 Claude QueryStream 测试通过；模拟 StreamEvent channel 验证 delta 回调被正确触发

---

### [ ] P0-2: Runtime 新增 ChatStream 方法 + 降级逻辑

- **实际现状**（源码核实）：
  - 文件：`internal/agent/runtime.go`
  - 关键证据：当前仅有 `Chat()` 方法，调用 `provider.QuerySync()` 阻塞等待
  - 缺失：无 `ChatStream()` 方法，无 `StreamingProvider` 接口检测
- **影响**：没有 `ChatStream` 入口，上层 Scheduler 无法触发流式输出
- **目标**：
  1. 定义 `StreamDeltaCallback func(delta string, blockType string)` 类型
  2. 新增 `ChatStream()` 方法
  3. 检测 provider 是否实现 `StreamingProvider`，是则调用 `QueryStream`，否则降级为 `QuerySync`
- **实现方案**：

```go
type StreamDeltaCallback func(delta string, blockType string)

func (r *Runtime) ChatStream(ctx context.Context, message string, onDelta StreamDeltaCallback, statusCB StatusCallback) (*ChatResult, error) {
    if sp, ok := r.provider.(StreamingProvider); ok {
        // 流式路径
        msgs, err := sp.QueryStream(ctx, message, r.buildOpts(), func(delta string) {
            onDelta(delta, "text")
        })
        // ... 处理结果
    } else {
        // 降级为同步
        return r.Chat(ctx, message, statusCB)
    }
}
```

- **验收标准**：`go test ./internal/agent/...` 中 ChatStream 测试通过；验证 StreamingProvider 存在时走流式路径、不存在时降级为同步

---

### [ ] P0-3: EventBus 新增 stream.delta / stream.end 事件

- **实际现状**（源码核实）：
  - 文件：`internal/engine/eventbus.go`
  - 关键证据：现有 `room.message` 等事件类型，无 `stream.delta` / `stream.end`
- **影响**：没有流式事件定义，Scheduler 无法发布 delta，前端无法接收
- **目标**：
  1. 在 eventbus.go 新增 `EventStreamDelta EventType = "stream.delta"`
  2. 新增 `EventStreamEnd EventType = "stream.end"`
- **验收标准**：`go build ./internal/engine/...` 编译通过；事件常量可被其他包引用

---

### [ ] P0-4: Scheduler 集成 ChatStream 流式输出

- **实际现状**（源码核实）：
  - 文件：`internal/engine/auto_chat_scheduler.go`
  - 关键证据：`generateReply` / `generateDirectReply` 调用 `Runtime.Chat()` 同步方法
  - 缺失：无流式调用逻辑，无消息 ID 预分配，无 delta 事件发布
- **影响**：Scheduler 是流式链路的调度中枢，不集成则流式无法触发
- **目标**：
  1. 修改 `generateDirectReply` 优先使用 `ChatStream`
  2. 预分配消息 ID (ULID)
  3. 每次 delta -> `EventBus.Publish(EventStreamDelta, {...})`
  4. 完成后 -> 写入 DB + 发布 `EventStreamEnd`
  5. **直聊 vs 群聊策略**：
     - 直聊 (`handleDirectReply`): 直接流式输出，delta -> SSE -> 前端
     - 群聊 (`SpeakingCoordinator`): 第一版不做 delta 流式，收集完整内容后通过 Coordinator 审核，保持完整消息发送
- **验收标准**：`go build ./...` 编译通过；`go test ./internal/engine/...` 中 Scheduler 集成测试通过

---

## P1 — 核心差异化功能

> P1 = 前端流式渲染链路，实现后用户体验显著提升。

### [ ] P1-1: SSE 层订阅新事件类型

- **实际现状**（源码核实）：
  - 文件：`internal/api/handlers/ws.go`
  - 关键证据：`allTypes` 列表定义 SSE 订阅的事件类型集合
  - 缺失：未包含 `stream.delta` / `stream.end`
- **影响**：前端 SSE 连接收不到流式事件，整个前端流式渲染无法工作
- **目标**：
  1. 在 `allTypes` 中添加 `EventStreamDelta` 和 `EventStreamEnd`
- **验收标准**：`go build ./...` 编译通过；SSE 客户端能收到 `stream.delta` / `stream.end` 事件

---

### [ ] P1-2: 前端 markstream-vue + Mermaid 集成

- **实际现状**（源码核实）：
  - 文件：`web/src/main.ts`、`web/package.json`
  - 关键证据：当前无 markstream-vue 依赖，消息渲染使用简单文本插值
  - 缺失：无流式 Markdown 渲染，无 Mermaid 图表支持
- **影响**：流式 token 到达前端后无法正确渲染 Markdown/Mermaid
- **目标**：
  1. 安装依赖：`pnpm add markstream-vue mermaid`
  2. 在 `main.ts` 初始化 markstream-vue CSS + Mermaid：

```ts
import 'markstream-vue/index.css'
import { enableMermaid } from 'markstream-vue'
enableMermaid()
```

  3. 新增 TypeScript 类型定义：

```ts
interface StreamDeltaEvent {
  message_id: string
  delta: string
  block_type: 'text' | 'thinking'
}

interface StreamEndEvent {
  message_id: string
  content: string
  thinking?: string
}
```

- **验收标准**：`pnpm install` 成功；`npx vue-tsc --noEmit` 类型检查通过

---

### [ ] P1-3: StreamingBubble 流式消息组件

- **实际现状**（源码核实）：
  - 文件：`web/src/components/` 目录下无 StreamingBubble 组件
  - 关键证据：当前 `MessageBubble.vue` 使用 `{{ message.content }}` 文本插值
  - 缺失：无流式渲染组件，无 `MarkdownRender` 使用
- **影响**：流式消息无法以 Markdown/Mermaid 形式实时渲染
- **目标**：
  1. 新增 `StreamingBubble.vue` 组件：

```vue
<MarkdownRender
  :content="streamContent"
  :enable-mermaid="true"
  :max-live-nodes="0"
  :batch-rendering="{ renderBatchSize: 16, renderBatchDelay: 8 }"
/>
```

  2. 改造 `MessageBubble.vue`：Agent 消息使用 `<MarkdownRender>` 替代 `{{ message.content }}`，启用 `:enable-mermaid="true"`
  3. 在 `ChatPanel.vue` 集成 `StreamingBubble`
- **验收标准**：`npx vue-tsc --noEmit` 通过；流式消息可实时渲染 Markdown + Mermaid

---

### [ ] P1-4: Rooms Store 流式状态管理

- **实际现状**（源码核实）：
  - 文件：`web/src/stores/rooms.ts`
  - 关键证据：当前无 `streamingMessages` 状态
  - 缺失：无 SSE 流式事件处理逻辑
- **影响**：前端无法管理流式消息的中间状态
- **目标**：
  1. 新增状态：`streamingMessages: Map<string, { agentId: string; content: string; thinking: string }>`
  2. SSE 事件处理：
     - `stream.delta`: 追加到 `streamingMessages[message_id].content`
     - `stream.end`: 将 `streamingMessages` 条目转为正式 `Message`，移除流式条目
- **验收标准**：`npx vue-tsc --noEmit` 通过；`stream.delta` 事件正确追加内容，`stream.end` 事件正确转为正式消息

---

## P2 — 完整性与体验

> P2 = 测试覆盖与降级策略，确保功能健壮。

### [ ] P2-1: 后端单元测试覆盖

- **实际现状**（源码核实）：
  - 文件：`internal/provider/claude.go`、`internal/agent/runtime.go`
  - 缺失：无 `QueryStream` 相关单元测试，无 `ChatStream` 降级逻辑测试
- **目标**：
  1. `claude.go` 单元测试：模拟 StreamEvent channel，验证 delta 回调
  2. `runtime.go` 单元测试：验证 ChatStream 降级逻辑（StreamingProvider 不存在时降级为同步）
- **验收标准**：`go test ./internal/provider/... ./internal/agent/...` 全部通过

---

### [ ] P2-2: 集成构建验证

- **实际现状**（源码核实）：
  - 缺失：无流式功能的端到端集成验证
- **目标**：
  1. `go build ./...` 编译通过
  2. `go test ./...` 全部通过
  3. `npx vue-tsc --noEmit` 前端类型检查通过
- **验收标准**：三条命令均在 CI 中绿色通过

---

## P3 — 长期生态与优化

> P3 = 当前不阻塞，但影响生产就绪度的优化项。

### [ ] P3-1: 群聊场景流式输出

- **实际现状**（源码核实）：
  - 群聊场景通过 `SpeakingCoordinator` 审核，第一版不做 delta 流式
  - 当前行为：收集完整内容后审核，审核通过后发布完整消息
- **目标**：
  1. 评估群聊场景是否可以"先流式展示给发起者，审核通过后再广播"
  2. 实现群聊流式输出（如可行）
- **验收标准**：群聊场景下流式输出可用且不影响审核流程

---

### [ ] P3-2: Ollama Provider 流式支持

- **实际现状**（源码核实）：
  - Ollama provider 暂不支持流式 -> 当前降级为 `QuerySync`
  - Ollama SDK 本身支持 streaming API
- **目标**：
  1. 为 Ollama provider 实现 `StreamingProvider` 接口
  2. 利用 Ollama streaming API 实现流式输出
- **验收标准**：`go test ./internal/provider/...` 中 Ollama QueryStream 测试通过

---

## 降级策略

1. Claude provider 使用 `Query()` channel API 实现流式
2. OpenAI provider 已有 `QueryStream()` (SSE)
3. Ollama provider 暂不支持流式 -> 降级为 `QuerySync`
4. 任何 provider 不实现 `StreamingProvider` -> 自动降级为同步

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 后端流式核心** | P0-1, P0-2, P0-3, P0-4 | `go build ./...` 通过，Scheduler 可发布 stream.delta 事件 |
| **M1: 前端流式渲染** | P1-1, P1-2, P1-3, P1-4 | 前端可实时渲染流式 Markdown + Mermaid |
| **M2: 测试与稳定性** | P2-1, P2-2 | `go test ./...` + `npx vue-tsc --noEmit` 全部通过 |
| **M3: 扩展优化** | P3-1, P3-2 | 群聊流式 + Ollama 流式可用 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/provider/provider.go` | StreamCallback / StreamingProvider 接口定义 | ⚠️ 需新增 StreamingProvider 接口 |
| `internal/provider/claude.go` | ClaudeProvider + QueryStream 实现 | ❌ 需实现 |
| `internal/agent/runtime.go` | ChatStream 方法 + 降级逻辑 | ❌ 需实现 |
| `internal/engine/eventbus.go` | EventStreamDelta / EventStreamEnd 事件定义 | ❌ 需新增 |
| `internal/engine/auto_chat_scheduler.go` | Scheduler 集成流式调用 | ⚠️ 需改造 |
| `internal/api/handlers/ws.go` | SSE 事件订阅 | ⚠️ 需添加新事件类型 |
| `web/src/main.ts` | markstream-vue 初始化 | ❌ 需新增 |
| `web/src/types/index.ts` | StreamDelta/StreamEnd 类型定义 | ❌ 需新增 |
| `web/src/stores/rooms.ts` | 流式状态管理 | ⚠️ 需扩展 |
| `web/src/components/MessageBubble.vue` | Markdown 渲染改造 | ⚠️ 需改造 |
| `web/src/components/StreamingBubble.vue` | 流式消息气泡组件 | ❌ 需新建 |
| `web/src/components/ChatPanel.vue` | StreamingBubble 集成 | ⚠️ 需改造 |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 (FIXED YYYY-MM-DD) |
| ⚠️ | 存在代码，但质量/完整性不达标 |
| ❌ | 完全未实现 / 纯 stub |
| ✅ | 完整实现，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
