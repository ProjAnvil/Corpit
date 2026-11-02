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

// MCPServerSpec describes one external MCP service assembled onto an agent
// (DSN_40 §5). Transport selects the endpoint shape: "stdio" uses Command/
// Args/Env, "sse" and "http" use URL/Headers. Only providers with a real MCP
// client consume these (claude via the SDK's MCPServers option); others
// ignore them.
type MCPServerSpec struct {
	Name      string // MCP server key; tools appear as mcp__<Name>__<tool>
	Transport string
	Command   string
	Args      []string
	Env       map[string]string
	URL       string
	Headers   map[string]string
}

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
	// APIStyle selects the upstream API protocol for the openai partner
	// (DSN_47 §3.1): "responses" (OpenAI Responses API) or
	// "chat_completions". Empty = automatic (BaseURL present →
	// chat_completions, otherwise responses). Only the openai partner
	// consumes and validates it; other partners ignore the field.
	APIStyle       string
	PermissionMode string // "default" or "supervised"
	// DisableParallelToolCalls, when non-nil and true, forces the model to
	// invoke tools one at a time (langchain agents via a WrapModelCall
	// settings override; claude ignores it — the CLI drives its own tool
	// loop). nil leaves the provider default untouched (DSN_42 W4).
	DisableParallelToolCalls *bool

	MCPServers []MCPServerSpec // external MCP services assembled onto the agent (DSN_40 → claude; langchain since DSN_42 W1)

	// OnRetry, if non-nil, is invoked by the provider before each retry
	// backoff and once on final exhaustion. See RetryCallback for the full
	// contract. Read once at the start of QuerySync/QueryStream; it is NOT
	// merged via mergeSafeOpts (OnRetry is per-call state).
	//
	// DSN_30 §4.1: providers that implement retry (Claude, LangChain) MUST
	// invoke this callback; providers without retry simply function and the
	// application layer treats all errors as final failures.
	OnRetry RetryCallback

	// ToolApprovalCallback is called when the Claude CLI requests permission
	// to use a tool. Only set when PermissionMode is "supervised".
	// The callback blocks until the human responds. It receives the tool
	// name and input, and returns (allow bool, err error).
	//
	// Per-call contract (same as OnRetry): a non-nil value in the
	// QueryOptions passed to QuerySync/QueryStream REPLACES the
	// provider-level (boot-time) callback for that single call — the Claude
	// provider rebuilds its CanUseTool wrapper from it when the provider runs
	// in supervised mode. Schedulers use this to inject a room-scoped
	// approval callback per turn; it is NOT merged via mergeSafeOpts.
	// Providers without supervised support (langchain) ignore it.
	ToolApprovalCallback ToolApprovalCallback

	// SandboxEnforcer, when non-nil, evaluates every Claude built-in tool
	// call (Bash/Write/Edit/Read) against agent sandbox policy before the
	// CLI executes it. A non-empty DenyReason blocks the call. It is
	// implemented by the engine layer; the provider depends only on this
	// abstraction (dependency inversion per DSN_9).
	SandboxEnforcer ToolSandboxEnforcer

	// StopValidator, when non-nil, is invoked on the CLI Stop hook — the
	// moment the agent finishes its reply. Returning a non-empty reason
	// blocks the stop and feeds the reason back to the agent so it
	// continues working (harness ②: completion is accepted only when
	// expected task artifacts actually exist on disk).
	StopValidator StopValidatorFunc

	// PostToolObserver, when non-nil, is invoked after each Write/Edit
	// tool call completes. It is observation-only — return values are
	// ignored and it can never block a tool call (harness ③: audit where
	// file mutations actually land, in-scope or not).
	PostToolObserver PostToolObserverFunc

	// CompactContextProvider, when non-nil, supplies constraint text that
	// is re-injected as additional context when the CLI compacts the
	// conversation (harness ③: keep boundary rules alive across compaction
	// instead of trusting them to survive summarization).
	CompactContextProvider CompactContextProviderFunc
}

// StopValidatorFunc returns a non-empty block reason when the agent's stop
// must be rejected (the reason is shown to the agent as why it must
// continue), or "" to allow the stop.
type StopValidatorFunc func(ctx context.Context) string

