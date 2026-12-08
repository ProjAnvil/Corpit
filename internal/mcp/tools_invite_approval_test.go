package mcp

import (
	"context"
	"fmt"
	"sync/atomic"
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

func TestCorpitCreateRoom_CreatorBecomesAdmin(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()

	res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_create_room",
		map[string]any{"name": "self-admin-room", "purpose": "work"})
	require.NoError(t, err)
	roomID := res["room_id"].(string)
	assert.Equal(t, env.agents["CEO"].ID, res["admin_agent_id"])

	admin, err := env.eng.ChatRoomManager.AdminAgentFor(ctx, roomID)
	require.NoError(t, err)
	assert.Equal(t, env.agents["CEO"].ID, admin)
}

func TestCorpitInviteAgent_DMPivotsToGroupWithoutHumanApproval(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()
	dm, err := env.eng.ChatRoomManager.FindOrCreateDM(ctx, env.agents["CEO"].ID, "Alice")
	require.NoError(t, err)

	var approvals atomic.Int32
	env.eng.EventBus.Subscribe(engine.EventToolApprovalNeeded, func(evt engine.Event) {
		approvals.Add(1)
	})

	res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
		map[string]any{
			"room_id":         dm.ID,
			"department_type": env.depts["eng"].ID,
			"reason":          "pull every developer into one room",
		})
	require.NoError(t, err)
	assert.Equal(t, "invited", res["status"])
	assert.Equal(t, int32(0), approvals.Load(), "a self-administered group must not raise a human ask card")

	groupID := res["room_id"].(string)
	assert.NotEqual(t, dm.ID, groupID, "a DM must not be turned into a group in place")
	group, err := env.eng.ChatRoomManager.GetRoom(ctx, groupID)
	require.NoError(t, err)
	assert.False(t, group.IsDirect())
	assert.Equal(t, env.agents["CEO"].ID, group.AdminAgentID)

	members, err := env.eng.ChatRoomManager.ListMembers(ctx, groupID)
	require.NoError(t, err)
	assert.Len(t, members, 4, "creator plus the other three engineering agents")
}

func TestCorpitInviteAgent_DMReusesRecentlyCreatedGroup(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()
	dm, err := env.eng.ChatRoomManager.FindOrCreateDM(ctx, env.agents["CEO"].ID, "Alice")
	require.NoError(t, err)

	created, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_create_room",
		map[string]any{"name": "dev-room", "purpose": "engineering"})
	require.NoError(t, err)
	groupID := created["room_id"].(string)

	res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
		map[string]any{
			"room_id":         dm.ID,
			"department_type": env.depts["eng"].ID,
			"reason":          "assemble the engineering team",
		})
	require.NoError(t, err)
	assert.Equal(t, "invited", res["status"])
	assert.Equal(t, groupID, res["room_id"], "the group just opened must be reused, not duplicated")

	var named int
	rooms, err := env.eng.ChatRoomManager.ListActiveRooms(ctx)
	require.NoError(t, err)
	for _, r := range rooms {
		if r.Name == "dev-room" {
			named++
		}
	}
	assert.Equal(t, 1, named)
}

func TestCorpitInviteAgent_CreatedRoomBatchNeedsNoHumanApproval(t *testing.T) {
	env := mcNewEnv(t)

	created, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_create_room",
		map[string]any{"name": "dev-room", "purpose": "engineering"})
	require.NoError(t, err)
	roomID := created["room_id"].(string)

	var approvals atomic.Int32
	env.eng.EventBus.Subscribe(engine.EventToolApprovalNeeded, func(evt engine.Event) {
		approvals.Add(1)
	})

	res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
		map[string]any{
			"room_id":         roomID,
			"department_type": env.depts["eng"].ID,
			"reason":          "assemble the engineering team",
		})
	require.NoError(t, err)
	assert.Equal(t, "invited", res["status"])
	assert.Equal(t, int32(0), approvals.Load())
	assert.Contains(t, res["reasoning"], "self-admin")
}

func TestCorpitInviteAgent_HumanAdminGetsOneBatchCard(t *testing.T) {
	env := mcNewEnv(t)
	roomID := mcSetupRoom(t, env, "human-admin-room", "CEO")

	var captured map[string]any
	var approvals atomic.Int32
	env.eng.EventBus.Subscribe(engine.EventToolApprovalNeeded, func(evt engine.Event) {
		approvals.Add(1)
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

	_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
		map[string]any{
			"room_id":         roomID,
			"department_type": env.depts["eng"].ID,
			"reason":          "assemble the engineering team",
		})
	require.NoError(t, err)
	assert.Equal(t, int32(1), approvals.Load(), "one decision for the whole batch")
	require.NotNil(t, captured)
	assert.Equal(t, 3, captured["target_count"])
	targets, ok := captured["targets"].([]map[string]any)
	require.True(t, ok)
	assert.Len(t, targets, 3)
}

func TestCorpitInviteAgent_BatchLimit(t *testing.T) {
	env := mcNewEnv(t)
	roomID := mcSetupRoom(t, env, "limit-room", "CEO")

	ids := make([]string, 0, maxInviteBatch+1)
	for i := 0; i <= maxInviteBatch; i++ {
		ag := mcAddAgent(t, env, fmt.Sprintf("bulk%d", i), fmt.Sprintf("Bulk%d", i), "SWE", "IC", "eng")
		ids = append(ids, ag.ID)
	}
	_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
		map[string]any{"room_id": roomID, "agent_ids": ids, "reason": "too many"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds the limit")
}

func TestCorpitInviteAgent_RejectsMixedTargetSources(t *testing.T) {
	env := mcNewEnv(t)
	roomID := mcSetupRoom(t, env, "mixed-room", "CEO")
	_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
		map[string]any{
			"room_id":         roomID,
			"agent_id":        env.agents["IC1"].ID,
			"department_type": env.depts["eng"].ID,
			"reason":          "ambiguous",
		})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "specify exactly one")
}

func TestCorpitInviteAgent_ICCannotBatchAcrossDepartments(t *testing.T) {
	env := mcNewEnv(t)
	roomID := mcSetupRoom(t, env, "ic-dept-room", "IC1")
	_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_invite_agent",
		map[string]any{
			"room_id":         roomID,
			"department_type": env.depts["sales"].ID,
			"reason":          "wrong department",
		})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "same department")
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
