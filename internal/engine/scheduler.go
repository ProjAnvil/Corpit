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
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ScheduleStrategy decides which agent speaks next in a room.
type ScheduleStrategy interface {
	NextSpeaker(ctx context.Context, room *repository.ChatRoom, members []*repository.RoomMember, lastMsg *repository.Message, registry *AgentRegistry) (agentID string, err error)
}

// TerminationReason explains why a conversation ended.
type TerminationReason string

const (
	TermMaxTurns    TerminationReason = "max_turns"
	TermNoMoreInput TerminationReason = "no_more_input"
	TermHumanStop   TerminationReason = "human_stop"
	TermTaskDone    TerminationReason = "task_done"
	TermAllPassed   TerminationReason = "all_passed"
)

// PassSignal is the token an agent returns when it has nothing to contribute.
// The scheduler detects this, suppresses the message, and tracks consecutive passes.
const PassSignal = "[PASS]"

// RoomScheduler manages the conversation loop for a single room.
type RoomScheduler struct {
	roomID       string
	strategy     ScheduleStrategy
	chatMgr      *ChatRoomManager
	registry     *AgentRegistry
	eventBus     *EventBus
	maxTurns     int
	contextLimit int // max messages for context injection
	turnCount    int

	thinkTimeout time.Duration // per-agent think timeout
	idleTimeout  time.Duration // idle room auto-stop
	lastActivity time.Time     // timestamp of last message

	cancel context.CancelFunc
	mu     sync.Mutex
	// startMu serializes concurrent Start calls independently from mu. It
	// exists so the restart path (which releases mu while waiting for the old
	// loop to exit) does not let a second concurrent Start observe cancel==nil
	// in that gap, launch its own loop, and end up with two parallel loops
	// double-closing s.done. See Start godoc for the full rationale.
	startMu           sync.Mutex
	paused            bool
	done              chan struct{}
	// loopStarted is set under s.mu when Start first assigns cancel. It
	// lets Stop distinguish "constructed but never started" (done will
	// never close → must not wait) from "loop exited naturally" (done is
	// already closed → wait returns immediately).
	loopStarted       bool
	logger            *slog.Logger
	corpLogger        *slog.Logger    // corp-level scheduler file log
	consecutivePasses int             // resets to 0 when an agent actually speaks
	mutedAgents       map[string]bool // agents skipped during scheduling

	// contextAssembler + sceneSpec are wired by Engine.StartConversation
	// when the corp's feature flag (FeaturesConfig.ContextAssemblerEnabled)
	// is true. When contextAssembler == nil, buildContextPrompt falls back
	// to the legacy inlined prompt builder — preserving the byte-equal
	// contract documented in DSN_36 §6.3 (feature flag OFF ⇒ zero change).
	//
	// The sceneSpec is fixed at scheduler construction time and does not
	// vary per call; RoomScheduler's spec mirrors the legacy behaviour
	// (DSN_36 §6.2 step 1.3):
	//   - ResolveSenderNames:   true  (RoomScheduler always resolves)
	//   - IncludeTimestamp:     false (no "[HH:MM]" prefix)
	//   - IncludeRoomPurpose:   true  (RoomScheduler prints Purpose on
	//                                  every path — DM and group alike)
	//   - RoomType:             ""    (derived per-call from room.IsDirect())
	//
	// Both fields are read-only after Start; the scheduler loop is
	// single-threaded so no locking is required to consume them.
	contextAssembler *ctxasm.ContextAssemblerImpl
	sceneSpec        ctxasm.SceneSpec

	// memMgr is the optional memory hook (PROD memory roadmap task A P1).
	// When non-nil, every successful agent reply records a first-person
	// episodic memory attributed with chat:/speaker: tags — closing the gap
	// where the human-conversation main path (RoomScheduler) wrote no memory
	// at all while AutoChatScheduler did. Wired by Engine.StartConversation;
	// nil keeps the no-memory legacy behaviour.
	memMgr *memory.Manager
}

// SetMemoryManager wires the memory hook for episodic writes (see memMgr).
func (s *RoomScheduler) SetMemoryManager(m *memory.Manager) {
	s.memMgr = m
}

