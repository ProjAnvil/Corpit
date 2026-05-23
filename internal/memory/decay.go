package memory

import (
	"context"
	"database/sql"
	"log/slog"
	"math"
	"time"
)

// DecayConfig controls memory importance decay.
type DecayConfig struct {
	// HalfLife is how often inactive memories lose half their importance.
	HalfLife time.Duration
	// FloorImportance is the lowest importance a memory can decay to.
	FloorImportance float64
	// MaxCapacity is the per-owner memory limit before eviction.
	MaxCapacity int
}

// DefaultDecayConfig returns sensible defaults.
func DefaultDecayConfig() DecayConfig {
	return DecayConfig{
		HalfLife:        7 * 24 * time.Hour, // 1 week
		FloorImportance: 0.05,
		MaxCapacity:     500,
	}
}

// DecayManager handles periodic importance decay and eviction.
type DecayManager struct {
	db     *sql.DB
	cfg    DecayConfig
	logger *slog.Logger
}

// NewDecayManager creates a decay manager.
func NewDecayManager(db *sql.DB, cfg DecayConfig) *DecayManager {
	return &DecayManager{
		db:     db,
		cfg:    cfg,
		logger: slog.With("component", "memory_decay"),
	}
}

// DecayAll reduces importance of all memories that have not been accessed
// within one half-life period.
func (d *DecayManager) DecayAll(ctx context.Context) (int, error) {
	cutoff := time.Now().Add(-d.cfg.HalfLife)
	halfLifeHours := d.cfg.HalfLife.Hours()
	if halfLifeHours <= 0 {
		halfLifeHours = 168 // 1 week default
	}

	// For each stale memory, new_importance = importance * 0.5^(hours_since_access / half_life_hours)
	// We simplify: multiply by 0.5 for anything older than cutoff.
	result, err := d.db.ExecContext(ctx, `
		UPDATE memories 
		SET importance = MAX(?, importance * 0.5)
		WHERE accessed_at < ? AND importance > ?`,
		d.cfg.FloorImportance, cutoff, d.cfg.FloorImportance)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	if n > 0 {
		d.logger.Info("decayed memories", "count", n)
	}
	return int(n), nil
}

// Evict removes low-importance memories when an owner exceeds capacity.
func (d *DecayManager) Evict(ctx context.Context, ownerID, scope string) (int, error) {
	var count int
	err := d.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM memories WHERE owner_id = ? AND scope = ?",
		ownerID, scope).Scan(&count)
	if err != nil {
		return 0, err
	}

	excess := count - d.cfg.MaxCapacity
	if excess <= 0 {
		return 0, nil
	}

	result, err := d.db.ExecContext(ctx, `
		DELETE FROM memories 
		WHERE id IN (
			SELECT id FROM memories 
			WHERE owner_id = ? AND scope = ? 
			ORDER BY importance ASC, accessed_at ASC 
			LIMIT ?
		)`, ownerID, scope, excess)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	d.logger.Info("evicted memories", "owner", ownerID, "count", n)
	return int(n), nil
}

// TouchAccessed updates the accessed_at timestamp for a memory.
func (d *DecayManager) TouchAccessed(ctx context.Context, memoryID string) error {
	_, err := d.db.ExecContext(ctx,
		"UPDATE memories SET accessed_at = CURRENT_TIMESTAMP WHERE id = ?", memoryID)
	return err
}

// ComputeDecayFactor calculates the decay multiplier for a given duration.
func ComputeDecayFactor(elapsed, halfLife time.Duration) float64 {
	if halfLife <= 0 {
		return 1.0
	}
	return math.Pow(0.5, float64(elapsed)/float64(halfLife))
}

// CleanExpired removes memories whose expires_at has passed.
func (d *DecayManager) CleanExpired(ctx context.Context) (int, error) {
	result, err := d.db.ExecContext(ctx,
		`DELETE FROM memories WHERE expires_at IS NOT NULL AND expires_at < CURRENT_TIMESTAMP`)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	if n > 0 {
		d.logger.Info("cleaned expired memories", "count", n)
	}
	return int(n), nil
}
