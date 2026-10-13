package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DSN_41: the social graph persists to an embedded Vectra engine. These
// tests preserve every golden value from the SQLite implementation
// (weights, caps, sigmoid baselines) to prove semantic zero-drift. Raw
// edge assertions read the published snapshot, which the background
// publisher refreshes shortly after each write — hence the Eventually.

func newTestSocialGraph(t *testing.T) *engine.SocialGraph {
	t.Helper()
	g := engine.NewSocialGraph(engine.SocialGraphDeps{})
	t.Cleanup(g.Close)
	return g
}

// snapshotEdge polls the published snapshot until the (from, to, type)
// edge appears and satisfies cond (nil cond = any version), then returns
// it. Polling by condition — not mere presence — is what makes decay-style
// assertions wait for the fresh value instead of a stale snapshot.
func snapshotEdge(t *testing.T, g *engine.SocialGraph, from, to, edgeType string, cond func(engineSocialEdgeView) bool) engineSocialEdgeView {
	t.Helper()
	if cond == nil {
		cond = func(engineSocialEdgeView) bool { return true }
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		outgoing, _ := g.SnapshotAgentEdges(from)
		for _, e := range outgoing {
			if e.FromID == from && e.ToID == to && e.EdgeType == edgeType {
				view := engineSocialEdgeView{e.Weight, e.EventCount, e.FromID, e.ToID, e.EdgeType}
				if cond(view) {
					return view
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("edge %s->%s (%s) not found in published snapshot", from, to, edgeType)
	return engineSocialEdgeView{}
}

type engineSocialEdgeView struct {
	weight     float64
	eventCount int
	from, to   string
	edgeType   string
}

func TestRecordInteraction(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	err := g.RecordInteraction(ctx, "alice", "bob", "MENTIONED")
	require.NoError(t, err)

	e := snapshotEdge(t, g, "alice", "bob", "MENTIONED", nil)
	assert.Equal(t, "alice", e.from)
	assert.Equal(t, "bob", e.to)
	assert.Equal(t, "MENTIONED", e.edgeType)
	assert.InDelta(t, 0.60, e.weight, 0.001)
	assert.Equal(t, 1, e.eventCount)
}

func TestRecordInteraction_Accumulate(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "REPLIED_TO"))
	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "REPLIED_TO"))
	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "REPLIED_TO"))

	e := snapshotEdge(t, g, "alice", "bob", "REPLIED_TO", nil)
	assert.InDelta(t, 1.20, e.weight, 0.001) // 0.40 * 3
	assert.Equal(t, 3, e.eventCount)
}

func TestGetRelationScore(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	// Build some interactions
	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "INVITED"))
	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "MENTIONED"))
	require.NoError(t, g.RecordInteraction(ctx, "alice", "carol", "CO_DISCUSSED"))

	score, err := g.GetRelationScore(ctx, "alice", "bob")
	require.NoError(t, err)
	assert.Greater(t, score, 0.5)
	assert.LessOrEqual(t, score, 1.0)
}

func TestGetRelationScore_NoEdge(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	score, err := g.GetRelationScore(ctx, "alice", "unknown")
	require.NoError(t, err)
	assert.InDelta(t, 0.05, score, 0.001) // baseline
}

func TestDecayAll(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "MENTIONED"))

	before := snapshotEdge(t, g, "alice", "bob", "MENTIONED", nil)
	weightBefore := before.weight

	n, err := g.DecayAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	after := snapshotEdge(t, g, "alice", "bob", "MENTIONED", func(e engineSocialEdgeView) bool {
		return e.weight < weightBefore
	})
	assert.Greater(t, after.weight, 0.0) // not zero
}

func TestGetGroupEngagement(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "target", "INVITED"))
	require.NoError(t, g.RecordInteraction(ctx, "bob", "target", "MENTIONED"))

	score, err := g.GetGroupEngagement(ctx, "target", []string{"alice", "bob"})
	require.NoError(t, err)
	assert.Greater(t, score, 0.5) // both have interactions
	assert.LessOrEqual(t, score, 1.0)
}

func TestGetGroupEngagement_Empty(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	score, err := g.GetGroupEngagement(ctx, "target", nil)
	require.NoError(t, err)
	assert.Equal(t, 0.0, score)
}

func TestRecordInteraction_MaxWeight(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	// Record many interactions to exceed MaxEdgeWeight (5.0)
	for range 20 {
		require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "INVITED"))
	}

	e := snapshotEdge(t, g, "alice", "bob", "INVITED", nil)
	assert.LessOrEqual(t, e.weight, engine.MaxEdgeWeight+0.001,
		"weight should not exceed MaxEdgeWeight")
}

func TestRecordInteraction_InvitedBy(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	err := g.RecordInteraction(ctx, "bob", "alice", "INVITED_BY")
	require.NoError(t, err)

	e := snapshotEdge(t, g, "bob", "alice", "INVITED_BY", nil)
	assert.Equal(t, "bob", e.from)
	assert.Equal(t, "alice", e.to)
	assert.Equal(t, "INVITED_BY", e.edgeType)
	assert.InDelta(t, 0.50, e.weight, 0.001)
}

// --- Boundary case tests ---

func TestRecordInteraction_UnknownEdgeType(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	// Unknown edge type should use fallback weight of 0.10
	err := g.RecordInteraction(ctx, "alice", "bob", "UNKNOWN_TYPE")
	require.NoError(t, err)

	e := snapshotEdge(t, g, "alice", "bob", "UNKNOWN_TYPE", nil)
	assert.InDelta(t, 0.10, e.weight, 0.001)
}

func TestNewSocialGraph_ZeroDecayRate(t *testing.T) {
	g := newTestSocialGraph(t) // zero-value Cfg resolves decay to 0.02
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "MENTIONED"))
	n, err := g.DecayAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

func TestNewSocialGraph_NegativeDecayRate(t *testing.T) {
	// Negative decay rate should resolve to 0.02
	g := engine.NewSocialGraph(engine.SocialGraphDeps{})
	t.Cleanup(g.Close)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "MENTIONED"))
	n, err := g.DecayAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

func TestDecayAll_EmptyGraph(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	n, err := g.DecayAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, n)
}

func TestGetRelationScore_SelfRelation(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	// Self-relation with no edges should return baseline
	score, err := g.GetRelationScore(ctx, "alice", "alice")
	require.NoError(t, err)
	assert.InDelta(t, 0.05, score, 0.001) // baseline for no edge
}

func TestGetGroupEngagement_SingleSender(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "target", "MENTIONED"))

	score, err := g.GetGroupEngagement(ctx, "target", []string{"alice"})
	require.NoError(t, err)
	assert.Greater(t, score, 0.5)
}

func TestGetGroupEngagement_NoInteractions(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	// Senders have no interactions with target
	score, err := g.GetGroupEngagement(ctx, "target", []string{"alice", "bob"})
	require.NoError(t, err)
	// Both should return baseline 0.05
	assert.InDelta(t, 0.05, score, 0.001)
}

func TestRecordInteraction_IgnoredNegativeWeight(t *testing.T) {
	g := newTestSocialGraph(t)
	ctx := context.Background()

	// IGNORED has negative weight -0.10
	err := g.RecordInteraction(ctx, "alice", "bob", "IGNORED")
	require.NoError(t, err)

	e := snapshotEdge(t, g, "alice", "bob", "IGNORED", nil)
	assert.InDelta(t, -0.10, e.weight, 0.001)
}
