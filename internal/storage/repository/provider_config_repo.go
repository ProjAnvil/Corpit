package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ProviderConfig represents a row in the provider_configs table.
type ProviderConfig struct {
	ID        string
	Name      string
	Type      string
	Config    string // JSON
	Enabled   bool
	CreatedAt time.Time
}

// ProviderConfigRepo provides CRUD for provider_configs.
type ProviderConfigRepo struct {
	db *sql.DB
}

func NewProviderConfigRepo(db *sql.DB) *ProviderConfigRepo {
	return &ProviderConfigRepo{db: db}
}

func (r *ProviderConfigRepo) Create(ctx context.Context, pc *ProviderConfig) error {
	if pc.ID == "" {
		pc.ID = NewID()
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO provider_configs (id, name, type, config, enabled) VALUES (?, ?, ?, ?, ?)`,
		pc.ID, pc.Name, pc.Type, pc.Config, pc.Enabled)
	if err != nil {
		return fmt.Errorf("insert provider config: %w", err)
	}
	return nil
}

func (r *ProviderConfigRepo) GetByName(ctx context.Context, name string) (*ProviderConfig, error) {
	pc := &ProviderConfig{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, name, type, config, enabled, created_at FROM provider_configs WHERE name = ?`, name).
		Scan(&pc.ID, &pc.Name, &pc.Type, &pc.Config, &pc.Enabled, &pc.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("get provider config: %w", err)
	}
	return pc, nil
}

func (r *ProviderConfigRepo) GetByID(ctx context.Context, id string) (*ProviderConfig, error) {
	pc := &ProviderConfig{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, name, type, config, enabled, created_at FROM provider_configs WHERE id = ?`, id).
		Scan(&pc.ID, &pc.Name, &pc.Type, &pc.Config, &pc.Enabled, &pc.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("get provider config by id: %w", err)
	}
	return pc, nil
}

func (r *ProviderConfigRepo) List(ctx context.Context) ([]*ProviderConfig, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, name, type, config, enabled, created_at FROM provider_configs`)
	if err != nil {
		return nil, fmt.Errorf("list provider configs: %w", err)
	}
	defer rows.Close()

	var configs []*ProviderConfig
	for rows.Next() {
		pc := &ProviderConfig{}
		if err := rows.Scan(&pc.ID, &pc.Name, &pc.Type, &pc.Config, &pc.Enabled, &pc.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan provider config: %w", err)
		}
		configs = append(configs, pc)
	}
	return configs, rows.Err()
}

func (r *ProviderConfigRepo) Update(ctx context.Context, pc *ProviderConfig) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE provider_configs SET type=?, config=?, enabled=? WHERE id=?`,
		pc.Type, pc.Config, pc.Enabled, pc.ID)
	if err != nil {
		return fmt.Errorf("update provider config: %w", err)
	}
	return nil
}

func (r *ProviderConfigRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM provider_configs WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("delete provider config: %w", err)
	}
	return nil
}

// CountWithAPIKey returns the number of provider configs whose config JSON
// contains an `api_key_encrypted` field. Used to decide whether it is safe to
// rotate the encryption key pair (any non-zero count blocks rotation because
// the stored ciphertext would become undecryptable).
func (r *ProviderConfigRepo) CountWithAPIKey(ctx context.Context) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM provider_configs WHERE config LIKE '%"api_key_encrypted"%'`).
		Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count provider configs with api key: %w", err)
	}
	return n, nil
}
