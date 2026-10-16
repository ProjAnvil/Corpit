package handlers_test

// agent_patch_test.go — DSN_47 T20 (P2-F, audit fix M-3): PATCH /agents/:id
// pointer semantics. Previously role-only updates were a silent no-op
// (PromoteAgent only ran when level != "") and dept could never be cleared
// (ReassignAgent only ran when dept_id != ""). Now: nil = unchanged,
// "" = explicit clear (dept unbind), non-empty = update.

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

func TestUpdateAgent_PatchSemantics(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()

	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "PatchEng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), DeptID: dept.ID,
		Name: "PatchBot", Role: "Dev", Level: "IC",
		Provider: "langchain", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

	patch := func(t *testing.T, body string) map[string]any {
		t.Helper()
		resp := doPost(t, env.app, http.MethodPatch, "/api/v1/agents/"+ag.ID, body)
		require.Equal(t, http.StatusOK, resp.StatusCode, "body=%s", resp.Status)
		return readBody(t, resp)
	}

	// Role only → role updated, level and dept unchanged.
	body := patch(t, `{"role":"Architect"}`)
	assert.Equal(t, "Architect", body["role"])
	assert.Equal(t, "IC", body["level"])
	assert.Equal(t, dept.ID, body["dept_id"])

	// Level only → level updated, role unchanged.
	body = patch(t, `{"level":"VP"}`)
	assert.Equal(t, "VP", body["level"])
	assert.Equal(t, "Architect", body["role"])

	// Role + level together.
	body = patch(t, `{"role":"Principal","level":"CEO"}`)
	assert.Equal(t, "Principal", body["role"])
	assert.Equal(t, "CEO", body["level"])

	// dept_id "" → explicit unbind.
	body = patch(t, `{"dept_id":""}`)
	assert.Equal(t, "", body["dept_id"])

	// dept_id non-empty → reassign back.
	body = patch(t, `{"dept_id":"`+dept.ID+`"}`)
	assert.Equal(t, dept.ID, body["dept_id"])

	// Empty body → no-op, still 200, nothing drifted.
	body = patch(t, `{}`)
	assert.Equal(t, "Principal", body["role"])
	assert.Equal(t, "CEO", body["level"])
	assert.Equal(t, dept.ID, body["dept_id"])
}
