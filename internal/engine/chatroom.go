package engine

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ChatRoomManager handles room lifecycle, membership, and message routing.
type ChatRoomManager struct {
	roomRepo    *repository.RoomRepo
	messageRepo *repository.MessageRepo
	agentRepo   *repository.AgentRepo
	contextRepo *repository.RoomContextRepo
	eventBus    *EventBus
	corpID      string
	mu          sync.RWMutex
	logger      *slog.Logger
}

// WithRoomContextRepo wires the /clear and /compact boundary store. It is a
// setter rather than a constructor argument so existing callers (production
// boot plus the test fixtures) keep their NewChatRoomManager signature.
func (m *ChatRoomManager) WithRoomContextRepo(repo *repository.RoomContextRepo) *ChatRoomManager {
	m.contextRepo = repo
	return m
}

// NewChatRoomManager creates a new chat room manager.
func NewChatRoomManager(
	roomRepo *repository.RoomRepo,
	messageRepo *repository.MessageRepo,
	agentRepo *repository.AgentRepo,
	eventBus *EventBus,
	corpID string,
) *ChatRoomManager {
	return &ChatRoomManager{
		roomRepo:    roomRepo,
		messageRepo: messageRepo,
		agentRepo:   agentRepo,
		eventBus:    eventBus,
		corpID:      corpID,
		logger:      slog.With("component", "chatroom_manager"),
	}
}

// CreateRoom creates a new chatroom and publishes an event.
func (m *ChatRoomManager) CreateRoom(ctx context.Context, name, purpose, createdBy string) (*repository.ChatRoom, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	room := &repository.ChatRoom{
		CorpID:    m.corpID,
		Name:      name,
		Purpose:   purpose,
		CreatedBy: createdBy,
		Status:    "active",
	}
	if err := m.roomRepo.CreateRoom(ctx, room); err != nil {
		return nil, fmt.Errorf("create room: %w", err)
	}

	m.logger.Info("room created", "id", room.ID, "name", name, "by", createdBy)
	m.eventBus.Publish(Event{
		Type:   EventRoomCreated,
		RoomID: room.ID,
		Data:   room,
	})
	return room, nil
}

// GetRoom returns a room by ID.
func (m *ChatRoomManager) GetRoom(ctx context.Context, roomID string) (*repository.ChatRoom, error) {
	return m.roomRepo.GetRoom(ctx, roomID)
}

// ListActiveRooms returns all active rooms.
func (m *ChatRoomManager) ListActiveRooms(ctx context.Context) ([]*repository.ChatRoom, error) {
	return m.roomRepo.ListActiveRooms(ctx, m.corpID)
}

// ArchiveRoom archives a room and publishes an event.
func (m *ChatRoomManager) ArchiveRoom(ctx context.Context, roomID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.roomRepo.ArchiveRoom(ctx, roomID); err != nil {
		return fmt.Errorf("archive room: %w", err)
	}

	m.logger.Info("room archived", "id", roomID)
	m.eventBus.Publish(Event{
		Type:   EventRoomArchived,
		RoomID: roomID,
	})
	return nil
}

// JoinRoom adds an agent to a room and broadcasts a system message.
func (m *ChatRoomManager) JoinRoom(ctx context.Context, roomID, agentID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Check if already a member
	isMember, err := m.roomRepo.IsMember(ctx, roomID, agentID)
	if err != nil {
		return fmt.Errorf("check membership: %w", err)
	}
	if isMember {
		return nil // already a member
	}

	if err := m.roomRepo.AddMember(ctx, roomID, agentID); err != nil {
		return fmt.Errorf("join room: %w", err)
	}

	// Get agent name for system message
	agentName := agentID
	ag, err := m.agentRepo.GetByID(ctx, agentID)
	if err == nil {
		agentName = ag.Name
	}

	// Post system message
	m.postSystemMessage(ctx, roomID, fmt.Sprintf("%s joined the room", agentName))

	m.logger.Info("agent joined room", "room", roomID, "agent", agentID)
	m.eventBus.Publish(Event{
		Type:    EventAgentJoinedRoom,
		RoomID:  roomID,
		AgentID: agentID,
	})
	return nil
}

