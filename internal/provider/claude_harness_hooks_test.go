package provider

import (
	"context"
	"testing"

	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- harness ②③ hook wiring ---

// Harness callbacks alone (no sandbox enforcer) still wire their hooks.
func TestNewClaudeProvider_HarnessCallbacks_WireHooks(t *testing.T) {
	opts := hookTestOpts()
	opts.StopValidator = func(context.Context) string { return "" }
	opts.PostToolObserver = func(context.Context, string, map[string]any, any) {}
	opts.CompactContextProvider = func(context.Context) string { return "" }

	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)

	cp := p.(*ClaudeProvider)
	require.NotNil(t, cp.opts.Hooks)
	_, hasPre := cp.opts.Hooks[claude.HookEventPreToolUse]
	assert.False(t, hasPre, "no PreToolUse hook without an enforcer")
	require.Contains(t, cp.opts.Hooks, claude.HookEventPostToolUse)
	require.Contains(t, cp.opts.Hooks, claude.HookEventStop)
	require.Contains(t, cp.opts.Hooks, claude.HookEventPreCompact)
}

// Stop hook: a non-empty validator reason blocks the stop with that reason.
func TestStopHook_BlocksWithReason(t *testing.T) {
	opts := hookTestOpts()
	opts.StopValidator = func(context.Context) string { return "产物缺失" }
	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)
	cb := p.(*ClaudeProvider).opts.Hooks[claude.HookEventStop][0].Hooks[0]

	out, err := cb(claude.HookInput{}, "", claude.HookContext{})
	require.NoError(t, err)
	assert.Equal(t, "block", out.Decision)
	assert.Equal(t, "产物缺失", out.Reason)
}

// Stop hook: empty reason allows the stop.
func TestStopHook_AllowsWhenValid(t *testing.T) {
	opts := hookTestOpts()
	opts.StopValidator = func(context.Context) string { return "" }
	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)
	cb := p.(*ClaudeProvider).opts.Hooks[claude.HookEventStop][0].Hooks[0]

	out, err := cb(claude.HookInput{}, "", claude.HookContext{})
	require.NoError(t, err)
	assert.Empty(t, out.Decision, "no block decision when validation passes")
}

// Stop hook: never blocks twice in a row (StopHookActive guard) so a
// persistently failing validation cannot loop the agent forever.
func TestStopHook_StopHookActiveGuard(t *testing.T) {
	opts := hookTestOpts()
	calls := 0
	opts.StopValidator = func(context.Context) string { calls++; return "still missing" }
	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)
	cb := p.(*ClaudeProvider).opts.Hooks[claude.HookEventStop][0].Hooks[0]

	out, err := cb(claude.HookInput{StopHookActive: true}, "", claude.HookContext{})
	require.NoError(t, err)
	assert.Empty(t, out.Decision)
	assert.Equal(t, 0, calls, "validator not invoked when the stop already followed a block")
}

// PostToolUse hook forwards tool name/input to the observer and never blocks.
func TestPostToolUseHook_Observes(t *testing.T) {
	opts := hookTestOpts()
	var gotTool string
	var gotInput map[string]any
	opts.PostToolObserver = func(_ context.Context, toolName string, toolInput map[string]any, _ any) {
		gotTool, gotInput = toolName, toolInput
	}
	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)
	matcher := p.(*ClaudeProvider).opts.Hooks[claude.HookEventPostToolUse][0]
	assert.Equal(t, "Write|Edit", matcher.Matcher)

	out, err := matcher.Hooks[0](claude.HookInput{
		ToolName:     "Write",
		ToolInput:    map[string]any{"file_path": "a.txt"},
		ToolResponse: "ok",
	}, "", claude.HookContext{})
	require.NoError(t, err)
	assert.Empty(t, out.Decision, "observer must never block")
	assert.True(t, out.SuppressOutput)
	assert.Equal(t, "Write", gotTool)
	assert.Equal(t, map[string]any{"file_path": "a.txt"}, gotInput)
}

// PreCompact hook injects the constraint text as additionalContext.
func TestPreCompactHook_InjectsContext(t *testing.T) {
	opts := hookTestOpts()
	opts.CompactContextProvider = func(context.Context) string { return "【工作范围约束】" }
	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)
	cb := p.(*ClaudeProvider).opts.Hooks[claude.HookEventPreCompact][0].Hooks[0]

	out, err := cb(claude.HookInput{Trigger: "auto"}, "", claude.HookContext{})
	require.NoError(t, err)
	require.NotNil(t, out.HookSpecificOutput)
	assert.Equal(t, "PreCompact", out.HookSpecificOutput["hookEventName"])
	assert.Equal(t, "【工作范围约束】", out.HookSpecificOutput["additionalContext"])
}
