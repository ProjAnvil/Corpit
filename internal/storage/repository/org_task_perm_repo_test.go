package repository_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupOrgFixtures creates a corp, dept, and agent for FK-dependent tests.
func setupOrgFixtures(t *testing.T) (*storage.DB, *repository.Corp, *repository.Agent) {
	t.Helper()
	db := setupTestDB(t)
	ctx := context.Background()

	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	dept := &repository.Department{CorpID: corp.ID, Name: "Eng"}
	require.NoError(t, deptRepo.Create(ctx, dept))

	ag := &repository.Agent{
		CorpID: corp.ID, DeptID: dept.ID, Name: "Alice", Role: "SWE",
		Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}", Status: "idle",
	}
	require.NoError(t, agentRepo.Create(ctx, ag))
	return db, corp, ag
}

func TestTaskRepo_CreateAndGetByID(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	taskRepo := repository.NewTaskRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	task := &repository.Task{
		CorpID:      corp.ID,
		Title:       "Build API",
		Description: "Build REST API",
		CreatedBy:   "human",
		Priority:    2,
		Status:      repository.TaskStatusCreated,
	}
	require.NoError(t, taskRepo.Create(ctx, task))
	assert.NotEmpty(t, task.ID)

	got, err := taskRepo.GetByID(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, "Build API", got.Title)
	assert.Equal(t, repository.TaskStatusCreated, got.Status)
	assert.Equal(t, 2, got.Priority)
}

func TestTaskRepo_ListByCorpID(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	taskRepo := repository.NewTaskRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	for range 3 {
		require.NoError(t, taskRepo.Create(ctx, &repository.Task{
			CorpID: corp.ID, Title: "Task", CreatedBy: "human",
			Status: repository.TaskStatusCreated,
		}))
	}

	tasks, err := taskRepo.ListByCorpID(ctx, corp.ID, nil, false)
	require.NoError(t, err)
	assert.Len(t, tasks, 3)

	// Archiving moves a task out of the active list and into the archived one.
	require.NoError(t, taskRepo.UpdateArchived(ctx, tasks[0].ID, true))
	active, err := taskRepo.ListByCorpID(ctx, corp.ID, nil, false)
	require.NoError(t, err)
	assert.Len(t, active, 2)
	archived, err := taskRepo.ListByCorpID(ctx, corp.ID, nil, true)
	require.NoError(t, err)
	require.Len(t, archived, 1)
	assert.NotNil(t, archived[0].ArchivedAt)
	assert.Equal(t, tasks[0].ID, archived[0].ID)

	status := repository.TaskStatusAssigned
	tasks, err = taskRepo.ListByCorpID(ctx, corp.ID, &status, false)
	require.NoError(t, err)
	assert.Len(t, tasks, 0)
}

func TestTaskRepo_StatusTransitions(t *testing.T) {
	tests := []struct {
		from repository.TaskStatus
		to   repository.TaskStatus
		ok   bool
	}{
		{repository.TaskStatusCreated, repository.TaskStatusAssigned, true},
		{repository.TaskStatusCreated, repository.TaskStatusCompleted, false},
		{repository.TaskStatusAssigned, repository.TaskStatusInProgress, true},
		{repository.TaskStatusAssigned, repository.TaskStatusCompleted, true},
		{repository.TaskStatusAssigned, repository.TaskStatusInReview, true},
		{repository.TaskStatusInProgress, repository.TaskStatusCompleted, true},
		{repository.TaskStatusInProgress, repository.TaskStatusBlocked, true},
	}
	for _, tt := range tests {
		t.Run(string(tt.from)+"->"+string(tt.to), func(t *testing.T) {
			assert.Equal(t, tt.ok, repository.CanTransition(tt.from, tt.to))
		})
	}
}

func TestTaskRepo_Subtasks(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	taskRepo := repository.NewTaskRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	parent := &repository.Task{
		CorpID: corp.ID, Title: "Parent Task", CreatedBy: "human",
		Status: repository.TaskStatusCreated,
	}
	require.NoError(t, taskRepo.Create(ctx, parent))

	child1 := &repository.Task{
		CorpID: corp.ID, ParentID: parent.ID, Title: "Child 1",
		CreatedBy: "human", Status: repository.TaskStatusCreated,
	}
	child2 := &repository.Task{
		CorpID: corp.ID, ParentID: parent.ID, Title: "Child 2",
		CreatedBy: "human", Status: repository.TaskStatusCreated,
	}
	require.NoError(t, taskRepo.Create(ctx, child1))
	require.NoError(t, taskRepo.Create(ctx, child2))

	subs, err := taskRepo.ListSubtasks(ctx, parent.ID)
	require.NoError(t, err)
	assert.Len(t, subs, 2)

	allDone, err := taskRepo.AllSubtasksCompleted(ctx, parent.ID)
	require.NoError(t, err)
	assert.False(t, allDone)

	require.NoError(t, taskRepo.UpdateStatus(ctx, child1.ID, repository.TaskStatusCompleted))
	require.NoError(t, taskRepo.UpdateStatus(ctx, child2.ID, repository.TaskStatusCompleted))

	allDone, err = taskRepo.AllSubtasksCompleted(ctx, parent.ID)
	require.NoError(t, err)
	assert.True(t, allDone)
}

