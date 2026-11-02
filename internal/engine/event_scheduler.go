package engine

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// EventDrivenScheduler manages room conversations using event-driven dispatch.
// In planning phase it uses round-robin as a fallback; in execution and review
// phases agents are only invoked when relevant events occur.
type EventDrivenScheduler struct {
	roomID       string
	chatMgr      *ChatRoomManager
	taskMgr      *TaskManager
	registry     *AgentRegistry
	eventBus     *EventBus
	maxTurns     int
	contextLimit int
	turnCount    int

	thinkTimeout time.Duration
	idleTimeout  time.Duration
	lastActivity time.Time

	// streamOutput routes agent replies through ChatStream so the frontend
	// receives stream.delta / stream.end events as the model produces tokens
	// (DSN_29 P0-B). When false, invokeAgent uses the synchronous Chat path
	// and posts the final reply as a single SendMessage.
	streamOutput bool

	// Planning phase round-robin state
	planningStrategy ScheduleStrategy

	cancel     context.CancelFunc
	mu         sync.Mutex
	done       chan struct{}
	doneOnce   sync.Once
	subs       []Subscription
	logger     *slog.Logger
	corpLogger *slog.Logger // corp-level scheduler file log

	// contextAssembler + sceneSpec are wired by
	// Engine.StartEventDrivenConversation when the corp's feature flag
	// (FeaturesConfig.ContextAssemblerEnabled) is true (DSN_36 §6.2 B3.0).
	// When contextAssembler == nil, buildContextPrompt falls back to the
	// legacy inlined prompt builder — preserving the byte-equal contract
	// (feature flag OFF ⇒ zero change).
	//
	// The sceneSpec holds the base fields fixed at construction time
	// (ResolveSenderNames=true, IncludeTimestamp=false,
	// IncludeRoomPurpose=true, RoomType="" derived per-call). The Phase
	// field is per-call: step 2.1 will copy s.sceneSpec and override
	// Scene.Phase from the room's current phase before each Assemble call.
	contextAssembler *ctxasm.ContextAssemblerImpl
	sceneSpec        ctxasm.SceneSpec

	// memMgr is the optional episodic-write hook (PROD memory roadmap task A
	// P1); wired by Engine.StartEventDrivenConversation. nil keeps the
	// legacy no-memory behaviour.
	memMgr *memory.Manager

	// toolApproval is the optional room-scoped approval hook; wired by
	// Engine.StartEventDrivenConversation. When non-nil, invokeAgentWithMsgID
	// injects a per-turn ToolApprovalCallback (via Runtime.SetToolApprovalCallback)
	// so supervised-mode approvals carry this room's ID. nil keeps the
	// room-less boot-time provider callback.
	toolApproval *ToolApprovalManager
}

// SetMemoryManager wires the episodic-write hook (see memMgr).
func (s *EventDrivenScheduler) SetMemoryManager(m *memory.Manager) {
	s.memMgr = m
}

// SetToolApprovalManager wires the room-scoped tool-approval hook (see
// toolApproval). Engine.StartEventDrivenConversation is the only production
// caller; nil (or never called) keeps the room-less boot-time callback.
func (s *EventDrivenScheduler) SetToolApprovalManager(m *ToolApprovalManager) {
	s.toolApproval = m
}

// EventDrivenConfig holds configuration for the event-driven scheduler.
type EventDrivenConfig struct {
	MaxTurns         int
	ContextLimit     int
	PlanningStrategy ScheduleStrategy
	ThinkTimeout     time.Duration
	IdleTimeout      time.Duration
	// StreamOutput routes agent replies through ChatStream so the frontend
	// receives stream.delta / stream.end events as the model produces tokens.
	// Mirrors AutoChatConfig.StreamOutput (DSN_29 P0-B). Default true.
	StreamOutput bool
}

// DefaultEventDrivenConfig returns sensible defaults.
func DefaultEventDrivenConfig() EventDrivenConfig {
	return EventDrivenConfig{
		MaxTurns:         50,
		ContextLimit:     20,
		PlanningStrategy: &PriorityRoundRobin{},
		ThinkTimeout:     120 * time.Second,
		IdleTimeout:      30 * time.Minute,
		// Default true to match AutoChatConfig — event-driven rooms stream by
		// default unless the corp's settings explicitly disable it.
		StreamOutput: true,
	}
}

// NewEventDrivenScheduler creates an event-driven scheduler for a room.
func NewEventDrivenScheduler(
	roomID string,
	cfg EventDrivenConfig,
	chatMgr *ChatRoomManager,
	taskMgr *TaskManager,
	registry *AgentRegistry,
	eventBus *EventBus,
) *EventDrivenScheduler {
	return &EventDrivenScheduler{
		roomID:           roomID,
		chatMgr:          chatMgr,
		taskMgr:          taskMgr,
		registry:         registry,
		eventBus:         eventBus,
		maxTurns:         cfg.MaxTurns,
		contextLimit:     cfg.ContextLimit,
		planningStrategy: cfg.PlanningStrategy,
		thinkTimeout:     cfg.ThinkTimeout,
		idleTimeout:      cfg.IdleTimeout,
		streamOutput:     cfg.StreamOutput,
		lastActivity:     time.Now(),
		done:             make(chan struct{}),
		logger:           slog.With("component", "event_scheduler", "room", roomID),
	}
}

