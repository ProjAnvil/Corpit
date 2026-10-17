package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// newPruneTestDB opens an in-memory sqlite DB (modernc driver, single pinned
// connection, foreign_keys=ON — mirroring internal/storage/sqlite.go) with the
// minimal skills/agent_skills/audit_logs DDL. FK clauses are dropped from the
// minimal DDL per the DSN_47 task 7 plan note (sqlite.go:34/57 enables
// foreign_keys=ON, so the test either omits FKs or must create parent rows).
func newPruneTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys%3DON")
	if err != nil {
		t.Fatalf("open memory sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })

	const ddl = `
CREATE TABLE skills (
    id           TEXT PRIMARY KEY,
    corp_id      TEXT NOT NULL,
    name         TEXT NOT NULL,
    source       TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    file_path    TEXT,
    enabled      INTEGER NOT NULL DEFAULT 1,
    content_hash TEXT,
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id, name, source)
);
CREATE TABLE agent_skills (
    id         TEXT PRIMARY KEY,
    agent_id   TEXT NOT NULL,
    skill_id   TEXT NOT NULL,
    granted_by TEXT NOT NULL DEFAULT 'system',
    granted_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(agent_id, skill_id)
);
CREATE TABLE audit_logs (
    id          TEXT PRIMARY KEY,
    corp_id     TEXT NOT NULL,
    agent_id    TEXT,
    action      TEXT NOT NULL,
    detail      TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);`
	if _, err := db.Exec(ddl); err != nil {
		t.Fatalf("create minimal DDL: %v", err)
	}
	return db
}

// seedSkill inserts a skills row and returns its id.
func seedSkill(t *testing.T, db *sql.DB, id, name, source, filePath string) {
	t.Helper()
	if _, err := db.Exec(
		`INSERT INTO skills (id, corp_id, name, source, file_path) VALUES (?, 'c1', ?, ?, ?)`,
		id, name, source, filePath,
	); err != nil {
		t.Fatalf("seed skill %s: %v", id, err)
	}
}

func seedGrant(t *testing.T, db *sql.DB, id, agentID, skillID string) {
	t.Helper()
	if _, err := db.Exec(
		`INSERT INTO agent_skills (id, agent_id, skill_id) VALUES (?, ?, ?)`,
		id, agentID, skillID,
	); err != nil {
		t.Fatalf("seed grant %s: %v", id, err)
	}
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func TestPruneGhostSkills_DeletesMissingKeepsExisting(t *testing.T) {
	db := newPruneTestDB(t)

	tmp := t.TempDir()
	existing := filepath.Join(tmp, "exists.md")
	if err := os.WriteFile(existing, []byte("# skill"), 0o644); err != nil {
		t.Fatalf("write existing skill file: %v", err)
	}
	missing := filepath.Join(tmp, "gone.md") // never created

	seedSkill(t, db, "s1", "real-skill", "claude", existing)
	seedSkill(t, db, "s2", "ghost-skill", "claude", missing)
	seedSkill(t, db, "s3", "ws-skill", "workspace", missing) // not source='claude': untouched

	seedGrant(t, db, "g1", "a1", "s2") // grant on ghost: must cascade away
	seedGrant(t, db, "g2", "a1", "s3") // grant on other skill: must survive

	stats, err := pruneGhostSkills(db, "c1", false)
	if err != nil {
		t.Fatalf("pruneGhostSkills: %v", err)
	}

	if stats.Scanned != 2 {
		t.Errorf("Scanned = %d, want 2 (only source='claude')", stats.Scanned)
	}
	if stats.Deleted != 1 {
		t.Errorf("Deleted = %d, want 1", stats.Deleted)
	}
	if stats.GrantsGone != 1 {
		t.Errorf("GrantsGone = %d, want 1", stats.GrantsGone)
	}
	if stats.DryRun {
		t.Errorf("DryRun = true, want false")
	}

	if got := countRows(t, db, `SELECT COUNT(*) FROM skills WHERE id='s2'`); got != 0 {
		t.Errorf("ghost skill row still present: %d", got)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM skills`); got != 2 {
		t.Errorf("skills rows = %d, want 2 (real-skill + ws-skill)", got)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM agent_skills WHERE skill_id='s2'`); got != 0 {
		t.Errorf("ghost grants still present: %d", got)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM agent_skills`); got != 1 {
		t.Errorf("agent_skills rows = %d, want 1 (s3 grant survives)", got)
	}

	// audit_logs: exactly one row, corp-scoped, with the ghost's name in detail.
	if got := countRows(t, db, `SELECT COUNT(*) FROM audit_logs`); got != 1 {
		t.Fatalf("audit_logs rows = %d, want 1", got)
	}
	var action, detail string
	var corpID string
	var agentID sql.NullString
	if err := db.QueryRow(`SELECT corp_id, agent_id, action, detail FROM audit_logs`).Scan(&corpID, &agentID, &action, &detail); err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	if corpID != "c1" {
		t.Errorf("audit corp_id = %q, want %q", corpID, "c1")
	}
	if action != "skill.pruned" {
		t.Errorf("audit action = %q, want %q", action, "skill.pruned")
	}
	var d map[string]string
	if err := json.Unmarshal([]byte(detail), &d); err != nil {
		t.Fatalf("audit detail is not JSON: %v (detail=%q)", err, detail)
	}
	if d["skill"] != "ghost-skill" {
		t.Errorf("audit detail skill = %q, want %q", d["skill"], "ghost-skill")
	}
}

func TestPruneGhostSkills_DryRunDeletesNothing(t *testing.T) {
	db := newPruneTestDB(t)

	tmp := t.TempDir()
	existing := filepath.Join(tmp, "exists.md")
	if err := os.WriteFile(existing, []byte("# skill"), 0o644); err != nil {
		t.Fatalf("write existing skill file: %v", err)
	}
	missing := filepath.Join(tmp, "gone.md")

	seedSkill(t, db, "s1", "real-skill", "claude", existing)
	seedSkill(t, db, "s2", "ghost-skill", "claude", missing)
	seedGrant(t, db, "g1", "a1", "s2")

	stats, err := pruneGhostSkills(db, "c1", true)
	if err != nil {
		t.Fatalf("pruneGhostSkills dry-run: %v", err)
	}

	if !stats.DryRun {
		t.Errorf("DryRun = false, want true")
	}
	if stats.Scanned != 2 || stats.Deleted != 1 {
		t.Errorf("stats = %+v, want Scanned=2 Deleted=1", stats)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM skills`); got != 2 {
		t.Errorf("dry-run deleted rows: skills = %d, want 2", got)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM agent_skills`); got != 1 {
		t.Errorf("dry-run deleted grants: agent_skills = %d, want 1", got)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM audit_logs`); got != 0 {
		t.Errorf("dry-run wrote audit logs: %d, want 0", got)
	}
}

func TestPruneGhostSkills_EmptyFilePathCountsAsMissing(t *testing.T) {
	db := newPruneTestDB(t)

	tmp := t.TempDir()
	existing := filepath.Join(tmp, "exists.md")
	if err := os.WriteFile(existing, []byte("# skill"), 0o644); err != nil {
		t.Fatalf("write existing skill file: %v", err)
	}

	seedSkill(t, db, "s1", "real-skill", "claude", existing)
	seedSkill(t, db, "s2", "empty-path-skill", "claude", "")

	if _, err := pruneGhostSkills(db, "c1", false); err != nil {
		t.Fatalf("pruneGhostSkills: %v", err)
	}

	if got := countRows(t, db, `SELECT COUNT(*) FROM skills`); got != 1 {
		t.Errorf("skills rows = %d, want 1 (empty file_path pruned)", got)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM skills WHERE id='s2'`); got != 0 {
		t.Errorf("empty-path skill still present: %d", got)
	}
}
