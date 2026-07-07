package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ─── isRetryableClaudeError ────────────────────────────────────────

// fastRetryBackoff speeds up the Claude retry backoff for the duration of a
// test (DSN_30). Tests that trigger retry-exhaustion paths use this so the
// full 1+2+4=7s backoff doesn't slow the suite. The original scale is
// restored via t.Cleanup. Mirrors the test-injection pattern of
// claudeQuerySyncFn / langchainRetryBackoffScale.
func fastRetryBackoff(t *testing.T) {
	t.Helper()
	original := retryBackoffScale
	retryBackoffScale = 0.001 // 1+2+4=7ms instead of 7s
	t.Cleanup(func() { retryBackoffScale = original })
}

func TestIsRetryableClaudeError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "429 success signature is retryable",
			err:  fmt.Errorf("claude query: Claude Code returned an error result: success"),
			want: true,
		},
		{
			name: "empty subtype is retryable",
			err:  fmt.Errorf("Claude Code returned an error result: "),
			want: true,
		},
		{
			name: "unknown subtype is retryable",
			err:  fmt.Errorf("Claude Code returned an error result: unknown error"),
			want: true,
		},
		{
			name: "error_during_execution is retryable (conservative)",
			err:  fmt.Errorf("Claude Code returned an error result: error_during_execution"),
			want: true,
		},
		{
			name: "joined errors containing 429 is retryable",
			err:  fmt.Errorf("Claude Code returned an error result: rate_limit_error; please retry"),
			want: true,
		},
		{
			name: "error_max_turns is NOT retryable",
			err:  fmt.Errorf("Claude Code returned an error result: error_max_turns"),
			want: false,
		},
		{
			name: "context cancelled is NOT retryable",
			err:  context.Canceled,
			want: false,
		},
		{
			name: "context deadline is NOT retryable",
			err:  context.DeadlineExceeded,
			want: false,
		},
		{
			name: "wrapped context cancelled is NOT retryable",
			err:  fmt.Errorf("claude stream: %w", context.Canceled),
			want: false,
		},
		{
			name: "non-result transport error is retryable (conservative)",
			err:  fmt.Errorf("connection refused"),
			want: true,
		},
		{
			name: "nil error is NOT retryable",
			err:  nil,
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isRetryableClaudeError(tt.err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// ─── parseClaudeErrorSubtype ───────────────────────────────────────

func TestParseClaudeErrorSubtype(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{fmt.Errorf("Claude Code returned an error result: success"), "success"},
		{fmt.Errorf("claude query: Claude Code returned an error result: error_max_turns"), "error_max_turns"},
		{fmt.Errorf("Claude Code returned an error result: rate_limit_error\nstderr: foo"), "rate_limit_error"},
		{fmt.Errorf("some other error"), ""},
		{nil, ""},
	}
	for _, tt := range tests {
		got := parseClaudeErrorSubtype(tt.err)
		assert.Equal(t, tt.want, got, "for err=%v", tt.err)
	}
}

// ─── withRetry ─────────────────────────────────────────────────────

func TestWithRetry_SuccessOnFirstAttempt(t *testing.T) {
	var calls int32
	op := func(_ context.Context) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "ok", nil
	}
	result, err := withRetry(context.Background(), nil, op)
	require.NoError(t, err)
	assert.Equal(t, "ok", result)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "should not retry on success")
}

func TestWithRetry_SuccessAfterRetries(t *testing.T) {
	fastRetryBackoff(t)
	var calls int32
	op := func(_ context.Context) (string, error) {
		n := atomic.AddInt32(&calls, 1)
		if n < 3 {
			return "", fmt.Errorf("Claude Code returned an error result: success")
		}
		return "recovered", nil
	}
	result, err := withRetry(context.Background(), nil, op)
	require.NoError(t, err)
	assert.Equal(t, "recovered", result)
	assert.Equal(t, int32(3), atomic.LoadInt32(&calls), "should succeed on 3rd attempt")
}

func TestWithRetry_ExhaustedReturnsRetriedAnnotation(t *testing.T) {
	fastRetryBackoff(t)
	var calls int32
	originalErr := fmt.Errorf("Claude Code returned an error result: success")
	op := func(_ context.Context) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "", originalErr
	}
	result, err := withRetry(context.Background(), nil, op)
	require.Error(t, err)
	assert.Empty(t, result)
	assert.Equal(t, int32(retryMaxAttempts), atomic.LoadInt32(&calls))
	assert.Contains(t, err.Error(), "retried", "error must mention retried count")
	assert.Contains(t, err.Error(), fmt.Sprintf("%d times", retryMaxAttempts))
	assert.ErrorIs(t, err, originalErr, "original error must be preserved via %%w")
}

