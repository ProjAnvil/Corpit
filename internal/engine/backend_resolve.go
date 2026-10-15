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
//  3. An unrecognized corp default logs and falls back to langchain
//     (DSN_45: langchain is the only backend).
//  4. A direct-era agent provider ("openai" / "gemini" / "ollama") resolves
//     to langchain with the old provider name as the partner (DSN_46). An
//     explicit "partner" key in the agent's config JSON wins over the
//     name-derived partner — it means the agent was migrated by hand.
func resolveBackendForAgent(agentProvider, configJSON, corpBackend, corpPartner string, logger *slog.Logger, agentID, agentName string) (providerName, partner string) {
	if agentProvider != "" {
		// DSN_45 belt-and-braces: ddlCorpV19 repoints stored rows, but an
		// agent record can still carry "claude" / "claude-api" in memory
		// (fixtures, a skipped migration, an older writer). Neither name is
		// registered any more, so both resolve to langchain instead of
		// dead-ending on "unknown provider".
		if agentProvider == "claude" || agentProvider == "claude-api" {
			if logger != nil {
				logger.Warn("agent provider is retired; resolving to langchain",
					"agent_id", agentID, "agent_name", agentName, "provider", agentProvider)
			}
			agentProvider = "langchain"
		}
		// DSN_46 belt-and-braces: healDirectEraConfigs migrates stored rows,
		// but an agent record can still carry a direct-era provider name in
		// memory (a skipped heal, an older writer, a fixture). None of these
		// names is registered any more, so each resolves to langchain with
		// the old provider name as the partner. The config-JSON "partner"
		// read below only overwrites this when the key exists, so an explicit
		// JSON partner (hand-migrated agent) still wins.
		if agentProvider == "openai" || agentProvider == "gemini" || agentProvider == "ollama" {
			if logger != nil {
				logger.Warn("agent provider is retired (DSN_46); resolving to langchain",
					"agent_id", agentID, "agent_name", agentName, "provider", agentProvider)
			}
			partner = agentProvider
			agentProvider = "langchain"
		}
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
				"langchain agent config has empty partner; defaulting to anthropic "+
					"(agent may have been created by an older binary that did not write the \"partner\" key)",
				"agent_id", agentID,
				"agent_name", agentName,
				"provider", agentProvider,
			)
		}
		return providerName, defaultLangChainPartner(providerName, partner, logger, agentID, agentName)
	}

	// Empty provider → resolve via the corp-level default backend.
	name, err := provider.MapBackendToProvider(provider.AgentBackend(corpBackend))
	if err != nil {
		logger.Warn(
			"invalid corp default agent backend; falling back to langchain",
			"agent_id", agentID,
			"agent_name", agentName,
			"corp_backend", corpBackend,
			"error", err,
		)
		name, _ = provider.MapBackendToProvider(provider.BackendLangChain)
	}
	providerName = name
	if providerName == "langchain" {
		partner = corpPartner
	}
	return providerName, defaultLangChainPartner(providerName, partner, logger, agentID, agentName)
}

// defaultLangChainPartner keeps a langchain boot alive when no partner
// resolves. An empty partner makes NewLangChainProvider reject the boot, and
// DSN_45 repoints every stored Claude-era agent at langchain — so falling
// back to anthropic is what lets those agents (and any corp config predating
// the partner column) start at all.
func defaultLangChainPartner(providerName, partner string, logger *slog.Logger, agentID, agentName string) string {
	if providerName != "langchain" || partner != "" {
		return partner
	}
	if logger != nil {
		logger.Warn(
			"langchain agent resolved without a partner; defaulting to anthropic",
			"agent_id", agentID,
			"agent_name", agentName,
		)
	}
	return provider.PartnerAnthropic
}

// corpBackendDefaults returns the corp-level default agent backend and
// langchain partner for boot-time provider resolution, with a safe fallback
// to the compiled-in defaults when settings are unavailable (repo nil, no
// corp bound, or DB error — GetAISettings already degrades on all three).
func (e *Engine) corpBackendDefaults() (backend, partner string) {
	s := e.GetAISettings(context.Background())
	return s.AgentBackend, s.LangChainPartner
}
