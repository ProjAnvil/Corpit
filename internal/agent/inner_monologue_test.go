package agent_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// monologueMockProvider implements provider.AIProvider for inner monologue tests.
type monologueMockProvider struct {
	response string
}

func (m *monologueMockProvider) Name() string               { return "mock" }
func (m *monologueMockProvider) Ping(context.Context) error { return nil }
func (m *monologueMockProvider) SupportsTools() bool        { return false }
func (m *monologueMockProvider) Close() error               { return nil }
func (m *monologueMockProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return []provider.ProviderMessage{
		{
			Role: provider.RoleAssistant,
			Content: []provider.ContentBlock{
				{Type: provider.ContentText, Text: m.response},
			},
		},
	}, nil
}

func TestDeliberate_Reply(t *testing.T) {
	prov := &monologueMockProvider{
		response: `{"thinking":"The user is asking about my area of expertise.","action":"REPLY","reason":"Relevant to my skills","content":"I can help with that!"}`,
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "TestAgent", Role: "engineer"},
		Message:    &repository.Message{Content: "Need help with golang", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "manager",
		GraphScore: 0.5,
	}

	result := im.Deliberate(context.Background(), input)
	assert.Equal(t, "REPLY", result.Action)
	assert.NotEmpty(t, result.Content)
	assert.NotEmpty(t, result.Thinking)
}

func TestDeliberate_Silence(t *testing.T) {
	prov := &monologueMockProvider{
		response: `{"thinking":"This isn't relevant to me.","action":"SILENCE","reason":"Not my area","content":""}`,
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "TestAgent", Role: "engineer"},
		Message:    &repository.Message{Content: "Let's discuss marketing", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "marketer",
		GraphScore: 0.1,
	}

	result := im.Deliberate(context.Background(), input)
	assert.Equal(t, "SILENCE", result.Action)
}

func TestDeliberate_MalformedJSON(t *testing.T) {
	prov := &monologueMockProvider{
		response: `Not a valid JSON at all {broken`,
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "TestAgent", Role: "engineer"},
		Message:    &repository.Message{Content: "Hello", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "user",
	}

	result := im.Deliberate(context.Background(), input) // should not error, just fallback
	assert.Equal(t, "SILENCE", result.Action)
}

func TestDeliberate_JSONInMarkdown(t *testing.T) {
	prov := &monologueMockProvider{
		response: "Here's my thinking:\n```json\n" +
			`{"thinking":"Let me think...","action":"REPLY","reason":"Relevant","content":"Sure!"}` +
			"\n```\n",
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "TestAgent", Role: "engineer"},
		Message:    &repository.Message{Content: "Help me", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "user",
	}

	result := im.Deliberate(context.Background(), input)
	assert.Equal(t, "REPLY", result.Action)
	assert.Equal(t, "Sure!", result.Content)
}

func TestWorkingMemory_Update(t *testing.T) {
	wm := agent.NewWorkingMemory()

	for i := 0; i < 12; i++ {
		wm.Update(&repository.Message{SenderID: "agent" + string(rune('A'+i))})
	}

	assert.Len(t, wm.RecentSpeakers, 10) // capped at 10
}

func TestWorkingMemory_SkipSystem(t *testing.T) {
	wm := agent.NewWorkingMemory()
	wm.Update(&repository.Message{SenderID: "system"})
	assert.Empty(t, wm.RecentSpeakers)
}

func TestWorkingMemory_SetTopicSummary(t *testing.T) {
	wm := agent.NewWorkingMemory()
	wm.SetTopicSummary("discussing architecture")
	assert.Equal(t, "discussing architecture", wm.CurrentTopicSummary)
}

func TestDeliberate_WithMemoryHits(t *testing.T) {
	prov := &monologueMockProvider{
		response: `{"thinking":"I recall past interactions and relevant knowledge.","action":"REPLY","reason":"Memory enriched decision","content":"Based on our history, I agree."}`,
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "MemAgent", Role: "analyst"},
		Message:    &repository.Message{Content: "Should we use Kafka?", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "engineer",
		GraphScore: 0.6,
		EpisodicHits: []memory.SearchResult{
			{Category: "episodic", Content: "User1 and I discussed streaming last week"},
		},
		SemanticHits: []memory.SearchResult{
			{Category: "knowledge", Content: "Kafka is a distributed streaming platform"},
			{Category: "knowledge", Content: "We evaluated Kafka vs Pulsar Q3"},
		},
	}

	result := im.Deliberate(context.Background(), input)
	assert.Equal(t, "REPLY", result.Action)
	assert.NotEmpty(t, result.Content)
}