// WithCorpLogger sets a corp-level file logger for persistent scheduler logs.
func (s *EventDrivenScheduler) WithCorpLogger(l *slog.Logger) *EventDrivenScheduler {
	s.corpLogger = l.With("component", "event_scheduler", "room", s.roomID)
	return s
}

// SetContextAssembler wires the ContextAssembler delegation path on this
// scheduler (DSN_36 §6.2 B3.0). When assembl is non-nil, buildContextPrompt
// delegates to assembl.Assemble using the supplied sceneSpec; when nil,
// the legacy inlined prompt builder runs unchanged.
//
// The sceneSpec must mirror the legacy EventDrivenScheduler behaviour so
// that feature flag ON produces a byte-equal prompt (DSN_36 §6.3):
//
//   - ResolveSenderNames: true  (EventDrivenScheduler resolves via agentRepo)
//   - IncludeTimestamp:   false (no "[HH:MM]" prefix)
//   - IncludeRoomPurpose: true  (Purpose printed when non-empty)
//   - RoomType: "" (derived per-call from room.IsDirect())
//   - Phase: ""   (left empty at construction; step 2.1 will override
//     per-call from the room's current phase in
//     AssembleRequest.Scene.Phase)
//
// Engine.StartEventDrivenConversation is the only caller; it constructs the
// assembler + spec once when the corp's feature flag is on, and skips the
// call entirely when off, so a zero-value *EventDrivenScheduler keeps the
// legacy path by default.
func (s *EventDrivenScheduler) SetContextAssembler(assembl *ctxasm.ContextAssemblerImpl, sceneSpec ctxasm.SceneSpec) {
	s.contextAssembler = assembl
	s.sceneSpec = sceneSpec
}

// logCorp writes to the corp-level scheduler log file if available.
func (s *EventDrivenScheduler) logCorp(level slog.Level, msg string, args ...any) {
	if s.corpLogger == nil {
		return
	}
	switch level {
	case slog.LevelDebug:
		s.corpLogger.Debug(msg, args...)
	case slog.LevelInfo:
		s.corpLogger.Info(msg, args...)
	case slog.LevelWarn:
		s.corpLogger.Warn(msg, args...)
	case slog.LevelError:
		s.corpLogger.Error(msg, args...)
	}
}

// Start subscribes to relevant events and begins the scheduler.
//
// Concurrency contract (audit C1): Start takes s.mu to write cancel/subs,
// and closes done inside the lock in Stop — the lock totally orders the two,
// so either Start's subscriptions are visible to a later Stop's snapshot
// (clean teardown) or Stop's done-closing is visible to a later Start
// (no-op). A Start arriving after Stop must not resurrect a scheduler that a
// concurrent StopRoom already removed from the registry — that would leak
// six subscriptions and an idle monitor forever (zombie scheduler).
func (s *EventDrivenScheduler) Start(ctx context.Context) {
	s.mu.Lock()
	select {
	case <-s.done:
		s.mu.Unlock()
		s.logger.Warn("start on stopped scheduler ignored")
		return
	default:
	}
	ctx, s.cancel = context.WithCancel(ctx)

	// Subscribe to events that can trigger agent invocations
	s.subs = append(s.subs, s.eventBus.Subscribe(EventRoomMessage, s.onRoomMessage))
	s.subs = append(s.subs, s.eventBus.Subscribe(EventTaskAssigned, s.onTaskAssigned))
	s.subs = append(s.subs, s.eventBus.Subscribe(EventTaskDepResolved, s.onDependencyResolved))
	s.subs = append(s.subs, s.eventBus.Subscribe(EventAgentWorkDone, s.onAgentWorkDone))
	s.subs = append(s.subs, s.eventBus.Subscribe(EventRoomPhaseChanged, s.onPhaseChanged))
	s.subs = append(s.subs, s.eventBus.Subscribe(EventAgentJoinedRoom, s.onAgentJoined))
	s.mu.Unlock()

	// Start idle timeout monitor
	go s.idleMonitor(ctx)

	s.logger.Info("event-driven scheduler started")
	s.logCorp(slog.LevelInfo, "started")
}

// Stop gracefully shuts down the scheduler. done is closed under s.mu so a
// concurrent Start either observes it (no-op) or has fully registered its
// subscriptions before the snapshot below takes them; unsubscribe/cancel run
// outside the lock because they may block.
func (s *EventDrivenScheduler) Stop() {
	s.mu.Lock()
	s.doneOnce.Do(func() { close(s.done) })
	subs := s.subs
	s.subs = nil
	cancel := s.cancel
	s.cancel = nil
	s.mu.Unlock()

	for _, sub := range subs {
		s.eventBus.Unsubscribe(sub)
	}
	if cancel != nil {
		cancel()
	}
	s.logger.Info("event-driven scheduler stopped")
	s.logCorp(slog.LevelInfo, "stopped", "turns", s.TurnCount())
}

// Done returns a channel closed when the scheduler finishes.
func (s *EventDrivenScheduler) Done() <-chan struct{} {
	return s.done
}

// TurnCount returns the number of turns completed.
func (s *EventDrivenScheduler) TurnCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnCount
}

// --- Event Handlers ---

