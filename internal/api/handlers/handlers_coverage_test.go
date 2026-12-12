package handlers_test

// handlers_coverage_test.go — closes statement-coverage gaps in handlers.go.
// It reuses the shared setupEnv harness and only registers the production
// routes that the shared helper omits. All new top-level identifiers carry
// the "hc" prefix to avoid clashing with other test files in this package.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// hcSetupEnv extends setupEnv with the routes whose handlers are not yet
// registered by the shared helper.
func hcSetupEnv(t *testing.T) *testEnv {
	t.Helper()
	env := setupEnv(t)
	h := handlers.New(env.eng)
	api := env.app.Group("/api/v1")

	api.Get("/corps", h.ListCorps)
	api.Post("/corps", h.CreateCorp)
	api.Post("/departments", h.CreateDepartment)
	api.Post("/rooms", h.CreateRoom)
	api.Post("/agents/batch-delete", h.BatchDeleteAgents)
	api.Post("/rooms/:id/members", h.AddRoomMember)
	api.Post("/rooms/:id/cancel", h.CancelRoom)
	api.Post("/rooms/:id/agents/:agent_id/cancel", h.CancelAgent)
	api.Post("/rooms/:id/context", h.ApplyRoomContext)
	api.Delete("/rooms/:id", h.ArchiveRoom)
	api.Post("/rooms/:id/read", h.MarkRoomRead)
	// NOTE: mounted off a distinct path — /rooms/:id is already registered by
	// setupEnv and Fiber v3 resolves the param route first, so /rooms/unread
	// would never reach this handler.
	api.Get("/hc/rooms-unread", h.ListRoomsWithUnread)
	api.Get("/rooms/:id/messages/search", h.SearchMessages)
	api.Get("/messages/search", h.SearchAllMessages)
	api.Post("/skills/scan", h.ScanExternalSkills)
	// Production route for the external-skills listing (DSN_39 reassigned the
	// bare /skills path to the corp-wide skill library).
	api.Get("/settings/skills", h.ListExternalSkills)
	api.Get("/events", h.EventStream)
	return env
}

// hcNewAgent creates an agent directly through the engine and returns it.
func hcNewAgent(t *testing.T, env *testEnv, name string) *repository.Agent {
	t.Helper()
	dept := &repository.Department{CorpID: env.eng.CorpID(), Name: "HCEng-" + name}
	require.NoError(t, env.eng.OrgManager.CreateDept(context.Background(), dept))
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), DeptID: dept.ID,
		Name: name, Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(context.Background(), ag))
	return ag
}

// hcNewRoom creates a chat room directly through the engine.
func hcNewRoom(t *testing.T, env *testEnv, name string) *repository.ChatRoom {
	t.Helper()
	room, err := env.eng.ChatRoomManager.CreateRoom(context.Background(), name, "hc test", "user")
	require.NoError(t, err)
	return room
}

// ---------------------------------------------------------------------------
// ListCorps / CreateCorp
// ---------------------------------------------------------------------------

func TestHCListCorps_ReturnsSeededCorp(t *testing.T) {
	env := hcSetupEnv(t)
	resp := doGet(t, env.app, "/api/v1/corps")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	corps := body["corps"].([]any)
	require.NotEmpty(t, corps)
	first := corps[0].(map[string]any)
	assert.Equal(t, "Corpit IT", first["name"])
	assert.Equal(t, "active", first["status"])
	assert.NotEmpty(t, first["id"])
}

func TestHCCreateCorp_TableDriven(t *testing.T) {
	env := hcSetupEnv(t)
	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"invalid json", `{bad json`, http.StatusBadRequest},
		{"missing name", `{"mission":"no name"}`, http.StatusBadRequest},
		{"valid", `{"name":"hc-corp","mission":"coverage"}`, http.StatusCreated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := doPost(t, env.app, http.MethodPost, "/api/v1/corps", tc.body)
			assert.Equal(t, tc.status, resp.StatusCode)
		})
	}
}

// ---------------------------------------------------------------------------
// CreateDepartment
// ---------------------------------------------------------------------------