// LeaveRoom removes an agent from a room and broadcasts a system message.
func (m *ChatRoomManager) LeaveRoom(ctx context.Context, roomID, agentID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.roomRepo.RemoveMember(ctx, roomID, agentID); err != nil {
		return fmt.Errorf("leave room: %w", err)
	}

	// Get agent name for system message
	agentName := agentID
	ag, err := m.agentRepo.GetByID(ctx, agentID)
	if err == nil {
		agentName = ag.Name
	}

	m.postSystemMessage(ctx, roomID, fmt.Sprintf("%s left the room", agentName))

	m.logger.Info("agent left room", "room", roomID, "agent", agentID)
	m.eventBus.Publish(Event{
		Type:    EventAgentLeftRoom,
		RoomID:  roomID,
		AgentID: agentID,
	})
	return nil
}

// KickMember forcibly removes an agent from a room.
func (m *ChatRoomManager) KickMember(ctx context.Context, roomID, agentID, kickedBy string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.roomRepo.RemoveMember(ctx, roomID, agentID); err != nil {
		return fmt.Errorf("kick member: %w", err)
	}

	agentName := agentID
	ag, err := m.agentRepo.GetByID(ctx, agentID)
	if err == nil {
		agentName = ag.Name
	}

	m.postSystemMessage(ctx, roomID, fmt.Sprintf("%s was removed from the room by %s", agentName, kickedBy))

	m.logger.Info("agent kicked from room", "room", roomID, "agent", agentID, "by", kickedBy)
	m.eventBus.Publish(Event{
		Type:    EventAgentLeftRoom,
		RoomID:  roomID,
		AgentID: agentID,
	})
	return nil
}

// InviteToRoom adds an agent to a room and sends a system message about the invitation.
func (m *ChatRoomManager) InviteToRoom(ctx context.Context, roomID, agentID, invitedBy string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Validate that the target agent exists before proceeding. A hallucinated
	// or stale agent_id would otherwise reach AddMember and surface as an
	// opaque FOREIGN KEY constraint failure. This check covers both the MCP
	// server path (tools_chat.go) and the legacy engine tool path (tools.go).
	if _, err := m.agentRepo.GetByID(ctx, agentID); err != nil {
		return fmt.Errorf("agent_id %q not found", agentID)
	}

	isMember, err := m.roomRepo.IsMember(ctx, roomID, agentID)
	if err != nil {
		return fmt.Errorf("check membership: %w", err)
	}
	if isMember {
		return nil
	}

	if err := m.roomRepo.AddMember(ctx, roomID, agentID); err != nil {
		return fmt.Errorf("invite to room: %w", err)
	}

	agentName := agentID
	ag, err := m.agentRepo.GetByID(ctx, agentID)
	if err == nil {
		agentName = ag.Name
	}

	inviterName := invitedBy
	if inviter, err := m.agentRepo.GetByID(ctx, invitedBy); err == nil {
		inviterName = inviter.Name
	}

	m.postSystemMessage(ctx, roomID, fmt.Sprintf("%s was invited by %s", agentName, inviterName))

	m.logger.Info("agent invited to room", "room", roomID, "agent", agentID, "by", invitedBy)
	m.eventBus.Publish(Event{
		Type:    EventAgentJoinedRoom,
		RoomID:  roomID,
		AgentID: agentID,
	})
	return nil
}

// SendMessage posts a message to a room and broadcasts it via the event bus.
// Messages that are pure [PASS] tokens are suppressed — they should only be
// handled as transient agent status events, never persisted as chat messages.
// validateMessageSender rejects a fired agent that still holds a runtime.
// Membership is enforced at the dispatch boundary (FilterRoomMembers) and at
// the HTTP boundary (SendMessage handler): schedulers build conversation
// history with synthetic sender IDs, so a strict check here would break every
// context-assembler path without adding protection.
func (m *ChatRoomManager) validateMessageSender(ctx context.Context, senderID string) error {
	if IsHumanSender(senderID) || senderID == "system" {
		return nil
	}
	ag, err := m.agentRepo.GetByID(ctx, senderID)
	if err != nil || ag == nil {
		return nil // not a registered agent: external/system-style identifier
	}
	if ag.Status == string(agent.StatusOffline) {
		return fmt.Errorf("sender %q is offline", senderID)
	}
	return nil
}

func (m *ChatRoomManager) SendMessage(ctx context.Context, roomID, senderID, content string, msgType repository.MessageType) (*repository.Message, error) {
	// Safety net: prevent [PASS] messages from being persisted.
	if msgType == repository.MessageTypeText && IsPassResponse(content) {
		return nil, fmt.Errorf("PASS messages should not be saved as chat messages")
	}
	if err := m.validateMessageSender(ctx, senderID); err != nil {
		return nil, fmt.Errorf("send message: %w", err)
	}

	msg := &repository.Message{
		RoomID:   roomID,
		SenderID: senderID,
		Type:     msgType,
		Content:  content,
	}
	if err := m.messageRepo.Create(ctx, msg); err != nil {
		return nil, fmt.Errorf("send message: %w", err)
	}

	m.eventBus.Publish(Event{
		Type:   EventRoomMessage,
		RoomID: roomID,
		Data:   msg,
	})
	return msg, nil
}

