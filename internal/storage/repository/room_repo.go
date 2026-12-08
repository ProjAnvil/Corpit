package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"
)

// RoomPhase represents the current phase of a task room.
type RoomPhase string

const (
	RoomPhasePlanning  RoomPhase = "planning"
	RoomPhaseExecution RoomPhase = "execution"
	RoomPhaseReview    RoomPhase = "review"
)

// RoomType distinguishes group chats from direct (1-on-1) conversations.
type RoomType string

const (
	RoomTypeGroup  RoomType = "group"
	RoomTypeDirect RoomType = "direct"
)

// ChatRoom represents a row in the chatrooms table.
type ChatRoom struct {
	ID         string
	CorpID     string
	Name       string
	Purpose    string
	TaskID     string
	RoomType   RoomType  // group, direct
	Phase      RoomPhase // planning, execution, review
	Status     string    // active, archived
	CreatedBy  string
	CreatedAt  time.Time
	ArchivedAt *time.Time

	// Orchestration (DSN_27): default "freeform", empty config = no overrides.
	OrchestrationMode   string // ChatOrchestrationMode string value, default "freeform"
	OrchestrationConfig string // JSON string, deserialized into engine.OrchestrationConfig

	// AdminAgentID is the agent that decides invite requests for this room.
	// Empty means the human operator is the admin and receives the ask card.
	AdminAgentID string
}

// IsDirect returns true if this is a 1-on-1 direct message room.
func (r *ChatRoom) IsDirect() bool {
	return r.RoomType == RoomTypeDirect
}

// RoomMember represents a row in the room_members table.
type RoomMember struct {
	RoomID   string
	AgentID  string
	JoinedAt time.Time
	LeftAt   *time.Time
}

// RoomRepo provides CRUD for chatrooms and room members.
type RoomRepo struct {
	db              *sql.DB
	phaseEnterTimes map[string]time.Time
	phaseMu         sync.RWMutex
}

func NewRoomRepo(db *sql.DB) *RoomRepo {
	return &RoomRepo{
		db:              db,
		phaseEnterTimes: make(map[string]time.Time),
	}
}

// CreateRoom inserts a new chatroom.
func (r *RoomRepo) CreateRoom(ctx context.Context, room *ChatRoom) error {
	if room.ID == "" {
		room.ID = NewID()
	}
	if room.Status == "" {
		room.Status = "active"
	}
	if room.Phase == "" {
		room.Phase = RoomPhasePlanning
	}
	if room.RoomType == "" {
		room.RoomType = RoomTypeGroup
	}
	if room.OrchestrationMode == "" {
		room.OrchestrationMode = "freeform"
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO chatrooms (id, corp_id, name, purpose, task_id, room_type, phase, status, created_by,
		     orchestration_mode, orchestration_config, admin_agent_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		room.ID, room.CorpID, room.Name, room.Purpose,
		nullStr(room.TaskID), string(room.RoomType), string(room.Phase), room.Status, room.CreatedBy,
		room.OrchestrationMode, room.OrchestrationConfig, room.AdminAgentID)
	if err != nil {
		return fmt.Errorf("insert chatroom: %w", err)
	}
	return nil
}

// GetRoom returns a chatroom by ID.
func (r *RoomRepo) GetRoom(ctx context.Context, id string) (*ChatRoom, error) {
	room := &ChatRoom{}
	var taskID sql.NullString
	var archivedAt sql.NullTime
	err := r.db.QueryRowContext(ctx,
		`SELECT id, corp_id, name, COALESCE(purpose,''), task_id, room_type, phase, status, created_by, created_at, archived_at,
		     COALESCE(orchestration_mode,'freeform'), COALESCE(orchestration_config,''),
		     COALESCE(admin_agent_id,'')
		 FROM chatrooms WHERE id = ?`, id).
		Scan(&room.ID, &room.CorpID, &room.Name, &room.Purpose,
			&taskID, &room.RoomType, &room.Phase, &room.Status, &room.CreatedBy, &room.CreatedAt, &archivedAt,
			&room.OrchestrationMode, &room.OrchestrationConfig, &room.AdminAgentID)
	if err != nil {
		return nil, fmt.Errorf("get chatroom: %w", err)
	}
	room.TaskID = taskID.String
	if archivedAt.Valid {
		room.ArchivedAt = &archivedAt.Time
	}
	return room, nil
}

// ListActiveRooms returns all active chatrooms for a corp.
func (r *RoomRepo) ListActiveRooms(ctx context.Context, corpID string) ([]*ChatRoom, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, corp_id, name, COALESCE(purpose,''), task_id, room_type, phase, status, created_by, created_at, archived_at,
		     COALESCE(orchestration_mode,'freeform'), COALESCE(orchestration_config,''),
		     COALESCE(admin_agent_id,'')
		 FROM chatrooms WHERE corp_id = ? AND status = 'active' ORDER BY created_at DESC`, corpID)
	if err != nil {
		return nil, fmt.Errorf("list active rooms: %w", err)
	}
	defer rows.Close()
	return scanRooms(rows)
}

// ListAllRooms returns all chatrooms for a corp.
func (r *RoomRepo) ListAllRooms(ctx context.Context, corpID string) ([]*ChatRoom, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, corp_id, name, COALESCE(purpose,''), task_id, room_type, phase, status, created_by, created_at, archived_at,
		     COALESCE(orchestration_mode,'freeform'), COALESCE(orchestration_config,''),
		     COALESCE(admin_agent_id,'')
		 FROM chatrooms WHERE corp_id = ? ORDER BY created_at DESC`, corpID)
	if err != nil {
		return nil, fmt.Errorf("list all rooms: %w", err)
	}
	defer rows.Close()
	return scanRooms(rows)
}

