package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// WorkCycleConfig controls the work cycle scheduler behaviour. The zero value
// is usable: a non-positive PollInterval falls back to the default, a
// non-positive MaxConcurrentPerAgent to 1, and a zero ThinkTimeout leaves an
// attempt unbounded.
type WorkCycleConfig struct {
	// PollInterval is how often the scheduler rescans assigned tasks — the
	// safety net for triggers that found the assignee busy.
	PollInterval time.Duration
	// ThinkTimeout bounds one WorkOnTask attempt; zero leaves it unbounded.
	ThinkTimeout time.Duration
	// MaxConcurrentPerAgent limits how many tasks an agent works on at once.
	MaxConcurrentPerAgent int
	// AutoAssign lets the poll hand unassigned created tasks to the
	// least-loaded agent. Off by default: assignment belongs to the
	// TaskOrchestrator, delegating agents and humans.
	AutoAssign bool
}

// DefaultWorkCycleConfig returns sensible defaults.
func DefaultWorkCycleConfig() WorkCycleConfig {
	return WorkCycleConfig{
		PollInterval:          5 * time.Second,
		ThinkTimeout:          10 * time.Minute,
		MaxConcurrentPerAgent: 1,
	}
}

// Cancellation causes of a work cycle's context, recorded on the run so a
// poller learns why an attempt ended.
var (
	// errWorkCycleStopped is the cause Stop gives in-flight attempts.
	errWorkCycleStopped = errors.New("the work-cycle scheduler stopped")
	// errWorkCycleTimeout is the cause of an attempt that exceeded ThinkTimeout.
	errWorkCycleTimeout = errors.New("work cycle timed out")
	// errTaskCancelled is the cause given to an in-flight attempt whose task
	// was cancelled while it ran.
	errTaskCancelled = errors.New("the task was cancelled")
)

// maxSubtaskNotes caps the subtask context injected into a parent's work
// prompt, and maxSubtaskReportLen the excerpt taken from each subtask's
// latest run report.
const (
	maxSubtaskNotes     = 10
	maxSubtaskReportLen = 200
)

// WorkCycleScheduler is the engine-wide background executor for assigned
// tasks. Assigning a task to an agent is a request to work on it: the
// scheduler claims the task (assigned → in_progress, compare-and-swap, so
// exactly one cycle wins when triggers race), records a run, drives the
// agent's WorkOnTask loop in the background and closes the run with the
// report or the error. Callers never block on the work — they poll the run
// (GET /tasks/:id, corpit_get_task_result) or watch task.run_updated.
//
// Triggers:
//  1. task.assigned — dispatch as soon as the assignee has a free slot;
//  2. task.dependency_resolved — a parent whose last subtask completed
//     (also re-runs a parent left in_progress waiting for subtasks it
//     opened mid-cycle);
//  3. a poll every PollInterval over assigned tasks — the safety net for
//     triggers that found the agent busy.
//
// A task with open subtasks is not ready. With AutoAssign the poll also
// hands unassigned created tasks to the least-loaded agent.
type WorkCycleScheduler struct {
	engine *Engine
	config WorkCycleConfig
	logger *slog.Logger

	// lifecycle serialises Start and Stop so a restart cannot race the
	// teardown it follows.
	lifecycle sync.Mutex

	mu      sync.Mutex
	active  map[string]int // agentID → work cycles in flight
	running bool
	cancel  context.CancelCauseFunc
	subs    []Subscription
	done    chan struct{} // closed when the current poll loop exits
	// inflight maps taskID → the cancel function of that task's running
	// attempt, so a cancellation can stop exactly that attempt.
	inflight map[string]context.CancelCauseFunc

	// poolVersion identifies the current board pool (open task count + newest
	// update). poolPrompted records which agents were already offered this
	// version, so an idle agent is asked about a pool change once, not every
	// poll. blockedNotified records the last run a blocked notice was sent
	// for, so the reviewer is woken once per failure.
	poolVersion     string
	poolPrompted    map[string]string
	blockedNotified map[string]string

	// wg tracks the poll loop and in-flight work cycles. dispatch adds to it
	// only while running is set under mu, so no Add races Stop's Wait.
	wg sync.WaitGroup
}

