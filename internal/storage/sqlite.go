package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// DB wraps a *sql.DB with Corpit-specific helpers.
type DB struct {
	*sql.DB
	path string
}

// Open opens (or creates) a SQLite database at the given path with WAL mode.
//
// When path refers to a private in-memory database (":memory:"), the connection
// pool is pinned to a single connection. modernc.org/sqlite gives each
// connection its own private in-memory database by default, so without this
// limit the pool can open a second connection that sees no tables (the
// migration DDL ran on the first connection), causing "no such table" errors.
// File-backed databases keep the default pool (WAL mode supports concurrent
// readers).
func Open(path string) (*DB, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}

	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode%%3DWAL&_pragma=busy_timeout%%3D5000&_pragma=foreign_keys%%3DON", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	if isMemoryPath(path) {
		db.SetMaxOpenConns(1)
	}

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	return &DB{DB: db, path: path}, nil
}

// OpenMemory opens an in-memory SQLite database (for testing).
//
// The connection pool is pinned to a single connection so that all queries
// share the same private in-memory database (see Open for details).
func OpenMemory() (*DB, error) {
	db, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys%3DON")
	if err != nil {
		return nil, fmt.Errorf("open memory sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	return &DB{DB: db, path: ":memory:"}, nil
}

// isMemoryPath reports whether path refers to a private in-memory SQLite
// database. SQLite recognises ":memory:" (and variants such as
// ":memory:?cache=shared") as in-memory DSNs; a real file path never contains
// this substring on a POSIX filesystem.
func isMemoryPath(path string) bool {
	return strings.Contains(path, ":memory:")
}

// Path returns the database file path.
func (d *DB) Path() string {
	return d.path
}
