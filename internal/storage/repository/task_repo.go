package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// TaskStatus represents the lifecycle stage of a task.
type TaskStatus string

const (
	TaskStatusCreated    TaskStatus = "created"
	TaskStatusAssigned   TaskStatus = "assigned"
	TaskStatusInProgress TaskStatus = "in_progress"
	TaskStatusInReview   TaskStatus = "in_review"
	TaskStatusCompleted  TaskStatus = "completed"
	TaskStatusBlocked    TaskStatus = "blocked"
	TaskStatusCancelled  TaskStatus = "cancelled"
)

// ValidTaskTransitions defines the allowed state transitions.
var ValidTaskTransitions = map[TaskStatus][]TaskStatus{
	TaskStatusCreated:    {TaskStatusAssigned, TaskStatusCancelled},
	TaskStatusAssigned:   {TaskStatusInProgress, TaskStatusCancelled},
	TaskStatusInProgress: {TaskStatusInReview, TaskStatusCompleted, TaskStatusBlocked, TaskStatusCancelled},
	TaskStatusInReview:   {TaskStatusInProgress, TaskStatusCompleted, TaskStatusCancelled},
	TaskStatusBlocked:    {TaskStatusInProgress, TaskStatusCancelled},
}

// CanTransition checks if a task can move from its current status to the target.
func CanTransition(from, to TaskStatus) bool {
	targets, ok := ValidTaskTransitions[from]
	if !ok {
		return false
	}
	for _, t := range targets {
		if t == to {
			return true
		}
	}
	return false
}

// Task represents a row in the tasks table.
type Task struct {
	ID          string
	ParentID    string
	CorpID      string
	Title       string
	Description string
	AssignedTo  string
	CreatedBy   string
	Status      TaskStatus
	Priority    int
	RoomID      string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	CompletedAt *time.Time
	// ExpectedArtifacts lists deliverable paths (relative to the assignee's
	// working scope) that the Stop-hook artifact validator checks before
	// accepting a completion claim. Empty means the task is not validated.
	ExpectedArtifacts []string
}

// TaskRepo provides CRUD for tasks.
type TaskRepo struct {
	db *sql.DB
}

// NewTaskRepo creates a new TaskRepo.
func NewTaskRepo(db *sql.DB) *TaskRepo {
	return &TaskRepo{db: db}
}

// Create inserts a new task.
func (r *TaskRepo) Create(ctx context.Context, t *Task) error {
	if t.ID == "" {
		t.ID = NewID()
	}
	if t.Status == "" {
		t.Status = TaskStatusCreated
	}
	if t.Priority == 0 {
		t.Priority = 3
	}
	artifactsJSON := marshalExpectedArtifacts(t.ExpectedArtifacts)
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO tasks (id, parent_id, corp_id, title, description, assigned_to, created_by, status, priority, room_id, expected_artifacts)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, nullStr(t.ParentID), t.CorpID, t.Title, t.Description,
		nullStr(t.AssignedTo), t.CreatedBy, string(t.Status), t.Priority, nullStr(t.RoomID), artifactsJSON)
	if err != nil {
		return fmt.Errorf("insert task: %w", err)
	}
	return nil
}

// GetByID returns a task by ID (including its expected_artifacts list).
func (r *TaskRepo) GetByID(ctx context.Context, id string) (*Task, error) {
	t := &Task{}
	var parentID, assignedTo, roomID, artifactsJSON sql.NullString
	var completedAt sql.NullTime
	var status string
	err := r.db.QueryRowContext(ctx,
		`SELECT id, parent_id, corp_id, title, COALESCE(description,''), assigned_to, created_by, status, priority, room_id, created_at, updated_at, completed_at, expected_artifacts
		 FROM tasks WHERE id = ?`, id).
		Scan(&t.ID, &parentID, &t.CorpID, &t.Title, &t.Description, &assignedTo, &t.CreatedBy,
			&status, &t.Priority, &roomID, &t.CreatedAt, &t.UpdatedAt, &completedAt, &artifactsJSON)
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	t.ParentID = parentID.String
	t.AssignedTo = assignedTo.String
	t.RoomID = roomID.String
	t.Status = TaskStatus(status)
	if completedAt.Valid {
		t.CompletedAt = &completedAt.Time
	}
	t.ExpectedArtifacts = unmarshalExpectedArtifacts(artifactsJSON.String)
	return t, nil
}

