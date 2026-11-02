package engine

import (
	"context"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// RoomManager defines chat room operations used by schedulers, onboarding, and handlers.
type RoomManager interface {
	CreateRoom(ctx context.Context, name, purpose, createdBy string) (*repository.ChatRoom, error)
	JoinRoom(ctx context.Context, roomID, agentID string) error
	LeaveRoom(ctx context.Context, roomID, agentID string) error
	InviteToRoom(ctx context.Context, roomID, agentID, invitedBy string) error
	SendMessage(ctx context.Context, roomID, senderID, content string, msgType repository.MessageType) (*repository.Message, error)
	GetMessages(ctx context.Context, roomID string, limit int) ([]*repository.Message, error)
	GetMessageCount(ctx context.Context, roomID string) (int, error)
	ListMembers(ctx context.Context, roomID string) ([]*repository.RoomMember, error)
	ListRoomsByAgent(ctx context.Context, agentID string) ([]*repository.ChatRoom, error)
	GetRoom(ctx context.Context, roomID string) (*repository.ChatRoom, error)
	ListActiveRooms(ctx context.Context) ([]*repository.ChatRoom, error)
	FindOrCreateDM(ctx context.Context, agentID, agentName string) (*repository.ChatRoom, error)
	ArchiveRoom(ctx context.Context, roomID string) error
	KickMember(ctx context.Context, roomID, agentID, kickedBy string) error
}

// AgentStore provides agent lookup operations used by schedulers and onboarding.
type AgentStore interface {
	Get(id string) (*agent.Runtime, bool)
	List() []*agent.Runtime
	FindByRole(role string) []*agent.Runtime
}

// SocialGrapher manages agent relationship state on the engine side:
// recording interactions and querying relation scores and group engagement.
// Distinct from agent.RelationScorer (personality computation input), which
// overlaps only on GetRelationScore.
type SocialGrapher interface {
	RecordInteraction(ctx context.Context, fromID, toID, edgeType string) error
	GetRelationScore(ctx context.Context, senderID, agentID string) (float64, error)
	GetGroupEngagement(ctx context.Context, agentID string, senders []string) (float64, error)
}

// TopicTrackable provides topic tracking operations.
type TopicTrackable interface {
	OnMessage(ctx context.Context, roomID string, msg *repository.Message) (bool, error)
	GetRelevance(roomID string, profile *agent.Profile) float64
	GetTopic(roomID string) *RoomTopic
	SetTopic(roomID, summary string, keywords []string)
}

// Compile-time interface satisfaction checks.
var (
	_ RoomManager    = (*ChatRoomManager)(nil)
	_ AgentStore     = (*AgentRegistry)(nil)
	_ SocialGrapher  = (*SocialGraph)(nil)
	_ TopicTrackable = (*TopicTracker)(nil)
)
