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

// DSN_41: SocialEdgeRepo is the read-only migration face over the frozen
// social_edges table — only ListAll remains, seeded via raw SQL.

func TestRCSocialEdgeRepo_ListAll(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)
	ctx := context.Background()

	seed := func(id, from, to, edgeType string, weight float64, lastUpdate string) {
		_, err := db.DB.Exec(`INSERT INTO social_edges (id, from_id, to_id, edge_type, weight, event_count, last_update, created_at)
			VALUES (?, ?, ?, ?, ?, 1, ?, ?)`, id, from, to, edgeType, weight, lastUpdate, lastUpdate)
		require.NoError(t, err)
	}
	older := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	newer := time.Now().UTC().Format(time.RFC3339)
	seed("e2", "a1", "a2", "REPLIED_TO", 0.6, newer)
	seed("e1", "a1", "a2", "MENTIONED", -0.1, older)

	got, err := repo.ListAll(ctx)
	require.NoError(t, err)
	require.Len(t, got, 2)
	// Ordered by most recent update, then id descending.
	assert.Equal(t, "e2", got[0].ID)
	assert.Equal(t, "a1", got[0].FromID)
	assert.Equal(t, "REPLIED_TO", got[0].EdgeType)
	assert.InDelta(t, 0.6, got[0].Weight, 1e-9)
	assert.Equal(t, 1, got[0].EventCount)
	assert.False(t, got[0].LastUpdate.IsZero(), "LastUpdate must be parsed from RFC3339")
	assert.False(t, got[0].CreatedAt.IsZero())
}

func TestRCSocialEdgeRepo_ListAllEmpty(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)

	got, err := repo.ListAll(context.Background())
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestRCSocialEdgeRepo_ClosedDB(t *testing.T) {
	db := rcClosedDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)
	_, err := repo.ListAll(context.Background())
	require.Error(t, err)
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
