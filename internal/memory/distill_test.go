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
	response string
	err      error
}

func (m *mockProvider) Name() string { return "mock" }
func (m *mockProvider) Ping(ctx context.Context) error {
	return nil
}
func (m *mockProvider) QuerySync(_ context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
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
	return memory.NewManager(db.DB)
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
