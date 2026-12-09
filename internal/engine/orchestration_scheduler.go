package engine

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// OrchestrationScheduler carries the four non-freeform orchestration modes (DSN_27 §4.6).
//
// Two internal code paths:
//   - Central-loop path (sequential / handoff): drops the onMessage fan-out
//     and uses a RoomScheduler-style central loop + speaking token.
//   - Event fan-out path (concurrent / groupchat): reuses SpeakingCoordinator + SpeakerSelector.
type OrchestrationScheduler struct {
	roomID string
	mode   ChatOrchestrationMode
	config ChatOrchestrationConfig

	chatMgr      *ChatRoomManager
	registry     *AgentRegistry
	eventBus     *EventBus
	coordinator  *SpeakingCoordinator // concurrent/groupchat only; nil on the central-loop path
	decisionRepo *repository.DecisionRecordRepo
	maxTurns     int
	thinkTimeout time.Duration

	// Central-loop path
	termination TerminationPolicy

	// Event fan-out path
	selector SpeakerSelector

	// Shared state
	turnCount       int
	roundCount      int
	consecutiveNoAt int
	cancel          context.CancelFunc
	done            chan struct{}
	doneOnce        sync.Once
	subs            []Subscription
	mu              sync.Mutex
	logger          *slog.Logger
	corpLogger      *slog.Logger

	// central-loop: a lightweight subscription that refreshes the last trigger pointer
	// without invoking agents (so user messages interrupt the chain).
	lastUserMsgID string
	lastUserMsgMu sync.Mutex

	// contextAssembler + sceneSpec are wired by
	// Engine.startOrchestration when the corp's feature flag
	// (FeaturesConfig.ContextAssemblerEnabled) is true (DSN_36 §6.2 B3.0).
	// When contextAssembler == nil, buildCentralLoopPrompt and
	// generateFanoutReplyWithMsgID fall back to their legacy inlined
	// prompt builders — preserving the byte-equal contract (feature flag
	// OFF ⇒ zero change).
	//
	// The sceneSpec holds the base fields fixed at construction time:
	//   - ResolveSenderNames: false (raw senderID)
	//   - IncludeTimestamp:   true  ("[HH:MM]" prefix)
	//   - IncludeRoomPurpose: true  (Purpose printed when non-empty)
	//   - OrchestrationMode:  string(s.mode) — pinned at construction
	//     because s.mode is immutable after NewOrchestrationScheduler.
	//   - RoomType: "" (derived per-call from room.IsDirect())
	contextAssembler *ctxasm.ContextAssemblerImpl
	sceneSpec        ctxasm.SceneSpec

	// memMgr is the optional episodic-write hook (PROD memory roadmap task A
	// P1); wired by Engine.startOrchestration. nil keeps the legacy
	// no-memory behaviour.
	memMgr *memory.Manager

	// toolApproval is the optional room-scoped approval hook; wired by
	// Engine.startOrchestration. When non-nil, both invoke paths inject a
	// per-turn ToolApprovalCallback (via Runtime.SetToolApprovalCallback) so
	// supervised-mode approvals carry this room's ID. nil keeps the room-less
	// boot-time provider callback.
	toolApproval *ToolApprovalManager
}

// SetMemoryManager wires the episodic-write hook (see memMgr).
func (s *OrchestrationScheduler) SetMemoryManager(m *memory.Manager) {
	s.memMgr = m
}

// SetToolApprovalManager wires the room-scoped tool-approval hook (see
// toolApproval). Engine.startOrchestration is the only production caller;
// nil (or never called) keeps the room-less boot-time callback.
func (s *OrchestrationScheduler) SetToolApprovalManager(m *ToolApprovalManager) {
	s.toolApproval = m
}

// OrchestrationSchedulerDeps groups the dependencies required to build an OrchestrationScheduler.
// Keeping this as a struct makes the constructor stable as new deps are added.
type OrchestrationSchedulerDeps struct {
	RoomID       string
	Mode         ChatOrchestrationMode
	Config       ChatOrchestrationConfig
	ChatMgr      *ChatRoomManager
	Registry     *AgentRegistry
	EventBus     *EventBus
	Coordinator  *SpeakingCoordinator // optional: required for concurrent / groupchat
	DecisionRepo *repository.DecisionRecordRepo
	MaxTurns     int
	ThinkTimeout time.Duration
	SocialGraph  *SocialGraph  // for PerceptionSelector (groupchat)
	TopicTracker *TopicTracker // for PerceptionSelector (groupchat)
}

