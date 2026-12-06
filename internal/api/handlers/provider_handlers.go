package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// --- Provider DTOs ---

type providerConfigDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Enabled   bool   `json:"enabled"`
	BaseURL   string `json:"base_url,omitempty"`
	Partner   string `json:"partner,omitempty"`
	APIStyle  string `json:"api_style,omitempty"`
	Model     string `json:"model,omitempty"` // optional pinned model id; empty = partner default
	IsDefault bool   `json:"is_default"`      // exactly-one corp default service (model-less agents inherit its model)
	APIKey    string `json:"api_key,omitempty"` // masked by default
	HasAPIKey bool   `json:"has_api_key"`
	CreatedAt string `json:"created_at"`
}

type createProviderRequest struct {
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	APIKey    string  `json:"api_key"`
	BaseURL   string  `json:"base_url,omitempty"`
	Partner   string  `json:"partner,omitempty"`
	Model     string  `json:"model,omitempty"`
	APIStyle  *string `json:"api_style,omitempty"`
	Enabled   *bool   `json:"enabled,omitempty"`
	IsDefault *bool   `json:"is_default,omitempty"`
}

type updateProviderRequest struct {
	APIKey    *string `json:"api_key,omitempty"`
	BaseURL   *string `json:"base_url,omitempty"`
	Partner   *string `json:"partner,omitempty"`
	Model     *string `json:"model,omitempty"`
	APIStyle  *string `json:"api_style,omitempty"`
	Enabled   *bool   `json:"enabled,omitempty"`
	IsDefault *bool   `json:"is_default,omitempty"`
}

// validateAPIStyle enforces the DSN_47 §3.1 api_style contract: the option
// is only meaningful for the openai partner of the langchain provider, and
// when set must be a legal enum value. It returns the 400 error message, or
// "" when the value is acceptable (including the empty "automatic" value).
func validateAPIStyle(providerType, partner, apiStyle string) string {
	if apiStyle == "" {
		return ""
	}
	if providerType != "langchain" || partner != "openai" {
		return "api_style is only valid for the openai partner"
	}
	if apiStyle != "responses" && apiStyle != "chat_completions" {
		return `api_style must be "responses" or "chat_completions"`
	}
	return ""
}

// toProviderDTO converts a ProviderConfig to a DTO with masked API key.
func toProviderDTO(pc *repository.ProviderConfig) providerConfigDTO {
	dto := providerConfigDTO{
		ID:        pc.ID,
		Name:      pc.Name,
		Type:      pc.Type,
		Enabled:   pc.Enabled,
		CreatedAt: fmtTime(pc.CreatedAt),
	}

	// Parse config JSON to extract base_url and check for API key. The
	// optional "model" key (restored post-DSN_47 §9.2: configs may pin a
	// custom model id for OpenAI-compatible endpoints) surfaces here.
	var configMap map[string]string
	if json.Unmarshal([]byte(pc.Config), &configMap) == nil {
		dto.BaseURL = configMap["base_url"]
		dto.Partner = configMap["partner"]
		dto.APIStyle = configMap["api_style"]
		dto.Model = configMap["model"]
		dto.IsDefault = configMap["default"] == "true"
		if _, ok := configMap["api_key_encrypted"]; ok {
			dto.HasAPIKey = true
		}
	}

	return dto
}

// ListProviders returns all configured providers.
func (h *Handler) ListProviders(c fiber.Ctx) error {
	ctx := c.Context()

	configs, err := h.eng.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": err.Error()},
		})
	}

	dtos := make([]providerConfigDTO, 0, len(configs))
	for _, pc := range configs {
		dtos = append(dtos, toProviderDTO(pc))
	}

	// Also report available provider types
	registered := h.eng.ProviderRegistry.ListRegistered()

	return c.JSON(fiber.Map{
		"providers":       dtos,
		"available_types": registered,
	})
}

// GetProvider returns a single provider config.
func (h *Handler) GetProvider(c fiber.Ctx) error {
	id := c.Params("id")
	ctx := c.Context()

	configs, err := h.eng.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": err.Error()},
		})
	}

	for _, pc := range configs {
		if pc.ID == id {
			return c.JSON(toProviderDTO(pc))
		}
	}

	return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
		"error": fiber.Map{"message": "provider not found"},
	})
}

