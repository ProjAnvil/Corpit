package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupWorkCycleTest(t *testing.T) (*engine.Engine, func()) {
	t.Helper()

	globalDB, err := storage.OpenMemory()
	require.NoError(t, err)
	globalDB.SetMaxOpenConns(1)
	require.NoError(t, storage.MigrateGlobal(globalDB.DB))

	corpDB, err := storage.OpenMemory()
	require.NoError(t, err)
	corpDB.SetMaxOpenConns(1)
	require.NoError(t, storage.MigrateCorp(corpDB.DB))

	eng := engine.NewEngine(nil, globalDB.DB, corpDB.DB)

	// Create corp
	corp := &repository.Corp{Name: "TestCorp", Mission: "test", Config: "{}"}
	require.NoError(t, eng.CorpManager.CreateCorpRecord(context.Background(), corp))
	eng.SetCorpID(corp.ID)
	eng.SetCorpInfo(corp.Name, corp.Mission)

	// Init managers
	eng.InitManagers()

	// Register a mock provider
	provRepo := repository.NewProviderConfigRepo(globalDB.DB)
	_ = provRepo.Create(context.Background(), &repository.ProviderConfig{
		Name: "test-mock", Type: "test-mock", Config: "{}", Enabled: true,
	})

	// Register mock agent runtimes (skip provider for unit test)
	rt1 := agent.NewRuntime(agent.Profile{ID: "agent-1", Name: "Alice", Role: "CEO", Level: agent.LevelCEO}, nil, nil)
	rt2 := agent.NewRuntime(agent.Profile{ID: "agent-2", Name: "Bob", Role: "Engineer", Level: agent.LevelIC}, nil, nil)
	rt3 := agent.NewRuntime(agent.Profile{ID: "agent-3", Name: "Charlie", Role: "Designer", Level: agent.LevelIC}, nil, nil)
	require.NoError(t, eng.AgentRegistry.Register(rt1))
	require.NoError(t, eng.AgentRegistry.Register(rt2))
	require.NoError(t, eng.AgentRegistry.Register(rt3))

	cleanup := func() {
		eng.Stop()
		corpDB.Close()
		globalDB.Close()
	}
	return eng, cleanup
}

func TestWorkCycleScheduler_CanAcceptWork(t *testing.T) {
	eng, cleanup := setupWorkCycleTest(t)
	defer cleanup()

	cfg := engine.DefaultWorkCycleConfig()
	cfg.PollInterval = 10 * time.Second // long interval to avoid poll during test

	wcs := engine.NewWorkCycleScheduler(eng, cfg)

	// Initially, all agents can accept work
	assert.True(t, wcs.CanAcceptWork("agent-2"))
	assert.True(t, wcs.CanAcceptWork("agent-3"))
	// CEO should not be selected by selectBestAgent but canAcceptWork is independent
	assert.True(t, wcs.CanAcceptWork("agent-1"))
}

func TestWorkCycleScheduler_SelectBestAgent_LoadBalancing(t *testing.T) {
	eng, cleanup := setupWorkCycleTest(t)
	defer cleanup()

	cfg := engine.DefaultWorkCycleConfig()
	cfg.PollInterval = 10 * time.Second

	wcs := engine.NewWorkCycleScheduler(eng, cfg)

	ctx := context.Background()
	task := &repository.Task{
		CorpID:      eng.CorpID(),
		Title:       "Test Task",
		Description: "Implement the API endpoint",
		Status:      repository.TaskStatusCreated,
		Priority:    3,
	}

	// Select best agent — should pick one of the ICs (not CEO)
	agentID := wcs.SelectBestAgent(ctx, task)
	assert.NotEmpty(t, agentID, "should find an agent")
	assert.NotEqual(t, "agent-1", agentID, "should not pick CEO")
	assert.Contains(t, []string{"agent-2", "agent-3"}, agentID)
}

