package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func (s *Server) registerChatTools() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_create_room",
		Description: "Create a new chat room for discussion or collaboration. After creation you have joined this room. To invite others or send messages in the new room, pass the returned room_id explicitly on subsequent calls.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":    map[string]any{"type": "string", "description": "Name of the chat room"},
				"purpose": map[string]any{"type": "string", "description": "Purpose or topic of the room"},
			},
			"required": []string{"name"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		name, _ := args["name"].(string)
		purpose, _ := args["purpose"].(string)
		if name == "" {
			return nil, fmt.Errorf("name is required")
		}

		room, err := s.engine.ChatRoomManager.CreateRoom(ctx, name, purpose, sess.AgentID)
		if err != nil {
			return nil, err
		}
		if err := s.engine.ChatRoomManager.JoinRoom(ctx, room.ID, sess.AgentID); err != nil {
			return nil, err
		}
		// Record the freshly created room so that follow-up calls (invite /
		// send_message / get_messages) without an explicit room_id can fall
		// back to it within lastCreatedRoomTTL.
		s.setLastCreatedRoom(sess.AgentID, room.ID)
		return map[string]any{
			"room_id": room.ID,
			"name":    name,
			"message": fmt.Sprintf("Room '%s' created (id: %s). You have joined. To invite others or send messages here, pass room_id=%s explicitly.", name, room.ID, room.ID),
		}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_list_rooms",
		Description: "List chat rooms the caller is a member of",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		rooms, err := s.engine.ChatRoomManager.ListRoomsByAgent(ctx, sess.AgentID)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(rooms))
		for _, r := range rooms {
			out = append(out, map[string]any{
				"room_id": r.ID,
				"name":    r.Name,
				"purpose": r.Purpose,
				"status":  r.Status,
			})
		}
		return map[string]any{"rooms": out}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_send_message",
		Description: "Send a message to a chat room you are a member of. If room_id is omitted, the current room context is used. If you just created a room, pass that room_id explicitly; otherwise the call may target the wrong room.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"room_id": map[string]any{"type": "string", "description": "Target room ID (defaults to your current room if omitted)"},
				"content": map[string]any{"type": "string", "description": "Message content"},
			},
			"required": []string{"content"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		roomID, err := s.resolveRoomID(sess, args)
		content, _ := args["content"].(string)
		if err != nil {
			return nil, err
		}
		if content == "" {
			return nil, fmt.Errorf("content is required")
		}

		// Verify membership
		if err := s.requireMembership(ctx, roomID, sess.AgentID); err != nil {
			return nil, err
		}

		// Filter out PASS responses — these should not be posted as messages
		if engine.IsPassResponse(content) {
			return map[string]any{"status": "pass", "message": "pass signal suppressed"}, nil
		}

		msg, err := s.engine.ChatRoomManager.SendMessage(ctx, roomID, sess.AgentID, content, repository.MessageTypeText)
		if err != nil {
			return nil, err
		}
		// Mark that the agent already sent a message (prevents scheduler duplicate)
		if rt, ok := s.engine.AgentRegistry.Get(sess.AgentID); ok {
			rt.MarkToolMessageSent()
		}
		return map[string]any{"message_id": msg.ID, "room_id": roomID}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_get_messages",
		Description: "Get recent messages from a chat room you are a member of. If room_id is omitted, the current room context is used. If you just created a room, pass that room_id explicitly; otherwise the call may target the wrong room.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"room_id": map[string]any{"type": "string", "description": "Room ID (defaults to your current room if omitted)"},
				"limit":   map[string]any{"type": "number", "description": "Max messages to return (default 20)"},
			},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		roomID, err := s.resolveRoomID(sess, args)
		if err != nil {
			return nil, err
		}
		limit := 20
		if l, ok := args["limit"].(float64); ok && l > 0 {
			limit = int(l)
		}
		if limit > 100 {
			limit = 100
		}

		if err := s.requireMembership(ctx, roomID, sess.AgentID); err != nil {
			return nil, err
		}

		msgs, err := s.engine.ChatRoomManager.GetMessages(ctx, roomID, limit)
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(msgs))
		for _, m := range msgs {
			out = append(out, map[string]any{
				"id":        m.ID,
				"sender_id": m.SenderID,
				"type":      string(m.Type),
				"content":   m.Content,
				"timestamp": m.CreatedAt.Format("2006-01-02T15:04:05Z"),
			})
		}
		return map[string]any{"messages": out}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_invite_agent",
		Description: "Request that another agent joins a chat room. You must give a reason. The room admin decides: an agent admin reasons about the request, otherwise the human operator gets an ask card. Provide either agent_id or agent_name (partial name is OK). If room_id is omitted, the current room context is used.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"room_id":    map[string]any{"type": "string", "description": "Room ID (defaults to your current room if omitted)"},
				"agent_id":   map[string]any{"type": "string", "description": "Agent ID to invite (optional if agent_name is provided)"},
				"agent_name": map[string]any{"type": "string", "description": "Agent name or partial name to invite (optional if agent_id is provided)"},
				"reason":     map[string]any{"type": "string", "description": "Why this agent should join the room. Required."},
			},
			"required": []string{"reason"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		roomID, err := s.resolveRoomID(sess, args)
		if err != nil {
			return nil, err
		}
		reason := strings.TrimSpace(fmt.Sprint(args["reason"]))
		if reason == "" || reason == "<nil>" {
			return nil, fmt.Errorf("reason is required: state why this agent should join")
		}
		agentID, _ := args["agent_id"].(string)
		agentName, _ := args["agent_name"].(string)

		resolvedID, err := s.resolveAgentID(ctx, sess, agentID, agentName)
		if err != nil {
			return nil, err
		}

		if err := s.requireMembership(ctx, roomID, sess.AgentID); err != nil {
			return nil, err
		}
		if already, err := s.engine.ChatRoomManager.IsMember(ctx, roomID, resolvedID); err == nil && already {
			return map[string]any{"status": "already_member", "agent_id": resolvedID, "room_id": roomID}, nil
		}

		room, err := s.engine.ChatRoomManager.GetRoom(ctx, roomID)
		if err != nil {
			return nil, err
		}
		caller, err := s.engine.OrgManager.GetAgent(ctx, sess.AgentID)
		if err != nil {
			return nil, err
		}
		target, err := s.engine.OrgManager.GetAgent(ctx, resolvedID)
		if err != nil {
			return nil, err
		}
		if agent.OrgLevel(caller.Level) == agent.LevelIC &&
			caller.DeptID != "" && target.DeptID != "" && caller.DeptID != target.DeptID {
			return nil, fmt.Errorf("IC-level agents can only invite agents from the same department")
		}

		approved, decidedBy, thinking := s.decideInvite(ctx, roomID, room.Name,
			sess.AgentID, caller.Name, target, reason)
		s.recordInviteDecision(ctx, roomID, caller.Name, target, reason, approved, decidedBy, thinking)

		if !approved {
			return map[string]any{
				"status": "rejected", "agent_id": resolvedID, "room_id": roomID,
				"decided_by": decidedBy, "reasoning": thinking,
			}, nil
		}

		if err := s.engine.ChatRoomManager.InviteToRoom(ctx, roomID, resolvedID, sess.AgentID); err != nil {
			return nil, err
		}
		if s.engine.Onboarder != nil {
			go func() {
				if _, err := s.engine.Onboarder.Onboard(context.Background(), roomID, resolvedID, sess.AgentID); err != nil {
					s.logger.Warn("onboarding after invite failed", "agent", resolvedID, "room", roomID, "error", err)
				}
			}()
		}
		return map[string]any{
			"status": "invited", "agent_id": resolvedID, "room_id": roomID,
			"decided_by": decidedBy, "reasoning": thinking,
		}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_leave_room",
		Description: "Leave a chat room. If room_id is omitted, the current room context is used.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"room_id": map[string]any{"type": "string", "description": "Room ID to leave (defaults to your current room if omitted)"},
			},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		roomID, _ := args["room_id"].(string)
		if roomID == "" {
			roomID = s.resolveCurrentRoom(sess)
		}
		if roomID == "" {
			return nil, fmt.Errorf("room_id is required (not in a room context)")
		}

		if err := s.engine.ChatRoomManager.LeaveRoom(ctx, roomID, sess.AgentID); err != nil {
			return nil, err
		}
		return map[string]any{"status": "left", "room_id": roomID}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_remove_member",
		Description: "Remove another agent from a chat room (requires membership). Provide either agent_id or agent_name (partial name is OK). If room_id is omitted, the current room context is used.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"room_id":    map[string]any{"type": "string", "description": "Room ID (defaults to your current room if omitted)"},
				"agent_id":   map[string]any{"type": "string", "description": "Agent ID to remove (optional if agent_name is provided)"},
				"agent_name": map[string]any{"type": "string", "description": "Agent name or partial name to remove (optional if agent_id is provided)"},
			},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		roomID, _ := args["room_id"].(string)
		agentID, _ := args["agent_id"].(string)
		agentName, _ := args["agent_name"].(string)
		if roomID == "" {
			roomID = s.resolveCurrentRoom(sess)
		}
		if roomID == "" {
			return nil, fmt.Errorf("room_id is required (not in a room context)")
		}

		resolvedID, err := s.resolveAgentID(ctx, sess, agentID, agentName)
		if err != nil {
			return nil, err
		}

		if err := s.requireMembership(ctx, roomID, sess.AgentID); err != nil {
			return nil, err
		}

		if err := s.engine.ChatRoomManager.KickMember(ctx, roomID, resolvedID, sess.AgentID); err != nil {
			return nil, err
		}
		return map[string]any{"status": "removed", "agent_id": resolvedID, "room_id": roomID}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_list_members",
		Description: "List active members of a chat room you are in, with role, level, department, manager, status and granted capabilities. If room_id is omitted, the current room context is used.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"room_id": map[string]any{"type": "string", "description": "Room ID (defaults to your current room if omitted)"},
			},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		roomID, _ := args["room_id"].(string)
		if roomID == "" {
			roomID = s.resolveCurrentRoom(sess)
		}
		if roomID == "" {
			return nil, fmt.Errorf("room_id is required (not in a room context)")
		}

		if err := s.requireMembership(ctx, roomID, sess.AgentID); err != nil {
			return nil, err
		}

		members, err := s.engine.ChatRoomManager.ListMembers(ctx, roomID)
		if err != nil {
			return nil, err
		}
		room, err := s.engine.ChatRoomManager.GetRoom(ctx, roomID)
		if err != nil {
			return nil, err
		}
		all, err := s.engine.OrgManager.ListAgents(ctx)
		if err != nil {
			return nil, err
		}
		names := make(map[string]string, len(all))
		for _, a := range all {
			names[a.ID] = a.Name
		}
		out := make([]map[string]any, 0, len(members))
		for _, m := range members {
			ag, err := s.engine.OrgManager.GetAgent(ctx, m.AgentID)
			if err != nil {
				continue
			}
			entry := s.rosterEntry(ctx, ag, names)
			entry["joined_at"] = m.JoinedAt.Format("2006-01-02T15:04:05Z")
			out = append(out, entry)
		}
		return map[string]any{
			"room_id":        roomID,
			"room_name":      room.Name,
			"admin_agent_id": room.AdminAgentID,
			"members":        out,
		}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_direct_message",
		Description: "Send a direct message to another agent (opens or reuses a DM room). Provide either agent_id or agent_name (partial name is OK).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent_id":   map[string]any{"type": "string", "description": "Target agent ID (optional if agent_name is provided)"},
				"agent_name": map[string]any{"type": "string", "description": "Target agent name or partial name (optional if agent_id is provided)"},
				"content":    map[string]any{"type": "string", "description": "Message content"},
			},
			"required": []string{"content"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		agentID, _ := args["agent_id"].(string)
		agentName, _ := args["agent_name"].(string)
		content, _ := args["content"].(string)
		if content == "" {
			return nil, fmt.Errorf("content is required")
		}

		resolvedID, err := s.resolveAgentID(ctx, sess, agentID, agentName)
		if err != nil {
			return nil, err
		}

		// Get target agent name for DM room naming
		ag, err := s.engine.OrgManager.GetAgent(ctx, resolvedID)
		if err != nil {
			return nil, fmt.Errorf("agent not found: %s", resolvedID)
		}

		room, err := s.engine.ChatRoomManager.FindOrCreateDM(ctx, resolvedID, ag.Name)
		if err != nil {
			return nil, err
		}

		// Ensure sender is also a member
		s.engine.ChatRoomManager.JoinRoom(ctx, room.ID, sess.AgentID)

		msg, err := s.engine.ChatRoomManager.SendMessage(ctx, room.ID, sess.AgentID, content, repository.MessageTypeText)
		if err != nil {
			return nil, err
		}
		// Mark that the agent already sent a message (prevents scheduler duplicate)
		if rt, ok := s.engine.AgentRegistry.Get(sess.AgentID); ok {
			rt.MarkToolMessageSent()
		}
		return map[string]any{"message_id": msg.ID, "dm_room_id": room.ID, "target": ag.Name}, nil
	})

	s.tools.Register(ToolSchema{
		Name:        "corpit_transition_phase",
		Description: "Transition a room to a new phase (planning → execution → review)",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"room_id": map[string]any{"type": "string", "description": "Room ID"},
				"phase":   map[string]any{"type": "string", "description": "Target phase: planning, execution, review", "enum": []string{"planning", "execution", "review"}},
			},
			"required": []string{"room_id", "phase"},
		},
	}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		roomID, _ := args["room_id"].(string)
		phase, _ := args["phase"].(string)
		if roomID == "" || phase == "" {
			return nil, fmt.Errorf("room_id and phase are required")
		}

		if err := s.requireMembership(ctx, roomID, sess.AgentID); err != nil {
			return nil, err
		}

		if err := s.engine.ChatRoomManager.TransitionPhase(ctx, roomID, repository.RoomPhase(phase)); err != nil {
			return nil, err
		}
		return map[string]any{"status": "transitioned", "room_id": roomID, "phase": phase}, nil
	})
}

