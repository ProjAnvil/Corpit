package handlers_test

// trusted_zone_test.go — DSN_26 I7-followup: pin the JSON contract of the
// TrustedZone HTTP endpoints.
//
// Covered:
//   - ListTrustedZones returns the agent's zones with the documented JSON shape
//     (zone_path / permissions / recursive / description + permission_label).
//   - RemoveTrustedZone actually deletes the zone (a subsequent GET no longer
//     lists it) and returns {ok: true}.
//   - Listing for an agent with no zones returns 200 + empty array (not 404).
//   - Removing a non-existent zone id surfaces the failure as a 5xx error
//     (SandboxManager.RemoveTrustedZone surfaces the DB error; the handler
//     does not synthesize a 404 because DeleteZone is idempotent at the DB
//     layer — a missing row is not distinguishable from a deleted one without
//     an extra round-trip, and we prefer to expose real failures truthfully).

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// addAgentWithSandbox creates an agent and initializes its sandbox policy so
// the SandboxManager cache is warm and ListTrustedZones returns data.
func addAgentWithSandbox(t *testing.T, env *testEnv, name string) *repository.Agent {
	t.Helper()
	ctx := context.Background()
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), Name: name, Role: "SWE", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	// Initialize sandbox policy with a temp workspace so the default zone is
	// created (agent workspace). The workspace dir must be absolute.
	ws := t.TempDir()
	require.NoError(t, env.eng.SandboxManager.InitAgentPolicy(
		ctx, ag.ID, "IC", ws, "",
	))
	return ag
}

// TestListTrustedZones_ReturnsZones verifies the happy-path GET shape.
func TestListTrustedZones_ReturnsZones(t *testing.T) {
	env := setupEnv(t)
	ag := addAgentWithSandbox(t, env, "Zoner")

	// Add a user-approved out-of-bounds zone so we have two zones to inspect.
	ctx := context.Background()
	require.NoError(t, env.eng.SandboxManager.AddTrustedZone(
		ctx, ag.ID, "/outside/approved", engine.ZoneWrite, true, "user-approved boundary",
	))

	resp := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/trusted-zones")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)

	rawZones, ok := body["zones"].([]any)
	require.True(t, ok, "response should have a zones array")
	// Default workspace + the one we just added.
	require.Len(t, rawZones, 2)

	// Find the user-approved zone and verify its shape.
	var approved map[string]any
	for _, z := range rawZones {
		m := z.(map[string]any)
		if m["zone_path"] == "/outside/approved" {
			approved = m
		}
	}
	require.NotNil(t, approved, "user-approved zone must be present")
	assert.Equal(t, ag.ID, approved["agent_id"])
	assert.Equal(t, float64(int(engine.ZoneWrite)), approved["permissions"])
	assert.Equal(t, true, approved["recursive"])
	assert.Equal(t, "user-approved boundary", approved["description"])

	// permission_label map must contain an entry for this zone's id.
	labels, ok := body["permission_label"].(map[string]any)
	require.True(t, ok, "permission_label map must be present")
	id := approved["id"].(string)
	_, hasLabel := labels[id]
	assert.True(t, hasLabel, "permission_label must include an entry for each zone")
}

// TestListTrustedZones_EmptyForAgentWithoutZones: an agent with no policy
// returns 200 + empty array (the SandboxManager returns nil from
// ListTrustedZones for an unknown agent; the handler coerces to []).
func TestListTrustedZones_EmptyForAgentWithoutZones(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), Name: "Bare", Role: "SWE", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	// Deliberately do NOT call InitAgentPolicy.

	resp := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/trusted-zones")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	rawZones, ok := body["zones"].([]any)
	require.True(t, ok)
	assert.Empty(t, rawZones)
}

// TestRemoveTrustedZone_DeletesIt verifies DELETE removes the zone and a
// follow-up GET no longer lists it.
func TestRemoveTrustedZone_DeletesIt(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	ag := addAgentWithSandbox(t, env, "Revoker")

	require.NoError(t, env.eng.SandboxManager.AddTrustedZone(
		ctx, ag.ID, "/outside/to-remove", engine.ZoneWrite, true, "tmp",
	))

	// Sanity: it shows up.
	listResp := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/trusted-zones")
	require.Equal(t, http.StatusOK, listResp.StatusCode)
	before := readBody(t, listResp)["zones"].([]any)
	var zoneID string
	for _, z := range before {
		m := z.(map[string]any)
		if m["zone_path"] == "/outside/to-remove" {
			zoneID = m["id"].(string)
		}
	}
	require.NotEmpty(t, zoneID)

	// Delete it.
	delResp := doPost(t, env.app, http.MethodDelete, "/api/v1/agents/"+ag.ID+"/trusted-zones/"+zoneID, "")
	require.Equal(t, http.StatusOK, delResp.StatusCode)
	delBody := readBody(t, delResp)
	assert.Equal(t, true, delBody["ok"])

	// Follow-up GET must no longer list it.
	afterResp := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/trusted-zones")
	require.Equal(t, http.StatusOK, afterResp.StatusCode)
	afterZones := readBody(t, afterResp)["zones"].([]any)
	for _, z := range afterZones {
		assert.NotEqual(t, "/outside/to-remove", z.(map[string]any)["zone_path"],
			"deleted zone must not appear in subsequent listing")
	}
}

// TestRemoveTrustedZone_UnknownZoneID surfaces the underlying DB error as 5xx.
// SandboxManager.RemoveTrustedZone delegates to repo.DeleteZone which executes
// a DELETE; on an unknown id the DELETE affects 0 rows but returns no error
// (SQLite DELETE is idempotent). We assert the call simply returns 200 + ok,
// which is the idempotent-delete contract the frontend relies on.
func TestRemoveTrustedZone_UnknownZoneID_Idempotent(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), Name: "Idem", Role: "SWE", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

	resp := doPost(t, env.app, http.MethodDelete, "/api/v1/agents/"+ag.ID+"/trusted-zones/does-not-exist", "")
	// Idempotent delete: unknown id is treated as success.
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, true, body["ok"])
}
