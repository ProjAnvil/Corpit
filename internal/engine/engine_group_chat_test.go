package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupGroupChatEngine creates a fully initialized Engine for group chat tests.
func setupGroupChatEngine(t *testing.T) (*engine.Engine, *repository.Corp, *storage.DB) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	eng := engine.NewEngine(cfg, db.DB, db.DB)

	// Create a corp
	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing group chat", Config: "{}"}
	require.NoError(t, eng.CorpManager.CreateCorpRecord(context.Background(), corp))

	// Initialize the engine components manually (instead of Start which needs full agent boot)
	eng.SetCorpInfo(corp.Name, corp.Mission)
	eng.SetCorpID(corp.ID)
	eng.InitManagers()

	return eng, corp, db
}

// registerGroupChatAgent creates an agent in DB and registers it with a mock provider.
func registerGroupChatAgent(t *testing.T, eng *engine.Engine, db *storage.DB, corpID, name, role, level, response string) *repository.Agent {
	t.Helper()
	agentRepo := repository.NewAgentRepo(db.DB)
	ag := &repository.Agent{
		CorpID:   corpID,
		Name:     name,
		Role:     role,
		Level:    level,
		Provider: "mock",
		Model:    "test",
		Config:   "{}",
	}
	require.NoError(t, agentRepo.Create(context.Background(), ag))

	prov := newMockProvider(response)
	rt := agent.NewRuntime(agent.Profile{
		ID:    ag.ID,
		Name:  name,
		Role:  role,
		Level: agent.OrgLevel(level),
	}, prov, nil)
	require.NoError(t, eng.AgentRegistry.Register(rt))
	return ag
}

// --- StartGroupChat tests ---

func TestEngine_StartGroupChat_Success(t *testing.T) {
	eng, corp, db := setupGroupChatEngine(t)
	ctx := context.Background()
	defer eng.Stop()

	ag1 := registerGroupChatAgent(t, eng, db, corp.ID, "Alice", "CEO", "CEO", "Hello team")
	ag2 := registerGroupChatAgent(t, eng, db, corp.ID, "Bob", "CTO", "VP", "Hi Alice")

	room, err := eng.StartGroupChat(ctx, "dev-planning", "Plan the new feature", []string{ag1.ID, ag2.ID})
	require.NoError(t, err)
	assert.NotNil(t, room)
	assert.NotEmpty(t, room.ID)
	assert.Equal(t, "dev-planning", room.Name)
	assert.Equal(t, "Plan the new feature", room.Purpose)
	assert.Equal(t, "active", room.Status)

	// Both agents should be members
	members, err := eng.ChatRoomManager.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 2)

	// Scheduler should be running
	assert.True(t, eng.IsSchedulerRunning(room.ID))

	// There should be system messages (join notifications + welcome)
	msgs, err := eng.ChatRoomManager.GetMessages(ctx, room.ID, 50)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(msgs), 3) // 2 join messages + 1 welcome
}

func TestEngine_StartGroupChat_NoAgents(t *testing.T) {
	eng, _, _ := setupGroupChatEngine(t)
	ctx := context.Background()
	defer eng.Stop()

	_, err := eng.StartGroupChat(ctx, "empty", "No agents", nil)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "at least one agent")
}

func TestEngine_StartGroupChat_EmptyAgents(t *testing.T) {
	eng, _, _ := setupGroupChatEngine(t)
	ctx := context.Background()
	defer eng.Stop()

	_, err := eng.StartGroupChat(ctx, "empty", "No agents", []string{})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "at least one agent")
}

func TestEngine_StartGroupChat_SingleAgent(t *testing.T) {
	eng, corp, db := setupGroupChatEngine(t)
	ctx := context.Background()
	defer eng.Stop()

	ag := registerGroupChatAgent(t, eng, db, corp.ID, "Alice", "CEO", "CEO", "Solo chat")

	room, err := eng.StartGroupChat(ctx, "solo", "Single agent room", []string{ag.ID})
	require.NoError(t, err)
	assert.NotNil(t, room)

	members, err := eng.ChatRoomManager.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)
	assert.True(t, eng.IsSchedulerRunning(room.ID))
}

func TestEngine_StartGroupChat_WelcomeMessage(t *testing.T) {
	eng, corp, db := setupGroupChatEngine(t)
	ctx := context.Background()
	defer eng.Stop()

	ag1 := registerGroupChatAgent(t, eng, db, corp.ID, "Alice", "CEO", "CEO", "Hi")

	room, err := eng.StartGroupChat(ctx, "test-room", "Test purpose", []string{ag1.ID})
	require.NoError(t, err)

	msgs, err := eng.ChatRoomManager.GetMessages(ctx, room.ID, 50)
	require.NoError(t, err)

	// Find the welcome system message
	var found bool
	for _, msg := range msgs {
		if msg.SenderID == "system" && msg.Type == repository.MessageTypeSystem {
			if msg.Content == "Group chat 'test-room' started. Purpose: Test purpose" {
				found = true
				break
			}
		}
	}
	assert.True(t, found, "welcome system message should be present")
}

