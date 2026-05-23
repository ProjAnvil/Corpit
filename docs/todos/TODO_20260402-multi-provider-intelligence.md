# Corpit TODO — 2026-04-02 — Multi Provider Intelligence（多 Provider 智能层）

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
    task_p1_1[P1-1: Provider 配置热加载]
    task_p1_3[P1-3: 混合 Agent 集成测试]
    task_p2_8[P2-8: 记忆容量策略]
    task_p2_10[P2-10: 产出物存储到 Workspace]
    task_p2_14[P2-14: Shell 多公司切换]
    task_p3_1[P3-1: 向量检索集成]
  inprogress[进行中]
  verify[待验证]
  blocked[阻塞]
  done[已完成]
    task_p0_0[P0-0: Provider 统一接口设计]
    task_p0_1[P0-1: OpenAI Provider 核心实现]
    task_p0_2[P0-2: OpenAI Tool Calling 适配]
    task_p0_3[P0-3: OpenAI Streaming SSE]
    task_p1_2[P1-2: Provider 健康检查与熔断]
    task_p1_4[P1-4: Ollama Provider 实现]
    task_p1_5[P1-5: Ollama Tool Calling 适配]
    task_p2_2[P2-2: 负载均衡调度]
    task_p2_3[P2-3: 发言活跃度调整]
    task_p2_4[P2-4: 插拔式调度策略]
    task_p2_5[P2-5: 记忆重要度衰减]
    task_p2_6[P2-6: 记忆自动总结]
    task_p2_7[P2-7: 跨 Agent 记忆共享]
    task_p2_9[P2-9: Agent Review 流程]
    task_p2_11[P2-11: 产出物聚合]
    task_p2_12[P2-12: Corp 配置导入导出]
    task_p2_13[P2-13: Corp 模板预设]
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

Corpit 是一个 Go 语言实现的 AI Agent 企业协作平台，核心价值是让不同 Provider（Claude、OpenAI、Ollama 等）驱动的 Agent 在同一虚拟公司中协作完成真实任务。Phase 4 已完成 REST API + WebSocket 通信层，Phase 5 聚焦于**多 Provider 接入、智能调度、记忆增强和产出物管理**，使系统从"单 Provider 可用"进化为"多 Provider 智能协作"。

**前置依赖**：Phase 4 完成（REST API + WebSocket）。
**Phase 5 核心验收**：同一公司中 Claude Agent 和 OpenAI Agent 可在同一聊天室中协作。

**里程碑节奏**：

```
Week 1:   OpenAI / Ollama Provider 实现
Week 2:   智能调度 + 记忆增强
Week 3:   产出物版本管理 + Agent Review
Week 4:   多公司支持 + 配置导入导出
```

---

## 源码核实清单（填条目前必做）

在写"现状"之前，用以下命令确认实际状态，**不凭印象**：

```bash
# 1. 确认目标目录/文件是否存在
find internal/provider -name "*.go" | xargs grep -l "<关键词>"

# 2. 确认代码量（是真实实现还是 stub）
wc -l internal/provider/*.go internal/agent/*.go

# 3. 确认 stub 标记
grep -rn "TODO\|FIXME\|STUB\|panic(\"not implemented\")\|// Phase [0-9]" internal/provider/*.go internal/agent/*.go | head -20

# 4. 确认测试覆盖
find . -name "*_test.go" -path "*/provider/*" -o -name "*_test.go" -path "*/agent/*" | xargs grep -c "func Test" | grep -v ":0$"

# 5. 确认数据库表结构（provider_configs 等）
grep -rn "provider_config\|CREATE TABLE" internal/db/*.go | head -20
```

---

## P0 — 正确性阻塞 / Release 阻塞

> P0 = 当前存在运行时错误、panic、核心功能缺失，或阻塞核心产出（如多 Provider 协作无法运行）。

### [x] P0-0: Provider 统一接口设计

- **实际现状**（源码核实）：
  - 文件：`internal/provider/provider.go`（Phase 1 已建好 Provider 接口）
  - 关键接口：`Provider` interface 定义了 `QuerySync`、`QueryStream`、`SupportsTools` 等方法
  - 已有 ClaudeProvider 作为参考实现
