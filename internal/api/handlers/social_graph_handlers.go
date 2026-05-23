package handlers

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

type graphNodeDTO struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Role       string `json:"role"`
	Level      string `json:"level"`
	Department string `json:"department"`
	DeptID     string `json:"dept_id"`
	Status     string `json:"status"`
}

type socialEdgeDTO struct {
	ID               string  `json:"id"`
	FromID           string  `json:"from_id"`
	ToID             string  `json:"to_id"`
	FromName         string  `json:"from_name"`
	ToName           string  `json:"to_name"`
	EdgeType         string  `json:"edge_type"`
	Weight           float64 `json:"weight"`
	EventCount       int     `json:"event_count"`
	NormalizedWeight float64 `json:"normalized_weight"`
	LastUpdate       string  `json:"last_update"`
	CreatedAt        string  `json:"created_at"`
}

type socialGraphStatsDTO struct {
	TotalAgents       int            `json:"total_agents"`
	TotalEdges        int            `json:"total_edges"`
	TotalInteractions int            `json:"total_interactions"`
	EdgeTypeCounts    map[string]int `json:"edge_type_counts"`
}

type socialGraphResponse struct {
	Nodes []graphNodeDTO      `json:"nodes"`
	Edges []socialEdgeDTO     `json:"edges"`
	Stats socialGraphStatsDTO `json:"stats"`
}

type agentEdgesResponse struct {
	AgentID  string          `json:"agent_id"`
	Outgoing []socialEdgeDTO `json:"outgoing"`
	Incoming []socialEdgeDTO `json:"incoming"`
}

// GetGraph returns the full social relationship graph with optional edge filters.
func (h *Handler) GetGraph(c fiber.Ctx) error {
	ctx := c.Context()
	repo := h.eng.SocialEdgeRepo()
	if repo == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "social graph not ready")
	}

	types := splitCSV(c.Query("types"))
	minWeight, err := parseOptionalFloat(c.Query("min_weight"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid min_weight")
	}
	since, err := parseOptionalTime(c.Query("since"))
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid since")
	}

	agents, err := h.eng.OrgManager.ListAgents(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	edges, err := repo.ListAllWithFilter(ctx, types, minWeight, since)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	deptNames := h.departmentNames(ctx)
	agentNames := agentNameMap(agents)
	nodes := make([]graphNodeDTO, 0, len(agents))
	for _, a := range agents {
		status := a.Status
		if rt, ok := h.eng.AgentRegistry.Get(a.ID); ok {
			status = string(rt.GetStatus())
		}
		nodes = append(nodes, toGraphNodeDTO(a, deptNames, status))
	}
	edges = filterKnownAgentEdges(edges, agentNames)
	stats := statsFromEdges(len(agents), edges)

	return c.JSON(socialGraphResponse{
		Nodes: nodes,
		Edges: toSocialEdgeDTOs(edges, agentNames),
		Stats: stats,
	})
}

// GetAgentEdges returns all outgoing and incoming social edges for one agent.
func (h *Handler) GetAgentEdges(c fiber.Ctx) error {
	ctx := c.Context()
	repo := h.eng.SocialEdgeRepo()
	if repo == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "social graph not ready")
	}
	agentID := c.Params("id")
	if _, err := h.eng.OrgManager.GetAgent(ctx, agentID); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}
	outgoing, err := repo.ListByAgent(ctx, agentID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	incoming, err := repo.ListEdgesToAgent(ctx, agentID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	agents, err := h.eng.OrgManager.ListAgents(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	agentNames := agentNameMap(agents)
	return c.JSON(agentEdgesResponse{
		AgentID:  agentID,
		Outgoing: toSocialEdgeDTOs(filterKnownAgentEdges(outgoing, agentNames), agentNames),
		Incoming: toSocialEdgeDTOs(filterKnownAgentEdges(incoming, agentNames), agentNames),
	})
}

// GetStats returns aggregate social graph statistics.
func (h *Handler) GetStats(c fiber.Ctx) error {
	ctx := c.Context()
	repo := h.eng.SocialEdgeRepo()
	if repo == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "social graph not ready")
	}
	agents, err := h.eng.OrgManager.ListAgents(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	edges, err := repo.ListAll(ctx)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	return c.JSON(statsFromEdges(len(agents), filterKnownAgentEdges(edges, agentNameMap(agents))))
}

func agentNameMap(agents []*repository.Agent) map[string]string {
	out := make(map[string]string, len(agents))
	for _, a := range agents {
		out[a.ID] = a.Name
	}
	return out
}

func filterKnownAgentEdges(edges []*repository.SocialEdge, agentNames map[string]string) []*repository.SocialEdge {
	out := make([]*repository.SocialEdge, 0, len(edges))
	for _, edge := range edges {
		if _, ok := agentNames[edge.FromID]; !ok {
			continue
		}
		if _, ok := agentNames[edge.ToID]; !ok {
			continue
		}
		out = append(out, edge)
	}
	return out
}

func statsFromEdges(totalAgents int, edges []*repository.SocialEdge) socialGraphStatsDTO {
	stats := socialGraphStatsDTO{TotalAgents: totalAgents, EdgeTypeCounts: map[string]int{}}
	for _, edge := range edges {
		stats.TotalEdges++
		stats.TotalInteractions += edge.EventCount
		stats.EdgeTypeCounts[edge.EdgeType]++
	}
	return stats
}

func (h *Handler) departmentNames(ctx context.Context) map[string]string {
	depts, err := h.eng.OrgManager.ListDepts(ctx)
	if err != nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(depts))
	for _, d := range depts {
		out[d.ID] = d.Name
	}
	return out
}

func toGraphNodeDTO(a *repository.Agent, deptNames map[string]string, status string) graphNodeDTO {
	department := deptNames[a.DeptID]
	if department == "" {
		department = "unassigned"
	}
	return graphNodeDTO{
		ID: a.ID, Name: a.Name, Role: a.Role, Level: a.Level,
		Department: department, DeptID: a.DeptID, Status: status,
	}
}

func toSocialEdgeDTOs(edges []*repository.SocialEdge, agentNames map[string]string) []socialEdgeDTO {
	out := make([]socialEdgeDTO, 0, len(edges))
	for _, edge := range edges {
		out = append(out, toSocialEdgeDTO(edge, agentNames))
	}
	return out
}

func toSocialEdgeDTO(edge *repository.SocialEdge, agentNames map[string]string) socialEdgeDTO {
	return socialEdgeDTO{
		ID: edge.ID, FromID: edge.FromID, ToID: edge.ToID,
		FromName: agentNameOrID(agentNames, edge.FromID),
		ToName:   agentNameOrID(agentNames, edge.ToID),
		EdgeType: edge.EdgeType, Weight: edge.Weight, EventCount: edge.EventCount,
		NormalizedWeight: normalizedEdgeWeight(edge.Weight),
		LastUpdate:       fmtTime(edge.LastUpdate), CreatedAt: fmtTime(edge.CreatedAt),
	}
}

func agentNameOrID(names map[string]string, id string) string {
	if name := names[id]; name != "" {
		return name
	}
	return id
}

func normalizedEdgeWeight(weight float64) float64 {
	value := weight / engine.MaxEdgeWeight
	return math.Max(-1, math.Min(1, value))
}

func splitCSV(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func parseOptionalFloat(raw string) (float64, error) {
	if raw == "" {
		return 0, nil
	}
	return strconv.ParseFloat(raw, 64)
}

func parseOptionalTime(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}