// NewOrchestrationScheduler validates mode+config, wires selector/termination by mode,
// and returns a ready-to-Start scheduler. Returns an error if the configuration is inconsistent.
func NewOrchestrationScheduler(d OrchestrationSchedulerDeps) (*OrchestrationScheduler, error) {
	if d.ChatMgr == nil || d.Registry == nil || d.EventBus == nil {
		return nil, fmt.Errorf("orchestration scheduler: chatMgr/registry/eventBus are required")
	}
	if d.MaxTurns <= 0 {
		d.MaxTurns = 50
	}
	if d.ThinkTimeout <= 0 {
		d.ThinkTimeout = 120 * time.Second
	}

	s := &OrchestrationScheduler{
		roomID:       d.RoomID,
		mode:         d.Mode,
		config:       d.Config,
		chatMgr:      d.ChatMgr,
		registry:     d.Registry,
		eventBus:     d.EventBus,
		coordinator:  d.Coordinator,
		decisionRepo: d.DecisionRepo,
		maxTurns:     d.MaxTurns,
		thinkTimeout: d.ThinkTimeout,
		done:         make(chan struct{}),
		logger:       slog.With("component", "orchestration_scheduler", "room", d.RoomID, "mode", string(d.Mode)),
	}

	switch d.Mode {
	case ModeSequential, ModeHandoff:
		if err := s.initCentralLoopPolicy(); err != nil {
			return nil, err
		}
	case ModeConcurrent:
		// ConcurrentSelector + dedicated coordinator (no LoopDetector bypass needed here;
		// coordinator is constructed by the engine with MaxPerTrigger=len(members)).
		s.selector = NewConcurrentSelector()
		if s.coordinator == nil {
			return nil, fmt.Errorf("orchestration scheduler: concurrent mode requires a coordinator")
		}
	case ModeGroupChat:
		if s.coordinator == nil {
			return nil, fmt.Errorf("orchestration scheduler: groupchat mode requires a coordinator")
		}
		s.selector = s.resolveGroupChatSelector(d)
	default:
		return nil, fmt.Errorf("orchestration scheduler: unsupported mode %q", d.Mode)
	}
	return s, nil
}

// initCentralLoopPolicy assembles the CompositePolicy for sequential / handoff.
func (s *OrchestrationScheduler) initCentralLoopPolicy() error {
	var modeSpecific TerminationPolicy
	switch s.mode {
	case ModeSequential:
		modeSpecific = SequentialRoundPolicy{TargetRounds: s.config.Rounds}
	case ModeHandoff:
		idle := s.config.HandoffIdleLimit
		if idle == 0 {
			idle = 2
		}
		modeSpecific = HandoffNoTargetPolicy{IdleLimit: idle}
	}
	s.termination = CompositePolicy{
		Policies: []TerminationPolicy{
			MaxIterationsPolicy{MaxTurns: s.maxTurns},
			modeSpecific,
		},
	}
	return nil
}

// resolveGroupChatSelector picks the SpeakerSelector based on config.SelectionFunc.
func (s *OrchestrationScheduler) resolveGroupChatSelector(d OrchestrationSchedulerDeps) SpeakerSelector {
	// SelectionFunc has one value left: perception. Round-robin selection was
	// removed at the product layer — a group room is free speech, and the
	// decide stage is what gates who speaks.
	return NewPerceptionSelector(d.SocialGraph, d.TopicTracker, d.Registry)
}

// WithCorpLogger sets a corp-level file logger for persistent scheduler logs.
func (s *OrchestrationScheduler) WithCorpLogger(l *slog.Logger) *OrchestrationScheduler {
	s.corpLogger = l.With("component", "orchestration_scheduler", "room", s.roomID, "mode", string(s.mode))
	return s
}

// SetContextAssembler wires the ContextAssembler delegation path on this
// scheduler (DSN_36 §6.2 B3.0). When assembl is non-nil,
// buildCentralLoopPrompt and generateFanoutReplyWithMsgID delegate to
// assembl.Assemble using the supplied sceneSpec; when nil, the legacy
// inlined prompt builders run unchanged.
//
// The sceneSpec must mirror the legacy OrchestrationScheduler behaviour
// so that feature flag ON produces a byte-equal prompt (DSN_36 §6.3):
//
//   - ResolveSenderNames: false (raw senderID in "[HH:MM] senderID: ...")
//   - IncludeTimestamp:   true  ("[HH:MM]" prefix on every message)
//   - IncludeRoomPurpose: true  (Purpose printed when non-empty)
//   - OrchestrationMode:  string(s.mode) — pinned at construction
//     (s.mode is immutable after NewOrchestrationScheduler, so no
//     per-call override is needed for this field)
//   - RoomType: "" (orchestration rooms are always group-type; left
//     empty so the assembler derives it from room.IsDirect())
//
// Engine.startOrchestration is the only caller; it constructs the
// assembler + spec once when the corp's feature flag is on, and skips
// the call entirely when off, so a zero-value *OrchestrationScheduler
// keeps the legacy path by default.
func (s *OrchestrationScheduler) SetContextAssembler(assembl *ctxasm.ContextAssemblerImpl, sceneSpec ctxasm.SceneSpec) {
	s.contextAssembler = assembl
	s.sceneSpec = sceneSpec
}

// Start dispatches to the central-loop or event-fanout path based on mode.
//
// Start is concurrency-safe and idempotent: calling Start on an already
// running scheduler is a no-op (cancel is non-nil while the loop or fanout is
// active). The s.mu mutex guards s.cancel against concurrent Start/Stop. The
// previous design let both startCentralLoop (L221) and startEventFanout
// (L548) write s.cancel without a lock — those writes are now centralized
// here under s.mu, so the per-path helpers receive an already cancel-ified
// context and no longer touch s.cancel themselves.
func (s *OrchestrationScheduler) Start(ctx context.Context) {
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return // already running — idempotent no-op
	}
	ctx, s.cancel = context.WithCancel(ctx)
	s.mu.Unlock()

	switch s.mode {
	case ModeSequential, ModeHandoff:
		s.startCentralLoop(ctx)
	case ModeConcurrent, ModeGroupChat:
		s.startEventFanout(ctx)
	}
}

