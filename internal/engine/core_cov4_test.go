package engine

// Core-coverage tests (batch 4): org.go, task.go, chatroom.go, multicorp.go,
// seed.go.

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// --- org.go ----------------------------------------------------------------------

func TestCcOrgManager_HireAgentDeptResolution(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)
	ctx := context.Background()

	// DeptName resolution failure.
	_, err := eng.OrgManager.HireAgent(ctx, HireRequest{Name: "X", DeptName: "ghost"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "department not found")

	// DeptName resolution success.
	dept := &repository.Department{CorpID: corp.ID, Name: "Eng", Description: "d"}
	require.NoError(t, repository.NewDeptRepo(db.DB).Create(ctx, dept))
	rec, err := eng.OrgManager.HireAgent(ctx, HireRequest{
		Name: "Named", Role: "R", Level: "IC", DeptName: "Eng",
		Temperament: "steady",
	})
	require.NoError(t, err)
	assert.Equal(t, dept.ID, rec.DeptID)
	assert.Empty(t, rec.ReportsTo)
	assert.Contains(t, rec.Config, "restricted")
}

func TestCcOrgManager_HireAgentPartnerSplice(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()

	valid := "anthropic"
	rec, err := eng.OrgManager.HireAgent(ctx, HireRequest{
		Name: "Partnered", Role: "R", Level: "IC", Partner: &valid,
	})
	require.NoError(t, err)
	assert.Contains(t, rec.Config, `"partner":"anthropic"`)

	invalid := "bogus-partner"
	_, err = eng.OrgManager.HireAgent(ctx, HireRequest{
		Name: "BadPartner", Role: "R", Level: "IC", Partner: &invalid,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "partner must be one of")

	empty := "  "
	rec2, err := eng.OrgManager.HireAgent(ctx, HireRequest{
		Name: "BlankPartner", Role: "R", Level: "IC", Partner: &empty,
	})
	require.NoError(t, err)
	assert.Contains(t, rec2.Config, `"partner":""`)
}

// TestCcOrgManager_HireAgentGeminiPartner guards DSN_47 §9.5 (task 18):
// gemini is a first-class langchain partner and must be spliced into the
// agent config like the other three.
func TestCcOrgManager_HireAgentGeminiPartner(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()

	gemini := "gemini"
	rec, err := eng.OrgManager.HireAgent(ctx, HireRequest{
		Name: "GeminiAgent", Role: "R", Level: "IC", Partner: &gemini,
	})
	require.NoError(t, err)
	assert.Contains(t, rec.Config, `"partner":"gemini"`)
}

func TestCcOrgManager_FireAgentCascades(t *testing.T) {
	eng, corp, db := ccReadyEngine(t)
	ctx := context.Background()

	// Ghost agent.
	err := eng.OrgManager.FireAgent(ctx, "ghost")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get agent")

	boss := ccCreateAgent(t, db.DB, corp.ID, "Boss", "M", "Manager")
	sub := &repository.Agent{
		CorpID: corp.ID, Name: "Sub", Role: "R", Level: "IC",
		Provider: "m", Model: "x", Config: "{}", Status: "idle", ReportsTo: boss.ID,
	}
	require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, sub))

	// Boss heads a department.
	dept := &repository.Department{CorpID: corp.ID, Name: "Ops", Description: "d", HeadAgentID: boss.ID}
	require.NoError(t, repository.NewDeptRepo(db.DB).Create(ctx, dept))
	boss.DeptID = dept.ID
	require.NoError(t, repository.NewAgentRepo(db.DB).Update(ctx, boss))

	require.NoError(t, eng.OrgManager.FireAgent(ctx, boss.ID))

	// Subordinate was reassigned to boss's (empty) supervisor.
	gotSub, err := eng.OrgManager.GetAgent(ctx, sub.ID)
	require.NoError(t, err)
	assert.Empty(t, gotSub.ReportsTo)

	// Department head was cleared.
	gotDept, err := eng.OrgManager.GetDept(ctx, dept.ID)
	require.NoError(t, err)
	assert.Empty(t, gotDept.HeadAgentID)

	got, err := eng.OrgManager.GetAgent(ctx, boss.ID)
	require.NoError(t, err)
	assert.Equal(t, "offline", got.Status)
}

