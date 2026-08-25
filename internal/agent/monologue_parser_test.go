package agent

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tolerant JSON extractor itself (extractAllJSONObjects and helpers) moved
// to the provider package (json_extract.go) when the decide→answer pipeline
// split gave the LangChain reply graph the same parsing need; its unit tests
// live in internal/provider/json_extract_test.go. The tests below cover the
// monologue-specific layer on top of it: parseMonologueResult's fast path,
// multi-block merge semantics and error contract.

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

// TestParseMonologueResult_UnknownActionNormalizesToSilence covers
// normalizeResult's fallback: any action other than REPLY/SILENCE (any case)
// is coerced to SILENCE so downstream switch logic never sees a third value.
func TestParseMonologueResult_UnknownActionNormalizesToSilence(t *testing.T) {
	t.Parallel()
	res, err := parseMonologueResult(`{"thinking":"t","action":"MAYBE","reason":"r"}`)
	require.NoError(t, err)
	assert.Equal(t, "SILENCE", res.Action)

	// Lowercase/whitespace variants of a known action normalize to canonical.
	res, err = parseMonologueResult(`{"action":"  reply  ","content":"hi"}`)
	require.NoError(t, err)
	assert.Equal(t, "REPLY", res.Action)
	assert.Equal(t, "hi", res.Content)
}

// TestParseMonologueResult_SkipsUnparseableBlocks covers the tolerant loop's
// continue branch: a block that is valid JSON but cannot unmarshal into
// MonologueResult (type mismatch) is skipped, and the remaining decision
// block still wins.
func TestParseMonologueResult_SkipsUnparseableBlocks(t *testing.T) {
	t.Parallel()
	raw := `{"action":123,"content":false}` + "\n" +
		`{"action":"REPLY","reason":"r","content":"recovered"}`
	res, err := parseMonologueResult(raw)
	require.NoError(t, err)
	assert.Equal(t, "REPLY", res.Action)
	assert.Equal(t, "recovered", res.Content)
}
