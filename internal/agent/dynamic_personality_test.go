package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Mock implementations ---

type mockRelationScorer struct {
	scores         map[string]map[string]float64 // from -> to -> score
	coDiscussed    int
	ignored        int
	repliedTo      int
	interactionErr error
}

func (m *mockRelationScorer) GetRelationScore(_ context.Context, from, to string) (float64, error) {
	if m.scores == nil {
		return 0.05, nil
	}
	if toScores, ok := m.scores[from]; ok {
		if score, ok := toScores[to]; ok {
			return score, nil
		}
	}
	return 0.05, nil
}

func (m *mockRelationScorer) GetInteractionRatio(_ context.Context, _ string) (int, int, int, error) {
	return m.coDiscussed, m.ignored, m.repliedTo, m.interactionErr
}

type mockMemorySearcher struct {
	memories []MemorySnippet
	err      error
}

func (m *mockMemorySearcher) SearchMemories(_ context.Context, _, _, _ string, _ int) ([]MemorySnippet, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.memories, nil
}

// --- Tests ---

func TestDynamicPersonality_ComputeOffsets_HighTrust(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {
				"member1": 0.85,
				"member2": 0.90,
				"member3": 0.80,
			},
		},
		coDiscussed: 10,
		repliedTo:   5,
	}
	memory := &mockMemorySearcher{
		memories: []MemorySnippet{
			{Category: "experience", Content: "worked together before"},
			{Category: "preference", Content: "prefers async communication"},
			{Category: "fact", Content: "joined last month"},
		},
	}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"member1", "member2", "member3"})
	require.NoError(t, err)

	assert.Greater(t, offsets.TrustLevel, 0.7)
	assert.Greater(t, offsets.Assertiveness, 0.5)
	assert.NotEmpty(t, offsets.ContextSnippet)
}

func TestDynamicPersonality_ComputeOffsets_LowTrust(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {
				"member1": 0.05,
				"member2": 0.08,
			},
		},
		ignored: 20,
	}
	memory := &mockMemorySearcher{}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"member1", "member2"})
	require.NoError(t, err)

	assert.Less(t, offsets.TrustLevel, 0.3)
	assert.Less(t, offsets.Assertiveness, 0.5)
}

func TestDynamicPersonality_ComputeOffsets_NoMembers(t *testing.T) {
	graph := &mockRelationScorer{}
	memory := &mockMemorySearcher{}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", nil)
	require.NoError(t, err)

	assert.InDelta(t, 0.5, offsets.TrustLevel, 0.001)
	assert.InDelta(t, 0.3, offsets.IntimacyLevel, 0.001)
	assert.InDelta(t, 0.5, offsets.CollaborationPref, 0.001)
	assert.InDelta(t, 0.5, offsets.Assertiveness, 0.001)
}

func TestDynamicPersonality_ComputeOffsets_SelfExcluded(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {
				"member1": 0.9,
			},
		},
		coDiscussed: 5,
		repliedTo:   5,
	}
	memory := &mockMemorySearcher{}

	dp := NewDynamicPersonality(graph, memory)
	// Agent ID appears in member list but should be excluded
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"agent1", "member1"})
	require.NoError(t, err)

	assert.InDelta(t, 0.9, offsets.TrustLevel, 0.001)
}

func TestDynamicPersonality_CollaborationPref_GoodHistory(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {"m1": 0.5},
		},
		coDiscussed: 20,
		repliedTo:   10,
		ignored:     1,
	}
	memory := &mockMemorySearcher{}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"m1"})
	require.NoError(t, err)

	// (20 + 10) / (20 + 10 + 1 + 1) = 30/32 = 0.9375
	assert.Greater(t, offsets.CollaborationPref, 0.9)
}

func TestDynamicPersonality_CollaborationPref_BadHistory(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {"m1": 0.5},
		},
		coDiscussed: 1,
		repliedTo:   0,
		ignored:     20,
	}
	memory := &mockMemorySearcher{}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"m1"})
	require.NoError(t, err)

	// (1 + 0) / (1 + 0 + 20 + 1) = 1/22 ~ 0.045
	assert.Less(t, offsets.CollaborationPref, 0.1)
}

func TestDynamicPersonality_Intimacy_ManyPersonalMemories(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {"m1": 0.5},
		},
	}
	personalMemories := make([]MemorySnippet, 15)
	for i := range personalMemories {
		personalMemories[i] = MemorySnippet{
			Category: "experience",
			Content:  "personal memory",
		}
	}
	memory := &mockMemorySearcher{memories: personalMemories}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"m1"})
	require.NoError(t, err)

	// 15 memories → ratio = 1.5 capped at 1.0 → 0.3 + 0.7*1.0 = 1.0
	assert.InDelta(t, 1.0, offsets.IntimacyLevel, 0.001)
}

