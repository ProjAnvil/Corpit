package handlers

// trusted_zone_handlers.go — DSN_26 I7-followup: expose the agent-scoped
// TrustedZone list (L3) over HTTP so the boundary visualization can render
// real data and the operator can revoke a remembered directory from the UI.
//
// Routes (registered in internal/api/server.go):
//
//	GET    /api/v1/agents/:id/trusted-zones      → ListTrustedZones
//	DELETE /api/v1/agents/:id/trusted-zones/:zid → RemoveTrustedZone
//
// The handlers are deliberately thin: parameter validation + response
// serialization only (development-conventions.md). All business logic lives
// in engine.SandboxManager, which the handler reaches through the engine
// instance injected at Handler construction.

import (
	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// trustedZoneDTO mirrors repository.SandboxZone with proper JSON tags. We keep
// a dedicated DTO (rather than tagging the repo struct) so the JSON contract
// is owned by the API layer and the storage schema can evolve independently.
type trustedZoneDTO struct {
	ID          string `json:"id"`
	AgentID     string `json:"agent_id"`
	ZonePath    string `json:"zone_path"`
	Permissions int    `json:"permissions"`
	Recursive   bool   `json:"recursive"`
	Description string `json:"description,omitempty"`
}

// permLabel returns a short, human-readable label for the permission bitmask
// (e.g. "rw" / "rwd" / "all"). The frontend re-derives the same info from the
// numeric `permissions` field, so this is purely a convenience for log/audit
// consumers; it is NOT relied on for correctness.
func permLabel(perms int) string {
	const (
		rBit = 1
		wBit = 2
		dBit = 4
		xBit = 8
	)
	if perms&(rBit|wBit|dBit|xBit) == (rBit | wBit | dBit | xBit) {
		return "all"
	}
	out := ""
	if perms&rBit != 0 {
		out += "r"
	}
	if perms&wBit != 0 {
		out += "w"
	}
	if perms&dBit != 0 {
		out += "d"
	}
	if perms&xBit != 0 {
		out += "x"
	}
	if out == "" {
		out = "none"
	}
	return out
}

func toTrustedZoneDTO(z *repository.SandboxZone) trustedZoneDTO {
	return trustedZoneDTO{
		ID:          z.ID,
		AgentID:     z.AgentID,
		ZonePath:    z.ZonePath,
		Permissions: z.Permissions,
		Recursive:   z.Recursive,
		Description: z.Description,
	}
}

// ListTrustedZones returns all trusted zones (L3 boundary directories) for the
// given agent. Responds with 200 and an empty array when the agent has no
// zones (the common case before the user approves any out-of-bounds path).
func (h *Handler) ListTrustedZones(c fiber.Ctx) error {
	if h.eng.SandboxManager == nil {
		return c.JSON(fiber.Map{"zones": []trustedZoneDTO{}, "permission_label": map[string]string{}})
	}
	agentID := c.Params("id")
	if agentID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "agent id is required")
	}

	zones, err := h.eng.SandboxManager.ListTrustedZones(c.Context(), agentID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	out := make([]trustedZoneDTO, 0, len(zones))
	labels := make(map[string]string, len(zones))
	for _, z := range zones {
		out = append(out, toTrustedZoneDTO(z))
		labels[z.ID] = permLabel(z.Permissions)
	}
	return c.JSON(fiber.Map{
		"zones":            out,
		"permission_label": labels,
	})
}

// RemoveTrustedZone deletes a single trusted zone by ID. After removal the
// agent's sandbox cache is invalidated, so subsequent tool calls to that path
// will once again be treated as out-of-bounds (and trigger the Ask loop).
func (h *Handler) RemoveTrustedZone(c fiber.Ctx) error {
	if h.eng.SandboxManager == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "sandbox manager not ready")
	}
	agentID := c.Params("id")
	zoneID := c.Params("zid")
	if agentID == "" || zoneID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "agent id and zone id are required")
	}

	if err := h.eng.SandboxManager.RemoveTrustedZone(c.Context(), agentID, zoneID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(fiber.Map{"ok": true})
}