// NewWorkCycleScheduler creates a new WorkCycleScheduler bound to the engine.
func NewWorkCycleScheduler(engine *Engine, config WorkCycleConfig) *WorkCycleScheduler {
	if config.PollInterval <= 0 {
		config.PollInterval = DefaultWorkCycleConfig().PollInterval
	}
	if config.MaxConcurrentPerAgent <= 0 {
		config.MaxConcurrentPerAgent = 1
	}
	return &WorkCycleScheduler{
		engine:          engine,
		config:          config,
		active:          make(map[string]int),
		inflight:        make(map[string]context.CancelCauseFunc),
		poolPrompted:    make(map[string]string),
		blockedNotified: make(map[string]string),
		done:            make(chan struct{}),
		logger:          slog.With("component", "work_cycle_scheduler"),
	}
}

// Start subscribes to the dispatch triggers and starts the poll loop. It is
// idempotent while running; after Stop it starts a fresh run.
func (wcs *WorkCycleScheduler) Start(ctx context.Context) {
	wcs.lifecycle.Lock()
	defer wcs.lifecycle.Unlock()

	wcs.mu.Lock()
	defer wcs.mu.Unlock()
	if wcs.running {
		return
	}
	ctx, cancel := context.WithCancelCause(ctx)
	wcs.running, wcs.cancel = true, cancel
	select {
	case <-wcs.done: // restart: the previous run's channel stays closed
		wcs.done = make(chan struct{})
	default:
	}

	bus := wcs.engine.EventBus
	onReady := func(e Event) { wcs.onTaskReady(ctx, e) }
	wcs.subs = []Subscription{
		bus.Subscribe(EventTaskAssigned, onReady),
		bus.Subscribe(EventTaskDepResolved, onReady),
		// A cancelled task must not keep burning an attempt: stop its run.
		bus.Subscribe(EventTaskUpdated, func(e Event) { wcs.onTaskUpdated(ctx, e) }),
	}
	if wcs.config.AutoAssign {
		wcs.subs = append(wcs.subs, bus.Subscribe(EventTaskCompleted, func(e Event) { wcs.onTaskCompleted(ctx, e) }))
	}
	done := wcs.done
	wcs.wg.Go(func() { wcs.pollLoop(ctx, done) })

	wcs.logger.Info("work cycle scheduler started")
}

// Stop unsubscribes, cancels in-flight attempts and waits until each has
// recorded its interruption. It is idempotent and a no-op on a scheduler
// that never started.
func (wcs *WorkCycleScheduler) Stop() {
	wcs.lifecycle.Lock()
	defer wcs.lifecycle.Unlock()

	wcs.mu.Lock()
	if !wcs.running {
		wcs.mu.Unlock()
		return
	}
	wcs.running = false
	cancel, subs := wcs.cancel, wcs.subs
	wcs.cancel, wcs.subs = nil, nil
	wcs.mu.Unlock()

	for _, sub := range subs {
		wcs.engine.EventBus.Unsubscribe(sub)
	}
	cancel(errWorkCycleStopped)
	wcs.wg.Wait()
	wcs.logger.Info("work cycle scheduler stopped")
}

// Done returns a channel that is closed when the current (or last) poll loop
// exits.
func (wcs *WorkCycleScheduler) Done() <-chan struct{} {
	wcs.mu.Lock()
	defer wcs.mu.Unlock()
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

// onTaskReady dispatches the task named by a task.assigned or
// task.dependency_resolved event. The task is re-read: its current assignee
// and status decide, not the event payload.
func (wcs *WorkCycleScheduler) onTaskReady(ctx context.Context, event Event) {
	data, ok := event.Data.(map[string]string)
	if !ok || data["task_id"] == "" {
		return
	}
	task, err := wcs.engine.TaskManager.GetTask(ctx, data["task_id"])
	if err != nil {
		return
	}
	wcs.dispatch(ctx, task)
}

// onTaskCompleted hands the next unassigned created task to the agent that
// just finished one (AutoAssign only).
func (wcs *WorkCycleScheduler) onTaskCompleted(ctx context.Context, event Event) {
	data, ok := event.Data.(map[string]string)
	if !ok || data["task_id"] == "" {
		return
	}
	task, err := wcs.engine.TaskManager.GetTask(ctx, data["task_id"])
	if err != nil || task.AssignedTo == "" {
		return
	}
	wcs.tryAssignNextTask(ctx, task.AssignedTo)
}

// onTaskUpdated stops the in-flight attempt of a task that was cancelled.
func (wcs *WorkCycleScheduler) onTaskUpdated(ctx context.Context, event Event) {
	data, ok := event.Data.(map[string]string)
	if !ok || data["status"] != string(repository.TaskStatusCancelled) || data["task_id"] == "" {
		return
	}
	wcs.mu.Lock()
	cancel := wcs.inflight[data["task_id"]]
	wcs.mu.Unlock()
	if cancel != nil {
		cancel(fmt.Errorf("%w (task %s)", errTaskCancelled, data["task_id"]))
		wcs.logger.Info("cancelled task's work cycle stopped", "task", data["task_id"])
	}
	_ = ctx
}

// --- Core logic ---

// pollLoop periodically rescans for dispatchable work.
func (wcs *WorkCycleScheduler) pollLoop(ctx context.Context, done chan struct{}) {
	defer close(done)

	tick := time.Tick(wcs.config.PollInterval)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			wcs.pollAssignWork(ctx)
		}
	}
}

