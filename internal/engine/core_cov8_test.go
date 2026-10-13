package engine

// Core-coverage tests (batch 8): final one-statement branches.

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Small local wrappers to keep this batch self-contained.
func mkdirAll8(p string) error           { return os.MkdirAll(p, 0o755) }
func writeFile8(p, content string) error { return os.WriteFile(p, []byte(content), 0o644) }
func discard8Logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// ccRegisterRuntimeFailingProvider registers a runtime whose provider errors.
func ccRegisterRuntimeFailingProvider(t *testing.T, eng *Engine, ag *repository.Agent) *agent.Runtime {
	t.Helper()
	return ccRegisterRuntime(t, eng, ag, &ccMockProvider{err: assert.AnError})
}

// riskName case bodies.
func TestCcRiskNameCases(t *testing.T) {
	assert.Equal(t, "safe", riskName(RiskSafe))
	assert.Equal(t, "moderate", riskName(RiskModerate))
	assert.Equal(t, "dangerous", riskName(RiskDangerous))
	assert.Equal(t, "unknown", riskName(RiskUnknown))
	assert.Equal(t, "risk(9)", riskName(CommandRisk(9)))
}

// AssignTask: UpdateAssignee succeeds but the follow-up UpdateStatus fails.
func TestCcTask_AssignStatusUpdateFailure(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	u := ccCreateAgent(t, eng.DB, corp.ID, "ASU", "R", "IC")
	task, err := eng.TaskManager.CreateTask(ctx, "t", "d", u.ID, 1, "")
	require.NoError(t, err)

	_, err = eng.DB.Exec(`CREATE TRIGGER block_task_status_update BEFORE UPDATE ON tasks
		WHEN NEW.status <> OLD.status
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
	require.NoError(t, err)

	err = eng.TaskManager.AssignTask(ctx, task.ID, u.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "update status")
}

// skill_migration: ListAgents failure in the re-authorize phase. Sync uses the
// registry's own (healthy) org manager while the engine's manager is broken.
func TestCcSkillMigration_ListAgentsFailure(t *testing.T) {
	db := ccOpenDB(t)
	eng := ccNewEngineOn(t, db)
	corp, err := eng.CorpManager.CreateCorp(context.Background(), "ListAgt", "m")
	require.NoError(t, err)
	eng.OrgManager.SetCorpID(corp.ID)
	eng.SkillRegistry.SetDeps(eng.PermissionManager, eng.OrgManager, eng.AuditLogger, eng.WorkspaceManager, nil)

	// Swap the engine's manager for a broken one after the registry captured
	// the healthy manager.
	closed := ccOpenDB(t)
	require.NoError(t, closed.Close())
	eng.OrgManager = NewOrgManager(repository.NewAgentRepo(closed.DB), repository.NewDeptRepo(closed.DB), corp.ID, eng.EventBus)

	// Sync (healthy manager, no agents) succeeds; the later ListAgents fails.
	eng.syncSkillRegistry(context.Background(), corp.ID)
}

// skill_migration: DeleteGrantsByAgentAndGrantedBy failure in Reauthorize.
func TestCcSkillMigration_ReauthorizeClearFailure(t *testing.T) {
	eng, sr := ccSkillEnv(t)
	ctx := context.Background()
	ag := ccCreateAgent(t, eng.DB, eng.CorpID(), "ReClear", "R", "IC")

	// Seed a system grant so the DELETE trigger has a row to fire on.
	sk := &repository.Skill{CorpID: eng.CorpID(), Name: "re-skill", Source: "workspace", Enabled: true, FilePath: "/x"}
	require.NoError(t, sr.repo.UpsertSkill(ctx, sk))
	require.NoError(t, sr.repo.GrantAgentSkill(ctx, ag.ID, sk.ID, "system"))

	_, err := eng.DB.Exec(`CREATE TRIGGER block_grant_delete BEFORE DELETE ON agent_skills
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
	require.NoError(t, err)

	err = eng.ReauthorizeAgentSkills(ctx, ag.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "clear system grants")
}

// skill_migration: workspace skill loads but is missing from the registry.
func TestCcSkillMigration_WorkspaceGrantFailure(t *testing.T) {
	eng, _ := ccSkillEnv(t)
	ctx := context.Background()

	// A healthy workspace whose skill was never upserted into the registry.
	ws := t.TempDir()
	skills := ws + "/skills"
	require.NoError(t, mkdirAll8(skills))
	require.NoError(t, writeFile8(skills+"/ghost.md", "---\nname: ghost-ws\ndescription: d\n---\nbody"))

	ag := &repository.Agent{
		CorpID: eng.CorpID(), Name: "WsGhost", Role: "R", Level: "IC",
		Provider: "m", Model: "x", Config: "{}", Status: "idle", WorkspaceDir: ws,
	}
	require.NoError(t, repository.NewAgentRepo(eng.DB).Create(ctx, ag))
	row, err := eng.OrgManager.GetAgent(ctx, ag.ID)
	require.NoError(t, err)
	eng.authorizeAgentSourceSkills(ctx, row, discard8Logger())
}

// onboarding: both inviter edges are recorded on the Vectra engine.
// (Formerly "second edge failure" via SQL trigger — DSN_41 removed the
// injectable failure; the successor pins the success count instead.)
func TestCcOnboarding_SecondEdgeFailure(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	newbie := ccCreateAgent(t, eng.DB, corp.ID, "Edge2", "R", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "edge2", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, newbie.ID))

	res, err := eng.Onboarder.Onboard(ctx, room.ID, newbie.ID, "inviter-x")
	require.NoError(t, err)
	assert.Equal(t, 2, res.SocialEdges) // INVITED + INVITED_BY, no other members
}

