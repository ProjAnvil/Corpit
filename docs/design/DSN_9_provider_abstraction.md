## 9. Provider 抽象层设计

### 9.1 设计目标

Agent 底层的 AI 能力不绑定特定 vendor，通过接口抽象实现可插拔：

```
Agent Runtime
    │
    └── AIProvider interface
            ├── ClaudeProvider    (claude-agent-sdk-golang → 本地 CLI)
            ├── ClaudeAPIProvider (anthropic-sdk-go → Anthropic HTTP API)
            ├── OpenAIProvider    (openai-go/v3 → OpenAI HTTP API)
            ├── GeminiProvider    (genai → Google Gemini API)
            └── OllamaProvider    (本地 Ollama API)
```

### 9.2 核心接口

```go
// AIProvider 是所有 AI 后端必须实现的接口
type AIProvider interface {
    // Name 返回 provider 标识
    Name() string

    // Ping 轻量连通性检查（如 list-models API）
    // 返回 nil 表示 provider 可达且凭证有效
    Ping(ctx context.Context) error

    // QuerySync 同步查询，返回完整消息列表
    QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error)

    // SupportsTools 返回是否支持工具调用
    SupportsTools() bool

    // Close 释放资源
    Close() error
}

// StreamingProvider 扩展 AIProvider，增加流式输出支持
type StreamingProvider interface {
    AIProvider
    QueryStream(ctx context.Context, prompt string, opts *QueryOptions, callback StreamCallback) ([]ProviderMessage, error)
}

// StreamCallback 流式输出回调，每接收一个 token 调用一次
type StreamCallback func(token string)
```

### 9.3 通用类型

```go
// QueryOptions 通用查询选项
type QueryOptions struct {
    SystemPrompt string
    Model        string
    MaxTurns     int
    Tools        []ToolDefinition
    WorkingDir   string           // CWD
    AllowedTools []string
    Temperature  float64
}

// ProviderMessage 统一消息格式
type ProviderMessage struct {
    Role    MessageRole    // assistant / user / system / tool
    Content []ContentBlock
}

type ContentBlock struct {
    Type     ContentType    // text / tool_use / tool_result / thinking
    Text     string
    ToolName string
    ToolArgs map[string]any
}

// ToolDefinition 通用工具定义
type ToolDefinition struct {
    Name        string
    Description string
    InputSchema map[string]any
    Handler     ToolHandler
}

type ToolHandler func(ctx context.Context, args map[string]any) (map[string]any, error)
```

### 9.4 已实现 Provider

#### Claude Provider (CLI SDK)

通过 `claude-agent-sdk-golang` 调用本地 Claude CLI 进程，支持 MCP 工具集成：

```go
type ClaudeProvider struct {
    client    *claude.Client
    mcpServer *claude.SdkMcpServer
    opts      *claude.ClaudeAgentOptions
}
```

- 支持工具调用 (`SupportsTools() = true`)
- 支持流式输出 (`StreamingProvider`)
- 通过 MCP Server 注入 Corpit 工具 (聊天/记忆/任务等)
- Agent 的 CWD 设为其 Workspace 目录

#### Claude-API Provider (HTTP SDK)

通过 `anthropic-sdk-go` 直接调用 Anthropic Messages API，无需本地 CLI：

```go
type ClaudeAPIProvider struct {
    client *anthropic.Client
    model  string
    opts   *QueryOptions
    tools  []ToolDefinition
}
```

- 支持工具调用 (`SupportsTools() = true`)
- 支持流式输出 (`StreamingProvider`)
- API Key 通过 `ANTHROPIC_API_KEY` 环境变量或数据库配置
- 通过 `base_url` 支持自定义 API 端点

#### OpenAI Provider

通过 `openai-go/v3` 调用 OpenAI HTTP API：

- 支持工具调用 (`SupportsTools() = true`)
- 支持流式输出 (`StreamingProvider`)
- 支持 `gpt-4.1`、`gpt-4.1-mini` 等模型
- API Key 通过 `OPENAI_API_KEY` 环境变量或数据库配置
- 通过 `base_url` 支持兼容 OpenAI 协议的第三方服务

#### Gemini Provider

通过 `google.golang.org/genai` 调用 Google Gemini API：

```go
type GeminiProvider struct {
    client *genai.Client
    model  string
    opts   *QueryOptions
    tools  []ToolDefinition
}
```

- 支持工具调用 (`SupportsTools() = true`)
- 支持流式输出 (`StreamingProvider`)
- API Key 通过 `GOOGLE_API_KEY` 环境变量或数据库配置

#### Ollama Provider

调用本地 Ollama API (`http://localhost:11434/api/chat`)：

- 支持 `llama3:8b`、`mistral` 等本地模型
- 零配置连接本地 Ollama 服务
- 通过 `base_url` 可指向远程 Ollama 实例

### 9.5 Provider Registry

Registry 负责 Provider 工厂注册与实例创建，配置通过 DB 持久化：

```go
type Registry struct {
    factories  map[string]ProviderFactory
    configRepo *repository.ProviderConfigRepo  // DB 持久化
    mu         sync.RWMutex
}

func NewRegistry(configRepo *repository.ProviderConfigRepo) *Registry {
    r := &Registry{...}
    // 内置注册五个 Provider
    r.Register("claude", NewClaudeProvider)
    r.Register("claude-api", NewClaudeAPIProvider)
    r.Register("openai", NewOpenAIProvider)
    r.Register("gemini", NewGeminiProvider)
    r.Register("ollama", NewOllamaProvider)
    return r
}
```

核心方法：
- `Register(name, factory)` — 注册 Provider 工厂
- `Create(name, tools, opts)` — 创建 Provider 实例
- `Has(name)` — 检查是否已注册
- `SaveConfig(ctx, cfg)` — 持久化 Provider 配置到数据库

### 9.6 Agent 配置中指定 Provider

Agent 的 Provider 配置保存在数据库中，通过 Web UI 或 API 管理：

```json
{
  "name": "Alice Chen",
  "role": "CEO",
  "provider": "claude",
  "model": "claude-sonnet-4-20250514"
}
```

同一公司中可混合使用不同 Provider：

| Agent | Provider | 模型 |
|-------|----------|------|
| Alice Chen (CEO) | claude | claude-sonnet-4-20250514 |
| Bob Wu (Architect) | claude-api | claude-sonnet-4-20250514 |
| Eve Wang (QA) | openai | gpt-4.1 |
| Charlie Li (Research) | gemini | gemini-2.5-pro |
| Test Bot | ollama | llama3:8b |

---

