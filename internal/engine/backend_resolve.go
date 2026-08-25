package engine

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/ProjAnvil/Corpit/internal/provider"
)

// resolveBackendForAgent maps an agent record to the concrete registry
// provider name and partner used for ProviderRegistry.Create and
// resolveProviderCredentials. It never errors — a misconfigured corp default
// must degrade to a safe fallback, not block agent boot.
//
// Rules:
//  1. An explicit agentProvider (non-empty) always wins. For "langchain" the
//     partner is read from the agent's config JSON ("partner" key); a missing
//     partner logs a warning because NewLangChainProvider will reject the boot
//     downstream with a context-free "partner field required" error. This path
//     is byte-for-byte equivalent to the inline logic bootAgent had before the
//     extraction.
//  2. Empty agentProvider falls back to the corp-level default backend
//     (AISettings.AgentBackend) mapped through provider.MapBackendToProvider;
//     a langchain default uses the corp-level LangChainPartner.
//  3. An unrecognized corp default logs and falls back to claude_sdk.
func resolveBackendForAgent(agentProvider, configJSON, corpBackend, corpPartner string, logger *slog.Logger, agentID, agentName string) (providerName, partner string) {
	if agentProvider != "" {
		providerName = agentProvider
		if agentProvider == "langchain" && configJSON != "" {
			var raw map[string]any
			if json.Unmarshal([]byte(configJSON), &raw) == nil {
				if v, ok := raw["partner"].(string); ok {
					partner = v
				}
			}
		}
		// Surface the langchain missing-partner footgun: this is the real-world
		// failure mode where agents created by an older binary lack the
		// "partner" key in their config JSON.
		if agentProvider == "langchain" && partner == "" {
			logger.Warn(
				"langchain agent config has empty partner; boot will fail unless partner is set "+
					"(agent may have been created by an older binary that did not write the \"partner\" key)",
				"agent_id", agentID,
				"agent_name", agentName,
				"provider", agentProvider,
			)
		}
		return providerName, partner
	}

	// Empty provider → resolve via the corp-level default backend.
	name, err := provider.MapBackendToProvider(provider.AgentBackend(corpBackend))
	if err != nil {
		logger.Warn(
			"invalid corp default agent backend; falling back to claude_sdk",
			"agent_id", agentID,
			"agent_name", agentName,
			"corp_backend", corpBackend,
			"error", err,
		)
		name, _ = provider.MapBackendToProvider(provider.BackendClaudeSDK)
	}
	providerName = name
	if providerName == "langchain" {
		partner = corpPartner
	}
	return providerName, partner
}

// corpBackendDefaults returns the corp-level default agent backend and
// langchain partner for boot-time provider resolution, with a safe fallback
// to the compiled-in defaults when settings are unavailable (repo nil, no
// corp bound, or DB error — GetAISettings already degrades on all three).
func (e *Engine) corpBackendDefaults() (backend, partner string) {
	s := e.GetAISettings(context.Background())
	return s.AgentBackend, s.LangChainPartner
}
