package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"

	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
)

// Compile-time interface assertions.
var (
	_ AIProvider        = (*ClaudeProvider)(nil)
	_ StreamingProvider = (*ClaudeProvider)(nil)
)

// MCPServerKey is the key used to register the MCP server with Claude SDK.
// Tools are exposed to the model as mcp__<MCPServerKey>__<toolName>.
const MCPServerKey = "corp"

// ClaudeProvider wraps the claude-agent-sdk-golang.
type ClaudeProvider struct {
	opts *claude.ClaudeAgentOptions
}

// defaultBuiltinTools are the Claude CLI built-in tools enabled in restricted mode.
var defaultBuiltinTools = []string{"Read", "Write", "Edit", "Bash"}

// NewClaudeProvider creates a new Claude provider instance.
func NewClaudeProvider(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
	sdkTools := convertToClaudeTools(tools)

	mcpServers := make(map[string]claude.MCPServerConfig)
	var allowed []string

	if len(sdkTools) > 0 {
		mcpServer := claude.CreateSdkMcpServer("corpit", "1.0.0", sdkTools)
		mcpServers[MCPServerKey] = mcpServer
	}

	// Build allowed tools list based on ToolMode.
	// Open mode: allowed stays nil → Claude CLI allows all tools.
	// Restricted mode (default): explicit allowlist of built-in + MCP tools.
	if opts.ToolMode != "open" {
		// Determine enabled built-in tools
		disabled := make(map[string]bool, len(opts.DisabledBuiltinTools))
		for _, t := range opts.DisabledBuiltinTools {
			disabled[t] = true
		}
		var builtins []string
		for _, t := range defaultBuiltinTools {
			if !disabled[t] {
				builtins = append(builtins, t)
			}
		}

		allowed = make([]string, 0, len(builtins)+len(opts.AllowedTools)+len(sdkTools))
		allowed = append(allowed, builtins...)
		allowed = append(allowed, opts.AllowedTools...)
		for _, t := range sdkTools {
			allowed = append(allowed, fmt.Sprintf("mcp__%s__%s", MCPServerKey, t.Name))
		}
	}

	// Choose permission mode based on PermissionMode config.
	// "supervised" → use PermissionModeDefault so the CLI triggers can_use_tool
	//   callbacks for dangerous operations, letting humans decide.
	// Otherwise → AcceptEdits which auto-approves file operations within CWD.
	permMode := claude.PermissionModeAcceptEdits
	if opts.PermissionMode == "supervised" {
		permMode = claude.PermissionModeDefault
	}

	slog.Info("claude provider created",
		"sdk_tools", len(sdkTools),
		"allowed_tools", len(allowed),
		"mcp_servers", len(mcpServers),
		"permission_mode", string(permMode),
		"tool_mode", opts.ToolMode,
	)
	if len(sdkTools) > 0 {
		toolNames := make([]string, 0, len(sdkTools))
		for _, t := range sdkTools {
			toolNames = append(toolNames, t.Name)
		}
		slog.Info("claude provider sdk tools", "names", toolNames)
	}

	claudeOpts := &claude.ClaudeAgentOptions{
		SystemPrompt:           opts.SystemPrompt,
		Model:                  opts.Model,
		MaxTurns:               opts.MaxTurns,
		CWD:                    opts.WorkingDir,
		AllowedTools:           allowed,
		PermissionMode:         permMode,
		IncludePartialMessages: true, // Enable streaming stream_event messages from CLI
		// Explicitly load all setting sources so the SDK does not pass
		// --setting-sources "" which disables API key loading.
		SettingSources: []claude.SettingSource{
			claude.SettingSourceUser,
			claude.SettingSourceProject,
			claude.SettingSourceLocal,
		},
	}

	if len(mcpServers) > 0 {
		claudeOpts.MCPServers = mcpServers
	}

	// Pass additional accessible directories from SandboxManager TrustedZones.
	if len(opts.AddDirs) > 0 {
		claudeOpts.AddDirs = opts.AddDirs
	}

	// Wire up CanUseTool callback for supervised mode.
	if opts.PermissionMode == "supervised" && opts.ToolApprovalCallback != nil {
		callback := opts.ToolApprovalCallback // capture
		claudeOpts.CanUseTool = func(toolName string, input map[string]interface{}, ctx claude.ToolPermissionContext) (claude.PermissionResult, error) {
			allow, err := callback(toolName, input)
			if err != nil {
				return &claude.PermissionResultDeny{Message: err.Error()}, nil
			}
			if allow {
				return &claude.PermissionResultAllow{}, nil
			}
			return &claude.PermissionResultDeny{Message: "denied by human reviewer"}, nil
		}
	}

	// Wire up the PreToolUse sandbox hook (DSN_23). This runs before the CLI's
	// permission-mode step, so it blocks dangerous tools in EVERY mode —
	// including the default acceptEdits, which CanUseTool cannot cover (it
	// only mounts under supervised). A deny reason turns into a
	// permissionDecision "deny" that the model receives.
	if opts.SandboxEnforcer != nil {
		enforcer := opts.SandboxEnforcer // capture
		claudeOpts.Hooks = map[claude.HookEvent][]claude.HookMatcher{
			claude.HookEventPreToolUse: {
				{
					Matcher: "Bash|Write|Edit|Read",
					Hooks: []claude.HookCallback{func(input claude.HookInput, _ string, _ claude.HookContext) (claude.HookOutput, error) {
						ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
						defer cancel()
						reason, _ := enforcer.EvaluateTool(ctx, input.ToolName, input.ToolInput)
						if reason == "" {
							return claude.HookOutput{}, nil // allow; CLI continues to permission mode
						}
						return claude.HookOutput{
							HookSpecificOutput: map[string]any{
								"hookEventName":            "PreToolUse",
								"permissionDecision":       "deny",
								"permissionDecisionReason": "sandbox: " + reason,
							},
						}, nil
					}},
					Timeout: 5 * time.Second, // CLI-side hard cap; > callback's 3s for translation margin
				},
			},
		}
	}

	return &ClaudeProvider{
		opts: claudeOpts,
	}, nil
}

