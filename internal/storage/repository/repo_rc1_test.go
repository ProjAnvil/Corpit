package repository_test

// Batch 1 of coverage tests (rc prefix): social_edge_repo, sandbox_repo,
// encryption_key_repo and topic_snapshot_repo had no dedicated tests before.

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rcClosedDB opens an in-memory DB and closes it immediately, producing a
// *sql.DB on which every statement fails with "database is closed". This is
// how the error branches of the repos are exercised without special locking.
func rcClosedDB(t *testing.T) *storage.DB {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	require.NoError(t, db.Close())
	t.Cleanup(func() { _ = db.Close() }) // idempotent, silences nothing but keeps symmetry
	return db
}

// rcSetupGlobalDB is setupTestDB for the global-schema repos: encryption_keys
// only exists in the global migration set, not in the single-DB Migrate().
func rcSetupGlobalDB(t *testing.T) *storage.DB {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.MigrateGlobal(db.DB))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// rcClosedGlobalDB is rcClosedDB with the global migration set applied.
func rcClosedGlobalDB(t *testing.T) *storage.DB {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.MigrateGlobal(db.DB))
	require.NoError(t, db.Close())
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestRCSocialEdgeRepo_UpsertAndQuery(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)
	ctx := context.Background()

	// Insert without ID — repo must assign one.
	e := &repository.SocialEdge{FromID: "a1", ToID: "a2", EdgeType: "REPLIED_TO", Weight: 0.6}
	require.NoError(t, repo.Upsert(ctx, e))
	assert.NotEmpty(t, e.ID, "Upsert must assign an ID when empty")

	got, err := repo.GetEdge(ctx, "a1", "a2", "REPLIED_TO")
	require.NoError(t, err)
	assert.Equal(t, "a1", got.FromID)
	assert.Equal(t, "a2", got.ToID)
	assert.InDelta(t, 0.6, got.Weight, 1e-9)
	assert.Equal(t, 1, got.EventCount)
	assert.False(t, got.LastUpdate.IsZero(), "LastUpdate must be parsed from RFC3339")
	assert.False(t, got.CreatedAt.IsZero())

	// Re-upsert the same (from,to,type): weight accumulates, event_count bumps.
	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "a1", ToID: "a2", EdgeType: "REPLIED_TO", Weight: 0.6}))
	got, err = repo.GetEdge(ctx, "a1", "a2", "REPLIED_TO")
	require.NoError(t, err)
	assert.InDelta(t, 1.2, got.Weight, 1e-9)
	assert.Equal(t, 2, got.EventCount)

	// GetEdge for a missing edge must error (wrapped sql.ErrNoRows).
	_, err = repo.GetEdge(ctx, "nope", "a2", "REPLIED_TO")
	require.Error(t, err)

	// A different edge type is a distinct row.
	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "a1", ToID: "a2", EdgeType: "MENTIONED", Weight: 0.2}))
	got2, err := repo.GetEdge(ctx, "a1", "a2", "MENTIONED")
	require.NoError(t, err)
	assert.Equal(t, 1, got2.EventCount)

	// Uncapped path with an explicit negative/zero cap arg also hits the else
	// branch of UpsertWithCap directly.
	require.NoError(t, repo.UpsertWithCap(ctx, &repository.SocialEdge{FromID: "b1", ToID: "b2", EdgeType: "INVITED", Weight: 9.9}, 0))
}

func TestRCSocialEdgeRepo_UpsertWithCap(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)
	ctx := context.Background()

	// maxWeight > 0: accumulation is clamped at the cap.
	require.NoError(t, repo.UpsertWithCap(ctx, &repository.SocialEdge{FromID: "c1", ToID: "c2", EdgeType: "CO_DISCUSSED", Weight: 1.0}, 1.5))
	require.NoError(t, repo.UpsertWithCap(ctx, &repository.SocialEdge{FromID: "c1", ToID: "c2", EdgeType: "CO_DISCUSSED", Weight: 1.0}, 1.5))
	got, err := repo.GetEdge(ctx, "c1", "c2", "CO_DISCUSSED")
	require.NoError(t, err)
	assert.InDelta(t, 1.5, got.Weight, 1e-9, "weight must be capped at maxWeight")
	assert.Equal(t, 2, got.EventCount)
}

