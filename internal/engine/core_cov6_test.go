package engine

// Core-coverage tests (batch 6): targeted error branches and remaining gaps
// across engine.go, multicorp.go, task_orchestrator.go, skill_registry.go,
// onboarding.go, artifact.go, chatroom.go, org.go, task.go, sandbox.go,
// sandbox_enforcer.go, skill_migration.go, seed.go, social_graph.go,
// phase_evaluator.go, absolute_blacklist.go, workspace.go, tools.go.

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ccOpenDB opens a fresh migrated in-memory DB.
func ccOpenDB(t *testing.T) *storage.DB {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })
	return db
}

// ccNewEngineOn builds a NewEngine over the given DB with a temp home.
func ccNewEngineOn(t *testing.T, db *storage.DB) *Engine {
	t.Helper()
	t.Setenv("CORPIT_HOME", t.TempDir())
	return NewEngine(&config.Config{}, db.DB, db.DB)
}

// --- multicorp.go error branches -----------------------------------------------

func TestCcCorpManager_ErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("create corp on closed db", func(t *testing.T) {
		db := ccOpenDB(t)
		cm := NewCorpManager(db.DB)
		require.NoError(t, db.Close())
		_, err := cm.CreateCorp(ctx, "X", "m")
		require.Error(t, err)
		err = cm.CreateCorpRecord(ctx, &repository.Corp{Name: "Y", Mission: "m"})
		require.Error(t, err)
	})

	t.Run("delete corp cascade errors", func(t *testing.T) {
		cases := []struct {
			name  string
			table string
		}{
			{"permission_policies", "permission_policies"},
			{"room_members", "room_members"},
			{"messages", "messages"},
			{"artifacts", "artifacts"},
			{"audit_logs", "audit_logs"},
			{"corps", "corps"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				db := ccOpenDB(t)
				cm := NewCorpManager(db.DB)
				corp, err := cm.CreateCorp(ctx, "D_"+tc.name, "m")
				require.NoError(t, err)
				_, err = db.DB.Exec("DROP TABLE " + tc.table)
				require.NoError(t, err)
				require.Error(t, cm.DeleteCorp(ctx, corp.ID))
			})
		}
	})

	t.Run("delete corp on closed db", func(t *testing.T) {
		db := ccOpenDB(t)
		cm := NewCorpManager(db.DB)
		require.NoError(t, db.Close())
		require.Error(t, cm.DeleteCorp(ctx, "any"))
	})

	t.Run("ignored artifact tables", func(t *testing.T) {
		// artifact_reviews / artifact_versions deletes are best-effort —
		// missing tables must not abort the cascade.
		db := ccOpenDB(t)
		cm := NewCorpManager(db.DB)
		corp, err := cm.CreateCorp(ctx, "NoRev", "m")
		require.NoError(t, err)
		_, err = db.DB.Exec("DROP TABLE artifact_reviews")
		require.NoError(t, err)
		require.NoError(t, cm.DeleteCorp(ctx, corp.ID))
	})

	t.Run("seed role templates error", func(t *testing.T) {
		db := ccOpenDB(t)
		cm := NewCorpManager(db.DB)
		_, err := db.DB.Exec("DROP TABLE role_templates")
		require.NoError(t, err)
		err = cm.SeedRoleTemplates(ctx, []repository.RoleTemplate{{Name: "x"}})
		require.Error(t, err)
	})

	t.Run("export list departments error", func(t *testing.T) {
		db := ccOpenDB(t)
		cm := NewCorpManager(db.DB)
		corp, err := cm.CreateCorp(ctx, "ExpFail", "m")
		require.NoError(t, err)
		_, err = db.DB.Exec("DROP TABLE departments")
		require.NoError(t, err)
		_, err = cm.ExportCorp(ctx, corp.ID)
		require.Error(t, err)
	})

	t.Run("import create corp error", func(t *testing.T) {
		db := ccOpenDB(t)
		cm := NewCorpManager(db.DB)
		require.NoError(t, db.Close())
		_, err := cm.ImportCorp(ctx, []byte("name: n\n"))
		require.Error(t, err)
	})

	t.Run("import dept create error", func(t *testing.T) {
		db := ccOpenDB(t)
		cm := NewCorpManager(db.DB)
		_, err := db.DB.Exec("DROP TABLE departments")
		require.NoError(t, err)
		_, err = cm.ImportCorp(ctx, []byte("name: n\nmission: m\ndepartments:\n  - name: d\n"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create department")
	})

	t.Run("import agent create error", func(t *testing.T) {
		db := ccOpenDB(t)
		cm := NewCorpManager(db.DB)
		_, err := db.DB.Exec("DROP TABLE agents")
		require.NoError(t, err)
		_, err = cm.ImportCorp(ctx, []byte("name: n\nmission: m\ndepartments:\n  - name: d\n    agents:\n      - name: a\n"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create agent")
	})

	t.Run("memory engine update failure", func(t *testing.T) {
		db := ccOpenDB(t)
		cm := NewCorpManager(db.DB)
		corp, err := cm.CreateCorp(ctx, "UpdFail", "m")
		require.NoError(t, err)
		_, err = db.DB.Exec("DROP TABLE corps")
		require.NoError(t, err)
		// GetByID fails first when the table is gone.
		require.Error(t, cm.UpdateCorpMemoryEngine(ctx, corp.ID, nil))
	})
}

// --- chatroom.go error branches ----------------------------------------------------

func TestCcChatRoom_RepoErrorBranches(t *testing.T) {
	ctx := context.Background()

	newMgr := func(t *testing.T) (*ChatRoomManager, *storage.DB, *repository.Agent, string) {
		t.Helper()
		db := ccOpenDB(t)
		corp := &repository.Corp{Name: "ChatErrCorp", Mission: "m"}
		require.NoError(t, repository.NewCorpRepo(db.DB).Create(ctx, corp))
		bus := NewEventBus()
		mgr := NewChatRoomManager(
			repository.NewRoomRepo(db.DB), repository.NewMessageRepo(db.DB),
			repository.NewAgentRepo(db.DB), bus, corp.ID)
		ag := &repository.Agent{CorpID: corp.ID, Name: "CR", Role: "R", Level: "IC",
			Provider: "m", Model: "x", Config: "{}", Status: "idle"}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, ag))
		room, err := mgr.CreateRoom(ctx, "r", "p", "human")
		require.NoError(t, err)
		return mgr, db, ag, room.ID
	}

	t.Run("archive room repo error", func(t *testing.T) {
		mgr, db, _, roomID := newMgr(t)
		_, err := db.DB.Exec("DROP TABLE chatrooms")
		require.NoError(t, err)
		require.Error(t, mgr.ArchiveRoom(ctx, roomID))
	})

	t.Run("join room membership check error", func(t *testing.T) {
		mgr, db, ag, roomID := newMgr(t)
		_, err := db.DB.Exec("DROP TABLE room_members")
		require.NoError(t, err)
		require.Error(t, mgr.JoinRoom(ctx, roomID, ag.ID))
	})

	t.Run("leave room repo error", func(t *testing.T) {
		mgr, db, ag, roomID := newMgr(t)
		_, err := db.DB.Exec("DROP TABLE room_members")
		require.NoError(t, err)
		require.Error(t, mgr.LeaveRoom(ctx, roomID, ag.ID))
	})

	t.Run("kick member repo error", func(t *testing.T) {
		mgr, db, ag, roomID := newMgr(t)
		_, err := db.DB.Exec("DROP TABLE room_members")
		require.NoError(t, err)
		require.Error(t, mgr.KickMember(ctx, roomID, ag.ID, "human"))
	})

	t.Run("invite membership check error", func(t *testing.T) {
		mgr, db, ag, roomID := newMgr(t)
		_, err := db.DB.Exec("DROP TABLE room_members")
		require.NoError(t, err)
		require.Error(t, mgr.InviteToRoom(ctx, roomID, ag.ID, ag.ID))
	})

	t.Run("invite add member fk error", func(t *testing.T) {
		mgr, _, ag, _ := newMgr(t)
		require.Error(t, mgr.InviteToRoom(ctx, "ghost-room", ag.ID, ag.ID))
	})

	t.Run("invite with known inviter resolves name", func(t *testing.T) {
		mgr, db, ag, roomID := newMgr(t)
		other := &repository.Agent{CorpID: ag.CorpID, Name: "Known Inviter", Role: "R", Level: "IC",
			Provider: "m", Model: "x", Config: "{}", Status: "idle"}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, other))
		require.NoError(t, mgr.InviteToRoom(ctx, roomID, ag.ID, other.ID))
	})

	t.Run("system message repo error is swallowed", func(t *testing.T) {
		mgr, db, ag, roomID := newMgr(t)
		_, err := db.DB.Exec("DROP TABLE messages")
		require.NoError(t, err)
		// JoinRoom still succeeds; only the system message write fails.
		require.NoError(t, mgr.JoinRoom(ctx, roomID, ag.ID))
	})

	t.Run("dm create error", func(t *testing.T) {
		mgr, db, ag, _ := newMgr(t)
		_, err := db.DB.Exec("DROP TABLE chatrooms")
		require.NoError(t, err)
		_, err = mgr.FindOrCreateDM(ctx, ag.ID, "Someone")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create DM room")
	})
}

