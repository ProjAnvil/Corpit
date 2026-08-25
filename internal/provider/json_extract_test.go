package provider

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExtractAllJSONObjects covers the tolerant JSON extraction path shared by
// the legacy monologue parser (package agent) and the LangChain reply graph's
// decide stage. These cases mirror the failure modes observed in the DSN_36
// Batch E live eval (markdown-wrapped JSON, prose around JSON, braces inside
// string literals) plus the pure-JSON fast path to guard against regressions.
// (Moved from internal/agent/monologue_parser_test.go when the extractor moved
// to the provider package.)
func TestExtractAllJSONObjects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want []string // expected extracted JSON objects (raw substrings)
	}{
		{
			name: "pure JSON fast path",
			raw:  `{"action":"REPLY","content":"hi"}`,
			want: []string{`{"action":"REPLY","content":"hi"}`},
		},
		{
			name: "markdown json fence",
			raw:  "```json\n" + `{"action":"REPLY","content":"hi","reason":"r"}` + "\n```",
			want: []string{`{"action":"REPLY","content":"hi","reason":"r"}`},
		},
		{
			name: "markdown bare fence",
			raw:  "```\n" + `{"action":"SILENCE"}` + "\n```",
			want: []string{`{"action":"SILENCE"}`},
		},
		{
			name: "markdown fence wrapped in prose",
			raw:  "Here is my response:\n```json\n" + `{"action":"REPLY","content":"hi"}` + "\n```\nDone.",
			want: []string{`{"action":"REPLY","content":"hi"}`},
		},
		{
			name: "prose before and after JSON",
			raw:  "Here is my response:\n" + `{"action":"REPLY","content":"hi","reason":"r"}` + "\nDone.",
			want: []string{`{"action":"REPLY","content":"hi","reason":"r"}`},
		},
		{
			// The killer case from live eval: the content field literally
			// contains a Go map literal with `{` — old regex `[^{}]*` failed.
			name: "string literal containing opening brace",
			raw:  `{"action":"REPLY","content":"use map[string]int {"}`,
			want: []string{`{"action":"REPLY","content":"use map[string]int {"}`},
		},
		{
			name: "string literal containing closing brace",
			raw:  `{"action":"REPLY","content":"function() { return 42; }"}`,
			want: []string{`{"action":"REPLY","content":"function() { return 42; }"}`},
		},
		{
			name: "nested object inside value",
			raw:  `{"action":"REPLY","meta":{"nested":{"deep":1}}}`,
			want: []string{`{"action":"REPLY","meta":{"nested":{"deep":1}}}`},
		},
		{
			name: "escaped quote inside string does not break scan",
			raw:  `{"action":"REPLY","content":"she said \"hi {x}\""}`,
			want: []string{`{"action":"REPLY","content":"she said \"hi {x}\""}`},
		},
		{
			name: "multiple JSON blocks returns all",
			raw: `{"action":"REPLY","content":"first"}` + "\n" +
				`{"action":"SILENCE","reason":"second"}`,
			want: []string{
				`{"action":"REPLY","content":"first"}`,
				`{"action":"SILENCE","reason":"second"}`,
			},
		},
		{
			name: "markdown fence with two inner JSON blocks",
			raw: "```json\n" +
				`{"action":"REPLY","content":"one"}` + "\n" +
				`{"action":"REPLY","content":"two"}` + "\n```",
			want: []string{
				`{"action":"REPLY","content":"one"}`,
				`{"action":"REPLY","content":"two"}`,
			},
		},
		{
			name: "invalid JSON returns no blocks",
			raw:  "no json here at all",
			want: nil,
		},
		{
			name: "unbalanced brace returns no blocks",
			raw:  `{"action":"REPLY","content":"missing closer`,
			want: nil,
		},
		{
			name: "balanced but invalid inner skipped returns valid one",
			raw:  `{not json}` + "\n" + `{"action":"REPLY","content":"ok"}`,
			want: []string{`{"action":"REPLY","content":"ok"}`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ExtractAllJSONObjects(tc.raw)
			assert.Equal(t, tc.want, got)

			// Every returned block must actually validate as JSON, otherwise
			// callers would re-introduce the original parse-failure bug.
			for _, b := range got {
				assert.True(t, json.Valid([]byte(b)), "extracted block must be valid JSON: %q", b)
			}
		})
	}
}