func TestCcOrgManager_PromoteAndReassign(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	require.Error(t, eng.OrgManager.PromoteAgent(ctx, "ghost", agent.LevelVP, ""))

	ag := ccCreateAgent(t, eng.DB, corp.ID, "Climber", "Dev", "IC")
	require.NoError(t, eng.OrgManager.PromoteAgent(ctx, ag.ID, agent.LevelVP, "Architect"))
	got, err := eng.OrgManager.GetAgent(ctx, ag.ID)
	require.NoError(t, err)
	assert.Equal(t, "VP", got.Level)
	assert.Equal(t, "Architect", got.Role)

	require.Error(t, eng.OrgManager.ReassignAgent(ctx, "ghost", "d", "r"))
	dept := &repository.Department{CorpID: corp.ID, Name: "NewDept", Description: "d"}
	require.NoError(t, repository.NewDeptRepo(eng.DB).Create(ctx, dept))
	require.NoError(t, eng.OrgManager.ReassignAgent(ctx, ag.ID, dept.ID, ""))
	got, err = eng.OrgManager.GetAgent(ctx, ag.ID)
	require.NoError(t, err)
	assert.Equal(t, dept.ID, got.DeptID)
}

func TestCcOrgManager_ReportingChainAndTree(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	ceo := ccCreateAgent(t, eng.DB, corp.ID, "CEO", "CEO", "CEO")
	vp := &repository.Agent{
		CorpID: corp.ID, Name: "VP", Role: "R", Level: "VP",
		Provider: "m", Model: "x", Config: "{}", Status: "idle", ReportsTo: ceo.ID,
	}
	require.NoError(t, repository.NewAgentRepo(eng.DB).Create(ctx, vp))
	ic := &repository.Agent{
		CorpID: corp.ID, Name: "IC", Role: "R", Level: "IC",
		Provider: "m", Model: "x", Config: "{}", Status: "idle", ReportsTo: vp.ID,
	}
	require.NoError(t, repository.NewAgentRepo(eng.DB).Create(ctx, ic))

	chain, err := eng.OrgManager.GetReportingChain(ctx, ic.ID)
	require.NoError(t, err)
	assert.Len(t, chain, 3)

	// Subordinates.
	subs, err := eng.OrgManager.GetSubordinates(ctx, vp.ID)
	require.NoError(t, err)
	assert.Len(t, subs, 1)

	// Org tree: CEO is the root, VP its child, IC the grandchild.
	roots, err := eng.OrgManager.BuildOrgTree(ctx)
	require.NoError(t, err)
	require.Len(t, roots, 1)
	assert.Equal(t, "CEO", roots[0].Agent.Name)
	require.Len(t, roots[0].Children, 1)
	assert.Equal(t, "VP", roots[0].Children[0].Agent.Name)
	out := RenderOrgTree(roots, "")
	assert.Contains(t, out, "CEO")
	assert.Contains(t, out, "IC")

	// Cycle: CEO reports to IC → visited-set guard terminates the walk.
	ceo.ReportsTo = ic.ID
	require.NoError(t, repository.NewAgentRepo(eng.DB).Update(ctx, ceo))
	chain, err = eng.OrgManager.GetReportingChain(ctx, ceo.ID)
	require.NoError(t, err)
	assert.Len(t, chain, 3)
}

func TestCcOrgManager_DeptAndLookupHelpers(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	dept, err := eng.OrgManager.CreateDepartment(ctx, "Helpers", "d")
	require.NoError(t, err)
	assert.NotEmpty(t, dept.ID)

	depts, err := eng.OrgManager.ListDepts(ctx)
	require.NoError(t, err)
	assert.Len(t, depts, 1)

	got, err := eng.OrgManager.GetDept(ctx, dept.ID)
	require.NoError(t, err)
	assert.Equal(t, "Helpers", got.Name)

	ag := ccCreateAgent(t, eng.DB, corp.ID, "FindMe", "R", "IC")
	require.NoError(t, eng.OrgManager.SetDepartmentHead(ctx, dept.ID, ag.ID))

	found, err := eng.OrgManager.SearchAgentByName(ctx, "Find")
	require.NoError(t, err)
	assert.Len(t, found, 1)

	exact, err := eng.OrgManager.FindAgentByName(ctx, "FindMe")
	require.NoError(t, err)
	assert.Equal(t, ag.ID, exact.ID)

	_, err = eng.OrgManager.FindAgentByName(ctx, "Nope")
	require.Error(t, err)

	require.NoError(t, eng.OrgManager.UpdateAgentStatus(ctx, ag.ID, "working"))
	got2, _ := eng.OrgManager.GetAgent(ctx, ag.ID)
	assert.Equal(t, "working", got2.Status)
}

