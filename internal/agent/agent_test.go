package agent_test

import (
	"context"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
)

func makeTestProfile() agent.Profile {
	return agent.Profile{
		ID:         "agent-001",
		Name:       "Alice",
		Role:       "CTO",
		Department: "Engineering",
		Level:      agent.LevelVP,
		ReportsTo:  "Bob",
		Provider:   "langchain",
		Model:      "sonnet",
		Personality: agent.PersonalityConfig{
			Persona: "我是一个注重数据驱动的技术领导者，喜欢用架构图和代码审查来推动团队前进。沟通风格偏正式，做决策讲究有理有据。",
		},
		MaxTurns: 10,
	}
}

func TestPromptBuilder_Build(t *testing.T) {
	profile := makeTestProfile()
	builder := agent.NewPromptBuilder(profile).
		WithCorp("TestCorp", "Build great software")

	prompt := builder.Build()

	assert.Contains(t, prompt, "Alice")
	assert.Contains(t, prompt, "CTO")
	assert.Contains(t, prompt, "TestCorp")
	assert.Contains(t, prompt, "Build great software")
	assert.Contains(t, prompt, "数据驱动")
	assert.Contains(t, prompt, "Bob")
}

func TestPromptBuilder_WithColleagues(t *testing.T) {
	profile := makeTestProfile()
	colleagues := []agent.ColleagueInfo{
		{Name: "Charlie", Role: "Lead Dev", Department: "Engineering", Level: agent.LevelManager},
	}
	builder := agent.NewPromptBuilder(profile).
		WithCorp("TestCorp", "Mission").
		WithColleagues(colleagues)

	prompt := builder.Build()
	assert.Contains(t, prompt, "Charlie")
	assert.Contains(t, prompt, "Lead Dev")
}

func TestPromptBuilder_WithSkills(t *testing.T) {
	profile := makeTestProfile()
	skills := []agent.SkillContent{
		{Name: "go-dev", Description: "Expert in Go programming"},
	}
	builder := agent.NewPromptBuilder(profile).
		WithCorp("TestCorp", "Mission").
		WithSkills(skills)

	prompt := builder.Build()
	assert.Contains(t, prompt, "go-dev")
	assert.Contains(t, prompt, "Expert in Go programming")
}

func TestPromptBuilder_ReportsTo_Empty(t *testing.T) {
	profile := makeTestProfile()
	profile.ReportsTo = ""
	builder := agent.NewPromptBuilder(profile).WithCorp("Corp", "M")
	prompt := builder.Build()
	assert.Contains(t, prompt, "Board of Directors")
}

func TestPromptBuilder_GroupConversationProtocol(t *testing.T) {
	profile := makeTestProfile()
	builder := agent.NewPromptBuilder(profile).WithCorp("TestCorp", "Mission")
	prompt := builder.Build()
	assert.Contains(t, prompt, "Group Conversation Protocol")
	assert.Contains(t, prompt, "[PASS]")
	assert.Contains(t, prompt, "Speak only when you have value to add")
	assert.Contains(t, prompt, "Never repeat")
}

func TestRuntime_Status(t *testing.T) {
	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, nil, nil)

	assert.Equal(t, agent.StatusIdle, rt.GetStatus())
	rt.SetStatus(agent.StatusThinking)
	assert.Equal(t, agent.StatusThinking, rt.GetStatus())
}

func TestRuntime_CreateMemoryTools(t *testing.T) {
	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, nil, nil)

	tools := rt.CreateMemoryTools()
	assert.Len(t, tools, 4)

	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	assert.Contains(t, names, "remember")
	assert.Contains(t, names, "recall")
	assert.Contains(t, names, "forget")
	assert.Contains(t, names, "reflect")
}

func TestOrgLevel_Constants(t *testing.T) {
	assert.Equal(t, agent.OrgLevel("CEO"), agent.LevelCEO)
	assert.Equal(t, agent.OrgLevel("VP"), agent.LevelVP)
	assert.Equal(t, agent.OrgLevel("Manager"), agent.LevelManager)
	assert.Equal(t, agent.OrgLevel("IC"), agent.LevelIC)
}

func TestAgentStatus_Constants(t *testing.T) {
	assert.Equal(t, agent.AgentStatus("idle"), agent.StatusIdle)
	assert.Equal(t, agent.AgentStatus("thinking"), agent.StatusThinking)
	assert.Equal(t, agent.AgentStatus("speaking"), agent.StatusSpeaking)
	assert.Equal(t, agent.AgentStatus("offline"), agent.StatusOffline)
}

