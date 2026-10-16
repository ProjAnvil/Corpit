package handlers_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

type testEnv struct {
	app *fiber.App
	eng *engine.Engine
	db  *sql.DB
	sdb *storage.DB
}

func setupEnv(t *testing.T) *testEnv {
	t.Helper()
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	sdb.DB.SetMaxOpenConns(1)
	require.NoError(t, storage.Migrate(sdb.DB))

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{
		Storage: config.StorageConfig{
			DBPath:       ":memory:",
			WorkspaceDir: config.CorpsDir(),
		},
	}

	eng := engine.NewEngine(cfg, sdb.DB, sdb.DB)
	// Isolate the external skill scanner from the developer's real
	// ~/.claude/skills before boot sync registers anything — otherwise the
	// machine's personal skills leak into the test registry (visible since
	// DSN_39 exposed GET /skills). Individual tests can still point the
	// scanner at their own dirs via SetSource.
	if eng.ExternalSkillScanner != nil {
		eng.ExternalSkillScanner.SetSource("claude", t.TempDir())
	}
	ctx := context.Background()
	require.NoError(t, eng.Init(ctx))
	require.NoError(t, eng.Start(ctx))

	h := handlers.New(eng)
	app := fiber.New(fiber.Config{})
	api := app.Group("/api/v1")

	api.Get("/corp", h.GetCorp)
	api.Get("/corp/org-chart", h.GetOrgChart)
	api.Get("/departments", h.ListDepartments)
	api.Get("/agents", h.ListAgents)
	api.Get("/agents/:id", h.GetAgent)
	api.Get("/agents/:id/status", h.GetAgentStatus)
	api.Get("/agents/:id/settings", h.GetAgentSettings)
	api.Put("/agents/:id/settings", h.UpdateAgentSettings)
	api.Post("/agents", h.CreateAgent)
	api.Patch("/agents/:id", h.UpdateAgent)
	api.Delete("/agents/:id", h.DeleteAgent)
	api.Get("/role-templates", h.ListRoleTemplates)
	api.Get("/skills", h.GetSkillLibrary)
	api.Delete("/skills/:id", h.DeleteSkillLibrary)
	api.Get("/agents/:id/skills", h.GetAgentSkills)
	api.Post("/agents/:id/skills/:skill", h.AttachAgentSkill)
	api.Delete("/agents/:id/skills/:skill", h.DetachAgentSkill)
	api.Get("/mcp/services", h.ListMcpServices)
	api.Post("/mcp/services", h.CreateMcpService)
	api.Patch("/mcp/services/:id", h.UpdateMcpService)
	api.Delete("/mcp/services/:id", h.DeleteMcpService)
	api.Post("/mcp/services/:id/test", h.TestMcpService)
	api.Get("/rooms", h.ListRooms)
	api.Get("/rooms/:id", h.GetRoom)
	api.Get("/rooms/:id/messages", h.ListMessages)
	api.Get("/rooms/:id/members", h.ListRoomMembers)
	api.Post("/rooms/:id/messages", h.SendMessage)
	api.Post("/tasks", h.CreateTask)
	api.Get("/tasks", h.ListTasks)
	api.Get("/tasks/:id", h.GetTask)
	api.Patch("/tasks/:id/status", h.UpdateTaskStatus)
	api.Post("/tasks/:id/assign", h.AssignTask)
	api.Delete("/tasks/:id", h.DeleteTask)
	api.Get("/decisions", h.ListDecisions)
	api.Get("/decisions/:id", h.GetDecision)
	api.Get("/social-graph", h.GetGraph)
	api.Get("/social-graph/stats", h.GetStats)
	api.Get("/social-graph/agents/:id/edges", h.GetAgentEdges)
	api.Get("/tasks/:id/artifacts", h.ListArtifacts)
	api.Get("/agents/:id/memories", h.ListAgentMemories)
	api.Get("/corp/memories", h.ListCorpMemories)
	api.Get("/logs", h.ListLogs)
	api.Post("/corp/pause", h.PauseCorp)
	api.Post("/corp/resume", h.ResumeCorp)
	api.Get("/settings/ai", h.GetAISettings)
	api.Put("/settings/ai", h.UpdateAISettings)

	// Provider routes
	api.Get("/providers", h.ListProviders)
	api.Get("/providers/:id", h.GetProvider)
	api.Post("/providers", h.CreateProvider)
	api.Put("/providers/:id", h.UpdateProvider)
	api.Delete("/providers/:id", h.DeleteProvider)
	api.Post("/providers/:id/ping", h.PingProvider)
	api.Post("/providers/ping-test", h.PingTestProvider)

	// Security routes
	api.Get("/security/encryption-status", h.GetEncryptionStatus)
	api.Post("/security/encryption-key", h.GenerateEncryptionKey)

	// Tool approval routes (DSN_26 I7: boundary context passthrough)
	api.Get("/tool-approvals", h.ListPendingApprovals)
	api.Post("/tool-approvals/:id/resolve", h.ResolveToolApproval)
	api.Get("/tool-approvals/rules", h.ListApprovalRules)
	api.Delete("/tool-approvals/rules/:id", h.RemoveApprovalRule)

	// TrustedZone routes (DSN_26 I7-followup: L3 boundary visualization)
	api.Get("/agents/:id/trusted-zones", h.ListTrustedZones)
	api.Delete("/agents/:id/trusted-zones/:zid", h.RemoveTrustedZone)

	t.Cleanup(func() {
		eng.Stop()
		sdb.Close()
	})
	return &testEnv{app: app, eng: eng, db: sdb.DB, sdb: sdb}
}

func doGet(t *testing.T, app *fiber.App, path string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, path, nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	return resp
}

func doPost(t *testing.T, app *fiber.App, method, path, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	require.NoError(t, err)
	return resp
}

func readBody(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	return m
}

func TestGetCorp(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/corp")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "Corpit IT", body["name"])
}

