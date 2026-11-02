package agent

import (
	"context"
	"fmt"
	"strings"
)

// RelationScorer provides social relationship data for personality
// computation. Named distinctly from engine.RelationScorer (which records
// interactions and group engagement): the two overlap on GetRelationScore
// but are different contracts and must not be conflated.
type RelationScorer interface {
	GetRelationScore(ctx context.Context, from, to string) (float64, error)
	GetInteractionRatio(ctx context.Context, agentID string) (coDiscussed, ignored, repliedTo int, err error)
}

// MemorySearcher provides memory search for personality computation.
type MemorySearcher interface {
	SearchMemories(ctx context.Context, scope, scopeID, query string, limit int) ([]MemorySnippet, error)
}

// DynamicOffsets represents personality adjustments derived from interaction history.
type DynamicOffsets struct {
	// TrustLevel ranges [0, 1] — openness to collaboration.
	TrustLevel float64
	// IntimacyLevel ranges [0, 1] — casualness of communication.
	IntimacyLevel float64
	// CollaborationPref ranges [0, 1] — willingness to accept suggestions.
	CollaborationPref float64
	// Assertiveness ranges [0, 1] — how strongly opinions are stated.
	Assertiveness float64
	// ContextSnippet is a natural language description of relationship context.
	ContextSnippet string
}

// DynamicPersonality computes behavioral offsets from social and memory data.
type DynamicPersonality struct {
	graph  RelationScorer
	memory MemorySearcher
}

// NewDynamicPersonality creates a new DynamicPersonality with the given data sources.
func NewDynamicPersonality(graph RelationScorer, memory MemorySearcher) *DynamicPersonality {
	return &DynamicPersonality{
		graph:  graph,
		memory: memory,
	}
}

// ComputeOffsets calculates personality adjustments for an agent based on its
// relationships with room members and accumulated memories.
func (dp *DynamicPersonality) ComputeOffsets(ctx context.Context, agentID string, roomMemberIDs []string) (*DynamicOffsets, error) {
	if len(roomMemberIDs) == 0 {
		return defaultOffsets(), nil
	}

	trust, err := dp.computeTrust(ctx, agentID, roomMemberIDs)
	if err != nil {
		return nil, fmt.Errorf("compute trust: %w", err)
	}

	intimacy, err := dp.computeIntimacy(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("compute intimacy: %w", err)
	}

	collab, err := dp.computeCollaborationPref(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("compute collaboration pref: %w", err)
	}

	assertiveness := dp.computeAssertiveness(trust)

	offsets := &DynamicOffsets{
		TrustLevel:        trust,
		IntimacyLevel:     intimacy,
		CollaborationPref: collab,
		Assertiveness:     assertiveness,
	}
	offsets.ContextSnippet = GenerateContextSnippet(offsets, "", nil)

	return offsets, nil
}

func (dp *DynamicPersonality) computeTrust(ctx context.Context, agentID string, memberIDs []string) (float64, error) {
	var total float64
	var count int
	for _, memberID := range memberIDs {
		if memberID == agentID {
			continue
		}
		score, err := dp.graph.GetRelationScore(ctx, agentID, memberID)
		if err != nil {
			return 0, fmt.Errorf("relation score with %s: %w", memberID, err)
		}
		total += score
		count++
	}
	if count == 0 {
		return 0.5, nil
	}
	return total / float64(count), nil
}

func (dp *DynamicPersonality) computeIntimacy(ctx context.Context, agentID string) (float64, error) {
	memories, err := dp.memory.SearchMemories(ctx, "agent", agentID, "", 100)
	if err != nil {
		return 0.3, nil
	}

	var personalCount int
	for _, m := range memories {
		if m.Category == "experience" || m.Category == "preference" {
			personalCount++
		}
	}

	// Normalize: 0 memories = 0.3 baseline, 10+ = 1.0
	ratio := float64(personalCount) / 10.0
	if ratio > 1.0 {
		ratio = 1.0
	}
	return 0.3 + 0.7*ratio, nil
}

func (dp *DynamicPersonality) computeCollaborationPref(ctx context.Context, agentID string) (float64, error) {
	coDiscussed, ignored, repliedTo, err := dp.graph.GetInteractionRatio(ctx, agentID)
	if err != nil {
		return 0.5, nil
	}

	total := coDiscussed + repliedTo + ignored + 1
	return float64(coDiscussed+repliedTo) / float64(total), nil
}

// Higher trust enables more assertive communication.
func (dp *DynamicPersonality) computeAssertiveness(trust float64) float64 {
	base := 0.5
	adjusted := base + (trust-0.5)*0.6
	if adjusted < 0.1 {
		return 0.1
	}
	if adjusted > 1.0 {
		return 1.0
	}
	return adjusted
}

func defaultOffsets() *DynamicOffsets {
	offsets := &DynamicOffsets{
		TrustLevel:        0.5,
		IntimacyLevel:     0.3,
		CollaborationPref: 0.5,
		Assertiveness:     0.5,
	}
	offsets.ContextSnippet = GenerateContextSnippet(offsets, "", nil)
	return offsets
}

// GenerateContextSnippet produces natural language describing the relationship state.
// Adjusts tone: high trust = warm/collaborative, low trust = cautious/formal.
func GenerateContextSnippet(offsets *DynamicOffsets, agentName string, memberNames []string) string {
	var parts []string

	trustDesc := describeTrust(offsets.TrustLevel)
	parts = append(parts, trustDesc)

	intimacyDesc := describeIntimacy(offsets.IntimacyLevel)
	parts = append(parts, intimacyDesc)

	if offsets.CollaborationPref > 0.6 {
		parts = append(parts, "You are receptive to suggestions and enjoy collaborative problem-solving.")
	} else if offsets.CollaborationPref > 0.3 {
		parts = append(parts, "You balance independent thinking with occasional collaboration.")
	} else {
		parts = append(parts, "You tend to work independently and prefer to verify suggestions before accepting them.")
	}

	if offsets.Assertiveness > 0.7 {
		parts = append(parts, "You state your opinions with confidence.")
	} else if offsets.Assertiveness > 0.4 {
		parts = append(parts, "You express your views while remaining open to others' perspectives.")
	} else {
		parts = append(parts, "You communicate cautiously and defer to others when uncertain.")
	}

	if agentName != "" && len(memberNames) > 0 {
		parts = append(parts, fmt.Sprintf("As %s, you are interacting with %s.", agentName, strings.Join(memberNames, ", ")))
	}

	return strings.Join(parts, " ")
}

func describeTrust(trust float64) string {
	switch {
	case trust > 0.7:
		return fmt.Sprintf("You have strong collaborative relationships with your team (trust: %.2f).", trust)
	case trust > 0.4:
		return fmt.Sprintf("You have developing relationships with your teammates (trust: %.2f).", trust)
	default:
		return fmt.Sprintf("You are still getting to know your teammates and approach interactions carefully (trust: %.2f).", trust)
	}
}

func describeIntimacy(intimacy float64) string {
	switch {
	case intimacy > 0.7:
		return "You are comfortable communicating in a casual, friendly manner."
	case intimacy > 0.4:
		return "You communicate with a mix of professional and friendly tone."
	default:
		return "You maintain a formal and professional communication style."
	}
}
