package provider

import "strings"

// retiredModelAliases are the short model names only the Claude CLI
// resolved (via ~/.claude/settings.json). DSN_45 removed that engine, so
// these aliases can never resolve on any partner — an agent still carrying
// one fails every request with an upstream 400 ("supported API model names
// are …, but you passed sonnet"). They are treated as an EMPTY model
// everywhere (boot validation + the startup normalization pass), which
// lets the provider config's pinned model take over.
var retiredModelAliases = map[string]bool{
	"sonnet": true,
	"opus":   true,
	"haiku":  true,
}

// IsRetiredModelAlias reports whether the model id is one of the retired
// Claude CLI aliases (case-insensitive; surrounding whitespace trimmed).
func IsRetiredModelAlias(model string) bool {
	return retiredModelAliases[strings.ToLower(strings.TrimSpace(model))]
}
