package storage_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage"
)

// TestMigrateCapabilitiesColumn covers ddlGlobalV8 / full-schema V29: the role
// template table must carry the capability grant set, and both chains must
// reach the same version so a single-DB install and a split install behave
// identically.
func TestMigrateCapabilitiesColumn(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	require.NoError(t, storage.Migrate(db.DB))

	assert.True(t, hasColumn(t, db.DB, "role_templates", "capabilities"),
		"role_templates.capabilities must exist after migration")
}

// TestMigrateGlobalCapabilitiesColumn covers the split-install path: the
// global DB owns role_templates, so the column is added there.
func TestMigrateGlobalCapabilitiesColumn(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	// The global chain assumes the base schema exists.
	require.NoError(t, storage.Migrate(db.DB))
	require.NoError(t, storage.MigrateGlobal(db.DB))

	assert.True(t, hasColumn(t, db.DB, "role_templates", "capabilities"))
}

// hasColumn reports whether table has the named column.
func hasColumn(t *testing.T, db *sql.DB, table, column string) bool {
	t.Helper()
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	require.NoError(t, err)
	defer rows.Close()

	for rows.Next() {
		var (
			cid        int
			name, typ  string
			notNull    int
			dfltValue  sql.NullString
			primaryKey int
		)
		require.NoError(t, rows.Scan(&cid, &name, &typ, &notNull, &dfltValue, &primaryKey))
		if name == column {
			return true
		}
	}
	require.NoError(t, rows.Err())
	return false
}
