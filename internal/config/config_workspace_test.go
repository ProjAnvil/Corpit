package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseCorpWorkspaceConfig(t *testing.T) {
	cases := []struct {
		name string
		blob string
		want string
	}{
		{"empty blob", "", ""},
		{"no workspace key", `{"memory_engine":{"type":"ladym"}}`, ""},
		{"scoped", `{"memory_engine":{"type":"ladym"},"workspace":{"scope":"src"}}`, "src"},
		{"workspace only", `{"workspace":{"scope":"docs"}}`, "docs"},
		{"empty scope", `{"workspace":{"scope":""}}`, ""},
		{"malformed json", `{"workspace":`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ParseCorpWorkspaceConfig(tc.blob).Scope)
		})
	}
}
