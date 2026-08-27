package handlers_test

// misc_handlers_cov_test.go — coverage top-ups for decision_handlers.go,
// metrics_handlers.go, orchestration_handlers.go, approval_handlers.go,
// social_graph_handlers.go, trusted_zone_handlers.go,
// memory_engine_handlers.go and python_env_handlers.go. All new top-level
// identifiers carry the "hc" prefix.

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ---------------------------------------------------------------------------
// decision_handlers.go
// ---------------------------------------------------------------------------

// hcSeedDecisions creates n decision records tied to one agent/room/message.
func hcSeedDecisions(t *testing.T, env *testEnv, n int) []*repository.DecisionRecord {
	t.Helper()
	ctx := context.Background()
	ag := hcNewAgent(t, env, "Decider")
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "decision-room", "d", "user")
	require.NoError(t, err)

	records := make([]*repository.DecisionRecord, 0, n)
	for i := 0; i < n; i++ {
		msg, err := env.eng.ChatRoomManager.SendMessage(ctx, room.ID, "user",
			"question "+string(rune('a'+i)), repository.MessageTypeText)
		require.NoError(t, err)
		rec := &repository.DecisionRecord{
			EventID: msg.ID, AgentID: ag.ID, RoomID: room.ID,
			CompositeScore: 0.5, Decision: "CONSIDER",
			MonologueAction: "REPLY", FinalAction: "REPLY", Reasoning: "seed",
		}
		require.NoError(t, env.eng.DecisionRecordRepo().Create(ctx, rec))
		records = append(records, rec)
	}
	return records
}

func TestHCListDecisions_QueryValidation(t *testing.T) {
	env := hcSetupEnv(t)
	hcSeedDecisions(t, env, 1)

	cases := []struct {
		name   string
		query  string
		status int
	}{
		{"invalid date_from", "?date_from=not-a-date", http.StatusBadRequest},
		{"invalid date_to", "?date_to=yesterday", http.StatusBadRequest},
		{"valid window", "?date_from=2020-01-01T00:00:00Z&date_to=2050-01-01T00:00:00Z", http.StatusOK},
		{"decision filter", "?decision=CONSIDER", http.StatusOK},
		{"limit zero defaults", "?limit=0", http.StatusOK},
		{"limit negative defaults", "?limit=-5", http.StatusOK},
		{"limit garbage defaults", "?limit=abc", http.StatusOK},
		{"limit oversize clamped", "?limit=9999", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := doGet(t, env.app, "/api/v1/decisions"+tc.query)
			assert.Equal(t, tc.status, resp.StatusCode)
		})
	}
}

func TestHCListDecisions_CursorSecondPageOmitsStats(t *testing.T) {
	env := hcSetupEnv(t)
	hcSeedDecisions(t, env, 3)

	resp := doGet(t, env.app, "/api/v1/decisions?limit=2")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	page1 := readBody(t, resp)
	assert.Equal(t, true, page1["has_more"])
	assert.Len(t, page1["items"].([]any), 2)
	require.NotNil(t, page1["stats"], "first page must include stats")
	cursor := page1["next_cursor"].(string)
	assert.NotEmpty(t, cursor)

	resp2 := doGet(t, env.app, "/api/v1/decisions?limit=2&cursor="+cursor)
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	page2 := readBody(t, resp2)
	assert.Len(t, page2["items"].([]any), 1)
	assert.Nil(t, page2["stats"], "subsequent pages must omit stats")
}

func TestHCGetDecision_NotFound(t *testing.T) {
	env := hcSetupEnv(t)
	resp := doGet(t, env.app, "/api/v1/decisions/nonexistent")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// ---------------------------------------------------------------------------
// metrics_handlers.go
// ---------------------------------------------------------------------------

func TestHCMetricsEndpoints(t *testing.T) {
	env := hcSetupEnv(t)

	collector := env.eng.MetricsCollector
	require.NotNil(t, collector)
	collector.RecordRequest("ollama", 25*time.Millisecond, 10, 20, nil)
	collector.RecordRequest("ollama", 35*time.Millisecond, 0, 0, errors.New("boom"))
	collector.RecordAgentActivity("agent-1", "Alice", 2*time.Second, "reply", "success")

	mh := handlers.NewMetricsHandler(collector)
	api := env.app.Group("/api/v1")
	api.Get("/metrics", mh.GetMetrics)
	api.Get("/metrics/providers", mh.GetProviderMetrics)
	api.Get("/metrics/agents", mh.GetAgentMetrics)

	t.Run("full snapshot", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/metrics")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Contains(t, body, "provider_metrics")
		assert.Contains(t, body, "agent_metrics")
	})
	t.Run("provider metrics", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/metrics/providers")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		provs := readBody(t, resp)["providers"].(map[string]any)
		require.Contains(t, provs, "ollama")
		ollama := provs["ollama"].(map[string]any)
		assert.EqualValues(t, 2, ollama["total_requests"])
		assert.EqualValues(t, 1, ollama["total_errors"])
	})
	t.Run("agent metrics", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/metrics/agents")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		agents := readBody(t, resp)["agents"].(map[string]any)
		require.Contains(t, agents, "agent-1")
	})
}

