package provider

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- DSN_30 P1-B: wrapClaudeError stderr drain tests -------------------

// TestDrainPendingStderrSignals_NoSignals_ReturnsImmediately verifies that
// the drain function does NOT block when no signals are pending (the common
// case). This replaces the old fixed 200ms sleep with a near-zero fast path.
func TestDrainPendingStderrSignals_NoSignals_ReturnsImmediately(t *testing.T) {
	sig := make(chan struct{}, 16)
	start := time.Now()
	drainPendingStderrSignals(sig)
	elapsed := time.Since(start)
	// Should return in under 10ms (no pending signals → fast path).
	assert.Less(t, elapsed, 10*time.Millisecond,
		"drain must return immediately when no signals are pending, took %s", elapsed)
}

// TestDrainPendingStderrSignals_DrainsPendingSignals verifies that buffered
// signals are consumed.
func TestDrainPendingStderrSignals_DrainsPendingSignals(t *testing.T) {
	sig := make(chan struct{}, 16)
	// Buffer 3 signals.
	for i := 0; i < 3; i++ {
		sig <- struct{}{}
	}
	drainPendingStderrSignals(sig)
	// All signals should be consumed.
	assert.Equal(t, 0, len(sig),
		"all pending signals should be drained")
}

// TestWrapClaudeError_NoSleepOnEmptyStderr verifies the key P1-B improvement:
// wrapClaudeError returns quickly (< 10ms) when there's no stderr output,
// instead of the old fixed 200ms sleep.
func TestWrapClaudeError_NoSleepOnEmptyStderr(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	sig := make(chan struct{}, 16)
	origErr := errors.New("some claude error")

	start := time.Now()
	wrapped := wrapClaudeError("claude query", origErr, &mu, &lines, sig)
	elapsed := time.Since(start)

	assert.Less(t, elapsed, 20*time.Millisecond,
		"wrapClaudeError must return quickly when no stderr is pending (old code slept 200ms), took %s", elapsed)
	assert.ErrorIs(t, wrapped, origErr)
	assert.Contains(t, wrapped.Error(), "claude query")
}

// TestWrapClaudeError_CapturesStderrContent verifies that when stderr IS
// present (signalled), the content is captured in the wrapped error.
func TestWrapClaudeError_CapturesStderrContent(t *testing.T) {
	var mu sync.Mutex
	lines := []string{"line1: warning", "line2: error detail"}
	sig := make(chan struct{}, 16)
	sig <- struct{}{} // signal pending

	origErr := errors.New("claude failure")
	wrapped := wrapClaudeError("claude stream", origErr, &mu, &lines, sig)

	assert.ErrorIs(t, wrapped, origErr)
	assert.Contains(t, wrapped.Error(), "line1: warning")
	assert.Contains(t, wrapped.Error(), "line2: error detail")
}

// TestWrapClaudeError_NoAccumulationAcrossRetries simulates the retry path
// (3 attempts) and asserts the total drain overhead is well under the old
// ~600ms (3 × 200ms). With the new explicit drain, the no-stderr case
// accumulates ~0ms.
func TestWrapClaudeError_NoAccumulationAcrossRetries(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	sig := make(chan struct{}, 16)
	origErr := errors.New("429 rate limited")

	start := time.Now()
	// Simulate 3 retry attempts, each calling wrapClaudeError.
	for i := 0; i < 3; i++ {
		_ = wrapClaudeError("claude query", origErr, &mu, &lines, sig)
	}
	elapsed := time.Since(start)

	// Old code: 3 × 200ms = 600ms. New code: ~0ms (no pending signals).
	// Allow generous 50ms headroom for scheduling jitter.
	assert.Less(t, elapsed, 50*time.Millisecond,
		"3 retries with no stderr must not accumulate sleep delay (old: ~600ms), took %s", elapsed)
}

// TestWrapClaudeError_LargeStderrOutput verifies the drain handles many
// signalled lines without excessive delay.
func TestWrapClaudeError_LargeStderrOutput(t *testing.T) {
	var mu sync.Mutex
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = strings.Repeat("x", 50)
	}
	sig := make(chan struct{}, 256)
	for i := 0; i < 100; i++ {
		select {
		case sig <- struct{}{}:
		default:
		}
	}

	origErr := errors.New("claude error")
	start := time.Now()
	wrapped := wrapClaudeError("claude query", origErr, &mu, &lines, sig)
	elapsed := time.Since(start)

	require.ErrorIs(t, wrapped, origErr)
	// The 50ms bounded drain should be sufficient.
	assert.Less(t, elapsed, 100*time.Millisecond,
		"drain of 100 signals must complete within bound, took %s", elapsed)
}
