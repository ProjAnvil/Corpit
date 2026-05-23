package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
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

// SocialEdgeRepo provides CRUD for the social_edges table.
type SocialEdgeRepo struct {
	db *sql.DB
}

// SocialEdgeStats contains aggregate information about stored social edges.
type SocialEdgeStats struct {
	TotalEdges        int
	TotalInteractions int
	EdgeTypeCounts    map[string]int
}

// NewSocialEdgeRepo creates a new SocialEdgeRepo.
func NewSocialEdgeRepo(db *sql.DB) *SocialEdgeRepo {
	return &SocialEdgeRepo{db: db}
}

// Upsert inserts a new edge or updates existing one (weight += edge.Weight, event_count++).
// The maxWeight parameter caps the accumulated weight (0 means no cap).
func (r *SocialEdgeRepo) Upsert(ctx context.Context, edge *SocialEdge) error {
	return r.UpsertWithCap(ctx, edge, 0)
}

// UpsertWithCap inserts a new edge or updates existing one, capping weight at maxWeight.
// If maxWeight <= 0 the weight is uncapped.
func (r *SocialEdgeRepo) UpsertWithCap(ctx context.Context, edge *SocialEdge, maxWeight float64) error {
	if edge.ID == "" {
		edge.ID = NewID()
	}
	now := time.Now().UTC().Format(time.RFC3339)

	if maxWeight > 0 {
		_, err := r.db.ExecContext(ctx, `
			INSERT INTO social_edges (id, from_id, to_id, edge_type, weight, event_count, last_update, created_at)
			VALUES (?, ?, ?, ?, ?, 1, ?, ?)
			ON CONFLICT(from_id, to_id, edge_type) DO UPDATE SET
				weight = MIN(weight + excluded.weight, ?),
				event_count = event_count + 1,
				last_update = excluded.last_update
		`, edge.ID, edge.FromID, edge.ToID, edge.EdgeType, edge.Weight, now, now, maxWeight)
		if err != nil {
			return fmt.Errorf("upsert social edge: %w", err)
		}
	} else {
		_, err := r.db.ExecContext(ctx, `
			INSERT INTO social_edges (id, from_id, to_id, edge_type, weight, event_count, last_update, created_at)
			VALUES (?, ?, ?, ?, ?, 1, ?, ?)
			ON CONFLICT(from_id, to_id, edge_type) DO UPDATE SET
				weight = weight + excluded.weight,
				event_count = event_count + 1,
				last_update = excluded.last_update
		`, edge.ID, edge.FromID, edge.ToID, edge.EdgeType, edge.Weight, now, now)
		if err != nil {
			return fmt.Errorf("upsert social edge: %w", err)
		}
	}
	return nil
}

// GetEdge returns a specific edge by from, to, and type.
func (r *SocialEdgeRepo) GetEdge(ctx context.Context, fromID, toID, edgeType string) (*SocialEdge, error) {
	e := &SocialEdge{}
	var lastUpdate, createdAt string
	err := r.db.QueryRowContext(ctx, `
		SELECT id, from_id, to_id, edge_type, weight, event_count, last_update, created_at
		FROM social_edges WHERE from_id = ? AND to_id = ? AND edge_type = ?
	`, fromID, toID, edgeType).Scan(
		&e.ID, &e.FromID, &e.ToID, &e.EdgeType, &e.Weight, &e.EventCount, &lastUpdate, &createdAt,
	)
	if err != nil {
		return nil, fmt.Errorf("get social edge: %w", err)
	}
	e.LastUpdate, _ = time.Parse(time.RFC3339, lastUpdate)
	e.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
	return e, nil
}

// ListAll returns all social edges ordered by most recent update.
func (r *SocialEdgeRepo) ListAll(ctx context.Context) ([]*SocialEdge, error) {
	return r.ListAllWithFilter(ctx, nil, 0, nil)
}

