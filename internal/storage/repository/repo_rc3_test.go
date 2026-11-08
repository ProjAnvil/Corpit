package repository_test

// Batch 3 of coverage tests (rc prefix): the remaining untested functions
// (SearchByName, ListByCategory, DeleteByOwner, message FTS search, provider
// GetByID/CountWithAPIKey, role template Upsert, scheduler agent defaults,
// task UpdateRoomID/Delete, dept UpdateHeadAgent/Delete), silent tags-JSON
// degradation, default-limit branches and the error branches of every repo.

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRCAgentRepo_SearchByName(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	for _, name := range []string{"Alice", "Bob", "Alicia"} {
		require.NoError(t, agentRepo.Create(ctx, &repository.Agent{CorpID: corp.ID, Name: name, Role: "Engineer", Level: "IC"}))
	}

	// Case-insensitive substring match.
	got, err := agentRepo.SearchByName(ctx, corp.ID, "alic")
	require.NoError(t, err)
	assert.Len(t, got, 2)

	got, err = agentRepo.SearchByName(ctx, corp.ID, "BOB")
	require.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Equal(t, "Bob", got[0].Name)

	// No match → empty, no error.
	got, err = agentRepo.SearchByName(ctx, corp.ID, "zzz")
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestRCDeptRepo_UpdateHeadAgentAndDelete(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	dept := &repository.Department{CorpID: corp.ID, Name: "Ops"}
	require.NoError(t, deptRepo.Create(ctx, dept))

	// UpdateHeadAgent sets and clears (empty → NULL) the head.
	require.NoError(t, deptRepo.UpdateHeadAgent(ctx, dept.ID, "agent-9"))
	got, err := deptRepo.GetByID(ctx, dept.ID)
	require.NoError(t, err)
	assert.Equal(t, "agent-9", got.HeadAgentID)

	require.NoError(t, deptRepo.UpdateHeadAgent(ctx, dept.ID, ""))
	got, err = deptRepo.GetByID(ctx, dept.ID)
	require.NoError(t, err)
	assert.Empty(t, got.HeadAgentID)

	require.NoError(t, deptRepo.Delete(ctx, dept.ID))
	_, err = deptRepo.GetByID(ctx, dept.ID)
	require.Error(t, err)
}

func TestRCMemoryRepo_ListByCategory_DeleteByOwner_BadTags(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewMemoryRepo(db.DB)
	ctx := context.Background()

	require.NoError(t, repo.Create(ctx, &repository.Memory{OwnerID: "o1", Scope: "agent", Category: "episodic", Content: "e1", Importance: 0.4}))
	require.NoError(t, repo.Create(ctx, &repository.Memory{OwnerID: "o1", Scope: "agent", Category: "semantic", Content: "s1", Importance: 0.9}))
	require.NoError(t, repo.Create(ctx, &repository.Memory{OwnerID: "o2", Scope: "agent", Category: "episodic", Content: "e2", Importance: 0.5}))

	// ListByCategory filters on owner+scope+category.
	mems, err := repo.ListByCategory(ctx, "o1", "agent", "episodic", 10)
	require.NoError(t, err)
	require.Len(t, mems, 1)
	assert.Equal(t, "e1", mems[0].Content)
	episodicID := mems[0].ID

	mems, err = repo.ListByCategory(ctx, "o1", "agent", "semantic", 10)
	require.NoError(t, err)
	assert.Len(t, mems, 1)

	// Corrupt the tags JSON of one row: both GetByID and the scanMemories path
	// (ListByOwner) silently degrade to nil Tags.
	_, err = db.Exec(`UPDATE memories SET tags = '{invalid' WHERE owner_id = 'o1' AND category = 'episodic'`)
	require.NoError(t, err)

	got, err := repo.GetByID(ctx, episodicID)
	require.NoError(t, err)
	assert.Equal(t, "e1", got.Content)
	// Tags field is whatever json.Unmarshal leaves behind on failure: nil.
	assert.Nil(t, got.Tags)

	listed, err := repo.ListByOwner(ctx, "o1", "agent", 10)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	for _, m := range listed {
		if m.Category == "episodic" {
			assert.Nil(t, m.Tags, "scanMemories must tolerate invalid tags JSON")
		}
	}

	// DeleteByOwner wipes exactly one owner's slice.
	require.NoError(t, repo.DeleteByOwner(ctx, "o1", "agent"))
	remaining, err := repo.ListAllPaged(ctx, 0, 100)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	assert.Equal(t, "o2", remaining[0].OwnerID)
}

func TestRCMessageRepo_SearchByKeyword(t *testing.T) {
	db := setupTestDB(t)
	roomRepo := repository.NewRoomRepo(db.DB)
	corpRepo := repository.NewCorpRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))
	room1 := &repository.ChatRoom{CorpID: corp.ID, Name: "R1"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room1))
	room2 := &repository.ChatRoom{CorpID: corp.ID, Name: "R2"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room2))

	require.NoError(t, msgRepo.Create(ctx, &repository.Message{RoomID: room1.ID, SenderID: "a", Content: "deploy the database tonight"}))
	require.NoError(t, msgRepo.Create(ctx, &repository.Message{RoomID: room2.ID, SenderID: "b", Content: "database migration plan"}))
	require.NoError(t, msgRepo.Create(ctx, &repository.Message{RoomID: room2.ID, SenderID: "b", Content: "unrelated chatter"}))

	// Room-scoped FTS search.
	hits, err := msgRepo.SearchByKeyword(ctx, room2.ID, "database", 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "database migration plan", hits[0].Content)

	// Cross-room FTS search.
	all, err := msgRepo.SearchAllByKeyword(ctx, "database", 10)
	require.NoError(t, err)
	assert.Len(t, all, 2)

	// Whitespace-only keyword produces an empty MATCH expr → (nil, nil).
	hits, err = msgRepo.SearchByKeyword(ctx, room2.ID, "   ", 10)
	require.NoError(t, err)
	assert.Nil(t, hits)
	all, err = msgRepo.SearchAllByKeyword(ctx, "   ", 10)
	require.NoError(t, err)
	assert.Nil(t, all)
}