func TestHCCreateDepartment_TableDriven(t *testing.T) {
	env := hcSetupEnv(t)

	t.Run("invalid json", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/departments", `{oops`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("missing name", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/departments", `{"description":"x"}`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("valid", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/departments", `{"name":"HC Research","description":"cov"}`)
		require.Equal(t, http.StatusCreated, resp.StatusCode)
		created := readBody(t, resp)
		assert.Equal(t, "HC Research", created["name"])
		assert.Equal(t, "cov", created["description"])
		assert.NotEmpty(t, created["id"])

		list := doGet(t, env.app, "/api/v1/departments")
		require.Equal(t, http.StatusOK, list.StatusCode)
		names := readBody(t, list)["departments"].([]any)
		found := false
		for _, d := range names {
			if d.(map[string]any)["name"] == "HC Research" {
				found = true
			}
		}
		assert.True(t, found, "created department must appear in the listing")
	})
}

// ---------------------------------------------------------------------------
// GetAgentStatus
// ---------------------------------------------------------------------------

func TestHCGetAgentStatus(t *testing.T) {
	env := hcSetupEnv(t)

	t.Run("unknown agent 404", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/agents/nonexistent/status")
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})

	t.Run("registered agent 200", func(t *testing.T) {
		runtimes := env.eng.AgentRegistry.List()
		require.NotEmpty(t, runtimes)
		id := runtimes[0].Profile.ID
		resp := doGet(t, env.app, "/api/v1/agents/"+id+"/status")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, id, body["id"])
		assert.NotEmpty(t, body["status"])
	})
}

// ---------------------------------------------------------------------------
// BatchDeleteAgents
// ---------------------------------------------------------------------------

func TestHCBatchDeleteAgents_TableDriven(t *testing.T) {
	env := hcSetupEnv(t)

	t.Run("invalid json", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents/batch-delete", `{nope`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("empty ids", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents/batch-delete", `{"ids":[]}`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("mixed success and failure", func(t *testing.T) {
		ag := hcNewAgent(t, env, "BatchMe")
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents/batch-delete",
			`{"ids":["`+ag.ID+`","nonexistent"]}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, false, body["ok"])
		assert.EqualValues(t, 1, body["deleted"])
		errs := body["errors"].([]any)
		assert.Len(t, errs, 1)
		assert.Contains(t, errs[0].(string), "nonexistent")
	})
	t.Run("all succeed", func(t *testing.T) {
		ag := hcNewAgent(t, env, "BatchOk")
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents/batch-delete",
			`{"ids":["`+ag.ID+`"]}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, true, body["ok"])
		assert.EqualValues(t, 1, body["deleted"])
		assert.Empty(t, body["errors"])
	})
}

// ---------------------------------------------------------------------------
// UpdateAgent (PATCH)
// ---------------------------------------------------------------------------