func (s *EventDrivenScheduler) onRoomMessage(evt Event) {
	if evt.RoomID != s.roomID {
		return
	}
	msg, ok := evt.Data.(*repository.Message)
	if !ok {
		return
	}
	// Don't react to system messages or our own agent responses
	if msg.SenderID == "system" {
		return
	}

	s.mu.Lock()
	s.lastActivity = time.Now()
	s.mu.Unlock()

	ctx := context.Background()
	phase, err := s.chatMgr.GetRoomPhase(ctx, s.roomID)
	if err != nil {
		s.logger.Error("failed to get room phase", "error", err)
		return
	}

	switch phase {
	case repository.RoomPhasePlanning:
		// In planning, use round-robin strategy for discussion
		s.handlePlanningMessage(ctx, msg)
	case repository.RoomPhaseExecution:
		// In execution, only respond to @mentions or human messages
		s.handleExecutionMessage(ctx, msg)
	case repository.RoomPhaseReview:
		// In review, only trigger reviewer agents
		s.handleReviewMessage(ctx, msg)
	}
}

func (s *EventDrivenScheduler) onTaskAssigned(evt Event) {
	data, ok := evt.Data.(map[string]string)
	if !ok {
		return
	}
	agentID := data["agent_id"]
	taskID := data["task_id"]
	if agentID == "" || taskID == "" {
		return
	}

	// Check if this task is associated with our room
	ctx := context.Background()
	task, err := s.taskMgr.GetTask(ctx, taskID)
	if err != nil || task.RoomID != s.roomID {
		return
	}

	s.logger.Info("task assigned to agent in room", "agent", agentID, "task", taskID)
	s.logCorp(slog.LevelInfo, "task_assigned", "agent", agentID, "task", taskID)

	// In execution phase, trigger agent to start working
	phase, _ := s.chatMgr.GetRoomPhase(ctx, s.roomID)
	if phase == repository.RoomPhaseExecution {
		go s.triggerAgentWork(ctx, agentID, task)
	}
}

func (s *EventDrivenScheduler) onDependencyResolved(evt Event) {
	if evt.RoomID != s.roomID {
		return
	}
	data, ok := evt.Data.(map[string]string)
	if !ok {
		return
	}
	agentID := data["agent_id"]
	if agentID == "" {
		return
	}

	ctx := context.Background()
	s.logger.Info("dependency resolved, triggering agent", "agent", agentID)
	s.logCorp(slog.LevelInfo, "dependency_resolved", "agent", agentID)

	// Find the agent's pending task and trigger work
	tasks, err := s.taskMgr.ListTasksByAssignee(ctx, agentID)
	if err != nil {
		return
	}
	for _, task := range tasks {
		if task.RoomID == s.roomID && task.Status == repository.TaskStatusAssigned {
			go s.triggerAgentWork(ctx, agentID, task)
			break
		}
	}
}

func (s *EventDrivenScheduler) onAgentWorkDone(evt Event) {
	if evt.RoomID != s.roomID {
		return
	}
	data, ok := evt.Data.(map[string]string)
	if !ok {
		return
	}
	agentID := data["agent_id"]
	report := data["report"]

	if agentID == "" || report == "" {
		return
	}

	ctx := context.Background()
	s.logger.Info("agent work completed, posting report", "agent", agentID)
	s.logCorp(slog.LevelInfo, "agent_work_done", "agent", agentID, "report_len", len(report))

	// Post the work report to the room
	_, err := s.chatMgr.SendMessage(ctx, s.roomID, agentID, report, repository.MessageTypeText)
	if err != nil {
		s.logger.Error("failed to post work report", "agent", agentID, "error", err)
	} else {
		recordEpisodicReply(ctx, s.memMgr, s.chatMgr, s.logger, s.roomID, agentID, report)
	}

	s.mu.Lock()
	s.turnCount++
	s.mu.Unlock()
}

func (s *EventDrivenScheduler) onPhaseChanged(evt Event) {
	if evt.RoomID != s.roomID {
		return
	}
	data, ok := evt.Data.(map[string]string)
	if !ok {
		return
	}
	newPhase := data["to"]
	s.logger.Info("room phase changed", "new_phase", newPhase)
	s.logCorp(slog.LevelInfo, "phase_changed", "phase", newPhase)

	if newPhase == string(repository.RoomPhaseExecution) {
		// Trigger all assigned agents to start working
		go s.triggerAllAssignedAgents()
	}
}

// onAgentJoined triggers the newly joined agent to introduce themselves during
// the planning phase. In execution/review phases the join is noted but the agent
// is not auto-invoked to avoid disrupting ongoing work.
func (s *EventDrivenScheduler) onAgentJoined(evt Event) {
	if evt.RoomID != s.roomID {
		return
	}
	agentID := evt.AgentID
	if agentID == "" {
		return
	}

	s.mu.Lock()
	s.lastActivity = time.Now()
	s.mu.Unlock()

	ctx := context.Background()
	phase, err := s.chatMgr.GetRoomPhase(ctx, s.roomID)
	if err != nil {
		return
	}

	// Only auto-invoke during planning phase
	if phase != repository.RoomPhasePlanning {
		return
	}

	if s.checkTermination() {
		return
	}

	s.logger.Info("agent joined, triggering introduction", "agent", agentID)
	go func() {
		if err := s.invokeAgent(context.Background(), agentID); err != nil {
			s.logger.Error("agent join invocation failed", "agent", agentID, "error", err)
		}
	}()
}

// --- Phase-specific message handling ---