func (p *ClaudeProvider) Name() string        { return "claude" }
func (p *ClaudeProvider) SupportsTools() bool { return true }

// AllowedTools returns the resolved allowed tools list passed to the Claude CLI.
// An empty/nil slice means all tools are allowed (open mode).
func (p *ClaudeProvider) AllowedTools() []string { return p.opts.AllowedTools }

// PermissionMode returns the permission mode passed to the Claude CLI.
func (p *ClaudeProvider) PermissionMode() string { return string(p.opts.PermissionMode) }

// mergeSafeOpts merges non-security fields from a per-query QueryOptions into
// the resolved claude.ClaudeAgentOptions. Only SystemPrompt, MaxTurns and
// Temperature can be overridden; security-sensitive fields (AllowedTools,
// CWD, PermissionMode, AddDirs) are intentionally excluded.
func mergeSafeOpts(dst *claude.ClaudeAgentOptions, opts *QueryOptions) {
	if opts == nil {
		return
	}
	if opts.SystemPrompt != "" {
		dst.SystemPrompt = opts.SystemPrompt
	}
	if opts.MaxTurns > 0 {
		dst.MaxTurns = opts.MaxTurns
	}
}

// Ping verifies that the Claude CLI is installed and accessible.
func (p *ClaudeProvider) Ping(ctx context.Context) error {
	path, err := exec.LookPath("claude")
	if err != nil {
		return fmt.Errorf("claude ping: claude CLI not found in PATH")
	}
	cmd := exec.CommandContext(ctx, path, "--version")
	if out, err := cmd.Output(); err != nil || len(out) == 0 {
		return fmt.Errorf("claude ping: claude CLI not responding")
	}
	return nil
}

func (p *ClaudeProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	// Capture stderr from Claude CLI for diagnostics
	var stderrMu sync.Mutex
	var stderrLines []string

	queryOpts := *p.opts // shallow copy to avoid mutating shared state
	mergeSafeOpts(&queryOpts, opts)
	queryOpts.StderrCallback = func(line string) {
		stderrMu.Lock()
		stderrLines = append(stderrLines, line)
		stderrMu.Unlock()
		slog.Info("claude stderr", "line", line)
	}

	messages, err := claude.QuerySync(ctx, prompt, &queryOpts)
	if err != nil {
		var processErr *claude.ProcessError
		if errors.As(err, &processErr) && processErr.Stderr != "" {
			return nil, fmt.Errorf("claude query: %w\nstderr: %s", err, processErr.Stderr)
		}
		time.Sleep(200 * time.Millisecond)
		stderrMu.Lock()
		captured := strings.Join(stderrLines, "\n")
		stderrMu.Unlock()
		if captured != "" {
			return nil, fmt.Errorf("claude query: %w\nstderr: %s", err, captured)
		}
		return nil, fmt.Errorf("claude query: %w", err)
	}

	var result []ProviderMessage
	for _, msg := range messages {
		if pm := convertFromClaudeMessage(msg); pm != nil {
			result = append(result, *pm)
		}
	}
	return result, nil
}

