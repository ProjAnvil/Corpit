package storage

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// idempotency_records lives in the corp DB, so its DDL belongs to the corp
// chain and the full-schema (single DB) chain — never to the global chain.

func TestMigrate_AddsIdempotencyRecords(t *testing.T) {
	db := idempotencyTestDB(t, Migrate)
	v, err := currentVersion(db)
	require.NoError(t, err)
	assert.Equal(t, 34, v, "single-DB chain must reach version 34")
	assertIdempotencySchema(t, db)
}

func TestMigrateCorp_AddsIdempotencyRecords(t *testing.T) {
	db := idempotencyTestDB(t, MigrateCorp)
	assertIdempotencySchema(t, db)
}

func TestMigrateGlobal_HasNoIdempotencyRecords(t *testing.T) {
	db := idempotencyTestDB(t, MigrateGlobal)
	var name string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='idempotency_records'`).Scan(&name)
	assert.ErrorIs(t, err, sql.ErrNoRows, "the global DB must not carry corp-side idempotency records")
}

func idempotencyTestDB(t *testing.T, fn func(*sql.DB) error) *sql.DB {
	t.Helper()
	db, err := OpenMemory()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, fn(db.DB))
	return db.DB
}

func assertIdempotencySchema(t *testing.T, db *sql.DB) {
	t.Helper()
	var sqlText string
	require.NoError(t, db.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type='table' AND name='idempotency_records'`).Scan(&sqlText))
	for _, col := range []string{"idempotency_key", "status", "result", "error", "created_at"} {
		assert.Contains(t, sqlText, col, "idempotency_records must define %s", col)
	}
	_, err := db.Exec(`INSERT INTO idempotency_records (idempotency_key, status) VALUES ('k1', 'in_flight')`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO idempotency_records (idempotency_key, status) VALUES ('k2', 'bogus')`)
	assert.Error(t, err, "status must be constrained to the documented states")
}
