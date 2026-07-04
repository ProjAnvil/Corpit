package storage

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOpen_MemoryLimitsPool pins the Fix A invariant: opening a ":memory:"
// database must set MaxOpenConns to 1 so that every query lands on the same
// private in-memory database.  A file-backed database must keep the default
// (unlimited) pool.
func TestOpen_MemoryLimitsPool(t *testing.T) {
	t.Run("memory path pins pool to 1", func(t *testing.T) {
		db, err := Open(":memory:")
		require.NoError(t, err)
		defer db.Close()

		assert.Equal(t, 1, db.DB.Stats().MaxOpenConnections,
			":memory: DSN must pin MaxOpenConns to 1")
	})

	t.Run("OpenMemory pins pool to 1", func(t *testing.T) {
		db, err := OpenMemory()
		require.NoError(t, err)
		defer db.Close()

		assert.Equal(t, 1, db.DB.Stats().MaxOpenConnections,
			"OpenMemory must pin MaxOpenConns to 1")
	})

	t.Run("file path keeps default pool", func(t *testing.T) {
		db, err := Open(t.TempDir() + "/test.db")
		require.NoError(t, err)
		defer db.Close()

		assert.Zero(t, db.DB.Stats().MaxOpenConnections,
			"file-backed DB must keep the default (unlimited) pool")
	})
}

// TestIsMemoryPath covers the DSN classifier that guards the pool limit.
func TestIsMemoryPath(t *testing.T) {
	cases := map[string]bool{
		":memory:":              true,
		":memory:?cache=shared": true,
		"/tmp/test.db":          false,
		"data/app.sqlite":       false,
		"":                      false,
	}
	for path, want := range cases {
		t.Run(path, func(t *testing.T) {
			assert.Equal(t, want, isMemoryPath(path))
		})
	}
}
