package handlers_test

// agent_model_test.go — DSN_47 T17 (P2-C, AC 5.2.5): the agent settings PUT
// treats `model` with pointer semantics — absent = unchanged, "" = clear,
// non-empty = update (trimmed). Previously "" was silently ignored, making
// the stored model impossible to clear from the member settings form.

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateAgentSettings_ModelPointerSemantics(t *testing.T) {
	env := hcSetupEnv(t)
	ag := hcNewAgent(t, env, "ModelClear")
	require.Equal(t, "claude-sonnet-4-20250514", ag.Model)

	getModel := func() string {
		got := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/settings")
		require.Equal(t, http.StatusOK, got.StatusCode)
		return readBody(t, got)["model"].(string)
	}

	// "" explicitly clears the stored model.
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"model":""}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, "body=%s", resp.Status)
	assert.Equal(t, "", getModel())

	// Absent key on an unrelated update → unchanged ("" stays "").
	resp = doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"partner":"ollama"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, "body=%s", resp.Status)
	assert.Equal(t, "", getModel())

	// Non-empty value updates (and is trimmed).
	resp = doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"model":"  gpt-4o  "}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, "body=%s", resp.Status)
	assert.Equal(t, "gpt-4o", getModel())

	// Absent key again → the non-empty value is kept.
	resp = doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"partner":"anthropic"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, "body=%s", resp.Status)
	assert.Equal(t, "gpt-4o", getModel())
}
