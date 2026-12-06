package agent_test

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// decidingMock implements ReplyDecider behind the plain AIProvider surface.
type decidingMock struct {
	mockProvider
	decision *provider.ReplyDecision
}

func (m *decidingMock) DecideReply(_ context.Context, _ *provider.DecideContext) (*provider.ReplyDecision, error) {
	return m.decision, nil
}

func TestDecideReplySeesThroughLoggingWrapper(t *testing.T) {
	inner := &decidingMock{
		mockProvider: mockProvider{},
		decision:     &provider.ReplyDecision{Reply: true, Reason: "wrapped capability"},
	}
	wrapped := provider.NewLoggingProvider(inner, discardLogger())
	rt := agent.NewRuntime(makeTestProfile(), wrapped, nil)

	dec, ok, err := rt.DecideReply(context.Background(), &provider.DecideContext{TriggerMessage: "hi"})
	require.NoError(t, err)
	assert.True(t, ok, "Unwrap chain must surface the inner provider's decide stage")
	require.NotNil(t, dec)
	assert.True(t, dec.Reply)
	assert.Equal(t, "wrapped capability", dec.Reason)
}

func TestDecideReplyUnwrapChainStopsAtPlainProvider(t *testing.T) {
	// Plain mock has no ReplyDecider and no Unwrap → ok=false (no decide
	// stage), never an error.
	rt := agent.NewRuntime(makeTestProfile(), &mockProvider{}, nil)
	dec, ok, err := rt.DecideReply(context.Background(), &provider.DecideContext{TriggerMessage: "hi"})
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Nil(t, dec)
}
