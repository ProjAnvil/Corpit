package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	wocaengine "github.com/projanvil/woca/engine"

	"github.com/ProjAnvil/Corpit/internal/provider"
)

// ApprovalDecision represents the human user's decision for a tool use request.
type ApprovalDecision string

const (
	// DecisionAllow permits this single tool invocation.
	DecisionAllow ApprovalDecision = "allow"
	// DecisionDeny rejects this single tool invocation.
	DecisionDeny ApprovalDecision = "deny"
	// DecisionAlwaysAllow permits this tool for the rest of the session.
	DecisionAlwaysAllow ApprovalDecision = "always_allow"
	// DecisionAlwaysDeny rejects this tool for the rest of the session.
	DecisionAlwaysDeny ApprovalDecision = "always_deny"
)

// ValidApprovalDecisions is the set of valid decisions.
var ValidApprovalDecisions = map[ApprovalDecision]bool{
	DecisionAllow:       true,
	DecisionDeny:        true,
	DecisionAlwaysAllow: true,
	DecisionAlwaysDeny:  true,
}

// PendingApproval represents a tool-use request awaiting human decision.
type PendingApproval struct {
	ID        string         `json:"id"`
	AgentID   string         `json:"agent_id"`
	AgentName string         `json:"agent_name"`
	ToolName  string         `json:"tool_name"`
	Input     map[string]any `json:"input"`
	CreatedAt time.Time      `json:"created_at"`

	// RoomID carries the room that triggered this approval request so the
	// frontend can attribute the approval card without a fallback heuristic.
	// Empty for room-less paths (sandbox enforcer Ask loop, topic tracker) —
	// serialized as omitted for those legacy cases.
	RoomID string `json:"room_id,omitempty"`

	// BoundaryKey (DSN_26) carries the boundary context so Resolve can persist
	// a boundary-scoped SessionRule when the user picks "always". Empty for the
	// legacy supervised-tier flow.
	BoundaryKey string `json:"boundary_key,omitempty"`

	decision chan ApprovalResponse // internal, never serialized
}

// ApprovalResponse is the human's response to a pending approval.
type ApprovalResponse struct {
	Decision ApprovalDecision `json:"decision"`
	Message  string           `json:"message,omitempty"`
}

// SessionRule is a session-scoped rule that auto-resolves future requests.
type SessionRule struct {
	ID       string           `json:"id"`
	ToolName string           `json:"tool_name"` // exact tool name
	Decision ApprovalDecision `json:"decision"`  // always_allow or always_deny
	AgentID  string           `json:"agent_id"`  // empty = applies to all agents

	// BoundaryKey narrows a rule to a specific boundary context (DSN_26 §8.2.1).
	//
	// When non-empty, matchBoundaryRule requires the incoming request's
	// BoundaryKey (derived from the target path or command base) to equal this
	// value, in addition to the ToolName match. This prevents a rule created
	// for "/outside/A" from auto-allowing access to "/outside/B".
	//
	// When empty (the legacy supervised-tier usage), the rule degrades to a
	// pure ToolName match — fully backward compatible with pre-DSN_26 callers.
	BoundaryKey string `json:"boundary_key,omitempty"`
}

// Errors returned by ToolApprovalManager.
var (
	ErrApprovalNotFound = errors.New("approval not found")
	ErrRuleNotFound     = errors.New("session rule not found")
	ErrInvalidDecision  = errors.New("invalid approval decision")
)

// DefaultApprovalTimeout is the default time to wait for a human decision.
const DefaultApprovalTimeout = 5 * time.Minute

// CheckpointResumeProvider is the capability surface of a provider that
// parks deferred interrupts in a durable checkpoint. It is deliberately NOT
// part of provider.AIProvider: the engine reaches it with a probe (same
// pattern as ReplyDecider/Unwrap), so alternative providers stay untouched.
type CheckpointResumeProvider interface {
	PendingInterrupts() []wocaengine.Interrupt
	ResumeFromCheckpoint(ctx context.Context, answers ...wocaengine.CardAnswer) error
}

// checkpointHealth is an optional capability a provider exposes when its
// durable saver could not be attached (e.g. a read-only CORPIT_HOME).
type checkpointHealth interface{ CheckpointDegraded() bool }