// --- org.go / task.go error branches --------------------------------------------------

func TestCcOrg_RepoErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("hire agent create error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, err := eng.CorpManager.CreateCorp(ctx, "OrgErr", "m")
		require.NoError(t, err)
		eng.OrgManager.SetCorpID(corp.ID)
		_, err = db.DB.Exec("DROP TABLE agents")
		require.NoError(t, err)
		_, err = eng.OrgManager.HireAgent(ctx, HireRequest{Name: "N", Role: "R", Level: "IC"})
		require.Error(t, err)
	})

	t.Run("fire agent subordinates error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, _ := eng.CorpManager.CreateCorp(ctx, "FireErr", "m")
		eng.OrgManager.SetCorpID(corp.ID)
		ag := &repository.Agent{CorpID: corp.ID, Name: "F", Role: "R", Level: "IC",
			Provider: "m", Model: "x", Config: "{}", Status: "idle"}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, ag))
		_, err := db.DB.Exec("DROP TABLE agents")
		require.NoError(t, err)
		err = eng.OrgManager.FireAgent(ctx, ag.ID)
		require.Error(t, err)
	})

	t.Run("promote update error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, _ := eng.CorpManager.CreateCorp(ctx, "PromErr", "m")
		eng.OrgManager.SetCorpID(corp.ID)
		ag := &repository.Agent{CorpID: corp.ID, Name: "P", Role: "R", Level: "IC",
			Provider: "m", Model: "x", Config: "{}", Status: "idle"}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, ag))
		_, err := db.DB.Exec("DROP TABLE agents")
		require.NoError(t, err)
		require.Error(t, eng.OrgManager.PromoteAgent(ctx, ag.ID, agent.LevelVP, ""))
	})

	t.Run("reassign agent repo errors", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, _ := eng.CorpManager.CreateCorp(ctx, "ReasErr", "m")
		eng.OrgManager.SetCorpID(corp.ID)
		ag := &repository.Agent{CorpID: corp.ID, Name: "RA", Role: "R", Level: "IC",
			Provider: "m", Model: "x", Config: "{}", Status: "idle"}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, ag))
		_, err := db.DB.Exec("DROP TABLE agents")
		require.NoError(t, err)
		require.Error(t, eng.OrgManager.ReassignAgent(ctx, ag.ID, "d", "r"))
	})

	t.Run("build org tree list error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		_, err := db.DB.Exec("DROP TABLE agents")
		require.NoError(t, err)
		_, err = eng.OrgManager.BuildOrgTree(ctx)
		require.Error(t, err)
	})

	t.Run("create department error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		_, err := db.DB.Exec("DROP TABLE departments")
		require.NoError(t, err)
		_, err = eng.OrgManager.CreateDepartment(ctx, "d", "x")
		require.Error(t, err)
	})

	t.Run("update agent status error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		_, err := db.DB.Exec("DROP TABLE agents")
		require.NoError(t, err)
		require.Error(t, eng.OrgManager.UpdateAgentStatus(ctx, "a", "idle"))
	})
}

func TestCcTask_RepoErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("create task repo error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		eng.SetCorpID("cc-corp")
		eng.InitManagers()
		_, err := db.DB.Exec("DROP TABLE tasks")
		require.NoError(t, err)
		_, err = eng.TaskManager.CreateTask(ctx, "t", "d", "u", 1, "")
		require.Error(t, err)
	})

	t.Run("create subtask repo error", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		parent, err := eng.TaskManager.CreateTask(ctx, "p", "d", "u", 1, "")
		require.NoError(t, err)
		_, err = eng.DB.Exec("DROP TABLE tasks")
		require.NoError(t, err)
		_, err = eng.TaskManager.CreateSubtask(ctx, parent.ID, "s", "d", "u", 0)
		require.Error(t, err)
	})

	t.Run("assign update assignee error", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		task, err := eng.TaskManager.CreateTask(ctx, "t", "d", "u", 1, "")
		require.NoError(t, err)
		_, err = eng.DB.Exec("DROP TABLE tasks")
		require.NoError(t, err)
		require.Error(t, eng.TaskManager.AssignTask(ctx, task.ID, "a"))
	})

	t.Run("complete status check error", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		u := ccCreateAgent(t, eng.DB, corp.ID, "TSK-U", "R", "IC")
		task, err := eng.TaskManager.CreateTask(ctx, "t", "d", u.ID, 1, "")
		require.NoError(t, err)
		require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, u.ID))
		require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress))
		_, err = eng.DB.Exec("DROP TABLE tasks")
		require.NoError(t, err)
		err = eng.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusCompleted)
		require.Error(t, err)
	})

	t.Run("cancel task errors", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		task, err := eng.TaskManager.CreateTask(ctx, "t", "d", "u", 1, "")
		require.NoError(t, err)
		_, err = eng.DB.Exec("DROP TABLE tasks")
		require.NoError(t, err)
		require.Error(t, eng.TaskManager.CancelTask(ctx, task.ID))
	})

	t.Run("create artifact repo error", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		_, err := eng.DB.Exec("DROP TABLE artifacts")
		require.NoError(t, err)
		_, err = eng.TaskManager.CreateArtifact(ctx, "t", "a", "code", "n", "c")
		require.Error(t, err)
	})
}

// --- artifact.go error branches -----------------------------------------------------

