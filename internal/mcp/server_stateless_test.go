package mcp

// Tests for the stateless POST /mcp endpoint (MCP 2026-07-28 dual-track
// upgrade). The legacy /mcp/v1/message + /sse routes are covered by
// mc_server_test.go and must keep working unchanged.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mcStatelessRequest sends a JSON-RPC body to POST /mcp. The token is an
// existing 128-bit random X-MCP-Session token; the stateless protocol has no
// session handshake, but the transport still authenticates with that header.
func mcStatelessRequest(t *testing.T, app *fiber.App, token, body string) *jsonrpcResponse {
	t.Helper()
	out, status := mcStatelessRaw(t, app, map[string]string{"X-MCP-Session": token}, body)
	require.Equal(t, 200, status, "stateless endpoint must answer 200")
	return out
}

// mcStatelessRaw drives POST /mcp with explicit headers and returns the parsed
// JSON-RPC body plus the HTTP status (used by the auth rejection tests).
func mcStatelessRaw(t *testing.T, app *fiber.App, headers map[string]string, body string) (*jsonrpcResponse, int) {
	t.Helper()
	req := httptest.NewRequest(fiber.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	require.NoError(t, err)
	var out jsonrpcResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	return &out, resp.StatusCode
}

func TestStatelessProtocolVersionIs2026_07_28(t *testing.T) {
	assert.Equal(t, "2026-07-28", protocolVersion, "server must advertise the 2026-07-28 protocol revision")
}

func TestStatelessEndpointReturnsResultType(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)
	env.mcSession("CEO") // identity cache entry; no protocol handshake

	resp := mcStatelessRequest(t, app, env.mcSession("CEO").SessionID,
		`{"jsonrpc":"2.0","id":1,"method":"ping",`+
			`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}`)
	require.Nil(t, resp.Error, "stateless ping must succeed: %+v", resp.Error)
	result, ok := resp.Result.(map[string]any)
	require.True(t, ok, "result must be a JSON object")
	assert.Equal(t, "complete", result["resultType"], "every result must carry resultType")
}

func TestStatelessVersionMismatchReturnsUnsupportedProtocolVersionError(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)
	env.mcSession("CEO") // identity cache entry; no protocol handshake

	resp := mcStatelessRequest(t, app, env.mcSession("CEO").SessionID,
		`{"jsonrpc":"2.0","id":3,"method":"ping","_meta":{`+
			`"io.modelcontextprotocol/protocolVersion":"2024-11-05"}}`)
	require.NotNil(t, resp.Error, "a mismatched protocol version must be rejected")
	assert.Contains(t, resp.Error.Message, "UnsupportedProtocolVersionError",
		"mismatch must name the protocol error")
	assert.Contains(t, resp.Error.Message, "2026-07-28",
		"the error must advertise the supported version")
}

func TestStatelessMissingVersionReturnsUnsupportedProtocolVersionError(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)
	env.mcSession("CEO") // identity cache entry; no protocol handshake

	resp := mcStatelessRequest(t, app, env.mcSession("CEO").SessionID,
		`{"jsonrpc":"2.0","id":4,"method":"ping"}`)
	require.NotNil(t, resp.Error, "a request without _meta protocolVersion must be rejected")
	assert.Contains(t, resp.Error.Message, "UnsupportedProtocolVersionError")
}

func TestStatelessServerDiscover(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)
	env.mcSession("CEO") // identity cache entry; no protocol handshake

	resp := mcStatelessRequest(t, app, env.mcSession("CEO").SessionID,
		`{"jsonrpc":"2.0","id":5,"method":"server/discover","_meta":{`+
			`"io.modelcontextprotocol/protocolVersion":"2026-07-28",`+
			`"clientCapabilities":{"tools":{}}}}`)
	require.Nil(t, resp.Error, "server/discover must succeed: %+v", resp.Error)
	result, ok := resp.Result.(map[string]any)
	require.True(t, ok, "discover result must be a JSON object")
	assert.Equal(t, "complete", result["resultType"])
	assert.Equal(t, "2026-07-28", result["protocolVersion"])
	info, ok := result["serverInfo"].(map[string]any)
	require.True(t, ok, "discover must expose serverInfo")
	assert.Equal(t, serverName, info["name"])
	assert.Equal(t, serverVersion, info["version"])
	assert.Contains(t, result, "capabilities", "discover must expose capabilities")
}