- **影响**：没有统一接口，所有多 Provider 工作无法开展
- **目标**：
  1. 确认 `Provider` interface 涵盖 OpenAI / Ollama 所需的全部能力（Tool Calling、Streaming）
  2. 确认 `ProviderMessage` 结构可表达不同 Provider 的消息格式
- **验收标准**：`go build ./internal/provider/...` 编译通过，`Provider` 接口至少包含 `QuerySync`、`QueryStream`、`SupportsTools`、`Close` 方法

### [x] P0-1: OpenAI Provider 核心实现

- **实际现状**（源码核实）：
  - 目标文件：`internal/provider/openai.go`（待创建/待完善）
  - ClaudeProvider 已作为参考实现存在
- **影响**：无法接入 OpenAI，多 Provider 核心价值无法兑现
- **目标**：
  1. 实现 `OpenAIProvider` struct，满足 `Provider` interface
  2. 接入 OpenAI Chat Completion API（`POST /v1/chat/completions`）
  3. 支持自定义 base URL（兼容 Azure OpenAI 等）
  4. API Key 从 `provider_configs` 表读取
- **验收标准**：`go test ./internal/provider/ -run TestOpenAI` 通过；使用 Mock HTTP Server 验证请求格式正确

### [x] P0-2: OpenAI Tool Calling 适配

- **实际现状**（源码核实）：
  - 目标文件：`internal/provider/openai.go` 或 `internal/provider/openai_tools.go`（待创建）
  - 通用 `ToolDefinition` 结构已在 Phase 1 定义
- **影响**：OpenAI Agent 无法使用 MCP 工具，无法参与复杂任务协作
- **目标**：
  1. 将通用 `ToolDefinition` 映射为 OpenAI Function Calling 格式
  2. 解析 OpenAI 响应中的 `tool_calls` 字段
  3. 处理 parallel tool calls（OpenAI 可在一次响应中调用多个工具）
- **验收标准**：Mock 测试验证 ToolDefinition → OpenAI Function 格式转换正确；`tool_calls` 响应解析正确

### [x] P0-3: OpenAI Streaming SSE

- **实际现状**（源码核实）：
  - 目标文件：`internal/provider/openai_streaming.go`（待创建）
  - `ProviderMessage` channel 已在 `Provider` interface 中定义
- **影响**：OpenAI Agent 无法流式输出，用户体验差
- **目标**：
  1. 解析 OpenAI SSE 流式响应（`text/event-stream`）
  2. 将 SSE 事件转换为 `ProviderMessage` 并推送到 channel
  3. 处理流式中的 `tool_calls` delta
- **验收标准**：`go test ./internal/provider/ -run TestOpenAIStreaming` 通过；SSE 解析单元测试覆盖 `data: [DONE]`、content delta、tool_calls delta 场景

---

## P1 — 核心差异化卖点缺口

> P1 = 功能不完整导致"多 Provider 智能协作"核心价值无法兑现。

### [~] P1-1: Provider 配置热加载

- **实际现状**（源码核实）：
  - `provider_configs` 表已在 Phase 1 建好
  - 当前修改配置需重启服务
  - 目标文件：`internal/provider/registry.go`（待创建或增强）
- **影响**：生产环境中添加/修改 Provider 需要重启，运维体验差
- **目标**：
  1. ProviderRegistry 监听 `provider_configs` 表变更事件
  2. 变更后重新创建对应 Provider 实例，无需重启
  3. 旧 Provider 实例优雅关闭（处理中的请求完成后再销毁）
- **验收标准**：修改数据库中 Provider 配置 → 30s 内新请求使用新配置 → 无重启

### [x] P1-2: Provider 健康检查与熔断

- **实际现状**（源码核实）：
  - 目标文件：`internal/provider/health.go`（待创建）
  - 当前无任何健康检查机制
- **影响**：Provider 宕机后请求持续失败，Agent 无响应，聊天室卡死
- **目标**：
  1. 定期（每 60s）检测各 Provider 可用性（轻量级 ping 请求）
  2. 不可用时熔断：标记为 unavailable，新请求路由到其他 Provider
  3. 自动恢复：Provider 恢复后自动摘除熔断标记
- **验收标准**：Mock Provider 返回连续 3 次 500 → 触发熔断 → 恢复后自动解除

### [~] P1-3: 混合 Agent 集成测试

- **实际现状**（源码核实）：
  - 目标文件：`internal/integration/multi_provider_test.go`（待创建）
  - 当前只有单 Provider 集成测试
