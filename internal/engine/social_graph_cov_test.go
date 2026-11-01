package engine

// DSN_41 coverage closers: snapshot filter branches, codec coercion
// branches, duration fallbacks, publisher failure paths and the
// MetaLastDecay read used by the engine decay gate.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func TestSocialGraph_MetaLastDecayAfterDecayAll(t *testing.T) {
	sg := newInternalSocialGraph(t, SocialGraphDeps{})

	assert.True(t, sg.MetaLastDecay().IsZero(), "fresh graph has never decayed")
	_, err := sg.DecayAll(context.Background())
	require.NoError(t, err)
	after := sg.MetaLastDecay()
	assert.False(t, after.IsZero())
	assert.WithinDuration(t, time.Now().UTC(), after, time.Minute)
}

func TestSocialGraph_SnapshotOrderingTieBreak(t *testing.T) {
	// Two edges sharing one last_update timestamp: the tie breaks on id
	// descending, mirroring the legacy ORDER BY last_update DESC, id DESC.
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, storage.Migrate(db.DB))
	same := time.Now().UTC().Format(time.RFC3339)
	for _, row := range [][3]string{{"aaa", "z", "MENTIONED"}, {"zzz", "z", "REPLIED_TO"}} {
		_, err := db.DB.Exec(`INSERT INTO social_edges (id, from_id, to_id, edge_type, weight, event_count, last_update, created_at)
			VALUES (?, ?, ?, 'T', 1, 1, ?, ?)`, row[0], row[0], row[1], same, same)
		require.NoError(t, err)
	}

	sg := newInternalSocialGraph(t, SocialGraphDeps{LegacyRepo: repository.NewSocialEdgeRepo(db.DB)})
	sg.pub.publishOnce()
	edges := sg.SnapshotEdges(SnapshotFilter{})
	require.Len(t, edges, 2)
	// Identical last_update: composite id breaks the tie, descending.
	assert.Equal(t, "zzz", edges[0].FromID)
	assert.Equal(t, "aaa", edges[1].FromID)
}

func TestSocialGraph_SnapshotEdgesFilters(t *testing.T) {
	sg := newInternalSocialGraph(t, SocialGraphDeps{})
	ctx := context.Background()

	past := time.Now().UTC().Add(-time.Hour)
	// Direct idx seeding via the migration funnel would need a repo; use
	// interactions plus a decay-free window, then force one publish.
	require.NoError(t, sg.RecordInteraction(ctx, "a", "b", "MENTIONED"))
	for range 5 {
		require.NoError(t, sg.RecordInteraction(ctx, "a", "b", "IGNORED")) // weight → -0.5
	}
	require.NoError(t, sg.RecordInteraction(ctx, "a", "c", "REPLIED_TO"))
	sg.pub.publishOnce()

	all := sg.SnapshotEdges(SnapshotFilter{})
	require.Len(t, all, 3)

	byType := sg.SnapshotEdges(SnapshotFilter{Types: []string{"MENTIONED", ""}})
	require.Len(t, byType, 1)
	assert.Equal(t, "MENTIONED", byType[0].EdgeType)

	// ABS(weight) >= 0.45 keeps MENTIONED (0.6) and the negative IGNORED
	// edge (|−0.5|) — proving the filter is absolute, not signed.
	byAbs := sg.SnapshotEdges(SnapshotFilter{MinWeight: 0.45})
	require.Len(t, byAbs, 2)
	negatives := 0
	for _, e := range byAbs {
		if e.Weight < 0 {
			negatives++
		}
	}
	assert.Equal(t, 1, negatives, "the IGNORED edge must survive an abs filter")

	sincePast := sg.SnapshotEdges(SnapshotFilter{Since: &past})
	require.Len(t, sincePast, 3)
	future := time.Now().UTC().Add(time.Minute)
	assert.Empty(t, sg.SnapshotEdges(SnapshotFilter{Since: &future}))

	// Unknown endpoints return nothing, not an error.
	out, in := sg.SnapshotAgentEdges("ghost")
	assert.Empty(t, out)
	assert.Empty(t, in)
}

