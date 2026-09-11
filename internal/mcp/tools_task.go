package mcp

import (
	"context"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func (s *Server) registerTaskTools() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_create_task",
		Description: "Create a new task in the current room context. The task is orchestrated inside this room — no separate room is created. room_id resolves via explicit argument, the agent's current room, or the last created room.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title":       map[string]any{"type": "string", "description": "Task title"},
				"description": map[string]any{"type": "string", "description": "Task description"},
				"priority":    map[string]any{"type": "number", "description": "Priority 1-5 (1=highest, default 3)"},
				"room_id":     map[string]any{"type": "string", "description": "Optional room context. Defaults to the agent's current room."},
				"expected_artifacts": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Deliverable file paths (relative to the working directory) the task must produce before completion is accepted. The system verifies these files exist when the assignee claims completion — missing files block the completion claim.",
				},
			},
			"required": []string{"title"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		title, _ := args["title"].(string)
		desc, _ := args["description"].(string)
		priority := 3
		if p, ok := args["priority"].(float64); ok && p > 0 {
			priority = int(p)
		}
		var expectedArtifacts []string
		if raw, ok := args["expected_artifacts"].([]any); ok {
			for _, item := range raw {
				if p, ok := item.(string); ok && p != "" {
					expectedArtifacts = append(expectedArtifacts, p)
				}
			}
		}

		if s.engine.TaskManager == nil {
			return nil, fmt.Errorf("task manager not available")
		}

		// A task must be bound to a room context (the room it is created in).
		// Resolve via the same three-layer fallback as other room-scoped tools.
		roomID, err := s.resolveRoomID(sess, args)
		if err != nil {
			return nil, fmt.Errorf("task requires a room context: %w", err)
		}

		task, err := s.engine.TaskManager.CreateTaskWithArtifacts(ctx, title, desc, sess.AgentID, priority, roomID, expectedArtifacts)
		if err != nil {
			return nil, err
		}
		resp := map[string]any{
			"task_id": task.ID,
			"title":   title,
			"room_id": task.RoomID,
			"status":  string(task.Status),
		}
		if len(task.ExpectedArtifacts) > 0 {
			resp["expected_artifacts"] = task.ExpectedArtifacts
		}
		return resp, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_create_subtask",
		Description: "Create a subtask under an existing parent task",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"parent_task_id": map[string]any{"type": "string", "description": "Parent task ID"},
				"title":          map[string]any{"type": "string", "description": "Subtask title"},
				"description":    map[string]any{"type": "string", "description": "Subtask description"},
				"priority":       map[string]any{"type": "number", "description": "Priority 1-5 (0 = inherit)"},
			},
			"required": []string{"parent_task_id", "title"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		parentID, _ := args["parent_task_id"].(string)
		title, _ := args["title"].(string)
		desc, _ := args["description"].(string)
		priority := 0
		if p, ok := args["priority"].(float64); ok {
			priority = int(p)
		}

		if s.engine.TaskManager == nil {
			return nil, fmt.Errorf("task manager not available")
		}

		task, err := s.engine.TaskManager.CreateSubtask(ctx, parentID, title, desc, sess.AgentID, priority)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"task_id":   task.ID,
			"parent_id": parentID,
			"title":     title,
			"status":    string(task.Status),
		}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_update_task_status",
		Description: "Update the status of a task (in_progress, in_review, completed, blocked)",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_id": map[string]any{"type": "string", "description": "Task ID"},
				"status": map[string]any{
					"type":        "string",
					"description": "New status",
					"enum":        []string{"in_progress", "in_review", "completed", "blocked"},
				},
			},
			"required": []string{"task_id", "status"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		taskID, _ := args["task_id"].(string)
		status, _ := args["status"].(string)
		if taskID == "" || status == "" {
			return nil, fmt.Errorf("task_id and status are required")
		}

		if s.engine.TaskManager == nil {
			return nil, fmt.Errorf("task manager not available")
		}

		if err := s.engine.TaskManager.UpdateTaskStatus(ctx, taskID, repository.TaskStatus(status)); err != nil {
			return nil, err
		}
		return map[string]any{"task_id": taskID, "status": status}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_assign_task",
		Description: "Assign a task to an agent",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_id":  map[string]any{"type": "string", "description": "Task ID"},
				"agent_id": map[string]any{"type": "string", "description": "Agent ID to assign to"},
			},
			"required": []string{"task_id", "agent_id"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		taskID, _ := args["task_id"].(string)
		agentID, _ := args["agent_id"].(string)
		if taskID == "" || agentID == "" {
			return nil, fmt.Errorf("task_id and agent_id are required")
		}

		if s.engine.TaskManager == nil {
			return nil, fmt.Errorf("task manager not available")
		}

		if err := s.engine.TaskManager.AssignTask(ctx, taskID, agentID); err != nil {
			return nil, err
		}
		return map[string]any{"task_id": taskID, "assigned_to": agentID}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_list_my_tasks",
		Description: "List tasks assigned to you",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		if s.engine.TaskManager == nil {
			return nil, fmt.Errorf("task manager not available")
		}

		tasks, err := s.engine.TaskManager.ListTasksByAssignee(ctx, sess.AgentID)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(tasks))
		for _, t := range tasks {
			out = append(out, map[string]any{
				"task_id":    t.ID,
				"title":      t.Title,
				"status":     string(t.Status),
				"priority":   t.Priority,
				"parent_id":  t.ParentID,
				"created_by": t.CreatedBy,
			})
		}
		return map[string]any{"tasks": out}, nil
	})
}
