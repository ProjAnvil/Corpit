package handlers_test

// error_branches_cov_test.go — covers the remaining error/validation branches
// across the handlers package. Two techniques are used:
//
//  1. Plain request variants (bad bodies, missing fields, cursor edges).
//  2. Dropping a SQLite table (or nil-ing an engine manager) inside a
//     throwaway env so the repository call fails and the handler's error
//     branch runs. Each destructive sub-test builds its own env.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/internal/uvbridge"
)

// hcDropTable removes a table so subsequent repo calls fail. Foreign keys
// are disabled first because dependent tables would otherwise block the drop.
func hcDropTable(t *testing.T, env *testEnv, table string) {
	t.Helper()
	_, err := env.db.Exec(`PRAGMA foreign_keys = OFF`)
	require.NoError(t, err)
	_, err = env.db.Exec(`DROP TABLE IF EXISTS ` + table)
	require.NoError(t, err)
}

// ---------------------------------------------------------------------------
// Plain request-variant branches
// ---------------------------------------------------------------------------

func TestHCRequestValidationVariants(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	ag := hcNewAgent(t, env, "Validator")
	room := hcNewRoom(t, env, "validate-room")

	t.Run("create room without name 400", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms", `{"purpose":"group chat"}`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("create room with agent_ids joins members", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms",
			`{"name":"members-room","purpose":"p","agent_ids":["`+ag.ID+`"]}`)
		require.Equal(t, http.StatusCreated, resp.StatusCode)
		members := doGet(t, env.app, "/api/v1/rooms/"+readBody(t, resp)["id"].(string)+"/members")
		require.Equal(t, http.StatusOK, members.StatusCode)
		assert.Len(t, readBody(t, members)["members"].([]any), 1)
	})
	t.Run("send message invalid json 400", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/messages", `{x`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("send message defaults type to text", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/messages",
			`{"sender_id":"user","content":"no type field"}`)
		require.Equal(t, http.StatusCreated, resp.StatusCode)
		assert.Equal(t, "text", readBody(t, resp)["type"])
	})
	t.Run("send message to unknown room 500", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/no-such-room/messages",
			`{"sender_id":"user","content":"hi"}`)
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("create task invalid json 400", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/tasks", `{oops`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("task cursor walks items", func(t *testing.T) {
		task, err := env.eng.TaskManager.CreateTask(ctx, "Cursor", "", ag.ID, 1, room.ID)
		require.NoError(t, err)
		resp := doGet(t, env.app, "/api/v1/tasks?cursor="+task.ID)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Contains(t, readBody(t, resp), "items")
	})
	t.Run("negative and oversize page limits", func(t *testing.T) {
		for _, q := range []string{"?limit=-5", "?limit=5000"} {
			resp := doGet(t, env.app, "/api/v1/agents"+q)
			require.Equal(t, http.StatusOK, resp.StatusCode, "query %s", q)
		}
	})
	t.Run("search all messages valid limit", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/messages/search?q=nothingmatches&limit=1")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Empty(t, readBody(t, resp)["messages"].([]any))
	})
	t.Run("list rooms serializes each room", func(t *testing.T) {
		hcNewRoom(t, env, "second-room")
		resp := doGet(t, env.app, "/api/v1/rooms")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.GreaterOrEqual(t, len(readBody(t, resp)["rooms"].([]any)), 2)
	})
}

