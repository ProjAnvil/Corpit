package handlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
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
	// Generous timeout: creating a service reboots every affected agent, and
	// a seeded langchain agent now runs the real partners/mcp adapter — a
	// stdio server that is not installed costs up to mcpConnectTimeout
	// before the boot degrades gracefully.
	resp, err := env.app.Test(req, fiber.TestConfig{Timeout: 60 * time.Second})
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

	// The merged env must round-trip through the engine resolution
	// (exercised by TestResolveAgentMcp_Whitelist in the engine package).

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

func TestMcpServiceValidationBranches(t *testing.T) {
	env := setupEnv(t)

	// Missing name/transport → 400.
	resp, _ := mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services", `{"command":"x"}`)
	assert.Equal(t, 400, resp.StatusCode)

	// URL with embedded credentials → 400 (use headers instead).
	resp, _ = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"cred-url","transport":"http","url":"https://user:pass@example.com"}`)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestMcpServiceUpdateBranches(t *testing.T) {
	env := setupEnv(t)

	// Unknown id → 404.
	resp, _ := mcpReq(t, env, http.MethodPatch, "/api/v1/mcp/services/ghost", `{"command":"x"}`)
	assert.Equal(t, 404, resp.StatusCode)

	// Create two services; rename one onto the other → 409.
	_, body := mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"svc-a","transport":"stdio","command":"x"}`)
	var a mcpServiceDTO
	require.NoError(t, json.Unmarshal([]byte(body), &a))
	_, _ = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"svc-b","transport":"stdio","command":"y"}`)
	resp, _ = mcpReq(t, env, http.MethodPatch, "/api/v1/mcp/services/"+a.ID, `{"name":"svc-b"}`)
	assert.Equal(t, 409, resp.StatusCode)

	// Flip transport to http without a URL → 400.
	resp, _ = mcpReq(t, env, http.MethodPatch, "/api/v1/mcp/services/"+a.ID, `{"transport":"http"}`)
	assert.Equal(t, 400, resp.StatusCode)

	// Headers merge + remove_headers round-trip.
	resp, body = mcpReq(t, env, http.MethodPatch, "/api/v1/mcp/services/"+a.ID,
		`{"headers":{"A":"1","B":"2"}}`)
	require.Equal(t, 200, resp.StatusCode, body)
	var updated mcpServiceDTO
	require.NoError(t, json.Unmarshal([]byte(body), &updated))
	assert.True(t, updated.HeadersConfigured)

	resp, body = mcpReq(t, env, http.MethodPatch, "/api/v1/mcp/services/"+a.ID,
		`{"headers":{"C":"3"},"remove_headers":["A"]}`)
	require.Equal(t, 200, resp.StatusCode, body)
	require.NoError(t, json.Unmarshal([]byte(body), &updated))
	assert.True(t, updated.HeadersConfigured, "B+C remain configured")

	// Dropping every header clears the configured flag.
	resp, body = mcpReq(t, env, http.MethodPatch, "/api/v1/mcp/services/"+a.ID,
		`{"remove_headers":["B","C"]}`)
	require.Equal(t, 200, resp.StatusCode, body)
	require.NoError(t, json.Unmarshal([]byte(body), &updated))
	assert.False(t, updated.HeadersConfigured)
}

func TestMcpServiceErrorBranches(t *testing.T) {
	env := setupEnv(t)

	// DELETE unknown → 404; TEST unknown → 404.
	resp, _ := mcpReq(t, env, http.MethodDelete, "/api/v1/mcp/services/ghost", "")
	assert.Equal(t, 404, resp.StatusCode)
	resp, _ = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services/ghost/test", "")
	assert.Equal(t, 404, resp.StatusCode)

	// Repo failure surfaces as 500 (list).
	_, err := env.db.Exec("DROP TABLE mcp_services")
	require.NoError(t, err)
	resp, _ = mcpReq(t, env, http.MethodGet, "/api/v1/mcp/services", "")
	assert.Equal(t, 500, resp.StatusCode)
}

// Write-path failure branches: a dropped table turns every mutation into a
// clean 500 instead of a panic (established DROP TABLE pattern).
func TestMcpServiceWriteFailures500(t *testing.T) {
	env := setupEnv(t)

	_, body := mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"svc-x","transport":"stdio","command":"x"}`)
	var created mcpServiceDTO
	require.NoError(t, json.Unmarshal([]byte(body), &created))

	_, err := env.db.Exec("DROP TABLE mcp_services")
	require.NoError(t, err)

	resp, _ := mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services",
		`{"name":"svc-y","transport":"stdio","command":"y"}`)
	assert.Equal(t, 500, resp.StatusCode)

	resp, _ = mcpReq(t, env, http.MethodPatch, "/api/v1/mcp/services/"+created.ID, `{"command":"z"}`)
	assert.Equal(t, 500, resp.StatusCode)

	resp, _ = mcpReq(t, env, http.MethodDelete, "/api/v1/mcp/services/"+created.ID, "")
	assert.Equal(t, 500, resp.StatusCode)

	resp, _ = mcpReq(t, env, http.MethodPost, "/api/v1/mcp/services/"+created.ID+"/test", "")
	assert.Equal(t, 500, resp.StatusCode)
}
