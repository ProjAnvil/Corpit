package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Compiled-in defaults for the corp-level agent backend settings. Kept as
// plain strings (not provider.AgentBackend) because the provider package
// imports this repository — importing back would create a cycle. The values
// MUST stay in sync with provider.BackendLangChain / provider.PartnerAnthropic.
// DSN_45: claude_sdk is gone; a stale stored value is repaired by migration
// `migrate_scheduler_config_claude_sdk_to_langchain`.
const (
	DefaultAgentBackend     = "langchain"
	DefaultLangChainPartner = "anthropic"
)

// SchedulerConfig represents a row in the scheduler_configs table.
type SchedulerConfig struct {
	ID                string
	CorpID            string
	MaxTurnsPerRoom   int
	AgentThinkTimeout string
	IdleRoomTimeout   string
	DefaultStrategy   string
	StreamOutput      bool
	AgentBackend      string
	LangChainPartner  string
	CreatedAt         time.Time
}

// SchedulerConfigRepo provides CRUD operations for scheduler_configs.
type SchedulerConfigRepo struct {
	db *sql.DB
}

func NewSchedulerConfigRepo(db *sql.DB) *SchedulerConfigRepo {
	return &SchedulerConfigRepo{db: db}
}

func (r *SchedulerConfigRepo) Create(ctx context.Context, cfg *SchedulerConfig) error {
	if cfg.ID == "" {
		cfg.ID = NewID()
	}
	cfg.normalizeAgentDefaults()
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO scheduler_configs (id, corp_id, max_turns_per_room, agent_think_timeout, idle_room_timeout, default_strategy, stream_output, agent_backend, langchain_partner)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cfg.ID, cfg.CorpID, cfg.MaxTurnsPerRoom, cfg.AgentThinkTimeout, cfg.IdleRoomTimeout, cfg.DefaultStrategy, cfg.StreamOutput,
		cfg.AgentBackend, cfg.LangChainPartner)
	if err != nil {
		return fmt.Errorf("insert scheduler config: %w", err)
	}
	return nil
}

// normalizeAgentDefaults fills empty agent backend fields with the compiled-in
// defaults so a zero-valued SchedulerConfig never persists "" over the column
// DEFAULTs.
func (cfg *SchedulerConfig) normalizeAgentDefaults() {
	if cfg.AgentBackend == "" {
		cfg.AgentBackend = DefaultAgentBackend
	}
	if cfg.LangChainPartner == "" {
		cfg.LangChainPartner = DefaultLangChainPartner
	}
}

