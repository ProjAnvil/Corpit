package repository

import (
	"strings"
	"unicode"
)

// ftsSafeToken quotes an FTS5 MATCH token when it contains characters that
// the FTS5 query grammar treats specially ('-', ':', '"', parentheses, ...).
//
// modernc.org/sqlite ≥ v1.56 (upgraded via the LadyM dependency, DSN_38)
// rejects bare tokens containing '-' with "no such column" — the parser reads
// them as column-filter syntax. Quoting turns such tokens into literal
// phrases so the tokenizer sees the raw bytes. Tokens made solely of
// letters/digits/underscore (latin or CJK) pass through unquoted, preserving
// the implicit-AND multi-token behaviour of bare queries.
func ftsSafeToken(tok string) string {
	for _, r := range tok {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			continue
		}
		return `"` + strings.ReplaceAll(tok, `"`, `""`) + `"`
	}
	return tok
}

// ftsMatchExpr converts a raw user query into a safe FTS5 MATCH expression,
// term by term. Returns "" when the query has no terms (callers should
// short-circuit: an empty MATCH string is an FTS5 syntax error).
func ftsMatchExpr(query string) string {
	terms := strings.Fields(query)
	out := make([]string, 0, len(terms))
	for _, t := range terms {
		out = append(out, ftsSafeToken(t))
	}
	return strings.Join(out, " ")
}
