package repository_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRoleTemplateRepo_Create(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewRoleTemplateRepo(db.DB)
	tmpl := &repository.RoleTemplate{
		CorpID:          corp.ID,
		Name:            "ceo",
		DisplayName:     "CEO",
		Level:           "CEO",
		DefaultProvider: "langchain",
		DefaultModel:    "claude-sonnet-4-20250514",
		Personality:     `{"traits":["visionary"]}`,
		Skills:          `["leadership"]`,
	}
	require.NoError(t, repo.Create(ctx, tmpl))
	assert.NotEmpty(t, tmpl.ID)
}

func TestRoleTemplateRepo_GetByID(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewRoleTemplateRepo(db.DB)
	tmpl := &repository.RoleTemplate{
		CorpID:          corp.ID,
		Name:            "architect",
		DisplayName:     "Architect",
		Level:           "VP",
		DefaultProvider: "langchain",
		DefaultModel:    "claude-sonnet-4-20250514",
		Personality:     `{"traits":["analytical"]}`,
		Skills:          `["system-design"]`,
	}
	require.NoError(t, repo.Create(ctx, tmpl))

	got, err := repo.GetByID(ctx, tmpl.ID)
	require.NoError(t, err)
	assert.Equal(t, "architect", got.Name)
	assert.Equal(t, "Architect", got.DisplayName)
	assert.Equal(t, "VP", got.Level)
	assert.Equal(t, "langchain", got.DefaultProvider)
	assert.Equal(t, `{"traits":["analytical"]}`, got.Personality)
	assert.Equal(t, `["system-design"]`, got.Skills)
}

func TestRoleTemplateRepo_GetByID_NotFound(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	repo := repository.NewRoleTemplateRepo(db.DB)
	_, err := repo.GetByID(ctx, "nonexistent")
	assert.Error(t, err)
}

func TestRoleTemplateRepo_ListByCorpID(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewRoleTemplateRepo(db.DB)
	names := []string{"ceo", "architect", "engineer"}
	for _, name := range names {
		require.NoError(t, repo.Create(ctx, &repository.RoleTemplate{
			CorpID:          corp.ID,
			Name:            name,
			DisplayName:     name,
			Level:           "IC",
			DefaultProvider: "langchain",
			DefaultModel:    "sonnet",
		}))
	}

	templates, err := repo.ListByCorpID(ctx, corp.ID)
	require.NoError(t, err)
	assert.Len(t, templates, 3)
}

func TestRoleTemplateRepo_FindByName(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewRoleTemplateRepo(db.DB)
	require.NoError(t, repo.Create(ctx, &repository.RoleTemplate{
		CorpID:          corp.ID,
		Name:            "engineer",
		DisplayName:     "Engineer",
		Level:           "IC",
		DefaultProvider: "langchain",
		DefaultModel:    "sonnet",
	}))

	got, err := repo.FindByName(ctx, corp.ID, "engineer")
	require.NoError(t, err)
	assert.Equal(t, "Engineer", got.DisplayName)
}

func TestRoleTemplateRepo_FindByName_NotFound(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewRoleTemplateRepo(db.DB)
	_, err := repo.FindByName(ctx, corp.ID, "nonexistent")
	assert.Error(t, err)
}

func TestRoleTemplateRepo_Update(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewRoleTemplateRepo(db.DB)
	tmpl := &repository.RoleTemplate{
		CorpID:          corp.ID,
		Name:            "ceo",
		DisplayName:     "CEO",
		Level:           "CEO",
		DefaultProvider: "langchain",
		DefaultModel:    "sonnet",
	}
	require.NoError(t, repo.Create(ctx, tmpl))

	tmpl.DisplayName = "Chief Executive Officer"
	tmpl.Skills = `["leadership","strategy"]`
	require.NoError(t, repo.Update(ctx, tmpl))

	got, err := repo.GetByID(ctx, tmpl.ID)
	require.NoError(t, err)
	assert.Equal(t, "Chief Executive Officer", got.DisplayName)
	assert.Equal(t, `["leadership","strategy"]`, got.Skills)
}

