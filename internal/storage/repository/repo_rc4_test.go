package repository_test

// Batch 4 of coverage tests (rc prefix): the defensive scan-error branches.
// modernc.org/sqlite reports "unsupported Scan" when a TEXT value like
// 'not-a-timestamp' is scanned into a time.Time/int/float destination, which
// is the only way to make the row-scan error paths of each repo execute
// against a real database. Each test seeds valid rows, corrupts one column in
// place, and asserts the repo propagates the scan failure.

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rcCorrupt rewrites every row of table so that column holds a TEXT that
// cannot be scanned into the Go type the repo expects.
func rcCorrupt(t *testing.T, db *storage.DB, table, column string) {
	t.Helper()
	_, err := db.Exec(`UPDATE ` + table + ` SET ` + column + ` = 'not-a-valid-value'`)
	require.NoError(t, err)
}

func TestRCScanErrors_Agents(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewAgentRepo(db.DB)
	ctx := context.Background()
	corpID := rcCreateCorp(t, db)

	// Seed a boss, a department, and an agent reporting to the boss so every
	// filtered query below matches at least one row.
	boss := &repository.Agent{CorpID: corpID, Name: "Boss", Role: "CEO", Level: "CEO"}
	require.NoError(t, repo.Create(ctx, boss))
	dept := &repository.Department{CorpID: corpID, Name: "D"}
	require.NoError(t, repository.NewDeptRepo(db.DB).Create(ctx, dept))
	agent := &repository.Agent{CorpID: corpID, DeptID: dept.ID, Name: "A", Role: "ENG", Level: "IC", ReportsTo: boss.ID}
	require.NoError(t, repo.Create(ctx, agent))

	rcCorrupt(t, db, "agents", "created_at")

	_, err := repo.ListByCorpID(ctx, corpID)
	require.Error(t, err)
	_, err = repo.FindByRole(ctx, corpID, "ENG")
	require.Error(t, err)
	_, err = repo.FindByDepartment(ctx, dept.ID)
	require.Error(t, err)
	_, err = repo.FindByName(ctx, corpID, "A")
	require.Error(t, err)
	_, err = repo.SearchByName(ctx, corpID, "A")
	require.Error(t, err)
	_, err = repo.ListSubordinates(ctx, boss.ID)
	require.Error(t, err)
	var id string
	require.NoError(t, db.QueryRow(`SELECT id FROM agents LIMIT 1`).Scan(&id))
	_, err = repo.GetByID(ctx, id)
	require.Error(t, err)
}

func TestRCScanErrors_CorpDept(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	ctx := context.Background()

	corpID := rcCreateCorp(t, db)
	require.NoError(t, deptRepo.Create(ctx, &repository.Department{CorpID: corpID, Name: "D"}))

	rcCorrupt(t, db, "corps", "created_at")
	_, err := corpRepo.List(ctx)
	require.Error(t, err)
	_, err = corpRepo.GetByID(ctx, corpID)
	require.Error(t, err)

	rcCorrupt(t, db, "departments", "created_at")
	_, err = deptRepo.ListByCorpID(ctx, corpID)
	require.Error(t, err)
	_, err = deptRepo.GetByID(ctx, "d")
	require.Error(t, err)
	_, err = deptRepo.FindByName(ctx, corpID, "D")
	require.Error(t, err)
}

func TestRCScanErrors_Memories(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewMemoryRepo(db.DB)
	ctx := context.Background()

	mem := &repository.Memory{OwnerID: "o1", Scope: "agent", Category: "fact", Content: "hello world", Importance: 0.5}
	require.NoError(t, repo.Create(ctx, mem))
	rcCorrupt(t, db, "memories", "created_at")

	_, err := repo.ListByOwner(ctx, "o1", "agent", 5)
	require.Error(t, err)
	_, err = repo.ListByCategory(ctx, "o1", "agent", "fact", 5)
	require.Error(t, err)
	_, err = repo.ListAllPaged(ctx, 0, 5)
	require.Error(t, err)
	_, err = repo.ListByOwnerPaged(ctx, "o1", "agent", 0, 5)
	require.Error(t, err)
	_, err = repo.Search(ctx, "hello", "o1", "agent", 5)
	require.Error(t, err)
	_, err = repo.Search(ctx, "he", "o1", "agent", 5) // LIKE fallback path
	require.Error(t, err)
	_, err = repo.GetByID(ctx, mem.ID)
	require.Error(t, err)
}