func TestRCSocialEdgeRepo_ListAllWithFilter(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)
	ctx := context.Background()

	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "f1", ToID: "t1", EdgeType: "INVITED", Weight: 1.0}))
	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "f1", ToID: "t2", EdgeType: "MENTIONED", Weight: 0.4}))
	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "f2", ToID: "t1", EdgeType: "REPLIED_TO", Weight: 0.8}))

	all, err := repo.ListAll(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 3)

	// Type filter, including blank entries that must be dropped before the IN list.
	invited, err := repo.ListAllWithFilter(ctx, []string{"INVITED", "  ", ""}, 0, nil)
	require.NoError(t, err)
	require.Len(t, invited, 1)
	assert.Equal(t, "INVITED", invited[0].EdgeType)

	// minWeight filter uses ABS(weight).
	heavy, err := repo.ListAllWithFilter(ctx, nil, 0.5, nil)
	require.NoError(t, err)
	assert.Len(t, heavy, 2)

	// since filter: everything was written now, so a past timestamp keeps all rows.
	past := time.Now().UTC().Add(-time.Hour)
	recent, err := repo.ListAllWithFilter(ctx, nil, 0, &past)
	require.NoError(t, err)
	assert.Len(t, recent, 3)

	// A future timestamp filters everything out — RFC3339 truncates to
	// seconds, so jump far enough ahead.
	future := time.Now().UTC().Add(time.Minute)
	none, err := repo.ListAllWithFilter(ctx, nil, 0, &future)
	require.NoError(t, err)
	assert.Empty(t, none)
}

func TestRCSocialEdgeRepo_Stats(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)
	ctx := context.Background()

	// Empty graph: zero totals, empty (non-nil) map.
	stats, err := repo.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, stats.TotalEdges)
	assert.Equal(t, 0, stats.TotalInteractions)
	assert.NotNil(t, stats.EdgeTypeCounts)

	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "a", ToID: "b", EdgeType: "REPLY_NOW-ish", Weight: 1}))
	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "a", ToID: "c", EdgeType: "REPLY_NOW-ish", Weight: 1}))
	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "a", ToID: "b", EdgeType: "REPLY_NOW-ish", Weight: 1})) // same edge, +1 event

	stats, err = repo.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, stats.TotalEdges)
	assert.Equal(t, 3, stats.TotalInteractions)
	assert.Equal(t, map[string]int{"REPLY_NOW-ish": 2}, stats.EdgeTypeCounts)
}

func TestRCSocialEdgeRepo_ListByAgent(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)
	ctx := context.Background()

	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "src", ToID: "dst1", EdgeType: "INVITED", Weight: 1}))
	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "src", ToID: "dst2", EdgeType: "MENTIONED", Weight: 1}))
	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "other", ToID: "dst1", EdgeType: "REACTED", Weight: 1}))

	from, err := repo.ListByAgent(ctx, "src")
	require.NoError(t, err)
	assert.Len(t, from, 2)
	for _, e := range from {
		assert.Equal(t, "src", e.FromID)
	}

	to, err := repo.ListEdgesToAgent(ctx, "dst1")
	require.NoError(t, err)
	assert.Len(t, to, 2)
	for _, e := range to {
		assert.Equal(t, "dst1", e.ToID)
	}

	// Unknown agents see empty (nil) results.
	none, err := repo.ListByAgent(ctx, "ghost")
	require.NoError(t, err)
	assert.Empty(t, none)
	noneTo, err := repo.ListEdgesToAgent(ctx, "ghost")
	require.NoError(t, err)
	assert.Empty(t, noneTo)
}

func TestRCSocialEdgeRepo_SumsDecayDelete(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)
	ctx := context.Background()

	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "a", ToID: "b", EdgeType: "T1", Weight: 1.0}))
	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "a", ToID: "c", EdgeType: "T2", Weight: 2.0}))
	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "z", ToID: "y", EdgeType: "T3", Weight: 5.0}))

	sum, err := repo.SumWeightFrom(ctx, "a")
	require.NoError(t, err)
	assert.InDelta(t, 3.0, sum, 1e-9)

	// SUM over no rows is NULL → (0, nil).
	empty, err := repo.SumWeightFrom(ctx, "ghost")
	require.NoError(t, err)
	assert.Zero(t, empty)

	w, err := repo.WeightFromTo(ctx, "a", "b")
	require.NoError(t, err)
	assert.InDelta(t, 1.0, w, 1e-9)
	wNone, err := repo.WeightFromTo(ctx, "ghost", "b")
	require.NoError(t, err)
	assert.Zero(t, wNone)

	// Decay halves every weight; 3 rows affected.
	n, err := repo.DecayAll(ctx, 0.5)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n)
	got, err := repo.GetEdge(ctx, "a", "b", "T1")
	require.NoError(t, err)
	assert.InDelta(t, 0.5, got.Weight, 1e-9)

	// DeleteByAgent removes edges where the agent is either endpoint.
	require.NoError(t, repo.DeleteByAgent(ctx, "a"))
	_, err = repo.GetEdge(ctx, "a", "b", "T1")
	require.Error(t, err)
	remaining, err := repo.ListAll(ctx)
	require.NoError(t, err)
	assert.Len(t, remaining, 1) // z→y survives
}