// ArchiveRoom sets a room status to archived.
func (r *RoomRepo) ArchiveRoom(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE chatrooms SET status='archived', archived_at=CURRENT_TIMESTAMP WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("archive chatroom: %w", err)
	}
	return nil
}

// AddMember adds an agent to a room.
func (r *RoomRepo) AddMember(ctx context.Context, roomID, agentID string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO room_members (room_id, agent_id) VALUES (?, ?)`, roomID, agentID)
	if err != nil {
		return fmt.Errorf("add room member: %w", err)
	}
	return nil
}

// RemoveMember marks a member as left.
func (r *RoomRepo) RemoveMember(ctx context.Context, roomID, agentID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE room_members SET left_at=CURRENT_TIMESTAMP WHERE room_id=? AND agent_id=? AND left_at IS NULL`,
		roomID, agentID)
	if err != nil {
		return fmt.Errorf("remove room member: %w", err)
	}
	return nil
}

// ListMembers returns active members of a room.
func (r *RoomRepo) ListMembers(ctx context.Context, roomID string) ([]*RoomMember, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT room_id, agent_id, joined_at, left_at
		 FROM room_members WHERE room_id = ? AND left_at IS NULL ORDER BY joined_at`, roomID)
	if err != nil {
		return nil, fmt.Errorf("list room members: %w", err)
	}
	defer rows.Close()

	var members []*RoomMember
	for rows.Next() {
		m := &RoomMember{}
		var leftAt sql.NullTime
		if err := rows.Scan(&m.RoomID, &m.AgentID, &m.JoinedAt, &leftAt); err != nil {
			return nil, fmt.Errorf("scan room member: %w", err)
		}
		if leftAt.Valid {
			m.LeftAt = &leftAt.Time
		}
		members = append(members, m)
	}
	return members, rows.Err()
}

// IsMember checks if an agent is currently a member of a room.
func (r *RoomRepo) IsMember(ctx context.Context, roomID, agentID string) (bool, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM room_members WHERE room_id=? AND agent_id=? AND left_at IS NULL`,
		roomID, agentID).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("check membership: %w", err)
	}
	return count > 0, nil
}

