package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// DecisionRecord represents a row in the decision_records table.
type DecisionRecord struct {
	ID              string
	EventID         string
	AgentID         string
	RoomID          string
	GraphScore      float64
	SemanticScore   float64
	TopicScore      float64
	CompositeScore  float64
	Decision        string // REPLY_NOW | CONSIDER | SILENCE
	MonologueAction string // REPLY | SILENCE (only for CONSIDER)
	FinalAction     string // REPLY | SILENCE
	Reasoning       string
	CreatedAt       time.Time

	// ThinkingText holds the free-form reasoning the model emitted in the
	// explicit decide stage (provider.ReplyDecision.Thinking). Reasoning keeps
	// the short verdict justification; this field keeps the thought process
	// itself, so the thinking page can show what the agent considered.
	// Old rows carry an empty string.
	ThinkingText string

	// Orchestration audit (DSN_27): backward-compatible — old rows have zero value "".
	Reason     string // human-readable selection reason (e.g. "round_robin idx=2")
	SelectedBy string // selector source identifier (perception / round_robin / sequential_order / ...)

	// Decision-engine audit (DSN_44 §4.6): populated when the CONSIDER zone
	// was judged (or shadow-judged) by a pluggable decision engine. Zero
	// values mean the legacy decide paths decided.
	Engine            string  // "systemone" | "" (legacy)
	EngineProbability float64 // noul probability of "should reply"
	EngineMode        string  // "active" | "shadow" | "error"
	EngineLatencyMs   int64   // engine call round trip
}

// DecisionRecordRepo provides CRUD for the decision_records table.
type DecisionRecordRepo struct {
	db *sql.DB
}

// DecisionRecordFilters contains optional filters for decision record queries.
type DecisionRecordFilters struct {
	AgentID  string
	RoomID   string
	Decision string
	DateFrom *time.Time
	DateTo   *time.Time
}

// DecisionRecordStats contains counts grouped by decision type.
type DecisionRecordStats struct {
	Total      int
	ReplyNow   int
	Consider   int
	Silence    int
	ByDecision map[string]int
}

// NewDecisionRecordRepo creates a new DecisionRecordRepo.
func NewDecisionRecordRepo(db *sql.DB) *DecisionRecordRepo {
	return &DecisionRecordRepo{db: db}
}

// Create inserts a new decision record.
func (r *DecisionRecordRepo) Create(ctx context.Context, rec *DecisionRecord) error {
	if rec.ID == "" {
		rec.ID = NewID()
	}
	// created_at is stored at second precision (RFC3339), so truncate before
	// writing. Backfilling rec.CreatedAt is required: the record is published
	// as an agent.participation SSE event right after Create, and without it
	// the frontend would fall back to its own clock instead of the DB time.
	now := time.Now().UTC().Truncate(time.Second)
	nowStr := now.Format(time.RFC3339)

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO decision_records (id, event_id, agent_id, room_id,
			graph_score, semantic_score, topic_score, composite_score,
			decision, monologue_action, final_action, reasoning, created_at,
			reason, selected_by,
			engine, engine_probability, engine_mode, engine_latency_ms,
			thinking_text)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.EventID, rec.AgentID, rec.RoomID,
		rec.GraphScore, rec.SemanticScore, rec.TopicScore, rec.CompositeScore,
		rec.Decision, rec.MonologueAction, rec.FinalAction, rec.Reasoning, nowStr,
		rec.Reason, rec.SelectedBy,
		rec.Engine, rec.EngineProbability, rec.EngineMode, rec.EngineLatencyMs,
		rec.ThinkingText,
	)
	if err != nil {
		return fmt.Errorf("create decision record: %w", err)
	}
	rec.CreatedAt = now
	return nil
}