func TestGetOrgChart(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/corp/org-chart")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestListDepartments(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/departments")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestListAgents_Empty(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/agents")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestCreateAndGetAgent(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Engineering"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	body := `{"name":"Alice","role":"Developer","level":"IC","dept_id":"` + dept.ID + `","provider":"claude","model":"claude-sonnet-4-20250514"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents", body)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	agentID := created["id"].(string)
	assert.Equal(t, "Alice", created["name"])
	resp2 := doGet(t, env.app, "/api/v1/agents/"+agentID)
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	got := readBody(t, resp2)
	assert.Equal(t, agentID, got["id"])
}

func TestGetAgent_NotFound(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/agents/nonexistent")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestListRooms(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/rooms")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	rooms := body["rooms"].([]any)
	assert.NotNil(t, rooms)
}

func TestCreateTask_And_ListTasks(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), DeptID: dept.ID,
		Name: "Bob", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	// Task must be bound to a room context (room_id required).
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "task-room", "for task", ag.ID)
	require.NoError(t, err)
	body := `{"title":"Build API","description":"Build REST API","created_by":"` + ag.ID + `","priority":1,"room_id":"` + room.ID + `"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/tasks", body)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	assert.Equal(t, "Build API", created["title"])
	assert.Equal(t, room.ID, created["room_id"], "task DTO must echo the room_id")
	assert.Equal(t, "task-room", created["room_name"], "task DTO must include room_name")
	resp2 := doGet(t, env.app, "/api/v1/tasks")
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
}

func TestCreateTask_RequiresRoomID(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), DeptID: dept.ID,
		Name: "Dev", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	// Missing room_id must be rejected with 400, never auto-create a room.
	body := `{"title":"No Room","description":"fail","created_by":"` + ag.ID + `","priority":1}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/tasks", body)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestGetTask_NotFound(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/tasks/nonexistent")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestListArtifacts(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), DeptID: dept.ID,
		Name: "Carol", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	task, err := env.eng.TaskManager.CreateTask(ctx, "T1", "", ag.ID, 1, "")
	require.NoError(t, err)
	_, err = env.eng.TaskManager.CreateArtifact(ctx, task.ID, ag.ID, "code", "main.go", "package main")
	require.NoError(t, err)
	resp := doGet(t, env.app, "/api/v1/tasks/"+task.ID+"/artifacts")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	arts := body["artifacts"].([]any)
	assert.Len(t, arts, 1)
}

func TestSocialGraphEndpoints(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Engineering"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	alice := &repository.Agent{CorpID: env.eng.CorpID(), DeptID: dept.ID, Name: "Alice", Role: "Lead", Level: "Manager", Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle"}
	bob := &repository.Agent{CorpID: env.eng.CorpID(), DeptID: dept.ID, Name: "Bob", Role: "Dev", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle"}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, alice))
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, bob))
	// DSN_41: seed via the live Vectra engine (the frozen table is no
	// longer written). The external "user" endpoint is a first-class node.
	require.NoError(t, env.eng.SocialGraph.RecordInteraction(ctx, alice.ID, bob.ID, "MENTIONED"))
	require.NoError(t, env.eng.SocialGraph.RecordInteraction(ctx, alice.ID, "user", "MENTIONED"))

	// The API reads the published snapshot, which refreshes shortly after
	// writes — wait until the filtered view shows exactly the one edge.
	require.Eventually(t, func() bool {
		resp := doGet(t, env.app, "/api/v1/social-graph?types=MENTIONED")
		if resp.StatusCode != http.StatusOK {
			return false
		}
		edges := readBody(t, resp)["edges"].([]any)
		return len(edges) == 1
	}, 2*time.Second, 20*time.Millisecond)

	resp := doGet(t, env.app, "/api/v1/social-graph?types=MENTIONED")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.GreaterOrEqual(t, len(body["nodes"].([]any)), 2)
	edges := body["edges"].([]any)
	require.Len(t, edges, 1)
	edge := edges[0].(map[string]any)
	assert.Equal(t, "Alice", edge["from_name"])
	assert.Equal(t, "Bob", edge["to_name"])
	assert.Equal(t, "MENTIONED", edge["edge_type"])

	// Stats and per-agent edges read the same snapshot.
	require.Eventually(t, func() bool {
		statsResp := doGet(t, env.app, "/api/v1/social-graph/stats")
		if statsResp.StatusCode != http.StatusOK {
			return false
		}
		return readBody(t, statsResp)["total_edges"].(float64) == 1
	}, 2*time.Second, 20*time.Millisecond)
	statsResp := doGet(t, env.app, "/api/v1/social-graph/stats")
	assert.Equal(t, http.StatusOK, statsResp.StatusCode)
	stats := readBody(t, statsResp)
	assert.GreaterOrEqual(t, stats["total_agents"].(float64), float64(2))
	assert.Equal(t, float64(1), stats["total_edges"])

	agentResp := doGet(t, env.app, "/api/v1/social-graph/agents/"+alice.ID+"/edges")
	assert.Equal(t, http.StatusOK, agentResp.StatusCode)
	agentBody := readBody(t, agentResp)
	assert.Len(t, agentBody["outgoing"].([]any), 1)
	assert.Len(t, agentBody["incoming"].([]any), 0)
}

func TestDecisionEndpoints(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Engineering"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{CorpID: env.eng.CorpID(), DeptID: dept.ID, Name: "Thinker", Role: "Architect", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle"}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "design", "api design", ag.ID)
	require.NoError(t, err)
	msg, err := env.eng.ChatRoomManager.SendMessage(ctx, room.ID, "user", "Should we expose this API?", repository.MessageTypeText)
	require.NoError(t, err)
	record := &repository.DecisionRecord{
		EventID: msg.ID, AgentID: ag.ID, RoomID: room.ID,
		GraphScore: 0.7, SemanticScore: 0.6, TopicScore: 0.8, CompositeScore: 0.72,
		Decision: "CONSIDER", MonologueAction: "REPLY", FinalAction: "REPLY", Reasoning: "Relevant to architecture.",
	}
	require.NoError(t, env.eng.DecisionRecordRepo().Create(ctx, record))

	resp := doGet(t, env.app, "/api/v1/decisions?agent_id="+ag.ID+"&limit=10")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	items := body["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, "CONSIDER", items[0].(map[string]any)["decision"])
	stats := body["stats"].(map[string]any)
	assert.Equal(t, float64(1), stats["total"])
	assert.Equal(t, float64(1), stats["consider"])

	detailResp := doGet(t, env.app, "/api/v1/decisions/"+record.ID)
	assert.Equal(t, http.StatusOK, detailResp.StatusCode)
	detail := readBody(t, detailResp)
	assert.Equal(t, record.ID, detail["id"])
	trigger := detail["trigger_message"].(map[string]any)
	assert.Equal(t, "Should we expose this API?", trigger["content"])
}

func TestSendMessage_And_ListMessages(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), DeptID: dept.ID,
		Name: "Dan", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "test-room", "testing", ag.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))
	body := `{"sender_id":"` + ag.ID + `","content":"hello","type":"text"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/messages", body)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	msg := readBody(t, resp)
	assert.Equal(t, "hello", msg["content"])
	resp2 := doGet(t, env.app, "/api/v1/rooms/"+room.ID+"/messages")
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
}

func TestListRoomMembers(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), DeptID: dept.ID,
		Name: "Eve", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	room, err := env.eng.ChatRoomManager.CreateRoom(ctx, "room2", "testing", ag.ID)
	require.NoError(t, err)
	require.NoError(t, env.eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))
	resp := doGet(t, env.app, "/api/v1/rooms/"+room.ID+"/members")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	members := body["members"].([]any)
	assert.Len(t, members, 1)
}

