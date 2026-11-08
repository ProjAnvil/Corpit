package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// P1b: resume, restart, archive and reopen — all human-owner actions (an
// agent that could archive or rewrite its own progress would defeat the
// owner's view of the board). Resume keeps the published step progress and
// replays done-step results into the next work prompt; restart resets it.

// humanOnly rejects agent actors.
func humanOnly(actor, action string) error {
	if actor == "human" || actor == "user" {
		return nil
	}
	return fmt.Errorf("%s is a human-owner action; agents cannot perform it", action)
}

// ResumeTask continues a blocked (interrupted or failed) task from its
// unfinished steps: the step list and done-step results are kept and
// injected into the next attempt's prompt. Human only.
func (tm *TaskManager) ResumeTask(ctx context.Context, taskID, actor string) (*repository.Task, error) {
	if err := humanOnly(actor, "resume"); err != nil {
		return nil, err
	}
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	if task.Status != repository.TaskStatusBlocked {
		return nil, fmt.Errorf("only a blocked task can be resumed, this one is %s", task.Status)
	}
	if task.AssignedTo == "" {
		return nil, fmt.Errorf("the task has no assignee to resume it")
	}
	if err := tm.AssignTask(ctx, taskID, task.AssignedTo); err != nil {
		return nil, fmt.Errorf("requeue task: %w", err)
	}
	return tm.taskRepo.GetByID(ctx, taskID)
}

// RestartTask requeues a blocked task from scratch: the step list is kept as
// a plan but all progress (statuses and results) is reset. Human only.
func (tm *TaskManager) RestartTask(ctx context.Context, taskID, actor string) (*repository.Task, error) {
	if err := humanOnly(actor, "restart"); err != nil {
		return nil, err
	}
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	if task.Status != repository.TaskStatusBlocked {
		return nil, fmt.Errorf("only a blocked task can be restarted, this one is %s", task.Status)
	}
	steps, err := tm.stepRepo.ListByTask(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("list steps: %w", err)
	}
	if len(steps) > 0 {
		reset := make([]repository.TaskStep, 0, len(steps))
		for _, st := range steps {
			reset = append(reset, repository.TaskStep{Title: st.Title, Status: repository.TaskStepPending})
		}
		if err := tm.stepRepo.ReplaceSteps(ctx, taskID, "", reset); err != nil {
			return nil, fmt.Errorf("reset steps: %w", err)
		}
	}
	if _, err := tm.ResumeTask(ctx, taskID, actor); err != nil {
		return nil, err
	}
	return tm.taskRepo.GetByID(ctx, taskID)
}

// ArchiveTask soft-archives a task off the board (data stays: steps, runs,
// audit). Settled tasks (completed/cancelled) archive directly; anything
// else requires abandon, which cancels the task (stopping any running
// attempt) first. Human only.
func (tm *TaskManager) ArchiveTask(ctx context.Context, taskID, actor string, abandon bool) error {
	if err := humanOnly(actor, "archive"); err != nil {
		return err
	}
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}
	if task.ArchivedAt != nil {
		return nil // already archived: idempotent
	}
	if task.Status != repository.TaskStatusCompleted && task.Status != repository.TaskStatusCancelled {
		if !abandon {
			return fmt.Errorf("task is %s: archiving it requires abandoning it (abandon=true cancels it first)", task.Status)
		}
		if err := tm.CancelTaskBy(ctx, taskID, actor); err != nil {
			return fmt.Errorf("abandon task: %w", err)
		}
	}
	if err := tm.taskRepo.UpdateArchived(ctx, taskID, true); err != nil {
		return fmt.Errorf("archive task: %w", err)
	}
	tm.logger.Info("task archived", "task", taskID, "abandon", abandon, "actor", actor)
	tm.eventBus.Publish(Event{
		Type:    EventTaskUpdated,
		CorpID:  tm.corpID,
		AgentID: actor,
		Data:    map[string]string{"task_id": taskID, "status": string(repository.TaskStatusCancelled), "actor": actor, "archived": "true"},
	})
	return nil
}

// UnarchiveTask restores an archived task to the board. Human only.
func (tm *TaskManager) UnarchiveTask(ctx context.Context, taskID, actor string) error {
	if err := humanOnly(actor, "unarchive"); err != nil {
		return err
	}
	if _, err := tm.taskRepo.GetByID(ctx, taskID); err != nil {
		return fmt.Errorf("get task: %w", err)
	}
	if err := tm.taskRepo.UpdateArchived(ctx, taskID, false); err != nil {
		return fmt.Errorf("unarchive task: %w", err)
	}
	tm.eventBus.Publish(Event{
		Type:    EventTaskUpdated,
		CorpID:  tm.corpID,
		AgentID: actor,
		Data:    map[string]string{"task_id": taskID, "actor": actor, "archived": "false"},
	})
	return nil
}

// ReopenTask pulls an approved (completed) task back into review — the
// human owner's undo for a mistaken approval. Human only.
func (tm *TaskManager) ReopenTask(ctx context.Context, taskID, actor string) error {
	if err := humanOnly(actor, "reopen"); err != nil {
		return err
	}
	return tm.UpdateTaskStatusBy(ctx, taskID, repository.TaskStatusInReview, actor)
}

// StepProgressNotes renders a task's step progress for the work prompt: the
// done steps with their results replayed, so a resumed attempt (or a fresh
// one on a task with history) knows what already happened. Empty when the
// task has no done steps.
func (tm *TaskManager) StepProgressNotes(ctx context.Context, taskID string) string {
	steps, err := tm.stepRepo.ListByTask(ctx, taskID)
	if err != nil || len(steps) == 0 {
		return ""
	}
	var b strings.Builder
	wrote := false
	for _, st := range steps {
		if st.Status != repository.TaskStepDone {
			continue
		}
		if !wrote {
			b.WriteString("\n## Step progress so far (already done — do not redo)\n")
			wrote = true
		}
		fmt.Fprintf(&b, "- %s", st.Title)
		if st.Result != "" {
			fmt.Fprintf(&b, " → %s", truncateRunes(st.Result, maxSubtaskReportLen))
		}
		b.WriteString("\n")
	}
	if !wrote {
		return ""
	}
	b.WriteString("\n")
	return b.String()
}
