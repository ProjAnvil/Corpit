package ctxasm

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ChatManager is the subset of engine.ChatRoomManager operations that
// ContextAssemblerImpl needs. Declared here (rather than imported from
// internal/engine) to avoid a circular dependency — engine will import this
// package during step 1.3. The concrete ChatRoomManager satisfies this
// interface implicitly.
type ChatManager interface {
	GetMessages(ctx context.Context, roomID string, limit int) ([]*repository.Message, error)
	GetRoom(ctx context.Context, roomID string) (*repository.ChatRoom, error)
}

// AgentResolver adapts repository.AgentRepo.GetByID to the SenderResolver
// contract used during scene rendering. The zero value is not usable —
// construct with NewAgentResolver.
type AgentResolver struct {
	repo agentRepoReader
}

// agentRepoReader is the subset of *repository.AgentRepo that AgentResolver
// needs. Declared as an interface so tests can substitute a stub without
// pulling in a real DB.
type agentRepoReader interface {
	GetByID(ctx context.Context, id string) (*repository.Agent, error)
}

// NewAgentResolver wraps an *repository.AgentRepo (or any agentRepoReader)
// as a SenderResolver suitable for passing into RenderOptions.Resolver.
func NewAgentResolver(repo agentRepoReader) *AgentResolver {
	return &AgentResolver{repo: repo}
}

// ResolveSenderName implements SenderResolver. Returns (agent.Name, true)
// when the agent exists; ("", false) otherwise so the renderer falls back
// to the raw senderID.
func (r *AgentResolver) ResolveSenderName(ctx context.Context, senderID string) (string, bool) {
	if r == nil || r.repo == nil {
		return "", false
	}
	ag, err := r.repo.GetByID(ctx, senderID)
	if err != nil || ag == nil {
		return "", false
	}
	return ag.Name, true
}

// ContextAssembler is the unified interface for assembling the per-turn
// context message passed to rt.Chat / rt.ChatStream.
//
// It does NOT manage the system prompt — that remains PromptBuilder's
// responsibility (boot-time static, see DSN §3.2 non-goals). ContextAssembler
// owns the dynamic per-turn message: room header + history + memory + scene
// instructions.
//
// Implementations:
//   - *ContextAssemblerImpl: the production implementation (DSN §4.6.1).
type ContextAssembler interface {
	// Assemble builds the complete per-turn context message for a single
	// agent turn.
	//
	// The returned ContextResult contains:
	//   - Message: the assembled prompt string (passed to rt.Chat)
	//   - TokenEstimate: estimated token count of the assembled message
	//   - CompactionTriggered: whether compaction was applied this turn
	//   - MemoryHits: memory items selected for injection (observability)
	Assemble(ctx context.Context, req AssembleRequest) (*ContextResult, error)
}

// AssembleRequest holds all inputs needed to assemble context for one turn.
type AssembleRequest struct {
	// AgentID is the agent that will receive the assembled message.
	AgentID string

	// RoomID is the chat room the conversation is happening in.
	RoomID string

	// Scene carries the scheduler-specific rendering parameters
	// (RoomType / Phase / OrchestrationMode / style toggles). See
	// SceneSpec for field semantics.
	Scene SceneSpec

	// Trigger is the message that triggered this turn (may be nil for
	// monologue paths). Used as the memory-retrieval query when non-nil.
	Trigger *repository.Message
}

// ContextResult is the output of Assemble.
type ContextResult struct {
	// Message is the fully assembled prompt string, ready to be passed
	// to rt.Chat / rt.ChatStream as the user message.
	Message string

	// TokenEstimate is the offline token-count estimate of Message,
	// produced by the configured TokenEstimator. Useful for logging and
	// for the scheduler-side calibration feedback loop.
	TokenEstimate int

	// CompactionTriggered is true when ConversationCompactor actually
	// applied SummaryBuffer to the history (i.e. some older messages
	// were folded into a summary rather than rendered verbatim).
	CompactionTriggered bool

	// MemoryHits is the list of memories selected for injection this
	// turn. Empty when MemorySelector is not configured or returned no
	// hits. Kept on the result for observability (logging / eval).
	MemoryHits []memory.SearchResult
}