- **影响**：多 Provider 协作的端到端正确性无法验证
- **目标**：
  1. Claude Agent + OpenAI Agent 在同一聊天室对话
  2. 验证消息格式统一，调度器无需关心底层 Provider
  3. 验证 Tool Calling 在混合场景下正常工作
- **验收标准**：集成测试通过，两个不同 Provider 的 Agent 成功交换 3+ 轮消息并各自正确使用工具

### [x] P1-4: Ollama Provider 实现

- **实际现状**（源码核实）：
  - 目标文件：`internal/provider/ollama.go`（待创建）
  - Ollama API（`POST /api/chat`）与 OpenAI 格式不同
- **影响**：无法接入本地模型，企业私有部署场景缺失
- **目标**：
  1. 实现 `OllamaProvider` struct，满足 `Provider` interface
  2. 接入 Ollama Chat API（`POST /api/chat`）
  3. 支持 streaming 模式
  4. 默认 base URL: `http://localhost:11434`
- **验收标准**：`go test ./internal/provider/ -run TestOllama` 通过；Mock HTTP Server 测试请求格式正确

### [x] P1-5: Ollama Tool Calling 适配

- **实际现状**（源码核实）：
  - 目标文件：`internal/provider/ollama.go`（待创建）
  - Ollama 部分模型支持 `tool_call`，需条件适配
- **影响**：Ollama Agent 无法使用工具，功能受限
- **目标**：
  1. 检测模型是否支持 tool calling（通过 `/api/show` 查询模型能力）
  2. 支持的模型：正常映射 ToolDefinition
  3. 不支持的模型：降级为 prompt injection 方式（参考 D1 设计决策）
- **验收标准**：对支持 tool_call 的模型（如 llama3.1）正常映射；对不支持的模型降级为 prompt injection 并正确解析

---

## P2 — 完整性与体验

> P2 = 功能存在但有明显短板（精度不足、无 CI 验证、关键 stub 未填），影响日常开发体验。

### [ ] P2-1: 技能匹配调度

- **实际现状**（源码核实）：
  - 目标文件：`internal/scheduler/skill_matcher.go`（待创建）
  - 当前调度逻辑为 round-robin 或手动指定
- **目标**：
  1. 根据任务关键词/标签匹配 Agent 技能（`Agent.Skills` 字段）
  2. 自动推荐最合适的 Agent 分配任务
  3. 支持权重评分：技能匹配度 + 当前负载 + 历史表现
- **验收标准**：给定任务描述 "写一份技术文档"，优先分配给拥有 `technical-writing` 技能的 Agent

### [x] P2-2: 负载均衡调度

- **实际现状**（源码核实）：
  - 目标文件：`internal/scheduler/load_balancer.go`（待创建）
  - 当前无负载感知
- **目标**：
  1. 检测 Agent 当前任务量（正在进行中的 conversation 数）
  2. 避免过载：任务量超过阈值时降低分配权重
  3. 支持 min-load-first 策略
- **验收标准**：Agent A 有 5 个进行中任务，Agent B 有 0 个 → 新任务优先分配给 B

### [x] P2-3: 发言活跃度调整

- **实际现状**（源码核实）：
  - 目标文件：`internal/scheduler/weight_adjuster.go`（待创建）
  - 当前无活跃度感知
- **目标**：
  1. 跟踪 Agent 在聊天室中的最后发言时间
  2. 长时间沉默的 Agent 提高发言权重
  3. 避免某个 Agent 垄断对话
- **验收标准**：沉默超过 N 轮的 Agent 在下一轮调度中权重提升

### [x] P2-4: 插拔式调度策略

- **实际现状**（源码核实）：
  - 目标文件：`internal/scheduler/strategy.go`（待创建）
  - 当前调度逻辑硬编码
- **目标**：
  1. 定义 `ScheduleStrategy` interface
  2. 注册机制：支持自定义策略（skill-based / load-based / round-robin / custom）
  3. 通过配置切换策略
- **验收标准**：实现 2 种策略并通过注册机制切换，`go test ./internal/scheduler/` 通过

### [x] P2-5: 记忆重要度衰减

- **实际现状**（源码核实）：
  - 目标文件：`internal/memory/decay.go`（待创建）
  - `memories` 表已有 `importance` 字段（Phase 1）
