package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// TaskStepStatus is the lifecycle of one step in a task's plan.
type TaskStepStatus string

const (
	TaskStepPending    TaskStepStatus = "pending"
	TaskStepInProgress TaskStepStatus = "in_progress"
	TaskStepDone       TaskStepStatus = "done"
)

// TaskStep is one entry of the plan the assignee published for a task —
// the kanban's step list. Steps are written by the corpit_update_plan tool
// (the call itself is the persistence: no second sync needed) and replaced
// wholesale on each call.
type TaskStep struct {
	ID        string
	TaskID    string
	RunID     string // the run during which the step list was written
	Idx       int
	Title     string
	Status    TaskStepStatus
	Result    string // outcome text of a done step, replayed into the prompt on resume
	UpdatedAt time.Time
}

// TaskStepRepo provides persistence for task steps.
type TaskStepRepo struct {
	db *sql.DB
}

// NewTaskStepRepo creates a new TaskStepRepo.
func NewTaskStepRepo(db *sql.DB) *TaskStepRepo {
	return &TaskStepRepo{db: db}
}

// ReplaceSteps atomically swaps a task's step list: the previous rows are
// deleted and the given steps inserted in one transaction. Steps arrive as
// (title, status) pairs in display order; IDs and timestamps are assigned
// here.
func (r *TaskStepRepo) ReplaceSteps(ctx context.Context, taskID, runID string, steps []TaskStep) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin replace steps: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM task_steps WHERE task_id = ?`, taskID); err != nil {
		return fmt.Errorf("clear steps: %w", err)
	}
	for i := range steps {
		s := steps[i]
		if s.Status == "" {
			s.Status = TaskStepPending
		}
		id := NewID()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO task_steps (id, task_id, run_id, idx, title, status, result) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, taskID, runID, i, s.Title, string(s.Status), s.Result); err != nil {
			return fmt.Errorf("insert step: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit replace steps: %w", err)
	}
	return nil
}

// ListByTask returns a task's steps in display order.
func (r *TaskStepRepo) ListByTask(ctx context.Context, taskID string) ([]*TaskStep, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, task_id, COALESCE(run_id,''), idx, title, status, COALESCE(result,''), updated_at
		 FROM task_steps WHERE task_id = ? ORDER BY idx ASC`, taskID)
	if err != nil {
		return nil, fmt.Errorf("list task steps: %w", err)
	}
	defer rows.Close()

	var steps []*TaskStep
	for rows.Next() {
		s := &TaskStep{}
		var status string
		if err := rows.Scan(&s.ID, &s.TaskID, &s.RunID, &s.Idx, &s.Title, &status, &s.Result, &s.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan task step: %w", err)
		}
		s.Status = TaskStepStatus(status)
		steps = append(steps, s)
	}
	return steps, rows.Err()
}
