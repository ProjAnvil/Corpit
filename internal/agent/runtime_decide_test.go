package agent_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests for Runtime.DecideReply (runtime.go): the runtime type-asserts its
// provider to provider.ReplyDecider and only then runs the backend's explicit
// decide stage. Providers without a decide stage (Claude SDK, direct-API
// backends) must yield ok=false so schedulers fall back to their own gating.

// replyDeciderFakeProvider implements provider.AIProvider AND
// provider.ReplyDecider, standing in for LangChainProvider.
type replyDeciderFakeProvider struct {
	dec *provider.ReplyDecision
	err error
}

func (f *replyDeciderFakeProvider) Name() string               { return "fake-decider" }
func (f *replyDeciderFakeProvider) Ping(context.Context) error { return nil }
func (f *replyDeciderFakeProvider) SupportsTools() bool        { return false }
func (f *replyDeciderFakeProvider) Close() error               { return nil }
func (f *replyDeciderFakeProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, nil
}
func (f *replyDeciderFakeProvider) DecideReply(_ context.Context, _ *provider.DecideContext) (*provider.ReplyDecision, error) {
	return f.dec, f.err
}

// plainFakeProvider implements provider.AIProvider only — no decide stage.
type plainFakeProvider struct{}

func (f *plainFakeProvider) Name() string               { return "fake-plain" }
func (f *plainFakeProvider) Ping(context.Context) error { return nil }
func (f *plainFakeProvider) SupportsTools() bool        { return false }
func (f *plainFakeProvider) Close() error               { return nil }
func (f *plainFakeProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, nil
}

// TestRuntimeDecideReply_ProviderWithoutDecideStage covers the ok=false
// branch: a provider not implementing ReplyDecider must return (nil, false,
// nil) so the caller falls back to the legacy monologue / [PASS] protocol.
func TestRuntimeDecideReply_ProviderWithoutDecideStage(t *testing.T) {
	t.Parallel()
	rt := agent.NewRuntime(agent.Profile{ID: "a1", Name: "plain"}, &plainFakeProvider{}, nil)

	dec, ok, err := rt.DecideReply(context.Background(), &provider.DecideContext{})
	require.NoError(t, err)
	assert.False(t, ok, "provider without ReplyDecider must yield ok=false")
	assert.Nil(t, dec)
}

// TestRuntimeDecideReply_DecisionReturned covers the happy path: the
// provider's decision is passed through with ok=true.
func TestRuntimeDecideReply_DecisionReturned(t *testing.T) {
	t.Parallel()
	want := &provider.ReplyDecision{Reply: true, Reason: "relevant", Thinking: "t"}
	rt := agent.NewRuntime(agent.Profile{ID: "a1", Name: "decider"},
		&replyDeciderFakeProvider{dec: want}, nil)

	dec, ok, err := rt.DecideReply(context.Background(), &provider.DecideContext{})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Same(t, want, dec)
}

// TestRuntimeDecideReply_ErrorPropagated covers the failure path: a
// construction-level decide-stage error propagates alongside ok=true so the
// caller can apply its own fallback policy.
func TestRuntimeDecideReply_ErrorPropagated(t *testing.T) {
	t.Parallel()
	rt := agent.NewRuntime(agent.Profile{ID: "a1", Name: "decider"},
		&replyDeciderFakeProvider{err: assert.AnError}, nil)

	dec, ok, err := rt.DecideReply(context.Background(), &provider.DecideContext{})
	assert.True(t, ok, "ok reports interface support, not decision success")
	require.ErrorIs(t, err, assert.AnError)
	assert.Nil(t, dec)
}
