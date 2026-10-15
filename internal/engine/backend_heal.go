package engine

import (
	"context"
	"encoding/json"

	"github.com/ProjAnvil/Corpit/internal/provider"
)

// healClaudeEraConfigs finishes the DSN_45 retirement for the two things the
// SQL migration (ddlCorpV19) cannot do, because both live inside JSON blobs
// rather than columns. It runs once per corp start and is idempotent.
//
//  1. provider_configs.Type selects a registry factory. Rows typed "claude"
//     (SDK subprocess) or "claude-api" (direct Anthropic HTTP) now resolve to
//     nothing. The Anthropic key a user saved under claude-api is preserved by
//     re-typing the row as langchain with partner=anthropic: the encrypted key
//     sits in the config JSON under a provider-agnostic name, and
//     resolveProviderCredentials keys off (type, partner), not off the old
//     name. Type "claude" is dropped — it held no credential at all, since
//     the SDK shelled out to a locally installed CLI.
//
//  2. Agents repointed to langchain by the migration have no "partner" in
//     their config JSON, and an empty partner makes NewLangChainProvider
//     reject the boot. Defaulting to anthropic matches what those agents were
//     actually talking to before.
func (e *Engine) healClaudeEraConfigs(ctx context.Context) {
	e.healProviderConfigs(ctx)
	e.healAgentPartners(ctx)
}

// healDirectEraConfigs finishes the DSN_46 retirement: the openai/gemini/
// ollama direct-connect provider types were removed from the registry, so
// rows and agents still pointing at them would fail to boot. Each is
// re-typed to langchain with partner=<old type name> — the partner value can
// ONLY be derived from the old row, so the old type/provider is read before
// anything is rewritten. It runs once per corp start before
// healClaudeEraConfigs (which would otherwise default empty partners to
// anthropic) and is idempotent: already-migrated rows are typed langchain
// and skipped on subsequent runs.
func (e *Engine) healDirectEraConfigs(ctx context.Context) {
	e.healDirectProviderConfigs(ctx)
	e.healDirectAgentPartners(ctx)
}

// isDirectEraType reports whether a provider type is one of the removed
// DSN_46 direct-connect types.
func isDirectEraType(t string) bool {
	switch t {
	case "openai", "gemini", "ollama":
		return true
	}
	return false
}

func (e *Engine) healDirectProviderConfigs(ctx context.Context) {
	if e.ProviderRegistry == nil {
		return
	}
	configs, err := e.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		e.logger.Warn("direct heal: listing provider configs failed", "error", err)
		return
	}
	for _, pc := range configs {
		if !isDirectEraType(pc.Type) {
			continue
		}
		oldType := pc.Type // partner derives from the old type name
		var cfg map[string]string
		if json.Unmarshal([]byte(pc.Config), &cfg) != nil || cfg == nil {
			cfg = map[string]string{}
		}
		if cfg["partner"] == "" {
			cfg["partner"] = oldType
		}
		data, marshalErr := json.Marshal(cfg)
		if marshalErr != nil {
			continue
		}
		pc.Type = "langchain"
		pc.Config = string(data)
		if err := e.ProviderRegistry.UpdateConfig(ctx, pc); err != nil {
			e.logger.Warn("direct heal: re-typing direct-era config failed",
				"id", pc.ID, "old_type", oldType, "error", err)
			continue
		}
		e.logger.Info("direct heal: direct-era config re-typed as langchain",
			"id", pc.ID, "old_type", oldType, "partner", cfg["partner"])
	}
}

func (e *Engine) healDirectAgentPartners(ctx context.Context) {
	if e.agentRepo == nil || e.corpID == "" {
		return
	}
	agents, err := e.agentRepo.ListByCorpID(ctx, e.corpID)
	if err != nil {
		e.logger.Warn("direct heal: listing agents failed", "error", err)
		return
	}
	for _, ag := range agents {
		if !isDirectEraType(ag.Provider) {
			continue
		}
		oldProvider := ag.Provider // partner derives from the old provider name
		var cfg map[string]any
		if err := json.Unmarshal([]byte(ag.Config), &cfg); err != nil {
			cfg = map[string]any{}
		}
		if v, _ := cfg["partner"].(string); v == "" {
			cfg["partner"] = oldProvider
		}
		data, err := json.Marshal(cfg)
		if err != nil {
			continue
		}
		ag.Provider = "langchain"
		ag.Config = string(data)
		if err := e.agentRepo.Update(ctx, ag); err != nil {
			e.logger.Warn("direct heal: re-pointing direct-era agent failed",
				"id", ag.ID, "old_provider", oldProvider, "error", err)
			continue
		}
		e.logger.Info("direct heal: direct-era agent re-pointed to langchain",
			"id", ag.ID, "name", ag.Name, "old_provider", oldProvider)
	}
}

func (e *Engine) healProviderConfigs(ctx context.Context) {
	if e.ProviderRegistry == nil {
		return
	}
	configs, err := e.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		e.logger.Warn("claude heal: listing provider configs failed", "error", err)
		return
	}
	for _, pc := range configs {
		switch pc.Type {
		case "claude-api":
			var cfg map[string]string
			if json.Unmarshal([]byte(pc.Config), &cfg) != nil || cfg == nil {
				cfg = map[string]string{}
			}
			if cfg["partner"] == "" {
				cfg["partner"] = provider.PartnerAnthropic
			}
			data, marshalErr := json.Marshal(cfg)
			if marshalErr != nil {
				continue
			}
			pc.Type = "langchain"
			pc.Config = string(data)
			if err := e.ProviderRegistry.UpdateConfig(ctx, pc); err != nil {
				e.logger.Warn("claude heal: re-typing claude-api config failed", "id", pc.ID, "error", err)
				continue
			}
			e.logger.Info("claude heal: claude-api credential re-typed as langchain/anthropic", "id", pc.ID)
		case "claude":
			if err := e.ProviderRegistry.DeleteConfig(ctx, pc.ID); err != nil {
				e.logger.Warn("claude heal: dropping claude config failed", "id", pc.ID, "error", err)
				continue
			}
			e.logger.Info("claude heal: dropped claude CLI provider config", "id", pc.ID)
		}
	}
}

func (e *Engine) healAgentPartners(ctx context.Context) {
	if e.agentRepo == nil || e.corpID == "" {
		return
	}
	agents, err := e.agentRepo.ListByCorpID(ctx, e.corpID)
	if err != nil {
		e.logger.Warn("claude heal: listing agents failed", "error", err)
		return
	}
	for _, ag := range agents {
		if ag.Provider != "langchain" {
			continue
		}
		var cfg map[string]any
		if err := json.Unmarshal([]byte(ag.Config), &cfg); err != nil {
			cfg = map[string]any{}
		}
		if v, _ := cfg["partner"].(string); v != "" {
			continue
		}
		cfg["partner"] = provider.PartnerAnthropic
		data, err := json.Marshal(cfg)
		if err != nil {
			continue
		}
		ag.Config = string(data)
		if err := e.agentRepo.Update(ctx, ag); err != nil {
			e.logger.Warn("claude heal: writing agent partner failed", "id", ag.ID, "error", err)
			continue
		}
		e.logger.Info("claude heal: defaulted agent partner to anthropic", "id", ag.ID, "name", ag.Name)
	}
}