func TestCcArtifactManager_ErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("list artifacts error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		eng.SetCorpID("any")
		eng.InitManagers()
		eng.ArtifactManager = NewArtifactManager(db.DB, eng.TaskManager, NewEventBus())
		_, err := db.DB.Exec("DROP TABLE artifacts")
		require.NoError(t, err)
		_, err = eng.ArtifactManager.CreateVersion(ctx, "t", "a", "code", "n", "c", "cm")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "list artifacts")
	})

	t.Run("max version query error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, err := eng.CorpManager.CreateCorp(ctx, "ArtMaxErr", "m")
		require.NoError(t, err)
		eng.SetCorpID(corp.ID)
		eng.InitManagers()
		eng.ArtifactManager = NewArtifactManager(db.DB, eng.TaskManager, NewEventBus())
		u := ccCreateAgent(t, db.DB, corp.ID, "AM-U1", "R", "IC")
		task, err := eng.TaskManager.CreateTask(ctx, "t", "d", u.ID, 1, "")
		require.NoError(t, err)
		_, err = db.DB.Exec("DROP TABLE artifact_versions")
		require.NoError(t, err)
		_, err = eng.ArtifactManager.CreateVersion(ctx, task.ID, u.ID, "code", "n", "c", "cm")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "query max version")
	})

	t.Run("insert version error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, err := eng.CorpManager.CreateCorp(ctx, "ArtInsErr", "m")
		require.NoError(t, err)
		eng.SetCorpID(corp.ID)
		eng.InitManagers()
		eng.ArtifactManager = NewArtifactManager(db.DB, eng.TaskManager, NewEventBus())
		u := ccCreateAgent(t, db.DB, corp.ID, "AM-U2", "R", "IC")
		task, err := eng.TaskManager.CreateTask(ctx, "t", "d", u.ID, 1, "")
		require.NoError(t, err)
		_, err = db.DB.Exec("DROP TABLE artifact_versions")
		require.NoError(t, err)
		_, err = db.DB.Exec(`CREATE TABLE artifact_versions (
			id TEXT, artifact_id TEXT, version INTEGER, content TEXT,
			author_id TEXT, comment TEXT, created_at DATETIME)`)
		require.NoError(t, err)
		_, err = db.DB.Exec(`CREATE TRIGGER block_ver_insert BEFORE INSERT ON artifact_versions
			BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		require.NoError(t, err)
		_, err = eng.ArtifactManager.CreateVersion(ctx, task.ID, u.ID, "code", "n", "c", "cm")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "insert version")
	})

	t.Run("update artifact content error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, err := eng.CorpManager.CreateCorp(ctx, "ArtUpdErr", "m")
		require.NoError(t, err)
		eng.SetCorpID(corp.ID)
		eng.InitManagers()
		eng.ArtifactManager = NewArtifactManager(db.DB, eng.TaskManager, NewEventBus())
		u := ccCreateAgent(t, db.DB, corp.ID, "AM-U3", "R", "IC")
		task, err := eng.TaskManager.CreateTask(ctx, "t", "d", u.ID, 1, "")
		require.NoError(t, err)
		_, err = db.DB.Exec(`CREATE TRIGGER block_art_update BEFORE UPDATE ON artifacts
			BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		require.NoError(t, err)
		_, err = eng.ArtifactManager.CreateVersion(ctx, task.ID, u.ID, "code", "n", "c", "cm")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "update artifact content")
	})

	t.Run("list versions error", func(t *testing.T) {
		db := ccOpenDB(t)
		am := NewArtifactManager(db.DB, nil, NewEventBus())
		_, err := db.DB.Exec("DROP TABLE artifact_versions")
		require.NoError(t, err)
		_, err = am.ListVersions(ctx, "a")
		require.Error(t, err)
	})

	t.Run("review errors", func(t *testing.T) {
		db := ccOpenDB(t)
		am := NewArtifactManager(db.DB, nil, NewEventBus())
		_, err := db.DB.Exec("DROP TABLE artifact_reviews")
		require.NoError(t, err)
		_, err = am.RequestReview(ctx, "a", 1, "r")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "insert review")

		_, err = am.ListReviews(ctx, "a")
		require.Error(t, err)

		// SubmitReview failure with a valid table but a broken UPDATE.
		_, err = db.DB.Exec("CREATE TABLE artifact_reviews (id TEXT)")
		require.NoError(t, err)
		require.Error(t, am.SubmitReview(ctx, "x", ReviewApproved, ""))
	})
}

// --- social_graph.go error branches ----------------------------------------------------

func TestCcSocialGraph_ErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("relation score repo error", func(t *testing.T) {
		db := ccOpenDB(t)
		g := NewSocialGraph(repository.NewSocialEdgeRepo(db.DB), 0.02)
		require.NoError(t, db.Close())
		_, err := g.GetRelationScore(ctx, "a", "b")
		require.Error(t, err)
	})

	t.Run("group engagement error", func(t *testing.T) {
		db := ccOpenDB(t)
		g := NewSocialGraph(repository.NewSocialEdgeRepo(db.DB), 0.02)
		require.NoError(t, db.Close())
		_, err := g.GetGroupEngagement(ctx, "a", []string{"b"})
		require.Error(t, err)
	})

	t.Run("decay all error", func(t *testing.T) {
		db := ccOpenDB(t)
		g := NewSocialGraph(repository.NewSocialEdgeRepo(db.DB), 0.02)
		_, err := db.DB.Exec("DROP TABLE social_edges")
		require.NoError(t, err)
		_, err = g.DecayAll(ctx)
		require.Error(t, err)
	})

	t.Run("interaction ratio error", func(t *testing.T) {
		db := ccOpenDB(t)
		g := NewSocialGraph(repository.NewSocialEdgeRepo(db.DB), 0.02)
		_, err := db.DB.Exec("DROP TABLE social_edges")
		require.NoError(t, err)
		_, _, _, err = g.GetInteractionRatio(ctx, "a")
		require.Error(t, err)
	})

	t.Run("replied_to counted", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		g := eng.SocialGraph
		require.NoError(t, g.RecordInteraction(ctx, "r1", "r2", "REPLIED_TO"))
		_, _, rep, err := g.GetInteractionRatio(ctx, "r1")
		require.NoError(t, err)
		assert.GreaterOrEqual(t, rep, 1)
	})
}

// --- seed.go error branches ---------------------------------------------------------------

