package ctxasm

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// SummaryBufferResult holds the output of a ConversationCompactor.Compact
// pass. It is the in-memory representation of the SummaryBuffer window
// (DSN §4.4.1): an optional compressed summary of older messages plus a
// list of recent raw messages that fit within the remaining budget.
type SummaryBufferResult struct {
	// Summary is the compressed text of older messages. Empty when no
	// compaction was needed (Compacted=false) or when compaction ran but
	// produced no summary text (defensive — callers should treat empty
	// Summary as "no summary to inject").
	Summary string

	// RecentMsgs is the chronological list of raw messages kept within
	// the (budget - summary tokens) window. Always non-nil (may be empty
	// when the input was empty).
	RecentMsgs []*repository.Message

	// SummaryTokens is the estimator-derived token count of Summary.
	// Zero when Summary is empty. Useful for observability and for the
	// assembler to validate that summary + recent fits within budget.
	SummaryTokens int

	// Compacted is true when compaction was actually applied (i.e. some
	// older messages were folded into Summary rather than rendered
	// verbatim). False when the input already fit within budget and no
	// compression was performed.
	Compacted bool
}

// ConversationCompactor implements the SummaryBuffer compaction strategy
// described in DSN §4.4. It maintains a rolling summary of older
// conversation messages and a window of recent raw messages, fitting
// within a token budget.
//
// Phase 1 ships the synchronous Compact interface only. The asynchronous
// cache + goroutine wrapper (DSN §4.4.5) is deferred to step 1.5 when the
// assembler is wired into RoomScheduler.
type ConversationCompactor interface {
	Compact(ctx context.Context, msgs []*repository.Message, budget int) (*SummaryBufferResult, error)
}

// CompactionTrigger configures when Compact decides to actually compact
// rather than passing the raw messages through verbatim (DSN §4.4.4).
//
//   - TokenThreshold: when estimated tokens of the full history exceed
//     this value, compaction triggers. Default: budget * 0.9 (leave 10%
//     headroom to absorb minor estimation drift on the next turn).
//   - MessageCountFallback: when message count exceeds this value AND
//     the token estimator returned 0 (i.e. unavailable), compaction
//     triggers as a defensive fallback. Default: 30 (50% above the
//     legacy hardcoded 20-message limit).
//
// A zero-value CompactionTrigger is replaced by DefaultCompactionTrigger
// at construction time.
type CompactionTrigger struct {
	TokenThreshold       int
	MessageCountFallback int
}

// DefaultCompactionTrigger builds a CompactionTrigger from a budget using
// the DSN §4.4.4 defaults: TokenThreshold = budget * 0.9,
// MessageCountFallback = 30.
func DefaultCompactionTrigger(budget int) CompactionTrigger {
	return CompactionTrigger{
		TokenThreshold:       budget * 9 / 10,
		MessageCountFallback: 30,
	}
}

// CompactorOption configures a summaryBufferCompactor at construction time.
type CompactorOption func(*summaryBufferCompactor)

// WithCompactionTrigger overrides the default trigger derived from each
// Compact call's budget.
func WithCompactionTrigger(t CompactionTrigger) CompactorOption {
	return func(c *summaryBufferCompactor) {
		c.triggerOverride = &t
	}
}

// WithCompactorLogger supplies a structured logger; defaults to slog.Default().
func WithCompactorLogger(l *slog.Logger) CompactorOption {
	return func(c *summaryBufferCompactor) {
		if l != nil {
			c.logger = l
		}
	}
}

// summaryBufferCompactor is the production ConversationCompactor (DSN §4.4).
// It uses an injected provider.AIProvider for the summarisation LLM call.
type summaryBufferCompactor struct {
	est             TokenEstimator
	prov            provider.AIProvider
	triggerOverride *CompactionTrigger
	logger          *slog.Logger
}