// clearDefaultFlag removes the "default" mark from every provider config
// except the given id ("" clears all). Mutations are best-effort per row.
func (h *Handler) clearDefaultFlag(ctx context.Context, exceptID string) {
	configs, err := h.eng.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return
	}
	for _, pc := range configs {
		if pc.ID == exceptID {
			continue
		}
		var configData map[string]string
		if json.Unmarshal([]byte(pc.Config), &configData) != nil || configData["default"] != "true" {
			continue
		}
		delete(configData, "default")
		raw, _ := json.Marshal(configData)
		pc.Config = string(raw)
		_ = h.eng.ProviderRegistry.UpdateConfig(ctx, pc)
	}
}

// CreateProvider adds a new provider configuration.
func (h *Handler) CreateProvider(c fiber.Ctx) error {
	var req createProviderRequest
	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{"message": "invalid request body"},
		})
	}

	if req.Name == "" || req.Type == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{"message": "name and type are required"},
		})
	}

	// Validate provider type is registered
	if !h.eng.ProviderRegistry.Has(req.Type) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{"message": fmt.Sprintf("unsupported provider type: %s", req.Type)},
		})
	}

	apiStyle := ""
	if req.APIStyle != nil {
		apiStyle = *req.APIStyle
	}
	if msg := validateAPIStyle(req.Type, req.Partner, apiStyle); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{"message": msg},
		})
	}

	ctx := c.Context()

	// Build config JSON with encrypted API key. The optional "model" key
	// pins a custom model id (e.g. deepseek/glm/qwen on an
	// OpenAI-compatible base_url); empty keeps the partner default.
	configData := map[string]string{}
	if req.BaseURL != "" {
		configData["base_url"] = req.BaseURL
	}
	if req.Partner != "" {
		configData["partner"] = req.Partner
	}
	if m := strings.TrimSpace(req.Model); m != "" {
		configData["model"] = m
	}
	if apiStyle != "" {
		configData["api_style"] = apiStyle
	}
	if req.IsDefault != nil && *req.IsDefault {
		// Marking the default requires the config to be enabled — a disabled
		// default is a contradiction model-less agents cannot resolve.
		if req.Enabled != nil && !*req.Enabled {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": fiber.Map{"message": "a disabled config cannot be the default service"},
			})
		}
		configData["default"] = "true"
	}

	if req.APIKey != "" {
		encKey, err := h.eng.EncryptionKeyRepo.Get(ctx)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": fiber.Map{"message": "encryption not initialized; run 'corpit init' first"},
			})
		}
		encrypted, err := crypto.Encrypt(encKey.PublicKey, req.APIKey)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": fiber.Map{"message": "failed to encrypt API key"},
			})
		}
		configData["api_key_encrypted"] = encrypted
	}

	configJSON, _ := json.Marshal(configData)

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	pc := &repository.ProviderConfig{
		Name:    req.Name,
		Type:    req.Type,
		Config:  string(configJSON),
		Enabled: enabled,
	}

	if err := h.eng.ProviderRegistry.SaveConfig(ctx, pc); err != nil {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error": fiber.Map{"message": err.Error()},
		})
	}
	if configData["default"] == "true" {
		h.clearDefaultFlag(ctx, pc.ID)
	}

	return c.Status(fiber.StatusCreated).JSON(toProviderDTO(pc))
}