// pollAssignWork dispatches every ready assigned task whose assignee has a
// free slot, then sweeps in_progress tasks left without a running attempt
// (a claim taken in a chat turn, or a trigger lost while the assignee was
// busy) — the backstop that keeps such tasks from stalling forever. With
// AutoAssign it also hands out unassigned created tasks.
func (wcs *WorkCycleScheduler) pollAssignWork(ctx context.Context) {
	tasks, err := wcs.engine.TaskManager.ListTasks(ctx, new(repository.TaskStatusAssigned))
	if err != nil {
		wcs.logger.Error("failed to list assigned tasks", "error", err)
		return
	}
	for _, task := range tasks {
		wcs.dispatch(ctx, task)
	}

	inProgress, err := wcs.engine.TaskManager.ListTasks(ctx, new(repository.TaskStatusInProgress))
	if err != nil {
		wcs.logger.Error("failed to list in-progress tasks", "error", err)
		return
	}
	for _, task := range inProgress {
		running, err := wcs.engine.TaskManager.HasRunningRun(ctx, task.ID)
		if err != nil {
			wcs.logger.Warn("failed to check running attempt", "task", task.ID, "error", err)
			continue
		}
		if running {
			continue
		}
		wcs.dispatch(ctx, task)
	}

	if wcs.config.AutoAssign {
		wcs.autoAssignCreatedTasks(ctx)
	}

	// Pull model: offer the board pool to idle agents.
	wcs.scanPool(ctx)
	// Self-heal: a blocked task gets one automatic retry; past that its
	// reviewer decides (reassign or cancel).
	wcs.retryBlocked(ctx)
}

// dispatch starts a background work cycle for task when it is ready and its
// assignee has a free slot, reporting whether one started. A task is
// dispatchable when assigned, or in_progress when re-triggered to finish
// after its subtasks completed (the running-run claim keeps that path from
// doubling a live cycle). The slot is reserved under the same lock that
// guards the running flag, so concurrent triggers (event + poll) cannot
// overbook an agent and no cycle starts after Stop.
func (wcs *WorkCycleScheduler) dispatch(ctx context.Context, task *repository.Task) bool {
	if task.AssignedTo == "" ||
		(task.Status != repository.TaskStatusAssigned && task.Status != repository.TaskStatusInProgress) {
		return false
	}
	rt, ok := wcs.engine.AgentRegistry.Get(task.AssignedTo)
	if !ok {
		return false
	}
	if st := rt.GetStatus(); st == agent.StatusOffline || st == agent.StatusWorking {
		return false
	}
	if !wcs.subtasksDone(ctx, task) {
		return false
	}

	agentID := task.AssignedTo
	wcs.mu.Lock()
	defer wcs.mu.Unlock()
	if !wcs.running || wcs.active[agentID] >= wcs.config.MaxConcurrentPerAgent {
		return false
	}
	wcs.active[agentID]++
	wcs.wg.Go(func() {
		defer wcs.release(agentID)
		wcs.executeWorkCycle(ctx, agentID, task)
	})
	return true
}

// release frees one of the agent's work-cycle slots.
func (wcs *WorkCycleScheduler) release(agentID string) {
	wcs.mu.Lock()
	defer wcs.mu.Unlock()
	if wcs.active[agentID] <= 1 {
		delete(wcs.active, agentID)
		return
	}
	wcs.active[agentID]--
}

