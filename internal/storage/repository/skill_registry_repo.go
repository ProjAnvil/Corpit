package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Skill represents a row in the skills table (DSN_24 §5.1).
// A skill is identified by (corp_id, name, source) and carries metadata
// for authorization, content hashing, and on-disk file resolution.
type Skill struct {
	ID          string
	CorpID      string
	Name        string
	Source      string // "workspace" | "claude"
	Description string
	FilePath    string // resolved absolute path (file or directory)
	Enabled     bool
	ContentHash string // SHA256 first 16 bytes hex
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// AgentSkill represents a row in the agent_skills table (DSN_24 §5.2).
// It records an explicit grant of a skill to an agent.
type AgentSkill struct {
	ID        string
	AgentID   string
	SkillID   string
	GrantedBy string // "system" | "human" | "migration" | agent ID
	GrantedAt time.Time
}

// SkillRoleDefault represents a row in the skill_role_defaults table (DSN_24 §5.3).
// It grants a skill to every agent of the given OrgLevel.
type SkillRoleDefault struct {
	ID       string
	SkillID  string
	OrgLevel string // "CEO" | "VP" | "Manager" | "IC"
}

// SkillRegistryRepo provides CRUD for the skill registry tables.
// All operations run against the corp DB (skill authorization is per-corp data).
type SkillRegistryRepo struct {
	db *sql.DB
}

// NewSkillRegistryRepo creates a SkillRegistryRepo backed by the given corp DB.
func NewSkillRegistryRepo(db *sql.DB) *SkillRegistryRepo {
	return &SkillRegistryRepo{db: db}
}

// UpsertSkill inserts or updates a skill row. The (corp_id, name, source)
// UNIQUE constraint drives the upsert: on conflict, description, file_path,
// content_hash, and updated_at are refreshed. The id and enabled columns
// are preserved on conflict (enabled can be toggled separately via SetEnabled).
func (r *SkillRegistryRepo) UpsertSkill(ctx context.Context, s *Skill) error {
	if s.ID == "" {
		s.ID = NewID()
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO skills (id, corp_id, name, source, description, file_path, enabled, content_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(corp_id, name, source) DO UPDATE SET
			description  = excluded.description,
			file_path    = excluded.file_path,
			content_hash = excluded.content_hash,
			updated_at   = CURRENT_TIMESTAMP`,
		s.ID, s.CorpID, s.Name, s.Source, s.Description,
		nullStr(s.FilePath), boolToInt(s.Enabled), nullStr(s.ContentHash))
	if err != nil {
		return fmt.Errorf("upsert skill %q: %w", s.Name, err)
	}
	return nil
}

// GetSkillByName returns the first enabled skill matching the given name
// in the current corp DB. If no skill is found, sql.ErrNoRows is returned.
// When multiple sources exist for the same name, the workspace source is
// preferred (ORDER BY CASE).
func (r *SkillRegistryRepo) GetSkillByName(ctx context.Context, name string) (*Skill, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, corp_id, name, source, description, file_path, enabled, content_hash, created_at, updated_at
		FROM skills
		WHERE name = ? AND enabled = 1
		ORDER BY CASE source WHEN 'workspace' THEN 0 ELSE 1 END
		LIMIT 1`, name)
	return scanSkill(row)
}

// GetSkillByID returns the skill with the given ID.
func (r *SkillRegistryRepo) GetSkillByID(ctx context.Context, id string) (*Skill, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, corp_id, name, source, description, file_path, enabled, content_hash, created_at, updated_at
		FROM skills WHERE id = ?`, id)
	return scanSkill(row)
}

// SetEnabled toggles the enabled flag on a skill.
func (r *SkillRegistryRepo) SetEnabled(ctx context.Context, skillID string, enabled bool) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE skills SET enabled = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		boolToInt(enabled), skillID)
	if err != nil {
		return fmt.Errorf("set enabled on skill %s: %w", skillID, err)
	}
	return nil
}

// DeleteGrantsByGrantedBy removes all agent_skills rows whose granted_by matches
// the given value. Used by the dev-phase skill sync (DSN_33 §8 simplified) to
// clear old system/migration grants before re-authorizing every agent's source
// skills, while preserving runtime manual grants (granted_by=<agentID>,
// produced by corpit_grant_skill / promote_skill). Idempotent — a no-op when no
// rows match.
func (r *SkillRegistryRepo) DeleteGrantsByGrantedBy(ctx context.Context, grantedBy string) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM agent_skills WHERE granted_by = ?`, grantedBy)
	if err != nil {
		return fmt.Errorf("delete grants by granted_by %q: %w", grantedBy, err)
	}
	return nil
}

// DeleteGrantsByAgentAndGrantedBy removes all agent_skills rows for a single
// agent whose granted_by matches the given value. Unlike
// DeleteGrantsByGrantedBy (which clears grants globally across every agent),
// this scopes the deletion to one agent so that re-authorizing an agent's
// source skills after a settings update does not disturb other agents' grants.
// Idempotent — a no-op when no rows match.
func (r *SkillRegistryRepo) DeleteGrantsByAgentAndGrantedBy(ctx context.Context, agentID, grantedBy string) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM agent_skills WHERE agent_id = ? AND granted_by = ?`,
		agentID, grantedBy)
	if err != nil {
		return fmt.Errorf("delete grants for agent %s by granted_by %q: %w", agentID, grantedBy, err)
	}
	return nil
}

// GrantAgentSkill inserts an agent_skills row. The UNIQUE(agent_id, skill_id)
// constraint makes this idempotent: re-granting an already-granted skill is
// a no-op (INSERT OR IGNORE). Returns nil on both insert and ignore.
func (r *SkillRegistryRepo) GrantAgentSkill(ctx context.Context, agentID, skillID, grantedBy string) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO agent_skills (id, agent_id, skill_id, granted_by)
		VALUES (?, ?, ?, ?)`,
		NewID(), agentID, skillID, grantedBy)
	if err != nil {
		return fmt.Errorf("grant skill %s to agent %s: %w", skillID, agentID, err)
	}
	return nil
}

