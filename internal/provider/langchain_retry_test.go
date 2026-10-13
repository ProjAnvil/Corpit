package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/projanvil/langchain-golang/core/lcerrors"
	lcTypes "github.com/projanvil/langchain-golang/langgraph/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ─── isRetryableLangChainError ─────────────────────────────────────

func TestIsRetryableLangChainError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil is not retryable", err: nil, want: false},
		{name: "context canceled is not retryable", err: context.Canceled, want: false},
		{name: "context deadline is not retryable", err: context.DeadlineExceeded, want: false},
		{name: "wrapped canceled is not retryable", err: fmt.Errorf("langchain: %w", context.Canceled), want: false},
		{name: "429 is retryable", err: errors.New("Unexpected status code 429"), want: true},
		{name: "rate limit is retryable", err: errors.New("rate limit exceeded"), want: true},
		{name: "too many requests is retryable", err: errors.New("too many requests"), want: true},
		{name: "500 server error is retryable", err: errors.New("Unexpected status code 500"), want: true},
		{name: "transport error is retryable", err: errors.New("connection refused"), want: true},
		{name: "timeout is retryable", err: errors.New("request timeout"), want: true},
		{name: "empty response is NOT retryable (config error)", err: errors.New("partner returned an empty response for model"), want: false},
		// DSN_42 W2: partner HTTP failures are typed (lcerrors.ProviderError)
		// since langchain-golang v0.10 — the old string blacklist is retired.
		{name: "400 is not retryable (typed invalid_request)", err: lcerrors.NewProviderError("openai", "/chat/completions", 400, "bad request", 0), want: false},
		{name: "401 is not retryable (typed auth)", err: lcerrors.NewProviderError("openai", "/chat/completions", 401, "unauthorized", 0), want: false},
		{name: "403 is not retryable (typed permission)", err: lcerrors.NewProviderError("anthropic", "/messages", 403, "forbidden", 0), want: false},
		{name: "404 is not retryable (typed not found)", err: lcerrors.NewProviderError("openai", "/chat/completions", 404, "model not found", 0), want: false},
		// 413 is unclassified upstream (ModelErrorKindForStatus has no branch
		// for it) → falls into the conservative retry-by-default posture.
		{name: "413 typed is retryable (unclassified upstream)", err: lcerrors.NewProviderError("openai", "/chat/completions", 413, "payload too large", 0), want: true},
		{name: "422 is not retryable (typed invalid_request)", err: lcerrors.NewProviderError("openai", "/chat/completions", 422, "unprocessable", 0), want: false},
		{name: "429 typed rate limit is retryable", err: lcerrors.NewProviderError("openai", "/chat/completions", 429, "rate limited", 0), want: true},
		{name: "500 typed server error is retryable", err: lcerrors.NewProviderError("anthropic", "/messages", 500, "overloaded", 0), want: true},
		{name: "context overflow typed is not retryable", err: lcerrors.NewProviderError("openai", "/chat/completions", 400, "maximum context length is 8192 tokens", 0), want: false},
		{name: "generic error is retryable (conservative)", err: errors.New("something broke"), want: true},
		{name: "graph recursion limit is NOT retryable (deterministic)", err: &lcTypes.GraphRecursionError{Limit: 10, Node: "model"}, want: false},
		{name: "wrapped graph recursion limit is NOT retryable", err: fmt.Errorf("langchain query: %w", &lcTypes.GraphRecursionError{Limit: 10}), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isRetryableLangChainError(tt.err))
		})
	}
}

// ─── withLangChainRetry ────────────────────────────────────────────

func TestWithLangChainRetry_SuccessOnFirstAttempt(t *testing.T) {
	fastLangChainRetryBackoff(t)
	var calls int32
	op := func(_ context.Context) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "ok", nil
	}
	result, err := withLangChainRetry(context.Background(), nil, op)
	require.NoError(t, err)
	assert.Equal(t, "ok", result)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls))
}

func TestWithLangChainRetry_SuccessAfterRetries(t *testing.T) {
	fastLangChainRetryBackoff(t)
	var calls int32
	op := func(_ context.Context) (string, error) {
		n := atomic.AddInt32(&calls, 1)
		if n < 3 {
			return "", errors.New("Unexpected status code 429")
		}
		return "recovered", nil
	}
	result, err := withLangChainRetry(context.Background(), nil, op)
	require.NoError(t, err)
	assert.Equal(t, "recovered", result)
	assert.Equal(t, int32(3), atomic.LoadInt32(&calls))
}

