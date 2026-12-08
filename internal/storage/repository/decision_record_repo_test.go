package repository_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDecisionRecordRepo_ListByRoom_DeterministicTiebreaker verifies that
// ListByRoom returns a deterministic order when multiple records share the
// same created_at second.  created_at is stored as RFC3339 (second precision);
// before the fix the tie was broken by SQLite rowid (non-deterministic across
// query plans).  The fix adds ", id DESC" so ULID (millisecond prefix) becomes
// the tiebreaker.
func TestDecisionRecordRepo_ListByRoom_DeterministicTiebreaker(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewDecisionRecordRepo(db.DB)
	ctx := context.Background()

	const sameSecond = "2026-07-04T12:00:00Z"
	const roomID = "room-tie-test"

	// Insert 3 records with explicit identical created_at to force a tie.
	// Use ascending ULIDs (26 chars) so the expected id-DESC order is [c, b, a].
	ids := []string{
		"01J8KX0000000000000000000A", // smallest
		"01J8KX0000000000000000000B",
		"01J8KX0000000000000000000C", // largest
	}
	agents := []string{"agent-a", "agent-b", "agent-c"}
	for i, id := range ids {
		insertDecisionRecord(t, db.DB, id, agents[i], roomID, sameSecond)
	}

	recs, err := repo.ListByRoom(ctx, roomID, 50)
	require.NoError(t, err)
	require.Len(t, recs, 3)

	// With "ORDER BY created_at DESC, id DESC" the largest ULID comes first.
	assert.Equal(t, ids[2], recs[0].ID, "tie must break by id DESC — largest ULID first")
	assert.Equal(t, ids[1], recs[1].ID)
	assert.Equal(t, ids[0], recs[2].ID, "smallest ULID last")
}

// insertDecisionRecord inserts a row with an explicit created_at so we can
// force same-second ties that the auto-timestamping Create method cannot
// reliably produce.
func insertDecisionRecord(t *testing.T, db *sql.DB, id, agentID, roomID, createdAt string) {
	t.Helper()
	_, err := db.Exec(`
		INSERT INTO decision_records (id, event_id, agent_id, room_id,
			graph_score, semantic_score, topic_score, composite_score,
			decision, monologue_action, final_action, reasoning, created_at,
			reason, selected_by)
		VALUES (?, ?, ?, ?, 0, 0, 0, 0, 'REPLY_NOW', '', 'REPLY', '', ?, '', '')`,
		id, "evt-"+id, agentID, roomID, createdAt,
	)
	require.NoError(t, err)
}

// TestDecisionRecordRepo_Create_BackfillsCreatedAt verifies that Create writes
// the DB timestamp back into the struct. The record is published as an
// agent.participation event right after Create, so a zero CreatedAt would make
// the frontend stamp it with the browser clock instead of the server time.
func TestDecisionRecordRepo_Create_BackfillsCreatedAt(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewDecisionRecordRepo(db.DB)
	ctx := context.Background()

	rec := &repository.DecisionRecord{
		AgentID: "agent-a", RoomID: "room-a", Decision: "CONSIDER",
		FinalAction: "SILENCE",
	}
	require.NoError(t, repo.Create(ctx, rec))
	assert.False(t, rec.CreatedAt.IsZero(), "Create must backfill CreatedAt for the SSE payload")
	assert.Equal(t, 0, rec.CreatedAt.Nanosecond(), "CreatedAt must match the second-precision stored value")

	got, err := repo.GetByID(ctx, rec.ID)
	require.NoError(t, err)
	assert.True(t, got.CreatedAt.Equal(rec.CreatedAt), "stored and backfilled timestamps must match")
}