func TestWithRetry_NonRetryableErrorReturnsImmediately(t *testing.T) {
	var calls int32
	originalErr := fmt.Errorf("Claude Code returned an error result: error_max_turns")
	op := func(_ context.Context) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "", originalErr
	}
	_, err := withRetry(context.Background(), nil, op)
	require.Error(t, err)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "should not retry non-retryable error")
	assert.ErrorIs(t, err, originalErr)
}

func TestWithRetry_RespectsContextCancellation(t *testing.T) {
	fastRetryBackoff(t)
	ctx, cancel := context.WithCancel(context.Background())
	op := func(_ context.Context) (string, error) {
		cancel() // cancel mid-operation
		return "", fmt.Errorf("Claude Code returned an error result: success")
	}
	_, err := withRetry(ctx, nil, op)
	require.Error(t, err)
	// The first op already returned a retryable error, but when withRetry
	// tries to back off, the cancelled context short-circuits it.
	assert.True(t, errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "retried"),
		"err should be either ctx.Err() from backoff or retried annotation, got: %v", err)
}

// ─── withRetry OnRetry callback (DSN_30 §4.3) ──────────────────────

// TestWithRetry_OnRetrySequence asserts the OnRetry callback contract for a
// 3-attempt exhaustion scenario (DSN_30 §10.1: "OnRetry called 3 times:
// attempt=1,2 willRetry=true; attempt=3 willRetry=false").
func TestWithRetry_OnRetrySequence(t *testing.T) {
	fastRetryBackoff(t)
	var calls int32
	originalErr := fmt.Errorf("Claude Code returned an error result: success")
	op := func(_ context.Context) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "", originalErr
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

	_, err := withRetry(context.Background(), onRetry, op)
	require.Error(t, err)

	require.Len(t, got, retryMaxAttempts, "OnRetry must be called once per retry decision + once on final")
	// Attempts 1..(max-1) should report willRetry=true (retry backoff incoming)
	for i := 0; i < retryMaxAttempts-1; i++ {
		assert.Equal(t, i+1, got[i].attempt, "attempt %d: 1-based", i+1)
		assert.Equal(t, retryMaxAttempts, got[i].max, "max attempts passed")
		assert.True(t, got[i].willRetry, "attempt %d should signal willRetry=true", i+1)
	}
	// Final call: attempt=max, willRetry=false
	last := got[retryMaxAttempts-1]
	assert.Equal(t, retryMaxAttempts, last.attempt)
	assert.Equal(t, retryMaxAttempts, last.max)
	assert.False(t, last.willRetry, "final call must signal willRetry=false")
}

// TestWithRetry_OnRetryNotCalledForNonRetryable asserts non-retryable errors
// do NOT trigger OnRetry (DSN_30 §10.1: "error_max_turns → OnRetry NOT called").
func TestWithRetry_OnRetryNotCalledForNonRetryable(t *testing.T) {
	op := func(_ context.Context) (string, error) {
		return "", fmt.Errorf("Claude Code returned an error result: error_max_turns")
	}
	calls := 0
	onRetry := func(int, int, error, bool) { calls++ }
	_, err := withRetry(context.Background(), onRetry, op)
	require.Error(t, err)
	assert.Equal(t, 0, calls, "OnRetry must NOT fire for non-retryable errors")
}

// TestWithRetry_OnRetryNotCalledOnContextCancel asserts context cancellation
// during backoff short-circuits cleanly: OnRetry fires at most once (for the
// triggering op error, willRetry=true) and NEVER reaches the final
// willRetry=false "exhaustion" call. The returned error is ctx.Err() so the
// application layer can ClassifyError it as cancelled (DSN_30 §5.2.2 + G8).
func TestWithRetry_OnRetryNotCalledOnContextCancel(t *testing.T) {
	fastRetryBackoff(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // pre-cancelled: the first op's retry backoff will short-circuit
	op := func(_ context.Context) (string, error) {
		return "", fmt.Errorf("Claude Code returned an error result: success")
	}
	var willRetryFlags []bool
	onRetry := func(_ int, _ int, _ error, wr bool) {
		willRetryFlags = append(willRetryFlags, wr)
	}
	_, err := withRetry(ctx, onRetry, op)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled,
		"ctx cancel during backoff must return ctx.Err() so ClassifyError reports cancelled")
	// OnRetry may have fired once with willRetry=true (for the op error),
	// but MUST NOT contain a willRetry=false entry (which would indicate the
	// final-exhaustion path was reached instead of the cancel short-circuit).
	for _, wr := range willRetryFlags {
		assert.True(t, wr, "no willRetry=false call should fire on cancel; got one")
	}
	assert.LessOrEqual(t, len(willRetryFlags), 1,
		"OnRetry should fire at most once before the cancel short-circuit")
}