// NewConversationCompactor constructs a ConversationCompactor backed by the
// given TokenEstimator (for budget bookkeeping) and provider.AIProvider
// (for the summarisation LLM call). Either may be nil:
//
//   - nil estimator → charsEstimator fallback.
//   - nil provider  → compaction always falls back to count-based
//     truncation (the LLM call is skipped). This is useful in tests and
//     in offline/bootstrap paths.
func NewConversationCompactor(est TokenEstimator, prov provider.AIProvider, opts ...CompactorOption) ConversationCompactor {
	if est == nil {
		est = NewCharsEstimator()
	}
	c := &summaryBufferCompactor{
		est:    est,
		prov:   prov,
		logger: slog.Default(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Compact implements ConversationCompactor.
//
// Flow (DSN §4.4.4 + §4.4.5 synchronous path):
//
//  1. Compute total token estimate of msgs.
//  2. Apply trigger: if both totalTokens ≤ TokenThreshold and len(msgs) ≤
//     MessageCountFallback, return {RecentMsgs: msgs, Compacted: false}.
//  3. Split msgs into recent window (fits within recentBudget) and
//     oldMsgs (everything earlier).
//  4. If oldMsgs is empty (everything fit into recent), return without
//     compaction.
//  5. Build the compaction prompt (DSN Appendix B), call prov.QuerySync,
//     extract text.
//  6. If the LLM call fails or yields an empty summary, fall back to
//     keeping a larger recent window (no summary).
//  7. Return {Summary, RecentMsgs, SummaryTokens, Compacted: true}.
func (c *summaryBufferCompactor) Compact(ctx context.Context, msgs []*repository.Message, budget int) (*SummaryBufferResult, error) {
	trigger := c.triggerFor(budget)

	// Defensive: empty input or zero budget short-circuits.
	if len(msgs) == 0 {
		return &SummaryBufferResult{RecentMsgs: msgs}, nil
	}
	if budget <= 0 {
		// No budget to compact into — return the raw messages and let
		// the caller decide. Compacted stays false.
		return &SummaryBufferResult{RecentMsgs: msgs}, nil
	}

	totalTokens := sumTokens(c.est, msgs)
	needCompact := totalTokens > trigger.TokenThreshold
	if !needCompact && totalTokens == 0 && len(msgs) > trigger.MessageCountFallback {
		// Estimator returned 0 (unavailable) and the count exceeds the
		// fallback threshold — trigger defensively.
		needCompact = true
	}
	if !needCompact {
		return &SummaryBufferResult{RecentMsgs: msgs, Compacted: false}, nil
	}

	// Reserve ~30% of the budget for the summary, the rest for the
	// recent raw-message window. Walk backwards from the latest message
	// to fill the recent window greedily; anything older becomes summary
	// material.
	recentBudget := budget * 7 / 10
	if recentBudget < 1 {
		recentBudget = 1
	}
	recentCount, recentSpent := fitRecentBackward(c.est, msgs, recentBudget)
	splitIdx := len(msgs) - recentCount
	if splitIdx <= 0 {
		// Everything fit into recent. If we got here via the count-based
		// fallback (estimator returning 0 → all messages look like 1
		// token each), we still want to honour the compaction trigger by
		// forcing a defensive 50/50 split so there's material to
		// summarise. If we got here via the token path on a real
		// estimator it means the budget genuinely fits everything and
		// we should NOT produce a redundant summary.
		if totalTokens == 0 && len(msgs) > 1 {
			splitIdx = len(msgs) / 2
			if splitIdx < 1 {
				splitIdx = 1
			}
			// Recompute recentSpent for the new window.
			recentMsgs := msgs[splitIdx:]
			recentSpent = sumTokens(c.est, recentMsgs)
		} else {
			return &SummaryBufferResult{
				RecentMsgs: msgs[len(msgs)-recentCount:],
				Compacted:  false,
			}, nil
		}
	}
	oldMsgs := msgs[:splitIdx]
	recentMsgs := msgs[splitIdx:]

	// No LLM provider → keep recent window as-is, drop the older ones
	// without summarising. This is the offline fallback path.
	if c.prov == nil {
		return &SummaryBufferResult{
			RecentMsgs:    recentMsgs,
			Compacted:     false, // not "compacted" — we just truncated
			SummaryTokens: 0,
		}, nil
	}

	summary, err := c.summarize(ctx, oldMsgs)
	if err != nil {
		// LLM call failed — degrade gracefully: keep the recent window,
		// drop the older messages, do not claim compaction succeeded.
		c.logger.Warn("compaction LLM call failed; dropping older messages without summary",
			"error", err, "dropped", len(oldMsgs))
		return &SummaryBufferResult{
			RecentMsgs: recentMsgs,
			Compacted:  false,
		}, nil
	}
	if strings.TrimSpace(summary) == "" {
		c.logger.Warn("compaction LLM returned empty summary; dropping older messages without summary",
			"dropped", len(oldMsgs))
		return &SummaryBufferResult{
			RecentMsgs: recentMsgs,
			Compacted:  false,
		}, nil
	}

	summaryTokens := c.est.Estimate(summary)

	// Defensive: if summary ballooned beyond budget, drop the most recent
	// entries from recentMsgs until summaryTokens + recentSpent ≤ budget.
	for summaryTokens+recentSpent > budget && len(recentMsgs) > 0 {
		drop := recentMsgs[0]
		cost := tokenCost(c.est, drop.Content)
		recentSpent -= cost
		recentMsgs = recentMsgs[1:]
	}

	// Hardened (DSN_36 batch 2 block B, QA-tracked): if the LLM-produced
	// summary ITSELF exceeds the budget — even with an empty recent
	// window — we cannot use it. Previously the loop above would drain
	// recentMsgs to zero and still report Compacted=true, leaking an
	// over-budget summary into the assembled prompt. Fall back instead to
	// pure count-based truncation of the original message list (the
	// MessageCountFallback knob) and report Compacted=false so the caller
	// knows compaction did not actually succeed. This keeps the invariant
	// "summary_tokens + recent_tokens ≤ budget" holding on every return
	// path with Compacted=true.
	if summaryTokens > budget {
		c.logger.Warn("compaction summary exceeds budget; discarding summary and falling back to count-based truncation",
			"summary_tokens", summaryTokens, "budget", budget,
			"message_count_fallback", trigger.MessageCountFallback)
		return &SummaryBufferResult{
			RecentMsgs: fallbackCountTruncate(msgs, trigger.MessageCountFallback),
			Compacted:  false,
		}, nil
	}

	return &SummaryBufferResult{
		Summary:       summary,
		RecentMsgs:    recentMsgs,
		SummaryTokens: summaryTokens,
		Compacted:     true,
	}, nil
}

// triggerFor resolves the effective CompactionTrigger for a single Compact
// call, applying the override (if set) or DefaultCompactionTrigger(budget).
func (c *summaryBufferCompactor) triggerFor(budget int) CompactionTrigger {
	if c.triggerOverride != nil {
		return *c.triggerOverride
	}
	return DefaultCompactionTrigger(budget)
}

// summarize calls the LLM with DSN Appendix B's compaction prompt and
// extracts the text response.
func (c *summaryBufferCompactor) summarize(ctx context.Context, oldMsgs []*repository.Message) (string, error) {
	prompt := buildCompactionPrompt(oldMsgs)
	resp, err := c.prov.QuerySync(ctx, prompt, nil)
	if err != nil {
		return "", fmt.Errorf("compaction llm call: %w", err)
	}
	return extractProviderText(resp), nil
}

// SummarizeMessages folds a message window into one summary using the same
// DSN Appendix B prompt as the per-turn compactor. Exported so the manual
// /compact command can produce a room-level summary that every agent shares.
func SummarizeMessages(ctx context.Context, prov provider.AIProvider, msgs []*repository.Message) (string, error) {
	if prov == nil {
		return "", fmt.Errorf("no provider available for summarization")
	}
	if len(msgs) == 0 {
		return "", nil
	}
	resp, err := prov.QuerySync(ctx, buildCompactionPrompt(msgs), nil)
	if err != nil {
		return "", fmt.Errorf("summarization llm call: %w", err)
	}
	return strings.TrimSpace(extractProviderText(resp)), nil
}

// extractProviderText concatenates all text content blocks from a
// provider response. Mirrors the pattern in
// internal/memory/distill.go:68-75.
func extractProviderText(msgs []provider.ProviderMessage) string {
	var sb strings.Builder
	for _, m := range msgs {
		for _, b := range m.Content {
			if b.Type == provider.ContentText {
				sb.WriteString(b.Text)
			}
		}
	}
	return sb.String()
}

// buildCompactionPrompt renders the DSN §Appendix B compaction prompt
// template, interpolating the older-message list as the input to summarise.
func buildCompactionPrompt(oldMsgs []*repository.Message) string {
	var sb strings.Builder
	sb.WriteString(compactionPromptPreamble)
	sb.WriteString("\n=== Messages to summarize ===\n")
	for _, m := range oldMsgs {
		fmt.Fprintf(&sb, "[%s] %s\n", m.SenderID, m.Content)
	}
	sb.WriteString("\n=== Summary ===\n")
	return sb.String()
}

// compactionPromptPreamble is the verbatim prompt body from DSN §Appendix B.
// Kept as a const so it is easy to grep and update if Anthropic refines
// the compaction guidance.
const compactionPromptPreamble = `You are summarizing a conversation to fit within a context budget.
Read the messages below and produce a concise summary that preserves:

1. **Decisions and rationale**: What was decided, why, and by whom.
2. **@mentions**: Who was addressed and for what purpose.
3. **Unresolved issues**: Open questions, pending tasks, disagreements.
4. **Key facts**: Important information established during the discussion.
5. **Action items**: Tasks assigned, with assignee and deadline if mentioned.

DISCARD:
- Redundant or repeated messages
- filler responses ("I agree", "Good point")
- [PASS] signals
- System messages about room state changes

Format the summary as a brief narrative paragraph (3-5 sentences),
followed by a bullet list of action items if any.`

// sumTokens returns the raw estimated token count for a slice of messages.
// It deliberately uses est.Estimate directly (rather than tokenCost) so
// that a broken / unavailable estimator surfaces as a 0 total — which is
// what the count-fallback trigger in Compact relies on.
func sumTokens(est TokenEstimator, msgs []*repository.Message) int {
	total := 0
	for _, m := range msgs {
		total += est.Estimate(m.Content)
	}
	return total
}

// tokenCost returns est.Estimate(text), but never less than 1 so that
// "free" 0-token messages cannot make the budget math believe an infinite
// number of messages fit. Returns 0 only for the empty-string case.
func tokenCost(est TokenEstimator, text string) int {
	if text == "" {
		return 0
	}
	n := est.Estimate(text)
	if n < 1 {
		n = 1
	}
	return n
}

// fitRecentBackward walks msgs from the end backwards, accumulating token
// costs until adding the next message would exceed budget. Returns the
// count of messages that fit and their total token cost. When every
// message is tiny (estimator returns 1 each), at least one message is
// always kept so callers never see an empty recent window on non-empty
// input.
func fitRecentBackward(est TokenEstimator, msgs []*repository.Message, budget int) (count, spent int) {
	if len(msgs) == 0 || budget <= 0 {
		return 0, 0
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		cost := tokenCost(est, msgs[i].Content)
		if spent+cost > budget {
			break
		}
		spent += cost
		count++
	}
	if count == 0 {
		// Always keep at least the latest message — better to overflow
		// slightly than to render a context with zero history.
		count = 1
		spent = tokenCost(est, msgs[len(msgs)-1].Content)
	}
	return count, spent
}

// fallbackCountTruncate keeps the last `maxCount` messages from msgs in
// chronological order. Used when the compactor cannot produce a usable
// summary (LLM failure, summary exceeds budget, etc.) and must fall back
// to pure count-based truncation of the raw history. When maxCount <= 0
// or maxCount >= len(msgs), the full slice is returned unchanged.
//
// This is the count-based fallback referenced by DSN §4.4.4
// (MessageCountFallback). It deliberately ignores token costs so callers
// get a deterministic "last N messages" window even when the estimator
// is unavailable or returns 0.
func fallbackCountTruncate(msgs []*repository.Message, maxCount int) []*repository.Message {
	if maxCount <= 0 || maxCount >= len(msgs) {
		return msgs
	}
	return msgs[len(msgs)-maxCount:]
}
