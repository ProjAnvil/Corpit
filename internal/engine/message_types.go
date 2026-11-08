package engine

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// TaskMessageMeta holds metadata for task-related messages.
type TaskMessageMeta struct {
	TaskID string `json:"task_id"`
	Action string `json:"action"` // "created", "assigned", "progress", "completed", "status_changed",
	// run lifecycle actions published by the work cycle: "run_started",
	// "run_succeeded", "run_failed", "run_interrupted", "run_waiting_subtasks"
	RunID    string `json:"run_id,omitempty"`
	Priority int    `json:"priority,omitempty"`
	Status   string `json:"status,omitempty"`
}

// DecisionMessageMeta holds metadata for decision/approval messages.
type DecisionMessageMeta struct {
	DecisionID string   `json:"decision_id"`
	Action     string   `json:"action"` // "proposed", "approved", "rejected"
	Voters     []string `json:"voters,omitempty"`
	Outcome    string   `json:"outcome,omitempty"`
}

// ArtifactMessageMeta holds metadata for artifact/deliverable messages.
type ArtifactMessageMeta struct {
	ArtifactID string `json:"artifact_id"`
	TaskID     string `json:"task_id"`
	Type       string `json:"type"` // "code", "document", "design"
	Name       string `json:"name"`
	Version    int    `json:"version,omitempty"`
}

// MarshalMeta serializes any metadata struct to a JSON string for message storage.
func MarshalMeta(meta any) string {
	data, err := json.Marshal(meta)
	if err != nil {
		return "{}"
	}
	return string(data)
}

// ParseTaskMeta deserializes task message metadata.
func ParseTaskMeta(raw string) (*TaskMessageMeta, error) {
	if raw == "" {
		return nil, fmt.Errorf("empty metadata")
	}
	var m TaskMessageMeta
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("parse task meta: %w", err)
	}
	return &m, nil
}

// ParseDecisionMeta deserializes decision message metadata.
func ParseDecisionMeta(raw string) (*DecisionMessageMeta, error) {
	if raw == "" {
		return nil, fmt.Errorf("empty metadata")
	}
	var m DecisionMessageMeta
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("parse decision meta: %w", err)
	}
	return &m, nil
}

// ParseArtifactMeta deserializes artifact message metadata.
func ParseArtifactMeta(raw string) (*ArtifactMessageMeta, error) {
	if raw == "" {
		return nil, fmt.Errorf("empty metadata")
	}
	var m ArtifactMessageMeta
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("parse artifact meta: %w", err)
	}
	return &m, nil
}

// SendTaskMessage posts a task-typed message with structured metadata.
func (m *ChatRoomManager) SendTaskMessage(ctx context.Context, roomID, senderID, content string, meta TaskMessageMeta) (*repository.Message, error) {
	msg := &repository.Message{
		RoomID:   roomID,
		SenderID: senderID,
		Type:     repository.MessageTypeTask,
		Content:  content,
		Metadata: MarshalMeta(meta),
	}
	if err := m.messageRepo.Create(ctx, msg); err != nil {
		return nil, fmt.Errorf("send task message: %w", err)
	}
	m.eventBus.Publish(Event{
		Type:    EventRoomMessage,
		RoomID:  roomID,
		AgentID: senderID,
		Data:    msg,
	})
	return msg, nil
}

// SendDecisionMessage posts a decision-typed message with structured metadata.
func (m *ChatRoomManager) SendDecisionMessage(ctx context.Context, roomID, senderID, content string, meta DecisionMessageMeta) (*repository.Message, error) {
	msg := &repository.Message{
		RoomID:   roomID,
		SenderID: senderID,
		Type:     repository.MessageTypeDecision,
		Content:  content,
		Metadata: MarshalMeta(meta),
	}
	if err := m.messageRepo.Create(ctx, msg); err != nil {
		return nil, fmt.Errorf("send decision message: %w", err)
	}
	m.eventBus.Publish(Event{
		Type:    EventRoomMessage,
		RoomID:  roomID,
		AgentID: senderID,
		Data:    msg,
	})
	return msg, nil
}

// SendArtifactMessage posts an artifact-typed message with structured metadata.
func (m *ChatRoomManager) SendArtifactMessage(ctx context.Context, roomID, senderID, content string, meta ArtifactMessageMeta) (*repository.Message, error) {
	msg := &repository.Message{
		RoomID:   roomID,
		SenderID: senderID,
		Type:     repository.MessageTypeArtifact,
		Content:  content,
		Metadata: MarshalMeta(meta),
	}
	if err := m.messageRepo.Create(ctx, msg); err != nil {
		return nil, fmt.Errorf("send artifact message: %w", err)
	}
	m.eventBus.Publish(Event{
		Type:    EventRoomMessage,
		RoomID:  roomID,
		AgentID: senderID,
		Data:    msg,
	})
	return msg, nil
}

// MessageTypeBoost returns a perception composite score boost based on message type.
// This allows the AutoChatScheduler to prioritize certain agents for typed messages.
func MessageTypeBoost(msgType repository.MessageType, agentRole string, isAssigned bool) float64 {
	switch msgType {
	case repository.MessageTypeTask:
		if isAssigned {
			return 0.3 // assigned agent gets strong boost for task messages
		}
		return 0.0
	case repository.MessageTypeDecision:
		return 0.2 // all agents with permission get slight boost
	case repository.MessageTypeArtifact:
		// Reviewers get a boost for artifact messages
		if agentRole == "architect" || agentRole == "reviewer" || agentRole == "cto" {
			return 0.2
		}
		return 0.0
	default:
		return 0.0
	}
}

// IsHumanSender reports whether a message sender ID represents the human
// operator. Two IDs are in circulation for the same concept: the canonical
// "human" (engine-side records, strategy, prompt labelling) and the legacy
// "user" still sent by the web client (web/src/stores/rooms.ts send()).
// Both must be recognized or execution/review-phase routing silently drops
// web-originated human messages.
func IsHumanSender(senderID string) bool {
	return senderID == "human" || senderID == "user"
}