func TestHCNilManagersDegrade(t *testing.T) {
	env := hcSetupEnv(t)

	t.Run("org chart without org manager 503", func(t *testing.T) {
		orig := env.eng.OrgManager
		env.eng.OrgManager = nil
		defer func() { env.eng.OrgManager = orig }()
		resp := doGet(t, env.app, "/api/v1/corp/org-chart")
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})
	t.Run("create room without chat manager 503", func(t *testing.T) {
		orig := env.eng.ChatRoomManager
		env.eng.ChatRoomManager = nil
		defer func() { env.eng.ChatRoomManager = orig }()
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms", `{"name":"n"}`)
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)

		// roomNameMap nil branch (ListTasks enrich path).
		tasks := doGet(t, env.app, "/api/v1/tasks")
		require.Equal(t, http.StatusOK, tasks.StatusCode)
		assert.Contains(t, readBody(t, tasks), "items")
	})
	t.Run("tool approval manager nil", func(t *testing.T) {
		orig := env.eng.ToolApproval
		env.eng.ToolApproval = nil
		defer func() { env.eng.ToolApproval = orig }()

		assert.Equal(t, http.StatusOK, doGet(t, env.app, "/api/v1/tool-approvals").StatusCode)
		assert.Equal(t, http.StatusNotFound,
			doPost(t, env.app, http.MethodPost, "/api/v1/tool-approvals/x/resolve", `{"decision":"allow"}`).StatusCode)
		assert.Equal(t, http.StatusOK, doGet(t, env.app, "/api/v1/tool-approvals/rules").StatusCode)
		assert.Equal(t, http.StatusNotFound,
			doPost(t, env.app, http.MethodDelete, "/api/v1/tool-approvals/rules/x", "").StatusCode)
	})
}

// ---------------------------------------------------------------------------
// Repo error branches via dropped tables (each sub-test gets a fresh env)
// ---------------------------------------------------------------------------

func TestHCCorpsTableErrors(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "corps")

	assert.Equal(t, http.StatusNotFound, doGet(t, env.app, "/api/v1/corp").StatusCode)
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/corps").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodPost, "/api/v1/corps", `{"name":"x"}`).StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodPost, "/api/v1/corp/resume", "").StatusCode)
}

func TestHCAgentsTableErrors(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "agents")

	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/agents").StatusCode)
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/corp/org-chart").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodPatch, "/api/v1/agents/any", `{"dept_id":"d"}`).StatusCode)
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/social-graph").StatusCode)
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/social-graph/stats").StatusCode)
}

func TestHCDeptAndRoleTemplateErrors(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "departments")
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/departments").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodPost, "/api/v1/departments", `{"name":"d"}`).StatusCode)

	env2 := hcSetupEnv(t)
	hcDropTable(t, env2, "role_templates")
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env2.app, "/api/v1/role-templates").StatusCode)
}

func TestHCChatRoomsTableErrors(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "chatrooms")

	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/rooms").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodPost, "/api/v1/rooms", `{"name":"n"}`).StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodDelete, "/api/v1/rooms/r1", "").StatusCode)
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/hc/rooms-unread").StatusCode)
	// roomNameMap swallows the ListActiveRooms error (empty map), so the task
	// listing still succeeds — just without room names.
	tasksResp := doGet(t, env.app, "/api/v1/tasks")
	require.Equal(t, http.StatusOK, tasksResp.StatusCode)
}

func TestHCMessagesTableErrors(t *testing.T) {
	env := hcSetupEnv(t)
	hcNewRoom(t, env, "msgs-room") // ListActiveRooms must still succeed
	hcDropTable(t, env, "messages")

	assert.Equal(t, http.StatusInternalServerError,
		doGet(t, env.app, "/api/v1/rooms/r1/messages").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doGet(t, env.app, "/api/v1/rooms/r1/messages/search?q=a").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doGet(t, env.app, "/api/v1/messages/search?q=a").StatusCode)
	// UnreadCounts fails while rooms resolve fine.
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/hc/rooms-unread").StatusCode)
}

func TestHCMembershipTableErrors(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "room_members")

	assert.Equal(t, http.StatusInternalServerError,
		doGet(t, env.app, "/api/v1/rooms/r1/members").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodPost, "/api/v1/rooms/r1/members", `{"agent_id":"a"}`).StatusCode)
}

func TestHCReadStatusTableError(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "user_read_status")
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/r1/read", "")
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

func TestHCTasksAndArtifactsTableErrors(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "tasks")
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodPost, "/api/v1/tasks",
			`{"title":"t","created_by":"u","room_id":"r"}`).StatusCode)
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/tasks").StatusCode)

	env2 := hcSetupEnv(t)
	hcDropTable(t, env2, "artifacts")
	assert.Equal(t, http.StatusInternalServerError,
		doGet(t, env2.app, "/api/v1/tasks/any/artifacts").StatusCode)
}