// GetMessages returns recent messages from a room.
// GetMessages returns the history visible to agent context assembly.
//
// /clear and /compact persist a boundary message ID in room_context_state.
// When a boundary exists, only messages strictly after it are returned, so
// every scheduler and the ContextAssembler share the same trimmed window.
// A stored summary is prepended as a synthetic system message. Neither
// command deletes persisted messages; use GetMessagesUnbounded for the raw
// chat history (REST pagination, memory hooks, retry trigger lookup).
func (m *ChatRoomManager) GetMessages(ctx context.Context, roomID string, limit int) ([]*repository.Message, error) {
	if m.contextRepo == nil {
		return m.messageRepo.ListByRoom(ctx, roomID, limit)
	}
	st, err := m.contextRepo.Get(ctx, roomID)
	if err != nil {
		m.logger.Warn("room context state read failed; using unbounded history",
			"room_id", roomID, "error", err)
		return m.messageRepo.ListByRoom(ctx, roomID, limit)
	}
	if st == nil || st.BoundaryMessageID == "" {
		return m.messageRepo.ListByRoom(ctx, roomID, limit)
	}
	msgs, err := m.messageRepo.ListByRoomSince(ctx, roomID, st.BoundaryMessageID, limit)
	if err != nil {
		m.logger.Warn("room context boundary unreadable; using unbounded history",
			"room_id", roomID, "error", err)
		return m.messageRepo.ListByRoom(ctx, roomID, limit)
	}
	if st.Summary != "" {
		prefix := &repository.Message{
			ID:        "context-summary:" + roomID,
			RoomID:    roomID,
			SenderID:  "system",
			Type:      repository.MessageTypeSystem,
			Content:   "[Conversation context summary]\n" + st.Summary,
			CreatedAt: st.UpdatedAt,
		}
		msgs = append([]*repository.Message{prefix}, msgs...)
	}
	return msgs, nil
}

// GetMessagesUnbounded returns the raw persisted history, ignoring any
// context boundary. The REST message list and memory hooks use this path so
// /clear never hides chat history from the human.
func (m *ChatRoomManager) GetMessagesUnbounded(ctx context.Context, roomID string, limit int) ([]*repository.Message, error) {
	return m.messageRepo.ListByRoom(ctx, roomID, limit)
}

// GetMessagesBefore returns up to limit messages strictly earlier than the
// given message, in ascending (chronological) order. Used by the API layer's
// "load older" pagination path; see MessageRepo.ListByRoomBefore.
func (m *ChatRoomManager) GetMessagesBefore(ctx context.Context, roomID, beforeMessageID string, limit int) ([]*repository.Message, error) {
	return m.messageRepo.ListByRoomBefore(ctx, roomID, beforeMessageID, limit)
}

// AgentDisplayName resolves an agent's display name, falling back to the raw
// ID when the record cannot be read. Used by scheduler-injected approval
// callbacks that only hold an agent ID.
func (m *ChatRoomManager) AgentDisplayName(ctx context.Context, agentID string) string {
	if ag, err := m.agentRepo.GetByID(ctx, agentID); err == nil {
		return ag.Name
	}
	return agentID
}

// LastMessages returns the most recent message for each of the given rooms in
// a single query (anti-N+1 for room listings; see MessageRepo.ListLastMessages).
// Rooms without messages are absent from the map.
func (m *ChatRoomManager) LastMessages(ctx context.Context, roomIDs []string) (map[string]*repository.Message, error) {
	return m.messageRepo.ListLastMessages(ctx, roomIDs)
}

// GetMessageCount returns the total message count in a room.
func (m *ChatRoomManager) GetMessageCount(ctx context.Context, roomID string) (int, error) {
	return m.messageRepo.CountByRoom(ctx, roomID)
}

// AdminAgentFor returns the room admin's agent ID. An empty result means the
// human operator is the admin and must receive the ask card.
func (m *ChatRoomManager) AdminAgentFor(ctx context.Context, roomID string) (string, error) {
	room, err := m.GetRoom(ctx, roomID)
	if err != nil {
		return "", err
	}
	return room.AdminAgentID, nil
}