func (s *EventDrivenScheduler) handlePlanningMessage(ctx context.Context, msg *repository.Message) {
	if s.checkTermination() {
		return
	}

	// Only invoke all agents for human messages; agent replies should
	// not re-trigger a full round of invocations.
	if _, isAgent := s.registry.Get(msg.SenderID); isAgent {
		return
	}

	members, err := s.chatMgr.ListMembers(ctx, s.roomID)
	if err != nil || len(members) == 0 {
		s.logger.Warn("no members to invoke", "room", s.roomID, "error", err)
		s.logCorp(slog.LevelWarn, "no_members", "room", s.roomID)
		return
	}

	// Invoke all member agents concurrently (excluding the sender).
	invoked := 0
	for _, member := range members {
		if member.AgentID == msg.SenderID {
			continue
		}
		// Skip agents that are already thinking to avoid redundant invocations.
		if rt, ok := s.registry.Get(member.AgentID); ok && rt.GetStatus() == agent.StatusThinking {
			s.logger.Debug("skipping busy agent", "agent", member.AgentID)
			s.logCorp(slog.LevelDebug, "skip_busy_agent", "agent", member.AgentID)
			continue
		}
		invoked++
		go func(agentID string) {
			if err := s.invokeAgent(context.Background(), agentID); err != nil {
				s.logger.Error("agent invocation failed", "agent", agentID, "error", err)
			}
		}(member.AgentID)
	}
	s.logCorp(slog.LevelInfo, "planning_invoke",
		"members", len(members), "invoked", invoked, "sender", msg.SenderID)
}

func (s *EventDrivenScheduler) handleExecutionMessage(ctx context.Context, msg *repository.Message) {
	if s.checkTermination() {
		return
	}

	// Only respond to @mentions or user messages during execution
	if IsHumanSender(msg.SenderID) {
		// Human message: invoke the most relevant agent
		members, err := s.chatMgr.ListMembers(ctx, s.roomID)
		if err != nil || len(members) == 0 {
			return
		}
		// Use planning strategy to pick someone to respond to human
		room, _ := s.chatMgr.GetRoom(ctx, s.roomID)
		nextAgent, err := s.planningStrategy.NextSpeaker(ctx, room, members, msg, s.registry)
		if err != nil || nextAgent == "" {
			return
		}
		go func() {
			if err := s.invokeAgent(context.Background(), nextAgent); err != nil {
				s.logger.Error("agent invocation failed", "agent", nextAgent, "error", err)
			}
		}()
		return
	}

	// Check for @mentions (DSN_31 §3.5 — unified ExtractMentions helper
	// replaces the per-scheduler local implementation; first-name/alias
	// resolution is now consistent across all 4 scheduler paths).
	mentionedAgents := MentionIDs(ExtractMentions(msg.Content, s.registry))
	s.publishMentionEvents(msg)
	for _, agentID := range mentionedAgents {
		aid := agentID
		go func() {
			if err := s.invokeAgent(context.Background(), aid); err != nil {
				s.logger.Error("mentioned agent invocation failed", "agent", aid, "error", err)
			}
		}()
	}
}

func (s *EventDrivenScheduler) handleReviewMessage(ctx context.Context, msg *repository.Message) {
	if s.checkTermination() {
		return
	}

	// In review, similar to execution: respond to @mentions and user input
	if IsHumanSender(msg.SenderID) {
		members, err := s.chatMgr.ListMembers(ctx, s.roomID)
		if err != nil || len(members) == 0 {
			return
		}
		// Pick the highest-ranking member to respond
		room, _ := s.chatMgr.GetRoom(ctx, s.roomID)
		nextAgent, err := s.planningStrategy.NextSpeaker(ctx, room, members, msg, s.registry)
		if err != nil || nextAgent == "" {
			return
		}
		go func() {
			if err := s.invokeAgent(context.Background(), nextAgent); err != nil {
				s.logger.Error("reviewer invocation failed", "agent", nextAgent, "error", err)
			}
		}()
		return
	}

	mentionedAgents := MentionIDs(ExtractMentions(msg.Content, s.registry))
	s.publishMentionEvents(msg)
	for _, agentID := range mentionedAgents {
		aid := agentID
		go func() {
			if err := s.invokeAgent(context.Background(), aid); err != nil {
				s.logger.Error("mentioned agent invocation failed", "agent", aid, "error", err)
			}
		}()
	}
}

// --- Core operations ---

func (s *EventDrivenScheduler) invokeAgent(ctx context.Context, agentID string) (retErr error) {
	return s.invokeAgentWithMsgID(ctx, agentID, repository.NewID())
}

// RetryAgent re-triggers a single agent's reply using a pre-allocated message
// ID (DSN_30 §5.6.3). It is the manual-retry entry point: it bypasses the
// "triggered by EventRoomMessage" step and calls the same invokeAgent path
// with the provided newMsgID so the frontend can correlate agent.retry /
// agent.failed / stream.delta / stream.end events.
//
// trigger is unused on this scheduler (the event-driven invokeAgent builds
// its context from the room's message history directly), but is accepted to
// satisfy the retryCapableScheduler interface contract.
func (s *EventDrivenScheduler) RetryAgent(ctx context.Context, agentID string, _ *repository.Message, newMsgID string) error {
	return s.invokeAgentWithMsgID(ctx, agentID, newMsgID)
}

