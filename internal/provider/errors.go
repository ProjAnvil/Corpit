package provider

import (
	"context"
	"errors"
)

// ErrorCategory classifies a provider error for UX-level display (DSN_30 §4.2).
// Frontend maps each category to a localized message via i18n key
// `chat.error.<category>`.
type ErrorCategory string

const (
	// ErrCatRateLimited: 429 / quota / "service busy". Auto-retryable; manual
	// retry makes sense after the rate window clears.
	ErrCatRateLimited ErrorCategory = "rate_limited"
	// ErrCatMaxTurns: agent exhausted its turn budget (error_max_turns).
	// NOT retryable — retrying the same prompt hits the same limit.
	ErrCatMaxTurns ErrorCategory = "max_turns"
	// ErrCatCancelled: user-initiated cancel (context.Canceled) or think
	// timeout (context.DeadlineExceeded). Silent on the frontend (no error
	// banner, just cleanup).
	ErrCatCancelled ErrorCategory = "cancelled"
	// ErrCatUnknown: unclassifiable (transport error, CLI crash, LangChain
	// error without typed status, etc.). Retryable conservatively.
	ErrCatUnknown ErrorCategory = "unknown"
)

// ErrorInfo is the structured classification returned by ClassifyError.
type ErrorInfo struct {
	// Category drives the frontend i18n lookup and the retryable flag below.
	Category ErrorCategory
	// Message is a stable, English, developer-readable explanation.
	// Frontend localizes via Category; Message is for logs/fallback only.
	Message string
	// Retryable indicates whether a manual retry makes sense.
	Retryable bool
}

// ClassifyError inspects a provider error and returns its category (DSN_30 §4.2).
//
// Provider-agnostic baseline: checks context.Canceled / DeadlineExceeded first,
// then delegates to Claude-specific classification if the error carries the
// Claude error-result signature. Non-Claude errors fall through to ErrCatUnknown
// (retryable=true) until their providers wire their own subtype detection —
// at which point this function extends (NOT a Classifier interface, YAGNI).
//
// This function MUST be safe to call on the error returned by ANY provider,
// including nil and wrapped errors. It never panics.
func ClassifyError(err error) ErrorInfo {
	if err == nil {
		return ErrorInfo{Category: ErrCatUnknown, Message: "no error", Retryable: false}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ErrorInfo{
			Category:  ErrCatCancelled,
			Message:   "cancelled",
			Retryable: false,
		}
	}
	// Claude-specific: reuse parseClaudeErrorSubtype (already in claude.go,
	// package-private). This is the only provider-specific branch today.
	if subtype := parseClaudeErrorSubtype(err); subtype != "" {
		switch subtype {
		case "error_max_turns":
			return ErrorInfo{
				Category:  ErrCatMaxTurns,
				Message:   "exceeded max turns",
				Retryable: false,
			}
		case "success":
			// Canonical 429 signature: empty errors[] → subtype falls back to "success"
			return ErrorInfo{
				Category:  ErrCatRateLimited,
				Message:   "rate limited (429)",
				Retryable: true,
			}
		}
	}
	// Conservative default for transport errors / CLI crashes / unknown subtypes
	// / non-Claude provider errors. Matches isRetryableClaudeError's "retry
	// unless we can definitively classify as non-transient" stance.
	return ErrorInfo{
		Category:  ErrCatUnknown,
		Message:   err.Error(),
		Retryable: true,
	}
}
