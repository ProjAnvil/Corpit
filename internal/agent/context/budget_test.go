package ctxasm

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestDefaultBudgetRatio pins the contract from DSN §4.3.3: History 50%,
// Memory 15%, Scene 10%, Response 25%. Changing these is a design decision
// and should be a conscious update.
func TestDefaultBudgetRatio(t *testing.T) {
	r := DefaultBudgetRatio()
	assert.InDelta(t, 0.50, r.History, 1e-9)
	assert.InDelta(t, 0.15, r.Memory, 1e-9)
	assert.InDelta(t, 0.10, r.Scene, 1e-9)
	assert.InDelta(t, 0.25, r.Response, 1e-9)
	// Sum should be exactly 1.0.
	assert.InDelta(t, 1.0, r.History+r.Memory+r.Scene+r.Response, 1e-9)
}

// TestBuildBudget_DefaultRatio verifies the segment sum invariant: with the
// default ratio the four allocations should fit within Total (allowing for
// rounding error of at most a few tokens).
func TestBuildBudget_DefaultRatio(t *testing.T) {
	const total = 8000
	b := BuildBudget(total, DefaultBudgetRatio())

	assert.Equal(t, total, b.Total)
	// Allocations should be close to the ratio * total.
	assert.InDelta(t, 4000, b.History, 5)  // 50%
	assert.InDelta(t, 1200, b.Memory, 5)   // 15%
	assert.InDelta(t, 800, b.Scene, 5)     // 10%
	assert.InDelta(t, 2000, b.Response, 5) // 25%

	// Invariant: sum ≤ total.
	assert.LessOrEqual(t, b.Sum(), total,
		"segment allocations (%d) must not exceed total (%d)", b.Sum(), total)
}

// TestBuildBudget_ZeroRatioFallback checks that an all-zero ratio falls
// back to the default rather than producing a degenerate zero budget.
func TestBuildBudget_ZeroRatioFallback(t *testing.T) {
	b := BuildBudget(1000, BudgetRatio{})
	def := BuildBudget(1000, DefaultBudgetRatio())
	assert.Equal(t, def, b, "zero ratio should fall back to DefaultBudgetRatio")
}

// TestBuildBudget_OverOneNormalized confirms that a ratio summing to >1.0
// gets normalised so the result still fits within Total.
func TestBuildBudget_OverOneNormalized(t *testing.T) {
	r := BudgetRatio{
		History:  1.0,
		Memory:   0.5,
		Scene:    0.3,
		Response: 0.2,
	} // sum = 2.0
	b := BuildBudget(1000, r)
	assert.LessOrEqual(t, b.Sum(), 1000,
		"over-unit ratio must be normalised so sum ≤ total; got sum=%d for total=1000",
		b.Sum())
	// History should still get the largest share (it had the largest input ratio).
	assert.Greater(t, b.History, b.Memory)
	assert.Greater(t, b.Memory, b.Scene)
}

// TestBuildBudget_NonPositiveTotal asserts the defensive path for invalid
// total values.
func TestBuildBudget_NonPositiveTotal(t *testing.T) {
	for _, total := range []int{0, -1, -1000} {
		b := BuildBudget(total, DefaultBudgetRatio())
		assert.Equal(t, TokenBudget{}, b, "total=%d should yield zero budget", total)
	}
}

// TestBuildBudget_SmallTotal guards against rounding-to-zero on small totals
// — every non-zero default-ratio segment should still get at least 1 token.
func TestBuildBudget_SmallTotal(t *testing.T) {
	b := BuildBudget(10, DefaultBudgetRatio())
	assert.Equal(t, 10, b.Total)
	// All four segments are non-zero per the default ratio.
	assert.Greater(t, b.History, 0)
	assert.Greater(t, b.Memory, 0)
	assert.Greater(t, b.Scene, 0)
	assert.Greater(t, b.Response, 0)
	assert.LessOrEqual(t, b.Sum(), 10)
}

// TestBuildBudget_CustomRatio confirms callers can supply a custom ratio
// (e.g. memory-heavy workload) and it's respected.
func TestBuildBudget_CustomRatio(t *testing.T) {
	r := BudgetRatio{
		History:  0.30,
		Memory:   0.40, // memory-heavy
		Scene:    0.05,
		Response: 0.25,
	}
	b := BuildBudget(10_000, r)
	// Memory should now exceed History.
	assert.Greater(t, b.Memory, b.History)
	assert.InDelta(t, 3000, b.History, 5)
	assert.InDelta(t, 4000, b.Memory, 5)
	assert.InDelta(t, 500, b.Scene, 5)
	assert.InDelta(t, 2500, b.Response, 5)
}

// TestTokenBudget_String confirms the Stringer output is non-empty and
// contains the four segment names (useful for log assertions).
func TestTokenBudget_String(t *testing.T) {
	b := BuildBudget(1000, DefaultBudgetRatio())
	s := b.String()
	for _, want := range []string{"Total", "History", "Memory", "Scene", "Response"} {
		assert.Contains(t, s, want)
	}
}
