package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrTaskRunActive reports that a task already has a running attempt.
var ErrTaskRunActive = errors.New("task already has a running work cycle")

// TaskRunStatus is the outcome of one background work cycle on a task.
type TaskRunStatus string

const (
	// TaskRunRunning marks an attempt that is still executing.
	TaskRunRunning TaskRunStatus = "running"
	// TaskRunSucceeded marks an attempt whose agent loop returned a report.
	TaskRunSucceeded TaskRunStatus = "succeeded"
	// TaskRunFailed marks an attempt that errored or timed out.
	TaskRunFailed TaskRunStatus = "failed"
	// TaskRunInterrupted marks an attempt cut short by an engine stop or crash.
	TaskRunInterrupted TaskRunStatus = "interrupted"
)

// TaskRun is one background execution attempt of a task (a row in
// task_runs) — the durable record a poller reads to learn how the attempt
// ended.
type TaskRun struct {
	ID         string
	TaskID     string
	AgentID    string
	Status     TaskRunStatus
	Report     string
	Error      string
	StartedAt  time.Time
	FinishedAt *time.Time
}

// TaskRunRepo provides persistence for task runs.
type TaskRunRepo struct {
	db *sql.DB
}

// NewTaskRunRepo creates a new TaskRunRepo.
func NewTaskRunRepo(db *sql.DB) *TaskRunRepo {
	return &TaskRunRepo{db: db}
}

// Runs returns the repository of the task's work-cycle runs, which live in
// the same database (task_runs is a child table of tasks). It returns nil
// for a nil TaskRepo.
func (r *TaskRepo) Runs() *TaskRunRepo {
	if r == nil {
		return nil
	}
	return NewTaskRunRepo(r.db)
}

// Steps returns the repository of the task's step lists (task_steps is a
// child table of tasks). It returns nil for a nil TaskRepo.
func (r *TaskRepo) Steps() *TaskStepRepo {
	if r == nil {
		return nil
	}
	return NewTaskStepRepo(r.db)
}

const taskRunColumns = `id, task_id, agent_id, status, report, error, started_at, finished_at`

// taskRunOrder sorts newest first; rowid breaks ties between runs started
// within the same second (started_at has CURRENT_TIMESTAMP precision).
const taskRunOrder = ` ORDER BY started_at DESC, rowid DESC`

// latestBatchSize bounds each LatestByTasks IN-list well below SQLite's
// host-parameter limit.
const latestBatchSize = 500