func TestRCSocialEdgeRepo_ClosedDB(t *testing.T) {
	db := rcClosedDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)
	ctx := context.Background()

	edge := &repository.SocialEdge{FromID: "a", ToID: "b", EdgeType: "T", Weight: 1}
	require.Error(t, repo.Upsert(ctx, edge))
	require.Error(t, repo.UpsertWithCap(ctx, edge, 1))
	_, err := repo.GetEdge(ctx, "a", "b", "T")
	require.Error(t, err)
	_, err = repo.ListAll(ctx)
	require.Error(t, err)
	_, err = repo.ListAllWithFilter(ctx, []string{"T"}, 1, nil)
	require.Error(t, err)
	_, err = repo.Stats(ctx)
	require.Error(t, err)
	_, err = repo.ListByAgent(ctx, "a")
	require.Error(t, err)
	_, err = repo.ListEdgesToAgent(ctx, "b")
	require.Error(t, err)
	_, err = repo.SumWeightFrom(ctx, "a")
	require.Error(t, err)
	_, err = repo.WeightFromTo(ctx, "a", "b")
	require.Error(t, err)
	_, err = repo.DecayAll(ctx, 0.5)
	require.Error(t, err)
	require.Error(t, repo.DeleteByAgent(ctx, "a"))
}

func TestRCSandboxRepo_Zones(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSandboxPolicyRepo(db.DB)
	ctx := context.Background()

	z1 := &repository.SandboxZone{
		AgentID:     "ag1",
		ZonePath:    "/tmp/project",
		Permissions: 3,
		Recursive:   true,
		Description: "project dir",
	}
	require.NoError(t, repo.CreateZone(ctx, z1))
	assert.NotEmpty(t, z1.ID, "CreateZone must assign an ID when empty")

	z2 := &repository.SandboxZone{
		AgentID:   "ag1",
		ZonePath:  "/tmp/single",
		Recursive: false, // stored as 0
		// Description empty → NULL → COALESCE to ""
	}
	require.NoError(t, repo.CreateZone(ctx, z2))
	z3 := &repository.SandboxZone{AgentID: "ag2", ZonePath: "/tmp/other"}
	require.NoError(t, repo.CreateZone(ctx, z3))

	zones, err := repo.ListZonesByAgentID(ctx, "ag1")
	require.NoError(t, err)
	require.Len(t, zones, 2)
	paths := []string{zones[0].ZonePath, zones[1].ZonePath}
	assert.ElementsMatch(t, []string{"/tmp/project", "/tmp/single"}, paths)
	for _, z := range zones {
		if z.ZonePath == "/tmp/project" {
			assert.True(t, z.Recursive)
			assert.Equal(t, "project dir", z.Description)
			assert.Equal(t, 3, z.Permissions)
		} else {
			assert.False(t, z.Recursive)
			assert.Empty(t, z.Description)
		}
	}

	empty, err := repo.ListZonesByAgentID(ctx, "ghost")
	require.NoError(t, err)
	assert.Empty(t, empty)

	// DeleteZone removes a single zone.
	require.NoError(t, repo.DeleteZone(ctx, z1.ID))
	zones, err = repo.ListZonesByAgentID(ctx, "ag1")
	require.NoError(t, err)
	assert.Len(t, zones, 1)

	// DeleteZonesByAgentID removes the rest.
	require.NoError(t, repo.DeleteZonesByAgentID(ctx, "ag1"))
	zones, err = repo.ListZonesByAgentID(ctx, "ag1")
	require.NoError(t, err)
	assert.Empty(t, zones)
	remaining, err := repo.ListZonesByAgentID(ctx, "ag2")
	require.NoError(t, err)
	assert.Len(t, remaining, 1)

	// UNIQUE(agent_id, zone_path) violations surface as errors.
	err = repo.CreateZone(ctx, &repository.SandboxZone{AgentID: "ag2", ZonePath: "/tmp/other"})
	require.Error(t, err, "duplicate (agent_id, zone_path) must violate the unique constraint")
}