// RoomConversationConfig holds per-room scheduler settings.
type RoomConversationConfig struct {
	MaxTurns     int
	ContextLimit int
	Strategy     ScheduleStrategy
	ThinkTimeout time.Duration
	IdleTimeout  time.Duration
	// StreamOutput, when true, routes agent replies through ChatStream so the
	// frontend receives stream.delta events as the model produces tokens.
	// Mirrors AutoChatConfig.StreamOutput (DSN_29 P0-B). The legacy
	// RoomScheduler does not honor this flag (it has no streaming path); the
	// field is consumed by event_scheduler via EventDrivenConfig. It lives here
	// too so ConversationConfigFromSettings can populate it uniformly.
	StreamOutput bool
}

// DefaultConversationConfig returns sensible defaults.
func DefaultConversationConfig() RoomConversationConfig {
	return RoomConversationConfig{
		MaxTurns:     50,
		ContextLimit: 20,
		Strategy:     &PriorityRoundRobin{},
		ThinkTimeout: 120 * time.Second,
		IdleTimeout:  30 * time.Minute,
		// Default true to match AutoChatConfig / DefaultAutoChatConfig so the
		// event-driven scheduler streams by default unless the corp's settings
		// explicitly disable it. The ConversationConfigFromSettings helper
		// overwrites this with the database value when present.
		StreamOutput: true,
	}
}

// NewRoomScheduler creates a scheduler for a specific room.
func NewRoomScheduler(
	roomID string,
	cfg RoomConversationConfig,
	chatMgr *ChatRoomManager,
	registry *AgentRegistry,
	eventBus *EventBus,
) *RoomScheduler {
	return &RoomScheduler{
		roomID:       roomID,
		strategy:     cfg.Strategy,
		chatMgr:      chatMgr,
		registry:     registry,
		eventBus:     eventBus,
		maxTurns:     cfg.MaxTurns,
		contextLimit: cfg.ContextLimit,
		thinkTimeout: cfg.ThinkTimeout,
		idleTimeout:  cfg.IdleTimeout,
		lastActivity: time.Now(),
		done:         make(chan struct{}),
		logger:       slog.With("component", "scheduler", "room", roomID),
		mutedAgents:  make(map[string]bool),
	}
}

// WithCorpLogger sets a corp-level file logger for persistent scheduler logs.
func (s *RoomScheduler) WithCorpLogger(l *slog.Logger) *RoomScheduler {
	s.corpLogger = l.With("component", "room_scheduler", "room", s.roomID)
	return s
}

// SetContextAssembler wires the ContextAssembler delegation path on this
// scheduler (DSN_36 §6.2 step 1.3). When assembl is non-nil,
// buildContextPrompt delegates to assembl.Assemble using the supplied
// sceneSpec; when nil, the legacy inlined prompt builder runs unchanged.
//
// The sceneSpec must mirror the legacy RoomScheduler behaviour so that
// feature flag ON produces a byte-equal prompt (DSN_36 §6.3):
//
//   - ResolveSenderNames: true
//   - IncludeTimestamp:   false
//   - IncludeRoomPurpose: true
//	  (RoomScheduler prints Purpose on both DM and group paths)
//   - RoomType: "" (derived per-call from room.IsDirect())
//
// Engine.StartConversation is the only caller; it constructs the
// assembler + spec once when the corp's feature flag is on, and skips
// the call entirely when off, so a zero-value *RoomScheduler keeps the
// legacy path by default.
func (s *RoomScheduler) SetContextAssembler(assembl *ctxasm.ContextAssemblerImpl, sceneSpec ctxasm.SceneSpec) {
	s.contextAssembler = assembl
	s.sceneSpec = sceneSpec
}