// MemorySelector retrieves query-relevant memories for context injection.
// It replaces the boot-time hardcoded top-5 injection (engine.go:557-568
// per DSN §2.5) with per-turn dynamic retrieval.
//
// Phase 1 does not ship a production implementation — callers inject
// nilMemorySelector (or nil) and Assemble proceeds without memory
// injection. Phase 2 will provide the real implementation.
type MemorySelector interface {
	// Select retrieves memories relevant to the current message and
	// agent. tokenBudget limits the total tokens of returned memories;
	// implementations must honour it greedily (drop low-relevance hits
	// that would push the total past the budget).
	//
	// Returning (nil, nil) is valid — it means "no relevant memories
	// found this turn". Implementations MUST NOT return (nil, err) for
	// "no hits" — that is a success case, not an error.
	Select(ctx context.Context, req MemorySelectRequest, tokenBudget int) ([]memory.SearchResult, error)
}

// MemorySelectRequest carries the inputs to MemorySelector.Select.
type MemorySelectRequest struct {
	// AgentID is the agent whose memories are being retrieved.
	AgentID string

	// Query is the text used as the semantic-search query (typically
	// derived from the trigger message content).
	Query string

	// Trigger is the message that caused this turn, for implementations
	// that want the full context (senderID / timestamp / etc.).
	Trigger *repository.Message

	// RoomID scopes the retrieval when the implementation does
	// room-scoped search.
	RoomID string
}

// nilMemorySelector is the no-op MemorySelector used when memory injection
// is not configured (Phase 1 default). Select always returns (nil, nil).
type nilMemorySelector struct{}

func (nilMemorySelector) Select(context.Context, MemorySelectRequest, int) ([]memory.SearchResult, error) {
	return nil, nil
}

// ProviderResolver dynamically resolves the provider.AIProvider for a
// given agent at Assemble time. This allows the assembler to construct a
// per-call ConversationCompactor backed by the correct agent's LLM
// provider, rather than needing a single provider wired at construction
// time (DSN_36 §1.5, decision 2).
//
// Returning nil is valid — the assembler falls back to the
// constructor-injected compactor (which typically has a nil provider,
// triggering the offline count-based truncation path).
type ProviderResolver func(agentID string) provider.AIProvider

// Compactor is the subset of ConversationCompactor that
// ContextAssemblerImpl depends on. Re-declared here (and named without the
// "Conversation" prefix for brevity at the call site) so that test doubles
// can implement it without depending on the full ConversationCompactor
// signature. ConversationCompactor (defined in compactor.go) implements
// this interface implicitly.
type Compactor interface {
	Compact(ctx context.Context, msgs []*repository.Message, budget int) (*SummaryBufferResult, error)
}

// ContextAssemblerImpl is the production ContextAssembler (DSN §4.6.1).
//
// Dependencies are injected via the constructor so that tests can
// substitute stubs:
//   - chatMgr: provides room info and message history.
//   - compactor: compacts long histories into a summary + recent window.
//   - memorySelector: retrieves per-turn query-relevant memories
//     (nilMemorySelector during Phase 1).
//   - estimator: estimates token counts for budget enforcement.
//   - budget: the per-turn token budget allocation.
//   - resolver: resolves senderID → display name (Room/EventDriven path).
//   - logger: structured logger (slog).
type ContextAssemblerImpl struct {
	chatMgr          ChatManager
	compactor        Compactor
	memorySelector   MemorySelector
	estimator        TokenEstimator
	budget           TokenBudget
	resolver         SenderResolver
	providerResolver ProviderResolver
	logger           *slog.Logger

	// fetchLimit is the upper bound on the number of raw messages pulled
	// from chatMgr per turn. The compactor further trims this to fit
	// budget.History. Default 50 (well above the legacy hardcoded 20)
	// so the compactor has headroom to make sensible decisions.
	fetchLimit int
}

// Option configures a ContextAssemblerImpl at construction time.
type Option func(*ContextAssemblerImpl)

// WithResolver sets the SenderResolver used when SceneSpec.ResolveSenderNames
// is true. Without this option, ResolveSenderNames is effectively ignored
// (raw senderIDs are emitted).
func WithResolver(r SenderResolver) Option {
	return func(a *ContextAssemblerImpl) { a.resolver = r }
}

