package memory_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupMemoryTest(t *testing.T) *memory.Manager {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })
	return memory.NewManager(db.DB)
}

func TestManager_StoreAndSearch(t *testing.T) {
	mgr := setupMemoryTest(t)
	ctx := context.Background()

	mem, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "Go uses goroutines for concurrency", 0.9, nil)
	require.NoError(t, err)
	assert.NotEmpty(t, mem.ID)

	results, err := mgr.Search(ctx, "agent-1", memory.ScopeAgent, "goroutines concurrency", 5)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(results), 1)
	assert.Contains(t, results[0].Content, "goroutines")
}

func TestManager_Delete(t *testing.T) {
	mgr := setupMemoryTest(t)
	ctx := context.Background()

	mem, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "test data", 0.5, nil)
	require.NoError(t, err)

	require.NoError(t, mgr.Delete(ctx, mem.ID))

	results, err := mgr.Search(ctx, "agent-1", memory.ScopeAgent, "test data", 5)
	require.NoError(t, err)
	assert.Len(t, results, 0)
}

func TestManager_Reflect(t *testing.T) {
	mgr := setupMemoryTest(t)
	ctx := context.Background()

	_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "Python is interpreted", 0.7, nil)
	require.NoError(t, err)
	_, err = mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "Go is compiled", 0.8, nil)
	require.NoError(t, err)

	// Use a search term FTS5 can match
	text, err := mgr.Reflect(ctx, "agent-1", memory.ScopeAgent, "compiled")
	require.NoError(t, err)
	assert.NotEmpty(t, text)
	assert.Contains(t, text, "Go is compiled")
}

func TestManager_Scopes(t *testing.T) {
	mgr := setupMemoryTest(t)
	ctx := context.Background()

	_, err := mgr.Store(ctx, "agent-1", memory.ScopeAgent, "fact", "agent memory", 0.5, nil)
	require.NoError(t, err)
	_, err = mgr.Store(ctx, "room-1", memory.ScopeRoom, "fact", "room memory", 0.5, nil)
	require.NoError(t, err)

	agentMems, err := mgr.Search(ctx, "agent-1", memory.ScopeAgent, "memory", 10)
	require.NoError(t, err)
	assert.Len(t, agentMems, 1)
	assert.Contains(t, agentMems[0].Content, "agent")

	roomMems, err := mgr.Search(ctx, "room-1", memory.ScopeRoom, "memory", 10)
	require.NoError(t, err)
	assert.Len(t, roomMems, 1)
	assert.Contains(t, roomMems[0].Content, "room")
}