// subtasksDone reports whether task has no open subtasks. A read failure
// counts as not ready; the next trigger retries.
func (wcs *WorkCycleScheduler) subtasksDone(ctx context.Context, task *repository.Task) bool {
	done, err := wcs.engine.TaskManager.SubtasksCompleted(ctx, task.ID)
	if err != nil {
		wcs.logger.Warn("subtask check failed", "task", task.ID, "error", err)
		return false
	}
	return done
}

// autoAssignCreatedTasks finds tasks in "created" status with no assignee and
// assigns them to the least-loaded idle agent.
func (wcs *WorkCycleScheduler) autoAssignCreatedTasks(ctx context.Context) {
	tasks, err := wcs.engine.TaskManager.ListTasks(ctx, new(repository.TaskStatusCreated))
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
		// the task.assigned event dispatches the work cycle
	}
}

// maxPoolOffers caps how many pool cards one claim prompt lists.
const maxPoolOffers = 8

// scanPool offers the board pool to every idle agent whose pool version has
// not been offered yet. The pool is the pull side of the kanban: nobody
// assigns these cards, an agent claims one with corpit_claim_task.
func (wcs *WorkCycleScheduler) scanPool(ctx context.Context) {
	tasks, err := wcs.engine.TaskManager.ListOpenTasks(ctx)
	if err != nil {
		wcs.logger.Warn("failed to list open tasks", "error", err)
		return
	}
	version := poolVersionOf(tasks)
	wcs.mu.Lock()
	if version != wcs.poolVersion {
		wcs.poolVersion = version
		clear(wcs.poolPrompted)
	}
	wcs.mu.Unlock()
	if len(tasks) == 0 {
		return
	}

	for _, rt := range wcs.engine.AgentRegistry.List() {
		agentID := rt.Profile.ID
		switch rt.GetStatus() {
		case agent.StatusOffline, agent.StatusWorking, agent.StatusReporting, agent.StatusSpeaking:
			continue
		}
		if wcs.hasOpenWork(ctx, agentID) {
			continue
		}
		wcs.mu.Lock()
		eligible := wcs.running &&
			wcs.active[agentID] < wcs.config.MaxConcurrentPerAgent &&
			wcs.poolPrompted[agentID] != version
		if eligible {
			wcs.poolPrompted[agentID] = version
			wcs.active[agentID]++
		}
		wcs.mu.Unlock()
		if !eligible {
			continue
		}
		rt := rt
		offer := tasks
		wcs.wg.Go(func() {
			defer wcs.release(agentID)
			wcs.offerPool(ctx, rt, offer)
		})
	}
}

// offerPool asks one idle agent whether it wants a pool card. The agent claims
// at most one; a "no suitable task" reply writes nothing.
func (wcs *WorkCycleScheduler) offerPool(ctx context.Context, rt *agent.Runtime, tasks []*repository.Task) {
	var b strings.Builder
	b.WriteString("You are idle. The board has unassigned tasks (the pool):\n")
	for i, t := range tasks {
		if i == maxPoolOffers {
			fmt.Fprintf(&b, "- … and %d more\n", len(tasks)-maxPoolOffers)
			break
		}
		fmt.Fprintf(&b, "- task_id=%s | %s | priority %d | room %s\n", t.ID, t.Title, t.Priority, t.RoomID)
	}
	b.WriteString("\nIf one of these fits your role, claim exactly one with corpit_claim_task and stop — it starts immediately. " +
		"If none fits, reply \"no suitable task\" and do nothing else.\n")

	wcs.logger.Info("offering pool to idle agent", "agent", rt.Profile.Name, "tasks", len(tasks))
	if _, err := rt.Chat(ctx, b.String()); err != nil {
		wcs.logger.Warn("pool offer failed", "agent", rt.Profile.ID, "error", err)
	}
}

// hasOpenWork reports whether the agent already owns unfinished work. A
// read failure counts as "has work": offering again later is harmless, a
// double assignment is not.
func (wcs *WorkCycleScheduler) hasOpenWork(ctx context.Context, agentID string) bool {
	tasks, err := wcs.engine.TaskManager.ListTasksByAssignee(ctx, agentID)
	if err != nil {
		return true
	}
	for _, t := range tasks {
		if t.Status == repository.TaskStatusAssigned || t.Status == repository.TaskStatusInProgress {
			return true
		}
	}
	return false
}

