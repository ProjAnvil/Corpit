package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Artifact represents a row in the artifacts table.
type Artifact struct {
	ID        string
	TaskID    string
	Type      string // code, document, design
	Name      string
	Content   string
	Version   int
	AgentID   string
	CreatedAt time.Time
}

// ArtifactRepo provides CRUD for artifacts.
type ArtifactRepo struct {
	db *sql.DB
}

// NewArtifactRepo creates a new ArtifactRepo.
func NewArtifactRepo(db *sql.DB) *ArtifactRepo {
	return &ArtifactRepo{db: db}
}

// Create inserts a new artifact.
func (r *ArtifactRepo) Create(ctx context.Context, a *Artifact) error {
	if a.ID == "" {
		a.ID = NewID()
	}
	if a.Version == 0 {
		a.Version = 1
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO artifacts (id, task_id, type, name, content, agent_id)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		a.ID, a.TaskID, a.Type, a.Name, a.Content, a.AgentID)
	if err != nil {
		return fmt.Errorf("insert artifact: %w", err)
	}
	return nil
}

// GetByID returns an artifact by ID.
func (r *ArtifactRepo) GetByID(ctx context.Context, id string) (*Artifact, error) {
	a := &Artifact{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, task_id, type, name, content, agent_id, created_at FROM artifacts WHERE id = ?`, id).
		Scan(&a.ID, &a.TaskID, &a.Type, &a.Name, &a.Content, &a.AgentID, &a.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("get artifact: %w", err)
	}
	return a, nil
}

// ListByTask returns all artifacts for a given task.
func (r *ArtifactRepo) ListByTask(ctx context.Context, taskID string) ([]*Artifact, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, task_id, type, name, content, agent_id, created_at
		 FROM artifacts WHERE task_id = ? ORDER BY created_at ASC`, taskID)
	if err != nil {
		return nil, fmt.Errorf("list artifacts by task: %w", err)
	}
	defer rows.Close()
	return scanArtifacts(rows)
}

// ListByAgent returns artifacts created by a specific agent.
func (r *ArtifactRepo) ListByAgent(ctx context.Context, agentID string) ([]*Artifact, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, task_id, type, name, content, agent_id, created_at
		 FROM artifacts WHERE agent_id = ? ORDER BY created_at DESC`, agentID)
	if err != nil {
		return nil, fmt.Errorf("list artifacts by agent: %w", err)
	}
	defer rows.Close()
	return scanArtifacts(rows)
}

// Delete removes an artifact.
func (r *ArtifactRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM artifacts WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete artifact: %w", err)
	}
	return nil
}

func scanArtifacts(rows *sql.Rows) ([]*Artifact, error) {
	var artifacts []*Artifact
	for rows.Next() {
		a := &Artifact{}
		if err := rows.Scan(&a.ID, &a.TaskID, &a.Type, &a.Name, &a.Content, &a.AgentID, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan artifact: %w", err)
		}
		artifacts = append(artifacts, a)
	}
	return artifacts, rows.Err()
}
