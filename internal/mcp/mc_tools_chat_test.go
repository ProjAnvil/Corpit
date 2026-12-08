package mcp

// Handler-level tests for the chat tools registered in tools_chat.go.
// Success paths run against a fully-wired in-memory engine; error branches
// that need failing repositories run against a closed-DB server.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// mcCall is a small helper invoking a registered tool for a session.
func mcCall(t *testing.T, s *Server, sess *Session, tool string, args map[string]any) (map[string]any, error) {
	t.Helper()
	res, err := s.tools.Call(context.Background(), sess, tool, args)
	if err != nil {
		return nil, err
	}
	m, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("tool %s returned %T, want map", tool, res)
	}
	return m, nil
}

// mcSetupRoom creates a room and joins the given agent keys.
func mcSetupRoom(t *testing.T, env *mcTestEnv, name string, joinKeys ...string) string {
	t.Helper()
	room, err := env.eng.ChatRoomManager.CreateRoom(context.Background(), name, "purpose", env.agents[joinKeys[0]].ID)
	require.NoError(t, err)
	for _, k := range joinKeys {
		require.NoError(t, env.eng.ChatRoomManager.JoinRoom(context.Background(), room.ID, env.agents[k].ID))
	}
	return room.ID
}

// ─── corpit_create_room ─────────────────────────────────────────────

func TestMcToolCreateRoom(t *testing.T) {
	t.Run("name is required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_create_room", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "name is required")
	})

	t.Run("repo failure surfaces", func(t *testing.T) {
		s := mcClosedDBServer(t)
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_create_room", map[string]any{"name": "x"})
		require.Error(t, err)
	})

	t.Run("success joins and seeds last created room", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("IC1")

		res, err := mcCall(t, env.server, sess, "corpit_create_room",
			map[string]any{"name": "room-1", "purpose": "work"})
		require.NoError(t, err)
		roomID, _ := res["room_id"].(string)
		require.NotEmpty(t, roomID)
		assert.Contains(t, res["message"], roomID)

		// Creator auto-joined.
		members, err := env.eng.ChatRoomManager.ListMembers(context.Background(), roomID)
		require.NoError(t, err)
		found := false
		for _, m := range members {
			if m.AgentID == env.agents["IC1"].ID {
				found = true
			}
		}
		assert.True(t, found, "creator must be a member")

		// Follow-up call without room_id falls back to the created room.
		entry, ok := env.server.getLastCreatedRoom(env.agents["IC1"].ID)
		require.True(t, ok)
		assert.Equal(t, roomID, entry.roomID)
	})
}

// ─── corpit_list_rooms ──────────────────────────────────────────────

func TestMcToolListRooms(t *testing.T) {
	t.Run("success lists joined rooms", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "list-me", "IC1")

		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_list_rooms", map[string]any{})
		require.NoError(t, err)
		rooms, ok := res["rooms"].([]map[string]any)
		require.True(t, ok)
		require.Len(t, rooms, 1)
		assert.Equal(t, roomID, rooms[0]["room_id"])
		assert.Equal(t, "list-me", rooms[0]["name"])
		assert.Equal(t, "purpose", rooms[0]["purpose"])
		assert.Equal(t, "active", rooms[0]["status"])
	})

	t.Run("repo failure surfaces", func(t *testing.T) {
		s := mcClosedDBServer(t)
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_list_rooms", nil)
		require.Error(t, err)
	})
}

// ─── corpit_send_message ────────────────────────────────────────────