// TestWithRetry_OnRetryErrPreserved asserts the error passed to OnRetry is the
// triggering op error verbatim (so the application layer can ClassifyError it).
func TestWithRetry_OnRetryErrPreserved(t *testing.T) {
	fastRetryBackoff(t)
	originalErr := fmt.Errorf("Claude Code returned an error result: success")
	op := func(_ context.Context) (string, error) {
		return "", originalErr
	}
	var seenErr error
	onRetry := func(_ int, _ int, err error, _ bool) {
		seenErr = err
	}
	_, _ = withRetry(context.Background(), onRetry, op)
	assert.Equal(t, originalErr, seenErr, "OnRetry must receive the exact op error")
}

// TestWithRetry_OnRetryNilIsNoop asserts a nil callback never panics.
func TestWithRetry_OnRetryNilIsNoop(t *testing.T) {
	fastRetryBackoff(t)
	op := func(_ context.Context) (string, error) {
		return "", fmt.Errorf("Claude Code returned an error result: success")
	}
	_, err := withRetry[string](context.Background(), nil, op)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "retried")
}

// ─── QuerySync retry integration ───────────────────────────────────

// mockQuerySyncFn replaces claudeQuerySyncFn for testing and returns a
// cleanup function that restores the original.
func mockQuerySyncFn(t *testing.T, fn func(ctx context.Context, prompt any, opts *claude.ClaudeAgentOptions) ([]claude.Message, error)) {
	t.Helper()
	original := claudeQuerySyncFn
	claudeQuerySyncFn = fn
	t.Cleanup(func() { claudeQuerySyncFn = original })
}

func TestQuerySync_RetryOnRateLimitThenSuccess(t *testing.T) {
	fastRetryBackoff(t)
	var calls int32
	mockQuerySyncFn(t, func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) ([]claude.Message, error) {
		n := atomic.AddInt32(&calls, 1)
		if n < 3 {
			return nil, fmt.Errorf("Claude Code returned an error result: success")
		}
		return []claude.Message{}, nil // 3rd attempt succeeds
	})

	p := &ClaudeProvider{opts: &claude.ClaudeAgentOptions{}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	result, err := p.QuerySync(ctx, "hello", nil)
	require.NoError(t, err)
	assert.Empty(t, result) // mock returns empty messages
	assert.Equal(t, int32(3), atomic.LoadInt32(&calls), "should retry twice before success")
}

func TestQuerySync_RetryExhaustedContainsRetried(t *testing.T) {
	fastRetryBackoff(t)
	var calls int32
	mockQuerySyncFn(t, func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) ([]claude.Message, error) {
		atomic.AddInt32(&calls, 1)
		return nil, fmt.Errorf("Claude Code returned an error result: success")
	})

	p := &ClaudeProvider{opts: &claude.ClaudeAgentOptions{}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, err := p.QuerySync(ctx, "hello", nil)
	require.Error(t, err)
	assert.Equal(t, int32(retryMaxAttempts), atomic.LoadInt32(&calls))
	assert.Contains(t, err.Error(), "retried", "error must contain retried annotation")
	assert.Contains(t, err.Error(), "Claude Code returned an error result: success",
		"original error text must be preserved")
}

func TestQuerySync_NonRetryableNoRetry(t *testing.T) {
	var calls int32
	mockQuerySyncFn(t, func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) ([]claude.Message, error) {
		atomic.AddInt32(&calls, 1)
		return nil, fmt.Errorf("Claude Code returned an error result: error_max_turns")
	})

	p := &ClaudeProvider{opts: &claude.ClaudeAgentOptions{}}
	_, err := p.QuerySync(context.Background(), "hello", nil)
	require.Error(t, err)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls), "error_max_turns should not retry")
}

// ─── QueryStream retry integration ─────────────────────────────────