func TestHCMemoriesTableErrorsAndSeeding(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "memories")
	assert.Equal(t, http.StatusInternalServerError,
		doGet(t, env.app, "/api/v1/agents/a/memories").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doGet(t, env.app, "/api/v1/corp/memories").StatusCode)

	// Seed real memories through the manager so the DTO loops execute.
	env2 := hcSetupEnv(t)
	ctx := context.Background()
	ag := hcNewAgent(t, env2, "Rememberer")
	_, err := env2.eng.MemoryManager.Store(ctx, ag.ID, "agent", "episodic", "agent memory content", 0.5, nil)
	require.NoError(t, err)
	_, err = env2.eng.MemoryManager.Store(ctx, env2.eng.CorpID(), "corp", "policy", "corp memory content", 0.9, nil)
	require.NoError(t, err)

	agentResp := doGet(t, env2.app, "/api/v1/agents/"+ag.ID+"/memories")
	require.Equal(t, http.StatusOK, agentResp.StatusCode)
	agentMems := readBody(t, agentResp)["memories"].([]any)
	require.Len(t, agentMems, 1)
	assert.Equal(t, "agent memory content", agentMems[0].(map[string]any)["content"])
	assert.Equal(t, ag.ID, agentMems[0].(map[string]any)["agent_id"])

	corpResp := doGet(t, env2.app, "/api/v1/corp/memories")
	require.Equal(t, http.StatusOK, corpResp.StatusCode)
	corpMems := readBody(t, corpResp)["memories"].([]any)
	require.Len(t, corpMems, 1)
	assert.Equal(t, "corp memory content", corpMems[0].(map[string]any)["content"])
}

