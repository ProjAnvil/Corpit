package engine

import (
	"context"
	"fmt"
	"sync"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// SpeakerSelector decides which agents should speak for a given trigger message.
// Used by the OrchestrationScheduler's "event fan-out path" (concurrent /
// groupchat). sequential / handoff take the central loop and never touch
// this interface.
type SpeakerSelector interface {
	// SelectNext returns the agents that should speak this turn (more than
	// one is allowed for concurrent). candidates already exclude the sender
	// and absent members.
	SelectNext(ctx context.Context, room *repository.ChatRoom,
		trigger *repository.Message, candidates []*repository.RoomMember,
	) []SelectionResult

	// Name returns a stable identifier for this selector, written to DecisionRecord.SelectedBy.
	Name() string
}

// SelectionResult is a single entry returned by SelectNext.
type SelectionResult struct {
	AgentID string
	Score   float64 // used by SpeakingCoordinator for ordering; concurrent gives all speakers an equal score
	Reason  string  // written to DecisionRecord.Reason for auditability
}

// --- Built-in implementations ---

// PerceptionSelector reuses the AutoChat perception layer
// (graph + semantic + topic + mentioned).
// Default GroupChat strategy; semantically equal to freeform but bypasses
// [PASS]/inner monologue (inside OrchestrationScheduler).
type PerceptionSelector struct {
	socialGraph  *SocialGraph
	topicTracker *TopicTracker
	registry     *AgentRegistry
}

// NewPerceptionSelector builds a PerceptionSelector backed by the given perception components.
func NewPerceptionSelector(socialGraph *SocialGraph, topicTracker *TopicTracker, registry *AgentRegistry) *PerceptionSelector {
	return &PerceptionSelector{
		socialGraph:  socialGraph,
		topicTracker: topicTracker,
		registry:     registry,
	}
}

// Name implements SpeakerSelector.
func (p *PerceptionSelector) Name() string { return "perception" }

// SelectNext evaluates each candidate via the perception layer and returns those
// with composite score above the reply threshold.
func (p *PerceptionSelector) SelectNext(ctx context.Context, room *repository.ChatRoom,
	trigger *repository.Message, candidates []*repository.RoomMember,
) []SelectionResult {
	results := make([]SelectionResult, 0, len(candidates))
	for _, m := range candidates {
		score, reason := p.scoreCandidate(ctx, room, trigger, m)
		if score <= 0 {
			continue
		}
		results = append(results, SelectionResult{
			AgentID: m.AgentID,
			Score:   score,
			Reason:  reason,
		})
	}
	return results
}

// scoreCandidate computes a perception score for one candidate. Returns 0 to skip.
// This is a stub; full perception scoring is wired in Phase 3.
func (p *PerceptionSelector) scoreCandidate(_ context.Context, _ *repository.ChatRoom,
	_ *repository.Message, m *repository.RoomMember,
) (float64, string) {
	// Phase 1 stub: treat all candidates as eligible with a uniform score.
	// Phase 3 replaces this with the real graph+semantic+topic scoring.
	return 1.0, fmt.Sprintf("perception stub agent=%s", m.AgentID)
}

// RoundRobinSelector rotates through candidates, remembering the last index per room.
type RoundRobinSelector struct {
	mu      sync.Mutex
	lastIdx map[string]int // roomID → last index
}

// NewRoundRobinSelector builds a RoundRobinSelector.
func NewRoundRobinSelector() *RoundRobinSelector {
	return &RoundRobinSelector{lastIdx: make(map[string]int)}
}

// Name implements SpeakerSelector.
func (r *RoundRobinSelector) Name() string { return "round_robin" }

// SelectNext returns the next candidate in round-robin order.
// Returns at most SelectPerTurn results; the default is 1.
func (r *RoundRobinSelector) SelectNext(_ context.Context, room *repository.ChatRoom,
	_ *repository.Message, candidates []*repository.RoomMember,
) []SelectionResult {
	if len(candidates) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	idx := r.lastIdx[room.ID] % len(candidates)
	r.lastIdx[room.ID] = (idx + 1) % len(candidates)
	return []SelectionResult{{
		AgentID: candidates[idx].AgentID,
		Score:   1.0,
		Reason:  fmt.Sprintf("round_robin idx=%d", idx),
	}}
}

// ConcurrentSelector returns all candidates with a uniform score.
type ConcurrentSelector struct{}

// NewConcurrentSelector builds a ConcurrentSelector.
func NewConcurrentSelector() *ConcurrentSelector { return &ConcurrentSelector{} }

// Name implements SpeakerSelector.
func (c *ConcurrentSelector) Name() string { return "concurrent_broadcast" }

// SelectNext returns every candidate with Score=1.0.
func (c *ConcurrentSelector) SelectNext(_ context.Context, _ *repository.ChatRoom,
	_ *repository.Message, candidates []*repository.RoomMember,
) []SelectionResult {
	results := make([]SelectionResult, 0, len(candidates))
	for _, m := range candidates {
		results = append(results, SelectionResult{
			AgentID: m.AgentID,
			Score:   1.0,
			Reason:  "concurrent_broadcast",
		})
	}
	return results
}

// selectorRegistry supports custom selection_func registration (phase-2 extension point).
type selectorRegistry struct {
	mu    sync.RWMutex
	funcs map[string]SpeakerSelector
}

// newSelectorRegistry creates a selectorRegistry seeded with the built-in selectors.
func newSelectorRegistry(builtins ...SpeakerSelector) *selectorRegistry {
	r := &selectorRegistry{funcs: make(map[string]SpeakerSelector)}
	for _, s := range builtins {
		r.Register(s.Name(), s)
	}
	return r
}

// Register adds (or replaces) a named selector.
func (r *selectorRegistry) Register(name string, s SpeakerSelector) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.funcs[name] = s
}

// Get returns the selector registered under name, or nil if absent.
func (r *selectorRegistry) Get(name string) SpeakerSelector {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.funcs[name]
}
