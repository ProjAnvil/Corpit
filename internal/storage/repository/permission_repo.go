package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// PermissionEffect is allow or deny.
type PermissionEffect string

const (
	PermEffectAllow PermissionEffect = "allow"
	PermEffectDeny  PermissionEffect = "deny"
)

// PermissionPolicy represents a row in the permission_policies table.
type PermissionPolicy struct {
	ID         string
	AgentID    string
	Resource   string
	Action     string
	Effect     PermissionEffect
	Conditions string // JSON
	CreatedAt  time.Time
}

// PermissionPolicyRepo provides CRUD for permission_policies.
type PermissionPolicyRepo struct {
	db *sql.DB
}

// NewPermissionPolicyRepo creates a new PermissionPolicyRepo.
func NewPermissionPolicyRepo(db *sql.DB) *PermissionPolicyRepo {
	return &PermissionPolicyRepo{db: db}
}

// Create inserts a new permission policy.
func (r *PermissionPolicyRepo) Create(ctx context.Context, p *PermissionPolicy) error {
	if p.ID == "" {
		p.ID = NewID()
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO permission_policies (id, agent_id, resource, action, effect, conditions) VALUES (?, ?, ?, ?, ?, ?)`,
		p.ID, p.AgentID, p.Resource, p.Action, string(p.Effect), nullStr(p.Conditions))
	if err != nil {
		return fmt.Errorf("insert permission policy: %w", err)
	}
	return nil
}

// ListByAgentID returns all policies for a given agent.
func (r *PermissionPolicyRepo) ListByAgentID(ctx context.Context, agentID string) ([]*PermissionPolicy, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, agent_id, resource, action, effect, COALESCE(conditions,''), created_at
		 FROM permission_policies WHERE agent_id = ? ORDER BY created_at`, agentID)
	if err != nil {
		return nil, fmt.Errorf("list permission policies: %w", err)
	}
	defer rows.Close()
	return scanPermPolicies(rows)
}

// Delete removes a permission policy.
func (r *PermissionPolicyRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM permission_policies WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete permission policy: %w", err)
	}
	return nil
}

// DeleteByAgentID removes all policies for a given agent.
func (r *PermissionPolicyRepo) DeleteByAgentID(ctx context.Context, agentID string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM permission_policies WHERE agent_id = ?`, agentID)
	if err != nil {
		return fmt.Errorf("delete policies by agent: %w", err)
	}
	return nil
}

func scanPermPolicies(rows *sql.Rows) ([]*PermissionPolicy, error) {
	var policies []*PermissionPolicy
	for rows.Next() {
		p := &PermissionPolicy{}
		var effect string
		if err := rows.Scan(&p.ID, &p.AgentID, &p.Resource, &p.Action, &effect, &p.Conditions, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan permission policy: %w", err)
		}
		p.Effect = PermissionEffect(effect)
		policies = append(policies, p)
	}
	return policies, rows.Err()
}