// poolVersionOf fingerprints the pool: size plus the newest update time. Any
// new card or status change bumps the version and re-opens offers.
func poolVersionOf(tasks []*repository.Task) string {
	var newest time.Time
	for _, t := range tasks {
		if t.UpdatedAt.After(newest) {
			newest = t.UpdatedAt
		}
	}
	return fmt.Sprintf("%d@%d", len(tasks), newest.UnixNano())
}

// retryBlocked requeues a blocked task once. Past the first failure the task
// stays blocked and its reviewer is woken once to reassign or cancel it —
// retrying forever would burn attempts on a problem the agent cannot solve.
func (wcs *WorkCycleScheduler) retryBlocked(ctx context.Context) {
	tasks, err := wcs.engine.TaskManager.ListTasks(ctx, new(repository.TaskStatusBlocked))
	if err != nil {
		return
	}
	for _, task := range tasks {
		if task.AssignedTo == "" {
			continue
		}
		if !wcs.subtasksDone(ctx, task) {
			continue
		}
		runs, err := wcs.engine.TaskManager.ListRuns(ctx, task.ID, 2)
		if err != nil || len(runs) == 0 {
			continue
		}
		latest := runs[0]
		if latest.Status != repository.TaskRunFailed && latest.Status != repository.TaskRunInterrupted {
			continue
		}
		failures := 0
		for _, run := range runs {
			if run.Status == repository.TaskRunFailed || run.Status == repository.TaskRunInterrupted {
				failures++
				continue
			}
			break
		}

		if failures == 1 {
			if err := wcs.engine.TaskManager.AssignTask(ctx, task.ID, task.AssignedTo); err != nil {
				wcs.logger.Warn("failed to requeue blocked task", "task", task.ID, "error", err)
				continue
			}
			wcs.logger.Info("retrying blocked task once", "task", task.ID, "agent", task.AssignedTo)
			wcs.sendRunEvent(task.RoomID, systemActor,
				fmt.Sprintf("'%s' failed once. Retrying automatically (attempt 2).", task.Title),
				TaskMessageMeta{TaskID: task.ID, Action: "auto_retry"})
			continue
		}

		wcs.mu.Lock()
		notified := wcs.blockedNotified[task.ID] == latest.ID
		if !notified {
			wcs.blockedNotified[task.ID] = latest.ID
		}
		wcs.mu.Unlock()
		if notified {
			continue
		}
		reason := latest.Error
		if reason == "" {
			reason = "the attempt did not finish"
		}
		content := fmt.Sprintf("Task '%s' is blocked after an automatic retry: %s. Reassign it with corpit_assign_task or cancel it — it will not retry again on its own.", task.Title, reason)
		wcs.engine.TaskManager.WakeReviewer(ctx, task, wcs.engine.TaskManager.ReviewerFor(ctx, task), content,
			TaskMessageMeta{TaskID: task.ID, Action: "blocked_escalated"})
	}
}

// selectBestAgent picks the best idle agent for a task using load balancing.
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

