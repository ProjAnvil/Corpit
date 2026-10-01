package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SandboxZone represents a trusted directory zone for an agent.
type SandboxZone struct {
	ID          string
	AgentID     string
	ZonePath    string // absolute path
	Permissions int    // bitmask (1=read, 2=write, 4=delete, 8=execute)
	Recursive   bool
	Description string
	CreatedAt   time.Time
}

// CommandPolicy stores per-agent command execution policy.
type CommandPolicy struct {
	ID              string
	AgentID         string
	AllowSafe       bool
	AllowModerate   bool
	AllowDangerous  bool
	DeniedCommands  string // comma-separated
	AllowedCommands string // comma-separated
	AllowOutbound   bool
	AllowedHosts    string // comma-separated
	DeniedHosts     string // comma-separated
	CreatedAt       time.Time
}

// SandboxPolicyRepo provides CRUD for sandbox_zones and command_policies.
type SandboxPolicyRepo struct {
	db *sql.DB
}

// NewSandboxPolicyRepo creates a new SandboxPolicyRepo.
func NewSandboxPolicyRepo(db *sql.DB) *SandboxPolicyRepo {
	return &SandboxPolicyRepo{db: db}
}

// --- SandboxZone CRUD ---

// CreateZone inserts a new trusted zone.
func (r *SandboxPolicyRepo) CreateZone(ctx context.Context, z *SandboxZone) error {
	if z.ID == "" {
		z.ID = NewID()
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO sandbox_zones (id, agent_id, zone_path, permissions, recursive, description)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		z.ID, z.AgentID, z.ZonePath, z.Permissions, boolToInt(z.Recursive), nullStr(z.Description).String)
	if err != nil {
		return fmt.Errorf("insert sandbox zone: %w", err)
	}
	return nil
}

// ListZonesByAgentID returns all trusted zones for an agent.
func (r *SandboxPolicyRepo) ListZonesByAgentID(ctx context.Context, agentID string) ([]*SandboxZone, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, agent_id, zone_path, permissions, recursive, COALESCE(description,''), created_at
		 FROM sandbox_zones WHERE agent_id = ? ORDER BY created_at`, agentID)
	if err != nil {
		return nil, fmt.Errorf("list sandbox zones: %w", err)
	}
	defer rows.Close()

	var zones []*SandboxZone
	for rows.Next() {
		z := &SandboxZone{}
		var recursive int
		if err := rows.Scan(&z.ID, &z.AgentID, &z.ZonePath, &z.Permissions, &recursive, &z.Description, &z.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan sandbox zone: %w", err)
		}
		z.Recursive = recursive != 0
		zones = append(zones, z)
	}
	return zones, rows.Err()
}

// DeleteZone removes a trusted zone by ID.
func (r *SandboxPolicyRepo) DeleteZone(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM sandbox_zones WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete sandbox zone: %w", err)
	}
	return nil
}

// DeleteZonesByAgentID removes all zones for an agent.
func (r *SandboxPolicyRepo) DeleteZonesByAgentID(ctx context.Context, agentID string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM sandbox_zones WHERE agent_id = ?`, agentID)
	if err != nil {
		return fmt.Errorf("delete sandbox zones by agent: %w", err)
	}
	return nil
}

// --- CommandPolicy CRUD ---

// UpsertCommandPolicy inserts or replaces the command policy for an agent.
func (r *SandboxPolicyRepo) UpsertCommandPolicy(ctx context.Context, p *CommandPolicy) error {
	if p.ID == "" {
		p.ID = NewID()
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO command_policies
		 (id, agent_id, allow_safe, allow_moderate, allow_dangerous,
		  denied_commands, allowed_commands, allow_outbound, allowed_hosts, denied_hosts)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(agent_id) DO UPDATE SET
		     allow_safe=excluded.allow_safe,
		     allow_moderate=excluded.allow_moderate,
		     allow_dangerous=excluded.allow_dangerous,
		     denied_commands=excluded.denied_commands,
		     allowed_commands=excluded.allowed_commands,
		     allow_outbound=excluded.allow_outbound,
		     allowed_hosts=excluded.allowed_hosts,
		     denied_hosts=excluded.denied_hosts`,
		p.ID, p.AgentID,
		boolToInt(p.AllowSafe), boolToInt(p.AllowModerate), boolToInt(p.AllowDangerous),
		p.DeniedCommands, p.AllowedCommands,
		boolToInt(p.AllowOutbound), p.AllowedHosts, p.DeniedHosts)
	if err != nil {
		return fmt.Errorf("upsert command policy: %w", err)
	}
	return nil
}

// GetCommandPolicy returns the command policy for an agent, or nil if not set.
func (r *SandboxPolicyRepo) GetCommandPolicy(ctx context.Context, agentID string) (*CommandPolicy, error) {
	p := &CommandPolicy{}
	var allowSafe, allowModerate, allowDangerous, allowOutbound int
	err := r.db.QueryRowContext(ctx,
		`SELECT id, agent_id, allow_safe, allow_moderate, allow_dangerous,
		        COALESCE(denied_commands,''), COALESCE(allowed_commands,''),
		        allow_outbound, COALESCE(allowed_hosts,''), COALESCE(denied_hosts,''),
		        created_at
		 FROM command_policies WHERE agent_id = ?`, agentID).
		Scan(&p.ID, &p.AgentID, &allowSafe, &allowModerate, &allowDangerous,
			&p.DeniedCommands, &p.AllowedCommands,
			&allowOutbound, &p.AllowedHosts, &p.DeniedHosts,
			&p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get command policy: %w", err)
	}
	p.AllowSafe = allowSafe != 0
	p.AllowModerate = allowModerate != 0
	p.AllowDangerous = allowDangerous != 0
	p.AllowOutbound = allowOutbound != 0
	return p, nil
}

// DeleteCommandPolicy removes the command policy for an agent.
func (r *SandboxPolicyRepo) DeleteCommandPolicy(ctx context.Context, agentID string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM command_policies WHERE agent_id = ?`, agentID)
	if err != nil {
		return fmt.Errorf("delete command policy: %w", err)
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SplitCSV splits a comma-separated string into a trimmed slice, filtering empty strings.
func SplitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var result []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}
