package agent_test

// runtime_tool_approval_test.go — mirrors runtime_retry_test.go: the scheduler
// injects a per-call ToolApprovalCallback (room-scoped approval routing) via
// SetToolApprovalCallback before Chat/ChatStream, the runtime forwards it to
// the provider through QueryOptions, and defer-cleanup restores the nil-opts
// convention.

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetToolApprovalCallback_PropagatedToProvider(t *testing.T) {
	prov := &optsCapturingProvider{
		msgs: []provider.ProviderMessage{
			{Role: provider.RoleAssistant, Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: "ok"},
			}},
		},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	var calls int32
	rt.SetToolApprovalCallback(func(toolName string, _ map[string]any) (bool, error) {
		if toolName == "Bash" {
			calls++
		}
		return true, nil
	})
	_, err := rt.Chat(context.Background(), "hi")
	require.NoError(t, err)

	opts := prov.gotOpts.Load()
	require.NotNil(t, opts, "QueryOptions must be passed when callback is set")
	require.NotNil(t, opts.ToolApprovalCallback, "ToolApprovalCallback must be forwarded to provider")
	allow, err := opts.ToolApprovalCallback("Bash", nil)
	require.NoError(t, err)
	assert.True(t, allow)
	assert.Equal(t, int32(1), calls, "forwarded callback must invoke the original")
}

func TestSetToolApprovalCallback_NilClearsCallback(t *testing.T) {
	prov := &optsCapturingProvider{
		msgs: []provider.ProviderMessage{
			{Role: provider.RoleAssistant, Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: "ok"},
			}},
		},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	rt.SetToolApprovalCallback(func(string, map[string]any) (bool, error) { return false, nil })
	rt.SetToolApprovalCallback(nil) // clear — scheduler defer cleanup

	_, err := rt.Chat(context.Background(), "hi")
	require.NoError(t, err)

	opts := prov.gotOpts.Load()
	assert.Nil(t, opts,
		"buildQueryOptions must return nil after SetToolApprovalCallback(nil); a leak would corrupt the next call")
}

// Both per-call hooks (retry + tool approval) can be active on the same turn;
// each must survive in the forwarded QueryOptions.
func TestSetToolApprovalCallback_CoexistsWithRetryCallback(t *testing.T) {
	prov := &optsCapturingProvider{
		msgs: []provider.ProviderMessage{
			{Role: provider.RoleAssistant, Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: "ok"},
			}},
		},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	rt.SetRetryCallback(func(int, int, error, bool) {})
	rt.SetToolApprovalCallback(func(string, map[string]any) (bool, error) { return true, nil })

	_, err := rt.Chat(context.Background(), "hi")
	require.NoError(t, err)

	opts := prov.gotOpts.Load()
	require.NotNil(t, opts)
	assert.NotNil(t, opts.OnRetry, "OnRetry must still be forwarded when tool approval is set")
	assert.NotNil(t, opts.ToolApprovalCallback, "ToolApprovalCallback must be forwarded when retry is set")
}

// Setting only the tool-approval callback must produce non-nil opts even with
// no retry callback set.
func TestSetToolApprovalCallback_AloneProducesOpts(t *testing.T) {
	prov := &optsCapturingProvider{
		msgs: []provider.ProviderMessage{
			{Role: provider.RoleAssistant, Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: "ok"},
			}},
		},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	rt.SetToolApprovalCallback(func(string, map[string]any) (bool, error) { return true, nil })
	_, err := rt.Chat(context.Background(), "hi")
	require.NoError(t, err)

	opts := prov.gotOpts.Load()
	require.NotNil(t, opts)
	assert.NotNil(t, opts.ToolApprovalCallback)
	assert.Nil(t, opts.OnRetry, "OnRetry must stay nil when never set")
}
