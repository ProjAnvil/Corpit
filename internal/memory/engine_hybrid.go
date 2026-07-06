package memory

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sort"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"golang.org/x/sync/errgroup"
)

// rrfConstant is the smoothing parameter k in the Reciprocal Rank Fusion
// formula: score(d) = Σ w_r / (k + rank_r(d)). The value 60 is the standard
// empirical constant from the original RRF paper (Cormack et al., 2009),
// which provides good fusion quality across a wide range of retrieval tasks.
const rrfConstant = 60.0

// HybridEngine combines FTS5 keyword search and chromem-go vector search via
// Reciprocal Rank Fusion (RRF). It is the strategy for corps that want both
// lexical precision (FTS5) and semantic recall (vectors) — neither replaces
// the other; results from both are merged by RRF scoring.
//
// Concurrency model (DSN_28 §3.3 errata): the two engines are queried
// concurrently using errgroup. Each goroutine absorbs its own error (returns
// nil to errgroup) so a single failing path does NOT cancel the sibling via
// ctx — only after both goroutines complete do we decide whether to return
// the merged result, fall back to the surviving path, or surface a wrapped
// error when both failed. This contract comes from todo L91-93 and overrides
// the DSN's illustrative channel-based wait pattern.
//
// Store delegation: HybridEngine.Store forwards to chromemEngine.Store only.
// ChromemEngine.Store writes the authoritative SQLite row (which fires the
// FTS5 triggers and auto-indexes the row for keyword search) and then writes
// the vector index. Calling fts5Engine.Store first would attempt a second
// SQLite INSERT and hit a PRIMARY KEY conflict — the DSN §3.3 example has
// this latent bug; we avoid it by writing once through chromemEngine.
type HybridEngine struct {
	fts5Engine    *FTS5Engine
	chromemEngine *ChromemEngine
	fts5Weight    float64
	vectorWeight  float64
	repo          *repository.MemoryRepo
	db            *sql.DB
}

// NewHybridEngine constructs a HybridEngine. Both engine arguments are
// required (nil returns an error).
//
// Weight normalization (Lead audit point E):
//   - Both weights zero → default 0.3 / 0.7 (DSN §5.2)
//   - Otherwise → use as-is, including the case where exactly one is zero
//     (which means "exclude that engine from the fusion" — a useful knob
//     that the strict "any zero = default" rule would silently override).
//
// Negative weights are not validated; RRF will produce nonsensical scores
// but will not panic. Operators who set negative weights get what they
// asked for.
func NewHybridEngine(fts5 *FTS5Engine, chromem *ChromemEngine, opts HybridOptions) (*HybridEngine, error) {
	if fts5 == nil {
		return nil, fmt.Errorf("hybrid engine: fts5 engine is nil")
	}
	if chromem == nil {
		return nil, fmt.Errorf("hybrid engine: chromem engine is nil")
	}

	fts5W, vecW := normalizeHybridWeights(opts.FTS5Weight, opts.VectorWeight)

	return &HybridEngine{
		fts5Engine:    fts5,
		chromemEngine: chromem,
		fts5Weight:    fts5W,
		vectorWeight:  vecW,
		repo:          repository.NewMemoryRepo(fts5.db),
		db:            fts5.db,
	}, nil
}

// normalizeHybridWeights applies the documented default-when-both-zero rule.
// See NewHybridEngine godoc for the full rationale.
func normalizeHybridWeights(fts5W, vecW float64) (float64, float64) {
	if fts5W == 0 && vecW == 0 {
		return 0.3, 0.7
	}
	return fts5W, vecW
}

// Weights returns the effective (post-normalization) FTS5 and vector weights
// used by this engine. Exported for test inspection — production code should
// not depend on these values at runtime.
func (e *HybridEngine) Weights() (fts5, vector float64) {
	return e.fts5Weight, e.vectorWeight
}

// Store writes a memory via the chromem engine only. ChromemEngine.Store
// writes the authoritative SQLite row (which the FTS5 triggers pick up
// automatically) and then updates the vector index. This single-write path
// avoids the DSN §3.3 HybridEngine.Store double-write bug where calling both
// fts5Engine.Store and chromemEngine.Store would cause a PRIMARY KEY conflict
// on the second SQLite INSERT.
//
// Embedding / vector-index failures are logged inside ChromemEngine.Store
// and do not abort the SQLite write, so the memory remains discoverable via
// FTS5 search even when the vector backend is unavailable.
func (e *HybridEngine) Store(ctx context.Context, mem *repository.Memory) (string, error) {
	id, err := e.chromemEngine.Store(ctx, mem)
	if err != nil {
		return "", fmt.Errorf("hybrid store: %w", err)
	}
	return id, nil
}

