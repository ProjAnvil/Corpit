package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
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

// buildClaudeToolConfig assembles the SDK MCP server map and the restricted-
// mode allowlist from the converted corp tools and query options.
//
// The map always carries the in-process corp server (key MCPServerKey) plus,
// since DSN_40, every external MCP service assembled onto the agent via
// opts.MCPServers — the CLI spawns stdio processes / dials HTTP endpoints
// itself, so this is the entire external-MCP wiring for the claude provider.
//
// Allowlist semantics by ToolMode:
//   - open:      nil (CLI allows everything, including external MCP)
//   - restricted: builtins (minus DisabledBuiltinTools) + opts.AllowedTools
//     + per-tool mcp__corp__<tool> entries + server-level mcp__<name> grants
//     for each external service
func buildClaudeToolConfig(sdkTools []claude.SdkMcpTool, opts *QueryOptions) (map[string]claude.MCPServerConfig, []string) {
	mcpServers := make(map[string]claude.MCPServerConfig)
	var allowed []string

	if len(sdkTools) > 0 {
		mcpServers[MCPServerKey] = claude.CreateSdkMcpServer("corpit", "1.0.0", sdkTools)
	}

	for _, spec := range opts.MCPServers {
		switch spec.Transport {
		case "stdio":
			mcpServers[spec.Name] = &claude.MCPStdioServerConfig{
				Command: spec.Command,
				Args:    spec.Args,
				Env:     spec.Env,
			}
		case "sse":
			mcpServers[spec.Name] = &claude.MCPSSEServerConfig{
				Type:    "sse",
				URL:     spec.URL,
				Headers: spec.Headers,
			}
		case "http":
			mcpServers[spec.Name] = &claude.MCPHTTPServerConfig{
				Type:    "http",
				URL:     spec.URL,
				Headers: spec.Headers,
			}
		}
	}

	if opts.ToolMode != "open" {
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

		allowed = make([]string, 0, len(builtins)+len(opts.AllowedTools)+len(sdkTools)+len(opts.MCPServers))
		allowed = append(allowed, builtins...)
		allowed = append(allowed, opts.AllowedTools...)
		for _, t := range sdkTools {
			allowed = append(allowed, fmt.Sprintf("mcp__%s__%s", MCPServerKey, t.Name))
		}
		for _, spec := range opts.MCPServers {
			allowed = append(allowed, "mcp__"+spec.Name)
		}
	}

	return mcpServers, allowed
}

// DefaultClaudeModel is the fallback model alias used when an agent has no
// model configured (opts.Model == ""). This mirrors the DefaultModel in
// internal/engine/seed.go defaultRoleTemplates.
//
// Why the "sonnet" alias and not a concrete model ID (e.g.
// claude-sonnet-4-20250514): the Claude CLI resolves the short aliases
// ("sonnet"/"opus"/"haiku") via ~/.claude/settings.json
// ANTHROPIC_DEFAULT_*_MODEL, while concrete claude-* model IDs pass through
// verbatim and bypass that mapping. When ANTHROPIC_BASE_URL points to a
// non-official Anthropic-compatible endpoint (e.g. 智谱 GLM at
// https://open.bigmodel.cn/api/anthropic), a concrete claude-* ID reaches the
// upstream literally and may be rejected (which then surfaces as a
// misclassified "error result: success" that looks like 429 rate limiting).
// Using the alias lets settings.json map it to the correct upstream model
// regardless of which provider serves the request; against the official
// Anthropic endpoint the CLI also resolves the alias, so no generality is
// lost.
//
// Keeping agents on a fixed alias also prevents the CLI from using its own
// default (which may differ across CLI versions) and avoids extra requests
// that can accelerate 429 rate limiting. Historical agents (e.g. Alice,
// agent_id 01KN7DWNP5PNP6ETQ8ZBHSHTWC) may have an empty or concrete model in
// the DB due to older seed/config paths; this fallback ensures they always
// resolve through the alias.
const DefaultClaudeModel = "sonnet"

// Retry configuration for transient Claude errors (429 rate limiting, etc.).
const (
	// retryMaxAttempts is the total number of attempts (1 initial + 2 retries).
	retryMaxAttempts = 3
	// retryBaseDelay is the base for exponential backoff: 1s, 2s, 4s.
	retryBaseDelay = 1 * time.Second
)