func TestRCScanErrors_Messages(t *testing.T) {
	db := setupTestDB(t)
	msgRepo := repository.NewMessageRepo(db.DB)
	roomRepo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corpID := rcCreateCorp(t, db)
	room := &repository.ChatRoom{CorpID: corpID, Name: "R"}
	require.NoError(t, roomRepo.CreateRoom(ctx, room))
	msg := &repository.Message{RoomID: room.ID, SenderID: "s", Content: "hello world"}
	require.NoError(t, msgRepo.Create(ctx, msg))
	rcCorrupt(t, db, "messages", "created_at")

	_, err := msgRepo.ListByRoom(ctx, room.ID, 5)
	require.Error(t, err)
	_, err = msgRepo.ListBySender(ctx, room.ID, "s", 5)
	require.Error(t, err)
	_, err = msgRepo.GetByID(ctx, msg.ID)
	require.Error(t, err)
	_, err = msgRepo.SearchByKeyword(ctx, room.ID, "hello", 5)
	require.Error(t, err)
	_, err = msgRepo.SearchAllByKeyword(ctx, "hello", 5)
	require.Error(t, err)
}

func TestRCScanErrors_Rooms(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewRoomRepo(db.DB)
	ctx := context.Background()

	corpID := rcCreateCorp(t, db)
	member := &repository.Agent{CorpID: corpID, Name: "M", Level: "IC"}
	require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, member))
	room := &repository.ChatRoom{CorpID: corpID, Name: "R"}
	require.NoError(t, repo.CreateRoom(ctx, room))
	require.NoError(t, repo.AddMember(ctx, room.ID, member.ID))

	rcCorrupt(t, db, "chatrooms", "created_at")
	_, err := repo.GetRoom(ctx, room.ID)
	require.Error(t, err)
	_, err = repo.ListActiveRooms(ctx, corpID)
	require.Error(t, err)
	_, err = repo.ListAllRooms(ctx, corpID)
	require.Error(t, err)
	_, err = repo.FindByName(ctx, corpID, "R")
	require.Error(t, err)
	_, err = repo.ListRoomsByAgent(ctx, member.ID)
	require.Error(t, err)
	_, err = repo.GetPhaseEnteredAt(ctx, room.ID)
	require.Error(t, err)

	rcCorrupt(t, db, "room_members", "joined_at")
	_, err = repo.ListMembers(ctx, room.ID)
	require.Error(t, err)
}

func TestRCScanErrors_Tasks(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewTaskRepo(db.DB)
	ctx := context.Background()

	corpID := rcCreateCorp(t, db)
	assignee := &repository.Agent{CorpID: corpID, Name: "W", Level: "IC"}
	require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, assignee))
	task := &repository.Task{CorpID: corpID, Title: "T", AssignedTo: assignee.ID}
	require.NoError(t, repo.Create(ctx, task))
	// priority has a CHECK(1..5) constraint, so corrupt a timestamp column
	// instead — scanTasks reads it into time.Time.
	rcCorrupt(t, db, "tasks", "created_at")

	_, err := repo.GetByID(ctx, task.ID)
	require.Error(t, err)
	st := repository.TaskStatusCreated
	_, err = repo.ListByCorpID(ctx, corpID, &st)
	require.Error(t, err)
	_, err = repo.ListByCorpID(ctx, corpID, nil)
	require.Error(t, err)
	_, err = repo.ListByAssignee(ctx, assignee.ID)
	require.Error(t, err)
	_, err = repo.ListSubtasks(ctx, "no-such-parent") // scan path is already covered; empty result is fine
	require.NoError(t, err)
}