// Search concurrently queries the FTS5 and chromem engines, then merges the
// two ranked lists via Reciprocal Rank Fusion (RRF).
//
// Concurrency: errgroup is used for goroutine synchronization and ctx
// propagation only. Each goroutine absorbs its own error (returns nil to
// errgroup) so a single failing path does NOT cancel its sibling — only
// after both goroutines complete do we decide the final outcome:
//
//   - Both succeed → RRF-merge both ranked lists, return merged top-N.
//   - Exactly one fails → log the failure (slog.Warn, never silently
//     swallowed), return the surviving path's results unchanged (no RRF).
//   - Both fail → return a wrapped error containing both underlying errors.
//     This contract overrides the naive "return empty slice on failure"
//     behaviour and is required by todo L91-93.
//
// Empty query delegates to the FTS5 path: vector search has no useful
// "list all" mode, and importance-ordered listing is already optimal.
func (e *HybridEngine) Search(ctx context.Context, ownerID, scope, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 10
	}

	// Empty query → FTS5 path (importance listing). No semantic meaning to
	// embed, and FTS5 is the canonical authority for "list by importance".
	if query == "" {
		return e.fts5Engine.Search(ctx, ownerID, scope, query, limit)
	}

	// Over-fetch each path so RRF has a richer candidate pool. Two engines
	// rarely agree on top-N; asking for limit*2 each gives the fusion
	// formula more headroom to surface consensus results.
	each := limit * 2

	var (
		fts5Results []SearchResult
		vecResults  []SearchResult
		fts5Err     error
		vecErr      error
	)

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		fts5Results, fts5Err = e.fts5Engine.Search(gctx, ownerID, scope, query, each)
		if fts5Err != nil {
			// Absorb the error so errgroup does not cancel the sibling.
			// The sibling goroutine's result is still useful on its own.
			slog.Warn("hybrid: fts5 search path failed",
				"owner_id", ownerID, "scope", scope, "query", query, "error", fts5Err)
		}
		return nil
	})
	g.Go(func() error {
		vecResults, vecErr = e.chromemEngine.Search(gctx, ownerID, scope, query, each)
		if vecErr != nil {
			slog.Warn("hybrid: chromem search path failed",
				"owner_id", ownerID, "scope", scope, "query", query, "error", vecErr)
		}
		return nil
	})

	// errgroup.Wait never returns a non-nil error here because both
	// goroutines return nil unconditionally — but we still call it for the
	// synchronization barrier and ctx-cancellation semantics.
	if err := g.Wait(); err != nil {
		// Defensive: should be unreachable, but if errgroup ever did return
		// an error (e.g. future Go runtime panic-on-cancel), we surface it
		// rather than silently proceeding with potentially torn state.
		return nil, fmt.Errorf("hybrid search: errgroup wait: %w", err)
	}

	// Both failed → surface a wrapped error so the caller knows the search
	// itself broke (rather than silently receiving an empty slice, which
	// the caller would interpret as "no matches").
	if fts5Err != nil && vecErr != nil {
		return nil, fmt.Errorf("hybrid search: both paths failed (fts5: %v; vector: %v)", fts5Err, vecErr)
	}

	// Exactly one failed → return the surviving path's results. No RRF
	// merge is meaningful with only one ranked list.
	if fts5Err != nil {
		return capResults(vecResults, limit), nil
	}
	if vecErr != nil {
		return capResults(fts5Results, limit), nil
	}

	// Both succeeded → RRF merge.
	return mergeByRRF(fts5Results, vecResults, e.fts5Weight, e.vectorWeight, limit), nil
}

// SearchHierarchical delegates to the FTS5 engine. Cross-scope semantic
// search would require per-scope embedding queries and quota allocation;
// Phase 3 keeps the FTS5 keyword path (same decision as ChromemEngine).
func (e *HybridEngine) SearchHierarchical(ctx context.Context, agentID, deptID, corpID, query string, limit int) ([]SearchResult, error) {
	return e.fts5Engine.SearchHierarchical(ctx, agentID, deptID, corpID, query, limit)
}

