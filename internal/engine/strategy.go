package engine

import (
	"context"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// StrategyRegistry holds named scheduling strategies.
type StrategyRegistry struct {
	strategies map[string]ScheduleStrategy
	mu         sync.RWMutex
}

// NewStrategyRegistry creates a registry pre-loaded with built-in strategies.
func NewStrategyRegistry() *StrategyRegistry {
	r := &StrategyRegistry{strategies: make(map[string]ScheduleStrategy)}
	r.Register("round-robin", &PriorityRoundRobin{})
	r.Register("role-match", &RoleMatchStrategy{})
	r.Register("load-balance", &LoadBalanceStrategy{})
	return r
}

// Register adds a named strategy.
func (r *StrategyRegistry) Register(name string, s ScheduleStrategy) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.strategies[name] = s
}

// Get returns a strategy by name (nil if not found).
func (r *StrategyRegistry) Get(name string) ScheduleStrategy {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.strategies[name]
}

// Names returns all registered strategy names.
func (r *StrategyRegistry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.strategies))
	for k := range r.strategies {
		out = append(out, k)
	}
	return out
}

// ---------------------------------------------------------------------------
// RoleMatchStrategy — picks the agent whose role/persona best match the topic
// ---------------------------------------------------------------------------

// RoleMatchStrategy selects the agent whose role and persona best overlap
// with keywords in the most recent message.
type RoleMatchStrategy struct {
	lastSpeakerIdx int
}

func (s *RoleMatchStrategy) NextSpeaker(
	ctx context.Context,
	room *repository.ChatRoom,
	members []*repository.RoomMember,
	lastMsg *repository.Message,
	registry *AgentRegistry,
) (string, error) {
	candidates := nonSenderCandidates(members, lastMsg)
	if len(candidates) == 0 {
		return "", nil
	}

	words := strings.Fields(strings.ToLower(lastMsg.Content))
	bestID := ""
	bestScore := -1

	for _, aid := range candidates {
		rt, ok := registry.Get(aid)
		if !ok {
			continue
		}
		// Match against role name and persona text
		haystack := strings.ToLower(rt.Profile.Role + " " + rt.Profile.Personality.Persona)
		score := 0
		for _, w := range words {
			if len(w) >= 3 && strings.Contains(haystack, w) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			bestID = aid
		}
	}

	if bestID == "" {
		// Fallback to round-robin.
		s.lastSpeakerIdx = s.lastSpeakerIdx % len(candidates)
		bestID = candidates[s.lastSpeakerIdx]
		s.lastSpeakerIdx++
	}
	return bestID, nil
}

// ---------------------------------------------------------------------------
// LoadBalanceStrategy — picks the agent with fewest active tasks
// ---------------------------------------------------------------------------

// LoadBalanceStrategy selects the candidate with the lowest task load.
type LoadBalanceStrategy struct {
	taskMgr *TaskManager
}

// NewLoadBalanceStrategy creates a load-balance strategy that queries task assignments.
func NewLoadBalanceStrategy(tm *TaskManager) *LoadBalanceStrategy {
	return &LoadBalanceStrategy{taskMgr: tm}
}

func (s *LoadBalanceStrategy) NextSpeaker(
	ctx context.Context,
	room *repository.ChatRoom,
	members []*repository.RoomMember,
	lastMsg *repository.Message,
	registry *AgentRegistry,
) (string, error) {
	candidates := nonSenderCandidates(members, lastMsg)
	if len(candidates) == 0 {
		return "", nil
	}

	bestID := candidates[0]
	bestLoad := math.MaxInt

	for _, aid := range candidates {
		load := 0
		if s.taskMgr != nil {
			tasks, err := s.taskMgr.ListTasksByAssignee(ctx, aid)
			if err == nil {
				load = len(tasks)
			}
		}
		if load < bestLoad {
			bestLoad = load
			bestID = aid
		}
	}
	return bestID, nil
}

// ---------------------------------------------------------------------------
// ActivityWeightedStrategy — boosts agents that have been silent longer
// ---------------------------------------------------------------------------

// ActivityWeightedStrategy gives higher weight to agents that have not
// spoken recently, preventing any single agent from dominating.
type ActivityWeightedStrategy struct {
	lastSpoke map[string]time.Time
	mu        sync.Mutex
	logger    *slog.Logger
}

// NewActivityWeightedStrategy creates the strategy.
func NewActivityWeightedStrategy() *ActivityWeightedStrategy {
	return &ActivityWeightedStrategy{
		lastSpoke: make(map[string]time.Time),
		logger:    slog.With("component", "activity_strategy"),
	}
}

func (s *ActivityWeightedStrategy) NextSpeaker(
	ctx context.Context,
	room *repository.ChatRoom,
	members []*repository.RoomMember,
	lastMsg *repository.Message,
	registry *AgentRegistry,
) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Record last speaker.
	if !IsHumanSender(lastMsg.SenderID) && lastMsg.SenderID != "system" {
		s.lastSpoke[lastMsg.SenderID] = time.Now()
	}

	candidates := nonSenderCandidates(members, lastMsg)
	if len(candidates) == 0 {
		return "", nil
	}

	var oldest string
	oldestTime := time.Now()
	for _, aid := range candidates {
		t, ok := s.lastSpoke[aid]
		if !ok {
			// Never spoken — highest weight.
			return aid, nil
		}
		if t.Before(oldestTime) {
			oldestTime = t
			oldest = aid
		}
	}
	return oldest, nil
}

// nonSenderCandidates filters out the last sender and system from candidates.
func nonSenderCandidates(members []*repository.RoomMember, lastMsg *repository.Message) []string {
	out := make([]string, 0, len(members))
	for _, m := range members {
		if m.AgentID != "system" && m.AgentID != lastMsg.SenderID {
			out = append(out, m.AgentID)
		}
	}
	if len(out) == 0 && IsHumanSender(lastMsg.SenderID) {
		for _, m := range members {
			if m.AgentID != "system" {
				out = append(out, m.AgentID)
			}
		}
	}
	return out
}
