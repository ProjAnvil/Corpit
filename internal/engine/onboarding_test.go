package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupOnboardingTest creates all dependencies needed for onboarding tests.
func setupOnboardingTest(t *testing.T) (
	*engine.ChatRoomManager,
	*engine.SocialGraph,
	*engine.TopicTracker,
	*engine.AgentRegistry,
	*engine.EventBus,
	string, // roomID
) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))

	eventBus := engine.NewEventBus()
	chatMgr := engine.NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		repository.NewAgentRepo(db.DB),
		eventBus,
		corp.ID,
	)

	socialGraph := engine.NewSocialGraph(engine.SocialGraphDeps{LegacyRepo: repository.NewSocialEdgeRepo(db.DB)})
	topicTracker := engine.NewTopicTracker(5, nil, nil, eventBus)
	registry := engine.NewAgentRegistry()

	// Create agents in DB and registry
	agentRepo := repository.NewAgentRepo(db.DB)
	for _, info := range []struct {
		name, role, persona string
	}{
		{"Alice", "cto", "我负责公司的战略规划和团队 leadership，习惯从全局视角做决策。"},
		{"Bob", "engineer", "我是后端工程师，日常写 golang，熟悉 architecture 设计。"},
		{"Carol", "designer", "我是产品设计师，主要负责 design 工作，常用 figma 画原型。"},
	} {
		ag := &repository.Agent{
			CorpID: corp.ID, Name: info.name, Role: info.role,
			Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
		}
		require.NoError(t, agentRepo.Create(context.Background(), ag))
		rt := agent.NewRuntime(agent.Profile{
			ID:          ag.ID,
			Name:        info.name,
			Role:        info.role,
			Personality: agent.PersonalityConfig{Persona: info.persona},
		}, nil, nil)
		require.NoError(t, registry.Register(rt))
	}

	ctx := context.Background()
	room, err := chatMgr.CreateRoom(ctx, "onboarding-test", "Testing onboarding", "system")
	require.NoError(t, err)

	return chatMgr, socialGraph, topicTracker, registry, eventBus, room.ID
}

func getAgentIDs(t *testing.T, registry *engine.AgentRegistry) (string, string, string) {
	t.Helper()
	runtimes := registry.List()
	require.Len(t, runtimes, 3)
	var alice, bob, carol string
	for _, rt := range runtimes {
		switch rt.Profile.Name {
		case "Alice":
			alice = rt.Profile.ID
		case "Bob":
			bob = rt.Profile.ID
		case "Carol":
			carol = rt.Profile.ID
		}
	}
	require.NotEmpty(t, alice)
	require.NotEmpty(t, bob)
	require.NotEmpty(t, carol)
	return alice, bob, carol
}

func TestOnboard_SocialEdgesCreated(t *testing.T) {
	chatMgr, socialGraph, topicTracker, registry, eventBus, roomID := setupOnboardingTest(t)
	alice, bob, _ := getAgentIDs(t, registry)
	ctx := context.Background()

	// Alice joins the room first
	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, alice))

	onboarder := engine.NewAgentOnboarder(chatMgr, socialGraph, topicTracker, registry, nil, eventBus)

	// Onboard Bob (invited by Alice)
	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, bob))
	result, err := onboarder.Onboard(ctx, roomID, bob, alice)
	require.NoError(t, err)

	// Should have: INVITED (alice→bob), INVITED_BY (bob→alice), CO_DISCUSSED (bob→alice, alice→bob)
	// However alice is both inviter and member, so CO_DISCUSSED skips inviterID
	// Alice is already in room as member, but CO_DISCUSSED skips inviterID
	assert.GreaterOrEqual(t, result.SocialEdges, 2)

	// Verify INVITED edge exists
	score, err := socialGraph.GetRelationScore(ctx, alice, bob)
	require.NoError(t, err)
	assert.Greater(t, score, 0.0, "INVITED edge should create relation score")
}

func TestOnboard_MultipleMembers_CODiscussed(t *testing.T) {
	chatMgr, socialGraph, topicTracker, registry, eventBus, roomID := setupOnboardingTest(t)
	alice, bob, carol := getAgentIDs(t, registry)
	ctx := context.Background()

	// Alice and Bob already in room
	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, alice))
	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, bob))

	onboarder := engine.NewAgentOnboarder(chatMgr, socialGraph, topicTracker, registry, nil, eventBus)

	// Onboard Carol (invited by Alice)
	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, carol))
	result, err := onboarder.Onboard(ctx, roomID, carol, alice)
	require.NoError(t, err)

	// INVITED + INVITED_BY + CO_DISCUSSED with Bob (2 edges) = 4 edges min
	assert.GreaterOrEqual(t, result.SocialEdges, 4)

	// Bob and Carol should have CO_DISCUSSED edges
	score, err := socialGraph.GetRelationScore(ctx, carol, bob)
	require.NoError(t, err)
	assert.Greater(t, score, 0.0)
}

