package mcp

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCorpitInviteAgent_RequiresReason(t *testing.T) {
	env := mcNewEnv(t)
	roomID := mcSetupRoom(t, env, "reason-room", "CEO")
	_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
		map[string]any{"room_id": roomID, "agent_id": env.agents["IC1"].ID})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "reason is required")
}

func TestCorpitInviteAgent_HumanRejects(t *testing.T) {
	env := mcNewEnv(t)
	env.eng.EventBus.Subscribe(engine.EventToolApprovalNeeded, func(evt engine.Event) {
		data, ok := evt.Data.(map[string]any)
		if !ok {
			return
		}
		id, _ := data["approval_id"].(string)
		if id != "" {
			_ = env.eng.ToolApproval.Resolve(id, engine.ApprovalResponse{Decision: engine.DecisionDeny})
		}
	})
	roomID := mcSetupRoom(t, env, "reject-room", "CEO")

	res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
		map[string]any{"room_id": roomID, "agent_id": env.agents["IC1"].ID, "reason": "need a reviewer"})
	require.NoError(t, err)
	assert.Equal(t, "rejected", res["status"])

	members, err := env.eng.ChatRoomManager.ListMembers(context.Background(), roomID)
	require.NoError(t, err)
	for _, m := range members {
		assert.NotEqual(t, env.agents["IC1"].ID, m.AgentID, "rejected invite must not change membership")
	}
}

func TestCorpitInviteAgent_ApprovalCarriesRequesterTargetAndReason(t *testing.T) {
	env := mcNewEnv(t)
	var captured map[string]any
	env.eng.EventBus.Subscribe(engine.EventToolApprovalNeeded, func(evt engine.Event) {
		data, ok := evt.Data.(map[string]any)
		if !ok {
			return
		}
		if input, ok := data["input"].(map[string]any); ok {
			captured = input
		}
		id, _ := data["approval_id"].(string)
		_ = env.eng.ToolApproval.Resolve(id, engine.ApprovalResponse{Decision: engine.DecisionAllow})
	})
	roomID := mcSetupRoom(t, env, "ask-room", "CEO")

	_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
		map[string]any{"room_id": roomID, "agent_id": env.agents["IC1"].ID, "reason": "need a reviewer"})
	require.NoError(t, err)
	require.NotNil(t, captured)
	assert.Equal(t, "need a reviewer", captured["reason"])
	assert.Equal(t, env.agents["IC1"].ID, captured["target_id"])
	assert.NotEmpty(t, captured["requested_by"])
	assert.NotEmpty(t, captured["room_name"])
}

func TestParseInviteDecision(t *testing.T) {
	approved, reasoning := parseInviteDecision(`{"decision":"approve","reasoning":"role gap"}`)
	assert.True(t, approved)
	assert.Equal(t, "role gap", reasoning)

	approved, _ = parseInviteDecision(`{"decision":"reject","reasoning":"already covered"}`)
	assert.False(t, approved)

	approved, _ = parseInviteDecision(`Decision: approve the request`)
	assert.True(t, approved)

	approved, _ = parseInviteDecision(`unclear output`)
	assert.False(t, approved, "unparseable output must fail closed")
}

func TestRoomAdminAssignment(t *testing.T) {
	env := mcNewEnv(t)
	roomID := mcSetupRoom(t, env, "admin-room", "CEO")
	ctx := context.Background()

	admin, err := env.eng.ChatRoomManager.AdminAgentFor(ctx, roomID)
	require.NoError(t, err)
	assert.Empty(t, admin, "human is the default admin")

	require.NoError(t, env.eng.ChatRoomManager.SetAdminAgent(ctx, roomID, env.agents["CEO"].ID))
	admin, err = env.eng.ChatRoomManager.AdminAgentFor(ctx, roomID)
	require.NoError(t, err)
	assert.Equal(t, env.agents["CEO"].ID, admin)

	require.NoError(t, env.eng.ChatRoomManager.SetAdminAgent(ctx, roomID, ""))
	admin, err = env.eng.ChatRoomManager.AdminAgentFor(ctx, roomID)
	require.NoError(t, err)
	assert.Empty(t, admin)
}

func TestRosterTools_ReturnRoleLevelAndCapabilities(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()
	roomID := mcSetupRoom(t, env, "roster-room", "CEO")

	corp, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_list_colleagues",
		map[string]any{"department_type": env.depts["eng"].ID})
	require.NoError(t, err)
	agents, ok := corp["agents"].([]map[string]any)
	require.True(t, ok)
	require.NotEmpty(t, agents)
	for _, a := range agents {
		for _, key := range []string{"agent_id", "name", "role", "level", "department", "status", "capabilities"} {
			assert.Contains(t, a, key)
		}
	}

	room, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_list_members",
		map[string]any{"room_id": roomID})
	require.NoError(t, err)
	members, ok := room["members"].([]map[string]any)
	require.True(t, ok)
	require.NotEmpty(t, members)
	for _, m := range members {
		for _, key := range []string{"agent_id", "name", "role", "level", "capabilities", "joined_at"} {
			assert.Contains(t, m, key)
		}
	}
	assert.Equal(t, "roster-room", room["room_name"])

	_ = ctx
}