// GetByID returns a single decision record by ID.
func (r *DecisionRecordRepo) GetByID(ctx context.Context, id string) (*DecisionRecord, error) {
	rec, err := scanDecisionRecord(r.db.QueryRowContext(ctx, `
		SELECT id, event_id, agent_id, room_id,
			graph_score, semantic_score, topic_score, composite_score,
			decision, monologue_action, final_action, reasoning, created_at,
			COALESCE(reason,''), COALESCE(selected_by,''),
			COALESCE(engine,''), COALESCE(engine_probability,0),
			COALESCE(engine_mode,''), COALESCE(engine_latency_ms,0),
			COALESCE(thinking_text,'')
		FROM decision_records WHERE id = ?
	`, id))
	if err != nil {
		return nil, fmt.Errorf("get decision record: %w", err)
	}
	return rec, nil
}

// List returns decision records using optional filters and cursor pagination.
func (r *DecisionRecordRepo) List(ctx context.Context, filters DecisionRecordFilters, limit int, cursor string) ([]*DecisionRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	where, args := buildDecisionRecordWhere(filters)
	if cursor != "" {
		// Keyset pagination must follow the same (created_at, id) order as the
		// query. A bare "id < ?" was correct only while the list sorted by id;
		// with created_at first it would skip a row whose timestamp does not
		// line up with its ULID (an imported or backfilled record).
		where = append(where, "(created_at, id) < (SELECT created_at, id FROM decision_records WHERE id = ?)")
		args = append(args, cursor)
	}

	query := `
		SELECT id, event_id, agent_id, room_id,
			graph_score, semantic_score, topic_score, composite_score,
			decision, monologue_action, final_action, reasoning, created_at,
			COALESCE(reason,''), COALESCE(selected_by,''),
			COALESCE(engine,''), COALESCE(engine_probability,0),
			COALESCE(engine_mode,''), COALESCE(engine_latency_ms,0),
			COALESCE(thinking_text,'')
		FROM decision_records`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	// The thinking page is a reverse-chronological feed. created_at is stored
	// at second precision, so id (a ULID) breaks ties deterministically.
	query += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list decision records: %w", err)
	}
	defer rows.Close()
	return scanDecisionRecords(rows)
}

// CountByDecision returns aggregate counts grouped by decision value.
func (r *DecisionRecordRepo) CountByDecision(ctx context.Context, filters DecisionRecordFilters) (*DecisionRecordStats, error) {
	where, args := buildDecisionRecordWhere(filters)
	query := `SELECT decision, COUNT(*) FROM decision_records`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " GROUP BY decision"

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("count decision records: %w", err)
	}
	defer rows.Close()

	stats := &DecisionRecordStats{ByDecision: map[string]int{}}
	for rows.Next() {
		var decision string
		var count int
		if err := rows.Scan(&decision, &count); err != nil {
			return nil, fmt.Errorf("scan decision count: %w", err)
		}
		stats.ByDecision[decision] = count
		stats.Total += count
		switch decision {
		case "REPLY_NOW":
			stats.ReplyNow = count
		case "CONSIDER":
			stats.Consider = count
		case "SILENCE":
			stats.Silence = count
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return stats, nil
}

// ListByAgent returns decision records for a given agent, ordered by creation time desc.
func (r *DecisionRecordRepo) ListByAgent(ctx context.Context, agentID string, limit int) ([]*DecisionRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, event_id, agent_id, room_id,
			graph_score, semantic_score, topic_score, composite_score,
			decision, monologue_action, final_action, reasoning, created_at,
			COALESCE(reason,''), COALESCE(selected_by,''),
			COALESCE(engine,''), COALESCE(engine_probability,0),
			COALESCE(engine_mode,''), COALESCE(engine_latency_ms,0),
			COALESCE(thinking_text,'')
		FROM decision_records WHERE agent_id = ?
		ORDER BY created_at DESC LIMIT ?
	`, agentID, limit)
	if err != nil {
		return nil, fmt.Errorf("list decision records: %w", err)
	}
	defer rows.Close()
	return scanDecisionRecords(rows)
}

// ListByRoom returns decision records for a given room, ordered by creation time desc.
//
// The id (ULID) is added as a deterministic tiebreaker: created_at has
// second-level precision (RFC3339) while ULID encodes a millisecond timestamp,
// so records that share the same created_at still sort deterministically.
func (r *DecisionRecordRepo) ListByRoom(ctx context.Context, roomID string, limit int) ([]*DecisionRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, event_id, agent_id, room_id,
			graph_score, semantic_score, topic_score, composite_score,
			decision, monologue_action, final_action, reasoning, created_at,
			COALESCE(reason,''), COALESCE(selected_by,''),
			COALESCE(engine,''), COALESCE(engine_probability,0),
			COALESCE(engine_mode,''), COALESCE(engine_latency_ms,0),
			COALESCE(thinking_text,'')
		FROM decision_records WHERE room_id = ?
		ORDER BY created_at DESC, id DESC LIMIT ?
	`, roomID, limit)
	if err != nil {
		return nil, fmt.Errorf("list decision records by room: %w", err)
	}
	defer rows.Close()
	return scanDecisionRecords(rows)
}