// RevokeAgentSkill removes an agent_skills row. Returns nil even if no row
// existed (idempotent).
func (r *SkillRegistryRepo) RevokeAgentSkill(ctx context.Context, agentID, skillID string) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM agent_skills WHERE agent_id = ? AND skill_id = ?`,
		agentID, skillID)
	if err != nil {
		return fmt.Errorf("revoke skill %s from agent %s: %w", skillID, agentID, err)
	}
	return nil
}

// SetRoleDefault inserts a skill_role_defaults row. The UNIQUE(skill_id, org_level)
// constraint makes this idempotent.
func (r *SkillRegistryRepo) SetRoleDefault(ctx context.Context, skillID, orgLevel string) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO skill_role_defaults (id, skill_id, org_level)
		VALUES (?, ?, ?)`,
		NewID(), skillID, orgLevel)
	if err != nil {
		return fmt.Errorf("set role default skill %s level %s: %w", skillID, orgLevel, err)
	}
	return nil
}

// IsGranted returns true if the agent has access to a skill with the given name.
// Access is granted when ANY of the following holds (DSN_24 §5.3):
//   - An explicit agent_skills row exists for an enabled skill with this name.
//   - A skill_role_defaults row matches the agent's OrgLevel for an enabled skill.
//
// Both conditions require the skill to be enabled (enabled = 1).
func (r *SkillRegistryRepo) IsGranted(ctx context.Context, agentID, skillName string) (bool, error) {
	var granted bool
	err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM agent_skills ast
			JOIN skills s ON ast.skill_id = s.id
			WHERE ast.agent_id = ? AND s.name = ? AND s.enabled = 1
		) OR EXISTS(
			SELECT 1 FROM skill_role_defaults srd
			JOIN skills s ON srd.skill_id = s.id
			JOIN agents a ON a.level = srd.org_level
			WHERE a.id = ? AND s.name = ? AND s.enabled = 1
		)`, agentID, skillName, agentID, skillName).Scan(&granted)
	if err != nil {
		return false, fmt.Errorf("check IsGranted for agent %s skill %q: %w", agentID, skillName, err)
	}
	return granted, nil
}

// ListGranted returns all enabled skills the agent has access to, via either
// explicit agent_skills grants or skill_role_defaults matching the agent's
// OrgLevel. Results are deduplicated (a skill granted both explicitly and via
// role default appears once). This is the Level 0 discovery data source
// (DSN_33 §6.1).
func (r *SkillRegistryRepo) ListGranted(ctx context.Context, agentID string) ([]*Skill, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.corp_id, s.name, s.source, s.description, s.file_path, s.enabled, s.content_hash, s.created_at, s.updated_at
		FROM skills s
		WHERE s.enabled = 1 AND (
			EXISTS(
				SELECT 1 FROM agent_skills ast
				WHERE ast.skill_id = s.id AND ast.agent_id = ?
			)
			OR EXISTS(
				SELECT 1 FROM skill_role_defaults srd
				JOIN agents a ON a.level = srd.org_level
				WHERE srd.skill_id = s.id AND a.id = ?
			)
		)
		ORDER BY s.name`, agentID, agentID)
	if err != nil {
		return nil, fmt.Errorf("list granted skills for agent %s: %w", agentID, err)
	}
	defer rows.Close()

	var skills []*Skill
	for rows.Next() {
		s, err := scanSkillRows(rows)
		if err != nil {
			return nil, err
		}
		skills = append(skills, s)
	}
	return skills, rows.Err()
}

