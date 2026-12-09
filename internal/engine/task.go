package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// TaskManager manages task lifecycle: create, assign, decompose, report.
type TaskManager struct {
	taskRepo     *repository.TaskRepo
	runRepo      *repository.TaskRunRepo
	stepRepo     *repository.TaskStepRepo
	agentRepo    *repository.AgentRepo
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
		runRepo:      taskRepo.Runs(),
		stepRepo:     taskRepo.Steps(),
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

// CreateTaskWithAssignee creates a task and hands it to assignee in one
// step. The task.created event is published only after the assignment, so
// subscribers (the TaskOrchestrator) see the task with its assignee and do
// not start decomposing a registered deliverable.
func (tm *TaskManager) CreateTaskWithAssignee(ctx context.Context, title, description, createdBy string, priority int, roomID string, expectedArtifacts []string, assignee string) (*repository.Task, error) {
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
	if assignee != "" {
		if err := tm.AssignTask(ctx, task.ID, assignee); err != nil {
			return nil, fmt.Errorf("assign task: %w", err)
		}
	}
	fresh, err := tm.taskRepo.GetByID(ctx, task.ID)
	if err != nil {
		return nil, fmt.Errorf("re-read task: %w", err)
	}
	tm.logger.Info("task created", "id", fresh.ID, "title", title, "by", createdBy, "room", roomID,
		"assignee", assignee, "expected_artifacts", len(expectedArtifacts))
	tm.eventBus.Publish(Event{
		Type:   EventTaskCreated,
		CorpID: tm.corpID,
		Data:   fresh,
	})
	return fresh, nil
}

// CreateSubtask creates a child task under the given parent. A parent holds
// at most one open subtask per title — a duplicate (typically from a repeated
// decomposition prompt) is rejected instead of silently doubled.
func (tm *TaskManager) CreateSubtask(ctx context.Context, parentID, title, description, createdBy string, priority int) (*repository.Task, error) {
	parent, err := tm.taskRepo.GetByID(ctx, parentID)
	if err != nil {
		return nil, fmt.Errorf("get parent task: %w", err)
	}
	dup, err := tm.taskRepo.ExistsOpenSubtaskTitle(ctx, parentID, title)
	if err != nil {
		return nil, fmt.Errorf("check duplicate subtask: %w", err)
	}
	if dup {
		return nil, fmt.Errorf("subtask %q already exists under this task (open); do not create it again", title)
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

// ErrTaskStatusConflict reports that a task's status changed concurrently
// between validation and the compare-and-swap write — the caller must
// re-read and re-validate instead of retrying blindly.
var ErrTaskStatusConflict = errors.New("task status changed concurrently")

// UpdateTaskStatus transitions a task to a new status with FSM validation.
// The actor is unknown (legacy/engine-internal callers).
func (tm *TaskManager) UpdateTaskStatus(ctx context.Context, taskID string, newStatus repository.TaskStatus) error {
	return tm.UpdateTaskStatusBy(ctx, taskID, newStatus, "")
}

// UpdateTaskStatusBy transitions a task to a new status with FSM validation,
// attribution, and a compare-and-swap write. Stability contract for the
// multiple writers (LLM tools, WorkCycleScheduler, orchestrator, human API):
//   - re-asserting the current status is an idempotent no-op (no event);
//   - the write only lands when the row is still in the status that was
//     validated — otherwise ErrTaskStatusConflict;
//   - the actor is recorded on the event (Data.actor, Event.AgentID) so the
//     audit log can answer "who moved this task".
func (tm *TaskManager) UpdateTaskStatusBy(ctx context.Context, taskID string, newStatus repository.TaskStatus, actor string) error {
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}
	return tm.UpdateTaskStatusFromBy(ctx, task, newStatus, actor)
}

// UpdateTaskStatusFromBy applies a status change validated against the given
// task snapshot. Callers that already hold a task read (e.g. schedulers
// working off a poll snapshot) use this entry point; the compare-and-swap
// write makes a stale snapshot fail with ErrTaskStatusConflict instead of
// clobbering whatever moved the row in the meantime.
func (tm *TaskManager) UpdateTaskStatusFromBy(ctx context.Context, task *repository.Task, newStatus repository.TaskStatus, actor string) error {
	if task.Status == newStatus {
		return nil
	}

	if !repository.CanTransition(task.Status, newStatus) {
		return fmt.Errorf("invalid transition: %s → %s", task.Status, newStatus)
	}

	// If completing, check all subtasks are completed
	if newStatus == repository.TaskStatusCompleted {
		allDone, err := tm.taskRepo.AllSubtasksCompleted(ctx, task.ID)
		if err != nil {
			return fmt.Errorf("check subtasks: %w", err)
		}
		if !allDone {
			return fmt.Errorf("cannot complete: not all subtasks are completed")
		}
	}

	ok, err := tm.taskRepo.UpdateStatusExpected(ctx, task.ID, task.Status, newStatus)
	if err != nil {
		return fmt.Errorf("update status: %w", err)
	}
	if !ok {
		return fmt.Errorf("task %s: %w (was %s, tried %s)", task.ID, ErrTaskStatusConflict, task.Status, newStatus)
	}

	tm.logger.Info("task status updated", "task", task.ID, "from", task.Status, "to", newStatus, "actor", actor)

	data := map[string]string{"task_id": task.ID, "status": string(newStatus), "actor": actor}

	eventType := EventTaskUpdated
	if newStatus == repository.TaskStatusCompleted {
		eventType = EventTaskCompleted
	}
	tm.eventBus.Publish(Event{
		Type:    eventType,
		CorpID:  tm.corpID,
		AgentID: actor,
		Data:    data,
	})

	// Entering review wakes the reviewer: the assignee's superior settles the
	// task in the room, no board click required.
	if newStatus == repository.TaskStatusInReview {
		tm.requestReview(task)
	}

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

// ListTasks returns active (non-archived) tasks for the corp with optional
// status filter.
func (tm *TaskManager) ListTasks(ctx context.Context, status *repository.TaskStatus) ([]*repository.Task, error) {
	return tm.taskRepo.ListByCorpID(ctx, tm.corpID, status, false)
}

// ListArchivedTasks returns the human owner's archived view (archived only).
func (tm *TaskManager) ListArchivedTasks(ctx context.Context, status *repository.TaskStatus) ([]*repository.Task, error) {
	return tm.taskRepo.ListByCorpID(ctx, tm.corpID, status, true)
}

// ListTasksByAssignee returns active tasks for a given agent.
func (tm *TaskManager) ListTasksByAssignee(ctx context.Context, agentID string) ([]*repository.Task, error) {
	return tm.taskRepo.ListByAssignee(ctx, agentID)
}

// ListOpenTasks returns the board pool: unassigned created tasks.
func (tm *TaskManager) ListOpenTasks(ctx context.Context) ([]*repository.Task, error) {
	return tm.taskRepo.ListOpen(ctx, tm.corpID)
}

// ClaimTask assigns an unassigned created task to agentID — the pull
// counterpart of AssignTask. The status write is a compare-and-swap, so when
// several agents claim the same card exactly one wins and the others get an
// error instead of a duplicate assignment.
func (tm *TaskManager) ClaimTask(ctx context.Context, taskID, agentID string) (*repository.Task, error) {
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	if task.AssignedTo != "" {
		return nil, fmt.Errorf("task %s is already assigned to %s", taskID, task.AssignedTo)
	}
	if task.Status != repository.TaskStatusCreated {
		return nil, fmt.Errorf("only an unclaimed task can be claimed, this one is %s", task.Status)
	}
	ok, err := tm.taskRepo.UpdateStatusExpected(ctx, taskID, repository.TaskStatusCreated, repository.TaskStatusAssigned)
	if err != nil {
		return nil, fmt.Errorf("claim task: %w", err)
	}
	if !ok {
		return nil, fmt.Errorf("task %s was claimed by someone else", taskID)
	}
	if err := tm.taskRepo.UpdateAssignee(ctx, taskID, agentID); err != nil {
		return nil, fmt.Errorf("update assignee: %w", err)
	}
	if task.RoomID != "" && tm.chatMgr != nil {
		tm.chatMgr.JoinRoom(ctx, task.RoomID, agentID)
	}
	tm.logger.Info("task claimed", "task", taskID, "agent", agentID)
	tm.eventBus.Publish(Event{
		Type:    EventTaskAssigned,
		CorpID:  tm.corpID,
		AgentID: agentID,
		Data:    map[string]string{"task_id": taskID, "agent_id": agentID, "action": "claimed"},
	})
	return tm.taskRepo.GetByID(ctx, taskID)
}

// ListSubtasks returns direct children of a task.
func (tm *TaskManager) ListSubtasks(ctx context.Context, taskID string) ([]*repository.Task, error) {
	return tm.taskRepo.ListSubtasks(ctx, taskID)
}

// SubtasksCompleted reports whether every subtask of a task is completed
// (true when it has none) — the same rule that gates completing the task.
func (tm *TaskManager) SubtasksCompleted(ctx context.Context, taskID string) (bool, error) {
	return tm.taskRepo.AllSubtasksCompleted(ctx, taskID)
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
	return tm.CancelTaskBy(ctx, taskID, "")
}

// CancelTaskBy cancels a task and its uncompleted subtasks with attribution.
// Every cancellation (parent and subtasks) publishes task.updated so the
// audit log records the cascade; subtask writes are compare-and-swap so a
// concurrently moved subtask cannot be clobbered.
func (tm *TaskManager) CancelTaskBy(ctx context.Context, taskID, actor string) error {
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
		if sub.Status == repository.TaskStatusCompleted || sub.Status == repository.TaskStatusCancelled {
			continue
		}
		if err := tm.UpdateTaskStatusBy(ctx, sub.ID, repository.TaskStatusCancelled, actor); err != nil {
			// A subtask that moved concurrently (e.g. just completed) is
			// not a reason to abort the parent cancellation.
			tm.logger.Warn("skip cancelling subtask", "task", sub.ID, "error", err)
			continue
		}
	}

	if err := tm.UpdateTaskStatusBy(ctx, taskID, repository.TaskStatusCancelled, actor); err != nil {
		return fmt.Errorf("cancel task: %w", err)
	}

	tm.logger.Info("task cancelled", "id", taskID, "actor", actor)
	return nil
}