// checkpointPause is one rehydrated pause ask registered as an ordinary
// approval card. CardKey is the woca NS used to address the resume answer;
// callID is the single ask this card decides (woca answers the other asks of
// the same round with deny when they are absent from the decisions map).
type checkpointPause struct {
	approval PendingApproval
	cardKey  string
	callID   string
	kind     string
	provider CheckpointResumeProvider
}

// ToolApprovalManager handles human-in-the-loop tool authorization.
// When an agent operates in "supervised" permission mode, every tool-use
// request from the Claude CLI is routed through this manager.
type ToolApprovalManager struct {
	mu           sync.RWMutex
	pending      map[string]*PendingApproval
	sessionRules []SessionRule
	eventBus     *EventBus
	timeout      time.Duration
	logger       *slog.Logger

	// checkpointPauses is the durable view: pauses rehydrated from the
	// provider's saver after a process restart. The legacy pending map stays
	// the fast in-process lane; ListPending merges both.
	checkpointPauses map[string]*checkpointPause
	degradedAgents   map[string]bool
}

// NewToolApprovalManager creates a new manager with the given event bus.
func NewToolApprovalManager(eventBus *EventBus) *ToolApprovalManager {
	return &ToolApprovalManager{
		pending:          make(map[string]*PendingApproval),
		checkpointPauses: make(map[string]*checkpointPause),
		degradedAgents:   make(map[string]bool),
		eventBus:         eventBus,
		timeout:          DefaultApprovalTimeout,
		logger:           slog.With("component", "tool_approval"),
	}
}

// CheckpointDegraded reports whether any registered provider could not
// attach the durable saver. Callers can then distinguish "no approvals"
// from "checkpoint persistence unavailable".
func (m *ToolApprovalManager) CheckpointDegraded() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, degraded := range m.degradedAgents {
		if degraded {
			return true
		}
	}
	return false
}

// CheckpointResumeProviderFor walks the provider middleware chain (the
// LoggingProvider/MetricsProvider wrappers expose Unwrap) and returns the
// checkpoint capability when the inner provider has it.
func CheckpointResumeProviderFor(p provider.AIProvider) (CheckpointResumeProvider, bool) {
	for range 8 {
		if cp, ok := p.(CheckpointResumeProvider); ok {
			return cp, true
		}
		u, ok := p.(interface{ Unwrap() provider.AIProvider })
		if !ok {
			return nil, false
		}
		p = u.Unwrap()
	}
	return nil, false
}

// checkpointAsksFor returns one approval card per ask of a woca pause view.
// An "approvals" card bundles every ask of a round (one CallID each); the
// other kinds are a single call-ID-less ask answered by "y"/"n". Keeping one
// card per ask means the displayed tool/args match exactly what the human's
// decision will answer.
func checkpointAsksFor(i wocaengine.Interrupt) []checkpointAsk {
	switch i.Kind {
	case "approvals":
		if i.Approvals == nil {
			return nil
		}
		out := make([]checkpointAsk, 0, len(i.Approvals.Asks))
		for _, a := range i.Approvals.Asks {
			out = append(out, checkpointAsk{
				callID: a.CallID, toolName: a.ToolName, input: a.ToolArgs,
			})
		}
		return out
	case "permission", "subagent_permission":
		name, args := "", map[string]any(nil)
		if i.Permission != nil {
			name, args = i.Permission.ToolName, i.Permission.ToolArgs
		}
		return []checkpointAsk{{toolName: name, input: args}}
	}
	return nil
}

type checkpointAsk struct {
	callID   string
	toolName string
	input    map[string]any
}

// checkpointAnswerFor maps one Corpit approval decision onto the woca
// CardAnswer for a parked card: CardAnswer{Key: NS, Value: ApprovalAnswer{
// Decisions[callID] = AskDecisionView{Outcome, Grant}}}. Grant "session"
// mirrors the "always_allow" decision; deny never grants.
func checkpointAnswerFor(p *checkpointPause, resp ApprovalResponse) wocaengine.CardAnswer {
	if p.kind == "permission" || p.kind == "subagent_permission" {
		value := "n"
		if resp.Decision == DecisionAllow || resp.Decision == DecisionAlwaysAllow {
			value = "y"
		}
		return wocaengine.CardAnswer{Key: p.cardKey, Value: value}
	}
	view := wocaengine.AskDecisionView{Outcome: "deny"}
	switch resp.Decision {
	case DecisionAllow, DecisionAlwaysAllow:
		view.Outcome = "allow"
		if resp.Decision == DecisionAlwaysAllow {
			view.Grant = "session"
		}
	}
	return wocaengine.CardAnswer{
		Key: p.cardKey,
		Value: wocaengine.ApprovalAnswer{Decisions: map[string]wocaengine.AskDecisionView{
			p.callID: view,
		}},
	}
}

