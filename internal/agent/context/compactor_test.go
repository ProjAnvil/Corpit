package ctxasm

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// fakeProvider is a stub provider.AIProvider for the compactor tests. It
// returns a fixed summary text when queried, capturing the last prompt
// so tests can inspect it.
type fakeProvider struct {
	lastPrompt string
	summary    string
	err        error
	calls      int
}

func (f *fakeProvider) Name() string               { return "fake" }
func (f *fakeProvider) Ping(context.Context) error { return nil }
func (f *fakeProvider) QuerySync(_ context.Context, prompt string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	f.calls++
	f.lastPrompt = prompt
	if f.err != nil {
		return nil, f.err
	}
	return []provider.ProviderMessage{
		{Role: provider.RoleAssistant, Content: []provider.ContentBlock{
			{Type: provider.ContentText, Text: f.summary},
		}},
	}, nil
}
func (f *fakeProvider) SupportsTools() bool { return false }
func (f *fakeProvider) Close() error        { return nil }

// longMsgs returns n messages of approximately known token weight each
// so the estimator drives the compactor's trigger reliably.
func longMsgs(n int) []*repository.Message {
	// Each content is ~200 chars → ~50 tiktoken tokens (or 50 chars-estimator tokens).
	body := strings.Repeat("The brown fox jumped over the fence. ", 5)
	out := make([]*repository.Message, n)
	for i := 0; i < n; i++ {
		out[i] = &repository.Message{
			ID:       "m" + string(rune('A'+i)),
			SenderID: "agent-x",
			Type:     repository.MessageTypeText,
			Content:  body,
		}
	}
	return out
}

// TestCompactor_NoCompactionUnderThreshold asserts that when the total
// token estimate fits within the budget's threshold, the compactor returns
// the raw messages unchanged with Compacted=false.
func TestCompactor_NoCompactionUnderThreshold(t *testing.T) {
	est := NewCharsEstimator()
	prov := &fakeProvider{summary: "should not be called"}
	c := NewConversationCompactor(est, prov)

	// 5 messages at ~200 chars each → ~250 chars-tokens. Budget 1000 →
	// threshold 900. Well under → no compaction.
	msgs := longMsgs(5)
	res, err := c.Compact(context.Background(), msgs, 1000)
	require.NoError(t, err)
	require.NotNil(t, res)

	assert.False(t, res.Compacted, "must not compact when under threshold")
	assert.Empty(t, res.Summary, "no summary when not compacted")
	assert.Equal(t, msgs, res.RecentMsgs, "must return original slice unchanged")
	assert.Equal(t, 0, prov.calls, "LLM must not be invoked")
}

// TestCompactor_TriggersOnTokenThreshold checks that exceeding the budget
// threshold triggers compaction, produces a non-empty summary, and keeps
// recent messages within budget.
func TestCompactor_TriggersOnTokenThreshold(t *testing.T) {
	est := NewCharsEstimator()
	prov := &fakeProvider{summary: "Summary of earlier discussion."}
	c := NewConversationCompactor(est, prov)

	// 50 messages at ~200 chars each = ~10k tokens. Budget 1000 → well
	// over the 900 threshold → must compact.
	msgs := longMsgs(50)
	res, err := c.Compact(context.Background(), msgs, 1000)
	require.NoError(t, err)

	require.True(t, res.Compacted, "must compact when over threshold")
	assert.NotEmpty(t, res.Summary)
	assert.Equal(t, "Summary of earlier discussion.", res.Summary)
	assert.NotEmpty(t, res.RecentMsgs, "recent window must keep at least one message")
	assert.Less(t, len(res.RecentMsgs), len(msgs), "recent window must be smaller than full history after compaction")
	assert.Equal(t, 1, prov.calls, "LLM must be invoked exactly once")
	// Prompt should embed the DSN Appendix B preamble.
	assert.Contains(t, prov.lastPrompt, "You are summarizing a conversation")
	assert.Contains(t, prov.lastPrompt, "=== Messages to summarize ===")
}

