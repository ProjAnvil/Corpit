package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/memory"
)

// ---------------------------------------------------------------------------
// Corp memory-engine configuration (PATCH /corps/:id/memory-engine)
// ---------------------------------------------------------------------------

// updateMemoryEngineReq is the request body for PATCH /corps/:id/memory-engine.
// The memory_engine field follows the same JSON shape as the corp creation
// payload and the EngineConfig persisted in Corp.Config.
type updateMemoryEngineReq struct {
	MemoryEngine *memory.EngineConfig `json:"memory_engine"`
}

// UpdateCorpMemoryEngine updates the corp's memory_engine configuration and
// triggers a runtime engine reload.
//
// The reload is atomic: Manager.ReplaceEngine takes the write lock to
// serialize with concurrent Store/Search operations, so agents actively using
// memory during the swap will complete their operation on the old engine and
// see the new engine on the next call.
//
// DSN_38 fail-fast: a LadyM construction failure (bad config, unreachable
// embedding provider) returns 500 with the underlying error — the persisted
// config IS updated but the old engine keeps running; the operator can fix
// the config and retry.
func (h *Handler) UpdateCorpMemoryEngine(c fiber.Ctx) error {
	corpID := c.Params("id")
	if corpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
	}

	var req updateMemoryEngineReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	ctx := c.Context()

	// DSN_47 T35: validate BEFORE persisting. Previously the handler wrote
	// the config first and only the reload failed — a removed engine type
	// dirtied Corp.Config and left a poisoned segment. The error text is the
	// factory's RemovedEngineTypeError so the two surfaces cannot drift.
	if req.MemoryEngine != nil && !memory.ValidType(req.MemoryEngine.Type) {
		return fiber.NewError(fiber.StatusInternalServerError,
			memory.RemovedEngineTypeError(req.MemoryEngine.Type).Error())
	}

	// Persist the new config.
	if err := h.eng.CorpManager.UpdateCorpMemoryEngine(ctx, corpID, req.MemoryEngine); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	// Atomically swap the running engine.
	if err := h.eng.ReloadMemoryEngine(ctx, corpID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	// Report the active engine type so the frontend can decide whether to
	// prompt for reindex.
	engineType := "ladym"
	if req.MemoryEngine != nil && req.MemoryEngine.Type != "" {
		engineType = req.MemoryEngine.Type
	}

	return c.JSON(fiber.Map{
		"ok":          true,
		"corp_id":     corpID,
		"engine_type": engineType,
	})
}

// ---------------------------------------------------------------------------
// Corp memory-engine read (GET /corps/:id/memory-engine)
// ---------------------------------------------------------------------------

// GetCorpMemoryEngine returns the corp's persisted memory_engine configuration
// in the same JSON shape consumed by PATCH /corps/:id/memory-engine, so the
// frontend can populate the form on page open without a separate DTO.
//
// Corps without a memory_engine segment receive `{"type":"ladym"}` so the
// response always carries a concrete engine type — the frontend does not have
// to special-case "no config".
func (h *Handler) GetCorpMemoryEngine(c fiber.Ctx) error {
	corpID := c.Params("id")
	if corpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
	}

	ctx := c.Context()
	cfg, err := h.eng.CorpManager.GetCorpMemoryEngine(ctx, corpID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(cfg)
}

// ---------------------------------------------------------------------------
// Memory reindex (POST /corps/:id/memory/reindex)
// ---------------------------------------------------------------------------

// reindexReq is the optional request body for POST /corps/:id/memory/reindex.
// When owner_id and scope are omitted, the reindex scans all memories.
type reindexReq struct {
	OwnerID string `json:"owner_id,omitempty"`
	Scope   string `json:"scope,omitempty"`
}

// ReindexCorpMemory triggers an asynchronous reindex of the corp's memories
// into the vector index. The response returns immediately with the job status;
// the frontend polls the same endpoint to observe progress.
//
// If a reindex is already running, the endpoint returns the current job's
// status without starting a duplicate.
func (h *Handler) ReindexCorpMemory(c fiber.Ctx) error {
	corpID := c.Params("id")
	if corpID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "corp id is required")
	}

	var req reindexReq
	// Body is optional; ignore bind errors (empty body is valid).
	_ = c.Bind().JSON(&req)

	ctx := c.Context()
	status := h.eng.StartReindex(ctx, req.OwnerID, req.Scope)

	return c.JSON(status)
}

// GetReindexStatus returns the status of the most recent or currently running
// reindex job for the corp. Returns 404 if no reindex has been started.
func (h *Handler) GetReindexStatus(c fiber.Ctx) error {
	status := h.eng.GetReindexStatus()
	if status == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"status": "no reindex job",
		})
	}
	return c.JSON(status)
}

// ---------------------------------------------------------------------------
// Embedding model probe (POST /memory/probe-embedding-models)
// ---------------------------------------------------------------------------

// probeReq is the request body for POST /memory/probe-embedding-models.
type probeReq struct {
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"api_key,omitempty"`
}

// ProbeEmbeddingModels proxies a model-list request to the given embedding
// provider (ollama or openai-compatible). It is stateless: it does not read
// any saved corp configuration — the caller supplies provider + baseURL +
// apiKey, and the endpoint returns the list of available models.
//
// This endpoint exists so the frontend can populate a model dropdown before
// the user saves the corp configuration.
func (h *Handler) ProbeEmbeddingModels(c fiber.Ctx) error {
	var req probeReq
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if req.Provider == "" {
		return fiber.NewError(fiber.StatusBadRequest, "provider is required (openai|ollama)")
	}
	if req.BaseURL == "" {
		return fiber.NewError(fiber.StatusBadRequest, "base_url is required")
	}

	ctx := c.Context()
	models, err := memory.ProbeEmbeddingModels(ctx, req.Provider, req.BaseURL, req.APIKey)
	if err != nil {
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}

	return c.JSON(fiber.Map{"models": models})
}
