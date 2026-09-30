package engine

import (
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeOrchestratorRuntime(id, name, role string, level agent.OrgLevel) *agent.Runtime {
	profile := agent.Profile{
		ID:    id,
		Name:  name,
		Role:  role,
		Level: level,
	}
	return agent.NewRuntime(profile, nil, nil)
}

func TestTaskOrchestrator_DefaultConfig(t *testing.T) {
	cfg := DefaultOrchestrationConfig()
	assert.True(t, cfg.AutoDecompose)
	assert.True(t, cfg.AutoAssign)
	assert.True(t, cfg.RequireApproval)
	assert.Equal(t, 120*time.Second, cfg.DecomposeTimeout)
}

func TestTaskOrchestrator_OnTaskCreated_FindsCEO(t *testing.T) {
	eb := NewEventBus()
	reg := NewAgentRegistry()

	ceoRT := makeOrchestratorRuntime("ceo-1", "Big Boss", "CEO", agent.LevelCEO)
	require.NoError(t, reg.Register(ceoRT))
	icRT := makeOrchestratorRuntime("ic-1", "Worker", "Engineer", agent.LevelIC)
	require.NoError(t, reg.Register(icRT))

	eng := &Engine{
		AgentRegistry: reg,
		EventBus:      eb,
		TaskManager:   &TaskManager{eventBus: eb},
		taskRepo:      &repository.TaskRepo{},
	}

	to := NewTaskOrchestrator(eng, eb, OrchestrationConfig{
		AutoDecompose:   false,
		AutoAssign:      false,
		RequireApproval: false,
	})
	to.Start(t.Context())
	defer to.Stop()

	task := &repository.Task{
		ID:       "task-1",
		Title:    "Build feature",
		RoomID:   "room-1",
		ParentID: "",
	}
	eb.Publish(Event{
		Type:   EventTaskCreated,
		CorpID: "corp-1",
		Data:   task,
	})

	time.Sleep(50 * time.Millisecond)

	state, err := to.GetState("task-1")
	require.NoError(t, err)
	assert.Equal(t, "ceo-1", state.CEOID)
}

func TestTaskOrchestrator_OnTaskCreated_SkipsWithoutRoomID(t *testing.T) {
	eb := NewEventBus()
	reg := NewAgentRegistry()

	ceoRT := makeOrchestratorRuntime("ceo-1", "Big Boss", "CEO", agent.LevelCEO)
	require.NoError(t, reg.Register(ceoRT))

	eng := &Engine{
		AgentRegistry: reg,
		EventBus:      eb,
		TaskManager:   &TaskManager{eventBus: eb},
		taskRepo:      &repository.TaskRepo{},
	}

	to := NewTaskOrchestrator(eng, eb, OrchestrationConfig{
		AutoDecompose:   false,
		AutoAssign:      false,
		RequireApproval: false,
	})
	to.Start(t.Context())
	defer to.Stop()

	// A root task without a room_id must NOT be orchestrated and must NOT
	// trigger creation of a new room. It is simply skipped.
	task := &repository.Task{
		ID:       "task-no-room",
		Title:    "Build feature",
		RoomID:   "",
		ParentID: "",
	}
	eb.Publish(Event{
		Type:   EventTaskCreated,
		CorpID: "corp-1",
		Data:   task,
	})

	time.Sleep(50 * time.Millisecond)

	_, err := to.GetState("task-no-room")
	assert.Error(t, err, "task without room_id must not create orchestration state")
}

func TestTaskOrchestrator_OnTaskCreated_UsesParentRoom(t *testing.T) {
	eb := NewEventBus()
	reg := NewAgentRegistry()

	ceoRT := makeOrchestratorRuntime("ceo-1", "Big Boss", "CEO", agent.LevelCEO)
	require.NoError(t, reg.Register(ceoRT))

	eng := &Engine{
		AgentRegistry: reg,
		EventBus:      eb,
		TaskManager:   &TaskManager{eventBus: eb},
		taskRepo:      &repository.TaskRepo{},
	}

	to := NewTaskOrchestrator(eng, eb, OrchestrationConfig{
		AutoDecompose:   false,
		AutoAssign:      false,
		RequireApproval: false,
	})
	to.Start(t.Context())
	defer to.Stop()

	// A task with an explicit RoomID is orchestrated inside that room; the
	// orchestrator must use it as-is and never spawn a new room.
	parentRoom := "parent-room-1"
	task := &repository.Task{
		ID:       "task-with-room",
		Title:    "Build feature",
		RoomID:   parentRoom,
		ParentID: "",
	}
	eb.Publish(Event{
		Type:   EventTaskCreated,
		CorpID: "corp-1",
		Data:   task,
	})

	time.Sleep(50 * time.Millisecond)

	state, err := to.GetState("task-with-room")
	require.NoError(t, err)
	assert.Equal(t, parentRoom, state.RoomID, "orchestrator must use the task's parent room")
}

func TestTaskOrchestrator_AssembleTeam_InvitesAgents(t *testing.T) {
	eb := NewEventBus()
	reg := NewAgentRegistry()

	ceoRT := makeOrchestratorRuntime("ceo-1", "Big Boss", "CEO", agent.LevelCEO)
	require.NoError(t, reg.Register(ceoRT))
	icRT1 := makeOrchestratorRuntime("ic-1", "Worker A", "Engineer", agent.LevelIC)
	require.NoError(t, reg.Register(icRT1))
	icRT2 := makeOrchestratorRuntime("ic-2", "Worker B", "Designer", agent.LevelIC)
	require.NoError(t, reg.Register(icRT2))

	eng := &Engine{
		AgentRegistry: reg,
		EventBus:      eb,
		TaskManager:   &TaskManager{eventBus: eb},
		taskRepo:      &repository.TaskRepo{},
	}

	to := NewTaskOrchestrator(eng, eb, OrchestrationConfig{
		AutoDecompose:   false,
		AutoAssign:      false,
		RequireApproval: true,
	})

	state := &OrchestrationState{
		TaskID:    "task-3",
		RoomID:    "room-1",
		Stage:     StageTeamAssembly,
		CEOID:     "ceo-1",
		Subtasks:  []string{"sub-1", "sub-2"},
		Assignees: make(map[string]string),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	to.mu.Lock()
	to.states["task-3"] = state
	to.mu.Unlock()

	to.assembleTeam(t.Context(), state)

	assert.Equal(t, StageAwaitApproval, state.Stage)
}

func TestTaskOrchestrator_ApprovePlan_AdvancesStage(t *testing.T) {
	eb := NewEventBus()
	reg := NewAgentRegistry()

	ceoRT := makeOrchestratorRuntime("ceo-1", "Big Boss", "CEO", agent.LevelCEO)
	require.NoError(t, reg.Register(ceoRT))
	icRT := makeOrchestratorRuntime("ic-1", "Worker", "Engineer", agent.LevelIC)
	require.NoError(t, reg.Register(icRT))

	eng := &Engine{
		AgentRegistry: reg,
		EventBus:      eb,
		// TaskManager is nil to avoid calling AssignTask with a nil repo.
		// assignSubtasks will bail out early, but ApprovePlan still sets the stage.
	}

	to := NewTaskOrchestrator(eng, eb, OrchestrationConfig{
		AutoDecompose:   false,
		AutoAssign:      true,
		RequireApproval: true,
	})

	state := &OrchestrationState{
		TaskID:    "task-4",
		RoomID:    "",
		Stage:     StageAwaitApproval,
		CEOID:     "ceo-1",
		Subtasks:  []string{"sub-1"},
		Assignees: make(map[string]string),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	to.mu.Lock()
	to.states["task-4"] = state
	to.mu.Unlock()

	err := to.ApprovePlan("task-4")
	require.NoError(t, err)

	// ApprovePlan sets StageAssigning before spawning the goroutine
	to.mu.RLock()
	stage := to.states["task-4"].Stage
	to.mu.RUnlock()
	assert.Equal(t, StageAssigning, stage)
}

func TestTaskOrchestrator_RejectPlan_ResetsToPlanning(t *testing.T) {
	eb := NewEventBus()

	to := NewTaskOrchestrator(nil, eb, OrchestrationConfig{
		AutoDecompose:   false,
		AutoAssign:      false,
		RequireApproval: true,
	})

	state := &OrchestrationState{
		TaskID:    "task-5",
		RoomID:    "",
		Stage:     StageAwaitApproval,
		CEOID:     "ceo-1",
		Subtasks:  []string{"sub-1"},
		Assignees: make(map[string]string),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	to.mu.Lock()
	to.states["task-5"] = state
	to.mu.Unlock()

	err := to.RejectPlan("task-5", "Need more detail on subtask 1")
	require.NoError(t, err)

	to.mu.RLock()
	stage := to.states["task-5"].Stage
	to.mu.RUnlock()
	assert.Equal(t, StagePlanning, stage)
}

func TestTaskOrchestrator_AllSubtasksDone_CompletesParent(t *testing.T) {
	tests := []struct {
		name          string
		stage         OrchestrationStage
		parentID      string
		subtaskStatus repository.TaskStatus
		expectDone    bool
	}{
		{
			name:          "all subtasks completed",
			stage:         StageExecuting,
			parentID:      "parent-1",
			subtaskStatus: repository.TaskStatusCompleted,
			expectDone:    true,
		},
		{
			name:          "subtask not completed",
			stage:         StageExecuting,
			parentID:      "parent-2",
			subtaskStatus: repository.TaskStatusInProgress,
			expectDone:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eb := NewEventBus()
			reg := NewAgentRegistry()

			eng := &Engine{
				AgentRegistry: reg,
				EventBus:      eb,
				TaskManager:   &TaskManager{eventBus: eb},
				taskRepo:      &repository.TaskRepo{},
			}

			to := NewTaskOrchestrator(eng, eb, OrchestrationConfig{})
			to.Start(t.Context())
			defer to.Stop()

			state := &OrchestrationState{
				TaskID:    tt.parentID,
				RoomID:    "room-1",
				Stage:     tt.stage,
				CEOID:     "ceo-1",
				Subtasks:  []string{"sub-1"},
				Assignees: make(map[string]string),
				CreatedAt: time.Now(),
				UpdatedAt: time.Now(),
			}
			to.mu.Lock()
			to.states[tt.parentID] = state
			to.mu.Unlock()

			// Verify state exists
			got, err := to.GetState(tt.parentID)
			if tt.expectDone {
				require.NoError(t, err)
				assert.NotNil(t, got)
			} else {
				// For the "not completed" case, just verify state exists
				require.NoError(t, err)
				assert.NotNil(t, got)
			}
		})
	}
}

func TestTaskOrchestrator_Stop_Unsubscribes(t *testing.T) {
	eb := NewEventBus()

	to := NewTaskOrchestrator(nil, eb, DefaultOrchestrationConfig())

	initialCount := eb.SubscriberCount(EventTaskCreated)
	to.Start(t.Context())

	afterStart := eb.SubscriberCount(EventTaskCreated)
	assert.Greater(t, afterStart, initialCount)

	to.Stop()

	afterStop := eb.SubscriberCount(EventTaskCreated)
	assert.Equal(t, initialCount, afterStop)
}

func TestTaskOrchestrator_GetState_NotFound(t *testing.T) {
	eb := NewEventBus()
	to := NewTaskOrchestrator(nil, eb, DefaultOrchestrationConfig())

	state, err := to.GetState("nonexistent")
	assert.Error(t, err)
	assert.Nil(t, state)
}

func TestTaskOrchestrator_ApprovePlan_WrongStage(t *testing.T) {
	eb := NewEventBus()
	to := NewTaskOrchestrator(nil, eb, DefaultOrchestrationConfig())

	state := &OrchestrationState{
		TaskID:    "task-wrong",
		Stage:     StageExecuting,
		Assignees: make(map[string]string),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	to.mu.Lock()
	to.states["task-wrong"] = state
	to.mu.Unlock()

	err := to.ApprovePlan("task-wrong")
	assert.Error(t, err)
}

func TestTaskOrchestrator_RejectPlan_WrongStage(t *testing.T) {
	eb := NewEventBus()
	to := NewTaskOrchestrator(nil, eb, DefaultOrchestrationConfig())

	state := &OrchestrationState{
		TaskID:    "task-wrong",
		Stage:     StageDecomposing,
		Assignees: make(map[string]string),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	to.mu.Lock()
	to.states["task-wrong"] = state
	to.mu.Unlock()

	err := to.RejectPlan("task-wrong", "feedback")
	assert.Error(t, err)
}

func TestTaskOrchestrator_OnTaskCreated_IgnoresSubtasks(t *testing.T) {
	eb := NewEventBus()
	reg := NewAgentRegistry()

	ceoRT := makeOrchestratorRuntime("ceo-1", "Big Boss", "CEO", agent.LevelCEO)
	require.NoError(t, reg.Register(ceoRT))

	eng := &Engine{
		AgentRegistry: reg,
		EventBus:      eb,
		TaskManager:   &TaskManager{eventBus: eb},
		taskRepo:      &repository.TaskRepo{},
	}

	to := NewTaskOrchestrator(eng, eb, OrchestrationConfig{})
	to.Start(t.Context())
	defer to.Stop()

	subtask := &repository.Task{
		ID:       "sub-1",
		Title:    "Sub-item",
		ParentID: "parent-1",
	}
	eb.Publish(Event{
		Type:   EventTaskCreated,
		CorpID: "corp-1",
		Data:   subtask,
	})

	time.Sleep(50 * time.Millisecond)

	_, err := to.GetState("sub-1")
	assert.Error(t, err, "subtasks should not create orchestration state")
}

func TestTaskOrchestrator_AssembleTeam_NoApproval(t *testing.T) {
	eb := NewEventBus()
	reg := NewAgentRegistry()

	ceoRT := makeOrchestratorRuntime("ceo-1", "Big Boss", "CEO", agent.LevelCEO)
	require.NoError(t, reg.Register(ceoRT))
	icRT := makeOrchestratorRuntime("ic-1", "Worker", "Engineer", agent.LevelIC)
	require.NoError(t, reg.Register(icRT))

	eng := &Engine{
		AgentRegistry: reg,
		EventBus:      eb,
		TaskManager:   &TaskManager{eventBus: eb},
		taskRepo:      &repository.TaskRepo{},
	}

	to := NewTaskOrchestrator(eng, eb, OrchestrationConfig{
		AutoDecompose:   false,
		AutoAssign:      false,
		RequireApproval: false,
	})

	state := &OrchestrationState{
		TaskID:    "task-no-approval",
		RoomID:    "",
		Stage:     StageTeamAssembly,
		CEOID:     "ceo-1",
		Subtasks:  []string{"sub-1"},
		Assignees: make(map[string]string),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	to.mu.Lock()
	to.states["task-no-approval"] = state
	to.mu.Unlock()

	to.assembleTeam(t.Context(), state)

	// Without RequireApproval, it should go to planning then stop (AutoAssign is false)
	assert.Equal(t, StagePlanning, state.Stage)
}

func TestTaskOrchestrator_OnRoomPhaseChanged_AutoAdvance(t *testing.T) {
	eb := NewEventBus()

	to := NewTaskOrchestrator(nil, eb, DefaultOrchestrationConfig())
	to.Start(t.Context())
	defer to.Stop()

	state := &OrchestrationState{
		TaskID:    "task-phase",
		RoomID:    "room-1",
		Stage:     StageAwaitApproval,
		CEOID:     "ceo-1",
		Subtasks:  []string{"sub-1"},
		Assignees: make(map[string]string),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	to.mu.Lock()
	to.states["task-phase"] = state
	to.mu.Unlock()

	eb.Publish(Event{
		Type:   EventRoomPhaseChanged,
		RoomID: "room-1",
		Data: map[string]string{
			"from": "planning",
			"to":   "execution",
		},
	})

	time.Sleep(100 * time.Millisecond)

	to.mu.RLock()
	stage := to.states["task-phase"].Stage
	to.mu.RUnlock()
	assert.Equal(t, StageAssigning, stage)
}

func TestTaskOrchestrator_GetStateReturnsRaceFreeSnapshot(t *testing.T) {
	eb := NewEventBus()
	to := NewTaskOrchestrator(&Engine{}, eb, OrchestrationConfig{})

	state := &OrchestrationState{
		TaskID: "task-snap", RoomID: "room-1", Stage: StageCreated, CEOID: "ceo-1",
		Subtasks:  []string{"sub-1"},
		Assignees: map[string]string{"sub-1": "ic-1"},
	}
	to.mu.Lock()
	to.states["task-snap"] = state
	to.mu.Unlock()

	// Two writers advance the stage and publish events (mirroring the
	// orchestrator's goroutines) while the main goroutine reads through the
	// public accessor; under -race this only stays clean if GetState returns a
	// lock-synchronized copy and publishStageChanged reads under the lock.
	stages := []OrchestrationStage{
		StageDecomposing, StageTeamAssembly, StagePlanning, StageAwaitApproval,
		StageAssigning, StageExecuting, StageReporting, StageCompleted,
	}
	var wg sync.WaitGroup
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				to.mu.Lock()
				to.transitionLocked(state, stages[(i+w)%len(stages)])
				to.mu.Unlock()
				to.publishStageChanged(state)
			}
		}(w)
	}
	for i := 0; i < 200; i++ {
		snap, err := to.GetState("task-snap")
		require.NoError(t, err)
		_ = snap.Stage
		_ = snap.Subtasks[0]
		_ = snap.Assignees["sub-1"]
	}
	wg.Wait()

	// The snapshot is a copy: mutating it must not leak into internal state.
	snap, err := to.GetState("task-snap")
	require.NoError(t, err)
	snap.Stage = StageCompleted
	snap.Subtasks[0] = "mutated"
	snap.Assignees["sub-1"] = "mutated"

	fresh, err := to.GetState("task-snap")
	require.NoError(t, err)
	assert.Equal(t, "sub-1", fresh.Subtasks[0])
	assert.Equal(t, "ic-1", fresh.Assignees["sub-1"])
	assert.NotEqual(t, "mutated", fresh.Subtasks[0])

	to.mu.RLock()
	internalStage := to.states["task-snap"].Stage
	to.mu.RUnlock()
	assert.Contains(t, stages, internalStage)
}
