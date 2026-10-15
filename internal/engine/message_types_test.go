package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- MarshalMeta / Parse roundtrip tests ---

func TestTaskMessageMeta_Roundtrip(t *testing.T) {
	meta := engine.TaskMessageMeta{
		TaskID:   "task-123",
		Action:   "progress",
		Priority: 3,
		Status:   "in_progress",
	}
	raw := engine.MarshalMeta(meta)
	assert.NotEmpty(t, raw)
	assert.NotEqual(t, "{}", raw)

	parsed, err := engine.ParseTaskMeta(raw)
	require.NoError(t, err)
	assert.Equal(t, "task-123", parsed.TaskID)
	assert.Equal(t, "progress", parsed.Action)
	assert.Equal(t, 3, parsed.Priority)
	assert.Equal(t, "in_progress", parsed.Status)
}

func TestDecisionMessageMeta_Roundtrip(t *testing.T) {
	meta := engine.DecisionMessageMeta{
		DecisionID: "dec-456",
		Action:     "proposed",
		Voters:     []string{"alice", "bob"},
		Outcome:    "pending",
	}
	raw := engine.MarshalMeta(meta)

	parsed, err := engine.ParseDecisionMeta(raw)
	require.NoError(t, err)
	assert.Equal(t, "dec-456", parsed.DecisionID)
	assert.Equal(t, "proposed", parsed.Action)
	assert.Equal(t, []string{"alice", "bob"}, parsed.Voters)
	assert.Equal(t, "pending", parsed.Outcome)
}

func TestArtifactMessageMeta_Roundtrip(t *testing.T) {
	meta := engine.ArtifactMessageMeta{
		ArtifactID: "art-789",
		TaskID:     "task-123",
		Type:       "code",
		Name:       "main.go",
		Version:    2,
	}
	raw := engine.MarshalMeta(meta)

	parsed, err := engine.ParseArtifactMeta(raw)
	require.NoError(t, err)
	assert.Equal(t, "art-789", parsed.ArtifactID)
	assert.Equal(t, "task-123", parsed.TaskID)
	assert.Equal(t, "code", parsed.Type)
	assert.Equal(t, "main.go", parsed.Name)
	assert.Equal(t, 2, parsed.Version)
}

func TestParseMeta_EmptyString(t *testing.T) {
	_, err := engine.ParseTaskMeta("")
	assert.Error(t, err)

	_, err = engine.ParseDecisionMeta("")
	assert.Error(t, err)

	_, err = engine.ParseArtifactMeta("")
	assert.Error(t, err)
}

func TestParseMeta_InvalidJSON(t *testing.T) {
	_, err := engine.ParseTaskMeta("{bad json")
	assert.Error(t, err)

	_, err = engine.ParseDecisionMeta("not json")
	assert.Error(t, err)

	_, err = engine.ParseArtifactMeta("[1,2,3]")
	assert.Error(t, err)
}

// --- MessageTypeBoost tests ---

func TestMessageTypeBoost_TaskAssigned(t *testing.T) {
	boost := engine.MessageTypeBoost(repository.MessageTypeTask, "engineer", true)
	assert.InDelta(t, 0.3, boost, 0.001, "assigned agent should get strong boost")
}

func TestMessageTypeBoost_TaskNotAssigned(t *testing.T) {
	boost := engine.MessageTypeBoost(repository.MessageTypeTask, "engineer", false)
	assert.InDelta(t, 0.0, boost, 0.001, "unassigned agent gets no boost for task messages")
}

func TestMessageTypeBoost_Decision(t *testing.T) {
	boost := engine.MessageTypeBoost(repository.MessageTypeDecision, "architect", false)
	assert.InDelta(t, 0.2, boost, 0.001)

	boost = engine.MessageTypeBoost(repository.MessageTypeDecision, "engineer", false)
	assert.InDelta(t, 0.2, boost, 0.001, "all roles get decision boost")
}

func TestMessageTypeBoost_ArtifactReviewer(t *testing.T) {
	boost := engine.MessageTypeBoost(repository.MessageTypeArtifact, "architect", false)
	assert.InDelta(t, 0.2, boost, 0.001, "architect should get artifact boost")

	boost = engine.MessageTypeBoost(repository.MessageTypeArtifact, "cto", false)
	assert.InDelta(t, 0.2, boost, 0.001, "cto should get artifact boost")
}

func TestMessageTypeBoost_ArtifactNonReviewer(t *testing.T) {
	boost := engine.MessageTypeBoost(repository.MessageTypeArtifact, "designer", false)
	assert.InDelta(t, 0.0, boost, 0.001, "non-reviewer gets no artifact boost")
}

