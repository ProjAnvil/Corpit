package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExtractAllJSONObjects covers the tolerant JSON extraction path used by
// parseMonologueResult. These cases mirror the failure modes observed in the
// DSN_36 Batch E live eval (markdown-wrapped JSON, prose around JSON, braces
// inside string literals) plus the pure-JSON fast path to guard against
// regressions.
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
			got := extractAllJSONObjects(tc.raw)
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

	got := extractAllJSONObjects(raw)
	require.Len(t, got, 1)
	require.True(t, json.Valid([]byte(got[0])))
}

// TestParseMonologueResult_PureJSON ensures the fast path is unchanged.
func TestParseMonologueResult_PureJSON(t *testing.T) {
	t.Parallel()
	res, err := parseMonologueResult(`{"thinking":"t","action":"REPLY","reason":"r","content":"hi"}`)
	require.NoError(t, err)
	assert.Equal(t, "REPLY", res.Action)
	assert.Equal(t, "hi", res.Content)
	assert.Equal(t, "t", res.Thinking)
}

// TestParseMonologueResult_MarkdownWrapped reproduces the DSN_36 Batch E live
// eval failure: deepseek-v4-pro emits ```json ... ``` and the old parser
// returned "no valid JSON found in response", silencing real replies.
func TestParseMonologueResult_MarkdownWrapped(t *testing.T) {
	t.Parallel()
	raw := "Sure, here is my decision:\n```json\n" +
		`{"thinking":"relevant","action":"REPLY","reason":"matches expertise","content":"I can help!"}` +
		"\n```\n"
	res, err := parseMonologueResult(raw)
	require.NoError(t, err)
	assert.Equal(t, "REPLY", res.Action)
	assert.Equal(t, "I can help!", res.Content)
}

// TestParseMonologueResult_ProseAroundJSON reproduces the "extra text before
// and after JSON" failure mode.
func TestParseMonologueResult_ProseAroundJSON(t *testing.T) {
	t.Parallel()
	raw := "Here is my response:\n" +
		`{"action":"REPLY","content":"answer","reason":"r","thinking":"t"}` +
		"\nDone."
	res, err := parseMonologueResult(raw)
	require.NoError(t, err)
	assert.Equal(t, "REPLY", res.Action)
	assert.Equal(t, "answer", res.Content)
}

// TestParseMonologueResult_BracesInsideStringLiteral is the regression guard
// for the old regex `[^{}]*` which could not tolerate any brace characters
// anywhere inside the JSON payload.
func TestParseMonologueResult_BracesInsideStringLiteral(t *testing.T) {
	t.Parallel()
	raw := `{"thinking":"need map","action":"REPLY","reason":"code","content":"use map[string]int {"}`
	res, err := parseMonologueResult(raw)
	require.NoError(t, err)
	assert.Equal(t, "REPLY", res.Action)
	assert.Equal(t, "use map[string]int {", res.Content)
}

// TestParseMonologueResult_MultipleBlocksPicksFirstAndMerges ensures that when
// the LLM emits multiple JSON blocks, all REPLY contents are merged while the
// last block's action wins.
func TestParseMonologueResult_MultipleBlocksPicksFirstAndMerges(t *testing.T) {
	t.Parallel()
	raw := "```json\n" +
		`{"action":"REPLY","content":"first answer","reason":"r1","thinking":"t1"}` + "\n" +
		`{"action":"REPLY","content":"second answer","reason":"r2","thinking":"t2"}` +
		"\n```"
	res, err := parseMonologueResult(raw)
	require.NoError(t, err)
	assert.Equal(t, "REPLY", res.Action)
	assert.Contains(t, res.Content, "first answer")
	assert.Contains(t, res.Content, "second answer")
}

// TestParseMonologueResult_InvalidJSONStillErrors guards the contract that
// parser must surface an error (not silently produce an empty result) so the
// Deliberate fallback path can log the raw text and convert to SILENCE.
func TestParseMonologueResult_InvalidJSONStillErrors(t *testing.T) {
	t.Parallel()
	_, err := parseMonologueResult("totally not json at all {broken")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no valid JSON found")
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
}
