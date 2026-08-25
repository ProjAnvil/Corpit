package provider

import (
	"encoding/json"
	"fmt"
	"strings"
)

// This file is the shared home of the tolerant LLM-JSON extractor. It used to
// live in internal/agent (monologue_parser.go) serving only the inner
// monologue; the decide→answer pipeline split moved it here because BOTH the
// legacy InnerMonologue (package agent) and the LangChain fixed graph's decide
// node (package provider, langchain_graph.go) parse the same loosely-formatted
// LLM JSON, and the provider package is the lowest common dependency.

// ExtractAllJSONObjects extracts all top-level JSON object substrings from raw.
// Each returned substring is a syntactically valid JSON object (passes
// json.Valid). It tolerates real-world LLM output, including:
//
//   - Pure JSON input (fast path)
//   - Markdown code-fenced JSON (```json ... ``` or ``` ... ```)
//   - JSON surrounded by extra prose text
//   - String literals containing { } characters (e.g. code snippets in content)
//
// Returns an empty slice when no valid JSON object can be extracted.
func ExtractAllJSONObjects(raw string) []string {
	raw = strings.TrimSpace(raw)

	// Fast path: entire input is a single JSON object.
	if json.Valid([]byte(raw)) {
		return []string{raw}
	}

	// Strip a single markdown code fence wrapping the whole payload.
	if inner, ok := stripMarkdownFence(raw); ok {
		inner = strings.TrimSpace(inner)
		if json.Valid([]byte(inner)) {
			return []string{inner}
		}
		// Continue scanning the de-fenced body so callers still benefit
		// from brace matching when the fence wraps mixed prose + JSON.
		raw = inner
	}

	// Brace-matching scan: find all balanced {...} substrings.
	var results []string
	for i := 0; i < len(raw); {
		idx := strings.IndexByte(raw[i:], '{')
		if idx < 0 {
			break
		}
		start := i + idx
		end, ok := findBalancedBrace(raw, start)
		if !ok {
			// No closer for this opener — further scan is pointless.
			break
		}
		candidate := raw[start : end+1]
		if json.Valid([]byte(candidate)) {
			results = append(results, candidate)
			i = end + 1
		} else {
			// Balanced but not valid JSON (e.g. JS object literal). Skip
			// past the opener and keep scanning for the next block.
			i = start + 1
		}
	}
	return results
}

// findBalancedBrace returns the index of the closing '}' that balances the
// opening '{' at position open. Braces inside JSON string literals (text
// between unescaped '"') and escape sequences are ignored so that strings
// containing braces do not corrupt the depth counter.
//
// Returns (-1, false) when the opener is unbalanced.
func findBalancedBrace(s string, open int) (int, bool) {
	depth := 0
	inString := false
	escaped := false
	for i := open; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inString {
			switch c {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return -1, false
}

// stripMarkdownFence strips a single markdown code fence wrapping the whole
// payload. Supports the ```json ... ``` and ``` ... ``` forms. Returns the
// inner content and true when a fence was stripped; otherwise returns the
// original string and false.
func stripMarkdownFence(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "```") {
		return raw, false
	}
	nl := strings.IndexByte(trimmed, '\n')
	if nl < 0 {
		return raw, false
	}
	openLine := trimmed[:nl]
	// openLine looks like "```json" — validate the language tag (if any)
	// is not itself another fence marker.
	lang := strings.TrimSpace(strings.TrimPrefix(openLine, "```"))
	if strings.Contains(lang, "```") {
		return raw, false
	}
	body := trimmed[nl+1:]
	closeIdx := strings.LastIndex(body, "```")
	if closeIdx < 0 {
		return raw, false
	}
	return body[:closeIdx], true
}

// ErrNoJSON is the sentinel returned by decision/monologue parsers when the
// LLM response contains no extractable JSON object. Callers treat it as a
// degrade-to-SILENCE signal, never as a pipeline failure.
var ErrNoJSON = fmt.Errorf("no valid JSON found in response")
