package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// SocialEdge represents a row in the social_edges table.
type SocialEdge struct {
	ID         string
	FromID     string
	ToID       string
	EdgeType   string // INVITED, MENTIONED, REPLIED_TO, CO_DISCUSSED, REACTED, IGNORED
	Weight     float64
	EventCount int
	LastUpdate time.Time
	CreatedAt  time.Time
}

// SocialEdgeRepo is the read-only accessor for the frozen social_edges
// table. Since DSN_41 the live social graph runs on the embedded Vectra
// engine; this repo exists solely so a fresh graph can migrate the legacy
// rows on first boot (snapshot absent). Write paths were removed with the
// migration — do not reintroduce them; new edges belong to the engine.
type SocialEdgeRepo struct {
	db *sql.DB
}

// NewSocialEdgeRepo creates a new SocialEdgeRepo.
func NewSocialEdgeRepo(db *sql.DB) *SocialEdgeRepo {
	return &SocialEdgeRepo{db: db}
}

// ListAll returns all social edges ordered by most recent update. It is
// the one query the DSN_41 migration consumes.
func (r *SocialEdgeRepo) ListAll(ctx context.Context) ([]*SocialEdge, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, from_id, to_id, edge_type, weight, event_count, last_update, created_at
		FROM social_edges
		ORDER BY last_update DESC, id DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list social edges: %w", err)
	}
	defer rows.Close()

	var edges []*SocialEdge
	for rows.Next() {
		e := &SocialEdge{}
		var lastUpdate, createdAt string
		if err := rows.Scan(&e.ID, &e.FromID, &e.ToID, &e.EdgeType, &e.Weight, &e.EventCount, &lastUpdate, &createdAt); err != nil {
			return nil, fmt.Errorf("scan social edge: %w", err)
		}
		e.LastUpdate, _ = time.Parse(time.RFC3339, lastUpdate)
		e.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
		edges = append(edges, e)
	}
	return edges, rows.Err()
}