func TestListLogs(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/logs")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Contains(t, body, "logs")
}

func TestPauseAndResume(t *testing.T) {
	env := setupEnv(t)
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/corp/pause", "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "stopped", body["status"])
	resp2 := doPost(t, env.app, http.MethodPost, "/api/v1/corp/resume", "")
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	body2 := readBody(t, resp2)
	assert.Equal(t, "running", body2["status"])
}

func TestPagination(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	for i := range 5 {
		ag := &repository.Agent{
			CorpID: env.eng.CorpID(), DeptID: dept.ID,
			Name: "Agent" + strings.Repeat("X", i), Role: "Dev",
			Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
		}
		require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
	}
	resp := doGet(t, env.app, "/api/v1/agents?limit=2")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	items := body["items"].([]any)
	assert.Len(t, items, 2)
	assert.Equal(t, true, body["has_more"])
	nextCursor := body["next_cursor"].(string)
	assert.NotEmpty(t, nextCursor)
	resp2 := doGet(t, env.app, "/api/v1/agents?limit=2&cursor="+nextCursor)
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	body2 := readBody(t, resp2)
	items2 := body2["items"].([]any)
	assert.Len(t, items2, 2)
}

func TestPaginateGeneric(t *testing.T) {
	type item struct{ ID, Name string }
	items := []item{{"1", "A"}, {"2", "B"}, {"3", "C"}, {"4", "D"}, {"5", "E"}}
	getID := func(i item) string { return i.ID }
	res := handlers.Paginate(items, "", 2, getID)
	assert.True(t, res.HasMore)
	assert.Equal(t, "2", res.NextCursor)
	page := res.Items.([]item)
	assert.Len(t, page, 2)
	res2 := handlers.Paginate(items, "2", 2, getID)
	assert.True(t, res2.HasMore)
	page2 := res2.Items.([]item)
	assert.Len(t, page2, 2)
	res3 := handlers.Paginate(items, "4", 2, getID)
	assert.False(t, res3.HasMore)
	page3 := res3.Items.([]item)
	assert.Len(t, page3, 1)
}

func TestListAgentMemories(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/agents/nonexist/memories")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	mems := body["memories"].([]any)
	assert.Len(t, mems, 0)
}

func TestListCorpMemories(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/corp/memories")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	mems := body["memories"].([]any)
	assert.Len(t, mems, 0)
}

func TestGetAgentSettings_Temperament(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()

	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Engineering"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	ag := &repository.Agent{
		CorpID:   env.eng.CorpID(),
		DeptID:   dept.ID,
		Name:     "Tester",
		Role:     "Dev",
		Level:    "IC",
		Provider: "langchain",
		Model:    "claude-sonnet-4-20250514",
		Status:   "idle",
		Config:   `{"personality":{"persona":"careful; formal; analytical","temperament":"steady"},"skills":["testing"]}`,
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

	resp := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/settings")
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	body := readBody(t, resp)
	personality := body["personality"].(map[string]any)
	assert.Equal(t, "steady", personality["temperament"])
	assert.Equal(t, "careful; formal; analytical", personality["persona"])
}

func TestGetAgentSettings_NotFound(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/agents/nonexistent/settings")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestUpdateAgentSettings_Temperament(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()

	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Engineering"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	ag := &repository.Agent{
		CorpID:   env.eng.CorpID(),
		DeptID:   dept.ID,
		Name:     "Updater",
		Role:     "Dev",
		Level:    "IC",
		Provider: "langchain",
		Model:    "claude-sonnet-4-20250514",
		Status:   "idle",
		Config:   `{"personality":{"persona":"calm; casual; pragmatic","temperament":"balanced"},"skills":["go"]}`,
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

	// Update temperament from balanced to lively
	updateBody := `{"personality":{"persona":"playful, creative; friendly; intuitive","temperament":"lively"}}`
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings", updateBody)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	body := readBody(t, resp)
	personality := body["personality"].(map[string]any)
	assert.Equal(t, "lively", personality["temperament"])
	assert.Equal(t, "playful, creative; friendly; intuitive", personality["persona"])

	// Verify persisted by re-reading
	resp2 := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/settings")
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	body2 := readBody(t, resp2)
	personality2 := body2["personality"].(map[string]any)
	assert.Equal(t, "lively", personality2["temperament"])
}

func TestUpdateAgentSettings_PartialUpdate_KeepsTemperament(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()

	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Engineering"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	ag := &repository.Agent{
		CorpID:   env.eng.CorpID(),
		DeptID:   dept.ID,
		Name:     "Partial",
		Role:     "Dev",
		Level:    "IC",
		Provider: "langchain",
		Model:    "claude-sonnet-4-20250514",
		Status:   "idle",
		Config:   `{"personality":{"persona":"steady; formal; data-driven","temperament":"steady"},"skills":["go"],"max_turns":10}`,
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

	// Only update skills, personality (including temperament) should remain unchanged
	updateBody := `{"skills":["go","rust"]}`
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings", updateBody)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	body := readBody(t, resp)
	personality := body["personality"].(map[string]any)
	assert.Equal(t, "steady", personality["temperament"])
	assert.Equal(t, "steady; formal; data-driven", personality["persona"])
}

func TestGetAISettings_Default(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/settings/ai")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	// Default should be streaming enabled
	assert.Equal(t, true, body["stream_output"])
}

// TestGetAISettings_LegacyDefaultAgents (DSN_47 T19): the GET response
// carries the computed count of agents still on the corp default engine.
func TestGetAISettings_LegacyDefaultAgents(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()

	// No agents → 0.
	resp := doGet(t, env.app, "/api/v1/settings/ai")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, float64(0), readBody(t, resp)["legacy_default_agents"])

	// One agent without an explicit provider + one with → 1.
	legacy := &repository.Agent{
		CorpID: env.eng.CorpID(), Name: "Legacy", Role: "Dev", Level: "IC",
		Provider: "", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, legacy))
	explicit := &repository.Agent{
		CorpID: env.eng.CorpID(), Name: "Explicit", Role: "Dev", Level: "IC",
		Provider: "langchain", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, explicit))

	resp = doGet(t, env.app, "/api/v1/settings/ai")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, float64(1), readBody(t, resp)["legacy_default_agents"])
}

