package storage

import (
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/provider"
)

// DSN_47 §5.2: historical migration DDL defaults must match the single
// constant table in internal/provider. These DDL literals only affect
// newly-created databases (already-migrated DBs skip by version number),
// so they are safe to align retroactively. This test guards the
// cross-package consistency.
func TestMigrationDDLDefaultsAligned(t *testing.T) {
	tests := []struct {
		name string
		ddl  string
		want string
	}{
		{"ddlV1 agents.provider", ddlV1, "provider      TEXT NOT NULL DEFAULT 'langchain'"},
		{"ddlCorpV1 agents.provider", ddlCorpV1, "provider      TEXT NOT NULL DEFAULT 'langchain'"},
		{"ddlV3 role_templates.default_provider", ddlV3, "default_provider       TEXT NOT NULL DEFAULT 'langchain'"},
		{"ddlGlobalV1 role_templates.default_provider", ddlGlobalV1, "default_provider       TEXT NOT NULL DEFAULT 'langchain'"},
		{"ddlV3 role_templates.default_model", ddlV3, "default_model          TEXT NOT NULL DEFAULT 'claude-sonnet-4-5'"},
		{"ddlGlobalV1 role_templates.default_model", ddlGlobalV1, "default_model          TEXT NOT NULL DEFAULT 'claude-sonnet-4-5'"},
	}
	for _, tt := range tests {
		if !strings.Contains(tt.ddl, tt.want) {
			t.Errorf("%s: DDL does not contain %q", tt.name, tt.want)
		}
	}

	// The DDL default_model literal must equal the provider constant table's
	// anthropic entry — the cross-language/cross-layer sync guard.
	if got := provider.DefaultModelFor(provider.PartnerAnthropic); got != "claude-sonnet-4-5" {
		t.Errorf("provider.DefaultModelFor(PartnerAnthropic) = %q, want %q", got, "claude-sonnet-4-5")
	}

	// Legacy defaults must be fully retired from the DDL.
	for _, legacy := range []string{"DEFAULT 'claude'", "claude-sonnet-4-20250514"} {
		for _, tt := range tests {
			if strings.Contains(tt.ddl, legacy) {
				t.Errorf("%s: DDL still contains legacy default %q", tt.name, legacy)
			}
		}
	}
}
