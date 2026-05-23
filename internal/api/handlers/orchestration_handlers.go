package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// OrchestrationHandler handles task orchestration API endpoints.
type OrchestrationHandler struct {
	orchestrator *engine.TaskOrchestrator
}

// NewOrchestrationHandler creates a new OrchestrationHandler backed by the given orchestrator.
func NewOrchestrationHandler(orchestrator *engine.TaskOrchestrator) *OrchestrationHandler {
	return &OrchestrationHandler{orchestrator: orchestrator}
}

// GetOrchestrationState returns the current orchestration state for a task.
func (oh *OrchestrationHandler) GetOrchestrationState(c fiber.Ctx) error {
	taskID := c.Params("id")
	if taskID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "task id required"})
	}

	state, err := oh.orchestrator.GetState(taskID)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{
		"task_id":     state.TaskID,
		"room_id":     state.RoomID,
		"stage":       state.Stage,
		"ceo_id":      state.CEOID,
		"subtasks":    state.Subtasks,
		"assignees":   state.Assignees,
		"created_at":  state.CreatedAt,
		"updated_at":  state.UpdatedAt,
	})
}

// ApprovePlan approves the orchestration plan and advances to the assigning stage.
func (oh *OrchestrationHandler) ApprovePlan(c fiber.Ctx) error {
	taskID := c.Params("id")
	if taskID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "task id required"})
	}

	if err := oh.orchestrator.ApprovePlan(taskID); err != nil {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "approved", "task_id": taskID})
}

// RejectPlan rejects the orchestration plan and sends feedback to the CEO.
func (oh *OrchestrationHandler) RejectPlan(c fiber.Ctx) error {
	taskID := c.Params("id")
	if taskID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "task id required"})
	}

	var body struct {
		Feedback string `json:"feedback"`
	}
	if err := c.Bind().JSON(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	if body.Feedback == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "feedback required"})
	}

	if err := oh.orchestrator.RejectPlan(taskID, body.Feedback); err != nil {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "rejected", "task_id": taskID})
}
