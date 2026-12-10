package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"os"
	"strings"
	"time"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/lcerrors"
	"github.com/projanvil/langchain-golang/core/modelconfig"
	lcTypes "github.com/projanvil/langchain-golang/langgraph/types"
	anthropicpartner "github.com/projanvil/langchain-golang/partners/anthropic"
	geminipartner "github.com/projanvil/langchain-golang/partners/gemini"
	ollamapartner "github.com/projanvil/langchain-golang/partners/ollama"
	openaipartner "github.com/projanvil/langchain-golang/partners/openai"
)

// Supported partner backends. Corpit owns the ChatModel and passes the
// partner string to the woca engine as a label.
const (
	PartnerAnthropic = "anthropic"
	PartnerOpenAI    = "openai"
	PartnerOllama    = "ollama"
	PartnerGemini    = "gemini"
)

// API style values for the openai partner (DSN_47 §3.1).
const (
	APIStyleResponses       = "responses"
	APIStyleChatCompletions = "chat_completions"
)

// resolveAPIStyle implements the DSN_47 §3.1 three-level resolution for the
// openai partner: (1) an explicit opts.APIStyle wins ("chat_completions" or
// "responses"); (2) otherwise the DSN_46 BaseURL heuristic applies — a custom
// BaseURL means a third-party OpenAI-compatible endpoint → chat_completions;
// (3) the default is the first-party Responses API. Unknown non-empty values
// fall through to the automatic levels — NewWoCAProvider rejects them at
// construction time, so they never reach here through that path.
func resolveAPIStyle(opts *QueryOptions) string {
	switch opts.APIStyle {
	case APIStyleChatCompletions:
		return APIStyleChatCompletions
	case APIStyleResponses:
		return APIStyleResponses
	}
	if opts.BaseURL != "" {
		return APIStyleChatCompletions
	}
	return APIStyleResponses
}

// Retry configuration for transient model errors (429 rate limiting,
// transport errors, etc.). The woca turn loop runs inside this wrapper.
const (
	// langchainRetryMaxAttempts is the total number of attempts (1 initial + 2 retries).
	langchainRetryMaxAttempts = 3
	// langchainRetryBaseDelay is the base for exponential backoff: 1s, 2s, 4s.
	langchainRetryBaseDelay = 1 * time.Second
)

// langchainRetryBackoffScale is a test-only multiplier applied to the computed
// backoff (1.0 in production). Tests that exercise the retry-exhaustion path
// set this to a near-zero value so the full 1+2+4=7s backoff doesn't slow the
// suite.
var langchainRetryBackoffScale = 1.0

// isRetryableLangChainError classifies a langchain-golang error as retryable
// (DSN_30 §4.4.1). LangChain partner errors are wrapped langchain-golang
// errors; since langchain-golang v0.10 partners classify every HTTP and
// transport failure through core/lcerrors (ProviderError + sentinels), the
// former string blacklist is replaced by typed errors.Is checks, while the
// graph-executor failures remain typed (GraphRecursionError).
//
// Policy:
//   - nil → false
//   - context.Canceled / DeadlineExceeded → false (caller gave up)
//   - typed *types.GraphRecursionError → false (deterministic for a
//     given graph+input; retrying with the same limit cannot succeed)
//   - lcerrors auth / permission / invalid-request / not-found /
//     context-overflow → false (caller-side mistakes retries cannot fix)
//   - "empty response" business sentinel → false (deterministic config
//     error: partner returned 200 OK with no usable text)
//   - rate-limit / server / connection / timeout → true
//   - unclassified → true (v0.7 DefaultRetryOn semantics: retry unless
//     definitively non-transient)
func isRetryableLangChainError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	// The graph executor surfaces a typed recursion-limit error.
	// Tripping the limit is deterministic for a given graph+input — retrying
	// with the same MaxTurns just burns the attempt budget, so fail fast and
	// let the application layer surface "increase max_turns" instead.
	if _, ok := errors.AsType[*lcTypes.GraphRecursionError](err); ok {
		return false
	}
	// Typed non-retryable model errors (langchain-golang v0.10+): partners
	// wrap every HTTP failure via core/httpclient into lcerrors.ProviderError,
	// so these errors.Is probes replace the old "status code NNN" string list.
	for _, nonRetryable := range []error{
		lcerrors.ErrModelAuth,
		lcerrors.ErrModelPermissionDenied,
		lcerrors.ErrModelInvalidRequest,
		lcerrors.ErrModelNotFound,
		lcerrors.ErrModelContextOverflow,
	} {
		if errors.Is(err, nonRetryable) {
			return false
		}
	}
	// The provider's own sentinel for a deterministic config error (partner
	// returned 200 OK with no usable text — typically invalid model id /
	// partner mismatch). Retrying produces the same empty result.
	if strings.Contains(strings.ToLower(err.Error()), "empty response") {
		return false
	}
	// Rate-limit / server / connection / timeout sentinels are retryable by
	// construction; everything unclassified is retried conservatively too.
	return true
}

