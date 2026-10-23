package repository_test

// Batch 2 of coverage tests (rc prefix): decision_record_repo query variants
// (List/CountByDecision/ListByAgent/ListByEvent/filters) and the room_repo
// phase/read-tracking helpers that had no tests before.

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rcSeedDecision inserts a decision record with explicit values and returns its ID.
func rcSeedDecision(t *testing.T, repo *repository.DecisionRecordRepo, eventID, agentID, roomID, decision string, scores float64) string {
	t.Helper()
	rec := &repository.DecisionRecord{
		EventID:        eventID,
		AgentID:        agentID,
		RoomID:         roomID,
		GraphScore:     scores,
		SemanticScore:  scores,
		TopicScore:     scores,
		CompositeScore: scores,
		Decision:       decision,
		FinalAction:    "REPLY",
		Reasoning:      "r",
		Reason:         "perception",
		SelectedBy:     "graph",
	}
	require.NoError(t, repo.Create(context.Background(), rec))
	return rec.ID
}

func TestRCDecisionRecordRepo_List(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewDecisionRecordRepo(db.DB)
	ctx := context.Background()

	rcSeedDecision(t, repo, "e1", "a1", "r1", "REPLY_NOW", 0.9)
	rcSeedDecision(t, repo, "e2", "a2", "r1", "SILENCE", 0.1)
	rcSeedDecision(t, repo, "e3", "a1", "r2", "CONSIDER", 0.5)

	// No filters, explicit limit smaller than the result set.
	recs, err := repo.List(ctx, repository.DecisionRecordFilters{}, 2, "")
	require.NoError(t, err)
	assert.Len(t, recs, 2)

	// limit <= 0 falls back to the default of 50 — all 3 come back.
	recs, err = repo.List(ctx, repository.DecisionRecordFilters{}, 0, "")
	require.NoError(t, err)
	assert.Len(t, recs, 3)

	// Cursor pagination: id < cursor keeps only the records older than it.
	first := recs[0] // List orders by id DESC, so recs[0] has the largest id
	paged, err := repo.List(ctx, repository.DecisionRecordFilters{}, 10, first.ID)
	require.NoError(t, err)
	assert.Len(t, paged, 2)
	for _, r := range paged {
		assert.NotEqual(t, first.ID, r.ID)
	}

	// Combined filters: agent + room + decision all narrow.
	recs, err = repo.List(ctx, repository.DecisionRecordFilters{AgentID: "a1", RoomID: "r1", Decision: "REPLY_NOW"}, 10, "")
	require.NoError(t, err)
	require.Len(t, recs, 1)
	assert.Equal(t, "a1", recs[0].AgentID)
	assert.Equal(t, "r1", recs[0].RoomID)

	// Date window filters: pin created_at deterministically.
	fixed := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)
	_, err = db.Exec(`UPDATE decision_records SET created_at = ?`, fixed.Format(time.RFC3339))
	require.NoError(t, err)

	inWindow, err := repo.List(ctx, repository.DecisionRecordFilters{
		DateFrom: new(fixed.Add(-time.Hour)),
		DateTo:   new(fixed.Add(time.Hour)),
	}, 10, "")
	require.NoError(t, err)
	assert.Len(t, inWindow, 3)

	outWindow, err := repo.List(ctx, repository.DecisionRecordFilters{
		DateFrom: new(fixed.Add(time.Hour)),
	}, 10, "")
	require.NoError(t, err)
	assert.Empty(t, outWindow)
}

// ptrTime boxes a time for the DateFrom/DateTo filters.
//
//go:fix inline
func ptrTime(t time.Time) *time.Time { return new(t) }

func TestRCDecisionRecordRepo_CountByDecision(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewDecisionRecordRepo(db.DB)
	ctx := context.Background()

	rcSeedDecision(t, repo, "e1", "a1", "r1", "REPLY_NOW", 0.9)
	rcSeedDecision(t, repo, "e2", "a1", "r1", "REPLY_NOW", 0.9)
	rcSeedDecision(t, repo, "e3", "a2", "r1", "CONSIDER", 0.5)
	rcSeedDecision(t, repo, "e4", "a2", "r2", "SILENCE", 0.1)

	stats, err := repo.CountByDecision(ctx, repository.DecisionRecordFilters{})
	require.NoError(t, err)
	assert.Equal(t, 4, stats.Total)
	assert.Equal(t, 2, stats.ReplyNow)
	assert.Equal(t, 1, stats.Consider)
	assert.Equal(t, 1, stats.Silence)
	assert.Equal(t, map[string]int{"REPLY_NOW": 2, "CONSIDER": 1, "SILENCE": 1}, stats.ByDecision)

	// With a filter the aggregates shrink accordingly.
	stats, err = repo.CountByDecision(ctx, repository.DecisionRecordFilters{AgentID: "a1"})
	require.NoError(t, err)
	assert.Equal(t, 2, stats.Total)
	assert.Equal(t, 2, stats.ReplyNow)
	assert.Zero(t, stats.Consider)
}

