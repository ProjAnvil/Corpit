package engine

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// TaskManager manages task lifecycle: create, assign, decompose, report.
type TaskManager struct {
	taskRepo     *repository.TaskRepo
	artifactRepo *repository.ArtifactRepo
	chatMgr      *ChatRoomManager
	eventBus     *EventBus
	corpID       string
	logger       *slog.Logger
}

// NewTaskManager creates a new TaskManager.
func NewTaskManager(
	taskRepo *repository.TaskRepo,
	artifactRepo *repository.ArtifactRepo,
	chatMgr *ChatRoomManager,
	eventBus *EventBus,
	corpID string,
) *TaskManager {
	return &TaskManager{
		taskRepo:     taskRepo,
		artifactRepo: artifactRepo,
		chatMgr:      chatMgr,
		eventBus:     eventBus,
		corpID:       corpID,
		logger:       slog.With("component", "task_manager"),
	}
}

// CreateTask creates a new task bound to the given room context.
//
// roomID is the parent room this task lives in; it may be empty for legacy
// callers, but MCP/HTTP entry points are expected to validate a non-empty
// room_id before reaching here. The TaskManager never auto-creates a room for
// a task — that decision belongs to the caller.
func (tm *TaskManager) CreateTask(ctx context.Context, title, description, createdBy string, priority int, roomID string) (*repository.Task, error) {
	return tm.CreateTaskWithArtifacts(ctx, title, description, createdBy, priority, roomID, nil)
}

// CreateTaskWithArtifacts creates a task whose completion is gated on the
// expected artifacts existing under the assignee's working scope (checked
// by the Stop-hook artifact validator — harness ②). Artifact paths are
// relative to the working dir of the agent that will complete the task.
func (tm *TaskManager) CreateTaskWithArtifacts(ctx context.Context, title, description, createdBy string, priority int, roomID string, expectedArtifacts []string) (*repository.Task, error) {
	if priority == 0 {
		priority = 3
	}

	task := &repository.Task{
		CorpID:            tm.corpID,
		Title:             title,
		Description:       description,
		CreatedBy:         createdBy,
		Status:            repository.TaskStatusCreated,
		Priority:          priority,
		RoomID:            roomID,
		ExpectedArtifacts: expectedArtifacts,
	}
	if err := tm.taskRepo.Create(ctx, task); err != nil {
		return nil, fmt.Errorf("create task: %w", err)
	}

	tm.logger.Info("task created", "id", task.ID, "title", title, "by", createdBy, "room", roomID,
		"expected_artifacts", len(expectedArtifacts))
	tm.eventBus.Publish(Event{
		Type:   EventTaskCreated,
		CorpID: tm.corpID,
		Data:   task,
	})
	return task, nil
}

// CreateSubtask creates a child task under the given parent.
func (tm *TaskManager) CreateSubtask(ctx context.Context, parentID, title, description, createdBy string, priority int) (*repository.Task, error) {
	parent, err := tm.taskRepo.GetByID(ctx, parentID)
	if err != nil {
		return nil, fmt.Errorf("get parent task: %w", err)
	}

	if priority == 0 {
		priority = parent.Priority
	}

	task := &repository.Task{
		ParentID:    parentID,
		CorpID:      parent.CorpID,
		Title:       title,
		Description: description,
		CreatedBy:   createdBy,
		Status:      repository.TaskStatusCreated,
		Priority:    priority,
		RoomID:      parent.RoomID, // inherit parent's room
	}
	if err := tm.taskRepo.Create(ctx, task); err != nil {
		return nil, fmt.Errorf("create subtask: %w", err)
	}

	tm.logger.Info("subtask created", "id", task.ID, "parent", parentID, "title", title)
	tm.eventBus.Publish(Event{
		Type:   EventTaskCreated,
		CorpID: tm.corpID,
		Data:   task,
	})
	return task, nil
}

// AssignTask assigns a task to an agent and transitions status to assigned.
func (tm *TaskManager) AssignTask(ctx context.Context, taskID, agentID string) error {
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}

	if task.Status != repository.TaskStatusCreated {
		if !repository.CanTransition(task.Status, repository.TaskStatusAssigned) {
			return fmt.Errorf("cannot assign task in status %s", task.Status)
		}
	}

	if err := tm.taskRepo.UpdateAssignee(ctx, taskID, agentID); err != nil {
		return fmt.Errorf("update assignee: %w", err)
	}
	if err := tm.taskRepo.UpdateStatus(ctx, taskID, repository.TaskStatusAssigned); err != nil {
		return fmt.Errorf("update status: %w", err)
	}

	// If the task has an associated room, add the assignee
	if task.RoomID != "" && tm.chatMgr != nil {
		tm.chatMgr.JoinRoom(ctx, task.RoomID, agentID)
	}

	tm.logger.Info("task assigned", "task", taskID, "agent", agentID)
	tm.eventBus.Publish(Event{
		Type:    EventTaskAssigned,
		CorpID:  tm.corpID,
		AgentID: agentID,
		Data:    map[string]string{"task_id": taskID, "agent_id": agentID, "action": "assigned"},
	})
	return nil
}

