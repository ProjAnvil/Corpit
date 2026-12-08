package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupHarnessTest builds an Engine with only the harness dependencies
// (TaskManager + AuditLogger) wired, plus a real agent row (tasks.assigned_to
// has an FK into agents).
func setupHarnessTest(t *testing.T) (*engine.Engine, *repository.TaskRepo, *repository.AuditLogRepo, string, string, string) {
	t.Helper()
	db, corp := setupChatTestDB(t)
	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")
	taskRepo := repository.NewTaskRepo(db.DB)
	auditRepo := repository.NewAuditLogRepo(db.DB)
	eventBus := engine.NewEventBus()
	tm := engine.NewTaskManager(taskRepo, nil, nil, eventBus, corp.ID)
	al := engine.NewAuditLogger(auditRepo, corp.ID, eventBus)
	t.Cleanup(al.Stop)

	eng := &engine.Engine{TaskManager: tm, AuditLogger: al}
	scopeDir := t.TempDir()
	return eng, taskRepo, auditRepo, scopeDir, corp.ID, ag.ID
}

func listAudit(t *testing.T, repo *repository.AuditLogRepo, corpID string) []*repository.AuditLog {
	t.Helper()
	entries, err := repo.ListByCorpID(context.Background(), corpID, nil, nil, nil, 100)
	require.NoError(t, err)
	return entries
}

func TestValidateTaskArtifacts_BlocksWhenMissing(t *testing.T) {
	eng, taskRepo, auditRepo, scopeDir, corpID, agentID := setupHarnessTest(t)
	ctx := context.Background()

	task := &repository.Task{
		CorpID:            corpID,
		Title:             "写周报",
		AssignedTo:        agentID,
		ExpectedArtifacts: []string{"report.md"},
	}
	require.NoError(t, taskRepo.Create(ctx, task))

	reason := eng.ValidateTaskArtifacts(ctx, agentID, scopeDir)
	require.NotEmpty(t, reason)
	assert.Contains(t, reason, "写周报")
	assert.Contains(t, reason, "report.md")

	found := false
	for _, e := range listAudit(t, auditRepo, corpID) {
		if e.Action == "task.artifact_missing" {
			found = true
			assert.Contains(t, e.Detail, "report.md")
		}
	}
	assert.True(t, found, "task.artifact_missing audit entry must be written")
}

func TestValidateTaskArtifacts_AcceptsWhenPresent(t *testing.T) {
	eng, taskRepo, auditRepo, scopeDir, corpID, agentID := setupHarnessTest(t)
	ctx := context.Background()
	require.NoError(t, os.WriteFile(filepath.Join(scopeDir, "report.md"), []byte("ok"), 0o644))

	task := &repository.Task{
		CorpID:            corpID,
		Title:             "写周报",
		AssignedTo:        agentID,
		ExpectedArtifacts: []string{"report.md"},
	}
	require.NoError(t, taskRepo.Create(ctx, task))

	assert.Empty(t, eng.ValidateTaskArtifacts(ctx, agentID, scopeDir))

	verified := false
	for _, e := range listAudit(t, auditRepo, corpID) {
		if e.Action == "task.artifact_verified" {
			verified = true
		}
	}
	assert.True(t, verified, "task.artifact_verified audit entry must be written")
}

func TestValidateTaskArtifacts_OutOfScopeArtifactCountsAsMissing(t *testing.T) {
	eng, taskRepo, _, scopeDir, corpID, agentID := setupHarnessTest(t)
	ctx := context.Background()
	// The artifact exists — but outside the working scope.
	outside := filepath.Join(t.TempDir(), "outside.md")
	require.NoError(t, os.WriteFile(outside, []byte("x"), 0o644))

	task := &repository.Task{
		CorpID:            corpID,
		Title:             "越界交付",
		AssignedTo:        agentID,
		ExpectedArtifacts: []string{outside},
	}
	require.NoError(t, taskRepo.Create(ctx, task))

	reason := eng.ValidateTaskArtifacts(ctx, agentID, scopeDir)
	require.NotEmpty(t, reason, "deliverables outside the scope must not count as completion")
	assert.Contains(t, reason, "越界")

	task2 := &repository.Task{
		CorpID:            corpID,
		Title:             "相对越界",
		AssignedTo:        agentID,
		ExpectedArtifacts: []string{"../../etc/passwd"},
	}
	require.NoError(t, taskRepo.Create(ctx, task2))
	require.NotEmpty(t, eng.ValidateTaskArtifacts(ctx, agentID, scopeDir))
}

func TestValidateTaskArtifacts_NoTasksOrNoArtifacts_Passes(t *testing.T) {
	eng, taskRepo, _, scopeDir, corpID, agentID := setupHarnessTest(t)
	ctx := context.Background()

	// No tasks at all.
	assert.Empty(t, eng.ValidateTaskArtifacts(ctx, "ghost", scopeDir))

	// Task without expected artifacts is not validated.
	plain := &repository.Task{CorpID: corpID, Title: "普通任务", AssignedTo: agentID}
	require.NoError(t, taskRepo.Create(ctx, plain))
	assert.Empty(t, eng.ValidateTaskArtifacts(ctx, agentID, scopeDir))

	// Completed tasks with missing artifacts no longer block the stop.
	done := &repository.Task{
		CorpID:            corpID,
		Title:             "已完成",
		AssignedTo:        agentID,
		ExpectedArtifacts: []string{"gone.md"},
	}
	require.NoError(t, taskRepo.Create(ctx, done))
	require.NoError(t, taskRepo.UpdateStatus(ctx, done.ID, repository.TaskStatusCompleted))
	assert.Empty(t, eng.ValidateTaskArtifacts(ctx, agentID, scopeDir))
}

func TestObserveToolLanding_AuditsInScopeFlag(t *testing.T) {
	eng, _, auditRepo, scopeDir, corpID, agentID := setupHarnessTest(t)
	ctx := context.Background()

	// Relative path → resolves inside scope.
	eng.ObserveToolLanding(ctx, agentID, "Write", map[string]any{"file_path": "src/main.go"}, scopeDir)
	// Absolute path outside scope.
	eng.ObserveToolLanding(ctx, agentID, "Edit", map[string]any{"file_path": "/etc/hosts"}, scopeDir)
	// No path in input → ignored.
	eng.ObserveToolLanding(ctx, agentID, "Write", map[string]any{}, scopeDir)

	var inScope, outScope int
	for _, e := range listAudit(t, auditRepo, corpID) {
		if e.Action != "tool.landing" {
			continue
		}
		switch {
		case strings.Contains(e.Detail, `"in_scope":true`):
			inScope++
			assert.Contains(t, e.Detail, "src/main.go")
		case strings.Contains(e.Detail, `"in_scope":false`):
			outScope++
			assert.Contains(t, e.Detail, "/etc/hosts")
		}
	}
	assert.Equal(t, 1, inScope, "one in-scope landing")
	assert.Equal(t, 1, outScope, "one out-of-scope landing")
}

func TestWorkspaceConstraintText(t *testing.T) {
	eng := &engine.Engine{}
	text := eng.WorkspaceConstraintText(agent.LocaleZH, "/ws/acme/src", "/agents/bob/output")
	require.NotEmpty(t, strings.TrimSpace(text))
	assert.Contains(t, text, "/ws/acme/src")
	assert.Contains(t, text, "/agents/bob/output")
	assert.Contains(t, text, "压缩")
}
