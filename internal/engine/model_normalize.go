package engine

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// normalizeAgentModels validates and REPAIRS agent model assignments once
// per boot, before any agent boots (product decision 2026-12-07: no
// legacy-compat shims — the data itself is fixed):
//
//  1. A retired Claude CLI alias (sonnet / opus / haiku) can never resolve
//     on any partner, so it is cleared. With it empty the provider
//     config's pinned model takes over at boot.
//  2. When exactly ONE provider config is enabled, it IS the corp-wide
//     model service — agents left without a model default to that
//     service's model (the config's model is part of the service
//     definition). With zero or 2+ enabled configs there is no unambiguous
//     default and empty models stay empty (partner default table).
//
// Repairs are persisted; a nil error policy — normalization never aborts
// startup, it logs and leaves the row untouched.
func (e *Engine) normalizeAgentModels(ctx context.Context, agents []*repository.Agent) {
	singleModel, singleName := e.singleEnabledServiceModel(ctx)

	for _, a := range agents {
		if a == nil {
			continue
		}
		model := strings.TrimSpace(a.Model)
		switch {
		case provider.IsRetiredModelAlias(model):
			// Retired alias: clear it. If the single-service default can
			// fill the gap in the same pass, fill it.
			a.Model = singleModel
			if err := e.OrgManager.UpdateAgent(ctx, a); err != nil {
				e.logger.Warn("normalize agent model: clear retired alias failed",
					"agent", a.Name, "model", model, "error", err)
				continue
			}
			e.logger.Info("normalize agent model: retired alias replaced",
				"agent", a.Name, "was", model, "now", a.Model)
		case model == "" && singleModel != "":
			a.Model = singleModel
			if err := e.OrgManager.UpdateAgent(ctx, a); err != nil {
				e.logger.Warn("normalize agent model: fill from single service failed",
					"agent", a.Name, "error", err)
				continue
			}
			e.logger.Info("normalize agent model: defaulted from single service",
				"agent", a.Name, "service", singleName, "model", singleModel)
		}
	}
}

// singleEnabledServiceModel returns the pinned model of the one enabled
// provider config when exactly one exists ("" when zero, 2+, or the single
// config pins no model — the partner default table applies then).
func (e *Engine) singleEnabledServiceModel(ctx context.Context) (model, name string) {
	configs, err := e.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		e.logger.Warn("normalize agent model: list provider configs failed", "error", err)
		return "", ""
	}
	var enabled []*repository.ProviderConfig
	for i := range configs {
		if configs[i].Enabled {
			enabled = append(enabled, configs[i])
		}
	}
	if len(enabled) != 1 {
		return "", ""
	}
	var configData map[string]string
	if err := json.Unmarshal([]byte(enabled[0].Config), &configData); err != nil {
		return "", ""
	}
	return strings.TrimSpace(configData["model"]), enabled[0].Name
}