func TestRCScanErrors_SocialEdges(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSocialEdgeRepo(db.DB)
	ctx := context.Background()

	require.NoError(t, repo.Upsert(ctx, &repository.SocialEdge{FromID: "a", ToID: "b", EdgeType: "T", Weight: 1}))
	rcCorrupt(t, db, "social_edges", "weight")

	_, err := repo.ListAll(ctx)
	require.Error(t, err)
	_, err = repo.ListAllWithFilter(ctx, nil, 0, nil)
	require.Error(t, err)
	_, err = repo.ListByAgent(ctx, "a")
	require.Error(t, err)
	_, err = repo.ListEdgesToAgent(ctx, "b")
	require.Error(t, err)
	_, err = repo.GetEdge(ctx, "a", "b", "T")
	require.Error(t, err)
}

func TestRCScanErrors_Misc(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	corpID := rcCreateCorp(t, db)

	// artifacts
	taskRepo := repository.NewTaskRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	artRepo := repository.NewArtifactRepo(db.DB)
	task := &repository.Task{CorpID: corpID, Title: "T"}
	require.NoError(t, taskRepo.Create(ctx, task))
	agent := &repository.Agent{CorpID: corpID, Name: "A", Level: "IC"}
	require.NoError(t, agentRepo.Create(ctx, agent))
	art := &repository.Artifact{TaskID: task.ID, AgentID: agent.ID, Type: "code", Name: "n"}
	require.NoError(t, artRepo.Create(ctx, art))
	rcCorrupt(t, db, "artifacts", "created_at")
	_, err := artRepo.GetByID(ctx, art.ID)
	require.Error(t, err)
	_, err = artRepo.ListByTask(ctx, task.ID)
	require.Error(t, err)
	_, err = artRepo.ListByAgent(ctx, agent.ID)
	require.Error(t, err)

	// audit logs
	audRepo := repository.NewAuditLogRepo(db.DB)
	require.NoError(t, audRepo.Create(ctx, &repository.AuditLog{CorpID: corpID, AgentID: agent.ID, Action: "act"}))
	rcCorrupt(t, db, "audit_logs", "created_at")
	_, err = audRepo.ListByCorpID(ctx, corpID, nil, nil, nil, 5)
	require.Error(t, err)
	_, err = audRepo.ListByAgentID(ctx, agent.ID, 5)
	require.Error(t, err)

	// permission policies
	permRepo := repository.NewPermissionPolicyRepo(db.DB)
	require.NoError(t, permRepo.Create(ctx, &repository.PermissionPolicy{
		AgentID: agent.ID, Resource: "res", Action: "read", Effect: repository.PermEffectAllow,
	}))
	rcCorrupt(t, db, "permission_policies", "created_at")
	_, err = permRepo.ListByAgentID(ctx, agent.ID)
	require.Error(t, err)

	// provider configs
	provRepo := repository.NewProviderConfigRepo(db.DB)
	pc := &repository.ProviderConfig{Name: "claude", Type: "claude", Config: "{}"}
	require.NoError(t, provRepo.Create(ctx, pc))
	rcCorrupt(t, db, "provider_configs", "created_at")
	_, err = provRepo.GetByName(ctx, "claude")
	require.Error(t, err)
	_, err = provRepo.GetByID(ctx, pc.ID)
	require.Error(t, err)
	_, err = provRepo.List(ctx)
	require.Error(t, err)

	// role templates
	roleRepo := repository.NewRoleTemplateRepo(db.DB)
	tmpl := &repository.RoleTemplate{CorpID: corpID, Name: "eng", DisplayName: "Eng"}
	require.NoError(t, roleRepo.Create(ctx, tmpl))
	rcCorrupt(t, db, "role_templates", "created_at")
	_, err = roleRepo.GetByID(ctx, tmpl.ID)
	require.Error(t, err)
	_, err = roleRepo.ListByCorpID(ctx, corpID)
	require.Error(t, err)
	_, err = roleRepo.FindByName(ctx, corpID, "eng")
	require.Error(t, err)

	// decision records: graph_score REAL cannot hold TEXT for a float64 scan
	decRepo := repository.NewDecisionRecordRepo(db.DB)
	rec := &repository.DecisionRecord{EventID: "e", AgentID: agent.ID, RoomID: "r", Decision: "SILENCE"}
	require.NoError(t, decRepo.Create(ctx, rec))
	rcCorrupt(t, db, "decision_records", "graph_score")
	_, err = decRepo.GetByID(ctx, rec.ID)
	require.Error(t, err)
	_, err = decRepo.List(ctx, repository.DecisionRecordFilters{}, 5, "")
	require.Error(t, err)
	_, err = decRepo.ListByAgent(ctx, agent.ID, 5)
	require.Error(t, err)
	_, err = decRepo.ListByRoom(ctx, "r", 5)
	require.Error(t, err)
	_, err = decRepo.ListByRoom(ctx, "r", 0) // default-limit branch with scan error
	require.Error(t, err)
	_, err = decRepo.ListByEvent(ctx, "e")
	require.Error(t, err)

	// scheduler configs
	scRepo := repository.NewSchedulerConfigRepo(db.DB)
	sc := &repository.SchedulerConfig{CorpID: corpID}
	require.NoError(t, scRepo.Create(ctx, sc))
	rcCorrupt(t, db, "scheduler_configs", "created_at")
	_, err = scRepo.GetByCorpID(ctx, corpID)
	require.Error(t, err)

	// sandbox zones: permissions INTEGER cannot hold TEXT for an int scan
	sbRepo := repository.NewSandboxPolicyRepo(db.DB)
	require.NoError(t, sbRepo.CreateZone(ctx, &repository.SandboxZone{AgentID: agent.ID, ZonePath: "/p"}))
	rcCorrupt(t, db, "sandbox_zones", "permissions")
	_, err = sbRepo.ListZonesByAgentID(ctx, agent.ID)
	require.Error(t, err)
}

