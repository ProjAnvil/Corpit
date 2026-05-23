package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// TopicSnapshot represents a row in the topic_snapshots table.
type TopicSnapshot struct {
	ID        string
	RoomID    string
	Summary   string
	Keywords  []string
	MsgCount  int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TopicSnapshotRepo provides CRUD for the topic_snapshots table.
type TopicSnapshotRepo struct {
	db *sql.DB
}

// NewTopicSnapshotRepo creates a new TopicSnapshotRepo.
func NewTopicSnapshotRepo(db *sql.DB) *TopicSnapshotRepo {
	return &TopicSnapshotRepo{db: db}
}

// Upsert inserts or updates a topic snapshot for a room.
func (r *TopicSnapshotRepo) Upsert(ctx context.Context, snap *TopicSnapshot) error {
	if snap.ID == "" {
		snap.ID = NewID()
	}
	keywordsJSON, err := json.Marshal(snap.Keywords)
	if err != nil {
		return fmt.Errorf("marshal keywords: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)

	_, err = r.db.ExecContext(ctx, `
		INSERT INTO topic_snapshots (id, room_id, summary, keywords, msg_count, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(room_id) DO UPDATE SET
			summary = excluded.summary,
			keywords = excluded.keywords,
			msg_count = excluded.msg_count,
			updated_at = excluded.updated_at
	`, snap.ID, snap.RoomID, snap.Summary, string(keywordsJSON), snap.MsgCount, now, now)
	if err != nil {
		return fmt.Errorf("upsert topic snapshot: %w", err)
	}
	return nil
}

// GetByRoomID returns the latest topic snapshot for a room.
func (r *TopicSnapshotRepo) GetByRoomID(ctx context.Context, roomID string) (*TopicSnapshot, error) {
	snap := &TopicSnapshot{}
	var keywordsJSON, createdAt, updatedAt string
	err := r.db.QueryRowContext(ctx, `
		SELECT id, room_id, summary, keywords, msg_count, created_at, updated_at
		FROM topic_snapshots WHERE room_id = ?
	`, roomID).Scan(&snap.ID, &snap.RoomID, &snap.Summary, &keywordsJSON, &snap.MsgCount, &createdAt, &updatedAt)
	if err != nil {
		return nil, fmt.Errorf("get topic snapshot: %w", err)
	}
	if err := json.Unmarshal([]byte(keywordsJSON), &snap.Keywords); err != nil {
		snap.Keywords = nil
	}
	snap.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
	snap.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAt)
	return snap, nil
}

// DeleteByRoomID deletes all topic snapshots for a room.
func (r *TopicSnapshotRepo) DeleteByRoomID(ctx context.Context, roomID string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM topic_snapshots WHERE room_id = ?`, roomID)
	if err != nil {
		return fmt.Errorf("delete topic snapshot: %w", err)
	}
	return nil
}