// UpdateTaskStatus transitions a task to a new status with FSM validation.
func (tm *TaskManager) UpdateTaskStatus(ctx context.Context, taskID string, newStatus repository.TaskStatus) error {
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}

	if !repository.CanTransition(task.Status, newStatus) {
		return fmt.Errorf("invalid transition: %s → %s", task.Status, newStatus)
	}

	// If completing, check all subtasks are completed
	if newStatus == repository.TaskStatusCompleted {
		allDone, err := tm.taskRepo.AllSubtasksCompleted(ctx, taskID)
		if err != nil {
			return fmt.Errorf("check subtasks: %w", err)
		}
		if !allDone {
			return fmt.Errorf("cannot complete: not all subtasks are completed")
		}
	}

	if err := tm.taskRepo.UpdateStatus(ctx, taskID, newStatus); err != nil {
		return fmt.Errorf("update status: %w", err)
	}

	tm.logger.Info("task status updated", "task", taskID, "from", task.Status, "to", newStatus)

	eventType := EventTaskUpdated
	if newStatus == repository.TaskStatusCompleted {
		eventType = EventTaskCompleted
	}
	tm.eventBus.Publish(Event{
		Type:   eventType,
		CorpID: tm.corpID,
		Data:   map[string]string{"task_id": taskID, "status": string(newStatus)},
	})

	// If task completed and has a parent, check if parent can be completed
	if newStatus == repository.TaskStatusCompleted && task.ParentID != "" {
		tm.checkParentCompletion(ctx, task.ParentID)
	}

	return nil
}

// checkParentCompletion checks if all sibling subtasks are done and notifies.
func (tm *TaskManager) checkParentCompletion(ctx context.Context, parentID string) {
	allDone, err := tm.taskRepo.AllSubtasksCompleted(ctx, parentID)
	if err != nil || !allDone {
		return
	}

	parent, err := tm.taskRepo.GetByID(ctx, parentID)
	if err != nil {
		return
	}

	// Notify in the parent's room
	if parent.RoomID != "" && tm.chatMgr != nil {
		tm.chatMgr.SendMessage(ctx, parent.RoomID, "system",
			fmt.Sprintf("All subtasks of '%s' are completed. The task can now be marked as completed.", parent.Title),
			"system")
	}

	// Emit dependency resolved event so the parent task's assignee can be triggered
	if parent.AssignedTo != "" {
		tm.eventBus.Publish(Event{
			Type:   EventTaskDepResolved,
			CorpID: tm.corpID,
			RoomID: parent.RoomID,
			Data:   map[string]string{"task_id": parentID, "agent_id": parent.AssignedTo},
		})
	}
}

// GetTask returns a task by ID.
func (tm *TaskManager) GetTask(ctx context.Context, taskID string) (*repository.Task, error) {
	return tm.taskRepo.GetByID(ctx, taskID)
}

// ListTasks returns tasks for the corp with optional status filter.
func (tm *TaskManager) ListTasks(ctx context.Context, status *repository.TaskStatus) ([]*repository.Task, error) {
	return tm.taskRepo.ListByCorpID(ctx, tm.corpID, status)
}

// ListTasksByAssignee returns active tasks for a given agent.
func (tm *TaskManager) ListTasksByAssignee(ctx context.Context, agentID string) ([]*repository.Task, error) {
	return tm.taskRepo.ListByAssignee(ctx, agentID)
}

// ListSubtasks returns direct children of a task.
func (tm *TaskManager) ListSubtasks(ctx context.Context, taskID string) ([]*repository.Task, error) {
	return tm.taskRepo.ListSubtasks(ctx, taskID)
}

// CreateArtifact attaches a work product to a task.
func (tm *TaskManager) CreateArtifact(ctx context.Context, taskID, agentID, artType, name, content string) (*repository.Artifact, error) {
	artifact := &repository.Artifact{
		TaskID:  taskID,
		Type:    artType,
		Name:    name,
		Content: content,
		AgentID: agentID,
	}
	if err := tm.artifactRepo.Create(ctx, artifact); err != nil {
		return nil, fmt.Errorf("create artifact: %w", err)
	}

	tm.logger.Info("artifact created", "id", artifact.ID, "task", taskID, "type", artType)
	return artifact, nil
}

// GetArtifact returns an artifact by ID.
func (tm *TaskManager) GetArtifact(ctx context.Context, artifactID string) (*repository.Artifact, error) {
	return tm.artifactRepo.GetByID(ctx, artifactID)
}

// ListArtifacts returns artifacts for a task.
func (tm *TaskManager) ListArtifacts(ctx context.Context, taskID string) ([]*repository.Artifact, error) {
	return tm.artifactRepo.ListByTask(ctx, taskID)
}

// CancelTask cancels a task and all its uncompleted subtasks.
func (tm *TaskManager) CancelTask(ctx context.Context, taskID string) error {
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}
	if task.Status == repository.TaskStatusCompleted || task.Status == repository.TaskStatusCancelled {
		return fmt.Errorf("task already %s", task.Status)
	}

	// Cancel subtasks first
	subs, err := tm.taskRepo.ListSubtasks(ctx, taskID)
	if err != nil {
		return fmt.Errorf("list subtasks: %w", err)
	}
	for _, sub := range subs {
		if sub.Status != repository.TaskStatusCompleted && sub.Status != repository.TaskStatusCancelled {
			tm.taskRepo.UpdateStatus(ctx, sub.ID, repository.TaskStatusCancelled)
		}
	}

	if err := tm.taskRepo.UpdateStatus(ctx, taskID, repository.TaskStatusCancelled); err != nil {
		return fmt.Errorf("cancel task: %w", err)
	}

	tm.logger.Info("task cancelled", "id", taskID)
	return nil
}
