package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TaskArtifactCheck is the per-task artifact gate the WorkCycleScheduler uses
// before writing "completed": the same trust-the-filesystem-not-self-reports
// rule as the Stop-hook validator, scoped to a single task.

func TestTaskArtifactCheck_EmptyWhenAllPresent(t *testing.T) {
	scope := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(scope, "report.md"), []byte("x"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(scope, "dist"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(scope, "dist", "app.js"), []byte("x"), 0o644))

	task := &repository.Task{ExpectedArtifacts: []string{"report.md", "dist/app.js"}}
	missing := engine.TaskArtifactCheck(scope, task.ExpectedArtifacts)
	assert.Empty(t, missing)
}

func TestTaskArtifactCheck_ReportsMissingFiles(t *testing.T) {
	scope := t.TempDir()
	task := &repository.Task{ExpectedArtifacts: []string{"report.md", "notes.txt"}}
	missing := engine.TaskArtifactCheck(scope, task.ExpectedArtifacts)
	assert.Len(t, missing, 2)
	assert.Contains(t, missing, "report.md")
	assert.Contains(t, missing, "notes.txt")
}

func TestTaskArtifactCheck_EscapingPathCountsAsMissing(t *testing.T) {
	scope := t.TempDir()
	// The escape target exists on disk, but outside the scope — it must
	// still count as undelivered.
	outer := filepath.Dir(scope)
	require.NoError(t, os.WriteFile(filepath.Join(outer, "secret.md"), []byte("x"), 0o644))

	task := &repository.Task{ExpectedArtifacts: []string{"../secret.md"}}
	missing := engine.TaskArtifactCheck(scope, task.ExpectedArtifacts)
	assert.NotEmpty(t, missing)
	assert.Contains(t, missing[0], "secret.md")
}

func TestTaskArtifactCheck_NoExpectedArtifactsPasses(t *testing.T) {
	scope := t.TempDir()
	task := &repository.Task{Title: "opaque work"}
	missing := engine.TaskArtifactCheck(scope, task.ExpectedArtifacts)
	assert.Empty(t, missing, "tasks without expected_artifacts are not artifact-gated")
}

// The Stop-hook validator must keep its behavior after the refactor onto
// TaskArtifactCheck.
func TestValidateTaskArtifacts_StillBlocksAfterRefactor(t *testing.T) {
	eng, taskRepo, _, scopeDir, corpID, agentID := setupHarnessTest(t)
	ctx := context.Background()

	task := &repository.Task{
		CorpID:            corpID,
		Title:             "Refactor guard",
		AssignedTo:        agentID,
		ExpectedArtifacts: []string{"out.txt"},
	}
	require.NoError(t, taskRepo.Create(ctx, task))

	reason := eng.ValidateTaskArtifacts(ctx, agentID, scopeDir)
	assert.Contains(t, reason, "out.txt")
}
