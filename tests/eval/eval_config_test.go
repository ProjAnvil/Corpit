//go:build eval

package eval

import (
	"os"
	"testing"
)

// TestMigrateDirectProvider covers the DSN_46 backward-compatibility
// mapping from the retired direct provider names to langchain partners.
func TestMigrateDirectProvider(t *testing.T) {
	cases := []struct {
		name                string
		prov, partner       string
		wantProv, wantPartn string
	}{
		{"openai fills partner", "openai", "", "langchain", "openai"},
		{"gemini fills partner", "gemini", "", "langchain", "gemini"},
		{"ollama fills partner", "ollama", "", "langchain", "ollama"},
		{"explicit partner wins", "openai", "anthropic", "langchain", "anthropic"},
		{"langchain passthrough", "langchain", "openai", "langchain", "openai"},
		{"unknown passthrough", "claude", "", "claude", ""},
		{"empty passthrough", "", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotProv, gotPartner := migrateDirectProvider(tc.prov, tc.partner)
			if gotProv != tc.wantProv || gotPartner != tc.wantPartn {
				t.Errorf("migrateDirectProvider(%q, %q) = (%q, %q), want (%q, %q)",
					tc.prov, tc.partner, gotProv, gotPartner, tc.wantProv, tc.wantPartn)
			}
		})
	}
}

// TestApplyValuesMigratesDirectProviders verifies that .env values carrying
// pre-DSN_46 provider names are auto-migrated for both the global default
// and per-agent overrides.
func TestApplyValuesMigratesDirectProviders(t *testing.T) {
	c := &EvalConfig{AgentOverrides: make(map[string]AgentOverride)}
	c.applyValues(map[string]string{
		"EVAL_PROVIDER":             "openai",
		"EVAL_AGENT_ALICE_PROVIDER": "gemini",
		"EVAL_AGENT_BOB_PROVIDER":   "langchain",
		"EVAL_AGENT_BOB_PARTNER":    "anthropic",
	})

	if c.Provider != "langchain" || c.Partner != "openai" {
		t.Errorf("global: got provider=%q partner=%q, want langchain/openai", c.Provider, c.Partner)
	}
	alice := c.AgentOverrides["ALICE"]
	if alice.Provider != "langchain" || alice.Partner != "gemini" {
		t.Errorf("ALICE: got provider=%q partner=%q, want langchain/gemini", alice.Provider, alice.Partner)
	}
	bob := c.AgentOverrides["BOB"]
	if bob.Provider != "langchain" || bob.Partner != "anthropic" {
		t.Errorf("BOB: got provider=%q partner=%q, want langchain/anthropic (explicit partner must win)", bob.Provider, bob.Partner)
	}
}

// TestValidateRejectsNonLangChainProviders verifies the DSN_46 convergence:
// after auto-migration, only langchain (plus the test-facility exception of
// configs that never reach Validate, e.g. "scripted") is accepted.
func TestValidateRejectsNonLangChainProviders(t *testing.T) {
	c := &EvalConfig{
		Enabled:  true,
		Provider: "claude", // retired name — not covered by auto-migration
		Model:    "some-model",
	}
	if err := c.Validate(); err == nil {
		t.Fatal("Validate should reject retired provider names")
	}

	// The .env.example flow (openai, migrated at load time) must validate.
	c2 := &EvalConfig{Enabled: true, Provider: "openai", Model: "gpt-4o"}
	c2.Provider, c2.Partner = migrateDirectProvider(c2.Provider, c2.Partner)
	if err := c2.Validate(); err != nil {
		t.Fatalf("migrated openai config should validate: %v", err)
	}
}

// TestSetProviderEnvVars verifies the DSN_46 env-var contract: langchain is
// the only provider served; the openai partner additionally gets
// OPENAI_BASE_URL only when a base URL is configured.
func TestSetProviderEnvVars(t *testing.T) {
	unset := func() {
		os.Unsetenv("LANGCHAIN_API_KEY")
		os.Unsetenv("OPENAI_BASE_URL")
	}
	check := func(t *testing.T, key, want string) {
		t.Helper()
		if got := os.Getenv(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}

	t.Run("langchain openai partner with baseURL", func(t *testing.T) {
		unset()
		SetProviderEnvVars("langchain", "openai", "sk-test", "https://proxy.example/v1")
		check(t, "LANGCHAIN_API_KEY", "sk-test")
		check(t, "OPENAI_BASE_URL", "https://proxy.example/v1")
	})

	t.Run("langchain openai partner without baseURL", func(t *testing.T) {
		unset()
		SetProviderEnvVars("langchain", "openai", "sk-test", "")
		check(t, "LANGCHAIN_API_KEY", "sk-test")
		check(t, "OPENAI_BASE_URL", "")
	})

	t.Run("langchain anthropic partner leaves OPENAI_BASE_URL alone", func(t *testing.T) {
		unset()
		SetProviderEnvVars("langchain", "anthropic", "sk-test", "https://proxy.example/v1")
		check(t, "LANGCHAIN_API_KEY", "sk-test")
		check(t, "OPENAI_BASE_URL", "")
	})

	t.Run("scripted test-facility provider is a no-op", func(t *testing.T) {
		unset()
		SetProviderEnvVars("scripted", "", "sk-test", "https://proxy.example/v1")
		check(t, "LANGCHAIN_API_KEY", "")
		check(t, "OPENAI_BASE_URL", "")
	})

	t.Run("empty key is a no-op", func(t *testing.T) {
		unset()
		SetProviderEnvVars("langchain", "openai", "", "https://proxy.example/v1")
		check(t, "LANGCHAIN_API_KEY", "")
		check(t, "OPENAI_BASE_URL", "")
	})

	unset()
}