func TestCcSeed_ErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("seed default corp list error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		require.NoError(t, db.Close())
		require.Error(t, eng.SeedDefaultCorp(ctx))
	})

	t.Run("patch agent defaults update error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, _ := eng.CorpManager.CreateCorp(ctx, "PatchErr", "m")
		eng.OrgManager.SetCorpID(corp.ID)
		ag := &repository.Agent{CorpID: corp.ID, Name: "PA", Role: "后端工程师", Level: "IC",
			Provider: "m", Model: "x", Config: "", Status: "idle"}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, ag))
		_, err := db.DB.Exec(`CREATE TRIGGER block_agent_update BEFORE UPDATE ON agents
			BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		require.NoError(t, err)
		require.NoError(t, eng.PatchAgentDefaults(ctx)) // failure only warns
	})

	t.Run("create corp record error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		_, err := db.DB.Exec("DROP TABLE corps")
		require.NoError(t, err)
		err = eng.SeedCorpFromWizard(ctx, "n", "m", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create corp")
	})

	t.Run("create department error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		_, err := db.DB.Exec("DROP TABLE departments")
		require.NoError(t, err)
		err = eng.SeedCorpFromWizard(ctx, "DeptErrCorp", "m", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create department")
	})

	t.Run("seed role templates error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		_, err := db.DB.Exec("DROP TABLE role_templates")
		require.NoError(t, err)
		err = eng.SeedCorpFromWizard(ctx, "TplErrCorp", "m", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "seed role templates")
	})

	t.Run("create agent error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		_, err := db.DB.Exec("DROP TABLE agents")
		require.NoError(t, err)
		err = eng.SeedCorpFromWizard(ctx, "AgtErrCorp", "m", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create agent")
	})

	t.Run("sync role templates repo error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, _ := eng.CorpManager.CreateCorp(ctx, "SyncTpl", "m")
		eng.SetCorpID(corp.ID)
		_, err := db.DB.Exec("DROP TABLE role_templates")
		require.NoError(t, err)
		require.Error(t, eng.SyncRoleTemplates(ctx))
	})
}

// --- skill_registry.go error branches --------------------------------------------------------

func TestCcSkillRegistry_ErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("sync list agents error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		eng.SkillRegistry.SetDeps(eng.PermissionManager, eng.OrgManager, eng.AuditLogger, eng.WorkspaceManager, nil)
		_, err := db.DB.Exec("DROP TABLE agents")
		require.NoError(t, err)
		err = eng.SkillRegistry.Sync(ctx, "c")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "list agents")
	})

	t.Run("sync upsert failures warn only", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, _ := eng.CorpManager.CreateCorp(ctx, "SkillUpErr", "m")
		eng.OrgManager.SetCorpID(corp.ID)
		eng.SkillRegistry.SetDeps(eng.PermissionManager, eng.OrgManager, eng.AuditLogger, eng.WorkspaceManager, eng.ExternalSkillScanner)

		ws := t.TempDir()
		skills := filepath.Join(ws, "skills")
		require.NoError(t, os.MkdirAll(skills, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(skills, "s.md"), []byte("---\nname: s\ndescription: d\n---\nbody"), 0o644))
		ag := &repository.Agent{CorpID: corp.ID, Name: "SU", Role: "R", Level: "IC",
			Provider: "m", Model: "x", Config: "{}", Status: "idle", WorkspaceDir: ws}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, ag))

		// Both workspace and external upserts fail but Sync itself succeeds.
		_, err := db.DB.Exec("DROP TABLE skills")
		require.NoError(t, err)
		require.NoError(t, eng.SkillRegistry.Sync(ctx, corp.ID))
	})

	t.Run("grant isgranted error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		eng.SkillRegistry.SetDeps(eng.PermissionManager, eng.OrgManager, eng.AuditLogger, eng.WorkspaceManager, nil)
		_, err := db.DB.Exec("DROP TABLE agent_skills")
		require.NoError(t, err)
		require.Error(t, eng.SkillRegistry.Grant(ctx, "t", "skill", "caller"))
	})

	t.Run("grant write error", func(t *testing.T) {
		eng, sr := ccSkillEnv(t)
		ceo := ccCreateAgent(t, eng.DB, eng.CorpID(), "GW-CEO", "CEO", "CEO")
		target := ccCreateAgent(t, eng.DB, eng.CorpID(), "GW-TGT", "R", "IC")
		sk := &repository.Skill{CorpID: eng.CorpID(), Name: "gw-skill", Source: "workspace", Enabled: true, FilePath: "/x"}
		require.NoError(t, sr.repo.UpsertSkill(ctx, sk))
		require.NoError(t, sr.repo.GrantAgentSkill(ctx, ceo.ID, sk.ID, "system"))
		_, err := eng.DB.Exec(`CREATE TRIGGER block_grant BEFORE INSERT ON agent_skills
			BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
		require.NoError(t, err)
		err = sr.Grant(ctx, target.ID, "gw-skill", ceo.ID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "write agent_skills")
	})

	t.Run("scope helper errors", func(t *testing.T) {
		eng, sr := ccSkillEnv(t)
		ceo := ccCreateAgent(t, eng.DB, eng.CorpID(), "SC-CEO", "CEO", "CEO")
		vp := ccCreateAgent(t, eng.DB, eng.CorpID(), "SC-VP", "VP", "VP")
		ic := ccCreateAgent(t, eng.DB, eng.CorpID(), "SC-IC", "R", "IC")

		err := sr.checkGrantScope(ctx, "ghost-caller", "x")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "get caller")

		err = sr.checkGrantScope(ctx, vp.ID, "ghost-target")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "get target")

		_, err = eng.DB.Exec("DROP TABLE agents")
		require.NoError(t, err)
		err = sr.checkGrantScope(ctx, ceo.ID, "x")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "get caller")

		_ = ic
	})

	t.Run("grant scope level default", func(t *testing.T) {
		eng, sr := ccSkillEnv(t)
		ic := ccCreateAgent(t, eng.DB, eng.CorpID(), "LVL-IC", "R", "IC")
		err := sr.checkGrantScope(ctx, ic.ID, "x")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cannot grant skills")
	})

	t.Run("promote write error", func(t *testing.T) {
		eng, sr := ccSkillEnv(t)
		ceo := ccCreateAgent(t, eng.DB, eng.CorpID(), "PW-CEO", "CEO", "CEO")
		sk := &repository.Skill{CorpID: eng.CorpID(), Name: "pw-skill", Source: "workspace", Enabled: true, FilePath: "/x"}
		require.NoError(t, sr.repo.UpsertSkill(ctx, sk))
		_, err := eng.DB.Exec("DROP TABLE skill_role_defaults")
		require.NoError(t, err)
		require.Error(t, sr.Promote(ctx, "pw-skill", agent.LevelIC, ceo.ID))
	})

	t.Run("read content file read error", func(t *testing.T) {
		eng, sr := ccSkillEnv(t)
		dir := t.TempDir()
		locked := filepath.Join(dir, "locked.md")
		require.NoError(t, os.WriteFile(locked, []byte("x"), 0o0000))
		sk := &repository.Skill{CorpID: eng.CorpID(), Name: "locked-skill", Source: "workspace", FilePath: locked, Enabled: true}
		require.NoError(t, sr.repo.UpsertSkill(ctx, sk))
		if _, err := os.ReadFile(locked); err == nil {
			t.Skip("running as root: permission checks ineffective")
		}
		_, err := sr.ReadContent(ctx, "locked-skill", "")
		require.Error(t, err)
	})

	t.Run("read content subpath missing file", func(t *testing.T) {
		eng, sr := ccSkillEnv(t)
		dir := t.TempDir()
		pack := filepath.Join(dir, "pack2")
		require.NoError(t, os.MkdirAll(pack, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(pack, "SKILL.md"), []byte("b"), 0o644))
		sk := &repository.Skill{CorpID: eng.CorpID(), Name: "pack2-skill", Source: "workspace", FilePath: pack, Enabled: true}
		require.NoError(t, sr.repo.UpsertSkill(ctx, sk))
		_, err := sr.ReadContent(ctx, "pack2-skill", "missing.txt")
		require.Error(t, err)
	})

	t.Run("ispathinside exact match", func(t *testing.T) {
		assert.True(t, isPathInside("/a/b", "/a/b"))
		assert.False(t, isPathInside("/a/bb", "/a/b"))
	})

	t.Run("auditSkill nil audit does not panic", func(t *testing.T) {
		db := ccOpenDB(t)
		// No SetDeps → audit stays nil.
		sr := NewSkillRegistry(repository.NewSkillRegistryRepo(db.DB))
		sr.auditSkill(ctx, "a", "action", "skill", "reason") // must not panic
	})
}

// --- skill_migration.go error branches -------------------------------------------------------

func TestCcSkillMigration_ErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("sync failure warns", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		// SkillRegistry has no deps → Sync error → warn + return.
		eng.syncSkillRegistry(ctx, "c")
	})

	t.Run("clear grants failure warns", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, _ := eng.CorpManager.CreateCorp(ctx, "ClearErr", "m")
		eng.OrgManager.SetCorpID(corp.ID)
		eng.SkillRegistry.SetDeps(eng.PermissionManager, eng.OrgManager, eng.AuditLogger, eng.WorkspaceManager, nil)
		_, err := db.DB.Exec("DROP TABLE agent_skills")
		require.NoError(t, err)
		eng.syncSkillRegistry(ctx, corp.ID) // warn + return, no panic
	})

	t.Run("external skill grant failure warns", func(t *testing.T) {
		eng, _ := ccSkillEnv(t)
		ag := &repository.Agent{
			CorpID: eng.CorpID(), Name: "ExtSkill", Role: "R", Level: "IC",
			Provider: "m", Model: "x",
			Config: `{"external_skills":["ghost-external-skill"]}`,
			Status: "idle",
		}
		require.NoError(t, repository.NewAgentRepo(eng.DB).Create(ctx, ag))
		// The ghost external skill fails to resolve; failure is logged only.
		ag2, err := eng.OrgManager.GetAgent(ctx, ag.ID)
		require.NoError(t, err)
		eng.authorizeAgentSourceSkills(ctx, ag2, slog.New(slog.NewTextHandler(io.Discard, nil)))
	})
}

// --- sandbox.go / sandbox_enforcer.go remaining ----------------------------------------------