func (r *SchedulerConfigRepo) GetByCorpID(ctx context.Context, corpID string) (*SchedulerConfig, error) {
	cfg := &SchedulerConfig{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, corp_id, max_turns_per_room, agent_think_timeout, idle_room_timeout, default_strategy, stream_output, agent_backend, langchain_partner, created_at
		 FROM scheduler_configs WHERE corp_id = ?`, corpID).
		Scan(&cfg.ID, &cfg.CorpID, &cfg.MaxTurnsPerRoom, &cfg.AgentThinkTimeout,
			&cfg.IdleRoomTimeout, &cfg.DefaultStrategy, &cfg.StreamOutput,
			&cfg.AgentBackend, &cfg.LangChainPartner, &cfg.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("get scheduler config: %w", err)
	}
	return cfg, nil
}

func (r *SchedulerConfigRepo) Update(ctx context.Context, cfg *SchedulerConfig) error {
	cfg.normalizeAgentDefaults()
	_, err := r.db.ExecContext(ctx,
		`UPDATE scheduler_configs SET max_turns_per_room=?, agent_think_timeout=?, idle_room_timeout=?, default_strategy=?, stream_output=?, agent_backend=?, langchain_partner=?
		 WHERE id = ?`,
		cfg.MaxTurnsPerRoom, cfg.AgentThinkTimeout, cfg.IdleRoomTimeout, cfg.DefaultStrategy, cfg.StreamOutput,
		cfg.AgentBackend, cfg.LangChainPartner, cfg.ID)
	if err != nil {
		return fmt.Errorf("update scheduler config: %w", err)
	}
	return nil
}

// UpdateStreamOutput updates only the stream_output flag for a given corp.
func (r *SchedulerConfigRepo) UpdateStreamOutput(ctx context.Context, corpID string, enabled bool) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE scheduler_configs SET stream_output=? WHERE corp_id = ?`, enabled, corpID)
	if err != nil {
		return fmt.Errorf("update stream output: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		// No row exists yet — create one with defaults.
		_, err = r.db.ExecContext(ctx,
			`INSERT INTO scheduler_configs (id, corp_id, stream_output) VALUES (?, ?, ?)`,
			NewID(), corpID, enabled)
		if err != nil {
			return fmt.Errorf("insert scheduler config for stream output: %w", err)
		}
	}
	return nil
}

// GetStreamOutput returns the stream_output setting for a corp. Defaults to true.
func (r *SchedulerConfigRepo) GetStreamOutput(ctx context.Context, corpID string) (bool, error) {
	var v bool
	err := r.db.QueryRowContext(ctx,
		`SELECT stream_output FROM scheduler_configs WHERE corp_id = ?`, corpID).Scan(&v)
	if err != nil {
		return true, nil // default to streaming
	}
	return v, nil
}

// UpdateAgentDefaults updates only the corp-level default agent backend and
// langchain partner. Creates a row with column defaults when none exists yet
// (same upsert pattern as UpdateStreamOutput).
func (r *SchedulerConfigRepo) UpdateAgentDefaults(ctx context.Context, corpID, backend, partner string) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE scheduler_configs SET agent_backend=?, langchain_partner=? WHERE corp_id = ?`, backend, partner, corpID)
	if err != nil {
		return fmt.Errorf("update agent defaults: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		// No row exists yet — create one with defaults.
		_, err = r.db.ExecContext(ctx,
			`INSERT INTO scheduler_configs (id, corp_id, agent_backend, langchain_partner) VALUES (?, ?, ?, ?)`,
			NewID(), corpID, backend, partner)
		if err != nil {
			return fmt.Errorf("insert scheduler config for agent defaults: %w", err)
		}
	}
	return nil
}

// GetAgentDefaults returns the corp-level default agent backend and langchain
// partner. Defaults to (DefaultAgentBackend, DefaultLangChainPartner) when no
// row exists — mirrors GetStreamOutput's default-on-error behavior so a
// missing config never blocks agent boot.
func (r *SchedulerConfigRepo) GetAgentDefaults(ctx context.Context, corpID string) (backend, partner string) {
	err := r.db.QueryRowContext(ctx,
		`SELECT agent_backend, langchain_partner FROM scheduler_configs WHERE corp_id = ?`, corpID).
		Scan(&backend, &partner)
	if err != nil {
		return DefaultAgentBackend, DefaultLangChainPartner
	}
	return backend, partner
}

// UpdateSkillScanSource persists the external skill scan source directory for
// a corp (DSN_47 §9.4). Creates a row with column defaults when none exists
// yet (same upsert pattern as UpdateStreamOutput).
func (r *SchedulerConfigRepo) UpdateSkillScanSource(ctx context.Context, corpID, path string) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE scheduler_configs SET skill_scan_source=? WHERE corp_id = ?`, path, corpID)
	if err != nil {
		return fmt.Errorf("update skill scan source: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		// No row exists yet — create one with defaults.
		_, err = r.db.ExecContext(ctx,
			`INSERT INTO scheduler_configs (id, corp_id, skill_scan_source) VALUES (?, ?, ?)`,
			NewID(), corpID, path)
		if err != nil {
			return fmt.Errorf("insert scheduler config for skill scan source: %w", err)
		}
	}
	return nil
}

// GetSkillScanSource returns the corp's persisted external skill scan source
// directory, or "" when unset (the scanner then uses its default
// ~/.claude/skills path).
func (r *SchedulerConfigRepo) GetSkillScanSource(ctx context.Context, corpID string) (string, error) {
	var path string
	err := r.db.QueryRowContext(ctx,
		`SELECT skill_scan_source FROM scheduler_configs WHERE corp_id = ?`, corpID).Scan(&path)
	if err != nil {
		return "", nil // no row / NULL → default empty
	}
	return path, nil
}