// TestCompactor_TriggersOnCountFallback confirms the defensive count
// trigger fires when the estimator returns 0 (e.g. tiktoken loading
// failed and charsEstimator is replaced with a no-op).
func TestCompactor_TriggersOnCountFallback(t *testing.T) {
	// zeroEstimator always returns 0 — simulates broken estimator.
	zeroEst := zeroEstimator{}
	prov := &fakeProvider{summary: "Fallback summary."}
	c := NewConversationCompactor(zeroEst, prov,
		WithCompactionTrigger(CompactionTrigger{TokenThreshold: 1000, MessageCountFallback: 5}),
	)

	// 10 messages, all 0 tokens. Count exceeds MessageCountFallback=5.
	msgs := longMsgs(10)
	res, err := c.Compact(context.Background(), msgs, 1000)
	require.NoError(t, err)
	require.True(t, res.Compacted, "must trigger via count fallback")
	assert.NotEmpty(t, res.Summary)
}

// zeroEstimator is an estimator that always returns 0 — used to exercise
// the count-fallback trigger path.
type zeroEstimator struct{}

func (zeroEstimator) Estimate(string) int { return 0 }

// TestCompactor_NoProviderDegradesGracefully checks the offline fallback
// path: with a nil provider, the compactor keeps the recent window and
// silently drops older messages rather than failing.
func TestCompactor_NoProviderDegradesGracefully(t *testing.T) {
	est := NewCharsEstimator()
	c := NewConversationCompactor(est, nil) // nil provider

	msgs := longMsgs(50)
	res, err := c.Compact(context.Background(), msgs, 1000)
	require.NoError(t, err)

	assert.False(t, res.Compacted, "without provider, no summary can be produced")
	assert.Empty(t, res.Summary)
	assert.NotEmpty(t, res.RecentMsgs, "must still keep a recent window")
	assert.Less(t, len(res.RecentMsgs), len(msgs), "older messages must be dropped")
}

// TestCompactor_LLMErrorDegradesGracefully checks that an LLM error does
// not propagate; instead the recent window is returned without a summary.
func TestCompactor_LLMErrorDegradesGracefully(t *testing.T) {
	est := NewCharsEstimator()
	prov := &fakeProvider{err: errors.New("simulated LLM outage")}
	c := NewConversationCompactor(est, prov)

	msgs := longMsgs(50)
	res, err := c.Compact(context.Background(), msgs, 1000)
	require.NoError(t, err, "LLM errors must NOT propagate from Compact")
	assert.False(t, res.Compacted)
	assert.Empty(t, res.Summary)
	assert.NotEmpty(t, res.RecentMsgs)
}

// TestCompactor_EmptySummaryDegradesGracefully checks that an empty LLM
// response is treated as a failed compaction.
func TestCompactor_EmptySummaryDegradesGracefully(t *testing.T) {
	est := NewCharsEstimator()
	prov := &fakeProvider{summary: "   "} // whitespace-only
	c := NewConversationCompactor(est, prov)

	msgs := longMsgs(50)
	res, err := c.Compact(context.Background(), msgs, 1000)
	require.NoError(t, err)
	assert.False(t, res.Compacted)
	assert.Empty(t, res.Summary)
}

// TestCompactor_EmptyInputShortCircuit verifies that empty input is a
// no-op.
func TestCompactor_EmptyInputShortCircuit(t *testing.T) {
	c := NewConversationCompactor(NewCharsEstimator(), &fakeProvider{})
	res, err := c.Compact(context.Background(), nil, 1000)
	require.NoError(t, err)
	assert.False(t, res.Compacted)
	assert.Empty(t, res.RecentMsgs)
}

// TestCompactor_ZeroBudgetShortCircuit verifies that budget=0 returns the
// raw input without compaction.
func TestCompactor_ZeroBudgetShortCircuit(t *testing.T) {
	c := NewConversationCompactor(NewCharsEstimator(), &fakeProvider{})
	msgs := longMsgs(5)
	res, err := c.Compact(context.Background(), msgs, 0)
	require.NoError(t, err)
	assert.False(t, res.Compacted)
	assert.Equal(t, msgs, res.RecentMsgs)
}

