package storage

import (
	"strings"
	"testing"
)

// DSN_47 §5.2.1 (task 10): single-DB V23 / global V6 strip the retired
// "model" key from provider_configs.config — provider profiles carry
// credentials only (decision 9.2). Corp DBs have no provider_configs table,
// so corpMigrations stays untouched. Modeled on migrations_v22_test.go.

// legacyProviderConfigDB freezes a DB at the last pre-V23 / pre-V6 state.
func legacyProviderConfigDB(t *testing.T, list []Migration) *DB {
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

func seedLegacyProviderConfigs(t *testing.T, db *DB) {
	t.Helper()
	mustExec(t, db, `INSERT INTO provider_configs (id, name, type, config, enabled) VALUES
		('pc1','langchain-anthropic','langchain','{"model":"claude-3-opus","partner":"anthropic","base_url":"https://x"}',1)`)
	mustExec(t, db, `INSERT INTO provider_configs (id, name, type, config, enabled) VALUES
		('pc2','langchain-ollama','langchain','{"model":"llama3","partner":"ollama"}',1)`)
	// Control row: no model key — must be left byte-identical.
	mustExec(t, db, `INSERT INTO provider_configs (id, name, type, config, enabled) VALUES
		('pc3','langchain-openai','langchain','{"partner":"openai"}',1)`)
	// Control row: invalid JSON — must not crash the migration.
	mustExec(t, db, `INSERT INTO provider_configs (id, name, type, config, enabled) VALUES
		('pc4','broken','langchain','{not json',1)`)
}

func assertStrippedProviderConfigs(t *testing.T, db *DB) {
	t.Helper()
	for id, want := range map[string]string{
		"pc1": `{"partner":"anthropic","base_url":"https://x"}`,
		"pc2": `{"partner":"ollama"}`,
		"pc3": `{"partner":"openai"}`,
		"pc4": `{not json`,
	} {
		var config string
		if err := db.QueryRow(`SELECT config FROM provider_configs WHERE id=?`, id).Scan(&config); err != nil {
			t.Fatalf("provider_config %s lost: %v", id, err)
		}
		if config != want {
			t.Fatalf("provider_config %s config = %s, want %s", id, config, want)
		}
	}
}

func TestSingleV23StripsRetiredProviderModelKey(t *testing.T) {
	db := legacyProviderConfigDB(t, migrations[:22]) // versions 1..22
	seedLegacyProviderConfigs(t, db)
	if err := Migrate(db.DB); err != nil { // applies V23 only
		t.Fatalf("migrate to V23: %v", err)
	}
	assertStrippedProviderConfigs(t, db)
}

func TestGlobalV6StripsRetiredProviderModelKey(t *testing.T) {
	db := legacyProviderConfigDB(t, globalMigrations[:5]) // versions 1..5
	seedLegacyProviderConfigs(t, db)
	if err := MigrateGlobal(db.DB); err != nil { // applies V6 only
		t.Fatalf("migrate global to V6: %v", err)
	}
	assertStrippedProviderConfigs(t, db)
}

// TestCorpMigrationsNeverTouchProviderConfigs guards the constraint that corp
// databases have no provider_configs table (DSN_47 task 10): a corp migration
// referencing it would fail with "no such table" on every corp DB at startup.
func TestCorpMigrationsNeverTouchProviderConfigs(t *testing.T) {
	for _, m := range corpMigrations {
		if strings.Contains(m.SQL, "provider_configs") {
			t.Fatalf("corp migration v%d references provider_configs — the corp schema has no such table and the migration would break every corp DB", m.Version)
		}
	}
}
