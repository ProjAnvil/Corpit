package engine

import (
	"context"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// Steps (the assignee's plan for a task) and the review chain of command.
// Steps are published by the corpit_update_plan tool call — the call itself
// persists them to the kanban, so board sync never depends on a second tool
// call. An agent's completion claim never finishes a task directly: it lands
// in in_review (awaiting review), where the assignee's superior (ReportsTo; the human
// owner above the CEO) approves or rejects.

// maxTaskSteps caps a published plan (UIUX: a readable step list, not a log).
const maxTaskSteps = 10

// SetAgentRepo wires the agent repository used to resolve the chain of
// command for reviews. Optional: without it, reviews fall back to the human
// owner only.
func (tm *TaskManager) SetAgentRepo(repo *repository.AgentRepo) {
	tm.agentRepo = repo
}

// UpdateSteps replaces the task's step list wholesale. Only the assignee may
// publish their plan; a plan has 1..maxTaskSteps titled steps and at most one
// in_progress step. Steps are attributed to the task's running attempt when
// one exists. Every publish announces task.steps_updated so the board and
// the room refresh.
func (tm *TaskManager) UpdateSteps(ctx context.Context, taskID, agentID string, steps []repository.TaskStep) ([]*repository.TaskStep, error) {
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	if task.AssignedTo == "" || task.AssignedTo != agentID {
		return nil, fmt.Errorf("only the assignee (%s) may publish the plan for this task", task.AssignedTo)
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("a plan needs at least one step; clearing the list is not a plan")
	}
	if len(steps) > maxTaskSteps {
		return nil, fmt.Errorf("a plan has at most %d steps, got %d — group the fine-grained ones", maxTaskSteps, len(steps))
	}
	inProgress := 0
	for i, s := range steps {
		if s.Title == "" {
			return nil, fmt.Errorf("step %d has no title", i+1)
		}
		if s.Status == repository.TaskStepInProgress {
			inProgress++
			if inProgress > 1 {
				return nil, fmt.Errorf("only one step may be in progress at a time")
			}
		}
	}

	runID, err := tm.runRepo.RunningID(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("find running attempt: %w", err)
	}
	if err := tm.stepRepo.ReplaceSteps(ctx, taskID, runID, steps); err != nil {
		return nil, fmt.Errorf("replace steps: %w", err)
	}
	published, err := tm.stepRepo.ListByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}

	tm.eventBus.Publish(Event{
		Type:    EventTaskStepsUpdated,
		CorpID:  tm.corpID,
		AgentID: agentID,
		Data:    map[string]string{"task_id": taskID, "agent_id": agentID, "steps": fmt.Sprint(len(published))},
	})
	return published, nil
}

// ListSteps returns the task's published plan in display order.
func (tm *TaskManager) ListSteps(ctx context.Context, taskID string) ([]*repository.TaskStep, error) {
	return tm.stepRepo.ListByTask(ctx, taskID)
}

// ClaimCompletion records an agent's completion claim: the task moves to
// in_review (awaiting review) instead of completed — the chain of command decides.
func (tm *TaskManager) ClaimCompletion(ctx context.Context, taskID, agentID string) error {
	return tm.UpdateTaskStatusBy(ctx, taskID, repository.TaskStatusInReview, agentID)
}

// ReviewerFor resolves the agent that reviews task: the assignee's direct
// superior. Empty means the human owner reviews (top of the chain) or the
// org tree is unreadable.
func (tm *TaskManager) ReviewerFor(ctx context.Context, task *repository.Task) string {
	if task.AssignedTo == "" || tm.agentRepo == nil {
		return ""
	}
	assignee, err := tm.agentRepo.GetByID(ctx, task.AssignedTo)
	if err != nil {
		return ""
	}
	return assignee.ReportsTo
}

