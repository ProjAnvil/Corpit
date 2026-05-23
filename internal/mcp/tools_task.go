package mcp

import (
	"context"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func (s *Server) registerTaskTools() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_create_task",
		Description: "Create a new task, optionally with an auto-created discussion room",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title":       map[string]any{"type": "string", "description": "Task title"},
				"description": map[string]any{"type": "string", "description": "Task description"},
				"priority":    map[string]any{"type": "number", "description": "Priority 1-5 (1=highest, default 3)"},
				"auto_room":   map[string]any{"type": "boolean", "description": "Create an associated chat room (default true)"},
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
		autoRoom := true
		if ar, ok := args["auto_room"].(bool); ok {
			autoRoom = ar
		}

		if s.engine.TaskManager == nil {
			return nil, fmt.Errorf("task manager not available")
		}

		task, err := s.engine.TaskManager.CreateTask(ctx, title, desc, sess.AgentID, priority, autoRoom)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"task_id": task.ID,
			"title":   title,
			"room_id": task.RoomID,
			"status":  string(task.Status),
		}, nil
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