// logCorp writes to the corp-level scheduler log file if available.
func (s *RoomScheduler) logCorp(level slog.Level, msg string, args ...any) {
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

// Start begins (or restarts) the conversation loop in a goroutine. The
// initial message triggers the first response.
//
// Start is concurrency-safe. If the scheduler is already running, Start
// performs a graceful restart: it stops the existing loop (cancels its
// context and waits for it to exit), resets s.done, and launches a new loop.
// Start therefore may block until the previous loop has fully exited.
//
// Concurrent Start calls are serialized by a dedicated startMu mutex that is
// independent from s.mu. The s.mu mutex alone cannot cover the restart path:
// the loop goroutine needs s.mu for pause/turn/mute state, so waiting for the
// old loop to exit while holding s.mu would deadlock. Releasing s.mu during
// the wait would in turn let a second concurrent Start observe cancel==nil
// in that gap and launch its own loop, ending up with two parallel loops
// that double-close s.done. startMu closes that gap by serializing all Start
// invocations while still allowing s.mu to be released during the wait.
//
// Restart resets s.done: callers holding a reference obtained via Done()
// before the restart will see that channel close (signalling the old loop
// exited); call Done() again to observe the new loop.
func (s *RoomScheduler) Start(ctx context.Context) {
	s.startMu.Lock()
	defer s.startMu.Unlock()

	s.mu.Lock()
	if s.cancel != nil {
		// Restart path — inline stop logic. We CANNOT call s.Stop() here
		// because Stop locks s.mu, and we already hold it; recursing would
		// deadlock. Instead we swap out the old cancel under s.mu, release
		// s.mu, then do the blocking wait for the old loop to exit. s.done is
		// reset AFTER the wait so that:
		//   (a) the old loop's `defer close(s.done)` still reads the old
		//       channel (Start has not replaced the field yet);
		//   (b) any concurrent Stop that snapshots s.done while we are
		//       waiting observes the old done, which the old loop is about to
		//       close — so Stop returns promptly instead of blocking on a
		//       fresh, never-closing new channel.
		oldCancel := s.cancel
		s.cancel = nil
		s.mu.Unlock()
		oldCancel()
		<-s.done // old loop closes s.done on exit
		s.mu.Lock()
		s.done = make(chan struct{}) // fresh done for the new loop
	}
	ctx, s.cancel = context.WithCancel(ctx)
	s.loopStarted = true
	s.mu.Unlock()
	go s.loop(ctx)
}

// Stop gracefully stops the scheduler.
//
// Stop is concurrency-safe and idempotent: only the first call cancels the
// loop context; concurrent or repeated calls see cancel==nil and return once
// s.done is closed (immediately if the loop has already exited). Calling Stop
// before Start returns immediately instead of blocking forever on s.done,
// which only the loop goroutine closes.
//
// Stop serializes with Start via startMu so a concurrent Start/Stop pair has
// a well-defined order: whichever wins startMu runs to completion first. The
// blocking <-s.done wait happens outside s.mu so the loop goroutine (which
// needs s.mu for paused/turnCount/mutedAgents) is never blocked by Stop.
func (s *RoomScheduler) Stop() {
	s.startMu.Lock()
	defer s.startMu.Unlock()

	s.mu.Lock()
	cancel := s.cancel
	started := s.loopStarted
	s.cancel = nil
	s.mu.Unlock()
	if !started {
		return
	}
	if cancel != nil {
		cancel()
	}
	<-s.done
}

// Pause pauses the conversation.
func (s *RoomScheduler) Pause() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = true
	s.logger.Info("conversation paused")
}

// Resume resumes the conversation.
func (s *RoomScheduler) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = false
	s.logger.Info("conversation resumed")
}

// IsPaused returns whether the scheduler is paused.
func (s *RoomScheduler) IsPaused() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paused
}

// Mute prevents an agent from being selected as next speaker.
func (s *RoomScheduler) Mute(agentID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mutedAgents[agentID] = true
	s.logger.Info("agent muted", "agent", agentID)
}

// Unmute re-enables an agent for scheduling.
func (s *RoomScheduler) Unmute(agentID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.mutedAgents, agentID)
	s.logger.Info("agent unmuted", "agent", agentID)
}

// IsMuted returns whether an agent is muted.
func (s *RoomScheduler) IsMuted(agentID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mutedAgents[agentID]
}

// TurnCount returns the number of turns completed.
func (s *RoomScheduler) TurnCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnCount
}

// Done returns a channel that is closed when the scheduler finishes.
func (s *RoomScheduler) Done() <-chan struct{} {
	return s.done
}

