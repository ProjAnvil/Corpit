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
//  2. Agents left without a model default to the corp default service's
//     model (the config explicitly marked "default"; its model is part of
//     the service definition). With no marked default, empty models stay
//     empty (partner default table).
//
// Repairs are persisted; a nil error policy — normalization never aborts
// startup, it logs and leaves the row untouched.
func (e *Engine) normalizeAgentModels(ctx context.Context, agents []*repository.Agent) {
	singleModel, singleName := e.defaultServiceModel(ctx)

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

// markedDefaultService returns the provider config that model-less agents
// resolve against, plus its parsed config data. It prefers the row explicitly
// marked as the corp default. When no mark exists and exactly one service is
// enabled, that service is the unambiguous default (the pre-flag rule that
// ensureDefaultServiceMarked persists at the next boot). With 2+ enabled
// services and no mark it returns nil: the engine never guesses.
func (e *Engine) markedDefaultService(ctx context.Context) (*repository.ProviderConfig, map[string]string) {
	if e.ProviderRegistry == nil {
		return nil, nil
	}
	configs, err := e.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		e.logger.Warn("resolve default service: list provider configs failed", "error", err)
		return nil, nil
	}
	var enabled []*repository.ProviderConfig
	enabledData := make(map[string]map[string]string)
	for i := range configs {
		pc := configs[i]
		if !pc.Enabled {
			continue
		}
		var data map[string]string
		if json.Unmarshal([]byte(pc.Config), &data) != nil || data == nil {
			data = map[string]string{}
		}
		if data["default"] == "true" {
			return pc, data
		}
		enabled = append(enabled, pc)
		enabledData[pc.ID] = data
	}
	if len(enabled) == 1 {
		return enabled[0], enabledData[enabled[0].ID]
	}
	return nil, nil
}

// defaultServiceModel returns the pinned model of the provider config
// explicitly marked as the corp default ("" when none is marked, the marked
// one is disabled, or it pins no model — the partner default table applies
// then). Marking is managed by the provider API; ensureDefaultServiceMarked
// seeds the mark for rows created before the flag existed.
func (e *Engine) defaultServiceModel(ctx context.Context) (model, name string) {
	pc, data := e.markedDefaultService(ctx)
	if pc == nil {
		return "", ""
	}
	return strings.TrimSpace(data["model"]), pc.Name
}

// ensureDefaultServiceMarked seeds the explicit default mark once: when no
// enabled config carries it and exactly one enabled config exists, that
// config becomes the default (the pre-flag "single enabled service" rule,
// persisted so enabling a second service no longer silently drops the
// default). With 2+ enabled configs and no mark it only warns — the UI
// surfaces the choice, the engine never guesses.
func (e *Engine) ensureDefaultServiceMarked(ctx context.Context) {
	configs, err := e.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return
	}
	var enabled []*repository.ProviderConfig
	for i := range configs {
		if !configs[i].Enabled {
			continue
		}
		var configData map[string]string
		if json.Unmarshal([]byte(configs[i].Config), &configData) == nil && configData["default"] == "true" {
			return // a mark exists
		}
		enabled = append(enabled, configs[i])
	}
	switch len(enabled) {
	case 1:
		var configData map[string]string
		if json.Unmarshal([]byte(enabled[0].Config), &configData) != nil {
			configData = map[string]string{}
		}
		configData["default"] = "true"
		raw, _ := json.Marshal(configData)
		enabled[0].Config = string(raw)
		if err := e.ProviderRegistry.UpdateConfig(ctx, enabled[0]); err != nil {
			e.logger.Warn("default service mark: persist failed", "name", enabled[0].Name, "error", err)
			return
		}
		e.logger.Info("default service mark: seeded the single enabled service", "name", enabled[0].Name)
	case 0:
		// nothing to mark
	default:
		e.logger.Warn("no default model service is marked and 2+ are enabled — model-less agents fall back to the partner default table; mark one in the provider settings",
			"enabled", len(enabled))
	}
}
