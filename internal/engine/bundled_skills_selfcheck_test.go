package engine

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/skills"
)

// DSN_39 §5.1: every bundled skill must pass the AuthorizeAndFilter static
// checks (size limit + suspicious-instruction blacklist) so future additions
// cannot silently ship content that would be rejected — or worse, injected —
// at boot.
func TestBundledSkillsPassStaticChecks(t *testing.T) {
	list, err := skills.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 4 {
		t.Fatalf("want >=4 bundled skills, got %d", len(list))
	}
	for _, s := range list {
		if len(s.Content) > MaxSkillBytes {
			t.Errorf("%s: %d bytes exceeds MaxSkillBytes %d", s.Name, len(s.Content), MaxSkillBytes)
		}
		if p := sanitizeSkill(s.Content); p != "" {
			t.Errorf("%s: suspicious pattern %q", s.Name, p)
		}
	}
}