func TestRCDecisionRecordRepo_ListByAgentAndEvent(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewDecisionRecordRepo(db.DB)
	ctx := context.Background()

	idA1 := rcSeedDecision(t, repo, "e1", "a1", "r1", "REPLY_NOW", 0.9)
	rcSeedDecision(t, repo, "e2", "a1", "r1", "SILENCE", 0.1)
	rcSeedDecision(t, repo, "e3", "a2", "r1", "CONSIDER", 0.5)

	// Default limit (<= 0 → 50) returns everything for the agent.
	recs, err := repo.ListByAgent(ctx, "a1", 0)
	require.NoError(t, err)
	assert.Len(t, recs, 2)
	for _, r := range recs {
		assert.Equal(t, "a1", r.AgentID)
	}

	// Explicit limit truncates.
	recs, err = repo.ListByAgent(ctx, "a1", 1)
	require.NoError(t, err)
	assert.Len(t, recs, 1)

	// ListByEvent returns every agent's decision for one trigger event.
	ev, err := repo.ListByEvent(ctx, "e2")
	require.NoError(t, err)
	require.Len(t, ev, 1)
	assert.Equal(t, "SILENCE", ev[0].Decision)

	// GetByID round-trips the seeded record including audit columns.
	got, err := repo.GetByID(ctx, idA1)
	require.NoError(t, err)
	assert.Equal(t, "perception", got.Reason)
	assert.Equal(t, "graph", got.SelectedBy)
	assert.InDelta(t, 0.9, got.CompositeScore, 1e-9)
	assert.False(t, got.CreatedAt.IsZero())

	// GetByID miss errors.
	_, err = repo.GetByID(ctx, "missing")
	require.Error(t, err)
}

func TestRCDecisionRecordRepo_ClosedDB(t *testing.T) {
	db := rcClosedDB(t)
	repo := repository.NewDecisionRecordRepo(db.DB)
	ctx := context.Background()

	require.Error(t, repo.Create(ctx, &repository.DecisionRecord{EventID: "e", AgentID: "a", RoomID: "r", Decision: "SILENCE"}))
	_, err := repo.GetByID(ctx, "x")
	require.Error(t, err)
	_, err = repo.List(ctx, repository.DecisionRecordFilters{}, 10, "")
	require.Error(t, err)
	_, err = repo.List(ctx, repository.DecisionRecordFilters{AgentID: "a"}, 10, "cur")
	require.Error(t, err)
	_, err = repo.CountByDecision(ctx, repository.DecisionRecordFilters{})
	require.Error(t, err)
	_, err = repo.ListByAgent(ctx, "a", 5)
	require.Error(t, err)
	_, err = repo.ListByRoom(ctx, "r", 5)
	require.Error(t, err)
	_, err = repo.ListByEvent(ctx, "e")
	require.Error(t, err)
}

// rcCreateCorp inserts a corp row and returns its ID (chatrooms FK requires it).
func rcCreateCorp(t *testing.T, db *storage.DB) string {
	t.Helper()
	corp := &repository.Corp{Name: "RC", Mission: "M", Config: "{}"}
	require.NoError(t, repository.NewCorpRepo(db.DB).Create(context.Background(), corp))
	return corp.ID
}

func TestRCRoomRepo_Phases(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()
	corpID := rcCreateCorp(t, db)

	room := &repository.ChatRoom{CorpID: corpID, Name: "R"}
	require.NoError(t, repo.CreateRoom(ctx, room))
	assert.Equal(t, repository.RoomPhasePlanning, room.Phase, "CreateRoom defaults the phase to planning")
	assert.Equal(t, repository.RoomTypeGroup, room.RoomType)
	assert.False(t, room.IsDirect(), "a group room is not direct")

	// Before any recorded phase entry, GetPhaseEnteredAt falls back to CreatedAt.
	entered, err := repo.GetPhaseEnteredAt(ctx, room.ID)
	require.NoError(t, err)
	got, err := repo.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.WithinDuration(t, got.CreatedAt, entered, 2*time.Second)

	// UpdatePhase persists and records the in-memory entry time.
	before := time.Now().Add(-time.Minute)
	require.NoError(t, repo.UpdatePhase(ctx, room.ID, repository.RoomPhaseExecution))
	got, err = repo.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhaseExecution, got.Phase)

	entered, err = repo.GetPhaseEnteredAt(ctx, room.ID)
	require.NoError(t, err)
	assert.True(t, entered.After(before), "phase entry must be recorded at update time, not CreatedAt")

	// RecordPhaseEntry is also callable directly.
	custom := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	repo.RecordPhaseEntry(room.ID, custom)
	entered, err = repo.GetPhaseEnteredAt(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, custom, entered)

	// UpdateRoomType flips IsDirect.
	require.NoError(t, repo.UpdateRoomType(ctx, room.ID, repository.RoomTypeDirect))
	got, err = repo.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.True(t, got.IsDirect())
}