func TestRCSkillRegistry_ScanErrorsAndNullHash(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewSkillRegistryRepo(db.DB)
	ctx := context.Background()
	corpID := rcCreateCorp(t, db)

	agentRepo := repository.NewAgentRepo(db.DB)
	agent := &repository.Agent{CorpID: corpID, Name: "A", Level: "IC"}
	require.NoError(t, agentRepo.Create(ctx, agent))

	skill := &repository.Skill{CorpID: corpID, Name: "deploy", Source: "workspace", Description: "d", Enabled: true, ContentHash: "abc123"}
	require.NoError(t, repo.UpsertSkill(ctx, skill))
	require.NoError(t, repo.GrantAgentSkill(ctx, agent.ID, skill.ID, "system"))

	// NULL content_hash: GetContentHash returns "" (NullString invalid branch).
	_, err := db.Exec(`UPDATE skills SET content_hash = NULL`)
	require.NoError(t, err)
	hash, err := repo.GetContentHash(ctx, "deploy")
	require.NoError(t, err)
	assert.Empty(t, hash, "a NULL content_hash must resolve to the empty string")

	// Corrupted timestamps make every scan path fail.
	rcCorrupt(t, db, "skills", "created_at")
	_, err = repo.GetSkillByName(ctx, "deploy")
	require.Error(t, err)
	var id string
	require.NoError(t, db.QueryRow(`SELECT id FROM skills LIMIT 1`).Scan(&id))
	_, err = repo.GetSkillByID(ctx, id)
	require.Error(t, err)
	_, err = repo.ListGranted(ctx, agent.ID)
	require.Error(t, err)
	_, err = repo.ListAll(ctx)
	require.Error(t, err)
}