func TestInitializeOnlyServedOnLegacyRoute(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)
	env.mcSession("CEO") // identity cache entry; no protocol handshake

	resp := mcStatelessRequest(t, app, env.mcSession("CEO").SessionID,
		`{"jsonrpc":"2.0","id":6,"method":"initialize","_meta":{`+
			`"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}`)
	require.NotNil(t, resp.Error, "initialize must not be served by the stateless route")
	assert.Contains(t, resp.Error.Message, "method not found")

	legacy := httptest.NewRequest(fiber.MethodPost, "/mcp/v1/message",
		strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"initialize"}`))
	legacyResp, err := app.Test(legacy, fiber.TestConfig{Timeout: 5 * time.Second})
	require.NoError(t, err)
	var body jsonrpcResponse
	require.NoError(t, json.NewDecoder(legacyResp.Body).Decode(&body))
	assert.Nil(t, body.Error, "legacy initialize must keep working")
}

func TestStatelessTraceMetaPassedIntoContext(t *testing.T) {
	env := mcNewEnv(t)
	env.server.tools.Register(ToolSchema{Name: "mc_trace_echo"},
		func(ctx context.Context, sess *Session, args map[string]any) (any, error) {
			tc, ok := TraceContextFromContext(ctx)
			return map[string]any{
				"found":              ok,
				"traceparent":        tc.TraceParent,
				"tracestate":         tc.TraceState,
				"baggage":            tc.Baggage,
				"method":             tc.Method,
				"name":               tc.Name,
				"clientCapabilities": tc.ClientCapabilities,
			}, nil
		})
	app := fiber.New()
	env.server.RegisterRoutes(app)
	env.mcSession("CEO") // identity cache entry; no protocol handshake

	reqBody := `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"mc_trace_echo"},` +
		`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"traceparent":"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",` +
		`"tracestate":"rojo=00f067aa0ba902b7",` +
		`"baggage":"userId=alice,serverNode=DF%2028",` +
		`"clientCapabilities":{"tools":{"listChanged":true}}}}`
	req := httptest.NewRequest(fiber.MethodPost, "/mcp", strings.NewReader(reqBody))
	req.Header.Set("X-MCP-Session", env.mcSession("CEO").SessionID)
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "mc_trace_echo")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	require.NoError(t, err)

	var body jsonrpcResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	require.Nil(t, body.Error, "tools/call must succeed: %+v", body.Error)
	result, ok := body.Result.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "complete", result["resultType"], "tools/call result needs resultType")
	content, ok := result["content"].([]any)
	require.True(t, ok, "tools/call must keep the content shape")
	require.Len(t, content, 1)
	item, ok := content[0].(map[string]any)
	require.True(t, ok)
	var echo map[string]any
	require.NoError(t, json.Unmarshal([]byte(item["text"].(string)), &echo))
	assert.Equal(t, true, echo["found"], "_meta trace values must reach ctx")
	assert.Equal(t, "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", echo["traceparent"])
	assert.Equal(t, "rojo=00f067aa0ba902b7", echo["tracestate"])
	assert.Equal(t, "userId=alice,serverNode=DF%2028", echo["baggage"])
	assert.Equal(t, "tools/call", echo["method"], "Mcp-Method header should be read")
	assert.Equal(t, "mc_trace_echo", echo["name"], "Mcp-Name header should be read")
	assert.Contains(t, echo["clientCapabilities"], "tools", "clientCapabilities must be read from _meta")
}

func TestStatelessAllResultsCarryResultType(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)
	env.mcSession("CEO") // identity cache entry; no protocol handshake
	token := env.mcSession("CEO").SessionID
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}`

	for _, tc := range []struct {
		name, method string
	}{
		{"ping", "ping"},
		{"initialized", "initialized"},
		{"tools/list", "tools/list"},
		{"server/discover", "server/discover"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := mcStatelessRequest(t, app, token,
				`{"jsonrpc":"2.0","id":9,"method":"`+tc.method+`",`+meta+`}`)
			require.Nil(t, resp.Error, "%s must succeed: %+v", tc.method, resp.Error)
			result, ok := resp.Result.(map[string]any)
			require.True(t, ok, "%s result must be a JSON object", tc.method)
			assert.Equal(t, "complete", result["resultType"], "%s must carry resultType", tc.method)
		})
	}
}

func TestStatelessRequestParsesMeta(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)
	env.mcSession("CEO") // identity cache entry; no protocol handshake

	resp := mcStatelessRequest(t, app, env.mcSession("CEO").SessionID,
		`{"jsonrpc":"2.0","id":2,"method":"ping","_meta":{`+
			`"io.modelcontextprotocol/protocolVersion":"2026-07-28",`+
			`"clientCapabilities":{"tools":{}}}}`)
	require.Nil(t, resp.Error)
}

func TestStatelessProtocolVersionFromParamsMeta(t *testing.T) {
	env := mcNewEnv(t)
	app := fiber.New()
	env.server.RegisterRoutes(app)
	env.mcSession("CEO")

	resp := mcStatelessRequest(t, app, env.mcSession("CEO").SessionID,
		`{"jsonrpc":"2.0","id":10,"method":"ping","params":{`+
			`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`)
	require.Nil(t, resp.Error, "params._meta must also negotiate the version")
	result, ok := resp.Result.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "complete", result["resultType"])
}