// invokeAgentWithMsgID is the core invocation path parameterized by the
// streaming message ID. invokeAgent passes a fresh NewID(); RetryAgent passes
// the engine-allocated newMsgID so the HTTP response's message_id matches the
// subsequent SSE events (DSN_30 §5.6).
func (s *EventDrivenScheduler) invokeAgentWithMsgID(ctx context.Context, agentID, streamMsgID string) (retErr error) {
	rt, ok := s.registry.Get(agentID)
	if !ok {
		return fmt.Errorf("agent not found in registry: %s", agentID)
	}

	// CAS slot-claim: proceed only when the idle → thinking swap succeeds.
	// CAS failure means another goroutine already claimed this agent
	// (thinking/speaking/...); return nil directly — "already claimed" is
	// normal dedup semantics, not an error. The callers (several
	// `go func(){ s.invokeAgent(...) }()` sites in event_scheduler) only log
	// errors without distinguishing nil from err anyway, so there is no
	// semantic regression.
	//
	// This replaces the old line-478 rt.SetStatus(agent.StatusThinking) by
	// fusing "check + claim" into a single atomic operation, eliminating for
	// good the TOCTOU window between the line-375 pre-check and the SetStatus
	// here (two goroutines could both pass the idle check).
	// The line-375 pre-check is kept (a perf optimization that avoids needless
	// goroutine startups); the CAS is the correctness guarantee.
	if !rt.CompareAndSwapStatus(agent.StatusIdle, agent.StatusThinking) {
		s.logger.Debug("invoke skipped: agent already busy", "agent", agentID)
		s.logCorp(slog.LevelDebug, "invoke_skipped_busy", "agent", agentID)
		return nil
	}

	// After a successful CAS the status is already thinking. If
	// buildContextPrompt fails we must explicitly roll back to idle — the
	// publishIdle defer below is not registered yet (the defer is set only
	// after the CAS), so it cannot backstop us; otherwise the agent would be
	// stuck in thinking forever.
	contextPrompt, err := s.buildContextPrompt(ctx, agentID)
	if err != nil {
		rt.SetStatus(agent.StatusIdle)
		return fmt.Errorf("build context: %w", err)
	}

	rt.ResetToolMessageSent()
	rt.WithCurrentRoom(s.roomID)
	s.eventBus.Publish(Event{
		Type:    EventAgentStatusChange,
		AgentID: agentID,
		Data:    agent.StatusThinking,
	})
	s.eventBus.Publish(Event{
		Type:    EventAgentThinking,
		RoomID:  s.roomID,
		AgentID: agentID,
		Data:    map[string]string{"agent_id": agentID, "room_id": s.roomID},
	})

	// publishIdle notifies the frontend that this agent is no longer thinking.
	// Deferred so cleanup is guaranteed even on panic; it runs exactly once
	// (here), so no double-publish guard is needed.
	publishIdle := func() {
		rt.SetStatus(agent.StatusIdle)
		s.eventBus.Publish(Event{
			Type:    EventAgentStatusChange,
			RoomID:  s.roomID,
			AgentID: agentID,
			Data:    agent.StatusIdle,
		})
	}
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("panic in invokeAgent", "agent", agentID, "panic", r)
			s.logCorp(slog.LevelError, "invoke_panic", "agent", agentID, "panic", fmt.Sprintf("%v", r))
			retErr = fmt.Errorf("invokeAgent panic: %v", r)
		}
		publishIdle()
	}()

	// Explicit decide stage (decide→answer pipeline split), group rooms only.
	// Backends exposing provider.ReplyDecider (the LangChain fixed graph) get
	// a decision-only LLM call BEFORE the answer invocation; a SILENCE
	// decision short-circuits to the same outcome a [PASS] response would
	// produce (EventAgentPassed, no persisted message). Claude SDK and
	// direct-API providers return ok=false here and behave exactly as before
	// — the [PASS] footer in the prompt remains their decision mechanism and
	// a safety net for decide-REPLY false positives. Decide-stage errors fail
	// open (proceed to the answer, preserving pre-split behavior).
	isDirect := s.chatMgr.IsDirectRoom(ctx, s.roomID)
	if !isDirect {
		dec, ok, decErr := rt.DecideReply(ctx, buildReplyDecideContext(ctx, s.chatMgr, s.registry, s.roomID, rt, s.contextLimit))
		switch {
		case !ok:
			// No explicit decide stage for this backend — zero behavior change.
		case decErr != nil:
			s.logger.Warn("decide stage failed, proceeding to answer", "agent", agentID, "error", decErr)
			s.logCorp(slog.LevelWarn, "decide_error_fail_open", "agent", agentID, "error", decErr.Error())
		case dec != nil && !dec.Reply:
			s.logger.Info("agent silenced by decide stage", "agent", agentID, "reason", dec.Reason)
			s.logCorp(slog.LevelInfo, "agent_passed", "agent", agentID, "reason", "decide_silence")
			s.eventBus.Publish(Event{
				Type:    EventAgentPassed,
				RoomID:  s.roomID,
				AgentID: agentID,
				Data:    map[string]string{"agent_id": agentID, "room_id": s.roomID},
			})
			// No stream.end needed: unlike the [PASS] path, no tokens were
			// ever streamed, so there is no in-flight bubble to clean up.
			return nil
		}
	}

	chatCtx := ctx
	if s.thinkTimeout > 0 {
		var cancel context.CancelFunc
		chatCtx, cancel = context.WithTimeout(ctx, s.thinkTimeout)
		defer cancel()
	}

	s.logCorp(slog.LevelInfo, "invoking_agent", "agent", agentID, "prompt_len", len(contextPrompt), "stream", s.streamOutput)
	chatStart := time.Now()

	// DSN_29 P0-B: pick the streaming or sync chat path based on the per-room
	// config. The streaming path pre-allocates a message ID and publishes
	// stream.delta events as the model emits tokens; the sync path issues a
	// single Chat call and posts the assembled reply once it returns. Both
	// paths converge on the same PASS-handling + SendMessage + turn bookkeeping
	// logic below so behavior is identical except for the live delta delivery.
	//
	// DSN_30 §5.2.2: both paths share a retryMsgID (the streaming path already
	// pre-allocated one; the sync path now also pre-allocates so the frontend's
	// streamingMessages Map can associate agent.retry / agent.failed events
	// even when no stream.delta ever fires). A retry callback is injected so
	// provider-layer retries surface as agent.retry events; on failure the
	// helper publishes agent.failed (cancelled errors are silent).
	var response string
	rt.SetRetryCallback(s.buildRetryCallback(agentID, streamMsgID))
	defer rt.SetRetryCallback(nil)
	// Room-scoped approval callback (supervised mode): publishes approval
	// requests carrying this room's ID. Ignored by providers not in
	// supervised mode; the defer-clear prevents leaking into the next turn.
	if s.toolApproval != nil {
		rt.SetToolApprovalCallback(s.toolApproval.RoomScopedCallback(s.roomID, agentID, s.chatMgr.AgentDisplayName(ctx, agentID)))
	}
	defer rt.SetToolApprovalCallback(nil)
	if s.streamOutput {
		onDelta := func(delta string, blockType string) {
			s.eventBus.Publish(Event{
				Type:    EventStreamDelta,
				RoomID:  s.roomID,
				AgentID: agentID,
				Data: map[string]string{
					"message_id": streamMsgID,
					"delta":      delta,
					"block_type": blockType,
				},
			})
		}
		chatResult, streamErr := rt.ChatStream(chatCtx, contextPrompt, onDelta, nil)
		chatElapsed := time.Since(chatStart)
		if streamErr != nil {
			s.logger.Error("agent chat stream failed", "agent", agentID, "error", streamErr)
			s.logCorp(slog.LevelError, "agent_chat_error", "agent", agentID, "elapsed_ms", chatElapsed.Milliseconds(), "error", streamErr.Error(), "stream", true)
			s.handleAgentFailure(agentID, streamMsgID, streamErr, true)
			return fmt.Errorf("agent chat: %w", streamErr)
		}
		response = chatResult.Response
	} else {
		var chatErr error
		response, chatErr = rt.Chat(chatCtx, contextPrompt)
		chatElapsed := time.Since(chatStart)
		if chatErr != nil {
			s.logger.Error("agent chat failed", "agent", agentID, "error", chatErr)
			s.logCorp(slog.LevelError, "agent_chat_error", "agent", agentID, "elapsed_ms", chatElapsed.Milliseconds(), "error", chatErr.Error(), "stream", false)
			s.handleAgentFailure(agentID, streamMsgID, chatErr, s.streamOutput)
			return fmt.Errorf("agent chat: %w", chatErr)
		}
	}
	chatElapsed := time.Since(chatStart)

	// Detect pass signal — agent has nothing to add; suppress message.
	// In direct (1-on-1) rooms, PASS is never allowed; strip the token if present.
	// (isDirect was computed above for the decide-stage gate.)
	if IsPassResponse(response) {
		if isDirect {
			// Strip the [PASS] token so we don't swallow the reply in DMs.
			response = stripPassToken(response)
			if response == "" {
				// Agent only said [PASS] with no content — should not happen in DMs
				// but as a safety net we log and return. When streaming, emit a
				// stream.end with empty content so the frontend replaces any
				// in-flight streaming bubble rather than leaving it dangling.
				s.logger.Warn("agent returned bare PASS in direct room, suppressing", "agent", agentID)
				if s.streamOutput {
					s.publishStreamEnd(agentID, streamMsgID, "")
				}
				return nil
			}
		} else {
			s.logger.Info("agent passed", "agent", agentID)
			s.logCorp(slog.LevelInfo, "agent_passed", "agent", agentID, "elapsed_ms", chatElapsed.Milliseconds())
			s.eventBus.Publish(Event{
				Type:    EventAgentPassed,
				RoomID:  s.roomID,
				AgentID: agentID,
				Data:    map[string]string{"agent_id": agentID, "room_id": s.roomID},
			})
			// PASS in a group room: no persisted message. If we already streamed
			// the [PASS] token to the frontend, emit stream.end with empty
			// content so the bubble is cleaned up.
			if s.streamOutput {
				s.publishStreamEnd(agentID, streamMsgID, "")
			}
			return nil
		}
	}

	// Only post response if the agent didn't already send a message via a tool
	if response != "" && !rt.DidSendToolMessage() {
		_, err = s.chatMgr.SendMessage(ctx, s.roomID, agentID, response, repository.MessageTypeText)
		if err != nil {
			return fmt.Errorf("post response: %w", err)
		}
		recordEpisodicReply(ctx, s.memMgr, s.chatMgr, s.logger, s.roomID, agentID, response)
	}

	// Streaming path: publish stream.end so the frontend swaps the streaming
	// bubble for the persisted message (mirrors auto_chat_scheduler). Skip when
	// the agent posted via tool — DidSendToolMessage means the bubble wasn't
	// user-facing anyway.
	if s.streamOutput {
		s.publishStreamEnd(agentID, streamMsgID, response)
	}

	s.logCorp(slog.LevelInfo, "agent_responded",
		"agent", agentID,
		"elapsed_ms", chatElapsed.Milliseconds(),
		"response_len", len(response),
		"tool_msg_sent", rt.DidSendToolMessage(),
		"stream", s.streamOutput)

	s.mu.Lock()
	s.turnCount++
	s.lastActivity = time.Now()
	s.mu.Unlock()

	return nil
}

