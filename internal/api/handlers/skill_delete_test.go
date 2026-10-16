package handlers_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// --- DSN_47 T28: DELETE /skills/:id ---

// librarySkillIDs fetches GET /skills and returns name → id mapping.
func librarySkillIDs(t *testing.T, env *testEnv) map[string]string {
	t.Helper()
	resp, body := doGetSkill(t, env, "/api/v1/skills")
	require.Equal(t, 200, resp.StatusCode)
	var lib struct {
		Skills []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"skills"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &lib))
	out := map[string]string{}
	for _, s := range lib.Skills {
		out[s.Name] = s.ID
	}
	return out
}

func doDeleteSkill(t *testing.T, env *testEnv, path string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, path, nil)
	require.NoError(t, err)
	resp, err := env.app.Test(req)
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

// TestDeleteSkillLibrary_ClaudeSource verifies the happy path: a claude-source
// skill is deleted via DELETE /skills/:id, responding {"ok":true} and removing
// the row from the library listing.
func TestDeleteSkillLibrary_ClaudeSource(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()

	repo := repository.NewSkillRegistryRepo(env.db)
	skill := &repository.Skill{CorpID: env.eng.CorpID(), Name: "legacy-cli", Source: "claude", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, skill))

	resp, body := doDeleteSkill(t, env, "/api/v1/skills/"+skill.ID)
	require.Equal(t, 200, resp.StatusCode, body)
	var ok struct {
		OK bool `json:"ok"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &ok))
	assert.True(t, ok.OK)

	// Gone from the library listing.
	_, gone := librarySkillIDs(t, env)["legacy-cli"]
	assert.False(t, gone, "deleted skill must not appear in GET /skills")
}

// TestDeleteSkillLibrary_Bundled400 verifies bundled skills are rejected with
// 400 and a "managed by the binary" message, and survive the request.
func TestDeleteSkillLibrary_Bundled400(t *testing.T) {
	env := setupEnv(t)

	ids := librarySkillIDs(t, env)
	bundledID, found := ids["five-whys"]
	require.True(t, found, "bundled skill five-whys must be in the library")

	resp, body := doDeleteSkill(t, env, "/api/v1/skills/"+bundledID)
	require.Equal(t, 400, resp.StatusCode, body)
	assert.Contains(t, body, "managed by the binary")

	// Still present afterwards.
	_, still := librarySkillIDs(t, env)["five-whys"]
	assert.True(t, still, "bundled skill must survive the rejected delete")
}

// TestDeleteSkillLibrary_NotFound404 verifies an unknown skill id yields 404.
func TestDeleteSkillLibrary_NotFound404(t *testing.T) {
	env := setupEnv(t)
	resp, body := doDeleteSkill(t, env, "/api/v1/skills/no-such-skill-id")
	assert.Equal(t, 404, resp.StatusCode, body)
}