func TestHCUpdateAgent_TableDriven(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()

	t.Run("invalid json", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPatch, "/api/v1/agents/any", `{err`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("unknown agent empty patch 404", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPatch, "/api/v1/agents/nonexistent", `{}`)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
	t.Run("no-op patch echoes agent", func(t *testing.T) {
		ag := hcNewAgent(t, env, "PatchNoop")
		resp := doPost(t, env.app, http.MethodPatch, "/api/v1/agents/"+ag.ID, `{}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, ag.ID, body["id"])
		assert.Equal(t, "PatchNoop", body["name"])
	})
	t.Run("promote level and role", func(t *testing.T) {
		ag := hcNewAgent(t, env, "PromoteMe")
		resp := doPost(t, env.app, http.MethodPatch, "/api/v1/agents/"+ag.ID,
			`{"level":"Manager","role":"Tech Lead"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, "Manager", body["level"])
		assert.Equal(t, "Tech Lead", body["role"])

		got, err := env.eng.OrgManager.GetAgent(ctx, ag.ID)
		require.NoError(t, err)
		assert.Equal(t, "Manager", got.Level)
	})
	t.Run("reassign department", func(t *testing.T) {
		ag := hcNewAgent(t, env, "MoveMe")
		other := &repository.Department{CorpID: env.eng.CorpID(), Name: "HC Other Dept"}
		require.NoError(t, env.eng.OrgManager.CreateDept(ctx, other))
		resp := doPost(t, env.app, http.MethodPatch, "/api/v1/agents/"+ag.ID,
			`{"dept_id":"`+other.ID+`"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, other.ID, body["dept_id"])
	})
	t.Run("promote unknown agent 500", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPatch, "/api/v1/agents/ghost",
			`{"level":"Manager"}`)
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
}

// ---------------------------------------------------------------------------
// Rooms: GetRoom / AddRoomMember / CancelRoom / ArchiveRoom / MarkRoomRead /
// ListRoomsWithUnread
// ---------------------------------------------------------------------------

func TestHCGetRoom_FoundAndNotFound(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "hc-room")

	resp := doGet(t, env.app, "/api/v1/rooms/"+room.ID)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, room.ID, body["id"])
	assert.Equal(t, "hc-room", body["name"])
	assert.Equal(t, "group", body["room_type"])
	assert.Equal(t, "freeform", body["orchestration_mode"])

	resp2 := doGet(t, env.app, "/api/v1/rooms/nonexistent")
	assert.Equal(t, http.StatusNotFound, resp2.StatusCode)
}

func TestHCAddRoomMember_TableDriven(t *testing.T) {
	env := hcSetupEnv(t)

	t.Run("invalid json", func(t *testing.T) {
		room := hcNewRoom(t, env, "member-room")
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/members", `{x`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("missing agent_id", func(t *testing.T) {
		room := hcNewRoom(t, env, "member-room2")
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/members", `{}`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("adds member", func(t *testing.T) {
		room := hcNewRoom(t, env, "member-room3")
		ag := hcNewAgent(t, env, "Joiner")
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/members",
			`{"agent_id":"`+ag.ID+`"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, true, readBody(t, resp)["ok"])

		list := doGet(t, env.app, "/api/v1/rooms/"+room.ID+"/members")
		require.Equal(t, http.StatusOK, list.StatusCode)
		members := readBody(t, list)["members"].([]any)
		assert.Len(t, members, 1)
		assert.Equal(t, ag.ID, members[0].(map[string]any)["agent_id"])
	})
}

func TestHCCancelRoom(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "cancel-room")
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/cancel", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, true, readBody(t, resp)["ok"])
}

func TestHCArchiveRoom(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "archive-room")

	resp := doPost(t, env.app, http.MethodDelete, "/api/v1/rooms/"+room.ID, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, true, readBody(t, resp)["ok"])

	// Archived rooms disappear from the active listing.
	list := doGet(t, env.app, "/api/v1/rooms")
	require.Equal(t, http.StatusOK, list.StatusCode)
	for _, r := range readBody(t, list)["rooms"].([]any) {
		assert.NotEqual(t, room.ID, r.(map[string]any)["id"], "archived room must not be listed")
	}
}

func TestHCMarkRoomRead_AndUnreadCounts(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	room := hcNewRoom(t, env, "unread-room")
	_, err := env.eng.ChatRoomManager.SendMessage(ctx, room.ID, "user", "unread message", repository.MessageTypeText)
	require.NoError(t, err)

	// Before marking read the room reports at least one unread message.
	before := doGet(t, env.app, "/api/v1/hc/rooms-unread")
	require.Equal(t, http.StatusOK, before.StatusCode)
	var unreadBefore int
	for _, r := range readBody(t, before)["rooms"].([]any) {
		if r.(map[string]any)["id"] == room.ID {
			unreadBefore = int(r.(map[string]any)["unread_count"].(float64))
		}
	}
	assert.GreaterOrEqual(t, unreadBefore, 1, "fresh message must count as unread")

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/read", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, true, readBody(t, resp)["ok"])

	after := doGet(t, env.app, "/api/v1/hc/rooms-unread")
	require.Equal(t, http.StatusOK, after.StatusCode)
	for _, r := range readBody(t, after)["rooms"].([]any) {
		if r.(map[string]any)["id"] == room.ID {
			assert.EqualValues(t, 0, r.(map[string]any)["unread_count"],
				"room must have no unread messages after MarkRoomRead")
		}
	}
}

// TestHCListRooms_LastMessageSummary pins the anti-N+1 contract for the room
// listing endpoints: every room carries a last_message preview
// {content, sender_id, created_at} so the frontend can seed its preview map
// from ONE request instead of one listMessages call per room. Rooms without
// messages omit the field entirely.
func TestHCListRooms_LastMessageSummary(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	busy := hcNewRoom(t, env, "busy-room")
	quiet := hcNewRoom(t, env, "quiet-room")

	_, err := env.eng.ChatRoomManager.SendMessage(ctx, busy.ID, "user", "older note", repository.MessageTypeText)
	require.NoError(t, err)
	_, err = env.eng.ChatRoomManager.SendMessage(ctx, busy.ID, "agent-9", "latest note", repository.MessageTypeText)
	require.NoError(t, err)

	for _, path := range []string{"/api/v1/rooms", "/api/v1/hc/rooms-unread"} {
		t.Run(path, func(t *testing.T) {
			resp := doGet(t, env.app, path)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			var busyRoom, quietRoom map[string]any
			for _, r := range readBody(t, resp)["rooms"].([]any) {
				rm := r.(map[string]any)
				switch rm["id"] {
				case busy.ID:
					busyRoom = rm
				case quiet.ID:
					quietRoom = rm
				}
			}
			require.NotNil(t, busyRoom, "busy room must be listed")
			require.NotNil(t, quietRoom, "quiet room must be listed")

			lm, ok := busyRoom["last_message"].(map[string]any)
			require.True(t, ok, "room with messages must carry a last_message object, got %v", busyRoom["last_message"])
			assert.Equal(t, "latest note", lm["content"], "only the newest message may be returned")
			assert.Equal(t, "agent-9", lm["sender_id"])
			assert.NotEmpty(t, lm["created_at"])

			assert.Nil(t, quietRoom["last_message"], "room without messages must omit/null last_message")
		})
	}
}

// ---------------------------------------------------------------------------
// Message search
// ---------------------------------------------------------------------------

func TestHCSearchMessages_TableDriven(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	room := hcNewRoom(t, env, "search-room")
	_, err := env.eng.ChatRoomManager.SendMessage(ctx, room.ID, "user", "hello coverage world", repository.MessageTypeText)
	require.NoError(t, err)
	_, err = env.eng.ChatRoomManager.SendMessage(ctx, room.ID, "user", "unrelated note", repository.MessageTypeText)
	require.NoError(t, err)

	cases := []struct {
		name      string
		query     string
		wantCode  int
		wantCount int
	}{
		{"missing q", "", http.StatusBadRequest, 0},
		{"hit", "?q=hello", http.StatusOK, 1},
		{"no hit", "?q=zebra", http.StatusOK, 0},
		{"invalid limit ignored", "?q=hello&limit=abc", http.StatusOK, 1},
		{"oversize limit clamped", "?q=hello&limit=9999", http.StatusOK, 1},
		{"zero limit ignored", "?q=hello&limit=0", http.StatusOK, 1},
		{"valid limit", "?q=hello&limit=1", http.StatusOK, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := "/api/v1/rooms/" + room.ID + "/messages/search" + tc.query
			resp := doGet(t, env.app, path)
			require.Equal(t, tc.wantCode, resp.StatusCode)
			if tc.wantCode != http.StatusOK {
				return
			}
			msgs := readBody(t, resp)["messages"].([]any)
			assert.Len(t, msgs, tc.wantCount)
		})
	}
}

func TestHCSearchAllMessages_TableDriven(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	room := hcNewRoom(t, env, "search-all-room")
	_, err := env.eng.ChatRoomManager.SendMessage(ctx, room.ID, "user", "global needle", repository.MessageTypeText)
	require.NoError(t, err)

	t.Run("missing q", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/messages/search")
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("hit across rooms", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/messages/search?q=needle")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		msgs := readBody(t, resp)["messages"].([]any)
		require.Len(t, msgs, 1)
		assert.Equal(t, "global needle", msgs[0].(map[string]any)["content"])
	})
	t.Run("invalid limit ignored", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/messages/search?q=needle&limit=xyz")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.NotEmpty(t, readBody(t, resp)["messages"].([]any))
	})
}