// TestCompactor_SummaryFitsBudget verifies the post-compaction invariant
// summary_tokens + recent_tokens ≤ budget.
func TestCompactor_SummaryFitsBudget(t *testing.T) {
	est := NewCharsEstimator()
	prov := &fakeProvider{summary: strings.Repeat("Summary line. ", 20)} // ~260 chars
	c := NewConversationCompactor(est, prov)

	const budget = 1000
	msgs := longMsgs(50)
	res, err := c.Compact(context.Background(), msgs, budget)
	require.NoError(t, err)
	require.True(t, res.Compacted)

	recentTokens := 0
	for _, m := range res.RecentMsgs {
		recentTokens += tokenCost(est, m.Content)
	}
	total := res.SummaryTokens + recentTokens
	assert.LessOrEqual(t, total, budget,
		"summary (%d) + recent (%d) = %d must fit within budget %d",
		res.SummaryTokens, recentTokens, total, budget)
}

// TestCompactor_AllRecentFitSkipsSummary covers the edge case where the
// entire history fits within the recent window even though the trigger
// threshold was exceeded — in that case there's nothing older to summarise.
func TestCompactor_AllRecentFitSkipsSummary(t *testing.T) {
	// Tiny messages that all fit in recent budget. Token total is small,
	// so we override the trigger to force the compact path.
	est := NewCharsEstimator()
	prov := &fakeProvider{summary: "unused"}
	c := NewConversationCompactor(est, prov,
		WithCompactionTrigger(CompactionTrigger{TokenThreshold: 1, MessageCountFallback: 100}),
	)

	msgs := []*repository.Message{
		{SenderID: "a", Content: "hi", Type: repository.MessageTypeText},
		{SenderID: "b", Content: "yo", Type: repository.MessageTypeText},
	}
	res, err := c.Compact(context.Background(), msgs, 10_000)
	require.NoError(t, err)
	// Threshold was tiny so compaction engaged, but all messages fit in
	// recent window → no summary produced.
	assert.False(t, res.Compacted, "should not produce summary when nothing is left to summarise")
	assert.Empty(t, res.Summary)
	assert.NotEmpty(t, res.RecentMsgs)
	assert.Equal(t, 0, prov.calls)
}

// TestCompactor_CustomTriggerOverride confirms WithCompactionTrigger
// overrides the default budget-derived trigger.
func TestCompactor_CustomTriggerOverride(t *testing.T) {
	est := NewCharsEstimator()
	prov := &fakeProvider{summary: "x"}
	c := NewConversationCompactor(est, prov,
		WithCompactionTrigger(CompactionTrigger{
			TokenThreshold:       1_000_000, // very high — should never fire on tokens
			MessageCountFallback: 1_000_000,
		}),
	)

	msgs := longMsgs(50)
	res, err := c.Compact(context.Background(), msgs, 1000)
	require.NoError(t, err)
	assert.False(t, res.Compacted, "with trigger set very high, compaction must not fire")
	assert.Equal(t, 0, prov.calls)
}

// TestBuildCompactionPrompt_PreservesMessages checks that the prompt
// includes every older message body verbatim so the LLM sees all the
// material it needs to summarise.
func TestBuildCompactionPrompt_PreservesMessages(t *testing.T) {
	msgs := []*repository.Message{
		{SenderID: "alice", Content: "Decided to ship Friday.", Type: repository.MessageTypeText},
		{SenderID: "bob", Content: "Noted, will prepare the release notes.", Type: repository.MessageTypeText},
	}
	p := buildCompactionPrompt(msgs)
	assert.Contains(t, p, "alice")
	assert.Contains(t, p, "Decided to ship Friday.")
	assert.Contains(t, p, "bob")
	assert.Contains(t, p, "will prepare the release notes")
	assert.Contains(t, p, "Decisions and rationale")
	assert.Contains(t, p, "@mentions")
}

