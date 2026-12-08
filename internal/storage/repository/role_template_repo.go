package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// RoleTemplate represents a row in the role_templates table.
type RoleTemplate struct {
	ID              string
	CorpID          string
	Name            string
	DisplayName     string
	Level           string
	Category        string // executive, engineering, product, operations
	MaxCount        int    // 0 = unlimited
	DefaultProvider string
	DefaultModel    string
	Personality     string // JSON
	Skills          string // JSON
	// Capabilities is a JSON array of capability names. It is the reviewable
	// grant set for this position: agents hired from the template inherit it,
	// and the startup patch re-derives each agent's tool surface from it.
	Capabilities         string
	SystemPromptTemplate string
	CreatedAt            time.Time
}

// RoleTemplateRepo provides CRUD operations for role_templates.
type RoleTemplateRepo struct {
	db *sql.DB
}

func NewRoleTemplateRepo(db *sql.DB) *RoleTemplateRepo {
	return &RoleTemplateRepo{db: db}
}

func (r *RoleTemplateRepo) Create(ctx context.Context, tmpl *RoleTemplate) error {
	if tmpl.ID == "" {
		tmpl.ID = NewID()
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO role_templates (id, corp_id, name, display_name, level, category, max_count, default_provider, default_model, personality, skills, capabilities, system_prompt_template)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		tmpl.ID, tmpl.CorpID, tmpl.Name, tmpl.DisplayName, tmpl.Level,
		tmpl.Category, tmpl.MaxCount,
		tmpl.DefaultProvider, tmpl.DefaultModel, tmpl.Personality, tmpl.Skills,
		tmpl.Capabilities, tmpl.SystemPromptTemplate)
	if err != nil {
		return fmt.Errorf("insert role template: %w", err)
	}
	return nil
}

func (r *RoleTemplateRepo) GetByID(ctx context.Context, id string) (*RoleTemplate, error) {
	tmpl := &RoleTemplate{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, corp_id, name, display_name, level, COALESCE(category,'engineering'), COALESCE(max_count,0),
		        default_provider, default_model,
		        COALESCE(personality,''), COALESCE(skills,''), COALESCE(capabilities,''),
		        COALESCE(system_prompt_template,''), created_at
		 FROM role_templates WHERE id = ?`, id).
		Scan(&tmpl.ID, &tmpl.CorpID, &tmpl.Name, &tmpl.DisplayName, &tmpl.Level,
			&tmpl.Category, &tmpl.MaxCount,
			&tmpl.DefaultProvider, &tmpl.DefaultModel, &tmpl.Personality, &tmpl.Skills,
			&tmpl.Capabilities, &tmpl.SystemPromptTemplate, &tmpl.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("get role template: %w", err)
	}
	return tmpl, nil
}

func (r *RoleTemplateRepo) ListByCorpID(ctx context.Context, corpID string) ([]*RoleTemplate, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, corp_id, name, display_name, level, COALESCE(category,'engineering'), COALESCE(max_count,0),
		        default_provider, default_model,
		        COALESCE(personality,''), COALESCE(skills,''), COALESCE(capabilities,''),
		        COALESCE(system_prompt_template,''), created_at
		 FROM role_templates WHERE corp_id = ? ORDER BY created_at`, corpID)
	if err != nil {
		return nil, fmt.Errorf("list role templates: %w", err)
	}
	defer rows.Close()

	var templates []*RoleTemplate
	for rows.Next() {
		tmpl := &RoleTemplate{}
		if err := rows.Scan(&tmpl.ID, &tmpl.CorpID, &tmpl.Name, &tmpl.DisplayName, &tmpl.Level,
			&tmpl.Category, &tmpl.MaxCount,
			&tmpl.DefaultProvider, &tmpl.DefaultModel, &tmpl.Personality, &tmpl.Skills,
			&tmpl.Capabilities, &tmpl.SystemPromptTemplate, &tmpl.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan role template: %w", err)
		}
		templates = append(templates, tmpl)
	}
	return templates, rows.Err()
}

func (r *RoleTemplateRepo) FindByName(ctx context.Context, corpID, name string) (*RoleTemplate, error) {
	tmpl := &RoleTemplate{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, corp_id, name, display_name, level, COALESCE(category,'engineering'), COALESCE(max_count,0),
		        default_provider, default_model,
		        COALESCE(personality,''), COALESCE(skills,''), COALESCE(capabilities,''),
		        COALESCE(system_prompt_template,''), created_at
		 FROM role_templates WHERE corp_id = ? AND name = ?`, corpID, name).
		Scan(&tmpl.ID, &tmpl.CorpID, &tmpl.Name, &tmpl.DisplayName, &tmpl.Level,
			&tmpl.Category, &tmpl.MaxCount,
			&tmpl.DefaultProvider, &tmpl.DefaultModel, &tmpl.Personality, &tmpl.Skills,
			&tmpl.Capabilities, &tmpl.SystemPromptTemplate, &tmpl.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("find role template by name: %w", err)
	}
	return tmpl, nil
}

func (r *RoleTemplateRepo) Update(ctx context.Context, tmpl *RoleTemplate) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE role_templates SET name=?, display_name=?, level=?, category=?, max_count=?,
		        default_provider=?, default_model=?,
		        personality=?, skills=?, capabilities=?, system_prompt_template=?
		 WHERE id = ?`,
		tmpl.Name, tmpl.DisplayName, tmpl.Level, tmpl.Category, tmpl.MaxCount,
		tmpl.DefaultProvider, tmpl.DefaultModel,
		tmpl.Personality, tmpl.Skills, tmpl.Capabilities, tmpl.SystemPromptTemplate, tmpl.ID)
	if err != nil {
		return fmt.Errorf("update role template: %w", err)
	}
	return nil
}

// Upsert inserts a new template or updates an existing one matched by (corp_id, name).
func (r *RoleTemplateRepo) Upsert(ctx context.Context, tmpl *RoleTemplate) error {
	existing, err := r.FindByName(ctx, tmpl.CorpID, tmpl.Name)
	if err == nil && existing != nil {
		// Update mutable fields, keep the original ID.
		existing.DisplayName = tmpl.DisplayName
		existing.Level = tmpl.Level
		existing.Category = tmpl.Category
		existing.MaxCount = tmpl.MaxCount
		existing.DefaultProvider = tmpl.DefaultProvider
		existing.DefaultModel = tmpl.DefaultModel
		existing.Personality = tmpl.Personality
		existing.Skills = tmpl.Skills
		existing.Capabilities = tmpl.Capabilities
		existing.SystemPromptTemplate = tmpl.SystemPromptTemplate
		return r.Update(ctx, existing)
	}
	// Not found — insert.
	return r.Create(ctx, tmpl)
}

func (r *RoleTemplateRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM role_templates WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete role template: %w", err)
	}
	return nil
}
