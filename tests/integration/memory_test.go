//go:build integration

package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMemory_Store(t *testing.T) {
	env := SetupTestEnv(t)
	ctx := context.Background()
	mgr := env.NewMemoryManager()
	aliceID := env.AgentIDs["Alice"]

	result, err := mgr.Store(ctx, aliceID, memory.ScopeAgent, "test_category", "integration test memory", 0.75, []string{"integration"})
	require.NoError(t, err)
	require.NotEmpty(t, result.ID)

	memories, err := mgr.ListByOwner(ctx, aliceID, memory.ScopeAgent, 100)
	require.NoError(t, err)

	found := false
	for _, m := range memories {
		if m.ID == result.ID {
			found = true
			assert.Equal(t, "test_category", m.Category)
			assert.Equal(t, "integration test memory", m.Content)
			assert.InDelta(t, 0.75, m.Importance, 0.01)
			break
		}
	}
	assert.True(t, found, "newly stored memory should be found in list")
}

func TestMemory_SearchByKeyword(t *testing.T) {
	env := SetupTestEnv(t)
	ctx := context.Background()
	mgr := env.NewMemoryManager()
	aliceID := env.AgentIDs["Alice"]

	results, err := mgr.Search(ctx, aliceID, memory.ScopeAgent, "table-driven tests", 10)
	require.NoError(t, err)
	require.NotEmpty(t, results, "should find Alice's testing memory")

	found := false
	for _, r := range results {
		if r.Category == "technical" {
			found = true
			assert.Contains(t, r.Content, "table-driven tests")
		}
	}
	assert.True(t, found, "should find technical memory about table-driven tests")
}

func TestMemory_SearchEmpty(t *testing.T) {
	env := SetupTestEnv(t)
	ctx := context.Background()
	mgr := env.NewMemoryManager()

	results, err := mgr.Search(ctx, "nonexistent-agent-id", memory.ScopeAgent, "anything", 10)
	require.NoError(t, err)
	assert.Empty(t, results)
}

func TestMemory_SearchHierarchical(t *testing.T) {
	env := SetupTestEnv(t)
	ctx := context.Background()
	mgr := env.NewMemoryManager()
	aliceID := env.AgentIDs["Alice"]

	// Store a corp-scoped memory with English content (FTS5 default tokenizer handles it well)
	_, err := mgr.Store(ctx, env.CorpID, memory.ScopeCorp, "policy", "company coding standard: all public functions must have documentation comments", 0.9, []string{"policy", "coding"})
	require.NoError(t, err)

	// Hierarchical search should find both agent and corp memories
	results, err := mgr.SearchHierarchical(ctx, aliceID, "", env.DeptID, env.CorpID, "coding", 20)
	require.NoError(t, err)
	require.NotEmpty(t, results, "hierarchical search should find corp-level memory")

	// Verify we get memories from the corp scope
	hasCorpMemory := false
	for _, r := range results {
		if r.Category == "policy" {
			hasCorpMemory = true
		}
	}
	assert.True(t, hasCorpMemory, "should include corp-scoped memory in hierarchical results")
}

func TestMemory_Reflect(t *testing.T) {
	env := SetupTestEnv(t)
	ctx := context.Background()
	mgr := env.NewMemoryManager()
	aliceID := env.AgentIDs["Alice"]

	reflection, err := mgr.Reflect(ctx, aliceID, memory.ScopeAgent, "testing")
	require.NoError(t, err)
	assert.NotEmpty(t, reflection)
	assert.Contains(t, reflection, "Reflection on 'testing'")
}

func TestMemory_ReflectNoMemories(t *testing.T) {
	env := SetupTestEnv(t)
	ctx := context.Background()
	mgr := env.NewMemoryManager()

	reflection, err := mgr.Reflect(ctx, "nonexistent-id", memory.ScopeAgent, "anything")
	require.NoError(t, err)
	assert.Contains(t, reflection, "No memories found")
}

func TestMemory_SyncToFile(t *testing.T) {
	env := SetupTestEnv(t)
	ctx := context.Background()
	mgr := env.NewMemoryManager()
	aliceID := env.AgentIDs["Alice"]

	memDir := filepath.Join(env.GetAgentWorkspacePath("Alice"), "memory")
	err := mgr.SyncToFile(ctx, aliceID, memory.ScopeAgent, memDir)
	require.NoError(t, err)

	memFile := filepath.Join(memDir, "memories.md")
	data, err := os.ReadFile(memFile)
	require.NoError(t, err)

	content := string(data)
	assert.Contains(t, content, "# Agent Memories")
	assert.Contains(t, content, aliceID)
	assert.Contains(t, content, "table-driven tests")
	assert.Contains(t, content, "zerolog")
	assert.Contains(t, content, "SQLite WAL")
}

func TestMemory_ListByOwner(t *testing.T) {
	env := SetupTestEnv(t)
	ctx := context.Background()
	mgr := env.NewMemoryManager()
	aliceID := env.AgentIDs["Alice"]
	bobID := env.AgentIDs["Bob"]

	aliceMemories, err := mgr.ListByOwner(ctx, aliceID, memory.ScopeAgent, 100)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(aliceMemories), 3, "Alice should have at least 3 seeded memories")

	bobMemories, err := mgr.ListByOwner(ctx, bobID, memory.ScopeAgent, 100)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(bobMemories), 2, "Bob should have at least 2 seeded memories")
}

func TestMemory_Delete(t *testing.T) {
	env := SetupTestEnv(t)
	ctx := context.Background()
	mgr := env.NewMemoryManager()
	aliceID := env.AgentIDs["Alice"]

	result, err := mgr.Store(ctx, aliceID, memory.ScopeAgent, "temp", "to be deleted", 0.1, nil)
	require.NoError(t, err)

	err = mgr.Delete(ctx, result.ID)
	require.NoError(t, err)

	memories, err := mgr.ListByOwner(ctx, aliceID, memory.ScopeAgent, 100)
	require.NoError(t, err)
	for _, m := range memories {
		assert.NotEqual(t, result.ID, m.ID, "deleted memory should not appear")
	}
}

func TestMemoryWithRealProvider(t *testing.T) {
	SkipIfNoProvider(t)

	env := SetupTestEnv(t)
	ctx := context.Background()
	mgr := env.NewMemoryManager()
	aliceID := env.AgentIDs["Alice"]

	topMemories, err := mgr.Search(ctx, aliceID, memory.ScopeAgent, "", 5)
	require.NoError(t, err)

	var memContents []memorySnippet
	for _, m := range topMemories {
		memContents = append(memContents, memorySnippet{
			Category:   m.Category,
			Content:    m.Content,
			Importance: m.Importance,
		})
	}

	systemPrompt := buildSystemPromptWithMemories(env, memContents)

	opts := makeQueryOpts(systemPrompt)
	prov, err := env.Engine.ProviderRegistry.Create("claude", nil, opts)
	require.NoError(t, err)
	defer prov.Close()

	msgs, err := prov.QuerySync(t.Context(), "你还记得我之前提过的日志库偏好吗？", opts)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)

	response := extractText(msgs)
	assert.NotEmpty(t, response)
	t.Logf("Memory recall response: %s", response)
}
