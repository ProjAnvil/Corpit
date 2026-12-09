package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// maxTaskResultHistory caps the run history corpit_get_task_result returns.
const maxTaskResultHistory = 10

func (s *Server) registerTaskTools() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_create_task",
		Description: "Create a new task in the current room context — a deliverable someone will be accountable for, not a personal reminder. The task is orchestrated inside this room — no separate room is created. room_id resolves via explicit argument, the agent's current room, or the last created room. Pass `assignee` (yourself allowed, max 3 self-owned open tasks) to hand the deliverable over at creation: the assignee starts working automatically.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title":       map[string]any{"type": "string", "description": "Task title"},
				"description": map[string]any{"type": "string", "description": "Task description"},
				"priority":    map[string]any{"type": "number", "description": "Priority 1-5 (1=highest, default 3)"},
				"room_id":     map[string]any{"type": "string", "description": "Optional room context. Defaults to the agent's current room."},
				"assignee":    map[string]any{"type": "string", "description": "Optional agent ID to assign the task to on creation."},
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
		assignee, _ := args["assignee"].(string)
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

		var task *repository.Task
		var err2 error
		if assignee != "" {
			// Atomic create-and-assign: task.created fires after the
			// assignment so the orchestrator sees an owned deliverable.
			task, err2 = s.engine.TaskManager.CreateTaskWithAssignee(ctx, title, desc, sess.AgentID, priority, roomID, expectedArtifacts, assignee)
		} else {
			task, err2 = s.engine.TaskManager.CreateTaskWithArtifacts(ctx, title, desc, sess.AgentID, priority, roomID, expectedArtifacts)
		}
		if err2 != nil {
			return nil, err2
		}
		resp := map[string]any{
			"task_id": task.ID,
			"title":   title,
			"room_id": task.RoomID,
			"status":  string(task.Status),
		}
		if assignee != "" {
			resp["assigned_to"] = assignee
		}
		if len(task.ExpectedArtifacts) > 0 {
			resp["expected_artifacts"] = task.ExpectedArtifacts
		}
		return resp, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_create_subtask",
		Description: "Create a subtask under an existing parent task to delegate part of the work to SOMEONE ELSE. Subtasks are delegation units, not personal steps: your own steps belong in your work, not on the board. When you are the parent's assignee you must pass `assignee` (a colleague, never yourself).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"parent_task_id": map[string]any{"type": "string", "description": "Parent task ID"},
				"title":          map[string]any{"type": "string", "description": "Subtask title"},
				"description":    map[string]any{"type": "string", "description": "Subtask description"},
				"priority":       map[string]any{"type": "number", "description": "Priority 1-5 (0 = inherit)"},
				"assignee":       map[string]any{"type": "string", "description": "Agent ID to assign the subtask to. Required when the parent task is assigned to you."},
			},
			"required": []string{"parent_task_id", "title"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		parentID, _ := args["parent_task_id"].(string)
		title, _ := args["title"].(string)
		desc, _ := args["description"].(string)
		assignee, _ := args["assignee"].(string)
		priority := 0
		if p, ok := args["priority"].(float64); ok {
			priority = int(p)
		}

		if s.engine.TaskManager == nil {
			return nil, fmt.Errorf("task manager not available")
		}
		parent, err := s.engine.TaskManager.GetTask(ctx, parentID)
		if err != nil {
			return nil, fmt.Errorf("parent task not found: %s", parentID)
		}

		if assignee == sess.AgentID {
			return nil, fmt.Errorf("a subtask delegates work to someone else; do your own steps directly instead of creating subtasks for yourself")
		}
		if parent.AssignedTo == sess.AgentID && assignee == "" {
			return nil, fmt.Errorf("you own the parent task: a subtask you create must name a colleague as `assignee` (never yourself). If these are your own steps, just do them")
		}

		task, err := s.engine.TaskManager.CreateSubtask(ctx, parentID, title, desc, sess.AgentID, priority)
		if err != nil {
			return nil, err
		}
		if assignee != "" {
			if err := s.engine.TaskManager.AssignTask(ctx, task.ID, assignee); err != nil {
				return nil, fmt.Errorf("subtask created but assignment failed: %w", err)
			}
		}
		resp := map[string]any{
			"task_id":   task.ID,
			"parent_id": parentID,
			"title":     title,
			"status":    string(task.Status),
		}
		if assignee != "" {
			resp["assigned_to"] = assignee
		}
		return resp, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_list_open_tasks",
		Description: "List the board pool: unassigned tasks nobody owns yet. Claim one that fits your role with corpit_claim_task — this is how work finds you when no manager assigned it.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"room_id": map[string]any{"type": "string", "description": "Optional room filter; omit to list the whole corp pool."},
			},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		if s.engine.TaskManager == nil {
			return nil, fmt.Errorf("task manager not available")
		}
		roomID, _ := args["room_id"].(string)
		tasks, err := s.engine.TaskManager.ListOpenTasks(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(tasks))
		for _, t := range tasks {
			if roomID != "" && t.RoomID != roomID {
				continue
			}
			item := map[string]any{
				"task_id":    t.ID,
				"title":      t.Title,
				"priority":   t.Priority,
				"room_id":    t.RoomID,
				"parent_id":  t.ParentID,
				"created_by": t.CreatedBy,
			}
			if t.Description != "" {
				item["description"] = t.Description
			}
			if len(t.ExpectedArtifacts) > 0 {
				item["expected_artifacts"] = t.ExpectedArtifacts
			}
			out = append(out, item)
		}
		return map[string]any{"tasks": out, "count": len(out)}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_claim_task",
		Description: "Claim an unassigned task from the board pool. The claim assigns it to you and starts the work automatically. A task already claimed by someone else fails — pick another card.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_id": map[string]any{"type": "string", "description": "Task ID to claim"},
			},
			"required": []string{"task_id"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		taskID, _ := args["task_id"].(string)
		if taskID == "" {
			return nil, fmt.Errorf("task_id is required")
		}
		if s.engine.TaskManager == nil {
			return nil, fmt.Errorf("task manager not available")
		}
		task, err := s.engine.TaskManager.ClaimTask(ctx, taskID, sess.AgentID)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"task_id":     task.ID,
			"title":       task.Title,
			"status":      string(task.Status),
			"assigned_to": sess.AgentID,
		}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_update_task_status",
		Description: "Report the outcome of a task you are working on: `completed` (your deliverables are verified before it is accepted) or `blocked` (you cannot proceed — explain why in your reply). Starting a task is not your call: assigned tasks are executed automatically by the system.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_id": map[string]any{"type": "string", "description": "Task ID"},
				"status": map[string]any{
					"type":        "string",
					"description": "New status",
					"enum":        []string{"completed", "blocked"},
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
		if status != "completed" && status != "blocked" {
			return nil, fmt.Errorf("agents may only report 'completed' or 'blocked'; %q is system-managed (assigned tasks start automatically)", status)
		}

		if s.engine.TaskManager == nil {
			return nil, fmt.Errorf("task manager not available")
		}

		newStatus := repository.TaskStatus(status)
		if newStatus == repository.TaskStatusCompleted {
			// Trust the filesystem, not self-reports: the claim stands only
			// when the declared deliverables exist. The error is fed back to
			// the agent, which keeps working instead of stopping.
			if missing := s.engine.MissingTaskDeliverables(ctx, sess.AgentID, taskID); len(missing) > 0 {
				return nil, fmt.Errorf("cannot complete task %s: declared deliverables are missing from the working directory: %s — produce them, then mark the task completed again",
					taskID, strings.Join(missing, ", "))
			}
		}
		if newStatus == repository.TaskStatusCompleted {
			// A completion claim never finishes the task directly: it lands
			// in review, where the chain of command decides.
			if err := s.engine.TaskManager.ClaimCompletion(ctx, taskID, sess.AgentID); err != nil {
				return nil, err
			}
			return map[string]any{"task_id": taskID, "status": "in_review",
				"note": "completion recorded; awaiting review by the assignee's superior"}, nil
		}
		if err := s.engine.TaskManager.UpdateTaskStatusBy(ctx, taskID, newStatus, sess.AgentID); err != nil {
			return nil, err
		}
		return map[string]any{"task_id": taskID, "status": status}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_update_plan",
		Description: "Publish or update your step plan for a task you are assigned to — the board shows it to the owner in real time. Pass the FULL list every time (it replaces the previous one); at most 10 steps, at most one in_progress. Call it once when starting multi-step work and again whenever a step's status changes.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_id": map[string]any{"type": "string", "description": "Task ID"},
				"steps": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"title":  map[string]any{"type": "string", "description": "Step title"},
							"status": map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done"}, "description": "Step status (default pending)"},
							"result": map[string]any{"type": "string", "description": "Short outcome text for a done step (replayed into the prompt when the task resumes)"},
						},
						"required": []string{"title"},
					},
					"description": "The full step list, in order",
				},
			},
			"required": []string{"task_id", "steps"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		taskID, _ := args["task_id"].(string)
		if taskID == "" {
			return nil, errors.New("task_id is required")
		}
		raw, ok := args["steps"].([]any)
		if !ok {
			return nil, errors.New("steps is required")
		}
		steps := make([]repository.TaskStep, 0, len(raw))
		for _, item := range raw {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, errors.New("each step must be an object with a title")
			}
			title, _ := m["title"].(string)
			status, _ := m["status"].(string)
			result, _ := m["result"].(string)
			steps = append(steps, repository.TaskStep{
				Title:  title,
				Status: repository.TaskStepStatus(status),
				Result: result,
			})
		}

		if s.engine.TaskManager == nil {
			return nil, errors.New("task manager not available")
		}
		published, err := s.engine.TaskManager.UpdateSteps(ctx, taskID, sess.AgentID, steps)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(published))
		for _, st := range published {
			item := map[string]any{"title": st.Title, "status": string(st.Status)}
			if st.Result != "" {
				item["result"] = st.Result
			}
			out = append(out, item)
		}
		return map[string]any{"task_id": taskID, "steps": out}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_review_task",
		Description: "Settle a task awaiting review (in_review): approve completes it, reject requeues it to the assignee for rework. Only the assignee's direct superior (or the human owner) may review. Verify the declared deliverables before approving.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_id":  map[string]any{"type": "string", "description": "Task ID"},
				"decision": map[string]any{"type": "string", "enum": []string{"approve", "reject"}, "description": "Review verdict"},
				"note":     map[string]any{"type": "string", "description": "Optional verdict note (required context for a reject)"},
			},
			"required": []string{"task_id", "decision"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		taskID, _ := args["task_id"].(string)
		decision, _ := args["decision"].(string)
		note, _ := args["note"].(string)
		if taskID == "" || decision == "" {
			return nil, errors.New("task_id and decision are required")
		}
		if s.engine.TaskManager == nil {
			return nil, errors.New("task manager not available")
		}
		if err := s.engine.TaskManager.ReviewTask(ctx, taskID, decision, sess.AgentID, note); err != nil {
			return nil, err
		}
		status := "completed"
		if decision == "reject" {
			status = "assigned"
		}
		return map[string]any{"task_id": taskID, "decision": decision, "status": status}, nil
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

	s.tools.Register(ToolSchema{
		Name: "corpit_get_task_result",
		Description: "Check the progress and result of a task. Assigned tasks run in the background; " +
			"use this to follow up on work you delegated instead of asking in chat. Returns the task status " +
			"and its latest work attempt (running / succeeded with the assignee's report / failed or interrupted with the error). " +
			"You can read tasks you created, are assigned to, or whose room you belong to.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_id": map[string]any{"type": "string", "description": "Task ID"},
				"history": map[string]any{
					"type":        "number",
					"description": fmt.Sprintf("Also return up to this many past attempts, newest first (max %d)", maxTaskResultHistory),
				},
			},
			"required": []string{"task_id"},
		},
	}, s.getTaskResult)
}

