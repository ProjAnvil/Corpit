package engine

// Core-coverage tests (batch 7): last-mile branches — engine.go scheduler
// wiring on a started engine, task.go repo failures via triggers,
// sandbox_enforcer audit paths, skill_migration / onboarding / org leftovers.

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- engine.go: scheduler wiring on a fully started engine -----------------------

func TestCcStartedEngine_SchedulerWiring(t *testing.T) {
	env := ccNewBootEnv(t, func(cfg *config.Config) {
		cfg.Features.ContextAssemblerEnabled = true
		cfg.Features.ContextMemoryEnabled = true
		cfg.Features.ContextBudgetTotal = 4096
	})
	eng, corp := env.eng, env.corp
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	ag := env.addAgent(t, "Wired", "IC", `{}`, "")
	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	require.NotNil(t, eng.schedulerLogger)

	// EventDriven scheduler: corp logger + context assembler branches.
	roomED, err := eng.ChatRoomManager.CreateRoom(ctx, "wire-ed", "p", "human")
	require.NoError(t, err)
	eng.StartEventDrivenConversation(ctx, roomED.ID, eng.EventDrivenConfigFromSettings())
	assert.Equal(t, SchedKindEventDriven, eng.SchedulerKindRunning(roomED.ID))

	// Retry through the running event-driven scheduler (goroutine body).
	_, err = eng.ChatRoomManager.SendMessage(ctx, roomED.ID, "human", "trigger", repository.MessageTypeText)
	require.NoError(t, err)
	newID, _, rerr := eng.RetryAgent(ctx, roomED.ID, ag.ID, "")
	if rerr == nil {
		assert.NotEmpty(t, newID)
	}

	// AutoChat scheduler: corp logger + assembler + distiller branches.
	roomAC, err := eng.ChatRoomManager.CreateRoom(ctx, "wire-ac", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, roomAC.ID, ag.ID))
	eng.StartAutoConversation(ctx, roomAC.ID, eng.AutoChatConfigFromSettings())
	assert.Equal(t, SchedKindAutoChat, eng.SchedulerKindRunning(roomAC.ID))

	// Orchestration scheduler: corp logger + assembler branches.
	roomOr, err := eng.ChatRoomManager.CreateRoom(ctx, "wire-or", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.roomRepo.UpdateOrchestration(ctx, roomOr.ID, string(ModeConcurrent), "{}"))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, roomOr.ID, ag.ID))
	require.NoError(t, eng.startOrchestration(ctx, roomOr.ID))
	assert.Equal(t, SchedKindOrchestration, eng.SchedulerKindRunning(roomOr.ID))
}

func TestCcStartWithCorpID_SyncRoleTemplatesWarn(t *testing.T) {
	db := ccOpenDB(t)
	eng := ccNewEngineOn(t, db)
	reg, _ := newCapturingRegistry(t, "langchain", repository.NewProviderConfigRepo(db.DB))
	eng.ProviderRegistry = reg
	corp, err := eng.CorpManager.CreateCorp(ctx7(), "TplWarn", "m")
	require.NoError(t, err)
	_, err = db.DB.Exec("DROP TABLE role_templates")
	require.NoError(t, err)
	// SyncRoleTemplates failure only warns; startup still succeeds.
	require.NoError(t, eng.StartWithCorpID(ctx7(), corp.ID))
	require.NoError(t, eng.WaitForAgentBoots(ctx7()))
	t.Cleanup(func() { eng.Stop() })
}

func TestCcBootAgent_SandboxInitWarn(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	reg, _ := newCapturingRegistry(t, "langchain", repository.NewProviderConfigRepo(eng.GlobalDB))
	eng.ProviderRegistry = reg

	brokenDB := ccOpenDB(t)
	require.NoError(t, brokenDB.Close())
	eng.SandboxManager = NewSandboxManager(repository.NewSandboxPolicyRepo(brokenDB.DB), eng.EventBus)

	rec := newClaudeBootAgentRecord(config.PermissionModeOpen)
	require.NoError(t, eng.bootAgent(ctx7(), rec))
}

// ctx7 is a shared context alias for brevity in this file.
func ctx7() context.Context { return context.Background() }

// --- task.go: repo failures via triggers ------------------------------------------