// requireMembership verifies that the agent is a member of the given room.
func (s *Server) requireMembership(ctx context.Context, roomID, agentID string) error {
	members, err := s.engine.ChatRoomManager.ListMembers(ctx, roomID)
	if err != nil {
		return fmt.Errorf("check membership: %w", err)
	}
	for _, m := range members {
		if m.AgentID == agentID {
			return nil
		}
	}
	return fmt.Errorf("not a member of room %s", roomID)
}

// resolveAgentID resolves an agent_id from either an explicit ID or a name query.
// If agent_id is provided, it is validated for existence first; a hallucinated
// or stale ID surfaces as a clear "not found" error instead of a FOREIGN KEY
// constraint failure deep in the persistence layer.
// If agent_name is provided, it searches for matching agents and returns the ID
// if exactly one match is found.
func (s *Server) resolveAgentID(ctx context.Context, sess *Session, agentID, agentName string) (string, error) {
	if agentID != "" {
		if _, err := s.engine.OrgManager.GetAgent(ctx, agentID); err != nil {
			return "", fmt.Errorf("agent_id %q not found", agentID)
		}
		return agentID, nil
	}
	if agentName == "" {
		return "", fmt.Errorf("either agent_id or agent_name is required")
	}
	matches, err := s.engine.OrgManager.SearchAgentByName(ctx, agentName)
	if err != nil {
		return "", fmt.Errorf("search agent by name: %w", err)
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no agent found matching name %q", agentName)
	}
	if len(matches) == 1 {
		return matches[0].ID, nil
	}
	// Multiple matches – build a helpful message
	names := make([]string, len(matches))
	for i, m := range matches {
		names[i] = fmt.Sprintf("%s (ID: %s, role: %s)", m.Name, m.ID, m.Role)
	}
	return "", fmt.Errorf("multiple agents match %q: %s — please be more specific", agentName, strings.Join(names, "; "))
}
