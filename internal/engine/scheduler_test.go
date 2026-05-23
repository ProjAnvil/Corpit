package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPriorityRoundRobin_BasicRoundRobin(t *testing.T) {
	strategy := &engine.PriorityRoundRobin{}
	registry := engine.NewAgentRegistry()
	ctx := context.Background()

	// Create mock agents
	rt1 := agent.NewRuntime(agent.Profile{ID: "a1", Name: "Alice", Role: "CEO", Level: agent.LevelCEO}, nil, nil)
	rt2 := agent.NewRuntime(agent.Profile{ID: "a2", Name: "Bob", Role: "CTO", Level: agent.LevelVP}, nil, nil)
	rt3 := agent.NewRuntime(agent.Profile{ID: "a3", Name: "Charlie", Role: "Engineer", Level: agent.LevelIC}, nil, nil)
	require.NoError(t, registry.Register(rt1))
	require.NoError(t, registry.Register(rt2))
	require.NoError(t, registry.Register(rt3))

	room := &repository.ChatRoom{ID: "room-1", Name: "test"}
	members := []*repository.RoomMember{
		{RoomID: "room-1", AgentID: "a1"},
		{RoomID: "room-1", AgentID: "a2"},
		{RoomID: "room-1", AgentID: "a3"},
	}

	// Last message from a1 → round-robin among a2, a3
	lastMsg := &repository.Message{SenderID: "a1", Content: "Hello all", Type: repository.MessageTypeText}

	next, err := strategy.NextSpeaker(ctx, room, members, lastMsg, registry)
	require.NoError(t, err)
	assert.Contains(t, []string{"a2", "a3"}, next)
}

func TestPriorityRoundRobin_MentionPriority(t *testing.T) {
	strategy := &engine.PriorityRoundRobin{}
	registry := engine.NewAgentRegistry()
	ctx := context.Background()

	rt1 := agent.NewRuntime(agent.Profile{ID: "a1", Name: "Alice"}, nil, nil)
	rt2 := agent.NewRuntime(agent.Profile{ID: "a2", Name: "Bob"}, nil, nil)
	rt3 := agent.NewRuntime(agent.Profile{ID: "a3", Name: "Charlie"}, nil, nil)
	require.NoError(t, registry.Register(rt1))
	require.NoError(t, registry.Register(rt2))
	require.NoError(t, registry.Register(rt3))

	room := &repository.ChatRoom{ID: "room-1"}
	members := []*repository.RoomMember{
		{AgentID: "a1"},
		{AgentID: "a2"},
		{AgentID: "a3"},
	}

	// Mention Charlie
	lastMsg := &repository.Message{SenderID: "a1", Content: "Hey @Charlie, can you review this?", Type: repository.MessageTypeText}

	next, err := strategy.NextSpeaker(ctx, room, members, lastMsg, registry)
	require.NoError(t, err)
	assert.Equal(t, "a3", next)
}

func TestPriorityRoundRobin_HierarchyPriority(t *testing.T) {
	strategy := &engine.PriorityRoundRobin{}
	registry := engine.NewAgentRegistry()
	ctx := context.Background()

	rt1 := agent.NewRuntime(agent.Profile{ID: "a1", Name: "Alice", Level: agent.LevelCEO}, nil, nil)
	rt2 := agent.NewRuntime(agent.Profile{ID: "a2", Name: "Bob", Level: agent.LevelVP, ReportsTo: "a1"}, nil, nil)
	rt3 := agent.NewRuntime(agent.Profile{ID: "a3", Name: "Charlie", Level: agent.LevelIC}, nil, nil)
	require.NoError(t, registry.Register(rt1))
	require.NoError(t, registry.Register(rt2))
	require.NoError(t, registry.Register(rt3))

	room := &repository.ChatRoom{ID: "room-1"}
	members := []*repository.RoomMember{
		{AgentID: "a1"},
		{AgentID: "a2"},
		{AgentID: "a3"},
	}

	// Superior (Alice) speaks → subordinate (Bob) responds
	lastMsg := &repository.Message{SenderID: "a1", Content: "What's the status?", Type: repository.MessageTypeText}

	next, err := strategy.NextSpeaker(ctx, room, members, lastMsg, registry)
	require.NoError(t, err)
	assert.Equal(t, "a2", next) // Bob reports to Alice
}

