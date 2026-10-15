package ctxasm

import (
	"context"
	"log/slog"
	"sort"

	"github.com/ProjAnvil/Corpit/internal/memory"
)

// memorySearcher is the subset of *memory.Manager that memorySelectorImpl
// depends on. Declared as an interface (following the same pattern as
// ChatManager and agentRepoReader in assembler.go) so that tests can
// substitute a stub without pulling in a real sqlite-backed Manager.
//
// *memory.Manager implements this interface implicitly (manager.go:105).
type memorySearcher interface {
	// Search performs a scoped full-text/embedding search and returns
	// ranked hits. The concrete *memory.Manager.Search signature is:
	//   Search(ctx, ownerID, scope, query string, limit int) ([]SearchResult, error)
	Search(ctx context.Context, ownerID, scope, query string, limit int) ([]memory.SearchResult, error)
}

// memoryPerTurnLimit is the per-path retrieval cap (episodic and semantic
// each fetch up to this many hits before merge/dedup). Matches the retrieval
// limit of the legacy InnerMonologue.RetrieveMemories (removed in DSN_46 —
// historically 5 hits per path).
const memoryPerTurnLimit = 5

// memorySelectorImpl is the production MemorySelector (DSN_36 §4.5).
//
// It performs dual-path retrieval modelled on
// InnerMonologue.RetrieveMemories:
//   - Episodic: query "interaction with {senderID}" (prior interactions
//     with this sender).
//   - Semantic: query is the trigger message content (topical knowledge).
//
// Results are merged, de-duplicated by ID, sorted by importance
// descending, then greedily filled within the caller-supplied token
// budget. The greedy fill is a first-fit-decreasing truncation: starting
// from the highest-importance hit, each hit is added until adding the
// next would exceed the budget, at which point the fill stops.
type memorySelectorImpl struct {
	memMgr    memorySearcher
	estimator TokenEstimator
	logger    *slog.Logger
}

// MemorySelectorOption configures a memorySelectorImpl at construction
// time.
type MemorySelectorOption func(*memorySelectorImpl)

// WithMemorySelectorLogger supplies a structured logger for the selector.
// When nil or unset, slog.Default() is used.
func WithMemorySelectorLogger(l *slog.Logger) MemorySelectorOption {
	return func(s *memorySelectorImpl) {
		if l != nil {
			s.logger = l
		}
	}
}

// NewMemorySelector constructs a MemorySelector backed by the given
// memorySearcher and TokenEstimator.
//
// If memMgr is nil the returned selector is effectively a no-op: Select
// returns (nil, nil) for every call. This keeps callers (notably
// getOrCreateContextAssembler) simple — they can always wire a selector
// and rely on the nil-manager short-circuit.
func NewMemorySelector(memMgr memorySearcher, est TokenEstimator, opts ...MemorySelectorOption) MemorySelector {
	s := &memorySelectorImpl{
		memMgr:    memMgr,
		estimator: est,
		logger:    slog.Default(),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Select implements MemorySelector (DSN_36 §4.5.2).
//
// The method is resilient: individual search-path failures are logged
// and downgraded to empty results (not propagated as errors), so a
// transient FTS5 hiccup on one path does not suppress the other. The
// only way Select returns an error is an unrecoverable internal fault —
// in practice it always returns (hits, nil) or (nil, nil).
func (s *memorySelectorImpl) Select(ctx context.Context, req MemorySelectRequest, tokenBudget int) ([]memory.SearchResult, error) {
	if s == nil || s.memMgr == nil || req.Query == "" {
		return nil, nil
	}

	ownerID := req.AgentID
	scope := memory.ScopeAgent

	// Episodic path: interactions with this sender.
	var episodic []memory.SearchResult
	if req.Trigger != nil && req.Trigger.SenderID != "" {
		epQuery := "interaction with " + req.Trigger.SenderID
		hits, err := s.memMgr.Search(ctx, ownerID, scope, epQuery, memoryPerTurnLimit)
		if err != nil {
			s.logger.Warn("episodic memory search failed; skipping episodic path",
				"error", err, "agent_id", ownerID)
		} else {
			episodic = hits
		}
	}

	// Semantic path: topical knowledge from message content.
	var semantic []memory.SearchResult
	hits, err := s.memMgr.Search(ctx, ownerID, scope, req.Query, memoryPerTurnLimit)
	if err != nil {
		s.logger.Warn("semantic memory search failed; skipping semantic path",
			"error", err, "agent_id", ownerID)
	} else {
		semantic = hits
	}

	// Room path: shared room-scoped memories (decisions/conclusions the room
	// collectively recorded), recalled when the conversation happens inside a
	// room (PROD memory roadmap task A P1). Skipped when RoomID is empty.
	var roomShared []memory.SearchResult
	if req.RoomID != "" {
		hits, err := s.memMgr.Search(ctx, req.RoomID, memory.ScopeRoom, req.Query, memoryPerTurnLimit)
		if err != nil {
			s.logger.Warn("room memory search failed; skipping room path",
				"error", err, "room_id", req.RoomID)
		} else {
			roomShared = hits
		}
	}

	merged := mergeAndDedepMemories(episodic, semantic, roomShared)
	if len(merged) == 0 {
		return nil, nil
	}

	// Sort by importance descending; stable so equal-importance hits
	// keep episodic-before-semantic insertion order (a deterministic
	// tie-break useful for byte-equality in eval).
	sort.SliceStable(merged, func(i, j int) bool {
		return merged[i].Importance > merged[j].Importance
	})

	return fillWithinBudget(merged, tokenBudget, s.estimator), nil
}

// mergeAndDedepMemories combines the per-path hit slices, removing duplicates
// by ID. Earlier paths take precedence (first occurrence wins) in episodic →
// semantic → room-shared order, so a memory surfaced by two paths is kept
// from the earlier slice. Hits with an empty ID are always retained (they
// are treated as unique).
func mergeAndDedepMemories(paths ...[]memory.SearchResult) []memory.SearchResult {
	total := 0
	for _, p := range paths {
		total += len(p)
	}
	seen := make(map[string]struct{}, total)
	out := make([]memory.SearchResult, 0, total)
	for _, path := range paths {
		for _, h := range path {
			if h.ID == "" {
				out = append(out, h)
				continue
			}
			if _, dup := seen[h.ID]; dup {
				continue
			}
			seen[h.ID] = struct{}{}
			out = append(out, h)
		}
	}
	return out
}

// fillWithinBudget greedily selects hits from a pre-sorted list (highest
// importance first) using first-fit-decreasing: each hit is added as
// long as cumulative tokens stay within budget; once a hit would push
// the total past budget the fill stops (subsequent lower-importance
// hits are not considered).
//
// A non-positive budget returns nil (nothing fits). Each hit's token
// cost is estimator.Estimate(hit.Content), clamped to a minimum of 1 so
// that an estimator returning 0 does not cause unbounded filling.
func fillWithinBudget(sorted []memory.SearchResult, tokenBudget int, est TokenEstimator) []memory.SearchResult {
	if tokenBudget <= 0 || len(sorted) == 0 {
		return nil
	}
	var kept []memory.SearchResult
	spent := 0
	for _, h := range sorted {
		cost := est.Estimate(h.Content)
		if cost < 1 {
			cost = 1
		}
		if spent+cost > tokenBudget {
			break
		}
		spent += cost
		kept = append(kept, h)
	}
	return kept
}
