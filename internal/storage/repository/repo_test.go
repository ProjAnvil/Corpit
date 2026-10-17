package repository_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTestDB(t *testing.T) *storage.DB {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })
	return db
}

func TestCorpRepo_CRUD(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewCorpRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing", Config: "{}"}
	require.NoError(t, repo.Create(ctx, corp))
	assert.NotEmpty(t, corp.ID)

	got, err := repo.GetByID(ctx, corp.ID)
	require.NoError(t, err)
	assert.Equal(t, "TestCorp", got.Name)
	assert.Equal(t, "Testing", got.Mission)

	corps, err := repo.List(ctx)
	require.NoError(t, err)
	assert.Len(t, corps, 1)

	corp.Name = "UpdatedCorp"
	require.NoError(t, repo.Update(ctx, corp))
	got, err = repo.GetByID(ctx, corp.ID)
	require.NoError(t, err)
	assert.Equal(t, "UpdatedCorp", got.Name)

	require.NoError(t, repo.Delete(ctx, corp.ID))
	corps, err = repo.List(ctx)
	require.NoError(t, err)
	assert.Len(t, corps, 0)
}

func TestAgentRepo_CRUD(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	dept := &repository.Department{CorpID: corp.ID, Name: "Engineering"}
	require.NoError(t, deptRepo.Create(ctx, dept))

	ag := &repository.Agent{
		CorpID:   corp.ID,
		DeptID:   dept.ID,
		Name:     "Alice",
		Role:     "CTO",
		Level:    "VP",
		Provider: "langchain",
		Model:    "sonnet",
		Config:   "{}",
		Status:   "idle",
	}
	require.NoError(t, agentRepo.Create(ctx, ag))
	assert.NotEmpty(t, ag.ID)

	got, err := agentRepo.GetByID(ctx, ag.ID)
	require.NoError(t, err)
	assert.Equal(t, "Alice", got.Name)

	agents, err := agentRepo.ListByCorpID(ctx, corp.ID)
	require.NoError(t, err)
	assert.Len(t, agents, 1)

	byRole, err := agentRepo.FindByRole(ctx, corp.ID, "CTO")
	require.NoError(t, err)
	assert.Len(t, byRole, 1)

	byDept, err := agentRepo.FindByDepartment(ctx, dept.ID)
	require.NoError(t, err)
	assert.Len(t, byDept, 1)

	require.NoError(t, agentRepo.UpdateStatus(ctx, ag.ID, "offline"))
	got, err = agentRepo.GetByID(ctx, ag.ID)
	require.NoError(t, err)
	assert.Equal(t, "offline", got.Status)

	require.NoError(t, agentRepo.Delete(ctx, ag.ID))
	agents, err = agentRepo.ListByCorpID(ctx, corp.ID)
	require.NoError(t, err)
	assert.Len(t, agents, 0)
}

func TestDeptRepo_CRUD(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	dept := &repository.Department{CorpID: corp.ID, Name: "Sales"}
	require.NoError(t, deptRepo.Create(ctx, dept))
	assert.NotEmpty(t, dept.ID)

	got, err := deptRepo.GetByID(ctx, dept.ID)
	require.NoError(t, err)
	assert.Equal(t, "Sales", got.Name)

	depts, err := deptRepo.ListByCorpID(ctx, corp.ID)
	require.NoError(t, err)
	assert.Len(t, depts, 1)
}

func TestMemoryRepo_CRUD_And_Search(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewMemoryRepo(db.DB)
	ctx := context.Background()

	mem := &repository.Memory{
		OwnerID:    "agent-1",
		Scope:      "agent",
		Category:   "fact",
		Content:    "Go is a statically typed language",
		Importance: 0.8,
	}
	require.NoError(t, repo.Create(ctx, mem))
	assert.NotEmpty(t, mem.ID)

	got, err := repo.GetByID(ctx, mem.ID)
	require.NoError(t, err)
	assert.Equal(t, "Go is a statically typed language", got.Content)

	mems, err := repo.ListByOwner(ctx, "agent-1", "agent", 10)
	require.NoError(t, err)
	assert.Len(t, mems, 1)

	results, err := repo.Search(ctx, "statically typed", "agent-1", "agent", 5)
	require.NoError(t, err)
	assert.Len(t, results, 1)

	require.NoError(t, repo.Delete(ctx, mem.ID))
	mems, err = repo.ListByOwner(ctx, "agent-1", "agent", 10)
	require.NoError(t, err)
	assert.Len(t, mems, 0)
}

