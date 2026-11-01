package engine

// DSN_49 C3: WAL-library persistence tests — legacy adoption (v3 fixture and
// live v8 bytes), the adoption-checkpoint invariant (plan-audit B1: a
// restart right after adoption must not lose the adopted base), replay
// without Close, corrupt-library self-healing, and read-only degradation.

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
	"github.com/projanvil/vectra"
)

const legacyFixture = "legacy_v3.snapshot"

func walCorpHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CORPIT_HOME", home)
	return home
}

func walSnapshotPath(t *testing.T, corp string) string {
	t.Helper()
	return filepath.Join(config.CorpDir(corp), "social_graph.snapshot")
}

func writeEdges(t *testing.T, sg *SocialGraph, n int) {
	t.Helper()
	ctx := context.Background()
	for i := range n {
		require.NoError(t, sg.RecordInteraction(ctx, "alice", "bob", "CO_DISCUSSED"))
		_ = i
	}
}

func TestWAL_AdoptsLegacyV3Snapshot(t *testing.T) {
	walCorpHome(t)
	corp := "wal-adopt-v3"
	require.NoError(t, os.MkdirAll(filepath.Dir(walSnapshotPath(t, corp)), 0o755))
	fixture, err := os.ReadFile(filepath.Join("testdata", legacyFixture))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(walSnapshotPath(t, corp), fixture, 0o600))

	sg := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	t.Cleanup(sg.Close)

	// The adopted v3 bytes: alice/bob agents, human external, 2 edges.
	sg.mu.Lock()
	nodes, edges := sg.live.NodeCount(), sg.live.EdgeCount()
	sg.mu.Unlock()
	assert.Equal(t, 3, nodes, "alice+bob agents and the human external node")
	assert.Equal(t, 2, edges, "CO_DISCUSSED + INVITED edges survive adoption")

	// Rollback artifact written before adoption; WAL directory materialized.
	assert.FileExists(t, walSnapshotPath(t, corp)+".bak")
	assert.DirExists(t, walSnapshotPath(t, corp)+".wal")
}

// seedBareV8File writes a pre-DSN_49 single-file snapshot holding the
// alice/bob agent pair: v0.14.4 ExportSnapshot bytes and nothing else (no
// .wal, no watermark) — exactly what a Corpit binary between 1abb4d2 and
// DSN_49 leaves behind.
func seedBareV8File(t *testing.T, corp string) {
	t.Helper()
	dir := filepath.Dir(walSnapshotPath(t, corp))
	require.NoError(t, os.MkdirAll(dir, 0o755))
	g := vectra.New()
	for _, id := range []string{"alice", "bob"} {
		_, err := g.AddNode(id, "agent", map[string]any{"name": id, "role": "engineer"})
		require.NoError(t, err)
	}
	data, err := g.ExportSnapshot()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(walSnapshotPath(t, corp), data, 0o600))
}

func TestWAL_AdoptsV8SnapshotAndSurvivesRestart(t *testing.T) {
	walCorpHome(t)
	corp := "wal-adopt-v8"

	// The bare v8 single file is what adoption must handle (1abb4d2 already
	// wrote v8 bytes; plan-audit B1). No .wal directory may predate session 2.
	seedBareV8File(t, corp)
	require.NoDirExists(t, walSnapshotPath(t, corp)+".wal", "pre-adoption state is a bare file")

	// Session 2: adoption + post-adoption writes.
	sg2 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	sg2.EnsureAgentNode("carol", "Carol", "pm")
	writeEdges(t, sg2, 2)
	sg2.Close()

	// Session 3: the B1 trap — without the adoption checkpoint, this Open
	// would replay an empty WAL and drop everything.
	sg3 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	t.Cleanup(sg3.Close)
	sg3.mu.Lock()
	nodes, edges := sg3.live.NodeCount(), sg3.live.EdgeCount()
	sg3.mu.Unlock()
	assert.Equal(t, 3, nodes, "a/b from the adopted base + carol from session 2")
	assert.Equal(t, 1, edges, "the upserted CO_DISCUSSED edge survives")
}