- **目标**：
  1. 长期未访问的记忆 `importance` 自动衰减
  2. 衰减公式：`new_importance = importance * decay_factor ^ days_since_access`
  3. 定期执行（每日 cron 或 Agent 空闲时触发）
- **验收标准**：创建 importance=0.9 的记忆 → 模拟 30 天未访问 → importance 降至 0.9 * 0.95^30 ≈ 0.20

### [x] P2-6: 记忆自动总结

- **实际现状**（源码核实）：
  - 目标文件：`internal/memory/summarizer.go`（待创建）
  - `reflect` tool 已在 Phase 3 实现基础版
- **目标**：
  1. 累积一定数量（如 50 条）记忆后，LLM 自动总结压缩
  2. 增强 `reflect` tool：增加 `--summarize` 参数
  3. 保留高重要性原始记忆，仅压缩低重要性记忆
- **验收标准**：50 条记忆触发自动总结 → 生成 1 条摘要 + 保留 importance > 0.8 的原始记忆

### [x] P2-7: 跨 Agent 记忆共享

- **实际现状**（源码核实）：
  - 目标文件：`internal/memory/sharing.go`（待创建）
  - 记忆当前按 Agent 隔离（`agent_id` 字段）
- **目标**：
  1. 部门级/公司级记忆的写入权限放开给 VP+ 级别 Agent
  2. 定义共享范围：`private` / `department` / `company`
  3. Agent 查询记忆时自动包含可见的共享记忆
- **验收标准**：VP Agent 写入部门级记忆 → 同部门 Agent 可查询到 → 其他部门 Agent 查询不到

### [ ] P2-8: 记忆容量策略

- **实际现状**（源码核实）：
  - 目标文件：`internal/memory/eviction.go`（待创建）
  - 当前无容量限制
- **目标**：
  1. Agent 记忆超限后自动清理低重要度/过期条目
  2. 可配置容量上限（默认 1000 条/Agent）
  3. 清理策略：importance * recency 加权评分，最低分优先清理
- **验收标准**：Agent 达到 1000 条上限 → 写入新记忆 → 最不重要的记忆被自动清理

### [x] P2-9: Agent Review 流程

- **实际现状**（源码核实）：
  - 目标文件：`internal/artifact/review.go`（待创建）
  - `artifacts` 表已有基础字段（Phase 1）
- **目标**：
  1. Agent A 提交产出物 → 标记为 `pending_review`
  2. Agent B 被分配为 Reviewer → 审阅 → 反馈/批准
  3. Review 状态机：`draft` → `pending_review` → `changes_requested` / `approved`
- **验收标准**：完整 Review 流程端到端测试通过（提交 → 分配 → 审阅 → 批准）

### [ ] P2-10: 产出物存储到 Workspace

- **实际现状**（源码核实）：
  - 目标文件：`internal/artifact/filesync.go`（待创建）
  - Agent workspace 目录结构已在 Phase 1 定义（`output/` 目录）
- **目标**：
  1. Artifact 内容写入 Agent 的 `output/` 目录
  2. 支持文件格式检测（Markdown / Code / JSON）
  3. 文件变更时同步更新 Artifact 记录
- **验收标准**：创建 Artifact → `output/` 目录下出现对应文件 → 内容一致

### [x] P2-11: 产出物聚合

- **实际现状**（源码核实）：
  - 目标文件：`internal/artifact/aggregator.go`（待创建）
  - 当前产出物分散在各 Agent 下
- **目标**：
  1. 按任务聚合所有产出物，生成目录
  2. 支持按 Agent / 按时间 / 按类型筛选
  3. 生成聚合报告（Markdown 格式）
- **验收标准**：3 个 Agent 各产出 2 份产出物 → 按任务聚合为 1 份目录报告

### [x] P2-12: Corp 配置导入导出

- **实际现状**（源码核实）：
  - 目标文件：`internal/corp/import_export.go`（待创建）
  - 当前无导入导出功能
- **目标**：
  1. 导出：Corp 配置（部门、角色、Agent 定义）序列化为 YAML
  2. 导入：YAML → 解析 → 创建 Corp 实例
  3. 支持 `--dry-run` 模式预览导入结果
- **验收标准**：导出 Corp A → 导入为新 Corp B → 结构一致

### [x] P2-13: Corp 模板预设

