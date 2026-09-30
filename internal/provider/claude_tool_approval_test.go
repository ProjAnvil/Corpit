package provider

// claude_tool_approval_test.go — per-call ToolApprovalCallback contract: the
// scheduler injects a room-scoped approval callback per turn; while the
// provider runs in supervised mode, QuerySync/QueryStream must rebuild the
// SDK CanUseTool wrapper from the per-call callback (replacing the boot-time
// provider-level callback). In non-supervised modes the CLI never consults
// CanUseTool, so the per-call value must NOT be wired.

import (
	"context"
	"sync/atomic"
	"testing"

	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// supervisedProvider builds a Claude provider in supervised mode with a
// boot-time (provider-level) approval callback that counts invocations.
func supervisedProvider(t *testing.T) (*ClaudeProvider, *int32) {
	t.Helper()
	var bootCalls int32
	opts := hookTestOpts()
	opts.PermissionMode = "supervised"
	opts.ToolApprovalCallback = func(string, map[string]any) (bool, error) {
		atomic.AddInt32(&bootCalls, 1)
		return false, nil // boot callback would DENY
	}
	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)
	return p.(*ClaudeProvider), &bootCalls
}

func TestQuerySync_PerCallToolApprovalCallback_WinsInSupervisedMode(t *testing.T) {
	p, bootCalls := supervisedProvider(t)

	var perCallCalls int32
	var sawCanUseTool int32
	mockQuerySyncFn(t, func(_ context.Context, _ any, o *claude.ClaudeAgentOptions) ([]claude.Message, error) {
		if o.CanUseTool != nil {
			atomic.StoreInt32(&sawCanUseTool, 1)
			res, err := o.CanUseTool("Bash", map[string]any{"command": "ls"}, claude.ToolPermissionContext{})
			require.NoError(t, err)
			// per-call callback allows → PermissionResultAllow, not a deny
			_, isDeny := res.(*claude.PermissionResultDeny)
			assert.False(t, isDeny, "per-call callback (allow) must drive the result")
		}
		return []claude.Message{}, nil
	})

	_, err := p.QuerySync(context.Background(), "hi", &QueryOptions{
		ToolApprovalCallback: func(string, map[string]any) (bool, error) {
			atomic.AddInt32(&perCallCalls, 1)
			return true, nil
		},
	})
	require.NoError(t, err)

	assert.Equal(t, int32(1), atomic.LoadInt32(&sawCanUseTool), "CanUseTool must be wired in supervised mode")
	assert.Equal(t, int32(1), atomic.LoadInt32(&perCallCalls),
		"per-call callback must be invoked through the rebuilt CanUseTool")
	assert.Equal(t, int32(0), atomic.LoadInt32(bootCalls),
		"boot-time provider-level callback must be replaced for this call")
}

func TestQueryStream_PerCallToolApprovalCallback_WinsInSupervisedMode(t *testing.T) {
	p, bootCalls := supervisedProvider(t)

	var perCallCalls int32
	var sawCanUseTool int32
	mockQueryFn(t, func(_ context.Context, _ any, o *claude.ClaudeAgentOptions) (<-chan claude.Message, <-chan error) {
		if o.CanUseTool != nil {
			atomic.StoreInt32(&sawCanUseTool, 1)
			res, err := o.CanUseTool("Bash", nil, claude.ToolPermissionContext{})
			require.NoError(t, err)
			_, isDeny := res.(*claude.PermissionResultDeny)
			assert.False(t, isDeny, "per-call callback (allow) must drive the result")
		}
		msgs := make(chan claude.Message)
		close(msgs)
		errs := make(chan error)
		close(errs)
		return msgs, errs
	})

	_, err := p.QueryStream(context.Background(), "hi", &QueryOptions{
		ToolApprovalCallback: func(string, map[string]any) (bool, error) {
			atomic.AddInt32(&perCallCalls, 1)
			return true, nil
		},
	}, func(string) {})
	require.NoError(t, err)

	assert.Equal(t, int32(1), atomic.LoadInt32(&sawCanUseTool), "CanUseTool must be wired in supervised mode")
	assert.Equal(t, int32(1), atomic.LoadInt32(&perCallCalls),
		"per-call callback must be invoked through the rebuilt CanUseTool (stream path)")
	assert.Equal(t, int32(0), atomic.LoadInt32(bootCalls),
		"boot-time provider-level callback must be replaced for this call (stream path)")
}

// In restricted (non-supervised) mode the CLI never consults CanUseTool, so a
// stray per-call callback must not be wired into the SDK options.
func TestQuerySync_PerCallToolApprovalCallback_IgnoredWhenNotSupervised(t *testing.T) {
	opts := hookTestOpts()
	opts.PermissionMode = "restricted"
	p, err := NewClaudeProvider(hookTestTools(), opts)
	require.NoError(t, err)

	var sawCanUseTool int32
	mockQuerySyncFn(t, func(_ context.Context, _ any, o *claude.ClaudeAgentOptions) ([]claude.Message, error) {
		if o.CanUseTool != nil {
			atomic.StoreInt32(&sawCanUseTool, 1)
		}
		return []claude.Message{}, nil
	})

	_, err = p.QuerySync(context.Background(), "hi", &QueryOptions{
		ToolApprovalCallback: func(string, map[string]any) (bool, error) { return true, nil },
	})
	require.NoError(t, err)
	assert.Equal(t, int32(0), atomic.LoadInt32(&sawCanUseTool),
		"per-call ToolApprovalCallback must be ignored outside supervised mode")
}

// Without a per-call callback, supervised providers keep the boot-time wiring
// (the no-room fallback path: topic_tracker, sandbox enforcer).
func TestQuerySync_BootCallbackKeptWithoutPerCallOverride(t *testing.T) {
	p, bootCalls := supervisedProvider(t)

	var sawCanUseTool int32
	mockQuerySyncFn(t, func(_ context.Context, _ any, o *claude.ClaudeAgentOptions) ([]claude.Message, error) {
		if o.CanUseTool != nil {
			atomic.StoreInt32(&sawCanUseTool, 1)
			_, err := o.CanUseTool("Bash", nil, claude.ToolPermissionContext{})
			require.NoError(t, err)
		}
		return []claude.Message{}, nil
	})

	_, err := p.QuerySync(context.Background(), "hi", nil)
	require.NoError(t, err)
	assert.Equal(t, int32(1), atomic.LoadInt32(&sawCanUseTool))
	assert.Equal(t, int32(1), atomic.LoadInt32(bootCalls),
		"boot-time callback must stay active when no per-call override is supplied")
}
