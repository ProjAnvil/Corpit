package ctxasm

import "fmt"

// BudgetRatio describes how a total token budget is allocated across the
// four context segments managed by ContextAssembler. Ratios should sum to
// ≤ 1.0; BuildBudget clamps the result to Total as a defensive measure.
//
// The defaults follow Anthropic's "minimum high-signal token" principle
// (https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents):
// prioritize recent history (highest signal density), then memory, then
// the scene scaffold, and reserve a generous slice for the model response.
type BudgetRatio struct {
	History  float64
	Memory   float64
	Scene    float64
	Response float64
}

// DefaultBudgetRatio returns the recommended allocation ratios.
//
//   - History 0.50 — recent conversation messages, highest signal density.
//   - Memory  0.15 — query-relevant memories injected per turn.
//   - Scene   0.10 — room header, scene label, instruction footer.
//   - Response 0.25 — reserved for the model's reply so the assembled
//     prompt plus the response cannot overflow the model's window.
func DefaultBudgetRatio() BudgetRatio {
	return BudgetRatio{
		History:  0.50,
		Memory:   0.15,
		Scene:    0.10,
		Response: 0.25,
	}
}

// TokenBudget defines the token allocation across context segments for a
// single agent turn. All allocations are non-negative and their sum is
// guaranteed to be ≤ Total by BuildBudget.
//
// The budget is informed by:
//   - Total: the model's context window minus the system prompt size
//     (measured once at boot via TokenEstimator).
//   - The configured BudgetRatio (DefaultBudgetRatio or a caller-supplied
//     override).
//
// Field semantics:
//
//   - History: recent conversation messages (raw or compacted).
//   - Memory:  query-relevant memory injection (per-turn retrieval).
//   - Scene:   fixed scaffold — room header, scene label, instructions.
//   - Response: reserved for the model's reply; not assembled by
//     ContextAssembler but subtracted from Total to prevent overflow.
type TokenBudget struct {
	Total    int
	History  int
	Memory   int
	Scene    int
	Response int
}

// BuildBudget allocates total tokens across the four segments according to
// ratio. If ratio sums to zero or less the default ratio is used; if it
// exceeds 1.0 the allocations are clamped so that their sum never surpasses
// total. A non-positive total yields a zero budget.
func BuildBudget(total int, ratio BudgetRatio) TokenBudget {
	if total <= 0 {
		return TokenBudget{}
	}
	sum := ratio.History + ratio.Memory + ratio.Scene + ratio.Response
	if sum <= 0 {
		ratio = DefaultBudgetRatio()
		sum = ratio.History + ratio.Memory + ratio.Scene + ratio.Response
	}
	// If the caller-supplied ratio exceeds 1.0, normalise it so the
	// allocations stay within total. Below 1.0 we intentionally leave the
	// slack unused — the assembler can grow the history window into it
	// later (see §4.3.3 "allocation logic").
	if sum > 1.0 {
		ratio.History /= sum
		ratio.Memory /= sum
		ratio.Scene /= sum
		ratio.Response /= sum
	}
	return TokenBudget{
		Total:    total,
		History:  ratioToInt(total, ratio.History),
		Memory:   ratioToInt(total, ratio.Memory),
		Scene:    ratioToInt(total, ratio.Scene),
		Response: ratioToInt(total, ratio.Response),
	}
}

// Sum returns History + Memory + Scene + Response. Callers can use this to
// verify the invariant Sum ≤ Total.
func (b TokenBudget) Sum() int {
	return b.History + b.Memory + b.Scene + b.Response
}

// String renders the budget for diagnostics and logging.
func (b TokenBudget) String() string {
	return fmt.Sprintf(
		"TokenBudget{Total:%d History:%d Memory:%d Scene:%d Response:%d}",
		b.Total, b.History, b.Memory, b.Scene, b.Response,
	)
}

// ratioToInt scales total by r and truncates towards zero so that the sum
// of all four segments never exceeds total (the segment-sum invariant).
// Truncation (rather than round-to-nearest) is what gives us the slack
// described in DSN §4.3.3 — the assembler can grow the history window into
// the unused remainder as the turn evolves.
func ratioToInt(total int, r float64) int {
	if r <= 0 || total <= 0 {
		return 0
	}
	n := int(float64(total) * r)
	if n < 0 {
		n = 0
	}
	return n
}
