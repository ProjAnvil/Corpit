package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Agent represents a row in the agents table.
type Agent struct {
	ID           string
	CorpID       string
	DeptID       string
	Name         string
	Role         string
	Level        string
	ReportsTo    string
	Provider     string
	Model        string
	WorkspaceDir string
	Config       string // JSON
	Permissions  string // JSON
	Status       string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// AgentRepo provides CRUD for agents.
type AgentRepo struct {
	db *sql.DB
}

func NewAgentRepo(db *sql.DB) *AgentRepo {
	return &AgentRepo{db: db}
}

func (r *AgentRepo) Create(ctx context.Context, a *Agent) error {
	if a.ID == "" {
		a.ID = NewID()
	}
	if a.Status == "" {
		a.Status = "idle"
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO agents (id, corp_id, dept_id, name, role, level, reports_to, provider, model, workspace_dir, config, permissions, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.CorpID, nullStr(a.DeptID), a.Name, a.Role, a.Level,
		nullStr(a.ReportsTo), a.Provider, a.Model,
		nullStr(a.WorkspaceDir), a.Config, nullStr(a.Permissions), a.Status)
	if err != nil {
		return fmt.Errorf("insert agent: %w", err)
	}
	return nil
}

func (r *AgentRepo) GetByID(ctx context.Context, id string) (*Agent, error) {
	a := &Agent{}
	var deptID, reportsTo, wsDir, perms sql.NullString
	err := r.db.QueryRowContext(ctx,
		`SELECT id, corp_id, dept_id, name, role, level, reports_to, provider, model, workspace_dir, config, permissions, status, created_at, updated_at
		 FROM agents WHERE id = ?`, id).
		Scan(&a.ID, &a.CorpID, &deptID, &a.Name, &a.Role, &a.Level, &reportsTo,
			&a.Provider, &a.Model, &wsDir, &a.Config, &perms, &a.Status, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("get agent: %w", err)
	}
	a.DeptID = deptID.String
	a.ReportsTo = reportsTo.String
	a.WorkspaceDir = wsDir.String
	a.Permissions = perms.String
	return a, nil
}

func (r *AgentRepo) ListByCorpID(ctx context.Context, corpID string) ([]*Agent, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, corp_id, dept_id, name, role, level, reports_to, provider, model, workspace_dir, config, permissions, status, created_at, updated_at
		 FROM agents WHERE corp_id = ?`, corpID)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	defer rows.Close()
	return scanAgents(rows)
}

func (r *AgentRepo) FindByRole(ctx context.Context, corpID, role string) ([]*Agent, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, corp_id, dept_id, name, role, level, reports_to, provider, model, workspace_dir, config, permissions, status, created_at, updated_at
		 FROM agents WHERE corp_id = ? AND role = ?`, corpID, role)
	if err != nil {
		return nil, fmt.Errorf("find agents by role: %w", err)
	}
	defer rows.Close()
	return scanAgents(rows)
}

func (r *AgentRepo) FindByDepartment(ctx context.Context, deptID string) ([]*Agent, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, corp_id, dept_id, name, role, level, reports_to, provider, model, workspace_dir, config, permissions, status, created_at, updated_at
		 FROM agents WHERE dept_id = ?`, deptID)
	if err != nil {
		return nil, fmt.Errorf("find agents by dept: %w", err)
	}
	defer rows.Close()
	return scanAgents(rows)
}

func (r *AgentRepo) UpdateStatus(ctx context.Context, id, status string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE agents SET status=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`, status, id)
	if err != nil {
		return fmt.Errorf("update agent status: %w", err)
	}
	return nil
}

// Update updates mutable fields of an agent.
func (r *AgentRepo) Update(ctx context.Context, a *Agent) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE agents SET dept_id=?, role=?, level=?, reports_to=?, provider=?, model=?, workspace_dir=?, config=?, permissions=?, status=?, updated_at=CURRENT_TIMESTAMP
		 WHERE id=?`,
		nullStr(a.DeptID), a.Role, a.Level, nullStr(a.ReportsTo),
		a.Provider, a.Model, nullStr(a.WorkspaceDir), a.Config,
		nullStr(a.Permissions), a.Status, a.ID)
	if err != nil {
		return fmt.Errorf("update agent: %w", err)
	}
	return nil
}

// FindByName finds an agent by name within a corp.
func (r *AgentRepo) FindByName(ctx context.Context, corpID, name string) (*Agent, error) {
	a := &Agent{}
	var deptID, reportsTo, wsDir, perms sql.NullString
	err := r.db.QueryRowContext(ctx,
		`SELECT id, corp_id, dept_id, name, role, level, reports_to, provider, model, workspace_dir, config, permissions, status, created_at, updated_at
		 FROM agents WHERE corp_id = ? AND name = ?`, corpID, name).
		Scan(&a.ID, &a.CorpID, &deptID, &a.Name, &a.Role, &a.Level, &reportsTo,
			&a.Provider, &a.Model, &wsDir, &a.Config, &perms, &a.Status, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("find agent by name: %w", err)
	}
	a.DeptID = deptID.String
	a.ReportsTo = reportsTo.String
	a.WorkspaceDir = wsDir.String
	a.Permissions = perms.String
	return a, nil
}

// SearchByName finds agents whose name contains the query (case-insensitive).
func (r *AgentRepo) SearchByName(ctx context.Context, corpID, query string) ([]*Agent, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, corp_id, dept_id, name, role, level, reports_to, provider, model, workspace_dir, config, permissions, status, created_at, updated_at
		 FROM agents WHERE corp_id = ? AND LOWER(name) LIKE '%' || LOWER(?) || '%'`, corpID, query)
	if err != nil {
		return nil, fmt.Errorf("search agents by name: %w", err)
	}
	defer rows.Close()
	return scanAgents(rows)
}

// ListSubordinates returns direct reports of a given agent.
func (r *AgentRepo) ListSubordinates(ctx context.Context, agentID string) ([]*Agent, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, corp_id, dept_id, name, role, level, reports_to, provider, model, workspace_dir, config, permissions, status, created_at, updated_at
		 FROM agents WHERE reports_to = ?`, agentID)
	if err != nil {
		return nil, fmt.Errorf("list subordinates: %w", err)
	}
	defer rows.Close()
	return scanAgents(rows)
}

func (r *AgentRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM agents WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("delete agent: %w", err)
	}
	return nil
}

func scanAgents(rows *sql.Rows) ([]*Agent, error) {
	var agents []*Agent
	for rows.Next() {
		a := &Agent{}
		var deptID, reportsTo, wsDir, perms sql.NullString
		if err := rows.Scan(&a.ID, &a.CorpID, &deptID, &a.Name, &a.Role, &a.Level, &reportsTo,
			&a.Provider, &a.Model, &wsDir, &a.Config, &perms, &a.Status, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan agent: %w", err)
		}
		a.DeptID = deptID.String
		a.ReportsTo = reportsTo.String
		a.WorkspaceDir = wsDir.String
		a.Permissions = perms.String
		agents = append(agents, a)
	}
	return agents, rows.Err()
}

func nullStr(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}
