package provider

// claude_permode_test.go — DSN_26 I5: verify the three-tier → SDK
// PermissionMode mapping and the hook Timeout bump to 5min30s.

import (
	"testing"
	"time"

	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Three tiers map to the correct SDK PermissionMode constants (DSN_26 §4).
func TestNewClaudeProvider_ThreeTierPermissionModeMapping(t *testing.T) {
	cases := []struct {
		name     string
		tier     string
		wantMode claude.PermissionMode
	}{
		{"restricted → AcceptEdits", "restricted", claude.PermissionModeAcceptEdits},
		{"open → BypassPermissions", "open", claude.PermissionModeBypassPermissions},
		{"supervised → Default", "supervised", claude.PermissionModeDefault},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := hookTestOpts()
			opts.PermissionMode = tc.tier

			p, err := NewClaudeProvider(hookTestTools(), opts)
			require.NoError(t, err)
			cp := p.(*ClaudeProvider)

			assert.Equal(t, string(tc.wantMode), string(cp.opts.PermissionMode),
				"tier %q must map to SDK %q", tc.tier, tc.wantMode)
		})
	}
}

// Legacy/unknown tier values default to AcceptEdits (the safe restricted-tier
// behavior). In production the engine resolves these upstream via
// ResolvePermissionMode; this test confirms the provider is defensive if a raw
// value ever leaks through.
func TestNewClaudeProvider_UnknownPermissionModeDefaultsToAcceptEdits(t *testing.T) {
	opts := hookTestOpts()
	opts.PermissionMode = "yolo"

	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)
	cp := p.(*ClaudeProvider)
	assert.Equal(t, string(claude.PermissionModeAcceptEdits), string(cp.opts.PermissionMode))
}

// The PreToolUse hook CLI-side Timeout must be 5min30s (≥ the 5min Ask-loop
// budget + buffer, DSN_26 §6.4). Spike-2 verified the CLI honors this value.
func TestNewClaudeProvider_HookTimeoutIsFiveThirty(t *testing.T) {
	opts := hookTestOpts()
	opts.SandboxEnforcer = &fakeEnforcer{}

	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)
	cp := p.(*ClaudeProvider)

	require.NotNil(t, cp.opts.Hooks)
	matchers := cp.opts.Hooks[claude.HookEventPreToolUse]
	require.Len(t, matchers, 1)
	want := 5*time.Minute + 30*time.Second
	assert.Equal(t, want, matchers[0].Timeout,
		"hook Timeout must be 5min30s to cover the Ask loop (got %v)", matchers[0].Timeout)
}

// The hook Timeout is 5min30s regardless of tier (all tiers can hit the Ask
// loop on out-of-bounds).
func TestNewClaudeProvider_HookTimeoutConsistentAcrossTiers(t *testing.T) {
	for _, tier := range []string{"restricted", "open", "supervised"} {
		tier := tier
		t.Run(tier, func(t *testing.T) {
			opts := hookTestOpts()
			opts.PermissionMode = tier
			opts.SandboxEnforcer = &fakeEnforcer{}

			p, err := NewClaudeProvider(hookTestTools(), opts)
			require.NoError(t, err)
			cp := p.(*ClaudeProvider)
			require.NotNil(t, cp.opts.Hooks)
			m := cp.opts.Hooks[claude.HookEventPreToolUse][0]
			assert.Equal(t, 5*time.Minute+30*time.Second, m.Timeout)
		})
	}
}