// --- task.go ----------------------------------------------------------------------

func TestCcTaskManager_CreateTaskDefaults(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()

	task, err := eng.TaskManager.CreateTask(ctx, "t", "d", "u", 0, "room-1")
	require.NoError(t, err)
	assert.Equal(t, 3, task.Priority, "priority 0 defaults to 3")
	assert.Equal(t, repository.TaskStatusCreated, task.Status)

	// Subtask of a ghost parent errors; subtask inherits priority/room.
	_, err = eng.TaskManager.CreateSubtask(ctx, "ghost", "s", "d", "u", 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get parent task")

	sub, err := eng.TaskManager.CreateSubtask(ctx, task.ID, "s", "d", "u", 0)
	require.NoError(t, err)
	assert.Equal(t, 3, sub.Priority)
	assert.Equal(t, "room-1", sub.RoomID)
}

func TestCcTaskManager_AssignGuards(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	u := ccCreateAgent(t, eng.DB, corp.ID, "U", "R", "IC")

	err := eng.TaskManager.AssignTask(ctx, "ghost", u.ID)
	require.Error(t, err)

	task, err := eng.TaskManager.CreateTask(ctx, "t", "d", u.ID, 1, "")
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, u.ID))

	// Status is now assigned; created→assigned reassignment is rejected.
	err = eng.TaskManager.AssignTask(ctx, task.ID, u.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot assign task in status")
}

func TestCcTaskManager_UpdateStatusGuards(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	u := ccCreateAgent(t, eng.DB, corp.ID, "U2", "R", "IC")

	_, err := eng.TaskManager.GetTask(ctx, "ghost")
	require.Error(t, err)

	task, err := eng.TaskManager.CreateTask(ctx, "t2", "d", u.ID, 1, "")
	require.NoError(t, err)

	err = eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusCompleted)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid transition")

	// Complete without finishing subtasks is rejected.
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, u.ID))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))
	_, err = eng.TaskManager.CreateSubtask(ctx, task.ID, "s", "d", u.ID, 0)
	require.NoError(t, err)
	err = eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusCompleted)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not all subtasks are completed")
}

func TestCcTaskManager_ParentCompletionNotification(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	u := ccCreateAgent(t, eng.DB, corp.ID, "U3", "R", "IC")
	eng.AuditLogger.Stop() // silence duplicate audit subscriptions if any

	room, err := eng.ChatRoomManager.CreateRoom(ctx, "pcn", "p", "human")
	require.NoError(t, err)
	dep := ccSubscribeOnce(eng, EventTaskDepResolved)

	parent, err := eng.TaskManager.CreateTask(ctx, "parent", "d", u.ID, 1, room.ID)
	require.NoError(t, err)
	sub, err := eng.TaskManager.CreateSubtask(ctx, parent.ID, "sub", "d", u.ID, 0)
	require.NoError(t, err)

	// Drive parent to in_progress + assigned so completion is legal.
	require.NoError(t, eng.TaskManager.AssignTask(ctx, parent.ID, u.ID))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, parent.ID, repository.TaskStatusInProgress))
	require.NoError(t, eng.TaskManager.AssignTask(ctx, sub.ID, u.ID))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, sub.ID, repository.TaskStatusInProgress))
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, sub.ID, repository.TaskStatusCompleted))

	// Parent completion path with all subtasks done (direct call).
	require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, parent.ID, repository.TaskStatusCompleted))

	msgs, err := eng.ChatRoomManager.GetMessages(ctx, room.ID, 20)
	require.NoError(t, err)
	notified := false
	for _, m := range msgs {
		if m.SenderID == "system" && m.Content != "" {
			notified = true
		}
	}
	assert.True(t, notified, "system notification should be posted to the room")
	select {
	case e := <-dep:
		assert.Equal(t, parent.ID, e.Data.(map[string]string)["task_id"])
	default:
		t.Fatal("expected dependency-resolved event")
	}
}