// TestExtractAllJSONObjects_LargeNestedObject ensures the brace-matching scan
// does not blow up on large payloads (the production eval exercises this path
// with 10 KB content fields).
func TestExtractAllJSONObjects_LargeNestedObject(t *testing.T) {
	t.Parallel()

	longValue := strings.Repeat("x", 5000)
	raw := "prologue\n```json\n" +
		`{"action":"REPLY","content":"` + longValue + `","meta":{"k":"v"}}` +
		"\n```\nepilogue"

	got := ExtractAllJSONObjects(raw)
	require.Len(t, got, 1)
	require.True(t, json.Valid([]byte(got[0])))
}

// TestFindBalancedBrace is a focused unit test for the brace matcher.
func TestFindBalancedBrace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		s    string
		open int
		want int
		ok   bool
	}{
		{name: "empty object", s: `{}`, open: 0, want: 1, ok: true},
		{name: "nested", s: `{"a":{"b":1}}`, open: 0, want: 12, ok: true},
		{name: "brace in string ignored", s: `{"a":"{"}`, open: 0, want: 8, ok: true},
		{name: "escaped quote keeps string open", s: `{"a":"\"{"}`, open: 0, want: 10, ok: true},
		{name: "unbalanced returns false", s: `{`, open: 0, want: -1, ok: false},
		{name: "escaped backslash before brace in string", s: `{"a":"\\{","b":1}`, open: 0, want: 16, ok: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := findBalancedBrace(tc.s, tc.open)
			assert.Equal(t, tc.ok, ok)
			if tc.ok {
				assert.Equal(t, tc.want, got)
			}
		})
	}
}

// TestStripMarkdownFence covers fence stripping in isolation.
func TestStripMarkdownFence(t *testing.T) {
	t.Parallel()

	t.Run("json fence", func(t *testing.T) {
		t.Parallel()
		raw := "```json\n" + `{"a":1}` + "\n```"
		got, ok := stripMarkdownFence(raw)
		assert.True(t, ok)
		assert.Equal(t, `{"a":1}`, strings.TrimSpace(got))
	})

	t.Run("bare fence", func(t *testing.T) {
		t.Parallel()
		raw := "```\n" + `{"a":1}` + "\n```"
		got, ok := stripMarkdownFence(raw)
		assert.True(t, ok)
		assert.Equal(t, `{"a":1}`, strings.TrimSpace(got))
	})

	t.Run("no fence returns false", func(t *testing.T) {
		t.Parallel()
		_, ok := stripMarkdownFence(`{"a":1}`)
		assert.False(t, ok)
	})

	t.Run("no closing fence returns false", func(t *testing.T) {
		t.Parallel()
		_, ok := stripMarkdownFence("```json\n" + `{"a":1}`)
		assert.False(t, ok)
	})

	t.Run("inner code span treated as fence content", func(t *testing.T) {
		t.Parallel()
		raw := "```json\n" + `{"a":"` + "```" + `"}` + "\n```"
		got, ok := stripMarkdownFence(raw)
		assert.True(t, ok)
		// The inner ``` is preserved because we strip via the LAST ``` index.
		assert.Contains(t, got, "```")
	})

	t.Run("fence marker without newline returns false", func(t *testing.T) {
		t.Parallel()
		// A lone fence marker (no opening line break) is not a fence.
		_, ok := stripMarkdownFence("```")
		assert.False(t, ok)
	})

	t.Run("language tag containing backticks returns false", func(t *testing.T) {
		t.Parallel()
		// The opening line must not itself contain another fence marker —
		// that shape is ambiguous, so stripping is refused.
		_, ok := stripMarkdownFence("``````\n" + `{"a":1}` + "\n```")
		assert.False(t, ok)
	})

	t.Run("unterminated fence returns false", func(t *testing.T) {
		t.Parallel()
		_, ok := stripMarkdownFence("```\n" + `{"a":1}`)
		assert.False(t, ok)
	})
}