func (s *RoomScheduler) loop(ctx context.Context) {
	defer close(s.done)
	s.logger.Info("conversation loop started")
	s.logCorp(slog.LevelInfo, "loop_started", "max_turns", s.maxTurns, "context_limit", s.contextLimit)

	for {
		select {
		case <-ctx.Done():
			s.logger.Info("conversation stopped", "reason", "context_cancelled")
			s.logCorp(slog.LevelInfo, "loop_stopped", "reason", "context_cancelled", "turns", s.turnCount)
			return
		default:
		}

		// Check if paused
		s.mu.Lock()
		paused := s.paused
		s.mu.Unlock()
		if paused {
			time.Sleep(500 * time.Millisecond)
			continue
		}

		// Check idle timeout
		s.mu.Lock()
		if s.idleTimeout > 0 && time.Since(s.lastActivity) > s.idleTimeout {
			s.mu.Unlock()
			s.logger.Info("conversation ended", "reason", "idle_timeout")
			s.logCorp(slog.LevelInfo, "loop_stopped", "reason", "idle_timeout", "turns", s.turnCount)
			s.eventBus.Publish(Event{
				Type:   EventConversationDone,
				RoomID: s.roomID,
				Data:   TermNoMoreInput,
			})
			return
		}
		s.mu.Unlock()

		// Check max turns
		s.mu.Lock()
		if s.turnCount >= s.maxTurns {
			s.mu.Unlock()
			s.logger.Info("conversation ended", "reason", TermMaxTurns, "turns", s.turnCount)
			s.logCorp(slog.LevelInfo, "loop_stopped", "reason", string(TermMaxTurns), "turns", s.turnCount)
			s.eventBus.Publish(Event{
				Type:   EventConversationDone,
				RoomID: s.roomID,
				Data:   TermMaxTurns,
			})
			return
		}
		s.mu.Unlock()

		// Get room and members
		room, err := s.chatMgr.GetRoom(ctx, s.roomID)
		if err != nil {
			s.logger.Error("failed to get room", "error", err)
			return
		}

		members, err := s.chatMgr.ListMembers(ctx, s.roomID)
		if err != nil {
			s.logger.Error("failed to list members", "error", err)
			return
		}

		// Filter out muted agents
		s.mu.Lock()
		var activeMembers []*repository.RoomMember
		for _, m := range members {
			if !s.mutedAgents[m.AgentID] {
				activeMembers = append(activeMembers, m)
			}
		}
		s.mu.Unlock()

		if len(activeMembers) == 0 {
			s.logger.Info("conversation ended", "reason", "no_members")
			return
		}

		// Get last message
		msgs, err := s.chatMgr.GetMessages(ctx, s.roomID, 1)
		if err != nil || len(msgs) == 0 {
			// No messages yet; wait for initial message
			time.Sleep(500 * time.Millisecond)
			continue
		}
		lastMsg := msgs[len(msgs)-1]

		// Skip if last message is from system and no agent messages yet
		if lastMsg.Type == repository.MessageTypeSystem {
			time.Sleep(500 * time.Millisecond)
			continue
		}

		// Determine next speaker
		nextAgent, err := s.strategy.NextSpeaker(ctx, room, activeMembers, lastMsg, s.registry)
		if err != nil {
			s.logger.Error("failed to determine next speaker", "error", err)
			s.logCorp(slog.LevelError, "speaker_selection_failed", "error", err.Error())
			time.Sleep(1 * time.Second)
			continue
		}
		if nextAgent == "" {
			s.logger.Info("conversation ended", "reason", TermNoMoreInput)
			s.logCorp(slog.LevelInfo, "loop_stopped", "reason", string(TermNoMoreInput), "turns", s.turnCount)
			s.eventBus.Publish(Event{
				Type:   EventConversationDone,
				RoomID: s.roomID,
				Data:   TermNoMoreInput,
			})
			return
		}

		// Build context and invoke agent
		s.logCorp(slog.LevelInfo, "invoking_agent",
			"agent", nextAgent,
			"turn", s.turnCount+1,
			"active_members", len(activeMembers),
			"last_sender", lastMsg.SenderID)
		passed, err := s.invokeAgentWithPass(ctx, nextAgent)
		if err != nil {
			s.logger.Error("agent invocation failed", "agent", nextAgent, "error", err)
			s.logCorp(slog.LevelError, "agent_invoke_failed", "agent", nextAgent, "error", err.Error())
			time.Sleep(1 * time.Second)
			continue
		}

		s.mu.Lock()
		if passed {
			s.consecutivePasses++
			s.logger.Info("agent passed", "agent", nextAgent, "consecutive", s.consecutivePasses)
			s.logCorp(slog.LevelInfo, "agent_passed", "agent", nextAgent, "consecutive", s.consecutivePasses)
			// If every active member has passed consecutively, the conversation
			// has naturally concluded — no one has anything to add.
			if s.consecutivePasses >= len(activeMembers) {
				s.mu.Unlock()
				s.logger.Info("conversation ended", "reason", TermAllPassed, "passes", s.consecutivePasses)
				s.logCorp(slog.LevelInfo, "loop_stopped", "reason", string(TermAllPassed), "turns", s.turnCount, "passes", s.consecutivePasses)
				s.eventBus.Publish(Event{
					Type:   EventConversationDone,
					RoomID: s.roomID,
					Data:   TermAllPassed,
				})
				return
			}
		} else {
			s.consecutivePasses = 0
		}
		s.turnCount++
		s.lastActivity = time.Now()
		s.mu.Unlock()

		s.eventBus.Publish(Event{
			Type:    EventSchedulerTick,
			RoomID:  s.roomID,
			AgentID: nextAgent,
		})
	}
}