func TestWAL_ReplayWithoutClose(t *testing.T) {
	// Direct-drive the library (no NewSocialGraph): a session killed before
	// Close must recover via WAL replay. Single-session assumption per the
	// plan (M5): the writer instance is abandoned, never Closed.
	dir := t.TempDir()
	db := filepath.Join(dir, "direct.snapshot")

	g1, err := vectra.Open(db, vectra.Options{WALMode: vectra.ModeAlways})
	require.NoError(t, err)
	for i := range 5 {
		key := "n" + string(rune('a'+i))
		_ = key
		require.NoError(t, g1.Batch(func(b *vectra.Graph) {
			_, err := b.AddNode(key, "agent", map[string]any{"name": key})
			require.NoError(t, err)
		}))
	}
	// No Close — the WAL frames are the truth.

	g2, err := vectra.Open(db, vectra.Options{WALMode: vectra.ModeAlways})
	require.NoError(t, err)
	t.Cleanup(func() { _ = g2.Close() })
	assert.Equal(t, 5, g2.NodeCount(), "all five writes replay from the WAL tail")
}

func TestWAL_ReopenAfterCloseCheckpoint(t *testing.T) {
	corp := "wal-reopen"
	walCorpHome(t)

	sg1 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	sg1.EnsureAgentNode("alice", "Alice", "engineer")
	sg1.EnsureAgentNode("bob", "Bob", "designer")
	writeEdges(t, sg1, 2)
	sg1.Close()

	sg2 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	t.Cleanup(sg2.Close)
	sg2.mu.Lock()
	nodes, edges := sg2.live.NodeCount(), sg2.live.EdgeCount()
	sg2.mu.Unlock()
	assert.Equal(t, 2, nodes)
	assert.Equal(t, 1, edges)
}

func TestWAL_SecondUpgradeSkipsBackup(t *testing.T) {
	walCorpHome(t)
	corp := "wal-second"

	// First upgrade: the bare legacy file gets adopted and backed up.
	seedBareV8File(t, corp)
	sg1 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	sg1.Close()
	bak := walSnapshotPath(t, corp) + ".bak"
	require.FileExists(t, bak, "first session wrote the rollback artifact")
	before, err := os.ReadFile(bak)
	require.NoError(t, err)

	// Second session: the library already exists — no re-adoption, no .bak
	// rewrite (the rollback artifact stays pinned to the original bytes).
	sg2 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	sg2.EnsureAgentNode("bob", "Bob", "designer")
	sg2.Close()

	after, err := os.ReadFile(bak)
	require.NoError(t, err)
	assert.Equal(t, before, after, "the .bak must not be refreshed once the library exists")
}

func TestWAL_CorruptWatermarkSelfHeals(t *testing.T) {
	corp := "wal-corrupt-wm"
	walCorpHome(t)

	sg1 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	sg1.EnsureAgentNode("alice", "Alice", "engineer")
	sg1.Close()

	// Corrupt every checkpoint watermark the manifest could name.
	watermarks, err := filepath.Glob(filepath.Join(filepath.Dir(walSnapshotPath(t, corp)), "social_graph-*"))
	require.NoError(t, err)
	require.NotEmpty(t, watermarks, "adoption checkpoint must have produced a watermark snapshot")
	for _, wm := range watermarks {
		require.NoError(t, os.WriteFile(wm, []byte("garbage"), 0o600))
	}

	// Reopen with a legacy table behind it: quarantine + fresh library +
	// legacy re-migration, all in one construction.
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, storage.Migrate(db.DB))
	repo := repository.NewSocialEdgeRepo(db.DB)
	seedLegacyRow(t, db.DB, "alice", "bob", "MENTIONED", 0.6)

	sg2 := NewSocialGraph(SocialGraphDeps{
		CorpName:   corp,
		Logger:     discardLogger(),
		LegacyRepo: repo,
	})
	t.Cleanup(sg2.Close)

	sg2.mu.Lock()
	edges := len(sg2.idx)
	sg2.mu.Unlock()
	assert.Equal(t, 1, edges, "legacy table re-migrates into the rebuilt library")

	quarantined, _ := filepath.Glob(walSnapshotPath(t, corp) + "*corrupt-*")
	assert.NotEmpty(t, quarantined, "the corrupt artifacts are quarantined, not silently overwritten")
}