func TestPromptBuilder_HasAllLayers(t *testing.T) {
	profile := makeTestProfile()
	skills := []agent.SkillContent{{Name: "test", Content: "test content"}}
	prompt := agent.NewPromptBuilder(profile).
		WithCorp("Corp", "Mission").
		WithSkills(skills).
		Build()

	assert.True(t, strings.Contains(prompt, "# Role Definition"))
	assert.True(t, strings.Contains(prompt, "# Organizational Context"))
	assert.True(t, strings.Contains(prompt, "# Skills & Expertise"))
	assert.True(t, strings.Contains(prompt, "# Behavioral Guidelines"))
}

// --- Mock provider for Chat tests ---

type mockProvider struct {
	messages []provider.ProviderMessage
	err      error
}

func (m *mockProvider) Name() string                 { return "mock" }
func (m *mockProvider) Ping(_ context.Context) error { return nil }
func (m *mockProvider) SupportsTools() bool          { return false }
func (m *mockProvider) Close() error                 { return nil }
func (m *mockProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return m.messages, m.err
}

func TestChatWithDetails_TextOnly(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentText, Text: "Hello there!"},
				},
			},
		},
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	result, err := rt.ChatWithDetails(context.Background(), "Hi", nil)
	assert.NoError(t, err)
	assert.Equal(t, "Hello there!", result.Response)
	assert.Empty(t, result.Thinking)
	assert.Equal(t, agent.StatusIdle, rt.GetStatus())
}

func TestChatWithDetails_WithThinking(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentThinking, Text: "Let me analyze this..."},
					{Type: provider.ContentText, Text: "Here is my answer"},
				},
			},
		},
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	var statuses []agent.AgentStatus
	var thinkingDetails []string
	cb := func(status agent.AgentStatus, detail string) {
		statuses = append(statuses, status)
		if detail != "" {
			thinkingDetails = append(thinkingDetails, detail)
		}
	}

	result, err := rt.ChatWithDetails(context.Background(), "Explain X", cb)
	assert.NoError(t, err)
	assert.Equal(t, "Here is my answer", result.Response)
	assert.Equal(t, "Let me analyze this...", result.Thinking)

	// Callback should have been called: thinking → thinking(detail) → speaking → idle
	assert.Contains(t, statuses, agent.StatusThinking)
	assert.Contains(t, statuses, agent.StatusSpeaking)
	assert.Contains(t, statuses, agent.StatusIdle)
	assert.Equal(t, []string{"Let me analyze this..."}, thinkingDetails)
}

func TestChat_WrapsDetails(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentThinking, Text: "thinking..."},
					{Type: provider.ContentText, Text: "response"},
				},
			},
		},
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	resp, err := rt.Chat(context.Background(), "Hi")
	assert.NoError(t, err)
	assert.Equal(t, "response", resp)
}

// --- WorkOnTask tests ---

func TestWorkOnTask_Success(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentText, Text: "I completed the implementation of the REST endpoint."},
				},
			},
		},
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	report, err := rt.WorkOnTask(context.Background(), "task-001", "Build REST API", "Implement GET /users endpoint")
	assert.NoError(t, err)
	assert.Equal(t, "I completed the implementation of the REST endpoint.", report)

	// After work is done, status should be reporting
	assert.Equal(t, agent.StatusReporting, rt.GetStatus())
}

func TestWorkOnTask_StatusTransitions(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentText, Text: "Done"},
				},
			},
		},
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	assert.Equal(t, agent.StatusIdle, rt.GetStatus())

	report, err := rt.WorkOnTask(context.Background(), "task-002", "Task", "Description")
	assert.NoError(t, err)
	assert.NotEmpty(t, report)

	// Final status: reporting (not idle, since WorkOnTask leaves it as reporting)
	assert.Equal(t, agent.StatusReporting, rt.GetStatus())
}

func TestWorkOnTask_ProviderError(t *testing.T) {
	prov := &mockProvider{
		err: assert.AnError,
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	report, err := rt.WorkOnTask(context.Background(), "task-003", "Build API", "REST endpoints")
	assert.Error(t, err)
	assert.Empty(t, report)

	// On error, status should be back to idle
	assert.Equal(t, agent.StatusIdle, rt.GetStatus())
}

func TestWorkOnTask_EmptyResponse(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role:    provider.RoleAssistant,
				Content: []provider.ContentBlock{},
			},
		},
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	report, err := rt.WorkOnTask(context.Background(), "task-004", "Task", "Description")
	assert.NoError(t, err)
	assert.Empty(t, report)
	assert.Equal(t, agent.StatusReporting, rt.GetStatus())
}