// Stop cancels the scheduler and waits for done to close.
//
// Stop is concurrency-safe and idempotent. The s.mu mutex is held only while
// reading/clearing s.cancel and snapshotting s.subs; the blocking Unsubscribe,
// coordinator.Stop and closeDoneOnce calls happen outside the lock so the
// EventBus / coordinator mutexes can never deadlock against s.mu.
func (s *OrchestrationScheduler) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	subs := s.subs
	s.subs = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, sub := range subs {
		s.eventBus.Unsubscribe(sub)
	}
	if s.coordinator != nil {
		s.coordinator.Stop()
	}
	s.closeDoneOnce()
	s.logger.Info("orchestration scheduler stopped", "turns", s.TurnCount(), "rounds", s.RoundCount())
}

// Done returns a channel that's closed when the scheduler fully stops.
func (s *OrchestrationScheduler) Done() <-chan struct{} { return s.done }

// closeDoneOnce closes the done channel exactly once (idempotent across Stop / loop exit).
func (s *OrchestrationScheduler) closeDoneOnce() {
	s.doneOnce.Do(func() { close(s.done) })
}

// TurnCount returns the current turn count (thread-safe).
func (s *OrchestrationScheduler) TurnCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnCount
}

// RoundCount returns the current round count (thread-safe).
func (s *OrchestrationScheduler) RoundCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.roundCount
}

// ---------------------------------------------------------------------------
// Central-loop path (sequential / handoff) — DSN §4.6.1
// ---------------------------------------------------------------------------

// startCentralLoop runs a single goroutine that sequentially invokes agents.
// It does NOT subscribe to EventRoomMessage for agent invocation; instead it
// subscribes a lightweight listener that only refreshes the last user-message
// pointer so the chain can be interrupted by new user input.
//
// ctx is already cancel-ified by Start; this helper must not assign s.cancel
// itself (that write is centralized under s.mu in Start to avoid the bare
// field race that previously lived on L221).
func (s *OrchestrationScheduler) startCentralLoop(ctx context.Context) {
	// Lightweight interrupt listener: refreshes lastUserMsgID when a NON-agent
	// (i.e. user/system) message arrives in this room.
	s.mu.Lock()
	s.subs = append(s.subs, s.eventBus.Subscribe(EventRoomMessage, func(e Event) {
		if e.RoomID != s.roomID {
			return
		}
		msg, ok := e.Data.(*repository.Message)
		if !ok || msg == nil {
			return
		}
		// Only user / system messages interrupt; agent messages do not.
		if rt, exists := s.registry.Get(msg.SenderID); exists && rt != nil {
			return // agent self-message — no interrupt
		}
		s.lastUserMsgMu.Lock()
		s.lastUserMsgID = msg.ID
		s.lastUserMsgMu.Unlock()
	}))
	s.mu.Unlock()

	s.logger.Info("central-loop orchestration started")
	go s.centralLoop(ctx)
}