func TestWAL_CorruptManifestSelfHeals(t *testing.T) {
	corp := "wal-corrupt-manifest"
	walCorpHome(t)

	sg1 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	sg1.EnsureAgentNode("alice", "Alice", "engineer")
	sg1.Close()

	manifest := filepath.Join(walSnapshotPath(t, corp)+".wal", "manifest.json")
	require.FileExists(t, manifest, "adoption checkpoint must have written a manifest")
	require.NoError(t, os.WriteFile(manifest, []byte("{not json"), 0o600))

	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, storage.Migrate(db.DB))
	repo := repository.NewSocialEdgeRepo(db.DB)
	seedLegacyRow(t, db.DB, "alice", "bob", "MENTIONED", 0.6)

	sg2 := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger(), LegacyRepo: repo})
	t.Cleanup(sg2.Close)
	sg2.mu.Lock()
	edges := len(sg2.idx)
	sg2.mu.Unlock()
	assert.Equal(t, 1, edges, "corrupt manifest → quarantine → fresh library → legacy re-migration")
}

func TestClose_IdempotentAndErrClosedAfter(t *testing.T) {
	corp := "wal-close"
	walCorpHome(t)
	ctx := context.Background()

	sg := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	require.NoError(t, sg.RecordInteraction(ctx, "a", "b", "MENTIONED"))
	sg.Close()
	sg.Close() // idempotent

	// Behavior change pinned (DSN_49 spec §7): the flush era silently
	// dropped writes after Close; the WAL library rejects them.
	err := sg.RecordInteraction(ctx, "a", "b", "MENTIONED")
	require.Error(t, err)
	assert.ErrorIs(t, err, vectra.ErrClosed)
}

func TestClose_ConcurrentWithWritesNoRace(t *testing.T) {
	corp := "wal-close-race"
	walCorpHome(t)
	ctx := context.Background()

	sg := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	sg.EnsureAgentNode("alice", "Alice", "engineer")

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			_ = sg.RecordInteraction(ctx, "alice", "bob", "CO_DISCUSSED")
		}
	}()
	// Close while writes are still in flight (the race the mu-locking
	// discipline in Close exists for; -race is the oracle).
	time.Sleep(5 * time.Millisecond)
	sg.Close()
	<-done
}

func TestWAL_ReadOnlyDirDegradesToMemory(t *testing.T) {
	home := walCorpHome(t)
	corp := "wal-ro"
	corpDir := filepath.Join(home, "corps", corp)
	require.NoError(t, os.MkdirAll(corpDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(corpDir, "social_graph.snapshot"), []byte("not a vectra library"), 0o600))
	require.NoError(t, os.Chmod(corpDir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(corpDir, 0o700) })

	// Must not panic; must degrade to a usable in-memory session.
	sg := NewSocialGraph(SocialGraphDeps{CorpName: corp, Logger: discardLogger()})
	t.Cleanup(sg.Close)
	sg.EnsureAgentNode("alice", "Alice", "engineer")
	require.NoError(t, sg.RecordInteraction(context.Background(), "alice", "bob", "CO_DISCUSSED"))

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sg.mu.Lock()
		pub := sg.published.Load()
		ec := -1
		if pub != nil {
			ec = pub.EdgeCount()
		}
		sg.mu.Unlock()
		if ec == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("in-memory degraded session never published")
}
