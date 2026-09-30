package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// McpServiceRow is a row of the mcp_services table (DSN_40 §4.1). EnvBlob and
// HeadersBlob are opaque to the repo: the engine layer encrypts/decrypts
// them (secrets at rest), so the repo round-trips them verbatim. ArgsJSON is
// a JSON string array; EnvBlob/HeadersBlob are JSON maps (plain or encrypted).
type McpServiceRow struct {
	ID          string
	CorpID      string
	Name        string // doubles as the MCP server key (mcp__<name>__<tool>)
	Transport   string // "stdio" | "sse" | "http"
	Command     string
	ArgsJSON    string
	EnvBlob     string // "" = not configured
	URL         string
	HeadersBlob string // "" = not configured
	Enabled     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// McpServiceRepo provides CRUD for the corp-level MCP service registry.
type McpServiceRepo struct {
	db *sql.DB
}

func NewMcpServiceRepo(db *sql.DB) *McpServiceRepo {
	return &McpServiceRepo{db: db}
}

const mcpServiceColumns = `id, corp_id, name, transport, command, args, url, enabled, created_at, updated_at, env, headers`

func scanMcpServiceRow(row scanner, s *McpServiceRow) error {
	var env, headers sql.NullString
	var enabled int
	err := row.Scan(&s.ID, &s.CorpID, &s.Name, &s.Transport, &s.Command, &s.ArgsJSON,
		&s.URL, &enabled, &s.CreatedAt, &s.UpdatedAt, &env, &headers)
	if err != nil {
		return fmt.Errorf("scan mcp service: %w", err)
	}
	s.Enabled = enabled == 1
	s.EnvBlob = env.String
	s.HeadersBlob = headers.String
	return nil
}

func (r *McpServiceRepo) Create(ctx context.Context, s *McpServiceRow) error {
	if s.ID == "" {
		s.ID = NewID()
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO mcp_services (id, corp_id, name, transport, command, args, env, url, headers, enabled)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.CorpID, s.Name, s.Transport, s.Command, s.ArgsJSON,
		nullStr(s.EnvBlob), s.URL, nullStr(s.HeadersBlob), boolToInt(s.Enabled))
	if err != nil {
		return fmt.Errorf("create mcp service %q: %w", s.Name, err)
	}
	return nil
}

func (r *McpServiceRepo) Update(ctx context.Context, s *McpServiceRow) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE mcp_services SET name=?, transport=?, command=?, args=?, env=?, url=?, headers=?, enabled=?, updated_at=CURRENT_TIMESTAMP
		WHERE id = ?`,
		s.Name, s.Transport, s.Command, s.ArgsJSON,
		nullStr(s.EnvBlob), s.URL, nullStr(s.HeadersBlob), boolToInt(s.Enabled), s.ID)
	if err != nil {
		return fmt.Errorf("update mcp service %s: %w", s.ID, err)
	}
	return nil
}

func (r *McpServiceRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM mcp_services WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete mcp service %s: %w", id, err)
	}
	return nil
}

func (r *McpServiceRepo) GetByID(ctx context.Context, id string) (*McpServiceRow, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+mcpServiceColumns+` FROM mcp_services WHERE id = ?`, id)
	s := &McpServiceRow{}
	if err := scanMcpServiceRow(row, s); err != nil {
		return nil, fmt.Errorf("get mcp service %s: %w", id, err)
	}
	return s, nil
}

func (r *McpServiceRepo) GetByName(ctx context.Context, corpID, name string) (*McpServiceRow, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+mcpServiceColumns+` FROM mcp_services WHERE corp_id = ? AND name = ?`, corpID, name)
	s := &McpServiceRow{}
	if err := scanMcpServiceRow(row, s); err != nil {
		return nil, fmt.Errorf("get mcp service %q: %w", name, err)
	}
	return s, nil
}

// ListByCorpID returns the corp's MCP services ordered by name; enabledOnly
// filters disabled services out (the boot-time effective-set resolution only
// ever needs enabled ones).
func (r *McpServiceRepo) ListByCorpID(ctx context.Context, corpID string, enabledOnly bool) ([]*McpServiceRow, error) {
	q := `SELECT ` + mcpServiceColumns + ` FROM mcp_services WHERE corp_id = ?`
	if enabledOnly {
		q += ` AND enabled = 1`
	}
	q += ` ORDER BY name`
	rows, err := r.db.QueryContext(ctx, q, corpID)
	if err != nil {
		return nil, fmt.Errorf("list mcp services: %w", err)
	}
	defer rows.Close()
	var out []*McpServiceRow
	for rows.Next() {
		s := &McpServiceRow{}
		if err := scanMcpServiceRow(rows, s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
