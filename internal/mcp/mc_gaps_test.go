package mcp

// Targeted tests for error branches and small helpers that the main suites
// do not reach: failing task/memory/skill backends (closed DB or stub
// engine), python-tool guard branches, the rate limiter's unknown-category
// fallback, parseOrgLevel, and the onboarder side effect of invite_agent.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ─── rate limiter: unknown category falls back to default ───────────

func TestMcRateLimiter_UnknownCategoryFallsBackToDefault(t *testing.T) {
	rl := NewRateLimiter()
	for range 60 { // default bucket: 60/min
		require.True(t, rl.Allow("agent", "does-not-exist"))
	}
	assert.False(t, rl.Allow("agent", "does-not-exist"),
		"unknown categories must share the default bucket")
}

// ─── python tool: logger-present warning and missing uv manager ─────

func TestMcHandleRunPythonScript_GuardBranches(t *testing.T) {
	t.Run("whitelisted script without uv manager", func(t *testing.T) {
		s := mcBareServer() // engine non-nil but UvManager nil
		_, err := s.handleRunPythonScript(context.Background(), nil, map[string]any{
			"script_name": "fetch_url_text",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "uv manager not initialized")
	})

	t.Run("rejection logs when logger is wired", func(t *testing.T) {
		env := mcNewEnv(t) // NewServer wires s.logger
		_, err := env.server.handleRunPythonScript(context.Background(), nil, map[string]any{
			"script_name": "not_whitelisted",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not whitelisted")
	})
}

// ─── task tools: repo failure branches ──────────────────────────────

func TestMcTaskTools_RepoFailuresSurface(t *testing.T) {
	s := mcClosedTaskServer(t)
	sess := &Session{AgentID: "a"}

	_, err := mcCall(t, s, sess, "corpit_create_task",
		map[string]any{"title": "t", "room_id": "r"})
	require.Error(t, err, "create must fail on closed db")

	_, err = mcCall(t, s, sess, "corpit_create_subtask",
		map[string]any{"parent_task_id": "p", "title": "t"})
	require.Error(t, err, "subtask must fail on closed db")

	_, err = mcCall(t, s, sess, "corpit_update_task_status",
		map[string]any{"task_id": "t", "status": "blocked"})
	require.Error(t, err, "update must fail on closed db")

	_, err = mcCall(t, s, sess, "corpit_assign_task",
		map[string]any{"task_id": "t", "agent_id": "b"})
	require.Error(t, err, "assign must fail on closed db")

	_, err = mcCall(t, s, sess, "corpit_list_my_tasks", nil)
	require.Error(t, err, "list must fail on closed db")
}

// mcClosedTaskServer builds a Server whose TaskManager sits on a closed DB.
func mcClosedTaskServer(t *testing.T) *Server {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	require.NoError(t, db.Close())

	eng := &engine.Engine{
		TaskManager: engine.NewTaskManager(
			repository.NewTaskRepo(db.DB), repository.NewArtifactRepo(db.DB),
			nil, engine.NewEventBus(), "corp-task"),
	}
	return NewServer(eng)
}

// ─── memory tools: engine failure branches ──────────────────────────

// mcErrMemoryEngine is a MemoryEngine stub whose Store/Search always fail.
type mcErrMemoryEngine struct{}

func (mcErrMemoryEngine) Store(context.Context, *repository.Memory) (string, error) {
	return "", errors.New("store unavailable")
}

func (mcErrMemoryEngine) Search(context.Context, string, string, string, int) ([]memory.SearchResult, error) {
	return nil, errors.New("search unavailable")
}

func (mcErrMemoryEngine) SearchHierarchical(context.Context, string, string, string, string, string, int) ([]memory.SearchResult, error) {
	return nil, errors.New("search unavailable")
}

func (mcErrMemoryEngine) Delete(context.Context, string) error {
	return errors.New("delete unavailable")
}

func (mcErrMemoryEngine) Close() error { return nil }

func TestMcMemoryTools_EngineFailuresSurface(t *testing.T) {
	eng := &engine.Engine{
		MemoryManager: memory.NewManagerWithEngine(mcErrMemoryEngine{}, nil),
	}
	s := NewServer(eng)
	sess := &Session{AgentID: "a"}

	_, err := mcCall(t, s, sess, "corpit_store_memory", map[string]any{"content": "c"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "store unavailable")

	_, err = mcCall(t, s, sess, "corpit_search_memory", map[string]any{"query": "q"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "search unavailable")
}

// ─── agent tool: department lookup failure branch ───────────────────

func TestMcToolListColleagues_RepoFailureSurfaces(t *testing.T) {
	s := mcClosedDBServer(t) // OrgManager on a closed db
	_, err := mcCall(t, s, &Session{AgentID: "a"}, "corpit_list_colleagues",
		map[string]any{"department_type": "eng"})
	require.Error(t, err)
}

// ─── skill tools: guard and validation branches ─────────────────────

func TestMcSkillTools_GuardsAndValidation(t *testing.T) {
	t.Run("registry not initialized", func(t *testing.T) {
		s := mcBareServer() // engine set, SkillRegistry nil
		sess := &Session{AgentID: "a"}
		for _, tool := range []string{"corpit_skills_list", "corpit_skill_view", "corpit_grant_skill", "corpit_promote_skill"} {
			_, err := mcCall(t, s, sess, tool, map[string]any{})
			require.Error(t, err, "%s must fail without a registry", tool)
			assert.Contains(t, err.Error(), "skill registry not initialized")
		}
	})

	t.Run("required argument validation", func(t *testing.T) {
		env := mcNewEnv(t)
		sess := env.mcSession("CEO")

		_, err := mcCall(t, env.server, sess, "corpit_skill_view", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "name is required")

		_, err = mcCall(t, env.server, sess, "corpit_grant_skill", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "skill_name is required")

		_, err = mcCall(t, env.server, sess, "corpit_grant_skill",
			map[string]any{"skill_name": "s"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "target_agent_id is required")

		_, err = mcCall(t, env.server, sess, "corpit_promote_skill", map[string]any{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "skill_name is required")
	})

	t.Run("registry failures surface", func(t *testing.T) {
		s := mcClosedSkillServer(t)
		sess := &Session{AgentID: "a"}

		_, err := mcCall(t, s, sess, "corpit_skills_list", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "list granted skills")

		_, err = mcCall(t, s, sess, "corpit_skill_view", map[string]any{"name": "s"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "check skill authorization")

		_, err = mcCall(t, s, sess, "corpit_grant_skill",
			map[string]any{"skill_name": "s", "target_agent_id": "b"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "check caller skill ownership")
	})
}

// mcClosedSkillServer builds a Server whose SkillRegistry sits on a closed DB.
func mcClosedSkillServer(t *testing.T) *Server {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	require.NoError(t, db.Close())

	eng := &engine.Engine{
		SkillRegistry: engine.NewSkillRegistry(repository.NewSkillRegistryRepo(db.DB)),
	}
	return NewServer(eng)
}

// ─── parseOrgLevel ──────────────────────────────────────────────────

func TestMcParseOrgLevel(t *testing.T) {
	valid := map[string]bool{
		"CEO": true, "VP": true, "Manager": true, "IC": true,
		"Director": false, "ceo": false, "": false,
	}
	for in, wantOK := range valid {
		lvl, ok := parseOrgLevel(in)
		assert.Equal(t, wantOK, ok, "parseOrgLevel(%q)", in)
		if wantOK {
			assert.NotEmpty(t, lvl)
		} else {
			assert.Empty(t, lvl)
		}
	}
}

// ─── chat tool leftovers: phase validation + onboarder wiring ───────

func TestMcToolTransitionPhase_InvalidTransitionRejected(t *testing.T) {
	env := mcNewEnv(t)
	roomID := mcSetupRoom(t, env, "phase3", "CEO")
	// Fresh rooms start in "planning": planning → planning is not a valid
	// transition, so the manager error must surface through the tool.
	_, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_transition_phase",
		map[string]any{"room_id": roomID, "phase": "planning"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid phase transition")
}

func TestMcToolInviteAgent_RunsOnboarder(t *testing.T) {
	env := mcNewEnv(t)
	mcAutoApproveInvites(t, env)
	// Wire an onboarder with nil social graph / topic tracker: every step is
	// guarded, so Onboard completes without side effects.
	env.eng.Onboarder = engine.NewAgentOnboarder(
		env.eng.ChatRoomManager, nil, nil, env.eng.AgentRegistry,
		env.eng.MemoryManager, env.eng.EventBus)

	roomID := mcSetupRoom(t, env, "onboard-room", "CEO")
	res, err := mcCall(t, env.server, env.mcSession("CEO"), "corpit_invite_agent",
		map[string]any{"room_id": roomID, "agent_id": env.agents["IC1"].ID, "reason": "test reason"})
	require.NoError(t, err)
	assert.Equal(t, "invited", res["status"])

	// Give the async onboarding goroutine a moment; it must not panic and
	// the invite result must already be durable.
	time.Sleep(100 * time.Millisecond)
	members, err := env.eng.ChatRoomManager.ListMembers(context.Background(), roomID)
	require.NoError(t, err)
	found := false
	for _, m := range members {
		if m.AgentID == env.agents["IC1"].ID {
			found = true
		}
	}
	assert.True(t, found)
}
