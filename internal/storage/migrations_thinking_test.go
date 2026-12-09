package storage

import (
	"testing"
)

// TestDecisionThinkingTextMigration proves the corp and full-schema chains
// both add the thinking_text column and the created_at sort index. A missing
// column would make DecisionRecordRepo.Create fail on every decide-stage
// verdict after an upgrade.
func TestDecisionThinkingTextMigration(t *testing.T) {
	for _, tc := range []struct {
		name string
		migs []Migration
	}{
		{name: "full schema", migs: migrations},
		{name: "corp schema", migs: corpMigrations},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := OpenMemory()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })

			// Freeze one version below the thinking-text migration, then
			// confirm the column is absent so a misplaced registration cannot
			// pass silently. Later migrations (e.g. the phase drop) are not
			// relevant to this column.
			cut := len(tc.migs) - 1
			for i, m := range tc.migs {
				if m.SQL == ddlCorpV25 {
					cut = i
					break
				}
			}
			if err := applyMigrations(db.DB, tc.migs[:cut]); err != nil {
				t.Fatalf("apply pre-migration versions: %v", err)
			}
			if hasThinkingTextColumn(t, db) {
				t.Fatal("thinking_text must not exist before the newest migration")
			}

			if err := applyMigrations(db.DB, tc.migs); err != nil {
				t.Fatalf("apply full migration chain: %v", err)
			}
			if !hasThinkingTextColumn(t, db) {
				t.Fatal("thinking_text column missing after migration")
			}
			if !hasCreatedAtIndex(t, db) {
				t.Fatal("idx_decision_records_created missing after migration")
			}
		})
	}
}

func hasThinkingTextColumn(t *testing.T, db *DB) bool {
	t.Helper()
	rows, err := db.DB.Query(`PRAGMA table_info(decision_records)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		if name == "thinking_text" {
			return true
		}
	}
	return false
}

func hasCreatedAtIndex(t *testing.T, db *DB) bool {
	t.Helper()
	var count int
	if err := db.DB.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_decision_records_created'`,
	).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count > 0
}
