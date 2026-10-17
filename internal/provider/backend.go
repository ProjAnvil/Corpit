package provider

import "fmt"

// AgentBackend identifies a first-class agent execution backend — the
// implementation path an agent's reasoning loop runs on. This is a
// user-facing concept (exposed via corp AI settings and the management API);
// it is deliberately decoupled from the registry provider name so the
// internal wiring can evolve without breaking stored settings.
type AgentBackend string

// Supported agent backends.
const (
	// BackendLangChain runs agents through the in-process langchain-golang
	// engine (registry provider "langchain") against a configurable partner
	// (anthropic / openai / ollama).
	//
	// It is the only backend: the Claude Agent SDK subprocess engine was
	// removed (DSN_45) so Corpit runs exclusively on projanvil's own
	// langchain-golang stack. The AgentBackend indirection is kept because it
	// is a persisted, user-facing setting — a second backend can be added
	// without another migration.
	BackendLangChain AgentBackend = "langchain"
)

// BackendInfo describes an agent backend for API/UI listing purposes.
type BackendInfo struct {
	ID          AgentBackend `json:"id"`
	DisplayName string       `json:"display_name"`
	Description string       `json:"description"`
	// RequiresCLI is true when the backend shells out to an external CLI
	// (claude_sdk → claude CLI) and false for in-process backends.
	RequiresCLI bool `json:"requires_cli"`
	// Partners lists the partner IDs a backend supports (langchain only);
	// empty for single-partner backends.
	Partners []string `json:"partners,omitempty"`
}

// ListBackends returns metadata for every supported agent backend.
func ListBackends() []BackendInfo {
	return []BackendInfo{
		{
			ID:          BackendLangChain,
			DisplayName: "LangChain",
			Description: "Runs agents through the in-process langchain-golang engine against a configurable partner API.",
			RequiresCLI: false,
			Partners:    []string{PartnerAnthropic, PartnerOpenAI, PartnerOllama, PartnerGemini},
		},
	}
}

// MapBackendToProvider maps a user-facing agent backend to the internal
// registry provider name used by Registry.Create. Returns an error for
// unknown backends.
func MapBackendToProvider(b AgentBackend) (string, error) {
	switch b {
	case BackendLangChain:
		return "langchain", nil
	default:
		return "", fmt.Errorf("unknown agent backend: %q", string(b))
	}
}

// ProviderBackend is the reverse of MapBackendToProvider: it maps a registry
// provider name back to its agent backend. Direct-API providers (openai,
// gemini, ollama) are not agent backends and return ("", false).
func ProviderBackend(providerName string) (AgentBackend, bool) {
	switch providerName {
	case "langchain":
		return BackendLangChain, true
	default:
		return "", false
	}
}

// IsValidBackend reports whether s is a supported agent backend ID.
func IsValidBackend(s string) bool {
	return AgentBackend(s) == BackendLangChain
}

// IsValidPartner reports whether s is a supported langchain partner ID.
// DSN_47 §9.5: gemini is a first-class partner alongside the original three.
func IsValidPartner(s string) bool {
	switch s {
	case PartnerAnthropic, PartnerOpenAI, PartnerOllama, PartnerGemini:
		return true
	default:
		return false
	}
}

// DefaultModels maps a langchain partner to the fallback model used when
// neither the agent nor its role template pins one (DSN_47 §5.2). This is the
// single source of truth for default model IDs — seed data, ping fallbacks
// and frontend hints must all derive from it.
var DefaultModels = map[string]string{
	PartnerAnthropic: "claude-sonnet-4-5",
	PartnerOpenAI:    "gpt-4o",
	PartnerGemini:    "gemini-2.5-flash",
	PartnerOllama:    "llama3",
}

// DefaultModelFor returns the default model for a langchain partner, or ""
// when the partner is unknown.
func DefaultModelFor(partner string) string {
	return DefaultModels[partner]
}
