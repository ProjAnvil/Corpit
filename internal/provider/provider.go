package provider

import (
	"context"
)

// MessageRole is the role of a message participant.
type MessageRole string

const (
	RoleAssistant MessageRole = "assistant"
	RoleUser      MessageRole = "user"
	RoleSystem    MessageRole = "system"
	RoleTool      MessageRole = "tool"
)

// ContentType is the type of a content block.
type ContentType string

const (
	ContentText       ContentType = "text"
	ContentToolUse    ContentType = "tool_use"
	ContentToolResult ContentType = "tool_result"
	ContentThinking   ContentType = "thinking"
)

// ContentBlock is a single block of content within a message.
type ContentBlock struct {
	Type     ContentType    `json:"type"`
	Text     string         `json:"text,omitempty"`
	ToolName string         `json:"tool_name,omitempty"`
	ToolArgs map[string]any `json:"tool_args,omitempty"`
}

// ProviderMessage is the unified message format returned by providers.
type ProviderMessage struct {
	Role    MessageRole    `json:"role"`
	Content []ContentBlock `json:"content"`
}

// QueryOptions holds common options for querying an AI provider.
type QueryOptions struct {
	SystemPrompt            string
	Model                   string
	MaxTurns                int
	Tools                   []ToolDefinition
	WorkingDir              string
	AllowedTools            []string
	Temperature             float64
	ToolMode                string   // "restricted" (default) or "open"
	DisabledBuiltinTools    []string // built-in tools to exclude in restricted mode
	DisallowedWritePatterns []string // glob patterns for directories the agent cannot write to
	AddDirs                 []string // additional directories the agent can access beyond CWD
	APIKey                  string   // runtime-decrypted API key, takes priority over env vars
	BaseURL                 string   // custom API endpoint (e.g. for proxies)
	Partner                 string   // langchain-only: which partner backend ("anthropic" / "openai" / "ollama"); ignored by other providers
	PermissionMode          string   // "default" or "supervised"

	// ToolApprovalCallback is called when the Claude CLI requests permission
	// to use a tool. Only set when PermissionMode is "supervised".
	// The callback blocks until the human responds. It receives the tool
	// name and input, and returns (allow bool, err error).
	ToolApprovalCallback ToolApprovalCallback

	// SandboxEnforcer, when non-nil, evaluates every Claude built-in tool
	// call (Bash/Write/Edit/Read) against agent sandbox policy before the
	// CLI executes it. A non-empty DenyReason blocks the call. It is
	// implemented by the engine layer; the provider depends only on this
	// abstraction (dependency inversion per DSN_9).
	SandboxEnforcer ToolSandboxEnforcer
}

// ToolSandboxEnforcer evaluates a Claude built-in tool invocation against an
// agent's sandbox policy.
//
// EvaluateTool returns a non-empty denyReason to block the tool call, or "" to
// allow it. toolName is a Claude built-in (Bash/Write/Edit/Read); toolInput is
// the tool's argument map (e.g. {"command": "..."}). The audited flag is true
// when the call is allowed but recorded (e.g. a dangerous command that policy
// permits only under audit).
//
// Implementations must be safe for concurrent use; the same enforcer is shared
// across all tool calls of one provider instance.
type ToolSandboxEnforcer interface {
	EvaluateTool(ctx context.Context, toolName string, toolInput map[string]any) (denyReason string, audited bool)
}

// ToolDefinition defines a tool that can be called by the AI.
type ToolDefinition struct {
	Name        string
	Description string
	InputSchema map[string]any
	Handler     ToolHandler
}

// ToolHandler is the function signature for tool implementations.
type ToolHandler func(ctx context.Context, args map[string]any) (map[string]any, error)

// StreamCallback is called for each partial token during streaming.
type StreamCallback func(token string)

// ToolApprovalCallback is called when the Claude CLI asks permission to use a tool.
// It takes the tool name and input map, and returns whether the tool is allowed.
// The implementation typically blocks waiting for human input.
type ToolApprovalCallback func(toolName string, input map[string]any) (allow bool, err error)

// AIProvider is the interface all AI backends must implement.
type AIProvider interface {
	Name() string
	// Ping performs a lightweight connectivity check (e.g. list-models API).
	// Returns nil if the provider is reachable and the credentials are valid.
	Ping(ctx context.Context) error
	QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error)
	SupportsTools() bool
	Close() error
}

// StreamingProvider extends AIProvider with streaming support.
type StreamingProvider interface {
	AIProvider
	QueryStream(ctx context.Context, prompt string, opts *QueryOptions, callback StreamCallback) ([]ProviderMessage, error)
}