// SetAdminAgent assigns or clears the room admin.
func (m *ChatRoomManager) SetAdminAgent(ctx context.Context, roomID, agentID string) error {
	if agentID != "" {
		if _, err := m.agentRepo.GetByID(ctx, agentID); err != nil {
			return fmt.Errorf("admin agent not found: %w", err)
		}
	}
	return m.roomRepo.SetAdminAgent(ctx, roomID, agentID)
}

// ListMembers returns all active members of a room.
func (m *ChatRoomManager) ListMembers(ctx context.Context, roomID string) ([]*repository.RoomMember, error) {
	return m.roomRepo.ListMembers(ctx, roomID)
}

// IsMember reports whether the agent is an active member of the room.
func (m *ChatRoomManager) IsMember(ctx context.Context, roomID, agentID string) (bool, error) {
	return m.roomRepo.IsMember(ctx, roomID, agentID)
}

// ListRoomsByAgent returns rooms that an agent is a member of.
func (m *ChatRoomManager) ListRoomsByAgent(ctx context.Context, agentID string) ([]*repository.ChatRoom, error) {
	return m.roomRepo.ListRoomsByAgent(ctx, agentID)
}

func (m *ChatRoomManager) postSystemMessage(ctx context.Context, roomID, content string) {
	msg := &repository.Message{
		RoomID:   roomID,
		SenderID: "system",
		Type:     repository.MessageTypeSystem,
		Content:  content,
	}
	if err := m.messageRepo.Create(ctx, msg); err != nil {
		m.logger.Error("failed to post system message", "error", err)
		return
	}
	// Publish so the frontend receives system messages in real-time via SSE.
	m.eventBus.Publish(Event{
		Type:   EventRoomMessage,
		RoomID: roomID,
		Data:   msg,
	})
}

// FindOrCreateDM finds an existing DM room for the given agent or creates a new one.
// DM rooms use the naming convention "dm:{agentName}".
func (m *ChatRoomManager) FindOrCreateDM(ctx context.Context, agentID, agentName string) (*repository.ChatRoom, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	dmName := "dm:" + agentName
	room, err := m.roomRepo.FindByName(ctx, m.corpID, dmName)
	if err == nil {
		return room, nil
	}

	// Create a new DM room
	room = &repository.ChatRoom{
		CorpID:    m.corpID,
		Name:      dmName,
		Purpose:   fmt.Sprintf("Direct message with %s", agentName),
		RoomType:  repository.RoomTypeDirect,
		CreatedBy: "human",
		Status:    "active",
	}
	if err := m.roomRepo.CreateRoom(ctx, room); err != nil {
		return nil, fmt.Errorf("create DM room: %w", err)
	}

	// Add the agent as a member
	if err := m.roomRepo.AddMember(ctx, room.ID, agentID); err != nil {
		return nil, fmt.Errorf("add DM member: %w", err)
	}

	m.logger.Info("DM room created", "id", room.ID, "agent", agentName)
	return room, nil
}

// SetRoomType updates the room_type of a room.
func (m *ChatRoomManager) SetRoomType(ctx context.Context, roomID string, rt repository.RoomType) error {
	return m.roomRepo.UpdateRoomType(ctx, roomID, rt)
}

// IsDirectRoom returns true if the given room is a 1-on-1 direct message room.
func (m *ChatRoomManager) IsDirectRoom(ctx context.Context, roomID string) bool {
	room, err := m.roomRepo.GetRoom(ctx, roomID)
	if err != nil {
		return false
	}
	return room.IsDirect()
}

// MarkRead marks a room as read for a user.
func (m *ChatRoomManager) MarkRead(ctx context.Context, roomID, userID string) error {
	return m.roomRepo.MarkRead(ctx, roomID, userID)
}

// UnreadCounts returns unread counts for the given rooms for a user.
func (m *ChatRoomManager) UnreadCounts(ctx context.Context, roomIDs []string, userID string) (map[string]int, error) {
	return m.roomRepo.UnreadCounts(ctx, roomIDs, userID)
}

// SearchMessages searches messages by keyword within a room.
func (m *ChatRoomManager) SearchMessages(ctx context.Context, roomID, keyword string, limit int) ([]*repository.Message, error) {
	return m.messageRepo.SearchByKeyword(ctx, roomID, keyword, limit)
}

// SearchAllMessages searches messages by keyword across all rooms.
func (m *ChatRoomManager) SearchAllMessages(ctx context.Context, keyword string, limit int) ([]*repository.Message, error) {
	return m.messageRepo.SearchAllByKeyword(ctx, keyword, limit)
}
