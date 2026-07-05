package memory

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMergeByRRF_Formula verifies the Reciprocal Rank Fusion math against
// hand-computed scores. Uses fully synthetic SearchResult slices so the test
// is independent of any engine behaviour.
//
// With k=60, weights (0.3, 0.7):
//
//	A: rank 1 in fts5, rank 1 in vec → 0.3/61 + 0.7/61 = 0.00492 + 0.01148 = 0.01640
//	B: rank 2 in fts5 only           → 0.3/62                 = 0.00484
//	C: rank 2 in vec only            →                 0.7/62 = 0.01129
//	D: rank 3 in fts5, absent in vec → 0.3/63                 = 0.00476
//
// So expected order is A > C > B > D.
func TestMergeByRRF_Formula(t *testing.T) {
	fts5Results := []SearchResult{
		{ID: "A", Content: "alpha fts5-rank1"},
		{ID: "B", Content: "beta fts5-rank2"},
		{ID: "D", Content: "delta fts5-rank3"},
	}
	vecResults := []SearchResult{
		{ID: "A", Content: "alpha vec-rank1"},
		{ID: "C", Content: "charlie vec-rank2"},
	}

	merged := mergeByRRF(fts5Results, vecResults, 0.3, 0.7, 10)

	require.Len(t, merged, 4, "all four unique IDs must appear")
	assert.Equal(t, "A", merged[0].ID, "A appears at rank 1 in both → highest fused score")
	assert.Equal(t, "C", merged[1].ID, "C at vec rank 2 with 0.7 weight beats B at fts5 rank 2 with 0.3 weight")
	assert.Equal(t, "B", merged[2].ID)
	assert.Equal(t, "D", merged[3].ID, "D only in fts5 at rank 3 with 0.3 weight → lowest fused score")

	// Verify the exact fused score for the consensus result. The actual
	// value isn't exposed in SearchResult, so we re-derive it here as a
	// regression check on the formula.
	wantA := 0.3/(rrfConstant+1) + 0.7/(rrfConstant+1)
	assert.InDelta(t, 0.01639, wantA, 1e-4, "consensus top result must score ~0.0164 with k=60, weights 0.3/0.7")
}

// TestMergeByRRF_ConsensusBeatsSingleListTop is the headline RRF property:
// a result that appears at low rank in both lists can OUTRANK a result that
// appears at top rank in only one list, because the consensus bonus (two
// terms in the sum) can exceed a single high-ranked term.
func TestMergeByRRF_ConsensusBeatsSingleListTop(t *testing.T) {
	// X appears at fts5 rank 1 only.
	// Y appears at fts5 rank 5 AND vec rank 5.
	// fts5 rank 1 score with weight 0.5 = 0.5/61 = 0.00820
	// vec rank 5 + fts5 rank 5 score = 0.5/65 + 0.5/65 = 0.00769 + 0.00769 = 0.01538
	// Y wins because of the consensus bonus.
	fts5Results := []SearchResult{
		{ID: "X"},
		{ID: "filler-1"},
		{ID: "filler-2"},
		{ID: "filler-3"},
		{ID: "Y"},
	}
	vecResults := []SearchResult{
		{ID: "filler-v1"},
		{ID: "filler-v2"},
		{ID: "filler-v3"},
		{ID: "filler-v4"},
		{ID: "Y"},
	}

	merged := mergeByRRF(fts5Results, vecResults, 0.5, 0.5, 10)
	require.GreaterOrEqual(t, len(merged), 2)
	assert.Equal(t, "Y", merged[0].ID, "consensus result Y must outrank single-list top X")
}

// TestMergeByRRF_LimitCap verifies the limit parameter caps the output.
func TestMergeByRRF_LimitCap(t *testing.T) {
	fts5 := []SearchResult{{ID: "A"}, {ID: "B"}, {ID: "C"}, {ID: "D"}}
	vec := []SearchResult{{ID: "E"}, {ID: "F"}}

	merged := mergeByRRF(fts5, vec, 0.5, 0.5, 3)
	assert.Len(t, merged, 3, "output must be capped at limit=3")
}

// TestMergeByRRF_Deduplication verifies that the same ID appearing in both
// lists produces a SINGLE entry in the merged output (not a duplicate).
func TestMergeByRRF_Deduplication(t *testing.T) {
	fts5 := []SearchResult{{ID: "shared", Content: "from-fts5"}}
	vec := []SearchResult{{ID: "shared", Content: "from-vec"}}

	merged := mergeByRRF(fts5, vec, 0.5, 0.5, 10)
	require.Len(t, merged, 1, "shared ID must be deduplicated to a single entry")
	// First-seen wins: fts5 is processed first, so its Content is kept.
	assert.Equal(t, "from-fts5", merged[0].Content)
}

