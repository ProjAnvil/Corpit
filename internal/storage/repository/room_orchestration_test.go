package repository_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRoomRepo_OrchestrationRoundTrip verifies the new orchestration_mode + config
// columns persist and read back across CreateRoom/GetRoom/ListActiveRooms/etc. (DSN_27 Phase 1).
func TestRoomRepo_OrchestrationRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	room := &repository.ChatRoom{
		CorpID:              corp.ID,
		Name:                "seq-room",
		Purpose:             "sequential test",
		CreatedBy:           "user",
		OrchestrationMode:   "sequential",
		OrchestrationConfig: `{"agent_order":["a","b"],"rounds":1}`,
	}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))

	// GetRoom
	got, err := roomRepo.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, "sequential", got.OrchestrationMode)
	assert.Equal(t, `{"agent_order":["a","b"],"rounds":1}`, got.OrchestrationConfig)

	// ListActiveRooms
	rooms, err := roomRepo.ListActiveRooms(ctx, corp.ID)
	require.NoError(t, err)
	require.Len(t, rooms, 1)
	assert.Equal(t, "sequential", rooms[0].OrchestrationMode)

	// UpdateOrchestration
	require.NoError(t, roomRepo.UpdateOrchestration(ctx, room.ID, "concurrent", `{"x":1}`))
	got2, err := roomRepo.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, "concurrent", got2.OrchestrationMode)
	assert.Equal(t, `{"x":1}`, got2.OrchestrationConfig)
}

// TestRoomRepo_OrchestrationDefault_Freeform verifies unset mode defaults to freeform.
func TestRoomRepo_OrchestrationDefault_Freeform(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C2", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	room := &repository.ChatRoom{
		CorpID:    corp.ID,
		Name:      "plain",
		CreatedBy: "user",
	}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))
	// CreateRoom must coerce empty → freeform
	assert.Equal(t, "freeform", room.OrchestrationMode)

	got, err := roomRepo.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, "freeform", got.OrchestrationMode)
	assert.Equal(t, "", got.OrchestrationConfig)
}

// TestRoomRepo_Orchestration_ListRoomsByAgent verifies ListRoomsByAgent returns the new columns.
func TestRoomRepo_Orchestration_ListRoomsByAgent(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C3", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	ag := &repository.Agent{CorpID: corp.ID, Name: "A", Role: "ic", Level: "IC", Provider: "p", Model: "m", Config: "{}"}
	require.NoError(t, agentRepo.Create(ctx, ag))

	room := &repository.ChatRoom{
		CorpID:            corp.ID,
		Name:              "by-agent",
		CreatedBy:         "user",
		OrchestrationMode: "handoff",
	}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))
	require.NoError(t, roomRepo.AddMember(ctx, room.ID, ag.ID))

	rooms, err := roomRepo.ListRoomsByAgent(ctx, ag.ID)
	require.NoError(t, err)
	require.Len(t, rooms, 1)
	assert.Equal(t, "handoff", rooms[0].OrchestrationMode)
}

// TestRoomRepo_Orchestration_FindByName verifies FindByName returns the new columns.
func TestRoomRepo_Orchestration_FindByName(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C4", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	room := &repository.ChatRoom{
		CorpID:            corp.ID,
		Name:              "findme",
		CreatedBy:         "user",
		OrchestrationMode: "groupchat",
	}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))

	got, err := roomRepo.FindByName(ctx, corp.ID, "findme")
	require.NoError(t, err)
	assert.Equal(t, "groupchat", got.OrchestrationMode)
}

// TestDecisionRecordRepo_ReasonSelectedBy verifies the new reason + selected_by columns.
func TestDecisionRecordRepo_ReasonSelectedBy(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	repo := repository.NewDecisionRecordRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C5", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))
	room := &repository.ChatRoom{CorpID: corp.ID, Name: "dec", CreatedBy: "user"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))

	rec := &repository.DecisionRecord{
		EventID:     "evt-1",
		AgentID:     "agent-1",
		RoomID:      room.ID,
		Decision:    "REPLY",
		FinalAction: "REPLY",
		Reason:      "round_robin idx=2",
		SelectedBy:  "round_robin",
	}
	require.NoError(t, repo.Create(ctx, rec))

	got, err := repo.GetByID(ctx, rec.ID)
	require.NoError(t, err)
	assert.Equal(t, "round_robin idx=2", got.Reason)
	assert.Equal(t, "round_robin", got.SelectedBy)
}