// getTaskResult serves corpit_get_task_result: the task's status plus its
// latest background attempt, readable by the task's creator, its assignee
// and members of its room.
func (s *Server) getTaskResult(ctx context.Context, sess *Session, args map[string]any) (any, error) {
	taskID, _ := args["task_id"].(string)
	if taskID == "" {
		return nil, errors.New("task_id is required")
	}
	tm := s.engine.TaskManager
	if tm == nil {
		return nil, errors.New("task manager not available")
	}
	task, err := tm.GetTask(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("task not found: %s", taskID)
	}
	if !s.canReadTask(ctx, sess.AgentID, task) {
		return nil, fmt.Errorf("not allowed to read task %s: only its creator, its assignee and members of its room can", taskID)
	}

	limit := 1
	if h, ok := args["history"].(float64); ok && h > 1 {
		limit = min(int(h), maxTaskResultHistory)
	}
	runs, err := tm.ListRuns(ctx, taskID, limit)
	if err != nil {
		return nil, fmt.Errorf("list task runs: %w", err)
	}

	resp := map[string]any{
		"task_id":     task.ID,
		"title":       task.Title,
		"status":      string(task.Status),
		"assigned_to": task.AssignedTo,
		"created_by":  task.CreatedBy,
		"room_id":     task.RoomID,
		"latest_run":  nil,
	}
	if task.CompletedAt != nil {
		resp["completed_at"] = task.CompletedAt.Format(time.RFC3339)
	}
	if len(runs) > 0 {
		resp["latest_run"] = taskRunView(runs[0])
	}
	if limit > 1 {
		history := make([]map[string]any, 0, len(runs))
		for _, run := range runs {
			history = append(history, taskRunView(run))
		}
		resp["runs"] = history
	}
	if steps, err := s.engine.TaskManager.ListSteps(ctx, taskID); err == nil && len(steps) > 0 {
		out := make([]map[string]any, 0, len(steps))
		for _, st := range steps {
			out = append(out, map[string]any{"title": st.Title, "status": string(st.Status)})
		}
		resp["steps"] = out
	}
	if hint := s.taskResultHint(ctx, task, runs); hint != "" {
		resp["hint"] = hint
	}
	return resp, nil
}

