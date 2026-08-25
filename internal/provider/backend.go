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
	// BackendClaudeSDK runs agents through the Claude Agent SDK subprocess
	// engine (registry provider "claude"). Requires the claude CLI on the host.
	BackendClaudeSDK AgentBackend = "claude_sdk"
	// BackendLangChain runs agents through the in-process langchain-golang
	// engine (registry provider "langchain") against a configurable partner
	// (anthropic / openai / ollama).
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
			ID:          BackendClaudeSDK,
			DisplayName: "Claude Agent SDK",
			Description: "Runs agents through the Claude Agent SDK subprocess engine; requires the claude CLI on the host.",
			RequiresCLI: true,
		},
		{
			ID:          BackendLangChain,
			DisplayName: "LangChain",
			Description: "Runs agents through the in-process langchain-golang engine against a configurable partner API.",
			RequiresCLI: false,
			Partners:    []string{PartnerAnthropic, PartnerOpenAI, PartnerOllama},
		},
	}
}

// MapBackendToProvider maps a user-facing agent backend to the internal
// registry provider name used by Registry.Create. Returns an error for
// unknown backends.
func MapBackendToProvider(b AgentBackend) (string, error) {
	switch b {
	case BackendClaudeSDK:
		return "claude", nil
	case BackendLangChain:
		return "langchain", nil
	default:
		return "", fmt.Errorf("unknown agent backend: %q", string(b))
	}
}

// ProviderBackend is the reverse of MapBackendToProvider: it maps a registry
// provider name back to its agent backend. Direct-API providers (claude-api,
// openai, gemini, ollama) are not agent backends and return ("", false).
func ProviderBackend(providerName string) (AgentBackend, bool) {
	switch providerName {
	case "claude":
		return BackendClaudeSDK, true
	case "langchain":
		return BackendLangChain, true
	default:
		return "", false
	}
}

// IsValidBackend reports whether s is a supported agent backend ID.
func IsValidBackend(s string) bool {
	return AgentBackend(s) == BackendClaudeSDK || AgentBackend(s) == BackendLangChain
}

// IsValidPartner reports whether s is a supported langchain partner ID.
func IsValidPartner(s string) bool {
	switch s {
	case PartnerAnthropic, PartnerOpenAI, PartnerOllama:
		return true
	default:
		return false
	}
}