func TestMcToolSendMessage(t *testing.T) {
	t.Run("room context required", func(t *testing.T) {
		env := mcNewEnv(t)
		// Fresh agent: no explicit id, no runtime, no last created room.
		ag := mcAddAgent(t, env, "fresh", "Fresh", "SWE", "IC", "eng")
		_, err := mcCall(t, env.server, &Session{AgentID: ag.ID}, "corpit_send_message",
			map[string]any{"content": "hi"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "room_id is required")
	})

	t.Run("content required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_send_message",
			map[string]any{"room_id": "whatever"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "content is required")
	})

	t.Run("membership enforced", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "private", "IC1")
		_, err := mcCall(t, env.server, env.mcSession("IC2"), "corpit_send_message",
			map[string]any{"room_id": roomID, "content": "hi"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a member")
	})

	t.Run("membership check failure surfaces", func(t *testing.T) {
		s := mcClosedDBServer(t)
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_send_message",
			map[string]any{"room_id": "r", "content": "hi"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "check membership")
	})

	t.Run("PASS signal suppressed", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "pass-room", "IC1")
		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_send_message",
			map[string]any{"room_id": roomID, "content": "[PASS]."})
		require.NoError(t, err)
		assert.Equal(t, "pass", res["status"])
		msgs, err := env.eng.ChatRoomManager.GetMessages(context.Background(), roomID, 10)
		require.NoError(t, err)
		for _, m := range msgs {
			assert.NotEqual(t, repository.MessageTypeText, m.Type,
				"PASS must not be persisted as a text message")
			assert.NotContains(t, m.Content, "[PASS]")
		}
	})

	t.Run("success marks runtime tool-message flag", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "chat", "IC1")

		ceo := env.agents["CEO"]
		rt := agent.NewRuntime(agent.Profile{ID: ceo.ID, Name: ceo.Name}, nil, nil)
		require.NoError(t, env.eng.AgentRegistry.Register(rt))
		require.NoError(t, env.eng.ChatRoomManager.JoinRoom(context.Background(), roomID, ceo.ID))

		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_send_message",
			map[string]any{"room_id": roomID, "content": "hello"})
		require.NoError(t, err)
		assert.NotEmpty(t, res["message_id"])
		assert.Equal(t, roomID, res["room_id"])
		assert.True(t, rt.DidSendToolMessage(), "runtime must record the tool message")
	})
}

// ─── corpit_get_messages ────────────────────────────────────────────

func TestMcToolGetMessages(t *testing.T) {
	t.Run("room context required", func(t *testing.T) {
		env := mcNewEnv(t)
		ag := mcAddAgent(t, env, "fresh2", "Fresh2", "SWE", "IC", "eng")
		_, err := mcCall(t, env.server, &Session{AgentID: ag.ID}, "corpit_get_messages", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "room_id is required")
	})

	t.Run("membership enforced", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "priv2", "IC1")
		_, err := mcCall(t, env.server, env.mcSession("IC2"), "corpit_get_messages",
			map[string]any{"room_id": roomID})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a member")
	})

	t.Run("success with small and oversized limits", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "hist", "IC1")
		for _, content := range []string{"m1", "m2", "m3"} {
			_, err := env.eng.ChatRoomManager.SendMessage(context.Background(), roomID, env.agents["IC1"].ID, content, repository.MessageTypeText)
			require.NoError(t, err)
		}

		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_get_messages",
			map[string]any{"room_id": roomID, "limit": float64(2)})
		require.NoError(t, err)
		assert.Len(t, res["messages"], 2, "limit must be honoured")

		// 3 text messages + the "Bob joined the room" system message.
		res, err = mcCall(t, env.server, env.mcSession("IC1"), "corpit_get_messages",
			map[string]any{"room_id": roomID, "limit": float64(500)})
		require.NoError(t, err)
		assert.Len(t, res["messages"], 4, "oversized limit clamps to 100, not fewer")
	})
}

// ─── corpit_invite_agent ────────────────────────────────────────────

func TestMcToolInviteAgent(t *testing.T) {
	t.Run("room context required", func(t *testing.T) {
		env := mcNewEnv(t)
		ag := mcAddAgent(t, env, "fresh3", "Fresh3", "SWE", "IC", "eng")
		_, err := mcCall(t, env.server, &Session{AgentID: ag.ID}, "corpit_invite_agent",
			map[string]any{"agent_id": env.agents["CEO"].ID, "reason": "test reason"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "room_id is required")
	})

	t.Run("agent resolution failure", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "inv", "CEO")
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
			map[string]any{"room_id": roomID, "agent_id": "ghost-id", "reason": "test reason"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("inviter membership enforced", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "inv2", "CEO")
		_, err := mcCall(t, env.server, env.mcSession("IC2"), "corpit_invite_agent",
			map[string]any{"room_id": roomID, "agent_id": env.agents["Manager"].ID, "reason": "test reason"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a member")
	})

	t.Run("IC cannot invite across departments", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "dept-room", "IC1") // eng dept
		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_invite_agent",
			map[string]any{"room_id": roomID, "agent_id": env.agents["IC2"].ID, "reason": "test reason"}) // sales dept
		require.Error(t, err)
		assert.Contains(t, err.Error(), "same department")
	})

	t.Run("success invites by name", func(t *testing.T) {
		env := mcNewEnv(t)
		mcAutoApproveInvites(t, env)
		roomID := mcSetupRoom(t, env, "inv3", "CEO")
		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
			map[string]any{"room_id": roomID, "agent_name": "Bob", "reason": "test reason"})
		require.NoError(t, err)
		assert.Equal(t, "invited", res["status"])
		assert.Equal(t, env.agents["IC1"].ID, res["agent_id"])
		assert.Equal(t, roomID, res["room_id"])

		members, err := env.eng.ChatRoomManager.ListMembers(context.Background(), roomID)
		require.NoError(t, err)
		found := false
		for _, m := range members {
			if m.AgentID == env.agents["IC1"].ID {
				found = true
			}
		}
		assert.True(t, found, "invited agent must be a member")
	})

	t.Run("repo failure surfaces", func(t *testing.T) {
		s := mcClosedDBServer(t)
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_invite_agent",
			map[string]any{"room_id": "r", "agent_id": "b", "reason": "test reason"})
		require.Error(t, err)
	})
}

