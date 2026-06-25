package provider

import (
	"context"
	"testing"

	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeEnforcer is a test double for ToolSandboxEnforcer that returns a
// canned denyReason / audited pair, recording the last invocation.
type fakeEnforcer struct {
	denyReason string
	audited    bool
	lastTool   string
	lastInput  map[string]any
}

func (f *fakeEnforcer) EvaluateTool(_ context.Context, toolName string, toolInput map[string]any) (string, bool) {
	f.lastTool = toolName
	f.lastInput = toolInput
	return f.denyReason, f.audited
}

// hookTestOpts / hookTestTools are local helpers (this white-box test file
// lives in package provider, so it cannot reuse the provider_test helpers).
func hookTestOpts() *QueryOptions {
	return &QueryOptions{
		SystemPrompt: "test",
		Model:        "sonnet",
		MaxTurns:     5,
		WorkingDir:   "/tmp",
		AllowedTools: []string{"corpit_whoami"},
	}
}

func hookTestTools() []ToolDefinition {
	return []ToolDefinition{
		{Name: "corpit_whoami", Description: "who am i", InputSchema: map[string]any{"type": "object"}},
	}
}

// AC10: when SandboxEnforcer is nil, no hooks are wired (backward compatible).
func TestNewClaudeProvider_NoEnforcer_NoHooks(t *testing.T) {
	opts := hookTestOpts()
	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)

	cp := p.(*ClaudeProvider)
	assert.Nil(t, cp.opts.Hooks, "no hooks should be wired when SandboxEnforcer is nil")
}

// When an enforcer is provided, a PreToolUse hook is wired with the expected matcher.
func TestNewClaudeProvider_WithEnforcer_WiresPreToolUseHook(t *testing.T) {
	opts := hookTestOpts()
	opts.SandboxEnforcer = &fakeEnforcer{denyReason: ""}

	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)

	cp := p.(*ClaudeProvider)
	require.NotNil(t, cp.opts.Hooks, "PreToolUse hook should be wired when enforcer is set")

	matchers, ok := cp.opts.Hooks[claude.HookEventPreToolUse]
	require.True(t, ok, "should register a PreToolUse hook")
	require.Len(t, matchers, 1)
	assert.Equal(t, "Bash|Write|Edit|Read", matchers[0].Matcher)
	require.Len(t, matchers[0].Hooks, 1)
	assert.NotZero(t, matchers[0].Timeout, "hook timeout should be set")
}

// A deny reason is translated into a permissionDecision "deny" hook output.
func TestPreToolUseHookCallback_DenyTranslation(t *testing.T) {
	fe := &fakeEnforcer{denyReason: "dangerous command blocked"}
	opts := hookTestOpts()
	opts.SandboxEnforcer = fe

	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)
	cp := p.(*ClaudeProvider)

	cb := cp.opts.Hooks[claude.HookEventPreToolUse][0].Hooks[0]
	out, err := cb(claude.HookInput{
		ToolName:  "Bash",
		ToolInput: map[string]any{"command": "rm -rf /"},
	}, "tool-use-1", claude.HookContext{})
	require.NoError(t, err)

	require.NotNil(t, out.HookSpecificOutput)
	assert.Equal(t, "PreToolUse", out.HookSpecificOutput["hookEventName"])
	assert.Equal(t, "deny", out.HookSpecificOutput["permissionDecision"])
	assert.Contains(t, out.HookSpecificOutput["permissionDecisionReason"], "dangerous command blocked")
	assert.Contains(t, out.HookSpecificOutput["permissionDecisionReason"], "sandbox:")

	// The enforcer received the right tool/input.
	assert.Equal(t, "Bash", fe.lastTool)
	assert.Equal(t, "rm -rf /", fe.lastInput["command"])
}

// An allow (empty reason) produces an empty hook output — CLI continues.
func TestPreToolUseHookCallback_AllowTranslation(t *testing.T) {
	fe := &fakeEnforcer{denyReason: ""}
	opts := hookTestOpts()
	opts.SandboxEnforcer = fe

	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)
	cp := p.(*ClaudeProvider)

	cb := cp.opts.Hooks[claude.HookEventPreToolUse][0].Hooks[0]
	out, err := cb(claude.HookInput{
		ToolName:  "Bash",
		ToolInput: map[string]any{"command": "go test ./..."},
	}, "tool-use-2", claude.HookContext{})
	require.NoError(t, err)

	assert.Nil(t, out.HookSpecificOutput, "allow should produce no deny payload")
}
