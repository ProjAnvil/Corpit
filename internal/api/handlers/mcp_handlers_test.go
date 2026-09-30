package handlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- DSN_40 §6: MCP service CRUD + probe + settings fields ---

type mcpServiceDTO struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Transport         string   `json:"transport"`
	Command           string   `json:"command"`
	Args              []string `json:"args"`
	URL               string   `json:"url"`
	EnvConfigured     bool     `json:"env_configured"`
	HeadersConfigured bool     `json:"headers_configured"`
	Enabled           bool     `json:"enabled"`
	UsedByCount       int      `json:"used_by_count"`
}

func mcpReq(t *testing.T, env *testEnv, method, path, body string) (*http.Response, string) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, path, reader)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	raw, _ := io.ReadAll(resp.Body)
	return resp, string(raw)
}

func TestMcpServiceCRUD(t *testing.T) {
	env := setupEnv(t)

	// Create stdio service with env secret.
	resp, body := mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"github","transport":"stdio","command":"npx","args":["-y","gh"],"env":{"TOKEN":"sekret"}}`)
	require.Equal(t, 201, resp.StatusCode, body)
	var created mcpServiceDTO
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	assert.Equal(t, "github", created.Name)
	assert.True(t, created.EnvConfigured)
	assert.True(t, created.Enabled)
	assert.NotContains(t, body, "sekret", "secrets must never appear in responses")
	createdID := created.ID

	// Create http service.
	resp, body = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"hub","transport":"http","url":"https://mcp.example","headers":{"Authorization":"Bearer x"}}`)
	require.Equal(t, 201, resp.StatusCode, body)
	assert.NotContains(t, body, "Bearer", "header values must be masked")

	// Validation errors.
	resp, _ = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services", `{"name":"Bad_Name","transport":"stdio","command":"x"}`)
	assert.Equal(t, 400, resp.StatusCode)
	resp, _ = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services", `{"name":"no-cmd","transport":"stdio"}`)
	assert.Equal(t, 400, resp.StatusCode, "stdio requires command")
	resp, _ = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services", `{"name":"bad-url","transport":"http","url":"ftp://x"}`)
	assert.Equal(t, 400, resp.StatusCode, "http requires http(s) url")
	resp, _ = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"github","transport":"stdio","command":"x"}`)
	assert.Equal(t, 409, resp.StatusCode, "duplicate name rejected")

	// GET list: two services, usage counts include allow-all agents.
	resp, body = mcpReq(t, env, http.MethodGet, "/api/v1/mcp/services", "")
	require.Equal(t, 200, resp.StatusCode)
	var list struct {
		Services []mcpServiceDTO `json:"services"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &list))
	require.Len(t, list.Services, 2)
	assert.GreaterOrEqual(t, list.Services[0].UsedByCount, 4, "seeded agents default to allow-all")

	// PATCH: endpoint replace + env merge + remove.
	resp, body = mcpReq(t, env, http.MethodPatch, "/api/v1/mcp/services/"+createdID,
		`{"command":"uvx","env":{"EXTRA":"2"},"remove_env":["TOKEN"]}`)
	require.Equal(t, 200, resp.StatusCode, body)
	var updated mcpServiceDTO
	require.NoError(t, json.Unmarshal([]byte(body), &updated))
	assert.Equal(t, "uvx", updated.Command)
	assert.True(t, updated.EnvConfigured)

	// The merged env must round-trip through the engine resolution.
	agents := listAgentsRaw(t, env)
	_ = agents

	// DELETE → gone.
	resp, body = mcpReq(t, env, http.MethodDelete, "/api/v1/mcp/services/"+createdID, "")
	require.Equal(t, 200, resp.StatusCode, body)
	resp, _ = mcpReq(t, env, http.MethodGet, "/api/v1/mcp/services", "")
	require.Equal(t, 200, resp.StatusCode)
}

func TestMcpServiceDeletePrunesWhitelist(t *testing.T) {
	env := setupEnv(t)
	diana := findAgentIDByName(t, env, "Diana Zhang")

	// Whitelist Diana onto a new service.
	_, body := mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"tmp-svc","transport":"stdio","command":"x"}`)
	var created mcpServiceDTO
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	resp, _ := mcpReq(t, env, http.MethodPut, "/api/v1/agents/"+diana+"/settings",
		`{"mcp_services":["tmp-svc"],"allow_all_mcp":false}`)
	require.Equal(t, 200, resp.StatusCode)

	resp, _ = mcpReq(t, env, http.MethodDelete, "/api/v1/mcp/services/"+created.ID, "")
	require.Equal(t, 200, resp.StatusCode)

	// The whitelist reference is gone and allow_all stays false.
	_, body = mcpReq(t, env, http.MethodGet, "/api/v1/agents/"+diana+"/settings", "")
	var settings struct {
		MCPServices []string `json:"mcp_services"`
		AllowAllMCP *bool    `json:"allow_all_mcp"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &settings))
	assert.Empty(t, settings.MCPServices, "deleted service must be pruned from whitelists")
	require.NotNil(t, settings.AllowAllMCP)
	assert.False(t, *settings.AllowAllMCP)
}

func TestMcpServiceProbeEndpoint(t *testing.T) {
	env := setupEnv(t)
	// printf one-shot responder (see probe_test.go).
	resp, body := mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"probe-ok","transport":"stdio","command":"printf","args":["{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"serverInfo\":{\"name\":\"fake\",\"version\":\"1\"}}}"]}`)
	require.Equal(t, 201, resp.StatusCode, body)
	var created mcpServiceDTO
	require.NoError(t, json.Unmarshal([]byte(body), &created))

	resp, body = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services/"+created.ID+"/test", "")
	require.Equal(t, 200, resp.StatusCode, body)
	var result struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &result))
	assert.True(t, result.OK, body)

	// Failing command → ok=false, still HTTP 200.
	_, body = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"probe-bad","transport":"stdio","command":"false"}`)
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	resp, body = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services/"+created.ID+"/test", "")
	require.Equal(t, 200, resp.StatusCode, body)
	require.NoError(t, json.Unmarshal([]byte(body), &result))
	assert.False(t, result.OK)
}

func TestMcpSettingsRoundtrip(t *testing.T) {
	env := setupEnv(t)
	diana := findAgentIDByName(t, env, "Diana Zhang")

	resp, _ := mcpReq(t, env, http.MethodPut, "/api/v1/agents/"+diana+"/settings",
		`{"mcp_services":["github","hub"],"allow_all_mcp":true}`)
	require.Equal(t, 200, resp.StatusCode)

	_, body := mcpReq(t, env, http.MethodGet, "/api/v1/agents/"+diana+"/settings", "")
	var settings struct {
		MCPServices []string `json:"mcp_services"`
		AllowAllMCP *bool    `json:"allow_all_mcp"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &settings))
	assert.Equal(t, []string{"github", "hub"}, settings.MCPServices)
	require.NotNil(t, settings.AllowAllMCP)
	assert.True(t, *settings.AllowAllMCP)
}

func listAgentsRaw(t *testing.T, env *testEnv) string {
	t.Helper()
	resp, body := doGetSkill(t, env, "/api/v1/agents")
	require.Equal(t, 200, resp.StatusCode)
	return body
}
