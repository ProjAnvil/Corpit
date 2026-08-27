package ctxasm

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// --- Stubs ---

// stubMemorySearcher is a configurable memorySearcher stub. calls
// records every Search invocation so tests can assert query parameters.
type stubMemorySearcher struct {
	// results maps query → hits to return.
	results map[string][]memory.SearchResult
	// err maps query → error to return (overrides results).
	err map[string]error
	// calls records every Search invocation in order.
	calls []stubSearchCall
}

type stubSearchCall struct {
	ownerID string
	scope   string
	query   string
	limit   int
}

func (s *stubMemorySearcher) Search(_ context.Context, ownerID, scope, query string, limit int) ([]memory.SearchResult, error) {
	s.calls = append(s.calls, stubSearchCall{ownerID, scope, query, limit})
	if s.err != nil {
		if e, ok := s.err[query]; ok {
			return nil, e
		}
	}
	if s.results != nil {
		if r, ok := s.results[query]; ok {
			return r, nil
		}
	}
	return nil, nil
}

// perContentEstimator returns a deterministic token count per content
// string (falling back to len(text)), useful for asserting budget
// behaviour without depending on a real tokenizer. This complements the
// existing fixedEstimator (always returns the same n) defined in
// assembler_test.go.
type perContentEstimator struct {
	costs map[string]int
}

func (e perContentEstimator) Estimate(text string) int {
	if c, ok := e.costs[text]; ok {
		return c
	}
	return len(text)
}

// --- Helpers ---

func mkHit(id, category, content string, importance float64) memory.SearchResult {
	return memory.SearchResult{
		ID:         id,
		Category:   category,
		Content:    content,
		Importance: importance,
	}
}

func mkTrigger(senderID, content string) *repository.Message {
	return &repository.Message{SenderID: senderID, Content: content}
}

// --- Tests ---

func TestMemorySelector_Select_RankedByImportance(t *testing.T) {
	t.Parallel()

	stub := &stubMemorySearcher{
		results: map[string][]memory.SearchResult{
			"interaction with Alice": {
				mkHit("e1", "episodic", "low importance episodic", 0.3),
				mkHit("e2", "episodic", "high importance episodic", 0.9),
			},
			"hello": {
				mkHit("s1", "semantic", "medium importance semantic", 0.5),
			},
		},
	}
	est := perContentEstimator{costs: map[string]int{
		"low importance episodic":    3,
		"high importance episodic":   3,
		"medium importance semantic": 3,
	}}

	sel := NewMemorySelector(stub, est)
	hits, err := sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-1",
		Query:   "hello",
		Trigger: mkTrigger("Alice", "hello"),
	}, 100)

	require.NoError(t, err)
	require.Len(t, hits, 3)
	// Sorted by importance descending.
	assert.Equal(t, 0.9, hits[0].Importance)
	assert.Equal(t, 0.5, hits[1].Importance)
	assert.Equal(t, 0.3, hits[2].Importance)
}

func TestMemorySelector_Select_NilManager_ReturnsNil(t *testing.T) {
	t.Parallel()

	sel := NewMemorySelector(nil, perContentEstimator{})
	hits, err := sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-1",
		Query:   "hello",
		Trigger: mkTrigger("Alice", "hello"),
	}, 100)

	require.NoError(t, err)
	assert.Nil(t, hits)
}

func TestMemorySelector_Select_EmptyQuery_ReturnsNil(t *testing.T) {
	t.Parallel()

	stub := &stubMemorySearcher{}
	sel := NewMemorySelector(stub, perContentEstimator{})
	hits, err := sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-1",
		Query:   "",
		Trigger: mkTrigger("Alice", "hello"),
	}, 100)

	require.NoError(t, err)
	assert.Nil(t, hits)
	// No search calls should have been made.
	assert.Empty(t, stub.calls)
}

