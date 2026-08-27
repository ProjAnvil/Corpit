package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// MessageType defines the type of a chat message.
type MessageType string

const (
	MessageTypeText     MessageType = "text"
	MessageTypeTask     MessageType = "task"
	MessageTypeDecision MessageType = "decision"
	MessageTypeArtifact MessageType = "artifact"
	MessageTypeSystem   MessageType = "system"
	MessageTypeThinking MessageType = "thinking"
)

// Message represents a row in the messages table.
type Message struct {
	ID        string
	RoomID    string
	SenderID  string
	Type      MessageType
	Content   string
	Metadata  string
	ReplyTo   string
	CreatedAt time.Time
}

// MessageRepo provides CRUD for messages.
type MessageRepo struct {
	db *sql.DB
}

func NewMessageRepo(db *sql.DB) *MessageRepo {
	return &MessageRepo{db: db}
}

// Create inserts a new message.
func (r *MessageRepo) Create(ctx context.Context, m *Message) error {
	if m.ID == "" {
		m.ID = NewID()
	}
	if m.Type == "" {
		m.Type = MessageTypeText
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO messages (id, room_id, sender_id, type, content, metadata, reply_to)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.RoomID, m.SenderID, string(m.Type), m.Content,
		nullStr(m.Metadata), nullStr(m.ReplyTo))
	if err != nil {
		return fmt.Errorf("insert message: %w", err)
	}
	return nil
}

// GetByID returns a message by ID.
func (r *MessageRepo) GetByID(ctx context.Context, id string) (*Message, error) {
	m := &Message{}
	var metadata, replyTo sql.NullString
	var msgType string
	err := r.db.QueryRowContext(ctx,
		`SELECT id, room_id, sender_id, type, content, metadata, reply_to, created_at
		 FROM messages WHERE id = ?`, id).
		Scan(&m.ID, &m.RoomID, &m.SenderID, &msgType, &m.Content, &metadata, &replyTo, &m.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("get message: %w", err)
	}
	m.Type = MessageType(msgType)
	m.Metadata = metadata.String
	m.ReplyTo = replyTo.String
	return m, nil
}

// ListByRoom returns messages in a room, ordered by creation time (oldest first), with limit.
func (r *MessageRepo) ListByRoom(ctx context.Context, roomID string, limit int) ([]*Message, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, room_id, sender_id, type, content, metadata, reply_to, created_at
		 FROM messages WHERE room_id = ?
		 ORDER BY created_at DESC LIMIT ?`, roomID, limit)
	if err != nil {
		return nil, fmt.Errorf("list messages by room: %w", err)
	}
	defer rows.Close()

	msgs, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	// Reverse to get chronological order
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, nil
}

// ListByRoomAfter returns messages after a given message ID (for polling).
func (r *MessageRepo) ListByRoomAfter(ctx context.Context, roomID, afterID string) ([]*Message, error) {
	var afterRowID int64
	err := r.db.QueryRowContext(ctx,
		`SELECT rowid FROM messages WHERE id = ?`, afterID).Scan(&afterRowID)
	if err != nil {
		return nil, fmt.Errorf("get after message rowid: %w", err)
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT id, room_id, sender_id, type, content, metadata, reply_to, created_at
		 FROM messages WHERE room_id = ? AND rowid > ?
		 ORDER BY rowid ASC`, roomID, afterRowID)
	if err != nil {
		return nil, fmt.Errorf("list messages after: %w", err)
	}
	defer rows.Close()
	return scanMessages(rows)
}

// ListBySender returns messages by a specific sender in a room.
func (r *MessageRepo) ListBySender(ctx context.Context, roomID, senderID string, limit int) ([]*Message, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, room_id, sender_id, type, content, metadata, reply_to, created_at
		 FROM messages WHERE room_id = ? AND sender_id = ?
		 ORDER BY created_at DESC LIMIT ?`, roomID, senderID, limit)
	if err != nil {
		return nil, fmt.Errorf("list messages by sender: %w", err)
	}
	defer rows.Close()

	msgs, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	// Reverse to chronological
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, nil
}

// CountByRoom returns the total message count in a room.
func (r *MessageRepo) CountByRoom(ctx context.Context, roomID string) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages WHERE room_id = ?`, roomID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count messages: %w", err)
	}
	return count, nil
}

func scanMessages(rows *sql.Rows) ([]*Message, error) {
	var messages []*Message
	for rows.Next() {
		m := &Message{}
		var metadata, replyTo sql.NullString
		var msgType string
		if err := rows.Scan(&m.ID, &m.RoomID, &m.SenderID, &msgType, &m.Content, &metadata, &replyTo, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		m.Type = MessageType(msgType)
		m.Metadata = metadata.String
		m.ReplyTo = replyTo.String
		messages = append(messages, m)
	}
	return messages, rows.Err()
}

// SearchByKeyword searches messages by keyword using FTS5 within a specific room.
func (r *MessageRepo) SearchByKeyword(ctx context.Context, roomID, keyword string, limit int) ([]*Message, error) {
	if limit <= 0 {
		limit = 50
	}
	match := ftsMatchExpr(keyword)
	if match == "" {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT m.id, m.room_id, m.sender_id, m.type, m.content, m.metadata, m.reply_to, m.created_at
		 FROM messages m
		 JOIN messages_fts fts ON fts.rowid = m.rowid
		 WHERE m.room_id = ? AND messages_fts MATCH ?
		 ORDER BY m.created_at DESC LIMIT ?`, roomID, match, limit)
	if err != nil {
		return nil, fmt.Errorf("search messages: %w", err)
	}
	defer rows.Close()
	return scanMessages(rows)
}

// SearchAllByKeyword searches messages by keyword across all rooms.
func (r *MessageRepo) SearchAllByKeyword(ctx context.Context, keyword string, limit int) ([]*Message, error) {
	if limit <= 0 {
		limit = 50
	}
	match := ftsMatchExpr(keyword)
	if match == "" {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT m.id, m.room_id, m.sender_id, m.type, m.content, m.metadata, m.reply_to, m.created_at
		 FROM messages m
		 JOIN messages_fts fts ON fts.rowid = m.rowid
		 WHERE messages_fts MATCH ?
		 ORDER BY m.created_at DESC LIMIT ?`, match, limit)
	if err != nil {
		return nil, fmt.Errorf("search all messages: %w", err)
	}
	defer rows.Close()
	return scanMessages(rows)
}
