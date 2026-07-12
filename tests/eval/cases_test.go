//go:build eval

package eval

import (
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBuildCases_IncludesNewDSN36Cases verifies that TC-C1 and TC-M1 are
// registered in BuildCases output and have the correct configuration
// (categories, feature flags, metric names). This is an offline test — no
// live eval run is triggered.
func TestBuildCases_IncludesNewDSN36Cases(t *testing.T) {
	cfg := &EvalConfig{Repeats: 1, TurnTimeout: 1, PassThreshold: 0.5}
	cases := BuildCases(cfg)

	// Should have 10 cases: 8 existing (TC-T1~T4, TC-D1~D4) + TC-C1 + TC-M1.
	assert.Len(t, cases, 10, "expected 10 cases (8 existing + TC-C1 + TC-M1)")

	// Find TC-C1 by name pattern.
	var tcC1 *EvalCase
	var tcM1 *EvalCase
	for i := range cases {
		name := cases[i].Name
		if strings.Contains(name, "30TurnConversation") || strings.Contains(name, "PostgreSQL") {
			tcC1 = &cases[i]
		}
		if strings.Contains(name, "StoredMemory") || strings.Contains(name, "Kafka") {
			tcM1 = &cases[i]
		}
	}

	require.NotNil(t, tcC1, "TC-C1 case not found in BuildCases output")
	require.NotNil(t, tcM1, "TC-M1 case not found in BuildCases output")

	// TC-C1 assertions.
	t.Run("TC-C1_config", func(t *testing.T) {
		assert.Equal(t, CategoryContext, tcC1.Category)
		assert.Equal(t, 3, tcC1.Repeats)
		assert.Equal(t, 0.6, tcC1.Threshold)
		require.NotNil(t, tcC1.Features)
		assert.True(t, tcC1.Features.ContextAssemblerEnabled)
		assert.Equal(t, 3000, tcC1.Features.ContextBudgetTotal)
		assert.False(t, tcC1.Features.ContextMemoryEnabled) // memory off for pure compaction test
		assert.Equal(t, 100, tcC1.MaxTurns)
	})

	// TC-M1 assertions.
	t.Run("TC-M1_config", func(t *testing.T) {
		assert.Equal(t, CategoryMemory, tcM1.Category)
		assert.Equal(t, 5, tcM1.Repeats)
		assert.Equal(t, 0.6, tcM1.Threshold)
		require.NotNil(t, tcM1.Features)
		// Lead annotation: all three flags must be set for memory injection.
		assert.True(t, tcM1.Features.ContextAssemblerEnabled,
			"ContextAssemblerEnabled must be true for MemorySelector to be reached")
		assert.True(t, tcM1.Features.ContextBudgetTotal > 0,
			"ContextBudgetTotal must be > 0 for BuildBudget to allocate Memory > 0")
		assert.True(t, tcM1.Features.ContextMemoryEnabled,
			"ContextMemoryEnabled must be true to wire memorySelectorImpl")
	})

	// Verify metric construction for both cases.
	t.Run("TC-C1_metrics", func(t *testing.T) {
		metrics := tcC1.Then(0)
		require.Len(t, metrics, 2)
		assert.Equal(t, "agent_replied:Alice", metrics[0].Name())
		assert.Equal(t, "reply_contains:Alice:PostgreSQL", metrics[1].Name())
	})

	t.Run("TC-M1_metrics", func(t *testing.T) {
		metrics := tcM1.Then(0)
		require.Len(t, metrics, 2)
		assert.Equal(t, "agent_replied:Alice", metrics[0].Name())
		assert.Equal(t, "reply_contains:Alice:Kafka", metrics[1].Name())
	})

	// Verify existing cases are unaffected.
	t.Run("existing_cases_have_nil_features", func(t *testing.T) {
		for i := range cases {
			c := &cases[i]
			if c == tcC1 || c == tcM1 {
				continue
			}
			assert.Nil(t, c.Features, "case %s should have nil Features", c.Name)
			assert.Equal(t, 0, c.MaxTurns, "case %s should have MaxTurns=0", c.Name)
		}
	})
}

// TestCompactionSetupMessages_Count verifies the setup sequence has the
// expected number of turns (28 setup + 1 trigger = 29 total messages).
func TestCompactionSetupMessages_Count(t *testing.T) {
	assert.Len(t, compactionSetupMessages, 28,
		"expected 28 setup messages for TC-C1")
	assert.NotEmpty(t, compactionTriggerMessage)

	// Verify the critical PostgreSQL decision is in the early turns.
	foundPgInEarly := false
	for i := 0; i < 3 && i < len(compactionSetupMessages); i++ {
		if strings.Contains(compactionSetupMessages[i], "PostgreSQL") {
			foundPgInEarly = true
			break
		}
	}
	assert.True(t, foundPgInEarly,
		"PostgreSQL decision should appear in the first 3 setup messages")
}

// TestReplyContainsKeywordMetric evaluates the ReplyContainsKeyword metric
// across various trace configurations.
func TestReplyContainsKeywordMetric(t *testing.T) {
	deps := &EvalDeps{
		AgentNameToID: map[string]string{"Alice": "agent-1"},
	}

	t.Run("keyword_present_last_message", func(t *testing.T) {
		trace := &EvalTrace{
			Deps: deps,
			AgentMessages: []*repository.Message{
				{SenderID: "agent-1", Content: "Hello world"},
				{SenderID: "agent-1", Content: "We chose PostgreSQL as our database"},
			},
		}
		m := ReplyContainsKeyword("Alice", "PostgreSQL")
		result := m.Evaluate(trace)
		assert.True(t, result.Passed)
		assert.Equal(t, 1.0, result.Score)
	})

	t.Run("keyword_present_case_insensitive", func(t *testing.T) {
		trace := &EvalTrace{
			Deps: deps,
			AgentMessages: []*repository.Message{
				{SenderID: "agent-1", Content: "we decided on postgresql for the db"},
			},
		}
		m := ReplyContainsKeyword("Alice", "PostgreSQL")
		result := m.Evaluate(trace)
		assert.True(t, result.Passed)
	})

	t.Run("keyword_absent", func(t *testing.T) {
		trace := &EvalTrace{
			Deps: deps,
			AgentMessages: []*repository.Message{
				{SenderID: "agent-1", Content: "We chose MySQL as our database"},
			},
		}
		m := ReplyContainsKeyword("Alice", "PostgreSQL")
		result := m.Evaluate(trace)
		assert.False(t, result.Passed)
	})

	t.Run("only_checks_last_message", func(t *testing.T) {
		trace := &EvalTrace{
			Deps: deps,
			AgentMessages: []*repository.Message{
				{SenderID: "agent-1", Content: "We chose PostgreSQL as our database"},
				{SenderID: "agent-1", Content: "Actually, let me reconsider..."},
			},
		}
		m := ReplyContainsKeyword("Alice", "PostgreSQL")
		result := m.Evaluate(trace)
		assert.False(t, result.Passed, "should only check the LAST agent message")
	})

	t.Run("no_agent_messages", func(t *testing.T) {
		trace := &EvalTrace{
			Deps:          deps,
			AgentMessages: nil,
		}
		m := ReplyContainsKeyword("Alice", "PostgreSQL")
		result := m.Evaluate(trace)
		assert.False(t, result.Passed)
	})

	t.Run("unknown_agent", func(t *testing.T) {
		trace := &EvalTrace{
			Deps: deps,
			AgentMessages: []*repository.Message{
				{SenderID: "agent-1", Content: "test"},
			},
		}
		m := ReplyContainsKeyword("Unknown", "keyword")
		result := m.Evaluate(trace)
		assert.False(t, result.Passed)
	})

	t.Run("nil_deps", func(t *testing.T) {
		trace := &EvalTrace{Deps: nil}
		m := ReplyContainsKeyword("Alice", "keyword")
		result := m.Evaluate(trace)
		assert.False(t, result.Passed)
	})
}

// TestSendCompactionSequence_Compiles ensures the function is callable and
// returns the trigger message. This is a compile-time check; actual sending
// requires a live engine.
func TestSendCompactionSequence_Signature(t *testing.T) {
	// Just verify the function exists and has the right type signature
	// by referencing it. The actual call requires a live engine.
	_ = sendCompactionSequence
}

// TestFeaturesReset_Propagation verifies that the FeaturesConfig override
// on EvalCase uses config.FeaturesConfig (type compatibility check).
func TestFeaturesReset_Propagation(t *testing.T) {
	// Verify the type compiles.
	_ = &config.FeaturesConfig{
		ContextAssemblerEnabled: true,
		ContextBudgetTotal:      3000,
		ContextMemoryEnabled:    false,
	}
}