func TestOnboard_ContextLoading(t *testing.T) {
	chatMgr, socialGraph, topicTracker, registry, eventBus, roomID := setupOnboardingTest(t)
	alice, bob, _ := getAgentIDs(t, registry)
	ctx := context.Background()

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, alice))

	// Alice sends some messages
	for range 5 {
		_, err := chatMgr.SendMessage(ctx, roomID, alice, "test message", "text")
		require.NoError(t, err)
	}

	onboarder := engine.NewAgentOnboarder(chatMgr, socialGraph, topicTracker, registry, nil, eventBus)

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, bob))
	result, err := onboarder.Onboard(ctx, roomID, bob, alice)
	require.NoError(t, err)

	// Context messages include the 5 user messages plus system messages from join events
	assert.GreaterOrEqual(t, result.ContextMsgs, 5)
}

func TestOnboard_TopicSync(t *testing.T) {
	chatMgr, socialGraph, topicTracker, registry, eventBus, roomID := setupOnboardingTest(t)
	alice, bob, _ := getAgentIDs(t, registry)
	ctx := context.Background()

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, alice))

	// Set a topic that matches Bob's skills
	topicTracker.SetTopic(roomID, "discussing go architecture", []string{"go", "architecture", "backend"})

	onboarder := engine.NewAgentOnboarder(chatMgr, socialGraph, topicTracker, registry, nil, eventBus)

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, bob))
	result, err := onboarder.Onboard(ctx, roomID, bob, alice)
	require.NoError(t, err)

	assert.Greater(t, result.TopicRelevance, 0.0, "topic relevance should be positive when skills match")
}

func TestOnboard_GreetingSent(t *testing.T) {
	chatMgr, socialGraph, topicTracker, registry, eventBus, roomID := setupOnboardingTest(t)
	alice, bob, _ := getAgentIDs(t, registry)
	ctx := context.Background()

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, alice))

	// Build strong inviter relation (>0.5)
	for range 5 {
		require.NoError(t, socialGraph.RecordInteraction(ctx, alice, bob, "REPLIED_TO"))
		require.NoError(t, socialGraph.RecordInteraction(ctx, alice, bob, "MENTIONED"))
	}

	// Set topic with high relevance (>0.3)
	topicTracker.SetTopic(roomID, "discussing go architecture", []string{"go", "architecture"})

	onboarder := engine.NewAgentOnboarder(chatMgr, socialGraph, topicTracker, registry, nil, eventBus)

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, bob))
	result, err := onboarder.Onboard(ctx, roomID, bob, alice)
	require.NoError(t, err)

	assert.True(t, result.GreetingSent, "greeting should be sent when inviter relation and topic relevance are high")

	// Verify greeting message exists in room
	msgs, err := chatMgr.GetMessages(ctx, roomID, 50)
	require.NoError(t, err)
	found := false
	for _, m := range msgs {
		if m.SenderID == bob {
			found = true
			assert.Contains(t, m.Content, "Hello everyone")
		}
	}
	assert.True(t, found, "greeting message should be in the room")
}

func TestOnboard_NoGreetingWhenLowRelevance(t *testing.T) {
	chatMgr, socialGraph, topicTracker, registry, eventBus, roomID := setupOnboardingTest(t)
	alice, bob, _ := getAgentIDs(t, registry)
	ctx := context.Background()

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, alice))

	// Strong inviter relation but NO topic set (relevance=0)
	for range 5 {
		require.NoError(t, socialGraph.RecordInteraction(ctx, alice, bob, "REPLIED_TO"))
	}

	onboarder := engine.NewAgentOnboarder(chatMgr, socialGraph, topicTracker, registry, nil, eventBus)

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, bob))
	result, err := onboarder.Onboard(ctx, roomID, bob, alice)
	require.NoError(t, err)

	assert.False(t, result.GreetingSent, "no greeting when topic relevance is low")
}

func TestOnboard_NilDependencies(t *testing.T) {
	chatMgr, _, _, registry, eventBus, roomID := setupOnboardingTest(t)
	alice, bob, _ := getAgentIDs(t, registry)
	ctx := context.Background()

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, alice))

	// All optional deps are nil
	onboarder := engine.NewAgentOnboarder(chatMgr, nil, nil, registry, nil, eventBus)

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, bob))
	result, err := onboarder.Onboard(ctx, roomID, bob, alice)
	require.NoError(t, err)

	assert.Equal(t, 0, result.SocialEdges)
	assert.Equal(t, 0.0, result.TopicRelevance)
	assert.False(t, result.GreetingSent)
}

func TestOnboard_NoInviter(t *testing.T) {
	chatMgr, socialGraph, topicTracker, registry, eventBus, roomID := setupOnboardingTest(t)
	_, bob, _ := getAgentIDs(t, registry)
	ctx := context.Background()

	onboarder := engine.NewAgentOnboarder(chatMgr, socialGraph, topicTracker, registry, nil, eventBus)

	require.NoError(t, chatMgr.JoinRoom(ctx, roomID, bob))
	result, err := onboarder.Onboard(ctx, roomID, bob, "")
	require.NoError(t, err)

	// No inviter means no INVITED/INVITED_BY edges
	assert.Equal(t, 0, result.SocialEdges)
	assert.False(t, result.GreetingSent, "no greeting without inviter")
}
