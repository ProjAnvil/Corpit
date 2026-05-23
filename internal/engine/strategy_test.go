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

func TestStrategyRegistry(t *testing.T) {
	reg := engine.NewStrategyRegistry()
	assert.NotNil(t, reg.Get("round-robin"))
	assert.NotNil(t, reg.Get("role-match"))
	assert.NotNil(t, reg.Get("load-balance"))
	assert.Nil(t, reg.Get("nonexistent"))
	names := reg.Names()
	assert.GreaterOrEqual(t, len(names), 3)
}

func TestRoleMatchStrategy(t *testing.T) {
	reg := engine.NewAgentRegistry()
	p1 := agent.Profile{ID: "a1", Name: "Alice", Role: "backend-engineer", Personality: agent.PersonalityConfig{Persona: "我是后端工程师，日常写 golang，负责 api 接口开发和性能优化。"}}
	p2 := agent.Profile{ID: "a2", Name: "Bob", Role: "frontend-engineer", Personality: agent.PersonalityConfig{Persona: "我是前端工程师，主要用 react 做 frontend 开发，关注交互体验。"}}
	rt1 := agent.NewRuntime(p1, nil, nil)
	rt2 := agent.NewRuntime(p2, nil, nil)
	require.NoError(t, reg.Register(rt1))
	require.NoError(t, reg.Register(rt2))

	strategy := engine.NewStrategyRegistry().Get("role-match")

	room := &repository.ChatRoom{ID: "r1"}
	members := []*repository.RoomMember{
		{RoomID: "r1", AgentID: "a1"},
		{RoomID: "r1", AgentID: "a2"},
	}
	lastMsg := &repository.Message{SenderID: "human", Content: "Please write the golang api handler"}

	speaker, err := strategy.NextSpeaker(context.Background(), room, members, lastMsg, reg)
	require.NoError(t, err)
	assert.Equal(t, "a1", speaker) // Alice has golang+api in persona.
}

func TestActivityWeightedStrategy(t *testing.T) {
	strategy := engine.NewActivityWeightedStrategy()
	reg := engine.NewAgentRegistry()
	p1 := agent.Profile{ID: "a1", Name: "Alice"}
	p2 := agent.Profile{ID: "a2", Name: "Bob"}
	require.NoError(t, reg.Register(agent.NewRuntime(p1, nil, nil)))
	require.NoError(t, reg.Register(agent.NewRuntime(p2, nil, nil)))

	room := &repository.ChatRoom{ID: "r1"}
	members := []*repository.RoomMember{
		{RoomID: "r1", AgentID: "a1"},
		{RoomID: "r1", AgentID: "a2"},
	}

	// First time: a1 has never spoken, should get picked first (or a2 — both never spoke).
	msg1 := &repository.Message{SenderID: "human", Content: "hello"}
	speaker1, err := strategy.NextSpeaker(context.Background(), room, members, msg1, reg)
	require.NoError(t, err)
	assert.Contains(t, []string{"a1", "a2"}, speaker1)

	// After a1 spoke, a2 should be picked next.
	msg2 := &repository.Message{SenderID: "a1", Content: "response"}
	speaker2, err := strategy.NextSpeaker(context.Background(), room, members, msg2, reg)
	require.NoError(t, err)
	assert.Equal(t, "a2", speaker2)
}

// --- Boundary case tests ---

func TestStrategyRegistry_GetNonexistent(t *testing.T) {
	reg := engine.NewStrategyRegistry()
	assert.Nil(t, reg.Get("nonexistent"))
}

func TestStrategyRegistry_RegisterOverwrite(t *testing.T) {
	reg := engine.NewStrategyRegistry()
	// Overwrite built-in strategy
	reg.Register("round-robin", &engine.RoleMatchStrategy{})
	// Should still return a strategy (the overwritten one)
	s := reg.Get("round-robin")
	assert.NotNil(t, s)
}

func TestRoleMatchStrategy_EmptyMembers(t *testing.T) {
	reg := engine.NewAgentRegistry()
	strategy := engine.NewStrategyRegistry().Get("role-match")

	room := &repository.ChatRoom{ID: "r1"}
	lastMsg := &repository.Message{SenderID: "human", Content: "hello"}

	speaker, err := strategy.NextSpeaker(context.Background(), room, nil, lastMsg, reg)
	require.NoError(t, err)
	assert.Empty(t, speaker)
}

func TestRoleMatchStrategy_AllMembersAreSender(t *testing.T) {
	reg := engine.NewAgentRegistry()
	p1 := agent.Profile{ID: "a1", Name: "Alice", Role: "engineer", Personality: agent.PersonalityConfig{Persona: "我是工程师，主要写 golang 后端服务。"}}
	require.NoError(t, reg.Register(agent.NewRuntime(p1, nil, nil)))

	strategy := engine.NewStrategyRegistry().Get("role-match")

	room := &repository.ChatRoom{ID: "r1"}
	members := []*repository.RoomMember{{RoomID: "r1", AgentID: "a1"}}
	// a1 is both the sender and only member
	lastMsg := &repository.Message{SenderID: "a1", Content: "golang api"}

	speaker, err := strategy.NextSpeaker(context.Background(), room, members, lastMsg, reg)
	require.NoError(t, err)
	// human sender matches correctly, but with a1 as sender there are no candidates
	assert.Empty(t, speaker)
}