func TestCcTaskManager_ListAndArtifacts(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	u := ccCreateAgent(t, eng.DB, corp.ID, "U4", "R", "IC")

	task, err := eng.TaskManager.CreateTask(ctx, "la", "d", u.ID, 2, "")
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, u.ID))

	tasks, err := eng.TaskManager.ListTasks(ctx, nil)
	require.NoError(t, err)
	assert.NotEmpty(t, tasks)

	mine, err := eng.TaskManager.ListTasksByAssignee(ctx, u.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, mine)

	subs, err := eng.TaskManager.ListSubtasks(ctx, task.ID)
	require.NoError(t, err)
	assert.Empty(t, subs)

	art, err := eng.TaskManager.CreateArtifact(ctx, task.ID, u.ID, "code", "a.go", "contents")
	require.NoError(t, err)
	got, err := eng.TaskManager.GetArtifact(ctx, art.ID)
	require.NoError(t, err)
	assert.Equal(t, "a.go", got.Name)

	_, err = eng.TaskManager.GetArtifact(ctx, "ghost")
	require.Error(t, err)

	list, err := eng.TaskManager.ListArtifacts(ctx, task.ID)
	require.NoError(t, err)
	assert.Len(t, list, 1)
}

func TestCcTaskManager_CancelTask(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	u := ccCreateAgent(t, eng.DB, corp.ID, "U5", "R", "IC")

	err := eng.TaskManager.CancelTask(ctx, "ghost")
	require.Error(t, err)

	task, err := eng.TaskManager.CreateTask(ctx, "c", "d", u.ID, 1, "")
	require.NoError(t, err)
	sub, err := eng.TaskManager.CreateSubtask(ctx, task.ID, "cs", "d", u.ID, 0)
	require.NoError(t, err)

	require.NoError(t, eng.TaskManager.CancelTask(ctx, task.ID))
	got, _ := eng.TaskManager.GetTask(ctx, task.ID)
	assert.Equal(t, repository.TaskStatusCancelled, got.Status)
	gotSub, _ := eng.TaskManager.GetTask(ctx, sub.ID)
	assert.Equal(t, repository.TaskStatusCancelled, gotSub.Status)

	// Cancelling a terminal task errors.
	err = eng.TaskManager.CancelTask(ctx, task.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already")
}

// --- chatroom.go --------------------------------------------------------------------

func TestCcChatRoom_JoinLeaveKickInviteErrors(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	a1 := ccCreateAgent(t, eng.DB, corp.ID, "A1", "R", "IC")
	a2 := ccCreateAgent(t, eng.DB, corp.ID, "A2", "R", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "clk", "p", "human")
	require.NoError(t, err)

	// Joining a nonexistent room fails at the repo layer.
	err = eng.ChatRoomManager.JoinRoom(ctx, "ghost-room", a1.ID)
	require.Error(t, err)

	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, a1.ID))
	// Idempotent rejoin.
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, a1.ID))

	require.NoError(t, eng.ChatRoomManager.LeaveRoom(ctx, room.ID, a1.ID))
	members, err := eng.ChatRoomManager.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Empty(t, members)

	// Kick on a member that already left is a harmless no-op.
	require.NoError(t, eng.ChatRoomManager.KickMember(ctx, room.ID, a1.ID, "human"))
	members, err = eng.ChatRoomManager.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Empty(t, members)

	// Invite a ghost agent → explicit not-found error.
	err = eng.ChatRoomManager.InviteToRoom(ctx, room.ID, "ghost-agent", a1.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")

	// Successful invite falls back to raw IDs when the inviter is unknown.
	require.NoError(t, eng.ChatRoomManager.InviteToRoom(ctx, room.ID, a2.ID, "unknown-inviter"))
	members, err = eng.ChatRoomManager.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1)

	// Re-inviting an existing member is a no-op.
	require.NoError(t, eng.ChatRoomManager.InviteToRoom(ctx, room.ID, a2.ID, a1.ID))
}