// ListRoomsByAgent returns active rooms that an agent belongs to.
func (r *RoomRepo) ListRoomsByAgent(ctx context.Context, agentID string) ([]*ChatRoom, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT c.id, c.corp_id, c.name, COALESCE(c.purpose,''), c.task_id, c.room_type, c.phase, c.status, c.created_by, c.created_at, c.archived_at,
		     COALESCE(c.orchestration_mode,'freeform'), COALESCE(c.orchestration_config,''),
		     COALESCE(c.admin_agent_id,'')
		 FROM chatrooms c
		 JOIN room_members m ON c.id = m.room_id
		 WHERE m.agent_id = ? AND m.left_at IS NULL AND c.status = 'active'
		 ORDER BY c.created_at DESC`, agentID)
	if err != nil {
		return nil, fmt.Errorf("list rooms by agent: %w", err)
	}
	defer rows.Close()
	return scanRooms(rows)
}

// FindByName returns a chatroom by name within a corp.
func (r *RoomRepo) FindByName(ctx context.Context, corpID, name string) (*ChatRoom, error) {
	room := &ChatRoom{}
	var taskID sql.NullString
	var archivedAt sql.NullTime
	err := r.db.QueryRowContext(ctx,
		`SELECT id, corp_id, name, COALESCE(purpose,''), task_id, room_type, phase, status, created_by, created_at, archived_at,
		     COALESCE(orchestration_mode,'freeform'), COALESCE(orchestration_config,''),
		     COALESCE(admin_agent_id,'')
		 FROM chatrooms WHERE corp_id = ? AND name = ? AND status = 'active'`, corpID, name).
		Scan(&room.ID, &room.CorpID, &room.Name, &room.Purpose,
			&taskID, &room.RoomType, &room.Phase, &room.Status, &room.CreatedBy, &room.CreatedAt, &archivedAt,
			&room.OrchestrationMode, &room.OrchestrationConfig, &room.AdminAgentID)
	if err != nil {
		return nil, fmt.Errorf("find room by name: %w", err)
	}
	room.TaskID = taskID.String
	if archivedAt.Valid {
		room.ArchivedAt = &archivedAt.Time
	}
	return room, nil
}

func scanRooms(rows *sql.Rows) ([]*ChatRoom, error) {
	var rooms []*ChatRoom
	for rows.Next() {
		room := &ChatRoom{}
		var taskID sql.NullString
		var archivedAt sql.NullTime
		if err := rows.Scan(&room.ID, &room.CorpID, &room.Name, &room.Purpose,
			&taskID, &room.RoomType, &room.Phase, &room.Status, &room.CreatedBy, &room.CreatedAt, &archivedAt,
			&room.OrchestrationMode, &room.OrchestrationConfig, &room.AdminAgentID); err != nil {
			return nil, fmt.Errorf("scan chatroom: %w", err)
		}
		room.TaskID = taskID.String
		if archivedAt.Valid {
			room.ArchivedAt = &archivedAt.Time
		}
		rooms = append(rooms, room)
	}
	return rooms, rows.Err()
}

// UpdatePhase updates the phase of a chatroom.
func (r *RoomRepo) UpdatePhase(ctx context.Context, roomID string, phase RoomPhase) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE chatrooms SET phase = ? WHERE id = ?`, string(phase), roomID)
	if err != nil {
		return fmt.Errorf("update room phase: %w", err)
	}
	r.RecordPhaseEntry(roomID, time.Now())
	return nil
}

// GetPhaseEnteredAt returns when the room last entered its current phase.
// This is tracked in-memory; returns CreatedAt if no phase change recorded.
func (r *RoomRepo) GetPhaseEnteredAt(ctx context.Context, roomID string) (time.Time, error) {
	r.phaseMu.RLock()
	if t, ok := r.phaseEnterTimes[roomID]; ok {
		r.phaseMu.RUnlock()
		return t, nil
	}
	r.phaseMu.RUnlock()

	room, err := r.GetRoom(ctx, roomID)
	if err != nil {
		return time.Time{}, fmt.Errorf("get phase entered at: %w", err)
	}
	return room.CreatedAt, nil
}