// WithProviderResolver injects a ProviderResolver so the assembler can
// construct a per-call ConversationCompactor backed by the agent's own LLM
// provider (DSN_36 §1.5, decision 2). When nil (or when the resolver returns
// nil for a given agent), the constructor-injected compactor is used as
// fallback — which typically has a nil provider and runs the offline
// count-based truncation path.
//
// The per-call compactor is constructed fresh on each Assemble invocation
// via NewConversationCompactor(est, prov), which is O(1) (a struct
// allocation with no caches, goroutines, or mutable shared state). The
// resulting compactor is used only within that single Assemble call and
// discarded, so there is no cross-turn or cross-goroutine contention.
func WithProviderResolver(r ProviderResolver) Option {
	return func(a *ContextAssemblerImpl) { a.providerResolver = r }
}

// WithMemorySelector overrides the default nilMemorySelector.
func WithMemorySelector(m MemorySelector) Option {
	return func(a *ContextAssemblerImpl) {
		if m == nil {
			m = nilMemorySelector{}
		}
		a.memorySelector = m
	}
}

// WithFetchLimit overrides the default 50-message fetch limit.
func WithFetchLimit(n int) Option {
	return func(a *ContextAssemblerImpl) {
		if n > 0 {
			a.fetchLimit = n
		}
	}
}

// WithLogger supplies a structured logger. When nil, slog.Default is used.
func WithLogger(l *slog.Logger) Option {
	return func(a *ContextAssemblerImpl) {
		if l != nil {
			a.logger = l
		}
	}
}

