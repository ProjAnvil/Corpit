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

func setupDecayDB(t *testing.T) *sql.DB {
	t.Helper()
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Cleanup(func() { sdb.Close() })
	return sdb.DB
}

func insertMemory(t *testing.T, db *sql.DB, ownerID, scope, content string, importance float64, accessedAgo time.Duration) string {
	t.Helper()
	id := "mem-" + content[:3]
	accessed := time.Now().Add(-accessedAgo)
	_, err := db.Exec(`
		INSERT INTO memories (id, scope, owner_id, category, content, importance, accessed_at, created_at)
		VALUES (?, ?, ?, 'test', ?, ?, ?, CURRENT_TIMESTAMP)`,
		id, scope, ownerID, content, importance, accessed)
	require.NoError(t, err)
	return id
}

func TestDecayAll(t *testing.T) {
	db := setupDecayDB(t)

	// Insert one recent and one old memory.
	insertMemory(t, db, "agent1", "agent", "recent thought", 0.8, 1*time.Hour)
	insertMemory(t, db, "agent1", "agent", "old thought", 0.8, 8*24*time.Hour) // 8 days

	cfg := memory.DefaultDecayConfig()
	cfg.HalfLife = 7 * 24 * time.Hour // 1 week

	dm := memory.NewDecayManager(db, cfg)
	n, err := dm.DecayAll(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n) // Only the old one should decay.

	// Check the old memory's importance was halved.
	var imp float64
	err = db.QueryRow("SELECT importance FROM memories WHERE id = 'mem-old'").Scan(&imp)
	require.NoError(t, err)
	assert.InDelta(t, 0.4, imp, 0.01) // 0.8 * 0.5
}

func TestEvict(t *testing.T) {
	db := setupDecayDB(t)

	cfg := memory.DefaultDecayConfig()
	cfg.MaxCapacity = 3

	// Insert 5 memories with varying importance.
	for i, imp := range []float64{0.1, 0.2, 0.9, 0.5, 0.3} {
		insertMemory(t, db, "agent1", "agent", string(rune('A'+i))+"data", imp, time.Duration(i)*time.Hour)
	}

	dm := memory.NewDecayManager(db, cfg)
	n, err := dm.Evict(context.Background(), "agent1", "agent")
	require.NoError(t, err)
	assert.Equal(t, 2, n) // 5 - 3 = 2 evicted.

	var remaining int
	db.QueryRow("SELECT COUNT(*) FROM memories WHERE owner_id = 'agent1'").Scan(&remaining)
	assert.Equal(t, 3, remaining)
}

func TestComputeDecayFactor(t *testing.T) {
	halfLife := 7 * 24 * time.Hour
	assert.InDelta(t, 1.0, memory.ComputeDecayFactor(0, halfLife), 0.001)
	assert.InDelta(t, 0.5, memory.ComputeDecayFactor(halfLife, halfLife), 0.001)
	assert.InDelta(t, 0.25, memory.ComputeDecayFactor(2*halfLife, halfLife), 0.001)
}

func TestTouchAccessed(t *testing.T) {
	db := setupDecayDB(t)
	id := insertMemory(t, db, "agent1", "agent", "touch-me", 0.5, 48*time.Hour)

	dm := memory.NewDecayManager(db, memory.DefaultDecayConfig())
	require.NoError(t, dm.TouchAccessed(context.Background(), id))

	var accessed time.Time
	err := db.QueryRow("SELECT accessed_at FROM memories WHERE id = ?", id).Scan(&accessed)
	require.NoError(t, err)
	// Should be recent (within last minute).
	assert.True(t, time.Since(accessed) < time.Minute)
}