- **实际现状**（源码核实）：
  - 目标文件：`internal/corp/templates/`（待创建）
  - 当前创建 Corp 需手动配置所有字段
- **目标**：
  1. 预设公司模板：创业公司 / 咨询公司 / 开发团队
  2. 每个模板包含预定义的部门、角色、Agent 配置
  3. 支持 `corp create --template=startup` 快速创建
- **验收标准**：`corp create --template=startup` → 自动创建 CEO/CTO/VP Engineering 等角色和对应 Agent

### [ ] P2-14: Shell 多公司切换

- **实际现状**（源码核实）：
  - 目标文件：`cmd/corpit/shell.go`（待修改）
  - 当前 Shell 绑定单个 Corp
- **目标**：
  1. 实现 `switch <corp>` 命令切换当前操作的公司
  2. 切换时刷新上下文：当前 Corp、部门列表、Agent 列表
  3. Shell 提示符显示当前 Corp 名称
- **验收标准**：`switch corp-b` → 提示符变更 → `agents list` 显示 corp-b 的 Agent

---

## P3 — 长期生态与优化

> P3 = 对当前开发不阻塞，但影响生产就绪度（向量检索、性能优化等）。

### [ ] P3-1: 向量检索集成

- **实际现状**（源码核实）：
  - 目标文件：`internal/memory/vector.go`（待创建）
  - 当前记忆检索使用 FTS5 全文搜索
  - 设计决策 D3：Phase 5 初期继续使用 FTS5，不作为硬性要求
- **影响**：语义相近但用词不同的记忆无法被检索到
- **目标**：
  1. 集成 sqlite-vec 或外部向量库（如 Qdrant）
  2. 记忆写入时自动生成 embedding
  3. 混合检索：FTS5 关键词匹配 + 向量语义相似度
  4. 记忆量超过阈值后提示用户开启向量检索
- **验收标准**：查询"技术方案"能检索到包含"架构设计"的记忆（语义匹配但关键词不同）

### [ ] P3-2: Artifact 版本管理

- **实际现状**（源码核实）：
  - 目标文件：`internal/artifact/versioning.go`（待创建）
  - `artifacts` 表当前无版本字段
- **目标**：
  1. 同一产出物支持多版本（`version` 字段）
  2. 支持版本间 diff 对比
  3. 支持回滚到历史版本
- **验收标准**：创建 Artifact v1 → 更新为 v2 → diff 显示变更 → 回滚到 v1 成功

### [ ] P3-3: Shell 扩展命令

- **实际现状**（源码核实）：
  - 目标文件：`cmd/corpit/shell.go`（待修改）
  - 当前 Shell 命令集为基础命令
- **目标**：

  | 命令 | 说明 | 优先级 |
  |------|------|--------|
  | `artifacts [--task X]` | 查看工作产出物 | P1 |
  | `export [--format]` | 导出数据（JSON/CSV） | P1 |
  | `config show` | 查看运行时配置 | P1 |
  | `config set <k> <v>` | 修改运行时配置 | P2 |
  | `switch <corp>` | 切换公司 | P2 |

- **验收标准**：所有命令在 Shell 中可执行，`--help` 输出正确的使用说明

---

## 关键设计决策

### D1: Provider 能力差异处理

不同 Provider 能力不同（如 Ollama 部分模型不支持 Tool Calling）。系统需优雅降级：

```go
func (r *AgentRuntime) executeWithFallback(ctx context.Context, prompt string) ([]ProviderMessage, error) {
    if r.Provider.SupportsTools() {
        return r.Provider.QuerySync(ctx, prompt, r.optsWithTools)
    }
    // 降级: 将工具描述注入 prompt，让模型输出 JSON 格式的工具调用
    enhancedPrompt := injectToolDescriptions(prompt, r.tools)
    msgs, err := r.Provider.QuerySync(ctx, enhancedPrompt, r.optsNoTools)
    return parseToolCallsFromText(msgs)
}
```

### D2: 混合 Provider 聊天室

同一聊天室中的 Agent 可以使用不同 Provider。消息格式统一为 `ProviderMessage`，调度器无需关心底层 Provider。

```
ChatRoom: todo-planning
├── Alice (Claude) → 通过 ClaudeProvider 思考
├── Bob (OpenAI)   → 通过 OpenAIProvider 思考
└── Eve (Ollama)   → 通过 OllamaProvider 思考
```