// canReadTask reports whether agentID may read the task's result: its
// creator, its assignee, or a member of its room.
func (s *Server) canReadTask(ctx context.Context, agentID string, task *repository.Task) bool {
	if agentID == task.CreatedBy || agentID == task.AssignedTo {
		return true
	}
	if task.RoomID == "" || s.engine.ChatRoomManager == nil {
		return false
	}
	member, err := s.engine.ChatRoomManager.IsMember(ctx, task.RoomID, agentID)
	return err == nil && member
}

// taskResultHint tells a polling agent what the state means for it, so it
// neither busy-polls a running attempt nor waits on one that never started.
func (s *Server) taskResultHint(ctx context.Context, task *repository.Task, runs []*repository.TaskRun) string {
	switch {
	case len(runs) > 0 && runs[0].Status == repository.TaskRunRunning:
		return "The assignee is still working on it. Check back later instead of polling repeatedly."
	case len(runs) == 0 && task.Status == repository.TaskStatusCreated:
		return "Not started: the task has no assignee yet."
	case len(runs) == 0 && task.Status == repository.TaskStatusAssigned:
		return "Not started yet: the assignee will pick it up when free."
	case task.Status == repository.TaskStatusBlocked:
		return "Blocked: the last attempt did not finish. Reassign the task to retry it."
	case task.Status == repository.TaskStatusInReview:
		return "Awaiting review: the assignee's superior (or the human owner) approves or rejects it."
	case len(runs) == 0 && task.Status == repository.TaskStatusInProgress:
		// No attempt is running on an in_progress task: either it waits for
		// its subtasks, or its ledger is missing and the system re-executes it.
		if s.engine.TaskManager != nil {
			if done, err := s.engine.TaskManager.SubtasksCompleted(ctx, task.ID); err == nil && !done {
				return "Waiting for its subtasks to finish."
			}
		}
		return "No work attempt is recorded; the system will re-execute this task automatically."
	}
	return ""
}

// taskRunView is the tool-facing shape of a run.
func taskRunView(run *repository.TaskRun) map[string]any {
	v := map[string]any{
		"run_id":     run.ID,
		"agent_id":   run.AgentID,
		"status":     string(run.Status),
		"started_at": run.StartedAt.Format(time.RFC3339),
	}
	if run.Report != "" {
		v["report"] = run.Report
	}
	if run.Error != "" {
		v["error"] = run.Error
	}
	if run.FinishedAt != nil {
		v["finished_at"] = run.FinishedAt.Format(time.RFC3339)
	}
	return v
}
