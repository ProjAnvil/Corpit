package mcp

// Handler-level tests for the memory tools (tools_memory.go). The fixture's
// MemoryManager is backed by a real LadyM engine pinned to a temp db path, so
// store/search/recall exercise the genuine persistence path without touching
// the real ~/.corpit tree.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ─── corpit_store_memory ────────────────────────────────────────────

func TestMcToolStoreMemory(t *testing.T) {
	t.Run("memory manager unavailable", func(t *testing.T) {
		s := mcBareServer()
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_store_memory",
			map[string]any{"content": "c"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory manager not available")
	})

	t.Run("content required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_store_memory", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "content is required")
	})

	t.Run("success with defaults, overrides and tag filtering", func(t *testing.T) {
		env := mcNewEnv(t)
		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_store_memory", map[string]any{
			"content":    "decided to use xylophone42 storage engine",
			"importance": float64(0.9),
			"tags":       []any{"decision", 42, "infra"},
		})
		require.NoError(t, err)
		assert.NotEmpty(t, res["memory_id"])

		// Same call with an explicit category exercises the override branch.
		res, err = mcCall(t, env.server, env.mcSession("IC1"), "corpit_store_memory", map[string]any{
			"content":  "second entry",
			"category": "observation",
		})
		require.NoError(t, err)
		assert.NotEmpty(t, res["memory_id"])
	})
}

// ─── corpit_search_memory ───────────────────────────────────────────

func TestMcToolSearchMemory(t *testing.T) {
	t.Run("memory manager unavailable", func(t *testing.T) {
		s := mcBareServer()
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_search_memory",
			map[string]any{"query": "q"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory manager not available")
	})

	t.Run("query required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_search_memory", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "query is required")
	})

	t.Run("finds stored memory and scopes room search separately", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_store_memory", map[string]any{
			"content": "unique token xylophone42 decision",
		})
		require.NoError(t, err)

		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_search_memory",
			map[string]any{"query": "xylophone42"})
		require.NoError(t, err)
		results, ok := res["results"].([]map[string]any)
		require.True(t, ok)
		require.Len(t, results, 1)
		assert.Contains(t, results[0]["content"], "xylophone42")
		assert.Equal(t, "general", results[0]["category"])
		assert.NotNil(t, results[0]["importance"])

		// Room-scoped search sees a different owner, so the agent memory is
		// not returned — but the call still succeeds.
		res, err = mcCall(t, env.server, env.mcSession("IC1"), "corpit_search_memory",
			map[string]any{"query": "xylophone42", "room_id": "room-x"})
		require.NoError(t, err)
		assert.Empty(t, res["results"], "room scope must not leak agent memories")

		// Oversized limit clamps to 50 without failing.
		res, err = mcCall(t, env.server, env.mcSession("IC1"), "corpit_search_memory",
			map[string]any{"query": "xylophone42", "limit": float64(500)})
		require.NoError(t, err)
		assert.NotEmpty(t, res["results"])
	})
}

// ─── corpit_recall_memory ───────────────────────────────────────────

func TestMcToolRecallMemory(t *testing.T) {
	t.Run("memory manager unavailable", func(t *testing.T) {
		s := mcBareServer()
		_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_recall_memory",
			map[string]any{"topic": "t"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "memory manager not available")
	})

	t.Run("topic required", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_recall_memory", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "topic is required")
	})

	t.Run("reflects on stored memories and empty topics", func(t *testing.T) {
		env := mcNewEnv(t)
		_, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_store_memory", map[string]any{
			"content": "reflectable insight xylophone42",
		})
		require.NoError(t, err)

		res, err := mcCall(t, env.server, env.mcSession("IC1"), "corpit_recall_memory",
			map[string]any{"topic": "xylophone42"})
		require.NoError(t, err)
		reflection, _ := res["reflection"].(string)
		assert.NotEmpty(t, reflection)

		// An agent with no memories gets the explicit "no memories" answer.
		res, err = mcCall(t, env.server, env.mcSession("VP"), "corpit_recall_memory",
			map[string]any{"topic": "anything"})
		require.NoError(t, err)
		reflection, _ = res["reflection"].(string)
		assert.Contains(t, reflection, "No memories found")
	})
}