func TestRCSandboxRepo_CommandPolicy(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSandboxPolicyRepo(db.DB)
	ctx := context.Background()

	// Missing policy is (nil, nil), not an error.
	p, err := repo.GetCommandPolicy(ctx, "ag1")
	require.NoError(t, err)
	assert.Nil(t, p)

	pol := &repository.CommandPolicy{
		AgentID:         "ag1",
		AllowSafe:       true,
		AllowModerate:   false,
		AllowDangerous:  false,
		DeniedCommands:  "rm, mkfs",
		AllowedCommands: "",
		AllowOutbound:   true,
		AllowedHosts:    "example.com",
		DeniedHosts:     "",
	}
	require.NoError(t, repo.UpsertCommandPolicy(ctx, pol))
	assert.NotEmpty(t, pol.ID, "UpsertCommandPolicy must assign an ID when empty")

	got, err := repo.GetCommandPolicy(ctx, "ag1")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "ag1", got.AgentID)
	assert.True(t, got.AllowSafe)
	assert.False(t, got.AllowModerate)
	assert.False(t, got.AllowDangerous)
	assert.True(t, got.AllowOutbound)
	assert.Equal(t, "rm, mkfs", got.DeniedCommands)
	assert.Equal(t, "example.com", got.AllowedHosts)
	assert.False(t, got.CreatedAt.IsZero())

	// Upsert again on the same agent_id: the row is updated, not duplicated.
	pol2 := &repository.CommandPolicy{AgentID: "ag1", AllowSafe: false, AllowModerate: true}
	require.NoError(t, repo.UpsertCommandPolicy(ctx, pol2))
	got, err = repo.GetCommandPolicy(ctx, "ag1")
	require.NoError(t, err)
	assert.False(t, got.AllowSafe)
	assert.True(t, got.AllowModerate)
	assert.Equal(t, "", got.DeniedCommands, "replaced row resets unset CSV columns")

	require.NoError(t, repo.DeleteCommandPolicy(ctx, "ag1"))
	p, err = repo.GetCommandPolicy(ctx, "ag1")
	require.NoError(t, err)
	assert.Nil(t, p)
}

func TestRCSandboxRepo_SplitCSV(t *testing.T) {
	assert.Nil(t, repository.SplitCSV(""))
	assert.Equal(t, []string{"a", "b"}, repository.SplitCSV("a, b ,"))
	assert.Equal(t, []string{"x"}, repository.SplitCSV(" x "))
	assert.Nil(t, repository.SplitCSV(" , ,"))
}

func TestRCSandboxRepo_ClosedDB(t *testing.T) {
	db := rcClosedDB(t)
	repo := repository.NewSandboxPolicyRepo(db.DB)
	ctx := context.Background()

	require.Error(t, repo.CreateZone(ctx, &repository.SandboxZone{AgentID: "a", ZonePath: "/p"}))
	_, err := repo.ListZonesByAgentID(ctx, "a")
	require.Error(t, err)
	require.Error(t, repo.DeleteZone(ctx, "id"))
	require.Error(t, repo.DeleteZonesByAgentID(ctx, "a"))
	require.Error(t, repo.UpsertCommandPolicy(ctx, &repository.CommandPolicy{AgentID: "a"}))
	_, err = repo.GetCommandPolicy(ctx, "a")
	require.Error(t, err)
	require.Error(t, repo.DeleteCommandPolicy(ctx, "a"))
}