// --- IsSchedulerRunning tests ---

func TestEngine_IsSchedulerRunning_NotRunning(t *testing.T) {
	eng, _, _ := setupGroupChatEngine(t)
	defer eng.Stop()
	assert.False(t, eng.IsSchedulerRunning("nonexistent-room"))
}

func TestEngine_IsSchedulerRunning_AfterStart(t *testing.T) {
	eng, corp, db := setupGroupChatEngine(t)
	ctx := context.Background()
	defer eng.Stop()

	ag := registerGroupChatAgent(t, eng, db, corp.ID, "Alice", "CEO", "CEO", "Hi")
	room, err := eng.StartGroupChat(ctx, "test", "Test", []string{ag.ID})
	require.NoError(t, err)

	assert.True(t, eng.IsSchedulerRunning(room.ID))
}

func TestEngine_IsSchedulerRunning_AfterStop(t *testing.T) {
	eng, corp, db := setupGroupChatEngine(t)
	ctx := context.Background()
	defer eng.Stop()

	ag := registerGroupChatAgent(t, eng, db, corp.ID, "Alice", "CEO", "CEO", "Hi")
	room, err := eng.StartGroupChat(ctx, "test", "Test", []string{ag.ID})
	require.NoError(t, err)
	assert.True(t, eng.IsSchedulerRunning(room.ID))

	eng.StopConversation(room.ID)
	assert.False(t, eng.IsSchedulerRunning(room.ID))
}

// --- PauseConversation / ResumeConversation ---

func TestEngine_PauseResumeConversation(t *testing.T) {
	eng, corp, db := setupGroupChatEngine(t)
	ctx := context.Background()
	defer eng.Stop()

	ag1 := registerGroupChatAgent(t, eng, db, corp.ID, "Alice", "CEO", "CEO", "Hi")
	ag2 := registerGroupChatAgent(t, eng, db, corp.ID, "Bob", "CTO", "VP", "Hello")

	room, err := eng.StartGroupChat(ctx, "test", "Test", []string{ag1.ID, ag2.ID})
	require.NoError(t, err)

	// Start a round-robin scheduler (PauseConversation only affects RoomScheduler)
	cfg := eng.ConversationConfigFromSettings()
	sched := eng.StartConversation(ctx, room.ID, cfg)

	// Pause
	eng.PauseConversation(room.ID)
	assert.True(t, sched.IsPaused())

	// Resume
	eng.ResumeConversation(room.ID)
	assert.False(t, sched.IsPaused())
}

// --- StopConversation ---

func TestEngine_StopConversation_Both(t *testing.T) {
	eng, corp, db := setupGroupChatEngine(t)
	ctx := context.Background()
	defer eng.Stop()

	ag := registerGroupChatAgent(t, eng, db, corp.ID, "Alice", "CEO", "CEO", "Hi")

	// Start a group chat (creates event-driven scheduler)
	room, err := eng.StartGroupChat(ctx, "test", "Test", []string{ag.ID})
	require.NoError(t, err)
	assert.True(t, eng.IsSchedulerRunning(room.ID))

	eng.StopConversation(room.ID)
	assert.False(t, eng.IsSchedulerRunning(room.ID))
}

// --- Group chat with scheduler triggering agents ---

func TestEngine_StartGroupChat_TriggersAgents(t *testing.T) {
	eng, corp, db := setupGroupChatEngine(t)
	ctx := context.Background()
	defer eng.Stop()

	ag1 := registerGroupChatAgent(t, eng, db, corp.ID, "Alice", "CEO", "CEO", "Let's plan")
	ag2 := registerGroupChatAgent(t, eng, db, corp.ID, "Bob", "CTO", "VP", "Good idea")

	room, err := eng.StartGroupChat(ctx, "planning", "Plan feature X", []string{ag1.ID, ag2.ID})
	require.NoError(t, err)

	// Send a human message which should trigger the scheduler
	_, err = eng.ChatRoomManager.SendMessage(ctx, room.ID, "human", "What are your thoughts on feature X?", repository.MessageTypeText)
	require.NoError(t, err)

	// Wait for async response
	time.Sleep(800 * time.Millisecond)

	// Check messages — agents should have responded
	msgs, err := eng.ChatRoomManager.GetMessages(ctx, room.ID, 50)
	require.NoError(t, err)

	var hasAgentMsg bool
	for _, msg := range msgs {
		if msg.SenderID != "system" && msg.SenderID != "human" {
			hasAgentMsg = true
			break
		}
	}
	assert.True(t, hasAgentMsg, "at least one agent should have responded to the human message")
}