// publishStreamEnd emits a stream.end event carrying the final assembled
// reply text. The frontend uses it to replace the in-flight streaming bubble
// with the persisted message (or to clean it up when content is empty, e.g.
// a stripped [PASS] token).
func (s *EventDrivenScheduler) publishStreamEnd(agentID, streamMsgID, content string) {
	s.eventBus.Publish(Event{
		Type:    EventStreamEnd,
		RoomID:  s.roomID,
		AgentID: agentID,
		Data: map[string]string{
			"message_id": streamMsgID,
			"content":    content,
		},
	})
}

// buildRetryCallback constructs a provider.RetryCallback that publishes
// agent.retry events on each retry attempt (DSN_30 §5.2.2). The closure
// captures roomID, agentID and the pre-allocated messageID so the frontend's
// streamingMessages Map can correlate retries with the streaming bubble.
//
// The category is computed from the triggering error so the frontend can
// localize the retry hint (e.g. "rate_limited" → "AI 服务繁忙", i.e. "AI service busy").
func (s *EventDrivenScheduler) buildRetryCallback(agentID, messageID string) provider.RetryCallback {
	return func(attempt, maxAttempts int, err error, willRetry bool) {
		info := provider.ClassifyError(err)
		s.eventBus.Publish(Event{
			Type:    EventAgentRetry,
			RoomID:  s.roomID,
			AgentID: agentID,
			Data: map[string]any{
				"message_id":   messageID,
				"attempt":      attempt,
				"max_attempts": maxAttempts,
				"category":     string(info.Category),
				"will_retry":   willRetry,
			},
		})
	}
}

