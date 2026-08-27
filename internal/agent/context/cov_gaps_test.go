package ctxasm

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests here close small gaps left by the main suite: logger options,
// estimator fallbacks, and budget helper edge cases.

func TestWithLogger_AppliesLogger(t *testing.T) {
	l := slog.Default()
	a := NewContextAssembler(nil, nil, nil, TokenBudget{}, WithLogger(l))
	require.NotNil(t, a)
	// nil must be ignored (keeps default) without panicking.
	a2 := NewContextAssembler(nil, nil, nil, TokenBudget{}, WithLogger(nil))
	require.NotNil(t, a2)
}

func TestWithMemorySelectorLogger_AppliesLogger(t *testing.T) {
	s := NewMemorySelector(nil, NewCharsEstimator(), WithMemorySelectorLogger(slog.Default()))
	require.NotNil(t, s)
	s2 := NewMemorySelector(nil, NewCharsEstimator(), WithMemorySelectorLogger(nil))
	require.NotNil(t, s2)
}

func TestNewTiktokenEstimator_LoadsOrErrors(t *testing.T) {
	est, err := NewTiktokenEstimator()
	if err != nil {
		// Offline sandbox: constructor must return a usable error.
		assert.Nil(t, est)
		return
	}
	require.NotNil(t, est)
	assert.Greater(t, est.Estimate("hello world"), 0)
}

func TestNewDefaultEstimator_AlwaysUsable(t *testing.T) {
	est := NewDefaultEstimator()
	require.NotNil(t, est)
	assert.Greater(t, est.Estimate("hello world"), 0)
}

func TestRatioToInt_EdgeCases(t *testing.T) {
	assert.Zero(t, ratioToInt(0, 0.5), "non-positive total → 0")
	assert.Zero(t, ratioToInt(100, 0), "non-positive ratio → 0")
	assert.Zero(t, ratioToInt(100, -1), "negative ratio → 0")
	assert.Equal(t, 50, ratioToInt(100, 0.5))
}

func TestCharsEstimatorEstimate(t *testing.T) {
	est := NewCharsEstimator()
	assert.Equal(t, 0, est.Estimate(""))
	assert.Greater(t, est.Estimate("abcd"), 0)
}

func TestMemorySelectorNilManagerReturnsEmpty(t *testing.T) {
	s := NewMemorySelector(nil, NewCharsEstimator())
	hits, err := s.Select(context.Background(), MemorySelectRequest{AgentID: "a", Query: "q"}, 100)
	require.NoError(t, err)
	assert.Empty(t, hits)
}

func TestWithCompactorLogger_AppliesLogger(t *testing.T) {
	c := NewConversationCompactor(NewCharsEstimator(), nil, WithCompactorLogger(slog.Default()))
	require.NotNil(t, c)
	c2 := NewConversationCompactor(NewCharsEstimator(), nil, WithCompactorLogger(nil))
	require.NotNil(t, c2)
}
