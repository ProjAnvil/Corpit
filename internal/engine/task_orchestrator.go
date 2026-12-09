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
//
// There is no approval stage: the plan materialises as subtask cards on the
// board, so editing the board is the approval surface. The orchestrator only
// decomposes, then tracks the parent until its subtasks settle.
type OrchestrationStage string

const (
	StageCreated     OrchestrationStage = "created"
	StageDecomposing OrchestrationStage = "decomposing"
	StageExecuting   OrchestrationStage = "executing"
	StageReporting   OrchestrationStage = "reporting"
	StageCompleted   OrchestrationStage = "completed"
)

// OrchestrationConfig controls automatic task orchestration behaviour.
type OrchestrationConfig struct {
	AutoDecompose bool
}

// DefaultOrchestrationConfig returns the default: a root task without an
// assignee is decomposed by the CEO. There is nothing to approve — the
// subtasks it creates are the plan, and their assignees start immediately.
func DefaultOrchestrationConfig() OrchestrationConfig {
	return OrchestrationConfig{
		AutoDecompose: true,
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

// TaskOrchestrator decomposes a root task into subtasks and tracks the
// parent's progress until every subtask is settled and the CEO reports back.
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

// GetState returns a snapshot copy of the orchestration state for a task.
// The live state is mutated by orchestration goroutines under to.mu, so the
// returned copy is the only race-free way for callers to inspect it.
func (to *TaskOrchestrator) GetState(taskID string) (*OrchestrationState, error) {
	to.mu.RLock()
	defer to.mu.RUnlock()

	state, ok := to.states[taskID]
	if !ok {
		return nil, fmt.Errorf("orchestration state not found for task %s", taskID)
	}
	return state.snapshot(), nil
}

// onTaskCreated handles EventTaskCreated. Root tasks (no parent) are automatically
// orchestrated inside the task's parent room: the task must already carry a
// RoomID (its context room). Tasks without a RoomID are skipped — the
// orchestrator never creates a new room per task.
func (to *TaskOrchestrator) onTaskCreated(event Event) {
	task, ok := event.Data.(*repository.Task)
	if !ok {
		return
	}
	// Only orchestrate root tasks (no parent)
	if task.ParentID != "" {
		return
	}
	// A root task created with an assignee is a registered deliverable, not
	// an orchestration request: decomposition would second-guess an explicit
	// handover.
	if task.AssignedTo != "" {
		to.logger.Debug("task already assigned, skipping orchestration", "task", task.ID, "agent", task.AssignedTo)
		return
	}

	// A task must be bound to a room context. Never auto-create one.
	if task.RoomID == "" {
		to.logger.Warn("task has no room_id, cannot orchestrate", "task", task.ID)
		return
	}
	roomID := task.RoomID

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

	// Ensure the CEO is in the task's parent room (idempotent — CEO may already
	// be a member). This joins the existing context room; it never creates one.
	if to.engine.ChatRoomManager != nil {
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

// decomposeTask sends a decomposition prompt to the CEO agent. The CEO names
// an assignee for every subtask it creates; a subtask left without one stays
// in the board pool for claiming.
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
	// task.created fires before an assignee can land (create-then-assign is
	// not atomic), so re-check under the task's current state: a task someone
	// already owns is a registered deliverable, not an orchestration request.
	if task.AssignedTo != "" || task.Status != repository.TaskStatusCreated {
		to.mu.Lock()
		delete(to.states, state.TaskID)
		to.mu.Unlock()
		to.logger.Info("task no longer needs decomposition", "task", state.TaskID, "status", task.Status, "agent", task.AssignedTo)
		return
	}

	prompt := fmt.Sprintf(
		"A new task has been created in this room and needs your decomposition:\n\n"+
			"Task: %s\nDescription: %s\nPriority: %d\n\n"+
			"Break it down with the corpit_create_subtask tool. Rules:\n"+
			"1. Every subtask must name an `assignee` — the colleague who does that piece of work. Use corpit_list_colleagues to pick by role. Never assign a subtask to yourself.\n"+
			"2. Only delegate real work packages. Your own steps are not subtasks.\n"+
			"3. Do not repeat a subtask title that already exists under this task.\n"+
			"4. A subtask you cannot assign yet: leave `assignee` empty. It lands in the board pool and an agent claims it.\n\n"+
			"After decomposition, briefly summarize the plan in this room.",
		task.Title, task.Description, task.Priority,
	)

	if _, err := ceoRT.Chat(ctx, prompt); err != nil {
		to.logger.Error("CEO decomposition failed", "task", state.TaskID, "error", err)
	}

	// Collect subtasks created by the CEO.
	subtasks, err := to.engine.TaskManager.ListSubtasks(ctx, state.TaskID)
	if err != nil {
		to.logger.Error("failed to list subtasks after decomposition", "task", state.TaskID, "error", err)
		return
	}

	to.mu.Lock()
	state.Subtasks = make([]string, 0, len(subtasks))
	for _, st := range subtasks {
		state.Subtasks = append(state.Subtasks, st.ID)
		if st.AssignedTo != "" {
			state.Assignees[st.ID] = st.AssignedTo
		}
	}
	to.transitionLocked(state, StageExecuting)
	to.mu.Unlock()

	to.publishStageChanged(state)
	to.logger.Info("task decomposed", "task", state.TaskID, "subtasks", len(subtasks), "assigned", len(state.Assignees))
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

	// Check if all subtasks are settled (completed or cancelled)
	allDone, err := to.engine.taskRepo.AllSubtasksCompleted(ctx, subtask.ParentID)
	if err != nil || !allDone {
		return
	}

	// F1 fix: an orchestrated root task is still in created here, and created
	// cannot jump to completed. Hand the parent to the CEO instead: the work
	// cycle runs with the subtasks' results in its prompt, the CEO claims
	// completion, and the claim lands in review (the human owner approves).
	// A parent that already has an assignee is finished by that assignee's
	// own re-trigger (task.dependency_resolved), not by the orchestrator.
	parent, err := to.engine.TaskManager.GetTask(ctx, subtask.ParentID)
	if err != nil {
		return
	}
	if parent.Status == repository.TaskStatusCreated {
		if err := to.engine.TaskManager.AssignTask(ctx, parent.ID, state.CEOID); err != nil {
			to.logger.Error("failed to hand completed orchestration to CEO", "task", parent.ID, "error", err)
			return
		}
	}
	to.mu.Lock()
	if parent.Status == repository.TaskStatusCompleted {
		to.transitionLocked(state, StageCompleted)
	} else {
		to.transitionLocked(state, StageReporting)
	}
	to.mu.Unlock()
	to.publishStageChanged(state)
}

// transitionLocked advances the stage. Caller must hold to.mu.
func (to *TaskOrchestrator) transitionLocked(state *OrchestrationState, stage OrchestrationStage) {
	state.Stage = stage
	state.UpdatedAt = time.Now()
}

// snapshot returns a deep copy of the state. The caller must hold the
// orchestrator's mu (read or write) so the source fields cannot be mutated
// concurrently while copying.
func (s *OrchestrationState) snapshot() *OrchestrationState {
	cp := *s
	cp.Subtasks = append([]string(nil), s.Subtasks...)
	cp.Assignees = make(map[string]string, len(s.Assignees))
	for k, v := range s.Assignees {
		cp.Assignees[k] = v
	}
	return &cp
}

// publishStageChanged emits an EventOrchestrationStageChanged event. It must
// be called without holding to.mu: event handlers run synchronously and may
// call back into the orchestrator. The published fields are snapshotted under
// the read lock so concurrent stage transitions cannot race with the read.
func (to *TaskOrchestrator) publishStageChanged(state *OrchestrationState) {
	to.mu.RLock()
	ev := Event{
		Type:   EventOrchestrationStageChanged,
		RoomID: state.RoomID,
		Data: map[string]string{
			"task_id": state.TaskID,
			"stage":   string(state.Stage),
		},
	}
	to.mu.RUnlock()

	to.eventBus.Publish(ev)
}
