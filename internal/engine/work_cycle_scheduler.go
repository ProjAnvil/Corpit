package engine

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// WorkCycleConfig controls the work cycle scheduler behaviour.
type WorkCycleConfig struct {
	// PollInterval is how often the scheduler checks for unassigned tasks and idle agents.
	PollInterval time.Duration
	// ThinkTimeout is the per-agent timeout for WorkOnTask execution.
	ThinkTimeout time.Duration
	// MaxConcurrentPerAgent limits how many tasks an agent can work on simultaneously.
	MaxConcurrentPerAgent int
}

// DefaultWorkCycleConfig returns sensible defaults.
func DefaultWorkCycleConfig() WorkCycleConfig {
	return WorkCycleConfig{
		PollInterval:          5 * time.Second,
		ThinkTimeout:          120 * time.Second,
		MaxConcurrentPerAgent: 1,
	}
}

// WorkCycleScheduler automatically assigns tasks to idle agents and triggers
// the WorkOnTask work loop. It combines two mechanisms:
//
//  1. Event-driven: subscribes to EventTaskAssigned and immediately triggers
//     WorkOnTask for the assigned agent (if idle).
//  2. Poll-driven: periodically scans for tasks in "assigned" or "created"
//     status that have no active worker, finds idle agents, and auto-assigns
//     and triggers work.
//
// Load balancing is achieved by assigning tasks to the agent with the fewest
// active tasks (least-loaded first). When multiple agents have equal load,
// the one whose role best matches the task description is preferred.
type WorkCycleScheduler struct {
	engine *Engine
	config WorkCycleConfig

	// active tracks agentID -> count of in-progress tasks being worked on.
	active map[string]int
	mu     sync.Mutex

	subs   []Subscription
	cancel context.CancelFunc
	done   chan struct{}
	logger *slog.Logger
}

// NewWorkCycleScheduler creates a new WorkCycleScheduler bound to the engine.
func NewWorkCycleScheduler(engine *Engine, config WorkCycleConfig) *WorkCycleScheduler {
	return &WorkCycleScheduler{
		engine: engine,
		config: config,
		active: make(map[string]int),
		done:   make(chan struct{}),
		logger: slog.With("component", "work_cycle_scheduler"),
	}
}

// Start begins the work cycle scheduler, subscribing to events and starting
// the poll loop.
//
// Start is concurrency-safe and idempotent: calling Start on an already
// running scheduler is a no-op (cancel is non-nil while the poll loop is
// active). The wcs.mu mutex guards wcs.cancel and wcs.subs against concurrent
// Start/Stop. The pollLoop goroutine is launched outside the lock to keep the
// critical section short.
func (wcs *WorkCycleScheduler) Start(ctx context.Context) {
	wcs.mu.Lock()
	if wcs.cancel != nil {
		wcs.mu.Unlock()
		return // already running — idempotent no-op
	}
	ctx, wcs.cancel = context.WithCancel(ctx)

	// Subscribe to task assignment events for immediate dispatch (subs append
	// guarded by wcs.mu so concurrent Stop observes a consistent snapshot).
	wcs.subs = append(wcs.subs,
		wcs.engine.EventBus.Subscribe(EventTaskAssigned, wcs.onTaskAssigned),
		wcs.engine.EventBus.Subscribe(EventTaskCompleted, wcs.onTaskCompleted),
	)
	wcs.mu.Unlock()

	// Start the periodic poll loop (outside the lock).
	go wcs.pollLoop(ctx)

	wcs.logger.Info("work cycle scheduler started")
}

// Stop shuts down the work cycle scheduler.
//
// Stop is concurrency-safe and idempotent. The wcs.mu mutex is held only
// while reading/clearing wcs.cancel and snapshotting wcs.subs; the blocking
// Unsubscribe calls and the <-wcs.done wait happen outside the lock so the
// pollLoop goroutine (which needs wcs.mu for the active-map) is never
// blocked by Stop — otherwise pollLoop could not service its select loop and
// <-wcs.done would hang forever.
func (wcs *WorkCycleScheduler) Stop() {
	wcs.mu.Lock()
	cancel := wcs.cancel
	wcs.cancel = nil
	subs := wcs.subs
	wcs.subs = nil
	wcs.mu.Unlock()

	for _, sub := range subs {
		wcs.engine.EventBus.Unsubscribe(sub)
	}
	if cancel != nil {
		cancel()
	}
	<-wcs.done // wait for pollLoop to exit (outside lock to avoid deadlock)
	wcs.logger.Info("work cycle scheduler stopped")
}