func TestUpdateAISettings_RoundTrip(t *testing.T) {
	env := setupEnv(t)

	// Disable streaming
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/settings/ai", `{"stream_output":false}`)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, false, body["stream_output"])

	// Verify persisted
	resp2 := doGet(t, env.app, "/api/v1/settings/ai")
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	body2 := readBody(t, resp2)
	assert.Equal(t, false, body2["stream_output"])

	// Re-enable streaming
	resp3 := doPost(t, env.app, http.MethodPut, "/api/v1/settings/ai", `{"stream_output":true}`)
	assert.Equal(t, http.StatusOK, resp3.StatusCode)
	resp4 := doGet(t, env.app, "/api/v1/settings/ai")
	body4 := readBody(t, resp4)
	assert.Equal(t, true, body4["stream_output"])
}

func TestUpdateAISettings_InvalidJSON(t *testing.T) {
	env := setupEnv(t)
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/settings/ai", `{invalid`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestDeleteAgent(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Engineering"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	// Create agent
	body := `{"name":"ToDelete","role":"Developer","level":"IC","dept_id":"` + dept.ID + `","provider":"claude","model":"claude-sonnet-4-20250514"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	agentID := created["id"].(string)

	// Delete agent
	resp2 := doPost(t, env.app, http.MethodDelete, "/api/v1/agents/"+agentID, "")
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	delBody := readBody(t, resp2)
	assert.Equal(t, true, delBody["ok"])

	// Verify agent is now offline (FireAgent sets status to "offline")
	resp3 := doGet(t, env.app, "/api/v1/agents/"+agentID)
	assert.Equal(t, http.StatusOK, resp3.StatusCode)
	got := readBody(t, resp3)
	assert.Equal(t, "offline", got["status"])
}

func TestDeleteAgent_NotFound(t *testing.T) {
	env := setupEnv(t)
	resp := doPost(t, env.app, http.MethodDelete, "/api/v1/agents/nonexistent", "")
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

func TestListRoleTemplates(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/role-templates")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	templates := body["templates"].([]any)
	// Default seed creates 16 templates
	assert.Len(t, templates, 16)

	// Verify template structure includes new fields
	tmpl := templates[0].(map[string]any)
	assert.NotEmpty(t, tmpl["id"])
	assert.NotEmpty(t, tmpl["name"])
	assert.NotEmpty(t, tmpl["display_name"])
	assert.NotEmpty(t, tmpl["level"])
	assert.NotEmpty(t, tmpl["personality"])
	assert.NotEmpty(t, tmpl["category"])
	// max_count and current_count should exist (may be 0)
	assert.Contains(t, tmpl, "max_count")
	assert.Contains(t, tmpl, "current_count")

	// CEO template should have max_count=1 and current_count=1 (from seed)
	for _, raw := range templates {
		tmplMap := raw.(map[string]any)
		if tmplMap["name"] == "ceo" {
			assert.Equal(t, float64(1), tmplMap["max_count"])
			assert.Equal(t, float64(1), tmplMap["current_count"])
			assert.Equal(t, "executive", tmplMap["category"])
		}
	}
}

func TestCreateAgent_WithPersona(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Engineering"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	body := `{"name":"PersonaAgent","role":"Tester","level":"IC","dept_id":"` + dept.ID + `","provider":"claude","model":"claude-sonnet-4-20250514","persona":"I am a meticulous QA engineer."}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	agentID := created["id"].(string)

	// Verify persona is stored in agent settings
	resp2 := doGet(t, env.app, "/api/v1/agents/"+agentID+"/settings")
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	settings := readBody(t, resp2)
	personality := settings["personality"].(map[string]any)
	assert.Equal(t, "I am a meticulous QA engineer.", personality["persona"])
}