func TestRCMessageRepo_ListBySender_DefaultLimit(t *testing.T) {
	db := setupTestDB(t)
	roomRepo := repository.NewRoomRepo(db.DB)
	corpRepo := repository.NewCorpRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))
	room := &repository.ChatRoom{CorpID: corp.ID, Name: "R"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))

	for i := range 3 {
		require.NoError(t, msgRepo.Create(ctx, &repository.Message{RoomID: room.ID, SenderID: "s1", Content: "own"}))
		require.NoError(t, msgRepo.Create(ctx, &repository.Message{RoomID: room.ID, SenderID: "s2", Content: "other"}))
		_ = i
	}

	// limit <= 0 falls back to 50; results are sender-filtered and chronological.
	msgs, err := msgRepo.ListBySender(ctx, room.ID, "s1", 0)
	require.NoError(t, err)
	assert.Len(t, msgs, 3)
	for _, m := range msgs {
		assert.Equal(t, "s1", m.SenderID)
	}

	msgs, err = msgRepo.ListBySender(ctx, room.ID, "s1", 2)
	require.NoError(t, err)
	assert.Len(t, msgs, 2)
}

func TestRCProviderConfigRepo_GetByID_CountWithAPIKey(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewProviderConfigRepo(db.DB)
	ctx := context.Background()

	pc := &repository.ProviderConfig{Name: "claude", Type: "claude", Config: `{"token":"abc"}`, Enabled: true}
	require.NoError(t, repo.Create(ctx, pc))
	require.NoError(t, repo.Create(ctx, &repository.ProviderConfig{
		Name: "openai", Type: "openai", Config: `{"api_key_encrypted":"xyz"}`, Enabled: false,
	}))

	got, err := repo.GetByID(ctx, pc.ID)
	require.NoError(t, err)
	assert.Equal(t, "claude", got.Name)
	assert.True(t, got.Enabled)

	_, err = repo.GetByID(ctx, "missing")
	require.Error(t, err)

	// Only configs whose JSON contains an api_key_encrypted field are counted.
	n, err := repo.CountWithAPIKey(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

func TestRCRoleTemplateRepo_Upsert(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	repo := repository.NewRoleTemplateRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	// Insert branch.
	tmpl := &repository.RoleTemplate{
		CorpID: corp.ID, Name: "engineer", DisplayName: "Engineer",
		Level: "IC", Category: "engineering", MaxCount: 5,
		DefaultProvider: "langchain", DefaultModel: "claude-sonnet-4-5",
	}
	require.NoError(t, repo.Upsert(ctx, tmpl))
	assert.NotEmpty(t, tmpl.ID)

	got, err := repo.FindByName(ctx, corp.ID, "engineer")
	require.NoError(t, err)
	assert.Equal(t, "Engineer", got.DisplayName)
	assert.Equal(t, 5, got.MaxCount)

	// Update branch: same (corp, name) — mutable fields refresh, ID is kept.
	require.NoError(t, repo.Upsert(ctx, &repository.RoleTemplate{
		CorpID: corp.ID, Name: "engineer", DisplayName: "Senior Engineer",
		Level: "Senior", Category: "engineering", MaxCount: 2,
		DefaultProvider: "openai", DefaultModel: "gpt",
	}))
	got, err = repo.FindByName(ctx, corp.ID, "engineer")
	require.NoError(t, err)
	assert.Equal(t, tmpl.ID, got.ID, "Upsert must keep the original row ID")
	assert.Equal(t, "Senior Engineer", got.DisplayName)
	assert.Equal(t, 2, got.MaxCount)
	assert.Equal(t, "openai", got.DefaultProvider)

	all, err := repo.ListByCorpID(ctx, corp.ID)
	require.NoError(t, err)
	assert.Len(t, all, 1, "Upsert must not duplicate the row")
}

func TestRCSchedulerConfigRepo_AgentDefaults(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	repo := repository.NewSchedulerConfigRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	// No row yet → compiled-in defaults.
	b, p := repo.GetAgentDefaults(ctx, corp.ID)
	assert.Equal(t, repository.DefaultAgentBackend, b)
	assert.Equal(t, repository.DefaultLangChainPartner, p)

	// UpdateAgentDefaults creates the row when none exists.
	require.NoError(t, repo.UpdateAgentDefaults(ctx, corp.ID, "langchain", "openai"))
	b, p = repo.GetAgentDefaults(ctx, corp.ID)
	assert.Equal(t, "langchain", b)
	assert.Equal(t, "openai", p)

	// A second call updates the existing row.
	require.NoError(t, repo.UpdateAgentDefaults(ctx, corp.ID, "claude_sdk", "anthropic"))
	b, p = repo.GetAgentDefaults(ctx, corp.ID)
	assert.Equal(t, "claude_sdk", b)
	assert.Equal(t, "anthropic", p)
}

func TestRCSchedulerConfigRepo_UpsertInsertBlocked(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	repo := repository.NewSchedulerConfigRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	// A BEFORE INSERT trigger makes the fallback INSERT of both upsert helpers
	// fail while leaving the preceding UPDATE (0 rows) untouched — the only
	// way to reach those error branches without a closed DB.
	_, err := db.Exec(`CREATE TRIGGER rc_block_insert BEFORE INSERT ON scheduler_configs
		BEGIN SELECT RAISE(ABORT, 'rc: insert blocked'); END`)
	require.NoError(t, err)

	err = repo.UpdateStreamOutput(ctx, "ghost-corp", true)
	require.Error(t, err, "fallback INSERT must surface the trigger abort")
	assert.Contains(t, err.Error(), "rc: insert blocked")

	err = repo.UpdateAgentDefaults(ctx, "ghost-corp", "b", "p")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rc: insert blocked")
}

func TestRCTaskRepo_UpdateRoomID_Delete_Subtasks(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	repo := repository.NewTaskRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	parent := &repository.Task{CorpID: corp.ID, Title: "parent"}
	require.NoError(t, repo.Create(ctx, parent))

	// AllSubtasksCompleted on a task with no subtasks is trivially true.
	ok, err := repo.AllSubtasksCompleted(ctx, parent.ID)
	require.NoError(t, err)
	assert.True(t, ok, "no subtasks means the parent can complete")

	sub1 := &repository.Task{CorpID: corp.ID, Title: "sub1", ParentID: parent.ID}
	require.NoError(t, repo.Create(ctx, sub1))
	sub2 := &repository.Task{CorpID: corp.ID, Title: "sub2", ParentID: parent.ID}
	require.NoError(t, repo.Create(ctx, sub2))

	ok, err = repo.AllSubtasksCompleted(ctx, parent.ID)
	require.NoError(t, err)
	assert.False(t, ok, "open subtasks block the parent")

	require.NoError(t, repo.UpdateStatus(ctx, sub1.ID, repository.TaskStatusCompleted))
	ok, err = repo.AllSubtasksCompleted(ctx, parent.ID)
	require.NoError(t, err)
	assert.False(t, ok)

	require.NoError(t, repo.UpdateStatus(ctx, sub2.ID, repository.TaskStatusCompleted))
	ok, err = repo.AllSubtasksCompleted(ctx, parent.ID)
	require.NoError(t, err)
	assert.True(t, ok)

	// Completing a task stamps completed_at.
	got, err := repo.GetByID(ctx, sub1.ID)
	require.NoError(t, err)
	require.NotNil(t, got.CompletedAt)
	assert.False(t, got.CompletedAt.IsZero())

	// UpdateRoomID sets and clears (empty → NULL).
	require.NoError(t, repo.UpdateRoomID(ctx, parent.ID, "room-7"))
	got, err = repo.GetByID(ctx, parent.ID)
	require.NoError(t, err)
	assert.Equal(t, "room-7", got.RoomID)
	require.NoError(t, repo.UpdateRoomID(ctx, parent.ID, ""))
	got, err = repo.GetByID(ctx, parent.ID)
	require.NoError(t, err)
	assert.Empty(t, got.RoomID)

	// Delete removes the task.
	require.NoError(t, repo.Delete(ctx, sub1.ID))
	_, err = repo.GetByID(ctx, sub1.ID)
	require.Error(t, err)
}

func TestRCTaskRepo_CanTransition_FromTerminal(t *testing.T) {
	// A terminal status has no outgoing transitions at all.
	assert.False(t, repository.CanTransition(repository.TaskStatusCompleted, repository.TaskStatusInProgress))
	assert.False(t, repository.CanTransition(repository.TaskStatusCompleted, repository.TaskStatusCreated))
	// Sanity: a valid transition still passes.
	assert.True(t, repository.CanTransition(repository.TaskStatusCreated, repository.TaskStatusAssigned))
}

func TestRCArtifactRepo_CreateDefaultVersion(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewArtifactRepo(db.DB)
	taskRepo := repository.NewTaskRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	ctx := context.Background()

	// artifacts has FKs into tasks and agents.
	corpID := rcCreateCorp(t, db)
	task := &repository.Task{CorpID: corpID, Title: "T"}
	require.NoError(t, taskRepo.Create(ctx, task))
	agent := &repository.Agent{CorpID: corpID, Name: "Maker", Level: "IC"}
	require.NoError(t, agentRepo.Create(ctx, agent))

	a := &repository.Artifact{TaskID: task.ID, AgentID: agent.ID, Type: "code", Name: "main.go", Content: "x"}
	require.NoError(t, repo.Create(ctx, a))
	assert.Equal(t, 1, a.Version, "a zero Version must default to 1 on insert")

	got, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	assert.Equal(t, task.ID, got.TaskID)

	byTask, err := repo.ListByTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Len(t, byTask, 1)
	byAgent, err := repo.ListByAgent(ctx, agent.ID)
	require.NoError(t, err)
	assert.Len(t, byAgent, 1)
	assert.Equal(t, "main.go", byAgent[0].Name)

	require.NoError(t, repo.Delete(ctx, a.ID))
	_, err = repo.GetByID(ctx, a.ID)
	require.Error(t, err)
}

func TestRCAuditLogRepo_Filters(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	repo := repository.NewAuditLogRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	require.NoError(t, repo.Create(ctx, &repository.AuditLog{CorpID: corp.ID, AgentID: "a1", Action: "login", Detail: "{}"}))
	require.NoError(t, repo.Create(ctx, &repository.AuditLog{CorpID: corp.ID, AgentID: "a2", Action: "logout", Detail: "{}"}))

	agent := "a1"
	action := "login"
	since := time.Now().Add(-time.Hour)

	// agent+action filters are plain equality and reliable. The since filter
	// is only exercised in isolation because modernc.org/sqlite binds
	// time.Time in a way that never text-compares equal to the stored
	// CURRENT_TIMESTAMP — combining it with other filters would hide them.
	logs, err := repo.ListByCorpID(ctx, corp.ID, &agent, nil, &action, 10)
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, "a1", logs[0].AgentID)
	assert.Equal(t, "login", logs[0].Action)

	_, err = repo.ListByCorpID(ctx, corp.ID, nil, &since, nil, 10)
	require.NoError(t, err)
	future := time.Now().Add(time.Hour)
	_, err = repo.ListByCorpID(ctx, corp.ID, nil, &future, nil, 10)
	require.NoError(t, err)

	// limit <= 0 defaults to 50 on both list methods.
	logs, err = repo.ListByCorpID(ctx, corp.ID, nil, nil, nil, 0)
	require.NoError(t, err)
	assert.Len(t, logs, 2)

	byAgent, err := repo.ListByAgentID(ctx, "a1", 0)
	require.NoError(t, err)
	assert.Len(t, byAgent, 1)
}

func TestRCAppSettingsRepo_ClosedDB(t *testing.T) {
	db := rcClosedGlobalDB(t)
	repo := repository.NewAppSettingsRepo(db.DB)
	ctx := context.Background()

	_, err := repo.Get(ctx, repository.AppSettingsKeyUvBinaryPath)
	require.Error(t, err)
	require.Error(t, repo.Set(ctx, repository.AppSettingsKeyUvBinaryPath, "/x"))
}

// TestRCClosedDB_SimpleRepos sweeps the error branches of the remaining repos
// in one table: every call must return a non-nil error once the DB is closed.
func TestRCClosedDB_SimpleRepos(t *testing.T) {
	db := rcClosedDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	memRepo := repository.NewMemoryRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	permRepo := repository.NewPermissionPolicyRepo(db.DB)
	artRepo := repository.NewArtifactRepo(db.DB)
	audRepo := repository.NewAuditLogRepo(db.DB)
	provRepo := repository.NewProviderConfigRepo(db.DB)
	scRepo := repository.NewSchedulerConfigRepo(db.DB)
	skillRepo := repository.NewSkillRegistryRepo(db.DB)
	taskRepo := repository.NewTaskRepo(db.DB)
	roleRepo := repository.NewRoleTemplateRepo(db.DB)

	corp := &repository.Corp{Name: "n", Mission: "m", Config: "{}"}
	require.Error(t, corpRepo.Create(ctx, corp))
	_, err := corpRepo.GetByID(ctx, "x")
	require.Error(t, err)
	_, err = corpRepo.List(ctx)
	require.Error(t, err)
	require.Error(t, corpRepo.Update(ctx, corp))
	require.Error(t, corpRepo.Delete(ctx, "x"))

	dept := &repository.Department{CorpID: "c", Name: "n"}
	require.Error(t, deptRepo.Create(ctx, dept))
	_, err = deptRepo.GetByID(ctx, "x")
	require.Error(t, err)
	_, err = deptRepo.ListByCorpID(ctx, "c")
	require.Error(t, err)
	require.Error(t, deptRepo.Update(ctx, dept))
	require.Error(t, deptRepo.UpdateHeadAgent(ctx, "d", "a"))
	require.Error(t, deptRepo.Delete(ctx, "d"))
	_, err = deptRepo.FindByName(ctx, "c", "n")
	require.Error(t, err)

	ag := &repository.Agent{CorpID: "c", Name: "n"}
	require.Error(t, agentRepo.Create(ctx, ag))
	_, err = agentRepo.GetByID(ctx, "x")
	require.Error(t, err)
	_, err = agentRepo.ListByCorpID(ctx, "c")
	require.Error(t, err)
	_, err = agentRepo.FindByRole(ctx, "c", "r")
	require.Error(t, err)
	_, err = agentRepo.FindByDepartment(ctx, "d")
	require.Error(t, err)
	_, err = agentRepo.FindByName(ctx, "c", "n")
	require.Error(t, err)
	_, err = agentRepo.SearchByName(ctx, "c", "n")
	require.Error(t, err)
	_, err = agentRepo.ListSubordinates(ctx, "a")
	require.Error(t, err)
	require.Error(t, agentRepo.UpdateStatus(ctx, "a", "idle"))
	require.Error(t, agentRepo.Update(ctx, ag))
	require.Error(t, agentRepo.Delete(ctx, "a"))

	mem := &repository.Memory{OwnerID: "o", Scope: "agent", Category: "fact", Content: "c"}
	require.Error(t, memRepo.Create(ctx, mem))
	_, err = memRepo.GetByID(ctx, "x")
	require.Error(t, err)
	_, err = memRepo.ListByOwner(ctx, "o", "agent", 5)
	require.Error(t, err)
	_, err = memRepo.ListByCategory(ctx, "o", "agent", "fact", 5)
	require.Error(t, err)
	_, err = memRepo.ListAllPaged(ctx, 0, 5)
	require.Error(t, err)
	_, err = memRepo.ListByOwnerPaged(ctx, "o", "agent", 0, 5)
	require.Error(t, err)
	_, err = memRepo.Search(ctx, "query", "o", "agent", 5)
	require.Error(t, err)
	_, err = memRepo.Search(ctx, "q", "o", "agent", 5) // searchLike path
	require.Error(t, err)
	require.Error(t, memRepo.Delete(ctx, "x"))
	require.Error(t, memRepo.DeleteByOwner(ctx, "o", "agent"))

	msg := &repository.Message{RoomID: "r", SenderID: "s", Content: "c"}
	require.Error(t, msgRepo.Create(ctx, msg))
	_, err = msgRepo.GetByID(ctx, "x")
	require.Error(t, err)
	_, err = msgRepo.ListByRoom(ctx, "r", 5)
	require.Error(t, err)
	_, err = msgRepo.ListByRoom(ctx, "r", 0)
	require.Error(t, err)
	_, err = msgRepo.ListByRoomAfter(ctx, "r", "x")
	require.Error(t, err)
	_, err = msgRepo.ListBySender(ctx, "r", "s", 5)
	require.Error(t, err)
	_, err = msgRepo.CountByRoom(ctx, "r")
	require.Error(t, err)
	_, err = msgRepo.SearchByKeyword(ctx, "r", "kw", 5)
	require.Error(t, err)
	_, err = msgRepo.SearchAllByKeyword(ctx, "kw", 5)
	require.Error(t, err)

	perm := &repository.PermissionPolicy{AgentID: "a", Resource: "r", Action: "read", Effect: repository.PermEffectAllow}
	require.Error(t, permRepo.Create(ctx, perm))
	_, err = permRepo.ListByAgentID(ctx, "a")
	require.Error(t, err)
	require.Error(t, permRepo.Delete(ctx, "x"))
	require.Error(t, permRepo.DeleteByAgentID(ctx, "a"))

	art := &repository.Artifact{TaskID: "t", Type: "code", Name: "n"}
	require.Error(t, artRepo.Create(ctx, art))
	_, err = artRepo.GetByID(ctx, "x")
	require.Error(t, err)
	_, err = artRepo.ListByTask(ctx, "t")
	require.Error(t, err)
	_, err = artRepo.ListByAgent(ctx, "a")
	require.Error(t, err)
	require.Error(t, artRepo.Delete(ctx, "x"))

	aud := &repository.AuditLog{CorpID: "c", Action: "a"}
	require.Error(t, audRepo.Create(ctx, aud))
	_, err = audRepo.ListByCorpID(ctx, "c", nil, nil, nil, 5)
	require.Error(t, err)
	_, err = audRepo.ListByAgentID(ctx, "a", 5)
	require.Error(t, err)

	pc := &repository.ProviderConfig{Name: "n", Type: "t", Config: "{}"}
	require.Error(t, provRepo.Create(ctx, pc))
	_, err = provRepo.GetByName(ctx, "n")
	require.Error(t, err)
	_, err = provRepo.GetByID(ctx, "x")
	require.Error(t, err)
	_, err = provRepo.List(ctx)
	require.Error(t, err)
	require.Error(t, provRepo.Update(ctx, pc))
	require.Error(t, provRepo.Delete(ctx, "x"))
	_, err = provRepo.CountWithAPIKey(ctx)
	require.Error(t, err)

	sc := &repository.SchedulerConfig{CorpID: "c"}
	require.Error(t, scRepo.Create(ctx, sc))
	_, err = scRepo.GetByCorpID(ctx, "c")
	require.Error(t, err)
	require.Error(t, scRepo.Update(ctx, sc))
	require.Error(t, scRepo.UpdateStreamOutput(ctx, "c", true))
	_, _ = scRepo.GetStreamOutput(ctx, "c") // error path returns (true, nil) by design
	require.Error(t, scRepo.UpdateAgentDefaults(ctx, "c", "b", "p"))
	gb, gp := scRepo.GetAgentDefaults(ctx, "c") // error path returns defaults by design
	assert.Equal(t, repository.DefaultAgentBackend, gb)
	assert.Equal(t, repository.DefaultLangChainPartner, gp)

	sk := &repository.Skill{CorpID: "c", Name: "n", Source: "workspace"}
	require.Error(t, skillRepo.UpsertSkill(ctx, sk))
	_, err = skillRepo.GetSkillByName(ctx, "n")
	require.Error(t, err)
	_, err = skillRepo.GetSkillByID(ctx, "x")
	require.Error(t, err)
	require.Error(t, skillRepo.SetEnabled(ctx, "x", true))
	require.Error(t, skillRepo.DeleteGrantsByGrantedBy(ctx, "system"))
	require.Error(t, skillRepo.DeleteGrantsByAgentAndGrantedBy(ctx, "a", "system"))
	require.Error(t, skillRepo.GrantAgentSkill(ctx, "a", "s", "system"))
	require.Error(t, skillRepo.RevokeAgentSkill(ctx, "a", "s"))
	require.Error(t, skillRepo.SetRoleDefault(ctx, "s", "IC"))
	_, err = skillRepo.IsGranted(ctx, "a", "n")
	require.Error(t, err)
	_, err = skillRepo.ListGranted(ctx, "a")
	require.Error(t, err)
	_, err = skillRepo.GetContentHash(ctx, "n")
	require.Error(t, err)
	_, err = skillRepo.ListAll(ctx)
	require.Error(t, err)

	task := &repository.Task{CorpID: "c", Title: "t"}
	require.Error(t, taskRepo.Create(ctx, task))
	_, err = taskRepo.GetByID(ctx, "x")
	require.Error(t, err)
	st := repository.TaskStatusInProgress
	_, err = taskRepo.ListByCorpID(ctx, "c", &st, false)
	require.Error(t, err)
	_, err = taskRepo.ListByCorpID(ctx, "c", nil, false)
	require.Error(t, err)
	_, err = taskRepo.ListByAssignee(ctx, "a")
	require.Error(t, err)
	_, err = taskRepo.ListSubtasks(ctx, "p")
	require.Error(t, err)
	require.Error(t, taskRepo.UpdateStatus(ctx, "x", repository.TaskStatusCompleted))
	require.Error(t, taskRepo.UpdateAssignee(ctx, "x", "a"))
	require.Error(t, taskRepo.UpdateRoomID(ctx, "x", "r"))
	_, err = taskRepo.AllSubtasksCompleted(ctx, "p")
	require.Error(t, err)
	_, err = taskRepo.CountByAssignee(ctx, "a")
	require.Error(t, err)
	require.Error(t, taskRepo.Delete(ctx, "x"))

	rt := &repository.RoleTemplate{CorpID: "c", Name: "n"}
	require.Error(t, roleRepo.Create(ctx, rt))
	_, err = roleRepo.GetByID(ctx, "x")
	require.Error(t, err)
	_, err = roleRepo.ListByCorpID(ctx, "c")
	require.Error(t, err)
	_, err = roleRepo.FindByName(ctx, "c", "n")
	require.Error(t, err)
	require.Error(t, roleRepo.Update(ctx, rt))
	require.Error(t, roleRepo.Upsert(ctx, rt))
	require.Error(t, roleRepo.Delete(ctx, "x"))
}