// ---------------------------------------------------------------------------
// External skills
// ---------------------------------------------------------------------------

// hcWriteSkillDir creates a skills root with one valid skill subdirectory.
func hcWriteSkillDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "hc-skill")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	md := "---\nname: hc-skill\ndescription: coverage skill\n---\nBody of the skill.\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(md), 0o644))
	return root
}

func TestHCScanExternalSkills(t *testing.T) {
	env := hcSetupEnv(t)
	skillRoot := hcWriteSkillDir(t)

	t.Run("scan custom path", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/skills/scan",
			`{"path":"`+skillRoot+`"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		skills := readBody(t, resp)["skills"].([]any)
		require.Len(t, skills, 1)
		sk := skills[0].(map[string]any)
		assert.Equal(t, "hc-skill", sk["name"])
		assert.Equal(t, "coverage skill", sk["description"])
		assert.Equal(t, "claude", sk["source"])
	})
	t.Run("scan path that is a file fails", func(t *testing.T) {
		filePath := filepath.Join(t.TempDir(), "notadir")
		require.NoError(t, os.WriteFile(filePath, []byte("x"), 0o644))
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/skills/scan",
			`{"path":"`+filePath+`"}`)
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("nil scanner returns 500", func(t *testing.T) {
		orig := env.eng.ExternalSkillScanner
		env.eng.ExternalSkillScanner = nil
		defer func() { env.eng.ExternalSkillScanner = orig }()
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/skills/scan", `{}`)
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
}

// TestHCScanExternalSkills_PersistsSource (DSN_47 T32, §9.4): a scan request
// with a custom path persists it as the corp's skill_scan_source (corpID from
// the engine, not the request) so the path survives restarts.
func TestHCScanExternalSkills_PersistsSource(t *testing.T) {
	env := hcSetupEnv(t)
	skillRoot := hcWriteSkillDir(t)

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/skills/scan",
		`{"path":"`+skillRoot+`"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	scRepo := repository.NewSchedulerConfigRepo(env.db)
	path, err := scRepo.GetSkillScanSource(context.Background(), env.eng.CorpID())
	require.NoError(t, err)
	assert.Equal(t, skillRoot, path)
}

func TestHCListExternalSkills(t *testing.T) {
	env := hcSetupEnv(t)

	t.Run("nil scanner yields empty list", func(t *testing.T) {
		orig := env.eng.ExternalSkillScanner
		env.eng.ExternalSkillScanner = nil
		defer func() { env.eng.ExternalSkillScanner = orig }()
		resp := doGet(t, env.app, "/api/v1/settings/skills")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Empty(t, readBody(t, resp)["skills"].([]any))
	})
	t.Run("lists scanned skills", func(t *testing.T) {
		orig := env.eng.ExternalSkillScanner
		env.eng.ExternalSkillScanner.SetSource("claude", hcWriteSkillDir(t))
		defer func() { env.eng.ExternalSkillScanner = orig }()

		resp := doGet(t, env.app, "/api/v1/settings/skills")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		skills := readBody(t, resp)["skills"].([]any)
		assert.Len(t, skills, 1)
	})
}

// ---------------------------------------------------------------------------
// AI settings validation branches
// ---------------------------------------------------------------------------

func TestHCUpdateAISettings_Validation(t *testing.T) {
	env := hcSetupEnv(t)
	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"invalid agent_backend", `{"agent_backend":"bogus"}`, http.StatusBadRequest},
		{"invalid langchain_partner", `{"langchain_partner":"bogus"}`, http.StatusBadRequest},
		{"valid backends", `{"agent_backend":"langchain","langchain_partner":"anthropic"}`, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := doPost(t, env.app, http.MethodPut, "/api/v1/settings/ai", tc.body)
			assert.Equal(t, tc.status, resp.StatusCode)
		})
	}
}