func TestTaskRepo_AssigneeAndCount(t *testing.T) {
	db, corp, ag := setupOrgFixtures(t)
	taskRepo := repository.NewTaskRepo(db.DB)
	ctx := context.Background()

	task := &repository.Task{
		CorpID: corp.ID, Title: "Task", CreatedBy: "human",
		Status: repository.TaskStatusCreated,
	}
	require.NoError(t, taskRepo.Create(ctx, task))
	require.NoError(t, taskRepo.UpdateAssignee(ctx, task.ID, ag.ID))

	byAssignee, err := taskRepo.ListByAssignee(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, byAssignee, 1)

	count, err := taskRepo.CountByAssignee(ctx, ag.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
}

func TestArtifactRepo_CRUD(t *testing.T) {
	db, corp, ag := setupOrgFixtures(t)
	taskRepo := repository.NewTaskRepo(db.DB)
	artifactRepo := repository.NewArtifactRepo(db.DB)
	ctx := context.Background()

	task := &repository.Task{
		CorpID: corp.ID, Title: "Task", CreatedBy: "human",
		Status: repository.TaskStatusCreated,
	}
	require.NoError(t, taskRepo.Create(ctx, task))

	artifact := &repository.Artifact{
		TaskID: task.ID, Type: "code", Name: "main.go",
		Content: "package main", AgentID: ag.ID, Version: 1,
	}
	require.NoError(t, artifactRepo.Create(ctx, artifact))
	assert.NotEmpty(t, artifact.ID)

	got, err := artifactRepo.GetByID(ctx, artifact.ID)
	require.NoError(t, err)
	assert.Equal(t, "main.go", got.Name)
	assert.Equal(t, "package main", got.Content)

	byTask, err := artifactRepo.ListByTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Len(t, byTask, 1)

	byAgent, err := artifactRepo.ListByAgent(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, byAgent, 1)

	require.NoError(t, artifactRepo.Delete(ctx, artifact.ID))
	byTask, err = artifactRepo.ListByTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Len(t, byTask, 0)
}

func TestAuditLogRepo_CRUD(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	auditRepo := repository.NewAuditLogRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))

	log1 := &repository.AuditLog{
		CorpID: corp.ID, AgentID: "agent-1",
		Action: "task.created", Detail: `{"title":"Build API"}`,
	}
	require.NoError(t, auditRepo.Create(ctx, log1))
	assert.NotEmpty(t, log1.ID)

	log2 := &repository.AuditLog{
		CorpID: corp.ID, AgentID: "agent-2",
		Action: "agent.hired", Detail: `{"name":"Bob"}`,
	}
	require.NoError(t, auditRepo.Create(ctx, log2))

	logs, err := auditRepo.ListByCorpID(ctx, corp.ID, nil, nil, nil, 10)
	require.NoError(t, err)
	assert.Len(t, logs, 2)

	agID := "agent-1"
	logs, err = auditRepo.ListByCorpID(ctx, corp.ID, &agID, nil, nil, 10)
	require.NoError(t, err)
	assert.Len(t, logs, 1)
	assert.Equal(t, "task.created", logs[0].Action)

	action := "agent.hired"
	logs, err = auditRepo.ListByCorpID(ctx, corp.ID, nil, nil, &action, 10)
	require.NoError(t, err)
	assert.Len(t, logs, 1)

	logs, err = auditRepo.ListByAgentID(ctx, "agent-2", 10)
	require.NoError(t, err)
	assert.Len(t, logs, 1)
}