// TestMemoryRepo_ListAllPaged verifies the paginated "scan all" query used by
// ChromemEngine.Reindex: it returns memories regardless of owner_id/scope and
// pages by id-offset so the union of all pages equals the full table.
func TestMemoryRepo_ListAllPaged(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewMemoryRepo(db.DB)
	ctx := context.Background()

	// Seed 5 memories across 2 owners (none with empty owner_id/scope).
	for i := range 5 {
		owner := "owner-A"
		if i%2 == 0 {
			owner = "owner-B"
		}
		require.NoError(t, repo.Create(ctx, &repository.Memory{
			OwnerID: owner, Scope: "agent",
			Category: "fact", Content: "c" + string(rune('a'+i)), Importance: 0.5,
		}))
	}

	// Page size 2 → pages of 2, 2, 1.
	var collected []*repository.Memory
	for offset := 0; ; offset += 2 {
		page, err := repo.ListAllPaged(ctx, offset, 2)
		require.NoError(t, err)
		collected = append(collected, page...)
		if len(page) < 2 {
			break
		}
	}
	assert.Len(t, collected, 5, "union of all pages must equal the full table")

	// No owner_id=''/scope='' matches exist, yet all rows are returned — this
	// is the property that distinguishes ListAllPaged from ListByOwner("","").
	for _, m := range collected {
		assert.NotEmpty(t, m.OwnerID)
		assert.Equal(t, "agent", m.Scope)
	}
}

// TestMemoryRepo_ListByOwnerPaged verifies the owner-filtered paginated query
// pages correctly and ignores memories belonging to other owners.
func TestMemoryRepo_ListByOwnerPaged(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewMemoryRepo(db.DB)
	ctx := context.Background()

	for i := range 5 {
		owner := "owner-A"
		if i >= 3 {
			owner = "owner-B"
		}
		require.NoError(t, repo.Create(ctx, &repository.Memory{
			OwnerID: owner, Scope: "agent",
			Category: "fact", Content: "c" + string(rune('a'+i)), Importance: 0.5,
		}))
	}

	// owner-A has 3 memories; page size 2 → pages of 2, 1.
	page1, err := repo.ListByOwnerPaged(ctx, "owner-A", "agent", 0, 2)
	require.NoError(t, err)
	assert.Len(t, page1, 2)
	page2, err := repo.ListByOwnerPaged(ctx, "owner-A", "agent", 2, 2)
	require.NoError(t, err)
	assert.Len(t, page2, 1)
	page3, err := repo.ListByOwnerPaged(ctx, "owner-A", "agent", 4, 2)
	require.NoError(t, err)
	assert.Empty(t, page3, "past the end must return an empty page")

	for _, m := range append(append([]*repository.Memory{}, page1...), page2...) {
		assert.Equal(t, "owner-A", m.OwnerID)
	}
}

func TestProviderConfigRepo_CRUD(t *testing.T) {
	db := setupTestDB(t)
	repo := repository.NewProviderConfigRepo(db.DB)
	ctx := context.Background()

	pc := &repository.ProviderConfig{
		Name: "claude", Type: "claude", Config: "{}", Enabled: true,
	}
	require.NoError(t, repo.Create(ctx, pc))
	assert.NotEmpty(t, pc.ID)

	got, err := repo.GetByName(ctx, "claude")
	require.NoError(t, err)
	assert.Equal(t, "claude", got.Type)
	assert.True(t, got.Enabled)

	configs, err := repo.List(ctx)
	require.NoError(t, err)
	assert.Len(t, configs, 1)

	pc.Config = `{"model":"opus"}`
	require.NoError(t, repo.Update(ctx, pc))
	got, err = repo.GetByName(ctx, "claude")
	require.NoError(t, err)
	assert.Equal(t, `{"model":"opus"}`, got.Config)

	require.NoError(t, repo.Delete(ctx, pc.ID))
	configs, err = repo.List(ctx)
	require.NoError(t, err)
	assert.Len(t, configs, 0)
}

