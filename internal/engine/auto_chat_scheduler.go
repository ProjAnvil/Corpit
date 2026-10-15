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
	"github.com/ProjAnvil/Corpit/internal/decision"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// AutoChatConfig holds configuration for the AutoChatScheduler.
type AutoChatConfig struct {
	MaxTurns             int           // max message turns (default 200)
	ThinkTimeout         time.Duration // agent thinking timeout (default 120s)
	IdleTimeout          time.Duration // group silence timeout (default 30m)
	BatchWindow          time.Duration // speaking coordinator batch window (default 300ms)
	MaxRepliesPerTrigger int           // max agent replies per trigger message (default 2)
	DegradationMode      string        // "FULL" | "REDUCED" | "MINIMAL" (default "FULL")
	StreamOutput         bool          // true = stream response tokens, false = whole output (default true)
	MentionMode          string        // "exclusive" | "priority" — how @mentions gate other agents (default "exclusive")
}

// DegradationMode constants.
const (
	DegradeFull    = "FULL"    // full three-layer filtering + deep reasoning
	DegradeReduced = "REDUCED" // skip semantic score, use graph + topic only
	DegradeMinimal = "MINIMAL" // only respond to @mentions, all others silence
)

// MentionMode constants (PROD P1-1/P1-2).
//
// These control how @mentions gate agent participation in group chats when the
// message contains at least one @mention. Messages without any @mention always
// use broadcast mode (every agent goes through the normal scoring pipeline).
const (
	// MentionModeExclusive (default): when a message contains @mentions, only
	// the mentioned agents may speak; all others are silenced for that trigger.
	MentionModeExclusive = "exclusive"
	// MentionModePriority: mentioned agents must reply (REPLY_NOW), but
	// non-mentioned agents still go through the normal FULL scoring pipeline
	// and may supplement. Power-user escape hatch, not the default.
	MentionModePriority = "priority"
)

// DefaultAutoChatConfig returns sensible defaults.
func DefaultAutoChatConfig() AutoChatConfig {
	return AutoChatConfig{
		MaxTurns:             200,
		ThinkTimeout:         120 * time.Second,
		IdleTimeout:          30 * time.Minute,
		BatchWindow:          300 * time.Millisecond,
		MaxRepliesPerTrigger: 2,
		DegradationMode:      DegradeFull,
		StreamOutput:         true,
		MentionMode:          MentionModeExclusive,
	}
}

// AutoChatScheduler implements perception-based agent scheduling for group chats.
type AutoChatScheduler struct {
	roomID       string
	config       AutoChatConfig
	chatMgr      *ChatRoomManager
	registry     *AgentRegistry
	eventBus     *EventBus
	socialGraph  *SocialGraph
	topicTracker *TopicTracker
	coordinator  *SpeakingCoordinator
	memManager   *memory.Manager
	decisionRepo *repository.DecisionRecordRepo

	distiller        *memory.Distiller
	episodicCounters map[string]int

	// per-agent instances
	monologues  map[string]*agent.InnerMonologue
	workingMems map[string]*agent.WorkingMemory

	// decisionEngineProvider supplies the live decision engine + config in
	// one consistent read (DSN_44 §4.4). nil (tests, bare construction)
	// means builtin — the CONSIDER branch falls through to the legacy
	// decide paths unchanged.
	decisionEngineProvider func() (decision.Engine, *decision.EngineConfig)

	turnCount  int
	cancel     context.CancelFunc
	done       chan struct{}
	subs       []Subscription
	mu         sync.Mutex
	logger     *slog.Logger
	corpLogger *slog.Logger // corp-level scheduler file log

	// contextAssembler + sceneSpec are wired by
	// Engine.StartAutoConversation when the corp's feature flag
	// (FeaturesConfig.ContextAssemblerEnabled) is true (DSN_36 §6.2 B3.0).
	// When contextAssembler == nil, generateReply / generateDirectReply /
	// generateDirectReplyStream fall back to their legacy inlined prompt
	// builders — preserving the byte-equal contract (feature flag OFF ⇒ zero
	// change).
	//
	// The sceneSpec holds the base fields fixed at construction time
	// (ResolveSenderNames=false, IncludeTimestamp=true,
	// IncludeRoomPurpose=true, RoomType="" derived per-call). Two per-call
	// overrides are needed in step 2.2:
	//   - DM paths (generateDirectReply / generateDirectReplyStream):
	//     override Scene.IncludeRoomPurpose=false (DM suppresses Purpose).
	//   - RoomType is left "" so the assembler derives group vs DM from
	//     room.IsDirect(), matching the legacy branching.
	contextAssembler *ctxasm.ContextAssemblerImpl
	sceneSpec        ctxasm.SceneSpec

	// toolApproval is the optional room-scoped approval hook; wired by
	// Engine.StartAutoConversation. When non-nil, the reply paths inject a
	// per-turn ToolApprovalCallback (via Runtime.SetToolApprovalCallback) so
	// supervised-mode approvals carry this room's ID (DM rooms resolve to
	// AutoChat, so this covers 1-on-1 approval prompts too). nil keeps the
	// room-less boot-time provider callback.
	toolApproval *ToolApprovalManager
}

// SetToolApprovalManager wires the room-scoped tool-approval hook (see
// toolApproval). Engine.StartAutoConversation is the only production caller;
// nil (or never called) keeps the room-less boot-time callback.
func (s *AutoChatScheduler) SetToolApprovalManager(m *ToolApprovalManager) {
	s.toolApproval = m
}

// injectRoomApprovalCallback arms the room-scoped tool-approval callback for
// one provider call. Call clearRoomApprovalCallback (deferred or right after
// the call) so the callback cannot leak into the next turn.
func (s *AutoChatScheduler) injectRoomApprovalCallback(ctx context.Context, rt *agent.Runtime, agentID string) {
	if s.toolApproval == nil {
		return
	}
	rt.SetToolApprovalCallback(s.toolApproval.RoomScopedCallback(s.roomID, agentID, s.chatMgr.AgentDisplayName(ctx, agentID)))
}

func (s *AutoChatScheduler) clearRoomApprovalCallback(rt *agent.Runtime) {
	rt.SetToolApprovalCallback(nil)
}

// NewAutoChatScheduler creates a new AutoChatScheduler.
func NewAutoChatScheduler(
	roomID string,
	config AutoChatConfig,
	chatMgr *ChatRoomManager,
	registry *AgentRegistry,
	eventBus *EventBus,
	socialGraph *SocialGraph,
	topicTracker *TopicTracker,
	coordinator *SpeakingCoordinator,
	memManager *memory.Manager,
	decisionRepo *repository.DecisionRecordRepo,
) *AutoChatScheduler {
	if config.DegradationMode == "" {
		config.DegradationMode = DegradeFull
	}
	if config.MentionMode == "" {
		config.MentionMode = MentionModeExclusive
	}
	return &AutoChatScheduler{
		roomID:           roomID,
		config:           config,
		chatMgr:          chatMgr,
		registry:         registry,
		eventBus:         eventBus,
		socialGraph:      socialGraph,
		topicTracker:     topicTracker,
		coordinator:      coordinator,
		memManager:       memManager,
		decisionRepo:     decisionRepo,
		episodicCounters: make(map[string]int),
		monologues:       make(map[string]*agent.InnerMonologue),
		workingMems:      make(map[string]*agent.WorkingMemory),
		done:             make(chan struct{}),
		logger:           slog.With("component", "auto_chat_scheduler", "room", roomID),
	}
}