// retryBackoffScale is a test-only multiplier applied to the computed backoff
// (1.0 in production). Tests that exercise the retry-exhaustion path set this
// to a near-zero value so the full 1+2+4=7s backoff doesn't slow the suite.
// Mirrors the test-injection pattern used by claudeQuerySyncFn.
var retryBackoffScale = 1.0

// claudeErrorResultPrefix is the sentinel prefix the SDK uses when it replaces
// a trailing ProcessError with the structured error result text. See
// claude-agent-sdk-golang@v0.2.110/internal/query.go:530-534.
const claudeErrorResultPrefix = "Claude Code returned an error result: "

// claudeQuerySyncFn is the package-level indirection for claude.QuerySync,
// allowing white-box tests to inject mock behavior without spawning the CLI.
var claudeQuerySyncFn = claude.QuerySync

// claudeQueryFn is the package-level indirection for claude.Query (streaming),
// allowing white-box tests to inject mock behavior.
var claudeQueryFn = claude.Query

// NewClaudeProvider creates a new Claude provider instance.
func NewClaudeProvider(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
	sdkTools := convertToClaudeTools(tools)
	mcpServers, allowed := buildClaudeToolConfig(sdkTools, opts)

	// Choose the SDK PermissionMode based on the resolved permission tier
	// (DSN_26 §4). The caller (engine.bootAgent) passes the already-resolved
	// tier through opts.PermissionMode via ResolvePermissionMode, so the three
	// canonical values arrive here:
	//   - "restricted" → AcceptEdits: CLI auto-approves file edits in CWD;
	//     the sandbox hook classifies commands and guards the boundary.
	//   - "open"       → BypassPermissions: CLI does not prompt at all; the
	//     sandbox hook is the sole authority (in-zone free, out-of-zone Ask).
	//   - "supervised" → Default: CLI prompts per-tool (CanUseTool), and the
	//     sandbox hook acts as a boundary backstop.
	//
	// Legacy "default"/"" values are aliased to "restricted" upstream by
	// ResolvePermissionMode, so this switch never sees them in production; the
	// fallback below keeps the mapping safe if a raw value leaks through.
	permMode := claude.PermissionModeAcceptEdits
	switch opts.PermissionMode {
	case "open":
		permMode = claude.PermissionModeBypassPermissions
	case "supervised":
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

	// P0-c: model fallback. An empty model lets the CLI pick its own default,
	// which may differ across CLI versions and can cause extra requests that
	// accelerate 429 rate limiting. Fall back to DefaultClaudeModel (the
	// "sonnet" alias) so settings.json maps it to the correct upstream model
	// — see the doc comment on DefaultClaudeModel for the alias rationale.
	model := opts.Model
	if model == "" {
		model = DefaultClaudeModel
		slog.Warn("claude provider: model empty, falling back to default",
			"fallback_model", DefaultClaudeModel,
		)
	}

	claudeOpts := &claude.ClaudeAgentOptions{
		SystemPrompt:           opts.SystemPrompt,
		Model:                  model,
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
		claudeOpts.CanUseTool = wrapCanUseTool(opts.ToolApprovalCallback)
	}

	// Harness hook wiring. The PreToolUse sandbox hook is the mechanical
	// backstop (DSN_23, evolved by DSN_26 §6) — it runs before the CLI's
	// permission-mode step, so it blocks dangerous tools in EVERY mode.
	// The Stop/PostToolUse/PreCompact hooks form the harness ②③ layer:
	// Stop validates expected task artifacts before accepting a completion
	// claim, PostToolUse audits file-mutation landing points, PreCompact
	// re-injects boundary constraints so they survive compaction.
	hooks := buildHarnessHooks(opts)
	if len(hooks) > 0 {
		claudeOpts.Hooks = hooks
	}

	return &ClaudeProvider{
		opts: claudeOpts,
	}, nil
}

// wrapCanUseTool adapts a ToolApprovalCallback into the SDK's CanUseToolFunc
// signature. A callback error denies the call (an approval manager failure
// must never silently allow a dangerous tool); allow maps to
// PermissionResultAllow, everything else to a reviewer denial.
func wrapCanUseTool(callback ToolApprovalCallback) claude.CanUseToolFunc {
	return func(toolName string, input map[string]interface{}, _ claude.ToolPermissionContext) (claude.PermissionResult, error) {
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

// applyPerCallToolApproval rebuilds dst.CanUseTool from a per-call
// ToolApprovalCallback (scheduler-injected, room-scoped). It only engages
// while the provider runs in supervised mode (SDK PermissionModeDefault —
// that is the only mode where the CLI consults CanUseTool); in other modes
// the per-call value is intentionally ignored. A non-nil per-call callback
// REPLACES the boot-time provider-level wiring for this single call, so the
// room-scoped callback wins when room context exists.
func applyPerCallToolApproval(dst *claude.ClaudeAgentOptions, opts *QueryOptions) {
	if opts == nil || opts.ToolApprovalCallback == nil {
		return
	}
	if dst.PermissionMode != claude.PermissionModeDefault {
		return
	}
	dst.CanUseTool = wrapCanUseTool(opts.ToolApprovalCallback)
}

// buildHarnessHooks assembles the CLI hook map from the QueryOptions
// callbacks. Each hook is only registered when its callback is set, so
// providers without engine wiring (tests, spikes) see no hooks at all.
func buildHarnessHooks(opts *QueryOptions) map[claude.HookEvent][]claude.HookMatcher {
	hooks := make(map[claude.HookEvent][]claude.HookMatcher)

	// PreToolUse — sandbox enforcement (DSN_23/26). DSN_26 §6.4: the
	// CLI-side hook Timeout must exceed the Ask-loop timeout (5min) + a
	// buffer, otherwise the CLI kills the hook mid-approval. Spike-2
	// verified the CLI honors this value.
	if opts.SandboxEnforcer != nil {
		enforcer := opts.SandboxEnforcer // capture
		const hookAskTimeout = 5*time.Minute + 30*time.Second
		hooks[claude.HookEventPreToolUse] = []claude.HookMatcher{{
			Matcher: "Bash|Write|Edit|Read",
			Hooks: []claude.HookCallback{func(input claude.HookInput, _ string, _ claude.HookContext) (claude.HookOutput, error) {
				// The internal ctx is the Ask-loop budget (5min). The
				// CLI-side Timeout (hookAskTimeout) is 30s longer so
				// the hook can finish translating the decision.
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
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
			Timeout: hookAskTimeout,
		}}
	}

	// PostToolUse — observe file mutations after they happen (harness ③).
	// Observation only: never blocks, never feeds errors back to the model;
	// observer failures are swallowed so auditing cannot break tool flow.
	if opts.PostToolObserver != nil {
		observer := opts.PostToolObserver // capture
		hooks[claude.HookEventPostToolUse] = []claude.HookMatcher{{
			Matcher: "Write|Edit",
			Hooks: []claude.HookCallback{func(input claude.HookInput, _ string, _ claude.HookContext) (claude.HookOutput, error) {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				observer(ctx, input.ToolName, input.ToolInput, input.ToolResponse)
				return claude.HookOutput{SuppressOutput: true}, nil
			}},
		}}
	}

	// Stop — artifact acceptance gate (harness ②). A non-empty reason
	// blocks the stop and is fed back to the agent as why it must continue.
	// StopHookActive guards against infinite block loops: the CLI sets it
	// when this stop already resulted from a Stop-hook block, so we never
	// block twice in a row for the same validation failure.
	if opts.StopValidator != nil {
		validator := opts.StopValidator // capture
		hooks[claude.HookEventStop] = []claude.HookMatcher{{
			Hooks: []claude.HookCallback{func(input claude.HookInput, _ string, _ claude.HookContext) (claude.HookOutput, error) {
				if input.StopHookActive {
					return claude.HookOutput{}, nil // already continued once; allow this stop
				}
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if reason := validator(ctx); reason != "" {
					return claude.HookOutput{
						Decision: "block",
						Reason:   reason,
					}, nil
				}
				return claude.HookOutput{}, nil
			}},
			Timeout: 45 * time.Second,
		}}
	}

	// PreCompact — re-inject boundary constraints so the compaction summary
	// keeps them alive (harness ③). additionalContext is appended to the
	// compact prompt; if the CLI ignores it, the SystemMessage fallback is
	// still emitted to the transcript.
	if opts.CompactContextProvider != nil {
		provider := opts.CompactContextProvider // capture
		hooks[claude.HookEventPreCompact] = []claude.HookMatcher{{
			Hooks: []claude.HookCallback{func(input claude.HookInput, _ string, _ claude.HookContext) (claude.HookOutput, error) {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if extra := provider(ctx); extra != "" {
					return claude.HookOutput{
						HookSpecificOutput: map[string]any{
							"hookEventName":     "PreCompact",
							"additionalContext": extra,
						},
					}, nil
				}
				return claude.HookOutput{}, nil
			}},
		}}
	}

	if len(hooks) == 0 {
		return nil
	}
	return hooks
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
	// Extract OnRetry once — DSN_30 §4.1: OnRetry is per-call, intentionally
	// NOT merged via mergeSafeOpts (which only handles SystemPrompt/MaxTurns).
	var onRetry RetryCallback
	if opts != nil {
		onRetry = opts.OnRetry
	}
	return withRetry(ctx, onRetry, func(ctx context.Context) ([]ProviderMessage, error) {
		// Capture stderr from Claude CLI for diagnostics
		var stderrMu sync.Mutex
		var stderrLines []string
		// DSN_30 P1-B: stderrSig is a non-blocking signal channel so
		// wrapClaudeError can drain pending callbacks explicitly instead of a
		// fixed sleep. One signal per stderr line; the buffer is large enough
		// that the callback never blocks on send.
		stderrSig := make(chan struct{}, 256)

		queryOpts := *p.opts // shallow copy to avoid mutating shared state
		mergeSafeOpts(&queryOpts, opts)
		applyPerCallToolApproval(&queryOpts, opts) // per-call supervised callback wins
		queryOpts.StderrCallback = func(line string) {
			stderrMu.Lock()
			stderrLines = append(stderrLines, line)
			stderrMu.Unlock()
			slog.Info("claude stderr", "line", line)
			select {
			case stderrSig <- struct{}{}:
			default:
			}
		}

		messages, err := claudeQuerySyncFn(ctx, prompt, &queryOpts)
		if err != nil {
			return nil, wrapClaudeError("claude query", err, &stderrMu, &stderrLines, stderrSig)
		}

		var result []ProviderMessage
		for _, msg := range messages {
			if pm := convertFromClaudeMessage(msg); pm != nil {
				result = append(result, *pm)
			}
		}
		return result, nil
	})
}

// QueryStream implements StreamingProvider by using the SDK's channel-based
// Query function. Each StreamEvent with a text_delta is forwarded to the
// callback; the final []ProviderMessage is returned exactly like QuerySync.
//
// Retry semantics: when a retryable error (e.g. 429) occurs mid-stream, the
// entire query is retried. In the 429 scenario the CLI fails before streaming
// meaningful content (the API rejects the request immediately), so retrying
// produces a fresh complete response without observable duplication.
func (p *ClaudeProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, callback StreamCallback) ([]ProviderMessage, error) {
	// Extract OnRetry once — DSN_30 §4.1: OnRetry is per-call, intentionally
	// NOT merged via mergeSafeOpts.
	var onRetry RetryCallback
	if opts != nil {
		onRetry = opts.OnRetry
	}
	return withRetry(ctx, onRetry, func(ctx context.Context) ([]ProviderMessage, error) {
		// Capture stderr from Claude CLI for diagnostics (aligned with QuerySync)
		var stderrMu sync.Mutex
		var stderrLines []string
		// DSN_30 P1-B: explicit drain signal (see QuerySync).
		stderrSig := make(chan struct{}, 256)

		queryOpts := *p.opts // shallow copy to avoid mutating shared state
		mergeSafeOpts(&queryOpts, opts)
		applyPerCallToolApproval(&queryOpts, opts) // per-call supervised callback wins
		queryOpts.StderrCallback = func(line string) {
			stderrMu.Lock()
			stderrLines = append(stderrLines, line)
			stderrMu.Unlock()
			slog.Info("claude stderr (stream)", "line", line)
			select {
			case stderrSig <- struct{}{}:
			default:
			}
		}

		messages, errs := claudeQueryFn(ctx, prompt, &queryOpts)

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
						return nil, wrapClaudeError("claude stream", err, &stderrMu, &stderrLines, stderrSig)
					}
				case msg, ok := <-messages:
					if !ok {
						return result, nil
					}
					p.handleStreamMsg(msg, callback, &result)
				}
			}
		}
	})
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

// ─── Retry & diagnostics helpers (P0-a / P0-b) ─────────────────────

// isRetryableClaudeError reports whether err represents a transient failure
// that warrants a retry (e.g. 429 rate limiting surfaced as "error result:
// success"). It returns false for context cancellation and for subtypes where
// retrying is pointless (error_max_turns).
func isRetryableClaudeError(err error) bool {
	if err == nil {
		return false
	}
	// Context cancellation / deadline — never retry; the caller already gave up.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	msg := err.Error()
	if !strings.Contains(msg, claudeErrorResultPrefix) {
		// Not the SDK's error-result pattern (transport error, CLI crash, etc.).
		// Retry conservatively — many of these are transient.
		return true
	}
	detail := parseClaudeErrorSubtype(err)
	// error_max_turns: the agent exhausted its turn budget; retrying the same
	// prompt will hit the same limit.
	if detail == "error_max_turns" {
		return false
	}
	// Everything else is retryable:
	//   - "success" → the canonical 429 rate-limit signature (subtype falls back
	//     to "success" when errors[] is empty).
	//   - "" / "unknown error" → unclassifiable; retry conservatively.
	//   - "error_during_execution" / joined errors → may be transient; the TODO
	//     specifies retrying unless we can definitively classify as non-transient.
	return true
}

// parseClaudeErrorSubtype extracts the detail portion from an SDK error-result
// message. The SDK formats these as "Claude Code returned an error result: <X>"
// where X is the subtype (when errors[] is empty) or the joined errors. Any
// trailing text (e.g. "\nstderr: ...") is stripped.
func parseClaudeErrorSubtype(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	idx := strings.Index(msg, claudeErrorResultPrefix)
	if idx < 0 {
		return ""
	}
	detail := msg[idx+len(claudeErrorResultPrefix):]
	// Strip any trailing context appended by error wrapping (e.g. stderr).
	if nl := strings.IndexByte(detail, '\n'); nl >= 0 {
		detail = detail[:nl]
	}
	return strings.TrimSpace(detail)
}

// withRetry executes op with exponential backoff (1s/2s/4s ± 20% jitter) when
// isRetryableClaudeError returns true. It performs at most retryMaxAttempts
// total attempts. If all attempts fail, the last error is returned wrapped with
// a "retried N times" annotation (the original error is preserved via %w so
// callers can still errors.As / errors.Is it).
//
// DSN_30 §4.3.1: onRetry is invoked before each retry backoff (willRetry=true)
// and once on final exhaustion (willRetry=false). Nil onRetry = no-op.
// Non-retryable errors do NOT trigger onRetry — the application layer's
// failure handler will run ClassifyError on the returned error.
// Context cancellation during backoff short-circuits to ctx.Err() WITHOUT
// calling onRetry, so the application layer treats it as cancelled (silent).
func withRetry[T any](ctx context.Context, onRetry RetryCallback, op func(context.Context) (T, error)) (T, error) {
	var zero T
	var lastErr error
	start := time.Now()

	for attempt := 1; attempt <= retryMaxAttempts; attempt++ {
		result, err := op(ctx)
		if err == nil {
			return result, nil
		}
		lastErr = err

		if !isRetryableClaudeError(err) {
			// Non-retryable: do NOT call onRetry (no retry happened). The
			// application layer's failed-event handler will run on the
			// returned error via ClassifyError.
			return zero, err
		}
		if attempt == retryMaxAttempts {
			break
		}

		// Notify BEFORE sleeping so the frontend can render "retrying N/M".
		if onRetry != nil {
			onRetry(attempt, retryMaxAttempts, err, true)
		}

		// Exponential backoff: retryBaseDelay * 2^(attempt-1) → 1s, 2s, 4s, ...
		backoff := retryBaseDelay * time.Duration(1<<(attempt-1))
		// ±20% jitter: rand.Float64()*0.4 - 0.2 ∈ [-0.2, +0.2)
		jitter := time.Duration(float64(backoff) * (rand.Float64()*0.4 - 0.2))
		wait := time.Duration(float64(backoff+jitter) * retryBackoffScale)

		slog.Warn("claude query retrying after retryable error",
			"attempt", attempt,
			"max_attempts", retryMaxAttempts,
			"backoff", wait.String(),
			"elapsed", time.Since(start).Round(time.Millisecond).String(),
			"error", err.Error(),
		)

		select {
		case <-ctx.Done():
			// ctx-cancel during backoff: surface as cancelled, no more retry.
			// Don't call onRetry here — ClassifyError(ctx.Err()) = cancelled,
			// which the application layer treats as silent cleanup.
			return zero, ctx.Err()
		case <-time.After(wait):
		}
	}

	// Final exhaustion: notify with willRetry=false so the application layer
	// can transition from retrying → failed state without parsing the error.
	if onRetry != nil {
		onRetry(retryMaxAttempts, retryMaxAttempts, lastErr, false)
	}

	return zero, fmt.Errorf("claude query failed: retried %d times in %s: %w",
		retryMaxAttempts, time.Since(start).Round(time.Millisecond), lastErr)
}

// wrapClaudeError enriches a Claude SDK error with stderr output and logs
// structured result-message fields for post-mortem diagnostics. prefix is
// "claude query" or "claude stream" depending on the call path.
//
// DSN_30 P1-B: stderrSig replaces the old fixed 200ms sleep. Each stderr
// callback sends a non-blocking signal; this function drains pending signals
// explicitly (non-blocking first, then a short bounded wait) so the error
// path returns as soon as the callbacks have settled — without the fixed
// delay that accumulated ~600ms across 3 retries.
func wrapClaudeError(prefix string, err error, stderrMu *sync.Mutex, stderrLines *[]string, stderrSig <-chan struct{}) error {
	// Log result-message fields so the next 429 can be confirmed from logs
	// without guessing (P0-b). The SDK replaces ProcessError with a formatted
	// string, so we parse the subtype/errors detail out of the message text.
	if detail := parseClaudeErrorSubtype(err); detail != "" {
		slog.Error("claude error result",
			"path", prefix,
			"is_error", true,
			"subtype", detail,
			"error", err.Error(),
		)
	}

	// v0.2.143: terminal error results surface as typed *claude.ResultError
	// (Subtype / APIErrorStatus / TerminalReason) instead of a bare formatted
	// string. ResultError embeds ProcessError, so errors.As for ProcessError
	// does NOT match it — handle it first so the structured fields land in
	// both the log line and the returned error text.
	var resultErr *claude.ResultError
	if errors.As(err, &resultErr) {
		slog.Error("claude result error",
			"path", prefix,
			"subtype", resultErr.Subtype,
			"api_error_status", resultErr.APIErrorStatus,
			"terminal_reason", resultErr.TerminalReason,
			"session_id", resultErr.SessionID,
			"errors", resultErr.Errors,
		)
		return fmt.Errorf("%s: %w (subtype=%s api_status=%d terminal_reason=%s)",
			prefix, err, resultErr.Subtype, resultErr.APIErrorStatus, resultErr.TerminalReason)
	}

	var processErr *claude.ProcessError
	if errors.As(err, &processErr) && processErr.Stderr != "" {
		return fmt.Errorf("%s: %w\nstderr: %s", prefix, err, processErr.Stderr)
	}

	// Explicit drain: if any stderr callbacks are in flight (signalled but
	// not yet consumed), wait briefly for them to settle. The common case
	// (no stderr output) hits the default branch and returns immediately —
	// no delay at all. When signals ARE pending, drain them all within a
	// short bounded window (50ms) so we capture the stderr without the old
	// 200ms fixed sleep.
	drainPendingStderrSignals(stderrSig)

	stderrMu.Lock()
	captured := strings.Join(*stderrLines, "\n")
	stderrMu.Unlock()

	if captured != "" {
		return fmt.Errorf("%s: %w\nstderr: %s", prefix, err, captured)
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

// drainPendingStderrSignals consumes any buffered stderr callback signals.
// It first does a non-blocking drain (common case: nothing pending → return
// immediately). If at least one signal is pending, it enters a bounded drain
// loop with a 50ms ceiling so trailing callbacks have time to fire without
// blocking the error path for the full window when there's nothing to wait for.
func drainPendingStderrSignals(sig <-chan struct{}) {
	// Fast path: non-blocking check. If nothing is pending, return immediately
	// (covers the common case where the error didn't come from stderr output).
	select {
	case <-sig:
		// At least one signal pending — fall through to the bounded drain.
	default:
		return
	}
	// Bounded drain: consume remaining signals for up to 50ms so trailing
	// callbacks (if any) have time to land. This replaces the old fixed
	// 200ms sleep with a worst-case 50ms wait that only triggers when
	// stderr IS being produced.
	deadline := time.NewTimer(50 * time.Millisecond)
	defer deadline.Stop()
	for {
		select {
		case <-sig:
			// Drained one; keep going in case more are in flight.
		case <-deadline.C:
			return
		}
	}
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