func TestPriorityRoundRobin_HumanMessage(t *testing.T) {
	strategy := &engine.PriorityRoundRobin{}
	registry := engine.NewAgentRegistry()
	ctx := context.Background()

	rt1 := agent.NewRuntime(agent.Profile{ID: "a1", Name: "Alice"}, nil, nil)
	require.NoError(t, registry.Register(rt1))

	room := &repository.ChatRoom{ID: "room-1"}
	members := []*repository.RoomMember{
		{AgentID: "a1"},
	}

	// Human speaks → any agent can respond
	lastMsg := &repository.Message{SenderID: "human", Content: "What's going on?", Type: repository.MessageTypeText}

	next, err := strategy.NextSpeaker(ctx, room, members, lastMsg, registry)
	require.NoError(t, err)
	assert.Equal(t, "a1", next)
}

func TestPriorityRoundRobin_NoMembers(t *testing.T) {
	strategy := &engine.PriorityRoundRobin{}
	registry := engine.NewAgentRegistry()
	ctx := context.Background()

	room := &repository.ChatRoom{ID: "room-1"}
	lastMsg := &repository.Message{SenderID: "a1", Content: "Hello", Type: repository.MessageTypeText}

	next, err := strategy.NextSpeaker(ctx, room, nil, lastMsg, registry)
	require.NoError(t, err)
	assert.Empty(t, next)
}

func TestPriorityRoundRobin_SingleMemberIsSender(t *testing.T) {
	strategy := &engine.PriorityRoundRobin{}
	registry := engine.NewAgentRegistry()
	ctx := context.Background()

	rt1 := agent.NewRuntime(agent.Profile{ID: "a1", Name: "Alice"}, nil, nil)
	require.NoError(t, registry.Register(rt1))

	room := &repository.ChatRoom{ID: "room-1"}
	members := []*repository.RoomMember{
		{AgentID: "a1"},
	}

	// Only one member, and they're the sender → no one to respond
	lastMsg := &repository.Message{SenderID: "a1", Content: "Hello", Type: repository.MessageTypeText}

	next, err := strategy.NextSpeaker(ctx, room, members, lastMsg, registry)
	require.NoError(t, err)
	assert.Empty(t, next)
}

func TestRoomScheduler_PauseResume(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "test", "Test", "system")
	require.NoError(t, err)

	registry := engine.NewAgentRegistry()
	cfg := engine.DefaultConversationConfig()
	cfg.MaxTurns = 5

	sched := engine.NewRoomScheduler(room.ID, cfg, mgr, registry, eventBus)

	assert.False(t, sched.IsPaused())
	sched.Pause()
	assert.True(t, sched.IsPaused())
	sched.Resume()
	assert.False(t, sched.IsPaused())
}

func TestRoomScheduler_TurnCount(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	ctx := context.Background()

	room, err := mgr.CreateRoom(ctx, "test", "Test", "system")
	require.NoError(t, err)

	registry := engine.NewAgentRegistry()
	cfg := engine.DefaultConversationConfig()

	sched := engine.NewRoomScheduler(room.ID, cfg, mgr, registry, eventBus)
	_ = ctx
	assert.Equal(t, 0, sched.TurnCount())
}

func TestDefaultConversationConfig(t *testing.T) {
	cfg := engine.DefaultConversationConfig()
	assert.Equal(t, 50, cfg.MaxTurns)
	assert.Equal(t, 20, cfg.ContextLimit)
	assert.NotNil(t, cfg.Strategy)
}

// --- IsPassResponse tests ---

func TestIsPassResponse(t *testing.T) {
	tests := []struct {
		name     string
		response string
		want     bool
	}{
		{"exact pass", "[PASS]", true},
		{"pass with period", "[PASS].", true},
		{"pass with trailing text", "[PASS] I have nothing to add", true},
		{"pass with leading whitespace", "  [PASS]  ", true},
		{"pass with newline", "\n[PASS]\n", true},
		{"normal response", "I think we should do X", false},
		{"empty response", "", false},
		{"contains pass in middle", "I think [PASS] is good", false},
		{"lowercase pass", "[pass]", false},
		{"agree filler", "I agree with Alice", false},
		{"partial pass", "[PAS]", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, engine.IsPassResponse(tt.response))
		})
	}
}

func TestPassSignalConstant(t *testing.T) {
	assert.Equal(t, "[PASS]", engine.PassSignal)
}

func TestTermAllPassed(t *testing.T) {
	assert.Equal(t, engine.TerminationReason("all_passed"), engine.TermAllPassed)
}
