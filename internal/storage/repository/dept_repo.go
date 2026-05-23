package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Department represents a row in the departments table.
type Department struct {
	ID          string
	CorpID      string
	Name        string
	Description string
	HeadAgentID string
	CreatedAt   time.Time
}

// DeptRepo provides CRUD for departments.
type DeptRepo struct {
	db *sql.DB
}

func NewDeptRepo(db *sql.DB) *DeptRepo {
	return &DeptRepo{db: db}
}

func (r *DeptRepo) Create(ctx context.Context, d *Department) error {
	if d.ID == "" {
		d.ID = NewID()
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO departments (id, corp_id, name, description, head_agent_id) VALUES (?, ?, ?, ?, ?)`,
		d.ID, d.CorpID, d.Name, d.Description, nullStr(d.HeadAgentID))
	if err != nil {
		return fmt.Errorf("insert department: %w", err)
	}
	return nil
}

func (r *DeptRepo) GetByID(ctx context.Context, id string) (*Department, error) {
	d := &Department{}
	var headAgent sql.NullString
	err := r.db.QueryRowContext(ctx,
		`SELECT id, corp_id, name, COALESCE(description,''), head_agent_id, created_at FROM departments WHERE id = ?`, id).
		Scan(&d.ID, &d.CorpID, &d.Name, &d.Description, &headAgent, &d.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("get department: %w", err)
	}
	d.HeadAgentID = headAgent.String
	return d, nil
}

func (r *DeptRepo) ListByCorpID(ctx context.Context, corpID string) ([]*Department, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, corp_id, name, COALESCE(description,''), head_agent_id, created_at FROM departments WHERE corp_id = ?`, corpID)
	if err != nil {
		return nil, fmt.Errorf("list departments: %w", err)
	}
	defer rows.Close()

	var depts []*Department
	for rows.Next() {
		d := &Department{}
		var headAgent sql.NullString
		if err := rows.Scan(&d.ID, &d.CorpID, &d.Name, &d.Description, &headAgent, &d.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan department: %w", err)
		}
		d.HeadAgentID = headAgent.String
		depts = append(depts, d)
	}
	return depts, rows.Err()
}

// Update updates a department.
func (r *DeptRepo) Update(ctx context.Context, d *Department) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE departments SET name=?, description=?, head_agent_id=? WHERE id=?`,
		d.Name, d.Description, nullStr(d.HeadAgentID), d.ID)
	if err != nil {
		return fmt.Errorf("update department: %w", err)
	}
	return nil
}

// UpdateHeadAgent sets the head agent for a department.
func (r *DeptRepo) UpdateHeadAgent(ctx context.Context, deptID, agentID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE departments SET head_agent_id=? WHERE id=?`, nullStr(agentID), deptID)
	if err != nil {
		return fmt.Errorf("update department head: %w", err)
	}
	return nil
}

// Delete removes a department.
func (r *DeptRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM departments WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("delete department: %w", err)
	}
	return nil
}

// FindByName finds a department by name within a corp.
func (r *DeptRepo) FindByName(ctx context.Context, corpID, name string) (*Department, error) {
	d := &Department{}
	var headAgent sql.NullString
	err := r.db.QueryRowContext(ctx,
		`SELECT id, corp_id, name, COALESCE(description,''), head_agent_id, created_at FROM departments WHERE corp_id = ? AND name = ?`,
		corpID, name).
		Scan(&d.ID, &d.CorpID, &d.Name, &d.Description, &headAgent, &d.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("find department by name: %w", err)
	}
	d.HeadAgentID = headAgent.String
	return d, nil
}
