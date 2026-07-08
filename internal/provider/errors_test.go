package provider

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestClassifyError_NilSafe asserts the classifier never panics on nil and
// returns a non-retryable unknown category (DSN_30 §4.2 + §10.1).
func TestClassifyError_NilSafe(t *testing.T) {
	info := ClassifyError(nil)
	assert.Equal(t, ErrCatUnknown, info.Category)
	assert.False(t, info.Retryable, "nil error is not retryable (defensive)")
}

// TestClassifyError_ContextCancelled covers context.Canceled including wrapped
// variants (DSN_30 §10.1: user-initiated cancel is silent + non-retryable).
// DeadlineExceeded is a separate category — see TestClassifyError_ThinkTimeout.
func TestClassifyError_ContextCancelled(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"plain canceled", context.Canceled},
		{"wrapped canceled", fmt.Errorf("agent chat: %w", context.Canceled)},
		{"double-wrapped canceled", fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", context.Canceled))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := ClassifyError(tt.err)
			assert.Equal(t, ErrCatCancelled, info.Category,
				"context.Canceled must classify as cancelled")
			assert.False(t, info.Retryable, "cancelled errors are not retryable")
		})
	}
}

// TestClassifyError_ThinkTimeout covers context.DeadlineExceeded — the system's
// ThinkTimeout (event_scheduler.go ThinkTimeout=120s) fired. Unlike a
// user-initiated cancel, this is classified as ErrCatTimeout and is retryable:
// the frontend renders a failure bubble with a manual retry button (not silent).
func TestClassifyError_ThinkTimeout(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"plain deadline", context.DeadlineExceeded},
		{"wrapped deadline", fmt.Errorf("provider timeout: %w", context.DeadlineExceeded)},
		{"double-wrapped deadline", fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", context.DeadlineExceeded))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := ClassifyError(tt.err)
			assert.Equal(t, ErrCatTimeout, info.Category,
				"DeadlineExceeded must classify as timeout, not cancelled")
			assert.True(t, info.Retryable,
				"think-timeout errors are retryable (user may manually retry)")
		})
	}
}

// TestClassifyError_RateLimited covers the canonical 429 signature: Claude
// error-result with subtype "success" (empty errors[] fallback).
func TestClassifyError_RateLimited(t *testing.T) {
	err := fmt.Errorf("claude query: Claude Code returned an error result: success")
	info := ClassifyError(err)
	assert.Equal(t, ErrCatRateLimited, info.Category)
	assert.True(t, info.Retryable)
	assert.Contains(t, info.Message, "rate limited")
}

// TestClassifyError_MaxTurns covers error_max_turns — retrying is pointless
// because the same prompt hits the same turn budget (DSN_30 §4.2).
func TestClassifyError_MaxTurns(t *testing.T) {
	err := fmt.Errorf("claude query: Claude Code returned an error result: error_max_turns")
	info := ClassifyError(err)
	assert.Equal(t, ErrCatMaxTurns, info.Category)
	assert.False(t, info.Retryable, "max_turns is not retryable")
}

// TestClassifyError_UnknownClaudeSubtype covers Claude error-result subtypes
// that don't match success / error_max_turns — they fall through to unknown
// (retryable=true, conservative default).
func TestClassifyError_UnknownClaudeSubtype(t *testing.T) {
	tests := []error{
		fmt.Errorf("Claude Code returned an error result: error_during_execution"),
		fmt.Errorf("Claude Code returned an error result: rate_limit_error; please retry"),
		fmt.Errorf("Claude Code returned an error result: "),
	}
	for _, err := range tests {
		info := ClassifyError(err)
		assert.Equal(t, ErrCatUnknown, info.Category,
			"unknown Claude subtypes fall through to ErrCatUnknown; got %s for %v",
			info.Category, err)
		assert.True(t, info.Retryable, "unknown Claude subtypes default to retryable")
	}
}

// TestClassifyError_NonClaudeErrorsAreUnknownRetryable covers transport errors,
// CLI crashes, LangChain errors, and any error that does not carry the Claude
// error-result signature. They all fall through to ErrCatUnknown with
// retryable=true (DSN_30 §4.2 + appendix B).
func TestClassifyError_NonClaudeErrorsAreUnknownRetryable(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"transport error", errors.New("connection refused")},
		{"CLI crash", errors.New("claude: command not found")},
		{"langchain 429", errors.New("Unexpected status code 429")},
		{"langchain 500", errors.New("Unexpected status code 500")},
		{"generic", errors.New("something went wrong")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := ClassifyError(tt.err)
			assert.Equal(t, ErrCatUnknown, info.Category)
			assert.True(t, info.Retryable,
				"non-Claude errors default to retryable; manual retry may succeed")
			assert.Equal(t, tt.err.Error(), info.Message,
				"Message preserves the original error text for logs")
		})
	}
}

// TestClassifyError_CancelledBeatsClaudeSignature asserts the cancelled branch
// fires even when the error also carries a Claude error-result signature.
// Cancellation is the highest-priority signal — silent cleanup always wins.
func TestClassifyError_CancelledBeatsClaudeSignature(t *testing.T) {
	// Wrap a Canceled error inside a Claude-shaped message. errors.Is must
	// still detect Canceled and classify as cancelled.
	claudeShaped := fmt.Errorf("claude query: Claude Code returned an error result: success: %w", context.Canceled)
	info := ClassifyError(claudeShaped)
	assert.Equal(t, ErrCatCancelled, info.Category,
		"context.Canceled must beat the Claude signature detection")
	assert.False(t, info.Retryable)
}

// TestErrorCategory_StringValues documents the literal string values that
// cross the wire to the frontend. Changing these is a wire-protocol break
// because the frontend i18n keys are `chat.error.<category>`.
func TestErrorCategory_StringValues(t *testing.T) {
	assert.Equal(t, "rate_limited", string(ErrCatRateLimited))
	assert.Equal(t, "max_turns", string(ErrCatMaxTurns))
	assert.Equal(t, "cancelled", string(ErrCatCancelled))
	assert.Equal(t, "timeout", string(ErrCatTimeout))
	assert.Equal(t, "unknown", string(ErrCatUnknown))
}
