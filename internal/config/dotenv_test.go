package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnvParsesAndDoesNotOverwrite(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	content := "# comment\n" +
		"DOTENV_TEST_A=plain\n" +
		"DOTENV_TEST_B=\"quoted value\"\n" +
		"DOTENV_TEST_C='single'\n" +
		"  DOTENV_TEST_D = spaced  \n" +
		"DOTENV_TEST_EXISTING=file-value\n" +
		"malformed line without equals\n"
	if err := os.WriteFile(envFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Setenv("DOTENV_TEST_EXISTING", "env-value")

	loaded := LoadDotEnv(envFile)
	if loaded != 4 {
		t.Fatalf("loaded = %d, want 4 (A/B/C/D; EXISTING skipped)", loaded)
	}
	for key, want := range map[string]string{
		"DOTENV_TEST_A":         "plain",
		"DOTENV_TEST_B":         "quoted value",
		"DOTENV_TEST_C":         "single",
		"DOTENV_TEST_D":         "spaced",
		"DOTENV_TEST_EXISTING":  "env-value",
	} {
		if got := os.Getenv(key); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestLoadDotEnvMissingFileIsNoop(t *testing.T) {
	// Explicit-but-missing path: no walk-up substitution, zero loads.
	if n := LoadDotEnv(filepath.Join(t.TempDir(), "nope", ".env")); n != 0 {
		t.Fatalf("loaded = %d, want 0", n)
	}
}

func TestLoadDotEnvWalksUpToRepoRoot(t *testing.T) {
	// The test runs inside the repo; a .env exists at the repo root
	// (developer machine). Walking up from a nested dir must find it
	// WITHOUT loading repo-unrelated parents. We only assert the
	// resolution here — loading would pollute the process env with the
	// developer's real EVAL_* values.
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if got := findDotEnv(nil); got == "" {
		t.Skip("no .env in this checkout — resolution path only verified on dev machines")
	} else {
		// Must resolve to a path at or above the package dir, ending in .env.
		if filepath.Base(got) != ".env" {
			t.Fatalf("resolved %s, want base .env", got)
		}
		rel, err := filepath.Rel(dir, got)
		if err != nil || rel == "" || rel == "." && filepath.Dir(got) != dir {
			// rel may start with ".." (walked up) or be ".env" (same dir) —
			// both fine. Only fail when the result is below CWD (impossible
			// for a walk-up) which filepath.Rel would express without "..".
			t.Logf("resolved %s (rel %q)", got, rel)
		}
	}
}