func TestPermissionPolicyRepo_CRUD(t *testing.T) {
	db, _, ag := setupOrgFixtures(t)
	permRepo := repository.NewPermissionPolicyRepo(db.DB)
	ctx := context.Background()

	policy := &repository.PermissionPolicy{
		AgentID: ag.ID, Resource: "task",
		Action: "create", Effect: repository.PermEffectAllow,
	}
	require.NoError(t, permRepo.Create(ctx, policy))
	assert.NotEmpty(t, policy.ID)

	policies, err := permRepo.ListByAgentID(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, policies, 1)
	assert.Equal(t, repository.PermEffectAllow, policies[0].Effect)

	deny := &repository.PermissionPolicy{
		AgentID: ag.ID, Resource: "file",
		Action: "write", Effect: repository.PermEffectDeny,
	}
	require.NoError(t, permRepo.Create(ctx, deny))

	policies, err = permRepo.ListByAgentID(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, policies, 2)

	require.NoError(t, permRepo.Delete(ctx, policy.ID))
	policies, err = permRepo.ListByAgentID(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, policies, 1)

	require.NoError(t, permRepo.DeleteByAgentID(ctx, ag.ID))
	policies, err = permRepo.ListByAgentID(ctx, ag.ID)
	require.NoError(t, err)
	assert.Len(t, policies, 0)
}

func TestAgentRepo_Update(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))
	dept := &repository.Department{CorpID: corp.ID, Name: "Eng"}
	require.NoError(t, deptRepo.Create(ctx, dept))

	ag := &repository.Agent{
		CorpID: corp.ID, DeptID: dept.ID, Name: "Alice", Role: "SWE",
		Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}", Status: "idle",
	}
	require.NoError(t, agentRepo.Create(ctx, ag))

	ag.Role = "CTO"
	ag.Level = "VP"
	require.NoError(t, agentRepo.Update(ctx, ag))

	got, err := agentRepo.GetByID(ctx, ag.ID)
	require.NoError(t, err)
	assert.Equal(t, "CTO", got.Role)
	assert.Equal(t, "VP", got.Level)
}

func TestAgentRepo_FindByName(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))
	dept := &repository.Department{CorpID: corp.ID, Name: "Eng"}
	require.NoError(t, deptRepo.Create(ctx, dept))

	ag := &repository.Agent{
		CorpID: corp.ID, DeptID: dept.ID, Name: "Alice", Role: "SWE",
		Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}", Status: "idle",
	}
	require.NoError(t, agentRepo.Create(ctx, ag))

	found, err := agentRepo.FindByName(ctx, corp.ID, "Alice")
	require.NoError(t, err)
	assert.Equal(t, "Alice", found.Name)
}

func TestAgentRepo_ListSubordinates(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))
	dept := &repository.Department{CorpID: corp.ID, Name: "Eng"}
	require.NoError(t, deptRepo.Create(ctx, dept))

	boss := &repository.Agent{
		CorpID: corp.ID, DeptID: dept.ID, Name: "Boss", Role: "CTO",
		Level: "VP", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}", Status: "idle",
	}
	require.NoError(t, agentRepo.Create(ctx, boss))

	for _, name := range []string{"Alice", "Bob"} {
		require.NoError(t, agentRepo.Create(ctx, &repository.Agent{
			CorpID: corp.ID, DeptID: dept.ID, Name: name, Role: "SWE",
			Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
			Status: "idle", ReportsTo: boss.ID,
		}))
	}

	subs, err := agentRepo.ListSubordinates(ctx, boss.ID)
	require.NoError(t, err)
	assert.Len(t, subs, 2)
}

func TestDeptRepo_Update(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))
	dept := &repository.Department{CorpID: corp.ID, Name: "Eng"}
	require.NoError(t, deptRepo.Create(ctx, dept))

	dept.Name = "Engineering"
	dept.Description = "The engineering team"
	require.NoError(t, deptRepo.Update(ctx, dept))

	got, err := deptRepo.GetByID(ctx, dept.ID)
	require.NoError(t, err)
	assert.Equal(t, "Engineering", got.Name)
}

func TestDeptRepo_FindByName(t *testing.T) {
	db := setupTestDB(t)
	corpRepo := repository.NewCorpRepo(db.DB)
	deptRepo := repository.NewDeptRepo(db.DB)
	ctx := context.Background()

	corp := &repository.Corp{Name: "C", Mission: "M", Config: "{}"}
	require.NoError(t, corpRepo.Create(ctx, corp))
	require.NoError(t, deptRepo.Create(ctx, &repository.Department{CorpID: corp.ID, Name: "Sales"}))

	found, err := deptRepo.FindByName(ctx, corp.ID, "Sales")
	require.NoError(t, err)
	assert.Equal(t, "Sales", found.Name)
}
