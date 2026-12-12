package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// RoomContextState is the per-room boundary that /clear and /compact set.
//
// BoundaryMessageID is the newest message already accounted for. Context
// assembly reads only messages strictly after it. Summary is the folded
// history produced by /compact; it is injected as a synthetic system message
// so every agent shares the same compressed context.
type RoomContextState struct {
	RoomID            string
	BoundaryMessageID string
	Summary           string
	UpdatedAt         time.Time
}

// RoomContextRepo persists room context boundaries.
type RoomContextRepo struct {
	db *sql.DB
}

// NewRoomContextRepo creates a RoomContextRepo.
func NewRoomContextRepo(db *sql.DB) *RoomContextRepo {
	return &RoomContextRepo{db: db}
}

// Get returns the state for a room. A missing row is not an error: it returns
// (nil, nil) so callers can fall back to unbounded history.
func (r *RoomContextRepo) Get(ctx context.Context, roomID string) (*RoomContextState, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	var st RoomContextState
	var updatedAt string
	err := r.db.QueryRowContext(ctx,
		`SELECT room_id, boundary_message_id, summary, updated_at
		 FROM room_context_state WHERE room_id = ?`, roomID,
	).Scan(&st.RoomID, &st.BoundaryMessageID, &st.Summary, &updatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get room context state: %w", err)
	}
	// updated_at is written as RFC3339Nano text. A legacy/unparseable value
	// must not make context assembly fail, so fall back to the zero time.
	st.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return &st, nil
}

// Upsert writes the boundary for a room.
func (r *RoomContextRepo) Upsert(ctx context.Context, st *RoomContextState) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("room context repo not initialized")
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO room_context_state (room_id, boundary_message_id, summary, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(room_id) DO UPDATE SET
		     boundary_message_id = excluded.boundary_message_id,
		     summary = excluded.summary,
		     updated_at = excluded.updated_at`,
		st.RoomID, st.BoundaryMessageID, st.Summary, st.UpdatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("upsert room context state: %w", err)
	}
	return nil
}
