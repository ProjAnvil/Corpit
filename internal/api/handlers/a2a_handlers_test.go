package handlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api"
	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/mcp"
)

type agentCardSkillDTO struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

type agentCardDTO struct {
	Name            string                            `json:"name"`
	Description     string                            `json:"description"`
	URL             string                            `json:"url"`
	Version         string                            `json:"version"`
	ProtocolVersion string                            `json:"protocolVersion"`
	Capabilities    map[string]bool                   `json:"capabilities"`
	Skills          []agentCardSkillDTO               `json:"skills"`
	SecuritySchemes map[string]map[string]interface{} `json:"securitySchemes"`
}

// a2aCardApp mounts the card handler on both discovery paths using the given
// MCP server, so skills can be compared with its tool registry.
func a2aCardApp(t *testing.T, eng *engine.Engine) (*fiber.App, *mcp.Server) {
	t.Helper()
	mcpSrv := mcp.NewServer(eng)
	h := handlers.NewAgentCardHandler(eng, mcpSrv)
	app := fiber.New()
	app.Get("/.well-known/agent-card.json", h)
	app.Get("/api/v1/agent-card", h)
	return app, mcpSrv
}

func a2aGet(t *testing.T, app *fiber.App, path string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, path, nil)
	require.NoError(t, err)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, body
}

func decodeAgentCard(t *testing.T, body []byte) agentCardDTO {
	t.Helper()
	var card agentCardDTO
	require.NoError(t, json.Unmarshal(body, &card), "card must be valid JSON")
	return card
}

func TestAgentCardStructure(t *testing.T) {
	env := setupEnv(t)
	app, _ := a2aCardApp(t, env.eng)

	resp, body := a2aGet(t, app, "/.well-known/agent-card.json")
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	assert.Contains(t, resp.Header.Get("Content-Type"), "application/json", "card must be served as JSON")

	var raw map[string]any
	require.NoError(t, json.Unmarshal(body, &raw), "card must be valid JSON")
	for _, key := range []string{"name", "description", "url", "version", "protocolVersion", "capabilities", "skills", "securitySchemes"} {
		assert.Contains(t, raw, key, "card must declare "+key)
	}

	card := decodeAgentCard(t, body)
	assert.Equal(t, "Corpit IT", card.Name, "name must identify the active corp")
	assert.NotEmpty(t, card.Description, "description must not be empty")
	assert.Equal(t, "http://localhost", card.URL, "url must be the request's base URL")
	assert.Equal(t, "0.3.1", card.Version, "version must be the released app version, not the MCP component version")
	assert.Equal(t, "1.0", card.ProtocolVersion, "protocolVersion must be 1.0")

	require.Len(t, card.Capabilities, 3, "all three capability flags must be declared")
	for _, key := range []string{"streaming", "pushNotifications", "stateTransitionHistory"} {
		value, ok := card.Capabilities[key]
		require.True(t, ok, "capability "+key+" must be declared")
		assert.False(t, value, "capability "+key+" must be false without delegation")
	}
	assert.Empty(t, card.SecuritySchemes, "no security scheme or signed card is declared this round")
	assert.NotEmpty(t, card.Skills, "skills must not be empty")
}

func TestAgentCardSkillsDerivedFromCapabilitiesAndMCPTools(t *testing.T) {
	env := setupEnv(t)
	app, mcpSrv := a2aCardApp(t, env.eng)

	resp, body := a2aGet(t, app, "/api/v1/agent-card")
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	card := decodeAgentCard(t, body)

	// Every advertised skill comes from a registered MCP tool that capability.go
	// explicitly owns; fail-closed tools without a capability stay invisible.
	want := make(map[string]mcp.ToolSchema)
	wantTags := make(map[string]string)
	for _, tool := range mcpSrv.ListTools() {
		capability, ok := engine.CheckCapability(engine.AllCapabilities, tool.Name)
		if !ok {
			continue
		}
		want[tool.Name] = tool
		wantTags[tool.Name] = string(capability)
	}
	require.NotEmpty(t, want, "the MCP tool registry must expose capability-owned tools")
	require.Len(t, card.Skills, len(want), "one skill per capability-owned MCP tool")

	validCaps := make(map[string]bool)
	for _, capability := range engine.CapabilityStrings(engine.AllCapabilities) {
		validCaps[capability] = true
	}
	ids := make([]string, 0, len(card.Skills))
	for _, skill := range card.Skills {
		ids = append(ids, skill.ID)
		tool, ok := want[skill.ID]
		require.True(t, ok, "skill id must be a registered tool name")
		assert.Equal(t, tool.Name, skill.Name, "skill name must match the tool name")
		assert.Equal(t, tool.Description, skill.Description, "skill description must match the tool schema")
		require.Len(t, skill.Tags, 2, "skill must carry an origin and capability tag")
		assert.Equal(t, "mcp", skill.Tags[0], "first tag must mark the MCP origin")
		assert.Equal(t, wantTags[skill.ID], skill.Tags[1], "second tag must be the owning capability")
		assert.True(t, validCaps[skill.Tags[1]], "capability tag must come from capability.go")
	}
	assert.True(t, sort.StringsAreSorted(ids), "skills must be sorted by id for deterministic cards")
}

func TestAgentCardRoutesAreReadOnly(t *testing.T) {
	env := setupEnv(t)
	srv := api.NewServer(env.eng, ":0", mcp.NewServer(env.eng))

	wellKnown := srv.App()
	respWellKnown, bodyWellKnown := a2aGet(t, wellKnown, "/.well-known/agent-card.json")
	require.Equal(t, http.StatusOK, respWellKnown.StatusCode, string(bodyWellKnown))
	respAPI, bodyAPI := a2aGet(t, wellKnown, "/api/v1/agent-card")
	require.Equal(t, http.StatusOK, respAPI.StatusCode, string(bodyAPI))
	assert.JSONEq(t, string(bodyWellKnown), string(bodyAPI), "both discovery paths must serve the same card")
	assert.Equal(t, "1.0", decodeAgentCard(t, bodyAPI).ProtocolVersion, "served card must use protocolVersion 1.0")

	// No delegation surface: writes on the discovery paths must not be accepted.
	for _, path := range []string{"/.well-known/agent-card.json", "/api/v1/agent-card"} {
		req, err := http.NewRequest(http.MethodPost, path, nil)
		require.NoError(t, err)
		resp, err := wellKnown.Test(req)
		require.NoError(t, err)
		assert.NotEqual(t, http.StatusOK, resp.StatusCode, "POST "+path+" must not be handled")
	}
}