func TestCcSandbox_RemainingErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("init agent policy command policy errors", func(t *testing.T) {
		db := ccOpenDB(t)
		sm := NewSandboxManager(repository.NewSandboxPolicyRepo(db.DB), NewEventBus())
		// First call creates default zones successfully, then the command
		// policy read fails once the table is gone.
		require.NoError(t, sm.InitAgentPolicy(ctx, "s10", agent.LevelIC, "/ws", "/corp"))
		_, err := db.DB.Exec("DROP TABLE command_policies")
		require.NoError(t, err)
		err = sm.InitAgentPolicy(ctx, "s11", agent.LevelIC, "/ws", "/corp")
		require.Error(t, err)
	})

	t.Run("upsert command policy error", func(t *testing.T) {
		db := ccOpenDB(t)
		sm := NewSandboxManager(repository.NewSandboxPolicyRepo(db.DB), NewEventBus())
		_, err := db.DB.Exec("DROP TABLE command_policies")
		require.NoError(t, err)
		err = sm.InitAgentPolicy(ctx, "s12", agent.LevelIC, "/ws", "/corp")
		require.Error(t, err)
	})

	t.Run("zone mutations repo errors", func(t *testing.T) {
		db := ccOpenDB(t)
		sm := NewSandboxManager(repository.NewSandboxPolicyRepo(db.DB), NewEventBus())
		_, err := db.DB.Exec("DROP TABLE sandbox_zones")
		require.NoError(t, err)
		require.Error(t, sm.AddTrustedZone(ctx, "s", "/p", ZoneRead, true, "d"))
	})

	t.Run("remove and update policy errors", func(t *testing.T) {
		db := ccOpenDB(t)
		sm := NewSandboxManager(repository.NewSandboxPolicyRepo(db.DB), NewEventBus())
		require.NoError(t, sm.InitAgentPolicy(ctx, "s13", agent.LevelIC, "/ws", ""))
		_, err := db.DB.Exec("DROP TABLE command_policies")
		require.NoError(t, err)
		require.Error(t, sm.UpdateCommandPolicy(ctx, &repository.CommandPolicy{AgentID: "s13"}))

		_, err = db.DB.Exec("DROP TABLE sandbox_zones")
		require.NoError(t, err)
		require.Error(t, sm.RemoveTrustedZone(ctx, "s13", "z"))
	})

	t.Run("load cache command policy error", func(t *testing.T) {
		db := ccOpenDB(t)
		sm := NewSandboxManager(repository.NewSandboxPolicyRepo(db.DB), NewEventBus())
		require.NoError(t, sm.InitAgentPolicy(ctx, "s14", agent.LevelIC, "/ws", ""))
		_, err := db.DB.Exec("DROP TABLE command_policies")
		require.NoError(t, err)
		// Cold-cache agent: loadCache hits the broken table and returns nil.
		res := sm.Evaluate(ctx, SandboxRequest{AgentID: "s14-cold", Operation: OpCommand, Command: "ls"})
		assert.Equal(t, SandboxDeny, res.Decision)
	})

	t.Run("moderate disabled deny", func(t *testing.T) {
		sm := ccNewSandboxMgr(t)
		ws := t.TempDir()
		require.NoError(t, sm.InitAgentPolicy(ctx, "s15", agent.LevelIC, ws, ""))
		pol, _ := sm.GetCommandPolicy(ctx, "s15")
		pol.AllowModerate = false
		require.NoError(t, sm.UpdateCommandPolicy(ctx, pol))
		res := sm.Evaluate(ctx, SandboxRequest{AgentID: "s15", Operation: OpCommand, Command: "mkdir newdir"})
		assert.Equal(t, SandboxDeny, res.Decision)
		assert.Contains(t, res.Reason, "moderate commands disabled")
	})

	t.Run("aggregateRisk all-unknown", func(t *testing.T) {
		assert.Equal(t, RiskUnknown, aggregateRisk([]CommandRisk{RiskUnknown, RiskUnknown}))
	})

	t.Run("audit path with nil audit logger", func(t *testing.T) {
		sm, ws := ccEnforcerEnv(t)
		pol, _ := sm.GetCommandPolicy(ctx, "enforcer-agent")
		pol.AllowDangerous = true
		require.NoError(t, sm.UpdateCommandPolicy(ctx, pol))
		e := NewSandboxEnforcer(sm, "enforcer-agent", ws, nil, ReadDeny, nil, "Agent", config.PermissionModeOpen)
		reason, audited := e.EvaluateTool(ctx, "Bash", map[string]any{"command": "rm -rf build"})
		assert.Empty(t, reason)
		assert.True(t, audited)
	})

	t.Run("writeMemory healthy path", func(t *testing.T) {
		sm, ws := ccEnforcerEnv(t)
		approval := NewToolApprovalManager(NewEventBus())
		e := NewSandboxEnforcer(sm, "enforcer-agent", ws, nil, ReadDeny, approval, "Agent", config.PermissionModeRestricted)
		err := e.WriteMemoryForTest(ctx, SandboxRequest{Operation: OpFileWrite, Path: "/tmp/zz.txt"}, ScopeOutOfBounds, "", "k9", true)
		assert.NoError(t, err)
	})
}

// --- phase_evaluator.go remaining ------------------------------------------------------------

func TestCcPhaseEvaluator_RemainingBranches(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()

	// A single-rule evaluator avoids the transition → system message →
	// onMessage → transition recursion that a full rule set would enter when
	// enteredAt is backdated.
	oneRule := []PhaseTransitionRule{{
		From: repository.RoomPhasePlanning, To: repository.RoomPhaseExecution,
		MinMessages: 1, MinDuration: time.Minute, MaxDuration: 2 * time.Minute,
	}}
	pe := NewPhaseEvaluator(eng.ChatRoomManager, eng.TaskManager, eng.roomRepo, eng.EventBus, oneRule)
	pe.Start(ctx)
	t.Cleanup(pe.Stop)

	// Empty roomID ignored.
	pe.onTaskCompleted(Event{Data: map[string]string{"room_id": ""}})
	pe.onPhaseChanged(Event{})

	// Task with empty RoomID resolved to "" → return.
	ceo := ccCreateAgent(t, eng.DB, corp.ID, "PE-T", "R", "IC")
	task, err := eng.TaskManager.CreateTask(ctx, "pe-t", "d", ceo.ID, 1, "")
	require.NoError(t, err)
	pe.onTaskCompleted(Event{Data: map[string]string{"task_id": task.ID}})

	// Unknown room in evaluateRoom → silent return.
	pe.evaluateRoom(ctx, "ghost-room")

	// maxDuration forced transition: backdate enteredAt beyond MaxDuration.
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "pe-max", "p", "human")
	require.NoError(t, err)
	pe.mu.Lock()
	pe.rooms[room.ID] = &roomPhaseState{enteredAt: time.Now().Add(-time.Hour), messageCount: 0}
	pe.mu.Unlock()
	pe.evaluateRoom(ctx, room.ID)
	phase, err := eng.ChatRoomManager.GetRoomPhase(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhaseExecution, phase, "MaxDuration must force the transition")

	// An invalid target transition (planning → review) logs and swallows the error.
	room2, err := eng.ChatRoomManager.CreateRoom(ctx, "pe-invalid", "p", "human")
	require.NoError(t, err)
	pe.mu.Lock()
	pe.rooms[room2.ID] = &roomPhaseState{enteredAt: time.Now().Add(-time.Hour), messageCount: 5, consensusHits: 1}
	pe.mu.Unlock()
	oneRule[0].To = repository.RoomPhaseReview // invalid: planning → review
	pe.evaluateRoom(ctx, room2.ID)
	phase2, err := eng.ChatRoomManager.GetRoomPhase(ctx, room2.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhasePlanning, phase2, "invalid transition must be rejected")
	oneRule[0].To = repository.RoomPhaseExecution

	// ensureRoomState with a failing task list.
	db2 := ccOpenDB(t)
	eng2 := ccNewEngineOn(t, db2)
	eng2.SetCorpID("cc-corp")
	eng2.InitManagers()
	_, err = db2.DB.Exec("DROP TABLE tasks")
	require.NoError(t, err)
	pe2 := NewPhaseEvaluator(eng2.ChatRoomManager, eng2.TaskManager, eng2.roomRepo, eng2.EventBus, DefaultPhaseRules())
	pe2.mu.Lock()
	st := pe2.ensureRoomState("r")
	pe2.mu.Unlock()
	require.NotNil(t, st)
}