// RegisterCheckpointProvider attaches one booted agent's provider and
// reconciles its rehydrated pauses against the manager's durable view. Ids
// derive from agent id + card key + call id, so repeated boot registrations
// are idempotent: only NEW ids are published on the SSE approval channel,
// and pauses the provider no longer reports are dropped (with a resolved
// event so the frontend removes the stale card).
func (m *ToolApprovalManager) RegisterCheckpointProvider(agentID, agentName string, p CheckpointResumeProvider) []PendingApproval {
	if p == nil {
		return nil
	}
	if health, ok := p.(checkpointHealth); ok {
		m.mu.Lock()
		m.degradedAgents[agentID] = health.CheckpointDegraded()
		m.mu.Unlock()
		if health.CheckpointDegraded() {
			m.logger.Warn("checkpoint persistence degraded",
				"degraded", true, "agent_id", agentID,
				"impact", "an empty approval list may mean the saver is unavailable")
		}
	}

	interrupts := p.PendingInterrupts()
	type card struct {
		approval PendingApproval
		ask      checkpointAsk
		view     wocaengine.Interrupt
	}
	cards := make([]card, 0, len(interrupts))
	live := make(map[string]bool, len(interrupts))
	for _, i := range interrupts {
		for _, ask := range checkpointAsksFor(i) {
			seed := agentID + "|" + i.NS + "|" + ask.callID
			id := uuid.NewSHA1(uuid.Nil, []byte(seed)).String()
			live[id] = true
			cards = append(cards, card{
				approval: PendingApproval{
					ID:        id,
					AgentID:   agentID,
					AgentName: agentName,
					ToolName:  ask.toolName,
					Input:     sanitizeInput(ask.input),
					CreatedAt: time.Now(),
				},
				ask:  ask,
				view: i,
			})
		}
	}

	m.mu.Lock()
	var stale []*checkpointPause
	for id, cp := range m.checkpointPauses {
		if cp.approval.AgentID == agentID && !live[id] {
			stale = append(stale, cp)
			delete(m.checkpointPauses, id)
		}
	}
	var added []card
	for _, c := range cards {
		if _, exists := m.checkpointPauses[c.approval.ID]; exists {
			continue
		}
		m.checkpointPauses[c.approval.ID] = &checkpointPause{
			approval: c.approval, cardKey: c.view.NS, callID: c.ask.callID,
			kind: c.view.Kind, provider: p,
		}
		added = append(added, c)
	}
	m.mu.Unlock()

	for _, cp := range stale {
		m.eventBus.Publish(Event{
			Type:    EventToolApprovalResolved,
			AgentID: agentID,
			Data: map[string]any{
				"approval_id": cp.approval.ID,
				"tool_name":   cp.approval.ToolName,
				"decision":    string(DecisionDeny),
				"message":     "checkpoint pause no longer pending",
				// Not a human decision: the frontend drops the card without
				// showing a "user chose deny" indicator.
				"timed_out": true,
			},
		})
	}
	for _, c := range added {
		m.eventBus.Publish(Event{
			Type:    EventToolApprovalNeeded,
			AgentID: agentID,
			Data: map[string]any{
				"approval_id": c.approval.ID,
				"agent_id":    agentID,
				"agent_name":  agentName,
				"tool_name":   c.approval.ToolName,
				"input":       c.approval.Input,
				"created_at":  c.approval.CreatedAt.Format(time.RFC3339),
				"checkpoint":  true,
				"card_key":    c.view.NS,
				"call_id":     c.ask.callID,
			},
		})
	}

	registered := make([]PendingApproval, 0, len(cards))
	for _, c := range cards {
		registered = append(registered, c.approval)
	}
	return registered
}