// --- Status constants tests for new states ---

func TestAgentStatus_WorkingReporting(t *testing.T) {
	assert.Equal(t, agent.AgentStatus("working"), agent.StatusWorking)
	assert.Equal(t, agent.AgentStatus("reporting"), agent.StatusReporting)
}

func TestRuntime_SetStatusWorking(t *testing.T) {
	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, nil, nil)

	rt.SetStatus(agent.StatusWorking)
	assert.Equal(t, agent.StatusWorking, rt.GetStatus())

	rt.SetStatus(agent.StatusReporting)
	assert.Equal(t, agent.StatusReporting, rt.GetStatus())
}

// --- Boundary case tests ---

func TestChatWithDetails_EmptyResponse(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role:    provider.RoleAssistant,
				Content: []provider.ContentBlock{},
			},
		},
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	result, err := rt.ChatWithDetails(context.Background(), "Hi", nil)
	assert.NoError(t, err)
	assert.Empty(t, result.Response)
	assert.Empty(t, result.Thinking)
	assert.Equal(t, agent.StatusIdle, rt.GetStatus())
}

func TestChatWithDetails_ProviderError(t *testing.T) {
	prov := &mockProvider{err: assert.AnError}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	var statuses []agent.AgentStatus
	cb := func(status agent.AgentStatus, _ string) {
		statuses = append(statuses, status)
	}

	result, err := rt.ChatWithDetails(context.Background(), "Hi", cb)
	assert.Error(t, err)
	assert.Nil(t, result)
	// Should transition: thinking → idle (on error)
	assert.Equal(t, agent.StatusIdle, rt.GetStatus())
	assert.Contains(t, statuses, agent.StatusThinking)
	assert.Contains(t, statuses, agent.StatusIdle)
}

func TestChatWithDetails_MultipleTextBlocks(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentText, Text: "Part 1"},
					{Type: provider.ContentText, Text: "Part 2"},
				},
			},
		},
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	result, err := rt.ChatWithDetails(context.Background(), "Hi", nil)
	assert.NoError(t, err)
	assert.Equal(t, "Part 1\nPart 2", result.Response)
}

func TestChatWithDetails_MultipleThinkingBlocks(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentThinking, Text: "Step 1"},
					{Type: provider.ContentThinking, Text: "Step 2"},
					{Type: provider.ContentText, Text: "Answer"},
				},
			},
		},
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	result, err := rt.ChatWithDetails(context.Background(), "Hi", nil)
	assert.NoError(t, err)
	assert.Equal(t, "Answer", result.Response)
	assert.Equal(t, "Step 1\nStep 2", result.Thinking)
}

func TestChatWithDetails_EmptyTextBlocks(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentText, Text: ""},
					{Type: provider.ContentText, Text: "actual response"},
					{Type: provider.ContentText, Text: ""},
				},
			},
		},
	}

	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, prov, nil)

	result, err := rt.ChatWithDetails(context.Background(), "Hi", nil)
	assert.NoError(t, err)
	assert.Equal(t, "actual response", result.Response)
}

func TestDeliverMessage_Success(t *testing.T) {
	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, nil, nil)

	rt.DeliverMessage(agent.InboxMessage{
		From:    "agent-2",
		Content: "hello",
		Type:    "direct",
	})

	select {
	case msg := <-rt.Inbox:
		assert.Equal(t, "agent-2", msg.From)
		assert.Equal(t, "hello", msg.Content)
	default:
		t.Fatal("expected message in inbox")
	}
}

func TestDeliverMessage_FullInbox(t *testing.T) {
	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, nil, nil)

	// Fill the inbox (capacity 64)
	for range 64 {
		rt.DeliverMessage(agent.InboxMessage{From: "sender", Content: "msg"})
	}

	// 65th message should be dropped silently
	rt.DeliverMessage(agent.InboxMessage{From: "sender", Content: "dropped"})

	// Verify inbox still has exactly 64 messages
	count := len(rt.Inbox)
	assert.Equal(t, 64, count)
}