// TestCreateAgent_LangChainPartnerStored verifies that a partner supplied at
// create time is persisted into the agent's config JSON under the "partner"
// key, which is what bootAgent reads to select the matching partner config.
func TestCreateAgent_LangChainPartnerStored(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	body := `{"name":"LC","role":"Dev","level":"IC","dept_id":"` + dept.ID + `","provider":"langchain","model":"claude-sonnet-4-5","partner":"anthropic"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	agentID := created["id"].(string)

	// Settings endpoint surfaces the partner back.
	resp2 := doGet(t, env.app, "/api/v1/agents/"+agentID+"/settings")
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	settings := readBody(t, resp2)
	assert.Equal(t, "anthropic", settings["partner"])

	// And the raw agent record carries it in config JSON.
	ag, err := env.eng.OrgManager.GetAgent(ctx, agentID)
	require.NoError(t, err)
	var raw map[string]any
	require.NoError(t, json.Unmarshal([]byte(ag.Config), &raw))
	assert.Equal(t, "anthropic", raw["partner"])
}

// TestCreateAgent_InvalidPartnerRejected verifies the partner whitelist
// validation fires at create time.
func TestCreateAgent_InvalidPartnerRejected(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	body := `{"name":"Bad","role":"Dev","level":"IC","dept_id":"` + dept.ID + `","provider":"langchain","model":"x","partner":"nope"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents", body)
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

func TestCreateAgent_MaxCountEnforced(t *testing.T) {
	env := setupEnv(t)
	// The seed already created 1 CEO (Alice Chen). CEO template has max_count=1.
	// Trying to create another CEO should fail with 409 Conflict.
	body := `{"name":"Second CEO","role":"CEO","level":"CEO","provider":"claude","model":"claude-sonnet-4-20250514"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents", body)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
}

func TestUpdateAgentSettings_ExternalSkills(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	body := `{"name":"SkillAgent","role":"Dev","level":"IC","dept_id":"` + dept.ID + `","provider":"claude","model":"claude-sonnet-4-20250514"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	agentID := created["id"].(string)

	// Update external skills
	updateBody := `{"external_skills":["skill-a","skill-b"]}`
	resp2 := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+agentID+"/settings", updateBody)
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	updated := readBody(t, resp2)
	skills := updated["external_skills"].([]any)
	assert.Len(t, skills, 2)
	assert.Equal(t, "skill-a", skills[0])
	assert.Equal(t, "skill-b", skills[1])

	// Verify skills are persisted
	resp3 := doGet(t, env.app, "/api/v1/agents/"+agentID+"/settings")
	assert.Equal(t, http.StatusOK, resp3.StatusCode)
	fetched := readBody(t, resp3)
	fetchedSkills := fetched["external_skills"].([]any)
	assert.Len(t, fetchedSkills, 2)
}

// TestUpdateAgentSettings_ReauthorizesSkillsLive verifies that after PUT
// /agents/:id/settings updates external_skills, the agent's agent_skills grants
// are rebuilt IMMEDIATELY (no corp restart): newly bound external skills get a
// system grant, unbound ones lose their system grant, manual grants
// (granted_by=agentID) survive, and a second agent's grants are untouched.
func TestUpdateAgentSettings_ReauthorizesSkillsLive(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	// Seed skills in the registry (the test env has no real ~/.claude/skills
	// scanner output, so the skills table would otherwise be empty for these
	// names and grantSourceSkill would log "not found" instead of granting).
	repo := repository.NewSkillRegistryRepo(env.db)
	extA := &repository.Skill{CorpID: env.eng.CorpID(), Name: "ra-ext-a", Source: "claude", Enabled: true}
	extB := &repository.Skill{CorpID: env.eng.CorpID(), Name: "ra-ext-b", Source: "claude", Enabled: true}
	manualSkill := &repository.Skill{CorpID: env.eng.CorpID(), Name: "ra-manual", Source: "claude", Enabled: true}
	require.NoError(t, repo.UpsertSkill(ctx, extA))
	require.NoError(t, repo.UpsertSkill(ctx, extB))
	require.NoError(t, repo.UpsertSkill(ctx, manualSkill))

	createAgentBody := `{"name":"ReauthAgent","role":"Dev","level":"IC","dept_id":"` + dept.ID + `","provider":"claude","model":"claude-sonnet-4-20250514"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents", createAgentBody)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	targetID := readBody(t, resp)["id"].(string)

	// A control agent whose grants must not change when the target is updated.
	createOtherBody := `{"name":"ControlAgent","role":"Dev","level":"IC","dept_id":"` + dept.ID + `","provider":"claude","model":"claude-sonnet-4-20250514"}`
	respOther := doPost(t, env.app, http.MethodPost, "/api/v1/agents", createOtherBody)
	require.Equal(t, http.StatusCreated, respOther.StatusCode)
	controlID := readBody(t, respOther)["id"].(string)
	// Give the control agent a system grant for ext-a; the target's reauthorize
	// must NOT clear it.
	require.NoError(t, repo.GrantAgentSkill(ctx, controlID, extA.ID, "system"))

	isGranted := func(skillName string) bool {
		t.Helper()
		ok, err := env.eng.SkillRegistry.IsGranted(ctx, targetID, skillName)
		require.NoError(t, err)
		return ok
	}

	// 1. Bind ext-a. After the PUT it must be granted immediately.
	put := `{"external_skills":["ra-ext-a"]}`
	resp2 := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+targetID+"/settings", put)
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	assert.True(t, isGranted("ra-ext-a"),
		"newly bound external skill must be granted immediately after settings update")

	// 2. Seed a manual grant that must survive the next reauthorize.
	require.NoError(t, repo.GrantAgentSkill(ctx, targetID, manualSkill.ID, targetID))
	assert.True(t, isGranted("ra-manual"))

	// 3. Swap config: drop ext-a, bind ext-b. Stale system grant for ext-a must
	// be cleared; ext-b must be granted; manual grant must survive.
	put2 := `{"external_skills":["ra-ext-b"]}`
	resp3 := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+targetID+"/settings", put2)
	require.Equal(t, http.StatusOK, resp3.StatusCode)
	assert.True(t, isGranted("ra-ext-b"),
		"newly bound external skill must be granted after swap")
	assert.False(t, isGranted("ra-ext-a"),
		"unbound external skill's system grant must be cleared after swap")
	assert.True(t, isGranted("ra-manual"),
		"manual grant (granted_by=agentID) must survive reauthorize")

	// 4. Control agent's grants must be untouched by the target's update.
	controlGranted, err := env.eng.SkillRegistry.IsGranted(ctx, controlID, "ra-ext-a")
	require.NoError(t, err)
	assert.True(t, controlGranted,
		"other agent's system grant must not be cleared by per-agent reauthorize")
}

// TestUpdateAgentSettings_PermissionMode_PersistsToDB verifies the full
// handler → repo → DB chain persists the DSN_26 permission_mode tier into the
// agent's config JSON. This is the regression guard for the bug where the UI
// reported "open" but the DB stored an empty/absent permission_mode, causing
// ResolvePermissionMode("") to alias every agent to "restricted".
func TestUpdateAgentSettings_PermissionMode_PersistsToDB(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name string
		send string // raw JSON body sent to the handler
		want string // expected permission_mode value persisted in DB config JSON
	}{
		{
			name: "open tier persists",
			send: `{"permission_mode":"open"}`,
			want: "open",
		},
		{
			name: "restricted tier persists",
			send: `{"permission_mode":"restricted"}`,
			want: "restricted",
		},
		{
			name: "supervised tier persists",
			send: `{"permission_mode":"supervised"}`,
			want: "supervised",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := setupEnv(t)
			dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
			require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

			// Seed an agent whose config already carries an explicit prior tier,
			// so the "nil → keep" case below has a real value to preserve.
			ag := &repository.Agent{
				CorpID:   env.eng.CorpID(),
				DeptID:   dept.ID,
				Name:     "PermAgent-" + tc.name,
				Role:     "Dev",
				Level:    "IC",
				Provider: "langchain",
				Model:    "claude-sonnet-4-20250514",
				Status:   "idle",
				Config:   `{"permission_mode":"restricted","personality":{"persona":"x","temperament":"balanced"},"max_turns":5}`,
			}
			require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

			resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings", tc.send)
			require.Equal(t, http.StatusOK, resp.StatusCode, "body=%s", tc.send)

			// Read the raw config JSON straight from the DB to confirm the value
			// was persisted (not just echoed in the DTO).
			var cfgJSON string
			err := env.db.QueryRowContext(ctx,
				`SELECT config FROM agents WHERE id=?`, ag.ID).Scan(&cfgJSON)
			require.NoError(t, err)

			var raw map[string]any
			require.NoError(t, json.Unmarshal([]byte(cfgJSON), &raw))
			assert.Equal(t, tc.want, raw["permission_mode"],
				"DB config JSON = %s", cfgJSON)

			// Other fields must survive the rewrite.
			assert.Equal(t, "x", raw["personality"].(map[string]any)["persona"],
				"persona clobbered; config JSON = %s", cfgJSON)
		})
	}
}

// TestUpdateAgentSettings_PermissionMode_Omitted_KeepsExistingValue confirms
// that omitting permission_mode from the request body does NOT clear the
// previously persisted tier (partial-update semantics).
func TestUpdateAgentSettings_PermissionMode_Omitted_KeepsExistingValue(t *testing.T) {
	ctx := context.Background()
	env := setupEnv(t)
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	ag := &repository.Agent{
		CorpID:   env.eng.CorpID(),
		DeptID:   dept.ID,
		Name:     "PermKeep",
		Role:     "Dev",
		Level:    "IC",
		Provider: "langchain",
		Model:    "claude-sonnet-4-20250514",
		Status:   "idle",
		Config:   `{"permission_mode":"open","personality":{"persona":"y","temperament":"balanced"},"max_turns":3}`,
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

	// Update only persona; permission_mode must remain "open".
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"personality":{"persona":"z","temperament":"lively"}}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var cfgJSON string
	require.NoError(t, env.db.QueryRowContext(ctx,
		`SELECT config FROM agents WHERE id=?`, ag.ID).Scan(&cfgJSON))
	var raw map[string]any
	require.NoError(t, json.Unmarshal([]byte(cfgJSON), &raw))
	assert.Equal(t, "open", raw["permission_mode"], "permission_mode was cleared; config=%s", cfgJSON)
	assert.Equal(t, "z", raw["personality"].(map[string]any)["persona"])
}

// TestUpdateAgentSettings_RoundTrip_KeepsWorkspaceScopeAndAliases is the
// DSN_47 MAJOR-2 guard: every key persisted in agents.config must survive
// UpdateAgentSettings' unmarshal→modify→marshal round-trip. agentConfigJSON
// historically lacked workspace_scope/aliases, so saving agent settings
// silently dropped them (latent bug).
func TestUpdateAgentSettings_RoundTrip_KeepsWorkspaceScopeAndAliases(t *testing.T) {
	ctx := context.Background()
	env := setupEnv(t)
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	ag := &repository.Agent{
		CorpID:   env.eng.CorpID(),
		DeptID:   dept.ID,
		Name:     "RoundTrip",
		Role:     "Dev",
		Level:    "IC",
		Provider: "langchain",
		Model:    "claude-sonnet-4-20250514",
		Status:   "idle",
		Config:   `{"personality":{"persona":"calm","temperament":"steady"},"max_turns":5,"workspace_scope":"src","aliases":["RT","rt-agent"]}`,
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

	// Touch an unrelated field only; both keys must survive the rewrite.
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings", `{"max_turns":9}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	// Direct DB read — the authoritative round-trip check.
	var cfgJSON string
	require.NoError(t, env.db.QueryRowContext(ctx,
		`SELECT config FROM agents WHERE id=?`, ag.ID).Scan(&cfgJSON))
	var raw map[string]any
	require.NoError(t, json.Unmarshal([]byte(cfgJSON), &raw))
	assert.Equal(t, "src", raw["workspace_scope"],
		"workspace_scope dropped by UpdateAgentSettings round-trip; config=%s", cfgJSON)
	assert.Equal(t, []any{"RT", "rt-agent"}, raw["aliases"],
		"aliases dropped by UpdateAgentSettings round-trip; config=%s", cfgJSON)
	assert.EqualValues(t, 9, raw["max_turns"])

	// GET read-back stays healthy too.
	resp2 := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/settings")
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
}

// TestUpdateAgentSettings_ModelParams_TemperatureValidation (DSN_47 §3.2):
// an explicit temperature outside [0, 2] must be rejected with 400 before
// any config rewrite.
func TestUpdateAgentSettings_ModelParams_TemperatureValidation(t *testing.T) {
	ctx := context.Background()
	env := setupEnv(t)
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID:   env.eng.CorpID(),
		DeptID:   dept.ID,
		Name:     "TempRange",
		Role:     "Dev",
		Level:    "IC",
		Provider: "langchain",
		Model:    "m",
		Status:   "idle",
		Config:   `{"personality":{"persona":"x","temperament":"balanced"}}`,
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

	for _, bad := range []string{"2.5", "-0.5"} {
		resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
			`{"model_params":{"temperature":`+bad+`}}`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode,
			"temperature %s must be rejected", bad)
	}
}

// TestUpdateAgentSettings_ModelParams_EchoAndEffectiveTemperature (DSN_47
// §3.2): an explicit temperature is persisted, echoed back, and drives
// effective_temperature; without model_params the effective value falls
// back to the temperament-derived default (steady → 0.3).
func TestUpdateAgentSettings_ModelParams_EchoAndEffectiveTemperature(t *testing.T) {
	ctx := context.Background()
	env := setupEnv(t)
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))

	mk := func(name string) *repository.Agent {
		ag := &repository.Agent{
			CorpID:   env.eng.CorpID(),
			DeptID:   dept.ID,
			Name:     name,
			Role:     "Dev",
			Level:    "IC",
			Provider: "langchain",
			Model:    "m",
			Status:   "idle",
			Config:   `{"personality":{"persona":"x","temperament":"steady"},"max_turns":5}`,
		}
		require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))
		return ag
	}
	explicit := mk("TempExplicit")
	fallback := mk("TempFallback")

	resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+explicit.ID+"/settings",
		`{"model_params":{"temperature":0.7}}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got := readBody(t, resp)
	mp, ok := got["model_params"].(map[string]any)
	require.True(t, ok, "model_params missing from response: %v", got)
	temp, _ := mp["temperature"].(float64)
	assert.InDelta(t, 0.7, temp, 1e-9)
	eff, _ := got["effective_temperature"].(float64)
	assert.InDelta(t, 0.7, eff, 1e-9)

	// Persisted in the config JSON (DB-level).
	var cfgJSON string
	require.NoError(t, env.db.QueryRowContext(ctx,
		`SELECT config FROM agents WHERE id=?`, explicit.ID).Scan(&cfgJSON))
	var raw map[string]any
	require.NoError(t, json.Unmarshal([]byte(cfgJSON), &raw))
	mpRaw, ok := raw["model_params"].(map[string]any)
	require.True(t, ok, "model_params not persisted; config=%s", cfgJSON)
	tempRaw, _ := mpRaw["temperature"].(float64)
	assert.InDelta(t, 0.7, tempRaw, 1e-9)

	// GET echoes the same values.
	resp2 := doGet(t, env.app, "/api/v1/agents/"+explicit.ID+"/settings")
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	got2 := readBody(t, resp2)
	mp2, _ := got2["model_params"].(map[string]any)
	require.NotNil(t, mp2, "model_params missing from GET: %v", got2)
	temp2, _ := mp2["temperature"].(float64)
	assert.InDelta(t, 0.7, temp2, 1e-9)
	eff2, _ := got2["effective_temperature"].(float64)
	assert.InDelta(t, 0.7, eff2, 1e-9)

	// No model_params + steady → effective_temperature == 0.3.
	respF := doGet(t, env.app, "/api/v1/agents/"+fallback.ID+"/settings")
	require.Equal(t, http.StatusOK, respF.StatusCode)
	gotF := readBody(t, respF)
	assert.Nil(t, gotF["model_params"])
	effF, _ := gotF["effective_temperature"].(float64)
	assert.InDelta(t, 0.3, effF, 1e-9)
}

// TestUpdateAgentSettings_ModelParams_ClearRestoresDefault (DSN_47 §3.2
// MAJOR-3): sending a non-nil empty model_params object clears the stored
// overrides (omitempty drops the key) and effective_temperature falls back
// to the temperament-derived default.
func TestUpdateAgentSettings_ModelParams_ClearRestoresDefault(t *testing.T) {
	ctx := context.Background()
	env := setupEnv(t)
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "Eng"}
	require.NoError(t, env.eng.OrgManager.CreateDept(ctx, dept))
	ag := &repository.Agent{
		CorpID:   env.eng.CorpID(),
		DeptID:   dept.ID,
		Name:     "TempClear",
		Role:     "Dev",
		Level:    "IC",
		Provider: "langchain",
		Model:    "m",
		Status:   "idle",
		Config:   `{"personality":{"persona":"x","temperament":"steady"},"max_turns":5,"model_params":{"temperature":0.85}}`,
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

	// Baseline: seeded explicit value drives the effective temperature.
	resp := doGet(t, env.app, "/api/v1/agents/"+ag.ID+"/settings")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got := readBody(t, resp)
	eff, _ := got["effective_temperature"].(float64)
	assert.InDelta(t, 0.85, eff, 1e-9)

	// Clear: {} must remove the stored override entirely.
	resp2 := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings", `{"model_params":{}}`)
	require.Equal(t, http.StatusOK, resp2.StatusCode)

	var cfgJSON string
	require.NoError(t, env.db.QueryRowContext(ctx,
		`SELECT config FROM agents WHERE id=?`, ag.ID).Scan(&cfgJSON))
	var raw map[string]any
	require.NoError(t, json.Unmarshal([]byte(cfgJSON), &raw))
	assert.NotContains(t, raw, "model_params",
		"model_params must be dropped on clear; config=%s", cfgJSON)

	got2 := readBody(t, resp2)
	eff2, _ := got2["effective_temperature"].(float64)
	assert.InDelta(t, 0.3, eff2, 1e-9) // steady default restored
}

// --- Provider Handler Tests ---

func TestListProviders_Empty(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/providers")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	_ = body["providers"].([]any) // at least seeded providers
	types := body["available_types"].([]any)
	assert.Len(t, types, 1) // langchain only (DSN_46)
}

func TestCreateProvider_And_ListProviders(t *testing.T) {
	env := setupEnv(t)

	// Count existing (seeded) providers first
	resp0 := doGet(t, env.app, "/api/v1/providers")
	body0 := readBody(t, resp0)
	initialCount := len(body0["providers"].([]any))

	// DSN_46: only the langchain provider is registered; an ollama backend is
	// expressed as type=langchain + partner=ollama.
	body := `{"name":"my-ollama","type":"langchain","partner":"ollama","model":"llama3","base_url":"http://my-remote:11434"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	assert.Equal(t, "my-ollama", created["name"])
	assert.Equal(t, "langchain", created["type"])
	assert.Equal(t, "ollama", created["partner"])
	// DSN_47 §9.2: the model field is retired — accepted but dropped.
	assert.NotContains(t, created, "model")
	assert.Equal(t, "http://my-remote:11434", created["base_url"])

	// List should return one more than initial
	resp2 := doGet(t, env.app, "/api/v1/providers")
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	body2 := readBody(t, resp2)
	provs := body2["providers"].([]any)
	assert.Len(t, provs, initialCount+1)
}