// SetTimeout overrides the default approval timeout. Used for testing.
func (m *ToolApprovalManager) SetTimeout(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.timeout = d
}

// RequestApproval creates a pending approval and blocks until the human
// responds or the timeout expires. Returns the decision.
//
// This is the legacy room-less entry point (sandbox enforcer Ask loop,
// topic tracker, tests): the published event carries no RoomID. Room-scoped
// callers (scheduler-injected callbacks) must use RequestApprovalBoundary so
// the frontend can attribute the approval to its room.
//
// The legacy fast path checks matchRule (ToolName-only); for the DSN_26
// boundary-aware path use RequestApprovalBoundary instead.
func (m *ToolApprovalManager) RequestApproval(agentID, agentName, toolName string, input map[string]any) ApprovalResponse {
	return m.RequestApprovalBoundary("", agentID, agentName, toolName, "", input)
}

// RequestApprovalBoundary is the room- and boundary-aware variant: roomID
// (when non-empty) is stamped on the pending approval and the
// tool.approval_needed event so clients know which room triggered the
// request; the optional BoundaryKey is consulted via matchBoundaryRule for
// the fast path so a rule created for boundary "/outside/A" does NOT
// auto-allow a request for "/outside/B" (DSN_26 §8.2.1). When roomID and
// boundaryKey are empty it behaves identically to RequestApproval (legacy
// ToolName-only matching, no room stamp).
func (m *ToolApprovalManager) RequestApprovalBoundary(roomID, agentID, agentName, toolName, boundaryKey string, input map[string]any) ApprovalResponse {
	// 1. Check session rules first (fast path, no blocking).
	if rule := m.matchBoundaryRule(agentID, toolName, boundaryKey); rule != nil {
		m.logger.Info("session rule matched",
			"agent", agentID, "tool", toolName, "decision", rule.Decision, "boundary_key", boundaryKey)
		return ApprovalResponse{Decision: rule.Decision}
	}

	// 2. Create pending approval.
	approval := &PendingApproval{
		ID:          uuid.New().String(),
		AgentID:     agentID,
		AgentName:   agentName,
		ToolName:    toolName,
		Input:       sanitizeInput(input),
		CreatedAt:   time.Now(),
		RoomID:      roomID,
		BoundaryKey: boundaryKey,
		decision:    make(chan ApprovalResponse, 1),
	}

	m.mu.Lock()
	m.pending[approval.ID] = approval
	timeout := m.timeout
	m.mu.Unlock()

	// 3. Publish event so SSE clients see the request. RoomID lets the
	// frontend place the approval card in the right room without a fallback.
	m.eventBus.Publish(Event{
		Type:    EventToolApprovalNeeded,
		RoomID:  roomID,
		AgentID: agentID,
		Data: map[string]any{
			"approval_id":  approval.ID,
			"agent_id":     agentID,
			"agent_name":   agentName,
			"tool_name":    toolName,
			"input":        approval.Input,
			"boundary_key": boundaryKey,
			"created_at":   approval.CreatedAt.Format(time.RFC3339),
			"room_id":      roomID,
		},
	})

	m.logger.Info("awaiting human approval",
		"approval_id", approval.ID, "agent", agentID, "tool", toolName, "boundary_key", boundaryKey)

	// 4. Block until resolved or timed out.
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case resp := <-approval.decision:
		return resp
	case <-timer.C:
		m.removePending(approval.ID)
		m.logger.Warn("approval timed out",
			"approval_id", approval.ID, "agent", agentID, "tool", toolName)
		// A timed-out approval must also leave the client. Without a resolved
		// event the ask card stays pending forever and its buttons return 404
		// when clicked, because the backend no longer holds the ID.
		m.eventBus.Publish(Event{
			Type:    EventToolApprovalResolved,
			RoomID:  roomID,
			AgentID: agentID,
			Data: map[string]any{
				"approval_id": approval.ID,
				"tool_name":   toolName,
				"decision":    string(DecisionDeny),
				"message":     "approval timed out",
				"timed_out":   true,
			},
		})
		return ApprovalResponse{
			Decision: DecisionDeny,
			Message:  "approval timed out",
		}
	}
}

