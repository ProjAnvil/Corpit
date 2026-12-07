package mcp

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBridgeMemoizesDuplicateToolExecution(t *testing.T) {
	env := mcNewEnv(t)
	var calls atomic.Int32
	env.server.tools.Register(ToolSchema{Name: "mc_once"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		calls.Add(1)
		return map[string]any{"n": calls.Load()}, nil
	})

	h := env.server.bridgeHandler(env.mcSession("CEO"), "mc_once")
	r1, err1 := h(context.Background(), map[string]any{"k": "v"})
	r2, err2 := h(context.Background(), map[string]any{"k": "v"}) // duplicate within the turn
	require.NoError(t, err1)
	require.NoError(t, err2)

	// Side effect executed exactly once; the duplicate reuses the result.
	require.Equal(t, int32(1), calls.Load(), "duplicate execution must collapse to one side effect")
	text1 := r1["content"].([]map[string]any)[0]["text"]
	text2 := r2["content"].([]map[string]any)[0]["text"]
	assert.Equal(t, text1, text2, "duplicate call returns the memoized result verbatim")

	// A different args tuple is a fresh execution.
	_, err3 := h(context.Background(), map[string]any{"k": "other"})
	require.NoError(t, err3)
	assert.Equal(t, int32(2), calls.Load())
}