// mockQueryFn replaces claudeQueryFn for testing and returns a cleanup.
func mockQueryFn(t *testing.T, fn func(ctx context.Context, prompt any, opts *claude.ClaudeAgentOptions) (<-chan claude.Message, <-chan error)) {
	t.Helper()
	original := claudeQueryFn
	claudeQueryFn = fn
	t.Cleanup(func() { claudeQueryFn = original })
}

// streamErrorResult simulates the CLI emitting an error-result then closing.
// msgs is left open (never sent to) so the consumer's select deterministically
// picks errs — closing both channels would create a race where select could
// fire on the closed msgs channel first and report success.
func streamErrorResult(errMsg string) (<-chan claude.Message, <-chan error) {
	msgs := make(chan claude.Message) // intentionally never closed/sent
	errs := make(chan error, 1)
	errs <- fmt.Errorf("%s", errMsg)
	close(errs)
	return msgs, errs
}

func TestQueryStream_RetryExhaustedContainsRetried(t *testing.T) {
	fastRetryBackoff(t)
	var calls int32
	mockQueryFn(t, func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) (<-chan claude.Message, <-chan error) {
		atomic.AddInt32(&calls, 1)
		return streamErrorResult("Claude Code returned an error result: success")
	})

	p := &ClaudeProvider{opts: &claude.ClaudeAgentOptions{}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, err := p.QueryStream(ctx, "hello", nil, func(string) {})
	require.Error(t, err)
	assert.Equal(t, int32(retryMaxAttempts), atomic.LoadInt32(&calls))
	assert.Contains(t, err.Error(), "retried")
	assert.Contains(t, err.Error(), "claude stream")
}

func TestQueryStream_StderrIncludedInError(t *testing.T) {
	fastRetryBackoff(t)
	mockQueryFn(t, func(_ context.Context, _ any, opts *claude.ClaudeAgentOptions) (<-chan claude.Message, <-chan error) {
		// Simulate the SDK invoking the stderr callback.
		if opts.StderrCallback != nil {
			opts.StderrCallback("WARN: rate limit window started")
		}
		return streamErrorResult("Claude Code returned an error result: success")
	})

	p := &ClaudeProvider{opts: &claude.ClaudeAgentOptions{}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, err := p.QueryStream(ctx, "hello", nil, func(string) {})
	require.Error(t, err)
	// The error must include the captured stderr (aligned with QuerySync).
	assert.Contains(t, err.Error(), "stderr:", "stream error must include stderr")
	assert.Contains(t, err.Error(), "rate limit window")
}

func TestQueryStream_RetryThenSuccess(t *testing.T) {
	fastRetryBackoff(t)
	var calls int32
	mockQueryFn(t, func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) (<-chan claude.Message, <-chan error) {
		n := atomic.AddInt32(&calls, 1)
		if n < 3 {
			return streamErrorResult("Claude Code returned an error result: success")
		}
		// 3rd attempt: clean close (success).
		msgs := make(chan claude.Message)
		errs := make(chan error)
		close(msgs)
		close(errs)
		return msgs, errs
	})

	p := &ClaudeProvider{opts: &claude.ClaudeAgentOptions{}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	result, err := p.QueryStream(ctx, "hello", nil, func(string) {})
	require.NoError(t, err)
	assert.Empty(t, result)
	assert.Equal(t, int32(3), atomic.LoadInt32(&calls))
}

// ─── Model fallback (P0-c) ─────────────────────────────────────────

func TestNewClaudeProvider_ModelFallback(t *testing.T) {
	opts := &QueryOptions{
		SystemPrompt: "test",
		Model:        "", // empty → should fall back
		MaxTurns:     1,
		WorkingDir:   "/tmp",
	}

	p, err := NewClaudeProvider(nil, opts)
	require.NoError(t, err)

	cp := p.(*ClaudeProvider)
	assert.Equal(t, DefaultClaudeModel, cp.opts.Model,
		"empty model should fall back to DefaultClaudeModel")
}

func TestNewClaudeProvider_ModelPreservedWhenSet(t *testing.T) {
	opts := &QueryOptions{
		SystemPrompt: "test",
		Model:        "claude-opus-4-20250514",
		MaxTurns:     1,
		WorkingDir:   "/tmp",
	}

	p, err := NewClaudeProvider(nil, opts)
	require.NoError(t, err)

	cp := p.(*ClaudeProvider)
	assert.Equal(t, "claude-opus-4-20250514", cp.opts.Model,
		"non-empty model should not be overridden")
}