func TestRCRoomRepo_ReadTracking(t *testing.T) {
	db := setupTestDB(t)
	roomRepo := repository.NewRoomRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	ctx := context.Background()
	corpID := rcCreateCorp(t, db)

	room := &repository.ChatRoom{CorpID: corpID, Name: "R"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))

	for i := range 3 {
		require.NoError(t, msgRepo.Create(ctx, &repository.Message{
			RoomID: room.ID, SenderID: "u1", Content: "m" + string(rune('0'+i)),
		}))
	}
	// Pin the first three messages into the past (timestamps are second-granular
	// CURRENT_TIMESTAMPs, so relative assertions would be flaky within 1s).
	_, err := db.Exec(`UPDATE messages SET created_at = '2024-01-01 00:00:00' WHERE room_id = ?`, room.ID)
	require.NoError(t, err)

	// Never read: all messages are unread.
	n, err := roomRepo.UnreadCount(ctx, room.ID, "user")
	require.NoError(t, err)
	assert.Equal(t, 3, n)

	// UnreadCounts with an empty room list short-circuits to an empty map.
	m, err := roomRepo.UnreadCounts(ctx, nil, "user")
	require.NoError(t, err)
	assert.Empty(t, m)

	// MarkRead (last_read_at = now) clears the unread count for that user.
	require.NoError(t, roomRepo.MarkRead(ctx, room.ID, "user"))
	n, err = roomRepo.UnreadCount(ctx, room.ID, "user")
	require.NoError(t, err)
	assert.Zero(t, n)

	// Messages dated after the read mark become unread again.
	late := &repository.Message{RoomID: room.ID, SenderID: "u1", Content: "late"}
	require.NoError(t, msgRepo.Create(ctx, late))
	_, err = db.Exec(`UPDATE messages SET created_at = '2030-01-01 00:00:00' WHERE id = ?`, late.ID)
	require.NoError(t, err)
	n, err = roomRepo.UnreadCount(ctx, room.ID, "user")
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	// Read state is per user: "other" has never read anything.
	nOther, err := roomRepo.UnreadCount(ctx, room.ID, "other")
	require.NoError(t, err)
	assert.Equal(t, 4, nOther)

	// UnreadCounts aggregates across rooms; unread rooms are simply absent.
	room2 := &repository.ChatRoom{CorpID: corpID, Name: "R2"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room2))
	future2 := &repository.Message{RoomID: room2.ID, SenderID: "u1", Content: "x"}
	require.NoError(t, msgRepo.Create(ctx, future2))
	_, err = db.Exec(`UPDATE messages SET created_at = '2030-01-01 00:00:00' WHERE id = ?`, future2.ID)
	require.NoError(t, err)

	m, err = roomRepo.UnreadCounts(ctx, []string{room.ID, room2.ID, "ghost-room"}, "other")
	require.NoError(t, err)
	assert.Equal(t, map[string]int{room.ID: 4, room2.ID: 1}, m)

	m, err = roomRepo.UnreadCounts(ctx, []string{room.ID, room2.ID}, "user")
	require.NoError(t, err)
	assert.Equal(t, map[string]int{room.ID: 1, room2.ID: 1}, m, "user has read only the 2024 messages; both future-dated messages stay unread")
}

func TestRCRoomRepo_ClosedDB(t *testing.T) {
	db := rcClosedDB(t)
	repo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	room := &repository.ChatRoom{CorpID: "c", Name: "n"}
	require.Error(t, repo.CreateRoom(ctx, room))
	_, err := repo.GetRoom(ctx, "x")
	require.Error(t, err)
	_, err = repo.ListActiveRooms(ctx, "c")
	require.Error(t, err)
	_, err = repo.ListAllRooms(ctx, "c")
	require.Error(t, err)
	require.Error(t, repo.ArchiveRoom(ctx, "x"))
	require.Error(t, repo.AddMember(ctx, "r", "a"))
	require.Error(t, repo.RemoveMember(ctx, "r", "a"))
	_, err = repo.ListMembers(ctx, "r")
	require.Error(t, err)
	_, err = repo.IsMember(ctx, "r", "a")
	require.Error(t, err)
	_, err = repo.ListRoomsByAgent(ctx, "a")
	require.Error(t, err)
	_, err = repo.FindByName(ctx, "c", "n")
	require.Error(t, err)
	require.Error(t, repo.UpdatePhase(ctx, "r", repository.RoomPhaseReview))
	_, err = repo.GetPhaseEnteredAt(ctx, "r")
	require.Error(t, err)
	require.Error(t, repo.UpdateRoomType(ctx, "r", repository.RoomTypeDirect))
	require.Error(t, repo.UpdateOrchestration(ctx, "r", "m", "{}"))
	require.Error(t, repo.MarkRead(ctx, "r", "u"))
	_, err = repo.UnreadCount(ctx, "r", "u")
	require.Error(t, err)
	_, err = repo.UnreadCounts(ctx, []string{"r"}, "u")
	require.Error(t, err)
}