// --- onboarding.go remaining ---------------------------------------------------------------------

func TestCcOnboarder_RemainingBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("llm greeting path", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		inviter := ccCreateAgent(t, eng.DB, corp.ID, "LLMGreeter", "R", "IC")
		newbie := ccCreateAgent(t, eng.DB, corp.ID, "LLMNewbie", "Backend", "IC")
		ccRegisterRuntime(t, eng, newbie, &ccMockProvider{resp: "Hey team, excited to join!"})
		ccRegisterRuntime(t, eng, inviter, &ccMockProvider{resp: "hi"})

		room, err := eng.ChatRoomManager.CreateRoom(ctx, "llm-greet", "p", "human")
		require.NoError(t, err)
		require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, newbie.ID))
		require.NoError(t, eng.SocialGraph.RecordInteraction(ctx, inviter.ID, newbie.ID, "INVITED"))
		eng.TopicTracker.SetTopic(room.ID, "golang backend", []string{"golang", "backend"})

		res, err := eng.Onboarder.Onboard(ctx, room.ID, newbie.ID, inviter.ID)
		require.NoError(t, err)
		assert.True(t, res.GreetingSent)

		msgs, _ := eng.ChatRoomManager.GetMessages(ctx, room.ID, 20)
		found := false
		for _, m := range msgs {
			if m.SenderID == newbie.ID && m.Content == "Hey team, excited to join!" {
				found = true
			}
		}
		assert.True(t, found, "LLM greeting should be posted verbatim")
	})

	t.Run("social edge and context failures warn", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		db := eng.DB
		newbie := ccCreateAgent(t, db, corp.ID, "EdgeNewbie", "R", "IC")
		ccRegisterRuntime(t, eng, newbie, &ccMockProvider{resp: "x"})
		room, err := eng.ChatRoomManager.CreateRoom(ctx, "edge-room", "p", "human")
		require.NoError(t, err)
		require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, newbie.ID))

		// Broken social graph: inviter edges fail (warn), onboarding continues.
		_, err = db.Exec("DROP TABLE social_edges")
		require.NoError(t, err)
		res, err := eng.Onboarder.Onboard(ctx, room.ID, newbie.ID, "some-inviter")
		require.NoError(t, err)
		assert.Equal(t, 0, res.SocialEdges)
	})

	t.Run("load context and greeting registry misses", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		newbie := ccCreateAgent(t, eng.DB, corp.ID, "MissNewbie", "R", "IC")
		// Not registered in the runtime registry → greeting no-ops.
		room, err := eng.ChatRoomManager.CreateRoom(ctx, "miss-room", "p", "human")
		require.NoError(t, err)
		res, err := eng.Onboarder.Onboard(ctx, room.ID, newbie.ID, "")
		require.NoError(t, err)
		assert.False(t, res.GreetingSent)

		// loadContext on a ghost room errors → 0 messages.
		n := eng.Onboarder.loadContext(ctx, "ghost-room", newbie.ID)
		assert.Equal(t, 0, n)

		// syncTopic with unknown agent → 0.
		assert.Equal(t, 0.0, eng.Onboarder.syncTopic("r", "ghost"))
	})
}

// --- task_orchestrator.go remaining ---------------------------------------------------------------

func TestCcTaskOrchestrator_RemainingBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("decompose guards", func(t *testing.T) {
		to, eng, corp := ccNewOrchestrator(t, DefaultOrchestrationConfig())
		ceo := ccCreateAgent(t, eng.DB, corp.ID, "DG-CEO", "CEO", "CEO")
		ccRegisterRuntime(t, eng, ceo, &ccMockProvider{resp: "ok"})
		ic := ccCreateAgent(t, eng.DB, corp.ID, "DG-IC", "R", "IC")
		ccRegisterRuntime(t, eng, ic, &ccMockProvider{resp: "ok"})

		// CEO not in registry.
		to.decomposeTask(ctx, &OrchestrationState{TaskID: "t1", CEOID: "ghost-ceo", Assignees: map[string]string{}})

		// Task not found.
		to.decomposeTask(ctx, &OrchestrationState{TaskID: "ghost-task", CEOID: ceo.ID, Assignees: map[string]string{}})

		// CEO Chat fails (provider error), flow continues to subtask listing.
		room, err := eng.ChatRoomManager.CreateRoom(ctx, "dg-room", "p", "human")
		require.NoError(t, err)
		parent, err := eng.TaskManager.CreateTask(ctx, "dg-parent", "d", ceo.ID, 1, room.ID)
		require.NoError(t, err)
		failProv := &ccMockProvider{err: assert.AnError}
		rt := agent.NewRuntime(agent.Profile{ID: ceo.ID, Name: "DG-CEO", Role: "CEO", Level: agent.LevelCEO}, failProv, nil)
		eng.AgentRegistry.Unregister(ceo.ID)
		require.NoError(t, eng.AgentRegistry.Register(rt))
		to.decomposeTask(ctx, &OrchestrationState{TaskID: parent.ID, CEOID: ceo.ID, Assignees: map[string]string{}})
	})

	t.Run("assemble and assign guards", func(t *testing.T) {
		to, eng, corp := ccNewOrchestrator(t, DefaultOrchestrationConfig())
		ceo := ccCreateAgent(t, eng.DB, corp.ID, "AG-CEO", "CEO", "CEO")
		ccRegisterRuntime(t, eng, ceo, &ccMockProvider{resp: "ok"})

		// Ghost room: JoinRoom warns during team assembly.
		st := &OrchestrationState{TaskID: "t", RoomID: "ghost-room", CEOID: ceo.ID, Assignees: map[string]string{}}
		to.mu.Lock()
		to.states["t"] = st
		to.mu.Unlock()
		to.assembleTeam(ctx, st)

		// No non-CEO agents available.
		eng.AgentRegistry.Unregister(ceo.ID)
		st2 := &OrchestrationState{TaskID: "t2", RoomID: "", CEOID: "x", Subtasks: []string{"s"}, Assignees: map[string]string{}}
		to.mu.Lock()
		to.states["t2"] = st2
		to.mu.Unlock()
		to.assignSubtasks(ctx, st2)

		// AssignTask failure for a ghost subtask.
		ic := ccCreateAgent(t, eng.DB, corp.ID, "AG-IC", "R", "IC")
		ccRegisterRuntime(t, eng, ic, &ccMockProvider{resp: "ok"})
		st3 := &OrchestrationState{TaskID: "t3", RoomID: "", CEOID: ceo.ID, Subtasks: []string{"ghost-sub"}, Assignees: map[string]string{}}
		to.mu.Lock()
		to.states["t3"] = st3
		to.mu.Unlock()
		to.assignSubtasks(ctx, st3)
		assert.Equal(t, StageExecuting, st3.Stage)
	})

	t.Run("subtask completed with unorchestrated parent", func(t *testing.T) {
		to, eng, corp := ccNewOrchestrator(t, DefaultOrchestrationConfig())
		ceo := ccCreateAgent(t, eng.DB, corp.ID, "UC-CEO", "CEO", "CEO")
		parent, err := eng.TaskManager.CreateTask(ctx, "uc-parent", "d", ceo.ID, 1, "")
		require.NoError(t, err)
		sub, err := eng.TaskManager.CreateSubtask(ctx, parent.ID, "uc-sub", "d", ceo.ID, 0)
		require.NoError(t, err)
		// No state registered for the parent → early return.
		to.onSubtaskCompleted(Event{Data: map[string]string{"task_id": sub.ID}})

		// Parent already completed → the event's UpdateTaskStatus fails.
		require.NoError(t, eng.TaskManager.AssignTask(ctx, sub.ID, ceo.ID))
		require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, sub.ID, repository.TaskStatusInProgress))
		require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, sub.ID, repository.TaskStatusCompleted))
		require.NoError(t, eng.TaskManager.AssignTask(ctx, parent.ID, ceo.ID))
		require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, parent.ID, repository.TaskStatusInProgress))
		require.NoError(t, eng.TaskManager.UpdateTaskStatus(ctx, parent.ID, repository.TaskStatusCompleted))
		st := &OrchestrationState{TaskID: parent.ID, RoomID: "", CEOID: ceo.ID, Assignees: map[string]string{}}
		to.mu.Lock()
		to.states[parent.ID] = st
		to.mu.Unlock()
		to.onSubtaskCompleted(Event{Data: map[string]string{"task_id": sub.ID}})
	})

	t.Run("onTaskCreated join failure", func(t *testing.T) {
		to, eng, corp := ccNewOrchestrator(t, OrchestrationConfig{})
		ceo := ccCreateAgent(t, eng.DB, corp.ID, "JF-CEO", "CEO", "CEO")
		ccRegisterRuntime(t, eng, ceo, &ccMockProvider{resp: "ok"})
		parent, err := eng.TaskManager.CreateTask(ctx, "jf-parent", "d", ceo.ID, 1, "ghost-room")
		require.NoError(t, err)
		to.onTaskCreated(Event{Data: parent})
		st, err := to.GetState(parent.ID)
		require.NoError(t, err)
		assert.Equal(t, StageDecomposing, st.Stage)
	})
}

