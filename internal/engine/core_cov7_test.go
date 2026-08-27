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
	"time"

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
	reg, _ := newCapturingRegistry(t, "claude", repository.NewProviderConfigRepo(db.DB))
	eng.ProviderRegistry = reg
	corp, err := eng.CorpManager.CreateCorp(ctx7(), "TplWarn", "m")
	require.NoError(t, err)
	_, err = db.DB.Exec("DROP TABLE role_templates")
	require.NoError(t, err)
	// SyncRoleTemplates failure only warns; startup still succeeds.
	require.NoError(t, eng.StartWithCorpID(ctx7(), corp.ID))
	t.Cleanup(func() { eng.Stop() })
}

func TestCcBootAgent_SandboxInitWarn(t *testing.T) {
	eng, _, _ := ccReadyEngine(t)
	reg, _ := newCapturingRegistry(t, "claude", repository.NewProviderConfigRepo(eng.GlobalDB))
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

func TestCcEnforcer_AuditLoggerPaths(t *testing.T) {
	ctx := ctx7()

	t.Run("absolute blacklist audited", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		sm, ws := ccEnforcerEnv(t)
		e := NewSandboxEnforcer(sm, "audit-agent", ws, eng.AuditLogger, ReadDeny, nil, "Agent", config.PermissionModeOpen)
		reason, _ := e.EvaluateTool(ctx, "Bash", map[string]any{"command": "sudo id"})
		assert.Contains(t, reason, "absolute blacklist")

		logs, err := eng.AuditLogger.ListLogs(ctx, strPtr("audit-agent"), nil, nil, 10)
		require.NoError(t, err)
		assert.NotEmpty(t, logs, "absolute deny must be audited")
	})

	t.Run("audited command writes sandbox.audit", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		sm, ws := ccEnforcerEnv(t)
		pol, _ := sm.GetCommandPolicy(ctx, "enforcer-agent")
		pol.AllowDangerous = true
		require.NoError(t, sm.UpdateCommandPolicy(ctx, pol))
		e := NewSandboxEnforcer(sm, "enforcer-agent", ws, eng.AuditLogger, ReadDeny, nil, "Agent", config.PermissionModeOpen)
		reason, audited := e.EvaluateTool(ctx, "Bash", map[string]any{"command": "rm -rf build"})
		assert.Empty(t, reason)
		assert.True(t, audited)

		logs, err := eng.AuditLogger.ListLogs(ctx, nil, nil, strPtr("sandbox.audit"), 10)
		require.NoError(t, err)
		assert.NotEmpty(t, logs)
	})

	t.Run("always_allow with failing zone write logs and still allows", func(t *testing.T) {
		sm, ws := ccEnforcerEnv(t)
		approval := NewToolApprovalManager(NewEventBus())
		approval.SetTimeout(3 * time.Second)
		e := NewSandboxEnforcer(sm, "enforcer-agent", ws, nil, ReadDeny, approval, "Agent", config.PermissionModeRestricted)

		// Break AddTrustedZone (L3) only: zones table write fails.
		dropZones(t, sm)

		go func() {
			for i := 0; i < 600; i++ {
				pend := approval.ListPending()
				if len(pend) > 0 {
					_ = approval.Resolve(pend[0].ID, ApprovalResponse{Decision: DecisionAlwaysAllow})
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
		reason, _ := e.EvaluateTool(ctx, "Write", map[string]any{"file_path": "/tmp/cc-l3-fail/x.txt"})
		assert.Empty(t, reason, "always_allow must still allow when L3 persistence fails")
	})
}

// dropZones removes the zones table from the manager's backing DB.
func dropZones(t *testing.T, sm *SandboxManager) {
	t.Helper()
	// The manager shares the test DB created by ccEnforcerEnv; access it via
	// a fresh statement on the same engine is impossible, so rebuild by
	// swapping in a manager whose DB has the table dropped.
	db := ccOpenDB(t)
	_, err := db.DB.Exec("DROP TABLE sandbox_zones")
	require.NoError(t, err)
	sm.repo = repository.NewSandboxPolicyRepo(db.DB)
}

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

	t.Run("inviter edge failure", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		newbie := ccCreateAgent(t, eng.DB, corp.ID, "EdgeFail", "R", "IC")
		ccRegisterRuntime(t, eng, newbie, &ccMockProvider{resp: "x"})
		room, err := eng.ChatRoomManager.CreateRoom(ctx, "edge-fail", "p", "human")
		require.NoError(t, err)
		require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, newbie.ID))
		_, err = eng.DB.Exec("DROP TABLE social_edges")
		require.NoError(t, err)
		// INVITED recording fails → Onboard still succeeds with 0 edges.
		res, err := eng.Onboarder.Onboard(ctx, room.ID, newbie.ID, "some-inviter")
		require.NoError(t, err)
		assert.Equal(t, 0, res.SocialEdges)
	})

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