// ─── corpit_leave_room ──────────────────────────────────────────────

func TestMcToolLeaveRoom(t *testing.T) {
	t.Run("room context required", func(t *testing.T) {
		env := mcNewEnv(t)
		ag := mcAddAgent(t, env, "fresh4", "Fresh4", "SWE", "IC", "eng")
		_, err := mcCall(t, env.server, &Session{AgentID: ag.ID}, "corpit_leave_room", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "room_id is required")
	})

	t.Run("success", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "leave", "IC1")
		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_leave_room",
			map[string]any{"room_id": roomID})
		require.NoError(t, err)
		assert.Equal(t, "left", res["status"])
	})

	t.Run("repo failure surfaces", func(t *testing.T) {
		s := mcClosedDBServer(t)
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_leave_room",
			map[string]any{"room_id": "r"})
		require.Error(t, err)
	})
}

// ─── corpit_remove_member ───────────────────────────────────────────

func TestMcToolRemoveMember(t *testing.T) {
	t.Run("room context required", func(t *testing.T) {
		env := mcNewEnv(t)
		ag := mcAddAgent(t, env, "fresh5", "Fresh5", "SWE", "IC", "eng")
		_, err := mcCall(t, env.server, &Session{AgentID: ag.ID}, "corpit_remove_member",
			map[string]any{"agent_id": "x"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "room_id is required")
	})

	t.Run("agent resolution required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_remove_member",
			map[string]any{"room_id": "r"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "either agent_id or agent_name")
	})

	t.Run("membership enforced", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "kick", "CEO", "IC1")
		_, err := mcCall(t, env.server, env.mcSession("IC2"), "corpit_remove_member",
			map[string]any{"room_id": roomID, "agent_id": env.agents["IC1"].ID})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a member")
	})

	t.Run("success removes member", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "kick2", "CEO", "IC1")
		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_remove_member",
			map[string]any{"room_id": roomID, "agent_id": env.agents["IC1"].ID})
		require.NoError(t, err)
		assert.Equal(t, "removed", res["status"])

		members, err := env.eng.ChatRoomManager.ListMembers(context.Background(), roomID)
		require.NoError(t, err)
		for _, m := range members {
			assert.NotEqual(t, env.agents["IC1"].ID, m.AgentID, "kicked agent must be gone")
		}
	})

	t.Run("repo failure surfaces", func(t *testing.T) {
		s := mcClosedDBServer(t)
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_remove_member",
			map[string]any{"room_id": "r", "agent_id": "b"})
		require.Error(t, err)
	})
}

// ─── corpit_list_members ────────────────────────────────────────────

func TestMcToolListMembers(t *testing.T) {
	t.Run("room context required", func(t *testing.T) {
		env := mcNewEnv(t)
		ag := mcAddAgent(t, env, "fresh6", "Fresh6", "SWE", "IC", "eng")
		_, err := mcCall(t, env.server, &Session{AgentID: ag.ID}, "corpit_list_members", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "room_id is required")
	})

	t.Run("membership enforced", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "mem", "IC1")
		_, err := mcCall(t, env.server, env.mcSession("IC2"), "corpit_list_members",
			map[string]any{"room_id": roomID})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a member")
	})

	t.Run("repo failure surfaces", func(t *testing.T) {
		s := mcClosedDBServer(t)
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_list_members",
			map[string]any{"room_id": "r"})
		require.Error(t, err)
	})

	t.Run("success", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "mem2", "CEO", "IC1")
		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_list_members",
			map[string]any{"room_id": roomID})
		require.NoError(t, err)
		members, ok := res["members"].([]map[string]any)
		require.True(t, ok)
		assert.Len(t, members, 2)
		for _, m := range members {
			assert.NotEmpty(t, m["joined_at"])
		}
	})
}