// GetContentHash returns the stored content_hash for the skill with the given
// name (first enabled match), or "" if not found.
func (r *SkillRegistryRepo) GetContentHash(ctx context.Context, name string) (string, error) {
	var hash sql.NullString
	err := r.db.QueryRowContext(ctx,
		`SELECT content_hash FROM skills WHERE name = ? AND enabled = 1 LIMIT 1`, name).Scan(&hash)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", fmt.Errorf("get content_hash for %q: %w", name, err)
	}
	if !hash.Valid {
		return "", nil
	}
	return hash.String, nil
}

// ListAll returns all registered skills (enabled and disabled) in the corp DB.
// Used by migration/Sync to detect drift.
func (r *SkillRegistryRepo) ListAll(ctx context.Context) ([]*Skill, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, corp_id, name, source, description, file_path, enabled, content_hash, created_at, updated_at
		FROM skills ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list all skills: %w", err)
	}
	defer rows.Close()

	var skills []*Skill
	for rows.Next() {
		s, err := scanSkillRows(rows)
		if err != nil {
			return nil, err
		}
		skills = append(skills, s)
	}
	return skills, rows.Err()
}

// --- helpers ---

// scanner abstracts *sql.Row and *sql.Rows for shared scan logic.
type scanner interface {
	Scan(dest ...any) error
}

func scanSkill(row scanner) (*Skill, error) {
	s := &Skill{}
	var filePath, contentHash sql.NullString
	var enabled int
	err := row.Scan(
		&s.ID, &s.CorpID, &s.Name, &s.Source, &s.Description,
		&filePath, &enabled, &contentHash, &s.CreatedAt, &s.UpdatedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("skill not found: %w", err)
		}
		return nil, fmt.Errorf("scan skill: %w", err)
	}
	s.FilePath = filePath.String
	s.ContentHash = contentHash.String
	s.Enabled = enabled == 1
	return s, nil
}

// scanSkillRows wraps scanSkill for *sql.Rows (same column layout).
func scanSkillRows(rows *sql.Rows) (*Skill, error) {
	return scanSkill(rows)
}