### D3: 向量检索渐进式引入

Phase 5 初期继续使用 FTS5，在记忆量超过阈值后提示用户开启向量检索。不作为 Phase 5 硬性要求。

---

## 测试策略

| 场景 | 方法 |
|------|------|
| OpenAI Provider | Mock HTTP Server + 单元测试 |
| Ollama Provider | Mock HTTP Server + 单元测试 |
| 混合 Provider 对话 | 集成测试（至少 2 种 Provider） |
| 记忆衰减 | 时间模拟 + 单元测试 |
| 产出物版本 | 单元测试（创建 → 更新 → diff） |
| 多公司隔离 | 创建 2 个 Corp → 验证数据不交叉 |

---

## 里程碑映射

| 里程碑 | 需解决的 TODO | 验收标准 |
|--------|--------------|---------|
| **M0: 多 Provider 可用** | P0-0, P0-1, P0-2, P0-3 | OpenAI Provider 编译通过 + 单元测试全绿 |
| **M1: 多 Provider 协作** | P1-1, P1-2, P1-3, P1-4, P1-5 | Claude + OpenAI Agent 在同一聊天室协作 |
| **M2: 智能调度 + 记忆** | P2-1 ~ P2-8 | 技能匹配 + 负载均衡 + 记忆衰减/总结 |
| **M3: 产出物 + 多公司** | P2-9 ~ P2-14, P3-2, P3-3 | Review 流程 + 多公司切换 + Shell 命令 |

---

## 附：关键文件索引

| 文件 | 说明 | 状态 |
|------|------|------|
| `internal/provider/provider.go` | Provider 统一接口定义 | ✅ 完整（Phase 1） |
| `internal/provider/claude.go` | Claude Provider 实现（参考） | ✅ 完整 |
| `internal/provider/openai.go` | OpenAI Provider 实现 | ⚠️ 待创建 |
| `internal/provider/ollama.go` | Ollama Provider 实现 | ❌ 待创建 |
| `internal/provider/registry.go` | Provider 注册表 + 热加载 | ⚠️ 待增强 |
| `internal/provider/health.go` | 健康检查与熔断 | ❌ 待创建 |
| `internal/scheduler/*.go` | 调度策略模块 | ❌ 待创建 |
| `internal/memory/decay.go` | 记忆衰减 | ❌ 待创建 |
| `internal/memory/summarizer.go` | 记忆总结 | ❌ 待创建 |
| `internal/memory/sharing.go` | 跨 Agent 记忆共享 | ❌ 待创建 |
| `internal/memory/eviction.go` | 记忆容量策略 | ❌ 待创建 |
| `internal/memory/vector.go` | 向量检索 | ❌ 待创建 |
| `internal/artifact/review.go` | Agent Review 流程 | ❌ 待创建 |
| `internal/artifact/versioning.go` | Artifact 版本管理 | ❌ 待创建 |
| `internal/artifact/filesync.go` | 产出物文件同步 | ❌ 待创建 |
| `internal/artifact/aggregator.go` | 产出物聚合 | ❌ 待创建 |
| `internal/corp/import_export.go` | Corp 配置导入导出 | ❌ 待创建 |
| `internal/corp/templates/` | Corp 模板预设 | ❌ 待创建 |
| `cmd/corpit/shell.go` | Shell 命令扩展 | ⚠️ 待修改 |

---

## 状态约定

| 标记 | 含义 |
|------|------|
| `[ ]` | 未开始 |
| `[~]` | 部分完成（主体实现存在，但有已知缺口） |
| `[v]` | 待验证（实现完成，等待验证验收标准） |
| `[x]` | 完成，附 ✅ FIXED (YYYY-MM-DD) |
| ⚠️ | 存在代码，但质量/完整性不达标 |
| ❌ | 完全未实现 / 纯 stub |
| ✅ | 完整实现，已有测试覆盖 |

**条目状态描述规范**：
- 必须说明**文件路径**和**行数**（代码量是判断"是否真实实现"的最快依据）
- 必须区分"**已实现部分**"和"**缺失部分**"，不要笼统说"未实现"
- stub 标记（`// TODO`、`panic("not implemented")`、`// Phase X`）需明确引用
- 验收标准必须**可测量**（测试名、命令输出、benchmark 数字），不写"功能正常"