func TestRoleTemplateRepo_Delete(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewRoleTemplateRepo(db.DB)
	tmpl := &repository.RoleTemplate{
		CorpID:          corp.ID,
		Name:            "ceo",
		DisplayName:     "CEO",
		Level:           "CEO",
		DefaultProvider: "langchain",
		DefaultModel:    "sonnet",
	}
	require.NoError(t, repo.Create(ctx, tmpl))

	require.NoError(t, repo.Delete(ctx, tmpl.ID))

	_, err := repo.GetByID(ctx, tmpl.ID)
	assert.Error(t, err)
}

func TestRoleTemplateRepo_UniqueName(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewRoleTemplateRepo(db.DB)
	require.NoError(t, repo.Create(ctx, &repository.RoleTemplate{
		CorpID:          corp.ID,
		Name:            "ceo",
		DisplayName:     "CEO",
		Level:           "CEO",
		DefaultProvider: "langchain",
		DefaultModel:    "sonnet",
	}))

	err := repo.Create(ctx, &repository.RoleTemplate{
		CorpID:          corp.ID,
		Name:            "ceo",
		DisplayName:     "CEO2",
		Level:           "CEO",
		DefaultProvider: "langchain",
		DefaultModel:    "sonnet",
	})
	assert.Error(t, err)
}

func TestSchedulerConfigRepo_Create(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewSchedulerConfigRepo(db.DB)
	cfg := &repository.SchedulerConfig{
		CorpID:            corp.ID,
		MaxTurnsPerRoom:   50,
		AgentThinkTimeout: "120s",
		IdleRoomTimeout:   "30m",
		DefaultStrategy:   "round-robin",
	}
	require.NoError(t, repo.Create(ctx, cfg))
	assert.NotEmpty(t, cfg.ID)
}

func TestSchedulerConfigRepo_GetByCorpID(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewSchedulerConfigRepo(db.DB)
	require.NoError(t, repo.Create(ctx, &repository.SchedulerConfig{
		CorpID:            corp.ID,
		MaxTurnsPerRoom:   100,
		AgentThinkTimeout: "60s",
		IdleRoomTimeout:   "15m",
		DefaultStrategy:   "priority",
	}))

	got, err := repo.GetByCorpID(ctx, corp.ID)
	require.NoError(t, err)
	assert.Equal(t, 100, got.MaxTurnsPerRoom)
	assert.Equal(t, "60s", got.AgentThinkTimeout)
	assert.Equal(t, "15m", got.IdleRoomTimeout)
	assert.Equal(t, "priority", got.DefaultStrategy)
}

func TestSchedulerConfigRepo_GetByCorpID_NotFound(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	repo := repository.NewSchedulerConfigRepo(db.DB)
	_, err := repo.GetByCorpID(ctx, "nonexistent")
	assert.Error(t, err)
}

func TestSchedulerConfigRepo_Update(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewSchedulerConfigRepo(db.DB)
	cfg := &repository.SchedulerConfig{
		CorpID:            corp.ID,
		MaxTurnsPerRoom:   50,
		AgentThinkTimeout: "120s",
		IdleRoomTimeout:   "30m",
		DefaultStrategy:   "round-robin",
	}
	require.NoError(t, repo.Create(ctx, cfg))

	cfg.MaxTurnsPerRoom = 200
	cfg.DefaultStrategy = "priority"
	require.NoError(t, repo.Update(ctx, cfg))

	got, err := repo.GetByCorpID(ctx, corp.ID)
	require.NoError(t, err)
	assert.Equal(t, 200, got.MaxTurnsPerRoom)
	assert.Equal(t, "priority", got.DefaultStrategy)
}

func TestSchedulerConfigRepo_UniqueCorpID(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	repo := repository.NewSchedulerConfigRepo(db.DB)
	require.NoError(t, repo.Create(ctx, &repository.SchedulerConfig{
		CorpID:            corp.ID,
		MaxTurnsPerRoom:   50,
		AgentThinkTimeout: "120s",
		IdleRoomTimeout:   "30m",
		DefaultStrategy:   "round-robin",
	}))

	err := repo.Create(ctx, &repository.SchedulerConfig{
		CorpID:            corp.ID,
		MaxTurnsPerRoom:   100,
		AgentThinkTimeout: "60s",
		IdleRoomTimeout:   "15m",
		DefaultStrategy:   "priority",
	})
	assert.Error(t, err)
}
