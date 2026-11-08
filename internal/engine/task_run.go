package engine

import (
	"context"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// Run lifecycle of background work cycles. A run is the durable record of
// one attempt on a task: TaskManager writes it and announces every state
// change as task.run_updated, so pollers (GET /tasks/:id, the
// corpit_get_task_result tool) and the kanban's SSE refresh observe the same
// record.

// systemActor attributes status changes made by the engine itself.
const systemActor = "system"

// runInterruptedByRestart is the error recorded on runs the startup recovery
// sweep closes.
const runInterruptedByRestart = "interrupted: the engine restarted while this attempt was running"

// StartRun records a running attempt of taskID by agentID.
func (tm *TaskManager) StartRun(ctx context.Context, taskID, agentID string) (*repository.TaskRun, error) {
	run, err := tm.runRepo.Start(ctx, taskID, agentID)
	if err != nil {
		return nil, fmt.Errorf("start run: %w", err)
	}
	tm.publishRun(run.ID, run.TaskID, run.AgentID, run.Status)
	return run, nil
}

// FinishRun closes a running attempt with its outcome. When the run was
// already closed (the recovery sweep interrupted it), the late outcome is
// dropped and nothing is announced.
func (tm *TaskManager) FinishRun(ctx context.Context, run *repository.TaskRun, status repository.TaskRunStatus, report, errMsg string) error {
	landed, err := tm.runRepo.Finish(ctx, run.ID, status, report, errMsg)
	if err != nil {
		return fmt.Errorf("finish run: %w", err)
	}
	if !landed {
		tm.logger.Warn("run already closed, dropping late outcome",
			"run", run.ID, "task", run.TaskID, "status", status)
		return nil
	}
	tm.publishRun(run.ID, run.TaskID, run.AgentID, status)
	return nil
}

// InterruptRun closes run as interrupted with reason and blocks its task when
// the cut-short attempt left it in progress — the graceful-stop counterpart
// of RecoverInterruptedRuns.
func (tm *TaskManager) InterruptRun(ctx context.Context, run *repository.TaskRun, reason string) error {
	landed, err := tm.runRepo.Finish(ctx, run.ID, repository.TaskRunInterrupted, "", reason)
	if err != nil {
		return fmt.Errorf("interrupt run: %w", err)
	}
	if !landed {
		return nil
	}
	tm.publishRun(run.ID, run.TaskID, run.AgentID, repository.TaskRunInterrupted)
	tm.blockInterruptedTask(ctx, run.TaskID, reason)
	return nil
}

// ListRuns returns a task's runs, newest first. A non-positive limit lists
// every run.
func (tm *TaskManager) ListRuns(ctx context.Context, taskID string, limit int) ([]*repository.TaskRun, error) {
	return tm.runRepo.ListByTask(ctx, taskID, limit)
}

// LatestRuns returns the newest run of each given task, keyed by task ID.
// Tasks that never ran have no entry.
func (tm *TaskManager) LatestRuns(ctx context.Context, taskIDs []string) (map[string]*repository.TaskRun, error) {
	return tm.runRepo.LatestByTasks(ctx, taskIDs)
}

// HasRunningRun reports whether the task currently has a running attempt.
func (tm *TaskManager) HasRunningRun(ctx context.Context, taskID string) (bool, error) {
	return tm.runRepo.HasRunning(ctx, taskID)
}

// SelfAssignedCount returns how many open tasks the agent both created and is
// assigned to.
func (tm *TaskManager) SelfAssignedCount(ctx context.Context, agentID string) (int, error) {
	return tm.taskRepo.CountSelfAssigned(ctx, agentID)
}

// RecoverInterruptedRuns is the startup recovery sweep. A fresh process has
// no live work cycles, so every run still marked running is closed as
// interrupted, and a task the dead cycle left in in_progress moves to
// blocked — visible on the board and requeueable (blocked → assigned).
// It returns how many runs were recovered.
func (tm *TaskManager) RecoverInterruptedRuns(ctx context.Context) (int, error) {
	runs, err := tm.runRepo.InterruptRunning(ctx, runInterruptedByRestart)
	if err != nil {
		return 0, fmt.Errorf("recover interrupted runs: %w", err)
	}
	for _, run := range runs {
		tm.publishRun(run.ID, run.TaskID, run.AgentID, run.Status)
		tm.blockInterruptedTask(ctx, run.TaskID, runInterruptedByRestart)
	}
	if len(runs) > 0 {
		tm.logger.Warn("recovered interrupted work-cycle runs", "count", len(runs))
	}
	return len(runs), nil
}

// blockInterruptedTask moves a task left in in_progress by a cut-short
// attempt to blocked and tells its room. A task the agent or a human already
// moved on keeps its status.
func (tm *TaskManager) blockInterruptedTask(ctx context.Context, taskID, reason string) {
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		tm.logger.Warn("interrupted run: task unreadable", "task", taskID, "error", err)
		return
	}
	if task.Status != repository.TaskStatusInProgress {
		return
	}
	if err := tm.UpdateTaskStatusFromBy(ctx, task, repository.TaskStatusBlocked, systemActor); err != nil {
		tm.logger.Warn("interrupted run: block task failed", "task", taskID, "error", err)
		return
	}
	if task.RoomID != "" && tm.chatMgr != nil {
		tm.chatMgr.SendTaskMessage(ctx, task.RoomID, systemActor,
			fmt.Sprintf("The work attempt on '%s' was cut short (%s). The task is now blocked; requeue it to retry.", task.Title, reason),
			TaskMessageMeta{TaskID: taskID, Action: "run_interrupted"})
	}
}

func (tm *TaskManager) publishRun(runID, taskID, agentID string, status repository.TaskRunStatus) {
	tm.eventBus.Publish(Event{
		Type:    EventTaskRunUpdated,
		CorpID:  tm.corpID,
		AgentID: agentID,
		Data: map[string]string{
			"run_id":   runID,
			"task_id":  taskID,
			"agent_id": agentID,
			"status":   string(status),
		},
	})
}
