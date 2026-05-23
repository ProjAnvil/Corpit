package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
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
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO scheduler_configs (id, corp_id, max_turns_per_room, agent_think_timeout, idle_room_timeout, default_strategy, stream_output)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		cfg.ID, cfg.CorpID, cfg.MaxTurnsPerRoom, cfg.AgentThinkTimeout, cfg.IdleRoomTimeout, cfg.DefaultStrategy, cfg.StreamOutput)
	if err != nil {
		return fmt.Errorf("insert scheduler config: %w", err)
	}
	return nil
}

func (r *SchedulerConfigRepo) GetByCorpID(ctx context.Context, corpID string) (*SchedulerConfig, error) {
	cfg := &SchedulerConfig{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, corp_id, max_turns_per_room, agent_think_timeout, idle_room_timeout, default_strategy, stream_output, created_at
		 FROM scheduler_configs WHERE corp_id = ?`, corpID).
		Scan(&cfg.ID, &cfg.CorpID, &cfg.MaxTurnsPerRoom, &cfg.AgentThinkTimeout,
			&cfg.IdleRoomTimeout, &cfg.DefaultStrategy, &cfg.StreamOutput, &cfg.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("get scheduler config: %w", err)
	}
	return cfg, nil
}

func (r *SchedulerConfigRepo) Update(ctx context.Context, cfg *SchedulerConfig) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE scheduler_configs SET max_turns_per_room=?, agent_think_timeout=?, idle_room_timeout=?, default_strategy=?, stream_output=?
		 WHERE id = ?`,
		cfg.MaxTurnsPerRoom, cfg.AgentThinkTimeout, cfg.IdleRoomTimeout, cfg.DefaultStrategy, cfg.StreamOutput, cfg.ID)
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
