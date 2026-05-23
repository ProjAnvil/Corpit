package engine

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// OrchestrationStage represents the current stage of task orchestration.
type OrchestrationStage string

const (
	StageCreated       OrchestrationStage = "created"
	StageDecomposing   OrchestrationStage = "decomposing"
	StageTeamAssembly  OrchestrationStage = "team_assembly"
	StagePlanning      OrchestrationStage = "planning"
	StageAwaitApproval OrchestrationStage = "await_approval"
	StageAssigning     OrchestrationStage = "assigning"
	StageExecuting     OrchestrationStage = "executing"
	StageReporting     OrchestrationStage = "reporting"
	StageCompleted     OrchestrationStage = "completed"
)

// OrchestrationConfig controls automatic task orchestration behaviour.
type OrchestrationConfig struct {
	AutoDecompose    bool
	AutoAssign       bool
	RequireApproval  bool
	DecomposeTimeout time.Duration
}

// DefaultOrchestrationConfig returns sensible defaults: auto-decompose and auto-assign
// enabled, approval required, and a 120-second decomposition timeout.
func DefaultOrchestrationConfig() OrchestrationConfig {
	return OrchestrationConfig{
		AutoDecompose:    true,
		AutoAssign:       true,
		RequireApproval:  true,
		DecomposeTimeout: 120 * time.Second,
	}
}

