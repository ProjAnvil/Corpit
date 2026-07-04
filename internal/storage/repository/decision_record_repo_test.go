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
