package agent

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// covStubProvider is a minimal AIProvider used only to exercise runtime
// accessors that need a non-nil provider.
type covStubProvider struct{}

func (covStubProvider) Query(context.Context, string, *provider.QueryOptions, provider.StreamCallback) ([]provider.ProviderMessage, error) {
	return nil, nil
}
func (covStubProvider) Name() string               { return "cov-stub" }
func (covStubProvider) Ping(context.Context) error { return nil }
func (covStubProvider) QuerySync(context.Context, string, *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return nil, nil
}
func (covStubProvider) SupportsTools() bool { return false }
func (covStubProvider) Close() error        { return nil }

func TestRuntimeAccessorsAndOptions(t *testing.T) {
	prof := Profile{ID: "a1", Name: "Alice", Role: "Engineer"}
	rt := NewRuntime(prof, nil, nil)

	assert.False(t, rt.HasProvider(), "nil provider must report HasProvider=false")
	assert.Equal(t, "", rt.CurrentRoom())

	rt = rt.WithWorkspace("/tmp/ws")
	assert.Equal(t, "/tmp/ws", rt.WorkspaceDir)
	rt = rt.WithCurrentRoom("room-1")
	assert.Equal(t, "room-1", rt.CurrentRoom())

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	rt = rt.WithCorpLogger(quiet)
	require.NotNil(t, rt.corpLogger)
	for _, lvl := range []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
		rt.logCorp(lvl, "msg", "k", "v")
	}

	rt2 := NewRuntime(prof, covStubProvider{}, nil)
	assert.True(t, rt2.HasProvider())
	assert.Equal(t, provider.AIProvider(covStubProvider{}), rt2.GetProvider())
}

func TestRuntimeStatusTransitions(t *testing.T) {
	rt := NewRuntime(Profile{ID: "a2"}, nil, nil)

	assert.Equal(t, StatusIdle, rt.GetStatus())
	assert.True(t, rt.CompareAndSwapStatus(StatusIdle, StatusThinking), "idle→thinking CAS must succeed")
	assert.False(t, rt.CompareAndSwapStatus(StatusIdle, StatusWorking), "second CAS from idle must fail")
	assert.Equal(t, StatusThinking, rt.GetStatus())

	rt.SetStatus(StatusWorking)
	assert.Equal(t, StatusWorking, rt.GetStatus())
}

func TestPromptBuilderMemoryAndDynamicLayers(t *testing.T) {
	prof := Profile{ID: "a3", Name: "Bob", Role: "CTO"}
	b := NewPromptBuilder(prof).
		WithMemories([]MemorySnippet{
			{Category: "preference", Importance: 0.9, Content: "prefers bullet points"},
		}).
		WithToolPrefix("mcp__srv__").
		WithDynamicPersonality(&DynamicOffsets{ContextSnippet: "trust is high"})
	prompt := b.Build()

	assert.Contains(t, prompt, "Your Memories")
	assert.Contains(t, prompt, "prefers bullet points")
	assert.Contains(t, prompt, "Relationship Context")
	assert.Contains(t, prompt, "trust is high")

	// Without memories/offsets the corresponding layers disappear.
	bare := NewPromptBuilder(prof).Build()
	assert.NotContains(t, bare, "Your Memories")
	assert.NotContains(t, bare, "Relationship Context")
}

// newCovMemMgr builds a LadyM-backed manager on an in-memory corp DB plus a
// temp ladym.db file (hermetic; never touches ~/.corpit).
func newCovMemMgr(t *testing.T) *memory.Manager {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	eng, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:       db.DB,
		CorpID:   "cov-corp",
		CorpName: "cov-corp",
		ConfigJSON: `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.ToSlash(filepath.Join(t.TempDir(), "ladym.db")) + `"}}}`,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = eng.Close() })
	return memory.NewManagerWithEngine(eng, db.DB)
}

