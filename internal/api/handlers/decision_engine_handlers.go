package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/decision"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ---------------------------------------------------------------------------
// Corp decision-engine configuration (DSN_44 §4.3)
//
//	GET   /corps/:id/decision-engine        — read the persisted segment
//	PATCH /corps/:id/decision-engine        — persist + hot-swap
//	POST  /corps/:id/decision-engine/test   — live probe with unsaved values
// ---------------------------------------------------------------------------

// typesafeProviderName is the provider_configs row name holding the TypeSafe
// cloud API key. Resolution at runtime matches by Type ("typesafe"), not by
// name — the name exists for operator greppability.
const typesafeProviderName = "decision-typesafe"

// systemOneReq is the write-only shape of the systemone section. api_key is
// accepted on PATCH (upserted into the encrypted provider_configs table) and
// on test (used directly); it is NEVER returned.
type systemOneReq struct {
	Backend    string `json:"backend"`
	BaseURL    string `json:"base_url,omitempty"`
	Model      string `json:"model,omitempty"`
	TimeoutSec int    `json:"timeout_sec,omitempty"`
	APIKey     string `json:"api_key,omitempty"`
}

// decisionEngineReq is the request body for PATCH and test.
type decisionEngineReq struct {
	Type      string         `json:"type"`
	Mode      string         `json:"mode"`
	Threshold float64        `json:"threshold"`
	SystemOne *systemOneReq  `json:"systemone,omitempty"`
}

// systemOneDTO is the read shape (api_key_configured instead of the key).
type systemOneDTO struct {
	Backend           string `json:"backend"`
	BaseURL           string `json:"base_url,omitempty"`
	Model             string `json:"model,omitempty"`
	TimeoutSec        int    `json:"timeout_sec,omitempty"`
	APIKeyConfigured  bool   `json:"api_key_configured"`
}

type decisionEngineDTO struct {
	Type      string        `json:"type"`
	Mode      string        `json:"mode"`
	Threshold float64       `json:"threshold"`
	SystemOne *systemOneDTO `json:"systemone,omitempty"`
}

// toConfig converts the request into the persisted segment shape.
func (r *decisionEngineReq) toConfig() *decision.EngineConfig {
	cfg := &decision.EngineConfig{
		Type:      r.Type,
		Mode:      r.Mode,
		Threshold: r.Threshold,
	}
	if r.SystemOne != nil {
		cfg.SystemOne = &decision.SystemOneOptions{
			Backend:    r.SystemOne.Backend,
			BaseURL:    r.SystemOne.BaseURL,
			Model:      r.SystemOne.Model,
			TimeoutSec: r.SystemOne.TimeoutSec,
		}
	}
	return cfg
}

// toDTO renders the config for GET/PATCH responses. apiKeyConfigured is
// computed by the caller (true only for the typesafe backend).
func toDecisionDTO(cfg *decision.EngineConfig, apiKeyConfigured bool) *decisionEngineDTO {
	n := cfg.Normalized()
	dto := &decisionEngineDTO{
		Type:      n.Type,
		Mode:      n.Mode,
		Threshold: n.Threshold,
	}
	if n.SystemOne != nil {
		dto.SystemOne = &systemOneDTO{
			Backend:          n.SystemOne.Backend,
			BaseURL:          n.SystemOne.BaseURL,
			Model:            n.SystemOne.Model,
			TimeoutSec:       n.SystemOne.TimeoutSec,
			APIKeyConfigured: apiKeyConfigured,
		}
	}
	return dto
}

// validateRequest performs the API-layer checks beyond EngineConfig.Validate.
func validateDecisionRequest(cfg *decision.EngineConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if cfg.SystemOne != nil && cfg.SystemOne.BaseURL != "" {
		u, err := url.Parse(cfg.SystemOne.BaseURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("systemone.base_url must be a valid http(s) URL")
		}
	}
	return nil
}

// GetCorpDecisionEngine returns the persisted decision_engine segment. Corps
// without a segment get {"type":"builtin"} — responses always carry a
// concrete engine type so the frontend never special-cases "no config".
func (h *Handler) GetCorpDecisionEngine(c fiber.Ctx) error {
	corpID := c.Params("id")
	if corpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
	}
	ctx := c.Context()

	cfg, err := h.eng.CorpManager.GetCorpDecisionEngine(ctx, corpID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(toDecisionDTO(cfg, h.typesafeKeyConfigured(ctx)))
}

// typesafeKeyConfigured reports whether a usable typesafe key is stored.
func (h *Handler) typesafeKeyConfigured(ctx context.Context) bool {
	if h.eng == nil {
		return false
	}
	key, err := h.eng.ResolveTypeSafeAPIKey(ctx)
	return err == nil && key != ""
}