// NewContextAssembler constructs a ContextAssemblerImpl with the required
// dependencies and applies the supplied Options.
func NewContextAssembler(
	chatMgr ChatManager,
	compactor Compactor,
	estimator TokenEstimator,
	budget TokenBudget,
	opts ...Option,
) *ContextAssemblerImpl {
	a := &ContextAssemblerImpl{
		chatMgr:        chatMgr,
		compactor:      compactor,
		memorySelector: nilMemorySelector{},
		estimator:      estimator,
		budget:         budget,
		logger:         slog.Default(),
		fetchLimit:     50,
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// Assemble implements ContextAssembler. The flow follows DSN §4.6.1:
//
//  1. Fetch room (for header + isDirect detection).
//  2. Fetch message history (fetchLimit messages, the compactor trims).
//  3. Compact the history within budget.History.
//  4. Memory select within budget.Memory (Phase 1: no-op).
//  5. Render the assembled message (room header → scene → messages →
//     optional summary/memory decorations → instruction footer).
//  6. Token-estimate the final message.
//
// The function is resilient: compaction failure, memory-select failure,
// and missing room info are all logged and downgraded to a degraded
// (rather than aborted) result. The only hard error is failure to fetch
// the message history (without which no turn can run).
func (a *ContextAssemblerImpl) Assemble(ctx context.Context, req AssembleRequest) (*ContextResult, error) {
	// 1. Room (optional — renderScene tolerates nil room).
	room, err := a.chatMgr.GetRoom(ctx, req.RoomID)
	if err != nil {
		a.logger.Warn("get room failed; rendering without room header",
			"error", err, "room_id", req.RoomID)
		// Continue with nil room — roomHeader returns "" for nil input.
	}

	// Auto-populate SceneSpec.RoomType from the authoritative room data
	// when the caller didn't pin it. This is the common case (schedulers
	// set RoomType="" and let the assembler derive isDirect).
	if req.Scene.RoomType == "" && room != nil {
		if room.IsDirect() {
			req.Scene.RoomType = RoomTypeDirect
		} else {
			req.Scene.RoomType = RoomTypeGroup
		}
	}

	// 2. Fetch message history.
	rawMsgs, err := a.chatMgr.GetMessages(ctx, req.RoomID, a.fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("get messages: %w", err)
	}

	// 3. Compaction (within budget.History). Failure downgrades to a
	// count-based truncation fallback so the turn still runs.
	//
	// When a ProviderResolver is configured, resolve the agent's provider
	// and construct a per-call compactor backed by that provider (DSN_36
	// §1.5, decision 2). This enables real LLM summarisation without
	// wiring a single provider at construction time. When the resolver
	// is absent or returns nil, the constructor-injected compactor is
	// used (typically nil-provider offline fallback). The per-call
	// compactor is O(1) to construct — just a struct allocation, no
	// caches or goroutines — so this is safe under concurrent Assemble
	// calls (each gets its own compactor instance, no shared mutable
	// state).
	compactor := a.compactor
	if a.providerResolver != nil {
		if prov := a.providerResolver(req.AgentID); prov != nil {
			compactor = NewConversationCompactor(a.estimator, prov)
		}
	}
	compacted, err := compactor.Compact(ctx, rawMsgs, a.budget.History)
	if err != nil {
		a.logger.Warn("compaction failed, falling back to count-based truncation",
			"error", err, "room_id", req.RoomID)
		compacted = fallbackTruncate(rawMsgs, a.budget.History, a.estimator)
	}

	// 4. Memory select (within budget.Memory). Failure or nil selector
	// simply suppresses memory injection for this turn.
	var memHits []memory.SearchResult
	if a.memorySelector != nil {
		hits, err := a.memorySelector.Select(ctx, MemorySelectRequest{
			AgentID: req.AgentID,
			Query:   extractQuery(req.Trigger),
			Trigger: req.Trigger,
			RoomID:  req.RoomID,
		}, a.budget.Memory)
		if err != nil {
			a.logger.Warn("memory select failed; skipping memory injection",
				"error", err, "room_id", req.RoomID)
		} else {
			memHits = hits
		}
	}

	// 5. Render.
	opts := RenderOptions{
		Resolver: a.resolver,
		Now:      time.Now(),
	}
	if compacted.Compacted && compacted.Summary != "" {
		opts.SummaryPrefix = compacted.Summary
	}
	if len(memHits) > 0 {
		opts.MemoryBlock = FormatMemoryBlock(memHits)
	}

	message := renderScene(ctx, req.Scene, room, compacted.RecentMsgs, opts)

	// 6. Token estimate of the final assembled message.
	tokenEstimate := a.estimator.Estimate(message)

	return &ContextResult{
		Message:             message,
		TokenEstimate:       tokenEstimate,
		CompactionTriggered: compacted.Compacted,
		MemoryHits:          memHits,
	}, nil
}

// extractQuery derives the memory-search query from a trigger message.
// Returns "" for a nil trigger — MemorySelector implementations should
// treat an empty query as "no retrieval" (return nil).
func extractQuery(trigger *repository.Message) string {
	if trigger == nil {
		return ""
	}
	return trigger.Content
}

// fallbackTruncate is the count-based fallback used when Compact fails.
// It keeps the last N messages whose cumulative token estimate fits within
// budget. When the estimator says every message is 0 tokens (defensive),
// we keep the most recent `budget` messages (clamped to len(msgs)).
func fallbackTruncate(msgs []*repository.Message, budget int, est TokenEstimator) *SummaryBufferResult {
	if budget <= 0 || len(msgs) == 0 {
		return &SummaryBufferResult{
			RecentMsgs: msgs,
			Compacted:  false,
		}
	}

	// Walk backwards, accumulating tokens until budget is exhausted.
	var kept []*repository.Message
	spent := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		cost := est.Estimate(msgs[i].Content)
		if cost < 1 {
			cost = 1
		}
		if spent+cost > budget && len(kept) > 0 {
			break
		}
		spent += cost
		kept = append(kept, msgs[i])
	}

	// Reverse kept so the chronological order is preserved.
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}

	return &SummaryBufferResult{
		RecentMsgs: kept,
		Compacted:  false, // fallback truncation is not "compaction" per se
	}
}

// FormatMemoryBlock renders a list of memory hits as a text block suitable
// for injection into the assembled prompt. The format is:
//
//   - [{category}] {content} (importance: {0.70})
//   - ...
//
// Exposed (top-level) so MemorySelector implementations and tests can share
// the rendering contract.
func FormatMemoryBlock(hits []memory.SearchResult) string {
	if len(hits) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&sb, "- [%s] %s (importance: %.2f)\n", h.Category, h.Content, h.Importance)
	}
	return sb.String()
}