func TestMemorySelector_Select_BudgetTruncation_HighImportanceFirst(t *testing.T) {
	t.Parallel()

	stub := &stubMemorySearcher{
		results: map[string][]memory.SearchResult{
			"semantic": {
				mkHit("s1", "semantic", "aaa", 0.9), // cost 50
				mkHit("s2", "semantic", "bbb", 0.7), // cost 50
				mkHit("s3", "semantic", "ccc", 0.5), // cost 50
			},
		},
	}
	// Every content string costs 50 tokens.
	est := perContentEstimator{costs: map[string]int{
		"aaa": 50, "bbb": 50, "ccc": 50,
	}}

	sel := NewMemorySelector(stub, est)
	// Budget 120 fits two hits (50+50=100, third would be 150 > 120).
	hits, err := sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-1",
		Query:   "semantic",
	}, 120)

	require.NoError(t, err)
	require.Len(t, hits, 2)
	// Highest importance retained.
	assert.Equal(t, "s1", hits[0].ID)
	assert.Equal(t, "s2", hits[1].ID)
}

func TestMemorySelector_Select_ZeroBudget_ReturnsNil(t *testing.T) {
	t.Parallel()

	stub := &stubMemorySearcher{
		results: map[string][]memory.SearchResult{
			"q": {mkHit("s1", "semantic", "x", 0.9)},
		},
	}
	sel := NewMemorySelector(stub, perContentEstimator{})
	hits, err := sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-1",
		Query:   "q",
	}, 0)

	require.NoError(t, err)
	assert.Nil(t, hits)
}

func TestMemorySelector_Select_DualPathDedup(t *testing.T) {
	t.Parallel()

	// "dup" appears in both episodic and semantic paths.
	shared := mkHit("dup", "episodic", "shared memory", 0.8)
	stub := &stubMemorySearcher{
		results: map[string][]memory.SearchResult{
			"interaction with Bob": {
				shared,
				mkHit("e-only", "episodic", "episodic only", 0.6),
			},
			"topic": {
				shared, // duplicate ID
				mkHit("s-only", "semantic", "semantic only", 0.7),
			},
		},
	}
	sel := NewMemorySelector(stub, perContentEstimator{})
	hits, err := sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-1",
		Query:   "topic",
		Trigger: mkTrigger("Bob", "topic"),
	}, 1000)

	require.NoError(t, err)
	require.Len(t, hits, 3) // dup appears once
	// Collect IDs into a set to verify dedup.
	ids := map[string]bool{}
	for _, h := range hits {
		assert.False(t, ids[h.ID], "ID %s appeared more than once", h.ID)
		ids[h.ID] = true
	}
	assert.True(t, ids["dup"])
	assert.True(t, ids["e-only"])
	assert.True(t, ids["s-only"])
}

func TestMemorySelector_Select_EpisodicSkippedWhenNoSender(t *testing.T) {
	t.Parallel()

	stub := &stubMemorySearcher{
		results: map[string][]memory.SearchResult{
			"query": {mkHit("s1", "semantic", "sem", 0.5)},
		},
	}
	sel := NewMemorySelector(stub, perContentEstimator{})

	// Trigger is nil — episodic path should be skipped.
	hits, err := sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-1",
		Query:   "query",
		Trigger: nil,
	}, 100)

	require.NoError(t, err)
	require.Len(t, hits, 1)
	// Only the semantic search should have run.
	require.Len(t, stub.calls, 1)
	assert.Equal(t, "query", stub.calls[0].query)
}

func TestMemorySelector_Select_SearchErrorDoesNotBlock(t *testing.T) {
	t.Parallel()

	stub := &stubMemorySearcher{
		err: map[string]error{
			"interaction with Alice": assert.AnError,
		},
		results: map[string][]memory.SearchResult{
			"hello": {mkHit("s1", "semantic", "sem", 0.5)},
		},
	}
	sel := NewMemorySelector(stub, perContentEstimator{})
	hits, err := sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-1",
		Query:   "hello",
		Trigger: mkTrigger("Alice", "hello"),
	}, 100)

	// Episodic error is swallowed; semantic results still returned.
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "s1", hits[0].ID)
}