// Resolve delivers the human's decision for a pending approval.
func (m *ToolApprovalManager) Resolve(approvalID string, resp ApprovalResponse) error {
	if !ValidApprovalDecisions[resp.Decision] {
		return fmt.Errorf("%w: %q", ErrInvalidDecision, resp.Decision)
	}

	m.mu.Lock()
	approval, ok := m.pending[approvalID]
	if ok {
		delete(m.pending, approvalID)
	}
	pause := m.checkpointPauses[approvalID]
	if pause != nil {
		delete(m.checkpointPauses, approvalID)
	}
	m.mu.Unlock()

	if !ok && pause == nil {
		return ErrApprovalNotFound
	}
	if pause != nil {
		return m.resolveCheckpointPause(approvalID, pause, resp)
	}

	// If this is an "always" decision, record a session rule. The rule carries
	// the pending approval's BoundaryKey (empty for the legacy supervised flow)
	// so boundary-scoped decisions are persisted boundary-scoped (DSN_26 §8.2.1).
	if resp.Decision == DecisionAlwaysAllow || resp.Decision == DecisionAlwaysDeny {
		m.addSessionRuleBoundary(approval.AgentID, approval.ToolName, approval.BoundaryKey, resp.Decision)
	}

	// Unblock the waiting goroutine.
	approval.decision <- resp

	// Publish resolved event.
	m.eventBus.Publish(Event{
		Type:    EventToolApprovalResolved,
		RoomID:  approval.RoomID,
		AgentID: approval.AgentID,
		Data: map[string]any{
			"approval_id": approvalID,
			"tool_name":   approval.ToolName,
			"decision":    string(resp.Decision),
			"message":     resp.Message,
		},
	})

	m.logger.Info("approval resolved",
		"approval_id", approvalID, "decision", resp.Decision)

	return nil
}

// resolveCheckpointPause delivers a human decision to a paused run that
// survived a process restart. The card stays registered when the
// continuation fails, so the operator can retry instead of losing it.
func (m *ToolApprovalManager) resolveCheckpointPause(approvalID string, pause *checkpointPause, resp ApprovalResponse) error {
	if err := pause.provider.ResumeFromCheckpoint(context.Background(), checkpointAnswerFor(pause, resp)); err != nil {
		m.mu.Lock()
		m.checkpointPauses[approvalID] = pause
		m.mu.Unlock()
		return fmt.Errorf("resume checkpoint approval: %w", err)
	}

	card := pause.approval
	// One resume answers the whole woca round: unanswered asks of the same
	// card are denied upstream, so their cards must not stay actionable.
	m.dropSiblingCheckpointPauses(pause)
	if resp.Decision == DecisionAlwaysAllow || resp.Decision == DecisionAlwaysDeny {
		m.addSessionRuleBoundary(card.AgentID, card.ToolName, card.BoundaryKey, resp.Decision)
	}
	m.eventBus.Publish(Event{
		Type:    EventToolApprovalResolved,
		RoomID:  card.RoomID,
		AgentID: card.AgentID,
		Data: map[string]any{
			"approval_id": approvalID,
			"tool_name":   card.ToolName,
			"decision":    string(resp.Decision),
			"message":     resp.Message,
		},
	})
	m.logger.Info("checkpoint approval resolved",
		"approval_id", approvalID, "decision", resp.Decision, "card_key", pause.cardKey)
	return nil
}

// dropSiblingCheckpointPauses removes cards addressing other asks of the
// same woca pause round and closes them on the SSE channel.
func (m *ToolApprovalManager) dropSiblingCheckpointPauses(pause *checkpointPause) {
	m.mu.Lock()
	var siblings []*checkpointPause
	for id, cp := range m.checkpointPauses {
		if cp.cardKey == pause.cardKey && cp.approval.AgentID == pause.approval.AgentID {
			siblings = append(siblings, cp)
			delete(m.checkpointPauses, id)
		}
	}
	m.mu.Unlock()
	for _, cp := range siblings {
		m.eventBus.Publish(Event{
			Type:    EventToolApprovalResolved,
			AgentID: cp.approval.AgentID,
			Data: map[string]any{
				"approval_id": cp.approval.ID,
				"tool_name":   cp.approval.ToolName,
				"decision":    string(DecisionDeny),
				"message":     "superseded by the resumed pause round",
				"timed_out":   true,
			},
		})
	}
}