func TestHCAuditLogTableErrors(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "audit_logs")
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/logs").StatusCode)

	// CreateRoom still succeeds even though the audit write fails (logged).
	env2 := hcSetupEnv(t)
	hcDropTable(t, env2, "audit_logs")
	resp := doPost(t, env2.app, http.MethodPost, "/api/v1/rooms", `{"name":"audit-room","purpose":"p"}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
}

func TestHCDecisionAndSocialTableErrors(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "decision_records")
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/decisions").StatusCode)
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/decisions/any").StatusCode)
}

// DSN_41: the social graph is the in-memory Vectra engine — there is no
// table to drop anymore. The successor branch is "engine not started":
// a nil SocialGraph must 503 all three endpoints.
func TestHCSocialGraph_NotReady(t *testing.T) {
	env := hcSetupEnv(t)
	hcNewAgent(t, env, "EdgeOwner")
	orig := env.eng.SocialGraph
	env.eng.SocialGraph = nil
	t.Cleanup(func() { env.eng.SocialGraph = orig })

	assert.Equal(t, http.StatusServiceUnavailable, doGet(t, env.app, "/api/v1/social-graph").StatusCode)
	assert.Equal(t, http.StatusServiceUnavailable,
		doGet(t, env.app, "/api/v1/social-graph/agents/someone/edges").StatusCode)
	assert.Equal(t, http.StatusServiceUnavailable, doGet(t, env.app, "/api/v1/social-graph/stats").StatusCode)
}

func TestHCSchedulerConfigTableError(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "scheduler_configs")
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/settings/ai", `{"stream_output":true}`)
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

func TestHCSandboxZonesTableErrors(t *testing.T) {
	env := hcSetupEnv(t)
	hcDropTable(t, env, "sandbox_zones")
	assert.Equal(t, http.StatusInternalServerError,
		doGet(t, env.app, "/api/v1/agents/a/trusted-zones").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodDelete, "/api/v1/agents/a/trusted-zones/z", "").StatusCode)
}

func TestHCTrustedZone_MissingParams(t *testing.T) {
	env := hcSetupEnv(t)
	h := handlers.New(env.eng)
	env.app.Get("/api/v1/hc/trusted-zones", h.ListTrustedZones)
	env.app.Delete("/api/v1/hc/trusted-zones", h.RemoveTrustedZone)

	assert.Equal(t, http.StatusBadRequest, doGet(t, env.app, "/api/v1/hc/trusted-zones").StatusCode)
	assert.Equal(t, http.StatusBadRequest,
		doPost(t, env.app, http.MethodDelete, "/api/v1/hc/trusted-zones", "").StatusCode)
}

// ---------------------------------------------------------------------------
// RetryAgent: no trigger message → 422
// ---------------------------------------------------------------------------

func TestHCRetryAgent_NoTriggerMessage_422(t *testing.T) {
	env := retryHandlerEnv(t)
	ctx := context.Background()

	agents := env.eng.AgentRegistry.List()
	require.NotEmpty(t, agents)
	agentID := agents[0].Profile.ID

	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "empty-room", "no messages", "user")
	require.NoError(t, err)
	require.NoError(t, env.eng.ChatRoomManager.JoinRoom(ctx, room.ID, agentID))

	resp := doPost(t, env.app, http.MethodPost,
		"/api/v1/rooms/"+room.ID+"/agents/"+agentID+"/retry", `{}`)
	assert.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
}

// ---------------------------------------------------------------------------
// Social graph: edge with unknown FromID is filtered
// ---------------------------------------------------------------------------

func TestHCSocialGraph_UnknownFromAgentEdgeFiltered(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	ag := hcNewAgent(t, env, "Known")
	other := hcNewAgent(t, env, "Other")

	// The ghost endpoint is a first-class external node in the graph; the
	// API read side must still filter its edge out.
	require.NoError(t, env.eng.SocialGraph.RecordInteraction(ctx, "ghost-agent", ag.ID, "MENTIONED"))
	require.NoError(t, env.eng.SocialGraph.RecordInteraction(ctx, other.ID, ag.ID, "MENTIONED"))

	// Published snapshots refresh shortly after writes; wait until exactly
	// the known edge is visible (the ghost one filtered).
	require.Eventually(t, func() bool {
		resp := doGet(t, env.app, "/api/v1/social-graph")
		if resp.StatusCode != http.StatusOK {
			return false
		}
		edges := readBody(t, resp)["edges"].([]any)
		return len(edges) == 1
	}, 2*time.Second, 20*time.Millisecond)
}

// ---------------------------------------------------------------------------
// External skills: scan error on ListExternalSkills
// ---------------------------------------------------------------------------

func TestHCListExternalSkills_ScanError500(t *testing.T) {
	env := hcSetupEnv(t)
	orig := env.eng.ExternalSkillScanner
	defer func() { env.eng.ExternalSkillScanner = orig }()

	filePath := filepath.Join(t.TempDir(), "afile")
	require.NoError(t, os.WriteFile(filePath, []byte("x"), 0o644))
	env.eng.ExternalSkillScanner.SetSource("claude", filePath)

	resp := doGet(t, env.app, "/api/v1/settings/skills")
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

// ---------------------------------------------------------------------------
// memory_engine: repo errors + successful probe
// ---------------------------------------------------------------------------

func TestHCMemoryEngine_CorpsTableErrors(t *testing.T) {
	env := setupMemoryEnv(t)
	_, err := env.sdb.DB.Exec(`PRAGMA foreign_keys = OFF`)
	require.NoError(t, err)
	_, err = env.sdb.DB.Exec(`DROP TABLE IF EXISTS corps`)
	require.NoError(t, err)

	resp := doPost(t, env.app, http.MethodPatch, "/api/v1/corps/"+env.corpID+"/memory-engine",
		`{"memory_engine":{"type":"ladym"}}`)
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)

	resp2 := doGet(t, env.app, "/api/v1/corps/"+env.corpID+"/memory-engine")
	assert.Equal(t, http.StatusInternalServerError, resp2.StatusCode)
}

func TestHCProbeEmbeddingModels_SuccessAgainstTestServer(t *testing.T) {
	env := setupMemoryEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"name":"nomic-embed-text:latest"},{"name":"llama3:8b"}]}`))
	}))
	defer srv.Close()

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/memory/probe-embedding-models",
		`{"provider":"ollama","base_url":"`+srv.URL+`"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	models := readBody(t, resp)["models"].([]any)
	assert.Len(t, models, 2)
	first := models[0].(map[string]any)
	assert.Equal(t, "nomic-embed-text:latest", first["name"])
}

// ---------------------------------------------------------------------------
// python_env: stub-driven failure branches
// ---------------------------------------------------------------------------

func hcSetupPythonWithRoutes(t *testing.T) (*testEnv, *stubUv) {
	t.Helper()
	env, stub := setupPythonEnv(t)
	h := handlers.New(env.eng)
	api := env.app.Group("/api/v1")
	// Param-less mounts for the corp-id-required branches.
	api.Post("/hc/python-env", h.CreatePythonEnv)
	api.Get("/hc/python-env-packages", h.ListPythonPackages)
	api.Post("/hc/python-env-packages", h.InstallPythonPackage)
	api.Delete("/hc/python-env-packages", h.UninstallPythonPackage)
	return env, stub
}

func TestHCPythonEnv_CorpIDRequiredBranches(t *testing.T) {
	env, _ := hcSetupPythonWithRoutes(t)

	assert.Equal(t, http.StatusBadRequest,
		doPost(t, env.app, http.MethodPost, "/api/v1/hc/python-env", `{}`).StatusCode)
	assert.Equal(t, http.StatusBadRequest,
		doGet(t, env.app, "/api/v1/hc/python-env-packages").StatusCode)
	assert.Equal(t, http.StatusBadRequest,
		doPost(t, env.app, http.MethodPost, "/api/v1/hc/python-env-packages", `{"packages":["a"]}`).StatusCode)
	assert.Equal(t, http.StatusBadRequest,
		doPost(t, env.app, http.MethodDelete, "/api/v1/hc/python-env-packages", "").StatusCode)
}

func TestHCPythonEnv_CorpNotFoundBranches(t *testing.T) {
	env, stub := hcSetupPythonWithRoutes(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}

	assert.Equal(t, http.StatusNotFound,
		doPost(t, env.app, http.MethodPost, "/api/v1/corps/no-such-corp/python-env", `{}`).StatusCode)
	assert.Equal(t, http.StatusNotFound,
		doGet(t, env.app, "/api/v1/corps/no-such-corp/python-env").StatusCode)
	assert.Equal(t, http.StatusNotFound,
		doGet(t, env.app, "/api/v1/corps/no-such-corp/python-env/packages").StatusCode)
	assert.Equal(t, http.StatusNotFound,
		doPost(t, env.app, http.MethodPost, "/api/v1/corps/no-such-corp/python-env/packages", `{"packages":["a"]}`).StatusCode)
	assert.Equal(t, http.StatusNotFound,
		doPost(t, env.app, http.MethodDelete, "/api/v1/corps/no-such-corp/python-env/packages/x", "").StatusCode)
}

// hcNilResolveUv wraps stubUv but makes ResolveUvBinary return (nil, err),
// which the shared stub cannot express (it always synthesizes a resolution).
type hcNilResolveUv struct{ *stubUv }

func (s *hcNilResolveUv) ResolveUvBinary(context.Context, string, bool) (*uvbridge.UvBinaryResolution, error) {
	return nil, errStr("uv resolve exploded")
}

func TestHCPythonEnv_StubFailures(t *testing.T) {
	t.Run("uv status resolve error 500", func(t *testing.T) {
		env, stub := hcSetupPythonWithRoutes(t)
		env.eng.UvManager = &hcNilResolveUv{stubUv: stub}
		resp := doGet(t, env.app, "/api/v1/settings/uv")
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("set uv path invalid json 400", func(t *testing.T) {
		env, _ := hcSetupPythonWithRoutes(t)
		resp := doPost(t, env.app, http.MethodPut, "/api/v1/settings/uv", `{oops`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("set uv path persist error 500", func(t *testing.T) {
		env, _ := hcSetupPythonWithRoutes(t)
		bin := filepath.Join(t.TempDir(), "uv-bin")
		require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755))
		require.NoError(t, env.db.Close()) // AppSettingsRepo.Set now fails
		resp := doPost(t, env.app, http.MethodPut, "/api/v1/settings/uv",
			`{"binary_path":"`+bin+`"}`)
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("create env fails 500", func(t *testing.T) {
		env, stub := hcSetupPythonWithRoutes(t)
		stub.createErr = errStr("create failed")
		resp := doPost(t, env.app, http.MethodPost,
			"/api/v1/corps/"+firstCorpID(t, env)+"/python-env", `{}`)
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("env exists reports path", func(t *testing.T) {
		env, stub := hcSetupPythonWithRoutes(t)
		stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
		resp := doGet(t, env.app, "/api/v1/corps/"+firstCorpID(t, env)+"/python-env")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, true, body["exists"])
		assert.NotEmpty(t, body["path"])
	})
	t.Run("list packages pip error 500", func(t *testing.T) {
		env, stub := hcSetupPythonWithRoutes(t)
		stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
		stub.pipListErr = errStr("pip list failed")
		resp := doGet(t, env.app, "/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages")
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("list packages resolve error 503", func(t *testing.T) {
		env, stub := hcSetupPythonWithRoutes(t)
		stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
		stub.resolveErr = errStr("no uv")
		resp := doGet(t, env.app, "/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages")
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})
	t.Run("install invalid json 400", func(t *testing.T) {
		env, _ := hcSetupPythonWithRoutes(t)
		resp := doPost(t, env.app, http.MethodPost,
			"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", `{oops`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("install resolve error 503", func(t *testing.T) {
		env, stub := hcSetupPythonWithRoutes(t)
		stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
		stub.resolveErr = errStr("no uv")
		resp := doPost(t, env.app, http.MethodPost,
			"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", `{"packages":["httpx"]}`)
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})
	t.Run("uninstall resolve error 503", func(t *testing.T) {
		env, stub := hcSetupPythonWithRoutes(t)
		stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
		stub.resolveErr = errStr("no uv")
		resp := doPost(t, env.app, http.MethodDelete,
			"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages/httpx", "")
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})
	t.Run("uninstall env sentinel 412", func(t *testing.T) {
		env, stub := hcSetupPythonWithRoutes(t)
		stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
		stub.pipUninstErr = uvbridge.ErrEnvNotInitialized
		resp := doPost(t, env.app, http.MethodDelete,
			"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages/httpx", "")
		assert.Equal(t, http.StatusPreconditionFailed, resp.StatusCode)
	})
	t.Run("install failure without audit logger still 500", func(t *testing.T) {
		env, stub := hcSetupPythonWithRoutes(t)
		stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
		stub.pipInstallErr = errStr("boom")
		orig := env.eng.AuditLogger
		env.eng.AuditLogger = nil
		defer func() { env.eng.AuditLogger = orig }()

		resp := doPost(t, env.app, http.MethodPost,
			"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages", `{"packages":["httpx"]}`)
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
}

// ---------------------------------------------------------------------------
// provider_handlers: DB-failure and malformed-config branches
// ---------------------------------------------------------------------------

func TestHCProviderTableErrors(t *testing.T) {
	env := hcProviderEnv(t)
	hcDropTable(t, env, "provider_configs")

	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/providers").StatusCode)
	assert.Equal(t, http.StatusInternalServerError, doGet(t, env.app, "/api/v1/providers/x").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodPut, "/api/v1/providers/x", `{"model":"m"}`).StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodDelete, "/api/v1/providers/x", "").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doGet(t, env.app, "/api/v1/providers/x/api-key").StatusCode)
	assert.Equal(t, http.StatusInternalServerError,
		doPost(t, env.app, http.MethodPost, "/api/v1/providers/x/ping", "").StatusCode)
}

func TestHCProviderMalformedConfigBranches(t *testing.T) {
	env := hcProviderEnv(t)
	id := hcCreateProvider(t, env, `{"name":"badcfg","type":"langchain","partner":"ollama","model":"llama3"}`)
	_, err := env.db.Exec(`UPDATE provider_configs SET config = ? WHERE id = ?`, `{not json`, id)
	require.NoError(t, err)

	t.Run("api key endpoint returns 500 on invalid config", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/providers/"+id+"/api-key")
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("update resets config to empty map", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, `{"model":"m2"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, "m2", body["model"])
		assert.Empty(t, body["base_url"], "invalid prior config must be discarded")
	})
}

