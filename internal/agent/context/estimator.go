// Package ctxasm provides unified context assembly for agent LLM calls.
//
// It replaces the per-scheduler buildContextPrompt / generateReply pattern
// with a single token-aware assembler that handles budget management,
// compaction, and memory selection. See DSN_36 §4 for the design.
//
// The import path is `internal/agent/context` (matching DSN §4.1) but the
// package name is `ctxasm` to avoid colliding with the standard library
// `context` package. Callers do not need an import alias.
package ctxasm

import (
	"sync/atomic"

	tiktoken "github.com/pkoukk/tiktoken-go"
)

// TokenEstimator provides offline token-count estimation for budget
// management. Implementations need not be exact — a ±20% estimate is
// sufficient for deciding whether compaction should be triggered.
//
// Two implementations are provided:
//   - tiktokenEstimator: BPE tokenizer (cl100k_base), ±15% on non-OpenAI
//     models; calibrated against observed provider usage.
//   - charsEstimator: zero-dependency fallback, tokens ≈ len(text) / 4.
//
// Use NewDefaultEstimator to get the best available estimator with graceful
// fallback when tiktoken's encoding table cannot be loaded.
type TokenEstimator interface {
	// Estimate returns an approximate token count for the given text.
	// Returns 0 for the empty string. Never panics regardless of input.
	Estimate(text string) int
}

// DefaultCalibration is applied to the raw tiktoken count to compensate for
// cross-model tokenizer differences (Claude / Gemini use their own BPE).
// Over-estimating is the safe direction — fewer messages are placed into
// the context window, avoiding provider context_length_exceeded errors.
const DefaultCalibration = 1.1

// tiktokenEstimator wraps tiktoken-go's cl100k_base encoding.
//
// For non-OpenAI models (Claude, Gemini, Ollama) the estimate has ~10-15%
// bias, which is acceptable for budget management. A calibration coefficient
// is applied to the raw count and can be updated via SetCalibration based on
// observed provider usage (see DSN §4.3.2 — provider usage feedback loop).
//
// The calibration field uses atomic operations so that scheduler-side
// feedback (post-call) can update it without locking the read path on every
// Estimate call.
type tiktokenEstimator struct {
	encoding    *tiktoken.Tiktoken
	calibration atomic.Value // float64
}

// NewTiktokenEstimator constructs a tiktoken-based estimator using the
// cl100k_base encoding (covers GPT-4/4o). Returns an error if the encoding
// table cannot be loaded (e.g. first run in a sandboxed environment without
// network access to download the BPE vocabulary). Callers should fall back
// to NewCharsEstimator or use NewDefaultEstimator which handles this
// automatically.
func NewTiktokenEstimator() (TokenEstimator, error) {
	enc, err := tiktoken.GetEncoding("cl100k_base")
	if err != nil {
		return nil, err
	}
	t := &tiktokenEstimator{encoding: enc}
	t.calibration.Store(DefaultCalibration)
	return t, nil
}

// Estimate returns the calibrated token count for the given text.
func (t *tiktokenEstimator) Estimate(text string) int {
	if text == "" {
		return 0
	}
	raw := len(t.encoding.Encode(text, nil, nil))
	calib, _ := t.calibration.Load().(float64)
	if calib <= 0 {
		calib = DefaultCalibration
	}
	n := int(float64(raw) * calib)
	if n < 1 {
		n = 1
	}
	return n
}

// SetCalibration updates the calibration coefficient. Intended to be called
// from the scheduler feedback loop after a provider call returns actual
// token usage: calibration = observedTokens / estimatedTokens. Safe for
// concurrent use.
func (t *tiktokenEstimator) SetCalibration(c float64) {
	if c <= 0 {
		return
	}
	t.calibration.Store(c)
}

// Calibration returns the current calibration coefficient.
func (t *tiktokenEstimator) Calibration() float64 {
	c, _ := t.calibration.Load().(float64)
	if c <= 0 {
		return DefaultCalibration
	}
	return c
}

// charsPerToken is the conservative chars-to-token ratio used by the
// fallback estimator. The widely cited heuristic is ~4 chars per token for
// English text (https://platform.openai.com/tokenizer); we use 4 as a
// reasonable mid-point. CJK text will under-estimate by ~2-3x, but the
// fallback is only meant as an upper-bound sanity check.
const charsPerToken = 4

// charsEstimator is the zero-dependency fallback: tokens ≈ len(text) / 4.
// Used when tiktoken-go is unavailable or for quick upper-bound checks.
//
// The estimate is deliberately conservative (over-estimates for non-English
// text), which is the safe direction for budget management — over-estimating
// triggers compaction earlier rather than later.
type charsEstimator struct{}

// NewCharsEstimator returns the zero-dependency character-based estimator.
func NewCharsEstimator() TokenEstimator { return charsEstimator{} }

// Estimate returns len(text) / 4, rounded up. Returns 0 for empty input.
func (charsEstimator) Estimate(text string) int {
	if text == "" {
		return 0
	}
	// Round up so that a 5-char string yields 2 tokens rather than 1,
	// keeping us on the conservative (over-estimating) side.
	return (len(text) + charsPerToken - 1) / charsPerToken
}

// NewDefaultEstimator returns the best available TokenEstimator, falling
// back to charsEstimator when tiktoken's encoding table cannot be loaded.
// This is the constructor callers should use unless they have a specific
// reason to force one implementation.
func NewDefaultEstimator() TokenEstimator {
	if t, err := NewTiktokenEstimator(); err == nil {
		return t
	}
	return NewCharsEstimator()
}