// ListByCorpID returns tasks for a corp with optional status filter.
func (r *TaskRepo) ListByCorpID(ctx context.Context, corpID string, status *TaskStatus) ([]*Task, error) {
	var query string
	var args []any
	if status != nil {
		query = `SELECT id, parent_id, corp_id, title, COALESCE(description,''), assigned_to, created_by, status, priority, room_id, created_at, updated_at, completed_at
		 FROM tasks WHERE corp_id = ? AND status = ? ORDER BY priority ASC, created_at DESC`
		args = []any{corpID, string(*status)}
	} else {
		query = `SELECT id, parent_id, corp_id, title, COALESCE(description,''), assigned_to, created_by, status, priority, room_id, created_at, updated_at, completed_at
		 FROM tasks WHERE corp_id = ? ORDER BY priority ASC, created_at DESC`
		args = []any{corpID}
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()
	return scanTasks(rows)
}

// ListByAssignee returns tasks assigned to a given agent.
func (r *TaskRepo) ListByAssignee(ctx context.Context, agentID string) ([]*Task, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, parent_id, corp_id, title, COALESCE(description,''), assigned_to, created_by, status, priority, room_id, created_at, updated_at, completed_at
		 FROM tasks WHERE assigned_to = ? AND status NOT IN ('completed','cancelled') ORDER BY priority ASC, created_at DESC`,
		agentID)
	if err != nil {
		return nil, fmt.Errorf("list tasks by assignee: %w", err)
	}
	defer rows.Close()
	return scanTasks(rows)
}

// ListSubtasks returns direct children of a task.
func (r *TaskRepo) ListSubtasks(ctx context.Context, parentID string) ([]*Task, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, parent_id, corp_id, title, COALESCE(description,''), assigned_to, created_by, status, priority, room_id, created_at, updated_at, completed_at
		 FROM tasks WHERE parent_id = ? ORDER BY priority ASC, created_at ASC`,
		parentID)
	if err != nil {
		return nil, fmt.Errorf("list subtasks: %w", err)
	}
	defer rows.Close()
	return scanTasks(rows)
}

// UpdateStatus changes a task's status.
func (r *TaskRepo) UpdateStatus(ctx context.Context, id string, status TaskStatus) error {
	var completedSQL string
	if status == TaskStatusCompleted {
		completedSQL = ", completed_at=CURRENT_TIMESTAMP"
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE tasks SET status=?, updated_at=CURRENT_TIMESTAMP`+completedSQL+` WHERE id=?`,
		string(status), id)
	if err != nil {
		return fmt.Errorf("update task status: %w", err)
	}
	return nil
}

// UpdateStatusExpected changes a task's status only when the row is still in
// the expected status (compare-and-swap). It reports whether the write landed;
// a false return means the status moved concurrently and the caller must
// re-validate. This closes the read-validate-write TOCTOU window that
// multiple status writers (LLM tools, schedulers, orchestrator) would
// otherwise race through.
func (r *TaskRepo) UpdateStatusExpected(ctx context.Context, id string, from, to TaskStatus) (bool, error) {
	var completedSQL string
	if to == TaskStatusCompleted {
		completedSQL = ", completed_at=CURRENT_TIMESTAMP"
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE tasks SET status=?, updated_at=CURRENT_TIMESTAMP`+completedSQL+` WHERE id=? AND status=?`,
		string(to), id, string(from))
	if err != nil {
		return false, fmt.Errorf("update task status (cas): %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("update task status (cas): %w", err)
	}
	return n > 0, nil
}

// UpdateAssignee changes the task's assignee.
func (r *TaskRepo) UpdateAssignee(ctx context.Context, id, agentID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE tasks SET assigned_to=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		nullStr(agentID), id)
	if err != nil {
		return fmt.Errorf("update task assignee: %w", err)
	}
	return nil
}

// UpdateRoomID sets the associated room ID of a task.
func (r *TaskRepo) UpdateRoomID(ctx context.Context, id, roomID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE tasks SET room_id=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		nullStr(roomID), id)
	if err != nil {
		return fmt.Errorf("update task room_id: %w", err)
	}
	return nil
}

