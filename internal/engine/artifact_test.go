package engine_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupArtifactEnv(t *testing.T) (*sql.DB, *engine.Engine) {
	t.Helper()
	sdb, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(sdb.DB))
	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{
		Storage: config.StorageConfig{
			DBPath:       ":memory:",
			WorkspaceDir: config.CorpsDir(),
		},
	}
	eng := engine.NewEngine(cfg, sdb.DB, sdb.DB)
	ctx := context.Background()
	require.NoError(t, eng.Init(ctx))
	require.NoError(t, eng.Start(ctx))
	require.NoError(t, eng.WaitForAgentBoots(ctx))
	t.Cleanup(func() { eng.Stop(); sdb.Close() })
	return sdb.DB, eng
}

func TestArtifactVersioning(t *testing.T) {
	db, eng := setupArtifactEnv(t)
	ctx := context.Background()

	dept := &repository.Department{CorpID: eng.CorpID(), Name: "Eng"}
	require.NoError(t, eng.OrgManager.CreateDept(ctx, dept))

	ag := &repository.Agent{
		CorpID: eng.CorpID(), DeptID: dept.ID,
		Name: "Alice", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, eng.OrgManager.CreateAgent(ctx, ag))

	task, err := eng.TaskManager.CreateTask(ctx, "Build feature", "", ag.ID, 1, "")
	require.NoError(t, err)

	am := engine.NewArtifactManager(db, eng.TaskManager, eng.EventBus)

	// Create v1.
	v1, err := am.CreateVersion(ctx, task.ID, ag.ID, "code", "main.go", "package main\n\nfunc main() {}", "initial")
	require.NoError(t, err)
	assert.Equal(t, 1, v1.Version)

	// Create v2.
	v2, err := am.CreateVersion(ctx, task.ID, ag.ID, "code", "main.go", "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hello\") }", "add print")
	require.NoError(t, err)
	assert.Equal(t, 2, v2.Version)

	// List versions.
	versions, err := am.ListVersions(ctx, v1.ArtifactID)
	require.NoError(t, err)
	assert.Len(t, versions, 2)

	// Diff.
	diff, err := am.Diff(ctx, v1.ArtifactID, 1, 2)
	require.NoError(t, err)
	assert.Contains(t, diff, "+")
}

func TestArtifactReview(t *testing.T) {
	db, eng := setupArtifactEnv(t)
	ctx := context.Background()

	dept := &repository.Department{CorpID: eng.CorpID(), Name: "Eng"}
	require.NoError(t, eng.OrgManager.CreateDept(ctx, dept))

	author := &repository.Agent{
		CorpID: eng.CorpID(), DeptID: dept.ID,
		Name: "Bob", Role: "Dev", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, eng.OrgManager.CreateAgent(ctx, author))

	reviewer := &repository.Agent{
		CorpID: eng.CorpID(), DeptID: dept.ID,
		Name: "Carol", Role: "Lead", Level: "Manager",
		Provider: "langchain", Model: "claude-sonnet-4-20250514", Status: "idle",
	}
	require.NoError(t, eng.OrgManager.CreateAgent(ctx, reviewer))

	task, err := eng.TaskManager.CreateTask(ctx, "Review task", "", author.ID, 1, "")
	require.NoError(t, err)

	am := engine.NewArtifactManager(db, eng.TaskManager, eng.EventBus)

	v, err := am.CreateVersion(ctx, task.ID, author.ID, "code", "handler.go", "code content", "first draft")
	require.NoError(t, err)

	rev, err := am.RequestReview(ctx, v.ArtifactID, v.Version, reviewer.ID)
	require.NoError(t, err)
	assert.Equal(t, engine.ReviewPending, rev.Status)

	err = am.SubmitReview(ctx, rev.ID, engine.ReviewApproved, "Looks good!")
	require.NoError(t, err)

	reviews, err := am.ListReviews(ctx, v.ArtifactID)
	require.NoError(t, err)
	assert.Len(t, reviews, 1)
	assert.Equal(t, engine.ReviewApproved, reviews[0].Status)
	assert.Equal(t, "Looks good!", reviews[0].Feedback)
}