// ---------------------------------------------------------------------------
// Agent settings validation branches
// ---------------------------------------------------------------------------

func TestHCUpdateAgentSettings_Validation(t *testing.T) {
	env := hcSetupEnv(t)
	ag := hcNewAgent(t, env, "SettingsValidation")

	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"invalid json", `{oops`, http.StatusBadRequest},
		{"unknown agent", `{"max_turns":3}`, http.StatusNotFound},
		{"bad tool_mode", `{"tool_mode":"wild"}`, http.StatusBadRequest},
		{"bad permission_mode", `{"permission_mode":"loose"}`, http.StatusBadRequest},
		{"bad partner", `{"partner":"nope"}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := "/api/v1/agents/" + ag.ID + "/settings"
			if tc.name == "unknown agent" {
				path = "/api/v1/agents/nonexistent/settings"
			}
			resp := doPost(t, env.app, http.MethodPut, path, tc.body)
			assert.Equal(t, tc.status, resp.StatusCode)
		})
	}
}

func TestHCUpdateAgentSettings_AllFields(t *testing.T) {
	env := hcSetupEnv(t)
	ag := hcNewAgent(t, env, "SettingsAllFields")

	body := `{
		"personality": {"persona":"precise; terse", "temperament":"steady"},
		"allowed_tools": ["fs_read","fs_write"],
		"max_turns": 7,
		"provider": "openai",
		"model": "gpt-4o-mini",
		"partner": "",
		"tool_mode": "open",
		"permission_mode": "default"
	}`
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings", body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	got := readBody(t, resp)

	personality := got["personality"].(map[string]any)
	assert.Equal(t, "precise; terse", personality["persona"])
	assert.Equal(t, "steady", personality["temperament"])
	assert.Equal(t, []any{"fs_read", "fs_write"}, got["allowed_tools"])
	assert.EqualValues(t, 7, got["max_turns"])
	assert.Equal(t, "openai", got["provider"])
	assert.Equal(t, "gpt-4o-mini", got["model"])
	assert.Equal(t, "open", got["tool_mode"])
	assert.Equal(t, "default", got["permission_mode"])

	// Model/provider must be persisted on the agent row itself.
	ctx := context.Background()
	stored, err := env.eng.OrgManager.GetAgent(ctx, ag.ID)
	require.NoError(t, err)
	assert.Equal(t, "openai", stored.Provider)
	assert.Equal(t, "gpt-4o-mini", stored.Model)
}

func TestHCUpdateAgentSettings_PartnerSetAndClear(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	ag := &repository.Agent{
		CorpID: env.eng.CorpID(), Name: "PartnerSwitch", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "m", Status: "idle",
	}
	require.NoError(t, env.eng.OrgManager.CreateAgent(ctx, ag))

	// Set a valid partner.
	resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings", `{"partner":"ollama"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "ollama", readBody(t, resp)["partner"])

	// Empty partner clears it (omitempty drops the field from JSON entirely).
	resp2 := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings", `{"partner":""}`)
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	assert.NotContains(t, readBody(t, resp2), "partner")
}