// OrchestrationState tracks the orchestration progress for a single parent task.
type OrchestrationState struct {
	TaskID    string
	RoomID    string
	Stage     OrchestrationStage
	CEOID     string
	Subtasks  []string
	Assignees map[string]string // subtaskID -> agentID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TaskOrchestrator manages the full lifecycle of complex tasks: decomposition, team
// assembly, approval, assignment, and completion tracking.
type TaskOrchestrator struct {
	engine   *Engine
	eventBus *EventBus
	config   OrchestrationConfig
	states   map[string]*OrchestrationState // taskID -> state
	subs     []Subscription
	mu       sync.RWMutex
	logger   *slog.Logger
}

// NewTaskOrchestrator creates a TaskOrchestrator bound to the given engine and event bus.
func NewTaskOrchestrator(engine *Engine, eventBus *EventBus, config OrchestrationConfig) *TaskOrchestrator {
	return &TaskOrchestrator{
		engine:   engine,
		eventBus: eventBus,
		config:   config,
		states:   make(map[string]*OrchestrationState),
		logger:   slog.With("component", "task_orchestrator"),
	}
}

// Start subscribes the orchestrator to relevant events.
func (to *TaskOrchestrator) Start(ctx context.Context) {
	to.subs = append(to.subs,
		to.eventBus.Subscribe(EventTaskCreated, to.onTaskCreated),
		to.eventBus.Subscribe(EventTaskCompleted, to.onSubtaskCompleted),
		to.eventBus.Subscribe(EventRoomPhaseChanged, to.onRoomPhaseChanged),
	)
	to.logger.Info("task orchestrator started")
}

// Stop unsubscribes all event handlers.
func (to *TaskOrchestrator) Stop() {
	for _, sub := range to.subs {
		to.eventBus.Unsubscribe(sub)
	}
	to.subs = nil
	to.logger.Info("task orchestrator stopped")
}

// GetState returns the orchestration state for a task.
func (to *TaskOrchestrator) GetState(taskID string) (*OrchestrationState, error) {
	to.mu.RLock()
	defer to.mu.RUnlock()

	state, ok := to.states[taskID]
	if !ok {
		return nil, fmt.Errorf("orchestration state not found for task %s", taskID)
	}
	return state, nil
}

// ApprovePlan advances an orchestration from await_approval to assigning.
func (to *TaskOrchestrator) ApprovePlan(taskID string) error {
	to.mu.Lock()
	state, ok := to.states[taskID]
	if !ok {
		to.mu.Unlock()
		return fmt.Errorf("orchestration state not found for task %s", taskID)
	}
	if state.Stage != StageAwaitApproval {
		to.mu.Unlock()
		return fmt.Errorf("task %s is in stage %s, not await_approval", taskID, state.Stage)
	}
	to.transitionLocked(state, StageAssigning)
	to.mu.Unlock()

	to.publishStageChanged(state)
	go to.assignSubtasks(context.Background(), state)
	return nil
}

// RejectPlan resets orchestration from await_approval back to planning and sends
// feedback to the CEO agent.
func (to *TaskOrchestrator) RejectPlan(taskID, feedback string) error {
	to.mu.Lock()
	state, ok := to.states[taskID]
	if !ok {
		to.mu.Unlock()
		return fmt.Errorf("orchestration state not found for task %s", taskID)
	}
	if state.Stage != StageAwaitApproval {
		to.mu.Unlock()
		return fmt.Errorf("task %s is in stage %s, not await_approval", taskID, state.Stage)
	}
	to.transitionLocked(state, StagePlanning)
	to.mu.Unlock()

	to.publishStageChanged(state)

	if state.CEOID != "" && state.RoomID != "" && to.engine.ChatRoomManager != nil {
		msg := fmt.Sprintf("[REJECTED] The proposed plan needs revision. Feedback: %s", feedback)
		to.engine.ChatRoomManager.SendMessage(context.Background(), state.RoomID, "system", msg, "system")
	}
	return nil
}

// onTaskCreated handles EventTaskCreated. Root tasks (no parent) are automatically
// orchestrated: find CEO, create room, and begin decomposition.
func (to *TaskOrchestrator) onTaskCreated(event Event) {
	task, ok := event.Data.(*repository.Task)
	if !ok {
		return
	}
	// Only orchestrate root tasks (no parent)
	if task.ParentID != "" {
		return
	}

	ctx := context.Background()

	// Find CEO agent from the registry
	var ceoID string
	for _, rt := range to.engine.AgentRegistry.List() {
		if rt.Profile.Level == agent.LevelCEO {
			ceoID = rt.Profile.ID
			break
		}
	}
	if ceoID == "" {
		to.logger.Warn("no CEO agent found, skipping orchestration", "task", task.ID)
		return
	}

	// Ensure the task has a room
	roomID := task.RoomID
	if roomID == "" && to.engine.ChatRoomManager != nil {
		roomName := fmt.Sprintf("orchestration-%s", task.ID[:8])
		room, err := to.engine.ChatRoomManager.CreateRoom(ctx, roomName, task.Title, "system")
		if err != nil {
			to.logger.Error("failed to create orchestration room", "task", task.ID, "error", err)
			return
		}
		roomID = room.ID
		if err := to.engine.taskRepo.UpdateRoomID(ctx, task.ID, roomID); err != nil {
			to.logger.Warn("failed to update task room_id", "task", task.ID, "error", err)
		}
	}

	// Invite CEO to the room
	if roomID != "" && to.engine.ChatRoomManager != nil {
		if err := to.engine.ChatRoomManager.JoinRoom(ctx, roomID, ceoID); err != nil {
			to.logger.Warn("failed to invite CEO to room", "ceo", ceoID, "room", roomID, "error", err)
		}
	}

	state := &OrchestrationState{
		TaskID:    task.ID,
		RoomID:    roomID,
		Stage:     StageDecomposing,
		CEOID:     ceoID,
		Assignees: make(map[string]string),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	to.mu.Lock()
	to.states[task.ID] = state
	to.mu.Unlock()

	to.publishStageChanged(state)

	if to.config.AutoDecompose {
		go to.decomposeTask(context.Background(), state)
	}
}

// decomposeTask sends a decomposition prompt to the CEO agent.
func (to *TaskOrchestrator) decomposeTask(ctx context.Context, state *OrchestrationState) {
	ceoRT, ok := to.engine.AgentRegistry.Get(state.CEOID)
	if !ok {
		to.logger.Error("CEO agent not found in registry", "ceo", state.CEOID)
		return
	}

	task, err := to.engine.TaskManager.GetTask(ctx, state.TaskID)
	if err != nil {
		to.logger.Error("failed to get task for decomposition", "task", state.TaskID, "error", err)
		return
	}

	prompt := fmt.Sprintf(
		"A new task has been created that requires your decomposition:\n\n"+
			"Task: %s\nDescription: %s\nPriority: %d\n\n"+
			"Please analyze this task and break it down into actionable subtasks using the create_subtask tool. "+
			"Each subtask should have a clear title, description, and priority. "+
			"After decomposition, briefly summarize the plan.",
		task.Title, task.Description, task.Priority,
	)

	if _, err := ceoRT.Chat(ctx, prompt); err != nil {
		to.logger.Error("CEO decomposition failed", "task", state.TaskID, "error", err)
	}

	// Collect subtasks created by the CEO
	subtasks, err := to.engine.TaskManager.ListSubtasks(ctx, state.TaskID)
	if err != nil {
		to.logger.Error("failed to list subtasks after decomposition", "task", state.TaskID, "error", err)
		return
	}

	to.mu.Lock()
	state.Subtasks = make([]string, 0, len(subtasks))
	for _, st := range subtasks {
		state.Subtasks = append(state.Subtasks, st.ID)
	}
	to.transitionLocked(state, StageTeamAssembly)
	to.mu.Unlock()

	to.publishStageChanged(state)
	to.assembleTeam(ctx, state)
}

// assembleTeam selects agents and invites them to the orchestration room.
func (to *TaskOrchestrator) assembleTeam(ctx context.Context, state *OrchestrationState) {
	allAgents := to.engine.AgentRegistry.List()

	// Select all non-CEO agents for the team
	var teamIDs []string
	for _, rt := range allAgents {
		if rt.Profile.Level == agent.LevelCEO {
			continue
		}
		teamIDs = append(teamIDs, rt.Profile.ID)
	}

	// Invite team members to the room
	if state.RoomID != "" && to.engine.ChatRoomManager != nil {
		for _, agentID := range teamIDs {
			if err := to.engine.ChatRoomManager.JoinRoom(ctx, state.RoomID, agentID); err != nil {
				to.logger.Warn("failed to invite agent to orchestration room",
					"agent", agentID, "room", state.RoomID, "error", err)
			}
		}
	}

	to.mu.Lock()
	to.transitionLocked(state, StagePlanning)
	to.mu.Unlock()
	to.publishStageChanged(state)

	if to.config.RequireApproval {
		to.mu.Lock()
		to.transitionLocked(state, StageAwaitApproval)
		to.mu.Unlock()
		to.publishStageChanged(state)
	} else if to.config.AutoAssign {
		go to.assignSubtasks(ctx, state)
	}
}

// assignSubtasks distributes subtasks among team members using round-robin.
func (to *TaskOrchestrator) assignSubtasks(ctx context.Context, state *OrchestrationState) {
	if to.engine == nil || to.engine.TaskManager == nil {
		return
	}

	to.mu.RLock()
	subtaskIDs := make([]string, len(state.Subtasks))
	copy(subtaskIDs, state.Subtasks)
	to.mu.RUnlock()

	if len(subtaskIDs) == 0 {
		return
	}

	// Collect non-CEO agents for round-robin assignment
	var assigneeIDs []string
	for _, rt := range to.engine.AgentRegistry.List() {
		if rt.Profile.Level == agent.LevelCEO {
			continue
		}
		assigneeIDs = append(assigneeIDs, rt.Profile.ID)
	}
	if len(assigneeIDs) == 0 {
		to.logger.Warn("no non-CEO agents available for assignment", "task", state.TaskID)
		return
	}

	for i, subtaskID := range subtaskIDs {
		assignee := assigneeIDs[i%len(assigneeIDs)]
		if err := to.engine.TaskManager.AssignTask(ctx, subtaskID, assignee); err != nil {
			to.logger.Error("failed to assign subtask",
				"subtask", subtaskID, "agent", assignee, "error", err)
			continue
		}

		to.mu.Lock()
		state.Assignees[subtaskID] = assignee
		to.mu.Unlock()
	}

	to.mu.Lock()
	to.transitionLocked(state, StageExecuting)
	to.mu.Unlock()
	to.publishStageChanged(state)
}

// onSubtaskCompleted checks whether all subtasks of an orchestrated task are done.
func (to *TaskOrchestrator) onSubtaskCompleted(event Event) {
	data, ok := event.Data.(map[string]string)
	if !ok {
		return
	}

	subtaskID := data["task_id"]
	if subtaskID == "" {
		return
	}

	// Find the subtask to get its parent
	ctx := context.Background()
	subtask, err := to.engine.TaskManager.GetTask(ctx, subtaskID)
	if err != nil {
		return
	}
	if subtask.ParentID == "" {
		return
	}

	to.mu.RLock()
	state, ok := to.states[subtask.ParentID]
	to.mu.RUnlock()
	if !ok {
		return
	}

	// Check if all subtasks are completed
	allDone, err := to.engine.taskRepo.AllSubtasksCompleted(ctx, subtask.ParentID)
	if err != nil || !allDone {
		return
	}

	// Transition parent task to completed
	if err := to.engine.TaskManager.UpdateTaskStatus(ctx, subtask.ParentID, repository.TaskStatusCompleted); err != nil {
		to.logger.Error("failed to complete parent task", "task", subtask.ParentID, "error", err)
		return
	}

	to.mu.Lock()
	to.transitionLocked(state, StageReporting)
	to.transitionLocked(state, StageCompleted)
	to.mu.Unlock()
	to.publishStageChanged(state)
}

// onRoomPhaseChanged handles room phase transitions. If the room enters "execution"
// phase while the orchestrator is awaiting approval, auto-advance.
func (to *TaskOrchestrator) onRoomPhaseChanged(event Event) {
	if event.RoomID == "" {
		return
	}

	data, ok := event.Data.(map[string]string)
	if !ok {
		return
	}

	if data["to"] != string(repository.RoomPhaseExecution) {
		return
	}

	to.mu.Lock()
	defer to.mu.Unlock()

	for _, state := range to.states {
		if state.RoomID == event.RoomID && state.Stage == StageAwaitApproval {
			to.transitionLocked(state, StageAssigning)
			to.mu.Unlock()
			to.publishStageChanged(state)
			to.mu.Lock()
			go to.assignSubtasks(context.Background(), state)
		}
	}
}

// transitionLocked advances the stage. Caller must hold to.mu.
func (to *TaskOrchestrator) transitionLocked(state *OrchestrationState, stage OrchestrationStage) {
	state.Stage = stage
	state.UpdatedAt = time.Now()
}

// publishStageChanged emits an EventOrchestrationStageChanged event.
func (to *TaskOrchestrator) publishStageChanged(state *OrchestrationState) {
	to.eventBus.Publish(Event{
		Type:   EventOrchestrationStageChanged,
		RoomID: state.RoomID,
		Data: map[string]string{
			"task_id": state.TaskID,
			"stage":   string(state.Stage),
		},
	})
}
