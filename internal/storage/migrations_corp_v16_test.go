package storage

import (
	"testing"
)

// corpV16OldDB builds a corp DB frozen at V16 and seeds skill-registry rows so
// the V17 rebuild (ddlCorpV16) can be verified against real data (DSN_39 §4).
func corpV16OldDB(t *testing.T) *DB {
	t.Helper()
	db, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := applyMigrations(db.DB, corpMigrations[:16]); err != nil { // versions 1..16
		t.Fatalf("apply pre-V17 migrations: %v", err)
	}
	corpV16Seed(t, db)
	return db
}

func corpV16Seed(t *testing.T, db *DB) {
	t.Helper()
	// Corp-schema DBs have no corps table (corp_id columns carry no FK).
	corpV16Exec(t, db, `INSERT INTO agents (id, corp_id, name, role, level, model, config)
		VALUES ('a1','c1','Diana','产品经理','Manager','sonnet','{}')`)
	corpV16Exec(t, db, `INSERT INTO skills (id, corp_id, name, source, description, content_hash)
		VALUES ('s1','c1','old-skill','workspace','desc','hash1')`)
	corpV16Exec(t, db, `INSERT INTO agent_skills (id, agent_id, skill_id, granted_by)
		VALUES ('g1','a1','s1','human')`)
}

func corpV16Exec(t *testing.T, db *DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
}

func TestCorpV16RebuildPreservesRows(t *testing.T) {
	db := corpV16OldDB(t)
	if err := MigrateCorp(db.DB); err != nil { // applies V17 only
		t.Fatalf("migrate to V17: %v", err)
	}

	var name, source, hash string
	err := db.QueryRow(`SELECT name, source, COALESCE(content_hash,'') FROM skills WHERE id='s1'`).
		Scan(&name, &source, &hash)
	if err != nil {
		t.Fatalf("skills row lost after rebuild: %v", err)
	}
	if name != "old-skill" || source != "workspace" || hash != "hash1" {
		t.Fatalf("skills row corrupted: name=%s source=%s hash=%s", name, source, hash)
	}

	var grantedBy string
	var pinned int
	if err := db.QueryRow(`SELECT granted_by, pinned FROM agent_skills WHERE id='g1'`).Scan(&grantedBy, &pinned); err != nil {
		t.Fatalf("agent_skills row lost or pinned column missing: %v", err)
	}
	if grantedBy != "human" || pinned != 0 {
		t.Fatalf("unexpected grant row: granted_by=%s pinned=%d", grantedBy, pinned)
	}

	// The renamed-then-dropped old table must not linger, and the source index
	// must exist on the NEW table (rename carries indexes along, so the index
	// has to be (re)created after the old table is dropped).
	var cnt int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='skills_old_v13'`).Scan(&cnt); err != nil || cnt != 0 {
		t.Fatalf("skills_old_v13 still present: cnt=%d err=%v", cnt, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_skills_source' AND tbl_name='skills'`).Scan(&cnt); err != nil || cnt != 1 {
		t.Fatalf("idx_skills_source missing on rebuilt skills: cnt=%d err=%v", cnt, err)
	}
}

func TestCorpV16CheckAllowsBundled(t *testing.T) {
	db, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := MigrateCorp(db.DB); err != nil {
		t.Fatal(err)
	}
	corpV16Exec(t, db, `INSERT INTO skills (id, corp_id, name, source) VALUES ('b1','c1','divergent-thinking','bundled')`)
	if _, err := db.Exec(`INSERT INTO skills (id, corp_id, name, source) VALUES ('b2','c1','x','bogus')`); err == nil {
		t.Fatal("CHECK should reject source='bogus'")
	}
}
