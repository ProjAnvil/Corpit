package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// executeWorkCycle stability contract: a failed work attempt must land the
// task in blocked (never stuck in_progress), and a completion claim must
// pass the artifact gate before the task may be completed — missing
// deliverables divert the task to in_review instead.

func wcsStabilityEnv(t *testing.T) (*Engine, *repository.Corp) {
	t.Helper()
	eng, corp, _ := ccReadyEngine(t)
	return eng, corp
}

func TestExecuteWorkCycle_WorkError_TransitionsTaskToBlocked(t *testing.T) {
	eng, corp := wcsStabilityEnv(t)
	ctx := context.Background()

	ag := ccCreateAgent(t, eng.DB, corp.ID, "Wk", "SWE", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{err: errors.New("provider exploded")})

	task, err := eng.TaskManager.CreateTask(ctx, "T", "D", "human", 2, "")
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, ag.ID))
	// The scheduler works off an assigned-status snapshot, like pollAssignWork.
	task, err = eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)

	wcs := NewWorkCycleScheduler(eng, DefaultWorkCycleConfig())
	wcs.executeWorkCycle(ctx, ag.ID, task)

	got, err := eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusBlocked, got.Status,
		"a failed work attempt must land the task in blocked, not stuck in_progress")
}

func TestExecuteWorkCycle_MissingArtifacts_TransitionsToInReview(t *testing.T) {
	eng, corp := wcsStabilityEnv(t)
	ctx := context.Background()

	ag := ccCreateAgent(t, eng.DB, corp.ID, "Wk", "SWE", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "I totally finished it"})

	task, err := eng.TaskManager.CreateTaskWithArtifacts(ctx, "T", "D", "human", 2, "", []string{"deliver.txt"})
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, ag.ID))
	// The scheduler works off an assigned-status snapshot, like pollAssignWork.
	task, err = eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)

	wcs := NewWorkCycleScheduler(eng, DefaultWorkCycleConfig())
	wcs.executeWorkCycle(ctx, ag.ID, task)

	got, err := eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusInReview, got.Status,
		"a completion claim with missing deliverables must divert to in_review, not completed")
	assert.Nil(t, got.CompletedAt, "in_review must not stamp completed_at")

	// The rejection must be visible in the audit trail.
	found := false
	entries, err := repository.NewAuditLogRepo(eng.DB).ListByCorpID(ctx, corp.ID, nil, nil, nil, 100)
	require.NoError(t, err)
	for _, e := range entries {
		if e.Action == "task.artifact_missing" {
			found = true
		}
	}
	assert.True(t, found, "scheduler-side artifact rejection must be audited")
}

func TestExecuteWorkCycle_ArtifactsPresent_Completes(t *testing.T) {
	eng, corp := wcsStabilityEnv(t)
	ctx := context.Background()

	ag := ccCreateAgent(t, eng.DB, corp.ID, "Wk", "SWE", "IC")
	ccRegisterRuntime(t, eng, ag, &ccMockProvider{resp: "done"})

	scope, err := eng.ResolveAgentScopeDir(ctx, ag.ID)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(scope, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(scope, "deliver.txt"), []byte("x"), 0o644))

	task, err := eng.TaskManager.CreateTaskWithArtifacts(ctx, "T", "D", "human", 2, "", []string{"deliver.txt"})
	require.NoError(t, err)
	require.NoError(t, eng.TaskManager.AssignTask(ctx, task.ID, ag.ID))
	// The scheduler works off an assigned-status snapshot, like pollAssignWork.
	task, err = eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)

	wcs := NewWorkCycleScheduler(eng, DefaultWorkCycleConfig())
	wcs.executeWorkCycle(ctx, ag.ID, task)

	got, err := eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusInReview, got.Status,
		"deliverables check out, but the claim awaits review by the chain of command")
}

// ResolveAgentScopeDir resolves an agent's working directory the same way
// bootAgent does, for gates that run outside a provider session.

func TestResolveAgentScopeDir_UnknownAgentFails(t *testing.T) {
	eng, _ := wcsStabilityEnv(t)
	_, err := eng.ResolveAgentScopeDir(context.Background(), "no-such-agent")
	require.Error(t, err)
}

func TestResolveAgentScopeDir_RespectsAgentWorkspaceScope(t *testing.T) {
	eng, corp := wcsStabilityEnv(t)
	ctx := context.Background()

	scoped := ccCreateAgent(t, eng.DB, corp.ID, "Scoped", "SWE", "IC")
	scoped.Config = `{"workspace_scope":"src"}`
	require.NoError(t, repository.NewAgentRepo(eng.DB).Update(ctx, scoped))

	dir, err := eng.ResolveAgentScopeDir(ctx, scoped.ID)
	require.NoError(t, err)

	corpRoot := eng.WorkspaceManager.GetCorpWorkspacePath(corp.Name)
	realRoot, err := filepath.EvalSymlinks(corpRoot)
	if err != nil {
		require.NoError(t, err)
	}
	assert.NotEqual(t, realRoot, dir, "agent-level workspace_scope must narrow the scope dir")
	assert.True(t, strings.HasPrefix(dir, realRoot+string(filepath.Separator)),
		"narrowed scope %s must stay under the corp workspace %s", dir, realRoot)
}