func TestSocialGraph_PropCodecCoercions(t *testing.T) {
	props := map[string]any{
		"w1": 2.5, "w2": 3, "w3": int64(7), "w4": "nope", "w5": nil,
		"c1": 2.0, "c2": 3, "c3": int64(4), "c4": "x",
	}
	assert.InDelta(t, 2.5, propFloat(props, "w1"), 1e-9)
	assert.InDelta(t, 3.0, propFloat(props, "w2"), 1e-9)
	assert.InDelta(t, 7.0, propFloat(props, "w3"), 1e-9)
	assert.InDelta(t, 0.0, propFloat(props, "w4"), 1e-9)
	assert.InDelta(t, 0.0, propFloat(props, "missing"), 1e-9)

	assert.Equal(t, 2, propInt(props, "c1"))
	assert.Equal(t, 3, propInt(props, "c2"))
	assert.Equal(t, 4, propInt(props, "c3"))
	assert.Equal(t, 0, propInt(props, "c4"))
	assert.Equal(t, 0, propInt(props, "missing"))

	assert.Equal(t, "", propString(props, "missing"))
}

func TestSocialGraph_ParseSocialDurationFallbacks(t *testing.T) {
	logger := discardLogger()
	assert.Equal(t, time.Second, parseSocialDuration("1s", time.Second, logger))
	assert.Equal(t, time.Second, parseSocialDuration("", time.Second, logger))
	assert.Equal(t, time.Second, parseSocialDuration("bogus", time.Second, logger))
	assert.Equal(t, time.Second, parseSocialDuration("-5s", time.Second, logger))
}

func TestSocialGraph_PublishOnceNilLiveNoop(t *testing.T) {
	sg := newInternalSocialGraph(t, SocialGraphDeps{})
	sg.mu.Lock()
	sg.live = nil
	sg.mu.Unlock()
	assert.NotPanics(t, func() { sg.pub.publishOnce() })
}

func TestSocialGraph_FlushFailsOnUnwritableDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CORPIT_HOME", home)
	corpDir := config.CorpDir("ro-corp")
	require.NoError(t, os.MkdirAll(corpDir, 0o755))
	require.NoError(t, os.Chmod(corpDir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(corpDir, 0o755) })

	// DSN_49 C3: the read-only dir fails the WAL Open (non-NotExists), the
	// recovery rebuild also fails, and the session degrades to in-memory —
	// logged, never fatal (covered end-to-end by TestWAL_ReadOnlyDir
	// DegradesToMemory). Here: construction must not panic and nothing may
	// be written into the read-only dir.
	sg := newInternalSocialGraph(t, SocialGraphDeps{CorpName: "ro-corp"})
	require.NoError(t, sg.RecordInteraction(context.Background(), "a", "b", "MENTIONED"))
	_, err := os.Stat(filepath.Join(corpDir, "social_graph.snapshot"))
	assert.Error(t, err, "no snapshot can be written into the read-only dir")
}

func TestSocialGraph_RenameCorruptFailsStillFallsBack(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CORPIT_HOME", home)
	corpDir := config.CorpDir("ro2-corp")
	require.NoError(t, os.MkdirAll(corpDir, 0o755))
	snap := filepath.Join(corpDir, "social_graph.snapshot")
	require.NoError(t, os.WriteFile(snap, []byte("garbage"), 0o644))
	// Parent becomes read-only AFTER writing the corrupt file: load fails
	// AND the rename-aside fails — construction must still complete.
	require.NoError(t, os.Chmod(corpDir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(corpDir, 0o755) })

	sg := NewSocialGraph(SocialGraphDeps{CorpName: "ro2-corp", Logger: discardLogger()})
	t.Cleanup(sg.Close)
	require.NotNil(t, sg.published.Load(), "engine still starts with a published snapshot")
}