// QueryStream implements StreamingProvider by using the SDK's channel-based
// Query function. Each StreamEvent with a text_delta is forwarded to the
// callback; the final []ProviderMessage is returned exactly like QuerySync.
func (p *ClaudeProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, callback StreamCallback) ([]ProviderMessage, error) {
	queryOpts := *p.opts // shallow copy to avoid mutating shared state
	mergeSafeOpts(&queryOpts, opts)
	queryOpts.StderrCallback = func(line string) {
		slog.Info("claude stderr (stream)", "line", line)
	}

	messages, errs := claude.Query(ctx, prompt, &queryOpts)

	var result []ProviderMessage
	var errsClosed bool
	for {
		// Once the errs channel is closed, stop selecting on it to avoid
		// a busy loop (a closed channel is always ready to receive).
		if errsClosed {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case msg, ok := <-messages:
				if !ok {
					return result, nil
				}
				p.handleStreamMsg(msg, callback, &result)
			}
		} else {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case err, ok := <-errs:
				if !ok {
					errsClosed = true
					continue
				}
				if err != nil {
					return nil, fmt.Errorf("claude stream: %w", err)
				}
			case msg, ok := <-messages:
				if !ok {
					return result, nil
				}
				p.handleStreamMsg(msg, callback, &result)
			}
		}
	}
}

// handleStreamMsg processes a single message from the SDK stream channel.
func (p *ClaudeProvider) handleStreamMsg(msg claude.Message, callback StreamCallback, result *[]ProviderMessage) {
	switch m := msg.(type) {
	case *claude.StreamEvent:
		delta := extractTextDelta(m.Event)
		if delta != "" {
			callback(delta)
		}
	case *claude.AssistantMessage:
		if pm := convertFromClaudeMessage(msg); pm != nil {
			*result = append(*result, *pm)
		}
	case *claude.ResultMessage:
		// ResultMessage duplicates text from AssistantMessage; skip it.
	}
}

// extractTextDelta extracts the text string from a content_block_delta event.
// Expected shape: {"type": "content_block_delta", "delta": {"type": "text_delta", "text": "..."}}
func extractTextDelta(event map[string]interface{}) string {
	eventType, _ := event["type"].(string)
	if eventType != "content_block_delta" {
		return ""
	}
	delta, ok := event["delta"].(map[string]interface{})
	if !ok {
		return ""
	}
	deltaType, _ := delta["type"].(string)
	if deltaType != "text_delta" {
		return ""
	}
	text, _ := delta["text"].(string)
	return text
}

func (p *ClaudeProvider) Close() error {
	return nil
}

func convertToClaudeTools(tools []ToolDefinition) []claude.SdkMcpTool {
	var sdkTools []claude.SdkMcpTool
	for _, t := range tools {
		handler := t.Handler // capture
		var sdkTool claude.SdkMcpTool
		if handler != nil {
			sdkTool = claude.Tool(t.Name, t.Description, t.InputSchema).
				Handler(func(args map[string]interface{}) (map[string]interface{}, error) {
					toolCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					return handler(toolCtx, args)
				})
		} else {
			sdkTool = claude.SdkMcpTool{
				Name:        t.Name,
				Description: t.Description,
				InputSchema: t.InputSchema,
			}
		}
		sdkTools = append(sdkTools, sdkTool)
	}
	return sdkTools
}

func convertFromClaudeMessage(msg claude.Message) *ProviderMessage {
	switch m := msg.(type) {
	case *claude.AssistantMessage:
		pm := &ProviderMessage{Role: RoleAssistant}
		for _, block := range m.Content {
			switch b := block.(type) {
			case *claude.TextBlock:
				pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: b.Text})
			case *claude.ThinkingBlock:
				pm.Content = append(pm.Content, ContentBlock{Type: ContentThinking, Text: b.Thinking})
			case *claude.ToolUseBlock:
				pm.Content = append(pm.Content, ContentBlock{
					Type:     ContentToolUse,
					ToolName: b.Name,
					ToolArgs: b.Input,
				})
			}
		}
		return pm
	case *claude.ResultMessage:
		// ResultMessage is metadata (cost, duration, etc.). Its Result field
		// duplicates the text already present in the preceding AssistantMessage,
		// so we intentionally skip it to avoid doubled content.
		return nil
	default:
		return nil
	}
}