// UpdateProvider modifies an existing provider configuration.
func (h *Handler) UpdateProvider(c fiber.Ctx) error {
	id := c.Params("id")
	ctx := c.Context()

	var req updateProviderRequest
	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{"message": "invalid request body"},
		})
	}

	// Find existing
	configs, err := h.eng.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": err.Error()},
		})
	}

	var existing *repository.ProviderConfig
	for _, pc := range configs {
		if pc.ID == id {
			existing = pc
			break
		}
	}
	if existing == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": fiber.Map{"message": "provider not found"},
		})
	}

	// Parse existing config
	var configData map[string]string
	if err := json.Unmarshal([]byte(existing.Config), &configData); err != nil {
		configData = map[string]string{}
	}

	// Apply updates. The optional "model" key: nil = unchanged, empty =
	// clear (fall back to the partner default), non-empty = pin.
	if req.BaseURL != nil {
		if *req.BaseURL == "" {
			delete(configData, "base_url")
		} else {
			configData["base_url"] = *req.BaseURL
		}
	}
	if req.Model != nil {
		if m := strings.TrimSpace(*req.Model); m == "" {
			delete(configData, "model")
		} else {
			configData["model"] = m
		}
	}
	if req.APIStyle != nil {
		// The update request carries no partner field: validation consults
		// the stored config (DSN_47 §3.1).
		if msg := validateAPIStyle(existing.Type, configData["partner"], *req.APIStyle); msg != "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": fiber.Map{"message": msg},
			})
		}
		if *req.APIStyle == "" {
			delete(configData, "api_style")
		} else {
			configData["api_style"] = *req.APIStyle
		}
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}
	if req.IsDefault != nil {
		if *req.IsDefault {
			// Same enabled-only rule as create; consults the (possibly just
			// updated) enabled state.
			if !existing.Enabled && (req.Enabled == nil || !*req.Enabled) {
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
					"error": fiber.Map{"message": "a disabled config cannot be the default service"},
				})
			}
			configData["default"] = "true"
		} else {
			delete(configData, "default")
		}
	}
	if req.APIKey != nil && *req.APIKey != "" {
		encKey, err := h.eng.EncryptionKeyRepo.Get(ctx)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": fiber.Map{"message": "encryption not initialized"},
			})
		}
		encrypted, err := crypto.Encrypt(encKey.PublicKey, *req.APIKey)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": fiber.Map{"message": "failed to encrypt API key"},
			})
		}
		configData["api_key_encrypted"] = encrypted
	}

	configJSON, _ := json.Marshal(configData)
	existing.Config = string(configJSON)

	if err := h.eng.ProviderRegistry.UpdateConfig(ctx, existing); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": err.Error()},
		})
	}
	if configData["default"] == "true" {
		h.clearDefaultFlag(ctx, existing.ID)
	}

	return c.JSON(toProviderDTO(existing))
}

// DeleteProvider removes a provider configuration.
func (h *Handler) DeleteProvider(c fiber.Ctx) error {
	id := c.Params("id")
	ctx := c.Context()

	if err := h.eng.ProviderRegistry.DeleteConfig(ctx, id); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": err.Error()},
		})
	}

	return c.JSON(fiber.Map{"ok": true})
}

// GetProviderAPIKey returns the decrypted and masked API key for a provider.
// Query param ?reveal=true returns the full key (for the eye-toggle feature).
func (h *Handler) GetProviderAPIKey(c fiber.Ctx) error {
	id := c.Params("id")
	ctx := c.Context()

	configs, err := h.eng.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": err.Error()},
		})
	}

	var existing *repository.ProviderConfig
	for _, pc := range configs {
		if pc.ID == id {
			existing = pc
			break
		}
	}
	if existing == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": fiber.Map{"message": "provider not found"},
		})
	}

	var configData map[string]string
	if err := json.Unmarshal([]byte(existing.Config), &configData); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": "invalid config"},
		})
	}

	encrypted, ok := configData["api_key_encrypted"]
	if !ok {
		return c.JSON(fiber.Map{"api_key": "", "masked": true})
	}

	encKey, err := h.eng.EncryptionKeyRepo.Get(ctx)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": "encryption not initialized"},
		})
	}

	decrypted, err := crypto.Decrypt(encKey.PrivateKey, encrypted)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": "failed to decrypt API key"},
		})
	}

	reveal := c.Query("reveal") == "true"
	if reveal {
		return c.JSON(fiber.Map{"api_key": decrypted, "masked": false})
	}
	return c.JSON(fiber.Map{"api_key": crypto.MaskAPIKey(decrypted), "masked": true})
}

