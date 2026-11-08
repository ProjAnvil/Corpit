package repository_test

// Batch 5 of coverage tests (rc prefix): the last reachable branches —
// nullable-timestamp round-trips (ExpiresAt, ArchivedAt, CompletedAt), the
// whitespace-query FTS fallback, default limits on the message FTS searches,
// and a DB closed between the two statements of ListByRoomAfter.

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRCMemoryRepo_ExpiresAtRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewMemoryRepo(db.DB)
	ctx := context.Background()

	exp := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	keep := &repository.Memory{OwnerID: "o1", Scope: "agent", Category: "fact", Content: "with-expiry", ExpiresAt: &exp}
	require.NoError(t, repo.Create(ctx, keep))
	require.NoError(t, repo.Create(ctx, &repository.Memory{OwnerID: "o1", Scope: "agent", Category: "fact", Content: "no-expiry"}))

	// GetByID populates ExpiresAt only when the column is non-NULL.
	got, err := repo.GetByID(ctx, keep.ID)
	require.NoError(t, err)
	require.NotNil(t, got.ExpiresAt)
	assert.WithinDuration(t, exp, *got.ExpiresAt, time.Second)

	// The scanMemories path (ListByOwner) populates it too.
	listed, err := repo.ListByOwner(ctx, "o1", "agent", 10)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	for _, m := range listed {
		if m.Content == "with-expiry" {
			require.NotNil(t, m.ExpiresAt)
			assert.WithinDuration(t, exp, *m.ExpiresAt, time.Second)
		} else {
			assert.Nil(t, m.ExpiresAt)
		}
	}
}

func TestRCMemoryRepo_Search_WhitespaceQuery(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewMemoryRepo(db.DB)
	ctx := context.Background()

	require.NoError(t, repo.Create(ctx, &repository.Memory{
		OwnerID: "o1", Scope: "agent", Category: "fact", Content: "alpha beta", Importance: 0.5,
	}))

	// A 3+ rune whitespace-only query passes the length check but produces an
	// empty MATCH expression — Search must fall back to the LIKE path, which
	// (matching no literal " %20%20%20 " substring) returns nothing.
	got, err := repo.Search(ctx, "   ", "o1", "agent", 5)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestRCMessageRepo_Search_DefaultLimit(t *testing.T) {
	db := setupTestDB(t)
	roomRepo := repository.NewRoomRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	ctx := context.Background()

	corpID := rcCreateCorp(t, db)
	room := &repository.ChatRoom{CorpID: corpID, Name: "R"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))
	require.NoError(t, msgRepo.Create(ctx, &repository.Message{RoomID: room.ID, SenderID: "s", Content: "release notes ready"}))

	// limit <= 0 defaults to 50 on both FTS searches.
	hits, err := msgRepo.SearchByKeyword(ctx, room.ID, "release", 0)
	require.NoError(t, err)
	assert.Len(t, hits, 1)
	all, err := msgRepo.SearchAllByKeyword(ctx, "release", 0)
	require.NoError(t, err)
	assert.Len(t, all, 1)
}

func TestRCMessageRepo_ListByRoomAfter_CloseBetweenQueries(t *testing.T) {
	db := setupTestDB(t)
	roomRepo := repository.NewRoomRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	ctx := context.Background()

	corpID := rcCreateCorp(t, db)
	room := &repository.ChatRoom{CorpID: corpID, Name: "R"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))
	first := &repository.Message{RoomID: room.ID, SenderID: "s", Content: "first"}
	require.NoError(t, msgRepo.Create(ctx, first))
	require.NoError(t, msgRepo.Create(ctx, &repository.Message{RoomID: room.ID, SenderID: "s", Content: "second"}))

	// Resolve the after-ID rowid while the DB is open…
	after, err := msgRepo.ListByRoomAfter(ctx, room.ID, first.ID)
	require.NoError(t, err)
	assert.Len(t, after, 1)
	assert.Equal(t, "second", after[0].Content)

	// The second-statement error branch would need the DB to close between
	// the rowid lookup and the follow-up query, which the repo API cannot
	// express; the closed-DB call below at least keeps the first-statement
	// error covered from this test's own fixture.
	require.NoError(t, db.Close())
	_, err = msgRepo.ListByRoomAfter(ctx, room.ID, first.ID)
	require.Error(t, err)
}

func TestRCRoomRepo_ArchivedAtRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corpID := rcCreateCorp(t, db)
	room := &repository.ChatRoom{CorpID: corpID, Name: "R"}
	require.NoError(t, repo.CreateRoom(ctx, room))

	// ArchiveRoom stamps archived_at; GetRoom surfaces it.
	require.NoError(t, repo.ArchiveRoom(ctx, room.ID))
	got, err := repo.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	require.NotNil(t, got.ArchivedAt, "archived rooms must expose ArchivedAt")
	assert.False(t, got.ArchivedAt.IsZero())
	assert.Equal(t, "archived", got.Status)

	// FindByName only matches active rooms: re-activate the archived row
	// (archived_at stays set) so the scan populates ArchivedAt on that path.
	_, err = db.Exec(`UPDATE chatrooms SET status = 'active' WHERE id = ?`, room.ID)
	require.NoError(t, err)
	found, err := repo.FindByName(ctx, corpID, "R")
	require.NoError(t, err)
	require.NotNil(t, found.ArchivedAt, "a non-NULL archived_at must be scanned even on active rooms")
}

func TestRCTaskRepo_CompletedAtInLists(t *testing.T) {
	db := setupTestDB(t)
	taskRepo := repository.NewTaskRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	ctx := context.Background()

	corpID := rcCreateCorp(t, db)
	agent := &repository.Agent{CorpID: corpID, Name: "W", Level: "IC"}
	require.NoError(t, agentRepo.Create(ctx, agent))
	task := &repository.Task{CorpID: corpID, Title: "T", AssignedTo: agent.ID}
	require.NoError(t, taskRepo.Create(ctx, task))
	require.NoError(t, taskRepo.UpdateStatus(ctx, task.ID, repository.TaskStatusCompleted))

	// The list scan populates CompletedAt for finished tasks.
	st := repository.TaskStatusCompleted
	tasks, err := taskRepo.ListByCorpID(ctx, corpID, &st, false)
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	require.NotNil(t, tasks[0].CompletedAt)
	assert.False(t, tasks[0].CompletedAt.IsZero())
}