// Start records a new running attempt of taskID by agentID. A task holds at
// most one running attempt: when one is already running, Start returns
// ErrTaskRunActive — the run row is the claim that keeps two work cycles off
// the same task.
func (r *TaskRunRepo) Start(ctx context.Context, taskID, agentID string) (*TaskRun, error) {
	id := NewID()
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO task_runs (id, task_id, agent_id)
		 SELECT ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM task_runs WHERE task_id = ? AND status = 'running')`,
		id, taskID, agentID, taskID)
	if err != nil {
		return nil, fmt.Errorf("insert task run: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("insert task run: %w", err)
	}
	if n == 0 {
		return nil, fmt.Errorf("task %s: %w", taskID, ErrTaskRunActive)
	}
	return r.Get(ctx, id)
}

// Finish closes a running attempt with its outcome. It reports whether the
// write landed: false means the run was no longer running (the recovery sweep
// already closed it), and the late outcome is dropped.
func (r *TaskRunRepo) Finish(ctx context.Context, id string, status TaskRunStatus, report, errMsg string) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`UPDATE task_runs SET status=?, report=?, error=?, finished_at=CURRENT_TIMESTAMP
		 WHERE id=? AND status='running'`,
		string(status), report, errMsg, id)
	if err != nil {
		return false, fmt.Errorf("finish task run: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("finish task run: %w", err)
	}
	return n > 0, nil
}

// Get returns a run by ID. The error wraps sql.ErrNoRows when it is absent.
func (r *TaskRunRepo) Get(ctx context.Context, id string) (*TaskRun, error) {
	run, err := scanTaskRun(r.db.QueryRowContext(ctx,
		`SELECT `+taskRunColumns+` FROM task_runs WHERE id = ?`, id))
	if err != nil {
		return nil, fmt.Errorf("get task run: %w", err)
	}
	return run, nil
}

// ListByTask returns a task's runs, newest first. A non-positive limit
// lists every run.
func (r *TaskRunRepo) ListByTask(ctx context.Context, taskID string, limit int) ([]*TaskRun, error) {
	query := `SELECT ` + taskRunColumns + ` FROM task_runs WHERE task_id = ?` + taskRunOrder
	args := []any{taskID}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list task runs: %w", err)
	}
	defer rows.Close()

	var runs []*TaskRun
	for rows.Next() {
		run, err := scanTaskRun(rows)
		if err != nil {
			return nil, fmt.Errorf("scan task run: %w", err)
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

// LatestByTasks returns the newest run of each given task, keyed by task ID.
// Tasks that never ran have no entry.
func (r *TaskRunRepo) LatestByTasks(ctx context.Context, taskIDs []string) (map[string]*TaskRun, error) {
	latest := make(map[string]*TaskRun)
	for chunk := range slices.Chunk(taskIDs, latestBatchSize) {
		if err := r.collectLatest(ctx, chunk, latest); err != nil {
			return nil, err
		}
	}
	return latest, nil
}

// collectLatest adds the newest run of each task in taskIDs to latest.
func (r *TaskRunRepo) collectLatest(ctx context.Context, taskIDs []string, latest map[string]*TaskRun) error {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")
	args := make([]any, len(taskIDs))
	for i, id := range taskIDs {
		args[i] = id
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+taskRunColumns+` FROM task_runs WHERE task_id IN (`+placeholders+`)`+taskRunOrder,
		args...)
	if err != nil {
		return fmt.Errorf("list latest task runs: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		run, err := scanTaskRun(rows)
		if err != nil {
			return fmt.Errorf("scan task run: %w", err)
		}
		if _, seen := latest[run.TaskID]; !seen {
			latest[run.TaskID] = run
		}
	}
	return rows.Err()
}

// HasRunning reports whether the task currently has a running attempt —
// the guard that keeps the orphan sweep from double-dispatching a live cycle.
func (r *TaskRunRepo) HasRunning(ctx context.Context, taskID string) (bool, error) {
	var n int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM task_runs WHERE task_id = ? AND status = 'running'`, taskID).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("check running task run: %w", err)
	}
	return n > 0, nil
}

// RunningID returns the ID of the task's running attempt ("" when none) —
// the provenance stamped onto rows written during a live cycle, such as a
// published step list.
func (r *TaskRunRepo) RunningID(ctx context.Context, taskID string) (string, error) {
	var id string
	err := r.db.QueryRowContext(ctx,
		`SELECT id FROM task_runs WHERE task_id = ? AND status = 'running' ORDER BY started_at DESC, rowid DESC LIMIT 1`,
		taskID).Scan(&id)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", fmt.Errorf("find running attempt: %w", err)
	}
	return id, nil
}

// InterruptRunning closes every running attempt as interrupted with reason
// and returns the closed runs. It is the startup recovery sweep: a fresh
// process has no live work cycles, so any run still marked running is an
// orphan of a crash or an unclean stop.
func (r *TaskRunRepo) InterruptRunning(ctx context.Context, reason string) ([]*TaskRun, error) {
	ids, err := r.interruptRunningIDs(ctx, reason)
	if err != nil {
		return nil, err
	}
	runs := make([]*TaskRun, 0, len(ids))
	for _, id := range ids {
		run, err := r.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// interruptRunningIDs flips every running row to interrupted in a single
// statement and returns the affected IDs.
func (r *TaskRunRepo) interruptRunningIDs(ctx context.Context, reason string) ([]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`UPDATE task_runs SET status='interrupted', error=?, finished_at=CURRENT_TIMESTAMP
		 WHERE status='running' RETURNING id`, reason)
	if err != nil {
		return nil, fmt.Errorf("interrupt running task runs: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan interrupted run id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func scanTaskRun(s scanner) (*TaskRun, error) {
	run := &TaskRun{}
	var status string
	var finishedAt sql.NullTime
	if err := s.Scan(&run.ID, &run.TaskID, &run.AgentID, &status, &run.Report, &run.Error,
		&run.StartedAt, &finishedAt); err != nil {
		return nil, err
	}
	run.Status = TaskRunStatus(status)
	if finishedAt.Valid {
		run.FinishedAt = &finishedAt.Time
	}
	return run, nil
}