func TestRetrieveMemories(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	// LadyM-backed manager (DSN_38): hermetic — hashing embedding + temp-dir
	// SQLite file.
	ladymEng, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:        db.DB,
		CorpID:    "corp-monologue",
		CorpName:  "corp-monologue",
		ConfigJSON: `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.ToSlash(filepath.Join(t.TempDir(), "ladym.db")) + `"}}}`,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = ladymEng.Close() })
	memMgr := memory.NewManagerWithEngine(ladymEng, db.DB)

	// Store some test memories
	ctx := context.Background()
	_, err = memMgr.Store(ctx, "agent-1", memory.ScopeAgent, "episodic", "interaction with Alice about API design", 0.7, nil)
	require.NoError(t, err)
	_, err = memMgr.Store(ctx, "agent-1", memory.ScopeAgent, "knowledge", "Kafka supports exactly-once semantics in streaming", 0.8, nil)
	require.NoError(t, err)

	prov := &monologueMockProvider{response: `{"action":"SILENCE","reason":"test"}`}
	im := agent.NewInnerMonologue(prov, memMgr, nil)

	episodic, semantic, err := im.RetrieveMemories(ctx, "agent-1", "Alice", "Kafka")
	require.NoError(t, err)

	// At least one episodic hit should match "interaction with Alice"
	assert.NotEmpty(t, episodic, "should find episodic memories about Alice")
	// At least one semantic hit should match "Kafka"
	assert.NotEmpty(t, semantic, "should find semantic memories about Kafka")
}

func TestRetrieveMemories_NilManager(t *testing.T) {
	prov := &monologueMockProvider{response: `{"action":"SILENCE","reason":"test"}`}
	im := agent.NewInnerMonologue(prov, nil, nil)

	episodic, semantic, err := im.RetrieveMemories(context.Background(), "agent-1", "Alice", "topic")
	require.NoError(t, err)
	assert.Nil(t, episodic)
	assert.Nil(t, semantic)
}

// --- Boundary case tests ---

func TestDeliberate_EmptyContent(t *testing.T) {
	prov := &monologueMockProvider{
		response: `{"thinking":"","action":"SILENCE","reason":"Empty","content":""}`,
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "Test", Role: "engineer"},
		Message:    &repository.Message{Content: "", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "user",
	}

	result := im.Deliberate(context.Background(), input)
	assert.Equal(t, "SILENCE", result.Action)
}

func TestDeliberate_LargeJSONResponse(t *testing.T) {
	longContent := strings.Repeat("A", 10000)
	prov := &monologueMockProvider{
		response: `{"thinking":"Deep analysis","action":"REPLY","reason":"Important","content":"` + longContent + `"}`,
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "Test", Role: "engineer"},
		Message:    &repository.Message{Content: "question", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "user",
	}

	result := im.Deliberate(context.Background(), input)
	assert.Equal(t, "REPLY", result.Action)
	assert.Len(t, result.Content, 10000)
}

func TestDeliberate_ProviderError(t *testing.T) {
	prov := &monologueErrorProvider{err: assert.AnError}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "Test", Role: "engineer"},
		Message:    &repository.Message{Content: "hello", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "user",
	}

	result := im.Deliberate(context.Background(), input) // should not propagate; returns SILENCE
	assert.Equal(t, "SILENCE", result.Action)
}

func TestDeliberate_JSONWithExtraFields(t *testing.T) {
	prov := &monologueMockProvider{
		response: `{"thinking":"thinking","action":"REPLY","reason":"reason","content":"answer","extra_field":"ignored"}`,
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "Test", Role: "engineer"},
		Message:    &repository.Message{Content: "hello", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "user",
	}

	result := im.Deliberate(context.Background(), input)
	assert.Equal(t, "REPLY", result.Action)
	assert.Equal(t, "answer", result.Content)
}

func TestDeliberate_PartialJSON(t *testing.T) {
	prov := &monologueMockProvider{
		response: `Some text before {"action":"REPLY","content":"found it"} and after`,
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "Test", Role: "engineer"},
		Message:    &repository.Message{Content: "hello", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "user",
	}

	result := im.Deliberate(context.Background(), input)
	// Should extract JSON from the middle of the text
	assert.Equal(t, "REPLY", result.Action)
}

