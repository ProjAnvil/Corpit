package provider

import (
	"context"
	"errors"

	"github.com/projanvil/langchain-golang/core/lcerrors"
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
	// ErrCatCancelled: user-initiated cancel (context.Canceled). Silent on the
	// frontend — no error banner, just streaming bubble cleanup, no retry.
	ErrCatCancelled ErrorCategory = "cancelled"
	// ErrCatTimeout: think-timeout (context.DeadlineExceeded) — the system's own
	// ThinkTimeout fired. Distinct from user-initiated cancel: retryable, and the
	// frontend renders a failure bubble with a retry button (not silent).
	ErrCatTimeout ErrorCategory = "timeout"
	// ErrCatAuth: provider authentication failed (HTTP 401). Not retryable —
	// credentials must be fixed first (DSN_42 W2, lcerrors ErrModelAuth).
	ErrCatAuth ErrorCategory = "auth"
	// ErrCatPermissionDenied: credentials lack permission (HTTP 403). Not
	// retryable (DSN_42 W2, lcerrors ErrModelPermissionDenied).
	ErrCatPermissionDenied ErrorCategory = "permission_denied"
	// ErrCatInvalidRequest: provider rejected the request as invalid
	// (HTTP 400/422). Not retryable (DSN_42 W2, lcerrors ErrModelInvalidRequest).
	ErrCatInvalidRequest ErrorCategory = "invalid_request"
	// ErrCatNotFound: requested model not found (HTTP 404). Not retryable
	// (DSN_42 W2, lcerrors ErrModelNotFound).
	ErrCatNotFound ErrorCategory = "not_found"
	// ErrCatContextOverflow: input exceeded the model's context limit
	// (HTTP 400 + body marker). Not retryable at the provider layer — history
	// trimming is the ContextAssembler's job (DSN_36); surfaced so the
	// frontend can explain it (DSN_42 W2, lcerrors ErrModelContextOverflow).
	ErrCatContextOverflow ErrorCategory = "context_overflow"
	// ErrCatUnknown: unclassifiable (transport error, CLI crash, LangChain
	// error without typed status, provider 5xx / connection failures — which
	// stay retryable here rather than getting their own UX categories).
	// Retryable conservatively.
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
// Provider-agnostic baseline: checks context.Canceled first (→ ErrCatCancelled,
// silent) then context.DeadlineExceeded (→ ErrCatTimeout, retryable — the
// system's ThinkTimeout fired, distinct from a user-initiated cancel), then
// delegates to Claude-specific classification if the error carries the Claude
// error-result signature. Non-Claude errors fall through to ErrCatUnknown
// (retryable=true) until their providers wire their own subtype detection —
// at which point this function extends (NOT a Classifier interface, YAGNI).
//
// This function MUST be safe to call on the error returned by ANY provider,
// including nil and wrapped errors. It never panics.
func ClassifyError(err error) ErrorInfo {
	if err == nil {
		return ErrorInfo{Category: ErrCatUnknown, Message: "no error", Retryable: false}
	}
	// context.Canceled = user-initiated cancel → silent, not retryable.
	if errors.Is(err, context.Canceled) {
		return ErrorInfo{
			Category:  ErrCatCancelled,
			Message:   "cancelled",
			Retryable: false,
		}
	}
	// context.DeadlineExceeded = the system's ThinkTimeout fired (see
	// event_scheduler.go ThinkTimeout). Retryable: the frontend renders a
	// failure bubble with a manual retry button, NOT silent like a user cancel.
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrorInfo{
			Category:  ErrCatTimeout,
			Message:   "think timeout (context deadline exceeded)",
			Retryable: true,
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
	// LangChain-specific (DSN_42 W2): since v0.10 every partner HTTP/transport
	// failure is wrapped into lcerrors.ProviderError by core/httpclient, so a
	// typed probe gives exact categories that the old string sniffing could
	// not (non-Claude providers used to fall through to unknown).
	var perr *lcerrors.ProviderError
	if errors.As(err, &perr) {
		switch perr.ModelKind {
		case lcerrors.ModelKindAuth:
			return ErrorInfo{Category: ErrCatAuth, Message: err.Error(), Retryable: false}
		case lcerrors.ModelKindPermissionDenied:
			return ErrorInfo{Category: ErrCatPermissionDenied, Message: err.Error(), Retryable: false}
		case lcerrors.ModelKindInvalidRequest:
			return ErrorInfo{Category: ErrCatInvalidRequest, Message: err.Error(), Retryable: false}
		case lcerrors.ModelKindNotFound:
			return ErrorInfo{Category: ErrCatNotFound, Message: err.Error(), Retryable: false}
		case lcerrors.ModelKindContextOverflow:
			return ErrorInfo{Category: ErrCatContextOverflow, Message: err.Error(), Retryable: false}
		case lcerrors.ModelKindRateLimit:
			return ErrorInfo{Category: ErrCatRateLimited, Message: err.Error(), Retryable: true}
		case lcerrors.ModelKindTimeout:
			return ErrorInfo{Category: ErrCatTimeout, Message: err.Error(), Retryable: true}
		default:
			// Server / connection / unclassified model kinds keep the
			// conservative unknown+retryable posture.
			return ErrorInfo{Category: ErrCatUnknown, Message: err.Error(), Retryable: perr.IsModelRetryable()}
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