// WithCorpLogger sets a corp-level file logger for persistent scheduler logs.
func (s *AutoChatScheduler) WithCorpLogger(l *slog.Logger) *AutoChatScheduler {
	s.corpLogger = l.With("component", "auto_chat_scheduler", "room", s.roomID)
	return s
}

// WithDecisionEngineProvider wires the decision-engine provider (DSN_44).
// The scheduler calls it per CONSIDER-zone evaluation; hot-swaps via
// Engine.SetDecisionEngine are picked up on the next message.
func (s *AutoChatScheduler) WithDecisionEngineProvider(fn func() (decision.Engine, *decision.EngineConfig)) *AutoChatScheduler {
	s.decisionEngineProvider = fn
	return s
}

// SetContextAssembler wires the ContextAssembler delegation path on this
// scheduler (DSN_36 §6.2 B3.0). When assembl is non-nil, generateReply /
// generateDirectReply / generateDirectReplyStream delegate to
// assembl.Assemble using the supplied sceneSpec; when nil, the legacy
// inlined prompt builders run unchanged.
//
// The sceneSpec must mirror the legacy AutoChatScheduler behaviour so
// that feature flag ON produces a byte-equal prompt (DSN_36 §6.3):
//
//   - ResolveSenderNames: false (raw senderID in "[HH:MM] senderID: ...")
//   - IncludeTimestamp:   true  ("[HH:MM]" prefix on every message)
//   - IncludeRoomPurpose: true  (group path prints Purpose; DM paths
//     override to false per-call in step 2.2)
//   - RoomType: "" (derived per-call from room.IsDirect())
//
// Engine.StartAutoConversation is the only caller; it constructs the
// assembler + spec once when the corp's feature flag is on, and skips
// the call entirely when off, so a zero-value *AutoChatScheduler keeps
// the legacy path by default.
func (s *AutoChatScheduler) SetContextAssembler(assembl *ctxasm.ContextAssemblerImpl, sceneSpec ctxasm.SceneSpec) {
	s.contextAssembler = assembl
	s.sceneSpec = sceneSpec
}

// logCorp writes to the corp-level scheduler log file if available.
func (s *AutoChatScheduler) logCorp(level slog.Level, msg string, args ...any) {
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

// Start begins the auto-chat scheduler, subscribing to events.
//
// Start is concurrency-safe and idempotent: calling Start on an already
// running scheduler is a no-op (cancel is non-nil while the silence monitor
// is active). The s.mu mutex guards s.cancel and s.subs against concurrent
// Start/Stop, eliminating the data race on the bare cancel field that
// previously existed here. The silenceMonitor goroutine is launched outside
// the lock to keep the critical section short.
func (s *AutoChatScheduler) Start(ctx context.Context) {
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return // already running — idempotent no-op
	}
	ctx, s.cancel = context.WithCancel(ctx)

	// Subscribe to relevant events (subs append guarded by s.mu so concurrent
	// Stop observes a consistent snapshot instead of racing on the slice).
	s.subs = append(s.subs, s.eventBus.Subscribe(EventRoomMessage, func(e Event) {
		if e.RoomID == s.roomID {
			go s.onMessage(ctx, e)
		}
	}))
	s.subs = append(s.subs, s.eventBus.Subscribe(EventTopicShifted, func(e Event) {
		if e.RoomID == s.roomID {
			s.onTopicShift(e)
		}
	}))
	s.subs = append(s.subs, s.eventBus.Subscribe(EventAgentJoinedRoom, func(e Event) {
		if e.RoomID == s.roomID {
			go s.onAgentJoined(ctx, e)
		}
	}))
	s.mu.Unlock()

	// Start silence monitor (outside the lock to keep the critical section short).
	go s.silenceMonitor(ctx)

	s.logger.Info("auto-chat scheduler started")
	s.logCorp(slog.LevelInfo, "started", "degradation", s.config.DegradationMode, "max_turns", s.config.MaxTurns)
}

// Stop shuts down the scheduler.
//
// Stop is concurrency-safe and idempotent. The s.mu mutex is held only while
// reading/clearing s.cancel and snapshotting s.subs (plus the turnCount
// snapshot for the stop log line, which would otherwise be a racy read). The
// blocking Unsubscribe calls happen outside the lock so the EventBus mutex
// can never deadlock against s.mu.
func (s *AutoChatScheduler) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	subs := s.subs
	s.subs = nil
	turnCount := s.turnCount
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, sub := range subs {
		s.eventBus.Unsubscribe(sub)
	}
	s.logger.Info("auto-chat scheduler stopped")
	s.logCorp(slog.LevelInfo, "stopped", "turns", turnCount)
}

// SetDistiller sets the memory distiller for L3→L4 distillation.
func (s *AutoChatScheduler) SetDistiller(d *memory.Distiller) {
	s.distiller = d
}

// TurnCount returns the current turn count.
func (s *AutoChatScheduler) TurnCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnCount
}

