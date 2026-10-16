package handlers_test

// agent_profile_test.go — DSN_47 T13 (§9.2): agent settings gain a
// provider_profile key resolved by exact provider-config name at boot.
// PUT semantics: nil = unchanged, "" = clear, non-empty = must reference an
// existing *enabled* provider config (disabled / missing names are a 400).
// GET /agents/:id/settings must echo the stored value back.

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hcDisableProvider flips the enabled flag of the named provider config.
func hcDisableProvider(t *testing.T, env *testEnv, name string) {
	t.Helper()
	configs, err := env.eng.ProviderRegistry.ListConfigs(context.Background())
	require.NoError(t, err)
	for _, pc := range configs {
		if pc.Name == name {
			pc.Enabled = false
			require.NoError(t, env.eng.ProviderRegistry.UpdateConfig(context.Background(), pc))
			return
		}
	}
	t.Fatalf("provider config %q not found", name)
}

func TestUpdateAgentSettings_ProviderProfile(t *testing.T) {
	env := hcSetupEnv(t)
	ag := hcNewAgent(t, env, "ProfileSwitch")

	// Seed provider configs: one enabled, one disabled.
	hcCreateProvider(t, env, `{"name":"prof-live","type":"langchain","partner":"ollama"}`)
	hcCreateProvider(t, env, `{"name":"prof-off","type":"langchain","partner":"ollama"}`)
	hcDisableProvider(t, env, "prof-off")

	// Non-existent name → 400.
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"provider_profile":"no-such-profile"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// Disabled name → 400.
	resp = doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"provider_profile":"prof-off"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// Enabled name → 200, echoed in the response and read back via GET.
	resp = doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"provider_profile":"prof-live"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "prof-live", readBody(t, resp)["provider_profile"])

	got := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/settings")
	require.Equal(t, http.StatusOK, got.StatusCode)
	assert.Equal(t, "prof-live", readBody(t, got)["provider_profile"])

	// nil (absent key) on an unrelated update → value unchanged.
	resp = doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"partner":"ollama"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got = doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/settings")
	require.Equal(t, http.StatusOK, got.StatusCode)
	assert.Equal(t, "prof-live", readBody(t, got)["provider_profile"])

	// "" clears it (omitempty drops the key from the GET response).
	resp = doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"provider_profile":""}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got = doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/settings")
	require.Equal(t, http.StatusOK, got.StatusCode)
	assert.NotContains(t, readBody(t, got), "provider_profile")
}

// TestCreateAgent_ProviderProfile: the create chain (CreateAgent → HireAgent)
// persists provider_profile into the agent's config JSON, and GET settings
// reads it back. Absent provider_profile stays absent. Existence is NOT
// validated on create (boot's resolveAgentCredentials is the strict guard).
func TestCreateAgent_ProviderProfile(t *testing.T) {
	env := hcSetupEnv(t)
	hcCreateProvider(t, env, `{"name":"prof-create","type":"langchain","partner":"ollama","base_url":"http://localhost:11434"}`)

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents",
		`{"name":"ProfileCreate","role":"Dev","level":"IC","provider":"langchain","provider_profile":"prof-create"}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, "body=%s", resp.Status)
	id := readBody(t, resp)["id"].(string)

	got := doGet(t, env.app, "/api/v1/agents/"+id+"/settings")
	require.Equal(t, http.StatusOK, got.StatusCode)
	assert.Equal(t, "prof-create", readBody(t, got)["provider_profile"])

	// Absent provider_profile on create → not stored.
	resp = doPost(t, env.app, http.MethodPost, "/api/v1/agents",
		`{"name":"ProfileCreateBare","role":"Dev","level":"IC","provider":"langchain"}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	id2 := readBody(t, resp)["id"].(string)
	got = doGet(t, env.app, "/api/v1/agents/"+id2+"/settings")
	require.Equal(t, http.StatusOK, got.StatusCode)
	assert.NotContains(t, readBody(t, got), "provider_profile")
}