func TestDynamicPersonality_Intimacy_NoPersonalMemories(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {"m1": 0.5},
		},
	}
	memory := &mockMemorySearcher{
		memories: []MemorySnippet{
			{Category: "fact", Content: "joined last month"},
		},
	}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"m1"})
	require.NoError(t, err)

	assert.InDelta(t, 0.3, offsets.IntimacyLevel, 0.001)
}

func TestDynamicPersonality_Intimacy_SearchError(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {"m1": 0.5},
		},
	}
	memory := &mockMemorySearcher{err: assert.AnError}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"m1"})
	require.NoError(t, err)

	// Graceful fallback to baseline
	assert.InDelta(t, 0.3, offsets.IntimacyLevel, 0.001)
}

func TestDynamicPersonality_CollaborationPref_InteractionError(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {"m1": 0.5},
		},
		interactionErr: assert.AnError,
	}
	memory := &mockMemorySearcher{}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"m1"})
	require.NoError(t, err)

	// Graceful fallback to 0.5
	assert.InDelta(t, 0.5, offsets.CollaborationPref, 0.001)
}

func TestDynamicPersonality_Assertiveness_HighTrust(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {"m1": 0.9},
		},
	}
	memory := &mockMemorySearcher{}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"m1"})
	require.NoError(t, err)

	// base(0.5) + (0.9 - 0.5) * 0.6 = 0.5 + 0.24 = 0.74
	assert.Greater(t, offsets.Assertiveness, 0.7)
}

func TestDynamicPersonality_Assertiveness_LowTrust(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {"m1": 0.1},
		},
	}
	memory := &mockMemorySearcher{}

	dp := NewDynamicPersonality(graph, memory)
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"m1"})
	require.NoError(t, err)

	// base(0.5) + (0.1 - 0.5) * 0.6 = 0.5 - 0.24 = 0.26
	assert.Less(t, offsets.Assertiveness, 0.3)
}

func TestDynamicPersonality_ContextSnippet_HighTrust(t *testing.T) {
	offsets := &DynamicOffsets{
		TrustLevel:        0.85,
		IntimacyLevel:     0.8,
		CollaborationPref: 0.75,
		Assertiveness:     0.8,
	}

	snippet := GenerateContextSnippet(offsets, "Alice", []string{"Bob", "Carol"})

	assert.Contains(t, snippet, "strong collaborative relationships")
	assert.Contains(t, snippet, "casual, friendly")
	assert.Contains(t, snippet, "receptive to suggestions")
	assert.Contains(t, snippet, "confidence")
	assert.Contains(t, snippet, "Alice")
	assert.Contains(t, snippet, "Bob")
	assert.Contains(t, snippet, "Carol")
}

func TestDynamicPersonality_ContextSnippet_LowTrust(t *testing.T) {
	offsets := &DynamicOffsets{
		TrustLevel:        0.15,
		IntimacyLevel:     0.2,
		CollaborationPref: 0.2,
		Assertiveness:     0.2,
	}

	snippet := GenerateContextSnippet(offsets, "", nil)

	assert.Contains(t, snippet, "approach interactions carefully")
	assert.Contains(t, snippet, "formal")
	assert.Contains(t, snippet, "independently")
	assert.Contains(t, snippet, "cautiously")
}

func TestDynamicPersonality_ContextSnippet_MediumTrust(t *testing.T) {
	offsets := &DynamicOffsets{
		TrustLevel:        0.55,
		IntimacyLevel:     0.5,
		CollaborationPref: 0.45,
		Assertiveness:     0.55,
	}

	snippet := GenerateContextSnippet(offsets, "", nil)

	assert.Contains(t, snippet, "developing relationships")
	assert.Contains(t, snippet, "professional and friendly")
	assert.Contains(t, snippet, "balance independent thinking")
}

func TestDynamicPersonality_ComputeOffsets_RelationScoreError(t *testing.T) {
	graph := &mockRelationScorer{
		scores: map[string]map[string]float64{
			"agent1": {}, // no scores → returns 0.05 default
		},
	}
	memory := &mockMemorySearcher{}

	dp := NewDynamicPersonality(graph, memory)
	// This should succeed because mock returns 0.05 for unknown pairs
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"unknown"})
	require.NoError(t, err)
	assert.InDelta(t, 0.05, offsets.TrustLevel, 0.001)
}

func TestDynamicPersonality_ComputeOffsets_OnlySelfInMembers(t *testing.T) {
	graph := &mockRelationScorer{}
	memory := &mockMemorySearcher{}

	dp := NewDynamicPersonality(graph, memory)
	// Only agent itself in member list — treated like no other members
	offsets, err := dp.ComputeOffsets(context.Background(), "agent1", []string{"agent1"})
	require.NoError(t, err)

	// With no other members, trust falls back to 0.5
	assert.InDelta(t, 0.5, offsets.TrustLevel, 0.001)
}
