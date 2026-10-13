package engine

// DSN_41 internal tests: dual-representation invariants, publisher
// semantics, legacy migration, snapshot round-trip and concurrency. These
// reach into sg.idx / sg.live directly because the properties they pin
// (the two representations never diverging, published monotonicity, the
// dirty version guard) are internal by construction.

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/projanvil/vectra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newInternalSocialGraph(t *testing.T, deps SocialGraphDeps) *SocialGraph {
	t.Helper()
	if deps.Logger == nil {
		deps.Logger = discardLogger()
	}
	sg := NewSocialGraph(deps)
	t.Cleanup(sg.Close)
	return sg
}

func snapshotPathOf(t *testing.T, corp string) string {
	t.Helper()
	return filepath.Join(config.CorpDir(corp), "social_graph.snapshot")
}

// seedLegacyRow inserts directly into the frozen social_edges table: the
// repo is read-only since DSN_41, so tests seed migration sources via SQL.
func seedLegacyRow(t *testing.T, db *sql.DB, from, to, edgeType string, weight float64) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.Exec(`INSERT INTO social_edges (id, from_id, to_id, edge_type, weight, event_count, last_update, created_at)
		VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
		fmt.Sprintf("%s|%s|%s", from, to, edgeType), from, to, edgeType, weight, now, now)
	require.NoError(t, err)
}

func TestSocialGraph_DualRepresentationInvariant(t *testing.T) {
	sg := newInternalSocialGraph(t, SocialGraphDeps{})
	ctx := context.Background()

	rng := rand.New(rand.NewSource(41))
	agents := []string{"a1", "a2", "a3", "human", "u9"}
	types := []string{"INVITED", "MENTIONED", "REPLIED_TO", "CO_DISCUSSED", "IGNORED", "WEIRD"}
	for range 300 {
		from := agents[rng.Intn(len(agents))]
		to := agents[rng.Intn(len(agents))]
		typ := types[rng.Intn(len(types))]
		require.NoError(t, sg.RecordInteraction(ctx, from, to, typ))
		if rng.Intn(50) == 0 {
			_, err := sg.DecayAll(ctx)
			require.NoError(t, err)
		}
	}

	// Force a synchronous publish, then reconcile: every idx edge must
	// exist in the sealed snapshot with the same weight/count, and vice
	// versa (the meta node carries no edges, so sets must match exactly).
	sg.pub.publishOnce()
	pub := sg.published.Load()
	require.NotNil(t, pub)

	snapshot := map[edgeKey]edgeData{}
	for id := 0; id < pub.EdgeCount(); id++ {
		e, ok := pub.EdgeByID(vectra.EdgeID(id))
		require.True(t, ok)
		from, fromOK := pub.NodeByID(e.Src)
		to, toOK := pub.NodeByID(e.Dst)
		require.True(t, fromOK && toOK)
		key := edgeKey{from.Key, to.Key, e.Label}
		snapshot[key] = edgeData{
			weight: propFloat(e.Props, "weight"), eventCount: propInt(e.Props, "event_count"),
			lastUpdate: propTime(e.Props, "last_update"), createdAt: propTime(e.Props, "created_at"),
		}
	}

	sg.mu.Lock()
	defer sg.mu.Unlock()
	require.Equal(t, len(sg.idx), len(snapshot), "edge count divergence between idx and snapshot")
	for key, want := range sg.idx {
		got, ok := snapshot[key]
		require.True(t, ok, "edge %+v missing from snapshot", key)
		assert.InDelta(t, want.weight, got.weight, 1e-9, "weight drift for %+v", key)
		assert.Equal(t, want.eventCount, got.eventCount, "event count drift for %+v", key)
	}
}

func TestEnsureAgentNode_IdempotentUpgrade(t *testing.T) {
	sg := newInternalSocialGraph(t, SocialGraphDeps{})
	ctx := context.Background()

	// An interaction first creates the endpoint as external.
	require.NoError(t, sg.RecordInteraction(ctx, "human", "x1", "MENTIONED"))

	sg.EnsureAgentNode("x1", "Xena", "engineer")
	sg.EnsureAgentNode("x1", "Xena II", "staff engineer") // idempotent re-upgrade

	sg.mu.Lock()
	info, ok := sg.nodeMeta["x1"]
	sg.mu.Unlock()
	require.True(t, ok)
	assert.Equal(t, nodeLabelAgent, info.label)
	assert.Equal(t, "Xena II", info.name)
	assert.Equal(t, "staff engineer", info.role)

	n, ok := sg.live.NodeByKey("x1")
	require.True(t, ok)
	assert.Equal(t, nodeLabelAgent, n.Label)
	assert.Equal(t, "Xena II", n.Props["name"])

	// The pre-existing edge is untouched by the upgrade.
	sg.mu.Lock()
	d := sg.idx[edgeKey{"human", "x1", "MENTIONED"}]
	sg.mu.Unlock()
	require.NotNil(t, d)
	assert.InDelta(t, 0.60, d.weight, 1e-9)
}

func TestGraphPublisher_PublishedReadyAtConstruction(t *testing.T) {
	sg := newInternalSocialGraph(t, SocialGraphDeps{})
	pub := sg.published.Load()
	require.NotNil(t, pub, "constructor must publish synchronously")
	assert.True(t, pub.Sealed())
}

func TestGraphPublisher_CloseIdempotentAndPostCloseNoop(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sg := NewSocialGraph(SocialGraphDeps{CorpName: "pub-close-corp", Logger: discardLogger()})

	sg.Close()
	sg.Close() // idempotent

	// Post-close Wake/FlushNow must be no-ops, not panics.
	sg.pub.Wake()
	sg.pub.FlushNow()
	assert.True(t, sg.pub.closed.Load())
}

func TestGraphPublisher_ConcurrentFlushSerialized(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sg := newInternalSocialGraph(t, SocialGraphDeps{CorpName: "pub-flush-corp"})
	ctx := context.Background()

	for i := range 10 {
		require.NoError(t, sg.RecordInteraction(ctx, fmt.Sprintf("s%d", i), "r", "MENTIONED"))
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				sg.pub.FlushNow()
			}
		}()
	}
	wg.Wait()

	data, err := os.ReadFile(snapshotPathOf(t, "pub-flush-corp"))
	require.NoError(t, err)
	assert.Greater(t, len(data), 0, "snapshot file must exist after flush")
}

func TestGraphPublisher_DirtyLifecycle(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sg := newInternalSocialGraph(t, SocialGraphDeps{CorpName: "pub-guard-corp"})
	ctx := context.Background()

	require.NoError(t, sg.RecordInteraction(ctx, "a", "b", "MENTIONED"))
	assert.True(t, sg.pub.isDirty(), "mutation must mark the graph dirty")

	sg.pub.FlushNow()
	assert.False(t, sg.pub.isDirty(), "flush with no interleaved writes must clear dirty")

	// A concurrent write racing a flush may keep dirty set (version guard);
	// a follow-up flush must then deterministically clear it.
	require.NoError(t, sg.RecordInteraction(ctx, "a", "c", "MENTIONED"))
	var raceWG sync.WaitGroup
	raceWG.Add(1)
	go func() {
		defer raceWG.Done()
		for range 50 {
			require.NoError(t, sg.RecordInteraction(ctx, "a", "d", "MENTIONED"))
		}
	}()
	sg.pub.FlushNow()
	raceWG.Wait()
	sg.pub.FlushNow()
	assert.False(t, sg.pub.isDirty(), "final flush with quiesced writers must clear dirty")
}

func TestSocialGraph_MigrationFromLegacy(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, storage.Migrate(db.DB))
	repo := repository.NewSocialEdgeRepo(db.DB)

	// Seed the legacy table: an agent pair plus a human-inviter edge —
	// human endpoints must survive migration with scoring semantics.
	seedLegacyRow(t, db.DB, "human", "a1", "INVITED", 0.8)
	seedLegacyRow(t, db.DB, "a1", "a2", "CO_DISCUSSED", 0.3)
	seedLegacyRow(t, db.DB, "a2", "a1", "REPLIED_TO", 0.4)

	sg := newInternalSocialGraph(t, SocialGraphDeps{
		LegacyRepo: repo,
		AgentInfo: func(id string) (string, string, bool) {
			switch id {
			case "a1":
				return "Alice", "engineer", true
			case "a2":
				return "Bob", "designer", true
			}
			return "", "", false
		},
	})

	sg.mu.Lock()
	defer sg.mu.Unlock()
	require.Len(t, sg.idx, 3, "all legacy edges must migrate, including human endpoints")
	assert.Equal(t, nodeLabelExternal, sg.nodeMeta["human"].label)
	assert.Equal(t, nodeLabelAgent, sg.nodeMeta["a1"].label)
	d := sg.idx[edgeKey{"human", "a1", "INVITED"}]
	require.NotNil(t, d)
	assert.InDelta(t, 0.8, d.weight, 1e-9)
}

func TestSocialGraph_MigrationIdempotentAcrossRestarts(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())

	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, storage.Migrate(db.DB))
	repo := repository.NewSocialEdgeRepo(db.DB)
	seedLegacyRow(t, db.DB, "a", "b", "MENTIONED", 0.6)

	sg1 := NewSocialGraph(SocialGraphDeps{CorpName: "mig-corp", LegacyRepo: repo, Logger: discardLogger()})
	sg1.Close() // flush on close

	// Second construction finds the snapshot and must not re-read the
	// legacy table — prove it by mutating the table after the flush.
	seedLegacyRow(t, db.DB, "a", "c", "MENTIONED", 0.9)

	sg2 := NewSocialGraph(SocialGraphDeps{CorpName: "mig-corp", LegacyRepo: repo, Logger: discardLogger()})
	t.Cleanup(sg2.Close)
	sg2.mu.Lock()
	defer sg2.mu.Unlock()
	require.Len(t, sg2.idx, 1, "snapshot must win over the legacy table on restart")
}

func TestSocialGraph_SnapshotRoundTrip(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	ctx := context.Background()

	sg1 := NewSocialGraph(SocialGraphDeps{CorpName: "rt-corp", Logger: discardLogger()})
	require.NoError(t, sg1.RecordInteraction(ctx, "a", "b", "MENTIONED"))
	require.NoError(t, sg1.RecordInteraction(ctx, "a", "b", "REPLIED_TO"))
	require.NoError(t, sg1.RecordInteraction(ctx, "b", "a", "CO_DISCUSSED"))
	_, err := sg1.DecayAll(ctx) // sets lastDecay meta
	require.NoError(t, err)
	sg1.Close() // final flush

	sg2 := NewSocialGraph(SocialGraphDeps{CorpName: "rt-corp", Logger: discardLogger()})
	t.Cleanup(sg2.Close)

	sg2.mu.Lock()
	require.Len(t, sg2.idx, 3)
	d := sg2.idx[edgeKey{"a", "b", "MENTIONED"}]
	require.NotNil(t, d)
	assert.InDelta(t, 0.6*math.Exp(-0.02), d.weight, 1e-9)
	lastDecay := sg2.lastDecay
	sg2.mu.Unlock()
	assert.False(t, lastDecay.IsZero(), "lastDecay must round-trip through the snapshot")

	// Post-restore mutation keeps both representations in step (audit
	// MINOR-4: a restore that dropped an edge would be masked by the next
	// UpsertEdge — so mutate and re-reconcile).
	require.NoError(t, sg2.RecordInteraction(ctx, "a", "b", "MENTIONED"))
	sg2.pub.publishOnce()
	pub := sg2.published.Load()
	found := false
	for id := 0; id < pub.EdgeCount(); id++ {
		e, ok := pub.EdgeByID(vectra.EdgeID(id))
		require.True(t, ok)
		if e.Label != "MENTIONED" {
			continue
		}
		if propFloat(e.Props, "weight") > 0.6 {
			found = true
			sg2.mu.Lock()
			want := sg2.idx[edgeKey{"a", "b", "MENTIONED"}].weight
			sg2.mu.Unlock()
			assert.InDelta(t, want, propFloat(e.Props, "weight"), 1e-9)
		}
	}
	assert.True(t, found, "post-restore accumulation must appear in the snapshot")
}

func TestSocialGraph_CorruptSnapshotFallsBackToLegacy(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	corpDir := config.CorpDir("corrupt-corp")
	require.NoError(t, os.MkdirAll(corpDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(corpDir, "social_graph.snapshot"), []byte("not a vectra snapshot"), 0o644))

	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, storage.Migrate(db.DB))
	repo := repository.NewSocialEdgeRepo(db.DB)
	seedLegacyRow(t, db.DB, "a", "b", "MENTIONED", 0.6)

	sg := newInternalSocialGraph(t, SocialGraphDeps{CorpName: "corrupt-corp", LegacyRepo: repo})
	sg.mu.Lock()
	defer sg.mu.Unlock()
	require.Len(t, sg.idx, 1, "corrupt snapshot must fall back to the legacy table")

	entries, err := os.ReadDir(corpDir)
	require.NoError(t, err)
	renamed := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "social_graph.snapshot.corrupt-") {
			renamed = true
		}
	}
	assert.True(t, renamed, "corrupt snapshot must be renamed aside")
}

func TestSocialGraph_ConcurrentWritersReadersPublisher(t *testing.T) {
	t.Setenv("CORPIT_HOME", t.TempDir())
	sg := newInternalSocialGraph(t, SocialGraphDeps{CorpName: "race-corp"})
	ctx := context.Background()

	// A closed channel, not time.After: the latter delivers exactly one
	// value, so only one goroutine would ever observe the stop signal.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	time.AfterFunc(2*time.Second, func() { close(stop) })

	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			i := 0
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = sg.RecordInteraction(ctx, fmt.Sprintf("w%d", w), fmt.Sprintf("r%d", i%5), "MENTIONED")
				i++
			}
		}()
	}
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, _ = sg.GetRelationScore(ctx, "w0", "r0")
				_ = sg.SnapshotEdges(SnapshotFilter{})
			}
		}()
	}
	wg.Wait()
}

func TestSocialGraph_NoPersistenceWithoutCorpName(t *testing.T) {
	// CORPIT_HOME points at a real dir, but without CorpName the publisher
	// must not touch the disk at all.
	home := t.TempDir()
	t.Setenv("CORPIT_HOME", home)
	sg := newInternalSocialGraph(t, SocialGraphDeps{})
	require.NoError(t, sg.RecordInteraction(context.Background(), "a", "b", "MENTIONED"))
	sg.pub.FlushNow()

	entries, err := os.ReadDir(home)
	require.NoError(t, err)
	assert.Empty(t, entries, "no files may be written without CorpName")
}