// TestDecisionRecordRepo_ThinkingTextRoundtrip verifies that the decide-stage
// reasoning survives the write and every read path (GetByID, List, ListByRoom).
func TestDecisionRecordRepo_ThinkingTextRoundtrip(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewDecisionRecordRepo(db.DB)
	ctx := context.Background()

	const thinking = "The question targets the backend team. I should stay silent."
	rec := &repository.DecisionRecord{
		AgentID: "agent-a", RoomID: "room-a", Decision: "CONSIDER",
		FinalAction: "SILENCE", Reasoning: "not my scope",
		ThinkingText: thinking,
	}
	require.NoError(t, repo.Create(ctx, rec))

	got, err := repo.GetByID(ctx, rec.ID)
	require.NoError(t, err)
	assert.Equal(t, thinking, got.ThinkingText)

	listed, err := repo.List(ctx, repository.DecisionRecordFilters{}, 10, "")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, thinking, listed[0].ThinkingText)

	byRoom, err := repo.ListByRoom(ctx, "room-a", 10)
	require.NoError(t, err)
	require.Len(t, byRoom, 1)
	assert.Equal(t, thinking, byRoom[0].ThinkingText)

	// Legacy rows (inserted before the column existed) keep an empty value.
	insertDecisionRecord(t, db.DB, "01J8KX0000000000000000000Z", "agent-b", "room-a", "2026-01-01T00:00:00Z")
	legacy, err := repo.GetByID(ctx, "01J8KX0000000000000000000Z")
	require.NoError(t, err)
	assert.Empty(t, legacy.ThinkingText)
}

// TestDecisionRecordRepo_List_OrdersByCreatedAtDesc verifies the thinking feed
// is reverse-chronological rather than id-ordered. The rows deliberately give
// the newest timestamp to the smallest ULID, so an id-only sort would fail.
func TestDecisionRecordRepo_List_OrdersByCreatedAtDesc(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewDecisionRecordRepo(db.DB)
	ctx := context.Background()

	insertDecisionRecord(t, db.DB, "01J8KX0000000000000000000A", "agent-a", "room-a", "2026-01-01T00:00:00Z")
	insertDecisionRecord(t, db.DB, "01J8KX0000000000000000000B", "agent-b", "room-a", "2026-03-01T00:00:00Z")
	insertDecisionRecord(t, db.DB, "01J8KX0000000000000000000C", "agent-c", "room-a", "2026-02-01T00:00:00Z")

	recs, err := repo.List(ctx, repository.DecisionRecordFilters{}, 10, "")
	require.NoError(t, err)
	require.Len(t, recs, 3)
	assert.Equal(t, "01J8KX0000000000000000000B", recs[0].ID, "newest created_at first")
	assert.Equal(t, "01J8KX0000000000000000000C", recs[1].ID)
	assert.Equal(t, "01J8KX0000000000000000000A", recs[2].ID, "oldest created_at last")
}

// TestDecisionRecordRepo_List_KeysetCursor verifies pagination follows the
// (created_at, id) keyset. A bare "id < ?" cursor would skip the middle row
// because its ULID is larger than the newest row's ULID.
func TestDecisionRecordRepo_List_KeysetCursor(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewDecisionRecordRepo(db.DB)
	ctx := context.Background()

	// Newest row has the smallest ULID; the next page must still reach it.
	insertDecisionRecord(t, db.DB, "01J8KX0000000000000000000A", "agent-a", "room-a", "2026-03-01T00:00:00Z")
	insertDecisionRecord(t, db.DB, "01J8KX0000000000000000000C", "agent-c", "room-a", "2026-02-01T00:00:00Z")
	insertDecisionRecord(t, db.DB, "01J8KX0000000000000000000B", "agent-b", "room-a", "2026-01-01T00:00:00Z")

	page1, err := repo.List(ctx, repository.DecisionRecordFilters{}, 1, "")
	require.NoError(t, err)
	require.Len(t, page1, 1)
	assert.Equal(t, "01J8KX0000000000000000000A", page1[0].ID)

	page2, err := repo.List(ctx, repository.DecisionRecordFilters{}, 1, page1[0].ID)
	require.NoError(t, err)
	require.Len(t, page2, 1)
	assert.Equal(t, "01J8KX0000000000000000000C", page2[0].ID, "keyset cursor must not skip the next chronological row")

	page3, err := repo.List(ctx, repository.DecisionRecordFilters{}, 1, page2[0].ID)
	require.NoError(t, err)
	require.Len(t, page3, 1)
	assert.Equal(t, "01J8KX0000000000000000000B", page3[0].ID)
}
