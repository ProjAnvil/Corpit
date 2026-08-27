package memory_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockProvider implements provider.AIProvider for tests.
type mockProvider struct {
	response   string
	err        error
	lastPrompt string
}

func (m *mockProvider) Name() string { return "mock" }
func (m *mockProvider) Ping(ctx context.Context) error {
	return nil
}
func (m *mockProvider) QuerySync(_ context.Context, prompt string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	m.lastPrompt = prompt
	if m.err != nil {
		return nil, m.err
	}
	return []provider.ProviderMessage{{
		Role: provider.RoleAssistant,
		Content: []provider.ContentBlock{{
			Type: provider.ContentText,
			Text: m.response,
		}},
	}}, nil
}
func (m *mockProvider) SupportsTools() bool { return false }
func (m *mockProvider) Close() error        { return nil }

func setupDistillTest(t *testing.T) *memory.Manager {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })
	return newTestManager(t, db, "corp-distill")
}

func TestDistill_ExtractsFacts(t *testing.T) {
	mgr := setupDistillTest(t)
	ctx := context.Background()

	// Seed episodic memories
	_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "episodic", "Had a meeting with Alice about project deadline", 0.5, nil)
	require.NoError(t, err)
	_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "episodic", "Bob said the backend needs refactoring", 0.5, nil)
	require.NoError(t, err)

	mock := &mockProvider{
		response: `[{"content":"Project deadline discussed with Alice","importance":0.8,"tags":["project","deadline"]},{"content":"Backend needs refactoring according to Bob","importance":0.7,"tags":["backend","refactor"]}]`,
	}

	d := memory.NewDistiller(mgr, mock)
	result, err := d.Distill(ctx, "agent-1", 10)
	require.NoError(t, err)
	assert.Equal(t, 2, result.ExtractedCount)
	assert.Equal(t, "agent-1", result.AgentID)
}

func TestDistill_NoEpisodicMemories(t *testing.T) {
	mgr := setupDistillTest(t)
	ctx := context.Background()

	mock := &mockProvider{response: `[]`}
	d := memory.NewDistiller(mgr, mock)
	result, err := d.Distill(ctx, "agent-1", 10)
	require.NoError(t, err)
	assert.Equal(t, 0, result.ExtractedCount)
}

// TestDistill_InputSelectsByCategoryNotQuery pins the Distiller input fix: the
// episodic input set is selected by the category column, not by a semantic
// search query. Under the legacy "category:episodic" search-query selection,
// a non-episodic memory whose content merely contains those words would leak
// into the distillation prompt while real episodic memories could be missed.
func TestDistill_InputSelectsByCategoryNotQuery(t *testing.T) {
	mgr := setupDistillTest(t)
	ctx := context.Background()

	// Real episodic memory whose content shares no vocabulary with the old query.
	_, err := mgr.Store(ctx, "agent-cat", memory.ScopeAgent, "episodic", "pair programmed on the parser bug", 0.5, nil)
	require.NoError(t, err)
	// Decoy: semantic fact whose content echoes the legacy query string.
	_, err = mgr.Store(ctx, "agent-cat", memory.ScopeAgent, "fact", "the category episodic label is metadata", 0.5, nil)
	require.NoError(t, err)

	mock := &mockProvider{response: `[]`}
	d := memory.NewDistiller(mgr, mock)
	_, err = d.Distill(ctx, "agent-cat", 10)
	require.NoError(t, err)
	assert.Contains(t, mock.lastPrompt, "pair programmed on the parser bug")
	assert.NotContains(t, mock.lastPrompt, "the category episodic label is metadata")
}

func TestDistill_NilProvider(t *testing.T) {
	mgr := setupDistillTest(t)
	ctx := context.Background()

	d := memory.NewDistiller(mgr, nil)
	result, err := d.Distill(ctx, "agent-1", 10)
	require.NoError(t, err)
	assert.Equal(t, 0, result.ExtractedCount)
}

func TestDistill_LLMError(t *testing.T) {
	mgr := setupDistillTest(t)
	ctx := context.Background()

	_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "episodic", "some memory", 0.5, nil)
	require.NoError(t, err)

	mock := &mockProvider{err: fmt.Errorf("provider down")}
	d := memory.NewDistiller(mgr, mock)
	_, err = d.Distill(ctx, "agent-1", 10)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "llm distill")
}

func TestDistill_MalformedResponse(t *testing.T) {
	mgr := setupDistillTest(t)
	ctx := context.Background()

	_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "episodic", "some memory", 0.5, nil)
	require.NoError(t, err)

	mock := &mockProvider{response: "not json at all"}
	d := memory.NewDistiller(mgr, mock)
	result, err := d.Distill(ctx, "agent-1", 10)
	require.NoError(t, err)
	assert.Equal(t, 0, result.ExtractedCount)
}

func TestDistill_ClampsImportance(t *testing.T) {
	mgr := setupDistillTest(t)
	ctx := context.Background()

	_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "episodic", "something happened", 0.5, nil)
	require.NoError(t, err)

	mock := &mockProvider{
		response: `[{"content":"fact one","importance":1.5,"tags":[]},{"content":"fact two","importance":-0.3,"tags":[]}]`,
	}
	d := memory.NewDistiller(mgr, mock)
	result, err := d.Distill(ctx, "agent-1", 10)
	require.NoError(t, err)
	assert.Equal(t, 2, result.ExtractedCount)
}
