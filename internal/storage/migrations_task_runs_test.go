package storage

import "testing"

// corp V22 / single V26 add task_runs (background work-cycle attempts). An
// existing corp DB frozen at V21 must gain the table on upgrade, with its
// status CHECK and the task foreign key enforced.

func TestCorpV22AddsTaskRunsToExistingCorpDB(t *testing.T) {
	db := legacyProviderConfigDB(t, corpMigrations[:21]) // versions 1..21
	mustExec(t, db, `INSERT INTO tasks (id, corp_id, title, created_by, status) VALUES ('t1','c1','T','human','assigned')`)

	if err := MigrateCorp(db.DB); err != nil {
		t.Fatalf("MigrateCorp: %v", err)
	}

	mustExec(t, db, `INSERT INTO task_runs (id, task_id, agent_id) VALUES ('r1','t1','a1')`)
	var status string
	if err := db.QueryRow(`SELECT status FROM task_runs WHERE id='r1'`).Scan(&status); err != nil {
		t.Fatalf("read task run: %v", err)
	}
	if status != "running" {
		t.Fatalf("default status = %q, want running", status)
	}

	if _, err := db.Exec(`INSERT INTO task_runs (id, task_id, agent_id, status) VALUES ('r2','t1','a1','bogus')`); err == nil {
		t.Fatal("status CHECK must reject unknown run states")
	}
	if _, err := db.Exec(`INSERT INTO task_runs (id, task_id, agent_id) VALUES ('r3','missing','a1')`); err == nil {
		t.Fatal("task_id foreign key must reject runs of unknown tasks")
	}
}

func TestSingleV26AddsTaskRuns(t *testing.T) {
	db := legacyProviderConfigDB(t, migrations[:25]) // versions 1..25
	if err := Migrate(db.DB); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='task_runs'`).Scan(&n); err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	if n != 1 {
		t.Fatal("single-DB chain must create task_runs")
	}
}