func TestToolMessageSentFlag(t *testing.T) {
	profile := makeTestProfile()
	rt := agent.NewRuntime(profile, nil, nil)

	assert.False(t, rt.DidSendToolMessage())

	rt.MarkToolMessageSent()
	assert.True(t, rt.DidSendToolMessage())

	rt.ResetToolMessageSent()
	assert.False(t, rt.DidSendToolMessage())
}

func TestWorkingMemory_MarkSpoke(t *testing.T) {
	wm := agent.NewWorkingMemory()
	assert.True(t, wm.LastSpokeAt.IsZero())

	wm.MarkSpoke()
	assert.False(t, wm.LastSpokeAt.IsZero())
}

func TestWorkingMemory_UpdateSingleMessage(t *testing.T) {
	wm := agent.NewWorkingMemory()
	wm.Update(&repository.Message{SenderID: "alice"})
	assert.Equal(t, []string{"alice"}, wm.RecentSpeakers)
}

func TestWorkingMemory_UpdateExactMaxCapacity(t *testing.T) {
	wm := agent.NewWorkingMemory()
	// Add exactly 10 messages (max capacity)
	for range 10 {
		wm.Update(&repository.Message{SenderID: "agent"})
	}
	assert.Len(t, wm.RecentSpeakers, 10)
}

func TestWorkingMemory_MultipleSystems(t *testing.T) {
	wm := agent.NewWorkingMemory()
	// All system messages should be skipped
	for range 5 {
		wm.Update(&repository.Message{SenderID: "system"})
	}
	assert.Empty(t, wm.RecentSpeakers)
}

func TestWorkingMemory_MixedSendersOverflow(t *testing.T) {
	wm := agent.NewWorkingMemory()
	// 5 system (skipped) + 12 real → 10 kept
	for range 5 {
		wm.Update(&repository.Message{SenderID: "system"})
	}
	for range 12 {
		wm.Update(&repository.Message{SenderID: "agent"})
	}
	assert.Len(t, wm.RecentSpeakers, 10)
}

func TestPromptBuilder_EmptyPersona(t *testing.T) {
	profile := makeTestProfile()
	profile.Personality = agent.PersonalityConfig{}
	prompt := agent.NewPromptBuilder(profile).WithCorp("Corp", "Mission").Build()
	assert.NotEmpty(t, prompt)
	assert.Contains(t, prompt, "Alice")
}

// --- Temperament tests ---

func TestTemperament_Temperature(t *testing.T) {
	tests := []struct {
		name        string
		temperament agent.Temperament
		wantTemp    float64
	}{
		{"steady", agent.TemperamentSteady, 0.3},
		{"balanced", agent.TemperamentBalanced, 0.6},
		{"lively", agent.TemperamentLively, 0.9},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantTemp, tt.temperament.Temperature())
		})
	}
}

func TestTemperament_UnknownDefaultsToBalanced(t *testing.T) {
	unknown := agent.Temperament("unknown")
	assert.Equal(t, 0.6, unknown.Temperature())
}

func TestTemperament_EmptyDefaultsToBalanced(t *testing.T) {
	empty := agent.Temperament("")
	assert.Equal(t, 0.6, empty.Temperature())
}

func TestTemperament_Constants(t *testing.T) {
	assert.Equal(t, agent.Temperament("steady"), agent.TemperamentSteady)
	assert.Equal(t, agent.Temperament("balanced"), agent.TemperamentBalanced)
	assert.Equal(t, agent.Temperament("lively"), agent.TemperamentLively)
}

func TestTemperament_DistinctValues(t *testing.T) {
	steady := agent.TemperamentSteady.Temperature()
	balanced := agent.TemperamentBalanced.Temperature()
	lively := agent.TemperamentLively.Temperature()
	assert.Less(t, steady, balanced)
	assert.Less(t, balanced, lively)
}

func TestPersonalityConfig_Temperament(t *testing.T) {
	cfg := agent.PersonalityConfig{
		Persona:     "我是一个理性分析型的人，习惯用数据说话，沟通偏正式。",
		Temperament: agent.TemperamentSteady,
	}
	assert.Equal(t, agent.TemperamentSteady, cfg.Temperament)
	assert.Equal(t, 0.3, cfg.Temperament.Temperature())
}

// mockStreamingProvider implements both AIProvider and StreamingProvider.
type mockStreamingProvider struct {
	messages []provider.ProviderMessage
	tokens   []string // tokens to deliver via callback
	err      error
}