// executeWorkCycle runs one background attempt of task by agentID:
//  1. claim the task — assigned → in_progress by compare-and-swap; a parent
//     re-triggered in in_progress is claimed by its run row alone;
//  2. record a running attempt (at most one per task);
//  3. drive the agent's work loop under ThinkTimeout;
//  4. close the attempt with the report or the error and settle the task.
//
// Bookkeeping after the loop runs on a context detached from cancellation,
// so an attempt cut short by Stop still records its interruption.
func (wcs *WorkCycleScheduler) executeWorkCycle(ctx context.Context, agentID string, task *repository.Task) {
	tm := wcs.engine.TaskManager
	rt, ok := wcs.engine.AgentRegistry.Get(agentID)
	if !ok {
		wcs.logger.Error("agent not found for work cycle", "agent", agentID)
		return
	}

	switch task.Status {
	case repository.TaskStatusAssigned:
		if err := tm.UpdateTaskStatusFromBy(ctx, task, repository.TaskStatusInProgress, agentID); err != nil {
			// Another trigger, the agent's chat turn or a human moved the
			// task first — theirs to run.
			wcs.logger.Debug("work cycle claim lost", "task", task.ID, "error", err)
			return
		}
	case repository.TaskStatusInProgress:
		// A parent finishing after its subtasks: the run row is the claim.
	default:
		return
	}

	run, err := tm.StartRun(ctx, task.ID, agentID)
	if errors.Is(err, repository.ErrTaskRunActive) {
		wcs.logger.Debug("task already has a running attempt", "task", task.ID)
		return
	}
	if err != nil {
		// An attempt nobody can observe (no run for pollers or recovery)
		// must not run; hand the claim back as blocked.
		wcs.logger.Error("failed to record work-cycle run", "task", task.ID, "error", err)
		wcs.blockTask(context.WithoutCancel(ctx), task.ID, agentID)
		return
	}

	runCtx, cancelRun := context.WithCancelCause(ctx)
	notes := wcs.subtaskNotes(ctx, task.ID) + tm.StepProgressNotes(ctx, task.ID)
	wcs.mu.Lock()
	wcs.inflight[task.ID] = cancelRun
	wcs.mu.Unlock()
	unregister := func() {
		wcs.mu.Lock()
		delete(wcs.inflight, task.ID)
		wcs.mu.Unlock()
	}
	defer cancelRun(nil) // release runCtx resources once the attempt is booked

	wcs.sendRunEvent(task.RoomID, agentID, fmt.Sprintf("Starting work on '%s'.", task.Title),
		TaskMessageMeta{TaskID: task.ID, RunID: run.ID, Action: "run_started"})

	workCtx, cancel := runCtx, context.CancelFunc(func() {})
	if wcs.config.ThinkTimeout > 0 {
		workCtx, cancel = context.WithTimeoutCause(runCtx, wcs.config.ThinkTimeout,
			fmt.Errorf("%w after %s", errWorkCycleTimeout, wcs.config.ThinkTimeout))
	}
	defer cancel()

	wcs.logger.Info("starting work cycle",
		"agent", rt.Profile.Name, "agent_id", agentID,
		"task", task.Title, "task_id", task.ID, "run", run.ID)

	// Surface background work on the thinking page: the same agent.thinking
	// event the chat schedulers publish, with the task title as the trigger
	// context. The idle statusChange below clears the live bubble.
	if wcs.engine.EventBus != nil && task.RoomID != "" {
		wcs.engine.EventBus.Publish(Event{
			Type:    EventAgentThinking,
			RoomID:  task.RoomID,
			AgentID: agentID,
			Data:    map[string]string{"agent_id": agentID, "room_id": task.RoomID, "trigger_content": task.Title},
		})
	}

	report, err := rt.WorkOnTask(workCtx, task.ID, task.Title, task.Description, notes)
	unregister()
	// WorkOnTask leaves a successful agent in "reporting"; release it — and
	// publish the idle transition so the thinking page's live bubble ends
	// with the attempt instead of lingering to its 2-minute timeout.
	if rt.CompareAndSwapStatus(agent.StatusReporting, agent.StatusIdle) || rt.CompareAndSwapStatus(agent.StatusWorking, agent.StatusIdle) {
		if wcs.engine.EventBus != nil {
			wcs.engine.EventBus.Publish(Event{
				Type:    EventAgentStatusChange,
				RoomID:  task.RoomID,
				AgentID: agentID,
				Data:    agent.StatusIdle,
			})
		}
	}

	bookCtx := context.WithoutCancel(ctx)
	switch {
	case err != nil && ctx.Err() != nil:
		// The scheduler stopped (or the engine context ended) mid-attempt —
		// not the agent's failure.
		reason := fmt.Sprintf("interrupted: %v", context.Cause(runCtx))
		if ierr := tm.InterruptRun(bookCtx, run, reason); ierr != nil {
			wcs.logger.Error("failed to record interrupted run", "run", run.ID, "error", ierr)
		}
	case err != nil && errors.Is(context.Cause(runCtx), errTaskCancelled):
		// The task was cancelled mid-attempt; the run records why.
		if ierr := tm.InterruptRun(bookCtx, run, fmt.Sprintf("interrupted: %v", errTaskCancelled)); ierr != nil {
			wcs.logger.Error("failed to record cancelled run", "run", run.ID, "error", ierr)
		}
	case err != nil:
		if cause := context.Cause(workCtx); errors.Is(cause, errWorkCycleTimeout) {
			err = fmt.Errorf("%w: %w", cause, err)
		}
		wcs.failCycle(bookCtx, rt, task, run, err)
	default:
		wcs.completeCycle(bookCtx, agentID, task, run, report)
	}
}

