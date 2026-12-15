package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// ---------------------------------------------------------------------------
// Tool Approval endpoints (supervised permission mode)
// ---------------------------------------------------------------------------

// ListPendingApprovals returns all tool-use requests awaiting human decision.
func (h *Handler) ListPendingApprovals(c fiber.Ctx) error {
	if h.eng.ToolApproval == nil {
		return c.JSON(fiber.Map{"approvals": []any{}})
	}
	approvals := h.eng.ToolApproval.ListPending()
	return c.JSON(fiber.Map{"approvals": approvals})
}

// ResolveToolApproval delivers the human's decision for a pending approval.
// The request body is unchanged; manager.Resolve routes in-memory cards to
// their waiting goroutine and checkpoint-rehydrated cards to the provider's
// ResumeFromCheckpoint seam (DSN_55 §4.2).
func (h *Handler) ResolveToolApproval(c fiber.Ctx) error {
	if h.eng.ToolApproval == nil {
		return fiber.NewError(fiber.StatusNotFound, "tool approval manager not available")
	}

	approvalID := c.Params("id")

	var body struct {
		Decision string `json:"decision"`
		Message  string `json:"message"`
	}
	if err := c.Bind().JSON(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid JSON body")
	}

	decision := engine.ApprovalDecision(body.Decision)
	if !engine.ValidApprovalDecisions[decision] {
		return fiber.NewError(fiber.StatusBadRequest, "invalid decision: must be allow, deny, always_allow, or always_deny")
	}

	resp := engine.ApprovalResponse{
		Decision: decision,
		Message:  body.Message,
	}

	if err := h.eng.ToolApproval.Resolve(approvalID, resp); err != nil {
		if err == engine.ErrApprovalNotFound {
			return fiber.NewError(fiber.StatusNotFound, err.Error())
		}
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	return c.JSON(fiber.Map{"ok": true})
}

// ListApprovalRules returns all active session-scoped auto-approval rules.
func (h *Handler) ListApprovalRules(c fiber.Ctx) error {
	if h.eng.ToolApproval == nil {
		return c.JSON(fiber.Map{"rules": []any{}})
	}
	rules := h.eng.ToolApproval.ListSessionRules()
	return c.JSON(fiber.Map{"rules": rules})
}

// RemoveApprovalRule deletes a session-scoped auto-approval rule by ID.
func (h *Handler) RemoveApprovalRule(c fiber.Ctx) error {
	if h.eng.ToolApproval == nil {
		return fiber.NewError(fiber.StatusNotFound, "tool approval manager not available")
	}

	ruleID := c.Params("id")
	if err := h.eng.ToolApproval.RemoveSessionRule(ruleID); err != nil {
		if err == engine.ErrRuleNotFound {
			return fiber.NewError(fiber.StatusNotFound, err.Error())
		}
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	return c.JSON(fiber.Map{"ok": true})
}