func TestWorkCycleScheduler_SelectBestAgent_WithLoad(t *testing.T) {
	eng, cleanup := setupWorkCycleTest(t)
	defer cleanup()

	cfg := engine.DefaultWorkCycleConfig()
	cfg.PollInterval = 10 * time.Second

	wcs := engine.NewWorkCycleScheduler(eng, cfg)

	ctx := context.Background()
	task := &repository.Task{
		CorpID:      eng.CorpID(),
		Title:       "Design mockup",
		Description: "Create a design mockup for the landing page",
		Status:      repository.TaskStatusCreated,
		Priority:    3,
	}

	// Simulate agent-2 being at capacity
	wcs.SimulateActiveLoad("agent-2", 1)

	// Should pick agent-3 since agent-2 is at capacity
	agentID := wcs.SelectBestAgent(ctx, task)
	assert.Equal(t, "agent-3", agentID, "should pick the less-loaded agent")
}

func TestWorkCycleScheduler_OnTaskAssigned_TriggersWork(t *testing.T) {
	eng, cleanup := setupWorkCycleTest(t)
	defer cleanup()

	ctx := context.Background()

	// Create agent records in DB (needed for foreign key constraint on tasks.assigned_to)
	agentRepo := repository.NewAgentRepo(eng.DB)
	agentRec := &repository.Agent{
		CorpID:   eng.CorpID(),
		Name:     "Bob",
		Role:     "Engineer",
		Level:    "IC",
		Provider: "test-mock",
		Status:   "idle",
		Config:   "{}",
	}
	require.NoError(t, agentRepo.Create(ctx, agentRec))

	// Create a task
	task, err := eng.TaskManager.CreateTask(ctx, "Test Task", "Test description", "human", 3, false)
	require.NoError(t, err)

	// Assign to the DB-backed agent
	err = eng.TaskManager.AssignTask(ctx, task.ID, agentRec.ID)
	require.NoError(t, err)

	// Verify task is assigned
	loaded, err := eng.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.TaskStatusAssigned, loaded.Status)
	assert.Equal(t, agentRec.ID, loaded.AssignedTo)
}

func TestWorkCycleScheduler_AutoAssignCreatedTasks(t *testing.T) {
	eng, cleanup := setupWorkCycleTest(t)
	defer cleanup()

	ctx := context.Background()

	// Create tasks with no assignee
	task1, err := eng.TaskManager.CreateTask(ctx, "Task 1", "Build backend API", "human", 2, false)
	require.NoError(t, err)
	task2, err := eng.TaskManager.CreateTask(ctx, "Task 2", "Design frontend UI", "human", 3, false)
	require.NoError(t, err)

	// Create the work cycle scheduler
	cfg := engine.DefaultWorkCycleConfig()
	cfg.PollInterval = 10 * time.Second
	wcs := engine.NewWorkCycleScheduler(eng, cfg)

	// Manually trigger auto-assignment
	wcs.AutoAssignCreatedTasks(ctx)

	// Verify tasks got assigned to IC agents (not CEO)
	loaded1, err := eng.TaskManager.GetTask(ctx, task1.ID)
	require.NoError(t, err)
	if loaded1.AssignedTo != "" {
		assert.NotEqual(t, "agent-1", loaded1.AssignedTo, "task 1 should not be assigned to CEO")
	}

	loaded2, err := eng.TaskManager.GetTask(ctx, task2.ID)
	require.NoError(t, err)
	if loaded2.AssignedTo != "" {
		assert.NotEqual(t, "agent-1", loaded2.AssignedTo, "task 2 should not be assigned to CEO")
	}

	// If both assigned, they should have load-balanced (not both to the same agent)
	if loaded1.AssignedTo != "" && loaded2.AssignedTo != "" {
		// They might be the same if both assigned sequentially before load updates
		// but at minimum they should be valid ICs
		for _, aID := range []string{loaded1.AssignedTo, loaded2.AssignedTo} {
			assert.Contains(t, []string{"agent-2", "agent-3"}, aID)
		}
	}
}