func TestMemorySelector_Select_VerifiesSearchParameters(t *testing.T) {
	t.Parallel()

	stub := &stubMemorySearcher{}
	sel := NewMemorySelector(stub, perContentEstimator{})
	_, _ = sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-42",
		Query:   "kafka",
		Trigger: mkTrigger("Carol", "kafka"),
	}, 100)

	require.Len(t, stub.calls, 2)
	// Episodic call.
	assert.Equal(t, "agent-42", stub.calls[0].ownerID)
	assert.Equal(t, memory.ScopeAgent, stub.calls[0].scope)
	assert.Equal(t, "interaction with Carol", stub.calls[0].query)
	assert.Equal(t, memoryPerTurnLimit, stub.calls[0].limit)
	// Semantic call.
	assert.Equal(t, "agent-42", stub.calls[1].ownerID)
	assert.Equal(t, memory.ScopeAgent, stub.calls[1].scope)
	assert.Equal(t, "kafka", stub.calls[1].query)
	assert.Equal(t, memoryPerTurnLimit, stub.calls[1].limit)
}

func TestFillWithinBudget_FirstHitExceedsBudget(t *testing.T) {
	t.Parallel()

	sorted := []memory.SearchResult{
		mkHit("big", "semantic", "huge", 0.9),
		mkHit("small", "semantic", "tiny", 0.3),
	}
	est := perContentEstimator{costs: map[string]int{"huge": 200, "tiny": 5}}

	// Budget 100 < 200, so first (and highest-importance) hit is dropped
	// by the break — no lower-importance fallback.
	result := fillWithinBudget(sorted, 100, est)
	assert.Nil(t, result)
}

func TestMergeAndDedepMemories_EmptyIDAlwaysRetained(t *testing.T) {
	t.Parallel()

	episodic := []memory.SearchResult{
		mkHit("", "episodic", "no-id-1", 0.5),
	}
	semantic := []memory.SearchResult{
		mkHit("", "semantic", "no-id-2", 0.5),
	}
	result := mergeAndDedepMemories(episodic, semantic)
	// Both empty-ID hits are retained (treated as unique).
	assert.Len(t, result, 2)
}

func TestNilMemorySelector_ReturnsNil(t *testing.T) {
	t.Parallel()

	var sel nilMemorySelector
	hits, err := sel.Select(context.Background(), MemorySelectRequest{}, 100)
	require.NoError(t, err)
	assert.Nil(t, hits)
}

// TestMemorySelector_Select_RoomIDAddsRoomSharedPath pins the room-dimension
// retrieval (PROD memory roadmap task A P1): a request carrying RoomID adds a
// third search call scoped to (roomID, ScopeRoom), and its hits participate in
// merge/dedup. Without RoomID the room path is skipped entirely.
func TestMemorySelector_Select_RoomIDAddsRoomSharedPath(t *testing.T) {
	t.Parallel()

	stub := &stubMemorySearcher{
		results: map[string][]memory.SearchResult{
			"hello": {
				mkHit("s1", "semantic", "agent semantic hit", 0.5),
			},
			// The room path issues the SAME query under the room scope; the
			// stub dispatches on query alone, so key a room-only answer by a
			// query unique to the room request.
			"room decision": {
				mkHit("r1", "decision", "room shared decision", 0.8),
			},
		},
	}

	sel := NewMemorySelector(stub, perContentEstimator{})

	// With RoomID: room-scoped search is issued.
	hits, err := sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-1",
		RoomID:  "room-1",
		Query:   "room decision",
	}, 100)
	require.NoError(t, err)
	assert.Len(t, hits, 1)
	assert.Equal(t, "r1", hits[0].ID)

	found := false
	for _, c := range stub.calls {
		if c.ownerID == "room-1" && c.scope == memory.ScopeRoom {
			found = true
		}
	}
	assert.True(t, found, "expected a room-scoped search call, got %+v", stub.calls)

	// Without RoomID: no room-scoped call is made.
	stub.calls = nil
	hits, err = sel.Select(context.Background(), MemorySelectRequest{
		AgentID: "agent-1",
		Query:   "room decision",
	}, 100)
	require.NoError(t, err)
	assert.NotEmpty(t, hits)
	for _, c := range stub.calls {
		assert.NotEqual(t, memory.ScopeRoom, c.scope, "room path must be skipped without RoomID")
	}
}