// TestHCUpdateAgentSettings_DisabledBuiltinToolsRoundTrip guards the field
// the agent settings form submits on every save. The handler previously did
// not model it, so the stored denylist was erased on each PUT.
func TestHCUpdateAgentSettings_DisabledBuiltinToolsRoundTrip(t *testing.T) {
	env := hcSetupEnv(t)
	ag := hcNewAgent(t, env, "DenylistRoundTrip")

	resp := doPost(t, env.app, http.MethodPut, "/api/v1/agents/"+ag.ID+"/settings",
		`{"disabled_builtin_tools":["bash","python"]}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []any{"bash", "python"}, readBody(t, resp)["disabled_builtin_tools"])

	stored, err := env.eng.OrgManager.GetAgent(context.Background(), ag.ID)
	require.NoError(t, err)
	var cfg map[string]any
	require.NoError(t, json.Unmarshal([]byte(stored.Config), &cfg))
	assert.Equal(t, []any{"bash", "python"}, cfg["disabled_builtin_tools"],
		"the denylist must persist in agents.config")
}

// ---------------------------------------------------------------------------
// CreateAgent / SendMessage error branches
// ---------------------------------------------------------------------------

func TestHCCreateAgent_InvalidJSON(t *testing.T) {
	env := hcSetupEnv(t)
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/agents", `{not json`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestHCSendMessage_PASSRejected(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "pass-room")
	// "[PASS]" content must be rejected by the chatroom manager → 500.
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/"+room.ID+"/messages",
		`{"sender_id":"user","content":"[PASS]","type":"text"}`)
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

// ---------------------------------------------------------------------------
// Task / message listing branches
// ---------------------------------------------------------------------------

func TestHCListTasks_StatusFilter(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	ag := hcNewAgent(t, env, "TaskWorker")
	room := hcNewRoom(t, env, "task-room")
	task, err := env.eng.TaskManager.CreateTask(ctx, "HC Task", "d", ag.ID, 1, room.ID)
	require.NoError(t, err)

	resp := doGet(t, env.app, "/api/v1/tasks?status=created")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	items := readBody(t, resp)["items"].([]any)
	found := false
	for _, it := range items {
		if it.(map[string]any)["id"] == task.ID {
			found = true
			assert.Equal(t, "task-room", it.(map[string]any)["room_name"])
		}
	}
	assert.True(t, found, "task with status=created must be listed")

	resp2 := doGet(t, env.app, "/api/v1/tasks?status=blocked")
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	items2 := readBody(t, resp2)["items"].([]any)
	for _, it := range items2 {
		assert.NotEqual(t, task.ID, it.(map[string]any)["id"], "mismatched status must be filtered out")
	}
}

func TestHCTaskDTO_CompletedAt(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	ag := hcNewAgent(t, env, "Finisher")
	room := hcNewRoom(t, env, "finish-room")
	task, err := env.eng.TaskManager.CreateTask(ctx, "Finish me", "", ag.ID, 1, room.ID)
	require.NoError(t, err)
	// Walk the valid transition chain: created → assigned → in_progress → completed.
	require.NoError(t, env.eng.TaskManager.AssignTask(ctx, task.ID, ag.ID))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))
	require.NoError(t, env.eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusCompleted))

	resp := doGet(t, env.app, "/api/v1/tasks/"+task.ID)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, "completed", body["status"])
	assert.NotNil(t, body["completed_at"], "completed_at must be set for finished tasks")
}

func TestHCTaskRoomName_EdgeCases(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	ag := hcNewAgent(t, env, "Roomless")

	// Task with no room: roomName("") short-circuits.
	task, err := env.eng.TaskManager.CreateTask(ctx, "No room", "", ag.ID, 1, "")
	require.NoError(t, err)
	resp := doGet(t, env.app, "/api/v1/tasks/"+task.ID)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Empty(t, body["room_name"])
	assert.Empty(t, body["room_id"])

	// Task pointing at a nonexistent room: roomName() swallows the lookup error.
	task2, err := env.eng.TaskManager.CreateTask(ctx, "Ghost room", "", ag.ID, 1, "room-does-not-exist")
	require.NoError(t, err)
	resp2 := doGet(t, env.app, "/api/v1/tasks/"+task2.ID)
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	assert.Empty(t, readBody(t, resp2)["room_name"])
}

func TestHCListMessages_CursorPagination(t *testing.T) {
	env := hcSetupEnv(t)
	ctx := context.Background()
	room := hcNewRoom(t, env, "pager-room")
	for _, text := range []string{"one", "two", "three"} {
		_, err := env.eng.ChatRoomManager.SendMessage(ctx, room.ID, "user", text, repository.MessageTypeText)
		require.NoError(t, err)
	}

	resp := doGet(t, env.app, "/api/v1/rooms/"+room.ID+"/messages?limit=2")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	page1 := readBody(t, resp)
	assert.Len(t, page1["items"].([]any), 2)
	assert.Equal(t, true, page1["has_more"])
	cursor := page1["next_cursor"].(string)
	assert.NotEmpty(t, cursor)

	resp2 := doGet(t, env.app, "/api/v1/rooms/"+room.ID+"/messages?limit=2&cursor="+cursor)
	require.Equal(t, http.StatusOK, resp2.StatusCode)
	page2 := readBody(t, resp2)
	assert.Len(t, page2["items"].([]any), 1)
	assert.Equal(t, false, page2["has_more"])
}

// ---------------------------------------------------------------------------
// Log / memory listing query branches
// ---------------------------------------------------------------------------

func TestHCListLogs_QueryVariants(t *testing.T) {
	env := hcSetupEnv(t)

	for _, q := range []string{
		"?limit=2",
		"?limit=abc",
		"?limit=-1",
		"?limit=0",
		"?agent_id=someone",
		"?action=agent.hired",
		"?since=2020-01-01T00:00:00Z",
		"?since=not-a-date",
	} {
		resp := doGet(t, env.app, "/api/v1/logs"+q)
		require.Equal(t, http.StatusOK, resp.StatusCode, "query %s", q)
		assert.Contains(t, readBody(t, resp), "logs")
	}
}

func TestHCListMemories_LimitVariants(t *testing.T) {
	env := hcSetupEnv(t)

	for _, q := range []string{"", "?limit=2", "?limit=abc", "?limit=-3", "?limit=0"} {
		resp := doGet(t, env.app, "/api/v1/agents/anyone/memories"+q)
		require.Equal(t, http.StatusOK, resp.StatusCode, "agent memories query %s", q)
		assert.Contains(t, readBody(t, resp), "memories")

		resp2 := doGet(t, env.app, "/api/v1/corp/memories"+q)
		require.Equal(t, http.StatusOK, resp2.StatusCode, "corp memories query %s", q)
		assert.Contains(t, readBody(t, resp2), "memories")
	}
}

// ---------------------------------------------------------------------------
// Nil-manager degradation branches
// ---------------------------------------------------------------------------

func TestHCNilChatRoomManager_Branches(t *testing.T) {
	env := hcSetupEnv(t)
	orig := env.eng.ChatRoomManager
	env.eng.ChatRoomManager = nil
	defer func() { env.eng.ChatRoomManager = orig }()

	t.Run("list rooms empty", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/rooms")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Empty(t, readBody(t, resp)["rooms"].([]any))
	})
	t.Run("archive room 503", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodDelete, "/api/v1/rooms/r1", "")
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})
	t.Run("mark read 503", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/r1/read", "")
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})
	t.Run("unread list empty", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/hc/rooms-unread")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Empty(t, readBody(t, resp)["rooms"].([]any))
	})
	t.Run("search messages 503", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/rooms/r1/messages/search?q=x")
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})
	t.Run("search all messages 503", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/messages/search?q=x")
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})
	t.Run("add member 503", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/rooms/r1/members", `{"agent_id":"a"}`)
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	})
}

// ---------------------------------------------------------------------------
// toRoomDTO orchestration_config fallback (invalid JSON persisted in DB)
// ---------------------------------------------------------------------------

func TestHCGetRoom_InvalidOrchestrationConfigFallsBackToRawString(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "badcfg-room")
	_, err := env.db.Exec(`UPDATE chatrooms SET orchestration_config = ? WHERE id = ?`,
		"{not valid json", room.ID)
	require.NoError(t, err)

	resp := doGet(t, env.app, "/api/v1/rooms/"+room.ID)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	cfg, ok := body["orchestration_config"].(string)
	require.True(t, ok, "unparseable config must fall back to the raw string, got %T", body["orchestration_config"])
	assert.Equal(t, "{not valid json", cfg)
}

// ---------------------------------------------------------------------------
// SSE EventStream
// ---------------------------------------------------------------------------

func TestHCEventStream_ForwardsEvents(t *testing.T) {
	env := hcSetupEnv(t)
	room := hcNewRoom(t, env, "sse-room")
	msg := &repository.Message{ID: "m1", RoomID: room.ID, SenderID: "user", Type: repository.MessageTypeText, Content: "sse payload"}

	// Publish whitelisted events with recognizable payloads while the SSE
	// request is being served. normalizeEventData converts the repo structs.
	go func() {
		task := &repository.Task{ID: "hc-sse-task", Title: "sse task title"}
		for range 30 {
			env.eng.EventBus.Publish(hcMessageEvent(msg))
			env.eng.EventBus.Publish(hcEngineEvent(engine.EventRoomArchived, room))
			env.eng.EventBus.Publish(hcEngineEvent(engine.EventTaskCreated, task))
			time.Sleep(10 * time.Millisecond)
		}
	}()

	req, _ := http.NewRequest(http.MethodGet, "/api/v1/events", nil)
	resp, err := env.app.Test(req, fiber.TestConfig{Timeout: 350 * time.Millisecond, FailOnTimeout: false})
	if err != nil {
		t.Skipf("SSE streaming not supported by test server: %v", err)
		return
	}
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))

	buf := new(strings.Builder)
	raw := make([]byte, 4096)
	total := 0
	for total < 64*1024 {
		n, readErr := resp.Body.Read(raw)
		if n > 0 {
			buf.Write(raw[:n])
			total += n
		}
		if readErr != nil {
			break
		}
	}
	body := buf.String()
	assert.Contains(t, body, ": connected")
	assert.Contains(t, body, `"type":"room.message"`, "room.message events must be forwarded")
	assert.Contains(t, body, `"type":"room.archived"`, "room events must be forwarded")
	assert.Contains(t, body, `"type":"task.created"`, "task events must be forwarded")
	assert.Contains(t, body, "sse task title", "task payload must be normalized into the DTO")
	assert.Contains(t, body, "sse payload", "message payload must be normalized into the DTO")
	resp.Body.Close()
}

func TestHCEventStream_TypeFilter(t *testing.T) {
	env := hcSetupEnv(t)
	go func() {
		for range 30 {
			env.eng.EventBus.Publish(hcMessageEvent(&repository.Message{
				ID: "f1", SenderID: "user", Type: repository.MessageTypeText, Content: "filtered-out",
			}))
			env.eng.EventBus.Publish(hcEngineEvent(engine.EventAgentStatusChange, nil))
			time.Sleep(10 * time.Millisecond)
		}
	}()

	req, _ := http.NewRequest(http.MethodGet, "/api/v1/events?types=agent.status_change", nil)
	resp, err := env.app.Test(req, fiber.TestConfig{Timeout: 350 * time.Millisecond, FailOnTimeout: false})
	if err != nil {
		t.Skipf("SSE streaming not supported by test server: %v", err)
		return
	}
	require.Equal(t, http.StatusOK, resp.StatusCode)

	buf := new(strings.Builder)
	tmp := make([]byte, 4096)
	for {
		n, readErr := resp.Body.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
		}
		if readErr != nil {
			break
		}
	}
	body := buf.String()
	assert.Contains(t, body, `"type":"agent.status_change"`, "subscribed type must be forwarded")
	assert.NotContains(t, body, `"type":"room.message"`, "filtered-out type must not be forwarded")
	resp.Body.Close()
}

// hcEngineEvent builds an engine event with the given type and payload.
func hcEngineEvent(t engine.EventType, data any) engine.Event {
	return engine.Event{Type: t, Data: data}
}

// hcMessageEvent wraps a repository message into a room.message event.
func hcMessageEvent(m *repository.Message) engine.Event {
	return engine.Event{Type: engine.EventRoomMessage, RoomID: m.RoomID, Data: m}
}