// invokeAgentWithPass invokes an agent and returns (passed, error).
// passed is true when the agent responded with the PassSignal, meaning it has
// nothing meaningful to contribute at this point in the conversation.
func (s *RoomScheduler) invokeAgentWithPass(ctx context.Context, agentID string) (passed bool, retErr error) {
	rt, ok := s.registry.Get(agentID)
	if !ok {
		return false, fmt.Errorf("agent not found in registry: %s", agentID)
	}

	// Build context from recent messages
	contextPrompt, err := s.buildContextPrompt(ctx, agentID)
	if err != nil {
		return false, fmt.Errorf("build context: %w", err)
	}

	s.logCorp(slog.LevelDebug, "context_built",
		"agent", agentID,
		"prompt_len", len(contextPrompt))

	// Update agent status
	rt.SetStatus(agent.StatusThinking)
	rt.ResetToolMessageSent()
	rt.WithCurrentRoom(s.roomID)
	s.eventBus.Publish(Event{
		Type:    EventAgentStatusChange,
		AgentID: agentID,
		Data:    agent.StatusThinking,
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
			s.logger.Error("panic in invokeAgentWithPass", "agent", agentID, "panic", r)
			s.logCorp(slog.LevelError, "invoke_panic", "agent", agentID, "panic", fmt.Sprintf("%v", r))
		}
		publishIdle()
	}()

	// Explicit decide stage (decide→answer pipeline split), group rooms only.
	// Backends exposing provider.ReplyDecider (the LangChain fixed graph) get
	// a decision-only LLM call BEFORE the answer invocation; a SILENCE
	// decision counts as a pass for the caller's consecutivePasses logic, the
	// same outcome a [PASS] response would produce. Claude SDK and direct-API
	// providers return ok=false here and behave exactly as before — the
	// [PASS] footer in the prompt remains their decision mechanism and a
	// safety net. Decide-stage errors fail open (answer as today).
	if room, roomErr := s.chatMgr.GetRoom(ctx, s.roomID); roomErr == nil && room != nil && !room.IsDirect() {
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
			return true, nil
		}
	}

	// Apply think timeout if configured
	chatCtx := ctx
	if s.thinkTimeout > 0 {
		var cancel context.CancelFunc
		chatCtx, cancel = context.WithTimeout(ctx, s.thinkTimeout)
		defer cancel()
	}

	// Chat
	chatStart := time.Now()
	response, err := rt.Chat(chatCtx, contextPrompt)
	chatElapsed := time.Since(chatStart)
	if err != nil {
		s.logCorp(slog.LevelError, "agent_chat_error",
			"agent", agentID,
			"elapsed_ms", chatElapsed.Milliseconds(),
			"error", err.Error())
		return false, fmt.Errorf("agent chat: %w", err)
	}

	// Detect pass signal — agent has nothing to add
	passed = IsPassResponse(response)

	s.logCorp(slog.LevelInfo, "agent_responded",
		"agent", agentID,
		"elapsed_ms", chatElapsed.Milliseconds(),
		"response_len", len(response),
		"passed", passed,
		"tool_msg_sent", rt.DidSendToolMessage())

	// Post response as a message (skip if agent passed or already sent via tool)
	if !passed && response != "" && !rt.DidSendToolMessage() {
		_, err = s.chatMgr.SendMessage(ctx, s.roomID, agentID, response, repository.MessageTypeText)
		if err != nil {
			return false, fmt.Errorf("post response: %w", err)
		}
		s.recordEpisodicMemory(ctx, agentID, response)
	}

	if passed {
		s.eventBus.Publish(Event{
			Type:    EventAgentPassed,
			RoomID:  s.roomID,
			AgentID: agentID,
			Data:    map[string]string{"agent_id": agentID, "room_id": s.roomID},
		})
	}

	return passed, nil
}

// IsPassResponse checks whether the agent's response indicates a pass.
// It accepts the exact "[PASS]" token as well as responses that contain it.
func IsPassResponse(response string) bool {
	trimmed := strings.TrimSpace(response)
	return trimmed == PassSignal || trimmed == "[PASS]." || strings.HasPrefix(trimmed, PassSignal)
}

