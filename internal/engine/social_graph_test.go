package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSocialGraphTestDB(t *testing.T) *repository.SocialEdgeRepo {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })
	return repository.NewSocialEdgeRepo(db.DB)
}

func TestRecordInteraction(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	err := g.RecordInteraction(ctx, "alice", "bob", "MENTIONED")
	require.NoError(t, err)

	edge, err := repo.GetEdge(ctx, "alice", "bob", "MENTIONED")
	require.NoError(t, err)
	assert.Equal(t, "alice", edge.FromID)
	assert.Equal(t, "bob", edge.ToID)
	assert.Equal(t, "MENTIONED", edge.EdgeType)
	assert.InDelta(t, 0.60, edge.Weight, 0.001)
	assert.Equal(t, 1, edge.EventCount)
}

func TestRecordInteraction_Accumulate(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "REPLIED_TO"))
	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "REPLIED_TO"))
	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "REPLIED_TO"))

	edge, err := repo.GetEdge(ctx, "alice", "bob", "REPLIED_TO")
	require.NoError(t, err)
	assert.InDelta(t, 1.20, edge.Weight, 0.001) // 0.40 * 3
	assert.Equal(t, 3, edge.EventCount)
}

func TestGetRelationScore(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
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
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	score, err := g.GetRelationScore(ctx, "alice", "unknown")
	require.NoError(t, err)
	assert.InDelta(t, 0.05, score, 0.001) // baseline
}

func TestDecayAll(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "MENTIONED"))

	edgeBefore, err := repo.GetEdge(ctx, "alice", "bob", "MENTIONED")
	require.NoError(t, err)
	weightBefore := edgeBefore.Weight

	n, err := g.DecayAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	edgeAfter, err := repo.GetEdge(ctx, "alice", "bob", "MENTIONED")
	require.NoError(t, err)
	assert.Less(t, edgeAfter.Weight, weightBefore)
	assert.Greater(t, edgeAfter.Weight, 0.0) // not zero
}

func TestGetGroupEngagement(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "target", "INVITED"))
	require.NoError(t, g.RecordInteraction(ctx, "bob", "target", "MENTIONED"))

	score, err := g.GetGroupEngagement(ctx, "target", []string{"alice", "bob"})
	require.NoError(t, err)
	assert.Greater(t, score, 0.5) // both have interactions
	assert.LessOrEqual(t, score, 1.0)
}

func TestGetGroupEngagement_Empty(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	score, err := g.GetGroupEngagement(ctx, "target", nil)
	require.NoError(t, err)
	assert.Equal(t, 0.0, score)
}

func TestRecordInteraction_MaxWeight(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	// Record many interactions to exceed MaxEdgeWeight (5.0)
	for i := 0; i < 20; i++ {
		require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "INVITED"))
	}

	edge, err := repo.GetEdge(ctx, "alice", "bob", "INVITED")
	require.NoError(t, err)
	assert.LessOrEqual(t, edge.Weight, engine.MaxEdgeWeight+0.001,
		"weight should not exceed MaxEdgeWeight")
}

func TestRecordInteraction_InvitedBy(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	err := g.RecordInteraction(ctx, "bob", "alice", "INVITED_BY")
	require.NoError(t, err)

	edge, err := repo.GetEdge(ctx, "bob", "alice", "INVITED_BY")
	require.NoError(t, err)
	assert.Equal(t, "bob", edge.FromID)
	assert.Equal(t, "alice", edge.ToID)
	assert.Equal(t, "INVITED_BY", edge.EdgeType)
	assert.InDelta(t, 0.50, edge.Weight, 0.001)
}

// --- Boundary case tests ---

func TestRecordInteraction_UnknownEdgeType(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	// Unknown edge type should use fallback weight of 0.10
	err := g.RecordInteraction(ctx, "alice", "bob", "UNKNOWN_TYPE")
	require.NoError(t, err)

	edge, err := repo.GetEdge(ctx, "alice", "bob", "UNKNOWN_TYPE")
	require.NoError(t, err)
	assert.InDelta(t, 0.10, edge.Weight, 0.001)
}

func TestNewSocialGraph_ZeroDecayRate(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	// Zero decay rate should default to 0.02
	g := engine.NewSocialGraph(repo, 0)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "MENTIONED"))
	n, err := g.DecayAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

func TestNewSocialGraph_NegativeDecayRate(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	// Negative decay rate should default to 0.02
	g := engine.NewSocialGraph(repo, -1.0)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "bob", "MENTIONED"))
	n, err := g.DecayAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

func TestDecayAll_EmptyGraph(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	n, err := g.DecayAll(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, n)
}

func TestGetRelationScore_SelfRelation(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	// Self-relation with no edges should return baseline
	score, err := g.GetRelationScore(ctx, "alice", "alice")
	require.NoError(t, err)
	assert.InDelta(t, 0.05, score, 0.001) // baseline for no edge
}

func TestGetGroupEngagement_SingleSender(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	require.NoError(t, g.RecordInteraction(ctx, "alice", "target", "MENTIONED"))

	score, err := g.GetGroupEngagement(ctx, "target", []string{"alice"})
	require.NoError(t, err)
	assert.Greater(t, score, 0.5)
}

func TestGetGroupEngagement_NoInteractions(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	// Senders have no interactions with target
	score, err := g.GetGroupEngagement(ctx, "target", []string{"alice", "bob"})
	require.NoError(t, err)
	// Both should return baseline 0.05
	assert.InDelta(t, 0.05, score, 0.001)
}

func TestRecordInteraction_IgnoredNegativeWeight(t *testing.T) {
	repo := setupSocialGraphTestDB(t)
	g := engine.NewSocialGraph(repo, 0.02)
	ctx := context.Background()

	// IGNORED has negative weight -0.10
	err := g.RecordInteraction(ctx, "alice", "bob", "IGNORED")
	require.NoError(t, err)

	edge, err := repo.GetEdge(ctx, "alice", "bob", "IGNORED")
	require.NoError(t, err)
	assert.InDelta(t, -0.10, edge.Weight, 0.001)
}