// handleAgentFailure is the central failure dispatcher for the
// EventDrivenScheduler (DSN_30 §5.2.2). It classifies the error and publishes
// either:
//   - cancelled (silent): a stream.end with empty content so the frontend
//     deletes any in-flight streaming bubble. No agent.failed event fires —
//     the user explicitly cancelled, so showing an error banner would be noise.
//   - rate_limited / max_turns / unknown: an agent.failed event so the
//     frontend can render a failure bubble with retry button (when retryable).
//
// streamOutput controls whether the silent-cancel branch emits stream.end
// (only the streaming path pre-allocated a bubble that needs cleanup).
func (s *EventDrivenScheduler) handleAgentFailure(agentID, messageID string, err error, streamOutput bool) {
	info := provider.ClassifyError(err)
	if info.Category == provider.ErrCatCancelled {
		// Silent cleanup: cancelled errors never produce an error banner.
		if streamOutput {
			s.publishStreamEnd(agentID, messageID, "")
		}
		return
	}
	s.eventBus.Publish(Event{
		Type:    EventAgentFailed,
		RoomID:  s.roomID,
		AgentID: agentID,
		Data: map[string]any{
			"message_id": messageID,
			"category":   string(info.Category),
			"message":    info.Message,
			"retryable":  info.Retryable,
		},
	})
}

func (s *EventDrivenScheduler) triggerAgentWork(ctx context.Context, agentID string, task *repository.Task) {
	rt, ok := s.registry.Get(agentID)
	if !ok {
		s.logger.Error("agent not found for work", "agent", agentID)
		return
	}

	s.logger.Info("triggering agent work", "agent", agentID, "task", task.Title)
	s.logCorp(slog.LevelInfo, "trigger_work", "agent", agentID, "task", task.Title, "task_id", task.ID)

	report, err := rt.WorkOnTask(ctx, task.ID, task.Title, task.Description)
	if err != nil {
		s.logger.Error("agent work failed", "agent", agentID, "error", err)
		report = fmt.Sprintf("I encountered an error while working on '%s': %v", task.Title, err)
	}

	rt.SetStatus(agent.StatusIdle)

	// Publish work done event — the onAgentWorkDone handler will post to room
	s.eventBus.Publish(Event{
		Type:    EventAgentWorkDone,
		RoomID:  s.roomID,
		AgentID: agentID,
		Data:    map[string]string{"agent_id": agentID, "report": report, "task_id": task.ID},
	})
}

func (s *EventDrivenScheduler) triggerAllAssignedAgents() {
	ctx := context.Background()
	members, err := s.chatMgr.ListMembers(ctx, s.roomID)
	if err != nil {
		return
	}

	for _, m := range members {
		tasks, err := s.taskMgr.ListTasksByAssignee(ctx, m.AgentID)
		if err != nil {
			continue
		}
		for _, task := range tasks {
			if task.RoomID == s.roomID && (task.Status == repository.TaskStatusAssigned || task.Status == repository.TaskStatusInProgress) {
				t := task
				aid := m.AgentID
				go s.triggerAgentWork(ctx, aid, t)
				break // one task per agent at a time
			}
		}
	}
}