func TestRetrieveMemories_SearchErrorsDegradeToEmpty(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	eng, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:       db.DB,
		CorpID:   "cov-corp-err",
		CorpName: "cov-corp-err",
		ConfigJSON: `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.ToSlash(filepath.Join(t.TempDir(), "ladym.db")) + `"}}}`,
	})
	require.NoError(t, err)
	memMgr := memory.NewManagerWithEngine(eng, db.DB)
	// Close the engine so every Search fails; RetrieveMemories must swallow
	// the errors and return empty slices.
	require.NoError(t, eng.Close())

	im := NewInnerMonologue(covStubProvider{}, memMgr, slog.New(slog.NewTextHandler(io.Discard, nil)))
	episodic, semantic, err := im.RetrieveMemories(context.Background(), "a", "Bob", "anything")
	require.NoError(t, err)
	assert.Empty(t, episodic)
	assert.Empty(t, semantic)
}

func TestCreateMemoryToolsRoundTrip(t *testing.T) {
	memMgr := newCovMemMgr(t)
	rt := NewRuntime(Profile{ID: "mem-agent", Name: "MemAgent"}, covStubProvider{}, memMgr)
	rt = rt.WithWorkspace(t.TempDir())

	tools := rt.CreateMemoryTools()
	require.Len(t, tools, 4)
	byName := map[string]provider.ToolDefinition{}
	for _, tl := range tools {
		byName[tl.Name] = tl
	}
	ctx := context.Background()

	// remember → recall → forget round-trip.
	rememberOut, err := byName["remember"].Handler(ctx, map[string]any{
		"content": "Kafka delivers logs", "category": "fact", "importance": 0.8,
	})
	require.NoError(t, err)
	assert.Contains(t, fmtText(rememberOut), "Memory stored")

	out, err := byName["recall"].Handler(ctx, map[string]any{"query": "Kafka", "limit": float64(5)})
	require.NoError(t, err)
	assert.Contains(t, fmtText(out), "Kafka delivers logs")

	out, err = byName["reflect"].Handler(ctx, map[string]any{"topic": "Kafka"})
	require.NoError(t, err)
	assert.NotEmpty(t, fmtText(out), "reflect must return a summary text")

	// Forget the memory stored above; parse its id from the remember output.
	id := extractMemoryID(t, rememberOut)
	out, err = byName["forget"].Handler(ctx, map[string]any{"memory_id": id})
	require.NoError(t, err)
	assert.Contains(t, fmtText(out), "deleted")
}

func TestCreateMemoryTools_ErrorPaths(t *testing.T) {
	memMgr := newCovMemMgr(t)
	rt := NewRuntime(Profile{ID: "mem-agent2"}, covStubProvider{}, memMgr)

	tools := rt.CreateMemoryTools()
	byName := map[string]provider.ToolDefinition{}
	for _, tl := range tools {
		byName[tl.Name] = tl
	}
	ctx := context.Background()

	// remember with missing category string still stores (defaults).
	out, err := byName["remember"].Handler(ctx, map[string]any{"content": "c"})
	require.NoError(t, err)
	assert.Contains(t, fmtText(out), "Memory stored")

	// recall always renders a result list header.
	out, err = byName["recall"].Handler(ctx, map[string]any{"query": "zzz"})
	require.NoError(t, err)
	assert.Contains(t, fmtText(out), "Found ")
}

// extractMemoryID pulls the id out of a remember handler result.
func extractMemoryID(t *testing.T, out map[string]any) string {
	t.Helper()
	text := fmtText(out)
	open := strings.Index(text, "id: ")
	require.GreaterOrEqual(t, open, 0, "remember output must include the id: %s", text)
	rest := text[open+4:]
	end := strings.IndexAny(rest, "))")
	require.Greater(t, end, 0)
	return rest[:end]
}

// fmtText extracts the text payload from a tool result map.
func fmtText(out map[string]any) string {
	content, _ := out["content"].([]map[string]any)
	if len(content) == 0 {
		return ""
	}
	s, _ := content[0]["text"].(string)
	return s
}
