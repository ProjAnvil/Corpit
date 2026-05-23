package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// AuditLog represents a row in the audit_logs table.
type AuditLog struct {
	ID        string
	CorpID    string
	AgentID   string
	Action    string
	Detail    string // JSON
	CreatedAt time.Time
}

// AuditLogRepo provides CRUD for audit_logs.
type AuditLogRepo struct {
	db *sql.DB
}

// NewAuditLogRepo creates a new AuditLogRepo.
func NewAuditLogRepo(db *sql.DB) *AuditLogRepo {
	return &AuditLogRepo{db: db}
}

// Create inserts a new audit log entry.
func (r *AuditLogRepo) Create(ctx context.Context, log *AuditLog) error {
	if log.ID == "" {
		log.ID = NewID()
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO audit_logs (id, corp_id, agent_id, action, detail) VALUES (?, ?, ?, ?, ?)`,
		log.ID, log.CorpID, nullStr(log.AgentID), log.Action, log.Detail)
	if err != nil {
		return fmt.Errorf("insert audit log: %w", err)
	}
	return nil
}

// ListByCorpID returns audit logs for a corp with optional filters.
func (r *AuditLogRepo) ListByCorpID(ctx context.Context, corpID string, agentID *string, since *time.Time, action *string, limit int) ([]*AuditLog, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `SELECT id, corp_id, COALESCE(agent_id,''), action, COALESCE(detail,''), created_at FROM audit_logs WHERE corp_id = ?`
	args := []any{corpID}

	if agentID != nil {
		query += ` AND agent_id = ?`
		args = append(args, *agentID)
	}
	if since != nil {
		query += ` AND created_at >= ?`
		args = append(args, *since)
	}
	if action != nil {
		query += ` AND action = ?`
		args = append(args, *action)
	}
	query += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list audit logs: %w", err)
	}
	defer rows.Close()
	return scanAuditLogs(rows)
}

// ListByAgentID returns audit logs for a specific agent.
func (r *AuditLogRepo) ListByAgentID(ctx context.Context, agentID string, limit int) ([]*AuditLog, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, corp_id, COALESCE(agent_id,''), action, COALESCE(detail,''), created_at
		 FROM audit_logs WHERE agent_id = ? ORDER BY created_at DESC LIMIT ?`, agentID, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit logs by agent: %w", err)
	}
	defer rows.Close()
	return scanAuditLogs(rows)
}

func scanAuditLogs(rows *sql.Rows) ([]*AuditLog, error) {
	var logs []*AuditLog
	for rows.Next() {
		l := &AuditLog{}
		if err := rows.Scan(&l.ID, &l.CorpID, &l.AgentID, &l.Action, &l.Detail, &l.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan audit log: %w", err)
		}
		logs = append(logs, l)
	}
	return logs, rows.Err()
}
