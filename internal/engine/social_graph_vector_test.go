package engine

// DSN_49 C2: semantic-search tests — lazy declaration, async backfill with
// epoch protection, nearest-neighbor correctness over the published
// snapshot, restart persistence of the declaration, and the degradation
// matrix that must surface ErrVectorIndexNotReady.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSocialEmbedder maps semantic keywords to orthogonal basis vectors so
// nearest-neighbor assertions are deterministic: "design" → e0, "data" → e1,
// anything else → e2.
type fakeSocialEmbedder struct {
	dim  int
	fail bool
}

func (f *fakeSocialEmbedder) embed(_ context.Context, text string) ([]float32, error) {
	if f.fail {
		return nil, errors.New("embedding provider down")
	}
	vec := make([]float32, f.dim)
	switch {
	case strings.Contains(strings.ToLower(text), "design"):
		vec[0] = 1
	case strings.Contains(strings.ToLower(text), "data"):
		vec[1] = 1
	default:
		vec[2] = 1
	}
	return vec, nil
}

// waitVecInPublished polls until the published snapshot carries a vector
// for the index (the async backfill + publish path).
func waitVecInPublished(t *testing.T, sg *SocialGraph, key string, dim int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if pub := sg.published.Load(); pub != nil {
			if vec, ok := pub.VectorForNode(vecIndexName, key); ok && len(vec) == dim {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("vector for %q never landed in the published snapshot", key)
}

func TestVector_LazyDeclaration(t *testing.T) {
	fe := &fakeSocialEmbedder{dim: 8}
	sg := newInternalSocialGraph(t, SocialGraphDeps{Embed: fe.embed})
	sg.EnsureAgentNode("designer", "Dee", "visual design")
	waitVecInPublished(t, sg, "designer", 8)

	// Declared on first successful embedding — published snapshot serves.
	require.Equal(t, vecStateDeclared, sg.vecState.Load())

	// No embedder → the state machine never starts.
	sgNone := newInternalSocialGraph(t, SocialGraphDeps{})
	sgNone.EnsureAgentNode("x", "X", "y")
	assert.Equal(t, vecStateUndeclared, sgNone.vecState.Load())
}

func TestVector_AsyncBackfillLandsWithFullProps(t *testing.T) {
	fe := &fakeSocialEmbedder{dim: 8}
	sg := newInternalSocialGraph(t, SocialGraphDeps{Embed: fe.embed})
	sg.EnsureAgentNode("designer", "Dee", "visual design")
	waitVecInPublished(t, sg, "designer", 8)

	// Full prop base: the vector write must not erase name/role.
	pub := sg.published.Load()
	n, ok := pub.NodeByKey("designer")
	require.True(t, ok)
	assert.Equal(t, "Dee", propString(n.Props, "name"))
	assert.Equal(t, "visual design", propString(n.Props, "role"))
	assert.NotNil(t, n.Props[vecPropName], "the semantic vector rides along")
}

func TestVector_RenameRaceDropsStaleVector(t *testing.T) {
	fe := &fakeSocialEmbedder{dim: 8}
	sg := newInternalSocialGraph(t, SocialGraphDeps{Embed: fe.embed})

	// First hire lands; wait for its backfill to finish (poll to a
	// design-semantic vector).
	sg.EnsureAgentNode("a", "Dee", "visual design")
	waitVecInPublished(t, sg, "a", 8)
	vecBefore, _ := sg.published.Load().VectorForNode(vecIndexName, "a")
	require.Equal(t, float32(1), vecBefore[0], "design role embeds to e0")

	// Rename to a data role: epoch bumps, the new backfill lands e1.
	sg.EnsureAgentNode("a", "Dee", "data analysis")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		vec, ok := sg.published.Load().VectorForNode(vecIndexName, "a")
		if ok && vec[1] == 1 && vec[0] == 0 {
			return // the rename's vector superseded the stale one
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("renamed agent never carried the new role's vector — stale epoch not dropped or new task never landed")
}

func TestSimilarAgents_NearestNeighbors(t *testing.T) {
	fe := &fakeSocialEmbedder{dim: 8}
	sg := newInternalSocialGraph(t, SocialGraphDeps{Embed: fe.embed})
	sg.EnsureAgentNode("designer", "Dee", "visual design")
	sg.EnsureAgentNode("analyst", "Ana", "data analysis")
	sg.EnsureAgentNode("other", "Ola", "operations")
	waitVecInPublished(t, sg, "designer", 8)
	waitVecInPublished(t, sg, "analyst", 8)
	waitVecInPublished(t, sg, "other", 8)

	results, total, _, err := sg.SimilarAgents(context.Background(), "design partner", 2)
	require.NoError(t, err)
	require.NotEmpty(t, results)
	assert.Equal(t, "designer", results[0].ID, "the design-role agent is the nearest neighbor")
	assert.Equal(t, len(results), total)
	assert.LessOrEqual(t, len(results), 2)
	assert.NotEqual(t, "analyst", results[0].ID)
}

func TestSimilarAgents_DegradationMatrix(t *testing.T) {
	t.Run("no embedder", func(t *testing.T) {
		sg := newInternalSocialGraph(t, SocialGraphDeps{})
		_, _, _, err := sg.SimilarAgents(context.Background(), "design", 0)
		assert.ErrorIs(t, err, ErrVectorIndexNotReady)
	})

	t.Run("embedding failure", func(t *testing.T) {
		fe := &fakeSocialEmbedder{dim: 8, fail: true}
		sg := newInternalSocialGraph(t, SocialGraphDeps{Embed: fe.embed})
		sg.EnsureAgentNode("a", "Dee", "design")
		// The failed backfill leaves the index undeclared.
		time.Sleep(50 * time.Millisecond)
		_, _, _, err := sg.SimilarAgents(context.Background(), "design", 0)
		assert.ErrorIs(t, err, ErrVectorIndexNotReady)
	})

	t.Run("dimension drift after restart", func(t *testing.T) {
		corp := "vec-drift"
		t.Setenv("CORPIT_HOME", t.TempDir())

		sg1 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger(),
			Embed: (&fakeSocialEmbedder{dim: 8}).embed})
		sg1.EnsureAgentNode("designer", "Dee", "visual design")
		waitVecInPublished(t, sg1, "designer", 8)
		sg1.Close()

		// Restart with a 16-dim model: the persisted declaration (dim 8)
		// wins on re-declare (ErrVectorIndexExists → declared), the 16-dim
		// intake is skipped, and queries fail the dim check.
		sg2 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger(),
			Embed: (&fakeSocialEmbedder{dim: 16}).embed})
		t.Cleanup(sg2.Close)
		// The rename-free restart does not re-backfill (epoch preserved), so
		// the drift shows up directly at query time: dim mismatch → not ready.
		time.Sleep(100 * time.Millisecond)
		_, _, _, err := sg2.SimilarAgents(context.Background(), "design", 0)
		assert.ErrorIs(t, err, ErrVectorIndexNotReady)
	})
}

func TestVector_DeclarationSurvivesRestart(t *testing.T) {
	corp := "vec-restart"
	t.Setenv("CORPIT_HOME", t.TempDir())

	sg1 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger(),
		Embed: (&fakeSocialEmbedder{dim: 8}).embed})
	sg1.EnsureAgentNode("designer", "Dee", "visual design")
	waitVecInPublished(t, sg1, "designer", 8)
	sg1.Close()

	// Restart with the SAME model: CreateVectorIndex answers
	// ErrVectorIndexExists, which must count as declared (plan-audit M2) —
	// the query path then works without re-backfilling anything.
	sg2 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger(),
		Embed: (&fakeSocialEmbedder{dim: 8}).embed})
	t.Cleanup(sg2.Close)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		results, _, _, err := sg2.SimilarAgents(context.Background(), "design", 0)
		if err == nil && len(results) > 0 && results[0].ID == "designer" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("vector search never served after restart — ErrVectorIndexExists handling broken")
}
