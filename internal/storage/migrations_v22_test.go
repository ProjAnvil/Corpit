package storage

import (
	"strings"
	"testing"
)

// DSN_47 §5.2.6 (task 6): single-DB V22 / global V5 retire the legacy
// "claude"/"claude-api" role_templates.default_provider values. Modeled on
// migrations_corp_v16_test.go: freeze the DB one version below the new
// migration, seed legacy rows, run the full migration entry point, and assert
// the rows were repointed.

// legacyRoleTemplateDB freezes a DB at the last pre-V22 / pre-V5 state.
func legacyRoleTemplateDB(t *testing.T, list []Migration) *DB {
	t.Helper()
	db, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := applyMigrations(db.DB, list); err != nil {
		t.Fatalf("apply pre-migration versions: %v", err)
	}
	return db
}

func seedLegacyRoleTemplates(t *testing.T, db *DB, withCorpRow bool) {
	t.Helper()
	if withCorpRow {
		// Single-DB role_templates.corp_id references corps(id).
		mustExec(t, db, `INSERT INTO corps (id, name) VALUES ('c1','TestCorp')`)
	}
	mustExec(t, db, `INSERT INTO role_templates (id, corp_id, name, display_name, level, default_provider, default_model)
		VALUES ('rt1','c1','pm','产品经理','Manager','claude','claude-sonnet-4-5')`)
	mustExec(t, db, `INSERT INTO role_templates (id, corp_id, name, display_name, level, default_provider, default_model)
		VALUES ('rt2','c1','dev','工程师','IC','claude-api','claude-sonnet-4-5')`)
	// Control row: a non-legacy provider must be left untouched.
	mustExec(t, db, `INSERT INTO role_templates (id, corp_id, name, display_name, level, default_provider, default_model)
		VALUES ('rt3','c1','ops','运维','IC','openai','gpt-4o')`)
}

func assertRetiredRoleTemplateProviders(t *testing.T, db *DB) {
	t.Helper()
	for _, id := range []string{"rt1", "rt2"} {
		var provider string
		if err := db.QueryRow(`SELECT default_provider FROM role_templates WHERE id=?`, id).Scan(&provider); err != nil {
			t.Fatalf("role_template %s lost: %v", id, err)
		}
		if provider != "langchain" {
			t.Fatalf("role_template %s default_provider = %q, want %q", id, provider, "langchain")
		}
	}
	var provider string
	if err := db.QueryRow(`SELECT default_provider FROM role_templates WHERE id='rt3'`).Scan(&provider); err != nil {
		t.Fatalf("control role_template rt3 lost: %v", err)
	}
	if provider != "openai" {
		t.Fatalf("control role_template rt3 default_provider = %q, want %q (non-legacy values must not be touched)", provider, "openai")
	}
}

func TestSingleV22RetiresLegacyRoleTemplateProviders(t *testing.T) {
	db := legacyRoleTemplateDB(t, migrations[:21]) // versions 1..21
	seedLegacyRoleTemplates(t, db, true)
	if err := Migrate(db.DB); err != nil { // applies V22 only
		t.Fatalf("migrate to V22: %v", err)
	}
	assertRetiredRoleTemplateProviders(t, db)
}

func TestGlobalV5RetiresLegacyRoleTemplateProviders(t *testing.T) {
	db := legacyRoleTemplateDB(t, globalMigrations[:4]) // versions 1..4
	seedLegacyRoleTemplates(t, db, false)
	if err := MigrateGlobal(db.DB); err != nil { // applies V5 only
		t.Fatalf("migrate global to V5: %v", err)
	}
	assertRetiredRoleTemplateProviders(t, db)
}

// TestCorpMigrationsNeverTouchRoleTemplates guards the audit-critical
// constraint (DSN_47 C-1): corp databases have no role_templates table, so no
// corp migration may ever reference it — one that does would fail with
// "no such table" on every corp DB at startup.
func TestCorpMigrationsNeverTouchRoleTemplates(t *testing.T) {
	for _, m := range corpMigrations {
		if strings.Contains(m.SQL, "role_templates") {
			t.Fatalf("corp migration v%d references role_templates — the corp schema has no such table and the migration would break every corp DB", m.Version)
		}
	}
}
