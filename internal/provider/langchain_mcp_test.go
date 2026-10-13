package provider

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	mcpgoserver "github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newEchoMCPServer spins an in-process mcp-go server exposing one echo
// tool, served over streamable HTTP — the same wire path production
// http-transport services use.
func newEchoMCPServer(t *testing.T, toolName string) *httptest.Server {
	t.Helper()
	s := mcpgoserver.NewMCPServer("echo-svc", "1.0.0")
	s.AddTool(mcp.NewTool(toolName,
		mcp.WithDescription("echoes back"),
		mcp.WithString("text", mcp.Required()),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("echo:" + req.GetString("text", "")), nil
	})
	srv := httptest.NewServer(mcpgoserver.NewStreamableHTTPServer(s))
	t.Cleanup(srv.Close)
	return srv
}

func discardTestLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestBuildMCPToolSource_HTTPServerTools(t *testing.T) {
	srv := newEchoMCPServer(t, "echo")
	specs := []MCPServerSpec{{Name: "echo-svc", Transport: "http", URL: srv.URL}}

	src := buildMCPToolSource(context.Background(), specs, map[string]bool{}, discardTestLogger())
	require.NotNil(t, src)
	require.Len(t, src.tools, 1)
	assert.Equal(t, "echo-svc_echo", src.tools[0].Name(), "adapter namespaces tools as {serverKey}_{tool}")

	require.NoError(t, src.Close())
	require.NoError(t, src.Close(), "Close must be idempotent")
}

func TestBuildMCPToolSource_BuiltinCollisionDropped(t *testing.T) {
	srv := newEchoMCPServer(t, "read_url")
	specs := []MCPServerSpec{{Name: "corpit", Transport: "http", URL: srv.URL}}

	// The namespaced name "corpit_read_url" collides with the builtin set.
	src := buildMCPToolSource(context.Background(), specs,
		map[string]bool{"corpit_read_url": true}, discardTestLogger())
	require.NotNil(t, src, "the server itself connected fine")
	assert.Empty(t, src.tools, "colliding tools must be dropped, not shadow builtins")
	src.Close()
}

func TestBuildMCPToolSource_FailureIsolation(t *testing.T) {
	good := newEchoMCPServer(t, "echo")
	specs := []MCPServerSpec{
		{Name: "dead", Transport: "http", URL: "http://127.0.0.1:1"}, // unreachable
		{Name: "good", Transport: "http", URL: good.URL},
		{Name: "old-sse", Transport: "sse", URL: good.URL}, // unsupported
	}

	src := buildMCPToolSource(context.Background(), specs, map[string]bool{}, discardTestLogger())
	require.NotNil(t, src, "one live server must survive the broken fleet")
	require.Len(t, src.tools, 1)
	assert.Equal(t, "good_echo", src.tools[0].Name())
	src.Close()
}

func TestBuildMCPToolSource_AllDeadYieldsNil(t *testing.T) {
	specs := []MCPServerSpec{{Name: "dead", Transport: "http", URL: "http://127.0.0.1:1"}}
	assert.Nil(t, buildMCPToolSource(context.Background(), specs, map[string]bool{}, discardTestLogger()))
	assert.Nil(t, buildMCPToolSource(context.Background(), nil, map[string]bool{}, discardTestLogger()))
}

func TestNewMCPClient_SpecValidation(t *testing.T) {
	_, err := newMCPClient(MCPServerSpec{Name: "x", Transport: "stdio"})
	assert.ErrorContains(t, err, "requires command")

	_, err = newMCPClient(MCPServerSpec{Name: "x", Transport: "http"})
	assert.ErrorContains(t, err, "requires url")

	_, err = newMCPClient(MCPServerSpec{Name: "x", Transport: "carrier-pigeon"})
	assert.ErrorContains(t, err, "unknown transport")
}

func TestLangChainProvider_MCPToolsReachAgent(t *testing.T) {
	srv := newEchoMCPServer(t, "echo")
	opts := &QueryOptions{
		Partner: PartnerOpenAI,
		Model:   "gpt-test",
		APIKey:  "sk-test",
		MCPServers: []MCPServerSpec{
			{Name: "echo-svc", Transport: "http", URL: srv.URL},
		},
	}
	prov, err := NewLangChainProvider(nil, opts)
	require.NoError(t, err)
	require.NotNil(t, prov.(*LangChainProvider).mcpSource)

	agent, err := prov.(*LangChainProvider).buildAgent()
	require.NoError(t, err)
	require.NotNil(t, agent)

	// Provider Close tears the MCP connections down (engine exit paths).
	require.NoError(t, prov.Close())
	require.NoError(t, prov.Close(), "Close must stay idempotent")
}
