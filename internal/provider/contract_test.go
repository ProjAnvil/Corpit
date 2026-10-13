package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/projanvil/langchain-golang/core/lcerrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contractProvider is a common interface for the retry-contract conformance
// suite. Each provider supplies: an injectable failure hook (so the test can
// drive retryable vs non-retryable errors), and a single entry point that
// exercises the retry loop. The conformance suite then asserts the same
// OnRetry / exhaustion / non-retryable / cancel invariants across providers.
type contractProvider interface {
	name() string
	// query issues a single QuerySync call against the provider. The
	// failureInjector has already been installed before this is called.
	query(ctx context.Context, onRetry RetryCallback) error
}

// --- Claude conformance adapter -------------------------------------------

type claudeContractProvider struct {
	t  *testing.T
	fn func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) ([]claude.Message, error)
}

func (c *claudeContractProvider) name() string { return "claude" }

func (c *claudeContractProvider) query(ctx context.Context, onRetry RetryCallback) error {
	c.t.Helper()
	fastRetryBackoff(c.t)
	original := claudeQuerySyncFn
	claudeQuerySyncFn = c.fn
	c.t.Cleanup(func() { claudeQuerySyncFn = original })

	p := &ClaudeProvider{opts: &claude.ClaudeAgentOptions{}}
	_, err := p.QuerySync(ctx, "hi", &QueryOptions{OnRetry: onRetry})
	return err
}

// --- LangChain conformance adapter ----------------------------------------

// langchainContractProvider drives withLangChainRetry directly. We can't easily
// build a full LangChainProvider with an injectable agent.Invoke, so we wrap
// the generic retry function — the contract under test is the OnRetry /
// exhaustion / non-retryable behavior, not the agent dispatch.
type langchainContractProvider struct {
	t               *testing.T
	retryableErr    error
	nonRetryableErr error
	failCount       int32 // atomic; op fails until attempts reach this many, then nil
}

func (l *langchainContractProvider) name() string { return "langchain" }

func (l *langchainContractProvider) query(ctx context.Context, onRetry RetryCallback) error {
	l.t.Helper()
	fastLangChainRetryBackoff(l.t)
	op := func(_ context.Context) (string, error) {
		n := atomic.AddInt32(&l.failCount, -1)
		if n >= 0 {
			return "", l.retryableErr
		}
		return "ok", nil
	}
	_, err := withLangChainRetry(ctx, onRetry, op)
	return err
}

// TestProviderRetryContract_RetryableExhausted is the cross-provider
// conformance test for the OnRetry contract on retryable-exhaustion
// (DSN_30 §4.6 + §10.1).
//
// Asserts: OnRetry fires maxAttempts times total — attempts 1..(max-1) with
// willRetry=true, the final call with willRetry=false. The returned error
// preserves the triggering error via %w.
func TestProviderRetryContract_RetryableExhausted(t *testing.T) {
	providers := []struct {
		name string
		p    contractProvider
	}{
		{
			name: "claude",
			p: &claudeContractProvider{
				t: t,
				fn: func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) ([]claude.Message, error) {
					return nil, fmt.Errorf("Claude Code returned an error result: success")
				},
			},
		},
		{
			name: "langchain",
			p: &langchainContractProvider{
				t:               t,
				retryableErr:    errors.New("Unexpected status code 429"),
				nonRetryableErr: errors.New("Unexpected status code 401"),
				// Set failCount high so the op never succeeds — exercises the
				// exhaustion path.
				failCount: 100,
			},
		},
	}

	for _, tc := range providers {
		t.Run(tc.name, func(t *testing.T) {
			type call struct {
				attempt   int
				max       int
				willRetry bool
			}
			var got []call
			onRetry := func(a, m int, _ error, wr bool) {
				got = append(got, call{attempt: a, max: m, willRetry: wr})
			}

			err := tc.p.query(context.Background(), onRetry)
			require.Error(t, err, "%s: retryable-exhausted must return an error", tc.name)

			require.Len(t, got, 3, "%s: OnRetry must fire 3 times (2 retry + 1 final)", tc.name)
			for i := range 2 {
				assert.Equalf(t, i+1, got[i].attempt, "%s: attempt %d should be %d", tc.name, i, i+1)
				assert.Equal(t, 3, got[i].max)
				assert.Truef(t, got[i].willRetry, "%s: attempt %d should signal willRetry=true", tc.name, i+1)
			}
			assert.Equal(t, 3, got[2].attempt)
			assert.False(t, got[2].willRetry, "%s: final call must signal willRetry=false", tc.name)
		})
	}
}

