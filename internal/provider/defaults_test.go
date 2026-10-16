package provider

import "testing"

// DSN_47 §5.2: DefaultModelFor is the single source of truth for per-partner
// fallback model IDs. Seed data, ping fallbacks, DDL defaults and frontend
// hints must all derive from (or stay in sync with) this table.
func TestDefaultModelFor(t *testing.T) {
	tests := []struct {
		partner string
		want    string
	}{
		{PartnerAnthropic, "claude-sonnet-4-5"},
		{PartnerOpenAI, "gpt-4o"},
		{PartnerGemini, "gemini-2.5-flash"},
		{PartnerOllama, "llama3"},
		{"unknown", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := DefaultModelFor(tt.partner); got != tt.want {
			t.Errorf("DefaultModelFor(%q) = %q, want %q", tt.partner, got, tt.want)
		}
	}
}

// DefaultModels must cover exactly the known partners — no stale entries.
func TestDefaultModelsCoversAllPartners(t *testing.T) {
	for _, p := range []string{PartnerAnthropic, PartnerOpenAI, PartnerGemini, PartnerOllama} {
		if _, ok := DefaultModels[p]; !ok {
			t.Errorf("DefaultModels missing entry for partner %q", p)
		}
	}
	if len(DefaultModels) != 4 {
		t.Errorf("DefaultModels has %d entries, want 4", len(DefaultModels))
	}
}
