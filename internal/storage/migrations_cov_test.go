package storage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestApplyMigrations_FreshAndIncremental drives the migration runner
// directly: a fresh database applies every migration in order, and a second
// run is a no-op because every version is <= the recorded schema version.
func TestApplyMigrations_FreshAndIncremental(t *testing.T) {
	db, err := OpenMemory()
	require.NoError(t, err)
	defer db.Close()

	require.NoError(t, MigrateCorp(db.DB))

	// The schema_version table must now hold the highest applied version,
	// and the corp tables from v1 must exist.
	var v int
	require.NoError(t, db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_version").Scan(&v))
	assert.Greater(t, v, 0, "fresh DB must record applied migrations")
	for _, table := range []string{"departments", "agents", "tasks", "chatrooms", "messages", "room_members"} {
		var name string
		err := db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&name)
		require.NoError(t, err, "table %s should exist after migration", table)
	}

	// Re-running on an up-to-date schema must not re-apply anything.
	require.NoError(t, MigrateCorp(db.DB))
	var v2 int
	require.NoError(t, db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_version").Scan(&v2))
	assert.Equal(t, v, v2)
}

// TestApplyMigrations_SkipBranchCoversAllVersions verifies the
// `Version <= current` skip branch: with schema_version pre-seeded above
// every known migration, a run must apply nothing and stay at the seed value.
func TestApplyMigrations_SkipBranchCoversAllVersions(t *testing.T) {
	db, err := OpenMemory()
	require.NoError(t, err)
	defer db.Close()

	require.NoError(t, MigrateCorp(db.DB))
	// Bump the recorded version past every corp migration; re-running must
	// skip all of them (their DDL may contain non-idempotent ALTERs, so the
	// skip branch is the only safe path once recorded).
	var top int
	require.NoError(t, db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_version").Scan(&top))
	_, err = db.Exec("INSERT INTO schema_version (version) VALUES (?)", top+1000)
	require.NoError(t, err)

	require.NoError(t, MigrateCorp(db.DB))
	var after int
	require.NoError(t, db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_version").Scan(&after))
	assert.Equal(t, top+1000, after, "no migration may apply when current version is higher")
}

// TestApplyMigrations_BadSQLSurfacesError exercises the per-migration error
// wrapping with a migration whose SQL cannot execute.
func TestApplyMigrations_BadSQLSurfacesError(t *testing.T) {
	db, err := OpenMemory()
	require.NoError(t, err)
	defer db.Close()

	migs := []Migration{{Version: 1, SQL: `CREATE TABLE t1 (id TEXT)`}, {Version: 2, SQL: `NOT VALID SQL AT ALL`}}
	err = applyMigrations(db.DB, migs)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "migration v2")
}

// TestCurrentVersion_ErrorOnClosedDB covers the currentVersion error path.
func TestCurrentVersion_ErrorOnClosedDB(t *testing.T) {
	db, err := OpenMemory()
	require.NoError(t, err)
	require.NoError(t, db.Close())

	_, err = currentVersion(db.DB)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "query schema version")
}

// TestOpen_DirCreationFailure exercises the "create db dir" error branch: a
// path whose parent is a regular file makes MkdirAll fail.
func TestOpen_DirCreationFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))

	_, err := Open(filepath.Join(blocker, "sub", "corp.db"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create db dir")
}

// TestOpen_BadPathSurfacesPingError exercises the ping-failure branch with an
// unopenable DSN (a directory as the database file).
func TestOpen_BadPathSurfacesPingError(t *testing.T) {
	dir := t.TempDir()
	_, err := Open(dir) // opening a directory as a DB file fails at Ping
	require.Error(t, err)
}

// TestOpenMemory_Path exposes the recorded DSN for assertions.
func TestOpenMemory_Path(t *testing.T) {
	db, err := OpenMemory()
	require.NoError(t, err)
	defer db.Close()
	assert.Equal(t, ":memory:", db.Path())
}

// TestMigrateAndMigrateGlobal_ApplyCleanly exercises the single-DB and global
// migration entry points.
func TestMigrateAndMigrateGlobal_ApplyCleanly(t *testing.T) {
	full, err := OpenMemory()
	require.NoError(t, err)
	defer full.Close()
	require.NoError(t, Migrate(full.DB))

	global, err := OpenMemory()
	require.NoError(t, err)
	defer global.Close()
	require.NoError(t, MigrateGlobal(global.DB))
}

// TestApplyMigrations_OnClosedDB covers both error paths reached before the
// migration loop (schema_version creation and version query).
func TestApplyMigrations_OnClosedDB(t *testing.T) {
	db, err := OpenMemory()
	require.NoError(t, err)
	require.NoError(t, db.Close())

	err = applyMigrations(db.DB, corpMigrations)
	require.Error(t, err)

	// A DB where schema_version exists but is unreadable hits the
	// currentVersion error branch instead.
	db2, err := OpenMemory()
	require.NoError(t, err)
	defer db2.Close()
	_, err = db2.Exec(`CREATE TABLE schema_version (version INTEGER PRIMARY KEY, applied_at DATETIME DEFAULT CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	require.NoError(t, db2.Close())
	err = applyMigrations(db2.DB, corpMigrations)
	require.Error(t, err)
}

// TestApplyMigrations_RecordFailure exercises the INSERT INTO schema_version
// error branch: a migration whose SQL drops schema_version makes the version
// INSERT fail after the DDL itself succeeded.
func TestApplyMigrations_RecordFailure(t *testing.T) {
	db, err := OpenMemory()
	require.NoError(t, err)
	defer db.Close()

	migs := []Migration{{Version: 1, SQL: `DROP TABLE schema_version`}}
	err = applyMigrations(db.DB, migs)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "record migration v1")
}

// TestOpen_NulBytePath exercises the sql.Open error branch.
func TestOpen_NulBytePath(t *testing.T) {
	_, err := Open("bad\x00path/db.sqlite")
	require.Error(t, err)
}

// TestApplyMigrations_BogusSchemaVersionTable covers the currentVersion error
// branch inside applyMigrations: a pre-existing schema_version table without
// the expected column makes CREATE TABLE IF NOT EXISTS a no-op but the
// SELECT fail.
func TestApplyMigrations_BogusSchemaVersionTable(t *testing.T) {
	db, err := OpenMemory()
	require.NoError(t, err)
	defer db.Close()

	_, err = db.Exec(`CREATE TABLE schema_version (bogus INTEGER)`)
	require.NoError(t, err)

	err = applyMigrations(db.DB, corpMigrations)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "query schema version")
}