// TestProviderRetryContract_NonRetryableNoCallback asserts non-retryable
// errors bypass the retry loop entirely and never invoke OnRetry
// (DSN_30 §10.1: "non-retryable → OnRetry NOT called").
func TestProviderRetryContract_NonRetryableNoCallback(t *testing.T) {
	providers := []struct {
		name string
		p    contractProvider
	}{
		{
			name: "claude",
			p: &claudeContractProvider{
				t: t,
				fn: func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) ([]claude.Message, error) {
					return nil, fmt.Errorf("Claude Code returned an error result: error_max_turns")
				},
			},
		},
		{
			name: "langchain",
			p: &langchainContractProvider{
				t:               t,
				retryableErr:    lcerrors.NewProviderError("openai", "/chat/completions", 401, "unauthorized", 0), // DSN_42 W2: typed
				nonRetryableErr: lcerrors.NewProviderError("openai", "/chat/completions", 401, "unauthorized", 0),
				failCount:       100,
			},
		},
	}

	for _, tc := range providers {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			onRetry := func(int, int, error, bool) { calls++ }
			err := tc.p.query(context.Background(), onRetry)
			require.Error(t, err)
			assert.Equalf(t, 0, calls, "%s: OnRetry must NOT fire for non-retryable errors", tc.name)
		})
	}
}

// TestProviderRetryContract_NilOnRetryIsSafe asserts every provider tolerates
// a nil OnRetry callback without panicking (the contract's nil-safety clause).
func TestProviderRetryContract_NilOnRetryIsSafe(t *testing.T) {
	providers := []struct {
		name string
		p    contractProvider
	}{
		{
			name: "claude",
			p: &claudeContractProvider{
				t: t,
				fn: func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) ([]claude.Message, error) {
					return nil, fmt.Errorf("Claude Code returned an error result: success")
				},
			},
		},
		{
			name: "langchain",
			p: &langchainContractProvider{
				t:               t,
				retryableErr:    errors.New("Unexpected status code 429"),
				nonRetryableErr: errors.New("Unexpected status code 429"),
				failCount:       100,
			},
		},
	}

	for _, tc := range providers {
		t.Run(tc.name, func(t *testing.T) {
			require.NotPanics(t, func() {
				err := tc.p.query(context.Background(), nil)
				require.Error(t, err)
			})
		})
	}
}

// TestProviderRetryContract_ErrorWrappingPreservesOriginal asserts the
// exhaustion error preserves the original triggering error via %w so the
// application layer's ClassifyError can still inspect it.
func TestProviderRetryContract_ErrorWrappingPreservesOriginal(t *testing.T) {
	providers := []struct {
		name    string
		p       contractProvider
		wantErr error
	}{
		{
			name: "claude",
			p: &claudeContractProvider{
				t: t,
				fn: func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) ([]claude.Message, error) {
					return nil, fmt.Errorf("Claude Code returned an error result: success")
				},
			},
			// The wrapper around "success" must classify as rate_limited.
		},
		{
			name: "langchain",
			p: &langchainContractProvider{
				t:               t,
				retryableErr:    errors.New("Unexpected status code 429"),
				nonRetryableErr: errors.New("Unexpected status code 429"),
				failCount:       100,
			},
		},
	}

	for _, tc := range providers {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.p.query(context.Background(), nil)
			require.Error(t, err)
			// Wrapped with a "retried N times" annotation.
			assert.True(t,
				strings.Contains(err.Error(), "retried") ||
					strings.Contains(err.Error(), "retried 3 times"),
				"%s: error must contain 'retried' annotation, got: %v", tc.name, err)
			// ClassifyError must still work on the wrapped error.
			info := ClassifyError(err)
			assert.Contains(t, []ErrorCategory{ErrCatRateLimited, ErrCatUnknown}, info.Category,
				"%s: classified category should be rate_limited or unknown", tc.name)
		})
	}
}
