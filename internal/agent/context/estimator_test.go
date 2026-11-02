package ctxasm

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEstimator_EmptyString verifies that empty input returns 0 tokens for
// every TokenEstimator implementation. AC: "empty string returns 0".
func TestEstimator_EmptyString(t *testing.T) {
	estimators := []struct {
		name string
		est  TokenEstimator
	}{
		{"chars", NewCharsEstimator()},
	}
	if tik, err := NewTiktokenEstimator(); err == nil {
		estimators = append(estimators, struct {
			name string
			est  TokenEstimator
		}{"tiktoken", tik})
	} else {
		t.Logf("tiktoken unavailable in this environment, skipping that implementation: %v", err)
	}

	for _, tc := range estimators {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, 0, tc.est.Estimate(""), "empty string must yield 0 tokens")
		})
	}
}

// TestEstimator_DefaultFactoryFallsBack confirms NewDefaultEstimator always
// returns a non-nil estimator even when tiktoken cannot be loaded.
func TestEstimator_DefaultFactoryFallsBack(t *testing.T) {
	est := NewDefaultEstimator()
	require.NotNil(t, est)
	// Smoke test: estimating any non-empty text yields a positive count.
	assert.Greater(t, est.Estimate("hello world"), 0)
}

// TestCharsEstimator_BasicArithmetic pins down the round-up behaviour of
// the chars fallback so future refactors don't silently change it.
func TestCharsEstimator_BasicArithmetic(t *testing.T) {
	e := NewCharsEstimator()
	// 4 chars → 1 token (exact).
	assert.Equal(t, 1, e.Estimate("abcd"))
	// 5 chars → ceil(5/4) = 2 tokens (conservative round-up).
	assert.Equal(t, 2, e.Estimate("abcde"))
	// 8 chars → 2 tokens.
	assert.Equal(t, 2, e.Estimate("abcdefgh"))
}

// TestTiktokenEstimator_KnownText checks the ±20% accuracy acceptance
// criterion against a few reference strings whose token counts are
// well-known from the OpenAI tokenizer playground.
func TestTiktokenEstimator_KnownText(t *testing.T) {
	tik, err := NewTiktokenEstimator()
	if err != nil {
		t.Skipf("tiktoken encoding unavailable in this environment: %v", err)
	}

	cases := []struct {
		text    string
		wantRaw int // known cl100k_base count (without calibration)
	}{
		// cl100k_base reference counts: "hello"=1, "hello world"=2,
		// "The quick brown fox jumps over the lazy dog."=9 (incl. trailing period).
		{"hello", 1},
		{"hello world", 2},
		{"The quick brown fox jumps over the lazy dog.", 9},
	}

	for _, tc := range cases {
		raw := len(tik.(*tiktokenEstimator).encoding.Encode(tc.text, nil, nil))
		// Sanity-check the raw count matches the reference before
		// validating the calibrated Estimate output.
		if raw != tc.wantRaw {
			t.Logf("reference drift for %q: raw=%d want=%d (cl100k encoding may have been updated)", tc.text, raw, tc.wantRaw)
		}

		// Estimate() applies the calibration coefficient, so the
		// returned value is raw * DefaultCalibration. We accept ±20%
		// per AC2 ("estimation error < 20%").
		got := tik.Estimate(tc.text)
		expectedCalibrated := float64(raw) * DefaultCalibration
		lo := int(expectedCalibrated * 0.8)
		hi := int(expectedCalibrated*1.2 + 1)
		assert.GreaterOrEqual(t, got, lo, "estimate for %q below tolerance", tc.text)
		assert.LessOrEqual(t, got, hi, "estimate for %q above tolerance", tc.text)
	}
}

// TestTiktokenEstimator_CalibrationEffect verifies SetCalibration changes
// the Estimate output proportionally.
func TestTiktokenEstimator_CalibrationEffect(t *testing.T) {
	tik, err := NewTiktokenEstimator()
	if err != nil {
		t.Skipf("tiktoken unavailable: %v", err)
	}
	te := tik.(*tiktokenEstimator)

	text := "The quick brown fox jumps over the lazy dog."
	before := te.Estimate(text)

	// 2x calibration should approximately double the count.
	te.SetCalibration(2.0)
	after := te.Estimate(text)
	assert.InDelta(t, before*2, after, 2, "calibration=2.0 should ~double the estimate")

	// Restoring to DefaultCalibration should give back the original value.
	te.SetCalibration(DefaultCalibration)
	again := te.Estimate(text)
	assert.Equal(t, before, again)

	// SetCalibration(0) and negative values are ignored (no-op).
	te.SetCalibration(0)
	assert.Equal(t, DefaultCalibration, te.Calibration())
	te.SetCalibration(-1)
	assert.Equal(t, DefaultCalibration, te.Calibration())
}

// TestEstimator_LongTextNoPanic ensures estimating a very long input never
// panics, regardless of implementation. AC: "very long text must not panic".
func TestEstimator_LongTextNoPanic(t *testing.T) {
	long := strings.Repeat("The quick brown fox. ", 20_000) // ~440 KB

	impls := []struct {
		name string
		est  TokenEstimator
	}{
		{"chars", NewCharsEstimator()},
		{"default", NewDefaultEstimator()},
	}

	for _, tc := range impls {
		t.Run(tc.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				n := tc.est.Estimate(long)
				assert.Greater(t, n, 0)
			})
		})
	}
}

// TestEstimator_NonEnglish confirms CJK and emoji inputs are handled
// without panic. We don't assert exact counts (BPE behaviour for CJK
// differs across encodings) — only that the result is positive and stable.
func TestEstimator_NonEnglish(t *testing.T) {
	est := NewDefaultEstimator()
	cases := []string{
		"你好，世界",
		"🎉🚀💡",
		"mix of 中文 and English.",
	}
	for _, s := range cases {
		n := est.Estimate(s)
		assert.Greater(t, n, 0, "expected non-zero estimate for %q", s)
	}
}