// AllSubtasksCompleted checks if all subtasks of a task are completed.
func (r *TaskRepo) AllSubtasksCompleted(ctx context.Context, parentID string) (bool, error) {
	var total, completed int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(CASE WHEN status='completed' THEN 1 ELSE 0 END), 0) FROM tasks WHERE parent_id = ?`,
		parentID).Scan(&total, &completed)
	if err != nil {
		return false, fmt.Errorf("check subtasks: %w", err)
	}
	if total == 0 {
		return true, nil // no subtasks means parent can be completed
	}
	return total == completed, nil
}

// CountByAssignee returns the number of active tasks for an agent.
func (r *TaskRepo) CountByAssignee(ctx context.Context, agentID string) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tasks WHERE assigned_to = ? AND status NOT IN ('completed','cancelled')`,
		agentID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count tasks by assignee: %w", err)
	}
	return count, nil
}

// ListActiveWithArtifacts returns an agent's open tasks that carry
// expected_artifacts (status created/assigned/in_progress/in_review and a
// non-empty artifact list). This is the query behind the Stop-hook
// artifact validator — it deliberately skips completed/cancelled/blocked
// tasks so a stale artifact list cannot block every future stop.
func (r *TaskRepo) ListActiveWithArtifacts(ctx context.Context, agentID string) ([]*Task, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, parent_id, corp_id, title, COALESCE(description,''), assigned_to, created_by, status, priority, room_id, created_at, updated_at, completed_at, expected_artifacts
		 FROM tasks
		 WHERE assigned_to = ?
		   AND status IN ('created','assigned','in_progress','in_review')
		   AND expected_artifacts IS NOT NULL AND expected_artifacts != '[]' AND expected_artifacts != ''
		 ORDER BY priority ASC, created_at ASC`,
		agentID)
	if err != nil {
		return nil, fmt.Errorf("list tasks with artifacts: %w", err)
	}
	defer rows.Close()

	var tasks []*Task
	for rows.Next() {
		t := &Task{}
		var parentID, assignedTo, roomID, artifactsJSON sql.NullString
		var completedAt sql.NullTime
		var status string
		if err := rows.Scan(&t.ID, &parentID, &t.CorpID, &t.Title, &t.Description,
			&assignedTo, &t.CreatedBy, &status, &t.Priority, &roomID,
			&t.CreatedAt, &t.UpdatedAt, &completedAt, &artifactsJSON); err != nil {
			return nil, fmt.Errorf("scan task: %w", err)
		}
		t.ParentID = parentID.String
		t.AssignedTo = assignedTo.String
		t.RoomID = roomID.String
		t.Status = TaskStatus(status)
		if completedAt.Valid {
			t.CompletedAt = &completedAt.Time
		}
		t.ExpectedArtifacts = unmarshalExpectedArtifacts(artifactsJSON.String)
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

func marshalExpectedArtifacts(paths []string) string {
	if len(paths) == 0 {
		return "[]"
	}
	b, err := json.Marshal(paths)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func unmarshalExpectedArtifacts(s string) []string {
	if s == "" {
		return nil
	}
	var paths []string
	if err := json.Unmarshal([]byte(s), &paths); err != nil {
		return nil
	}
	return paths
}

// Delete removes a task.
func (r *TaskRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete task: %w", err)
	}
	return nil
}

func scanTasks(rows *sql.Rows) ([]*Task, error) {
	var tasks []*Task
	for rows.Next() {
		t := &Task{}
		var parentID, assignedTo, roomID sql.NullString
		var completedAt sql.NullTime
		var status string
		if err := rows.Scan(&t.ID, &parentID, &t.CorpID, &t.Title, &t.Description,
			&assignedTo, &t.CreatedBy, &status, &t.Priority, &roomID,
			&t.CreatedAt, &t.UpdatedAt, &completedAt); err != nil {
			return nil, fmt.Errorf("scan task: %w", err)
		}
		t.ParentID = parentID.String
		t.AssignedTo = assignedTo.String
		t.RoomID = roomID.String
		t.Status = TaskStatus(status)
		if completedAt.Valid {
			t.CompletedAt = &completedAt.Time
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}
