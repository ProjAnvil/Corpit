package provider

import (
	"testing"

	"github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DSN_40 §5: external MCP service specs reach the claude CLI as MCPServers
// entries and (in restricted mode) as server-level allowlist grants.
func TestBuildClaudeToolConfig_InjectsExternalMcp(t *testing.T) {
	sdkTools := []claude.SdkMcpTool{{Name: "corpit_ping", Handler: func(map[string]interface{}) (map[string]interface{}, error) { return nil, nil }}}
	opts := &QueryOptions{
		ToolMode:     "restricted",
		AllowedTools: []string{},
		MCPServers: []MCPServerSpec{
			{Name: "github", Transport: "stdio", Command: "npx", Args: []string{"-y", "x"}, Env: map[string]string{"TOKEN": "1"}},
			{Name: "hub", Transport: "http", URL: "https://mcp.example", Headers: map[string]string{"Authorization": "Bearer t"}},
			{Name: "legacy", Transport: "sse", URL: "https://sse.example"},
		},
	}

	mcpServers, allowed := buildClaudeToolConfig(sdkTools, opts)

	// Built-in sdk server + three external servers.
	require.Contains(t, mcpServers, MCPServerKey)
	stdio, ok := mcpServers["github"].(*claude.MCPStdioServerConfig)
	require.True(t, ok, "github must map to a stdio config, got %T", mcpServers["github"])
	assert.Equal(t, "npx", stdio.Command)
	assert.Equal(t, []string{"-y", "x"}, stdio.Args)
	assert.Equal(t, map[string]string{"TOKEN": "1"}, stdio.Env)

	http, ok := mcpServers["hub"].(*claude.MCPHTTPServerConfig)
	require.True(t, ok)
	assert.Equal(t, "https://mcp.example", http.URL)
	assert.Equal(t, map[string]string{"Authorization": "Bearer t"}, http.Headers)
	assert.Equal(t, "http", http.Type)

	sse, ok := mcpServers["legacy"].(*claude.MCPSSEServerConfig)
	require.True(t, ok)
	assert.Equal(t, "sse", sse.Type)

	// Restricted allowlist: corp tools per-tool + external servers server-level.
	assert.Contains(t, allowed, "mcp__"+MCPServerKey+"__corpit_ping")
	assert.Contains(t, allowed, "mcp__github")
	assert.Contains(t, allowed, "mcp__hub")
	assert.Contains(t, allowed, "mcp__legacy")
}

func TestBuildClaudeToolConfig_OpenModeSkipsAllowlist(t *testing.T) {
	opts := &QueryOptions{
		ToolMode:     "open",
		AllowedTools: []string{},
		MCPServers:   []MCPServerSpec{{Name: "github", Transport: "stdio", Command: "npx"}},
	}
	mcpServers, allowed := buildClaudeToolConfig(nil, opts)
	assert.Contains(t, mcpServers, "github")
	assert.Nil(t, allowed, "open mode must not build an allowlist")
}

func TestBuildClaudeToolConfig_NoSpecsBaseline(t *testing.T) {
	sdkTools := []claude.SdkMcpTool{{Name: "t1", Handler: func(map[string]interface{}) (map[string]interface{}, error) { return nil, nil }}}
	mcpServers, allowed := buildClaudeToolConfig(sdkTools, &QueryOptions{ToolMode: "restricted"})
	assert.Len(t, mcpServers, 1)
	assert.Contains(t, allowed, "Read", "builtins must stay in the allowlist")
	assert.Contains(t, allowed, "mcp__"+MCPServerKey+"__t1")
}