// failCycle closes a failed attempt: the run carries the error, the room
// hears about it, and a task still in progress lands in blocked (never stuck
// in_progress; blocked → assigned requeues it).
func (wcs *WorkCycleScheduler) failCycle(ctx context.Context, rt *agent.Runtime, task *repository.Task, run *repository.TaskRun, workErr error) {
	agentID := rt.Profile.ID
	wcs.logger.Error("work cycle failed",
		"agent", rt.Profile.Name, "task", task.Title, "run", run.ID, "error", workErr)
	if err := wcs.engine.TaskManager.FinishRun(ctx, run, repository.TaskRunFailed, "", workErr.Error()); err != nil {
		wcs.logger.Error("failed to record failed run", "run", run.ID, "error", err)
	}
	wcs.sendRunEvent(task.RoomID, agentID,
		fmt.Sprintf("I encountered an error while working on '%s': %v", task.Title, workErr),
		TaskMessageMeta{TaskID: task.ID, RunID: run.ID, Action: "run_failed"})
	wcs.blockTask(ctx, task.ID, agentID)
}

// completeCycle closes a successful attempt: the run carries the report, the
// report is posted to the task room, and the task is settled.
func (wcs *WorkCycleScheduler) completeCycle(ctx context.Context, agentID string, task *repository.Task, run *repository.TaskRun, report string) {
	if err := wcs.engine.TaskManager.FinishRun(ctx, run, repository.TaskRunSucceeded, report, ""); err != nil {
		wcs.logger.Error("failed to record finished run", "run", run.ID, "error", err)
	}
	if report != "" {
		wcs.sendRunEvent(task.RoomID, agentID, report,
			TaskMessageMeta{TaskID: task.ID, RunID: run.ID, Action: "run_succeeded"})
	}
	wcs.settleCompletion(ctx, agentID, task, run)

	wcs.engine.EventBus.Publish(Event{
		Type:    EventAgentWorkDone,
		RoomID:  task.RoomID,
		AgentID: agentID,
		Data:    map[string]string{"agent_id": agentID, "report": report, "task_id": task.ID},
	})
	wcs.logger.Info("work cycle completed",
		"agent_id", agentID, "task", task.Title, "run", run.ID, "report_len", len(report))
}

// settleCompletion moves a task the agent left in in_progress to its final
// state — completed when the declared deliverables exist, in_review when they
// are missing (trust the filesystem, not self-reports). A parent with open
// subtasks stays in_progress until the last one completes and re-triggers it.
// A status the agent or a human already set is kept.
func (wcs *WorkCycleScheduler) settleCompletion(ctx context.Context, agentID string, task *repository.Task, run *repository.TaskRun) {
	tm := wcs.engine.TaskManager
	fresh, err := tm.GetTask(ctx, task.ID)
	if err != nil {
		wcs.logger.Error("failed to re-read task after work cycle", "task", task.ID, "error", err)
		return
	}
	if fresh.Status != repository.TaskStatusInProgress {
		return
	}
	if !wcs.subtasksDone(ctx, fresh) {
		wcs.sendRunEvent(fresh.RoomID, systemActor,
			fmt.Sprintf("Work on '%s' is waiting for its subtasks to complete.", fresh.Title),
			TaskMessageMeta{TaskID: task.ID, RunID: run.ID, Action: "run_waiting_subtasks"})
		return
	}

	missing := wcs.engine.taskArtifactGate(ctx, agentID, task.ID, artifactGateStageWorkCycle)
	if len(missing) > 0 {
		wcs.logger.Warn("task deliverables missing, diverting to review",
			"task", task.ID, "missing", missing)
		if err := tm.UpdateTaskStatusFromBy(ctx, fresh, repository.TaskStatusInReview, agentID); err != nil {
			wcs.logger.Error("failed to move task to in_review", "task", task.ID, "error", err)
		}
		wcs.sendRunEvent(fresh.RoomID, agentID,
			fmt.Sprintf("Work on '%s' finished, but declared deliverables are missing: %s. The task moved to review.",
				fresh.Title, strings.Join(missing, "、")),
			TaskMessageMeta{TaskID: task.ID, RunID: run.ID, Action: "run_succeeded", Status: string(repository.TaskStatusInReview)})
		return
	}
	// Deliverables check out: the claim still needs sign-off. The task moves
	// to review; the assignee's superior in the chain of command (the human
	// owner above the CEO) approves or rejects.
	if err := tm.UpdateTaskStatusFromBy(ctx, fresh, repository.TaskStatusInReview, agentID); err != nil {
		wcs.logger.Error("failed to move task to in_review", "task", task.ID, "error", err)
		return
	}
	wcs.sendRunEvent(fresh.RoomID, systemActor,
		fmt.Sprintf("Work on '%s' finished and is awaiting review.", fresh.Title),
		TaskMessageMeta{TaskID: task.ID, RunID: run.ID, Action: "run_awaiting_review", Status: string(repository.TaskStatusInReview)})
}