// ListAllWithFilter returns social edges matching the provided filters.
func (r *SocialEdgeRepo) ListAllWithFilter(ctx context.Context, types []string, minWeight float64, since *time.Time) ([]*SocialEdge, error) {
	where := make([]string, 0, 3)
	args := make([]any, 0, len(types)+2)

	cleanTypes := make([]string, 0, len(types))
	for _, typ := range types {
		if trimmed := strings.TrimSpace(typ); trimmed != "" {
			cleanTypes = append(cleanTypes, trimmed)
		}
	}
	if len(cleanTypes) > 0 {
		placeholders := make([]string, len(cleanTypes))
		for i, typ := range cleanTypes {
			placeholders[i] = "?"
			args = append(args, typ)
		}
		where = append(where, "edge_type IN ("+strings.Join(placeholders, ",")+")")
	}
	if minWeight > 0 {
		where = append(where, "ABS(weight) >= ?")
		args = append(args, minWeight)
	}
	if since != nil {
		where = append(where, "last_update >= ?")
		args = append(args, since.UTC().Format(time.RFC3339))
	}

	query := `
		SELECT id, from_id, to_id, edge_type, weight, event_count, last_update, created_at
		FROM social_edges`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY last_update DESC, id DESC"

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list social edges with filter: %w", err)
	}
	defer rows.Close()
	return scanSocialEdges(rows)
}

// Stats returns aggregate counts for the social graph.
func (r *SocialEdgeRepo) Stats(ctx context.Context) (*SocialEdgeStats, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT edge_type, COUNT(*), COALESCE(SUM(event_count), 0)
		FROM social_edges
		GROUP BY edge_type
	`)
	if err != nil {
		return nil, fmt.Errorf("social edge stats: %w", err)
	}
	defer rows.Close()

	stats := &SocialEdgeStats{EdgeTypeCounts: map[string]int{}}
	for rows.Next() {
		var edgeType string
		var edgeCount int
		var interactions int
		if err := rows.Scan(&edgeType, &edgeCount, &interactions); err != nil {
			return nil, fmt.Errorf("scan social edge stats: %w", err)
		}
		stats.EdgeTypeCounts[edgeType] = edgeCount
		stats.TotalEdges += edgeCount
		stats.TotalInteractions += interactions
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return stats, nil
}

// ListByAgent returns all edges where the agent is the source (from_id).
func (r *SocialEdgeRepo) ListByAgent(ctx context.Context, agentID string) ([]*SocialEdge, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, from_id, to_id, edge_type, weight, event_count, last_update, created_at
		FROM social_edges WHERE from_id = ?
	`, agentID)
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

// ListEdgesToAgent returns all edges pointing to agentID (to_id = agentID).
func (r *SocialEdgeRepo) ListEdgesToAgent(ctx context.Context, agentID string) ([]*SocialEdge, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, from_id, to_id, edge_type, weight, event_count, last_update, created_at
		FROM social_edges WHERE to_id = ?
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("list edges to agent: %w", err)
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

// SumWeightFrom returns the sum of all edge weights originating from agentID.
func (r *SocialEdgeRepo) SumWeightFrom(ctx context.Context, agentID string) (float64, error) {
	var sum sql.NullFloat64
	err := r.db.QueryRowContext(ctx, `
		SELECT SUM(weight) FROM social_edges WHERE from_id = ?
	`, agentID).Scan(&sum)
	if err != nil {
		return 0, fmt.Errorf("sum weights: %w", err)
	}
	if !sum.Valid {
		return 0, nil
	}
	return sum.Float64, nil
}

// WeightFromTo returns the total weight from senderID to agentID across all edge types.
func (r *SocialEdgeRepo) WeightFromTo(ctx context.Context, fromID, toID string) (float64, error) {
	var sum sql.NullFloat64
	err := r.db.QueryRowContext(ctx, `
		SELECT SUM(weight) FROM social_edges WHERE from_id = ? AND to_id = ?
	`, fromID, toID).Scan(&sum)
	if err != nil {
		return 0, fmt.Errorf("weight from-to: %w", err)
	}
	if !sum.Valid {
		return 0, nil
	}
	return sum.Float64, nil
}

// DecayAll multiplies all weights by decayFactor. Returns rows affected.
func (r *SocialEdgeRepo) DecayAll(ctx context.Context, decayFactor float64) (int64, error) {
	res, err := r.db.ExecContext(ctx, `
		UPDATE social_edges SET weight = weight * ?
	`, decayFactor)
	if err != nil {
		return 0, fmt.Errorf("decay social edges: %w", err)
	}
	return res.RowsAffected()
}

// DeleteByAgent removes all edges involving an agent (from or to).
func (r *SocialEdgeRepo) DeleteByAgent(ctx context.Context, agentID string) error {
	_, err := r.db.ExecContext(ctx, `
		DELETE FROM social_edges WHERE from_id = ? OR to_id = ?
	`, agentID, agentID)
	if err != nil {
		return fmt.Errorf("delete social edges: %w", err)
	}
	return nil
}

func scanSocialEdges(rows *sql.Rows) ([]*SocialEdge, error) {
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