// ---------------------------------------------------------------------------
// orchestration_handlers.go
// ---------------------------------------------------------------------------

func TestHCOrchestrationHandlers(t *testing.T) {
	env := hcSetupEnv(t)
	oh := handlers.NewOrchestrationHandler(env.eng.TaskOrchestrator)
	api := env.app.Group("/api/v1")
	api.Get("/orchestration/:id/state", oh.GetOrchestrationState)
	api.Post("/orchestration/:id/approve", oh.ApprovePlan)
	api.Post("/orchestration/:id/reject", oh.RejectPlan)
	// Param-less mount exercises the "task id required" branches.
	api.Get("/orchestration-state", oh.GetOrchestrationState)
	api.Post("/orchestration-approve", oh.ApprovePlan)
	api.Post("/orchestration-reject", oh.RejectPlan)

	t.Run("missing task id 400", func(t *testing.T) {
		assert.Equal(t, http.StatusBadRequest, doGet(t, env.app, "/api/v1/orchestration-state").StatusCode)
		assert.Equal(t, http.StatusBadRequest, doPost(t, env.app, http.MethodPost, "/api/v1/orchestration-approve", "").StatusCode)
		assert.Equal(t, http.StatusBadRequest, doPost(t, env.app, http.MethodPost, "/api/v1/orchestration-reject", `{"feedback":"x"}`).StatusCode)
	})
	t.Run("unknown task state 404", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/orchestration/no-such-task/state")
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
	t.Run("approve unknown task 409", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/orchestration/no-such-task/approve", "")
		assert.Equal(t, http.StatusConflict, resp.StatusCode)
	})
	t.Run("reject validation", func(t *testing.T) {
		assert.Equal(t, http.StatusBadRequest,
			doPost(t, env.app, http.MethodPost, "/api/v1/orchestration/no-such-task/reject", `{oops`).StatusCode)
		assert.Equal(t, http.StatusBadRequest,
			doPost(t, env.app, http.MethodPost, "/api/v1/orchestration/no-such-task/reject", `{"feedback":""}`).StatusCode)
		assert.Equal(t, http.StatusConflict,
			doPost(t, env.app, http.MethodPost, "/api/v1/orchestration/no-such-task/reject", `{"feedback":"redo"}`).StatusCode)
	})
	t.Run("existing task state 200", func(t *testing.T) {
		// A root task created with a room and a CEO present gets an
		// orchestration state via the EventTaskCreated subscription.
		ctx := context.Background()
		agents := env.eng.AgentRegistry.List()
		require.NotEmpty(t, agents)
		anyAgent := agents[0].Profile.ID
		room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "orch-room", "o", "user")
		require.NoError(t, err)
		task, err := env.eng.TaskManager.CreateTask(ctx, "Orchestrated", "d", anyAgent, 1, room.ID)
		require.NoError(t, err)

		// The orchestrator handles the event synchronously; a short retry
		// loop guards against subscription ordering.
		var respCode int
		var body map[string]any
		require.Eventually(t, func() bool {
			resp := doGet(t, env.app, "/api/v1/orchestration/"+task.ID+"/state")
			respCode = resp.StatusCode
			if respCode == http.StatusOK {
				body = readBody(t, resp)
			}
			return respCode == http.StatusOK
		}, 2*time.Second, 20*time.Millisecond)
		assert.Equal(t, task.ID, body["task_id"])
		assert.Equal(t, room.ID, body["room_id"])
		assert.NotEmpty(t, body["stage"])
	})
}

// ---------------------------------------------------------------------------
// approval_handlers.go
// ---------------------------------------------------------------------------