// PingProvider tests connectivity for a configured provider.
func (h *Handler) PingProvider(c fiber.Ctx) error {
	id := c.Params("id")
	ctx := c.Context()

	configs, err := h.eng.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": err.Error()},
		})
	}

	var existing *repository.ProviderConfig
	for _, pc := range configs {
		if pc.ID == id {
			existing = pc
			break
		}
	}
	if existing == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": fiber.Map{"message": "provider not found"},
		})
	}

	var configData map[string]string
	json.Unmarshal([]byte(existing.Config), &configData)

	// Ping with the config's pinned model when present; otherwise the
	// partner default table (provider.DefaultModels).
	model := strings.TrimSpace(configData["model"])
	if model == "" {
		model = providerDefaultModel(existing.Type, configData["partner"])
	}

	opts := &provider.QueryOptions{
		Model:    model,
		BaseURL:  configData["base_url"],
		Partner:  configData["partner"],
		APIStyle: configData["api_style"],
	}

	// Decrypt API key and inject via QueryOptions (thread-safe).
	if encrypted, ok := configData["api_key_encrypted"]; ok {
		encKey, err := h.eng.EncryptionKeyRepo.Get(ctx)
		if err == nil {
			if decrypted, err := crypto.Decrypt(encKey.PrivateKey, encrypted); err == nil {
				opts.APIKey = decrypted
			}
		}
	}

	p, err := h.eng.ProviderRegistry.Create(existing.Type, nil, opts)
	if err != nil {
		return c.JSON(fiber.Map{"ok": false, "error": err.Error()})
	}
	defer p.Close()

	if err := p.Ping(ctx); err != nil {
		return c.JSON(fiber.Map{"ok": false, "error": err.Error()})
	}
	return c.JSON(fiber.Map{"ok": true})
}

// providerDefaultModel returns the fallback model for a ping when the
// request or saved config does not pin one. Only the langchain provider is
// registered (DSN_46) and its default is scoped per partner; every other
// type has no default. Values come from the single constant table
// provider.DefaultModels (DSN_47 §5.2).
func providerDefaultModel(providerType, partner string) string {
	if providerType != "langchain" {
		return ""
	}
	return provider.DefaultModelFor(partner)
}

// PingTestProvider tests connectivity for a provider config WITHOUT saving it first.
func (h *Handler) PingTestProvider(c fiber.Ctx) error {
	var req struct {
		Type     string `json:"type"`
		APIKey   string `json:"api_key"`
		Model    string `json:"model"`
		BaseURL  string `json:"base_url"`
		Partner  string `json:"partner"`
		APIStyle string `json:"api_style"`
	}
	if err := c.Bind().JSON(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{"message": "invalid request body"},
		})
	}

	if req.Type == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{"message": "type is required"},
		})
	}

	if !h.eng.ProviderRegistry.Has(req.Type) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{"message": "unsupported provider type"},
		})
	}

	// langchain is the only registered type and needs a partner to build a
	// chat model; fail fast in the ok:false ping shape instead of letting
	// provider construction fail with the same message.
	if req.Type == "langchain" && req.Partner == "" {
		return c.JSON(fiber.Map{
			"ok":    false,
			"error": "partner field required (one of: anthropic, openai, ollama, gemini)",
		})
	}

	// api_style follows the same save-validation rules (DSN_47 §3.1): only
	// the openai partner may carry it, and it must be a legal enum value.
	// Positioned after Registry.Has and before Registry.Create.
	if msg := validateAPIStyle(req.Type, req.Partner, req.APIStyle); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{"message": msg},
		})
	}

	model := req.Model
	if model == "" {
		model = providerDefaultModel(req.Type, req.Partner)
	}

	opts := &provider.QueryOptions{Model: model, BaseURL: req.BaseURL, APIKey: req.APIKey, Partner: req.Partner, APIStyle: req.APIStyle}

	ctx := c.Context()
	p, err := h.eng.ProviderRegistry.Create(req.Type, nil, opts)
	if err != nil {
		return c.JSON(fiber.Map{"ok": false, "error": err.Error()})
	}
	defer p.Close()

	if err := p.Ping(ctx); err != nil {
		return c.JSON(fiber.Map{"ok": false, "error": err.Error()})
	}
	return c.JSON(fiber.Map{"ok": true})
}