func TestRCEncryptionKeyRepo(t *testing.T) {
	db := rcSetupGlobalDB(t)
	repo := repository.NewEncryptionKeyRepo(db.DB)
	ctx := context.Background()

	ek := &repository.EncryptionKey{PublicKey: "pub-1", PrivateKey: "priv-1"}
	require.NoError(t, repo.Create(ctx, ek))
	assert.NotEmpty(t, ek.ID, "Create must assign an ID when empty")

	got, err := repo.Get(ctx)
	require.NoError(t, err)
	assert.Equal(t, "pub-1", got.PublicKey)
	assert.Equal(t, "priv-1", got.PrivateKey)
	assert.False(t, got.CreatedAt.IsZero())

	// Get on an empty table errors (wrapped sql.ErrNoRows).
	require.NoError(t, repo.DeleteAll(ctx))
	_, err = repo.Get(ctx)
	require.Error(t, err)

	// A second Create inserts another row; Get still returns exactly one
	// (ORDER BY created_at LIMIT 1 — second-precision makes the winner
	// ambiguous within one second, so accept either), DeleteAll wipes both.
	require.NoError(t, repo.Create(ctx, &repository.EncryptionKey{PublicKey: "pub-2", PrivateKey: "priv-2"}))
	require.NoError(t, repo.Create(ctx, &repository.EncryptionKey{PublicKey: "pub-3", PrivateKey: "priv-3"}))
	got, err = repo.Get(ctx)
	require.NoError(t, err)
	assert.Contains(t, []string{"pub-2", "pub-3"}, got.PublicKey)
	require.NoError(t, repo.DeleteAll(ctx))
	_, err = repo.Get(ctx)
	require.Error(t, err)
}

func TestRCEncryptionKeyRepo_ClosedDB(t *testing.T) {
	db := rcClosedGlobalDB(t)
	repo := repository.NewEncryptionKeyRepo(db.DB)
	ctx := context.Background()

	require.Error(t, repo.Create(ctx, &repository.EncryptionKey{PublicKey: "p", PrivateKey: "v"}))
	_, err := repo.Get(ctx)
	require.Error(t, err)
	require.Error(t, repo.DeleteAll(ctx))
}

func TestRCTopicSnapshotRepo(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTopicSnapshotRepo(db.DB)
	ctx := context.Background()

	snap := &repository.TopicSnapshot{
		RoomID:   "room-1",
		Summary:  "first summary",
		Keywords: []string{"go", "sqlite"},
		MsgCount: 3,
	}
	require.NoError(t, repo.Upsert(ctx, snap))
	assert.NotEmpty(t, snap.ID, "Upsert must assign an ID when empty")

	got, err := repo.GetByRoomID(ctx, "room-1")
	require.NoError(t, err)
	assert.Equal(t, "room-1", got.RoomID)
	assert.Equal(t, "first summary", got.Summary)
	assert.Equal(t, []string{"go", "sqlite"}, got.Keywords)
	assert.Equal(t, 3, got.MsgCount)
	assert.False(t, got.CreatedAt.IsZero())
	assert.False(t, got.UpdatedAt.IsZero())

	// Upsert again on the same room: row is updated in place.
	require.NoError(t, repo.Upsert(ctx, &repository.TopicSnapshot{
		RoomID:   "room-1",
		Summary:  "second summary",
		Keywords: []string{"updated"},
		MsgCount: 7,
	}))
	got, err = repo.GetByRoomID(ctx, "room-1")
	require.NoError(t, err)
	assert.Equal(t, "second summary", got.Summary)
	assert.Equal(t, []string{"updated"}, got.Keywords)
	assert.Equal(t, 7, got.MsgCount)

	// Missing room → error.
	_, err = repo.GetByRoomID(ctx, "ghost")
	require.Error(t, err)

	// Corrupt keywords JSON: GetByRoomID swallows the unmarshal error and
	// zeroes Keywords (silent-nil branch).
	_, err = db.Exec(`UPDATE topic_snapshots SET keywords = 'not-json' WHERE room_id = 'room-1'`)
	require.NoError(t, err)
	got, err = repo.GetByRoomID(ctx, "room-1")
	require.NoError(t, err)
	assert.Nil(t, got.Keywords, "invalid keywords JSON must degrade to nil")

	require.NoError(t, repo.DeleteByRoomID(ctx, "room-1"))
	_, err = repo.GetByRoomID(ctx, "room-1")
	require.Error(t, err)
}

func TestRCTopicSnapshotRepo_ClosedDB(t *testing.T) {
	db := rcClosedDB(t)
	repo := repository.NewTopicSnapshotRepo(db.DB)
	ctx := context.Background()

	require.Error(t, repo.Upsert(ctx, &repository.TopicSnapshot{RoomID: "r"}))
	_, err := repo.GetByRoomID(ctx, "r")
	require.Error(t, err)
	require.Error(t, repo.DeleteByRoomID(ctx, "r"))
}