// WakeReviewer posts content in the task room, mentioning reviewer so the
// room mention machinery turns it into a turn for that agent. It reports
// whether a message was sent: the human owner has no agent to wake, and a
// missing room/reviewer is a no-op.
func (tm *TaskManager) WakeReviewer(ctx context.Context, task *repository.Task, reviewer, content string, meta TaskMessageMeta) bool {
	if reviewer == "" || IsHumanSender(reviewer) || task.RoomID == "" || tm.chatMgr == nil {
		return false
	}
	name := reviewer
	if tm.agentRepo != nil {
		if rt, err := tm.agentRepo.GetByID(ctx, reviewer); err == nil && rt.Name != "" {
			name = rt.Name
		}
	}
	if err := tm.chatMgr.JoinRoom(ctx, task.RoomID, reviewer); err != nil {
		tm.logger.Warn("failed to add reviewer to task room", "task", task.ID, "reviewer", reviewer, "error", err)
	}
	if _, err := tm.chatMgr.SendTaskMessage(ctx, task.RoomID, systemActor, fmt.Sprintf("@%s %s", name, content), meta); err != nil {
		tm.logger.Warn("failed to post reviewer notice", "task", task.ID, "error", err)
		return false
	}
	return true
}

// requestReview announces a task that entered in_review. The reviewer is the
// assignee's direct superior. The human owner takes over when the tree has no
// superior above the assignee (a CEO) or is unreadable — reviewer is "human",
// and no agent is woken.
func (tm *TaskManager) requestReview(task *repository.Task) {
	reviewer := tm.ReviewerFor(context.Background(), task)
	if reviewer == "" {
		reviewer = "human"
	}
	tm.eventBus.Publish(Event{
		Type:   EventTaskReviewRequested,
		CorpID: tm.corpID,
		RoomID: task.RoomID,
		Data: map[string]string{
			"task_id":  task.ID,
			"reviewer": reviewer,
			"assignee": task.AssignedTo,
		},
	})
	tm.logger.Info("review requested", "task", task.ID, "reviewer", reviewer)
}

// ReviewTask settles a task awaiting verification. decision is "approve"
// (in_review → completed) or "reject" (in_review → assigned, requeued).
// The reviewer must be the assignee's direct superior (ReportsTo); the human
// owner may always review. note is optional and lands in the task's room.
func (tm *TaskManager) ReviewTask(ctx context.Context, taskID, decision, actor, note string) error {
	if decision != "approve" && decision != "reject" {
		return fmt.Errorf("decision must be approve or reject, got %q", decision)
	}
	task, err := tm.taskRepo.GetByID(ctx, taskID)
	if err != nil {
		return fmt.Errorf("get task: %w", err)
	}
	if task.Status != repository.TaskStatusInReview {
		return fmt.Errorf("task is %s, not awaiting review", task.Status)
	}
	if err := tm.checkReviewer(ctx, task, actor); err != nil {
		return err
	}

	target := repository.TaskStatusCompleted
	if decision == "reject" {
		target = repository.TaskStatusAssigned
	}
	if err := tm.UpdateTaskStatusFromBy(ctx, task, target, actor); err != nil {
		return err
	}
	if task.RoomID != "" && tm.chatMgr != nil {
		verdict := "approved"
		if decision == "reject" {
			verdict = "rejected and requeued"
		}
		msg := fmt.Sprintf("Review of '%s' by %s: %s.", task.Title, actor, verdict)
		if note != "" {
			msg += " " + note
		}
		tm.chatMgr.SendTaskMessage(ctx, task.RoomID, systemActor, msg,
			TaskMessageMeta{TaskID: task.ID, Action: "reviewed", Status: string(target)})
	}
	return nil
}

// checkReviewer verifies the actor may review: the human owner always; an
// agent only when they are the assignee's direct superior.
func (tm *TaskManager) checkReviewer(ctx context.Context, task *repository.Task, actor string) error {
	if actor == "human" || actor == "user" {
		return nil
	}
	if task.AssignedTo == "" || actor == task.AssignedTo {
		return fmt.Errorf("the assignee cannot review their own task; reviewer is the assignee's superior")
	}
	if tm.agentRepo == nil {
		return fmt.Errorf("reviewer resolution unavailable: only the human owner may review")
	}
	assignee, err := tm.agentRepo.GetByID(ctx, task.AssignedTo)
	if err != nil {
		return fmt.Errorf("get assignee: %w", err)
	}
	if assignee.ReportsTo != actor {
		return fmt.Errorf("reviewer must be the assignee's superior (%s), not %s", assignee.ReportsTo, actor)
	}
	return nil
}