func (s *EventDrivenScheduler) buildContextPrompt(ctx context.Context, agentID string) (string, error) {
	// Feature flag ON path (DSN_36 §6.2 step 2.1): delegate to
	// ContextAssembler when Engine wired one in. The assembler's
	// fetchLimit matches s.contextLimit and its history budget is sized so
	// compaction never triggers — producing a byte-equal prompt to the
	// legacy path below (DSN_36 §6.3).
	//
	// Unlike RoomScheduler (step 1.3), EventDrivenScheduler must override
	// Scene.Phase per-call: the legacy group path always renders
	// "[Chat Room Conversation — Phase: {phase}]" with the room's current
	// phase, so the assembler needs the same value in scene.Phase to match.
	// The DB schema guarantees phase is never empty (NOT NULL DEFAULT
	// 'planning' CHECK(phase IN ('planning','execution','review'))), so the
	// sceneLabel branch that omits the Phase tag (Phase == "") is
	// unreachable for a valid room — byte-equality holds.
	if s.contextAssembler != nil {
		scene := s.sceneSpec
		phase, _ := s.chatMgr.GetRoomPhase(ctx, s.roomID)
		scene.Phase = string(phase)
		result, err := s.contextAssembler.Assemble(ctx, ctxasm.AssembleRequest{
			AgentID: agentID,
			RoomID:  s.roomID,
			Scene:   scene,
		})
		if err != nil {
			return "", fmt.Errorf("context assembler: %w", err)
		}
		return result.Message, nil
	}

	// Legacy path: inlined prompt builder. Unchanged when the feature
	// flag is OFF (s.contextAssembler == nil).
	msgs, err := s.chatMgr.GetMessages(ctx, s.roomID, s.contextLimit)
	if err != nil {
		return "", fmt.Errorf("get messages: %w", err)
	}

	phase, _ := s.chatMgr.GetRoomPhase(ctx, s.roomID)

	var sb strings.Builder

	// Inject current room context so the agent knows where it is
	room, _ := s.chatMgr.GetRoom(ctx, s.roomID)
	isDirect := room != nil && room.IsDirect()
	if room != nil {
		sb.WriteString(fmt.Sprintf("[Current Room: \"%s\" (ID: %s)]\n", room.Name, room.ID))
		if room.Purpose != "" {
			sb.WriteString(fmt.Sprintf("[Room Purpose: %s]\n", room.Purpose))
		}
		sb.WriteString("\n")
	}

	if isDirect {
		sb.WriteString("[Direct Conversation]\n\n")
	} else {
		sb.WriteString(fmt.Sprintf("[Chat Room Conversation — Phase: %s]\n\n", phase))
	}

	for _, msg := range msgs {
		if msg.Type == repository.MessageTypeSystem {
			sb.WriteString(fmt.Sprintf("[SYSTEM] %s\n", msg.Content))
		} else {
			senderName := msg.SenderID
			if ag, err := s.chatMgr.agentRepo.GetByID(ctx, msg.SenderID); err == nil {
				senderName = ag.Name
			} else if IsHumanSender(msg.SenderID) {
				senderName = "Human (CEO/Observer)"
			}
			sb.WriteString(fmt.Sprintf("[%s] %s\n", senderName, msg.Content))
		}
	}

	sb.WriteString("\n---\n")
	if isDirect {
		sb.WriteString("This is a private 1-on-1 conversation. Respond directly and helpfully to every message. Do NOT use [PASS].\n")
	} else {
		sb.WriteString("Respond to the conversation above as yourself. Keep your response focused and relevant.\n")
		sb.WriteString("If you have nothing new or meaningful to add \u2014 for example, the topic has been fully discussed, ")
		sb.WriteString("a consensus has been reached, or your expertise is not relevant \u2014 respond with exactly: [PASS]\n")
		sb.WriteString("Do NOT repeat what others already said. Do NOT add filler like \"I agree\" unless you have a substantive point.")
	}
	return sb.String(), nil
}

// publishMentionEvents publishes EventAgentMentioned for every agent
// resolved from msg.Content via the unified ExtractMentions helper
// (DSN_31 §3.5.4 — revives the previously dead event definition). One
// event per mentioned agent; frontend uses it for highlight + audit log.
func (s *EventDrivenScheduler) publishMentionEvents(msg *repository.Message) {
	matches := ExtractMentions(msg.Content, s.registry)
	for _, mm := range matches {
		s.eventBus.Publish(Event{
			Type:    EventAgentMentioned,
			RoomID:  s.roomID,
			AgentID: mm.AgentID,
			Data: map[string]string{
				"agent_id":   mm.AgentID,
				"matched_by": mm.MatchedBy,
				"sender_id":  msg.SenderID,
				"message_id": msg.ID,
			},
		})
	}
}

func (s *EventDrivenScheduler) checkTermination() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.turnCount >= s.maxTurns {
		s.logger.Info("conversation ended", "reason", TermMaxTurns, "turns", s.turnCount)
		s.eventBus.PublishAsync(Event{
			Type:   EventConversationDone,
			RoomID: s.roomID,
			Data:   TermMaxTurns,
		})
		return true
	}
	return false
}

func (s *EventDrivenScheduler) idleMonitor(ctx context.Context) {
	if s.idleTimeout <= 0 {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			idle := time.Since(s.lastActivity) > s.idleTimeout
			s.mu.Unlock()
			if idle {
				s.logger.Info("conversation ended", "reason", "idle_timeout")
				s.eventBus.Publish(Event{
					Type:   EventConversationDone,
					RoomID: s.roomID,
					Data:   TermNoMoreInput,
				})
				return
			}
		}
	}
}