func TestSchedulerConfigRepo_StreamOutput(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	scRepo := repository.NewSchedulerConfigRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "SC", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	t.Run("GetStreamOutput defaults to true when no row exists", func(t *testing.T) {
		v, err := scRepo.GetStreamOutput(ctx, corp.ID)
		require.NoError(t, err)
		assert.True(t, v)
	})

	t.Run("UpdateStreamOutput creates row when none exists", func(t *testing.T) {
		require.NoError(t, scRepo.UpdateStreamOutput(ctx, corp.ID, false))
		v, err := scRepo.GetStreamOutput(ctx, corp.ID)
		require.NoError(t, err)
		assert.False(t, v)
	})

	t.Run("UpdateStreamOutput updates existing row", func(t *testing.T) {
		require.NoError(t, scRepo.UpdateStreamOutput(ctx, corp.ID, true))
		v, err := scRepo.GetStreamOutput(ctx, corp.ID)
		require.NoError(t, err)
		assert.True(t, v)
	})

	t.Run("GetByCorpID includes StreamOutput field", func(t *testing.T) {
		cfg, err := scRepo.GetByCorpID(ctx, corp.ID)
		require.NoError(t, err)
		assert.True(t, cfg.StreamOutput)
	})

	t.Run("Create persists StreamOutput", func(t *testing.T) {
		corp2 := &repository.Corp{Name: "SC2", Mission: "M", Config: "{}"}
		require.NoError(t, corpRepo.Create(ctx, corp2))
		sc := &repository.SchedulerConfig{
			CorpID:       corp2.ID,
			StreamOutput: false,
		}
		require.NoError(t, scRepo.Create(ctx, sc))
		v, err := scRepo.GetStreamOutput(ctx, corp2.ID)
		require.NoError(t, err)
		assert.False(t, v)
	})
}

func TestSchedulerConfigRepo_SkillScanSource(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	scRepo := repository.NewSchedulerConfigRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "SCS", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	t.Run("GetSkillScanSource defaults to empty when no row exists", func(t *testing.T) {
		v, err := scRepo.GetSkillScanSource(ctx, corp.ID)
		require.NoError(t, err)
		assert.Empty(t, v)
	})
	t.Run("UpdateSkillScanSource creates row when none exists", func(t *testing.T) {
		require.NoError(t, scRepo.UpdateSkillScanSource(ctx, corp.ID, "/tmp/skills-a"))
		v, err := scRepo.GetSkillScanSource(ctx, corp.ID)
		require.NoError(t, err)
		assert.Equal(t, "/tmp/skills-a", v)
	})
	t.Run("UpdateSkillScanSource updates existing row", func(t *testing.T) {
		require.NoError(t, scRepo.UpdateSkillScanSource(ctx, corp.ID, "/tmp/skills-b"))
		v, err := scRepo.GetSkillScanSource(ctx, corp.ID)
		require.NoError(t, err)
		assert.Equal(t, "/tmp/skills-b", v)
	})
	t.Run("does not clobber other corps", func(t *testing.T) {
		corp2 := &repository.Corp{Name: "SCS2", Mission: "M", Config: "{}"}
		require.NoError(t, corpRepo.Create(ctx, corp2))
		v, err := scRepo.GetSkillScanSource(ctx, corp2.ID)
		require.NoError(t, err)
		assert.Empty(t, v)
	})
}

func TestNewID(t *testing.T) {
	id1 := repository.NewID()
	id2 := repository.NewID()
	assert.NotEmpty(t, id1)
	assert.NotEqual(t, id1, id2)
	assert.Len(t, id1, 26)
}