func TestCcTask_TriggerErrorBranches(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	ctx := ctx7()

	t.Run("create subtask insert blocked", func(t *testing.T) {
		parent, err := eng.TaskManager.CreateTask(ctx, "p", "d", "u", 1, "")
		require.NoError(t, err)
		_, err = eng.DB.Exec(`CREATE TRIGGER block_task_insert BEFORE INSERT ON tasks
			BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		require.NoError(t, err)
		_, err = eng.TaskManager.CreateSubtask(ctx, parent.ID, "s", "d", "u", 0)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create subtask")
	})

	t.Run("update assignee blocked", func(t *testing.T) {
		eng2, _, _ := ccReadyEngine(t)
		task, err := eng2.TaskManager.CreateTask(ctx, "t", "d", "u", 1, "")
		require.NoError(t, err)
		_, err = eng2.DB.Exec(`CREATE TRIGGER block_task_update BEFORE UPDATE ON tasks
			BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		require.NoError(t, err)
		err = eng2.TaskManager.AssignTask(ctx, task.ID, "someone")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "update assignee")
	})

	t.Run("update status blocked", func(t *testing.T) {
		eng2, _, _ := ccReadyEngine(t)
		task, err := eng2.TaskManager.CreateTask(ctx, "t", "d", "u", 1, "")
		require.NoError(t, err)
		_, err = eng2.DB.Exec(`CREATE TRIGGER block_task_update2 BEFORE UPDATE ON tasks
			BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		require.NoError(t, err)
		err = eng2.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusAssigned)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "update status")
	})

	t.Run("cancel blocked", func(t *testing.T) {
		eng3, _, _ := ccReadyEngine(t)
		task, err := eng3.TaskManager.CreateTask(ctx, "t", "d", "u", 1, "")
		require.NoError(t, err)
		_, err = eng3.DB.Exec(`CREATE TRIGGER block_task_update3 BEFORE UPDATE ON tasks
			BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		require.NoError(t, err)
		err = eng3.TaskManager.CancelTask(ctx, task.ID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cancel task")
	})
}

// --- sandbox_enforcer.go: audit paths + L3 failure inside the Ask loop ------------

// strPtr is a small helper for filter pointers.
func strPtr(s string) *string { return &s }

// --- skill_migration.go leftovers ----------------------------------------------------

func TestCcSkillMigration_Leftovers(t *testing.T) {
	ctx := ctx7()

	t.Run("clear grants failure", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, err := eng.CorpManager.CreateCorp(ctx, "ClearGrants2", "m")
		require.NoError(t, err)
		eng.OrgManager.SetCorpID(corp.ID)
		eng.SkillRegistry.SetDeps(eng.PermissionManager, eng.OrgManager, eng.AuditLogger, eng.WorkspaceManager, nil)
		// No agents → Sync trivially OK; grant cleanup fails.
		_, err = db.DB.Exec("DROP TABLE agent_skills")
		require.NoError(t, err)
		eng.syncSkillRegistry(ctx, corp.ID)
	})

	t.Run("reauthorize sync failure", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, err := eng.CorpManager.CreateCorp(ctx, "ReauthSync", "m")
		require.NoError(t, err)
		eng.OrgManager.SetCorpID(corp.ID)
		ag := &repository.Agent{CorpID: corp.ID, Name: "RA2", Role: "R", Level: "IC",
			Provider: "m", Model: "x", Config: "{}", Status: "idle"}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, ag))
		// SkillRegistry has no deps → Sync inside Reauthorize fails.
		err = eng.ReauthorizeAgentSkills(ctx, ag.ID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sync")
	})

	t.Run("authorize source skill failures warn", func(t *testing.T) {
		eng, _ := ccSkillEnv(t)
		brokenWS := t.TempDir()
		ccBlockSkillsDir(t, filepath.Join(brokenWS, "skills"))
		ag := &repository.Agent{
			CorpID: eng.CorpID(), Name: "AuthFail", Role: "R", Level: "IC",
			Provider: "m", Model: "x",
			Config: `{"external_skills":["ghost-ext"]}`,
			Status: "idle", WorkspaceDir: brokenWS,
		}
		require.NoError(t, repository.NewAgentRepo(eng.DB).Create(ctx, ag))
		eng.authorizeAgentSourceSkills(ctx, ag, slog.New(slog.NewTextHandler(io.Discard, nil)))
	})
}

// --- onboarding.go leftovers -----------------------------------------------------------

func TestCcOnboarding_Leftovers(t *testing.T) {
	ctx := ctx7()

	// DSN_41: the "inviter edge failure" subtest (DROP TABLE social_edges)
	// is gone — the Vectra engine has no table to drop and edge recording
	// cannot fail mid-onboarding.

	t.Run("member listing failure", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		newbie := ccCreateAgent(t, eng.DB, corp.ID, "ListFail", "R", "IC")
		ccRegisterRuntime(t, eng, newbie, &ccMockProvider{resp: "x"})
		_, err := eng.DB.Exec("DROP TABLE room_members")
		require.NoError(t, err)
		_, err = eng.Onboarder.Onboard(ctx, "ghost-room", newbie.ID, "")
		require.NoError(t, err) // failures only degrade onboarding
	})
}

// --- org.go leftovers -----------------------------------------------------------------

func TestCcOrg_Leftovers(t *testing.T) {
	ctx := ctx7()

	t.Run("reassign with supervisor", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		emp := ccCreateAgent(t, eng.DB, corp.ID, "Emp", "R", "IC")
		boss := ccCreateAgent(t, eng.DB, corp.ID, "Boss2", "M", "Manager")
		dept := &repository.Department{CorpID: corp.ID, Name: "MoveDept", Description: "d"}
		require.NoError(t, repository.NewDeptRepo(eng.DB).Create(ctx, dept))

		require.NoError(t, eng.OrgManager.ReassignAgent(ctx, emp.ID, dept.ID, boss.ID))
		got, err := eng.OrgManager.GetAgent(ctx, emp.ID)
		require.NoError(t, err)
		assert.Equal(t, dept.ID, got.DeptID)
		assert.Equal(t, boss.ID, got.ReportsTo)
	})

	t.Run("reassign update failure", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		emp := ccCreateAgent(t, eng.DB, corp.ID, "Emp2", "R", "IC")
		boss := ccCreateAgent(t, eng.DB, corp.ID, "Boss3", "M", "Manager")
		_, err := eng.DB.Exec(`CREATE TRIGGER block_agent_update2 BEFORE UPDATE ON agents
			BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		require.NoError(t, err)
		err = eng.OrgManager.ReassignAgent(ctx, emp.ID, "", boss.ID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "update agent")
	})
}