// blockTask moves a task still in progress to blocked.
func (wcs *WorkCycleScheduler) blockTask(ctx context.Context, taskID, agentID string) {
	fresh, err := wcs.engine.TaskManager.GetTask(ctx, taskID)
	if err != nil || fresh.Status != repository.TaskStatusInProgress {
		return
	}
	if err := wcs.engine.TaskManager.UpdateTaskStatusFromBy(ctx, fresh, repository.TaskStatusBlocked, agentID); err != nil {
		wcs.logger.Error("failed to block task", "task", taskID, "error", err)
	}
}

// sendRunEvent posts a run-lifecycle message to the task's room, carrying
// task and run IDs so the room and the board can correlate it. It uses a
// context detached from cancellation: lifecycle notices must land even when
// the attempt was cut short.
func (wcs *WorkCycleScheduler) sendRunEvent(roomID, senderID, content string, meta TaskMessageMeta) {
	if roomID == "" || wcs.engine.ChatRoomManager == nil {
		return
	}
	if _, err := wcs.engine.ChatRoomManager.SendTaskMessage(context.Background(), roomID, senderID, content, meta); err != nil {
		wcs.logger.Warn("failed to post work-cycle message", "room", roomID, "error", err)
	}
}

// subtaskNotes summarizes a task's subtasks and their latest results for the
// assignee's work prompt, so a parent resumed after its subtasks finished
// sees what they produced. It returns "" for a task without subtasks.
func (wcs *WorkCycleScheduler) subtaskNotes(ctx context.Context, taskID string) string {
	tm := wcs.engine.TaskManager
	subs, err := tm.ListSubtasks(ctx, taskID)
	if err != nil || len(subs) == 0 {
		return ""
	}
	ids := make([]string, 0, len(subs))
	for _, s := range subs {
		ids = append(ids, s.ID)
	}
	latest, err := tm.LatestRuns(ctx, ids)
	if err != nil {
		latest = nil
	}
	var b strings.Builder
	b.WriteString("\n## Subtasks\n")
	for i, s := range subs {
		if i == maxSubtaskNotes {
			fmt.Fprintf(&b, "- … and %d more\n", len(subs)-maxSubtaskNotes)
			break
		}
		fmt.Fprintf(&b, "- %s [%s]", s.Title, s.Status)
		if run, ok := latest[s.ID]; ok {
			text := run.Report
			if text == "" {
				text = run.Error
			}
			if text != "" {
				fmt.Fprintf(&b, " — %s", truncateRunes(text, maxSubtaskReportLen))
			}
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	return b.String()
}

// truncateRunes shortens s to at most n runes, appending an ellipsis when cut.
func truncateRunes(s string, n int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= n {
		return string(runes)
	}
	return string(runes[:n]) + "…"
}

// tryAssignNextTask attempts to assign the next pending task to an agent that
// just became available.
func (wcs *WorkCycleScheduler) tryAssignNextTask(ctx context.Context, availableAgentID string) {
	// Check if the agent can accept work.
	if !wcs.CanAcceptWork(availableAgentID) {
		return
	}

	// Look for created tasks that need assignment.
	tasks, err := wcs.engine.TaskManager.ListTasks(ctx, new(repository.TaskStatusCreated))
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
