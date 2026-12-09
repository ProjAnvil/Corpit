package engine

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// CreateChatRoomTools returns MCP tool definitions for chatroom operations.
// These tools are injected into each agent's provider so agents can autonomously
// create rooms, join, invite, and send messages.
func CreateChatRoomTools(agentID string, chatMgr *ChatRoomManager, registry *AgentRegistry) []provider.ToolDefinition {
	return []provider.ToolDefinition{
		{
			Name:        "create_room",
			Description: "Create a new chat room for discussion or collaboration",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":    map[string]any{"type": "string", "description": "Name of the chat room"},
					"purpose": map[string]any{"type": "string", "description": "Purpose or topic of the room"},
				},
				"required": []string{"name"},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				name, _ := args["name"].(string)
				purpose, _ := args["purpose"].(string)

				room, err := chatMgr.CreateRoom(ctx, name, purpose, agentID)
				if err != nil {
					return nil, err
				}
				// Auto-join creator
				if err := chatMgr.JoinRoom(ctx, room.ID, agentID); err != nil {
					return nil, err
				}
				// Keep the fallback tool surface consistent with the MCP bridge:
				// the agent that opens a room administers its invites. Best effort,
				// because this path also runs with synthetic agent IDs in tests.
				_ = chatMgr.SetAdminAgent(ctx, room.ID, agentID)

				return toolTextResult(fmt.Sprintf("Room '%s' created (id: %s). You have been added as a member.", name, room.ID)), nil
			},
		},
		{
			Name:        "join_room",
			Description: "Join an existing chat room",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"room_id": map[string]any{"type": "string", "description": "The room ID to join"},
				},
				"required": []string{"room_id"},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				roomID, _ := args["room_id"].(string)
				if err := chatMgr.JoinRoom(ctx, roomID, agentID); err != nil {
					return nil, err
				}
				return toolTextResult(fmt.Sprintf("Successfully joined room %s", roomID)), nil
			},
		},
		{
			Name:        "invite_to_room",
			Description: "Invite another agent to a chat room",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"room_id":  map[string]any{"type": "string", "description": "The room ID"},
					"agent_id": map[string]any{"type": "string", "description": "The agent ID to invite"},
				},
				"required": []string{"room_id", "agent_id"},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				roomID, _ := args["room_id"].(string)
				targetID, _ := args["agent_id"].(string)

				// Resolve agent name for the invitation message
				inviterName := agentID
				if rt, ok := registry.Get(agentID); ok {
					inviterName = rt.Profile.Name
				}

				if err := chatMgr.InviteToRoom(ctx, roomID, targetID, inviterName); err != nil {
					return nil, err
				}
				return toolTextResult(fmt.Sprintf("Agent %s invited to room %s", targetID, roomID)), nil
			},
		},
		{
			Name:        "send_message",
			Description: "Send a message to a chat room",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"room_id": map[string]any{"type": "string", "description": "The room ID to send to"},
					"content": map[string]any{"type": "string", "description": "The message content"},
					"type": map[string]any{
						"type":        "string",
						"description": "Message type: text, task, decision, artifact",
						"enum":        []string{"text", "task", "decision", "artifact"},
					},
				},
				"required": []string{"room_id", "content"},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				roomID, _ := args["room_id"].(string)
				content, _ := args["content"].(string)
				msgType := repository.MessageTypeText
				if t, ok := args["type"].(string); ok && t != "" {
					msgType = repository.MessageType(t)
				}
				isMember, err := chatMgr.IsMember(ctx, roomID, agentID)
				if err != nil {
					return nil, fmt.Errorf("check room membership: %w", err)
				}
				if !isMember {
					return nil, fmt.Errorf("agent %q is not an active member of room %q", agentID, roomID)
				}

				msg, err := chatMgr.SendMessage(ctx, roomID, agentID, content, msgType)
				if err != nil {
					return nil, err
				}
				return toolTextResult(fmt.Sprintf("Message sent (id: %s)", msg.ID)), nil
			},
		},
		{
			Name:        "list_rooms",
			Description: "List all active chat rooms",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				rooms, err := chatMgr.ListActiveRooms(ctx)
				if err != nil {
					return nil, err
				}

				type roomInfo struct {
					ID      string `json:"id"`
					Name    string `json:"name"`
					Purpose string `json:"purpose"`
				}

				infos := make([]roomInfo, len(rooms))
				for i, r := range rooms {
					infos[i] = roomInfo{ID: r.ID, Name: r.Name, Purpose: r.Purpose}
				}

				data, _ := json.Marshal(infos)
				return toolTextResult(fmt.Sprintf("Active rooms (%d):\n%s", len(rooms), string(data))), nil
			},
		},
	}
}

func toolTextResult(text string) map[string]any {
	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": text},
		},
	}
}
