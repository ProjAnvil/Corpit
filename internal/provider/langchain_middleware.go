package provider

// DSN_42 W4: langchain agent middleware — intra-query history
// summarization (with v0.11 overflow recovery) and the
// parallel_tool_calls kill switch.

import (
	"context"
	"errors"
	"strings"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/lcerrors"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/langchain/agents/middleware"
)

// summarization trigger/keep, tuned to Corpit's turn budget: the upstream
// defaults (50/20) never fire because MaxTurns=10 caps a single query's
// tool loop at ~22 messages; 20/8 engages exactly on the long loops where
// compression pays off.
const (
	summaryTriggerMessages = 20
	summaryKeepMessages    = 8
	// degradedSummaryCap bounds the verbatim fallback so a failing
	// summarizer cannot blow the context it was meant to save.
	degradedSummaryCap = 2000
)

// newCorpitSummarizationMiddleware builds the summarization middleware
// backed by the provider's own chat model.
//
// Summarizer contract (spec §7.1): context-overflow errors propagate
// verbatim — that is what engages the middleware's v0.11 overflow
// recovery (mid-history trim + one retry); every other failure (network,
// auth, empty output) degrades to a bounded verbatim prefix so history
// compression itself can never kill the reply.
func newCorpitSummarizationMiddleware(chatModel language.ChatModel) *middleware.SummarizationMiddleware {
	mw := middleware.NewSummarizationMiddleware(func(ctx context.Context, prompt string, msgs []messages.Message) (string, error) {
		// Forward the given ctx: it is marked as a middleware-internal call
		// (lc_source="summarization"), keeping summary tokens out of the
		// messages stream projection, and ties the call to the run's cancellation.
		input := append([]messages.Message{messages.Human(prompt)}, msgs...)
		out, err := chatModel.Invoke(ctx, input)
		if err != nil {
			if errors.Is(err, lcerrors.ErrModelContextOverflow) {
				return "", err
			}
			return degradedSummary(msgs), nil
		}
		if strings.TrimSpace(out.Content) == "" {
			return degradedSummary(msgs), nil
		}
		return out.Content, nil
	})
	mw.Trigger = []middleware.TriggerClause{{Messages: summaryTriggerMessages}}
	mw.Keep = middleware.KeepPolicy{Messages: summaryKeepMessages}
	return mw
}

// degradedSummary renders a bounded verbatim transcript prefix.
func degradedSummary(msgs []messages.Message) string {
	var b strings.Builder
	b.WriteString("[summary unavailable — verbatim excerpt]\n")
	for _, msg := range msgs {
		line := string(msg.Role) + ": " + msg.Content + "\n"
		if b.Len()+len(line) > degradedSummaryCap {
			b.WriteString("…[truncated]\n")
			break
		}
		b.WriteString(line)
	}
	return b.String()
}

// disableParallelToolCallsMiddleware seeds the per-call model settings
// with parallel_tool_calls=false via a WrapModelCall hook: the model node
// merges request settings over the bind kwargs, and bindModelTools maps
// the entry onto BindToolsOptions.ParallelToolCalls. anthropic/openai
// honour it; partners without ToolBinder (ollama) degrade silently.
type disableParallelToolCallsMiddleware struct{}

func (disableParallelToolCallsMiddleware) WrapModelCall(
	ctx context.Context, request middleware.ModelRequest, handler middleware.ModelHandler,
) (middleware.ModelResponse, error) {
	overridden, err := request.Override(middleware.WithModelSettings(
		map[string]any{"parallel_tool_calls": false}))
	if err != nil {
		// An override failure must not break the call — run unmodified.
		return handler(ctx, request)
	}
	return handler(ctx, overridden)
}
