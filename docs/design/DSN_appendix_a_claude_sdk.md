## 附录 A：与 Claude Agent SDK 的集成方式

### 概述

Corpit 通过 Provider 抽象层支持多种 AI 后端。Claude Provider 使用 `claude-agent-sdk-golang` 调用本地 Claude CLI 进程，支持 MCP 工具集成。

### 架构

```
Agent Runtime
    │
    ├── PromptBuilder (5 层 System Prompt)
    │   ├── Layer 1: Role Definition
    │   ├── Layer 2: Organizational Context
    │   ├── Layer 3: Skills & Expertise
    │   ├── Layer 4: Persistent Memories (Top-5)
    │   └── Layer 5: Behavioral Guidelines
    │
    └── Provider Abstraction Layer
        ├── ClaudeProvider (claude-agent-sdk-golang → CLI)
        ├── ClaudeAPIProvider (anthropic-sdk-go → HTTP API)
        ├── OpenAIProvider (openai-go/v3 → HTTP API)
        ├── GeminiProvider (genai → Google API)
        └── OllamaProvider (本地 API)
```

### Claude Provider 集成示例

```go
// Engine 在 bootAgent 时创建 Claude Provider
func (e *Engine) bootAgent(ctx context.Context, agent *repository.Agent) error {
    // 1. 构建系统提示词 (5 层 PromptBuilder)
    builder := agent.NewPromptBuilder(profile, colleagues, skills, topMemories, corpName, mission)
    systemPrompt := builder.Build()

    // 2. 构建 MCP 工具 (22 个 Corpit 工具)
    mcpTools := e.buildAgentTools(profile)

    // 3. 通过 Provider Registry 创建 Provider 实例
    provider, err := e.providerRegistry.Create(
        profile.Provider,  // "claude"
        mcpTools,
        &provider.QueryOptions{
            SystemPrompt: systemPrompt,
            Model:        profile.Model,
            MaxTurns:     profile.MaxTurns,
            WorkingDir:   workspaceDir,
            AllowedTools: profile.AllowedTools,
            Temperature:  profile.Temperature,
        },
    )

    // 4. 创建 Agent Runtime
    runtime := &agent.Runtime{
        Profile:      profile,
        provider:     provider,
        memMgr:       e.MemoryManager,
        WorkspaceDir: workspaceDir,
        Inbox:        make(chan agent.InboxMessage, 64),
    }
    // ...
}
```

### MCP 工具注入路径

Agent 通过两条路径访问 Corpit 能力：

**主路径 (MCP Bridge)**：Provider 内嵌 MCP Server，工具以 `corpit_` 前缀暴露：
- `corpit_send_message` / `corpit_create_room` / `corpit_direct_message` — 聊天
- `corpit_store_memory` / `corpit_search_memory` / `corpit_recall_memory` — 记忆
- `corpit_create_task` / `corpit_assign_task` / `corpit_list_my_tasks` — 任务
- `corpit_whoami` / `corpit_list_colleagues` — 发现

**回退路径 (内置工具)**：MCP Bridge 不可用时，Runtime 自建等价工具 (`remember`/`recall`/`forget`/`reflect`)。

### 工具审批 (Supervised 模式)

当 Agent 配置 `permission_mode: "supervised"` 时，Claude CLI 对危险操作发送 `can_use_tool` 请求，Corpit 通过 SSE 转发到 Web UI 由人类审批。

---