func TestHCProviderAPIKey_DecryptFailures(t *testing.T) {
	env := hcProviderEnv(t)
	kp, err := crypto.GenerateKeyPair()
	require.NoError(t, err)
	require.NoError(t, env.eng.EncryptionKeyRepo.Create(context.Background(), &repository.EncryptionKey{
		PublicKey:  kp.PublicKeyPEM,
		PrivateKey: kp.PrivateKeyPEM,
	}))
	id := hcCreateProvider(t, env, `{"name":"gc","type":"langchain","partner":"openai","api_key":"sk-good"}`)

	t.Run("undecryptable ciphertext 500", func(t *testing.T) {
		_, err := env.db.Exec(`UPDATE provider_configs SET config = ? WHERE id = ?`,
			`{"api_key_encrypted":"@@not-valid-ciphertext@@"}`, id)
		require.NoError(t, err)
		resp := doGet(t, env.app, "/api/v1/providers/"+id+"/api-key")
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})

	t.Run("encryption table gone 500", func(t *testing.T) {
		id2 := hcCreateProvider(t, env, `{"name":"nk","type":"langchain","partner":"openai","api_key":"sk-2"}`)
		hcDropTable(t, env, "encryption_keys")
		resp := doGet(t, env.app, "/api/v1/providers/"+id2+"/api-key")
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
}

func TestHCPingTestProvider_DefaultModelsPerType(t *testing.T) {
	env := hcProviderEnv(t)
	// DSN_46: providerDefaultModel is partner-scoped for the langchain
	// provider. Each partner without an explicit model falls back to its
	// default; the unreachable base URL makes the ping fail. Non-ollama HTTP
	// clients retry with backoff, so allow a generous per-request timeout.
	for _, partner := range []string{"openai", "gemini"} {
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/providers/ping-test",
			strings.NewReader(`{"type":"langchain","partner":"`+partner+`","base_url":"http://127.0.0.1:1"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := env.app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second})
		require.NoError(t, err, partner)
		require.Equal(t, http.StatusOK, resp.StatusCode, partner)
		body := readBody(t, resp)
		assert.Equal(t, false, body["ok"], partner)
		assert.NotEmpty(t, body["error"], partner)
	}

	t.Run("langchain without partner fails fast", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers/ping-test", `{"type":"langchain"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, false, body["ok"])
		assert.Contains(t, body["error"], "partner field required")
	})
}

func TestHCPingTestProvider_InvalidJSON(t *testing.T) {
	env := hcProviderEnv(t)
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers/ping-test", `{oops`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// ---------------------------------------------------------------------------
// security_handlers: DB-failure branches
// ---------------------------------------------------------------------------

func TestHCSecurityTableErrors(t *testing.T) {
	t.Run("encryption table gone: status 500", func(t *testing.T) {
		env := hcProviderEnv(t)
		hcDropTable(t, env, "encryption_keys")
		resp := doGet(t, env.app, "/api/v1/security/encryption-status")
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("encryption table gone: generate 500", func(t *testing.T) {
		env := hcProviderEnv(t)
		hcDropTable(t, env, "encryption_keys")
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/security/encryption-key", "")
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("provider table gone: status 500", func(t *testing.T) {
		env := hcProviderEnv(t)
		hcDropTable(t, env, "provider_configs")
		resp := doGet(t, env.app, "/api/v1/security/encryption-status")
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("provider table gone after init: generate 500", func(t *testing.T) {
		env := hcProviderEnv(t)
		gen := doPost(t, env.app, http.MethodPost, "/api/v1/security/encryption-key", "")
		require.Equal(t, http.StatusCreated, gen.StatusCode)
		hcDropTable(t, env, "provider_configs")
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/security/encryption-key", "")
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("encrypted provider data surfaces in status", func(t *testing.T) {
		env := hcProviderEnv(t)
		kp, err := crypto.GenerateKeyPair()
		require.NoError(t, err)
		require.NoError(t, env.eng.EncryptionKeyRepo.Create(context.Background(), &repository.EncryptionKey{
			PublicKey:  kp.PublicKeyPEM,
			PrivateKey: kp.PrivateKeyPEM,
		}))
		hcCreateProvider(t, env, `{"name":"counted","type":"langchain","partner":"openai","api_key":"sk-count"}`)

		resp := doGet(t, env.app, "/api/v1/security/encryption-status")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, true, body["initialized"])
		assert.Equal(t, true, body["has_encrypted_data"])
		assert.EqualValues(t, 1, body["encrypted_count"])
	})
}
