package engine

import (
	"context"
	"fmt"
	"math"
	"sync"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// EdgeWeights defines the weight increment for each social interaction type.
var EdgeWeights = map[string]float64{
	"INVITED":      0.80,
	"INVITED_BY":   0.50,
	"MENTIONED":    0.60,
	"REPLIED_TO":   0.40,
	"CO_DISCUSSED": 0.30,
	"REACTED":      0.20,
	"IGNORED":      -0.10,
}

// MaxEdgeWeight is the upper bound for edge weight to prevent infinite accumulation.
const MaxEdgeWeight = 5.0

// SocialGraph manages agent-to-agent social relationships.
type SocialGraph struct {
	repo      *repository.SocialEdgeRepo
	decayRate float64 // λ per day (default 0.02)
	mu        sync.RWMutex
}

// NewSocialGraph creates a new SocialGraph.
func NewSocialGraph(repo *repository.SocialEdgeRepo, decayRate float64) *SocialGraph {
	if decayRate <= 0 {
		decayRate = 0.02
	}
	return &SocialGraph{
		repo:      repo,
		decayRate: decayRate,
	}
}

// RecordInteraction records a social interaction between two agents.
// It upserts an edge with the predefined weight for the given edge type.
// Weight is capped at MaxEdgeWeight to prevent infinite accumulation.
func (g *SocialGraph) RecordInteraction(ctx context.Context, fromID, toID, edgeType string) error {
	weight, ok := EdgeWeights[edgeType]
	if !ok {
		weight = 0.10 // fallback for unknown edge types
	}

	edge := &repository.SocialEdge{
		FromID:   fromID,
		ToID:     toID,
		EdgeType: edgeType,
		Weight:   weight,
	}
	return g.repo.UpsertWithCap(ctx, edge, MaxEdgeWeight)
}

// GetRelationScore returns the normalized relation score from senderID to agentID.
// Score is in [0, 1], computed as Sigmoid(W_pair / max(W_total, 1) * gamma).
// gamma defaults to 5.0 to spread the sigmoid curve.
func (g *SocialGraph) GetRelationScore(ctx context.Context, senderID, agentID string) (float64, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	wPair, err := g.repo.WeightFromTo(ctx, senderID, agentID)
	if err != nil {
		return 0, err
	}
	if wPair <= 0 {
		return 0.05, nil // baseline for unknown relationships
	}

	wTotal, err := g.repo.SumWeightFrom(ctx, senderID)
	if err != nil {
		return 0, err
	}
	if wTotal <= 0 {
		wTotal = 1
	}

	const gamma = 5.0
	x := (wPair / wTotal) * gamma
	score := sigmoid(x)
	return score, nil
}

// GetGroupEngagement returns the average relation score from a group of senders to an agent.
func (g *SocialGraph) GetGroupEngagement(ctx context.Context, agentID string, senders []string) (float64, error) {
	if len(senders) == 0 {
		return 0, nil
	}

	var total float64
	for _, sid := range senders {
		score, err := g.GetRelationScore(ctx, sid, agentID)
		if err != nil {
			return 0, err
		}
		total += score
	}
	return total / float64(len(senders)), nil
}

// DecayAll applies time-based decay to all edges. Returns the number of affected rows.
// Uses: weight *= decayFactor, where decayFactor = e^(-λ * 1) per call period.
func (g *SocialGraph) DecayAll(ctx context.Context) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	factor := math.Exp(-g.decayRate)
	n, err := g.repo.DecayAll(ctx, factor)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// GetInteractionRatio returns counts of CO_DISCUSSED, IGNORED, and REPLIED_TO interactions
// originating from the given agent. This is used to compute collaboration preferences.
func (g *SocialGraph) GetInteractionRatio(ctx context.Context, agentID string) (coDiscussed, ignored, repliedTo int, err error) {
	edges, err := g.repo.ListByAgent(ctx, agentID)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("list edges for interaction ratio: %w", err)
	}

	for _, e := range edges {
		switch e.EdgeType {
		case "CO_DISCUSSED":
			coDiscussed += e.EventCount
		case "IGNORED":
			ignored += e.EventCount
		case "REPLIED_TO":
			repliedTo += e.EventCount
		}
	}
	return coDiscussed, ignored, repliedTo, nil
}

// sigmoid returns the standard logistic function value for x.
func sigmoid(x float64) float64 {
	return 1.0 / (1.0 + math.Exp(-x))
}