// Delete removes the memory from SQLite (authoritative) and the chromem-go
// index. FTS5 cleanup is handled by the SQLite `memories_ad` trigger, so we
// only need to call chromemEngine.Delete — its implementation already does
// repo.Delete (which fires the FTS5 trigger) plus the vector-index cleanup.
func (e *HybridEngine) Delete(ctx context.Context, memoryID string) error {
	if err := e.chromemEngine.Delete(ctx, memoryID); err != nil {
		return fmt.Errorf("hybrid delete: %w", err)
	}
	return nil
}

// Close is a no-op: both underlying engines own no resources beyond the
// shared *sql.DB (owned by Engine). PersistentDB writes synchronously, so
// there is nothing to flush.
func (e *HybridEngine) Close() error { return nil }

// Reindex delegates to the chromem leg's Reindex. The FTS5 leg needs no
// reindexing — its index is maintained by SQLite triggers on every Store /
// Delete. Only the vector index can fall behind after an embedding-backend
// outage or an engine switch.
func (e *HybridEngine) Reindex(ctx context.Context, ownerID, scope string) (int, error) {
	return e.chromemEngine.Reindex(ctx, ownerID, scope)
}

// mergeByRRF fuses two ranked result lists via Reciprocal Rank Fusion.
//
// For each result d, the fused score is:
//
//	score(d) = w_fts5 / (k + rank_fts5(d)) + w_vec / (k + rank_vec(d))
//
// where rank is 1-indexed (rank 1 = top result in that path's list), k is
// the smoothing constant (60 — see rrfConstant godoc), and w_fts5 / w_vec
// are the configured engine weights. Results appearing in only one list
// contribute a single term; results appearing in both get both terms (which
// is exactly the consensus boost RRF is designed to provide).
//
// The merged list is sorted by fused score descending and capped at limit.
// Ties in fused score are broken by insertion order (stable sort) to keep
// the fusion deterministic across runs.
func mergeByRRF(fts5Results, vecResults []SearchResult, fts5W, vecW float64, limit int) []SearchResult {
	type scoredResult struct {
		result SearchResult
		score  float64
	}

	scoreMap := make(map[string]float64)
	resultMap := make(map[string]SearchResult)
	insertionOrder := make([]string, 0) // for deterministic tie-breaking

	// record registers a result on its first appearance only. The scoreMap
	// accumulation is done separately by the caller, so this closure's only
	// job is to populate resultMap (first-seen wins — fts5 path runs first,
	// so its Content is preserved when the same ID appears in both lists)
	// and to maintain insertionOrder for stable tie-breaking.
	// NOTE: check resultMap (NOT scoreMap) for prior existence — scoreMap is
	// updated BEFORE record() is called for each result, so a scoreMap check
	// would always report "exists" and never append.
	record := func(r SearchResult) {
		if _, exists := resultMap[r.ID]; exists {
			return
		}
		resultMap[r.ID] = r
		insertionOrder = append(insertionOrder, r.ID)
	}

	// FTS5 contributions.
	for i, r := range fts5Results {
		rank := float64(i + 1) // 1-indexed
		scoreMap[r.ID] += fts5W / (rrfConstant + rank)
		record(r)
	}

	// Vector contributions.
	for i, r := range vecResults {
		rank := float64(i + 1)
		scoreMap[r.ID] += vecW / (rrfConstant + rank)
		record(r)
	}

	// Build the scored slice in insertion order so sort.SliceStable keeps
	// deterministic ties.
	ranked := make([]scoredResult, 0, len(insertionOrder))
	for _, id := range insertionOrder {
		ranked = append(ranked, scoredResult{result: resultMap[id], score: scoreMap[id]})
	}

	sort.SliceStable(ranked, func(i, j int) bool {
		return ranked[i].score > ranked[j].score
	})

	// Cap at limit.
	if limit > len(ranked) {
		limit = len(ranked)
	}
	out := make([]SearchResult, 0, limit)
	for i := 0; i < limit; i++ {
		out = append(out, ranked[i].result)
	}
	return out
}

// capResults returns at most `limit` items from in. Used by the one-failed
// fallback path to honour the caller's limit even when the surviving path
// over-fetched.
func capResults(in []SearchResult, limit int) []SearchResult {
	if limit >= len(in) {
		return in
	}
	if limit <= 0 {
		return nil
	}
	return in[:limit]
}