func (s *AutoChatScheduler) onMessage(ctx context.Context, event Event) {
	msg, ok := event.Data.(*repository.Message)
	if !ok || msg == nil {
		return
	}

	s.mu.Lock()
	s.turnCount++
	if s.turnCount > s.config.MaxTurns {
		s.mu.Unlock()
		s.logger.Info("max turns reached, stopping")
		return
	}
	s.mu.Unlock()

	// Skip system messages
	if msg.SenderID == "system" {
		return
	}

	// Update topic tracker
	if s.topicTracker != nil {
		_, _ = s.topicTracker.OnMessage(ctx, s.roomID, msg)
	}

	// Update social graph
	if s.socialGraph != nil {
		// Record CO_DISCUSSED for sender with all recent members
		members, _ := s.chatMgr.ListMembers(ctx, s.roomID)
		for _, m := range members {
			if m.AgentID != msg.SenderID {
				_ = s.socialGraph.RecordInteraction(ctx, msg.SenderID, m.AgentID, "CO_DISCUSSED")
			}
		}

		// Detect IGNORED: check if sender ignored any recent speakers within the 5-msg window
		s.detectIgnored(ctx, msg)
	}

	// Extract @mentions (DSN_31 §3.5 — unified helper replaces per-scheduler
	// local implementations; first-name/alias resolution is now consistent
	// across all 4 scheduler paths).
	mentionMatches := ExtractMentions(msg.Content, s.registry)
	mentionedIDs := MentionIDs(mentionMatches)

	// Record MENTIONED interactions + publish EventAgentMentioned for each
	// resolved @mention (DSN_31 §3.5.4 — revives the previously dead event
	// definition; one event per mentioned agent for frontend highlight +
	// audit).
	for _, mm := range mentionMatches {
		if s.socialGraph != nil {
			_ = s.socialGraph.RecordInteraction(ctx, msg.SenderID, mm.AgentID, "MENTIONED")
		}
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

	// Get room members
	members, err := s.chatMgr.ListMembers(ctx, s.roomID)
	if err != nil {
		s.logger.Error("failed to list members", "error", err)
		return
	}

	// Evaluate each member (excluding sender)
	var wg sync.WaitGroup
	for _, member := range members {
		if member.AgentID == msg.SenderID {
			continue
		}
		wg.Add(1)
		go func(agentID string) {
			defer wg.Done()
			evalCtx, evalCancel := context.WithTimeout(ctx, s.config.ThinkTimeout)
			defer evalCancel()
			s.evaluateAgent(evalCtx, agentID, msg, mentionedIDs)
		}(member.AgentID)
	}
	wg.Wait()
}

func (s *AutoChatScheduler) evaluateAgent(ctx context.Context, agentID string, msg *repository.Message, mentionedIDs []string) {
	rt, ok := s.registry.Get(agentID)
	if !ok {
		return
	}

	// Broadcast thinking status so the frontend shows the indicator.
	rt.SetStatus(agent.StatusThinking)
	s.eventBus.Publish(Event{
		Type:    EventAgentStatusChange,
		RoomID:  s.roomID,
		AgentID: agentID,
		Data:    agent.StatusThinking,
	})
	s.eventBus.Publish(Event{
		Type:    EventAgentThinking,
		RoomID:  s.roomID,
		AgentID: agentID,
		Data:    map[string]string{"agent_id": agentID, "room_id": s.roomID},
	})

	// publishIdle resets agent status and notifies the frontend.
	idlePublished := false
	publishIdle := func() {
		if idlePublished {
			return
		}
		idlePublished = true
		rt.SetStatus(agent.StatusIdle)
		s.eventBus.Publish(Event{
			Type:    EventAgentStatusChange,
			RoomID:  s.roomID,
			AgentID: agentID,
			Data:    agent.StatusIdle,
		})
	}
	defer publishIdle()

	// Direct rooms: skip perception layer, always reply.
	if s.chatMgr.IsDirectRoom(ctx, s.roomID) {
		s.handleDirectReply(ctx, rt, agentID, msg)
		return
	}

	mentioned := contains(mentionedIDs, agentID) || ContainsNameFallback(msg.Content, rt.Profile.Name)

	// Degradation: MINIMAL mode only responds to @mentions
	if s.config.DegradationMode == DegradeMinimal && !mentioned {
		return
	}

	// PROD P1-1/P1-2: @ exclusive mode. When the message carries at least one
	// @mention and the scheduler is in exclusive mode (the default), any agent
	// that is NOT mentioned is silenced for this trigger. The mentioned agents
	// fall through to the normal Perceive pipeline (which marks them as
	// mentioned=true → REPLY_NOW). This turns "@A" into a directional call:
	// only A speaks, even if B/C would score highly on the broadcast pipeline.
	// In priority mode, non-mentioned agents are NOT silenced here — they
	// continue through the FULL scoring pipeline and may supplement.
	if len(mentionedIDs) > 0 && s.config.MentionMode == MentionModeExclusive && !mentioned {
		s.logger.Debug("exclusive mention mode silences non-mentioned agent",
			"agent", rt.Profile.Name,
			"agent_id", agentID,
			"mention_count", len(mentionedIDs))
		s.logCorp(slog.LevelDebug, "exclusive_silence",
			"agent", rt.Profile.Name,
			"agent_id", agentID,
			"reason", "not_in_mentions",
			"mention_count", len(mentionedIDs))
		return
	}

	// Perception layer (zero LLM)
	var graphScore float64
	if s.socialGraph != nil {
		graphScore, _ = s.socialGraph.GetRelationScore(ctx, msg.SenderID, agentID)
	}

	var semanticScore float64
	// Degradation: REDUCED mode skips semantic score
	if s.config.DegradationMode != DegradeReduced {
		semanticScore = agent.RoleMatch(msg.Content, rt.Profile.Role, rt.Profile.Personality.Persona)
	}

	var topicScore float64
	if s.topicTracker != nil {
		topicScore = s.topicTracker.GetRelevance(s.roomID, &rt.Profile)
	}

	result := rt.Perceive(graphScore, semanticScore, topicScore, mentioned)

	// Message-type-aware boost: task/decision/artifact messages get priority
	isAssigned := false
	if msg.Type == repository.MessageTypeTask {
		if meta, err := ParseTaskMeta(msg.Metadata); err == nil && meta.Action == "assigned" {
			isAssigned = true
		}
	}
	typeBoost := MessageTypeBoost(msg.Type, rt.Profile.Role, isAssigned)
	if typeBoost > 0 {
		result.CompositeScore += typeBoost
		// Re-evaluate decision if boosted score crosses threshold
		considerThreshold := rt.Profile.Participation.ConsiderThreshold
		if considerThreshold == 0 {
			considerThreshold = 0.40
		}
		if result.Decision == agent.DecisionSilence && result.CompositeScore >= considerThreshold {
			result.Decision = agent.DecisionConsider
		}
	}

	// Log the decision
	s.logger.Debug("perception result",
		"agent", rt.Profile.Name,
		"decision", result.Decision,
		"composite", result.CompositeScore,
		"graph", result.GraphScore,
		"semantic", result.SemanticScore,
		"topic", result.TopicScore,
		"mentioned", result.WasMentioned)
	s.logCorp(slog.LevelDebug, "perception",
		"agent", rt.Profile.Name,
		"agent_id", agentID,
		"decision", result.Decision,
		"composite", result.CompositeScore,
		"graph", result.GraphScore,
		"semantic", result.SemanticScore,
		"topic", result.TopicScore,
		"mentioned", result.WasMentioned,
		"type_boost", typeBoost)

	// Build decision record for observability
	record := &repository.DecisionRecord{
		EventID:        msg.ID,
		AgentID:        agentID,
		RoomID:         s.roomID,
		GraphScore:     graphScore,
		SemanticScore:  semanticScore,
		TopicScore:     topicScore,
		CompositeScore: result.CompositeScore,
		Decision:       result.Decision,
	}

	switch result.Decision {
	case agent.DecisionSilence:
		record.FinalAction = "SILENCE"
		s.persistDecisionRecord(ctx, record)
		return // ~70% messages stop here

	case agent.DecisionReplyNow:
		s.handleReplyNow(ctx, rt, agentID, msg, record, result.CompositeScore)

	case agent.DecisionConsider:
		s.logger.Info("processing message (consider)", "agent", rt.Profile.Name, "agent_id", agentID, "message_len", len(msg.Content))
		s.logCorp(slog.LevelInfo, "consider_start", "agent", rt.Profile.Name, "agent_id", agentID, "trigger_msg", msg.ID)

		// DSN_44 §4.4: pluggable decision-engine interception. Runs before
		// the backend dispatch so a single insertion covers all three decide
		// paths. Shadow mode records the verdict and falls through; active
		// mode resolves REPLY/SILENCE right here — engine failures also
		// resolve to SILENCE (never a fallback to the main model, §4.5).
		if s.runDecisionEngine(ctx, rt, agentID, msg, record, graphScore) {
			return
		}

		// Decide→answer pipeline split: the CONSIDER branch dispatches on the
		// agent's backend instead of always running the legacy monologue.
		//
		// (a) LangChain backend — explicit decide stage (fixed langgraph
		//     graph, provider/langchain_graph.go). REPLY falls through to the
		//     standard answer path (handleReplyNow → generateReply) so the
		//     reply is drafted by the tools-enabled agent with [PASS] honored,
		//     exactly like REPLY_NOW.
		if dec, ok, decErr := rt.DecideReply(ctx, s.buildReplyDecideContext(ctx, rt, msg, graphScore)); ok {
			if decErr != nil {
				// Construction-level failure (e.g. graph compile). The decide
				// stage is auxiliary — degrade to silence like the monologue
				// does on error rather than failing the pipeline.
				s.logger.Warn("decide stage failed, treating as silence", "agent", rt.Profile.Name, "error", decErr)
				dec = &provider.ReplyDecision{Reply: false, Reason: fmt.Sprintf("decide stage error: %v", decErr)}
			}
			s.logger.Info("langchain decide decision", "agent", rt.Profile.Name, "agent_id", agentID, "reply", dec.Reply, "reason", dec.Reason)
			s.logCorp(slog.LevelInfo, "monologue_done",
				"agent", rt.Profile.Name,
				"agent_id", agentID,
				"action", decideActionString(dec),
				"reason", dec.Reason,
				"backend", "langchain")
			record.MonologueAction = decideActionString(dec)
			record.Reasoning = dec.Reason
			if dec.Reply {
				s.handleReplyNow(ctx, rt, agentID, msg, record, result.CompositeScore)
			} else {
				record.FinalAction = "SILENCE"
				s.persistDecisionRecord(ctx, record)
			}
			return
		}

		// (b) Claude SDK backend — NO separate decide/monologue LLM call by
		//     design: the agent decides autonomously inside the main answer
		//     call via the [PASS] protocol (the group prompt footer instructs
		//     it to emit [PASS] when it has nothing to add). CONSIDER
		//     therefore degrades to the REPLY_NOW path with [PASS] honored.
		if backend, _ := provider.ProviderBackend(rt.Profile.Provider); backend == provider.BackendClaudeSDK {
			s.logCorp(slog.LevelInfo, "consider_autonomous_decide",
				"agent", rt.Profile.Name,
				"agent_id", agentID,
				"backend", string(provider.BackendClaudeSDK))
			s.handleReplyNow(ctx, rt, agentID, msg, record, result.CompositeScore)
			return
		}

		// (c) Direct-API providers (claude-api/openai/gemini/ollama) — legacy
		//     InnerMonologue path, unchanged: one no-tools LLM call that
		//     decides AND drafts the reply.
		monologue := s.getMonologue(agentID, rt)
		wm := s.getWorkingMemory(agentID)
		wm.Update(msg)

		topicSummary := ""
		if s.topicTracker != nil {
			if topic := s.topicTracker.GetTopic(s.roomID); topic != nil {
				topicSummary = topic.Summary
			}
		}

		// Get sender info
		senderName, senderRole := s.getSenderInfo(ctx, msg.SenderID)

		// Get context messages
		contextMsgs, _ := s.chatMgr.GetMessages(ctx, s.roomID, 10)

		// Retrieve memories
		var episodicHits, semanticHits []memory.SearchResult
		episodicHits, semanticHits, _ = monologue.RetrieveMemories(ctx, agentID, senderName, msg.Content)

		input := &agent.MonologueInput{
			Agent:         &rt.Profile,
			Message:       msg,
			ContextMsgs:   contextMsgs,
			GraphScore:    graphScore,
			EpisodicHits:  episodicHits,
			SemanticHits:  semanticHits,
			WorkingMemory: wm,
			TopicSummary:  topicSummary,
			SenderName:    senderName,
			SenderRole:    senderRole,
		}

		// DSN_30 §5.2.3: monologue.Deliberate calls provider internally. The
		// retries are silent (the monologue is auxiliary decision-making, not
		// the main reply path), so we do NOT inject a retry callback here.
		// Deliberate never returns an error — LLM/parse failures degrade to a
		// SILENCE decision by contract.
		decision := monologue.Deliberate(ctx, input)

		s.logger.Info("monologue decision", "agent", rt.Profile.Name, "agent_id", agentID, "action", decision.Action, "content_len", len(decision.Content))
		s.logCorp(slog.LevelInfo, "monologue_done",
			"agent", rt.Profile.Name,
			"agent_id", agentID,
			"action", decision.Action,
			"reason", decision.Reason,
			"content_len", len(decision.Content))
		record.MonologueAction = decision.Action
		record.Reasoning = decision.Reason
		if decision.Action == "REPLY" && decision.Content != "" && !IsPassResponse(decision.Content) {
			s.coordinator.Submit(&SpeakRequest{
				AgentID:   agentID,
				RoomID:    s.roomID,
				TriggerID: msg.ID,
				Content:   decision.Content,
				Score:     result.CompositeScore,
			})
			record.FinalAction = "REPLY"
			s.postReplyMemoryUpdate(ctx, agentID, msg, decision.Content)
		} else {
			record.FinalAction = "SILENCE"
			if IsPassResponse(decision.Content) {
				s.eventBus.Publish(Event{
					Type:    EventAgentPassed,
					RoomID:  s.roomID,
					AgentID: agentID,
					Data:    map[string]string{"agent_id": agentID, "room_id": s.roomID},
				})
			}
		}
		s.persistDecisionRecord(ctx, record)
	}
}

// runDecisionEngine applies the pluggable decision engine to a CONSIDER-zone
// evaluation (DSN_44 §4.4/§4.5). It returns true when the branch is fully
// resolved (active verdict or engine error — the scheduler must not run the
// legacy decide paths), false when the legacy paths must proceed (builtin
// engine, or shadow mode which only annotates the record).
//
// Error contract: a failed engine call resolves to SILENCE with an error
// record and an engine_error pass event — mirroring the legacy decide-stage
// contract (decide.go: never fail the pipeline, degrade to SILENCE). There is
// deliberately NO fallback to the main model.
func (s *AutoChatScheduler) runDecisionEngine(ctx context.Context, rt *agent.Runtime, agentID string, msg *repository.Message, record *repository.DecisionRecord, graphScore float64) bool {
	if s.decisionEngineProvider == nil {
		return false
	}
	eng, cfg := s.decisionEngineProvider()
	if eng == nil || cfg.IsBuiltin() {
		return false
	}

	req := s.buildDecisionRequest(ctx, rt, msg, graphScore)
	res := eng.Decide(ctx, req)

	record.Engine = eng.Name()
	record.EngineProbability = res.Probability
	record.EngineLatencyMs = res.LatencyMs

	// Shadow mode: annotate only and fall through — the legacy decide paths
	// still run and persist this record with their own verdicts, so one row
	// carries both sides for agreement analysis. Shadow NEVER alters
	// behavior: even an engine failure is recorded and swallowed here; the
	// silencing error contract below applies to active mode only. The
	// verdict lives in Reason (the orchestration slot) because the legacy
	// paths own Reasoning.
	if cfg.IsShadow() {
		if res.Err != nil {
			record.EngineMode = "error"
			record.Reason = fmt.Sprintf("decision engine shadow call failed: %v", res.Err)
		} else {
			record.EngineMode = decision.ModeShadow
			record.Reason = fmt.Sprintf("decision engine shadow: reply=%v p=%.2f (threshold %.2f)",
				res.Reply, res.Probability, cfg.Normalized().Threshold)
		}
		s.logCorp(slog.LevelInfo, "decision_engine_shadow",
			"agent", rt.Profile.Name, "agent_id", agentID,
			"reply", res.Reply, "probability", fmt.Sprintf("%.2f", res.Probability),
			"latency_ms", res.LatencyMs, "error", fmt.Sprintf("%v", res.Err))
		return false
	}

	// Engine failure (active mode): silence with an error record and a
	// visible pass indicator — mirroring the legacy decide-stage contract
	// (decide.go: never fail the pipeline, degrade to SILENCE). There is
	// deliberately NO fallback to the main model.
	if res.Err != nil {
		record.EngineMode = "error"
		record.MonologueAction = "SILENCE"
		record.FinalAction = "SILENCE"
		record.Reasoning = fmt.Sprintf("decision engine error: %v", res.Err)
		s.publishDecisionPass(agentID, "engine_error", 0, eng.Name())
		s.logger.Warn("decision engine failed, silencing", "agent", rt.Profile.Name, "agent_id", agentID, "error", res.Err)
		s.logCorp(slog.LevelWarn, "decision_engine_error",
			"agent", rt.Profile.Name, "agent_id", agentID, "error", res.Err.Error())
		s.persistDecisionRecord(ctx, record)
		return true
	}

	record.EngineMode = decision.ModeActive
	if res.Reply {
		record.MonologueAction = "REPLY"
		record.Reasoning = fmt.Sprintf("decision engine p=%.2f ≥ threshold %.2f",
			res.Probability, cfg.Normalized().Threshold)
		s.logCorp(slog.LevelInfo, "decision_engine_reply",
			"agent", rt.Profile.Name, "agent_id", agentID,
			"probability", fmt.Sprintf("%.2f", res.Probability),
			"latency_ms", res.LatencyMs)
		s.handleReplyNow(ctx, rt, agentID, msg, record, record.CompositeScore)
		return true
	}

	// Low confidence: pass — visible in the chat page as "pass · 低置信",
	// never escalated to the main model (user decision, DSN_44 §1.3).
	record.MonologueAction = "SILENCE"
	record.FinalAction = "SILENCE"
	record.Reasoning = fmt.Sprintf("decision engine low confidence (p=%.2f < threshold %.2f)",
		res.Probability, cfg.Normalized().Threshold)
	s.publishDecisionPass(agentID, "low_confidence", res.Probability, eng.Name())
	s.logCorp(slog.LevelInfo, "decision_engine_pass",
		"agent", rt.Profile.Name, "agent_id", agentID,
		"probability", fmt.Sprintf("%.2f", res.Probability),
		"latency_ms", res.LatencyMs)
	s.persistDecisionRecord(ctx, record)
	return true
}

// buildDecisionRequest assembles the curated engine input (DSN_44 §4.1):
// identity, the trigger, sender, relation strength, topic, and a sliver of
// room context — decision models degrade with context bloat, so the request
// is deliberately narrow.
func (s *AutoChatScheduler) buildDecisionRequest(ctx context.Context, rt *agent.Runtime, msg *repository.Message, graphScore float64) *decision.Request {
	req := &decision.Request{
		AgentName:  rt.Profile.Name,
		AgentRole:  rt.Profile.Role,
		Persona:    rt.Profile.Personality.Persona,
		Message:    msg.Content,
		GraphScore: graphScore,
	}
	if s.topicTracker != nil {
		if topic := s.topicTracker.GetTopic(s.roomID); topic != nil {
			req.TopicSummary = topic.Summary
		}
	}
	req.SenderName, req.SenderRole = s.getSenderInfo(ctx, msg.SenderID)
	if msgs, err := s.chatMgr.GetMessages(ctx, s.roomID, 3); err == nil {
		for _, m := range msgs {
			if m == nil || m.ID == msg.ID {
				continue
			}
			req.RecentContext = append(req.RecentContext,
				fmt.Sprintf("%s: %s", m.SenderID, m.Content))
		}
	}
	return req
}

// publishDecisionPass emits the existing EventAgentPassed with decision-engine
// metadata, so the chat page's transient pass indicator can show WHY the agent
// passed (low_confidence | engine_error) without a new event type.
func (s *AutoChatScheduler) publishDecisionPass(agentID, variant string, probability float64, engine string) {
	s.eventBus.Publish(Event{
		Type:    EventAgentPassed,
		RoomID:  s.roomID,
		AgentID: agentID,
		Data: map[string]string{
			"agent_id":    agentID,
			"room_id":     s.roomID,
			"variant":     variant,
			"engine":      engine,
			"probability": fmt.Sprintf("%.2f", probability),
		},
	})
}

// decideActionString maps a ReplyDecision onto the monologue-style action
// string persisted in DecisionRecord.MonologueAction, so observability keeps a
// uniform vocabulary across all three decide paths.
func decideActionString(dec *provider.ReplyDecision) string {
	if dec != nil && dec.Reply {
		return "REPLY"
	}
	return "SILENCE"
}

// handleReplyNow runs the shared "generate the reply now" path: it builds the
// answer prompt, invokes the agent's provider, honors the [PASS] protocol
// (pass ⇒ silence + EventAgentPassed), submits real replies to the speaking
// coordinator, and persists the decision record. It is used by the REPLY_NOW
// perception branch and by both explicit-decide backends (LangChain decide
// REPLY, Claude SDK autonomous decide) in the CONSIDER branch.
//
// DSN_30 §5.2.2: reply-now is always one-shot — pre-allocate a retryMsgID so
// the frontend's streamingMessages Map can correlate agent.retry /
// agent.failed events even though no stream.delta fires.
func (s *AutoChatScheduler) handleReplyNow(ctx context.Context, rt *agent.Runtime, agentID string, msg *repository.Message, record *repository.DecisionRecord, compositeScore float64) {
	s.logger.Info("processing message (reply-now)", "agent", rt.Profile.Name, "agent_id", agentID, "message_len", len(msg.Content))
	s.logCorp(slog.LevelInfo, "reply_now_start", "agent", rt.Profile.Name, "agent_id", agentID, "trigger_msg", msg.ID)
	replyStart := time.Now()
	replyMsgID := repository.NewID()
	rt.SetRetryCallback(s.buildAutoRetryCallback(agentID, replyMsgID))
	s.injectRoomApprovalCallback(ctx, rt, agentID)
	reply, genErr := s.generateReply(ctx, rt, msg)
	rt.SetRetryCallback(nil)
	s.clearRoomApprovalCallback(rt)
	replyElapsed := time.Since(replyStart)
	if genErr != nil {
		s.logger.Error("failed to generate reply", "agent", rt.Profile.Name, "error", genErr)
		s.logCorp(slog.LevelError, "reply_now_error", "agent", rt.Profile.Name, "elapsed_ms", replyElapsed.Milliseconds(), "error", genErr.Error())
		s.handleAutoFailure(agentID, replyMsgID, genErr, false)
		return
	}
	s.logger.Info("response generated (reply-now)", "agent", rt.Profile.Name, "agent_id", agentID, "response_len", len(reply))
	s.logCorp(slog.LevelInfo, "reply_now_done", "agent", rt.Profile.Name, "agent_id", agentID, "elapsed_ms", replyElapsed.Milliseconds(), "response_len", len(reply))
	// Filter PASS responses — treat as silence rather than posting a message
	if IsPassResponse(reply) {
		s.logger.Info("agent passed (reply-now)", "agent", rt.Profile.Name)
		record.FinalAction = "SILENCE"
		s.persistDecisionRecord(ctx, record)
		s.eventBus.Publish(Event{
			Type:    EventAgentPassed,
			RoomID:  s.roomID,
			AgentID: agentID,
			Data:    map[string]string{"agent_id": agentID, "room_id": s.roomID},
		})
		return
	}
	s.coordinator.Submit(&SpeakRequest{
		AgentID:   agentID,
		RoomID:    s.roomID,
		TriggerID: msg.ID,
		Content:   reply,
		Score:     compositeScore,
	})
	record.FinalAction = "REPLY"
	s.persistDecisionRecord(ctx, record)
	s.postReplyMemoryUpdate(ctx, agentID, msg, reply)
}

// buildReplyDecideContext assembles the DecideContext for the LangChain
// backend's explicit decide stage. Unlike the shared engine helper, the
// AutoChat scheduler sits behind the perception layer, so it can enrich the
// context with the real graph score, the topic summary and recalled memories
// (the same inputs the legacy monologue prompt consumes).
func (s *AutoChatScheduler) buildReplyDecideContext(ctx context.Context, rt *agent.Runtime, msg *repository.Message, graphScore float64) *provider.DecideContext {
	dc := buildReplyDecideContext(ctx, s.chatMgr, s.registry, s.roomID, rt, 10)
	dc.TriggerMessage = msg.Content
	dc.SenderName, dc.SenderRole = s.getSenderInfo(ctx, msg.SenderID)
	dc.GraphScore = graphScore
	if s.topicTracker != nil {
		if topic := s.topicTracker.GetTopic(s.roomID); topic != nil {
			dc.TopicSummary = topic.Summary
		}
	}
	// Best-effort memory recall — identical queries to the legacy monologue.
	// Uses the monologue's RetrieveMemories helper (pure memory-manager
	// access; no LLM call and no monologue prompt involved).
	if s.memManager != nil {
		monologue := s.getMonologue(rt.Profile.ID, rt)
		episodic, semantic, _ := monologue.RetrieveMemories(ctx, rt.Profile.ID, dc.SenderName, msg.Content)
		for _, hit := range append(episodic, semantic...) {
			dc.Memories = append(dc.Memories, fmt.Sprintf("[%s] %s", hit.Category, hit.Content))
		}
	}
	return dc
}

// persistDecisionRecord saves a decision record and publishes an observability event.
func (s *AutoChatScheduler) persistDecisionRecord(ctx context.Context, record *repository.DecisionRecord) {
	if s.decisionRepo != nil {
		if err := s.decisionRepo.Create(ctx, record); err != nil {
			s.logger.Warn("failed to persist decision record", "error", err)
		}
	}
	s.eventBus.Publish(Event{
		Type:   EventParticipation,
		RoomID: s.roomID,
		Data:   record,
	})
}

// handleDirectReply generates a reply for a direct (1-on-1) room, bypassing
// the perception layer and inner monologue. The agent always responds.
func (s *AutoChatScheduler) handleDirectReply(ctx context.Context, rt *agent.Runtime, agentID string, msg *repository.Message) {
	s.handleDirectReplyWithMsgID(ctx, rt, agentID, msg, repository.NewID(), repository.NewID())
}

// RetryAgent re-triggers a single agent's reply for the given trigger message
// using a pre-allocated newMsgID (DSN_30 §5.6.3). It routes through the same
// handleDirectReply path (DM-style reply, bypassing perception) so the retry
// is a faithful "resend" of the agent's reply. The provided newMsgID is used
// for both the streaming and one-shot correlation paths so the frontend's
// streamingMessages Map key matches the HTTP response's message_id.
//
// The caller (engine.RetryAgent) guarantees the agent was idle at check time;
// the handleDirectReply path does not re-check (same as the normal message
// handler, which trusts the perception layer's decision to call it).
func (s *AutoChatScheduler) RetryAgent(ctx context.Context, agentID string, trigger *repository.Message, newMsgID string) error {
	rt, ok := s.registry.Get(agentID)
	if !ok {
		return fmt.Errorf("agent not found in registry: %s", agentID)
	}
	s.handleDirectReplyWithMsgID(ctx, rt, agentID, trigger, newMsgID, newMsgID)
	return nil
}

// handleDirectReplyWithMsgID is the core direct-reply path parameterized by
// the message IDs used for streamingMessages correlation. handleDirectReply
// passes fresh NewIDs; RetryAgent passes the engine-allocated newMsgID so the
// HTTP response's message_id matches subsequent SSE events.
func (s *AutoChatScheduler) handleDirectReplyWithMsgID(ctx context.Context, rt *agent.Runtime, agentID string, msg *repository.Message, streamMsgID, oneShotMsgID string) {
	s.logger.Info("direct reply (bypass perception)", "agent", rt.Profile.Name, "agent_id", agentID, "stream", s.config.StreamOutput)
	s.logCorp(slog.LevelInfo, "direct_reply_start", "agent", rt.Profile.Name, "agent_id", agentID, "trigger_msg", msg.ID, "stream", s.config.StreamOutput)

	var reply string
	var err error

	if s.config.StreamOutput {
		// DSN_30 §5.2.2: inject retry callback so provider retries surface
		// as agent.retry; defer-cleared after the chat returns.
		rt.SetRetryCallback(s.buildAutoRetryCallback(agentID, streamMsgID))
		s.injectRoomApprovalCallback(ctx, rt, agentID)
		reply, err = s.generateDirectReplyStream(ctx, rt, msg, agentID, streamMsgID)
		rt.SetRetryCallback(nil)
		s.clearRoomApprovalCallback(rt)
		if err != nil {
			s.logger.Error("failed to generate direct reply (stream)", "agent", rt.Profile.Name, "error", err)
			s.logCorp(slog.LevelError, "direct_reply_error", "agent", rt.Profile.Name, "error", err.Error())
			s.handleAutoFailure(agentID, streamMsgID, err, true)
			return
		}

		// Strip [PASS] if the agent emitted it despite the DM prompt.
		if IsPassResponse(reply) {
			reply = stripPassToken(reply)
		}
		if reply == "" {
			s.logger.Warn("agent returned empty direct reply", "agent", rt.Profile.Name)
			return
		}

		if _, err := s.chatMgr.SendMessage(ctx, s.roomID, agentID, reply, repository.MessageTypeText); err != nil {
			s.logger.Error("failed to post direct reply", "agent", rt.Profile.Name, "error", err)
			return
		}

		// Publish stream.end so the frontend replaces the streaming bubble with
		// the final persisted message.
		s.eventBus.Publish(Event{
			Type:    EventStreamEnd,
			RoomID:  s.roomID,
			AgentID: agentID,
			Data: map[string]string{
				"message_id": streamMsgID,
				"content":    reply,
			},
		})
	} else {
		// Whole-output path: single synchronous call, no stream events.
		// DSN_30 §5.2.2: pre-allocate a retryMsgID for the one-shot path so
		// the frontend can still correlate agent.retry / agent.failed events.
		rt.SetRetryCallback(s.buildAutoRetryCallback(agentID, oneShotMsgID))
		s.injectRoomApprovalCallback(ctx, rt, agentID)
		reply, err = s.generateDirectReply(ctx, rt, msg)
		rt.SetRetryCallback(nil)
		s.clearRoomApprovalCallback(rt)
		if err != nil {
			s.logger.Error("failed to generate direct reply", "agent", rt.Profile.Name, "error", err)
			s.logCorp(slog.LevelError, "direct_reply_error", "agent", rt.Profile.Name, "error", err.Error())
			s.handleAutoFailure(agentID, oneShotMsgID, err, false)
			return
		}

		// Strip [PASS] if the agent emitted it despite the DM prompt.
		if IsPassResponse(reply) {
			reply = stripPassToken(reply)
		}
		if reply == "" {
			s.logger.Warn("agent returned empty direct reply", "agent", rt.Profile.Name)
			return
		}

		if _, err := s.chatMgr.SendMessage(ctx, s.roomID, agentID, reply, repository.MessageTypeText); err != nil {
			s.logger.Error("failed to post direct reply", "agent", rt.Profile.Name, "error", err)
			return
		}
	}

	s.logCorp(slog.LevelInfo, "direct_reply_done", "agent", rt.Profile.Name, "agent_id", agentID, "response_len", len(reply))
	s.postReplyMemoryUpdate(ctx, agentID, msg, reply)
}

// incEpisodicCounter 在 s.mu 保护下递增 agent 的 episodic 计数器，
// 达到 20 则重置并返回 true（调用方据此在锁外触发 distillation）。
// map 并发写会 fatal error，必须持锁——见 docs/todos/20260705-autochat-episodiccounters-map-race.md。
func (s *AutoChatScheduler) incEpisodicCounter(agentID string) (shouldDistill bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.episodicCounters[agentID]++
	if s.episodicCounters[agentID] >= 20 {
		s.episodicCounters[agentID] = 0
		return true
	}
	return false
}

// postReplyMemoryUpdate stores episodic memory and updates social graph after an agent replies.
func (s *AutoChatScheduler) postReplyMemoryUpdate(ctx context.Context, agentID string, msg *repository.Message, reply string) {
	// Update social graph
	if s.socialGraph != nil {
		_ = s.socialGraph.RecordInteraction(ctx, agentID, msg.SenderID, "REPLIED_TO")
	}

	// Store episodic memory with cross-chat attribution (PROD task A P1):
	// chat/speaker tags ride the Tags channel into both the authoritative row
	// and LadyM's tag set, so recall can distinguish which conversation and
	// which speaker the episode came from.
	if s.memManager != nil {
		content := fmt.Sprintf("%s said: %s\nI replied: %s", msg.SenderID, msg.Content, reply)
		tags := []string{memory.TagPrefixChat + msg.RoomID, memory.TagPrefixSpeaker + msg.SenderID}
		_, _ = s.memManager.Store(ctx, agentID, memory.ScopeAgent, "episodic", content, 0.6, tags)

		// Trigger distillation every 20 episodic memories.
		// Counter increment is mutex-guarded (see incEpisodicCounter); the
		// Distill goroutine is started AFTER the lock is released so we never
		// hold s.mu while launching a goroutine.
		if s.distiller != nil {
			if shouldDistill := s.incEpisodicCounter(agentID); shouldDistill {
				go func() {
					if _, err := s.distiller.Distill(ctx, agentID, 20); err != nil {
						s.logger.Warn("distillation failed", "agent", agentID, "error", err)
					}
				}()
			}
		}
	}
}

func (s *AutoChatScheduler) generateReply(ctx context.Context, rt *agent.Runtime, msg *repository.Message) (string, error) {
	rt.WithCurrentRoom(s.roomID)

	// Feature flag ON (DSN_36 §6.2 step 2.2): delegate prompt assembly to
	// ContextAssembler. The base sceneSpec (ResolveSenderNames=false,
	// IncludeTimestamp=true, IncludeRoomPurpose=true, RoomType="") is set
	// by Engine.StartAutoConversation; no per-call override is needed for
	// the group path — RoomType="" lets the assembler derive "group" from
	// room.IsDirect(), matching the legacy branching.
	if s.contextAssembler != nil {
		result, err := s.contextAssembler.Assemble(ctx, ctxasm.AssembleRequest{
			AgentID: rt.Profile.ID,
			RoomID:  s.roomID,
			Scene:   s.sceneSpec,
		})
		if err != nil {
			return "", fmt.Errorf("context assembler: %w", err)
		}
		response, err := rt.Chat(ctx, result.Message)
		if err != nil {
			return "", err
		}
		return response, nil
	}

	// Legacy path (feature flag OFF): inlined prompt builder unchanged.
	contextMsgs, _ := s.chatMgr.GetMessages(ctx, s.roomID, 10)

	var sb strings.Builder

	// Inject current room context so the agent knows where it is
	if room, err := s.chatMgr.GetRoom(ctx, s.roomID); err == nil {
		sb.WriteString(fmt.Sprintf("[Current Room: \"%s\" (ID: %s)]\n", room.Name, room.ID))
		if room.Purpose != "" {
			sb.WriteString(fmt.Sprintf("[Room Purpose: %s]\n", room.Purpose))
		}
		sb.WriteString("\n")
	}

	sb.WriteString("Recent conversation:\n")
	for _, m := range contextMsgs {
		sb.WriteString(fmt.Sprintf("[%s] %s: %s\n", m.CreatedAt.Format("15:04"), m.SenderID, m.Content))
	}
	sb.WriteString("\nRespond naturally to the conversation. Be concise.\n")

	response, err := rt.Chat(ctx, sb.String())
	if err != nil {
		return "", err
	}
	return response, nil
}

// generateDirectReply builds a DM-specific prompt and invokes the agent.
// Unlike generateReply, it explicitly tells the agent this is a private
// conversation and never to use [PASS].
func (s *AutoChatScheduler) generateDirectReply(ctx context.Context, rt *agent.Runtime, msg *repository.Message) (string, error) {
	rt.WithCurrentRoom(s.roomID)

	// Feature flag ON (DSN_36 §6.2 step 2.2): delegate prompt assembly to
	// ContextAssembler. Per-call override: IncludeRoomPurpose=false — the
	// DM path suppresses the "[Room Purpose]" line (auto_chat_scheduler.go
	// legacy generateDirectReply emits only the room-name header).
	// RoomType="" lets the assembler derive "direct" from room.IsDirect().
	if s.contextAssembler != nil {
		scene := s.sceneSpec
		scene.IncludeRoomPurpose = false
		result, err := s.contextAssembler.Assemble(ctx, ctxasm.AssembleRequest{
			AgentID: rt.Profile.ID,
			RoomID:  s.roomID,
			Scene:   scene,
		})
		if err != nil {
			return "", fmt.Errorf("context assembler: %w", err)
		}
		response, err := rt.Chat(ctx, result.Message)
		if err != nil {
			return "", err
		}
		return response, nil
	}

	// Legacy path (feature flag OFF): inlined prompt builder unchanged.
	contextMsgs, _ := s.chatMgr.GetMessages(ctx, s.roomID, 10)

	var sb strings.Builder

	if room, err := s.chatMgr.GetRoom(ctx, s.roomID); err == nil {
		sb.WriteString(fmt.Sprintf("[Current Room: \"%s\" (ID: %s)]\n", room.Name, room.ID))
		sb.WriteString("\n")
	}

	sb.WriteString("[Direct Conversation]\n\n")
	for _, m := range contextMsgs {
		sb.WriteString(fmt.Sprintf("[%s] %s: %s\n", m.CreatedAt.Format("15:04"), m.SenderID, m.Content))
	}
	sb.WriteString("\n---\n")
	sb.WriteString("This is a private 1-on-1 conversation. Respond directly and helpfully to every message. Do NOT use [PASS].\n")

	response, err := rt.Chat(ctx, sb.String())
	if err != nil {
		return "", err
	}
	return response, nil
}

// generateDirectReplyStream is like generateDirectReply but uses ChatStream
// to publish incremental delta events via the EventBus while the agent generates
// its response.
func (s *AutoChatScheduler) generateDirectReplyStream(ctx context.Context, rt *agent.Runtime, msg *repository.Message, agentID, streamMsgID string) (string, error) {
	rt.WithCurrentRoom(s.roomID)

	// Feature flag ON (DSN_36 §6.2 step 2.2): delegate prompt assembly to
	// ContextAssembler. The prompt produced here is identical to
	// generateDirectReply's (both DM paths use the same SceneSpec override:
	// IncludeRoomPurpose=false, RoomType="" → derived "direct"). Only the
	// streaming callback + ChatStream call differ from the non-stream
	// variant — unifying the prompt source eliminates the triple-copy
	// divergence risk among generateReply / generateDirectReply /
	// generateDirectReplyStream.
	if s.contextAssembler != nil {
		scene := s.sceneSpec
		scene.IncludeRoomPurpose = false
		result, err := s.contextAssembler.Assemble(ctx, ctxasm.AssembleRequest{
			AgentID: agentID,
			RoomID:  s.roomID,
			Scene:   scene,
		})
		if err != nil {
			return "", fmt.Errorf("context assembler: %w", err)
		}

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

		streamResult, err := rt.ChatStream(ctx, result.Message, onDelta, nil)
		if err != nil {
			return "", err
		}
		return streamResult.Response, nil
	}

	// Legacy path (feature flag OFF): inlined prompt builder unchanged.
	contextMsgs, _ := s.chatMgr.GetMessages(ctx, s.roomID, 10)

	var sb strings.Builder

	if room, err := s.chatMgr.GetRoom(ctx, s.roomID); err == nil {
		sb.WriteString(fmt.Sprintf("[Current Room: \"%s\" (ID: %s)]\n", room.Name, room.ID))
		sb.WriteString("\n")
	}

	sb.WriteString("[Direct Conversation]\n\n")
	for _, m := range contextMsgs {
		sb.WriteString(fmt.Sprintf("[%s] %s: %s\n", m.CreatedAt.Format("15:04"), m.SenderID, m.Content))
	}
	sb.WriteString("\n---\n")
	sb.WriteString("This is a private 1-on-1 conversation. Respond directly and helpfully to every message. Do NOT use [PASS].\n")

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

	result, err := rt.ChatStream(ctx, sb.String(), onDelta, nil)
	if err != nil {
		return "", err
	}
	return result.Response, nil
}

// buildAutoRetryCallback constructs a provider.RetryCallback that publishes
// agent.retry events on each provider retry attempt (DSN_30 §5.2.2). Mirrors
// EventDrivenScheduler.buildRetryCallback; kept as a method on
// AutoChatScheduler so the closure captures s.roomID / s.eventBus without
// lifting them to free function parameters.
func (s *AutoChatScheduler) buildAutoRetryCallback(agentID, messageID string) provider.RetryCallback {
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

// handleAutoFailure is the central failure dispatcher for the
// AutoChatScheduler (DSN_30 §5.2.2). Mirrors
// EventDrivenScheduler.handleAgentFailure:
//   - cancelled (silent): emit stream.end (only if streamOutput) so any
//     in-flight streaming bubble is cleaned up; never publish agent.failed.
//   - rate_limited / max_turns / unknown: publish agent.failed so the frontend
//     renders a failure bubble with a manual retry button (when retryable).
func (s *AutoChatScheduler) handleAutoFailure(agentID, messageID string, err error, streamOutput bool) {
	info := provider.ClassifyError(err)
	if info.Category == provider.ErrCatCancelled {
		if streamOutput {
			s.eventBus.Publish(Event{
				Type:    EventStreamEnd,
				RoomID:  s.roomID,
				AgentID: agentID,
				Data: map[string]string{
					"message_id": messageID,
					"content":    "",
				},
			})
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

func (s *AutoChatScheduler) onTopicShift(event Event) {
	data, ok := event.Data.(map[string]any)
	if !ok {
		return
	}
	summary, _ := data["summary"].(string)

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, wm := range s.workingMems {
		wm.SetTopicSummary(summary)
	}
}

// onAgentJoined triggers the newly joined agent to generate a greeting reply.
// The greeting is fed through the same perception→monologue pipeline as normal messages,
// but since it's a join event we give the agent a direct opportunity to introduce itself.
func (s *AutoChatScheduler) onAgentJoined(ctx context.Context, event Event) {
	agentID := event.AgentID
	if agentID == "" {
		return
	}

	rt, ok := s.registry.Get(agentID)
	if !ok {
		return
	}

	s.mu.Lock()
	if s.turnCount >= s.config.MaxTurns {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	// Give a short delay to let the system "joined" message settle
	time.Sleep(200 * time.Millisecond)

	s.logger.Info("agent joined, triggering introduction", "agent", agentID, "room", s.roomID)

	// Generate an introduction via the agent's LLM
	if !rt.HasProvider() {
		return
	}

	introCtx, introCancel := context.WithTimeout(ctx, s.config.ThinkTimeout)
	defer introCancel()

	reply, err := s.generateReply(introCtx, rt, &repository.Message{
		RoomID:   s.roomID,
		SenderID: "system",
		Content:  fmt.Sprintf("%s joined the room", rt.Profile.Name),
		Type:     repository.MessageTypeSystem,
	})
	if err != nil {
		s.logger.Warn("agent join introduction failed", "agent", agentID, "error", err)
		return
	}

	if reply != "" && !IsPassResponse(reply) {
		s.coordinator.Submit(&SpeakRequest{
			AgentID:   agentID,
			RoomID:    s.roomID,
			TriggerID: "join-" + agentID,
			Content:   reply,
			Score:     1.0, // high priority for introductions
		})
	}
}

func (s *AutoChatScheduler) silenceMonitor(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			msgs, err := s.chatMgr.GetMessages(ctx, s.roomID, 1)
			if err != nil || len(msgs) == 0 {
				continue
			}
			lastMsg := msgs[len(msgs)-1]
			if time.Since(lastMsg.CreatedAt) > s.config.IdleTimeout {
				s.eventBus.Publish(Event{
					Type:   EventGroupSilence,
					RoomID: s.roomID,
				})
			}
		}
	}
}

func (s *AutoChatScheduler) getMonologue(agentID string, rt *agent.Runtime) *agent.InnerMonologue {
	s.mu.Lock()
	defer s.mu.Unlock()

	if im, ok := s.monologues[agentID]; ok {
		return im
	}

	im := agent.NewInnerMonologue(rt.GetProvider(), s.memManager, s.logger)
	s.monologues[agentID] = im
	return im
}

func (s *AutoChatScheduler) getWorkingMemory(agentID string) *agent.WorkingMemory {
	s.mu.Lock()
	defer s.mu.Unlock()

	if wm, ok := s.workingMems[agentID]; ok {
		return wm
	}

	wm := agent.NewWorkingMemory()
	s.workingMems[agentID] = wm
	return wm
}

// detectIgnored checks the last 5 messages before the current one.
// If an agent spoke but the current sender did not reply or mention them
// within the window, record an IGNORED edge.
func (s *AutoChatScheduler) detectIgnored(ctx context.Context, currentMsg *repository.Message) {
	msgs, err := s.chatMgr.GetMessages(ctx, s.roomID, 6)
	if err != nil || len(msgs) < 2 {
		return
	}

	senderID := currentMsg.SenderID

	// Find unique speakers in the window (excluding sender and system)
	spoken := make(map[string]bool)
	respondedTo := make(map[string]bool)

	for _, m := range msgs {
		if m.ID == currentMsg.ID || m.SenderID == "system" || m.SenderID == senderID {
			continue
		}
		spoken[m.SenderID] = true
	}

	// Check which speakers the sender responded to (via @mention or name reference)
	for _, m := range msgs {
		if m.SenderID != senderID {
			continue
		}
		mentioned := ExtractMentions(m.Content, s.registry)
		for _, mid := range MentionIDs(mentioned) {
			respondedTo[mid] = true
		}
		for speakerID := range spoken {
			if rt, ok := s.registry.Get(speakerID); ok {
				if ContainsNameFallback(m.Content, rt.Profile.Name) {
					respondedTo[speakerID] = true
				}
			}
		}
	}

	// Record IGNORED for speakers not responded to
	for speakerID := range spoken {
		if !respondedTo[speakerID] {
			_ = s.socialGraph.RecordInteraction(ctx, senderID, speakerID, "IGNORED")
		}
	}
}

func (s *AutoChatScheduler) getSenderInfo(ctx context.Context, senderID string) (string, string) {
	if rt, ok := s.registry.Get(senderID); ok {
		return rt.Profile.Name, rt.Profile.Role
	}
	if IsHumanSender(senderID) || senderID == "system" {
		return senderID, senderID
	}
	return senderID, "unknown"
}

func contains(slice []string, val string) bool {
	for _, s := range slice {
		if s == val {
			return true
		}
	}
	return false
}