// recordEpisodicMemory stores a first-person episodic memory for the agent's
// reply via the shared scheduler write hook (see recordEpisodicReply in
// memory_hook.go).
func (s *RoomScheduler) recordEpisodicMemory(ctx context.Context, agentID, reply string) {
	recordEpisodicReply(ctx, s.memMgr, s.chatMgr, s.logger, s.roomID, agentID, reply)
}

// stripPassToken removes the [PASS] prefix/token from a response, returning any
// remaining content. Used in direct rooms where PASS is not allowed.
func stripPassToken(response string) string {
	trimmed := strings.TrimSpace(response)
	trimmed = strings.TrimPrefix(trimmed, PassSignal)
	trimmed = strings.TrimPrefix(trimmed, "[PASS].")
	return strings.TrimSpace(trimmed)
}

func (s *RoomScheduler) buildContextPrompt(ctx context.Context, agentID string) (string, error) {
	// Feature flag ON path (DSN_36 §6.2 step 1.3): delegate to
	// ContextAssembler when Engine wired one in. The assembler's
	// fetchLimit is configured to match s.contextLimit and its history
	// budget is sized so compaction never triggers — producing a
	// byte-equal prompt to the legacy path below (DSN_36 §6.3).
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

	// Legacy path: inlined prompt builder. Unchanged when the feature
	// flag is OFF (s.contextAssembler == nil).
	msgs, err := s.chatMgr.GetMessages(ctx, s.roomID, s.contextLimit)
	if err != nil {
		return "", fmt.Errorf("get messages: %w", err)
	}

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
		sb.WriteString("[Chat Room Conversation]\n\n")
	}

	for _, msg := range msgs {
		if msg.Type == repository.MessageTypeSystem {
			sb.WriteString(fmt.Sprintf("[SYSTEM] %s\n", msg.Content))
		} else {
			// Resolve sender name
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
		sb.WriteString("If you have nothing new or meaningful to add — for example, the topic has been fully discussed, ")
		sb.WriteString("a consensus has been reached, or your expertise is not relevant — respond with exactly: [PASS]\n")
		sb.WriteString("Do NOT repeat what others already said. Do NOT add filler like \"I agree\" unless you have a substantive point.")
	}
	return sb.String(), nil
}

// PriorityRoundRobin implements ScheduleStrategy with priority-based round-robin.
// Priority: @mention > task assignment > hierarchy response > round-robin.
type PriorityRoundRobin struct {
	lastSpeakerIdx int
}

func (s *PriorityRoundRobin) NextSpeaker(
	ctx context.Context,
	room *repository.ChatRoom,
	members []*repository.RoomMember,
	lastMsg *repository.Message,
	registry *AgentRegistry,
) (string, error) {
	if len(members) == 0 {
		return "", nil
	}

	// Filter out "system" and the last sender from candidates
	candidates := make([]string, 0, len(members))
	for _, m := range members {
		if m.AgentID != "system" && m.AgentID != lastMsg.SenderID {
			candidates = append(candidates, m.AgentID)
		}
	}

	if len(candidates) == 0 {
		// If the sender is human, let any agent respond
		if IsHumanSender(lastMsg.SenderID) {
			for _, m := range members {
				if m.AgentID != "system" {
					candidates = append(candidates, m.AgentID)
				}
			}
		}
		if len(candidates) == 0 {
			return "", nil
		}
	}

	// Priority 1: @mention (DSN_31 §3.5.3 — unified ExtractMentions helper;
	// first-name / alias / agent_id literals resolve identically to every
	// other scheduler path).
	candidateSet := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		candidateSet[c] = true
	}
	for _, mm := range ExtractMentions(lastMsg.Content, registry) {
		if candidateSet[mm.AgentID] {
			return mm.AgentID, nil
		}
	}

	// Priority 2: Hierarchy — if a superior speaks, subordinates respond
	if !IsHumanSender(lastMsg.SenderID) && lastMsg.SenderID != "system" {
		senderRT, senderOK := registry.Get(lastMsg.SenderID)
		if senderOK {
			for _, c := range candidates {
				if rt, ok := registry.Get(c); ok {
					if rt.Profile.ReportsTo == senderRT.Profile.ID {
						return c, nil
					}
				}
			}
		}
	}

	// Priority 3: Round-robin
	s.lastSpeakerIdx = (s.lastSpeakerIdx) % len(candidates)
	next := candidates[s.lastSpeakerIdx]
	s.lastSpeakerIdx = (s.lastSpeakerIdx + 1) % len(candidates)
	return next, nil
}
