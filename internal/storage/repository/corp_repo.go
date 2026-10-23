package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// DefaultCorpTemplateID is the template corps fall back to when none is given.
// It must stay in sync with the DEFAULT in migration ddlGlobalV7 — a mismatch
// would give new corps a different org shape from pre-existing ones.
const DefaultCorpTemplateID = "it-studio"

// Corp represents a row in the corps table.
type Corp struct {
	ID         string
	Name       string
	Mission    string
	TemplateID string
	Config     string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// CorpRepo provides CRUD operations for corps.
type CorpRepo struct {
	db *sql.DB
}

func NewCorpRepo(db *sql.DB) *CorpRepo {
	return &CorpRepo{db: db}
}

func (r *CorpRepo) Create(ctx context.Context, c *Corp) error {
	if c.ID == "" {
		c.ID = NewID()
	}
	if c.TemplateID == "" {
		c.TemplateID = DefaultCorpTemplateID
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO corps (id, name, mission, template_id, config) VALUES (?, ?, ?, ?, ?)`,
		c.ID, c.Name, c.Mission, c.TemplateID, c.Config)
	if err != nil {
		return fmt.Errorf("insert corp: %w", err)
	}
	return nil
}

func (r *CorpRepo) GetByID(ctx context.Context, id string) (*Corp, error) {
	c := &Corp{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, name, mission, COALESCE(template_id,''), COALESCE(config,''), created_at, updated_at FROM corps WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.Mission, &c.TemplateID, &c.Config, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("get corp: %w", err)
	}
	return c, nil
}

func (r *CorpRepo) List(ctx context.Context) ([]*Corp, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, name, mission, COALESCE(template_id,''), COALESCE(config,''), created_at, updated_at FROM corps`)
	if err != nil {
		return nil, fmt.Errorf("list corps: %w", err)
	}
	defer rows.Close()

	var corps []*Corp
	for rows.Next() {
		c := &Corp{}
		if err := rows.Scan(&c.ID, &c.Name, &c.Mission, &c.TemplateID, &c.Config, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan corp: %w", err)
		}
		corps = append(corps, c)
	}
	return corps, rows.Err()
}

func (r *CorpRepo) Update(ctx context.Context, c *Corp) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE corps SET name=?, mission=?, config=?, updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		c.Name, c.Mission, c.Config, c.ID)
	if err != nil {
		return fmt.Errorf("update corp: %w", err)
	}
	return nil
}

func (r *CorpRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM corps WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("delete corp: %w", err)
	}
	return nil
}