func (m *mockStreamingProvider) Name() string                 { return "mock-streaming" }
func (m *mockStreamingProvider) Ping(_ context.Context) error { return nil }
func (m *mockStreamingProvider) SupportsTools() bool          { return false }
func (m *mockStreamingProvider) Close() error                 { return nil }
func (m *mockStreamingProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return m.messages, m.err
}
func (m *mockStreamingProvider) QueryStream(_ context.Context, _ string, _ *provider.QueryOptions, callback provider.StreamCallback) ([]provider.ProviderMessage, error) {
	if m.err != nil {
		return nil, m.err
	}
	for _, tok := range m.tokens {
		callback(tok)
	}
	return m.messages, nil
}

func TestChatStream_WithStreamingProvider(t *testing.T) {
	prov := &mockStreamingProvider{
		tokens: []string{"Hello", " ", "World"},
		messages: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentText, Text: "Hello World"},
				},
			},
		},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	var deltas []string
	onDelta := func(delta string, blockType string) {
		deltas = append(deltas, delta)
		assert.Equal(t, "text", blockType)
	}
	result, err := rt.ChatStream(context.Background(), "Hi", onDelta, nil)
	assert.NoError(t, err)
	assert.Equal(t, "Hello World", result.Response)
	assert.Equal(t, []string{"Hello", " ", "World"}, deltas)
}

func TestChatStream_FallbackToSync(t *testing.T) {
	// mockProvider does NOT implement StreamingProvider
	prov := &mockProvider{
		messages: []provider.ProviderMessage{
			{
				Role: provider.RoleAssistant,
				Content: []provider.ContentBlock{
					{Type: provider.ContentText, Text: "sync response"},
				},
			},
		},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	var deltas []string
	onDelta := func(delta string, _ string) {
		deltas = append(deltas, delta)
	}
	result, err := rt.ChatStream(context.Background(), "Hi", onDelta, nil)
	assert.NoError(t, err)
	assert.Equal(t, "sync response", result.Response)
	// Fallback emits the entire response as one delta
	assert.Equal(t, []string{"sync response"}, deltas)
}

func TestChatStream_ProviderError(t *testing.T) {
	prov := &mockStreamingProvider{err: assert.AnError}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	result, err := rt.ChatStream(context.Background(), "Hi", nil, nil)
	assert.Error(t, err)
	assert.Nil(t, result)
}

// mockThinkingProvider implements ThinkingStreamProvider: its stream
// delivers tagged thinking + text deltas.
type mockThinkingProvider struct {
	mockStreamingProvider
	blockDeltas []struct {
		text      string
		blockType string
	}
}

func (m *mockThinkingProvider) QueryStreamWithBlocks(_ context.Context, _ string, _ *provider.QueryOptions, cb provider.BlockStreamCallback) ([]provider.ProviderMessage, error) {
	if m.err != nil {
		return nil, m.err
	}
	for _, d := range m.blockDeltas {
		cb(d.text, d.blockType)
	}
	return m.messages, nil
}

// TestChatStream_WithThinkingStreamProvider verifies ChatStream prefers the
// ThinkingStreamProvider capability: thinking deltas reach onDelta tagged
// "thinking" as they stream (not only after the stream ends), while the
// returned ChatResult.Thinking still carries the assembled reasoning.
func TestChatStream_WithThinkingStreamProvider(t *testing.T) {
	prov := &mockThinkingProvider{}
	prov.tokens = []string{"unused"}
	prov.blockDeltas = []struct {
		text      string
		blockType string
	}{
		{"pondering ", "thinking"},
		{"hard", "thinking"},
		{"Answer", "text"},
	}
	prov.messages = []provider.ProviderMessage{
		{
			Role: provider.RoleAssistant,
			Content: []provider.ContentBlock{
				{Type: provider.ContentThinking, Text: "pondering hard"},
				{Type: provider.ContentText, Text: "Answer"},
			},
		},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)

	type tagged struct {
		delta, blockType string
	}
	var got []tagged
	onDelta := func(delta string, blockType string) {
		got = append(got, tagged{delta, blockType})
	}
	result, err := rt.ChatStream(context.Background(), "Hi", onDelta, nil)
	assert.NoError(t, err)
	assert.Equal(t, []tagged{
		{"pondering ", "thinking"},
		{"hard", "thinking"},
		{"Answer", "text"},
	}, got, "thinking deltas must stream live, tagged, before the text")
	assert.Equal(t, "Answer", result.Response)
	assert.Equal(t, "pondering hard", result.Thinking)
}