// ─── corpit_direct_message ──────────────────────────────────────────

func TestMcToolDirectMessage(t *testing.T) {
	t.Run("content required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_direct_message",
			map[string]any{"agent_id": env.agents["IC1"].ID})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "content is required")
	})

	t.Run("target resolution required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_direct_message",
			map[string]any{"content": "hi"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "either agent_id or agent_name")
	})

	t.Run("unknown name", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_direct_message",
			map[string]any{"agent_name": "Nobody", "content": "hi"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no agent found")
	})

	t.Run("success creates dm room and message", func(t *testing.T) {
		env := mcNewEnv(t)
		ceo := env.agents["CEO"]

		rt := agent.NewRuntime(agent.Profile{ID: ceo.ID, Name: ceo.Name}, nil, nil)
		require.NoError(t, env.eng.AgentRegistry.Register(rt))

		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_direct_message",
			map[string]any{"agent_name": "Bob", "content": "ping"})
		require.NoError(t, err)
		assert.NotEmpty(t, res["message_id"])
		assert.NotEmpty(t, res["dm_room_id"])
		assert.Equal(t, "Bob", res["target"])
		assert.True(t, rt.DidSendToolMessage(), "runtime must record the tool message")
	})
}

// ─── corpit_transition_phase ────────────────────────────────────────

func TestMcToolTransitionPhase(t *testing.T) {
	t.Run("both fields required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_transition_phase",
			map[string]any{"room_id": "r"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "room_id and phase are required")
	})

	t.Run("membership enforced", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "phase", "IC1")
		_, err := mcCall(t, env.server, env.mcSession("IC2"), "corpit_transition_phase",
			map[string]any{"room_id": roomID, "phase": "execution"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a member")
	})

	t.Run("success transitions", func(t *testing.T) {
		env := mcNewEnv(t)
		roomID := mcSetupRoom(t, env, "phase2", "CEO")
		res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_transition_phase",
			map[string]any{"room_id": roomID, "phase": "execution"})
		require.NoError(t, err)
		assert.Equal(t, "transitioned", res["status"])
		phase, err := env.eng.ChatRoomManager.GetRoomPhase(context.Background(), roomID)
		require.NoError(t, err)
		assert.Equal(t, "execution", string(phase))
	})

	t.Run("repo failure surfaces", func(t *testing.T) {
		s := mcClosedDBServer(t)
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_transition_phase",
			map[string]any{"room_id": "r", "phase": "review"})
		require.Error(t, err)
	})
}

// ─── requireMembership + resolveAgentID branches ────────────────────

func TestMcRequireMembership(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()
	roomID := mcSetupRoom(t, env, "req", "IC1")

	require.NoError(t, env.server.requireMembership(ctx, roomID, env.agents["IC1"].ID))
	err := env.server.requireMembership(ctx, roomID, env.agents["IC2"].ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a member")

	// ListMembers on a closed db wraps the repo error.
	s := mcClosedDBServer(t)
	err = s.requireMembership(ctx, "r", "a")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "check membership")
}

func TestMcResolveAgentID_RemainingBranches(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()
	sess := env.mcSession("CEO")

	t.Run("no id and no name", func(t *testing.T) {
		_, err := env.server.resolveAgentID(ctx, sess, "", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "either agent_id or agent_name is required")
	})

	t.Run("ambiguous name lists candidates", func(t *testing.T) {
		mcAddAgent(t, env, "drew1", "Drew", "SWE", "IC", "eng")
		mcAddAgent(t, env, "drew2", "Drew", "QA", "IC", "sales")
		_, err := env.server.resolveAgentID(ctx, sess, "", "Drew")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "multiple agents match")
		assert.Contains(t, err.Error(), "please be more specific")
	})

	t.Run("search failure wraps error", func(t *testing.T) {
		s := mcClosedDBServer(t)
		_, err := s.resolveAgentID(ctx, &Session{AgentID: "a"}, "", "Bob")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "search agent by name")
	})
}