// RecordPhaseEntry records when a room enters a new phase.
func (r *RoomRepo) RecordPhaseEntry(roomID string, t time.Time) {
	r.phaseMu.Lock()
	r.phaseEnterTimes[roomID] = t
	r.phaseMu.Unlock()
}

// UpdateRoomType updates the room_type of a chatroom.
func (r *RoomRepo) UpdateRoomType(ctx context.Context, roomID string, roomType RoomType) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE chatrooms SET room_type = ? WHERE id = ?`, string(roomType), roomID)
	if err != nil {
		return fmt.Errorf("update room type: %w", err)
	}
	return nil
}

// UpdateOrchestration updates the orchestration_mode and orchestration_config of a chatroom.
// Used by CreateRoom handler (DSN_27) to persist the mode chosen at creation time.
func (r *RoomRepo) UpdateOrchestration(ctx context.Context, roomID, mode, config string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE chatrooms SET orchestration_mode = ?, orchestration_config = ? WHERE id = ?`,
		mode, config, roomID)
	if err != nil {
		return fmt.Errorf("update room orchestration: %w", err)
	}
	return nil
}

// MarkRead upserts the user's last-read timestamp for a room.
func (r *RoomRepo) MarkRead(ctx context.Context, roomID, userID string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO user_read_status (room_id, user_id, last_read_at)
		 VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(room_id, user_id) DO UPDATE SET last_read_at = CURRENT_TIMESTAMP`,
		roomID, userID)
	if err != nil {
		return fmt.Errorf("mark read: %w", err)
	}
	return nil
}

// UnreadCount returns the number of unread messages for a user in a room.
func (r *RoomRepo) UnreadCount(ctx context.Context, roomID, userID string) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages m
		 WHERE m.room_id = ?
		   AND m.created_at > COALESCE(
		       (SELECT last_read_at FROM user_read_status WHERE room_id = ? AND user_id = ?),
		       '1970-01-01')`,
		roomID, roomID, userID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("unread count: %w", err)
	}
	return count, nil
}

// UnreadCounts returns a map of room_id -> unread count for a user across all given rooms.
func (r *RoomRepo) UnreadCounts(ctx context.Context, roomIDs []string, userID string) (map[string]int, error) {
	result := make(map[string]int, len(roomIDs))
	if len(roomIDs) == 0 {
		return result, nil
	}
	// Build placeholders
	placeholders := make([]string, len(roomIDs))
	args := make([]any, 0, len(roomIDs)*2+1)
	for i, id := range roomIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	args = append(args, userID)

	query := fmt.Sprintf(`
		SELECT m.room_id, COUNT(*) FROM messages m
		LEFT JOIN user_read_status urs ON urs.room_id = m.room_id AND urs.user_id = ?
		WHERE m.room_id IN (%s)
		  AND m.created_at > COALESCE(urs.last_read_at, '1970-01-01')
		GROUP BY m.room_id`, strings.Join(placeholders, ","))
	// user_id must be the first arg for the LEFT JOIN
	reordered := append([]any{args[len(args)-1]}, args[:len(args)-1]...)
	rows, err := r.db.QueryContext(ctx, query, reordered...)
	if err != nil {
		return nil, fmt.Errorf("unread counts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var roomID string
		var count int
		if err := rows.Scan(&roomID, &count); err != nil {
			return nil, fmt.Errorf("scan unread count: %w", err)
		}
		result[roomID] = count
	}
	return result, rows.Err()
}

// SetAdminAgent sets or clears the room admin. An empty agentID restores the
// human operator as the admin.
func (r *RoomRepo) SetAdminAgent(ctx context.Context, roomID, agentID string) error {
	if _, err := r.db.ExecContext(ctx,
		`UPDATE chatrooms SET admin_agent_id = ? WHERE id = ?`, agentID, roomID); err != nil {
		return fmt.Errorf("set room admin: %w", err)
	}
	return nil
}