// onboarding: loadContext GetMessages failure.
func TestCcOnboarding_LoadContextFailure(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	newbie := ccCreateAgent(t, eng.DB, corp.ID, "LC", "R", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "lc", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, newbie.ID))

	_, err = eng.DB.Exec("DROP TABLE messages")
	require.NoError(t, err)
	res, err := eng.Onboarder.Onboard(ctx, room.ID, newbie.ID, "")
	require.NoError(t, err)
	assert.Equal(t, 0, res.ContextMsgs)
}

// onboarding: postGreeting with an unregistered agent no-ops; LLM failure
// falls back to the template.
func TestCcOnboarding_GreetingBranches(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	// Unregistered agent: direct call returns without posting.
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "gb", "p", "human")
	require.NoError(t, err)
	eng.Onboarder.postGreeting(ctx, room.ID, "ghost-agent")

	// LLM error: template fallback path.
	inviter := ccCreateAgent(t, eng.DB, corp.ID, "GB-Inv", "R", "IC")
	newbie := ccCreateAgent(t, eng.DB, corp.ID, "GB-New", "Backend", "IC")
	rt := ccRegisterRuntimeFailingProvider(t, eng, newbie)
	_ = rt
	room2, err := eng.ChatRoomManager.CreateRoom(ctx, "gb2", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room2.ID, newbie.ID))
	require.NoError(t, eng.SocialGraph.RecordInteraction(ctx, inviter.ID, newbie.ID, "INVITED"))
	eng.TopicTracker.SetTopic(room2.ID, "golang backend", []string{"golang", "backend"})

	res, err := eng.Onboarder.Onboard(ctx, room2.ID, newbie.ID, inviter.ID)
	require.NoError(t, err)
	assert.True(t, res.GreetingSent)

	msgs, _ := eng.ChatRoomManager.GetMessages(ctx, room2.ID, 20)
	found := false
	for _, m := range msgs {
		if m.SenderID == newbie.ID && m.Content != "" {
			found = true
		}
	}
	assert.True(t, found)
}

// personality_integration: ListMembers failure inside the member walk.
func TestCcPersonality_ListMembersError(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ag := ccCreateAgent(t, eng.DB, corp.ID, "PM3", "R", "IC")
	other := ccCreateAgent(t, eng.DB, corp.ID, "PM4", "R", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "x"})
	ccRegisterRuntime(t, eng, other, &ccMockProvider{resp: "x"})
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "pm3", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, other.ID))

	// Replace room_members with a view lacking joined_at: ListRoomsByAgent
	// still works (it never selects joined_at) while ListMembers fails.
	_, err = eng.DB.Exec("ALTER TABLE room_members RENAME TO room_members_bak")
	require.NoError(t, err)
	_, err = eng.DB.Exec("CREATE VIEW room_members AS SELECT room_id, agent_id, left_at FROM room_members_bak")
	require.NoError(t, err)

	off := eng.ComputeDynamicPersonality(ctx, ag.ID)
	_ = off
}