func TestWithLangChainRetry_ExhaustedReturnsRetriedAnnotation(t *testing.T) {
	fastLangChainRetryBackoff(t)
	var calls int32
	originalErr := errors.New("Unexpected status code 429")
	op := func(_ context.Context) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "", originalErr
	}
	result, err := withLangChainRetry(context.Background(), nil, op)
	require.Error(t, err)
	assert.Empty(t, result)
	assert.Equal(t, int32(langchainRetryMaxAttempts), atomic.LoadInt32(&calls))
	assert.Contains(t, err.Error(), "langchain query failed")
	assert.Contains(t, err.Error(), "retried")
	assert.Contains(t, err.Error(), fmt.Sprintf("%d times", langchainRetryMaxAttempts))
	assert.ErrorIs(t, err, originalErr, "original error must be preserved via %%w")
}

func TestWithLangChainRetry_NonRetryableReturnsImmediately(t *testing.T) {
	fastLangChainRetryBackoff(t)
	var calls int32
	originalErr := lcerrors.NewProviderError("openai", "/chat/completions", 401, "unauthorized", 0)
	op := func(_ context.Context) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "", originalErr
	}
	_, err := withLangChainRetry(context.Background(), nil, op)
	require.Error(t, err)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "non-retryable must not retry")
	assert.ErrorIs(t, err, originalErr)
}

func TestWithLangChainRetry_RespectsContextCancellation(t *testing.T) {
	fastLangChainRetryBackoff(t)
	ctx, cancel := context.WithCancel(context.Background())
	op := func(_ context.Context) (string, error) {
		cancel() // cancel mid-operation
		return "", errors.New("Unexpected status code 429")
	}
	_, err := withLangChainRetry(ctx, nil, op)
	require.Error(t, err)
	assert.True(t,
		errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "retried"),
		"err should be ctx.Err() from backoff or retried annotation, got: %v", err)
}

// ─── withLangChainRetry OnRetry callback (DSN_30 §4.4) ─────────────

// TestWithLangChainRetry_OnRetrySequence mirrors Claude's OnRetry sequence
// contract: 3 calls total, attempts 1..(max-1) with willRetry=true, final
// with willRetry=false.
func TestWithLangChainRetry_OnRetrySequence(t *testing.T) {
	fastLangChainRetryBackoff(t)
	op := func(_ context.Context) (string, error) {
		return "", errors.New("Unexpected status code 429")
	}

	type call struct {
		attempt   int
		max       int
		willRetry bool
	}
	var got []call
	onRetry := func(a, m int, _ error, wr bool) {
		got = append(got, call{attempt: a, max: m, willRetry: wr})
	}

	_, err := withLangChainRetry(context.Background(), onRetry, op)
	require.Error(t, err)

	require.Len(t, got, langchainRetryMaxAttempts)
	for i := range langchainRetryMaxAttempts - 1 {
		assert.Equal(t, i+1, got[i].attempt)
		assert.Equal(t, langchainRetryMaxAttempts, got[i].max)
		assert.True(t, got[i].willRetry)
	}
	last := got[langchainRetryMaxAttempts-1]
	assert.Equal(t, langchainRetryMaxAttempts, last.attempt)
	assert.False(t, last.willRetry)
}

// TestWithLangChainRetry_OnRetryNotCalledForNonRetryable asserts 401 (non-
// retryable) does NOT fire OnRetry.
func TestWithLangChainRetry_OnRetryNotCalledForNonRetryable(t *testing.T) {
	fastLangChainRetryBackoff(t)
	op := func(_ context.Context) (string, error) {
		return "", lcerrors.NewProviderError("openai", "/chat/completions", 401, "unauthorized", 0)
	}
	calls := 0
	onRetry := func(int, int, error, bool) { calls++ }
	_, err := withLangChainRetry(context.Background(), onRetry, op)
	require.Error(t, err)
	assert.Equal(t, 0, calls)
}

// TestWithLangChainRetry_OnRetryErrPreserved asserts the error passed to
// OnRetry is the exact op error.
func TestWithLangChainRetry_OnRetryErrPreserved(t *testing.T) {
	fastLangChainRetryBackoff(t)
	originalErr := errors.New("Unexpected status code 429")
	op := func(_ context.Context) (string, error) {
		return "", originalErr
	}
	var seenErr error
	onRetry := func(_ int, _ int, err error, _ bool) {
		seenErr = err
	}
	_, _ = withLangChainRetry(context.Background(), onRetry, op)
	assert.Equal(t, originalErr, seenErr)
}

// TestWithLangChainRetry_OnRetryNilIsNoop asserts a nil callback never panics.
func TestWithLangChainRetry_OnRetryNilIsNoop(t *testing.T) {
	fastLangChainRetryBackoff(t)
	op := func(_ context.Context) (string, error) {
		return "", errors.New("Unexpected status code 429")
	}
	_, err := withLangChainRetry[string](context.Background(), nil, op)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "retried")
}