// --- engine.go remaining ---------------------------------------------------------------------------

func TestCcEngine_RemainingBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("ensure corp log dir failure warns", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		reg, _ := newCapturingRegistry(t, "claude", repository.NewProviderConfigRepo(db.DB))
		eng.ProviderRegistry = reg
		bad := &repository.Corp{Name: "LogBlockCorp", Mission: "m"}
		require.NoError(t, eng.CorpManager.CreateCorpRecord(ctx, bad))
		// LadyM must still boot: keep the corp dir, but replace the auto-created
		// logs/ subdirectory with a file so EnsureCorpLogDir fails.
		corpDir := config.CorpDir(bad.Name)
		logsDir := filepath.Join(corpDir, "logs")
		require.NoError(t, os.RemoveAll(logsDir))
		require.NoError(t, os.WriteFile(logsDir, []byte("x"), 0o644))
		require.NoError(t, eng.StartWithCorpID(ctx, bad.ID))
		t.Cleanup(func() { eng.Stop() })
		assert.Nil(t, eng.logFile)
	})

	t.Run("bad agent boot continues startup", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		reg, _ := newCapturingRegistry(t, "claude", repository.NewProviderConfigRepo(db.DB))
		eng.ProviderRegistry = reg
		corp, err := eng.CorpManager.CreateCorp(ctx, "MixedBoot", "m")
		require.NoError(t, err)
		bad := &repository.Agent{CorpID: corp.ID, Name: "Bad", Role: "R", Level: "IC",
			Provider: "no-such-provider", Model: "x", Config: "{}", Status: "idle"}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, bad))
		good := &repository.Agent{CorpID: corp.ID, Name: "Good", Role: "R", Level: "IC",
			Provider: "claude", Model: "x", Config: "{}", Status: "idle"}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, good))

		require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
		t.Cleanup(func() { eng.Stop() })
		_, ok := eng.AgentRegistry.Get(good.ID)
		assert.True(t, ok)
		_, ok = eng.AgentRegistry.Get(bad.ID)
		assert.False(t, ok)
	})

	t.Run("sandbox init failure warns during boot", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		reg, _ := newCapturingRegistry(t, "claude", repository.NewProviderConfigRepo(db.DB))
		eng.ProviderRegistry = reg
		corp, err := eng.CorpManager.CreateCorp(ctx, "SbxBoot", "m")
		require.NoError(t, err)
		ag := &repository.Agent{CorpID: corp.ID, Name: "S", Role: "R", Level: "IC",
			Provider: "claude", Model: "x", Config: "{}", Status: "idle"}
		require.NoError(t, repository.NewAgentRepo(db.DB).Create(ctx, ag))

		// Broken sandbox repo: InitAgentPolicy fails → warn → boot continues.
		brokenDB, err := storage.OpenMemory()
		require.NoError(t, err)
		require.NoError(t, storage.Migrate(brokenDB.DB))
		require.NoError(t, brokenDB.Close())
		eng.SandboxManager = NewSandboxManager(repository.NewSandboxPolicyRepo(brokenDB.DB), eng.EventBus)

		require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
		t.Cleanup(func() { eng.Stop() })
		_, ok := eng.AgentRegistry.Get(ag.ID)
		assert.True(t, ok)
	})

	t.Run("getOrCreateContextAssembler default logger", func(t *testing.T) {
		db := ccOpenDB(t)
		bus := NewEventBus()
		eng := &Engine{
			logger:        nil, // forces slog.Default branch
			agentRepo:     repository.NewAgentRepo(db.DB),
			AgentRegistry: NewAgentRegistry(),
			ChatRoomManager: NewChatRoomManager(
				repository.NewRoomRepo(db.DB), repository.NewMessageRepo(db.DB),
				repository.NewAgentRepo(db.DB), bus, "c"),
			Config: &config.Config{},
		}
		eng.Config.Features.ContextAssemblerEnabled = true
		eng.Config.Features.ContextMemoryEnabled = true
		eng.Config.Features.ContextBudgetTotal = 0 // MaxInt32 budget branch

		a := eng.getOrCreateContextAssembler(7)
		require.NotNil(t, a)
		assert.Same(t, a, eng.getOrCreateContextAssembler(7))
	})

	t.Run("retry agent cannot start scheduler", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		ag := ccCreateAgent(t, eng.DB, corp.ID, "RZ", "R", "IC")
		ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "x"})
		room, err := eng.ChatRoomManager.CreateRoom(ctx, "rz", "p", "human")
		require.NoError(t, err)
		_, err = eng.ChatRoomManager.SendMessage(ctx, room.ID, "human", "trigger", repository.MessageTypeText)
		require.NoError(t, err)
		// Orchestration room with a broken config: scheduler start fails.
		require.NoError(t, eng.roomRepo.UpdateOrchestration(ctx, room.ID, string(ModeSequential), "not-json"))
		_, _, err = eng.RetryAgent(ctx, room.ID, ag.ID, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "start scheduler for retry")
	})

	t.Run("retry agent legacy room scheduler", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		ag := ccCreateAgent(t, eng.DB, corp.ID, "RL", "R", "IC")
		ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "x"})
		room, err := eng.ChatRoomManager.CreateRoom(ctx, "rl", "p", "human")
		require.NoError(t, err)
		_, err = eng.ChatRoomManager.SendMessage(ctx, room.ID, "human", "hello", repository.MessageTypeText)
		require.NoError(t, err)
		eng.StartConversation(ctx, room.ID, eng.ConversationConfigFromSettings())
		newID, triggerID, err := eng.RetryAgent(ctx, room.ID, ag.ID, "")
		if err == nil {
			assert.NotEmpty(t, newID)
			assert.NotEmpty(t, triggerID)
		} else {
			// RoomScheduler is not retry-capable → explicit error is fine too.
			assert.Contains(t, err.Error(), "retry-capable")
		}
		eng.StopConversation(room.ID)
	})

	t.Run("fire and reboot error branches", func(t *testing.T) {
		eng, corp, _ := ccReadyEngine(t)
		// Fire a ghost: OrgManager.FireAgent errors first.
		err := eng.FireAndShutdown(ctx, "ghost-agent")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "fire agent")

		// Reboot an agent that exists in the DB but is not registered.
		ag := ccCreateAgent(t, eng.DB, corp.ID, "Unreg", "R", "IC")
		err = eng.RebootAgent(ctx, ag.ID)
		require.Error(t, err) // bootAgent fails without a provider factory
		assert.Contains(t, err.Error(), "create provider")
	})

	t.Run("auto group chat nil manager and ghost join", func(t *testing.T) {
		e := &Engine{}
		_, err := e.StartAutoGroupChat(ctx, "n", "p", []string{"a"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "chat room manager not initialized")

		eng, _, _ := ccReadyEngine(t)
		t.Cleanup(func() { eng.Stop() })
		room, err := eng.StartAutoGroupChat(ctx, "ghost-join", "p", []string{"ghost-agent"})
		require.NoError(t, err)
		assert.True(t, eng.IsSchedulerRunning(room.ID))
	})

	t.Run("group chat ghost join logs", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		t.Cleanup(func() { eng.Stop() })
		room, err := eng.StartGroupChat(ctx, "ghost-join-2", "p", []string{"ghost-agent"})
		require.NoError(t, err)
		assert.True(t, eng.IsSchedulerRunning(room.ID))
	})

	t.Run("start orchestration parse mode error", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		room, err := eng.ChatRoomManager.CreateRoom(ctx, "pm-err", "p", "human")
		require.NoError(t, err)
		require.NoError(t, eng.roomRepo.UpdateOrchestration(ctx, room.ID, "bogus", ""))
		err = eng.startOrchestration(ctx, room.ID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parse mode")
	})

	t.Run("orchestration empty concurrent room capacity", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		room, err := eng.ChatRoomManager.CreateRoom(ctx, "cap-room", "p", "human")
		require.NoError(t, err)
		require.NoError(t, eng.roomRepo.UpdateOrchestration(ctx, room.ID, string(ModeConcurrent), "{}"))
		require.NoError(t, eng.startOrchestration(ctx, room.ID))
		assert.True(t, eng.IsSchedulerRunning(room.ID))
	})

	t.Run("update ai settings stream error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		eng.SetCorpID("cc-corp")
		require.NoError(t, db.Close())
		err := eng.UpdateAISettings(ctx, AISettings{})
		require.Error(t, err)
	})

	t.Run("reload memory engine replace error", func(t *testing.T) {
		db := ccOpenDB(t)
		eng := ccNewEngineOn(t, db)
		corp, err := eng.CorpManager.CreateCorp(ctx, "ReplaceErr", "m")
		require.NoError(t, err)
		require.NoError(t, eng.ReloadMemoryEngine(ctx, corp.ID))
		require.NoError(t, db.Close())
		err = eng.ReloadMemoryEngine(ctx, corp.ID)
		require.Error(t, err)
	})
}

