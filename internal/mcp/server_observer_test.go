package mcp

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/observer"
)

// mcObsRecorder captures aspect callbacks for assertions.
type mcObsRecorder struct {
	mu     sync.Mutex
	starts []observer.ToolCallStart
	ends   []observer.ToolCallEnd
}

func (r *mcObsRecorder) OnToolStart(s observer.ToolCallStart) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.starts = append(r.starts, s)
}

func (r *mcObsRecorder) OnToolEnd(e observer.ToolCallEnd) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ends = append(r.ends, e)
}

func (r *mcObsRecorder) snapshot() (starts []observer.ToolCallStart, ends []observer.ToolCallEnd) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]observer.ToolCallStart{}, r.starts...), append([]observer.ToolCallEnd{}, r.ends...)
}

// ─── bridgeHandler path ─────────────────────────────────────────────

func TestMcBridgeObserverOKPath(t *testing.T) {
	env := mcNewEnv(t)
	env.server.tools.Register(ToolSchema{Name: "mc_echo"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		return map[string]any{"echo": args["msg"]}, nil
	})
	rec := &mcObsRecorder{}
	env.server.AddToolObserver(rec)

	h := env.server.bridgeHandler(env.mcSession("CEO"), "mc_echo")
	res, err := h(context.Background(), map[string]any{"msg": "hi"})
	require.NoError(t, err)
	require.NotNil(t, res)

	starts, ends := rec.snapshot()
	require.Len(t, starts, 1, "exactly one start aspect")
	require.Len(t, ends, 1, "exactly one end aspect")

	ag := env.agents["CEO"]
	start := starts[0]
	assert.Equal(t, "mc_echo", start.Tool)
	assert.Equal(t, ag.ID, start.AgentID)
	assert.Equal(t, ag.Name, start.AgentName)
	assert.Equal(t, env.corp.ID, start.CorpID)
	assert.Equal(t, map[string]any{"msg": "hi"}, start.Args)
	assert.False(t, start.At.IsZero())

	end := ends[0]
	assert.Equal(t, observer.ToolStatusOK, end.Status)
	assert.Empty(t, end.Err)
	assert.Equal(t, res, end.Result, "aspect result must be the agent-visible wrapped result")
	assert.GreaterOrEqual(t, end.Duration, time.Duration(0))
}

func TestMcBridgeObserverErrorPath(t *testing.T) {
	env := mcNewEnv(t)
	env.server.tools.Register(ToolSchema{Name: "mc_boom"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		return nil, assert.AnError
	})
	rec := &mcObsRecorder{}
	env.server.AddToolObserver(rec)

	h := env.server.bridgeHandler(env.mcSession("CEO"), "mc_boom")
	_, err := h(context.Background(), map[string]any{})
	require.Error(t, err)

	_, ends := rec.snapshot()
	require.Len(t, ends, 1)
	assert.Equal(t, observer.ToolStatusError, ends[0].Status)
	assert.Contains(t, ends[0].Err, assert.AnError.Error())
	assert.Nil(t, ends[0].Result)
}

func TestMcBridgeObserverRedactsSensitiveArgs(t *testing.T) {
	env := mcNewEnv(t)
	env.server.tools.Register(ToolSchema{Name: "mc_sec"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		return "ok", nil
	})
	rec := &mcObsRecorder{}
	env.server.AddToolObserver(rec)

	h := env.server.bridgeHandler(env.mcSession("CEO"), "mc_sec")
	_, err := h(context.Background(), map[string]any{"token": "sk-super-secret", "plain": "visible"})
	require.NoError(t, err)

	starts, ends := rec.snapshot()
	require.Len(t, starts, 1)
	require.Len(t, ends, 1)
	for _, args := range []map[string]any{starts[0].Args, ends[0].Args} {
		assert.Equal(t, "[REDACTED]", args["token"], "sensitive args must be redacted before aspects")
		assert.Equal(t, "visible", args["plain"])
	}
}

// ─── JSON-RPC (HTTP/SSE) path ───────────────────────────────────────

func TestMcHandleToolsCallObserver(t *testing.T) {
	env := mcNewEnv(t)
	env.server.tools.Register(ToolSchema{Name: "mc_rpc"}, func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
		return map[string]any{"n": args["n"]}, nil
	})
	rec := &mcObsRecorder{}
	env.server.AddToolObserver(rec)

	sess := env.mcSession("CEO")
	params, err := json.Marshal(map[string]any{"name": "mc_rpc", "arguments": map[string]any{"n": 7}})
	require.NoError(t, err)
	resp := env.server.handleToolsCall(context.Background(), sess.SessionID, &jsonrpcRequest{
		JSONRPC: "2.0",
		ID:      json.Number("1"),
		Params:  params,
	})
	require.Nil(t, resp.Error, "rpc call must succeed: %+v", resp.Error)

	starts, ends := rec.snapshot()
	require.Len(t, starts, 1)
	require.Len(t, ends, 1)
	assert.Equal(t, "mc_rpc", starts[0].Tool)
	assert.Equal(t, observer.ToolStatusOK, ends[0].Status)
	assert.NotNil(t, ends[0].Result)
	content, ok := ends[0].Result["content"].([]map[string]any)
	require.True(t, ok, "rpc path result must also be the wrapped agent view")
	assert.Contains(t, content[0]["text"], `"n":7`)
}