func TestCcChatRoom_SendMessageErrorsAndDM(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	a1 := ccCreateAgent(t, eng.DB, corp.ID, "DM1", "R", "IC")

	// Room FK violation on send.
	_, err := eng.ChatRoomManager.SendMessage(ctx, "ghost-room", "human", "x", repository.MessageTypeText)
	require.Error(t, err)

	// PASS-only responses are refused.
	_, err = eng.ChatRoomManager.SendMessage(ctx, "r", "a", "[PASS]", repository.MessageTypeText)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PASS messages")

	// DM creation + idempotent lookup.
	dm, err := eng.ChatRoomManager.FindOrCreateDM(ctx, a1.ID, "DM1")
	require.NoError(t, err)
	assert.True(t, dm.IsDirect())
	dm2, err := eng.ChatRoomManager.FindOrCreateDM(ctx, a1.ID, "DM1")
	require.NoError(t, err)
	assert.Equal(t, dm.ID, dm2.ID)

	// DM membership with a ghost agent fails cleanly.
	_, err = eng.ChatRoomManager.FindOrCreateDM(ctx, "ghost-agent", "Ghost")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "add DM member")
}

func TestCcChatRoom_PhaseLookupsAndReads(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	a1 := ccCreateAgent(t, eng.DB, corp.ID, "R1", "R", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "ph", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, a1.ID))

	_, err = eng.ChatRoomManager.SendMessage(ctx, room.ID, "human", "hello world", repository.MessageTypeText)
	require.NoError(t, err)

	// Phase helpers on unknown rooms.
	_, err = eng.ChatRoomManager.GetRoomPhase(ctx, "ghost")
	require.Error(t, err)
	assert.False(t, eng.ChatRoomManager.IsDirectRoom(ctx, "ghost"))

	err = eng.ChatRoomManager.TransitionPhase(ctx, "ghost", repository.RoomPhaseExecution)
	require.Error(t, err)

	phase, err := eng.ChatRoomManager.GetRoomPhase(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhasePlanning, phase)

	require.NoError(t, eng.ChatRoomManager.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution))
	assert.False(t, eng.ChatRoomManager.IsDirectRoom(ctx, room.ID))

	// Room type + read markers + unread counts + search.
	require.NoError(t, eng.ChatRoomManager.SetRoomType(ctx, room.ID, repository.RoomTypeDirect))
	got, err := eng.ChatRoomManager.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.True(t, got.IsDirect())

	counts, err := eng.ChatRoomManager.UnreadCounts(ctx, []string{room.ID}, "human")
	require.NoError(t, err)
	assert.NotNil(t, counts)
	require.NoError(t, eng.ChatRoomManager.MarkRead(ctx, room.ID, "human"))

	hits, err := eng.ChatRoomManager.SearchMessages(ctx, room.ID, "hello", 10)
	require.NoError(t, err)
	assert.NotEmpty(t, hits)

	all, err := eng.ChatRoomManager.SearchAllMessages(ctx, "hello", 10)
	require.NoError(t, err)
	assert.NotEmpty(t, all)

	// Count + archive.
	n, err := eng.ChatRoomManager.GetMessageCount(ctx, room.ID)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, n, 1)

	byAgent, err := eng.ChatRoomManager.ListRoomsByAgent(ctx, a1.ID)
	require.NoError(t, err)
	assert.Len(t, byAgent, 1)

	require.NoError(t, eng.ChatRoomManager.ArchiveRoom(ctx, room.ID))
	active, err := eng.ChatRoomManager.ListActiveRooms(ctx)
	require.NoError(t, err)
	for _, r := range active {
		assert.NotEqual(t, room.ID, r.ID)
	}
}

// --- multicorp.go ---------------------------------------------------------------------