// UpdateCorpDecisionEngine persists the decision_engine segment and hot-swaps
// the live engine (Engine.SetDecisionEngine — lock-free; in-flight CONSIDER
// evaluations finish on the old verdict). A non-empty systemone.api_key is
// upserted into the encrypted provider_configs table first.
func (h *Handler) UpdateCorpDecisionEngine(c fiber.Ctx) error {
	corpID := c.Params("id")
	if corpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
	}

	var req decisionEngineReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	ctx := c.Context()

	cfg := req.toConfig()
	if err := validateDecisionRequest(cfg); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	// Key governance: never persist the key in the Corp.Config segment.
	if cfg.Type == decision.TypeSystemOne &&
		cfg.SystemOne != nil && cfg.SystemOne.Backend == decision.BackendTypeSafe &&
		req.SystemOne != nil && req.SystemOne.APIKey != "" {
		if err := h.upsertTypesafeKey(ctx, req.SystemOne.APIKey, req.SystemOne.BaseURL); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
	}

	if err := h.eng.CorpManager.UpdateCorpDecisionEngine(ctx, corpID, cfg); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}

	h.eng.SetDecisionEngine(cfg)

	return c.JSON(toDecisionDTO(cfg, h.typesafeKeyConfigured(ctx)))
}

// upsertTypesafeKey stores the TypeSafe cloud API key (encrypted) in the
// provider_configs table under type "typesafe".
func (h *Handler) upsertTypesafeKey(ctx context.Context, apiKey, baseURL string) error {
	if h.eng.EncryptionKeyRepo == nil {
		return fmt.Errorf("encryption not initialized; run 'corpit init' first")
	}
	encKey, err := h.eng.EncryptionKeyRepo.Get(ctx)
	if err != nil {
		return fmt.Errorf("read encryption key: %w", err)
	}
	encrypted, err := crypto.Encrypt(encKey.PublicKey, apiKey)
	if err != nil {
		return fmt.Errorf("encrypt typesafe api key: %w", err)
	}

	configData := map[string]string{"api_key_encrypted": encrypted}
	if baseURL != "" {
		configData["base_url"] = baseURL
	}
	configJSON, err := json.Marshal(configData)
	if err != nil {
		return fmt.Errorf("marshal typesafe provider config: %w", err)
	}

	repo := repository.NewProviderConfigRepo(h.eng.GlobalDB)
	if existing, err := repo.GetByName(ctx, typesafeProviderName); err == nil && existing != nil {
		existing.Type = "typesafe"
		existing.Config = string(configJSON)
		existing.Enabled = true
		return repo.Update(ctx, existing)
	}
	return repo.Create(ctx, &repository.ProviderConfig{
		Name:    typesafeProviderName,
		Type:    "typesafe",
		Config:  string(configJSON),
		Enabled: true,
	})
}

// TestCorpDecisionEngine probes a decision engine with the request body's
// UNSAVED values: nothing is persisted. It fires one real /v1/systemone call
// with a sample participation state and reports ok / latency / probability,
// so the settings page can validate both backends (TypeSafe cloud and local
// Ollama) before saving.
func (h *Handler) TestCorpDecisionEngine(c fiber.Ctx) error {
	var req decisionEngineReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	ctx := c.Context()

	cfg := req.toConfig()
	if err := validateDecisionRequest(cfg); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	if cfg.IsBuiltin() {
		return fiber.NewError(fiber.StatusBadRequest, "nothing to test: type is builtin")
	}

	// The probe key takes the request's inline api_key when present,
	// otherwise falls back to the stored provider_configs key.
	eng := decision.NewSystemOneEngine(cfg, func(ctx context.Context) (string, error) {
		if req.SystemOne != nil && req.SystemOne.APIKey != "" {
			return req.SystemOne.APIKey, nil
		}
		key, err := h.eng.ResolveTypeSafeAPIKey(ctx)
		if err != nil {
			return "", err
		}
		if key == "" {
			return "", fmt.Errorf("typesafe api key is not configured")
		}
		return key, nil
	})

	res := eng.Decide(ctx, &decision.Request{
		AgentName:  "连接测试",
		AgentRole:  "决策引擎探针",
		SenderName: "系统",
		SenderRole: "探针",
		Message:    "这是一条用于测试决策引擎连接的消息，请判断是否需要回复。",
	})
	if res.Err != nil {
		return c.JSON(fiber.Map{
			"ok":    false,
			"engine": decision.TypeSystemOne,
			"error": res.Err.Error(),
		})
	}
	return c.JSON(fiber.Map{
		"ok":          true,
		"engine":      decision.TypeSystemOne,
		"probability": res.Probability,
		"reply":       res.Reply,
		"latency_ms":  res.LatencyMs,
	})
}