// TestCompactor_SummaryExceedsBudgetFallsBackCount pins the QA-found
// invariant (DSN_36 batch 2 块 B): when the LLM returns a summary whose
// own token count exceeds the budget — leaving no room for any recent
// messages — Compact MUST NOT report Compacted=true with an over-budget
// summary and empty recentMsgs. Instead it falls back to count-based
// truncation of the raw history and reports Compacted=false.
//
// Constructed scenario (charsEstimator returns len/4):
//   - budget = 50 tokens (threshold override = 45)
//   - input: 50 long messages, each ~185 chars → ~47 tokens/msg → ~2.3k
//     tokens total, well over threshold → compaction triggers.
//   - fake LLM returns a 300-char summary → charsEstimator yields 75
//     tokens → exceeds the 50-token budget on its own.
//
// Expected output:
//   - Compacted == false (summary could not be honoured)
//   - Summary == "" (the over-budget summary was discarded)
//   - RecentMsgs == last MessageCountFallback messages of the input
//     (count-based fallback, NOT empty)
//   - LLM was invoked exactly once (the over-budget summary came from a
//     real call — we don't retry)
func TestCompactor_SummaryExceedsBudgetFallsBackCount(t *testing.T) {
	est := NewCharsEstimator()
	// 300 chars / 4 = 75 tokens under charsEstimator.
	overBudgetSummary := strings.Repeat("x", 300)
	// Sanity check the estimator produces the expected 75-token count so
	// the test fails loudly (rather than silently passing) if the
	// estimator formula ever changes.
	require.Equal(t, 75, est.Estimate(overBudgetSummary),
		"test setup invariant: 300-char summary must estimate to 75 tokens")

	prov := &fakeProvider{summary: overBudgetSummary}

	const messageCountFallback = 8
	c := NewConversationCompactor(est, prov,
		WithCompactionTrigger(CompactionTrigger{
			TokenThreshold:       45,
			MessageCountFallback: messageCountFallback,
		}),
	)

	// 50 long messages: each ~185 chars → ~47 tokens. Triggers compaction.
	msgs := longMsgs(50)
	const budget = 50
	res, err := c.Compact(context.Background(), msgs, budget)
	require.NoError(t, err, "Compact must not propagate errors on over-budget summary")

	require.False(t, res.Compacted,
		"over-budget summary must NOT be reported as Compacted=true")
	assert.Empty(t, res.Summary,
		"over-budget summary must be discarded, not returned")
	assert.NotEmpty(t, res.RecentMsgs,
		"count-based fallback must keep at least one message")
	assert.Equal(t, messageCountFallback, len(res.RecentMsgs),
		"count-based fallback must keep exactly MessageCountFallback messages")
	// The fallback window must be the LAST N messages (most recent).
	assert.Equal(t, msgs[len(msgs)-messageCountFallback:], res.RecentMsgs)
	assert.Equal(t, 1, prov.calls,
		"LLM must be invoked exactly once — over-budget summary is not retried")

	// Invariant: when Compacted=true, summary_tokens + recent_tokens ≤
	// budget. Here Compacted=false so the invariant is vacuously satisfied;
	// but we additionally check that no summary leaks into the output.
	assert.Equal(t, 0, res.SummaryTokens)
}

// TestFallbackCountTruncate_Cases exercises the fallbackCountTruncate
// helper directly — the count-based truncation used when compaction
// cannot produce a usable summary.
func TestFallbackCountTruncate_Cases(t *testing.T) {
	msgs := []*repository.Message{
		{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}, {ID: "5"},
	}
	cases := []struct {
		name     string
		maxCount int
		wantIDs  []string
	}{
		{"maxCount=3 keeps last 3", 3, []string{"3", "4", "5"}},
		{"maxCount=0 returns all (no truncation)", 0, []string{"1", "2", "3", "4", "5"}},
		{"maxCount<0 returns all", -1, []string{"1", "2", "3", "4", "5"}},
		{"maxCount>=len returns all", 5, []string{"1", "2", "3", "4", "5"}},
		{"maxCount=1 keeps only last", 1, []string{"5"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := fallbackCountTruncate(msgs, tc.maxCount)
			gotIDs := make([]string, len(got))
			for i, m := range got {
				gotIDs[i] = m.ID
			}
			assert.Equal(t, tc.wantIDs, gotIDs)
		})
	}

	// Nil input must not panic.
	assert.NotPanics(t, func() {
		got := fallbackCountTruncate(nil, 3)
		assert.Nil(t, got)
	})
}
