package agent

import (
	"strings"
	"unicode/utf8"
)

// PerceptionDecision represents the outcome of the perception layer.
const (
	DecisionReplyNow = "REPLY_NOW"
	DecisionConsider = "CONSIDER"
	DecisionSilence  = "SILENCE"
)

// PerceptionResult holds the three-way perception scores and the decision.
type PerceptionResult struct {
	GraphScore     float64
	SemanticScore  float64
	TopicScore     float64
	CompositeScore float64
	Decision       string // REPLY_NOW | CONSIDER | SILENCE
	WasMentioned   bool
}

// Perceive evaluates whether the agent should participate in a group chat message.
// Zero LLM calls — purely score-based.
func (r *Runtime) Perceive(graphScore, semanticScore, topicScore float64, mentioned bool) *PerceptionResult {
	cfg := r.Profile.Participation
	if cfg.ReplyNowThreshold == 0 && cfg.ConsiderThreshold == 0 {
		cfg = DefaultParticipationConfig()
	}

	composite := cfg.GraphWeight*graphScore + cfg.SemanticWeight*semanticScore + cfg.TopicWeight*topicScore

	// @mention override
	if mentioned && cfg.MentionOverride {
		if composite < 0.85 {
			composite = 0.85
		}
	}

	decision := DecisionSilence
	if composite >= cfg.ReplyNowThreshold {
		decision = DecisionReplyNow
	} else if composite >= cfg.ConsiderThreshold {
		decision = DecisionConsider
	}

	return &PerceptionResult{
		GraphScore:     graphScore,
		SemanticScore:  semanticScore,
		TopicScore:     topicScore,
		CompositeScore: composite,
		Decision:       decision,
		WasMentioned:   mentioned,
	}
}

// RoleMatch returns a score in [0.0, 1.0] based on keyword overlap between
// the message content and the agent's role + persona. Uses case-insensitive matching.
func RoleMatch(content string, role string, persona string) float64 {
	haystack := role + " " + persona
	words := strings.Fields(strings.ToLower(haystack))
	if len(words) == 0 {
		return 0
	}

	lower := strings.ToLower(content)
	matched := 0
	for _, w := range words {
		if len(w) >= 3 && strings.Contains(lower, w) {
			matched++
		}
	}
	return float64(matched) / float64(len(words))
}

// JaccardSimilarity computes keyword-based Jaccard similarity between two strings.
// For CJK text, uses 2-gram; for Latin text, uses whitespace tokenization.
func JaccardSimilarity(a, b string) float64 {
	setA := tokenize(a)
	setB := tokenize(b)
	if len(setA) == 0 || len(setB) == 0 {
		return 0
	}

	intersection := 0
	for k := range setA {
		if setB[k] {
			intersection++
		}
	}

	union := len(setA) + len(setB) - intersection
	if union == 0 {
		return 0
	}
	return float64(intersection) / float64(union)
}

// tokenize produces a set of tokens from text.
// Uses 2-gram for CJK characters, whitespace tokenization for others.
func tokenize(s string) map[string]bool {
	set := make(map[string]bool)
	s = strings.ToLower(strings.TrimSpace(s))

	// Check if the string contains CJK characters
	hasCJK := false
	for _, r := range s {
		if isCJK(r) {
			hasCJK = true
			break
		}
	}

	if hasCJK {
		// 2-gram tokenization for CJK
		runes := []rune(s)
		for i := 0; i < len(runes)-1; i++ {
			gram := string(runes[i : i+2])
			if utf8.RuneCountInString(strings.TrimSpace(gram)) > 0 {
				set[gram] = true
			}
		}
	}

	// Also do whitespace tokenization (handles mixed content)
	words := strings.Fields(s)
	for _, w := range words {
		w = strings.Trim(w, ",.!?;:\"'()[]{}"+"\u3002\uff0c\uff01\uff1f\u3001\uff1b\uff1a\u201c\u201d\u2018\u2019\uff08\uff09\u3010\u3011")
		if w != "" {
			set[w] = true
		}
	}

	return set
}

// isCJK returns true if the rune is a CJK unified ideograph.
func isCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || // CJK Unified Ideographs
		(r >= 0x3400 && r <= 0x4DBF) || // CJK Unified Ideographs Extension A
		(r >= 0x20000 && r <= 0x2A6DF) || // CJK Unified Ideographs Extension B
		(r >= 0x3000 && r <= 0x303F) || // CJK Symbols and Punctuation
		(r >= 0x3040 && r <= 0x309F) || // Hiragana
		(r >= 0x30A0 && r <= 0x30FF) || // Katakana
		(r >= 0xAC00 && r <= 0xD7AF) // Hangul Syllables
}
