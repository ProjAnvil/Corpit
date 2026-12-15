package mcp

// Regression tests for the independent review findings: transport-level
// authentication on the stateless endpoint, dual-track protocol versions,
// per-request turn identity on the HTTP path, and replay observability.

import (
	"context"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/observer"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

const mcStatelessToolCallBody = `{"jsonrpc":"2.0","id":1,"method":"tools/call",` +
	`"params":{"name":"mc_sec_tool"},` +
	`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}`

func mcStatelessSecurityEnv(t *testing.T) (*mcTestEnv, *fiber.App, *int) {
	t.Helper()
	env := mcNewEnv(t)
	calls := 0
	env.server.tools.Register(ToolSchema{Name: "mc_sec_tool"},
		func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
			calls++
			return "ok", nil
		})
	app := fiber.New()
	env.server.RegisterRoutes(app)
	return env, app, &calls
}

func TestStatelessEndpointRejectsMissingSessionToken(t *testing.T) {
	_, app, calls := mcStatelessSecurityEnv(t)
	out, status := mcStatelessRaw(t, app, nil, mcStatelessToolCallBody)
	assert.True(t, status == 401 || (out.Error != nil && out.Error.Code == -32000),
		"a request without a session token must be rejected")
	assert.Equal(t, 0, *calls, "an unauthenticated request must not execute any tool")
}

func TestStatelessEndpointRejectsInvalidSessionToken(t *testing.T) {
	_, app, calls := mcStatelessSecurityEnv(t)
	out, status := mcStatelessRaw(t, app,
		map[string]string{"X-MCP-Session": "bogus-token"}, mcStatelessToolCallBody)
	assert.True(t, status == 401 || (out.Error != nil && out.Error.Code == -32000),
		"an unknown session token must be rejected")
	assert.Equal(t, 0, *calls, "a bad token must not execute any tool")
}

func TestStatelessEndpointRejectsEnumerableAgentID(t *testing.T) {
	env, app, calls := mcStatelessSecurityEnv(t)
	// Agent IDs are enumerable via /api/v1/agents and must not be an identity
	// credential on their own.
	out, status := mcStatelessRaw(t, app,
		map[string]string{"X-Agent-ID": env.agents["CEO"].ID}, mcStatelessToolCallBody)
	assert.True(t, status == 401 || (out.Error != nil && out.Error.Code == -32000),
		"an enumerable agent ID must not grant access")
	assert.Equal(t, 0, *calls, "an impersonated agent ID must not execute any tool")
}

func TestStatelessEndpointAcceptsValidSessionToken(t *testing.T) {
	env, app, calls := mcStatelessSecurityEnv(t)
	out := mcStatelessRequest(t, app, env.mcSession("CEO").SessionID, mcStatelessToolCallBody)
	require.Nil(t, out.Error, "a valid session token must allow tools/call: %+v", out.Error)
	assert.Equal(t, 1, *calls, "the authenticated tool must execute once")
}

func TestHTTPPathUsesRequestIdentityNotTimeWindow(t *testing.T) {
	env := mcNewEnv(t)
	calls := 0
	env.server.tools.Register(ToolSchema{Name: "mc_http_write"},
		func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
			calls++
			return map[string]any{"n": calls}, nil
		})
	sess := env.mcSession("CEO")
	params := mcMustJSON(t, toolCallParams{Name: "mc_http_write", Arguments: map[string]any{"x": 1}})
	ctx := context.Background()

	first := env.server.dispatch(ctx, sess.SessionID,
		&jsonrpcRequest{ID: float64(1), Method: "tools/call", Params: params})
	require.Nil(t, first.Error)
	second := env.server.dispatch(ctx, sess.SessionID,
		&jsonrpcRequest{ID: float64(2), Method: "tools/call", Params: params})
	require.Nil(t, second.Error)
	assert.Equal(t, 2, calls, "distinct requests must not silently replay a write result")
	assert.NotEqual(t, toJSON(first.Result), toJSON(second.Result),
		"a second request must not see a stale cached result")

	again := env.server.dispatch(ctx, sess.SessionID,
		&jsonrpcRequest{ID: float64(1), Method: "tools/call", Params: params})
	require.Nil(t, again.Error)
	assert.Equal(t, 2, calls, "retrying the same JSON-RPC id must replay instead of re-executing")

	logs, err := repository.NewAuditLogRepo(env.db.DB).ListByAgentID(ctx, sess.AgentID, 50)
	require.NoError(t, err)
	for _, l := range logs {
		assert.NotEqual(t, "mcp:idempotency_turn_id_degraded", l.Action,
			"the HTTP path must supply a real request identity, not a time-window fallback")
	}
}

func TestDualTrack_LegacyInitializeReportsLegacyVersion(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)

	resp := mcBareServer().dispatch(context.Background(), "",
		&jsonrpcRequest{Method: "initialize"})
	require.Nil(t, resp.Error)
	result, ok := resp.Result.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, legacyProtocolVersion, result["protocolVersion"],
		"legacy initialize must keep answering 2024-11-05 for the WoCA client")

	stateless := mcStatelessRequest(t, app, env.mcSession("CEO").SessionID,
		`{"jsonrpc":"2.0","id":3,"method":"server/discover",`+
			`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}`)
	require.Nil(t, stateless.Error)
	discover, ok := stateless.Result.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "2026-07-28", discover["protocolVersion"],
		"the stateless discover result must advertise 2026-07-28")
}

func TestDualTrack_ServerDiscoverStatelessOnly(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)
	env.mcSession("CEO")

	legacy := env.server.dispatch(context.Background(), "",
		&jsonrpcRequest{Method: "server/discover"})
	require.NotNil(t, legacy.Error, "server/discover must not be served on the legacy route")
	assert.Equal(t, -32601, legacy.Error.Code)

	stateless := mcStatelessRequest(t, app, env.mcSession("CEO").SessionID,
		`{"jsonrpc":"2.0","id":4,"method":"server/discover",`+
			`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}`)
	require.Nil(t, stateless.Error, "server/discover must be served on POST /mcp")
}

func TestReplayIsObservedAsIdempotentReplay(t *testing.T) {
	env := mcNewEnv(t)
	env.server.tools.Register(ToolSchema{Name: "mc_replay_obs"},
		func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
			return "ok", nil
		})
	rec := &mcObsRecorder{}
	env.server.AddToolObserver(rec)
	h := env.server.bridgeHandler(env.mcSession("CEO"), "mc_replay_obs")
	ctx := WithTurnID(context.Background(), "turn-replay")

	_, err := h(ctx, nil)
	require.NoError(t, err)
	_, err = h(ctx, nil)
	require.NoError(t, err)

	_, ends := rec.snapshot()
	require.Len(t, ends, 2, "both the execution and the replay must be observed")
	assert.Equal(t, observer.ToolStatusOK, ends[0].Status)
	assert.Equal(t, "idempotent_replay", ends[1].Status,
		"a cached replay must be labelled, not reported as a fresh ok execution")
}