// ListByEvent returns all decision records for a given event (trigger message).
func (r *DecisionRecordRepo) ListByEvent(ctx context.Context, eventID string) ([]*DecisionRecord, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, event_id, agent_id, room_id,
			graph_score, semantic_score, topic_score, composite_score,
			decision, monologue_action, final_action, reasoning, created_at,
			COALESCE(reason,''), COALESCE(selected_by,''),
			COALESCE(engine,''), COALESCE(engine_probability,0),
			COALESCE(engine_mode,''), COALESCE(engine_latency_ms,0),
			COALESCE(thinking_text,'')
		FROM decision_records WHERE event_id = ?
		ORDER BY created_at ASC
	`, eventID)
	if err != nil {
		return nil, fmt.Errorf("list decision records by event: %w", err)
	}
	defer rows.Close()
	return scanDecisionRecords(rows)
}

func scanDecisionRecords(rows *sql.Rows) ([]*DecisionRecord, error) {
	var records []*DecisionRecord
	for rows.Next() {
		rec, err := scanDecisionRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("scan decision record: %w", err)
		}
		records = append(records, rec)
	}
	return records, rows.Err()
}

type decisionRecordScanner interface {
	Scan(dest ...any) error
}

func scanDecisionRecord(scanner decisionRecordScanner) (*DecisionRecord, error) {
	rec := &DecisionRecord{}
	var createdAt string
	if err := scanner.Scan(
		&rec.ID, &rec.EventID, &rec.AgentID, &rec.RoomID,
		&rec.GraphScore, &rec.SemanticScore, &rec.TopicScore, &rec.CompositeScore,
		&rec.Decision, &rec.MonologueAction, &rec.FinalAction, &rec.Reasoning, &createdAt,
		&rec.Reason, &rec.SelectedBy,
		&rec.Engine, &rec.EngineProbability, &rec.EngineMode, &rec.EngineLatencyMs,
		&rec.ThinkingText,
	); err != nil {
		return nil, err
	}
	rec.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
	return rec, nil
}

func buildDecisionRecordWhere(filters DecisionRecordFilters) ([]string, []any) {
	where := make([]string, 0, 5)
	args := make([]any, 0, 5)
	if filters.AgentID != "" {
		where = append(where, "agent_id = ?")
		args = append(args, filters.AgentID)
	}
	if filters.RoomID != "" {
		where = append(where, "room_id = ?")
		args = append(args, filters.RoomID)
	}
	if filters.Decision != "" {
		where = append(where, "decision = ?")
		args = append(args, filters.Decision)
	}
	if filters.DateFrom != nil {
		where = append(where, "created_at >= ?")
		args = append(args, filters.DateFrom.UTC().Format(time.RFC3339))
	}
	if filters.DateTo != nil {
		where = append(where, "created_at <= ?")
		args = append(args, filters.DateTo.UTC().Format(time.RFC3339))
	}
	return where, args
}