func TestMessageTypeBoost_TextMessage(t *testing.T) {
	boost := engine.MessageTypeBoost(repository.MessageTypeText, "engineer", false)
	assert.InDelta(t, 0.0, boost, 0.001, "text messages get no boost")
}

// --- Send*Message integration tests ---

func setupMessageTypesTestDB(t *testing.T) (*engine.ChatRoomManager, *engine.EventBus, string) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))

	agentRepo := repository.NewAgentRepo(db.DB)
	ag := &repository.Agent{
		CorpID: corp.ID, Name: "Alice", Role: "engineer",
		Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
	}
	require.NoError(t, agentRepo.Create(context.Background(), ag))

	eventBus := engine.NewEventBus()
	mgr := engine.NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		agentRepo,
		eventBus,
		corp.ID,
	)

	ctx := context.Background()
	room, err := mgr.CreateRoom(ctx, "test-room", "testing", "system")
	require.NoError(t, err)
	require.NoError(t, mgr.JoinRoom(ctx, room.ID, ag.ID))

	return mgr, eventBus, room.ID
}

func TestSendTaskMessage(t *testing.T) {
	mgr, eventBus, roomID := setupMessageTypesTestDB(t)
	ctx := context.Background()

	var receivedEvent engine.Event
	eventBus.Subscribe(engine.EventRoomMessage, func(e engine.Event) {
		receivedEvent = e
	})

	meta := engine.TaskMessageMeta{TaskID: "task-1", Action: "progress"}
	msg, err := mgr.SendTaskMessage(ctx, roomID, "agent-1", "progress update", meta)
	require.NoError(t, err)

	assert.Equal(t, repository.MessageTypeTask, msg.Type)
	assert.Contains(t, msg.Metadata, "task-1")
	assert.Equal(t, "progress update", msg.Content)

	// Verify event published
	assert.Equal(t, engine.EventRoomMessage, receivedEvent.Type)
	assert.Equal(t, roomID, receivedEvent.RoomID)

	// Verify metadata can be parsed back
	parsed, err := engine.ParseTaskMeta(msg.Metadata)
	require.NoError(t, err)
	assert.Equal(t, "task-1", parsed.TaskID)
	assert.Equal(t, "progress", parsed.Action)
}

func TestSendDecisionMessage(t *testing.T) {
	mgr, _, roomID := setupMessageTypesTestDB(t)
	ctx := context.Background()

	meta := engine.DecisionMessageMeta{
		DecisionID: "dec-1",
		Action:     "proposed",
		Voters:     []string{"alice", "bob"},
	}
	msg, err := mgr.SendDecisionMessage(ctx, roomID, "agent-1", "Should we use Go?", meta)
	require.NoError(t, err)

	assert.Equal(t, repository.MessageTypeDecision, msg.Type)
	assert.Contains(t, msg.Metadata, "dec-1")

	parsed, err := engine.ParseDecisionMeta(msg.Metadata)
	require.NoError(t, err)
	assert.Equal(t, "dec-1", parsed.DecisionID)
	assert.Equal(t, []string{"alice", "bob"}, parsed.Voters)
}

func TestSendArtifactMessage(t *testing.T) {
	mgr, _, roomID := setupMessageTypesTestDB(t)
	ctx := context.Background()

	meta := engine.ArtifactMessageMeta{
		ArtifactID: "art-1",
		TaskID:     "task-1",
		Type:       "code",
		Name:       "main.go",
	}
	msg, err := mgr.SendArtifactMessage(ctx, roomID, "agent-1", "New artifact: main.go", meta)
	require.NoError(t, err)

	assert.Equal(t, repository.MessageTypeArtifact, msg.Type)

	parsed, err := engine.ParseArtifactMeta(msg.Metadata)
	require.NoError(t, err)
	assert.Equal(t, "art-1", parsed.ArtifactID)
	assert.Equal(t, "code", parsed.Type)
	assert.Equal(t, "main.go", parsed.Name)
}

func TestSendTaskMessage_StoredInRoom(t *testing.T) {
	mgr, _, roomID := setupMessageTypesTestDB(t)
	ctx := context.Background()

	meta := engine.TaskMessageMeta{TaskID: "task-1", Action: "assigned"}
	_, err := mgr.SendTaskMessage(ctx, roomID, "agent-1", "task assigned", meta)
	require.NoError(t, err)

	// Retrieve messages from room
	msgs, err := mgr.GetMessages(ctx, roomID, 50)
	require.NoError(t, err)

	// Find our task message (room may contain system messages from JoinRoom)
	var taskMsg *repository.Message
	for _, m := range msgs {
		if m.Type == repository.MessageTypeTask {
			taskMsg = m
			break
		}
	}
	require.NotNil(t, taskMsg, "task message should be stored in room")
	assert.Equal(t, "task assigned", taskMsg.Content)
}