// --- tools.go remaining -----------------------------------------------------------------------------

func TestCcTools_RemainingErrorBranches(t *testing.T) {
	ctx := context.Background()

	t.Run("create room failure", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		tools := CreateChatRoomTools("someone", eng.ChatRoomManager, eng.AgentRegistry)
		ctxCancel, cancel := context.WithCancel(ctx)
		cancel()
		_, err := ccFindTool(t, tools, "create_room").Handler(ctxCancel, map[string]any{"name": "x"})
		require.Error(t, err)
	})

	t.Run("list rooms failure", func(t *testing.T) {
		eng, _, _ := ccReadyEngine(t)
		tools := CreateChatRoomTools("someone", eng.ChatRoomManager, eng.AgentRegistry)
		_, err := eng.DB.Exec("DROP TABLE chatrooms")
		require.NoError(t, err)
		_, err = ccFindTool(t, tools, "list_rooms").Handler(ctx, map[string]any{})
		require.Error(t, err)
	})
}

// --- workspace.go remaining -------------------------------------------------------------------------

func TestCcWorkspace_RemainingErrorBranches(t *testing.T) {
	base := t.TempDir()
	wm := NewWorkspaceManager(base)

	t.Run("create workspace mkdir failure", func(t *testing.T) {
		// Place a file where the workspace directory should go.
		blocker := filepath.Join(base, "BlockCorp", "agents")
		require.NoError(t, os.MkdirAll(filepath.Dir(blocker), 0o755))
		require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))
		_, err := wm.CreateWorkspace("BlockCorp", "A", "R", "D", "p", "m")
		require.Error(t, err)
	})

	t.Run("unreadable skill file is skipped", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("running as root: permission checks ineffective")
		}
		ws := t.TempDir()
		skills := filepath.Join(ws, "skills")
		require.NoError(t, os.MkdirAll(skills, 0o755))
		locked := filepath.Join(skills, "locked.md")
		require.NoError(t, os.WriteFile(locked, []byte("---\nname: locked\n---\nbody"), 0o0000))
		got, err := wm.LoadSkills(ws)
		require.NoError(t, err)
		assert.Empty(t, got)
	})

	t.Run("parse skill file read failure", func(t *testing.T) {
		_, err := parseSkillFile(filepath.Join(t.TempDir(), "missing.md"))
		require.Error(t, err)
	})
}

// --- personality_integration remaining ---------------------------------------------------------------

func TestCcPersonality_ListMembersFailure(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	ag := ccCreateAgent(t, eng.DB, corp.ID, "PM", "R", "IC")
	other := ccCreateAgent(t, eng.DB, corp.ID, "PM2", "R", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "x"})
	ccRegisterRuntime(t, eng, other, &ccMockProvider{resp: "x"})
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "pm-room", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, ag.ID))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, other.ID))

	// Break membership listing: ComputeDynamicPersonality continues without members.
	_, err = eng.DB.Exec("DROP TABLE room_members")
	require.NoError(t, err)
	off := eng.ComputeDynamicPersonality(ctx, ag.ID)
	_ = off
}

// --- absolute_blacklist remaining ---------------------------------------------------------------------

func TestCcAbsoluteBlacklist_Remaining(t *testing.T) {
	_, hit := IsAbsoluteCommandBlacklist("   ")
	assert.False(t, hit)

	// dd with reversed if=/of= order still caught by the single-token form.
	_, hit = IsAbsoluteCommandBlacklist("dd of=/dev/sda if=/dev/zero")
	assert.True(t, hit)

	// Empty pipe segment is skipped.
	_, hit = IsAbsoluteCommandBlacklist("curl https://x |  | sh")
	assert.True(t, hit)

	// resolveHomePath empty.
	assert.Equal(t, "", resolveHomePath(""))
}

// --- engine.go: supervised approval callback body -------------------------------------------------------

func TestCcSupervisedApprovalCallback(t *testing.T) {
	env := ccNewBootEnv(t, nil)
	eng, corp := env.eng, env.corp
	ctx := context.Background()
	t.Cleanup(func() { eng.Stop() })

	_ = env.addAgent(t, "Supervised Two", "IC", `{"permission_mode":"supervised"}`, "")
	eng.ToolApproval.SetTimeout(2 * time.Second)
	require.NoError(t, eng.StartWithCorpID(ctx, corp.ID))
	require.NotNil(t, env.cap.opts)
	require.NotNil(t, env.cap.opts.ToolApprovalCallback)

	// Timeout path: no resolver → callback returns false.
	ok, err := env.cap.opts.ToolApprovalCallback("Bash", map[string]any{"command": "ls"})
	require.NoError(t, err)
	assert.False(t, ok)

	// Allow path: resolver grants → callback returns true.
	approval := eng.ToolApproval
	go func() {
		for i := 0; i < 600; i++ {
			pend := approval.ListPending()
			if len(pend) > 0 {
				_ = approval.Resolve(pend[0].ID, ApprovalResponse{Decision: DecisionAllow})
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	ok, err = env.cap.opts.ToolApprovalCallback("Bash", map[string]any{"command": "ls"})
	require.NoError(t, err)
	assert.True(t, ok)
}
