package handlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- DSN_39 §6: skill assembly HTTP API ---

type skillLibraryResp struct {
	Skills []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Source      string `json:"source"`
		Enabled     bool   `json:"enabled"`
	} `json:"skills"`
}

type agentSkillsResp struct {
	Skills []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Source      string `json:"source"`
		Pinned      bool   `json:"pinned"`
		Origin      string `json:"origin"`
	} `json:"skills"`
}

func doGetSkill(t *testing.T, env *testEnv, path string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, path, nil)
	require.NoError(t, err)
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

// findAgentIDByName lists agents and returns the id matching name.
func findAgentIDByName(t *testing.T, env *testEnv, name string) string {
	t.Helper()
	_, body := doGetSkill(t, env, "/api/v1/agents")
	var list struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &list))
	for _, a := range list.Items {
		if a.Name == name {
			return a.ID
		}
	}
	t.Fatalf("agent %q not found in %s", name, body)
	return ""
}

func TestSkillLibraryIncludesBundled(t *testing.T) {
	env := setupEnv(t)
	resp, body := doGetSkill(t, env, "/api/v1/skills")
	require.Equal(t, 200, resp.StatusCode)

	var lib skillLibraryResp
	require.NoError(t, json.Unmarshal([]byte(body), &lib))
	names := map[string]string{}
	for _, s := range lib.Skills {
		names[s.Name] = s.Source
	}
	assert.Equal(t, "bundled", names["divergent-thinking"])
	assert.Equal(t, "bundled", names["structured-breakdown"])
	assert.Equal(t, "bundled", names["five-whys"])
	assert.Equal(t, "bundled", names["stakeholder-perspective"])
}

func TestAttachDetachAgentSkill(t *testing.T) {
	env := setupEnv(t)
	diana := findAgentIDByName(t, env, "Diana Zhang")

	// Attach a skill Diana does not have by default.
	req, err := http.NewRequest(http.MethodPost, "/api/v1/agents/"+diana+"/skills/five-whys", nil)
	require.NoError(t, err)
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	var after agentSkillsResp
	require.NoError(t, json.Unmarshal(body, &after))
	found := false
	for _, s := range after.Skills {
		if s.Name == "five-whys" {
			found = true
			assert.False(t, s.Pinned)
			assert.Equal(t, "human", s.Origin)
		}
	}
	assert.True(t, found, "five-whys must be attached: %s", body)

	// Persisted.
	_, bodyStr := doGetSkill(t, env, "/api/v1/agents/"+diana+"/skills")
	require.NoError(t, json.Unmarshal([]byte(bodyStr), &after))
	found = false
	for _, s := range after.Skills {
		if s.Name == "five-whys" {
			found = true
		}
	}
	assert.True(t, found)

	// Detach.
	req, err = http.NewRequest(http.MethodDelete, "/api/v1/agents/"+diana+"/skills/five-whys", nil)
	require.NoError(t, err)
	resp, err = env.app.Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	body, _ = io.ReadAll(resp.Body)
	require.NoError(t, json.Unmarshal([]byte(body), &after))
	for _, s := range after.Skills {
		assert.NotEqual(t, "five-whys", s.Name, "five-whys must be detached")
	}
}

func TestDetachPinnedSkill409(t *testing.T) {
	env := setupEnv(t)
	diana := findAgentIDByName(t, env, "Diana Zhang")

	req, err := http.NewRequest(http.MethodDelete, "/api/v1/agents/"+diana+"/skills/divergent-thinking", nil)
	require.NoError(t, err)
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, 409, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(body), "不可拆卸")

	// Still attached afterwards.
	_, bodyStr2 := doGetSkill(t, env, "/api/v1/agents/"+diana+"/skills")
	var after agentSkillsResp
	require.NoError(t, json.Unmarshal([]byte(bodyStr2), &after))
	found := false
	for _, s := range after.Skills {
		if s.Name == "divergent-thinking" && s.Pinned {
			found = true
		}
	}
	assert.True(t, found, "pinned default must survive the rejected detach")
}

func TestAgentSkillErrors(t *testing.T) {
	env := setupEnv(t)
	diana := findAgentIDByName(t, env, "Diana Zhang")

	// Unknown skill → 404.
	req, _ := http.NewRequest(http.MethodPost, "/api/v1/agents/"+diana+"/skills/ghost-skill", nil)
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)

	// Unknown agent → 404.
	req, _ = http.NewRequest(http.MethodPost, "/api/v1/agents/ghost/skills/five-whys", nil)
	resp, err = env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)

	// Detach a skill that was never attached → 404.
	req, _ = http.NewRequest(http.MethodDelete, "/api/v1/agents/"+diana+"/skills/stakeholder-perspective", nil)
	resp, err = env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
}

func TestListAgentsSkillsCount(t *testing.T) {
	env := setupEnv(t)
	_, body := doGetSkill(t, env, "/api/v1/agents")
	var list struct {
		Items []struct {
			Name        string `json:"name"`
			SkillsCount int    `json:"skills_count"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &list))
	require.NotEmpty(t, list.Items)
	for _, a := range list.Items {
		assert.GreaterOrEqual(t, a.SkillsCount, 1,
			"every seeded agent has at least one pinned role default: %s", a.Name)
		if a.Name == "Diana Zhang" {
			assert.GreaterOrEqual(t, a.SkillsCount, 1)
		}
	}
}

// Error branches: a nil skill registry degrades to 500 rather than panicking
// (matches the engine-not-initialized defense on every skill route).
func TestSkillAssemblyNilRegistry(t *testing.T) {
	env := setupEnv(t)
	orig := env.eng.SkillRegistry
	env.eng.SkillRegistry = nil
	defer func() { env.eng.SkillRegistry = orig }()

	resp, _ := doGetSkill(t, env, "/api/v1/skills")
	require.Equal(t, 500, resp.StatusCode)

	diana := findAgentIDByName(t, env, "Diana Zhang")
	resp, _ = doGetSkill(t, env, "/api/v1/agents/"+diana+"/skills")
	require.Equal(t, 500, resp.StatusCode)

	req, _ := http.NewRequest(http.MethodPost, "/api/v1/agents/"+diana+"/skills/five-whys", nil)
	r, err := env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, 500, r.StatusCode)

	req, _ = http.NewRequest(http.MethodDelete, "/api/v1/agents/"+diana+"/skills/five-whys", nil)
	r, err = env.app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, 500, r.StatusCode)
}