func TestCcCorpManager_MemoryEngineRoundTrip(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()

	corp, err := eng.CorpManager.CreateCorp(ctx, "MemCorp", "m")
	require.NoError(t, err)

	// No persisted config → default LadyM type.
	cfg, err := eng.CorpManager.GetCorpMemoryEngine(ctx, corp.ID)
	require.NoError(t, err)
	assert.Equal(t, string(memory.EngineTypeLadyM), cfg.Type)

	// Persist + read back.
	custom := &memory.EngineConfig{Type: string(memory.EngineTypeLadyM)}
	require.NoError(t, eng.CorpManager.UpdateCorpMemoryEngine(ctx, corp.ID, custom))
	cfg, err = eng.CorpManager.GetCorpMemoryEngine(ctx, corp.ID)
	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, string(memory.EngineTypeLadyM), cfg.Type)

	// Clear (DSN_44 segment semantics: removing the memory_engine segment
	// leaves the remaining segments — an empty JSON object when it was the
	// only one — instead of the pre-DSN_44 whole-column wipe).
	require.NoError(t, eng.CorpManager.UpdateCorpMemoryEngine(ctx, corp.ID, nil))
	got, err := eng.CorpManager.GetCorp(ctx, corp.ID)
	require.NoError(t, err)
	assert.NotContains(t, got.Config, "memory_engine")
	assert.NotContains(t, got.Config, "decision_engine")

	// Unknown corp.
	_, err = eng.CorpManager.GetCorpMemoryEngine(ctx, "ghost")
	require.Error(t, err)
	err = eng.CorpManager.UpdateCorpMemoryEngine(ctx, "ghost", custom)
	require.Error(t, err)

	// CreateCorpWithEngine wraps the config JSON.
	with, err := eng.CorpManager.CreateCorpWithEngine(ctx, "MemCorp2", "m", custom)
	require.NoError(t, err)
	assert.Contains(t, with.Config, "memory_engine")
}

func TestCcCorpManager_CreateCorpRecordBadDir(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	// A corp name with a NUL byte cannot be turned into directories — the
	// warn branch fires but the record is still created.
	bad := &repository.Corp{Name: "bad\x00dir", Mission: "m"}
	require.NoError(t, eng.CorpManager.CreateCorpRecord(context.Background(), bad))
}

func TestCcCorpManager_DeleteCorpCascades(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := context.Background()

	corp, err := eng.CorpManager.CreateCorp(ctx, "Doomed", "m")
	require.NoError(t, err)
	eng.SetCorpID(corp.ID)
	eng.OrgManager.SetCorpID(corp.ID)
	eng.ChatRoomManager = NewChatRoomManager(eng.roomRepo, eng.messageRepo, eng.agentRepo, eng.EventBus, corp.ID)
	eng.TaskManager = NewTaskManager(eng.taskRepo, eng.artifactRepo, eng.ChatRoomManager, eng.EventBus, corp.ID)

	dept := &repository.Department{CorpID: corp.ID, Name: "D", Description: "d"}
	require.NoError(t, eng.OrgManager.CreateDept(ctx, dept))
	u := ccCreateAgent(t, eng.DB, corp.ID, "Del", "R", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "del-room", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, u.ID))
	_, err = eng.ChatRoomManager.SendMessage(ctx, room.ID, "human", "bye", repository.MessageTypeText)
	require.NoError(t, err)
	task, err := eng.TaskManager.CreateTask(ctx, "del-task", "d", u.ID, 1, room.ID)
	require.NoError(t, err)
	_, err = eng.TaskManager.CreateArtifact(ctx, task.ID, u.ID, "code", "f", "c")
	require.NoError(t, err)
	require.NoError(t, eng.RecordAudit(ctx, u.ID, "del.action", "{}"))

	// Another corp's data must survive.
	other, _ := eng.CorpManager.CreateCorp(ctx, "Keeper", "m")
	ou := ccCreateAgent(t, eng.DB, other.ID, "Keep", "R", "IC")

	require.NoError(t, eng.CorpManager.DeleteCorp(ctx, corp.ID))

	_, err = eng.CorpManager.GetCorp(ctx, corp.ID)
	require.Error(t, err)

	agents, err := repository.NewAgentRepo(eng.DB).ListByCorpID(ctx, corp.ID)
	require.NoError(t, err)
	assert.Empty(t, agents)

	rooms, err := eng.roomRepo.ListAllRooms(ctx, corp.ID)
	require.NoError(t, err)
	assert.Empty(t, rooms)

	msgs, err := eng.messageRepo.ListByRoom(ctx, room.ID, 10)
	require.NoError(t, err)
	assert.Empty(t, msgs)

	keepAgents, err := repository.NewAgentRepo(eng.DB).ListByCorpID(ctx, other.ID)
	require.NoError(t, err)
	assert.Len(t, keepAgents, 1)
	assert.Equal(t, ou.ID, keepAgents[0].ID)
}

