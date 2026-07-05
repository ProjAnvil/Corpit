package memory_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDecayManager_CleanExpired covers the previously-untested CleanExpired
// method, which removes memories whose expires_at timestamp has passed.
// This is the last 0%-coverage function in the memory package and is
// exercised here with both expired and unexpired rows to verify the
// WHERE clause correctly discriminates.
func TestDecayManager_CleanExpired(t *testing.T) {
	sdb, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })
	db := sdb.DB

	ctx := context.Background()

	// Insert one expired and one unexpired memory. Use UTC because
	// CleanExpired compares expires_at against SQLite's CURRENT_TIMESTAMP
	// (always UTC, "YYYY-MM-DD HH:MM:SS" format). Inserting local-time
	// values would make the lexicographic comparison fail.
	past := time.Now().UTC().Add(-1 * time.Hour)
	future := time.Now().UTC().Add(1 * time.Hour)
	insertExpiredMemory(t, db, "agent-1", "expired-mem", "old content", &past)
	insertExpiredMemory(t, db, "agent-1", "future-mem", "fresh content", &future)
	insertExpiredMemory(t, db, "agent-1", "no-expiry-mem", "permanent content", nil)

	dm := memory.NewDecayManager(db, memory.DefaultDecayConfig())

	n, err := dm.CleanExpired(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "only the expired memory should be removed")

	// Verify the remaining rows.
	var remaining int
	err = db.QueryRow("SELECT COUNT(*) FROM memories WHERE owner_id = 'agent-1'").Scan(&remaining)
	require.NoError(t, err)
	assert.Equal(t, 2, remaining, "future-expiry and no-expiry memories must survive")

	// Calling CleanExpired again with nothing expired returns 0.
	n, err = dm.CleanExpired(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, n)
}

// insertExpiredMemory inserts a memory row with the given expires_at. Pass a
// nil expiry to store a permanent (non-expiring) memory.
func insertExpiredMemory(t *testing.T, db *sql.DB, ownerID, id, content string, expiresAt *time.Time) {
	t.Helper()
	_, err := db.Exec(`
		INSERT INTO memories (id, scope, owner_id, category, content, importance, expires_at)
		VALUES (?, 'agent', ?, 'fact', ?, 0.5, ?)`,
		id, ownerID, content, expiresAt)
	require.NoError(t, err)
}