// multiBlockMockProvider simulates a provider that returns multiple content blocks
// (e.g. thinking + text + tool_use + text) in a single response.
type multiBlockMockProvider struct {
	blocks []provider.ContentBlock
}

func (m *multiBlockMockProvider) Name() string               { return "mock-multi" }
func (m *multiBlockMockProvider) Ping(context.Context) error { return nil }
func (m *multiBlockMockProvider) SupportsTools() bool        { return false }
func (m *multiBlockMockProvider) Close() error               { return nil }
func (m *multiBlockMockProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return []provider.ProviderMessage{
		{
			Role:    provider.RoleAssistant,
			Content: m.blocks,
		},
	}, nil
}

// TestDeliberate_MultiBlockSelfCorrection tests that when the LLM generates multiple
// JSON blocks (e.g. tries a tool, fails, then self-corrects), ALL REPLY contents
// are concatenated so the user sees the full response flow.
func TestDeliberate_MultiBlockSelfCorrection(t *testing.T) {
	prov := &multiBlockMockProvider{
		blocks: []provider.ContentBlock{
			{Type: provider.ContentThinking, Text: "Let me try to check room members..."},
			{Type: provider.ContentText, Text: "```json\n" +
				`{"thinking":"I'll check the room members.","action":"REPLY","reason":"User asked","content":"Let me check the room members."}` +
				"\n```"},
			{Type: provider.ContentThinking, Text: "I realize I don't have that tool. Let me give a direct answer."},
			{Type: provider.ContentText, Text: "```json\n" +
				`{"thinking":"I don't have the tool to check members.","action":"REPLY","reason":"Cannot use tool","content":"Sorry, I cannot check the room members directly. Please use the system interface."}` +
				"\n```"},
		},
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "TestAgent", Role: "ceo"},
		Message:    &repository.Message{Content: "Is Bob in the room?", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "user",
		GraphScore: 0.5,
	}

	result := im.Deliberate(context.Background(), input)
	assert.Equal(t, "REPLY", result.Action)
	// Should contain BOTH blocks' content, concatenated
	assert.Contains(t, result.Content, "Let me check the room members.")
	assert.Contains(t, result.Content, "Sorry, I cannot check")
}

// TestDeliberate_MultiBlockSilenceOverridesReply tests that if the last JSON block
// is SILENCE, it overrides earlier REPLY blocks — but content is still collected.
func TestDeliberate_MultiBlockSilenceOverridesReply(t *testing.T) {
	prov := &multiBlockMockProvider{
		blocks: []provider.ContentBlock{
			{Type: provider.ContentText, Text: `{"thinking":"Maybe I should reply...","action":"REPLY","reason":"Initial thought","content":"Here's my answer."}`},
			{Type: provider.ContentText, Text: `{"thinking":"Actually this isn't my area.","action":"SILENCE","reason":"Not relevant","content":""}`},
		},
	}
	im := agent.NewInnerMonologue(prov, nil, nil)

	input := &agent.MonologueInput{
		Agent:      &agent.Profile{Name: "TestAgent", Role: "engineer"},
		Message:    &repository.Message{Content: "Question", SenderID: "user1", CreatedAt: time.Now()},
		SenderName: "User1",
		SenderRole: "user",
	}

	result := im.Deliberate(context.Background(), input)
	// Last block says SILENCE, so final action is SILENCE
	assert.Equal(t, "SILENCE", result.Action)
	// But the earlier REPLY content is still preserved
	assert.Contains(t, result.Content, "Here's my answer.")
}

func TestWorkingMemory_UpdatePreservesOrder(t *testing.T) {
	wm := agent.NewWorkingMemory()
	wm.Update(&repository.Message{SenderID: "alice"})
	wm.Update(&repository.Message{SenderID: "bob"})
	wm.Update(&repository.Message{SenderID: "carol"})

	assert.Equal(t, []string{"alice", "bob", "carol"}, wm.RecentSpeakers)
}

// monologueErrorProvider is a mock that returns errors.
type monologueErrorProvider struct {
	err error
}

func (m *monologueErrorProvider) Name() string               { return "mock-error" }
func (m *monologueErrorProvider) Ping(context.Context) error { return nil }
func (m *monologueErrorProvider) SupportsTools() bool        { return false }
func (m *monologueErrorProvider) Close() error               { return nil }
func (m *monologueErrorProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, m.err
}
