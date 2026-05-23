package provider_test

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func baseToolModeOpts() *provider.QueryOptions {
	return &provider.QueryOptions{
		SystemPrompt: "test",
		Model:        "sonnet",
		MaxTurns:     5,
		WorkingDir:   "/tmp",
		AllowedTools: []string{"corpit_whoami", "corpit_send_message"},
	}
}

func twoTools() []provider.ToolDefinition {
	return []provider.ToolDefinition{
		{Name: "corpit_whoami", Description: "who am i", InputSchema: map[string]any{"type": "object"}},
		{Name: "corpit_send_message", Description: "send msg", InputSchema: map[string]any{"type": "object"}},
	}
}

func TestClaudeProvider_RestrictedMode_Default(t *testing.T) {
	opts := baseToolModeOpts()
	p, err := provider.NewClaudeProvider(twoTools(), opts)
	require.NoError(t, err)

	cp := p.(*provider.ClaudeProvider)
	allowed := cp.AllowedTools()

	assert.Contains(t, allowed, "Read")
	assert.Contains(t, allowed, "Write")
	assert.Contains(t, allowed, "Edit")
	assert.Contains(t, allowed, "Bash")
	assert.Contains(t, allowed, "corpit_whoami")
	assert.Contains(t, allowed, "corpit_send_message")
	assert.Contains(t, allowed, "mcp__corp__corpit_whoami")
	assert.Contains(t, allowed, "mcp__corp__corpit_send_message")
	assert.Len(t, allowed, 8)
}

func TestClaudeProvider_RestrictedMode_Explicit(t *testing.T) {
	opts := baseToolModeOpts()
	opts.ToolMode = "restricted"
	p, err := provider.NewClaudeProvider(twoTools(), opts)
	require.NoError(t, err)

	cp := p.(*provider.ClaudeProvider)
	allowed := cp.AllowedTools()

	assert.Contains(t, allowed, "Read")
	assert.Contains(t, allowed, "Write")
	assert.Contains(t, allowed, "Edit")
	assert.Contains(t, allowed, "Bash")
	assert.Contains(t, allowed, "mcp__corp__corpit_whoami")
}

func TestClaudeProvider_RestrictedMode_DisableSomeBuiltins(t *testing.T) {
	opts := baseToolModeOpts()
	opts.ToolMode = "restricted"
	opts.DisabledBuiltinTools = []string{"Bash", "Write"}

	p, err := provider.NewClaudeProvider(twoTools(), opts)
	require.NoError(t, err)

	cp := p.(*provider.ClaudeProvider)
	allowed := cp.AllowedTools()

	assert.Contains(t, allowed, "Read")
	assert.Contains(t, allowed, "Edit")
	assert.NotContains(t, allowed, "Bash")
	assert.NotContains(t, allowed, "Write")
	assert.Contains(t, allowed, "corpit_whoami")
	assert.Contains(t, allowed, "mcp__corp__corpit_whoami")
}

func TestClaudeProvider_RestrictedMode_DisableAllBuiltins(t *testing.T) {
	opts := baseToolModeOpts()
	opts.ToolMode = "restricted"
	opts.DisabledBuiltinTools = []string{"Read", "Write", "Edit", "Bash"}

	p, err := provider.NewClaudeProvider(twoTools(), opts)
	require.NoError(t, err)

	cp := p.(*provider.ClaudeProvider)
	allowed := cp.AllowedTools()

	assert.NotContains(t, allowed, "Read")
	assert.NotContains(t, allowed, "Write")
	assert.NotContains(t, allowed, "Edit")
	assert.NotContains(t, allowed, "Bash")
	assert.Contains(t, allowed, "corpit_whoami")
	assert.Contains(t, allowed, "mcp__corp__corpit_send_message")
	assert.Len(t, allowed, 4)
}

func TestClaudeProvider_OpenMode(t *testing.T) {
	opts := baseToolModeOpts()
	opts.ToolMode = "open"

	p, err := provider.NewClaudeProvider(twoTools(), opts)
	require.NoError(t, err)

	cp := p.(*provider.ClaudeProvider)
	allowed := cp.AllowedTools()

	assert.Nil(t, allowed)
}

func TestClaudeProvider_OpenMode_NoTools(t *testing.T) {
	opts := &provider.QueryOptions{
		SystemPrompt: "test",
		Model:        "sonnet",
		MaxTurns:     1,
		WorkingDir:   "/tmp",
		ToolMode:     "open",
	}

	p, err := provider.NewClaudeProvider(nil, opts)
	require.NoError(t, err)

	cp := p.(*provider.ClaudeProvider)
	assert.Nil(t, cp.AllowedTools())
}

func TestClaudeProvider_RestrictedMode_NoMCPTools(t *testing.T) {
	opts := &provider.QueryOptions{
		SystemPrompt: "test",
		Model:        "sonnet",
		MaxTurns:     1,
		WorkingDir:   "/tmp",
		ToolMode:     "restricted",
	}

	p, err := provider.NewClaudeProvider(nil, opts)
	require.NoError(t, err)

	cp := p.(*provider.ClaudeProvider)
	allowed := cp.AllowedTools()

	assert.Contains(t, allowed, "Read")
	assert.Contains(t, allowed, "Write")
	assert.Contains(t, allowed, "Edit")
	assert.Contains(t, allowed, "Bash")
	assert.Len(t, allowed, 4)
}

func TestClaudeProvider_PermissionMode_RestrictedUsesAcceptEdits(t *testing.T) {
	opts := baseToolModeOpts()
	opts.ToolMode = "restricted"
	p, err := provider.NewClaudeProvider(twoTools(), opts)
	require.NoError(t, err)

	cp := p.(*provider.ClaudeProvider)
	assert.Equal(t, "acceptEdits", cp.PermissionMode())
}

func TestClaudeProvider_PermissionMode_DefaultUsesAcceptEdits(t *testing.T) {
	opts := baseToolModeOpts()
	// ToolMode empty → defaults to restricted behavior
	p, err := provider.NewClaudeProvider(twoTools(), opts)
	require.NoError(t, err)

	cp := p.(*provider.ClaudeProvider)
	assert.Equal(t, "acceptEdits", cp.PermissionMode())
}

func TestClaudeProvider_PermissionMode_OpenUsesAcceptEdits(t *testing.T) {
	opts := baseToolModeOpts()
	opts.ToolMode = "open"
	p, err := provider.NewClaudeProvider(twoTools(), opts)
	require.NoError(t, err)

	cp := p.(*provider.ClaudeProvider)
	// Even in open mode, we always use acceptEdits for safety.
	// BypassPermissions was removed to prevent unrestricted file access.
	assert.Equal(t, "acceptEdits", cp.PermissionMode())
}