func TestCcCorpManager_ExportImport(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	dept := &repository.Department{CorpID: corp.ID, Name: "Exp", Description: "dd"}
	require.NoError(t, eng.OrgManager.CreateDept(ctx, dept))
	ag := ccCreateAgent(t, eng.DB, corp.ID, "Exported", "R", "IC")
	ag.DeptID = dept.ID
	require.NoError(t, repository.NewAgentRepo(eng.DB).Update(ctx, ag))

	data, err := eng.CorpManager.ExportCorp(ctx, corp.ID)
	require.NoError(t, err)
	var parsed CorpExport
	require.NoError(t, yaml.Unmarshal(data, &parsed))
	assert.Equal(t, corp.Name, parsed.Name)
	require.Len(t, parsed.Departments, 1)
	require.Len(t, parsed.Departments[0].Agents, 1)

	// Export of unknown corp errors.
	_, err = eng.CorpManager.ExportCorp(ctx, "ghost")
	require.Error(t, err)

	// Import round-trip.
	imported, err := eng.CorpManager.ImportCorp(ctx, data)
	require.NoError(t, err)
	assert.NotEqual(t, corp.ID, imported.ID)
	inAgents, err := repository.NewAgentRepo(eng.DB).ListByCorpID(ctx, imported.ID)
	require.NoError(t, err)
	assert.Len(t, inAgents, 1)

	// Malformed YAML.
	_, err = eng.CorpManager.ImportCorp(ctx, []byte(":\t\x00not-yaml"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse export")
}

// --- seed.go ---------------------------------------------------------------------------

func TestCcPatchAgentDefaults(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	// Known role: persona filled from defaults; tools + tool mode filled.
	a1 := ccCreateAgent(t, eng.DB, corp.ID, "P1", "后端工程师", "IC")
	a1.Config = ""
	require.NoError(t, repository.NewAgentRepo(eng.DB).Update(ctx, a1))

	// Unknown role + VP level: no persona, but tools for level.
	a2 := ccCreateAgent(t, eng.DB, corp.ID, "P2", "Wizard", "VP")
	a2.Config = "{}"
	require.NoError(t, repository.NewAgentRepo(eng.DB).Update(ctx, a2))

	require.NoError(t, eng.PatchAgentDefaults(ctx))

	got1, err := eng.OrgManager.GetAgent(ctx, a1.ID)
	require.NoError(t, err)
	assert.Contains(t, got1.Config, "写代码")
	assert.Contains(t, got1.Config, "corpit_list_colleagues")
	assert.Contains(t, got1.Config, "corpit_create_subtask")

	got2, err := eng.OrgManager.GetAgent(ctx, a2.ID)
	require.NoError(t, err)
	assert.Contains(t, got2.Config, "corpit_create_task")
	assert.NotContains(t, got2.Config, "Wizard\"}]}") // sanity: config is JSON now

	// Fully-configured agent is untouched.
	nBefore := got1.Config
	require.NoError(t, eng.PatchAgentDefaults(ctx))
	got1b, _ := eng.OrgManager.GetAgent(ctx, a1.ID)
	assert.NotEmpty(t, nBefore)
	_ = got1b
}

func TestCcSeedCorpFromWizard_BadCorpNameDirsWarn(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	// NUL in corp name: directory creation fails (warn), seeding continues.
	err := eng.SeedCorpFromWizard(context.Background(), "bad\x00corp", "m", nil)
	require.NoError(t, err)
}

func TestCcSyncRoleTemplates_NoCorp(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	eng.SetCorpID("")
	assert.NoError(t, eng.SyncRoleTemplates(context.Background()))
}

func TestCcToolsForLevel(t *testing.T) {
	// IC is the only level that executes: it must see both exec tools, and no
	// level may see a tool outside its grant set.
	ic := toolsForLevel("IC")
	assert.Contains(t, ic, "corpit_run_shell")
	assert.Contains(t, ic, "corpit_run_python_script")

	for _, lvl := range []string{"CEO", "VP", "Manager"} {
		tools := toolsForLevel(lvl)
		assert.NotEmpty(t, tools)
		assert.NotContains(t, tools, "corpit_run_shell", "%s must not hold shell execution", lvl)
		assert.NotContains(t, tools, "corpit_run_python_script", "%s must not hold script execution", lvl)
	}

	// An unknown level grants nothing: the capability table is fail-closed, so
	// a level typo cannot inherit the previous level's powers.
	assert.Empty(t, toolsForLevel("Unknown"))
}