// withLangChainRetry runs one woca turn with transient-error retries. It
// reuses the RetryCallback contract: onRetry fires before each retry backoff
// (willRetry=true) and once on final exhaustion (willRetry=false). Nil
// onRetry is a no-op. Context cancellation during backoff short-circuits to
// ctx.Err() without calling onRetry.
func withLangChainRetry[T any](ctx context.Context, onRetry RetryCallback, op func(context.Context) (T, error)) (T, error) {
	var zero T
	var lastErr error
	start := time.Now()

	for attempt := 1; attempt <= langchainRetryMaxAttempts; attempt++ {
		result, err := op(ctx)
		if err == nil {
			return result, nil
		}
		lastErr = err

		if !isRetryableLangChainError(err) {
			return zero, err
		}
		if attempt == langchainRetryMaxAttempts {
			break
		}

		if onRetry != nil {
			onRetry(attempt, langchainRetryMaxAttempts, err, true)
		}

		backoff := langchainRetryBaseDelay * time.Duration(1<<(attempt-1))
		jitter := time.Duration(float64(backoff) * (rand.Float64()*0.4 - 0.2))
		wait := time.Duration(float64(backoff+jitter) * langchainRetryBackoffScale)

		slog.Warn("langchain query retrying after retryable error",
			"attempt", attempt,
			"max_attempts", langchainRetryMaxAttempts,
			"backoff", wait.String(),
			"elapsed", time.Since(start).Round(time.Millisecond).String(),
			"error", err.Error(),
		)

		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(wait):
		}
	}

	if onRetry != nil {
		onRetry(langchainRetryMaxAttempts, langchainRetryMaxAttempts, lastErr, false)
	}

	return zero, fmt.Errorf("langchain query failed: retried %d times in %s: %w",
		langchainRetryMaxAttempts, time.Since(start).Round(time.Millisecond), lastErr)
}

// buildPartnerChatModel selects the partner ChatModel implementation and
// constructs it with the standard model/baseURL/apiKey options. The key comes
// from opts.APIKey (decrypted from provider_configs by the engine) or, as a
// fallback for local development, the LANGCHAIN_API_KEY environment variable.
func buildPartnerChatModel(partner string, opts *QueryOptions) (language.ChatModel, error) {
	apiKey := opts.APIKey
	if apiKey == "" {
		apiKey = os.Getenv("LANGCHAIN_API_KEY")
	}

	modelOpts := buildModelOptions(opts, apiKey)
	var cm language.ChatModel
	switch partner {
	case PartnerAnthropic:
		cm = anthropicpartner.NewChatModel(modelOpts...)
	case PartnerOpenAI:
		ocm := openaipartner.NewChatModel(modelOpts...)
		// API style resolution (DSN_47 §3.1): an explicit api_style wins
		// over the DSN_46 BaseURL heuristic. Absent an explicit choice, a
		// custom BaseURL means a third-party OpenAI-compatible endpoint
		// (DeepSeek, Zhipu, vLLM, ...). Those endpoints fully implement
		// /chat/completions but commonly reject the Responses API — the
		// Responses builder serializes tool results as role="tool" message
		// items, which such endpoints refuse with 422 "unknown variant
		// `tool`" once a tool call lands in the history. Only the
		// first-party OpenAI endpoint (or an explicit api_style=responses
		// override for a Responses-capable gateway) keeps the Responses API.
		if resolveAPIStyle(opts) == APIStyleChatCompletions {
			ocm = ocm.WithChatCompletions()
		}
		cm = ocm
	case PartnerOllama:
		// ollama typically needs no API key; an empty key is fine.
		cm = ollamapartner.NewChatModel(modelOpts...)
	case PartnerGemini:
		cm = geminipartner.NewChatModel(modelOpts...)
	default:
		return nil, fmt.Errorf("langchain: unsupported partner %q (one of: anthropic, openai, ollama, gemini)", partner)
	}
	return cm, nil
}

// buildModelOptions assembles the common modelconfig options shared by all
// partners.
func buildModelOptions(opts *QueryOptions, apiKey string) []modelconfig.Option {
	var o []modelconfig.Option
	if opts.Model != "" {
		o = append(o, modelconfig.WithModel(opts.Model))
	}
	if opts.BaseURL != "" {
		o = append(o, modelconfig.WithBaseURL(opts.BaseURL))
	}
	if apiKey != "" {
		o = append(o, modelconfig.WithAPIKey(apiKey))
	}
	// Temperature forward (DSN_47 T2): >0-only, mirroring the legacy direct
	// providers' semantics — 0 means "unset" and the upstream default applies.
	if opts.Temperature > 0 {
		o = append(o, modelconfig.WithTemperature(opts.Temperature))
	}
	return o
}

// isEmptyProviderMessages reports whether the converted ProviderMessages
// contain no usable non-empty text block. This is the definition of an "empty
// response": either the slice is nil/empty, or every ContentBlock across all
// messages is either non-text or has an empty Text field. A response that
// carries only tool_use / tool_result blocks (no text) is also considered empty,
// because the end user would see nothing in the chat bubble.
func isEmptyProviderMessages(msgs []ProviderMessage) bool {
	if len(msgs) == 0 {
		return true
	}
	for _, pm := range msgs {
		for _, block := range pm.Content {
			if block.Type == ContentText && block.Text != "" {
				return false
			}
		}
	}
	return true
}