func TestCreateProvider_MultipleSameType(t *testing.T) {
	env := setupEnv(t)

	resp0 := doGet(t, env.app, "/api/v1/providers")
	body0 := readBody(t, resp0)
	initialCount := len(body0["providers"].([]any))

	// Create two langchain+ollama configs with different names
	body1 := `{"name":"ollama-local","type":"langchain","partner":"ollama","model":"llama3"}`
	resp1 := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body1)
	assert.Equal(t, http.StatusCreated, resp1.StatusCode)

	body2 := `{"name":"ollama-remote","type":"langchain","partner":"ollama","model":"qwen2","base_url":"http://remote:11434"}`
	resp2 := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body2)
	assert.Equal(t, http.StatusCreated, resp2.StatusCode)

	// List should return both new ones plus initial
	resp3 := doGet(t, env.app, "/api/v1/providers")
	body3 := readBody(t, resp3)
	provs := body3["providers"].([]any)
	assert.Len(t, provs, initialCount+2)
}

func TestCreateProvider_DuplicateName(t *testing.T) {
	env := setupEnv(t)
	body := `{"name":"dup","type":"langchain","partner":"ollama","model":"llama3"}`
	resp1 := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	assert.Equal(t, http.StatusCreated, resp1.StatusCode)
	resp2 := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	assert.Equal(t, http.StatusConflict, resp2.StatusCode)
}