func TestRoleMatchStrategy_NoMatch_FallbackRoundRobin(t *testing.T) {
	reg := engine.NewAgentRegistry()
	p1 := agent.Profile{ID: "a1", Name: "Alice", Role: "marketer", Personality: agent.PersonalityConfig{Persona: "我负责品牌推广和 marketing 策略制定。"}}
	p2 := agent.Profile{ID: "a2", Name: "Bob", Role: "salesperson", Personality: agent.PersonalityConfig{Persona: "我是销售，专注商务拓展和 sales 目标达成。"}}
	require.NoError(t, reg.Register(agent.NewRuntime(p1, nil, nil)))
	require.NoError(t, reg.Register(agent.NewRuntime(p2, nil, nil)))

	strategy := engine.NewStrategyRegistry().Get("role-match")

	room := &repository.ChatRoom{ID: "r1"}
	members := []*repository.RoomMember{
		{RoomID: "r1", AgentID: "a1"},
		{RoomID: "r1", AgentID: "a2"},
	}
	// Content has no role/persona matches for anyone
	lastMsg := &repository.Message{SenderID: "human", Content: "xyzxyzxyz completely irrelevant"}

	speaker, err := strategy.NextSpeaker(context.Background(), room, members, lastMsg, reg)
	require.NoError(t, err)
	// Should still return someone via fallback
	assert.Contains(t, []string{"a1", "a2"}, speaker)
}

func TestActivityWeightedStrategy_EmptyMembers(t *testing.T) {
	strategy := engine.NewActivityWeightedStrategy()
	reg := engine.NewAgentRegistry()

	room := &repository.ChatRoom{ID: "r1"}
	lastMsg := &repository.Message{SenderID: "human", Content: "hello"}

	speaker, err := strategy.NextSpeaker(context.Background(), room, nil, lastMsg, reg)
	require.NoError(t, err)
	assert.Empty(t, speaker)
}

func TestLoadBalanceStrategy_EmptyMembers(t *testing.T) {
	strategy := engine.NewLoadBalanceStrategy(nil)

	reg := engine.NewAgentRegistry()
	room := &repository.ChatRoom{ID: "r1"}
	lastMsg := &repository.Message{SenderID: "human", Content: "hello"}

	speaker, err := strategy.NextSpeaker(context.Background(), room, nil, lastMsg, reg)
	require.NoError(t, err)
	assert.Empty(t, speaker)
}

func TestLoadBalanceStrategy_NilTaskManager(t *testing.T) {
	strategy := engine.NewLoadBalanceStrategy(nil)
	reg := engine.NewAgentRegistry()
	p1 := agent.Profile{ID: "a1", Name: "Alice"}
	p2 := agent.Profile{ID: "a2", Name: "Bob"}
	require.NoError(t, reg.Register(agent.NewRuntime(p1, nil, nil)))
	require.NoError(t, reg.Register(agent.NewRuntime(p2, nil, nil)))

	room := &repository.ChatRoom{ID: "r1"}
	members := []*repository.RoomMember{
		{RoomID: "r1", AgentID: "a1"},
		{RoomID: "r1", AgentID: "a2"},
	}
	lastMsg := &repository.Message{SenderID: "human", Content: "hello"}

	speaker, err := strategy.NextSpeaker(context.Background(), room, members, lastMsg, reg)
	require.NoError(t, err)
	// With nil task manager, all have 0 load; should return some candidate
	assert.Contains(t, []string{"a1", "a2"}, speaker)
}

func TestRoleMatchStrategy_HumanSenderIncludesAllMembers(t *testing.T) {
	reg := engine.NewAgentRegistry()
	p1 := agent.Profile{ID: "a1", Name: "Alice", Role: "engineer", Personality: agent.PersonalityConfig{Persona: "我是工程师，主要写 golang 后端服务。"}}
	require.NoError(t, reg.Register(agent.NewRuntime(p1, nil, nil)))

	strategy := engine.NewStrategyRegistry().Get("role-match")

	room := &repository.ChatRoom{ID: "r1"}
	members := []*repository.RoomMember{{RoomID: "r1", AgentID: "a1"}}
	lastMsg := &repository.Message{SenderID: "human", Content: "golang api"}

	speaker, err := strategy.NextSpeaker(context.Background(), room, members, lastMsg, reg)
	require.NoError(t, err)
	assert.Equal(t, "a1", speaker)
}