// PostToolObserverFunc observes a completed tool call. Errors are ignored.
type PostToolObserverFunc func(ctx context.Context, toolName string, toolInput map[string]any, toolResponse any)

// CompactContextProviderFunc returns additional context injected into the
// compaction prompt. Empty string means nothing to inject.
type CompactContextProviderFunc func(ctx context.Context) string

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

// Content-block types delivered by BlockStreamCallback. The values match the
// SSE stream.delta payload's block_type field the frontend already consumes
// (rooms.ts routes "thinking" deltas to the thinking accumulator).
const (
	// BlockTypeText marks a visible answer-text delta.
	BlockTypeText = "text"
	// BlockTypeThinking marks a thinking/reasoning delta (anthropic extended
	// thinking, openai reasoning_content, gemini thought summaries).
	BlockTypeThinking = "thinking"
)

// BlockStreamCallback is StreamCallback with each delta tagged by its
// content-block type (BlockTypeText or BlockTypeThinking).
type BlockStreamCallback func(delta string, blockType string)

// ToolApprovalCallback is called when the Claude CLI asks permission to use a tool.
// It takes the tool name and input map, and returns whether the tool is allowed.
// The implementation typically blocks waiting for human input.
type ToolApprovalCallback func(toolName string, input map[string]any) (allow bool, err error)

// RetryCallback reports each retry attempt taken by a provider's internal
// retry logic. Providers that implement retry (Claude, LangChain, future
// OpenAI/Gemini) MUST invoke this callback before each retry sleep, so the
// application layer can surface "retrying N/M" to the user.
//
// Contract (DSN_30 §4.1):
//   - attempt     : 1-based index of the FAILED attempt that triggered this retry
//   - maxAttempts : total attempt budget (e.g. 3 = 1 initial + 2 retries)
//   - err         : the error that caused the retry (already classified
//     as retryable by the provider's isRetryable*Error check)
//   - willRetry   : true = another attempt will follow after backoff;
//     false = this is the last attempt (final failure imminent)
//
// Providers MUST call OnRetry exactly once per retry decision. The final
// failure (maxAttempts reached) MUST also trigger a call with willRetry=false
// so the application layer can transition state without inspecting the
// returned error chain.
//
// Non-retryable errors (errors that the provider's isRetryable*Error rejected)
// do NOT trigger OnRetry — the application layer's failure handler runs
// ClassifyError on the returned error instead.
//
// Nil opts or nil OnRetry = no-op; providers MUST handle nil safely.
type RetryCallback func(attempt, maxAttempts int, err error, willRetry bool)

// AIProvider is the interface all AI backends must implement.
//
// Retry contract (DSN_30 §4.1):
// Implementations SHOULD implement retry for transient errors (429 rate limit,
// transport errors, 5xx server errors) with exponential backoff. Before each
// retry backoff, implementations MUST invoke opts.OnRetry (if non-nil) with
// the failed attempt number, max attempts, the triggering error, and
// willRetry=true. On final exhaustion (max attempts reached), implementations
// MUST invoke opts.OnRetry with willRetry=false so the application layer can
// transition state without parsing the returned error chain.
//
// Non-retryable errors MUST NOT trigger OnRetry; the application layer will
// run ClassifyError on the returned error and surface the appropriate UX.
//
// Implementations without retry still function; the application layer will
// treat all errors as final failures (no retrying state shown to the user).
//
// Error classification contract (DSN_30 §4.2):
// Implementations SHOULD ensure their returned errors are classifiable by the
// package-level ClassifyError function. Claude-specific errors are recognized
// via parseClaudeErrorSubtype; other providers fall through to ErrCatUnknown
// (retryable=true) until they wire their own subtype detection.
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

// ThinkingStreamProvider is an optional StreamingProvider capability: the
// backend's stream separates thinking/reasoning deltas from answer-text
// deltas and can deliver both live. Runtime.ChatStream prefers this over
// plain QueryStream so reasoning models' thinking reaches the frontend as it
// is produced instead of after the stream ends.
type ThinkingStreamProvider interface {
	StreamingProvider
	QueryStreamWithBlocks(ctx context.Context, prompt string, opts *QueryOptions, cb BlockStreamCallback) ([]ProviderMessage, error)
}
