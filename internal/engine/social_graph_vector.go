package engine

// DSN_49 C2: semantic agent search over the social graph. Agent nodes carry
// a semantic_vec prop (embedding of "name — role"); the agent_semantic index
// is declared lazily — the dimension is only known after the first
// successful embedding — and the backfill runs asynchronously off the hire
// path with epoch protection against rename races.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/projanvil/vectra"
)

const (
	vecStateUndeclared  uint32 = 0
	vecStateDeclared    uint32 = 1
	vecStateUnavailable uint32 = 2
)

const (
	vecIndexName = "agent_semantic"
	vecPropName  = "semantic_vec"
	vecEmbedWait = 10 * time.Second // per-call budget for one embedding round trip
)

// ensureVectorIndexLocked lazily declares the vector index at the first
// known dimension. Must hold g.mu and must NOT run inside a Batch closure —
// CreateVectorIndex rejects mid-batch backfills with ErrInBatch
// (vectra_vector.go). A restart finds the declaration already persisted in
// the library: ErrVectorIndexExists counts as declared (skipping this would
// permanently disable the feature on every restart), and dimension drift is
// caught query-side (QueryVector's dim check maps to ErrVectorIndexNotReady).
func (g *SocialGraph) ensureVectorIndexLocked(dim int) bool {
	if g.embed == nil {
		return false
	}
	switch g.vecState.Load() {
	case vecStateDeclared:
		return true
	case vecStateUnavailable:
		return false
	}
	err := g.live.CreateVectorIndex(vectra.VectorIndexDecl{
		Name: vecIndexName, Prop: vecPropName, Dim: dim, Metric: "cosine",
	})
	switch {
	case err == nil, errors.Is(err, vectra.ErrVectorIndexExists):
		g.vecState.Store(vecStateDeclared)
		return true
	default:
		g.vecState.Store(vecStateUnavailable)
		slog.Warn("social graph vector index unavailable; semantic search disabled until restart",
			"dim", dim, "error", err)
		return false
	}
}

// maybeGenAgentVector starts one async backfill task for id unless one is
// already in flight (the in-flight guard plus the epoch check make stale
// completions harmless: a rename during a flight only bumps the epoch, and
// the returning task carrying the old epoch is dropped).
func (g *SocialGraph) maybeGenAgentVector(id string, epoch uint64) {
	g.mu.Lock()
	start := g.embed != nil && g.vecState.Load() != vecStateUnavailable && !g.vecInFlight[id]
	if start {
		g.vecInFlight[id] = true
	}
	g.mu.Unlock()
	if !start {
		return
	}
	go func() {
		defer func() {
			g.mu.Lock()
			delete(g.vecInFlight, id)
			g.mu.Unlock()
		}()
		g.genAgentVector(id, epoch)
	}()
}

func (g *SocialGraph) genAgentVector(id string, epoch uint64) {
	g.mu.Lock()
	info, ok := g.nodeMeta[id]
	g.mu.Unlock()
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), vecEmbedWait)
	defer cancel()
	vec, err := g.embed(ctx, info.name+" — "+info.role)
	if err != nil {
		slog.Warn("social graph vector backfill failed", "agent", id, "error", err)
		return
	}
	g.applyAgentVector(id, epoch, vec)
}

// applyAgentVector lands a generated vector. The epoch check drops tasks
// superseded by a newer EnsureAgentNode (rename race, plan-audit M2). The
// write carries the FULL prop set — AddNode replaces the node wholesale, so
// a name/role-less "vector-only" write would erase the card props.
func (g *SocialGraph) applyAgentVector(id string, epoch uint64, vec []float32) {
	g.mu.Lock()
	info, ok := g.nodeMeta[id]
	if !ok || info.vecEpoch != epoch {
		return // stale: a newer EnsureAgentNode owns this node now
	}
	if !g.ensureVectorIndexLocked(len(vec)) {
		g.mu.Unlock()
		return
	}
	props := agentNodeProps(info.name, info.role)
	props[vecPropName] = vec
	_ = g.live.Batch(func(*vectra.Graph) {
		_, _ = g.live.AddNode(id, nodeLabelAgent, props)
	})
	g.bumpLocked()
	g.mu.Unlock()
	g.pub.Wake()
}

// SimilarAgents returns the agents semantically nearest to the query text,
// served from the published snapshot's read-only vector snapshot. Every
// degradation — no provider, hashing provider, embedding call failure,
// dimension drift, undeclared index — maps to ErrVectorIndexNotReady so the
// caller can steer agents to SearchByName. Results are approximate and
// unordered across calls (engine contract, VectorHit doc).
func (g *SocialGraph) SimilarAgents(ctx context.Context, query string, limit int) ([]SimilarAgent, int, bool, error) {
	if limit <= 0 {
		limit = 5
	}
	if limit > 20 {
		limit = 20
	}
	if g.embed == nil || query == "" || g.vecState.Load() != vecStateDeclared {
		return nil, 0, false, ErrVectorIndexNotReady
	}
	vec, err := g.embed(ctx, query)
	if err != nil {
		return nil, 0, false, ErrVectorIndexNotReady
	}
	pub := g.published.Load()
	if pub == nil {
		return nil, 0, false, ErrVectorIndexNotReady
	}
	hits, qErr := pub.QueryVector(vecIndexName, vec, vectra.QueryVectorOptions{K: limit, Label: nodeLabelAgent})
	if qErr != nil {
		return nil, 0, false, ErrVectorIndexNotReady
	}
	out := make([]SimilarAgent, 0, len(hits))
	for _, h := range hits {
		sa := SimilarAgent{ID: h.Key, Score: h.Score}
		if n, ok := pub.NodeByKey(h.Key); ok {
			sa.Name = propString(n.Props, "name")
		}
		out = append(out, sa)
	}
	return out, len(out), false, nil
}
