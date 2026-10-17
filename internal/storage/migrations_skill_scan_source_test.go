package storage

import (
	"strings"
	"testing"
)

// DSN_47 T32 (§9.4): scheduler_configs gains skill_scan_source (the persisted
// external skill scan directory). Registered as corp V21 and single-DB V24 —
// the global DB has no scheduler_configs table.

// preMigrationDB freezes a DB just below the target version.
func preMigrationDB(t *testing.T, list []Migration) *DB {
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

func assertSkillScanSourceColumn(t *testing.T, db *DB) {
	t.Helper()
	// scheduler_configs.corp_id is UNIQUE — each probe row uses its own corp.
	// (Corp DBs have no corps table and no FK; single-DB callers seed corps
	// c1/c2 themselves.)
	mustExec(t, db, `INSERT INTO scheduler_configs (id, corp_id) VALUES ('ssc1','c1')`)
	var v string
	if err := db.QueryRow(`SELECT skill_scan_source FROM scheduler_configs WHERE id='ssc1'`).Scan(&v); err != nil {
		t.Fatalf("existing row missing skill_scan_source column: %v", err)
	}
	if v != "" {
		t.Fatalf("existing row skill_scan_source = %q, want default ''", v)
	}
	// Fresh row: column default applies.
	mustExec(t, db, `INSERT INTO scheduler_configs (id, corp_id) VALUES ('ssc2','c2')`)
	if err := db.QueryRow(`SELECT skill_scan_source FROM scheduler_configs WHERE id='ssc2'`).Scan(&v); err != nil {
		t.Fatalf("fresh row missing skill_scan_source column: %v", err)
	}
	if v != "" {
		t.Fatalf("fresh row skill_scan_source = %q, want default ''", v)
	}
}

func TestSingleV24AddsSkillScanSource(t *testing.T) {
	db := preMigrationDB(t, migrations[:23]) // versions 1..23
	mustExec(t, db, `INSERT INTO corps (id, name) VALUES ('c0','ScanCorp0'),('c1','ScanCorp1'),('c2','ScanCorp2')`)
	mustExec(t, db, `INSERT INTO scheduler_configs (id, corp_id) VALUES ('ssc0','c0')`)
	if err := Migrate(db.DB); err != nil { // applies V24 only
		t.Fatalf("migrate to V24: %v", err)
	}
	// The pre-V24 row must carry the default.
	var v string
	if err := db.QueryRow(`SELECT skill_scan_source FROM scheduler_configs WHERE id='ssc0'`).Scan(&v); err != nil {
		t.Fatalf("pre-V24 row missing skill_scan_source: %v", err)
	}
	if v != "" {
		t.Fatalf("pre-V24 row skill_scan_source = %q, want ''", v)
	}
	assertSkillScanSourceColumn(t, db)
}

func TestCorpV21AddsSkillScanSource(t *testing.T) {
	db := preMigrationDB(t, corpMigrations[:20]) // versions 1..20
	mustExec(t, db, `INSERT INTO scheduler_configs (id, corp_id) VALUES ('ssc0','c0')`)
	if err := MigrateCorp(db.DB); err != nil { // applies V21 only
		t.Fatalf("migrate corp to V21: %v", err)
	}
	var v string
	if err := db.QueryRow(`SELECT skill_scan_source FROM scheduler_configs WHERE id='ssc0'`).Scan(&v); err != nil {
		t.Fatalf("pre-V21 row missing skill_scan_source: %v", err)
	}
	if v != "" {
		t.Fatalf("pre-V21 row skill_scan_source = %q, want ''", v)
	}
	assertSkillScanSourceColumn(t, db)
}

// TestGlobalMigrationsNeverTouchSchedulerConfigs guards the constraint that
// the global DB has no scheduler_configs table (DSN_47 T32): a global
// migration referencing it would fail with "no such table" on every global DB.
func TestGlobalMigrationsNeverTouchSchedulerConfigs(t *testing.T) {
	for _, m := range globalMigrations {
		if strings.Contains(m.SQL, "scheduler_configs") {
			t.Fatalf("global migration v%d references scheduler_configs — the global schema has no such table", m.Version)
		}
	}
}