// TestMergeByRRF_EmptyInputs verifies graceful handling of empty inputs.
func TestMergeByRRF_EmptyInputs(t *testing.T) {
	t.Run("both empty", func(t *testing.T) {
		merged := mergeByRRF(nil, nil, 0.3, 0.7, 10)
		assert.Empty(t, merged)
	})
	t.Run("fts5 empty", func(t *testing.T) {
		merged := mergeByRRF(nil, []SearchResult{{ID: "A"}}, 0.3, 0.7, 10)
		assert.Len(t, merged, 1)
		assert.Equal(t, "A", merged[0].ID)
	})
	t.Run("vec empty", func(t *testing.T) {
		merged := mergeByRRF([]SearchResult{{ID: "B"}}, nil, 0.3, 0.7, 10)
		assert.Len(t, merged, 1)
		assert.Equal(t, "B", merged[0].ID)
	})
}

// TestNormalizeHybridWeights verifies the documented default-when-both-zero
// rule and the one-sided-zero leniency that lets operators exclude a single
// engine from the fusion without falling back to defaults.
func TestNormalizeHybridWeights(t *testing.T) {
	cases := []struct {
		name      string
		fts5W     float64
		vecW      float64
		wantFts5  float64
		wantVec   float64
	}{
		{"both zero → defaults", 0.0, 0.0, 0.3, 0.7},
		{"both non-zero → as-is", 0.4, 0.6, 0.4, 0.6},
		{"only fts5 set → fts5 as-is, vector as-is (0 = exclude vector)", 1.0, 0.0, 1.0, 0.0},
		{"only vector set → vector as-is, fts5 as-is (0 = exclude fts5)", 0.0, 1.0, 0.0, 1.0},
		{"DSN defaults explicit", 0.3, 0.7, 0.3, 0.7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotFts5, gotVec := normalizeHybridWeights(tc.fts5W, tc.vecW)
			assert.InDelta(t, tc.wantFts5, gotFts5, 1e-9)
			assert.InDelta(t, tc.wantVec, gotVec, 1e-9)
		})
	}
}

// TestNewHybridEngine_NilInputs verifies the constructor rejects nil engines
// (the only constructor failure mode besides weight normalization).
func TestNewHybridEngine_NilInputs(t *testing.T) {
	t.Run("nil fts5", func(t *testing.T) {
		_, err := NewHybridEngine(nil, &ChromemEngine{}, HybridOptions{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "fts5 engine is nil")
	})
	t.Run("nil chromem", func(t *testing.T) {
		_, err := NewHybridEngine(&FTS5Engine{}, nil, HybridOptions{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "chromem engine is nil")
	})
}

// TestNewHybridEngine_DefaultWeightsApplied verifies the constructor applies
// normalizeHybridWeights to its inputs.
func TestNewHybridEngine_DefaultWeightsApplied(t *testing.T) {
	// Use lightweight non-nil engines — Store/Search aren't called.
	fts5 := &FTS5Engine{}
	chromem := &ChromemEngine{}

	t.Run("both zero → defaults", func(t *testing.T) {
		e, err := NewHybridEngine(fts5, chromem, HybridOptions{})
		require.NoError(t, err)
		gotFts5, gotVec := e.Weights()
		assert.InDelta(t, 0.3, gotFts5, 1e-9)
		assert.InDelta(t, 0.7, gotVec, 1e-9)
	})

	t.Run("custom weights honored", func(t *testing.T) {
		e, err := NewHybridEngine(fts5, chromem, HybridOptions{FTS5Weight: 0.4, VectorWeight: 0.6})
		require.NoError(t, err)
		gotFts5, gotVec := e.Weights()
		assert.InDelta(t, 0.4, gotFts5, 1e-9)
		assert.InDelta(t, 0.6, gotVec, 1e-9)
	})

	t.Run("one-side zero honored (no default fallback)", func(t *testing.T) {
		// Operator wants vector-only with 1.0 weight, fts5 set to 0 to
		// exclude it from the fusion. normalizeHybridWeights must NOT
		// rewrite this to defaults.
		e, err := NewHybridEngine(fts5, chromem, HybridOptions{FTS5Weight: 0.0, VectorWeight: 1.0})
		require.NoError(t, err)
		gotFts5, gotVec := e.Weights()
		assert.InDelta(t, 0.0, gotFts5, 1e-9, "fts5 weight 0 must be preserved, not defaulted")
		assert.InDelta(t, 1.0, gotVec, 1e-9)
	})
}

// TestCapResults verifies the limit helper used by the one-failed fallback
// path of HybridEngine.Search.
func TestCapResults(t *testing.T) {
	in := []SearchResult{{ID: "A"}, {ID: "B"}, {ID: "C"}, {ID: "D"}}

	assert.Len(t, capResults(in, 2), 2)
	assert.Len(t, capResults(in, 10), 4, "limit > len returns the full input")
	assert.Nil(t, capResults(in, 0), "limit 0 returns nil")
	assert.Equal(t, in, capResults(in, 4), "limit == len returns the full input unchanged")
}