// Done returns a channel that is closed when the scheduler finishes.
func (wcs *WorkCycleScheduler) Done() <-chan struct{} {
	return wcs.done
}

// ActiveCount returns the number of currently active work cycles for an agent.
func (wcs *WorkCycleScheduler) ActiveCount(agentID string) int {
	wcs.mu.Lock()
	defer wcs.mu.Unlock()
	return wcs.active[agentID]
}

// CanAcceptWork reports whether the given agent can accept more work.
func (wcs *WorkCycleScheduler) CanAcceptWork(agentID string) bool {
	wcs.mu.Lock()
	defer wcs.mu.Unlock()
	return wcs.active[agentID] < wcs.config.MaxConcurrentPerAgent
}

// SelectBestAgent picks the best idle agent for a task using load balancing.
// Exported for testing.
func (wcs *WorkCycleScheduler) SelectBestAgent(ctx context.Context, task *repository.Task) string {
	return wcs.selectBestAgent(ctx, task)
}

// AutoAssignCreatedTasks finds tasks in "created" status with no assignee and
// assigns them to the least-loaded idle agent. Exported for testing.
func (wcs *WorkCycleScheduler) AutoAssignCreatedTasks(ctx context.Context) {
	wcs.autoAssignCreatedTasks(ctx)
}

// SimulateActiveLoad sets the active task count for an agent (testing helper).
func (wcs *WorkCycleScheduler) SimulateActiveLoad(agentID string, count int) {
	wcs.mu.Lock()
	defer wcs.mu.Unlock()
	wcs.active[agentID] = count
}

// --- Event handlers ---

// onTaskAssigned is called when a task is assigned to an agent.
// If the agent is idle and below the concurrency limit, trigger WorkOnTask immediately.
func (wcs *WorkCycleScheduler) onTaskAssigned(event Event) {
	data, ok := event.Data.(map[string]string)
	if !ok {
		return
	}
	agentID := data["agent_id"]
	taskID := data["task_id"]
	if agentID == "" || taskID == "" {
		return
	}

	ctx := context.Background()

	// Check if the agent is idle and can accept work.
	if !wcs.CanAcceptWork(agentID) {
		wcs.logger.Debug("agent busy, queuing task", "agent", agentID, "task", taskID)
		return
	}

	// Verify the task exists and is in assigned status.
	task, err := wcs.engine.TaskManager.GetTask(ctx, taskID)
	if err != nil || task.Status != repository.TaskStatusAssigned {
		return
	}

	// Check the agent runtime exists and is idle.
	rt, ok := wcs.engine.AgentRegistry.Get(agentID)
	if !ok {
		return
	}
	if rt.GetStatus() != agent.StatusIdle && rt.GetStatus() != agent.StatusWorking {
		return
	}

	go wcs.executeWorkCycle(ctx, agentID, task)
}

// onTaskCompleted decrements the active count when a task finishes.
func (wcs *WorkCycleScheduler) onTaskCompleted(event Event) {
	data, ok := event.Data.(map[string]string)
	if !ok {
		return
	}
	taskID := data["task_id"]
	if taskID == "" {
		return
	}

	// Find the assignee to decrement active count.
	ctx := context.Background()
	task, err := wcs.engine.TaskManager.GetTask(ctx, taskID)
	if err != nil {
		return
	}
	if task.AssignedTo == "" {
		return
	}

	wcs.mu.Lock()
	if wcs.active[task.AssignedTo] > 0 {
		wcs.active[task.AssignedTo]--
	}
	wcs.mu.Unlock()

	wcs.logger.Info("task completed, agent available",
		"agent", task.AssignedTo,
		"task", taskID,
	)

	// After completing, try to assign next pending task.
	wcs.tryAssignNextTask(ctx, task.AssignedTo)
}

// --- Core logic ---

// pollLoop periodically checks for unassigned tasks and idle agents.
func (wcs *WorkCycleScheduler) pollLoop(ctx context.Context) {
	defer close(wcs.done)

	ticker := time.NewTicker(wcs.config.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			wcs.pollAssignWork(ctx)
		}
	}
}