// ListPending returns all currently pending approval requests, merging the
// in-process lane with pauses rehydrated from durable checkpoints.
func (m *ToolApprovalManager) ListPending() []PendingApproval {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]PendingApproval, 0, len(m.pending)+len(m.checkpointPauses))
	for _, p := range m.pending {
		result = append(result, PendingApproval{
			ID:          p.ID,
			AgentID:     p.AgentID,
			AgentName:   p.AgentName,
			ToolName:    p.ToolName,
			Input:       p.Input,
			CreatedAt:   p.CreatedAt,
			RoomID:      p.RoomID,
			BoundaryKey: p.BoundaryKey,
		})
	}
	for _, cp := range m.checkpointPauses {
		result = append(result, cp.approval)
	}
	return result
}

// ListSessionRules returns all active session rules.
func (m *ToolApprovalManager) ListSessionRules() []SessionRule {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]SessionRule, len(m.sessionRules))
	copy(out, m.sessionRules)
	return out
}

// RemoveSessionRule deletes a session rule by ID.
func (m *ToolApprovalManager) RemoveSessionRule(ruleID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, r := range m.sessionRules {
		if r.ID == ruleID {
			m.sessionRules = append(m.sessionRules[:i], m.sessionRules[i+1:]...)
			return nil
		}
	}
	return ErrRuleNotFound
}

// ClearSessionRules removes all session rules. Useful when resetting.
func (m *ToolApprovalManager) ClearSessionRules() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionRules = nil
}

// matchRule returns the first matching session rule for the given agent and tool.
func (m *ToolApprovalManager) matchRule(agentID, toolName string) *SessionRule {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := range m.sessionRules {
		r := &m.sessionRules[i]
		// Agent scope: empty = global, otherwise must match.
		if r.AgentID != "" && r.AgentID != agentID {
			continue
		}
		if matchToolName(r.ToolName, toolName) {
			return r
		}
	}
	return nil
}

// addSessionRule appends a new session rule.
func (m *ToolApprovalManager) addSessionRule(agentID, toolName string, decision ApprovalDecision) {
	m.addSessionRuleBoundary(agentID, toolName, "", decision)
}

// addSessionRuleBoundary appends a session rule carrying an optional
// BoundaryKey (DSN_26 §8.2.1). When boundaryKey is empty the rule is a plain
// ToolName-scoped rule (identical to addSessionRule). When non-empty, the rule
// only matches requests whose own BoundaryKey equals boundaryKey.
//
// Deduplication considers (agentID, toolName, boundaryKey) as the identity of
// a rule: a new rule with the same triple replaces any existing one.
func (m *ToolApprovalManager) addSessionRuleBoundary(agentID, toolName, boundaryKey string, decision ApprovalDecision) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Deduplicate: remove any existing rule for the same agent+tool+boundaryKey.
	filtered := m.sessionRules[:0]
	for _, r := range m.sessionRules {
		if r.AgentID == agentID && r.ToolName == toolName && r.BoundaryKey == boundaryKey {
			continue
		}
		filtered = append(filtered, r)
	}
	m.sessionRules = append(filtered, SessionRule{
		ID:          uuid.New().String(),
		ToolName:    toolName,
		Decision:    decision,
		AgentID:     agentID,
		BoundaryKey: boundaryKey,
	})
}

// BoundaryScope distinguishes the kind of boundary a SessionRule carries a key
// for (DSN_26 §8.2.1). It selects how the request's BoundaryKey is derived.
type BoundaryScope string

const (
	// ScopeZone means the request happened inside a known trusted zone (the
	// Zone field of the SandboxResult is non-empty). The BoundaryKey is the
	// matched zone path; this is the "work-product-dangerous inside zone"
	// case (e.g. rm -rf in-zone).
	ScopeZone BoundaryScope = "zone"
	// ScopeOutOfBounds means the request fell outside any trusted zone. The
	// BoundaryKey is the directory of the target path (file ops) or the
	// command base (command ops).
	ScopeOutOfBounds BoundaryScope = "out_of_bounds"
)