func TestHCResolveToolApproval_Validation(t *testing.T) {
	env := hcSetupEnv(t)
	require.NotNil(t, env.eng.ToolApproval)

	t.Run("invalid json", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/tool-approvals/x/resolve", `{oops`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("invalid decision", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/tool-approvals/x/resolve", `{"decision":"maybe"}`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("unknown approval 404", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/tool-approvals/no-such/resolve", `{"decision":"allow"}`)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
}

func TestHCRemoveApprovalRule_Lifecycle(t *testing.T) {
	env := hcSetupEnv(t)
	require.NotNil(t, env.eng.ToolApproval)

	t.Run("unknown rule 404", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodDelete, "/api/v1/tool-approvals/rules/no-such-rule", "")
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
	t.Run("existing rule removed 200", func(t *testing.T) {
		done := make(chan struct{})
		go func() {
			defer close(done)
			env.eng.ToolApproval.RequestApproval("hc-agent", "HC", "Write", nil)
		}()
		require.Eventually(t, func() bool {
			return len(env.eng.ToolApproval.ListPending()) == 1
		}, eventuallyTimeout, eventuallyTick)
		pending := env.eng.ToolApproval.ListPending()[0]

		resp := doPost(t, env.app, http.MethodPost,
			"/api/v1/tool-approvals/"+pending.ID+"/resolve",
			`{"decision":"always_allow","message":"hc"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		<-done

		rules := env.eng.ToolApproval.ListSessionRules()
		require.Len(t, rules, 1)
		delResp := doPost(t, env.app, http.MethodDelete, "/api/v1/tool-approvals/rules/"+rules[0].ID, "")
		require.Equal(t, http.StatusOK, delResp.StatusCode)
		assert.Equal(t, true, readBody(t, delResp)["ok"])
		assert.Empty(t, env.eng.ToolApproval.ListSessionRules())
	})
}

// ---------------------------------------------------------------------------
// social_graph_handlers.go
// ---------------------------------------------------------------------------

func TestHCSocialGraph_QueryValidation(t *testing.T) {
	env := hcSetupEnv(t)
	hcNewAgent(t, env, "GraphMember")

	cases := []struct {
		name   string
		query  string
		status int
	}{
		{"invalid min_weight", "?min_weight=heavy", http.StatusBadRequest},
		{"invalid since", "?since=once-upon-a-time", http.StatusBadRequest},
		{"valid min_weight", "?min_weight=0.5", http.StatusOK},
		{"valid since", "?since=2020-01-01T00:00:00Z", http.StatusOK},
		{"types filter", "?types=MENTIONED,COLLABORATED", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := doGet(t, env.app, "/api/v1/social-graph"+tc.query)
			assert.Equal(t, tc.status, resp.StatusCode)
		})
	}
}

func TestHCSocialGraph_AgentEdgesUnknownAgent404(t *testing.T) {
	env := hcSetupEnv(t)
	resp := doGet(t, env.app, "/api/v1/social-graph/agents/nonexistent/edges")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestHCSocialGraph_UnassignedDepartmentLabel(t *testing.T) {
	env := hcSetupEnv(t)
	// Agent with no department — node department must degrade to "unassigned".
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), Name: "Floater", Role: "Dev", Level: "IC",
		Provider: "claude", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(context.Background(), ag))

	resp := doGet(t, env.app, "/api/v1/social-graph")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	nodes := readBody(t, resp)["nodes"].([]any)
	found := false
	for _, n := range nodes {
		m := n.(map[string]any)
		if m["id"] == ag.ID {
			found = true
			assert.Equal(t, "unassigned", m["department"])
		}
	}
	assert.True(t, found, "agent must appear as a node")
}

// ---------------------------------------------------------------------------
// trusted_zone_handlers.go — permLabel bitmask branches
// ---------------------------------------------------------------------------

func TestHCTrustedZonePermissionLabels(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	ag := hcNewAgent(t, env, "Perms")

	cases := []struct {
		path string
		perm engine.ZonePermission
		want string
	}{
		{"/hc/all", engine.ZoneAll, "all"},
		{"/hc/r", engine.ZoneRead, "r"},
		{"/hc/rw", engine.ZoneReadWrite, "rw"},
		{"/hc/d", engine.ZoneDelete, "d"},
		{"/hc/x", engine.ZoneExecute, "x"},
		{"/hc/none", engine.ZonePermission(0), "none"},
	}
	for _, tc := range cases {
		require.NoError(t, env.eng.SandboxManager.AddTrustedZone(ctx, ag.ID, tc.path, tc.perm, false, "hc"))
	}

	resp := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/trusted-zones")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	zones := body["zones"].([]any)
	labels := body["permission_label"].(map[string]any)

	seen := map[string]string{}
	for _, z := range zones {
		m := z.(map[string]any)
		seen[m["zone_path"].(string)] = labels[m["id"].(string)].(string)
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, seen[tc.path], "path %s", tc.path)
	}
}

func TestHCTrustedZoneNilManager(t *testing.T) {
	env := hcSetupEnv(t)
	orig := env.eng.SandboxManager
	env.eng.SandboxManager = nil
	defer func() { env.eng.SandboxManager = orig }()

	resp := doGet(t, env.app, "/api/v1/agents/anyone/trusted-zones")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Empty(t, body["zones"].([]any))
	assert.Empty(t, body["permission_label"].(map[string]any))

	del := doPost(t, env.app, http.MethodDelete, "/api/v1/agents/anyone/trusted-zones/z1", "")
	assert.Equal(t, http.StatusServiceUnavailable, del.StatusCode)
}

// ---------------------------------------------------------------------------
// memory_engine_handlers.go — validation branches
// ---------------------------------------------------------------------------

func TestHCMemoryEngine_MissingCorpID(t *testing.T) {
	env := setupMemoryEnv(t)
	h := handlers.New(env.eng)
	api := env.app.Group("/api/v1")
	// Param-less mounts to hit the "corp id is required" branches.
	api.Patch("/hc/memory-engine", h.UpdateCorpMemoryEngine)
	api.Get("/hc/memory-engine", h.GetCorpMemoryEngine)
	api.Post("/hc/memory-reindex", h.ReindexCorpMemory)
	api.Post("/hc/probe-embedding-models", h.ProbeEmbeddingModels)

	assert.Equal(t, http.StatusBadRequest,
		doPost(t, env.app, http.MethodPatch, "/api/v1/hc/memory-engine", `{"memory_engine":null}`).StatusCode)
	assert.Equal(t, http.StatusBadRequest,
		doGet(t, env.app, "/api/v1/hc/memory-engine").StatusCode)
	assert.Equal(t, http.StatusBadRequest,
		doPost(t, env.app, http.MethodPost, "/api/v1/hc/memory-reindex", `{}`).StatusCode)
	assert.Equal(t, http.StatusBadRequest,
		doPost(t, env.app, http.MethodPost, "/api/v1/hc/probe-embedding-models", `{oops`).StatusCode)
}

func TestHCMemoryEngine_ReindexStatusLifecycle(t *testing.T) {
	env := setupMemoryEnv(t)

	// Before any reindex: 404 (covered by the existing suite too).
	resp := doGet(t, env.app, "/api/v1/corps/"+env.corpID+"/memory/reindex")
	require.Equal(t, http.StatusNotFound, resp.StatusCode)

	// Kick off a reindex, then the status endpoint must return 200 with a body.
	start := doPost(t, env.app, http.MethodPost, "/api/v1/corps/"+env.corpID+"/memory/reindex", `{}`)
	require.Equal(t, http.StatusOK, start.StatusCode)

	status := doGet(t, env.app, "/api/v1/corps/"+env.corpID+"/memory/reindex")
	require.Equal(t, http.StatusOK, status.StatusCode)
	body := readBody(t, status)
	assert.Contains(t, []string{"running", "completed", "failed"}, body["status"])
}

// ---------------------------------------------------------------------------
// python_env_handlers.go — missing-param and repo branches
// ---------------------------------------------------------------------------

func TestHCPythonEnv_MissingParams(t *testing.T) {
	env, _ := setupPythonEnv(t)
	h := handlers.New(env.eng)
	api := env.app.Group("/api/v1")
	// Param-less mounts for the corp-id-required branches.
	api.Get("/hc/python-env", h.GetPythonEnvStatus)
	// Same path shape minus :pkg — exercises the "package name is required"
	// branch while keeping the corp id present. (A DELETE on the exact
	// packages path would collide with the POST route → 405.)
	api.Delete("/corps/:id/hc-uninstall", h.UninstallPythonPackage)

	assert.Equal(t, http.StatusBadRequest,
		doGet(t, env.app, "/api/v1/hc/python-env").StatusCode)
	// corp id present but package missing.
	deleted := doPost(t, env.app, http.MethodDelete,
		"/api/v1/corps/"+firstCorpID(t, env)+"/hc-uninstall", "")
	assert.Equal(t, http.StatusBadRequest, deleted.StatusCode)
}

func TestHCPythonEnv_UninstallFailure500(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.persistentExists = map[string]bool{firstCorpName(t, env): true}
	stub.pipUninstErr = errors.New("uninstall exploded")

	resp := doPost(t, env.app, http.MethodDelete,
		"/api/v1/corps/"+firstCorpID(t, env)+"/python-env/packages/requests", "")
	require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

func TestHCPythonEnv_ReadExplicitUvPath_NilRepo(t *testing.T) {
	env, stub := setupPythonEnv(t)
	stub.resolveRes = nil // not-found resolution is not an error for GET

	orig := env.eng.AppSettingsRepo
	env.eng.AppSettingsRepo = nil
	defer func() { env.eng.AppSettingsRepo = orig }()

	resp := doGet(t, env.app, "/api/v1/settings/uv")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "not-found", body["source"])
}

func TestHCPythonEnv_ReadExplicitUvPath_RepoError(t *testing.T) {
	env, _ := setupPythonEnv(t)

	// Close the underlying DB so the app_settings read fails; the handler
	// must degrade to an empty explicit path rather than erroring.
	require.NoError(t, env.db.Close())
	resp := doGet(t, env.app, "/api/v1/settings/uv")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, readBody(t, resp), "source")
}
