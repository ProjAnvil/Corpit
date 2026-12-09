package engine

import (
	"context"
	"fmt"
	"log/slog"
)

// ReviewWaker wakes the reviewer of a task that entered in_review.
//
// A completion claim lands in review, but nothing in the board UI is required:
// the assignee's direct superior is mentioned in the task room, which the
// event scheduler already turns into a chat turn for that agent. The superior
// then reads the run result and settles the task with corpit_review_task.
// A task at the top of the chain (no superior) stays with the human owner —
// the request carries reviewer "human" and no agent is woken.
type ReviewWaker struct {
	engine *Engine
	sub    Subscription
	logger *slog.Logger
}

// NewReviewWaker creates a waker bound to the engine.
func NewReviewWaker(e *Engine) *ReviewWaker {
	return &ReviewWaker{
		engine: e,
		logger: slog.With("component", "review_waker"),
	}
}

// Start subscribes to review requests.
func (w *ReviewWaker) Start(ctx context.Context) {
	w.sub = w.engine.EventBus.Subscribe(EventTaskReviewRequested, w.onReviewRequested)
	w.logger.Info("review waker started")
}

// Stop unsubscribes.
func (w *ReviewWaker) Stop() {
	w.engine.EventBus.Unsubscribe(w.sub)
	w.logger.Info("review waker stopped")
}

// onReviewRequested wakes the reviewer named by the event.
func (w *ReviewWaker) onReviewRequested(event Event) {
	data, ok := event.Data.(map[string]string)
	if !ok {
		return
	}
	taskID := data["task_id"]
	reviewer := data["reviewer"]
	if taskID == "" {
		return
	}
	ctx := context.Background()
	task, err := w.engine.TaskManager.GetTask(ctx, taskID)
	if err != nil {
		return
	}
	assignee := task.AssignedTo
	if assignee == "" {
		assignee = "the assignee"
	}
	content := fmt.Sprintf(
		"Task '%s' is awaiting your review (task_id: %s). Read the result with corpit_get_task_result, verify the declared deliverables, then settle it with corpit_review_task — approve to complete it, reject to send it back to %s.",
		task.Title, task.ID, assignee,
	)
	if !w.engine.TaskManager.WakeReviewer(ctx, task, reviewer, content,
		TaskMessageMeta{TaskID: task.ID, Action: "review_requested"}) {
		w.logger.Debug("no agent reviewer to wake", "task", taskID, "reviewer", reviewer)
	}
}
