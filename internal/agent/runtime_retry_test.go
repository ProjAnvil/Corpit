package agent_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// optsCapturingProvider is a mockProvider variant that captures the
// QueryOptions passed to QuerySync, so DSN_30 retry-callback tests can assert
// the runtime forwarded the per-call OnRetry to the provider.
type optsCapturingProvider struct {
	msgs    []provider.ProviderMessage
	err     error
	gotOpts atomic.Pointer[provider.QueryOptions]
}

func (m *optsCapturingProvider) Name() string                 { return "opts-capture" }
func (m *optsCapturingProvider) Ping(_ context.Context) error { return nil }
func (m *optsCapturingProvider) SupportsTools() bool          { return false }
func (m *optsCapturingProvider) Close() error                 { return nil }
func (m *optsCapturingProvider) QuerySync(_ context.Context, _ string, opts *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	m.gotOpts.Store(opts)
	return m.msgs, m.err
}

// TestSetRetryCallback_PropagatedToProvider asserts the per-call OnRetry
// callback set via SetRetryCallback is forwarded to the provider through
// QueryOptions (DSN_30 §5.2.1).
func TestSetRetryCallback_PropagatedToProvider(t *testing.T) {
	prov := &optsCapturingProvider{
		msgs: []provider.ProviderMessage{
			{Role: provider.RoleAssistant, Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: "ok"},
			}},
		},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	var calls int32
	cb := provider.RetryCallback(func(_, _ int, _ error, _ bool) {
		atomic.AddInt32(&calls, 1)
	})
	rt.SetRetryCallback(cb)
	_, err := rt.Chat(context.Background(), "hi")
	require.NoError(t, err)

	opts := prov.gotOpts.Load()
	require.NotNil(t, opts, "QueryOptions must be passed when callback is set")
	require.NotNil(t, opts.OnRetry, "OnRetry must be forwarded to provider")
	// The forwarded OnRetry wraps the original cb; invoking it should fire cb.
	opts.OnRetry(1, 3, errors.New("trigger"), true)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls),
		"forwarded OnRetry must invoke the original callback")
}

// TestSetRetryCallback_NilClearsCallback asserts calling SetRetryCallback(nil)
// after a non-nil callback restores the nil-opts behavior (DSN_30 §5.2.1).
// This guards scheduler defer cleanup leaking a stale callback into the next
// invocation.
func TestSetRetryCallback_NilClearsCallback(t *testing.T) {
	prov := &optsCapturingProvider{
		msgs: []provider.ProviderMessage{
			{Role: provider.RoleAssistant, Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: "ok"},
			}},
		},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	rt.SetRetryCallback(func(_, _ int, _ error, _ bool) {})
	rt.SetRetryCallback(nil) // clear

	_, err := rt.Chat(context.Background(), "hi")
	require.NoError(t, err)

	opts := prov.gotOpts.Load()
	assert.Nil(t, opts,
		"buildQueryOptions must return nil after SetRetryCallback(nil); a leak would corrupt the next call")
}

// TestSetRetryCallback_DefaultNilOptsWhenUnset asserts the runtime forwards
// nil opts to the provider when no callback is set (preserves the pre-DSN_30
// calling convention; providers handle nil opts as no-op).
func TestSetRetryCallback_DefaultNilOptsWhenUnset(t *testing.T) {
	prov := &optsCapturingProvider{
		msgs: []provider.ProviderMessage{
			{Role: provider.RoleAssistant, Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: "ok"},
			}},
		},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	_, err := rt.Chat(context.Background(), "hi")
	require.NoError(t, err)

	opts := prov.gotOpts.Load()
	assert.Nil(t, opts,
		"runtime must forward nil opts when no callback is set (pre-DSN_30 convention)")
}