// pollAssignWork scans for tasks that need agents and assigns them.
func (wcs *WorkCycleScheduler) pollAssignWork(ctx context.Context) {
	// Find tasks in "assigned" status that haven't started yet.
	tasks, err := wcs.engine.TaskManager.ListTasks(ctx, ptrStatus(repository.TaskStatusAssigned))
	if err != nil {
		wcs.logger.Error("failed to list assigned tasks", "error", err)
		return
	}

	for _, task := range tasks {
		if task.AssignedTo == "" {
			continue
		}
		// Check if agent is idle and can accept work.
		if !wcs.CanAcceptWork(task.AssignedTo) {
			continue
		}
		rt, ok := wcs.engine.AgentRegistry.Get(task.AssignedTo)
		if !ok {
			continue
		}
		if rt.GetStatus() == agent.StatusWorking {
			continue
		}

		go wcs.executeWorkCycle(ctx, task.AssignedTo, task)
	}

	// Also try to auto-assign unassigned "created" tasks.
	wcs.autoAssignCreatedTasks(ctx)
}

// autoAssignCreatedTasks finds tasks in "created" status with no assignee and
// assigns them to the least-loaded idle agent.
func (wcs *WorkCycleScheduler) autoAssignCreatedTasks(ctx context.Context) {
	tasks, err := wcs.engine.TaskManager.ListTasks(ctx, ptrStatus(repository.TaskStatusCreated))
	if err != nil {
		return
	}

	for _, task := range tasks {
		if task.AssignedTo != "" {
			continue // already assigned
		}
		agentID := wcs.selectBestAgent(ctx, task)
		if agentID == "" {
			continue // no available agent
		}
		if err := wcs.engine.TaskManager.AssignTask(ctx, task.ID, agentID); err != nil {
			wcs.logger.Error("failed to auto-assign task",
				"task", task.ID, "agent", agentID, "error", err)
			continue
		}
		wcs.logger.Info("auto-assigned task to agent",
			"task", task.Title, "task_id", task.ID, "agent", agentID)
		// onTaskAssigned event will trigger executeWorkCycle
	}
}

// selectBestAgent picks the best idle agent for a task using load balancing.
// Priority: fewest active tasks first; among equals, role-match wins.
func (wcs *WorkCycleScheduler) selectBestAgent(_ context.Context, task *repository.Task) string {
	wcs.mu.Lock()
	defer wcs.mu.Unlock()

	agents := wcs.engine.AgentRegistry.List()
	if len(agents) == 0 {
		return ""
	}

	// Skip CEO-level agents for task assignment.
	type candidate struct {
		agentID    string
		activeLoad int
		role       string
	}
	var candidates []candidate
	for _, rt := range agents {
		if rt.Profile.Level == agent.LevelCEO {
			continue
		}
		status := rt.GetStatus()
		if status == agent.StatusOffline {
			continue
		}
		load := wcs.active[rt.Profile.ID]
		if load >= wcs.config.MaxConcurrentPerAgent {
			continue // at capacity
		}
		candidates = append(candidates, candidate{
			agentID:    rt.Profile.ID,
			activeLoad: load,
			role:       rt.Profile.Role,
		})
	}

	if len(candidates) == 0 {
		return ""
	}

	// Sort by load (ascending). Among equal loads, prefer role-match.
	best := candidates[0]
	for _, c := range candidates[1:] {
		if c.activeLoad < best.activeLoad {
			best = c
		} else if c.activeLoad == best.activeLoad {
			// Prefer agent whose role matches the task description.
			if agent.RoleMatch(task.Description, c.role, "") >
				agent.RoleMatch(task.Description, best.role, "") {
				best = c
			}
		}
	}

	return best.agentID
}