func TestCreateProvider_UnsupportedType(t *testing.T) {
	env := setupEnv(t)
	body := `{"name":"bad","type":"nonexistent"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestUpdateProvider_BaseURL(t *testing.T) {
	env := setupEnv(t)
	body := `{"name":"upd-test","type":"langchain","partner":"ollama","model":"llama3"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	id := created["id"].(string)

	updateBody := `{"base_url":"http://new-host:11434","model":"qwen2"}`
	resp2 := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, updateBody)
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	updated := readBody(t, resp2)
	assert.Equal(t, "http://new-host:11434", updated["base_url"])
	// DSN_47 §9.2: model in the update payload is a no-op.
	assert.NotContains(t, updated, "model")
}

func TestDeleteProvider(t *testing.T) {
	env := setupEnv(t)

	resp0 := doGet(t, env.app, "/api/v1/providers")
	body0 := readBody(t, resp0)
	initialCount := len(body0["providers"].([]any))

	body := `{"name":"del-test","type":"langchain","partner":"ollama","model":"llama3"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	id := created["id"].(string)

	resp2 := doPost(t, env.app, http.MethodDelete, "/api/v1/providers/"+id, "")
	assert.Equal(t, http.StatusOK, resp2.StatusCode)

	resp3 := doGet(t, env.app, "/api/v1/providers")
	body3 := readBody(t, resp3)
	provs := body3["providers"].([]any)
	assert.Len(t, provs, initialCount)
}

func TestGetProvider(t *testing.T) {
	env := setupEnv(t)
	body := `{"name":"get-test","type":"langchain","partner":"ollama","model":"llama3","base_url":"http://localhost:11434"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	id := created["id"].(string)

	resp2 := doGet(t, env.app, "/api/v1/providers/"+id)
	assert.Equal(t, http.StatusOK, resp2.StatusCode)
	got := readBody(t, resp2)
	assert.Equal(t, "get-test", got["name"])
	assert.Equal(t, "http://localhost:11434", got["base_url"])
}

func TestGetProvider_NotFound(t *testing.T) {
	env := setupEnv(t)
	resp := doGet(t, env.app, "/api/v1/providers/nonexistent")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestPingTestProvider_UnsupportedType(t *testing.T) {
	env := setupEnv(t)
	body := `{"type":"nonexistent"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers/ping-test", body)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestPingTestProvider_MissingType(t *testing.T) {
	env := setupEnv(t)
	body := `{}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers/ping-test", body)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// --- DSN_47: provider api_style (openai-partner-only advanced option) ---

func TestCreateProvider_APIStyle_NonOpenAIPartnerRejected(t *testing.T) {
	env := setupEnv(t)
	body := `{"name":"anthropic-style","type":"langchain","partner":"anthropic","api_style":"responses"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	msg := readBody(t, resp)["error"].(map[string]any)["message"].(string)
	assert.Contains(t, msg, "api_style is only valid for the openai partner")
}

func TestCreateProvider_APIStyle_InvalidEnumRejected(t *testing.T) {
	env := setupEnv(t)
	body := `{"name":"bogus-style","type":"langchain","partner":"openai","api_style":"bogus"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	msg := readBody(t, resp)["error"].(map[string]any)["message"].(string)
	assert.Contains(t, msg, `api_style must be "responses" or "chat_completions"`)
}

func TestCreateProvider_APIStyle_EchoedInListAndGet(t *testing.T) {
	env := setupEnv(t)
	body := `{"name":"styled-openai","type":"langchain","partner":"openai","api_style":"responses"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	assert.Equal(t, "responses", created["api_style"])
	id := created["id"].(string)

	resp2 := doGet(t, env.app, "/api/v1/providers/"+id)
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	assert.Equal(t, "responses", readBody(t, resp2)["api_style"])

	resp3 := doGet(t, env.app, "/api/v1/providers")
	require.Equal(t, http.StatusOK, resp3.StatusCode)
	found := false
	for _, p := range readBody(t, resp3)["providers"].([]any) {
		pm := p.(map[string]any)
		if pm["id"] == id {
			found = true
			assert.Equal(t, "responses", pm["api_style"])
		}
	}
	assert.True(t, found, "created provider must appear in list")
}

func TestUpdateProvider_APIStyle_SetAndClear(t *testing.T) {
	env := setupEnv(t)
	body := `{"name":"upd-style","type":"langchain","partner":"openai","api_style":"responses"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	id := readBody(t, resp)["id"].(string)

	// Set to the other legal value.
	resp2 := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, `{"api_style":"chat_completions"}`)
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	assert.Equal(t, "chat_completions", readBody(t, resp2)["api_style"])

	// Empty string clears the key: the DTO must omit it entirely.
	resp3 := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, `{"api_style":""}`)
	require.Equal(t, http.StatusOK, resp3.StatusCode)
	updated := readBody(t, resp3)
	_, present := updated["api_style"]
	assert.False(t, present, "empty api_style must delete the key (omitted, not echoed as \"\")")

	// Invalid enum on update is rejected too.
	resp4 := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, `{"api_style":"bogus"}`)
	require.Equal(t, http.StatusBadRequest, resp4.StatusCode)
	msg := readBody(t, resp4)["error"].(map[string]any)["message"].(string)
	assert.Contains(t, msg, `api_style must be "responses" or "chat_completions"`)
}

func TestUpdateProvider_APIStyle_NonOpenAIPartnerRejected(t *testing.T) {
	env := setupEnv(t)
	// The update request has no partner field: validation must consult the
	// stored config's partner (anthropic here).
	body := `{"name":"upd-anthropic","type":"langchain","partner":"anthropic"}`
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	id := readBody(t, resp)["id"].(string)

	resp2 := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, `{"api_style":"responses"}`)
	require.Equal(t, http.StatusBadRequest, resp2.StatusCode)
	msg := readBody(t, resp2)["error"].(map[string]any)["message"].(string)
	assert.Contains(t, msg, "api_style is only valid for the openai partner")
}

func TestPingTestProvider_APIStyle_Validation(t *testing.T) {
	env := setupEnv(t)
	// All bodies pin an unreachable local base_url so that, regardless of
	// validation outcome, no request ever leaves the machine. The generous
	// timeout mirrors TestHCPingTestProvider_DefaultModelsPerType (non-ollama
	// HTTP clients retry with backoff).
	doPingTest := func(t *testing.T, body string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, "/api/v1/providers/ping-test", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := env.app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second})
		require.NoError(t, err)
		return resp
	}
	t.Run("invalid enum 400", func(t *testing.T) {
		resp := doPingTest(t, `{"type":"langchain","partner":"openai","api_style":"bogus","base_url":"http://127.0.0.1:1"}`)
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
		msg := readBody(t, resp)["error"].(map[string]any)["message"].(string)
		assert.Contains(t, msg, `api_style must be "responses" or "chat_completions"`)
	})
	t.Run("non-openai partner 400", func(t *testing.T) {
		resp := doPingTest(t, `{"type":"langchain","partner":"anthropic","api_style":"responses","base_url":"http://127.0.0.1:1"}`)
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
		msg := readBody(t, resp)["error"].(map[string]any)["message"].(string)
		assert.Contains(t, msg, "api_style is only valid for the openai partner")
	})
	t.Run("valid value is accepted and reaches the ping", func(t *testing.T) {
		// A legal api_style must pass validation and flow into the ping
		// itself (ok:false shape against the unreachable endpoint, not a
		// 400). Passthrough semantics are backed by the provider-layer
		// resolveAPIStyle tests (DSN_47 T1).
		resp := doPingTest(t, `{"type":"langchain","partner":"openai","api_style":"chat_completions","api_key":"sk-x","model":"gpt-4o","base_url":"http://127.0.0.1:1"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, false, body["ok"])
		assert.NotEmpty(t, body["error"])
	})
}
