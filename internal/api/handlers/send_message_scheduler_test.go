package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// TestSendMessage_SequentialRoomFallback_StartsOrchestrationScheduler verifies
// the R5 fix: when a sequential-mode room has lost its scheduler (e.g. after a
// server restart), the SendMessage fallback must dispatch through
// EnsureSchedulerForRoom and restore an OrchestrationScheduler — not the legacy
// EventDriven freeform fan-out, which would silently break the sequential chain
// (DSN_27 §4.7 / R5).
func TestSendMessage_SequentialRoomFallback_StartsOrchestrationScheduler(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()

	// Build a sequential room directly via the manager so no scheduler is
	// auto-started; this isolates the SendMessage fallback path.
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), DeptID: dept.ID,
		Name: "Seq", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "seq-room", "test", ag.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))
	require.NoError(t, env.eng.PersistRoomOrchestration(ctx, &repository.ChatRoom{
		ID: room.ID, OrchestrationMode: string(engine.ModeSequential),
	}))

	// Pre-condition: no scheduler running yet.
	require.False(t, env.eng.IsSchedulerRunning(room.ID),
		"test setup: room must start without a scheduler")

	body := `{"sender_id":"user","content":"trigger","type":"text"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/messages", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	// R5 invariant: orchestration mode room → OrchestrationScheduler (not EventDriven).
	assert.True(t, env.eng.IsSchedulerRunning(room.ID),
		"SendMessage fallback must start a scheduler for the room")
	assert.Equal(t, engine.SchedKindOrchestration, env.eng.SchedulerKindRunning(room.ID),
		"sequential room fallback must restore OrchestrationScheduler, not EventDriven")
}

// TestSendMessage_OrchestrationModes_AllRouteToOrchestrationScheduler is the
// table-driven companion covering concurrent / handoff / groupchat in addition
// to the dedicated sequential case above. All four non-freeform modes must
// dispatch to OrchestrationScheduler on fallback (DSN_27 R5 acceptance).
func TestSendMessage_OrchestrationModes_AllRouteToOrchestrationScheduler(t *testing.T) {
	modes := []string{
		string(engine.ModeSequential),
		string(engine.ModeConcurrent),
		string(engine.ModeHandoff),
		string(engine.ModeGroupChat),
	}
	for _, m := range modes {
		t.Run(m, func(t *testing.T) {
			env := setupEnv(t)
			ctx := context.Background()

			dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
			require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
			ag := &repository.Agent{
				CorpID: env.eng.CorpID(), DeptID: dept.ID,
				Name: "A", Role: "Dev", Level: "IC",
				Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
			}
			require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
			room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "r-"+m, "test", ag.ID)
			require.NoError(t, err)
			require.NoError(t, env.eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))
			require.NoError(t, env.eng.PersistRoomOrchestration(ctx, &repository.ChatRoom{
				ID: room.ID, OrchestrationMode: m,
			}))
			require.False(t, env.eng.IsSchedulerRunning(room.ID),
				"test setup: room must start without a scheduler")

			body := `{"sender_id":"user","content":"trigger","type":"text"}`
			resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/messages", body)
			require.Equal(t, http.StatusCreated, resp.StatusCode)

			assert.True(t, env.eng.IsSchedulerRunning(room.ID))
			assert.Equal(t, engine.SchedKindOrchestration, env.eng.SchedulerKindRunning(room.ID),
				"mode %s room must restore OrchestrationScheduler on fallback", m)
		})
	}
}

// TestSendMessage_DMRoom_Fallback_AutoChat locks in the preserved behaviour:
// DM rooms must still fall back to AutoChat (not EventDriven / Orchestration)
// even when the orchestration_mode column says sequential — DM is exempt.
func TestSendMessage_DMRoom_Fallback_AutoChat(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()

	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), DeptID: dept.ID,
		Name: "DM", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "dm-room", "direct:alice", ag.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))
	require.NoError(t, env.eng.ChatRoomManager.SetRoomType(ctx, room.ID, repository.RoomTypeDirect))
	// Even with sequential in the mode column, DM must override to AutoChat.
	require.NoError(t, env.eng.PersistRoomOrchestration(ctx, &repository.ChatRoom{
		ID: room.ID, OrchestrationMode: string(engine.ModeSequential),
	}))

	require.False(t, env.eng.IsSchedulerRunning(room.ID),
		"test setup: room must start without a scheduler")

	body := `{"sender_id":"user","content":"hi","type":"text"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/messages", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	assert.True(t, env.eng.IsSchedulerRunning(room.ID))
	assert.Equal(t, engine.SchedKindAutoChat, env.eng.SchedulerKindRunning(room.ID),
		"DM rooms must fall back to AutoChat even when mode column says sequential")
}

// TestSendMessage_FreeformRoom_Fallback_EventDriven locks in the preserved
// behaviour for freeform rooms: the SendMessage fallback still selects
// EventDriven (the pre-fix default for non-DM rooms). DSN_27 §4.7 calls out
// that freeform precise recovery (auto vs event_driven) is a one-period
// tradeoff; this test pins the chosen tradeoff so future refactors don't
// silently regress it.
func TestSendMessage_FreeformRoom_Fallback_EventDriven(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()

	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), DeptID: dept.ID,
		Name: "Free", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "free-room", "test", ag.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))
	// mode=freeform is the default — no PersistRoomOrchestration call needed.

	require.False(t, env.eng.IsSchedulerRunning(room.ID),
		"test setup: room must start without a scheduler")

	body := `{"sender_id":"user","content":"hi","type":"text"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/messages", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	assert.True(t, env.eng.IsSchedulerRunning(room.ID))
	assert.Equal(t, engine.SchedKindEventDriven, env.eng.SchedulerKindRunning(room.ID),
		"freeform room fallback must preserve the pre-fix EventDriven behaviour")
}