// DeriveBoundaryKey computes the BoundaryKey for a sandbox request under a
// given scope (DSN_26 §8.2.1). Returns "" when no meaningful key can be
// derived (callers should treat that as "no boundary narrowing" — the rule
// will fall back to ToolName-only matching).
//
//   - ScopeZone: returns the zone path (caller supplies via zoneOverride; if
//     empty the function returns "" since we cannot reconstruct the zone from
//     the request alone).
//   - ScopeOutOfBounds: for file operations returns the directory of the
//     target path (cleaned); for command operations returns the executable
//     base name.
func DeriveBoundaryKey(req SandboxRequest, scope BoundaryScope, zoneOverride string) string {
	switch scope {
	case ScopeZone:
		return zoneOverride
	case ScopeOutOfBounds:
		switch req.Operation {
		case OpCommand:
			return extractCommandBase(req.Command)
		case OpFileRead, OpFileWrite, OpFileDelete:
			if req.Path == "" {
				return ""
			}
			return filepath.Dir(filepath.Clean(req.Path))
		}
	}
	return ""
}

// matchBoundaryRule finds the first session rule matching the given agent,
// tool name AND boundary key (DSN_26 §8.2.1). When boundaryKey is empty the
// match degrades to the legacy ToolName-only behavior (via matchRule), so
// pre-DSN_26 callers that never set a BoundaryKey continue to work.
//
// Returns nil when no rule matches.
func (m *ToolApprovalManager) matchBoundaryRule(agentID, toolName, boundaryKey string) *SessionRule {
	if boundaryKey == "" {
		return m.matchRule(agentID, toolName)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := range m.sessionRules {
		r := &m.sessionRules[i]
		if r.AgentID != "" && r.AgentID != agentID {
			continue
		}
		if !matchToolName(r.ToolName, toolName) {
			continue
		}
		// BoundaryKey-aware match: a rule with an empty BoundaryKey still
		// matches (legacy rule applies to any boundary); a rule with a
		// non-empty BoundaryKey only matches when keys are equal.
		if r.BoundaryKey != "" && r.BoundaryKey != boundaryKey {
			continue
		}
		return r
	}
	return nil
}

// RoomScopedCallback wraps this manager into a provider.ToolApprovalCallback
// whose approval requests are attributed to roomID. Schedulers inject it per
// turn via Runtime.SetToolApprovalCallback, right next to SetRetryCallback,
// so supervised-mode tool approvals raised during a turn carry the room that
// triggered it (RoomID on the pending approval and on the
// tool.approval_needed event). The boot-time provider-level callback baked in
// Engine.bootAgent stays as the room-less fallback for paths without room
// context (topic tracker, sandbox enforcer).
//
// boundaryKey is always empty here: the CLI-side CanUseTool callback has no
// boundary semantics (those live in the sandbox enforcer's PreToolUse hook),
// so the approval degrades to the legacy ToolName-only session-rule match.
func (m *ToolApprovalManager) RoomScopedCallback(roomID, agentID, agentName string) provider.ToolApprovalCallback {
	return func(toolName string, input map[string]any) (bool, error) {
		resp := m.RequestApprovalBoundary(roomID, agentID, agentName, toolName, "", input)
		switch resp.Decision {
		case DecisionAllow, DecisionAlwaysAllow:
			return true, nil
		default:
			return false, nil
		}
	}
}

// removePending removes a pending approval by ID without resolving it.
func (m *ToolApprovalManager) removePending(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pending, id)
}

// matchToolName checks if a rule's tool pattern matches the given tool name.
// Supports exact match and basic glob patterns (e.g. "mcp__corp__*").
func matchToolName(pattern, name string) bool {
	if pattern == name {
		return true
	}
	matched, err := filepath.Match(pattern, name)
	if err != nil {
		return false
	}
	return matched
}

// sanitizeInput creates a safe copy of tool input for display,
// redacting potentially sensitive fields.
var sensitiveKeys = map[string]bool{
	"password": true, "secret": true, "token": true,
	"api_key": true, "apikey": true, "credential": true,
}

func sanitizeInput(input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	safe := make(map[string]any, len(input))
	for k, v := range input {
		if sensitiveKeys[strings.ToLower(k)] {
			safe[k] = "[REDACTED]"
		} else {
			safe[k] = v
		}
	}
	return safe
}
