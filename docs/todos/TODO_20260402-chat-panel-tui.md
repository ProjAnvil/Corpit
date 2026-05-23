# Corpit TODO — 2026-04-02 — Chat Panel TUI（聊天面板 TUI）

> **如何使用本模板**
> 1. 复制为 `docs/todos/TODO_YYMMDD_{topic}.md`，删除本提示块。
> 2. 填写"背景"和"实测基准"（如有），然后按优先级填写每条 TODO 条目。
> 3. **写之前先扫描源码**（见下方"源码核实清单"），确认条目状态不是凭印象填写。
> 4. 状态标记规则见末尾"状态约定"。

---

## Kanban 看板

> **维护规则**：每个 TODO 条目必须对应 kanban 中的一个卡片。条目状态变更时，卡片必须在对应列之间移动。
> 创建新 TODO 时填写初始状态；Agent 实现过程中每完成一个检查点都必须同步更新看板。

```mermaid
kanban
  todo[待办]
    task_p0_1[P0-1: Engine StartWithCorpID 方法]
    task_p0_2[P0-2: RoomRepo FindByName 查询]
  inprogress[进行中]
  verify[待验证]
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

Corpit 当前 TUI 是基于 Shell 的命令行交互（Phase 8），用户无法直观地看到 Agent 之间的群聊消息流。Phase 9 的目标是将交互模型升级为类 Slack/微信的全屏聊天面板，支持公司选择、群聊消息浏览、Agent 私聊（DM）和实时消息推送。

**核心触发因素**：Phase 8 Shell TUI 已完成基础 Agent 交互，但缺乏群聊场景下的可视化能力，无法满足多人协作模拟的核心价值。

**实测基准**（如适用）：

| 场景 | 当前 Shell TUI | 目标 Chat Panel TUI |
|------|---------------:|---------------------|
| 查看群聊消息 | 需手动查询 DB | 自动滚动显示 |
| 与 Agent 私聊 | 不支持 | DM 房间 1:1 |
| 公司切换 | 不支持 | 启动时选择菜单 |
| 实时消息 | 无 | EventBus 推送 |

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/ cmd/ -name "*.go" | xargs grep -l "StartWithCorpID\|FindOrCreateDM\|ChatPanel" | head -20

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/engine/engine.go internal/engine/chatroom.go internal/cli/tui*.go

# 3. 确认 stub 标记
grep -rn "stub\|TODO\|FIXME\|panic.*not implemented\|Phase [0-9]" internal/cli/tui*.go internal/engine/engine.go internal/engine/chatroom.go | head -20

# 4. 确认测试覆盖
find internal/ -name "*_test.go" | xargs grep -l "StartWithCorpID\|FindOrCreateDM\|ChatPanel" 2>/dev/null
grep -rn "func Test" internal/engine/chatroom_test.go internal/storage/repository/room_repo_test.go 2>/dev/null | wc -l
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时错误、panic，或阻塞核心产出（如 Engine 无法按指定公司启动、房间查询失败）。

### [ ] P0-1: Engine StartWithCorpID 方法

- **实际现状**（源码核实）：
  - 文件：`internal/engine/engine.go`
  - 当前 `Start()` 方法默认取第一个公司启动，不支持指定 corpID
  - 不存在 `StartWithCorpID` 方法
- **影响**：公司选择流程无法实现——用户即使有多个公司也无法选择目标公司进入聊天面板
- **目标**：
  1. 新增 `StartWithCorpID(ctx context.Context, corpID string) error` 方法
  2. 重构现有 `Start()` 使其委托给 `StartWithCorpID`（传入默认/第一个公司 ID）
  3. 确保 Engine 初始化流程（DB、Agent 加载、EventBus）均正确绑定指定 corpID
- **验收标准**：
  - `StartWithCorpID(ctx, "nonexistent")` 返回明确错误
  - `StartWithCorpID(ctx, validID)` 成功初始化 Engine 且 `Engine.CorpID` == 传入值
  - 原有 `Start()` 行为不变（向后兼容）
- **涉及改动**：

  ```go
  func (e *Engine) StartWithCorpID(ctx context.Context, corpID string) error {
      // 通过指定 corpID 启动引擎，而非默认取第一个
  }
  ```

  | 文件 | 改动 |
  |------|------|
  | `internal/engine/engine.go` | 新增 `StartWithCorpID` 方法，重构 `Start` 使其委托 |

---

### [ ] P0-2: RoomRepo FindByName 查询

- **实际现状**（源码核实）：
  - 文件：`internal/storage/repository/room_repo.go`
  - 当前无按房间名查询的方法，仅有按 ID 查询
  - DM 房间需要通过命名约定 `dm:{agentName}` 查找
- **影响**：DM 房间无法查找已有记录，每次都会重复创建，破坏幂等性
- **目标**：
  1. 新增 `FindByName(ctx context.Context, corpID string, name string) (*ChatRoom, error)` 查询方法
  2. 支持按 corpID + name 唯一索引查询
- **验收标准**：
  - `FindByName(ctx, corpID, "dm:alice")` 返回正确房间
  - `FindByName(ctx, corpID, "nonexistent")` 返回 `nil, nil`（不报错）
  - 单元测试覆盖正常查询和空结果场景
- **涉及改动**：

  | 文件 | 改动 |
  |------|------|
  | `internal/storage/repository/room_repo.go` | 新增 `FindByName(ctx, corpID, name)` 查询 |

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致核心价值主张无法兑现——聊天面板 TUI 本体和 DM 支持。

### [ ] P1-1: 聊天面板 TUI 核心实现

- **实际现状**（源码核实）：
  - 不存在 `internal/cli/tui_chat_panel.go` 文件
  - 当前 TUI 为 Shell 模式（`tui_shell.go`），无聊天面板
- **影响**：用户无法以可视化方式查看群聊消息流，核心交互体验缺失
- **目标**：
  1. 实现 `ChatPanelModel` 结构体（侧边栏 + 消息区 + 输入框三栏布局）
  2. 实现 Bubbletea `Init/Update/View` 三方法
  3. 侧边栏展示群聊房间列表和 DM 列表
  4. 消息区使用 viewport 支持滚动浏览历史消息
  5. 输入框支持普通消息发送和 `/` 前缀 Shell 命令
  6. Tab 切换焦点（侧边栏/输入框）
  7. EventBus 订阅实现实时消息推送（channel + tea.Cmd 模式）

- **布局设计**：

  ```
  ┌───────────────────── CORPIT — My Corp ─────────────────────────┐
  │┌──────────────────┐┌─────────────────────────────────────────────┐│
  ││  Rooms           ││  #dev-planning                    2 members ││
  ││  > #general      ││─────────────────────────────────────────────││
  ││    #dev-planning  ││                                             ││
  ││    #design        ││  [10:00] Alice Chen:                        ││
  ││                   ││  We need to plan the architecture first.    ││
  ││  Direct Msgs     ││                                             ││
  ││    Alice Chen     ││  [10:02] Bob Wu:                            ││
  ││    Bob Wu         ││  I'll draft the API spec.                   ││
  ││    Charlie Li     ││                                             ││
  ││    Diana Zhang    ││  [10:03] Diana Zhang:                      ││
  ││                   ││  I'll work on the UI mockups.              ││
  │└──────────────────┘│                                             ││
  │                    │> Type a message... (/help for commands)     ││
  │                    └─────────────────────────────────────────────┘│
  │ Tab: 切换面板  Up/Down: 导航  Enter: 选择/发送  ?: 帮助  Ctrl+C: 退出│
  └──────────────────────────────────────────────────────────────────┘
  ```

- **Model 设计**：

  ```go
  type ChatPanelModel struct {
      engine   *engine.Engine
      shell    *Shell      // 复用 Shell 的命令执行能力
      renderer *Renderer

      // 布局状态
      width, height int
      ready         bool
      focus         chatFocus   // sidebar / input

      // 侧边栏
      conversations []conversation  // 群聊 + 私聊列表
      sidebarCursor int

      // 消息区
      currentConv *conversation       // 当前选中对话
      messages    []*repository.Message
      chatVP      viewport.Model      // 消息滚动区域

      // 输入区
      textInput textinput.Model

      // 实时更新
      msgChan chan *repository.Message
      sub     *engine.Subscription
  }

  type chatFocus int
  const (
      focusSidebar chatFocus = iota
      focusInput
  )

  type conversation struct {
      ID      string             // 显示用 ID
      Name    string             // 显示名
      Type    conversationType   // room / dm
      AgentID string             // DM 时为 agent ID
      RoomID  string             // 关联的 chatroom ID（DM 可能为空，选中时创建）
      Unread  int                // 未读消息数（future）
  }
  ```

- **交互逻辑**：

  | 操作 | 焦点在侧边栏 | 焦点在输入框 |
  |------|-------------|-------------|
  | `Tab` | 切换到输入框 | 切换到侧边栏 |
  | `Up/Down` | 导航对话列表 | 历史命令（future） |
  | `Enter` | 选中对话，加载消息 | 发送消息/执行命令 |
  | `Ctrl+C` | 退出 | 退出 |
  | `/help` | — | 显示命令帮助 |

- **实时更新设计**：

  ```go
  type newMessageMsg struct {
      msg *repository.Message
  }

  // 订阅 EventBus，推入 channel
  sub := engine.EventBus.Subscribe(EventRoomMessage, func(evt Event) {
      msg := evt.Data.(*repository.Message)
      select {
      case msgChan <- msg:
      default: // 防止阻塞
      }
  })

  // tea.Cmd 从 channel 读取
  func waitForMessage(ch chan *repository.Message) tea.Cmd {
      return func() tea.Msg {
          return newMessageMsg{msg: <-ch}
      }
  }
  ```

- **验收标准**：
  - `corpit run` 启动后显示聊天面板（非 Shell）
  - 侧边栏列出所有群聊房间和 Agent DM 列表
  - 选中房间后消息区正确加载历史消息
  - 输入框发送消息后群聊中可见
  - `/` 前缀输入作为 Shell 命令执行
  - Tab 正确切换焦点
  - Ctrl+C 正常退出

- **涉及改动**：

  | 文件 | 改动 |
  |------|------|
  | `internal/cli/tui_chat_panel.go` | 新建，聊天面板 TUI Model 全部实现 |

---

### [ ] P1-2: DM 房间支持（FindOrCreateDM）

- **实际现状**（源码核实）：
  - 文件：`internal/engine/chatroom.go`
  - 不存在 `FindOrCreateDM` 方法
  - DM 房间无法按命名约定查找或创建
- **影响**：用户无法与单个 Agent 进行 1:1 私聊
- **目标**：
  1. DM 房间使用命名约定：房间名 `dm:{agentName}`，用途 `Direct message with {agentName}`，创建者 `human`
  2. 新增 `FindOrCreateDM(ctx, agentID, agentName)` 方法：先查后建，保证幂等
- **验收标准**：
  - 首次调用 `FindOrCreateDM(ctx, "agent-1", "Alice")` 创建 DM 房间
  - 重复调用返回同一房间（幂等）
  - 房间名格式为 `dm:Alice`
  - 单元测试覆盖正常创建和幂等场景

- **涉及改动**：

  ```go
  // FindOrCreateDM finds an existing DM room or creates one for the given agent.
  func (m *ChatRoomManager) FindOrCreateDM(ctx context.Context, agentID, agentName string) (*repository.ChatRoom, error)
  ```

  | 文件 | 改动 |
  |------|------|
  | `internal/engine/chatroom.go` | 新增 `FindOrCreateDM` 方法 |

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板——公司选择流程、命令集成、单元测试补齐。

### [ ] P2-1: 公司选择流程 + 聊天面板集成

- **实际现状**（源码核实）：
  - 文件：`cmd/corpit/commands.go`
  - 当前 `runCmd` 直接启动 Shell TUI，无公司选择逻辑
- **目标**：
  1. `runCmd` 启动后查询所有公司
  2. 0 个公司 → 提示 "请先运行 corpit init"
  3. 1 个公司 → 自动选择，直接进入
  4. N 个公司 → 显示选择菜单（使用 MenuModel）
  5. 用指定公司调用 `Engine.StartWithCorpID(ctx, corpID)`
  6. 启动聊天面板 TUI 替换原 Shell TUI

- **流程图**：

  ```
  corpit run
      |
  打开数据库，查询所有公司
      |
  +-- 0 个公司 → 提示 "请先运行 corpit init"
  +-- 1 个公司 → 自动选择，直接进入
  +-- N 个公司 → 显示选择菜单（使用 MenuModel）
      |
  用指定公司启动 Engine → Engine.StartWithCorpID(ctx, corpID)
      |
  打开聊天面板 TUI
  ```

- **验收标准**：
  - 单公司环境无选择菜单直接进入
  - 多公司环境显示菜单可正确选择
  - 零公司环境给出正确提示
  - 选择公司后聊天面板正常启动
- **涉及改动**：

  | 文件 | 改动 |
  |------|------|
  | `cmd/corpit/commands.go` | `runCmd` 增加公司选择逻辑，替换 Shell TUI 为聊天面板 |

---

### [ ] P2-2: 单元测试补齐

- **实际现状**（源码核实）：
  - 不存在聊天面板相关测试文件
- **目标**：
  1. `FindOrCreateDM` 正常/幂等测试
  2. `FindByName` 查询测试
  3. 聊天面板 Model 基础测试（初始化、焦点切换）
- **验收标准**：
  - `go test ./internal/engine/...` 全部通过
  - `go test ./internal/storage/repository/...` 全部通过
  - `go test ./internal/cli/...` 全部通过
- **涉及文件**：

  | 测试文件 | 覆盖 |
  |----------|------|
  | `internal/engine/chatroom_test.go` | `FindOrCreateDM` 正常/幂等 |
  | `internal/storage/repository/room_message_repo_test.go` | `FindByName` 查询 |
  | `internal/cli/tui_test.go` | 聊天面板 Model 基础测试 |

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（文档、编译验证等）。

### [ ] P3-1: 设计文档更新

- **实际现状**（源码核实）：
  - `docs/DESIGN.md` 无聊天面板 TUI 描述
- **目标**：
  1. 在 `docs/DESIGN.md` 新增聊天面板 TUI 架构描述
  2. 包含布局图、交互逻辑、实时消息机制说明
- **验收标准**：文档与实际实现一致
- **涉及改动**：

  | 文件 | 改动 |
  |------|------|
  | `docs/DESIGN.md` | 新增聊天面板 TUI 描述 |

---

### [ ] P3-2: 编译 + 全量测试通过

- **实际现状**（源码核实）：未验证
- **目标**：
  1. `go build ./...` 编译通过
  2. `go test ./...` 全量测试通过
- **验收标准**：零编译错误、零测试失败

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 基础设施** | P0-1, P0-2 | Engine 支持指定公司启动，房间可按名查询 |
| **M1: 核心面板** | P1-1, P1-2 | 聊天面板 TUI 可用，DM 房间支持 |
| **M2: 集成完善** | P2-1, P2-2 | 公司选择流程 + 单元测试覆盖 |
| **M3: 文档收尾** | P3-1, P3-2 | 设计文档更新 + 全量编译测试通过 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/cli/tui_chat_panel.go` | 聊天面板 TUI Model | ❌ 不存在，待新建 |
| `internal/engine/engine.go` | Engine 核心，新增 StartWithCorpID | ⚠️ 需新增方法 |
| `internal/engine/chatroom.go` | ChatRoomManager，新增 FindOrCreateDM | ⚠️ 需新增方法 |
| `internal/storage/repository/room_repo.go` | 房间仓库，新增 FindByName | ⚠️ 需新增方法 |
| `cmd/corpit/commands.go` | CLI 命令入口，公司选择 + 聊天面板集成 | ⚠️ 需修改 |
| `internal/cli/tui_shell.go` | 现有 Shell TUI（参考复用） | ✅ 已有 |
| `docs/DESIGN.md` | 设计文档 | ⚠️ 需更新 |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 FIXED (YYYY-MM-DD) |
| ⚠️ | 存在代码，但质量/完整性不达标 |
| ❌ | 完全未实现 / 纯 stub |
| ✅ | 完整实现，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- stub 标记（`// Phase X stub`、`TODO`、`FIXME`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出），不写"功能正常"
