package storage

import (
	"testing"
)

// DSN_40 §4.1: the mcp_services corp table.
func TestCorpV17McpServices(t *testing.T) {
	db, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := MigrateCorp(db.DB); err != nil {
		t.Fatal(err)
	}

	mustExec(t, db, `INSERT INTO mcp_services (id, corp_id, name, transport, command, url)
		VALUES ('m1','c1','github','stdio','npx','')`)

	if _, err := db.Exec(`INSERT INTO mcp_services (id, corp_id, name, transport) VALUES ('m2','c1','g2','bogus')`); err == nil {
		t.Fatal("transport CHECK should reject 'bogus'")
	}
	if _, err := db.Exec(`INSERT INTO mcp_services (id, corp_id, name, transport) VALUES ('m3','c1','github','http')`); err == nil {
		t.Fatal("UNIQUE(corp_id, name) should reject duplicate name")
	}

	var enabled int
	if err := db.QueryRow(`SELECT enabled FROM mcp_services WHERE id='m1'`).Scan(&enabled); err != nil || enabled != 1 {
		t.Fatalf("enabled default should be 1: %d err=%v", enabled, err)
	}
}