// centralLoop is the core sequential / handoff driver.
func (s *OrchestrationScheduler) centralLoop(ctx context.Context) {
	defer s.closeDoneOnce()

	// Seed the last user message pointer from recent history so we have an initial trigger.
	s.refreshLastUserMsgFromHistory(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// Check termination policy before each turn.
		state := s.snapshotLoopState()
		if stop, reason := s.termination.ShouldStop(state); stop {
			s.logger.Info("central loop terminating", "reason", reason, "turns", state.TurnCount)
			return
		}

		// Determine next speaker.
		agentID, selectedBy, reason, hadAt := s.pickNextSpeaker(ctx)
		if agentID == "" {
			// No candidate available; wait briefly and retry.
			select {
			case <-ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
			continue
		}

		// Update handoff idle counter.
		s.updateHandoffIdle(hadAt)

		// Invoke the agent sequentially.
		reply, err := s.invokeAgentSequential(ctx, agentID)
		if err != nil {
			s.logger.Warn("agent invocation failed in central loop", "agent", agentID, "error", err)
			// Error isolation: log and continue to next turn; do NOT abort the loop.
		} else if reply != "" {
			if _, err := s.chatMgr.SendMessage(ctx, s.roomID, agentID, reply, repository.MessageTypeText); err != nil {
				s.logger.Warn("send message failed in central loop", "agent", agentID, "error", err)
			} else {
				recordEpisodicReply(ctx, s.memMgr, s.chatMgr, s.logger, s.roomID, agentID, reply)
			}
		}

		// Record the decision for observability. Snapshot turnCount under lock
		// to avoid racing with readers (snapshotLoopState / TurnCount) and to
		// match the locking discipline used everywhere else s.turnCount is
		// read. The snapshot is taken BEFORE the post-decision increment
		// below, so `turn` is the 0-indexed number of the turn just completed
		// — preserving the historical EventID `orch-{roomID}-{turn}` semantics.
		s.mu.Lock()
		turn := s.turnCount
		s.mu.Unlock()
		s.recordCentralDecision(agentID, selectedBy, reason, reply, turn)

		// Advance counters.
		s.mu.Lock()
		s.turnCount++
		// A "round" completes when turnCount is a multiple of agent-order length
		// (sequential) or whenever an agent spoke (handoff — no fixed round concept,
		// we keep roundCount == turnCount for handoff).
		if s.mode == ModeSequential {
			orderLen := len(s.config.AgentOrder)
			if orderLen > 0 && s.turnCount%orderLen == 0 {
				s.roundCount++
			}
		} else {
			s.roundCount = s.turnCount
		}
		s.mu.Unlock()

		// Honor think timeout pacing to avoid hot-looping.
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// pickNextSpeaker returns (agentID, selectedBy, reason, hadAtMention).
// hadAtMention is true when a handoff target was resolved from an @mention.
func (s *OrchestrationScheduler) pickNextSpeaker(ctx context.Context) (string, string, string, bool) {
	members, err := s.chatMgr.ListMembers(ctx, s.roomID)
	if err != nil || len(members) == 0 {
		return "", "", "", false
	}

	switch s.mode {
	case ModeSequential:
		order := s.buildSequentialOrder(members)
		if len(order) == 0 {
			return "", "", "", false
		}
		s.mu.Lock()
		idx := s.turnCount % len(order)
		s.mu.Unlock()
		agentID := order[idx]
		return agentID, "sequential_order", fmt.Sprintf("sequential_order idx=%d", idx), true
	case ModeHandoff:
		// Try to resolve @mention target from the most recent agent message.
		if target, ok := s.resolveHandoffTarget(ctx, members); ok {
			return target, "handoff_mention", "handoff_mention resolved", true
		}
		// Fall back to round-robin over members.
		s.mu.Lock()
		idx := s.turnCount % len(members)
		s.mu.Unlock()
		return members[idx].AgentID, "handoff_round_robin", fmt.Sprintf("handoff_round_robin idx=%d", idx), false
	}
	return "", "", "", false
}

// buildSequentialOrder returns the configured agent order, or derives one from members.
func (s *OrchestrationScheduler) buildSequentialOrder(members []*repository.RoomMember) []string {
	if len(s.config.AgentOrder) > 0 {
		// Filter to only those currently in the room.
		present := make(map[string]bool, len(members))
		for _, m := range members {
			present[m.AgentID] = true
		}
		out := make([]string, 0, len(s.config.AgentOrder))
		for _, id := range s.config.AgentOrder {
			if present[id] {
				out = append(out, id)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	// Default: member join order.
	out := make([]string, 0, len(members))
	for _, m := range members {
		out = append(out, m.AgentID)
	}
	return out
}

// resolveHandoffTarget parses @mentions from the latest non-system message and
// returns the first mentioned agent that is a current member. Uses the
// unified ExtractMentions helper (DSN_31 §3.5.3) so first-name / alias /
// agent_id literals resolve identically to every other scheduler path.
func (s *OrchestrationScheduler) resolveHandoffTarget(ctx context.Context, members []*repository.RoomMember) (string, bool) {
	msgs, err := s.chatMgr.GetMessages(ctx, s.roomID, 5)
	if err != nil || len(msgs) == 0 {
		return "", false
	}
	present := make(map[string]bool, len(members))
	for _, m := range members {
		present[m.AgentID] = true
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if msg.SenderID == "system" {
			continue
		}
		// Use the unified helper so resolution order (agent_id → full_name
		// → alias → first_name) is identical across all 4 schedulers.
		matches := ExtractMentions(msg.Content, s.registry)
		for _, mm := range matches {
			if present[mm.AgentID] {
				// Publish the resolved mention for audit/UI parity with
				// the other scheduler paths (DSN_31 §3.5.4).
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
				return mm.AgentID, true
			}
		}
		// Only inspect the most recent message for handoff target.
		break
	}
	return "", false
}

// updateHandoffIdle updates the consecutive-no-@ counter for handoff mode.
// hadAt=true resets the counter; hadAt=false increments it.
func (s *OrchestrationScheduler) updateHandoffIdle(hadAt bool) {
	if s.mode != ModeHandoff {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if hadAt {
		s.consecutiveNoAt = 0
	} else {
		s.consecutiveNoAt++
	}
}

// invokeAgentSequential generates a reply from a single agent using a mode-specific prompt.
func (s *OrchestrationScheduler) invokeAgentSequential(ctx context.Context, agentID string) (string, error) {
	return s.invokeAgentSequentialWithMsgID(ctx, agentID, repository.NewID())
}

// invokeAgentSequentialWithMsgID is the parameterized core used by both
// invokeAgentSequential (fresh NewID) and RetryAgent (engine-allocated newMsgID).
func (s *OrchestrationScheduler) invokeAgentSequentialWithMsgID(ctx context.Context, agentID, retryMsgID string) (string, error) {
	rt, exists := s.registry.Get(agentID)
	if !exists || rt == nil {
		return "", fmt.Errorf("agent %q not registered", agentID)
	}
	rt.WithCurrentRoom(s.roomID)

	prompt, err := s.buildCentralLoopPrompt(ctx, agentID)
	if err != nil {
		return "", fmt.Errorf("build prompt: %w", err)
	}

	thinkCtx, cancel := context.WithTimeout(ctx, s.thinkTimeout)
	defer cancel()
	// DSN_30 §5.2.2: inject retry callback so provider-layer retries surface
	// as agent.retry; on failure publish agent.failed (one-shot path,
	// streamOutput=false — frontend creates a failed entry in
	// streamingMessages keyed by retryMsgID).
	rt.SetRetryCallback(s.buildOrchRetryCallback(agentID, retryMsgID))
	defer rt.SetRetryCallback(nil)
	// Room-scoped approval callback (supervised mode): approvals carry this
	// room's ID. Ignored by providers not in supervised mode.
	if s.toolApproval != nil {
		rt.SetToolApprovalCallback(s.toolApproval.RoomScopedCallback(s.roomID, agentID, s.chatMgr.AgentDisplayName(ctx, agentID)))
	}
	defer rt.SetToolApprovalCallback(nil)
	reply, err := rt.Chat(thinkCtx, prompt)
	if err != nil {
		s.handleOrchFailure(agentID, retryMsgID, err, false)
		return "", fmt.Errorf("agent chat: %w", err)
	}
	return reply, nil
}

// buildCentralLoopPrompt constructs the context prompt for a central-loop
// turn (sequential / handoff). Delegates to buildOrchestrationPrompt, the
// single shared prompt builder used by both the central-loop and the
// event-fanout paths — see DSN_36 §6.2 step 2.3.
func (s *OrchestrationScheduler) buildCentralLoopPrompt(ctx context.Context, agentID string) (string, error) {
	return s.buildOrchestrationPrompt(ctx, agentID)
}

// buildOrchestrationPrompt is the unified context-prompt builder shared by
// buildCentralLoopPrompt (central-loop path) and generateFanoutReplyWithMsgID
// (event-fanout path). DSN_36 §6.2 step 2.3 consolidated the two previously
// byte-for-byte duplicated inline builders into this method so both paths
// produce identical output under either flag state.
//
// When contextAssembler is wired (feature flag ON), the prompt is produced
// by ContextAssembler.Assemble using s.sceneSpec — which pins
// OrchestrationMode=string(s.mode), ResolveSenderNames=false,
// IncludeTimestamp=true, IncludeRoomPurpose=true. s.mode is immutable after
// NewOrchestrationScheduler, so no per-call override is needed. When nil
// (feature flag OFF), the legacy inlined builder runs unchanged.
func (s *OrchestrationScheduler) buildOrchestrationPrompt(ctx context.Context, agentID string) (string, error) {
	if s.contextAssembler != nil {
		result, err := s.contextAssembler.Assemble(ctx, ctxasm.AssembleRequest{
			AgentID: agentID,
			RoomID:  s.roomID,
			Scene:   s.sceneSpec,
		})
		if err != nil {
			return "", fmt.Errorf("context assembler: %w", err)
		}
		return result.Message, nil
	}

	// Legacy inlined prompt builder (unchanged when feature flag is OFF).
	room, err := s.chatMgr.GetRoom(ctx, s.roomID)
	if err != nil {
		return "", err
	}
	contextMsgs, _ := s.chatMgr.GetMessages(ctx, s.roomID, 10)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("[Current Room: \"%s\" (ID: %s)]\n", room.Name, room.ID))
	if room.Purpose != "" {
		sb.WriteString(fmt.Sprintf("[Room Purpose: %s]\n", room.Purpose))
	}
	sb.WriteString(fmt.Sprintf("[Orchestration Mode: %s]\n", s.mode))
	sb.WriteString("\nRecent conversation:\n")
	for _, m := range contextMsgs {
		sb.WriteString(fmt.Sprintf("[%s] %s: %s\n", m.CreatedAt.Format("15:04"), m.SenderID, m.Content))
	}
	sb.WriteString("\n")
	sb.WriteString(s.modeSpecificInstruction())
	sb.WriteString("\n")
	return sb.String(), nil
}

// modeSpecificInstruction returns the DSN §5 prompt fragment for the current mode.
func (s *OrchestrationScheduler) modeSpecificInstruction() string {
	switch s.mode {
	case ModeSequential:
		return "You are in a strict sequential turn chain (A→B→C). Speak directly to the topic."
	case ModeHandoff:
		return "You are in handoff mode. The current speaker holds the floor. To pass the floor, end your reply with '@name'. If you have nothing to add, briefly defer with '@<next>'."
	case ModeConcurrent:
		return "This is a concurrent round. All members speak in parallel. Provide your independent perspective."
	case ModeGroupChat:
		return "This is an orchestrated group chat. The orchestrator decides who speaks next."
	}
	return ""
}

// recordCentralDecision writes a DecisionRecord for a central-loop turn.
//
// turnCount is the turn-count snapshot captured by the caller (centralLoop)
// under s.mu, before the post-decision "Advance counters" increment further
// down in the loop body. Passing it as a parameter avoids reading s.turnCount
// without the lock here — centralLoop is single-threaded for this field, but
// snapshotLoopState / TurnCount() readers still acquire s.mu, so the project's
// locking discipline requires every read to be either under the lock or via a
// snapshot. It also preserves the EventID `orch-{roomID}-{turn}` semantics:
// turn is the 0-indexed number of the turn whose decision is being recorded
// (i.e. the pre-increment value), matching the historical bare-read behavior.
func (s *OrchestrationScheduler) recordCentralDecision(agentID, selectedBy, reason, reply string, turnCount int) {
	finalAction := "REPLY"
	if reply == "" || IsPassResponse(reply) {
		finalAction = "SILENCE"
	}
	s.persistDecisionRecord(&repository.DecisionRecord{
		EventID:     fmt.Sprintf("orch-%s-%d", s.roomID, turnCount),
		AgentID:     agentID,
		RoomID:      s.roomID,
		Decision:    "REPLY_NOW",
		FinalAction: finalAction,
		Reasoning:   reason,
		Reason:      reason,
		SelectedBy:  selectedBy,
	})
}

// persistDecisionRecord stores a decision and publishes it as
// agent.participation, the event the thinking page prepends. The orchestration
// schedulers used to write only to the database, so the live feed stayed empty
// until the page was reloaded.
func (s *OrchestrationScheduler) persistDecisionRecord(rec *repository.DecisionRecord) {
	if s.decisionRepo != nil {
		_ = s.decisionRepo.Create(context.Background(), rec)
	}
	s.eventBus.Publish(Event{
		Type:    EventParticipation,
		RoomID:  s.roomID,
		AgentID: rec.AgentID,
		Data:    rec,
	})
}

// snapshotLoopState builds an immutable LoopState for the termination policy.
func (s *OrchestrationScheduler) snapshotLoopState() LoopState {
	s.mu.Lock()
	defer s.mu.Unlock()
	members, _ := s.chatMgr.ListMembers(context.Background(), s.roomID)
	return LoopState{
		RoomID:          s.roomID,
		Mode:            s.mode,
		TurnCount:       s.turnCount,
		MaxTurns:        s.maxTurns,
		RoundCount:      s.roundCount,
		ConsecutiveNoAt: s.consecutiveNoAt,
		Members:         members,
	}
}

// refreshLastUserMsgFromHistory seeds lastUserMsgID from the most recent non-agent message.
func (s *OrchestrationScheduler) refreshLastUserMsgFromHistory(ctx context.Context) {
	msgs, err := s.chatMgr.GetMessages(ctx, s.roomID, 5)
	if err != nil {
		return
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if _, exists := s.registry.Get(msg.SenderID); !exists {
			s.lastUserMsgMu.Lock()
			s.lastUserMsgID = msg.ID
			s.lastUserMsgMu.Unlock()
			return
		}
	}
}

// ---------------------------------------------------------------------------
// Event-fanout path (concurrent / groupchat) — DSN §4.6.2
// Implemented in Phase 3.
// ---------------------------------------------------------------------------

func (s *OrchestrationScheduler) startEventFanout(ctx context.Context) {
	// ctx is already cancel-ified by Start; this helper must not assign
	// s.cancel itself (that write is centralized under s.mu in Start to
	// avoid the bare field race that previously lived on L548).
	if s.coordinator != nil {
		s.coordinator.Start(ctx)
	}
	// Pin CurrentRoom on every member's Runtime once, before any fanout
	// goroutine starts. This pre-establishes the correct room context for
	// all members — including those who never speak during fanout but may
	// be read indirectly (e.g. via MCP resolveCurrentRoom). All fanout
	// goroutines share the same s.roomID, so a single pre-fanout write is
	// sufficient and per-call writes inside generateFanoutReply would be
	// redundant. CurrentRoom itself is now backed by atomic.Value inside
	// Runtime (see agent.Runtime), so concurrent safety is guaranteed by
	// the atomic regardless of this pin; the pin survives for its
	// semantic value (covering non-speaking members) and is not a
	// concurrency prerequisite.
	s.pinRoomContextOnMembers(ctx)
	s.mu.Lock()
	s.subs = append(s.subs, s.eventBus.Subscribe(EventRoomMessage, func(e Event) {
		if e.RoomID != s.roomID {
			return
		}
		go s.onMessageFanout(ctx, e)
	}))
	s.mu.Unlock()
	s.logger.Info("event-fanout orchestration started")
}

// pinRoomContextOnMembers sets CurrentRoom on every current member's Runtime.
// It pre-establishes room context for all present members — including those
// who never speak during fanout but may be read indirectly via MCP tools
// (e.g. resolveCurrentRoom in mcp/server.go). CurrentRoom is now backed by
// atomic.Value inside Runtime, so concurrent safety is guaranteed by the
// atomic primitive itself; this pin is no longer a concurrency-safety
// requirement but is retained for its semantic coverage of non-speaking
// members (reverting to per-call writes inside generateFanoutReply would
// leave non-selected members reading stale or empty room IDs).
func (s *OrchestrationScheduler) pinRoomContextOnMembers(ctx context.Context) {
	members, err := s.chatMgr.ListMembers(ctx, s.roomID)
	if err != nil {
		s.logger.Warn("pinRoomContextOnMembers: list members failed", "error", err)
		return
	}
	for _, m := range members {
		if rt, exists := s.registry.Get(m.AgentID); exists && rt != nil {
			rt.WithCurrentRoom(s.roomID)
		}
	}
}

// onMessageFanout is the per-event handler for concurrent / groupchat (DSN §4.6.2).
// It runs SpeakerSelector.SelectNext over candidates, generates a reply per selection,
// and submits non-PASS replies to the SpeakingCoordinator.
func (s *OrchestrationScheduler) onMessageFanout(ctx context.Context, e Event) {
	msg, ok := e.Data.(*repository.Message)
	if !ok || msg == nil {
		return
	}
	if msg.SenderID == "system" {
		return
	}

	// Loop guard: respect MaxTurns hard cap before fanning out.
	// Snapshot the turn ID under the lock so recordFanoutDecision (which runs
	// after the lock is released) does not have to read s.turnCount without
	// synchronization — concurrent fanout goroutines increment s.turnCount
	// under s.mu, and a bare read here would race with them. The snapshot also
	// stabilizes the DecisionRecord EventID: each fanout goroutine uses its
	// own snapshot value instead of a shared, racy read that may observe a
	// value written by a sibling goroutine.
	s.mu.Lock()
	if s.turnCount >= s.maxTurns {
		s.mu.Unlock()
		s.closeDoneOnce()
		return
	}
	s.turnCount++
	myTurn := s.turnCount
	s.mu.Unlock()

	room, err := s.chatMgr.GetRoom(ctx, s.roomID)
	if err != nil || room == nil {
		return
	}
	members, err := s.chatMgr.ListMembers(ctx, s.roomID)
	if err != nil {
		return
	}
	candidates := filterOutSender(members, msg.SenderID)
	if len(candidates) == 0 {
		return
	}

	selections := s.selector.SelectNext(ctx, room, msg, candidates)
	for _, sel := range selections {
		reply, err := s.generateFanoutReply(ctx, sel.AgentID, msg)
		if err != nil {
			s.logger.Warn("agent reply failed in fanout", "agent", sel.AgentID, "error", err)
			s.recordFanoutDecision(sel, "SILENCE", "agent error: "+err.Error(), myTurn)
			continue
		}
		// Both modes record a PASS as SILENCE: Concurrent mode forbids [PASS]
		// outright, and GroupChat mode honors it as a legitimate silence.
		if IsPassResponse(reply) {
			s.recordFanoutDecision(sel, "SILENCE", sel.Reason, myTurn)
			continue
		}
		if reply == "" {
			s.recordFanoutDecision(sel, "SILENCE", sel.Reason, myTurn)
			continue
		}
		s.coordinator.Submit(&SpeakRequest{
			AgentID:   sel.AgentID,
			RoomID:    s.roomID,
			TriggerID: msg.ID,
			Content:   reply,
			Score:     sel.Score,
		})
		s.recordFanoutDecision(sel, "REPLY", sel.Reason, myTurn)
	}
}

// generateFanoutReply builds a mode-specific prompt and invokes the agent.
//
// CurrentRoom is not re-written per call here: it was pre-pinned on every
// member Runtime by startEventFanout before any goroutine started, and all
// goroutines share the same s.roomID so the pinned value is correct for every
// call. CurrentRoom is now backed by atomic.Value inside Runtime, so a
// per-call write would be concurrency-safe — but it would also be redundant
// (no value change across calls) and is therefore omitted. Non-speaking
// members still rely on the pin for correct room context when read by MCP.
func (s *OrchestrationScheduler) generateFanoutReply(ctx context.Context, agentID string, trigger *repository.Message) (string, error) {
	return s.generateFanoutReplyWithMsgID(ctx, agentID, trigger, repository.NewID())
}

// generateFanoutReplyWithMsgID is the parameterized core used by both
// generateFanoutReply (fresh NewID) and RetryAgent (engine-allocated newMsgID).
//
// The context prompt is built by buildOrchestrationPrompt — the same shared
// builder used by the central-loop path (DSN_36 §6.2 step 2.3). This
// consolidation guarantees the fanout and central-loop paths produce
// byte-equal prompts under either flag state.
func (s *OrchestrationScheduler) generateFanoutReplyWithMsgID(ctx context.Context, agentID string, trigger *repository.Message, retryMsgID string) (string, error) {
	rt, exists := s.registry.Get(agentID)
	if !exists || rt == nil {
		return "", fmt.Errorf("agent %q not registered", agentID)
	}

	prompt, err := s.buildOrchestrationPrompt(ctx, agentID)
	if err != nil {
		return "", fmt.Errorf("build prompt: %w", err)
	}

	thinkCtx, cancel := context.WithTimeout(ctx, s.thinkTimeout)
	defer cancel()
	// DSN_30 §5.2.2: inject retry callback for the fanout path (also
	// one-shot). Same wiring as invokeAgentSequential.
	rt.SetRetryCallback(s.buildOrchRetryCallback(agentID, retryMsgID))
	defer rt.SetRetryCallback(nil)
	// Room-scoped approval callback (supervised mode), same as the
	// central-loop path.
	if s.toolApproval != nil {
		rt.SetToolApprovalCallback(s.toolApproval.RoomScopedCallback(s.roomID, agentID, s.chatMgr.AgentDisplayName(ctx, agentID)))
	}
	defer rt.SetToolApprovalCallback(nil)
	reply, err := rt.Chat(thinkCtx, prompt)
	if err != nil {
		s.handleOrchFailure(agentID, retryMsgID, err, false)
		return "", fmt.Errorf("agent chat: %w", err)
	}
	return reply, nil
}

// RetryAgent re-triggers a single agent's reply using a pre-allocated message
// ID (DSN_30 §5.6.3). It routes to the mode-appropriate invoke path:
//   - sequential / handoff → invokeAgentSequentialWithMsgID (central loop path)
//   - concurrent / groupchat → generateFanoutReplyWithMsgID (fanout path)
//
// Both paths build the context prompt from the room's message history (resend
// semantics). The caller (engine.RetryAgent) guarantees the agent was idle at
// check time. The reply is posted to the room here (same as the normal
// centralLoop / onMessageFanout flow), and the provided newMsgID is used for
// all SSE event correlation.
//
// Design note (flagged for lead confirmation): orchestration has no CAS guard — the centralLoop
// is single-threaded and the fanout path trusts the selector. RetryAgent is
// called from a goroutine, so a concurrent centralLoop turn or fanout could
// overlap. The engine's idle-check gate makes this a narrow TOCTOU; the
// provider layer tolerates concurrent calls. Flagged for lead review.
func (s *OrchestrationScheduler) RetryAgent(ctx context.Context, agentID string, trigger *repository.Message, newMsgID string) error {
	var reply string
	var err error
	switch s.mode {
	case ModeSequential, ModeHandoff:
		reply, err = s.invokeAgentSequentialWithMsgID(ctx, agentID, newMsgID)
	case ModeConcurrent, ModeGroupChat:
		reply, err = s.generateFanoutReplyWithMsgID(ctx, agentID, trigger, newMsgID)
	default:
		return fmt.Errorf("orchestration scheduler: unsupported mode for retry: %s", s.mode)
	}
	if err != nil {
		return fmt.Errorf("agent chat: %w", err)
	}
	if reply != "" {
		if _, postErr := s.chatMgr.SendMessage(ctx, s.roomID, agentID, reply, repository.MessageTypeText); postErr != nil {
			s.logger.Warn("send message failed in retry", "agent", agentID, "error", postErr)
		} else {
			recordEpisodicReply(ctx, s.memMgr, s.chatMgr, s.logger, s.roomID, agentID, reply)
		}
	}
	return nil
}

// buildOrchRetryCallback constructs a provider.RetryCallback that publishes
// agent.retry events on each provider retry attempt (DSN_30 §5.2.2). Mirrors
// EventDrivenScheduler.buildRetryCallback; kept on OrchestrationScheduler so
// the closure captures s.roomID / s.eventBus directly.
func (s *OrchestrationScheduler) buildOrchRetryCallback(agentID, messageID string) provider.RetryCallback {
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

// handleOrchFailure is the central failure dispatcher for the
// OrchestrationScheduler (DSN_30 §5.2.2). OrchestrationScheduler has no
// streaming path today, so streamOutput is always false and the cancelled
// branch simply does not publish (the agent's CAS-driven idle transition
// already handles cleanup). Non-cancelled failures publish agent.failed so
// the frontend can render a failure bubble with a manual retry button.
func (s *OrchestrationScheduler) handleOrchFailure(agentID, messageID string, err error, streamOutput bool) {
	info := provider.ClassifyError(err)
	if info.Category == provider.ErrCatCancelled {
		// Silent cleanup. OrchestrationScheduler has no streaming bubble to
		// drain, so there is nothing to publish — the agent's idle transition
		// (driven by the caller's publishIdle / CAS) is sufficient.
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

// recordFanoutDecision writes a DecisionRecord for a fanout turn.
//
// turnID is the turn-count snapshot captured by the caller (onMessageFanout)
// under s.mu. Passing it as a parameter avoids reading s.turnCount without the
// lock here, which would race with concurrent fanout goroutines that increment
// s.turnCount under s.mu. It also guarantees that every DecisionRecord written
// by a single fanout goroutine shares a stable EventID, even if sibling
// goroutines advance s.turnCount before this call runs.
func (s *OrchestrationScheduler) recordFanoutDecision(sel SelectionResult, finalAction, reason string, turnID int) {
	selectedBy := ""
	if s.selector != nil {
		selectedBy = s.selector.Name()
	}
	s.persistDecisionRecord(&repository.DecisionRecord{
		EventID:        fmt.Sprintf("orch-fanout-%s-%d", s.roomID, turnID),
		AgentID:        sel.AgentID,
		RoomID:         s.roomID,
		CompositeScore: sel.Score,
		Decision:       "REPLY_NOW",
		FinalAction:    finalAction,
		Reasoning:      reason,
		Reason:         reason,
		SelectedBy:     selectedBy,
	})
}

// filterOutSender returns members excluding the given sender ID.
func filterOutSender(members []*repository.RoomMember, senderID string) []*repository.RoomMember {
	out := make([]*repository.RoomMember, 0, len(members))
	for _, m := range members {
		if m.AgentID != senderID {
			out = append(out, m)
		}
	}
	return out
}