// executeWorkCycle runs the full work cycle for an agent on a task:
// 1. Mark agent as working (increment active count).
// 2. Transition task to in_progress.
// 3. Call WorkOnTask.
// 4. Transition task to completed on success.
// 5. Publish work-done event.
func (wcs *WorkCycleScheduler) executeWorkCycle(ctx context.Context, agentID string, task *repository.Task) {
	wcs.mu.Lock()
	wcs.active[agentID]++
	wcs.mu.Unlock()

	defer func() {
		wcs.mu.Lock()
		if wcs.active[agentID] > 0 {
			wcs.active[agentID]--
		}
		wcs.mu.Unlock()
	}()

	rt, ok := wcs.engine.AgentRegistry.Get(agentID)
	if !ok {
		wcs.logger.Error("agent not found for work cycle", "agent", agentID)
		return
	}

	// Transition task to in_progress.
	if task.Status == repository.TaskStatusAssigned {
		if err := wcs.engine.TaskManager.UpdateTaskStatus(ctx, task.ID, repository.TaskStatusInProgress); err != nil {
			wcs.logger.Error("failed to transition task to in_progress",
				"task", task.ID, "error", err)
			return
		}
	}

	// Set think timeout.
	workCtx := ctx
	if wcs.config.ThinkTimeout > 0 {
		var cancel context.CancelFunc
		workCtx, cancel = context.WithTimeout(ctx, wcs.config.ThinkTimeout)
		defer cancel()
	}

	wcs.logger.Info("starting work cycle",
		"agent", rt.Profile.Name,
		"agent_id", agentID,
		"task", task.Title,
		"task_id", task.ID)

	// Execute the work.
	report, err := rt.WorkOnTask(workCtx, task.ID, task.Title, task.Description)
	if err != nil {
		wcs.logger.Error("work cycle failed",
			"agent", rt.Profile.Name,
			"task", task.Title,
			"error", err)
		// Post error report to room if available.
		if task.RoomID != "" && wcs.engine.ChatRoomManager != nil {
			errMsg := fmt.Sprintf("I encountered an error while working on '%s': %v", task.Title, err)
			wcs.engine.ChatRoomManager.SendMessage(ctx, task.RoomID, agentID, errMsg, repository.MessageTypeText)
		}
		// A failed attempt lands the task in blocked instead of leaving it
		// stuck in in_progress with no retry or signal. Blocked tasks are
		// not re-picked by the poll (it only scans assigned); a human or
		// the assignee can pull the task back via in_progress.
		if berr := wcs.engine.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusBlocked, agentID); berr != nil {
			wcs.logger.Error("failed to transition failed task to blocked",
				"task", task.ID, "error", berr)
		}
		return
	}

	// Completion gate: 不信自述，信文件系统 — a completion claim is only
	// honored when the declared deliverables exist. Missing deliverables
	// divert the task to in_review (quality gate) instead of completed.
	missing := wcs.engine.taskArtifactGate(ctx, agentID, task.ID)
	if len(missing) > 0 {
		wcs.logger.Warn("task deliverables missing, diverting to review",
			"task", task.ID, "missing", missing)
		if rerr := wcs.engine.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusInReview, agentID); rerr != nil {
			wcs.logger.Error("failed to move task to in_review",
				"task", task.ID, "error", rerr)
		}
		if task.RoomID != "" && wcs.engine.ChatRoomManager != nil {
			msg := fmt.Sprintf("Work on '%s' finished, but declared deliverables are missing: %s. The task moved to review.", task.Title, strings.Join(missing, "、"))
			wcs.engine.ChatRoomManager.SendMessage(ctx, task.RoomID, agentID, msg, repository.MessageTypeText)
		}
	} else if err := wcs.engine.TaskManager.UpdateTaskStatusBy(ctx, task.ID, repository.TaskStatusCompleted, agentID); err != nil {
		wcs.logger.Error("failed to complete task",
			"task", task.ID, "error", err)
	}

	// Post work report to the task's room.
	if task.RoomID != "" && wcs.engine.ChatRoomManager != nil && report != "" {
		wcs.engine.ChatRoomManager.SendMessage(ctx, task.RoomID, agentID, report, repository.MessageTypeText)
	}

	// Publish work-done event.
	wcs.engine.EventBus.Publish(Event{
		Type:    EventAgentWorkDone,
		RoomID:  task.RoomID,
		AgentID: agentID,
		Data:    map[string]string{"agent_id": agentID, "report": report, "task_id": task.ID},
	})

	wcs.logger.Info("work cycle completed",
		"agent", rt.Profile.Name,
		"task", task.Title,
		"report_len", len(report))
}

// tryAssignNextTask attempts to assign the next pending task to an agent that
// just became available.
func (wcs *WorkCycleScheduler) tryAssignNextTask(ctx context.Context, availableAgentID string) {
	// Check if the agent can accept work.
	if !wcs.CanAcceptWork(availableAgentID) {
		return
	}

	// Look for created tasks that need assignment.
	tasks, err := wcs.engine.TaskManager.ListTasks(ctx, ptrStatus(repository.TaskStatusCreated))
	if err != nil {
		return
	}

	for _, task := range tasks {
		if task.AssignedTo != "" {
			continue
		}
		if err := wcs.engine.TaskManager.AssignTask(ctx, task.ID, availableAgentID); err != nil {
			continue
		}
		wcs.logger.Info("assigned next task to available agent",
			"task", task.Title, "agent", availableAgentID)
		return // one task at a time
	}
}

func ptrStatus(s repository.TaskStatus) *repository.TaskStatus { return &s }
