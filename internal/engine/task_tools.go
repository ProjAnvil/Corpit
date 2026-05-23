package engine

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// CreateTaskTools returns MCP tool definitions for task operations.
// These tools allow agents to manage tasks, subtasks, and artifacts.
func CreateTaskTools(agentID string, taskMgr *TaskManager, permMgr *PermissionManager) []provider.ToolDefinition {
	return []provider.ToolDefinition{
		{
			Name:        "create_subtask",
			Description: "Break down a task into a smaller subtask",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"parent_task_id": map[string]any{"type": "string", "description": "The parent task ID to decompose"},
					"title":          map[string]any{"type": "string", "description": "Title of the subtask"},
					"description":    map[string]any{"type": "string", "description": "Detailed description of the subtask"},
					"priority":       map[string]any{"type": "number", "description": "Priority 1-5 (1=highest)"},
				},
				"required": []string{"parent_task_id", "title"},
			},
			Handler: WithPermission(permMgr, agentID, ResourceTask, ActionCreate,
				func(ctx context.Context, args map[string]any) (map[string]any, error) {
					parentID, _ := args["parent_task_id"].(string)
					title, _ := args["title"].(string)
					desc, _ := args["description"].(string)
					priority := 0
					if p, ok := args["priority"].(float64); ok {
						priority = int(p)
					}

					task, err := taskMgr.CreateSubtask(ctx, parentID, title, desc, agentID, priority)
					if err != nil {
						return nil, err
					}
					return toolTextResult(fmt.Sprintf("Subtask created: '%s' (id: %s)", title, task.ID)), nil
				}),
		},
		{
			Name:        "assign_task",
			Description: "Assign a task to a team member",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id":  map[string]any{"type": "string", "description": "The task ID to assign"},
					"agent_id": map[string]any{"type": "string", "description": "The agent ID to assign the task to"},
				},
				"required": []string{"task_id", "agent_id"},
			},
			Handler: WithPermission(permMgr, agentID, ResourceTask, ActionAssign,
				func(ctx context.Context, args map[string]any) (map[string]any, error) {
					taskID, _ := args["task_id"].(string)
					targetAgent, _ := args["agent_id"].(string)

					if err := taskMgr.AssignTask(ctx, taskID, targetAgent); err != nil {
						return nil, err
					}
					return toolTextResult(fmt.Sprintf("Task %s assigned to agent %s", taskID, targetAgent)), nil
				}),
		},
		{
			Name:        "update_task_status",
			Description: "Update the status of a task (in_progress, in_review, completed, blocked)",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{"type": "string", "description": "The task ID to update"},
					"status": map[string]any{
						"type":        "string",
						"description": "New status: in_progress, in_review, completed, blocked",
						"enum":        []string{"in_progress", "in_review", "completed", "blocked"},
					},
				},
				"required": []string{"task_id", "status"},
			},
			Handler: WithPermission(permMgr, agentID, ResourceTask, ActionUpdate,
				func(ctx context.Context, args map[string]any) (map[string]any, error) {
					taskID, _ := args["task_id"].(string)
					status, _ := args["status"].(string)

					if err := taskMgr.UpdateTaskStatus(ctx, taskID, repository.TaskStatus(status)); err != nil {
						return nil, err
					}
					return toolTextResult(fmt.Sprintf("Task %s status updated to %s", taskID, status)), nil
				}),
		},
		{
			Name:        "report_progress",
			Description: "Report progress on a task to your supervisor via the task's chat room",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{"type": "string", "description": "The task ID to report on"},
					"report":  map[string]any{"type": "string", "description": "Progress report content"},
				},
				"required": []string{"task_id", "report"},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				taskID, _ := args["task_id"].(string)
				report, _ := args["report"].(string)

				task, err := taskMgr.GetTask(ctx, taskID)
				if err != nil {
					return nil, fmt.Errorf("get task: %w", err)
				}

				if task.RoomID != "" && taskMgr.chatMgr != nil {
					content := fmt.Sprintf("📊 Progress Report on '%s':\n%s", task.Title, report)
					meta := TaskMessageMeta{
						TaskID: taskID,
						Action: "progress",
					}
					taskMgr.chatMgr.SendTaskMessage(ctx, task.RoomID, agentID, content, meta)
					return toolTextResult("Progress report sent to task room"), nil
				}
				return toolTextResult("Progress report logged (no room associated)"), nil
			},
		},
		{
			Name:        "list_my_tasks",
			Description: "List your currently assigned tasks",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				tasks, err := taskMgr.ListTasksByAssignee(ctx, agentID)
				if err != nil {
					return nil, err
				}

				type taskInfo struct {
					ID       string `json:"id"`
					Title    string `json:"title"`
					Status   string `json:"status"`
					Priority int    `json:"priority"`
				}

				infos := make([]taskInfo, len(tasks))
				for i, t := range tasks {
					infos[i] = taskInfo{ID: t.ID, Title: t.Title, Status: string(t.Status), Priority: t.Priority}
				}

				data, _ := json.Marshal(infos)
				return toolTextResult(fmt.Sprintf("Your tasks (%d):\n%s", len(tasks), string(data))), nil
			},
		},
		{
			Name:        "create_artifact",
			Description: "Submit a work product (code, document, design) attached to a task",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{"type": "string", "description": "The task this artifact belongs to"},
					"type":    map[string]any{"type": "string", "description": "Artifact type: code, document, design"},
					"name":    map[string]any{"type": "string", "description": "Name/title of the artifact"},
					"content": map[string]any{"type": "string", "description": "The artifact content"},
				},
				"required": []string{"task_id", "type", "name", "content"},
			},
			Handler: WithPermission(permMgr, agentID, ResourceArtifact, ActionCreate,
				func(ctx context.Context, args map[string]any) (map[string]any, error) {
					taskID, _ := args["task_id"].(string)
					artType, _ := args["type"].(string)
					name, _ := args["name"].(string)
					content, _ := args["content"].(string)

					artifact, err := taskMgr.CreateArtifact(ctx, taskID, agentID, artType, name, content)
					if err != nil {
						return nil, err
					}

					// Post artifact announcement to task room
					task, taskErr := taskMgr.GetTask(ctx, taskID)
					if taskErr == nil && task.RoomID != "" && taskMgr.chatMgr != nil {
						announcement := fmt.Sprintf("📦 New Artifact: **%s** (type: %s)\nAttached to task '%s'", name, artType, task.Title)
						meta := ArtifactMessageMeta{
							ArtifactID: artifact.ID,
							TaskID:     taskID,
							Type:       artType,
							Name:       name,
						}
						taskMgr.chatMgr.SendArtifactMessage(ctx, task.RoomID, agentID, announcement, meta)
					}

					return toolTextResult(fmt.Sprintf("Artifact '%s' created (id: %s)", name, artifact.ID)), nil
				}),
		},
	}
}
